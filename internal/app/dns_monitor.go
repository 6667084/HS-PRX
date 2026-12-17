package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
)

const (
	maxRecentDNSQueries      = 50
	dnsFailoverRestoreWindow = 5 * time.Minute
	dnsAutoFastestInterval   = 5 * time.Minute
	dnsAutoFastestCooldown   = 2 * time.Minute
	dnsAutoFastestMarginMS   = int64(15)
)

type DNSCacheQueryRecord struct {
	Domain    string              `json:"domain"`
	Type      string              `json:"type"`
	Status    int                 `json:"status"`
	Answers   []singbox.DNSAnswer `json:"answers,omitempty"`
	LatencyMS int64               `json:"latency_ms"`
	Error     string              `json:"error,omitempty"`
	QueriedAt time.Time           `json:"queried_at"`
}

type DNSCacheStatus struct {
	Capacity              int                     `json:"capacity"`
	OptimisticCache       bool                    `json:"optimistic_cache"`
	SplitMode             string                  `json:"split_mode"`
	ResolveForIPRules     bool                    `json:"resolve_for_ip_rules"`
	HijackDNS             bool                    `json:"hijack_dns"`
	ActiveRemoteDNS       string                  `json:"active_remote_dns"`
	PreferredRemoteDNS    string                  `json:"preferred_remote_dns"`
	RemoteStrategy        string                  `json:"remote_strategy,omitempty"`
	RuntimeFailover       bool                    `json:"runtime_failover,omitempty"`
	ActiveDirectDNS       string                  `json:"active_direct_dns"`
	PreferredDirectDNS    string                  `json:"preferred_direct_dns"`
	DirectStrategy        string                  `json:"direct_strategy,omitempty"`
	ActiveDirectBackupDNS string                  `json:"active_direct_backup_dns,omitempty"`
	DirectRuntimeFailover bool                    `json:"direct_runtime_failover,omitempty"`
	EnumerationSupported  bool                    `json:"enumeration_supported"`
	EnumerationNote       string                  `json:"enumeration_note"`
	CacheScopeNote        string                  `json:"cache_scope_note"`
	LastFlushedAt         time.Time               `json:"last_flushed_at,omitempty"`
	FlushCount            int                     `json:"flush_count"`
	RecentQueries         []DNSCacheQueryRecord   `json:"recent_queries"`
	Presets               config.DNSPresetCatalog `json:"presets"`
}

type DNSServerStatus struct {
	Address          string    `json:"address"`
	Provider         string    `json:"provider"`
	Active           bool      `json:"active"`
	Status           string    `json:"status"` // unknown | healthy | down
	LatencyMS        int64     `json:"latency_ms"`
	JitterMS         int64     `json:"jitter_ms,omitempty"`
	EffectiveScoreMS int64     `json:"effective_score_ms,omitempty"`
	ColdMS           int64     `json:"cold_ms,omitempty"`
	ConnReused       *bool     `json:"conn_reused,omitempty"`
	LastError        string    `json:"last_error,omitempty"`
	LastCheckedAt    time.Time `json:"last_checked_at,omitempty"`
}

type dnsProbeMetrics struct {
	LatencyMS  int64
	JitterMS   int64
	ColdMS     int64
	ConnReused *bool
}

func dnsBoolPtr(v bool) *bool { return &v }

const (
	dnsProbeConcurrency      = 4
	dnsFastestSwitchMarginMS = int64(10)
)

var errDNSHTTP3ProbeUnsupported = errors.New("HTTP/3 (h3://) 暂不支持直接测速（零依赖模式），内核仍可正常使用")

func isHTTP3DNSAddr(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "h3")
}

const (
	dnsRemoteWarmupDomain = "www.gstatic.com"
	dnsDirectWarmupDomain = "www.baidu.com"
)

var dnsWarmProbeDomains = []string{
	"cloudflare.com",
	"github.com",
	"www.google.com",
}

var dnsDirectWarmProbeDomains = []string{
	"www.qq.com",
	"www.taobao.com",
	"www.jd.com",
}

var dnsLocalSystemProbeDomains = []string{
	"www.baidu.com",
	"www.qq.com",
	"www.taobao.com",
}

type DNSProbeSummary struct {
	Active         string            `json:"active"`
	Selected       string            `json:"selected,omitempty"`
	FastestAddress string            `json:"fastest_address,omitempty"`
	Changed        bool              `json:"changed,omitempty"`
	KeptCurrent    bool              `json:"kept_current,omitempty"`
	LatencyMS      int64             `json:"latency_ms,omitempty"`
	Servers        []DNSServerStatus `json:"servers"`
}

var ErrDNSConfigChanged = errors.New("测速期间 DNS 配置已被修改，已取消自动覆盖，请重新测速")

var errDNSConfigChanged = ErrDNSConfigChanged

func extractDNSHost(rawAddr string) string {
	s := strings.TrimSpace(rawAddr)
	if s == "" || s == "local" {
		return strings.ToLower(s)
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return addr.Unmap().String()
	}
	if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
		return strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	}
	return strings.ToLower(s)
}

func DNSProviderName(rawAddr string) string {
	host := extractDNSHost(rawAddr)
	switch host {
	case "local":
		return "系统默认 DNS"
	case "1.1.1.1", "1.0.0.1", "cloudflare-dns.com", "one.one.one.one", "mozilla.cloudflare-dns.com":
		return "Cloudflare"
	case "8.8.8.8", "8.8.4.4", "dns.google":
		return "Google"
	case "9.9.9.9", "149.112.112.112", "dns.quad9.net", "dns9.quad9.net":
		return "Quad9"
	case "94.140.14.14", "94.140.15.15", "dns.adguard-dns.com", "dns.adguard.com":
		return "AdGuard"
	case "146.112.41.2", "146.112.41.3", "208.67.222.222", "208.67.220.220", "doh.opendns.com", "dns.opendns.com":
		return "OpenDNS"
	case "223.5.5.5", "223.6.6.6", "dns.alidns.com":
		return "阿里 DNS"
	case "1.12.12.12", "120.53.53.53", "119.29.29.29", "doh.pub", "sm2.doh.pub":
		return "腾讯 DNSPod"
	case "114.114.114.114", "114.114.115.115":
		return "114 DNS"
	case "180.76.76.76":
		return "百度 DNS"
	case "117.50.10.10", "117.50.20.20":
		return "OneDNS"
	case "101.226.4.6", "218.30.118.6":
		return "DNSPai"
	}
	switch {
	case strings.Contains(host, "cloudflare"):
		return "Cloudflare"
	case strings.Contains(host, "dns.google"):
		return "Google"
	case strings.Contains(host, "quad9"):
		return "Quad9"
	case strings.Contains(host, "adguard"):
		return "AdGuard"
	case strings.Contains(host, "opendns"), strings.Contains(host, "umbrella"):
		return "OpenDNS"
	case strings.Contains(host, "nextdns"):
		return "NextDNS"
	case strings.Contains(host, "alidns"):
		return "阿里 DNS"
	case strings.Contains(host, "dnspod"), strings.Contains(host, "doh.pub"):
		return "腾讯 DNSPod"
	default:
		return "自定义 DNS"
	}
}

func (e *Engine) effectiveRemoteDNSLocked(cfg config.Config) string {
	if e.runtimeRemoteDNS != "" && containsDNSAddr(cfg.DNS.RemoteDNSList, e.runtimeRemoteDNS) {
		return e.runtimeRemoteDNS
	}
	return cfg.DNS.RemoteDNS
}

func (e *Engine) effectiveDirectDNSLocked(cfg config.Config) string {
	if e.runtimeDirectDNS != "" && containsDNSAddr(cfg.DNS.DirectDNSList, e.runtimeDirectDNS) {
		return e.runtimeDirectDNS
	}
	return cfg.DNS.DirectDNS
}

// applyDirectRuntimeView activates activeDirect on a cloned config view and rotates the failed
// preferred DirectDNS to the tail of DirectDNSList so sing-box's backup server stays healthy.
func applyDirectRuntimeView(cfg *config.Config, activeDirect string) {
	if cfg == nil || activeDirect == "" {
		return
	}
	failedPref := strings.TrimSpace(cfg.DNS.DirectDNS)
	cfg.DNS.DirectDNS = activeDirect
	if len(cfg.DNS.DirectDNSList) <= 1 {
		return
	}
	reordered := make([]string, 0, len(cfg.DNS.DirectDNSList))
	reordered = append(reordered, activeDirect)
	hasFailedPref := false
	for _, item := range cfg.DNS.DirectDNSList {
		t := strings.TrimSpace(item)
		if t == "" || t == activeDirect {
			continue
		}
		if t == failedPref {
			hasFailedPref = true
			continue
		}
		reordered = append(reordered, t)
	}
	if hasFailedPref && failedPref != "" && failedPref != activeDirect {
		reordered = append(reordered, failedPref)
	}
	cfg.DNS.DirectDNSList = reordered
}

func (e *Engine) pruneDNSStatesLocked(cfg config.Config) {
	if len(e.dnsStates) > 0 {
		keepRemote := make(map[string]struct{}, len(cfg.DNS.RemoteDNSList)+1)
		if cfg.DNS.RemoteDNS != "" {
			keepRemote[cfg.DNS.RemoteDNS] = struct{}{}
		}
		for _, a := range cfg.DNS.RemoteDNSList {
			keepRemote[a] = struct{}{}
		}
		for k := range e.dnsStates {
			if _, ok := keepRemote[k]; !ok {
				delete(e.dnsStates, k)
				delete(e.dnsProbeGen, k)
			}
		}
	}
	if len(e.directDNSStates) > 0 {
		keepDirect := make(map[string]struct{}, len(cfg.DNS.DirectDNSList)+1)
		if cfg.DNS.DirectDNS != "" {
			keepDirect[cfg.DNS.DirectDNS] = struct{}{}
		}
		for _, a := range cfg.DNS.DirectDNSList {
			keepDirect[a] = struct{}{}
		}
		for k := range e.directDNSStates {
			if _, ok := keepDirect[k]; !ok {
				delete(e.directDNSStates, k)
				delete(e.directDNSProbeGen, k)
			}
		}
	}
}

func (e *Engine) nextRemoteProbeGen() uint64 {
	e.mu.Lock()
	e.dnsProbeSeq++
	gen := e.dnsProbeSeq
	e.mu.Unlock()
	return gen
}

func (e *Engine) nextDirectProbeGen() uint64 {
	e.mu.Lock()
	e.directDNSProbeSeq++
	gen := e.directDNSProbeSeq
	e.mu.Unlock()
	return gen
}

func (e *Engine) storeRemoteDNSStateLocked(gen uint64, st DNSServerStatus) bool {
	if st.Address == "" {
		return false
	}
	if e.dnsStates == nil {
		e.dnsStates = map[string]DNSServerStatus{}
	}
	if e.dnsProbeGen == nil {
		e.dnsProbeGen = map[string]uint64{}
	}
	if prev := e.dnsProbeGen[st.Address]; prev > gen {
		return false
	}
	if st.Status == "healthy" && st.LatencyMS > 0 {
		st.EffectiveScoreMS = dnsEffectiveScore(st)
	} else {
		st.EffectiveScoreMS = 0
	}
	e.dnsProbeGen[st.Address] = gen
	e.dnsStates[st.Address] = st
	return true
}

func (e *Engine) storeDirectDNSStateLocked(gen uint64, st DNSServerStatus) bool {
	if st.Address == "" {
		return false
	}
	if e.directDNSStates == nil {
		e.directDNSStates = map[string]DNSServerStatus{}
	}
	if e.directDNSProbeGen == nil {
		e.directDNSProbeGen = map[string]uint64{}
	}
	if prev := e.directDNSProbeGen[st.Address]; prev > gen {
		return false
	}
	if st.Status == "healthy" && st.LatencyMS > 0 {
		st.EffectiveScoreMS = dnsEffectiveScore(st)
	} else {
		st.EffectiveScoreMS = 0
	}
	e.directDNSProbeGen[st.Address] = gen
	e.directDNSStates[st.Address] = st
	return true
}

