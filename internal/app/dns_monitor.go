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
	Capacity             int                     `json:"capacity"`
	OptimisticCache      bool                    `json:"optimistic_cache"`
	SplitMode            string                  `json:"split_mode"`
	ResolveForIPRules    bool                    `json:"resolve_for_ip_rules"`
	HijackDNS            bool                    `json:"hijack_dns"`
	ActiveRemoteDNS      string                  `json:"active_remote_dns"`
	PreferredRemoteDNS   string                  `json:"preferred_remote_dns"`
	RuntimeFailover      bool                    `json:"runtime_failover,omitempty"`
	EnumerationSupported bool                    `json:"enumeration_supported"`
	EnumerationNote      string                  `json:"enumeration_note"`
	CacheScopeNote       string                  `json:"cache_scope_note"`
	LastFlushedAt        time.Time               `json:"last_flushed_at,omitempty"`
	FlushCount           int                     `json:"flush_count"`
	RecentQueries        []DNSCacheQueryRecord   `json:"recent_queries"`
	Presets              config.DNSPresetCatalog `json:"presets"`
}

type DNSServerStatus struct {
	Address       string    `json:"address"`
	Provider      string    `json:"provider"`
	Active        bool      `json:"active"`
	Status        string    `json:"status"` // unknown | healthy | down
	LatencyMS     int64     `json:"latency_ms"`
	JitterMS      int64     `json:"jitter_ms,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	LastCheckedAt time.Time `json:"last_checked_at,omitempty"`
}

const (
	dnsProbeConcurrency      = 2
	dnsFastestSwitchMarginMS = int64(10)
)

var dnsWarmProbeDomains = []string{
	"cloudflare.com",
	"github.com",
	"www.google.com",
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

var errDNSConfigChanged = errors.New("测速期间 DNS 配置已被修改，已取消自动覆盖，请重新测速")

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
	if !cfg.DNS.AutoFailover {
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

	// If currently failed over to a runtime backup, periodically check if the user's preferred DNS recovered.
	if inRuntimeFailover && time.Since(lastSwitchAt) >= dnsFailoverRestoreWindow {
		if prefMS, prefJitter, prefErr := probeSingleRemoteDNSDetailed(ctx, cfg.DNS.RemoteDNS, proxyURL, 6*time.Second); prefErr == nil {
			now := time.Now()
			e.mu.Lock()
			if e.dnsStates == nil {
				e.dnsStates = map[string]DNSServerStatus{}
			}
			e.dnsStates[cfg.DNS.RemoteDNS] = DNSServerStatus{
				Address:       cfg.DNS.RemoteDNS,
				Provider:      DNSProviderName(cfg.DNS.RemoteDNS),
				Active:        false,
				Status:        "healthy",
				LatencyMS:     prefMS,
				JitterMS:      prefJitter,
				LastCheckedAt: now,
			}
			e.mu.Unlock()
			applied, reloadErr := e.applyRuntimeRemoteDNSIfRunning(ctx, "", activeAddr, true)
			if reloadErr == nil && applied {
				c := e.Config()
				e.notifier.Emit(notify.Event{
					Type:     notify.TypeDNSSwitch,
					Severity: notify.SeverityInfo,
					Title:    "HS-PRX 远端 DNS 已恢复首选",
					Message:  fmt.Sprintf("首选远端 DNS %s 已恢复正常（%d ms），已自动切回", DNSProviderName(c.DNS.RemoteDNS), prefMS),
				}, c.Alerts)
				e.notifyChange()
			}
			return
		}
	}

	ms, jitter, err := probeSingleRemoteDNSDetailed(ctx, activeAddr, proxyURL, 6*time.Second)
	now := time.Now()

	e.mu.Lock()
	if e.dnsStates == nil {
		e.dnsStates = map[string]DNSServerStatus{}
	}
	if err == nil {
		e.dnsFailStreak = 0
		e.dnsFailAddr = ""
		e.dnsStates[activeAddr] = DNSServerStatus{
			Address:       activeAddr,
			Provider:      DNSProviderName(activeAddr),
			Active:        true,
			Status:        "healthy",
			LatencyMS:     ms,
			JitterMS:      jitter,
			LastCheckedAt: now,
		}
		e.mu.Unlock()
		e.notifyChange()
		return
	}

	if e.dnsFailAddr != activeAddr {
		e.dnsFailAddr = activeAddr
		e.dnsFailStreak = 1
	} else {
		e.dnsFailStreak++
	}
	streak := e.dnsFailStreak
	e.dnsStates[activeAddr] = DNSServerStatus{
		Address:       activeAddr,
		Provider:      DNSProviderName(activeAddr),
		Active:        true,
		Status:        "down",
		LatencyMS:     0,
		LastError:     formatDNSErrorZH(err),
		LastCheckedAt: now,
	}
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
	if best == nil {
		return
	}

	prevProvider := DNSProviderName(activeAddr)
	nextAddr := best.Address
	nextProvider := best.Provider
	nextMS := best.LatencyMS

	// Runtime failover ONLY: never permanently overwrite the user's preferred cfg.DNS.RemoteDNS on disk,
	// and never restart a core the user explicitly stopped.
	applied, reloadErr := e.applyRuntimeRemoteDNSIfRunning(ctx, nextAddr, activeAddr, true)
	if reloadErr != nil || !applied {
		return
	}

	c := e.Config()
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeDNSSwitch,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 远端 DNS 已临时故障转移",
		Message:  fmt.Sprintf("远端 DNS %s 异常，已临时切换至 %s（%d ms），恢复后将自动切回首选", prevProvider, nextProvider, nextMS),
	}, c.Alerts)
	e.notifyChange()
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
	sum, err := e.ProbeRemoteDNS(ctx)
	if err != nil {
		return DNSProbeSummary{}, err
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
		return sum, errors.New("所有候选远端加密 DNS 均探测失败，请检查代理节点或网络连通性")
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
		return sum, ctx.Err()
	}

	e.mu.RLock()
	origPref := e.cfg.DNS.RemoteDNS
	origRuntime := e.runtimeRemoteDNS
	e.mu.RUnlock()

	changed := chosen.Address != sum.Active || origRuntime != ""
	if changed {
		if chosen.Address != origPref {
			if _, err := e.UpdateConfig(ctx, func(c *config.Config) error {
				if c.DNS.RemoteDNS != origPref || !containsDNSAddr(c.DNS.RemoteDNSList, chosen.Address) {
					return errDNSConfigChanged
				}
				c.DNS.RemoteDNS = chosen.Address
				return nil
			}, true); err != nil {
				return sum, err
			}
		} else if origRuntime != "" {
			// Primary DNS recovered and won fastest selection: clear runtime failover & reload back cleanly.
			if _, err := e.applyRuntimeRemoteDNSIfRunning(ctx, "", sum.Active, false); err != nil {
				return sum, err
			}
		}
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
	return sum, nil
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
	batchCtx, batchCancel := context.WithTimeout(ctx, 45*time.Second)
	defer batchCancel()

	results := make([]DNSServerStatus, len(list))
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
				return
			}
			ms, jitter, err := probeSingleRemoteDNSDetailed(batchCtx, dnsAddr, proxyURL, 6*time.Second)
			st := DNSServerStatus{
				Address:       dnsAddr,
				Provider:      DNSProviderName(dnsAddr),
				Active:        dnsAddr == cfg.DNS.RemoteDNS,
				LastCheckedAt: time.Now(),
			}
			if err == nil {
				st.Status = "healthy"
				st.LatencyMS = ms
				st.JitterMS = jitter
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
	if e.dnsStates == nil {
		e.dnsStates = map[string]DNSServerStatus{}
	}
	for _, st := range results {
		if st.Address == "" {
			continue
		}
		e.dnsStates[st.Address] = st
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
	rcode := flags & 0x000F
	if rcode != 0 {
		return fmt.Errorf("DNS 返回错误码 RCODE=%d", rcode)
	}
	if binary.BigEndian.Uint16(resp[4:6]) == 0 {
		return errors.New("DNS 响应缺少问题区")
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
	lastFlush := e.dnsLastFlushAt
	flushCount := e.dnsFlushCount
	recent := make([]DNSCacheQueryRecord, len(e.dnsRecentQueries))
	copy(recent, e.dnsRecentQueries)
	e.mu.RUnlock()

	scopeNote := "当前为极速直交模式：常规代理域名直接交由远端节点解析，本机缓存仅记录国内/直连、白名单、节点引导、劫持 DNS 及手动测试记录。"
	if cfg.DNS.SplitMode == config.DNSSplitCNWhitelist {
		scopeNote = "当前为国内 IP 白名单加速模式：未知域名并行评估国内/远端解析，本机缓存覆盖国内/直连、白名单、未知域名与劫持 DNS。"
	} else if cfg.DNS.SplitMode == config.DNSSplitStrict {
		scopeNote = "当前为严防泄露复查模式：未知域名经远端确认后按国内 IP 列表复查，本机缓存覆盖国内/直连、未知域名与劫持 DNS。"
	} else if cfg.DNS.ResolveForIPRules {
		scopeNote = "当前已开启 IP 规则前主动解析：本机缓存覆盖直连、未提前命中域名规则的连接与劫持 DNS。"
	}

	return DNSCacheStatus{
		Capacity:             cfg.DNS.CacheCapacity,
		OptimisticCache:      cfg.DNS.OptimisticCache,
		SplitMode:            cfg.DNS.SplitMode,
		ResolveForIPRules:    cfg.DNS.ResolveForIPRules,
		HijackDNS:            cfg.DNS.HijackDNS,
		ActiveRemoteDNS:      activeRemote,
		PreferredRemoteDNS:   cfg.DNS.RemoteDNS,
		RuntimeFailover:      runtimeFailover,
		EnumerationSupported: false,
		EnumerationNote:      "当前内置内核（sing-box Clash API）支持免重启一键清空与手动域名测试，暂不提供内存全量缓存条数与条目枚举接口；下方展示你在本界面执行过的手动解析记录。",
		CacheScopeNote:       scopeNote,
		LastFlushedAt:        lastFlush,
		FlushCount:           flushCount,
		RecentQueries:        recent,
		Presets:              config.DefaultDNSPresets(),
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
	ms, _, err := probeSingleRemoteDNSDetailed(ctx, rawAddr, proxyURL, timeout)
	return ms, err
}

func probeSingleRemoteDNSDetailed(ctx context.Context, rawAddr string, proxyURL *url.URL, timeout time.Duration) (int64, int64, error) {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return 0, 0, errors.New("DNS 地址为空")
	}
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	const txID uint16 = 0x5A3C
	query := buildDNSQueryPacket(txID, "www.gstatic.com")

	// Literal IP -> compiled as UDP/53 over AnyTLS, so probe via real SOCKS5 UDP ASSOCIATE through the mixed probe inbound.
	if addr, err := netip.ParseAddr(s); err == nil {
		return probeDNSUDPViaProxyDetailed(reqCtx, net.JoinHostPort(addr.String(), "53"), proxyURL, query, txID)
	}

	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return 0, 0, fmt.Errorf("DNS 地址无效：%s", rawAddr)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https", "h3":
		targetURL := s
		if scheme == "h3" {
			// Probe h3:// endpoints using HTTPS DoH on the same host/path through the loopback probe proxy.
			uCopy := *u
			uCopy.Scheme = "https"
			targetURL = uCopy.String()
		}
		return probeDoHViaProxyDetailed(reqCtx, targetURL, proxyURL, timeout, query, txID)
	case "tls":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "853"
		}
		return probeDNSTCPViaProxyDetailed(reqCtx, net.JoinHostPort(host, port), host, true, proxyURL, query, txID)
	case "udp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSUDPViaProxyDetailed(reqCtx, net.JoinHostPort(host, port), proxyURL, query, txID)
	case "tcp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSTCPViaProxyDetailed(reqCtx, net.JoinHostPort(host, port), "", false, proxyURL, query, txID)
	default:
		return 0, 0, fmt.Errorf("不支持的远程 DNS 协议：%s", scheme)
	}
}

// probeDNSUDPViaProxyDetailed measures real UDP/53 DNS latency through sing-box's loopback mixed
// probe inbound via RFC 1928 SOCKS5 UDP ASSOCIATE (so UDP-blocked upstream nodes are accurately detected).
func probeDNSUDPViaProxyDetailed(ctx context.Context, targetAddr string, proxyURL *url.URL, query []byte, txID uint16) (int64, int64, error) {
	if proxyURL == nil || proxyURL.Host == "" {
		// Direct UDP fallback for unit tests without a proxy.
		return probeDNSUDPDirectDetailed(ctx, targetAddr, query, txID)
	}
	dialer := &net.Dialer{Timeout: dnsRemainingBudget(ctx, 5*time.Second)}
	ctrl, err := dialer.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return 0, 0, fmt.Errorf("连接内部探针代理失败：%w", err)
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
			return 0, 0, err
		}
	} else {
		if _, err := ctrl.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return 0, 0, err
		}
	}
	var mResp [2]byte
	if _, err := io.ReadFull(ctrl, mResp[:]); err != nil {
		return 0, 0, err
	}
	if mResp[0] != 0x05 || (hasAuth && mResp[1] != 0x02) || (!hasAuth && mResp[1] != 0x00) {
		return 0, 0, fmt.Errorf("SOCKS5 认证协商失败（method=%d）", mResp[1])
	}
	if hasAuth {
		auth := make([]byte, 0, 3+len(user)+len(pass))
		auth = append(auth, 0x01, byte(len(user)))
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := ctrl.Write(auth); err != nil {
			return 0, 0, err
		}
		var aResp [2]byte
		if _, err := io.ReadFull(ctrl, aResp[:]); err != nil {
			return 0, 0, err
		}
		if aResp[1] != 0x00 {
			return 0, 0, fmt.Errorf("SOCKS5 认证被拒绝（status=%d）", aResp[1])
		}
	}

	// CMD=0x03 UDP ASSOCIATE with 0.0.0.0:0.
	if _, err := ctrl.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return 0, 0, err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(ctrl, hdr[:]); err != nil {
		return 0, 0, err
	}
	if hdr[0] != 0x05 || hdr[1] != 0x00 {
		return 0, 0, fmt.Errorf("SOCKS5 UDP ASSOCIATE 失败（rep=%d）", hdr[1])
	}
	var relayIP net.IP
	switch hdr[3] {
	case 0x01:
		var ipb [4]byte
		if _, err := io.ReadFull(ctrl, ipb[:]); err != nil {
			return 0, 0, err
		}
		relayIP = net.IP(ipb[:])
	case 0x04:
		var ipb [16]byte
		if _, err := io.ReadFull(ctrl, ipb[:]); err != nil {
			return 0, 0, err
		}
		relayIP = net.IP(ipb[:])
	case 0x03:
		var lb [1]byte
		if _, err := io.ReadFull(ctrl, lb[:]); err != nil {
			return 0, 0, err
		}
		dom := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(ctrl, dom); err != nil {
			return 0, 0, err
		}
		relayIP = net.ParseIP(string(dom))
	default:
		return 0, 0, fmt.Errorf("SOCKS5 UDP ASSOCIATE 未知地址类型：%d", hdr[3])
	}
	var portb [2]byte
	if _, err := io.ReadFull(ctrl, portb[:]); err != nil {
		return 0, 0, err
	}
	relayPort := int(binary.BigEndian.Uint16(portb[:]))
	if relayIP == nil || relayIP.IsUnspecified() {
		proxyHost, _, _ := net.SplitHostPort(proxyURL.Host)
		relayIP = net.ParseIP(proxyHost)
		if relayIP == nil {
			relayIP = net.ParseIP("127.0.0.1")
		}
	}
	udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: relayIP, Port: relayPort})
	if err != nil {
		return 0, 0, err
	}
	defer udpConn.Close()

	dstHost, dstPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return 0, 0, err
	}
	dstPortNum, err := net.LookupPort("udp", dstPortStr)
	if err != nil {
		return 0, 0, err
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
		return 0, 0, err
	}
	samples := make([]int64, 0, 2)
	for i := 0; i < 2; i++ {
		if dnsRemainingBudget(ctx, 2*time.Second) < 500*time.Millisecond {
			break
		}
		nextTx := txID + uint16(i+1)
		q := buildDNSQueryPacket(nextTx, dnsWarmProbeDomains[i%len(dnsWarmProbeDomains)])
		ms, qErr := sendOne(q, nextTx)
		if qErr != nil {
			return 0, 0, qErr
		}
		samples = append(samples, ms)
	}
	if len(samples) == 0 {
		return warmMS, 0, nil
	}
	med, jit := summarizeDNSSamples(samples)
	return med, jit, nil
}

func probeDNSUDPDirectDetailed(ctx context.Context, targetAddr string, query []byte, txID uint16) (int64, int64, error) {
	dialer := &net.Dialer{Timeout: dnsRemainingBudget(ctx, 4*time.Second)}
	conn, err := dialer.DialContext(ctx, "udp", targetAddr)
	if err != nil {
		return 0, 0, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	t0 := time.Now()
	if _, err := conn.Write(query); err != nil {
		return 0, 0, err
	}
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil {
		return 0, 0, err
	}
	if err := validateDNSResponsePacket(buf[:n], txID); err != nil {
		return 0, 0, err
	}
	ms := time.Since(t0).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms, 0, nil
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
	ms, _, err := probeDoHViaProxyDetailed(ctx, dohURL, proxyURL, timeout, query, txID)
	return ms, err
}

func probeDoHViaProxyDetailed(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16) (int64, int64, error) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	// Reuse TLS + HTTP/2 connection so request #1 warms up the persistent DoH session
	// and requests #2/#3 measure real steady-state DNS query latency as sing-box experiences it.
	tr := &http.Transport{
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

	doQuery := func(stepTimeout time.Duration, qBytes []byte, expectedID uint16) (int64, bool, error) {
		stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(stepCtx, http.MethodPost, dohURL, bytes.NewReader(qBytes))
		if err != nil {
			return 0, true, err
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		req.Header.Set("User-Agent", "HS-PRX-DNSProbe/1.5")

		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			return 0, true, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if readErr != nil {
			return 0, true, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return 0, true, fmt.Errorf("DoH 返回 HTTP %d", resp.StatusCode)
		}
		if err := validateDNSResponsePacket(body, expectedID); err != nil {
			return 0, true, err
		}
		ms := time.Since(start).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		return ms, resp.Close, nil
	}

	// 1. Warmup query (TLS + HTTP/2 handshake + initial DNS exchange).
	coldMS, closed, err := doQuery(timeout, query, txID)
	if err != nil {
		return 0, 0, err
	}

	// 2. Steady-state follow-up queries over the warm connection.
	warm := make([]int64, 0, 3)
	perWarm := timeout
	if perWarm > 2500*time.Millisecond {
		perWarm = 2500 * time.Millisecond
	}
	for i, domain := range dnsWarmProbeDomains {
		rem := dnsRemainingBudget(ctx, timeout)
		if closed || rem < 300*time.Millisecond {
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
		stepT := perWarm
		if rem < stepT {
			stepT = rem
		}
		nextID := txID + uint16(i+1)
		nextQ := buildDNSQueryPacket(nextID, domain)
		wMS, wClosed, wErr := doQuery(stepT, nextQ, nextID)
		if wErr != nil {
			if ctx.Err() != nil {
				return 0, 0, ctx.Err()
			}
			// If the upstream closed the idle connection (EOF) on follow-up, fall back to coldMS;
			// real protocol/timeout/HTTP errors must not be masked as healthy.
			if isConnClosedErr(wErr) && len(warm) == 0 {
				break
			}
			if len(warm) == 0 {
				return 0, 0, wErr
			}
			break
		}
		warm = append(warm, wMS)
		closed = wClosed
	}

	if len(warm) == 0 {
		return coldMS, 0, nil
	}
	med, jit := summarizeDNSSamples(warm)
	if coldMS > 1200 && coldMS > med*5 {
		penalty := (coldMS - med*4) / 5
		if penalty > 120 {
			penalty = 120
		}
		med += penalty
	}
	return med, jit, nil
}

func isConnClosedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "eof") || strings.Contains(low, "closed network connection") || strings.Contains(low, "connection reset by peer")
}

func probeDNSTCPViaProxy(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16) (int64, error) {
	ms, _, err := probeDNSTCPViaProxyDetailed(ctx, targetAddr, tlsServerName, useTLS, proxyURL, query, txID)
	return ms, err
}

func probeDNSTCPViaProxyDetailed(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16) (int64, int64, error) {
	startConnect := time.Now()
	var conn net.Conn
	var err error
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if proxyURL != nil {
		conn, err = dialViaHTTPConnect(ctx, dialer, proxyURL, targetAddr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", targetAddr)
	}
	if err != nil {
		return 0, 0, err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if useTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: tlsServerName, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return 0, 0, err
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
		return 0, 0, err
	}
	coldMS := time.Since(startConnect).Milliseconds()
	if coldMS < 1 {
		coldMS = 1
	}

	// 2. Steady-state follow-up queries over the persistent TCP/TLS session.
	warm := make([]int64, 0, 3)
	for i, domain := range dnsWarmProbeDomains {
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
				return 0, 0, ctx.Err()
			}
			// Some TCP/DoT resolvers close the socket after a single query; only EOF/reset falls back,
			// while timeouts or DNS protocol errors propagate so unhealthy servers trigger failover.
			if isConnClosedErr(wErr) {
				break
			}
			if len(warm) == 0 {
				return 0, 0, wErr
			}
			break
		}
		warm = append(warm, wMS)
	}

	if len(warm) == 0 {
		return coldMS, 0, nil
	}
	med, jit := summarizeDNSSamples(warm)
	if coldMS > 1200 && coldMS > med*5 {
		penalty := (coldMS - med*4) / 5
		if penalty > 120 {
			penalty = 120
		}
		med += penalty
	}
	return med, jit, nil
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
	case strings.Contains(low, "tls:"), strings.Contains(low, "x509:"), strings.Contains(low, "certificate"):
		return "TLS 握手失败"
	case strings.Contains(low, "eof"), strings.Contains(low, "reset"):
		return "连接被中断"
	default:
		return err.Error()
	}
}