func (e *Engine) dnsStatusesLocked(cfg config.Config) []DNSServerStatus {
	list := cfg.DNS.RemoteDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.RemoteDNS}
	}
	activeAddr := e.effectiveRemoteDNSLocked(cfg)
	out := make([]DNSServerStatus, 0, len(list))
	for _, addr := range list {
		st, ok := e.dnsStates[addr]
		if !ok {
			st = DNSServerStatus{
				Address:  addr,
				Provider: DNSProviderName(addr),
				Status:   "unknown",
			}
		}
		st.Address = addr
		st.Provider = DNSProviderName(addr)
		st.Active = addr == activeAddr
		if st.Status == "healthy" && st.LatencyMS > 0 {
			st.EffectiveScoreMS = dnsEffectiveScore(st)
		} else {
			st.EffectiveScoreMS = 0
		}
		out = append(out, st)
	}
	return out
}

func (e *Engine) directDNSStatusesLocked(cfg config.Config) []DNSServerStatus {
	list := cfg.DNS.DirectDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.DirectDNS}
	}
	activeAddr := e.effectiveDirectDNSLocked(cfg)
	out := make([]DNSServerStatus, 0, len(list))
	for _, addr := range list {
		st, ok := e.directDNSStates[addr]
		if !ok {
			st = DNSServerStatus{
				Address:  addr,
				Provider: DNSProviderName(addr),
				Status:   "unknown",
			}
		}
		st.Address = addr
		st.Provider = DNSProviderName(addr)
		st.Active = addr == activeAddr
		if st.Status == "healthy" && st.LatencyMS > 0 {
			st.EffectiveScoreMS = dnsEffectiveScore(st)
		} else {
			st.EffectiveScoreMS = 0
		}
		out = append(out, st)
	}
	return out
}

func (e *Engine) startDNSMonitor(ctx context.Context) {
	e.dnsMonMu.Lock()
	if e.dnsMonCancel != nil {
		e.dnsMonCancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.dnsMonCancel = cancel
	e.dnsMonMu.Unlock()

	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				e.checkActiveRemoteDNS(runCtx)
				e.checkActiveDirectDNS(runCtx)
			}
		}
	}()
}

func (e *Engine) stopDNSMonitor() {
	e.dnsMonMu.Lock()
	if e.dnsMonCancel != nil {
		e.dnsMonCancel()
		e.dnsMonCancel = nil
	}
	e.dnsMonMu.Unlock()
}

// notifyDNSProxyReady triggers an initial non-blocking health verification of the active remote DNS
// once proxy nodes come online so an exit-blocked primary DNS fails over quickly.
func (e *Engine) notifyDNSProxyReady(ctx context.Context) {
	go func() {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		e.checkActiveRemoteDNS(ctx)
	}()
}

// scheduleDNSReverify runs a coalesced delayed non-blocking re-check after OS wake or network
// recovery so transient pre-sleep/DHCP errors (such as macOS "no such host" even on a single local
// candidate or non-primary entry) self-heal automatically.
func (e *Engine) scheduleDNSReverify(delay time.Duration) {
	baseCtx := e.baseContext()
	e.dnsMonMu.Lock()
	if e.dnsReverifyCancel != nil {
		e.dnsReverifyCancel()
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	e.dnsReverifyCancel = cancel
	e.dnsMonMu.Unlock()

	go func() {
		defer cancel()
		if !sleepWithContext(runCtx, delay) {
			return
		}
		// Bounded retries if host network state hasn't settled online yet after wake/interface switch.
		for retry := 0; retry < 3; retry++ {
			if e.isShuttingDown() || runCtx.Err() != nil {
				return
			}
			if e.monitor.NetworkState().Online {
				break
			}
			if retry == 2 {
				return
			}
			if !sleepWithContext(runCtx, time.Duration(4*(retry+1))*time.Second) {
				return
			}
		}
		e.reverifyDownDNSCandidates(runCtx)
	}()
}

// reverifyDownDNSCandidates re-probes any remote/direct DNS candidate currently marked "down"
// (including single-candidate "local" or non-primary entries) so stale transient errors clear once
// connectivity returns, independent of auto_failover settings.
func (e *Engine) reverifyDownDNSCandidates(ctx context.Context) {
	if e.isShuttingDown() || !e.monitor.NetworkState().Online {
		return
	}
	cfg := e.Config()
	e.mu.RLock()
	var downDirect []string
	for addr, st := range e.directDNSStates {
		if st.Status == "down" && (addr == cfg.DNS.DirectDNS || containsDNSAddr(cfg.DNS.DirectDNSList, addr)) {
			downDirect = append(downDirect, addr)
		}
	}
	needDirectActive := e.runtimeDirectDNS != ""
	var downRemote []string
	for addr, st := range e.dnsStates {
		if st.Status == "down" && (addr == cfg.DNS.RemoteDNS || containsDNSAddr(cfg.DNS.RemoteDNSList, addr)) {
			downRemote = append(downRemote, addr)
		}
	}
	needRemoteActive := e.runtimeRemoteDNS != ""
	e.mu.RUnlock()

	if len(downDirect) > 0 {
		gen := e.nextDirectProbeGen()
		changed := false
		for _, addr := range downDirect {
			if ctx.Err() != nil || isHTTP3DNSAddr(addr) {
				continue
			}
			m, err := probeSingleDirectDNSMetrics(ctx, addr, 5*time.Second)
			if err != nil || ctx.Err() != nil {
				continue
			}
			e.mu.Lock()
			if e.storeDirectDNSStateLocked(gen, DNSServerStatus{
				Address:       addr,
				Provider:      DNSProviderName(addr),
				Status:        "healthy",
				LatencyMS:     m.LatencyMS,
				JitterMS:      m.JitterMS,
				ColdMS:        m.ColdMS,
				ConnReused:    m.ConnReused,
				LastCheckedAt: time.Now(),
			}) {
				if e.directDNSFailAddr == addr {
					e.directDNSFailStreak = 0
					e.directDNSFailAddr = ""
				}
				changed = true
			}
			e.mu.Unlock()
		}
		if changed {
			e.notifyChange()
		}
	}
	if needDirectActive || len(downDirect) > 0 {
		e.checkActiveDirectDNS(ctx)
	}

	if len(downRemote) > 0 && e.core.RemoteDNSActive() {
		if proxyURL, ok := e.updaterProxyURL(); ok {
			gen := e.nextRemoteProbeGen()
			changed := false
			for _, addr := range downRemote {
				if ctx.Err() != nil || isHTTP3DNSAddr(addr) {
					continue
				}
				m, err := probeSingleRemoteDNSMetrics(ctx, addr, proxyURL, 6*time.Second)
				if err != nil || ctx.Err() != nil {
					continue
				}
				e.mu.Lock()
				if e.storeRemoteDNSStateLocked(gen, DNSServerStatus{
					Address:       addr,
					Provider:      DNSProviderName(addr),
					Status:        "healthy",
					LatencyMS:     m.LatencyMS,
					JitterMS:      m.JitterMS,
					ColdMS:        m.ColdMS,
					ConnReused:    m.ConnReused,
					LastCheckedAt: time.Now(),
				}) {
					if e.dnsFailAddr == addr {
						e.dnsFailStreak = 0
						e.dnsFailAddr = ""
					}
					changed = true
				}
				e.mu.Unlock()
			}
			if changed {
				e.notifyChange()
			}
		}
	}
	if needRemoteActive || len(downRemote) > 0 {
		e.checkActiveRemoteDNS(ctx)
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// pickFailoverDNS selects the next healthy fallback DNS server according to strategy:
// - order: strictly follows the user-configured candidate priority order (#1, #2, #3...)
// - fastest: selects the healthy candidate with the lowest effective latency score
func pickFailoverDNS(servers []DNSServerStatus, activeAddr, strategy string) *DNSServerStatus {
	if strategy == config.DNSStrategyFastest {
		var best *DNSServerStatus
		for i := range servers {
			s := &servers[i]
			if s.Address == activeAddr || s.Status != "healthy" || s.LatencyMS <= 0 {
				continue
			}
			if best == nil || dnsEffectiveScore(*s) < dnsEffectiveScore(*best) {
				best = s
			}
		}
		return best
	}
	for i := range servers {
		s := &servers[i]
		if s.Address == activeAddr || s.Status != "healthy" || s.LatencyMS <= 0 {
			continue
		}
		return s
	}
	return nil
}

func (e *Engine) checkActiveRemoteDNS(ctx context.Context) {
	if e.isShuttingDown() {
		return
	}
	if !e.monitor.NetworkState().Online {
		return
	}
	// Pause background remote DNS probing when the active core does not route any traffic to dns-remote
	// (e.g. direct_proxy mode with resolve_for_ip_rules=false and hijack_dns=false).
	if !e.core.RemoteDNSActive() {
		return
	}
	cfg := e.Config()
	isFastestStrategy := cfg.DNS.RemoteStrategy == config.DNSStrategyFastest
	if !cfg.DNS.AutoFailover && !isFastestStrategy {
		return
	}
	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return
	}

	e.mu.RLock()
	activeAddr := e.effectiveRemoteDNSLocked(cfg)
	inRuntimeFailover := e.runtimeRemoteDNS != "" && e.runtimeRemoteDNS != cfg.DNS.RemoteDNS
	lastSwitchAt := e.dnsLastSwitchAt
	e.mu.RUnlock()

	// In priority-order mode, periodically check if the user's preferred (#1) DNS recovered and restore it.
	if !isFastestStrategy && inRuntimeFailover && time.Since(lastSwitchAt) >= dnsFailoverRestoreWindow && !isHTTP3DNSAddr(cfg.DNS.RemoteDNS) {
		prefGen := e.nextRemoteProbeGen()
		if m, prefErr := probeSingleRemoteDNSMetrics(ctx, cfg.DNS.RemoteDNS, proxyURL, 6*time.Second); prefErr == nil {
			now := time.Now()
			e.mu.Lock()
			e.storeRemoteDNSStateLocked(prefGen, DNSServerStatus{
				Address:       cfg.DNS.RemoteDNS,
				Provider:      DNSProviderName(cfg.DNS.RemoteDNS),
				Active:        false,
				Status:        "healthy",
				LatencyMS:     m.LatencyMS,
				JitterMS:      m.JitterMS,
				ColdMS:        m.ColdMS,
				ConnReused:    m.ConnReused,
				LastCheckedAt: now,
			})
			e.mu.Unlock()
			applied, _, reloadErr := e.applyRuntimeRemoteDNSWithConstraint("", dnsApplyConstraint{
				expectedActive:      activeAddr,
				expectedPreferred:   cfg.DNS.RemoteDNS,
				expectedStrategy:    cfg.DNS.RemoteStrategy,
				requireAutoFailover: true,
			})
			if reloadErr == nil && applied {
				c := e.Config()
				e.notifier.Emit(notify.Event{
					Type:     notify.TypeDNSSwitch,
					Severity: notify.SeverityInfo,
					Title:    "HS-PRX 远端 DNS 已恢复首选",
					Message:  fmt.Sprintf("首选远端 DNS %s 已恢复正常（%d ms），已自动切回", DNSProviderName(c.DNS.RemoteDNS), m.LatencyMS),
				}, c.Alerts)
				e.notifyChange()
			}
			return
		}
	}

	if isHTTP3DNSAddr(activeAddr) {
		if isFastestStrategy && len(cfg.DNS.RemoteDNSList) > 1 {
			e.evaluateFastestRemoteDNS(ctx, false)
		}
		return
	}
	probeGen := e.nextRemoteProbeGen()
	m, err := probeSingleRemoteDNSMetrics(ctx, activeAddr, proxyURL, 6*time.Second)
	if err != nil {
		if ctx.Err() != nil || !e.monitor.NetworkState().Online {
			return
		}
		// Quick confirmation retry to suppress transient single-blip failures.
		if !sleepWithContext(ctx, 300*time.Millisecond) || !e.monitor.NetworkState().Online {
			return
		}
		if retryM, retryErr := probeSingleRemoteDNSMetrics(ctx, activeAddr, proxyURL, 5*time.Second); retryErr == nil {
			m, err = retryM, nil
		} else {
			err = retryErr
		}
		if err != nil && (ctx.Err() != nil || !e.monitor.NetworkState().Online) {
			return
		}
	}
	now := time.Now()

	e.mu.Lock()
	if err == nil {
		if e.storeRemoteDNSStateLocked(probeGen, DNSServerStatus{
			Address:       activeAddr,
			Provider:      DNSProviderName(activeAddr),
			Active:        true,
			Status:        "healthy",
			LatencyMS:     m.LatencyMS,
			JitterMS:      m.JitterMS,
			ColdMS:        m.ColdMS,
			ConnReused:    m.ConnReused,
			LastCheckedAt: now,
		}) {
			e.dnsFailStreak = 0
			e.dnsFailAddr = ""
		}
		e.mu.Unlock()
		e.notifyChange()
		if isFastestStrategy && len(cfg.DNS.RemoteDNSList) > 1 {
			e.evaluateFastestRemoteDNS(ctx, false)
		}
		return
	}

	stored := e.storeRemoteDNSStateLocked(probeGen, DNSServerStatus{
		Address:       activeAddr,
		Provider:      DNSProviderName(activeAddr),
		Active:        true,
		Status:        "down",
		LatencyMS:     0,
		LastError:     formatDNSErrorZH(err),
		LastCheckedAt: now,
	})
	if !stored {
		e.mu.Unlock()
		return
	}
	if e.dnsFailAddr != activeAddr {
		e.dnsFailAddr = activeAddr
		e.dnsFailStreak = 1
	} else {
		e.dnsFailStreak++
	}
	streak := e.dnsFailStreak
	e.mu.Unlock()
	e.notifyChange()

	if streak < 2 || len(cfg.DNS.RemoteDNSList) <= 1 {
		return
	}

	// Active remote DNS failed consecutively -> probe all candidates concurrently.
	servers, probeErr := e.probeRemoteDNSWithProxy(ctx, cfg, proxyURL)
	if probeErr != nil || ctx.Err() != nil {
		return
	}
	// CRITICAL FIX: If the active DNS recovered during the re-probe, KEEP IT without switching or reloading!
	for i := range servers {
		if servers[i].Address == activeAddr && servers[i].Status == "healthy" && servers[i].LatencyMS > 0 {
			e.mu.Lock()
			e.dnsFailStreak = 0
			e.dnsFailAddr = ""
			e.mu.Unlock()
			e.notifyChange()
			return
		}
	}

	best := pickFailoverDNS(servers, activeAddr, cfg.DNS.RemoteStrategy)
	if best == nil {
		return
	}

	prevProvider := DNSProviderName(activeAddr)
	nextAddr := best.Address
	nextProvider := best.Provider
	nextMS := best.LatencyMS

	// Runtime failover ONLY: never permanently overwrite the user's preferred cfg.DNS.RemoteDNS on disk,
	// and never commit a stale decision if the user changed strategy/order while probing.
	nextRuntime := nextAddr
	if nextAddr == cfg.DNS.RemoteDNS {
		nextRuntime = ""
	}
	constraint := dnsApplyConstraint{
		expectedActive:    activeAddr,
		expectedPreferred: cfg.DNS.RemoteDNS,
		expectedList:      cfg.DNS.RemoteDNSList,
		expectedStrategy:  cfg.DNS.RemoteStrategy,
	}
	if isFastestStrategy && !cfg.DNS.AutoFailover {
		constraint.requireFastest = true
	} else {
		constraint.requireAutoFailover = true
	}
	applied, _, reloadErr := e.applyRuntimeRemoteDNSWithConstraint(nextRuntime, constraint)
	if reloadErr != nil || !applied {
		return
	}

	c := e.Config()
	title := "HS-PRX 远端 DNS 已临时故障转移"
	msg := fmt.Sprintf("远端 DNS %s 异常，已按优先级临时切换至 %s（%d ms），首选恢复后将自动切回", prevProvider, nextProvider, nextMS)
	if isFastestStrategy {
		msg = fmt.Sprintf("远端 DNS %s 异常，已自动选优切换至 %s（%d ms）", prevProvider, nextProvider, nextMS)
	}
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeDNSSwitch,
		Severity: notify.SeverityWarning,
		Title:    title,
		Message:  msg,
	}, c.Alerts)
	e.notifyChange()
}

func (e *Engine) evaluateFastestRemoteDNS(ctx context.Context, force bool) {
	if e.isShuttingDown() || !e.monitor.NetworkState().Online || !e.core.RemoteDNSActive() {
		return
	}
	cfg := e.Config()
	if cfg.DNS.RemoteStrategy != config.DNSStrategyFastest || len(cfg.DNS.RemoteDNSList) <= 1 {
		return
	}
	now := time.Now()
	e.mu.Lock()
	if !force {
		if !e.dnsFastestLastCheckAt.IsZero() && now.Sub(e.dnsFastestLastCheckAt) < dnsAutoFastestInterval {
			e.mu.Unlock()
			return
		}
		if !e.dnsLastSwitchAt.IsZero() && now.Sub(e.dnsLastSwitchAt) < dnsAutoFastestCooldown {
			e.mu.Unlock()
			return
		}
	}
	e.dnsFastestLastCheckAt = now
	activeAddr := e.effectiveRemoteDNSLocked(cfg)
	e.mu.Unlock()

	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return
	}
	servers, err := e.probeRemoteDNSWithProxy(ctx, cfg, proxyURL)
	if err != nil || ctx.Err() != nil {
		return
	}

	var best, current *DNSServerStatus
	for i := range servers {
		s := &servers[i]
		if s.Address == activeAddr {
			current = s
		}
		if s.Status == "healthy" && s.LatencyMS > 0 {
			if best == nil || dnsEffectiveScore(*s) < dnsEffectiveScore(*best) {
				best = s
			}
		}
	}
	if best == nil || best.Address == activeAddr {
		return
	}
	if current != nil && current.Status == "healthy" && current.LatencyMS > 0 {
		if dnsEffectiveScore(*current)-dnsEffectiveScore(*best) < dnsAutoFastestMarginMS {
			return
		}
	}
	nextRuntime := best.Address
	if best.Address == cfg.DNS.RemoteDNS {
		nextRuntime = ""
	}
	applied, _, reloadErr := e.applyRuntimeRemoteDNSWithConstraint(nextRuntime, dnsApplyConstraint{
		expectedActive:    activeAddr,
		expectedPreferred: cfg.DNS.RemoteDNS,
		expectedList:      cfg.DNS.RemoteDNSList,
		expectedStrategy:  config.DNSStrategyFastest,
		requireFastest:    true,
	})
	if reloadErr != nil || !applied {
		return
	}
	c := e.Config()
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeDNSSwitch,
		Severity: notify.SeverityInfo,
		Title:    "HS-PRX 远端 DNS 已自动选优",
		Message:  fmt.Sprintf("已自动切换至当前最快的远端 DNS：%s（%d ms）", best.Provider, best.LatencyMS),
	}, c.Alerts)
	e.notifyChange()
}

func (e *Engine) checkActiveDirectDNS(ctx context.Context) {
	if e.isShuttingDown() {
		return
	}
	if !e.monitor.NetworkState().Online {
		return
	}
	if !e.core.Status().Running {
		return
	}
	cfg := e.Config()
	isFastestStrategy := cfg.DNS.DirectStrategy == config.DNSStrategyFastest
	if (!cfg.DNS.AutoFailover && !isFastestStrategy) || len(cfg.DNS.DirectDNSList) <= 1 {
		return
	}

	e.mu.RLock()
	activeAddr := e.effectiveDirectDNSLocked(cfg)
	inRuntimeFailover := e.runtimeDirectDNS != "" && e.runtimeDirectDNS != cfg.DNS.DirectDNS
	lastSwitchAt := e.directDNSLastSwitchAt
	e.mu.RUnlock()

	// In priority-order mode, periodically verify if preferred DirectDNS recovered and restore it automatically.
	if !isFastestStrategy && inRuntimeFailover && time.Since(lastSwitchAt) >= dnsFailoverRestoreWindow && !isHTTP3DNSAddr(cfg.DNS.DirectDNS) {
		prefGen := e.nextDirectProbeGen()
		if m, prefErr := probeSingleDirectDNSMetrics(ctx, cfg.DNS.DirectDNS, 5*time.Second); prefErr == nil {
			now := time.Now()
			e.mu.Lock()
			e.storeDirectDNSStateLocked(prefGen, DNSServerStatus{
				Address:       cfg.DNS.DirectDNS,
				Provider:      DNSProviderName(cfg.DNS.DirectDNS),
				Active:        false,
				Status:        "healthy",
				LatencyMS:     m.LatencyMS,
				JitterMS:      m.JitterMS,
				ColdMS:        m.ColdMS,
				ConnReused:    m.ConnReused,
				LastCheckedAt: now,
			})
			e.mu.Unlock()
			applied, _, reloadErr := e.applyRuntimeDirectDNSWithConstraint("", dnsApplyConstraint{
				expectedActive:      activeAddr,
				expectedPreferred:   cfg.DNS.DirectDNS,
				expectedStrategy:    cfg.DNS.DirectStrategy,
				requireAutoFailover: true,
			})
			if reloadErr == nil && applied {
				c := e.Config()
				e.notifier.Emit(notify.Event{
					Type:     notify.TypeDNSSwitch,
					Severity: notify.SeverityInfo,
					Title:    "HS-PRX 直连 DNS 已恢复首选",
					Message:  fmt.Sprintf("首选直连 DNS %s 已恢复正常（%d ms），已自动切回", DNSProviderName(c.DNS.DirectDNS), m.LatencyMS),
				}, c.Alerts)
				e.notifyChange()
			}
			return
		}
	}

	if isHTTP3DNSAddr(activeAddr) {
		if isFastestStrategy {
			e.evaluateFastestDirectDNS(ctx, false)
		}
		return
	}
	probeGen := e.nextDirectProbeGen()
	m, err := probeSingleDirectDNSMetrics(ctx, activeAddr, 5*time.Second)
	if err != nil {
		if ctx.Err() != nil || !e.monitor.NetworkState().Online {
			return
		}
		// Quick confirmation retry prevents transient sleep/wake or DHCP "no such host" false alarms.
		if !sleepWithContext(ctx, 300*time.Millisecond) || !e.monitor.NetworkState().Online {
			return
		}
		if retryM, retryErr := probeSingleDirectDNSMetrics(ctx, activeAddr, 4*time.Second); retryErr == nil {
			m, err = retryM, nil
		} else {
			err = retryErr
		}
		if err != nil && (ctx.Err() != nil || !e.monitor.NetworkState().Online) {
			return
		}
	}
	now := time.Now()

	e.mu.Lock()
	if err == nil {
		if e.storeDirectDNSStateLocked(probeGen, DNSServerStatus{
			Address:       activeAddr,
			Provider:      DNSProviderName(activeAddr),
			Active:        true,
			Status:        "healthy",
			LatencyMS:     m.LatencyMS,
			JitterMS:      m.JitterMS,
			ColdMS:        m.ColdMS,
			ConnReused:    m.ConnReused,
			LastCheckedAt: now,
		}) {
			e.directDNSFailStreak = 0
			e.directDNSFailAddr = ""
		}
		e.mu.Unlock()
		e.notifyChange()
		if isFastestStrategy {
			e.evaluateFastestDirectDNS(ctx, false)
		}
		return
	}

	stored := e.storeDirectDNSStateLocked(probeGen, DNSServerStatus{
		Address:       activeAddr,
		Provider:      DNSProviderName(activeAddr),
		Active:        true,
		Status:        "down",
		LatencyMS:     0,
		LastError:     formatDNSErrorZH(err),
		LastCheckedAt: now,
	})
	if !stored {
		e.mu.Unlock()
		return
	}
	if e.directDNSFailAddr != activeAddr {
		e.directDNSFailAddr = activeAddr
		e.directDNSFailStreak = 1
	} else {
		e.directDNSFailStreak++
	}
	streak := e.directDNSFailStreak
	e.mu.Unlock()
	e.notifyChange()

	if streak < 2 || len(cfg.DNS.DirectDNSList) <= 1 {
		return
	}

	servers, probeErr := e.probeDirectDNSList(ctx, cfg)
	if probeErr != nil || ctx.Err() != nil {
		return
	}
	for i := range servers {
		if servers[i].Address == activeAddr && servers[i].Status == "healthy" && servers[i].LatencyMS > 0 {
			e.mu.Lock()
			e.directDNSFailStreak = 0
			e.directDNSFailAddr = ""
			e.mu.Unlock()
			e.notifyChange()
			return
		}
	}

	best := pickFailoverDNS(servers, activeAddr, cfg.DNS.DirectStrategy)
	if best == nil {
		return
	}

	prevProvider := DNSProviderName(activeAddr)
	nextAddr := best.Address
	nextProvider := best.Provider
	nextMS := best.LatencyMS

	nextRuntime := nextAddr
	if nextAddr == cfg.DNS.DirectDNS {
		nextRuntime = ""
	}
	constraint := dnsApplyConstraint{
		expectedActive:    activeAddr,
		expectedPreferred: cfg.DNS.DirectDNS,
		expectedList:      cfg.DNS.DirectDNSList,
		expectedStrategy:  cfg.DNS.DirectStrategy,
	}
	if isFastestStrategy && !cfg.DNS.AutoFailover {
		constraint.requireFastest = true
	} else {
		constraint.requireAutoFailover = true
	}
	applied, _, reloadErr := e.applyRuntimeDirectDNSWithConstraint(nextRuntime, constraint)
	if reloadErr != nil || !applied {
		return
	}

	c := e.Config()
	msg := fmt.Sprintf("直连 DNS %s 异常，已按优先级临时切换至 %s（%d ms），首选恢复后将自动切回", prevProvider, nextProvider, nextMS)
	if isFastestStrategy {
		msg = fmt.Sprintf("直连 DNS %s 异常，已自动选优切换至 %s（%d ms）", prevProvider, nextProvider, nextMS)
	}
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeDNSSwitch,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 直连 DNS 已临时故障转移",
		Message:  msg,
	}, c.Alerts)
	e.notifyChange()
}

func (e *Engine) evaluateFastestDirectDNS(ctx context.Context, force bool) {
	if e.isShuttingDown() || !e.monitor.NetworkState().Online || !e.core.Status().Running {
		return
	}
	cfg := e.Config()
	if cfg.DNS.DirectStrategy != config.DNSStrategyFastest || len(cfg.DNS.DirectDNSList) <= 1 {
		return
	}
	now := time.Now()
	e.mu.Lock()
	if !force {
		if !e.directDNSFastestLastCheckAt.IsZero() && now.Sub(e.directDNSFastestLastCheckAt) < dnsAutoFastestInterval {
			e.mu.Unlock()
			return
		}
		if !e.directDNSLastSwitchAt.IsZero() && now.Sub(e.directDNSLastSwitchAt) < dnsAutoFastestCooldown {
			e.mu.Unlock()
			return
		}
	}
	e.directDNSFastestLastCheckAt = now
	activeAddr := e.effectiveDirectDNSLocked(cfg)
	e.mu.Unlock()

	servers, err := e.probeDirectDNSList(ctx, cfg)
	if err != nil || ctx.Err() != nil {
		return
	}

	var best, current *DNSServerStatus
	for i := range servers {
		s := &servers[i]
		if s.Address == activeAddr {
			current = s
		}
		if s.Status == "healthy" && s.LatencyMS > 0 {
			if best == nil || dnsEffectiveScore(*s) < dnsEffectiveScore(*best) {
				best = s
			}
		}
	}
	if best == nil || best.Address == activeAddr {
		return
	}
	if current != nil && current.Status == "healthy" && current.LatencyMS > 0 {
		if dnsEffectiveScore(*current)-dnsEffectiveScore(*best) < dnsAutoFastestMarginMS {
			return
		}
	}
	nextRuntime := best.Address
	if best.Address == cfg.DNS.DirectDNS {
		nextRuntime = ""
	}
	applied, _, reloadErr := e.applyRuntimeDirectDNSWithConstraint(nextRuntime, dnsApplyConstraint{
		expectedActive:    activeAddr,
		expectedPreferred: cfg.DNS.DirectDNS,
		expectedList:      cfg.DNS.DirectDNSList,
		expectedStrategy:  config.DNSStrategyFastest,
		requireFastest:    true,
	})
	if reloadErr != nil || !applied {
		return
	}
	c := e.Config()
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeDNSSwitch,
		Severity: notify.SeverityInfo,
		Title:    "HS-PRX 直连 DNS 已自动选优",
		Message:  fmt.Sprintf("已自动切换至当前最快的直连 DNS：%s（%d ms）", best.Provider, best.LatencyMS),
	}, c.Alerts)
	e.notifyChange()
}

// ProbeDirectDNS concurrently benchmarks every configured direct DNS server directly from the
// local host network (without proxy) and returns real domestic resolution latencies in ms.
func (e *Engine) ProbeDirectDNS(ctx context.Context) (DNSProbeSummary, error) {
	cfg := e.Config()
	servers, err := e.probeDirectDNSList(ctx, cfg)
	if err != nil {
		return DNSProbeSummary{}, err
	}
	e.mu.RLock()
	activeAddr := e.effectiveDirectDNSLocked(cfg)
	e.mu.RUnlock()
	for i := range servers {
		servers[i].Active = servers[i].Address == activeAddr
	}
	return DNSProbeSummary{
		Active:  activeAddr,
		Servers: servers,
	}, nil
}

// SelectFastestDirectDNS benchmarks all configured direct DNS candidates and activates the fastest
// healthy one (keeping current if within 10ms margin to avoid unnecessary core reloads).
func (e *Engine) SelectFastestDirectDNS(ctx context.Context) (DNSProbeSummary, error) {
	sum, _, err := e.SelectFastestDirectDNSChecked(ctx, 0)
	return sum, err
}

// SelectFastestDirectDNSChecked behaves like SelectFastestDirectDNS and enforces optimistic concurrency
// against both an optional expectedRev (If-Match) and any concurrent DirectDNS mutations during probing.
func (e *Engine) SelectFastestDirectDNSChecked(ctx context.Context, expectedRev uint64) (DNSProbeSummary, uint64, error) {
	e.mu.RLock()
	startCfg := e.cfg.Clone()
	startRev := e.configRev
	startPref := startCfg.DNS.DirectDNS
	startRuntime := e.runtimeDirectDNS
	startActive := e.effectiveDirectDNSLocked(startCfg)
	e.mu.RUnlock()

	if expectedRev > 0 && expectedRev != startRev {
		return DNSProbeSummary{}, startRev, &ConfigConflictError{Expected: expectedRev, Current: startRev}
	}

	servers, err := e.probeDirectDNSList(ctx, startCfg)
	if err != nil {
		return DNSProbeSummary{}, startRev, err
	}
	for i := range servers {
		servers[i].Active = servers[i].Address == startActive
	}
	sum := DNSProbeSummary{
		Active:  startActive,
		Servers: servers,
	}

	var best *DNSServerStatus
	var current *DNSServerStatus
	for i := range sum.Servers {
		s := &sum.Servers[i]
		if s.Address == sum.Active {
			current = s
		}
		if s.Status == "healthy" && s.LatencyMS > 0 {
			if best == nil || dnsEffectiveScore(*s) < dnsEffectiveScore(*best) {
				best = s
			}
		}
	}
	if best == nil {
		return sum, startRev, errors.New("所有候选直连 DNS 均探测失败，请检查本机网络连通性")
	}

	chosen := best
	keptCurrent := false
	if current != nil && current.Status == "healthy" && current.LatencyMS > 0 && best.Address != current.Address {
		if dnsEffectiveScore(*current)-dnsEffectiveScore(*best) < dnsFastestSwitchMarginMS {
			chosen = current
			keptCurrent = true
		}
	}

	if ctx.Err() != nil {
		return sum, startRev, ctx.Err()
	}

	committedRev := startRev
	changed := chosen.Address != startActive || startRuntime != ""
	if changed {
		if chosen.Address != startPref {
			_, rev, err := e.UpdateConfigSmartCheckedRev(ctx, expectedRev, func(c *config.Config) error {
				if c.DNS.DirectDNS != startPref || !containsDNSAddr(c.DNS.DirectDNSList, chosen.Address) {
					return errDNSConfigChanged
				}
				c.DNS.DirectDNS = chosen.Address
				return nil
			}, func(prev, next config.Config) bool { return true })
			if err != nil {
				return sum, rev, err
			}
			committedRev = rev
		} else if startRuntime != "" {
			applied, curRev, err := e.applyRuntimeDirectDNSWithConstraint("", dnsApplyConstraint{
				expectedRev:       expectedRev,
				expectedActive:    startActive,
				expectedPreferred: startPref,
			})
			if err != nil {
				return sum, curRev, err
			}
			committedRev = curRev
			changed = applied
		}
	} else {
		curCfg, curRev := e.ConfigWithRevision()
		if expectedRev > 0 && expectedRev != curRev {
			return sum, curRev, &ConfigConflictError{Expected: expectedRev, Current: curRev}
		}
		if curCfg.DNS.DirectDNS != startPref {
			return sum, curRev, ErrDNSConfigChanged
		}
		committedRev = curRev
	}

	sum.Active = chosen.Address
	sum.Selected = chosen.Address
	sum.FastestAddress = best.Address
	sum.Changed = changed
	sum.KeptCurrent = keptCurrent
	sum.LatencyMS = chosen.LatencyMS
	for i := range sum.Servers {
		sum.Servers[i].Active = sum.Servers[i].Address == chosen.Address
	}
	e.notifyChange()
	return sum, committedRev, nil
}

func (e *Engine) probeDirectDNSList(ctx context.Context, cfg config.Config) ([]DNSServerStatus, error) {
	list := cfg.DNS.DirectDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.DirectDNS}
	}
	batchGen := e.nextDirectProbeGen()
	batchCtx, batchCancel := context.WithTimeout(ctx, 30*time.Second)
	defer batchCancel()

	results := make([]DNSServerStatus, len(list))
	for i, addr := range list {
		results[i] = DNSServerStatus{
			Address:   addr,
			Provider:  DNSProviderName(addr),
			Active:    addr == cfg.DNS.DirectDNS,
			Status:    "down",
			LastError: "批量探测超时",
		}
	}
	sem := make(chan struct{}, dnsProbeConcurrency)
	var wg sync.WaitGroup
	for i, addr := range list {
		wg.Add(1)
		go func(idx int, dnsAddr string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-batchCtx.Done():
				results[idx].LastCheckedAt = time.Now()
				return
			}
			m, err := probeSingleDirectDNSMetrics(batchCtx, dnsAddr, 5*time.Second)
			st := DNSServerStatus{
				Address:       dnsAddr,
				Provider:      DNSProviderName(dnsAddr),
				Active:        dnsAddr == cfg.DNS.DirectDNS,
				LastCheckedAt: time.Now(),
			}
			if err == nil {
				st.Status = "healthy"
				st.LatencyMS = m.LatencyMS
				st.JitterMS = m.JitterMS
				st.EffectiveScoreMS = dnsEffectiveScore(st)
				st.ColdMS = m.ColdMS
				st.ConnReused = m.ConnReused
			} else {
				st.Status = "down"
				st.LastError = formatDNSErrorZH(err)
			}
			results[idx] = st
		}(i, addr)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	e.mu.Lock()
	for _, st := range results {
		e.storeDirectDNSStateLocked(batchGen, st)
	}
	e.mu.Unlock()
	e.notifyChange()
	return results, nil
}

func probeSingleDirectDNSDetailed(ctx context.Context, rawAddr string, timeout time.Duration) (int64, int64, error) {
	m, err := probeSingleDirectDNSMetrics(ctx, rawAddr, timeout)
	return m.LatencyMS, m.JitterMS, err
}

func probeSingleDirectDNSMetrics(ctx context.Context, rawAddr string, timeout time.Duration) (dnsProbeMetrics, error) {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return dnsProbeMetrics{}, errors.New("DNS 地址为空")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	totalBudget := timeout + minDNSDuration(timeout/2, 2500*time.Millisecond)
	reqCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	if strings.EqualFold(s, "local") {
		ms, jit, err := probeLocalSystemDNSDetailed(reqCtx, timeout)
		if err != nil {
			return dnsProbeMetrics{}, err
		}
		return dnsProbeMetrics{LatencyMS: ms, JitterMS: jit}, nil
	}

	const txID uint16 = 0x6B2D
	query := buildDNSQueryPacket(txID, dnsDirectWarmupDomain)

	if addr, err := netip.ParseAddr(s); err == nil {
		return probeDNSUDPDirectMetrics(reqCtx, net.JoinHostPort(addr.String(), "53"), query, txID, dnsDirectWarmProbeDomains)
	}

	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return dnsProbeMetrics{}, fmt.Errorf("DNS 地址无效：%s", rawAddr)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		return probeDoHViaProxyMetrics(reqCtx, s, nil, timeout, query, txID, dnsDirectWarmProbeDomains)
	case "h3":
		// Never spoof HTTP/3 (QUIC/UDP) via TCP/443 HTTPS — return honest unsupported error instead.
		return dnsProbeMetrics{}, errDNSHTTP3ProbeUnsupported
	case "tls":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "853"
		}
		return probeDNSTCPViaProxyMetrics(reqCtx, net.JoinHostPort(host, port), host, true, nil, timeout, query, txID, dnsDirectWarmProbeDomains)
	case "udp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSUDPDirectMetrics(reqCtx, net.JoinHostPort(host, port), query, txID, dnsDirectWarmProbeDomains)
	case "tcp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSTCPViaProxyMetrics(reqCtx, net.JoinHostPort(host, port), "", false, nil, timeout, query, txID, dnsDirectWarmProbeDomains)
	default:
		return dnsProbeMetrics{}, fmt.Errorf("不支持的直连 DNS 协议：%s", scheme)
	}
}

func minDNSDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func lookupLocalSystemDomain(ctx context.Context, dom string) (int64, error) {
	t0 := time.Now()
	// Prefer IPv4 lookup first so broken/flaky local IPv6 DNS does not stall or trigger false
	// "no such host" errors; fall back to dual-stack LookupIPAddr for IPv6-only hosts.
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", dom)
	if err != nil || len(ips) == 0 {
		if ctx.Err() != nil {
			if err != nil {
				return 0, err
			}
			return 0, ctx.Err()
		}
		addrs, fbErr := net.DefaultResolver.LookupIPAddr(ctx, dom)
		if fbErr != nil {
			if err != nil {
				return 0, err
			}
			return 0, fbErr
		}
		if len(addrs) == 0 {
			return 0, errors.New("系统 DNS 返回空记录")
		}
	}
	ms := time.Since(t0).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms, nil
}

func probeLocalSystemDNSDetailed(ctx context.Context, timeout time.Duration) (int64, int64, error) {
	domains := dnsLocalSystemProbeDomains
	samples := make([]int64, 0, len(domains))
	var lastErr error
	for _, dom := range domains {
		rem := dnsRemainingBudget(ctx, timeout)
		if rem < 250*time.Millisecond {
			break
		}
		stepT := 2500 * time.Millisecond
		if rem < stepT {
			stepT = rem
		}
		stepCtx, cancel := context.WithTimeout(ctx, stepT)
		ms, err := lookupLocalSystemDomain(stepCtx, dom)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		samples = append(samples, ms)
	}
	// If all 3 lookups failed transiently (e.g. macOS mDNSResponder blip / DHCP renew), perform
	// one brief confirmation retry before reporting local system DNS down.
	if len(samples) == 0 && ctx.Err() == nil && dnsRemainingBudget(ctx, timeout) >= 600*time.Millisecond {
		if sleepWithContext(ctx, 250*time.Millisecond) {
			stepT := minDNSDuration(dnsRemainingBudget(ctx, timeout), 2*time.Second)
			if stepT >= 250*time.Millisecond {
				stepCtx, cancel := context.WithTimeout(ctx, stepT)
				ms, err := lookupLocalSystemDomain(stepCtx, domains[0])
				cancel()
				if err == nil {
					samples = append(samples, ms)
				} else {
					lastErr = err
				}
			}
		}
	}
	if len(samples) == 0 {
		if lastErr != nil {
			return 0, 0, lastErr
		}
		return 0, 0, errors.New("系统默认 DNS 解析超时")
	}
	med, jit := summarizeDNSSamples(samples)
	return med, jit, nil
}

// ProbeRemoteDNS concurrently benchmarks every configured remote DNS server through the
// active AnyTLS proxy and returns real resolution latencies in milliseconds.
func (e *Engine) ProbeRemoteDNS(ctx context.Context) (DNSProbeSummary, error) {
	cfg := e.Config()
	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return DNSProbeSummary{}, errors.New("当前没有在线的代理节点，无法经代理测试远端 DNS")
	}
	servers, err := e.probeRemoteDNSWithProxy(ctx, cfg, proxyURL)
	if err != nil {
		return DNSProbeSummary{}, err
	}
	e.mu.RLock()
	activeAddr := e.effectiveRemoteDNSLocked(cfg)
	e.mu.RUnlock()
	for i := range servers {
		servers[i].Active = servers[i].Address == activeAddr
	}
	return DNSProbeSummary{
		Active:  activeAddr,
		Servers: servers,
	}, nil
}

func dnsEffectiveScore(s DNSServerStatus) int64 {
	if s.LatencyMS <= 0 {
		return 0
	}
	penalty := s.JitterMS / 4
	if penalty > 20 {
		penalty = 20
	}
	return s.LatencyMS + penalty
}

// SelectFastestRemoteDNS benchmarks all configured remote DNS vendors via the active proxy and
// activates the fastest healthy provider automatically, avoiding unnecessary reloads when the
// current healthy provider is already within the margin of the fastest candidate.
func (e *Engine) SelectFastestRemoteDNS(ctx context.Context) (DNSProbeSummary, error) {
	sum, _, err := e.SelectFastestRemoteDNSChecked(ctx, 0)
	return sum, err
}

// SelectFastestRemoteDNSChecked behaves like SelectFastestRemoteDNS and enforces optimistic concurrency
// against both an optional expectedRev (If-Match) and any concurrent RemoteDNS mutations during probing.
func (e *Engine) SelectFastestRemoteDNSChecked(ctx context.Context, expectedRev uint64) (DNSProbeSummary, uint64, error) {
	e.mu.RLock()
	startCfg := e.cfg.Clone()
	startRev := e.configRev
	startPref := startCfg.DNS.RemoteDNS
	startRuntime := e.runtimeRemoteDNS
	startActive := e.effectiveRemoteDNSLocked(startCfg)
	e.mu.RUnlock()

	if expectedRev > 0 && expectedRev != startRev {
		return DNSProbeSummary{}, startRev, &ConfigConflictError{Expected: expectedRev, Current: startRev}
	}

	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return DNSProbeSummary{}, startRev, errors.New("当前没有在线的代理节点，无法经代理测试远端 DNS")
	}
	servers, err := e.probeRemoteDNSWithProxy(ctx, startCfg, proxyURL)
	if err != nil {
		return DNSProbeSummary{}, startRev, err
	}
	for i := range servers {
		servers[i].Active = servers[i].Address == startActive
	}
	sum := DNSProbeSummary{
		Active:  startActive,
		Servers: servers,
	}

	var best *DNSServerStatus
	var current *DNSServerStatus
	for i := range sum.Servers {
		s := &sum.Servers[i]
		if s.Address == sum.Active {
			current = s
		}
		if s.Status == "healthy" && s.LatencyMS > 0 {
			if best == nil || dnsEffectiveScore(*s) < dnsEffectiveScore(*best) {
				best = s
			}
		}
	}
	if best == nil {
		return sum, startRev, errors.New("所有候选远端加密 DNS 均探测失败，请检查代理节点或网络连通性")
	}

	// Keep the active DNS when it is still healthy and effectively tied (< 10ms difference),
	// preventing needless sing-box core reloads over noise.
	chosen := best
	keptCurrent := false
	if current != nil && current.Status == "healthy" && current.LatencyMS > 0 && best.Address != current.Address {
		if dnsEffectiveScore(*current)-dnsEffectiveScore(*best) < dnsFastestSwitchMarginMS {
			chosen = current
			keptCurrent = true
		}
	}

	if ctx.Err() != nil {
		return sum, startRev, ctx.Err()
	}

	committedRev := startRev
	changed := chosen.Address != startActive || startRuntime != ""
	if changed {
		if chosen.Address != startPref {
			_, rev, err := e.UpdateConfigSmartCheckedRev(ctx, expectedRev, func(c *config.Config) error {
				if c.DNS.RemoteDNS != startPref || !containsDNSAddr(c.DNS.RemoteDNSList, chosen.Address) {
					return errDNSConfigChanged
				}
				c.DNS.RemoteDNS = chosen.Address
				return nil
			}, func(prev, next config.Config) bool { return true })
			if err != nil {
				return sum, rev, err
			}
			committedRev = rev
		} else if startRuntime != "" {
			// Primary DNS recovered and won fastest selection: clear runtime failover & reload back cleanly.
			applied, curRev, err := e.applyRuntimeRemoteDNSWithConstraint("", dnsApplyConstraint{
				expectedRev:       expectedRev,
				expectedActive:    startActive,
				expectedPreferred: startPref,
			})
			if err != nil {
				return sum, curRev, err
			}
			committedRev = curRev
			changed = applied
		}
	} else {
		curCfg, curRev := e.ConfigWithRevision()
		if expectedRev > 0 && expectedRev != curRev {
			return sum, curRev, &ConfigConflictError{Expected: expectedRev, Current: curRev}
		}
		if curCfg.DNS.RemoteDNS != startPref {
			return sum, curRev, ErrDNSConfigChanged
		}
		committedRev = curRev
	}

	sum.Active = chosen.Address
	sum.Selected = chosen.Address
	sum.FastestAddress = best.Address
	sum.Changed = changed
	sum.KeptCurrent = keptCurrent
	sum.LatencyMS = chosen.LatencyMS
	for i := range sum.Servers {
		sum.Servers[i].Active = sum.Servers[i].Address == chosen.Address
	}
	e.notifyChange()
	return sum, committedRev, nil
}

func containsDNSAddr(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func (e *Engine) probeRemoteDNSWithProxy(ctx context.Context, cfg config.Config, proxyURL *url.URL) ([]DNSServerStatus, error) {
	list := cfg.DNS.RemoteDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.RemoteDNS}
	}
	batchGen := e.nextRemoteProbeGen()
	batchCtx, batchCancel := context.WithTimeout(ctx, 45*time.Second)
	defer batchCancel()

	results := make([]DNSServerStatus, len(list))
	for i, addr := range list {
		results[i] = DNSServerStatus{
			Address:   addr,
			Provider:  DNSProviderName(addr),
			Active:    addr == cfg.DNS.RemoteDNS,
			Status:    "down",
			LastError: "批量探测超时",
		}
	}
	sem := make(chan struct{}, dnsProbeConcurrency)
	var wg sync.WaitGroup
	for i, addr := range list {
		wg.Add(1)
		go func(idx int, dnsAddr string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-batchCtx.Done():
				results[idx].LastCheckedAt = time.Now()
				return
			}
			m, err := probeSingleRemoteDNSMetrics(batchCtx, dnsAddr, proxyURL, 6*time.Second)
			st := DNSServerStatus{
				Address:       dnsAddr,
				Provider:      DNSProviderName(dnsAddr),
				Active:        dnsAddr == cfg.DNS.RemoteDNS,
				LastCheckedAt: time.Now(),
			}
			if err == nil {
				st.Status = "healthy"
				st.LatencyMS = m.LatencyMS
				st.JitterMS = m.JitterMS
				st.EffectiveScoreMS = dnsEffectiveScore(st)
				st.ColdMS = m.ColdMS
				st.ConnReused = m.ConnReused
			} else {
				st.Status = "down"
				st.LastError = formatDNSErrorZH(err)
			}
			results[idx] = st
		}(i, addr)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	e.mu.Lock()
	for _, st := range results {
		e.storeRemoteDNSStateLocked(batchGen, st)
	}
	e.mu.Unlock()
	e.notifyChange()
	return results, nil
}

// buildDNSQueryPacket constructs a minimal RFC 1035 standard A-record query packet (zero dependencies).
func buildDNSQueryPacket(txID uint16, domain string) []byte {
	var buf bytes.Buffer
	// 12-byte DNS header: ID, flags=0x0100 (RD=1), QDCOUNT=1, ANCOUNT=0, NSCOUNT=0, ARCOUNT=0
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[0:2], txID)
	binary.BigEndian.PutUint16(hdr[2:4], 0x0100)
	binary.BigEndian.PutUint16(hdr[4:6], 1)
	buf.Write(hdr[:])

	for _, label := range strings.Split(strings.Trim(domain, "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0) // Root terminator
	// QTYPE = A (1), QCLASS = IN (1)
	buf.Write([]byte{0x00, 0x01, 0x00, 0x01})
	return buf.Bytes()
}

func skipDNSName(pkt []byte, off int) (int, error) {
	if off < 0 || off >= len(pkt) {
		return 0, errors.New("DNS 域名偏移越界")
	}
	jumped := false
	nextOff := off
	for hops := 0; hops < 64; hops++ {
		if off >= len(pkt) {
			return 0, errors.New("DNS 域名报文截断")
		}
		b := pkt[off]
		if b == 0 {
			if !jumped {
				nextOff = off + 1
			}
			return nextOff, nil
		}
		if b&0xC0 == 0xC0 {
			if off+1 >= len(pkt) {
				return 0, errors.New("DNS 压缩指针截断")
			}
			ptr := int(b&0x3F)<<8 | int(pkt[off+1])
			if ptr >= len(pkt) {
				return 0, errors.New("DNS 压缩指针越界")
			}
			if !jumped {
				nextOff = off + 2
				jumped = true
			}
			off = ptr
			continue
		}
		if b&0xC0 != 0 {
			return 0, errors.New("DNS 标签格式非法")
		}
		off += 1 + int(b)
		if off > len(pkt) {
			return 0, errors.New("DNS 标签长度越界")
		}
	}
	return 0, errors.New("DNS 压缩指针循环")
}

func validateDNSResponsePacket(resp []byte, expectedTxID uint16) error {
	if len(resp) < 12 {
		return errors.New("DNS 响应报文长度不足")
	}
	gotID := binary.BigEndian.Uint16(resp[0:2])
	if gotID != expectedTxID {
		return errors.New("DNS 事务 ID 不匹配")
	}
	flags := binary.BigEndian.Uint16(resp[2:4])
	if flags&0x8000 == 0 {
		return errors.New("非有效 DNS 响应标志")
	}
	if flags&0x0200 != 0 {
		return errors.New("DNS 响应被截断（TC=1）")
	}
	rcode := flags & 0x000F
	if rcode != 0 {
		return fmt.Errorf("DNS 返回错误码 RCODE=%d", rcode)
	}
	qdCount := int(binary.BigEndian.Uint16(resp[4:6]))
	if qdCount == 0 {
		return errors.New("DNS 响应缺少问题区")
	}
	anCount := int(binary.BigEndian.Uint16(resp[6:8]))
	if anCount == 0 {
		return errors.New("DNS 响应无有效解析记录")
	}
	off := 12
	for i := 0; i < qdCount; i++ {
		next, err := skipDNSName(resp, off)
		if err != nil {
			return err
		}
		if next+4 > len(resp) {
			return errors.New("DNS 问题区截断")
		}
		off = next + 4
	}
	validAnswers := 0
	for i := 0; i < anCount; i++ {
		next, err := skipDNSName(resp, off)
		if err != nil {
			return err
		}
		if next+10 > len(resp) {
			return errors.New("DNS 回答区头截断")
		}
		rrType := binary.BigEndian.Uint16(resp[next : next+2])
		rdLen := int(binary.BigEndian.Uint16(resp[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdLen > len(resp) {
			return errors.New("DNS 回答区数据截断")
		}
		switch rrType {
		case 1: // A
			if rdLen == 4 {
				validAnswers++
			}
		case 28: // AAAA
			if rdLen == 16 {
				validAnswers++
			}
		case 5: // CNAME
			if rdLen > 0 {
				if _, err := skipDNSName(resp, rdataStart); err == nil {
					validAnswers++
				}
			}
		}
		off = rdataStart + rdLen
	}
	if validAnswers == 0 {
		return errors.New("DNS 响应未包含有效的 A/AAAA/CNAME 记录")
	}
	return nil
}

// DNSCacheStatus returns current DNS cache configuration, flush metadata, recent manual queries,
// and curated presets. Real-time enumeration of sing-box's internal memory cache is honestly marked
// unsupported by the upstream Clash API rather than faking counts.
func (e *Engine) DNSCacheStatus() DNSCacheStatus {
	cfg := e.Config()
	e.mu.RLock()
	activeRemote := e.effectiveRemoteDNSLocked(cfg)
	runtimeFailover := e.runtimeRemoteDNS != "" && e.runtimeRemoteDNS != cfg.DNS.RemoteDNS
	activeDirect := e.effectiveDirectDNSLocked(cfg)
	directRuntimeFailover := e.runtimeDirectDNS != "" && e.runtimeDirectDNS != cfg.DNS.DirectDNS
	lastFlush := e.dnsLastFlushAt
	flushCount := e.dnsFlushCount
	recent := make([]DNSCacheQueryRecord, len(e.dnsRecentQueries))
	copy(recent, e.dnsRecentQueries)
	e.mu.RUnlock()

	scopeNote := "当前为极速直交模式：常规代理域名直接交由远端节点解析，本机缓存仅记录国内/直连、白名单、节点引导、劫持 DNS 及手动测试记录。"
	if cfg.Routing.FinalAction == config.FinalActionDirect {
		scopeNote = "当前未命中流量兜底为本地直连：未收录域名由直连 DNS 解析，已知海外/Google/黑名单由远端解析，本机缓存加速本地直连与测试查询。"
	} else if cfg.DNS.SplitMode == config.DNSSplitCNWhitelist {
		scopeNote = "当前为国内 IP 白名单加速模式：未知域名并行评估国内/远端解析，本机缓存覆盖国内/直连、白名单、未知域名与劫持 DNS。"
	} else if cfg.DNS.SplitMode == config.DNSSplitStrict {
		scopeNote = "当前为严防泄露复查模式：未知域名经远端确认后按国内 IP 列表复查，本机缓存覆盖国内/直连、未知域名与劫持 DNS。"
	} else if cfg.DNS.ResolveForIPRules {
		scopeNote = "当前已开启 IP 规则前主动解析：本机缓存覆盖直连、未提前命中域名规则的连接与劫持 DNS。"
	}

	activeDirectBackup := ""
	if cfg.DNS.AutoFailover {
		viewCfg := cfg.Clone()
		if directRuntimeFailover {
			applyDirectRuntimeView(&viewCfg, activeDirect)
		}
		primaryTrim := strings.TrimSpace(viewCfg.DNS.DirectDNS)
		for _, cand := range viewCfg.DNS.DirectDNSList {
			cTrim := strings.TrimSpace(cand)
			if cTrim != "" && cTrim != primaryTrim {
				activeDirectBackup = cTrim
				break
			}
		}
	}

	return DNSCacheStatus{
		Capacity:              cfg.DNS.CacheCapacity,
		OptimisticCache:       cfg.DNS.OptimisticCache,
		SplitMode:             cfg.DNS.SplitMode,
		ResolveForIPRules:     cfg.DNS.ResolveForIPRules,
		HijackDNS:             cfg.DNS.HijackDNS,
		ActiveRemoteDNS:       activeRemote,
		PreferredRemoteDNS:    cfg.DNS.RemoteDNS,
		RemoteStrategy:        cfg.DNS.RemoteStrategy,
		RuntimeFailover:       runtimeFailover,
		ActiveDirectDNS:       activeDirect,
		PreferredDirectDNS:    cfg.DNS.DirectDNS,
		DirectStrategy:        cfg.DNS.DirectStrategy,
		ActiveDirectBackupDNS: activeDirectBackup,
		DirectRuntimeFailover: directRuntimeFailover,
		EnumerationSupported:  false,
		EnumerationNote:       "当前内置内核（sing-box Clash API）支持免重启一键清空与手动域名测试，暂不提供内存全量缓存条数与条目枚举接口；下方展示你在本界面执行过的手动解析记录。",
		CacheScopeNote:        scopeNote,
		LastFlushedAt:         lastFlush,
		FlushCount:            flushCount,
		RecentQueries:         recent,
		Presets:               config.DefaultDNSPresets(),
	}
}

// FlushDNSCache clears sing-box's live DNS cache via Clash API POST /cache/dns/flush without restarting core.
func (e *Engine) FlushDNSCache(ctx context.Context) (DNSCacheStatus, error) {
	if err := e.core.FlushDNSCache(ctx); err != nil {
		return e.DNSCacheStatus(), err
	}
	e.mu.Lock()
	e.dnsLastFlushAt = time.Now()
	e.dnsFlushCount++
	e.mu.Unlock()
	e.notifyChange()
	return e.DNSCacheStatus(), nil
}

// QueryDNS runs a live DNS query through sing-box's Clash API GET /dns/query and records the result.
func (e *Engine) QueryDNS(ctx context.Context, rawDomain, rawType string) (DNSCacheQueryRecord, error) {
	dom, err := config.NormalizeHostDomain(rawDomain)
	if err != nil {
		return DNSCacheQueryRecord{}, err
	}
	qtype := strings.ToUpper(strings.TrimSpace(rawType))
	if qtype == "" {
		qtype = "A"
	}
	switch qtype {
	case "A", "AAAA", "CNAME", "TXT", "MX", "HTTPS", "NS", "SRV":
	default:
		return DNSCacheQueryRecord{}, fmt.Errorf("不支持的 DNS 查询类型 %q", rawType)
	}

	// Prevent manual DNS queries from leaking to local direct DNS when no bound proxy endpoint exists
	// (custom hosts entries remain queryable locally).
	cfg := e.Config()
	if _, isCustomHost := config.LookupCustomHost(cfg.DNS.Hosts, dom); !isCustomHost {
		hasBoundEP := false
		for _, ep := range cfg.Endpoints {
			if ep.Enabled && len(cfg.EffectiveEndpointNodeIDs(ep)) > 0 {
				hasBoundEP = true
				break
			}
		}
		if !hasBoundEP {
			return DNSCacheQueryRecord{}, errors.New("当前没有已绑定节点的启用代理端口，为防止直连 DNS 泄露已拒绝测试外部域名解析")
		}
	}

	start := time.Now()
	res, qErr := e.core.QueryDNS(ctx, dom, qtype)
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	rec := DNSCacheQueryRecord{
		Domain:    dom,
		Type:      qtype,
		Status:    res.Status,
		Answers:   res.Answer,
		LatencyMS: ms,
		QueriedAt: time.Now(),
	}
	if qErr != nil {
		rec.Error = qErr.Error()
	}

	e.mu.Lock()
	e.dnsRecentQueries = append([]DNSCacheQueryRecord{rec}, e.dnsRecentQueries...)
	if len(e.dnsRecentQueries) > maxRecentDNSQueries {
		e.dnsRecentQueries = e.dnsRecentQueries[:maxRecentDNSQueries]
	}
	e.mu.Unlock()
	e.notifyChange()
	return rec, qErr
}

func probeSingleRemoteDNS(ctx context.Context, rawAddr string, proxyURL *url.URL, timeout time.Duration) (int64, error) {
	m, err := probeSingleRemoteDNSMetrics(ctx, rawAddr, proxyURL, timeout)
	return m.LatencyMS, err
}

func probeSingleRemoteDNSDetailed(ctx context.Context, rawAddr string, proxyURL *url.URL, timeout time.Duration) (int64, int64, error) {
	m, err := probeSingleRemoteDNSMetrics(ctx, rawAddr, proxyURL, timeout)
	return m.LatencyMS, m.JitterMS, err
}

func probeSingleRemoteDNSMetrics(ctx context.Context, rawAddr string, proxyURL *url.URL, timeout time.Duration) (dnsProbeMetrics, error) {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return dnsProbeMetrics{}, errors.New("DNS 地址为空")
	}
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	totalBudget := timeout + minDNSDuration(timeout/2, 2500*time.Millisecond)
	reqCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	const txID uint16 = 0x5A3C
	query := buildDNSQueryPacket(txID, dnsRemoteWarmupDomain)

	// Literal IP -> compiled as UDP/53 over AnyTLS, so probe via real SOCKS5 UDP ASSOCIATE through the mixed probe inbound.
	if addr, err := netip.ParseAddr(s); err == nil {
		return probeDNSUDPViaProxyMetrics(reqCtx, net.JoinHostPort(addr.String(), "53"), proxyURL, query, txID)
	}

	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return dnsProbeMetrics{}, fmt.Errorf("DNS 地址无效：%s", rawAddr)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		return probeDoHViaProxyMetrics(reqCtx, s, proxyURL, timeout, query, txID, dnsWarmProbeDomains)
	case "h3":
		// Never spoof HTTP/3 (QUIC/UDP) via TCP/443 HTTPS — return honest unsupported error instead.
		return dnsProbeMetrics{}, errDNSHTTP3ProbeUnsupported
	case "tls":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "853"
		}
		return probeDNSTCPViaProxyMetrics(reqCtx, net.JoinHostPort(host, port), host, true, proxyURL, timeout, query, txID, dnsWarmProbeDomains)
	case "udp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSUDPViaProxyMetrics(reqCtx, net.JoinHostPort(host, port), proxyURL, query, txID)
	case "tcp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSTCPViaProxyMetrics(reqCtx, net.JoinHostPort(host, port), "", false, proxyURL, timeout, query, txID, dnsWarmProbeDomains)
	default:
		return dnsProbeMetrics{}, fmt.Errorf("不支持的远程 DNS 协议：%s", scheme)
	}
}

// probeDNSUDPViaProxyDetailed measures real UDP/53 DNS latency through sing-box's loopback mixed
// probe inbound via RFC 1928 SOCKS5 UDP ASSOCIATE (so UDP-blocked upstream nodes are accurately detected).
func probeDNSUDPViaProxyDetailed(ctx context.Context, targetAddr string, proxyURL *url.URL, query []byte, txID uint16) (int64, int64, error) {
	m, err := probeDNSUDPViaProxyMetrics(ctx, targetAddr, proxyURL, query, txID)
	return m.LatencyMS, m.JitterMS, err
}

func probeDNSUDPViaProxyMetrics(ctx context.Context, targetAddr string, proxyURL *url.URL, query []byte, txID uint16) (dnsProbeMetrics, error) {
	if proxyURL == nil || proxyURL.Host == "" {
		// Direct UDP fallback for unit tests without a proxy.
		return probeDNSUDPDirectMetrics(ctx, targetAddr, query, txID, dnsWarmProbeDomains)
	}
	dialer := &net.Dialer{Timeout: dnsRemainingBudget(ctx, 5*time.Second)}
	ctrl, err := dialer.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return dnsProbeMetrics{}, fmt.Errorf("连接内部探针代理失败：%w", err)
	}
	defer ctrl.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = ctrl.SetDeadline(dl)
	} else {
		_ = ctrl.SetDeadline(time.Now().Add(6 * time.Second))
	}

	// RFC 1928 greeting (no-auth or username/password).
	user := ""
	pass := ""
	hasAuth := false
	if proxyURL.User != nil {
		user = proxyURL.User.Username()
		pass, _ = proxyURL.User.Password()
		hasAuth = user != "" || pass != ""
	}
	if hasAuth {
		if _, err := ctrl.Write([]byte{0x05, 0x01, 0x02}); err != nil {
			return dnsProbeMetrics{}, err
		}
	} else {
		if _, err := ctrl.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return dnsProbeMetrics{}, err
		}
	}
	var mResp [2]byte
	if _, err := io.ReadFull(ctrl, mResp[:]); err != nil {
		return dnsProbeMetrics{}, err
	}
	if mResp[0] != 0x05 || (hasAuth && mResp[1] != 0x02) || (!hasAuth && mResp[1] != 0x00) {
		return dnsProbeMetrics{}, fmt.Errorf("SOCKS5 认证协商失败（method=%d）", mResp[1])
	}
	if hasAuth {
		auth := make([]byte, 0, 3+len(user)+len(pass))
		auth = append(auth, 0x01, byte(len(user)))
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := ctrl.Write(auth); err != nil {
			return dnsProbeMetrics{}, err
		}
		var aResp [2]byte
		if _, err := io.ReadFull(ctrl, aResp[:]); err != nil {
			return dnsProbeMetrics{}, err
		}
		if aResp[1] != 0x00 {
			return dnsProbeMetrics{}, fmt.Errorf("SOCKS5 认证被拒绝（status=%d）", aResp[1])
		}
	}

	// CMD=0x03 UDP ASSOCIATE with 0.0.0.0:0.
	if _, err := ctrl.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return dnsProbeMetrics{}, err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(ctrl, hdr[:]); err != nil {
		return dnsProbeMetrics{}, err
	}
	if hdr[0] != 0x05 || hdr[1] != 0x00 {
		return dnsProbeMetrics{}, fmt.Errorf("SOCKS5 UDP ASSOCIATE 失败（rep=%d）", hdr[1])
	}
	var relayIP net.IP
	switch hdr[3] {
	case 0x01:
		var ipb [4]byte
		if _, err := io.ReadFull(ctrl, ipb[:]); err != nil {
			return dnsProbeMetrics{}, err
		}
		relayIP = net.IP(ipb[:])
	case 0x04:
		var ipb [16]byte
		if _, err := io.ReadFull(ctrl, ipb[:]); err != nil {
			return dnsProbeMetrics{}, err
		}
		relayIP = net.IP(ipb[:])
	case 0x03:
		var lb [1]byte
		if _, err := io.ReadFull(ctrl, lb[:]); err != nil {
			return dnsProbeMetrics{}, err
		}
		dom := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(ctrl, dom); err != nil {
			return dnsProbeMetrics{}, err
		}
		relayIP = net.ParseIP(string(dom))
	default:
		return dnsProbeMetrics{}, fmt.Errorf("SOCKS5 UDP ASSOCIATE 未知地址类型：%d", hdr[3])
	}
	var portb [2]byte
	if _, err := io.ReadFull(ctrl, portb[:]); err != nil {
		return dnsProbeMetrics{}, err
	}
	relayPort := int(binary.BigEndian.Uint16(portb[:]))
	if relayIP == nil || relayIP.IsUnspecified() {
		proxyHost, _, _ := net.SplitHostPort(proxyURL.Host)
		relayIP = net.ParseIP(proxyHost)
		if relayIP == nil {
			relayIP = net.ParseIP("127.0.0.1")
		}
	}
	if ip4 := relayIP.To4(); ip4 != nil {
		relayIP = ip4
	}
	udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: relayIP, Port: relayPort})
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	defer udpConn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = udpConn.SetDeadline(time.Now()) })
	defer stopCancel()

	dstHost, dstPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	dstPortNum, err := net.LookupPort("udp", dstPortStr)
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	buildSocksUDP := func(payload []byte) []byte {
		pkt := make([]byte, 0, 10+len(dstHost)+len(payload))
		pkt = append(pkt, 0x00, 0x00, 0x00) // RSV, FRAG=0
		if ip := net.ParseIP(dstHost); ip != nil {
			if ip4 := ip.To4(); ip4 != nil {
				pkt = append(pkt, 0x01)
				pkt = append(pkt, ip4...)
			} else {
				pkt = append(pkt, 0x04)
				pkt = append(pkt, ip.To16()...)
			}
		} else {
			pkt = append(pkt, 0x03, byte(len(dstHost)))
			pkt = append(pkt, dstHost...)
		}
		pkt = append(pkt, byte(dstPortNum>>8), byte(dstPortNum&0xff))
		pkt = append(pkt, payload...)
		return pkt
	}
	unwrapSocksUDP := func(pkt []byte) ([]byte, error) {
		if len(pkt) < 10 {
			return nil, errors.New("SOCKS5 UDP 响应包过短")
		}
		if pkt[2] != 0 {
			return nil, errors.New("不支持分片 SOCKS5 UDP 响应")
		}
		off := 4
		switch pkt[3] {
		case 0x01:
			off += 4
		case 0x04:
			off += 16
		case 0x03:
			if off >= len(pkt) {
				return nil, errors.New("SOCKS5 UDP 域名头截断")
			}
			off += 1 + int(pkt[off])
		default:
			return nil, fmt.Errorf("未知 SOCKS5 UDP ATYP=%d", pkt[3])
		}
		off += 2
		if off > len(pkt) {
			return nil, errors.New("SOCKS5 UDP 响应头截断")
		}
		return pkt[off:], nil
	}

	sendOne := func(q []byte, expectedTx uint16) (int64, error) {
		if dl, ok := ctx.Deadline(); ok {
			_ = udpConn.SetDeadline(dl)
		} else {
			_ = udpConn.SetDeadline(time.Now().Add(4 * time.Second))
		}
		t0 := time.Now()
		if _, err := udpConn.Write(buildSocksUDP(q)); err != nil {
			return 0, err
		}
		buf := make([]byte, 2048)
		n, err := udpConn.Read(buf)
		if err != nil {
			return 0, err
		}
		dnsResp, err := unwrapSocksUDP(buf[:n])
		if err != nil {
			return 0, err
		}
		if err := validateDNSResponsePacket(dnsResp, expectedTx); err != nil {
			return 0, err
		}
		ms := time.Since(t0).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}

	warmMS, err := sendOne(query, txID)
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	samples := make([]int64, 0, 3)
	for i, domain := range dnsWarmProbeDomains {
		if dnsRemainingBudget(ctx, 2*time.Second) < 400*time.Millisecond {
			break
		}
		if i == 2 && len(samples) == 2 {
			diff := samples[0] - samples[1]
			if diff < 0 {
				diff = -diff
			}
			base := samples[0]
			if samples[1] < base {
				base = samples[1]
			}
			threshold := int64(15)
			if base/4 > threshold {
				threshold = base / 4
			}
			if diff <= threshold {
				break
			}
		}
		nextTx := txID + uint16(i+1)
		q := buildDNSQueryPacket(nextTx, domain)
		ms, qErr := sendOne(q, nextTx)
		if qErr != nil {
			if len(samples) > 0 && ctx.Err() == nil {
				break
			}
			return dnsProbeMetrics{}, qErr
		}
		samples = append(samples, ms)
	}
	if len(samples) == 0 {
		return dnsProbeMetrics{LatencyMS: warmMS, ColdMS: warmMS}, nil
	}
	med, jit := summarizeDNSSamples(samples)
	return dnsProbeMetrics{LatencyMS: med, JitterMS: jit, ColdMS: warmMS}, nil
}

func probeDNSUDPDirectDetailed(ctx context.Context, targetAddr string, query []byte, txID uint16) (int64, int64, error) {
	m, err := probeDNSUDPDirectMetrics(ctx, targetAddr, query, txID, dnsWarmProbeDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDNSUDPDirectWithDomains(ctx context.Context, targetAddr string, query []byte, txID uint16, warmDomains []string) (int64, int64, error) {
	m, err := probeDNSUDPDirectMetrics(ctx, targetAddr, query, txID, warmDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDNSUDPDirectMetrics(ctx context.Context, targetAddr string, query []byte, txID uint16, warmDomains []string) (dnsProbeMetrics, error) {
	if len(warmDomains) == 0 {
		warmDomains = dnsWarmProbeDomains
	}
	dialer := &net.Dialer{Timeout: dnsRemainingBudget(ctx, 4*time.Second), FallbackDelay: 100 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "udp", targetAddr)
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stopCancel()
	sendOne := func(q []byte, expectedTx uint16) (int64, error) {
		if dl, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(dl)
		} else {
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		}
		t0 := time.Now()
		if _, err := conn.Write(q); err != nil {
			return 0, err
		}
		buf := make([]byte, 2048)
		n, err := conn.Read(buf)
		if err != nil {
			return 0, err
		}
		if err := validateDNSResponsePacket(buf[:n], expectedTx); err != nil {
			return 0, err
		}
		ms := time.Since(t0).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}
	warmMS, err := sendOne(query, txID)
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	samples := make([]int64, 0, 3)
	for i, domain := range warmDomains {
		if dnsRemainingBudget(ctx, 2*time.Second) < 400*time.Millisecond {
			break
		}
		if i == 2 && len(samples) == 2 {
			diff := samples[0] - samples[1]
			if diff < 0 {
				diff = -diff
			}
			base := samples[0]
			if samples[1] < base {
				base = samples[1]
			}
			threshold := int64(15)
			if base/4 > threshold {
				threshold = base / 4
			}
			if diff <= threshold {
				break
			}
		}
		nextTx := txID + uint16(i+1)
		q := buildDNSQueryPacket(nextTx, domain)
		ms, qErr := sendOne(q, nextTx)
		if qErr != nil {
			if len(samples) > 0 && ctx.Err() == nil {
				break
			}
			return dnsProbeMetrics{}, qErr
		}
		samples = append(samples, ms)
	}
	if len(samples) == 0 {
		return dnsProbeMetrics{LatencyMS: warmMS, ColdMS: warmMS}, nil
	}
	med, jit := summarizeDNSSamples(samples)
	return dnsProbeMetrics{LatencyMS: med, JitterMS: jit, ColdMS: warmMS}, nil
}

func summarizeDNSSamples(samples []int64) (medianMS int64, jitterMS int64) {
	if len(samples) == 0 {
		return 0, 0
	}
	if len(samples) == 1 {
		return samples[0], 0
	}
	cp := append([]int64(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	if len(cp) == 2 {
		medianMS = (cp[0] + cp[1] + 1) / 2
	} else {
		medianMS = cp[len(cp)/2]
	}
	var sumDev int64
	for _, v := range cp {
		d := v - medianMS
		if d < 0 {
			d = -d
		}
		sumDev += d
	}
	jitterMS = sumDev / int64(len(cp))
	if medianMS < 1 {
		medianMS = 1
	}
	return medianMS, jitterMS
}

func dnsRemainingBudget(ctx context.Context, fallback time.Duration) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		return time.Until(dl)
	}
	return fallback
}

func probeDoHViaProxy(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16) (int64, error) {
	m, err := probeDoHViaProxyMetrics(ctx, dohURL, proxyURL, timeout, query, txID, dnsWarmProbeDomains)
	return m.LatencyMS, err
}

func probeDoHViaProxyDetailed(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16) (int64, int64, error) {
	m, err := probeDoHViaProxyMetrics(ctx, dohURL, proxyURL, timeout, query, txID, dnsWarmProbeDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDoHViaProxyWithDomains(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16, warmDomains []string) (int64, int64, error) {
	m, err := probeDoHViaProxyMetrics(ctx, dohURL, proxyURL, timeout, query, txID, warmDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDoHViaProxyMetrics(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16, warmDomains []string) (dnsProbeMetrics, error) {
	if len(warmDomains) == 0 {
		warmDomains = dnsWarmProbeDomains
	}
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	// Reuse TLS + HTTP/2 connection so request #1 warms up the persistent DoH session
	// and requests #2/#3 verify real connection reuse (httptrace.GotConn) to measure steady-state
	// DNS latency fairly alongside UDP without false cold-handshake skew.
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:       timeout,
			KeepAlive:     30 * time.Second,
			FallbackDelay: 100 * time.Millisecond,
		}).DialContext,
		DisableKeepAlives:     false,
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   2,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr}

	doQuery := func(stepTimeout time.Duration, qBytes []byte, expectedID uint16) (ms int64, closed bool, reused bool, err error) {
		stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
		defer cancel()
		var gotReused bool
		trace := &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				gotReused = info.Reused
			},
		}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(stepCtx, trace), http.MethodPost, dohURL, bytes.NewReader(qBytes))
		if err != nil {
			return 0, true, false, err
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		req.Header.Set("User-Agent", "HS-PRX-DNSProbe/1.6")

		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			return 0, true, gotReused, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if readErr != nil {
			return 0, true, gotReused, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return 0, true, gotReused, fmt.Errorf("DoH 返回 HTTP %d", resp.StatusCode)
		}
		if err := validateDNSResponsePacket(body, expectedID); err != nil {
			return 0, true, gotReused, err
		}
		elapsed := time.Since(start).Milliseconds()
		if elapsed < 1 {
			elapsed = 1
		}
		return elapsed, resp.Close, gotReused, nil
	}

	// 1. Warmup query (TCP + TLS + HTTP/2 handshake + initial DNS exchange).
	coldMS, closed, _, err := doQuery(timeout, query, txID)
	if err != nil {
		return dnsProbeMetrics{}, err
	}

	// 2. Steady-state follow-up queries over the warm connection, strictly distinguishing
	//    truly reused keep-alive/HTTP2 queries from forced cold reconnects vs insufficient budget.
	warmReused := make([]int64, 0, 3)
	coldSamples := []int64{coldMS}
	sawNonReuse := closed
	perWarm := timeout
	if perWarm > 2500*time.Millisecond {
		perWarm = 2500 * time.Millisecond
	}
	for i, domain := range warmDomains {
		rem := dnsRemainingBudget(ctx, timeout)
		if closed || rem < 300*time.Millisecond {
			break
		}
		if i == 2 && len(warmReused) == 2 {
			diff := warmReused[0] - warmReused[1]
			if diff < 0 {
				diff = -diff
			}
			base := warmReused[0]
			if warmReused[1] < base {
				base = warmReused[1]
			}
			threshold := int64(15)
			if base/4 > threshold {
				threshold = base / 4
			}
			if diff <= threshold {
				break
			}
		}
		stepT := perWarm
		if rem < stepT {
			stepT = rem
		}
		nextID := txID + uint16(i+1)
		nextQ := buildDNSQueryPacket(nextID, domain)
		wMS, wClosed, wReused, wErr := doQuery(stepT, nextQ, nextID)
		if wErr != nil {
			if ctx.Err() != nil {
				return dnsProbeMetrics{}, ctx.Err()
			}
			// If the upstream closed the idle connection (EOF/reset) on follow-up, record non-reuse
			// and fall back cleanly; real HTTP/DNS protocol or timeout errors must propagate.
			if isConnClosedErr(wErr) {
				sawNonReuse = true
				break
			}
			return dnsProbeMetrics{}, wErr
		}
		if wReused {
			warmReused = append(warmReused, wMS)
		} else {
			sawNonReuse = true
			coldSamples = append(coldSamples, wMS)
		}
		closed = wClosed
	}

	if len(warmReused) == 0 {
		med, jit := summarizeDNSSamples(coldSamples)
		var reusedPtr *bool
		if sawNonReuse {
			reusedPtr = dnsBoolPtr(false)
		}
		return dnsProbeMetrics{
			LatencyMS:  med,
			JitterMS:   jit,
			ColdMS:     coldMS,
			ConnReused: reusedPtr,
		}, nil
	}
	med, jit := summarizeDNSSamples(warmReused)
	// Only add a mild guard penalty on extreme cold handshake stalls (>3.5s) rather than penalizing
	// normal Windows/proxy TLS cert verification against connectionless UDP.
	if coldMS > 3500 && coldMS > med*8 {
		penalty := (coldMS - med*6) / 10
		if penalty > 50 {
			penalty = 50
		}
		med += penalty
	}
	return dnsProbeMetrics{
		LatencyMS:  med,
		JitterMS:   jit,
		ColdMS:     coldMS,
		ConnReused: dnsBoolPtr(true),
	}, nil
}

func isConnClosedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return false
	}
	if errors.Is(err, io.EOF) || isOSConnClosedErr(err) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "closed network connection") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "forcibly closed") ||
		strings.Contains(low, "connection aborted") ||
		strings.Contains(low, "connection was aborted") ||
		strings.Contains(low, "broken pipe")
}

func probeDNSTCPViaProxy(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16) (int64, error) {
	m, err := probeDNSTCPViaProxyMetrics(ctx, targetAddr, tlsServerName, useTLS, proxyURL, 6*time.Second, query, txID, dnsWarmProbeDomains)
	return m.LatencyMS, err
}

func probeDNSTCPViaProxyDetailed(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16) (int64, int64, error) {
	m, err := probeDNSTCPViaProxyMetrics(ctx, targetAddr, tlsServerName, useTLS, proxyURL, 6*time.Second, query, txID, dnsWarmProbeDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDNSTCPViaProxyWithDomains(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16, warmDomains []string) (int64, int64, error) {
	m, err := probeDNSTCPViaProxyMetrics(ctx, targetAddr, tlsServerName, useTLS, proxyURL, 6*time.Second, query, txID, warmDomains)
	return m.LatencyMS, m.JitterMS, err
}

func probeDNSTCPViaProxyMetrics(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16, warmDomains []string) (dnsProbeMetrics, error) {
	if len(warmDomains) == 0 {
		warmDomains = dnsWarmProbeDomains
	}
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	startConnect := time.Now()
	var conn net.Conn
	var err error
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, FallbackDelay: 100 * time.Millisecond}
	if proxyURL != nil {
		conn, err = dialViaHTTPConnect(ctx, dialer, proxyURL, targetAddr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", targetAddr)
	}
	if err != nil {
		return dnsProbeMetrics{}, err
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stopCancel()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if useTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: tlsServerName, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return dnsProbeMetrics{}, err
		}
		conn = tlsConn
	}

	sendRecv := func(q []byte, expectedID uint16) (int64, error) {
		qStart := time.Now()
		var lenBuf [2]byte
		binary.BigEndian.PutUint16(lenBuf[:], uint16(len(q)))
		if _, err := conn.Write(append(lenBuf[:], q...)); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			return 0, err
		}
		respLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if respLen < 12 || respLen > 65535 {
			return 0, errors.New("DNS 响应长度无效")
		}
		resp := make([]byte, respLen)
		if _, err := io.ReadFull(conn, resp); err != nil {
			return 0, err
		}
		if err := validateDNSResponsePacket(resp, expectedID); err != nil {
			return 0, err
		}
		ms := time.Since(qStart).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}

	// 1. Warmup query on freshly established TCP/TLS tunnel.
	if _, err := sendRecv(query, txID); err != nil {
		return dnsProbeMetrics{}, err
	}
	coldMS := time.Since(startConnect).Milliseconds()
	if coldMS < 1 {
		coldMS = 1
	}

	// 2. Steady-state follow-up queries over the persistent TCP/TLS session.
	warm := make([]int64, 0, 3)
	sawServerClose := false
	for i, domain := range warmDomains {
		if dnsRemainingBudget(ctx, 5*time.Second) < 300*time.Millisecond {
			break
		}
		if i == 2 && len(warm) == 2 {
			diff := warm[0] - warm[1]
			if diff < 0 {
				diff = -diff
			}
			base := warm[0]
			if warm[1] < base {
				base = warm[1]
			}
			threshold := int64(15)
			if base/4 > threshold {
				threshold = base / 4
			}
			if diff <= threshold {
				break
			}
		}
		nextID := txID + uint16(i+1)
		nextQ := buildDNSQueryPacket(nextID, domain)
		wMS, wErr := sendRecv(nextQ, nextID)
		if wErr != nil {
			if ctx.Err() != nil {
				return dnsProbeMetrics{}, ctx.Err()
			}
			// Some TCP/DoT resolvers close the socket after a single query; only clean EOF/reset
			// marks non-reuse and falls back, while truncated/protocol/timeout errors propagate.
			if isConnClosedErr(wErr) {
				sawServerClose = true
				break
			}
			return dnsProbeMetrics{}, wErr
		}
		warm = append(warm, wMS)
	}

	if len(warm) == 0 {
		var reusedPtr *bool
		if sawServerClose {
			reusedPtr = dnsBoolPtr(false)
		}
		return dnsProbeMetrics{
			LatencyMS:  coldMS,
			ColdMS:     coldMS,
			ConnReused: reusedPtr,
		}, nil
	}
	med, jit := summarizeDNSSamples(warm)
	if coldMS > 3500 && coldMS > med*8 {
		penalty := (coldMS - med*6) / 10
		if penalty > 50 {
			penalty = 50
		}
		med += penalty
	}
	return dnsProbeMetrics{
		LatencyMS:  med,
		JitterMS:   jit,
		ColdMS:     coldMS,
		ConnReused: dnsBoolPtr(true),
	}, nil
}

func dialViaHTTPConnect(ctx context.Context, dialer *net.Dialer, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	conn, err := dialer.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	var req strings.Builder
	req.WriteString("CONNECT ")
	req.WriteString(targetAddr)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(targetAddr)
	req.WriteString("\r\n")
	if proxyURL.User != nil {
		cred := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.String()))
		req.WriteString("Proxy-Authorization: Basic ")
		req.WriteString(cred)
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("代理隧道建立失败（HTTP %d）", resp.StatusCode)
	}
	return conn, nil
}

func formatDNSErrorZH(err error) string {
	if err == nil {
		return ""
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "deadline exceeded"), strings.Contains(low, "timeout"):
		return "查询超时"
	case strings.Contains(low, "connection refused"):
		return "连接被拒绝"
	case strings.Contains(low, "no such host"), strings.Contains(low, "server misbehaving"), strings.Contains(low, "temporary failure in name resolution"):
		return "域名解析失败（本机 DNS 暂不可用）"
	case strings.Contains(low, "network is unreachable"), strings.Contains(low, "no route to host"), strings.Contains(low, "host is down"):
		return "网络不可达"
	case strings.Contains(low, "tls:"), strings.Contains(low, "x509:"), strings.Contains(low, "certificate"):
		return "TLS 握手失败"
	case strings.Contains(low, "eof"), strings.Contains(low, "reset"), strings.Contains(low, "forcibly closed"), strings.Contains(low, "connection aborted"), strings.Contains(low, "connection was aborted"), strings.Contains(low, "broken pipe"), isOSConnClosedErr(err):
		return "连接被中断"
	default:
		msg := err.Error()
		if idx := strings.Index(msg, "://"); idx >= 0 {
			// Avoid echoing raw URL credentials or query tokens in status strings.
			if q := strings.IndexAny(msg[idx:], "?#"); q >= 0 {
				msg = msg[:idx+q]
			}
		}
		return msg
	}
}
