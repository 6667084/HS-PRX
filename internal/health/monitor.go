package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/geoip"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
)

const (
	StatusUnknown  = "unknown"
	StatusHealthy  = "healthy"
	StatusDegraded = "degraded"
	StatusDown     = "down"

	ProbeModeDefault = ""      // Real proxy latency + TCP Ping (background monitor & default compat)
	ProbeModeReal    = "real"  // Real end-to-end proxy latency only
	ProbeModeTCP     = "tcp"   // Direct TCP handshake RTT only
	ProbeModeSpeed   = "speed" // Real download throughput test only
	ProbeModeAll     = "all"   // Sequential per-node: Real Latency -> TCP Ping -> Real Speed

	maxProbeConcurrency    = 8
	maxTCPProbeConcurrency = 10
	defaultSpeedTestMaxB   = 10 << 20 // 10 MiB cap per node speed test
	defaultSpeedTestWindow = 8 * time.Second

	latencyWindowSize     = 3
	latencyWindowMaxAge   = 3 * time.Minute
	fastestSwitchCooldown = 45 * time.Second
	autoRecoverCooldown   = 90 * time.Second
	passiveLivenessWindow = 12 * time.Second
	bgTCPPingInterval     = 60 * time.Second
)

var DefaultFallbackProbeURLs = []string{
	"https://cp.cloudflare.com/generate_204",
	"https://www.apple.com/library/test/success.html",
}

var DefaultSpeedTestURLs = []string{
	"https://speed.cloudflare.com/__down?bytes=10485760",
	"https://proof.ovh.net/files/10Mb.dat",
	"https://ash-speed.hetzner.com/100MB.bin",
}

var ErrCoreNotRunning = errors.New("sing-box 内核未运行")

type NodeStatus struct {
	NodeID            string    `json:"node_id"`
	Status            string    `json:"status"`
	LatencyMS         int64     `json:"latency_ms"`
	SmoothedLatencyMS int64     `json:"smoothed_latency_ms,omitempty"`
	LatencyJitterMS   int64     `json:"latency_jitter_ms,omitempty"`
	TCPPingMS         int64     `json:"tcp_ping_ms"`
	TCPPingError     string    `json:"tcp_ping_error,omitempty"`
	SpeedBPS         int64     `json:"speed_bps"`
	SpeedMbps        float64   `json:"speed_mbps"`
	SpeedBytes       int64     `json:"speed_bytes,omitempty"`
	SpeedDurationMS  int64     `json:"speed_duration_ms,omitempty"`
	SpeedError       string    `json:"speed_error,omitempty"`
	LastSpeedAt      time.Time `json:"last_speed_at,omitempty"`
	CountryCode      string    `json:"country_code,omitempty"`
	CountryName      string    `json:"country_name,omitempty"`
	CountryFlag      string    `json:"country_flag,omitempty"`
	ExitIP           string    `json:"exit_ip,omitempty"`
	GeoSource        string    `json:"geo_source,omitempty"`
	ConsecutiveFails int       `json:"consecutive_fails"`
	ConsecutiveOK    int       `json:"consecutive_ok"`
	LastError         string    `json:"last_error,omitempty"`
	LastCheckedAt     time.Time `json:"last_checked_at,omitempty"`
	LastOKAt          time.Time `json:"last_ok_at,omitempty"`
	LastRealProbeAt   time.Time `json:"last_real_probe_at,omitempty"`
	LastRealSuccessAt time.Time `json:"last_real_success_at,omitempty"`
}

type ProbeProgress struct {
	Active        bool   `json:"active"`
	Mode          string `json:"mode,omitempty"`
	CurrentNodeID string `json:"current_node_id,omitempty"`
	CurrentNode   string `json:"current_node,omitempty"`
	CurrentStep   string `json:"current_step,omitempty"` // real | tcp | speed
	Completed     int    `json:"completed"`
	Total         int    `json:"total"`
}

type SpeedResult struct {
	BytesPerSec int64
	Mbps        float64
	Bytes       int64
	DurationMS  int64
}

type EndpointStatus struct {
	EndpointID     string    `json:"endpoint_id"`
	ActiveNodeID   string    `json:"active_node_id,omitempty"`
	ManualPinned   bool      `json:"manual_pinned,omitempty"`
	AllDown        bool      `json:"all_down"`
	AllDownAlerted bool      `json:"-"`
	LastSwitchAt   time.Time `json:"last_switch_at,omitempty"`
	LastSwitchMsg  string    `json:"last_switch_msg,omitempty"`
}

type Prober interface {
	Probe(ctx context.Context, nodeID string, probeURL string, timeout time.Duration) (int64, error)
}

// TCPPinger is optionally implemented by a Prober to measure direct TCP handshake RTT
// to the upstream AnyTLS server alongside real end-to-end proxy latency.
type TCPPinger interface {
	TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error)
}

// SpeedTester is optionally implemented by a Prober to measure real download bandwidth
// through an AnyTLS node.
type SpeedTester interface {
	SpeedTest(ctx context.Context, nodeID string, timeout time.Duration) (SpeedResult, error)
}

// GeoLocator is optionally implemented by a Prober to resolve a node's country flag & exit IP.
type GeoLocator interface {
	LookupNodeGeo(ctx context.Context, nodeID string, server string, proxyHealthy bool, timeout time.Duration) (geoip.Info, error)
}

type Switcher interface {
	SelectOutbound(ctx context.Context, endpointID, nodeID string) error
}

// SelectorReader is optionally implemented by a Switcher to reconcile live sing-box selector state.
type SelectorReader interface {
	GetSelectedNode(ctx context.Context, endpointID string) (string, error)
}

// SingboxProber probes each AnyTLS node through sing-box's internal authenticated probe inbound
// and also measures direct TCP handshake latency and real download throughput.
type SingboxProber struct {
	Manager       *singbox.Manager
	SpeedTestURLs []string
	HostsProvider func() []config.HostEntry

	probeBytesUp   atomic.Int64
	probeBytesDown atomic.Int64
}

// ConsumeProbeBytes returns and resets the internal probe/speedtest byte counters so traffic
// statistics can exclude internal probes from user usage metrics.
func (p *SingboxProber) ConsumeProbeBytes() (up, down int64) {
	return p.probeBytesUp.Swap(0), p.probeBytesDown.Swap(0)
}

func (p *SingboxProber) TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	var hosts []config.HostEntry
	if p.HostsProvider != nil {
		hosts = p.HostsProvider()
	}
	return MeasureTCPPingWithHosts(ctx, server, port, timeout, hosts)
}

// MeasureTCPPing measures the direct TCP 3-way handshake RTT to server:port.
// It resolves the host first (so local DNS lookup latency does not skew TCP RTT)
// and performs adaptive multi-sampling (2 handshakes, plus a 3rd median tie-breaker
// when variance is high) to return a stable, accurate latency reading.
func MeasureTCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	return MeasureTCPPingWithHosts(ctx, server, port, timeout, nil)
}

// MeasureTCPPingWithHosts measures direct TCP handshake RTT while honoring user-configured custom hosts
// and capping per-address dial timeout so one dead IP never starves remaining candidates.
func MeasureTCPPingWithHosts(ctx context.Context, server string, port int, timeout time.Duration, hosts []config.HostEntry) (int64, error) {
	host := strings.TrimSpace(server)
	if host == "" || port < 1 || port > 65535 {
		return 0, errors.New("节点地址或端口无效")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	overallCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Pre-resolve hostname outside the TCP RTT timer when host is not an IP literal.
	// Custom hosts take precedence so TCP Ping matches sing-box node bootstrap consistently.
	var candidates []string
	if net.ParseIP(strings.Trim(host, "[]")) == nil {
		if customAddrs, ok := config.LookupCustomHost(hosts, host); ok {
			var v4s, v6s []string
			for _, a := range customAddrs {
				if a.Is4() {
					v4s = append(v4s, a.String())
				} else {
					v6s = append(v6s, a.String())
				}
			}
			candidates = append(v4s, v6s...)
		} else {
			resTimeout := timeout / 2
			if resTimeout > 2*time.Second {
				resTimeout = 2 * time.Second
			}
			if resTimeout < 400*time.Millisecond {
				resTimeout = timeout
			}
			resCtx, resCancel := context.WithTimeout(overallCtx, resTimeout)
			ips, err := net.DefaultResolver.LookupIPAddr(resCtx, host)
			resCancel()
			if err != nil {
				return 0, err
			}
			var v4s, v6s []string
			for _, ipAddr := range ips {
				if v4 := ipAddr.IP.To4(); v4 != nil {
					v4s = append(v4s, v4.String())
				} else if len(ipAddr.IP) > 0 {
					v6s = append(v6s, ipAddr.IP.String())
				}
			}
			candidates = append(v4s, v6s...)
		}
	}
	if len(candidates) == 0 {
		candidates = []string{host}
	}

	portStr := strconv.Itoa(port)
	perCandCap := timeout
	if len(candidates) > 1 {
		perCandCap = timeout / time.Duration(minInt(len(candidates), 3))
		if perCandCap < 1200*time.Millisecond {
			perCandCap = minDuration(timeout, 1200*time.Millisecond)
		}
	}
	dialTarget := func(target string, capBudget time.Duration) (int64, error) {
		rem := remainingBudget(overallCtx, timeout)
		if rem < 80*time.Millisecond {
			return 0, context.DeadlineExceeded
		}
		if capBudget > 0 && capBudget < rem {
			rem = capBudget
		}
		d := &net.Dialer{Timeout: rem}
		start := time.Now()
		conn, err := d.DialContext(overallCtx, "tcp", target)
		if err != nil {
			return 0, err
		}
		ms := time.Since(start).Milliseconds()
		_ = conn.Close()
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}

	var first int64
	var connectedTarget string
	var lastErr error
	for _, cand := range candidates {
		t := net.JoinHostPort(cand, portStr)
		ms, err := dialTarget(t, perCandCap)
		if err == nil {
			first = ms
			connectedTarget = t
			lastErr = nil
			break
		}
		lastErr = err
		if overallCtx.Err() != nil {
			break
		}
	}
	if lastErr != nil {
		return 0, lastErr
	}
	samples := []int64{first}

	if remainingBudget(overallCtx, timeout) > maxInt64Dur(first*2+120, 250) {
		if second, err2 := dialTarget(connectedTarget, 0); err2 == nil {
			samples = append(samples, second)
			diff := absInt64(first - second)
			base := minInt64(first, second)
			if diff > maxInt64(15, base/4) && remainingBudget(overallCtx, timeout) > maxInt64Dur(base*2+120, 250) {
				if third, err3 := dialTarget(connectedTarget, 0); err3 == nil {
					samples = append(samples, third)
				}
			}
		}
	}
	return stableLatencyValue(samples), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isProbeStatusAcceptable(targetURL string, code int) bool {
	low := strings.ToLower(targetURL)
	if strings.Contains(low, "generate_204") || strings.Contains(low, "gen_204") {
		return code == http.StatusNoContent || code == http.StatusOK
	}
	return code >= 200 && code < 300
}

func secondaryProbeURL(primary string) string {
	low := strings.ToLower(strings.TrimSpace(primary))
	for _, fb := range DefaultFallbackProbeURLs {
		if strings.ToLower(fb) != low {
			return fb
		}
	}
	return primary
}

func (p *SingboxProber) Probe(ctx context.Context, nodeID string, probeURL string, timeout time.Duration) (int64, error) {
	addr, secret, gen, ok := p.Manager.ProbeEndpoint()
	if !ok {
		return 0, ErrCoreNotRunning
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	proxyURL := &url.URL{
		Scheme: "http",
		User:   url.UserPassword(singbox.NodeTag(nodeID), secret),
		Host:   addr,
	}
	// Keep-Alive transport: request #1 warms up the AnyTLS tunnel + upstream TLS handshake,
	// then requests #2/#3 measure steady-state round-trip proxy latency when the connection is truly reused.
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DisableKeepAlives:     false,
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   2,
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: timeout,
		TLSHandshakeTimeout:   timeout,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Give multi-sample probing slightly more total budget than a single cold request while keeping it bounded.
	totalBudget := timeout + minDuration(timeout/2, 2500*time.Millisecond)
	overallCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	const maxDrainBytes = 64 << 10
	doOnce := func(stepTimeout time.Duration) (ms int64, reusable bool, reused bool, err error) {
		reqCtx, reqCancel := context.WithTimeout(overallCtx, stepTimeout)
		defer reqCancel()

		var gotReused bool
		trace := &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				gotReused = info.Reused
			},
		}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(reqCtx, trace), http.MethodGet, probeURL, nil)
		if err != nil {
			return 0, false, false, err
		}
		req.Header.Set("User-Agent", "HS-PRX-Probe/1.6")

		start := time.Now()
		p.probeBytesUp.Add(256)
		resp, err := client.Do(req)
		if err != nil {
			// If core stopped or reloaded mid-probe, mark as ErrCoreNotRunning so it never poisons node health.
			if _, _, curGen, stillOK := p.Manager.ProbeEndpoint(); !stillOK || curGen != gen {
				return 0, false, false, ErrCoreNotRunning
			}
			return 0, false, false, err
		}
		nRead, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes+1))
		_ = resp.Body.Close()
		p.probeBytesDown.Add(nRead + 256)

		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 0, false, gotReused, fmt.Errorf("探测读取响应失败: %w", readErr)
		}
		if !isProbeStatusAcceptable(probeURL, resp.StatusCode) {
			return 0, false, gotReused, fmt.Errorf("探测返回异常 HTTP %d", resp.StatusCode)
		}
		ms = time.Since(start).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		// Only mark reusable when the server kept the connection alive AND the body was drained to EOF.
		fullyDrained := nRead <= maxDrainBytes
		return ms, !resp.Close && fullyDrained, gotReused, nil
	}

	// 1. Warmup + liveness request.
	coldMS, canReuse, _, err := doOnce(timeout)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrCoreNotRunning) {
			return 0, err
		}
		// Fast confirmation retry against an independent fallback target (eliminates false faults
		// caused by stale idle AnyTLS sessions, single-PoP gstatic hiccups, or HTTP 429/403).
		confirmTimer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			confirmTimer.Stop()
			return 0, ctx.Err()
		case <-confirmTimer.C:
		}
		if _, _, curGen, stillOK := p.Manager.ProbeEndpoint(); !stillOK || curGen != gen {
			return 0, ErrCoreNotRunning
		}
		fallbackURL := probeURL
		if strings.Contains(strings.ToLower(probeURL), "gstatic.com") {
			fallbackURL = secondaryProbeURL(probeURL)
		}
		fbTR := &http.Transport{
			Proxy:                 http.ProxyURL(proxyURL),
			DisableKeepAlives:     true,
			ForceAttemptHTTP2:     false,
			ResponseHeaderTimeout: timeout,
			TLSHandshakeTimeout:   timeout,
		}
		defer fbTR.CloseIdleConnections()
		fbClient := &http.Client{
			Transport: fbTR,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		fbCtx, fbCancel := context.WithTimeout(ctx, minDuration(timeout, 4*time.Second))
		defer fbCancel()
		fbReq, reqErr := http.NewRequestWithContext(fbCtx, http.MethodGet, fallbackURL, nil)
		if reqErr == nil {
			fbReq.Header.Set("User-Agent", "HS-PRX-Probe/1.6")
			fbStart := time.Now()
			p.probeBytesUp.Add(256)
			fbResp, fbErr := fbClient.Do(fbReq)
			if fbErr == nil {
				nRead, readErr := io.Copy(io.Discard, io.LimitReader(fbResp.Body, maxDrainBytes+1))
				_ = fbResp.Body.Close()
				p.probeBytesDown.Add(nRead + 256)
				if (readErr == nil || errors.Is(readErr, io.EOF)) && isProbeStatusAcceptable(fallbackURL, fbResp.StatusCode) {
					ms := time.Since(fbStart).Milliseconds()
					if ms < 1 {
						ms = 1
					}
					return ms, nil
				}
			}
		}
		return 0, err
	}

	// 2. Steady-state follow-up samples on the warmed tunnel (only counted as warm when truly reused).
	warmSamples := make([]int64, 0, 3)
	coldSamples := []int64{coldMS}
	perWarmBudget := minDuration(timeout, 2500*time.Millisecond)
	if canReuse && remainingBudget(overallCtx, totalBudget) > 300*time.Millisecond {
		if w1, canReuse1, reused1, err1 := doOnce(minDuration(perWarmBudget, remainingBudget(overallCtx, totalBudget))); err1 == nil {
			if reused1 {
				warmSamples = append(warmSamples, w1)
			} else {
				coldSamples = append(coldSamples, w1)
			}
			if canReuse1 && reused1 && remainingBudget(overallCtx, totalBudget) > maxInt64Dur(w1*2+120, 280) {
				if w2, canReuse2, reused2, err2 := doOnce(minDuration(perWarmBudget, remainingBudget(overallCtx, totalBudget))); err2 == nil {
					if reused2 {
						warmSamples = append(warmSamples, w2)
					} else {
						coldSamples = append(coldSamples, w2)
					}
					if len(warmSamples) == 2 {
						diff := absInt64(warmSamples[0] - warmSamples[1])
						base := minInt64(warmSamples[0], warmSamples[1])
						if canReuse2 && diff > maxInt64(20, base/4) && remainingBudget(overallCtx, totalBudget) > maxInt64Dur(base*2+120, 280) {
							if w3, _, reused3, err3 := doOnce(minDuration(perWarmBudget, remainingBudget(overallCtx, totalBudget))); err3 == nil && reused3 {
								warmSamples = append(warmSamples, w3)
							} else if errors.Is(err3, ErrCoreNotRunning) {
								return 0, err3
							}
						}
					}
				} else if errors.Is(err2, ErrCoreNotRunning) {
					return 0, err2
				}
			}
		} else if errors.Is(err1, ErrCoreNotRunning) {
			return 0, err1
		}
	}

	if len(warmSamples) == 0 {
		// Server closed connection or body prevented reuse: take one more cold sample if budget allows.
		if len(coldSamples) == 1 && remainingBudget(overallCtx, totalBudget) > maxInt64Dur(coldMS+250, 400) {
			if s2, _, _, err2 := doOnce(minDuration(perWarmBudget, remainingBudget(overallCtx, totalBudget))); err2 == nil {
				coldSamples = append(coldSamples, s2)
			} else if errors.Is(err2, ErrCoreNotRunning) {
				return 0, err2
			}
		}
		return stableLatencyValue(coldSamples), nil
	}

	steadyMS := stableLatencyValue(warmSamples)
	// Mild cold-connect penalty only when tunnel establishment was disproportionately sluggish
	// (e.g. severe packet loss during handshake), so lossy nodes don't hide behind a lucky warm RTT.
	if coldMS > 1200 && coldMS > steadyMS*5 {
		penalty := (coldMS - steadyMS*4) / 5
		if penalty > 150 {
			penalty = 150
		}
		steadyMS += penalty
	}
	if steadyMS < 1 {
		steadyMS = 1
	}
	return steadyMS, nil
}

func remainingBudget(ctx context.Context, fallback time.Duration) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		return time.Until(deadline)
	}
	return fallback
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxInt64Dur(msA, msB int64) time.Duration {
	if msA > msB {
		return time.Duration(msA) * time.Millisecond
	}
	return time.Duration(msB) * time.Millisecond
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// stableLatencyValue computes a spike-resistant latency estimate from 1..N samples.
// For 2 samples it returns their rounded mean; for 3+ samples it returns the median.
func stableLatencyValue(samples []int64) int64 {
	if len(samples) == 0 {
		return 0
	}
	if len(samples) == 1 {
		return samples[0]
	}
	cp := append([]int64(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	if len(cp) == 2 {
		return (cp[0] + cp[1] + 1) / 2
	}
	return cp[len(cp)/2]
}

// SpeedTest measures real download throughput over the specified AnyTLS node via sing-box's
// per-node probe inbound, trying multiple reliable global CDN endpoints with bounded time and size.
func (p *SingboxProber) SpeedTest(ctx context.Context, nodeID string, timeout time.Duration) (SpeedResult, error) {
	addr, secret, gen, ok := p.Manager.ProbeEndpoint()
	if !ok {
		return SpeedResult{}, ErrCoreNotRunning
	}
	if timeout <= 0 {
		timeout = defaultSpeedTestWindow
	}
	urls := p.SpeedTestURLs
	if len(urls) == 0 {
		urls = DefaultSpeedTestURLs
	}

	proxyURL := &url.URL{
		Scheme: "http",
		User:   url.UserPassword(singbox.NodeTag(nodeID), secret),
		Host:   addr,
	}

	var lastErr error
	for _, rawURL := range urls {
		if ctx.Err() != nil {
			return SpeedResult{}, ctx.Err()
		}
		res, err := p.speedTestOneURL(ctx, proxyURL, gen, rawURL, timeout)
		if err == nil {
			return res, nil
		}
		if errors.Is(err, ErrCoreNotRunning) || errors.Is(err, context.Canceled) {
			return SpeedResult{}, err
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("无可用测速源")
	}
	return SpeedResult{}, lastErr
}

func (p *SingboxProber) speedTestOneURL(ctx context.Context, proxyURL *url.URL, gen uint64, rawURL string, window time.Duration) (SpeedResult, error) {
	connectTimeout := 6 * time.Second
	if window > 0 && window < connectTimeout {
		connectTimeout = window
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: connectTimeout,
	}
	defer tr.CloseIdleConnections()

	totalTimeout := connectTimeout + window + 2*time.Second
	reqCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	client := &http.Client{
		Transport: tr,
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return SpeedResult{}, err
	}
	req.Header.Set("User-Agent", "HS-PRX-SpeedTest/1.6")
	req.Header.Set("Cache-Control", "no-cache")

	p.probeBytesUp.Add(512)
	resp, err := client.Do(req)
	if err != nil {
		if _, _, curGen, stillOK := p.Manager.ProbeEndpoint(); !stillOK || curGen != gen {
			return SpeedResult{}, ErrCoreNotRunning
		}
		return SpeedResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SpeedResult{}, fmt.Errorf("测速源返回 HTTP %d", resp.StatusCode)
	}

	// Start throughput measurement AFTER response headers arrive (excludes TTFB/handshake).
	readDeadline := time.Now().Add(window)
	readTimer := time.AfterFunc(window, cancel)
	defer readTimer.Stop()

	start := time.Now()
	buf := make([]byte, 32*1024)
	var totalBytes int64
	for totalBytes < defaultSpeedTestMaxB {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			totalBytes += int64(n)
			p.probeBytesDown.Add(int64(n))
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) || errors.Is(rerr, context.Canceled) || errors.Is(rerr, context.DeadlineExceeded) {
				break
			}
			if totalBytes >= 64*1024 {
				break
			}
			return SpeedResult{}, rerr
		}
		if time.Now().After(readDeadline) {
			break
		}
	}
	elapsed := time.Since(start)
	if totalBytes == 0 {
		return SpeedResult{}, errors.New("测速未收到有效数据")
	}
	if elapsed < 10*time.Millisecond {
		elapsed = 10 * time.Millisecond
	}
	sec := elapsed.Seconds()
	bps := int64(math.Round(float64(totalBytes) / sec))
	mbps := math.Round((float64(totalBytes)*8.0/(sec*1_000_000.0))*100) / 100
	return SpeedResult{
		BytesPerSec: bps,
		Mbps:        mbps,
		Bytes:       totalBytes,
		DurationMS:  elapsed.Milliseconds(),
	}, nil
}

// LookupNodeGeo discovers the node's geographic country & flag emoji.
// When proxyHealthy is true and sing-box is running, it queries lightweight GeoIP endpoints
// through the node's own AnyTLS outbound to identify the real egress IP's country;
// otherwise (or on failure) it falls back to resolving the upstream server's IP address.
func (p *SingboxProber) LookupNodeGeo(ctx context.Context, nodeID string, server string, proxyHealthy bool, timeout time.Duration) (geoip.Info, error) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	counter := func(up, down int64) {
		if up > 0 {
			p.probeBytesUp.Add(up)
		}
		if down > 0 {
			p.probeBytesDown.Add(down)
		}
	}
	if proxyHealthy && p.Manager != nil {
		if addr, secret, _, ok := p.Manager.ProbeEndpoint(); ok {
			proxyURL := &url.URL{
				Scheme: "http",
				User:   url.UserPassword(singbox.NodeTag(nodeID), secret),
				Host:   addr,
			}
			if info, err := geoip.LookupViaProxy(ctx, proxyURL, timeout, counter); err == nil && info.CountryCode != "" {
				return info, nil
			}
		}
	}
	return geoip.LookupServerHost(ctx, server, timeout)
}

type timedLatency struct {
	ms int64
	at time.Time
}

type Monitor struct {
	mu               sync.RWMutex
	cfg              config.Config
	cfgGen           uint64
	topoGen          uint64 // Incremented ONLY on pause or node/endpoint/group topology changes (not alert/desktop saves)
	prober           Prober
	switcher         Switcher
	notifier         *notify.Dispatcher
	netChecker       NetworkChecker
	passiveLiveness  func(nodeID string, coreGen uint64, maxAge time.Duration) bool
	coreGenFn        func() uint64
	network          NetworkState
	systemSleep      bool
	wakeGraceEnd     time.Time
	startupGrace     time.Time
	nodes            map[string]*NodeStatus
	latHistory       map[string][]timedLatency
	endpoints        map[string]*EndpointStatus
	lastFastAt       map[string]time.Time
	lastFailoverAt   map[string]time.Time
	fastestWinCand   map[string]string
	fastestWinStreak map[string]int
	lastBgProbeAt    map[string]time.Time
	lastBgTCPAt      map[string]time.Time
	onStateDelta     func()
	paused           bool
	progress         ProbeProgress

	wakeSignal  chan struct{}
	loopMu      sync.Mutex
	loopCancel  context.CancelFunc
	probeMu     sync.Mutex
	evalMu      sync.Mutex
	batchMu     sync.Mutex
	batchSeq    uint64
	batchCancel context.CancelFunc

	geoMu       sync.Mutex
	geoCache    *geoip.Cache
	geoSem      chan struct{}
	geoInFlight map[string]bool
	geoCtx      context.Context
	geoCancel   context.CancelFunc
}

func NewMonitor(cfg config.Config, prober Prober, switcher Switcher, notifier *notify.Dispatcher) *Monitor {
	m := &Monitor{
		prober:           prober,
		switcher:         switcher,
		notifier:         notifier,
		network:          NetworkState{Online: true},
		nodes:            map[string]*NodeStatus{},
		latHistory:       map[string][]timedLatency{},
		endpoints:        map[string]*EndpointStatus{},
		lastFastAt:       map[string]time.Time{},
		lastFailoverAt:   map[string]time.Time{},
		fastestWinCand:   map[string]string{},
		fastestWinStreak: map[string]int{},
		lastBgProbeAt:    map[string]time.Time{},
		lastBgTCPAt:      map[string]time.Time{},
		wakeSignal:       make(chan struct{}, 1),
		geoSem:           make(chan struct{}, 4),
		geoInFlight:      map[string]bool{},
	}
	m.UpdateConfig(cfg)
	return m
}

// SetPassiveLiveness wires genuine observed user download activity (matched to running core generation)
// so transient probe timeouts during saturated downloads do not falsely kill active connections.
func (m *Monitor) SetPassiveLiveness(coreGenFn func() uint64, recentDownFn func(nodeID string, coreGen uint64, maxAge time.Duration) bool) {
	m.mu.Lock()
	m.coreGenFn = coreGenFn
	m.passiveLiveness = recentDownFn
	m.mu.Unlock()
}

// SetNetworkChecker attaches a local network / direct internet reachability checker so
// host Wi-Fi disconnects, ISP outages, and sleep/wake transitions never trigger false node-down alerts.
func (m *Monitor) SetNetworkChecker(nc NetworkChecker) {
	m.mu.Lock()
	m.netChecker = nc
	m.mu.Unlock()
}

// NetworkState returns the latest observed host network connectivity state.
func (m *Monitor) NetworkState() NetworkState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.network
}

func (m *Monitor) triggerWakeSignal() {
	select {
	case m.wakeSignal <- struct{}{}:
	default:
	}
}

func (m *Monitor) resetPendingFailuresLocked() {
	for _, st := range m.nodes {
		if st == nil {
			continue
		}
		if st.Status != StatusDown {
			st.ConsecutiveFails = 0
		}
	}
}

func (m *Monitor) markHostOffline(reason string) bool {
	if reason == "" {
		reason = NetReasonNoInternet
	}
	m.mu.Lock()
	changed := m.network.Online || m.network.Reason != reason
	m.network = NetworkState{
		Online:    false,
		Reason:    reason,
		Message:   NetworkMessage(reason),
		UpdatedAt: time.Now(),
	}
	m.resetPendingFailuresLocked()
	m.mu.Unlock()
	return changed
}

func (m *Monitor) markHostOnline() bool {
	m.mu.Lock()
	changed := !m.network.Online || m.network.Reason != NetReasonOnline
	m.network = NetworkState{
		Online:    true,
		Reason:    NetReasonOnline,
		Message:   "",
		UpdatedAt: time.Now(),
	}
	m.systemSleep = false
	m.wakeGraceEnd = time.Time{}
	m.startupGrace = time.Time{}
	m.mu.Unlock()
	return changed
}

func (m *Monitor) isSystemSleeping() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.systemSleep
}

func (m *Monitor) inWakeOrStartupGrace() bool {
	now := time.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return now.Before(m.wakeGraceEnd) || now.Before(m.startupGrace)
}

func (m *Monitor) getNetChecker() NetworkChecker {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.netChecker
}

// NotifySystemSleep pauses fault accumulation when the host is about to sleep (e.g. macOS lid close).
func (m *Monitor) NotifySystemSleep() {
	m.mu.Lock()
	m.systemSleep = true
	m.network = NetworkState{
		Online:    false,
		Reason:    NetReasonSystemSleep,
		Message:   NetworkMessage(NetReasonSystemSleep),
		UpdatedAt: time.Now(),
	}
	m.resetPendingFailuresLocked()
	m.mu.Unlock()
	m.fireDelta()
}

// NotifySystemWake ends sleep mode, opens a grace window for Wi-Fi / DHCP / route recovery,
// and nudges the monitor loop to re-verify connectivity once the network settles.
func (m *Monitor) NotifySystemWake(grace time.Duration) {
	if grace <= 0 {
		grace = 15 * time.Second
	}
	nc := m.getNetChecker()
	if resetter, ok := nc.(interface{ ResetCache() }); ok {
		resetter.ResetCache()
	}

	now := time.Now()
	m.mu.Lock()
	m.systemSleep = false
	if end := now.Add(grace); end.After(m.wakeGraceEnd) {
		m.wakeGraceEnd = end
	}
	m.network = NetworkState{
		Online:    false,
		Reason:    NetReasonSystemWake,
		Message:   NetworkMessage(NetReasonSystemWake),
		UpdatedAt: now,
	}
	m.resetPendingFailuresLocked()
	m.mu.Unlock()

	m.fireDelta()
	m.triggerWakeSignal()
}

// applyWakeGraceInline applies the OS sleep/wake grace window directly inside the monitor loop
// without enqueuing a redundant wakeSignal for the next iteration.
func (m *Monitor) applyWakeGraceInline(grace time.Duration) {
	if grace <= 0 {
		grace = 15 * time.Second
	}
	nc := m.getNetChecker()
	if resetter, ok := nc.(interface{ ResetCache() }); ok {
		resetter.ResetCache()
	}
	now := time.Now()
	m.mu.Lock()
	m.systemSleep = false
	if end := now.Add(grace); end.After(m.wakeGraceEnd) {
		m.wakeGraceEnd = end
	}
	m.network = NetworkState{
		Online:    false,
		Reason:    NetReasonSystemWake,
		Message:   NetworkMessage(NetReasonSystemWake),
		UpdatedAt: now,
	}
	m.resetPendingFailuresLocked()
	m.mu.Unlock()
	m.fireDelta()
}

// NotifyNetworkPathChanged propagates real-time OS network path events (e.g. macOS NWPathMonitor).
func (m *Monitor) NotifyNetworkPathChanged(online bool) {
	nc := m.getNetChecker()
	if updater, ok := nc.(interface{ SetOSPathOnline(bool) }); ok {
		updater.SetOSPathOnline(online)
	}

	if !online {
		changed := m.markHostOffline(NetReasonNoInterface)
		if changed {
			m.fireDelta()
		}
		return
	}

	now := time.Now()
	m.mu.Lock()
	wasOffline := !m.network.Online
	m.systemSleep = false
	// Brief settle window while Wi-Fi finishes DHCP/DNS/route convergence; cleared immediately on first healthy probe.
	if end := now.Add(8 * time.Second); end.After(m.wakeGraceEnd) {
		m.wakeGraceEnd = end
	}
	m.resetPendingFailuresLocked()
	m.mu.Unlock()

	if wasOffline {
		m.triggerWakeSignal()
		m.fireDelta()
	}
}

// shouldSuppressFaultsAfterAllFailed checks whether an all-failed probe batch is actually caused
// by local host disconnection, sleep, or wake/startup network convergence rather than proxy node outages.
func (m *Monitor) shouldSuppressFaultsAfterAllFailed(ctx context.Context) bool {
	if m.isSystemSleeping() {
		return true
	}
	nc := m.getNetChecker()
	inGrace := m.inWakeOrStartupGrace()
	if nc != nil {
		if online, reason := nc.CheckInternetReachable(ctx); !online {
			if m.markHostOffline(reason) {
				m.fireDelta()
			}
			return true
		}
		// Host internet IS reachable. During an explicit sleep/wake/startup grace window,
		// still avoid counting transient first-second failures while sing-box sockets recover.
		if inGrace {
			return true
		}
		if m.markHostOnline() {
			m.fireDelta()
		}
		return false
	}
	return inGrace
}

// shouldSuppressAllDown acts as the final safety gate before marking any endpoint AllDown
// and triggering critical OS popups/notifications.
func (m *Monitor) shouldSuppressAllDown(ctx context.Context) bool {
	if m.isSystemSleeping() || m.inWakeOrStartupGrace() {
		return true
	}
	nc := m.getNetChecker()
	if nc != nil {
		if online, reason := nc.CheckInternetReachable(ctx); !online {
			if m.markHostOffline(reason) {
				m.fireDelta()
			}
			return true
		}
		if m.markHostOnline() {
			m.fireDelta()
		}
	}
	return !m.NetworkState().Online
}

// SetGeoCache attaches a persistent GeoIP cache and pre-populates known node country flags immediately.
func (m *Monitor) SetGeoCache(cache *geoip.Cache) {
	m.geoMu.Lock()
	m.geoCache = cache
	m.geoMu.Unlock()

	if cache == nil {
		return
	}
	m.mu.Lock()
	for _, n := range m.cfg.Nodes {
		st, ok := m.nodes[n.ID]
		if !ok || st == nil {
			continue
		}
		if info, manual := geoip.ManualInfo(n.CountryCode); manual {
			applyGeoToStatus(st, info)
			continue
		}
		if info, hit := cache.Get(n.ID, nodeServerKey(n)); hit {
			applyGeoToStatus(st, info)
		}
	}
	m.mu.Unlock()
}

func nodeServerKey(n config.Node) string {
	return fmt.Sprintf("%s:%d", strings.TrimSpace(n.Server), n.Port)
}

func applyGeoToStatus(st *NodeStatus, info geoip.Info) {
	if st == nil || info.CountryCode == "" {
		return
	}
	st.CountryCode = info.CountryCode
	st.CountryName = info.CountryName
	st.CountryFlag = info.Flag
	if info.IP != "" || info.Source != geoip.SourceManual {
		st.ExitIP = info.IP
	}
	st.GeoSource = info.Source
}

func (m *Monitor) scheduleGeoLookup(n config.Node, proxyHealthy bool) {
	if _, manual := geoip.ManualInfo(n.CountryCode); manual {
		return
	}
	locator, ok := m.prober.(GeoLocator)
	if !ok || strings.TrimSpace(n.Server) == "" {
		return
	}
	sKey := nodeServerKey(n)

	m.geoMu.Lock()
	cache := m.geoCache
	if cache != nil {
		if info, hit := cache.Get(n.ID, sKey); hit && geoip.IsFresh(info, proxyHealthy) {
			m.geoMu.Unlock()
			return
		}
	}
	if m.geoInFlight[n.ID] {
		m.geoMu.Unlock()
		return
	}
	runCtx := m.geoCtx
	if runCtx == nil {
		runCtx = context.Background()
	}
	if runCtx.Err() != nil {
		m.geoMu.Unlock()
		return
	}
	m.geoInFlight[n.ID] = true
	m.geoMu.Unlock()

	go func() {
		defer func() {
			m.geoMu.Lock()
			delete(m.geoInFlight, n.ID)
			m.geoMu.Unlock()
		}()
		select {
		case m.geoSem <- struct{}{}:
			defer func() { <-m.geoSem }()
		case <-runCtx.Done():
			return
		}

		reqCtx, cancel := context.WithTimeout(runCtx, 8*time.Second)
		info, err := locator.LookupNodeGeo(reqCtx, n.ID, n.Server, proxyHealthy, 6*time.Second)
		cancel()
		if err != nil || info.CountryCode == "" || runCtx.Err() != nil {
			return
		}
		info.ServerKey = sKey
		if cache != nil {
			cache.Put(n.ID, info)
		}

		changed := false
		m.mu.Lock()
		// Never overwrite a manual country code or apply stale GeoIP after node server/port changed.
		if curNode, found := m.cfg.FindNode(n.ID); found {
			if nodeServerKey(curNode) != sKey {
				m.mu.Unlock()
				return
			}
			if _, manual := geoip.ManualInfo(curNode.CountryCode); manual {
				m.mu.Unlock()
				return
			}
		} else {
			m.mu.Unlock()
			return
		}
		if st, exists := m.nodes[n.ID]; exists && st != nil {
			if st.CountryCode != info.CountryCode || st.ExitIP != info.IP || st.GeoSource != info.Source {
				applyGeoToStatus(st, info)
				changed = true
			}
		}
		m.mu.Unlock()
		if changed {
			m.fireDelta()
		}
	}()
}

// RefreshGeoForNode asynchronously resolves GeoIP for a single node (skipped if manually overridden).
func (m *Monitor) RefreshGeoForNode(nodeID string) {
	m.mu.RLock()
	n, ok := m.cfg.FindNode(nodeID)
	healthy := false
	if st, exists := m.nodes[nodeID]; exists && st != nil && st.Status == StatusHealthy {
		healthy = true
	}
	m.mu.RUnlock()
	if !ok {
		return
	}
	m.scheduleGeoLookup(n, healthy)
}

// RefreshGeoForAll asynchronously resolves country flags for nodes missing fresh GeoIP records.
func (m *Monitor) RefreshGeoForAll() {
	m.mu.RLock()
	nodes := append([]config.Node(nil), m.cfg.Nodes...)
	healthyMap := make(map[string]bool, len(m.nodes))
	for id, st := range m.nodes {
		if st != nil && st.Status == StatusHealthy {
			healthyMap[id] = true
		}
	}
	m.mu.RUnlock()
	for _, n := range nodes {
		m.scheduleGeoLookup(n, healthyMap[n.ID])
	}
}

func (m *Monitor) SetOnStateChange(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStateDelta = fn
}

// SetPaused temporarily suspends applying probe results during controlled core reloads.
func (m *Monitor) SetPaused(p bool) {
	m.mu.Lock()
	m.paused = p
	if p {
		m.cfgGen++
		m.topoGen++
	}
	m.mu.Unlock()
}

// ReconcileSelectors queries sing-box's live selector state for every enabled bound endpoint
// so Monitor.ActiveNodeID never drifts out of sync with the live core.
func (m *Monitor) ReconcileSelectors(ctx context.Context) {
	reader, ok := m.switcher.(SelectorReader)
	if !ok || reader == nil {
		return
	}
	m.evalMu.Lock()
	defer m.evalMu.Unlock()

	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return
	}
	startTopoGen := m.topoGen
	cfg := m.cfg.Clone()
	m.mu.RUnlock()

	nodeMap := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodeMap[n.ID] = n
	}

	changed := false
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		queue := filterEnabledNodes(cfg.EffectiveEndpointNodeIDs(ep), nodeMap)
		if len(queue) == 0 {
			continue
		}
		liveID, err := reader.GetSelectedNode(ctx, ep.ID)
		if err != nil || liveID == "" || !containsString(queue, liveID) {
			continue
		}
		m.mu.Lock()
		if !m.paused && m.topoGen == startTopoGen {
			if st, exists := m.endpoints[ep.ID]; exists && st != nil && !st.ManualPinned && st.ActiveNodeID != liveID {
				st.ActiveNodeID = liveID
				changed = true
			}
		}
		m.mu.Unlock()
	}
	if changed {
		m.fireDelta()
	}
}

// PreviewActiveMap computes the endpoint -> active node map that UpdateConfig(next) will select,
// without mutating Monitor state, so pre-reload sing-box compilation uses the new priority order.
func (m *Monitor) PreviewActiveMap(nextCfg config.Config) map[string]string {
	normalized := nextCfg.Clone()
	normalized.Normalize()

	m.mu.RLock()
	defer m.mu.RUnlock()

	prevCfg := m.cfg
	prevValidNodes := make(map[string]config.Node, len(prevCfg.Nodes))
	for _, n := range prevCfg.Nodes {
		prevValidNodes[n.ID] = n
	}
	nextValidNodes := make(map[string]config.Node, len(normalized.Nodes))
	for _, n := range normalized.Nodes {
		nextValidNodes[n.ID] = n
	}

	out := make(map[string]string, len(normalized.Endpoints))
	for _, ep := range normalized.Endpoints {
		enabledBound := filterEnabledNodes(normalized.EffectiveEndpointNodeIDs(ep), nextValidNodes)
		if len(enabledBound) == 0 {
			continue
		}
		var curActive string
		var manualPinned bool
		if st, ok := m.endpoints[ep.ID]; ok && st != nil {
			curActive = st.ActiveNodeID
			manualPinned = st.ManualPinned
		}
		prevFirst := ""
		var prevBound []string
		if prevEp, ok := prevCfg.FindEndpoint(ep.ID); ok {
			prevBound = filterEnabledNodes(prevCfg.EffectiveEndpointNodeIDs(prevEp), prevValidNodes)
			if len(prevBound) > 0 {
				prevFirst = prevBound[0]
			}
		}
		queueChanged := !stringSlicesEqual(prevBound, enabledBound)
		curStrategy := endpointGroupStrategy(normalized, ep)
		if !containsString(enabledBound, curActive) {
			curActive = m.pickBestActiveLocked(enabledBound, curStrategy)
		} else if queueChanged && prevFirst != "" && prevFirst != enabledBound[0] && !manualPinned {
			curActive = m.pickBestActiveLocked(enabledBound, curStrategy)
		}
		if curActive != "" {
			out[ep.ID] = curActive
		}
	}
	return out
}

func (m *Monitor) UpdateConfig(cfg config.Config) {
	m.geoMu.Lock()
	cache := m.geoCache
	m.geoMu.Unlock()

	m.mu.Lock()
	prevCfg := m.cfg
	prevValidNodes := make(map[string]config.Node, len(prevCfg.Nodes))
	for _, n := range prevCfg.Nodes {
		prevValidNodes[n.ID] = n
	}

	normalizedCfg := cfg.Clone()
	normalizedCfg.Normalize()
	topoChanged := topologyChanged(prevCfg, normalizedCfg)
	m.cfg = normalizedCfg
	m.cfgGen++
	if topoChanged {
		m.topoGen++
	}

	validNodes := make(map[string]config.Node, len(m.cfg.Nodes))
	validNodeIDs := make(map[string]struct{}, len(m.cfg.Nodes))
	for _, n := range m.cfg.Nodes {
		validNodes[n.ID] = n
		validNodeIDs[n.ID] = struct{}{}
		st, exists := m.nodes[n.ID]
		if !exists {
			st = &NodeStatus{
				NodeID: n.ID,
				Status: StatusUnknown,
			}
			m.nodes[n.ID] = st
		} else if prev, hadPrev := prevValidNodes[n.ID]; hadPrev && nodeConnectionChanged(prev, n) {
			// Reset ALL connection-dependent health state when server/port/TLS/auth/pool parameters change
			// so a newly pointed server never inherits stale down status or old latency.
			delete(m.latHistory, n.ID)
			delete(m.lastBgProbeAt, n.ID)
			delete(m.lastBgTCPAt, n.ID)
			st.Status = StatusUnknown
			st.LatencyMS = 0
			st.SmoothedLatencyMS = 0
			st.LatencyJitterMS = 0
			st.ConsecutiveFails = 0
			st.ConsecutiveOK = 0
			st.LastError = ""
			st.LastOKAt = time.Time{}
			st.LastRealProbeAt = time.Time{}
			st.LastRealSuccessAt = time.Time{}
		}
		if info, manual := geoip.ManualInfo(n.CountryCode); manual {
			applyGeoToStatus(st, info)
			continue
		}
		if cache != nil {
			if info, hit := cache.Get(n.ID, nodeServerKey(n)); hit {
				applyGeoToStatus(st, info)
			} else if st.CountryCode != "" {
				// Server changed or manual country cleared -> clear stale flag until re-resolved.
				st.CountryCode = ""
				st.CountryName = ""
				st.CountryFlag = ""
				st.ExitIP = ""
				st.GeoSource = ""
			}
		} else if st.GeoSource == geoip.SourceManual {
			st.CountryCode = ""
			st.CountryName = ""
			st.CountryFlag = ""
			st.GeoSource = ""
		}
	}
	for id := range m.nodes {
		if _, ok := validNodes[id]; !ok {
			delete(m.nodes, id)
			delete(m.latHistory, id)
			delete(m.lastBgProbeAt, id)
			delete(m.lastBgTCPAt, id)
		}
	}

	validEps := make(map[string]struct{}, len(m.cfg.Endpoints))
	for _, ep := range m.cfg.Endpoints {
		validEps[ep.ID] = struct{}{}
		enabledBound := filterEnabledNodes(m.cfg.EffectiveEndpointNodeIDs(ep), validNodes)
		st, exists := m.endpoints[ep.ID]
		if !exists {
			st = &EndpointStatus{EndpointID: ep.ID}
			m.endpoints[ep.ID] = st
		}
		if !ep.Enabled || len(enabledBound) == 0 {
			st.ActiveNodeID = ""
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
			continue
		}

		prevFirst := ""
		var prevBound []string
		if prevEp, ok := prevCfg.FindEndpoint(ep.ID); ok {
			prevBound = filterEnabledNodes(prevCfg.EffectiveEndpointNodeIDs(prevEp), prevValidNodes)
			if len(prevBound) > 0 {
				prevFirst = prevBound[0]
			}
		}

		queueChanged := !stringSlicesEqual(prevBound, enabledBound)
		curStrategy := endpointGroupStrategy(m.cfg, ep)
		if !containsString(enabledBound, st.ActiveNodeID) {
			st.ActiveNodeID = m.pickBestActiveLocked(enabledBound, curStrategy)
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
		} else if queueChanged && prevFirst != "" && prevFirst != enabledBound[0] && !st.ManualPinned {
			// Primary node in group or port queue changed -> follow new priority order immediately.
			st.ActiveNodeID = m.pickBestActiveLocked(enabledBound, curStrategy)
		}
		// If user moved a node to #1 (changing the primary), unpin previous manual choice so new primary order takes effect.
		if queueChanged && prevFirst != "" && prevFirst != enabledBound[0] && st.ActiveNodeID == enabledBound[0] {
			st.ManualPinned = false
		}
	}
	for id := range m.endpoints {
		if _, ok := validEps[id]; !ok {
			delete(m.endpoints, id)
			delete(m.lastFastAt, id)
			delete(m.lastFailoverAt, id)
			delete(m.fastestWinCand, id)
			delete(m.fastestWinStreak, id)
		}
	}
	m.mu.Unlock()

	if cache != nil {
		cache.Prune(validNodeIDs)
	}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const fastestSwitchToleranceMS int64 = 25

func fastestSwitchMargin(curScore int64) int64 {
	rel := curScore * 15 / 100
	if rel > fastestSwitchToleranceMS {
		return rel
	}
	return fastestSwitchToleranceMS
}

func endpointGroupStrategy(cfg config.Config, ep config.Endpoint) string {
	if ep.GroupID != "" {
		if g, ok := cfg.FindGroup(ep.GroupID); ok && g.Strategy == config.GroupStrategyFastest {
			return config.GroupStrategyFastest
		}
	}
	return config.GroupStrategyOrder
}

func nodeConnectionChanged(a, b config.Node) bool {
	return a.Server != b.Server || a.Port != b.Port || a.SNI != b.SNI ||
		a.Password != b.Password || a.Insecure != b.Insecure || a.Fingerprint != b.Fingerprint ||
		a.Enabled != b.Enabled ||
		a.IdleSessionCheckInterval != b.IdleSessionCheckInterval ||
		a.IdleSessionTimeout != b.IdleSessionTimeout ||
		a.MinIdleSession != b.MinIdleSession ||
		!stringSlicesEqual(a.ALPN, b.ALPN)
}

func topologyChanged(a, b config.Config) bool {
	if len(a.Groups) != len(b.Groups) || len(a.Nodes) != len(b.Nodes) || len(a.Endpoints) != len(b.Endpoints) {
		return true
	}
	for i := range a.Groups {
		if a.Groups[i].ID != b.Groups[i].ID || a.Groups[i].Strategy != b.Groups[i].Strategy {
			return true
		}
	}
	for i := range a.Nodes {
		if a.Nodes[i].ID != b.Nodes[i].ID || a.Nodes[i].GroupID != b.Nodes[i].GroupID || nodeConnectionChanged(a.Nodes[i], b.Nodes[i]) {
			return true
		}
	}
	for i := range a.Endpoints {
		if a.Endpoints[i].ID != b.Endpoints[i].ID || a.Endpoints[i].Enabled != b.Endpoints[i].Enabled ||
			a.Endpoints[i].GroupID != b.Endpoints[i].GroupID || !stringSlicesEqual(a.Endpoints[i].NodeIDs, b.Endpoints[i].NodeIDs) {
			return true
		}
	}
	return false
}

// nodeEffectiveScoreLocked returns a latency score based on the node's smoothed latency
// (median over the recent window, rejecting single-sample spikes) plus a bounded jitter penalty
// so consistently fast nodes beat spiky ones.
func (m *Monitor) nodeEffectiveScoreLocked(nodeID string) int64 {
	st, ok := m.nodes[nodeID]
	if !ok || st == nil {
		return 0
	}
	base := st.SmoothedLatencyMS
	if base <= 0 {
		base = st.LatencyMS
	}
	if base <= 0 {
		return 0
	}
	penalty := st.LatencyJitterMS / 4
	if penalty > 25 {
		penalty = 25
	}
	return base + penalty
}

// pickFastestHealthyLocked returns the healthy node in queue with the lowest effective latency score
// and its display latency (LatencyMS). Ties preserve queue order.
func (m *Monitor) pickFastestHealthyLocked(queue []string) (string, int64) {
	bestID := ""
	var bestScore int64
	var bestDisplayMS int64
	firstHealthy := ""
	for _, nid := range queue {
		st, ok := m.nodes[nid]
		if !ok || st == nil || st.Status != StatusHealthy {
			continue
		}
		if firstHealthy == "" {
			firstHealthy = nid
		}
		score := m.nodeEffectiveScoreLocked(nid)
		if score > 0 && (bestID == "" || score < bestScore) {
			bestID = nid
			bestScore = score
			bestDisplayMS = st.LatencyMS
		}
	}
	if bestID != "" {
		return bestID, bestDisplayMS
	}
	return firstHealthy, 0
}

func (m *Monitor) pickBestActiveLocked(queue []string, strategy string) string {
	if len(queue) == 0 {
		return ""
	}
	if strategy == config.GroupStrategyFastest {
		if fastestID, _ := m.pickFastestHealthyLocked(queue); fastestID != "" {
			return fastestID
		}
	}
	firstNonDown := ""
	for _, nid := range queue {
		st := m.nodeStatusLocked(nid)
		if st == StatusHealthy {
			return nid
		}
		if st != StatusDown && firstNonDown == "" {
			firstNonDown = nid
		}
	}
	if firstNonDown != "" {
		return firstNonDown
	}
	return queue[0]
}

func (m *Monitor) ActiveMap() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]string, len(m.endpoints))
	for id, st := range m.endpoints {
		if st.ActiveNodeID != "" {
			out[id] = st.ActiveNodeID
		}
	}
	return out
}

func (m *Monitor) NodeStatuses() map[string]NodeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]NodeStatus, len(m.nodes))
	for id, st := range m.nodes {
		out[id] = *st
	}
	return out
}

func (m *Monitor) EndpointStatuses() map[string]EndpointStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]EndpointStatus, len(m.endpoints))
	for id, st := range m.endpoints {
		out[id] = *st
	}
	return out
}

func (m *Monitor) ManualSelect(ctx context.Context, endpointID, nodeID string) error {
	m.evalMu.Lock()
	defer m.evalMu.Unlock()

	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return ErrCoreNotRunning
	}
	gen := m.topoGen
	ep, ok := m.cfg.FindEndpoint(endpointID)
	node, nodeOK := m.cfg.FindNode(nodeID)
	nodeSt := m.nodeStatusLocked(nodeID)
	nodeMap := make(map[string]config.Node, len(m.cfg.Nodes))
	for _, n := range m.cfg.Nodes {
		nodeMap[n.ID] = n
	}
	effectiveNodes := filterEnabledNodes(m.cfg.EffectiveEndpointNodeIDs(ep), nodeMap)
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("未找到代理端口 %q", endpointID)
	}
	if !nodeOK || !node.Enabled {
		return fmt.Errorf("节点 %q 不存在或已停用", nodeID)
	}
	if !containsString(effectiveNodes, nodeID) {
		return fmt.Errorf("节点 %q 未绑定到端口 %q", nodeID, endpointID)
	}
	if m.switcher != nil {
		if err := m.switcher.SelectOutbound(ctx, endpointID, nodeID); err != nil {
			return err
		}
	}

	m.mu.Lock()
	if m.paused || m.topoGen != gen {
		m.mu.Unlock()
		// Reconcile asynchronously in case selector mutated right before a reload/topology update.
		go m.ReconcileSelectors(context.Background())
		return errors.New("手动切换期间内核已重载，请重试")
	}
	st, ok := m.endpoints[endpointID]
	if !ok {
		st = &EndpointStatus{EndpointID: endpointID}
		m.endpoints[endpointID] = st
	}
	st.ActiveNodeID = nodeID
	// Pin manual choice so AutoRecover / fastest-switch won't immediately snap back until the chosen node fails
	// (or user selects the primary / currently fastest node again).
	if endpointGroupStrategy(m.cfg, ep) == config.GroupStrategyFastest {
		fastestID, _ := m.pickFastestHealthyLocked(effectiveNodes)
		st.ManualPinned = fastestID == "" || fastestID != nodeID
	} else {
		st.ManualPinned = len(effectiveNodes) > 0 && effectiveNodes[0] != nodeID
	}
	if nodeSt != StatusDown {
		st.AllDown = false
		st.AllDownAlerted = false
	}
	st.LastSwitchAt = time.Now()
	st.LastSwitchMsg = fmt.Sprintf("手动切换 → %s", node.Name)
	cb := m.onStateDelta
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// Start launches the periodic health probe loop tied strictly to the provided long-lived engine ctx.
func (m *Monitor) Start(ctx context.Context) {
	m.loopMu.Lock()
	if m.loopCancel != nil {
		m.loopCancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.loopCancel = cancel
	m.loopMu.Unlock()

	m.geoMu.Lock()
	if m.geoCancel != nil {
		m.geoCancel()
	}
	m.geoCtx, m.geoCancel = context.WithCancel(runCtx)
	m.geoMu.Unlock()

	// Give boot / login Wi-Fi association a startup grace window when host network checking is enabled
	// (cleared immediately as soon as any node probe succeeds).
	if m.getNetChecker() != nil {
		m.mu.Lock()
		if end := time.Now().Add(15 * time.Second); end.After(m.startupGrace) {
			m.startupGrace = end
		}
		m.mu.Unlock()
	}

	go func() {
		select {
		case <-runCtx.Done():
			return
		case <-time.After(400 * time.Millisecond):
		}
		// Run initial check as background so post-reload/startup ticks still honor failover & fastest cooldowns.
		m.probeAllBackground(runCtx)
		if m.NetworkState().Online {
			m.RefreshGeoForAll()
		}

		for {
			m.mu.RLock()
			interval := time.Duration(m.cfg.Health.IntervalSec) * time.Second
			isOfflineOrGrace := !m.network.Online || m.systemSleep || time.Now().Before(m.wakeGraceEnd) || time.Now().Before(m.startupGrace)
			m.mu.RUnlock()
			if interval < time.Second {
				interval = 5 * time.Second
			}
			waitDur := interval
			if isOfflineOrGrace && waitDur > 3*time.Second {
				waitDur = 3 * time.Second
			}

			// Anchor sleep/wake jump detection strictly to the timer wait period (AFTER previous probe
			// completes!) so slow multi-node probes are NEVER misclassified as OS sleep/wake events.
			waitStartMono := time.Now()
			waitStartWall := waitStartMono.Round(0)
			timer := time.NewTimer(waitDur)
			select {
			case <-runCtx.Done():
				timer.Stop()
				return
			case <-m.wakeSignal:
				timer.Stop()
				// Brief settle delay after OS wake / Wi-Fi reconnect so DHCP & routing stabilize.
				select {
				case <-runCtx.Done():
					return
				case <-time.After(1500 * time.Millisecond):
				}
				if !m.isSystemSleeping() {
					m.probeAllBackground(runCtx)
					if m.NetworkState().Online {
						m.RefreshGeoForAll()
					}
				}
			case nowMono := <-timer.C:
				nowWall := nowMono.Round(0)
				wallDelta := nowWall.Sub(waitStartWall)
				monoDelta := nowMono.Sub(waitStartMono)
				// Detect host sleep/wake via BOTH wall clock (macOS suspends monotonic clocks during deep sleep!)
				// and monotonic clock jumps, then apply wake grace inline without self-requeuing wakeSignal.
				if wallDelta > waitDur+8*time.Second || wallDelta < -5*time.Second || monoDelta > waitDur*2+5*time.Second {
					m.applyWakeGraceInline(15 * time.Second)
					select {
					case <-runCtx.Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
				if !m.isSystemSleeping() {
					wasOffline := !m.NetworkState().Online
					m.probeAllBackground(runCtx)
					if wasOffline && m.NetworkState().Online {
						m.RefreshGeoForAll()
					}
				}
			}
		}
	}()
}

func (m *Monitor) Stop() {
	m.CancelActiveProbe()
	m.geoMu.Lock()
	if m.geoCancel != nil {
		m.geoCancel()
		m.geoCancel = nil
	}
	m.geoMu.Unlock()
	m.loopMu.Lock()
	defer m.loopMu.Unlock()
	if m.loopCancel != nil {
		m.loopCancel()
		m.loopCancel = nil
	}
}

func (m *Monitor) ProbeProgress() ProbeProgress {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.progress
}

func (m *Monitor) setProgress(p ProbeProgress) {
	m.mu.Lock()
	m.progress = p
	cb := m.onStateDelta
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (m *Monitor) CancelActiveProbe() {
	m.batchMu.Lock()
	cancel := m.batchCancel
	m.batchCancel = nil
	m.batchMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Monitor) beginBatch(parent context.Context) (context.Context, func()) {
	m.batchMu.Lock()
	if m.batchCancel != nil {
		m.batchCancel()
	}
	m.batchSeq++
	seq := m.batchSeq
	bCtx, cancel := context.WithCancel(parent)
	m.batchCancel = cancel
	m.batchMu.Unlock()
	return bCtx, func() {
		cancel()
		clearProgress := false
		m.batchMu.Lock()
		if m.batchSeq == seq {
			m.batchCancel = nil
			clearProgress = true
		}
		m.batchMu.Unlock()
		if clearProgress {
			m.setProgress(ProbeProgress{})
		}
	}
}

func NormalizeProbeMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "both", "latency":
		return ProbeModeDefault, nil
	case ProbeModeReal:
		return ProbeModeReal, nil
	case ProbeModeTCP:
		return ProbeModeTCP, nil
	case ProbeModeSpeed:
		return ProbeModeSpeed, nil
	case ProbeModeAll:
		return ProbeModeAll, nil
	default:
		return "", fmt.Errorf("不支持的测速模式 %q（可选：real、tcp、speed、all）", raw)
	}
}

type probeSample struct {
	nodeID    string
	realMS    int64
	realErr   error
	tcpTested bool
	tcpMS     int64
	tcpErr    error
}

func (m *Monitor) probeNodePair(ctx context.Context, n config.Node, probeURL string, timeout time.Duration) probeSample {
	res := probeSample{nodeID: n.ID}
	pinger, hasTCP := m.prober.(TCPPinger)

	if !hasTCP {
		res.realMS, res.realErr = m.prober.Probe(ctx, n.ID, probeURL, timeout)
		return res
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		res.realMS, res.realErr = m.prober.Probe(ctx, n.ID, probeURL, timeout)
	}()
	go func() {
		defer wg.Done()
		res.tcpTested = true
		res.tcpMS, res.tcpErr = pinger.TCPPing(ctx, n.Server, n.Port, timeout)
	}()
	wg.Wait()
	return res
}

func (m *Monitor) snapshotNode(nodeID string) NodeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if cur, exists := m.nodes[nodeID]; exists && cur != nil {
		return *cur
	}
	return NodeStatus{NodeID: nodeID, Status: StatusUnknown}
}

func (m *Monitor) fireDelta() {
	m.mu.RLock()
	cb := m.onStateDelta
	m.mu.RUnlock()
	if cb != nil {
		cb()
	}
}

// ProbeNode probes a single node immediately (real proxy latency + direct TCP ping)
// and re-evaluates affected endpoints.
func (m *Monitor) ProbeNode(ctx context.Context, nodeID string) (NodeStatus, error) {
	return m.ProbeNodeWithMode(ctx, nodeID, ProbeModeDefault)
}

// ProbeNodeWithMode runs a targeted test on a single node:
//   - "real": real proxy latency only
//   - "tcp": direct TCP Ping only (works even when sing-box is stopped)
//   - "speed": real download throughput only
//   - "all": sequential real latency -> TCP Ping -> real download speed
//   - "": default (real + TCP Ping concurrently)
func (m *Monitor) ProbeNodeWithMode(ctx context.Context, nodeID, rawMode string) (NodeStatus, error) {
	return m.probeNodeWithModeInternal(ctx, nodeID, rawMode, false)
}

func (m *Monitor) probeNodeWithModeInternal(ctx context.Context, nodeID, rawMode string, manualOnly bool) (NodeStatus, error) {
	mode, err := NormalizeProbeMode(rawMode)
	if err != nil {
		return NodeStatus{}, err
	}

	m.mu.RLock()
	paused := m.paused
	cfg := m.cfg.Clone()
	gen := m.topoGen
	n, ok := cfg.FindNode(nodeID)
	m.mu.RUnlock()
	if !ok {
		return NodeStatus{}, fmt.Errorf("未找到节点 %q", nodeID)
	}
	if !n.Enabled {
		return NodeStatus{}, fmt.Errorf("节点 %q 已停用", nodeID)
	}

	timeout := time.Duration(cfg.Health.TimeoutMS) * time.Millisecond

	switch mode {
	case ProbeModeTCP:
		pinger, hasTCP := m.prober.(TCPPinger)
		var tcpMS int64
		var tcpErr error
		if hasTCP {
			tcpMS, tcpErr = pinger.TCPPing(ctx, n.Server, n.Port, timeout)
		} else {
			tcpMS, tcpErr = MeasureTCPPing(ctx, n.Server, n.Port, timeout)
		}
		m.recordTCPPingResult(n.ID, tcpMS, tcpErr, gen)
		m.fireDelta()
		return m.snapshotNode(n.ID), tcpErr

	case ProbeModeReal:
		if paused {
			return m.snapshotNode(n.ID), ErrCoreNotRunning
		}
		if m.isSystemSleeping() {
			return m.snapshotNode(n.ID), errors.New("系统休眠中，已暂停检测")
		}
		if nc := m.getNetChecker(); nc != nil {
			if localOK, reason := nc.HasLocalNetwork(); !localOK {
				if m.markHostOffline(reason) {
					m.fireDelta()
				}
				return m.snapshotNode(n.ID), errors.New(NetworkMessage(reason))
			}
		}
		m.probeMu.Lock()
		realMS, realErr := m.prober.Probe(ctx, n.ID, cfg.Health.ProbeURL, timeout)
		m.probeMu.Unlock()
		if isIgnorableProbeErr(ctx, realErr) {
			return m.snapshotNode(n.ID), realErr
		}
		if realErr == nil {
			m.markHostOnline()
		} else if m.shouldSuppressFaultsAfterAllFailed(ctx) {
			return m.snapshotNode(n.ID), realErr
		}
		m.recordProbeResult(probeSample{nodeID: n.ID, realMS: realMS, realErr: realErr}, cfg.Health, gen, false, manualOnly)
		if !manualOnly {
			m.evaluateEndpoints(ctx, gen, false)
		}
		m.fireDelta()
		return m.snapshotNode(n.ID), realErr

	case ProbeModeSpeed:
		if paused {
			return m.snapshotNode(n.ID), ErrCoreNotRunning
		}
		st, hasSpeed := m.prober.(SpeedTester)
		if !hasSpeed {
			return m.snapshotNode(n.ID), errors.New("当前探测引擎不支持真实测速")
		}
		res, spdErr := st.SpeedTest(ctx, n.ID, defaultSpeedTestWindow)
		if !isIgnorableProbeErr(ctx, spdErr) {
			m.recordSpeedResult(n.ID, res, spdErr, gen)
		}
		m.fireDelta()
		return m.snapshotNode(n.ID), spdErr

	case ProbeModeAll:
		m.setProgress(ProbeProgress{
			Active:        true,
			Mode:          ProbeModeAll,
			CurrentNodeID: n.ID,
			CurrentNode:   n.Name,
			CurrentStep:   ProbeModeReal,
			Completed:     0,
			Total:         1,
		})
		defer m.setProgress(ProbeProgress{})

		var firstErr error
		realOK := false
		if !paused {
			m.probeMu.Lock()
			realMS, realErr := m.prober.Probe(ctx, n.ID, cfg.Health.ProbeURL, timeout)
			m.probeMu.Unlock()
			if !isIgnorableProbeErr(ctx, realErr) {
				if realErr == nil {
					m.markHostOnline()
					m.recordProbeResult(probeSample{nodeID: n.ID, realMS: realMS, realErr: realErr}, cfg.Health, gen, false, manualOnly)
					if !manualOnly {
						m.evaluateEndpoints(ctx, gen, false)
					}
					realOK = true
				} else if !m.shouldSuppressFaultsAfterAllFailed(ctx) {
					m.recordProbeResult(probeSample{nodeID: n.ID, realMS: realMS, realErr: realErr}, cfg.Health, gen, false, manualOnly)
					if !manualOnly {
						m.evaluateEndpoints(ctx, gen, false)
					}
				}
			}
			if realErr != nil {
				firstErr = realErr
			}
		} else {
			firstErr = ErrCoreNotRunning
		}

		m.setProgress(ProbeProgress{
			Active:        true,
			Mode:          ProbeModeAll,
			CurrentNodeID: n.ID,
			CurrentNode:   n.Name,
			CurrentStep:   ProbeModeTCP,
			Completed:     0,
			Total:         1,
		})
		if ctx.Err() == nil {
			pinger, hasTCP := m.prober.(TCPPinger)
			var tcpMS int64
			var tcpErr error
			if hasTCP {
				tcpMS, tcpErr = pinger.TCPPing(ctx, n.Server, n.Port, timeout)
			} else {
				tcpMS, tcpErr = MeasureTCPPing(ctx, n.Server, n.Port, timeout)
			}
			m.recordTCPPingResult(n.ID, tcpMS, tcpErr, gen)
			if firstErr == nil && tcpErr != nil {
				firstErr = tcpErr
			}
		}

		m.setProgress(ProbeProgress{
			Active:        true,
			Mode:          ProbeModeAll,
			CurrentNodeID: n.ID,
			CurrentNode:   n.Name,
			CurrentStep:   ProbeModeSpeed,
			Completed:     0,
			Total:         1,
		})
		if ctx.Err() == nil && !paused {
			if st, hasSpeed := m.prober.(SpeedTester); hasSpeed {
				if realOK {
					res, spdErr := st.SpeedTest(ctx, n.ID, defaultSpeedTestWindow)
					if !isIgnorableProbeErr(ctx, spdErr) {
						m.recordSpeedResult(n.ID, res, spdErr, gen)
					}
					if firstErr == nil && spdErr != nil {
						firstErr = spdErr
					}
				} else {
					m.recordSpeedResult(n.ID, SpeedResult{}, errors.New("真实代理不可达，已跳过测速"), gen)
				}
			}
		}
		m.fireDelta()
		return m.snapshotNode(n.ID), firstErr
	}

	// Default mode: concurrent real latency + direct TCP ping.
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	if paused {
		if pinger, hasTCP := m.prober.(TCPPinger); hasTCP {
			tcpMS, tcpErr := pinger.TCPPing(ctx, n.Server, n.Port, timeout)
			m.recordTCPPingResult(n.ID, tcpMS, tcpErr, gen)
			m.fireDelta()
			return m.snapshotNode(n.ID), ErrCoreNotRunning
		}
		return NodeStatus{}, ErrCoreNotRunning
	}

	if m.isSystemSleeping() {
		return m.snapshotNode(n.ID), errors.New("系统休眠中，已暂停检测")
	}
	if nc := m.getNetChecker(); nc != nil {
		if localOK, reason := nc.HasLocalNetwork(); !localOK {
			if m.markHostOffline(reason) {
				m.fireDelta()
			}
			return m.snapshotNode(n.ID), errors.New(NetworkMessage(reason))
		}
	}

	sample := m.probeNodePair(ctx, n, cfg.Health.ProbeURL, timeout)
	if isIgnorableProbeErr(ctx, sample.realErr) {
		if sample.tcpTested {
			m.recordTCPPingResult(n.ID, sample.tcpMS, sample.tcpErr, gen)
		}
		m.fireDelta()
		return m.snapshotNode(n.ID), sample.realErr
	}
	if sample.realErr == nil {
		m.markHostOnline()
	} else if m.shouldSuppressFaultsAfterAllFailed(ctx) {
		return m.snapshotNode(n.ID), sample.realErr
	}

	m.recordProbeResult(sample, cfg.Health, gen, false, manualOnly)
	if !manualOnly {
		m.evaluateEndpoints(ctx, gen, false)
	}
	m.fireDelta()
	return m.snapshotNode(n.ID), sample.realErr
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// ProbeAll probes every enabled node (real proxy latency + direct TCP ping) with bounded concurrency
// and evaluates failover/recovery immediately.
// ProbeNodeManual runs an on-demand user probe for a single node without allowing transient
// manual failures to increment production failover counters or trigger failovers on other endpoints.
func (m *Monitor) ProbeNodeManual(ctx context.Context, nodeID, rawMode string) (NodeStatus, error) {
	return m.probeNodeWithModeInternal(ctx, nodeID, rawMode, true)
}

// ProbeNodesManual runs an on-demand user probe for the specified nodes (or all enabled nodes)
// without incrementing production failover counters on transient failures.
func (m *Monitor) ProbeNodesManual(ctx context.Context, nodeIDs []string, rawMode string) map[string]NodeStatus {
	return m.probeNodesWithMode(ctx, nodeIDs, rawMode, false, true)
}

func (m *Monitor) ProbeAll(ctx context.Context) map[string]NodeStatus {
	return m.probeNodesWithMode(ctx, nil, ProbeModeDefault, false, false)
}

func (m *Monitor) probeAllBackground(ctx context.Context) map[string]NodeStatus {
	return m.probeNodesWithMode(ctx, nil, ProbeModeDefault, true, false)
}

// EvaluateNow re-evaluates all endpoint routing strategies immediately against current health metrics
// (e.g. right after a group switches to "fastest" mode) without restarting sing-box.
func (m *Monitor) EvaluateNow(ctx context.Context) {
	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return
	}
	gen := m.topoGen
	m.mu.RUnlock()
	m.evaluateEndpoints(ctx, gen, false)
	m.fireDelta()
}

// ProbeAllWithMode probes every enabled node using the specified mode:
//   - "real": concurrent real proxy latency only
//   - "tcp": concurrent direct TCP Ping only (works even when sing-box is stopped)
//   - "speed": sequential one-by-one real download speed test (avoids bandwidth contention)
//   - "all": sequential one-by-one full test per node (real -> tcp -> speed)
//   - "": concurrent real latency + TCP Ping
func (m *Monitor) ProbeAllWithMode(ctx context.Context, rawMode string) map[string]NodeStatus {
	return m.probeNodesWithMode(ctx, nil, rawMode, false, false)
}

// ProbeNodesWithMode probes either the specified subset of enabled nodes (when nodeIDs is non-empty)
// or all enabled nodes (when nodeIDs is empty), preserving configured node order.
func (m *Monitor) ProbeNodesWithMode(ctx context.Context, nodeIDs []string, rawMode string) map[string]NodeStatus {
	return m.probeNodesWithMode(ctx, nodeIDs, rawMode, false, false)
}

func (m *Monitor) probeNodesWithMode(ctx context.Context, nodeIDs []string, rawMode string, background bool, manualOnly bool) map[string]NodeStatus {
	mode, err := NormalizeProbeMode(rawMode)
	if err != nil {
		return m.NodeStatuses()
	}

	m.mu.RLock()
	paused := m.paused
	cfg := m.cfg.Clone()
	gen := m.topoGen
	activeIDs := make(map[string]struct{}, len(m.endpoints))
	primaryBackupIDs := make(map[string]struct{}, len(m.endpoints)*2)
	boundIDs := make(map[string]struct{}, len(cfg.Nodes))
	nodeMapAll := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodeMapAll[n.ID] = n
	}
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		queue := filterEnabledNodes(cfg.EffectiveEndpointNodeIDs(ep), nodeMapAll)
		epSt := m.endpoints[ep.ID]
		curAct := ""
		if epSt != nil && epSt.ActiveNodeID != "" {
			curAct = epSt.ActiveNodeID
			activeIDs[curAct] = struct{}{}
		}
		curIdx := indexOf(queue, curAct)
		curDegradedOrDown := false
		if curAct != "" {
			if cst, ok := m.nodes[curAct]; ok && cst != nil && (cst.Status == StatusDegraded || cst.Status == StatusDown) {
				curDegradedOrDown = true
			}
		}
		pickedBackup := false
		for idx, nid := range queue {
			boundIDs[nid] = struct{}{}
			if nid == curAct {
				continue
			}
			// Prioritize next backup AND higher-priority recovery nodes (when active fell back).
			if !pickedBackup || curDegradedOrDown || (cfg.Health.AutoRecover && curIdx > 0 && idx < curIdx) {
				primaryBackupIDs[nid] = struct{}{}
				pickedBackup = true
			}
		}
	}
	now := time.Now()
	baseInterval := time.Duration(cfg.Health.IntervalSec) * time.Second
	if baseInterval < time.Second {
		baseInterval = 10 * time.Second
	}
	dueTCPSet := make(map[string]bool, len(cfg.Nodes))
	isNodeDueInBackground := func(nid string) bool {
		st := m.nodes[nid]
		if st == nil || st.Status == StatusUnknown || st.Status == StatusDegraded {
			return true
		}
		if _, isAct := activeIDs[nid]; isAct {
			return true
		}
		lastAt := m.lastBgProbeAt[nid]
		if lastAt.IsZero() {
			return true
		}
		age := now.Sub(lastAt)
		if _, isPrim := primaryBackupIDs[nid]; isPrim {
			minWait := maxDuration(baseInterval*2, 20*time.Second)
			return age >= minWait
		}
		if _, isBound := boundIDs[nid]; isBound {
			minWait := maxDuration(baseInterval*4, 60*time.Second)
			return age >= minWait
		}
		minWait := maxDuration(baseInterval*8, 120*time.Second)
		return age >= minWait
	}
	for _, n := range cfg.Nodes {
		if !background {
			dueTCPSet[n.ID] = true
			continue
		}
		lastTCP := m.lastBgTCPAt[n.ID]
		dueTCPSet[n.ID] = lastTCP.IsZero() || now.Sub(lastTCP) >= bgTCPPingInterval
	}
	m.mu.RUnlock()

	var filterSet map[string]struct{}
	if len(nodeIDs) > 0 {
		filterSet = make(map[string]struct{}, len(nodeIDs))
		for _, id := range nodeIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				filterSet[trimmed] = struct{}{}
			}
		}
	}

	enabledActive := make([]config.Node, 0, len(activeIDs))
	enabledOther := make([]config.Node, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		if !n.Enabled {
			continue
		}
		if filterSet != nil {
			if _, ok := filterSet[n.ID]; !ok {
				continue
			}
		}
		if background && mode == ProbeModeDefault {
			m.mu.RLock()
			due := isNodeDueInBackground(n.ID)
			m.mu.RUnlock()
			if !due {
				continue
			}
		}
		if _, isAct := activeIDs[n.ID]; isAct && (mode == ProbeModeDefault || mode == ProbeModeReal) {
			enabledActive = append(enabledActive, n)
		} else {
			enabledOther = append(enabledOther, n)
		}
	}
	enabled := append(enabledActive, enabledOther...)
	if len(enabled) == 0 {
		return m.NodeStatuses()
	}

	timeout := time.Duration(cfg.Health.TimeoutMS) * time.Millisecond

	switch mode {
	case ProbeModeTCP:
		pinger, hasTCP := m.prober.(TCPPinger)
		type tcpRes struct {
			id  string
			ms  int64
			err error
		}
		results := make([]tcpRes, len(enabled))
		sem := make(chan struct{}, maxTCPProbeConcurrency)
		var wg sync.WaitGroup
		for i, n := range enabled {
			wg.Add(1)
			go func(idx int, node config.Node) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = tcpRes{id: node.ID, err: ctx.Err()}
					return
				}
				var ms int64
				var err error
				if hasTCP {
					ms, err = pinger.TCPPing(ctx, node.Server, node.Port, timeout)
				} else {
					ms, err = MeasureTCPPing(ctx, node.Server, node.Port, timeout)
				}
				results[idx] = tcpRes{id: node.ID, ms: ms, err: err}
			}(i, n)
		}
		wg.Wait()
		if ctx.Err() != nil {
			return m.NodeStatuses()
		}
		for _, r := range results {
			m.recordTCPPingResult(r.id, r.ms, r.err, gen)
		}
		m.fireDelta()
		return m.NodeStatuses()

	case ProbeModeReal:
		if paused || m.isSystemSleeping() {
			return m.NodeStatuses()
		}
		if nc := m.getNetChecker(); nc != nil {
			if localOK, reason := nc.HasLocalNetwork(); !localOK {
				if m.markHostOffline(reason) {
					m.fireDelta()
				}
				return m.NodeStatuses()
			}
		}
		m.probeMu.Lock()
		defer m.probeMu.Unlock()
		results := make([]probeSample, len(enabled))
		sem := make(chan struct{}, maxProbeConcurrency)
		var wg sync.WaitGroup
		for i, n := range enabled {
			wg.Add(1)
			go func(idx int, node config.Node) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = probeSample{nodeID: node.ID, realErr: ctx.Err()}
					return
				}
				ms, err := m.prober.Probe(ctx, node.ID, cfg.Health.ProbeURL, timeout)
				results[idx] = probeSample{nodeID: node.ID, realMS: ms, realErr: err}
			}(i, n)
		}
		wg.Wait()
		if ctx.Err() != nil {
			return m.NodeStatuses()
		}
		anyRealOK := false
		nonIgnorable := 0
		for _, r := range results {
			if isIgnorableProbeErr(ctx, r.realErr) {
				continue
			}
			nonIgnorable++
			if r.realErr == nil {
				anyRealOK = true
			}
		}
		if anyRealOK {
			m.markHostOnline()
		} else if nonIgnorable > 0 && m.shouldSuppressFaultsAfterAllFailed(ctx) {
			return m.NodeStatuses()
		}
		applied := false
		for _, r := range results {
			if isIgnorableProbeErr(ctx, r.realErr) {
				continue
			}
			m.recordProbeResult(r, cfg.Health, gen, background, manualOnly)
			applied = true
		}
		if applied {
			if !manualOnly {
				m.evaluateEndpoints(ctx, gen, background)
			}
			m.fireDelta()
		}
		return m.NodeStatuses()

	case ProbeModeSpeed:
		if paused {
			return m.NodeStatuses()
		}
		st, hasSpeed := m.prober.(SpeedTester)
		if !hasSpeed {
			return m.NodeStatuses()
		}
		bCtx, finish := m.beginBatch(ctx)
		defer finish()

		for idx, n := range enabled {
			if bCtx.Err() != nil {
				break
			}
			m.setProgress(ProbeProgress{
				Active:        true,
				Mode:          ProbeModeSpeed,
				CurrentNodeID: n.ID,
				CurrentNode:   n.Name,
				CurrentStep:   ProbeModeSpeed,
				Completed:     idx,
				Total:         len(enabled),
			})
			res, spdErr := st.SpeedTest(bCtx, n.ID, defaultSpeedTestWindow)
			if bCtx.Err() != nil {
				break
			}
			if !isIgnorableProbeErr(bCtx, spdErr) {
				m.recordSpeedResult(n.ID, res, spdErr, gen)
			}
			m.fireDelta()
		}
		return m.NodeStatuses()

	case ProbeModeAll:
		bCtx, finish := m.beginBatch(ctx)
		defer finish()

		pinger, hasTCP := m.prober.(TCPPinger)
		st, hasSpeed := m.prober.(SpeedTester)

		for idx, n := range enabled {
			if bCtx.Err() != nil {
				break
			}
			// Step 1: Real proxy latency
			m.setProgress(ProbeProgress{
				Active:        true,
				Mode:          ProbeModeAll,
				CurrentNodeID: n.ID,
				CurrentNode:   n.Name,
				CurrentStep:   ProbeModeReal,
				Completed:     idx,
				Total:         len(enabled),
			})
			realOK := false
			if !paused {
				realMS, realErr := m.prober.Probe(bCtx, n.ID, cfg.Health.ProbeURL, timeout)
				if bCtx.Err() != nil {
					break
				}
				if !isIgnorableProbeErr(bCtx, realErr) {
					if realErr == nil {
						m.markHostOnline()
						m.recordProbeResult(probeSample{nodeID: n.ID, realMS: realMS, realErr: realErr}, cfg.Health, gen, false, manualOnly)
						if !manualOnly {
							m.evaluateEndpoints(bCtx, gen, false)
						}
						realOK = true
					} else if !m.shouldSuppressFaultsAfterAllFailed(bCtx) {
						m.recordProbeResult(probeSample{nodeID: n.ID, realMS: realMS, realErr: realErr}, cfg.Health, gen, false, manualOnly)
						if !manualOnly {
							m.evaluateEndpoints(bCtx, gen, false)
						}
					}
				}
			}

			// Step 2: Direct TCP Ping
			m.setProgress(ProbeProgress{
				Active:        true,
				Mode:          ProbeModeAll,
				CurrentNodeID: n.ID,
				CurrentNode:   n.Name,
				CurrentStep:   ProbeModeTCP,
				Completed:     idx,
				Total:         len(enabled),
			})
			if bCtx.Err() != nil {
				break
			}
			var tcpMS int64
			var tcpErr error
			if hasTCP {
				tcpMS, tcpErr = pinger.TCPPing(bCtx, n.Server, n.Port, timeout)
			} else {
				tcpMS, tcpErr = MeasureTCPPing(bCtx, n.Server, n.Port, timeout)
			}
			if bCtx.Err() != nil {
				break
			}
			m.recordTCPPingResult(n.ID, tcpMS, tcpErr, gen)

			// Step 3: Real download speed
			m.setProgress(ProbeProgress{
				Active:        true,
				Mode:          ProbeModeAll,
				CurrentNodeID: n.ID,
				CurrentNode:   n.Name,
				CurrentStep:   ProbeModeSpeed,
				Completed:     idx,
				Total:         len(enabled),
			})
			if bCtx.Err() != nil {
				break
			}
			if !paused && hasSpeed {
				if realOK {
					res, spdErr := st.SpeedTest(bCtx, n.ID, defaultSpeedTestWindow)
					if bCtx.Err() != nil {
						break
					}
					if !isIgnorableProbeErr(bCtx, spdErr) {
						m.recordSpeedResult(n.ID, res, spdErr, gen)
					}
				} else {
					m.recordSpeedResult(n.ID, SpeedResult{}, errors.New("真实代理不可达，已跳过测速"), gen)
				}
			}
			m.fireDelta()
		}
		return m.NodeStatuses()
	}

	// Default mode: concurrent real proxy latency + TCP Ping.
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	if paused || m.isSystemSleeping() {
		return m.NodeStatuses()
	}
	if nc := m.getNetChecker(); nc != nil {
		if localOK, reason := nc.HasLocalNetwork(); !localOK {
			if m.markHostOffline(reason) {
				m.fireDelta()
			}
			return m.NodeStatuses()
		}
	}

	results := make([]probeSample, len(enabled))
	sem := make(chan struct{}, maxProbeConcurrency)
	var wg sync.WaitGroup
	for i, n := range enabled {
		wg.Add(1)
		runTCP := dueTCPSet[n.ID]
		go func(idx int, node config.Node, withTCP bool) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = probeSample{nodeID: node.ID, realErr: ctx.Err()}
				return
			}
			if withTCP {
				results[idx] = m.probeNodePair(ctx, node, cfg.Health.ProbeURL, timeout)
			} else {
				ms, err := m.prober.Probe(ctx, node.ID, cfg.Health.ProbeURL, timeout)
				results[idx] = probeSample{nodeID: node.ID, realMS: ms, realErr: err}
			}
		}(i, n, runTCP)
	}
	wg.Wait()

	// Discard stale batch if caller canceled, core stopped, or config reloaded mid-probe.
	if ctx.Err() != nil {
		return m.NodeStatuses()
	}

	anyRealOK := false
	nonIgnorable := 0
	for _, r := range results {
		if isIgnorableProbeErr(ctx, r.realErr) {
			continue
		}
		nonIgnorable++
		if r.realErr == nil {
			anyRealOK = true
		}
	}
	if anyRealOK {
		m.markHostOnline()
	} else if nonIgnorable > 0 && m.shouldSuppressFaultsAfterAllFailed(ctx) {
		return m.NodeStatuses()
	}

	appliedReal := false
	appliedTCP := false
	stampNow := time.Now()
	for _, r := range results {
		if background {
			m.mu.Lock()
			if m.lastBgProbeAt == nil {
				m.lastBgProbeAt = map[string]time.Time{}
			}
			m.lastBgProbeAt[r.nodeID] = stampNow
			if r.tcpTested {
				if m.lastBgTCPAt == nil {
					m.lastBgTCPAt = map[string]time.Time{}
				}
				m.lastBgTCPAt[r.nodeID] = stampNow
			}
			m.mu.Unlock()
		}
		if isIgnorableProbeErr(ctx, r.realErr) {
			if r.tcpTested && ctx.Err() == nil {
				m.recordTCPPingResult(r.nodeID, r.tcpMS, r.tcpErr, gen)
				appliedTCP = true
			}
			continue
		}
		m.recordProbeResult(r, cfg.Health, gen, background, manualOnly)
		appliedReal = true
	}
	if !appliedReal && !appliedTCP {
		return m.NodeStatuses()
	}

	if appliedReal && !manualOnly {
		m.evaluateEndpoints(ctx, gen, background)
	}

	m.fireDelta()
	return m.NodeStatuses()
}

func (m *Monitor) recordSpeedResult(nodeID string, res SpeedResult, spdErr error, expectedGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.topoGen != expectedGen {
		return
	}
	st, ok := m.nodes[nodeID]
	if !ok || st == nil {
		return
	}
	now := time.Now()
	st.LastSpeedAt = now
	if spdErr == nil {
		st.SpeedBPS = res.BytesPerSec
		st.SpeedMbps = res.Mbps
		st.SpeedBytes = res.Bytes
		st.SpeedDurationMS = res.DurationMS
		st.SpeedError = ""
	} else {
		st.SpeedBPS = 0
		st.SpeedMbps = 0
		st.SpeedBytes = 0
		st.SpeedDurationMS = 0
		st.SpeedError = formatProbeErrorZH(spdErr, false)
	}
}

func isIgnorableProbeErr(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, ErrCoreNotRunning) || errors.Is(err, context.Canceled)
}

func (m *Monitor) recordTCPPingResult(nodeID string, tcpMS int64, tcpErr error, expectedGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.topoGen != expectedGen {
		return
	}
	st, ok := m.nodes[nodeID]
	if !ok || st == nil {
		return
	}
	st.LastCheckedAt = time.Now()
	if tcpErr == nil {
		st.TCPPingMS = tcpMS
		st.TCPPingError = ""
	} else {
		st.TCPPingMS = 0
		st.TCPPingError = formatProbeErrorZH(tcpErr, true)
	}
}

func (m *Monitor) isActiveNodeLocked(nodeID string) bool {
	for _, ep := range m.cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		if st := m.endpoints[ep.ID]; st != nil && st.ActiveNodeID == nodeID {
			return true
		}
	}
	return false
}

func (m *Monitor) hasPassiveTrafficUnlocked(nodeID string) bool {
	m.mu.RLock()
	fn := m.passiveLiveness
	genFn := m.coreGenFn
	m.mu.RUnlock()
	if fn == nil || genFn == nil {
		return false
	}
	coreGen := genFn()
	if coreGen == 0 {
		return false
	}
	return fn(nodeID, coreGen, passiveLivenessWindow)
}

func (m *Monitor) recordProbeResult(sample probeSample, _ config.HealthConfig, expectedGen uint64, background bool, manualOnly bool) {
	// Evaluate passive traffic liveness BEFORE acquiring m.mu to prevent any ABBA lock cycle with stats.Collector.
	passiveLive := false
	if background && !manualOnly && sample.realErr != nil {
		passiveLive = m.hasPassiveTrafficUnlocked(sample.nodeID)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paused || m.topoGen != expectedGen {
		return
	}
	st, ok := m.nodes[sample.nodeID]
	if !ok || st == nil {
		// Node was deleted concurrently; never resurrect it.
		return
	}
	// Always read live health thresholds under lock so slow in-flight probes never apply stale thresholds.
	liveHealth := m.cfg.Health
	now := time.Now()
	st.LastCheckedAt = now
	st.LastRealProbeAt = now

	if sample.tcpTested {
		if sample.tcpErr == nil {
			st.TCPPingMS = sample.tcpMS
			st.TCPPingError = ""
		} else {
			st.TCPPingMS = 0
			st.TCPPingError = formatProbeErrorZH(sample.tcpErr, true)
		}
	}

	// Manual one-off probes ONLY refresh displayed diagnostics and NEVER mutate production failover
	// counters, recovery streaks, or node health state (neither on failure nor on success).
	if manualOnly {
		if sample.realErr == nil {
			st.LatencyMS = sample.realMS
			st.LastError = ""
			st.LastOKAt = now
			st.LastRealSuccessAt = now
			if nodeCfg, found := m.cfg.FindNode(sample.nodeID); found {
				go m.scheduleGeoLookup(nodeCfg, true)
			}
		} else {
			st.LatencyMS = 0
			st.LastError = formatProbeErrorZH(sample.realErr, false)
		}
		return
	}

	if sample.realErr == nil {
		wasDown := st.Status == StatusDown
		st.ConsecutiveFails = 0
		st.ConsecutiveOK++
		st.LatencyMS = sample.realMS
		st.LastError = ""
		st.LastOKAt = now
		st.LastRealSuccessAt = now

		// Update bounded latency history to derive smoothed latency and jitter for stability-aware selection.
		if m.latHistory == nil {
			m.latHistory = map[string][]timedLatency{}
		}
		var hist []timedLatency
		if !wasDown {
			cutoff := now.Add(-latencyWindowMaxAge)
			for _, item := range m.latHistory[sample.nodeID] {
				if item.at.After(cutoff) {
					hist = append(hist, item)
				}
			}
		}
		hist = append(hist, timedLatency{ms: sample.realMS, at: now})
		if len(hist) > latencyWindowSize {
			hist = hist[len(hist)-latencyWindowSize:]
		}
		m.latHistory[sample.nodeID] = hist
		vals := make([]int64, len(hist))
		for i, item := range hist {
			vals[i] = item.ms
		}
		st.SmoothedLatencyMS = stableLatencyValue(vals)
		if len(vals) >= 2 {
			var sumDev int64
			for _, v := range vals {
				sumDev += absInt64(v - st.SmoothedLatencyMS)
			}
			st.LatencyJitterMS = sumDev / int64(len(vals))
		} else {
			st.LatencyJitterMS = 0
		}

		if st.Status == StatusUnknown || st.Status == StatusDegraded || st.ConsecutiveOK >= liveHealth.RecoverThreshold {
			st.Status = StatusHealthy
		}
		if nodeCfg, found := m.cfg.FindNode(sample.nodeID); found {
			go m.scheduleGeoLookup(nodeCfg, st.Status == StatusHealthy)
		}
		return
	}

	st.ConsecutiveOK = 0
	st.ConsecutiveFails++
	st.LatencyMS = 0
	st.LastError = formatProbeErrorZH(sample.realErr, false)

	// Passive real-traffic liveness protection: if the active node is actively carrying real user
	// downloads right now, require two extra independent failures before marking it Down so saturated
	// downloads don't get falsely killed by transient probe timeouts.
	effFailThr := liveHealth.FailThreshold
	if background && st.Status != StatusDown && m.isActiveNodeLocked(sample.nodeID) && passiveLive {
		effFailThr = liveHealth.FailThreshold + 2
	}

	// Hysteresis protection: a node already marked Down MUST stay Down until RecoverThreshold
	// consecutive successes are reached. Preserve recent latency history while merely Degraded.
	if st.Status == StatusDown || st.ConsecutiveFails >= effFailThr {
		st.Status = StatusDown
		st.SmoothedLatencyMS = 0
		st.LatencyJitterMS = 0
		delete(m.latHistory, sample.nodeID)
	} else {
		st.Status = StatusDegraded
	}
	if st.CountryCode == "" {
		if nodeCfg, found := m.cfg.FindNode(sample.nodeID); found {
			go m.scheduleGeoLookup(nodeCfg, false)
		}
	}
}

func formatProbeErrorZH(err error, isTCP bool) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrCoreNotRunning) {
		return "sing-box 内核未运行"
	}
	low := strings.ToLower(err.Error())
	prefix := ""
	if isTCP {
		prefix = "TCP "
	}
	switch {
	case strings.Contains(low, "context deadline exceeded"), strings.Contains(low, "client.timeout"), strings.Contains(low, "i/o timeout"):
		return prefix + "连接超时"
	case strings.Contains(low, "connection refused"):
		return prefix + "连接被拒绝"
	case strings.Contains(low, "no such host"):
		return prefix + "域名解析失败"
	case strings.Contains(low, "network is unreachable"), strings.Contains(low, "no route to host"):
		return prefix + "网络不可达"
	case strings.Contains(low, "connection reset"):
		return prefix + "连接被重置"
	case strings.Contains(low, "tls:"), strings.Contains(low, "x509:"), strings.Contains(low, "certificate"):
		return "TLS 握手或证书校验失败"
	case strings.Contains(low, "eof"):
		return "连接断开（请检查密码或 TLS 配置）"
	case strings.Contains(low, "proxyconnect"):
		return "代理通道连接失败"
	default:
		return err.Error()
	}
}

func (m *Monitor) evaluateEndpoints(ctx context.Context, expectedGen uint64, background bool) {
	m.evalMu.Lock()
	defer m.evalMu.Unlock()

	type action struct {
		endpoint     config.Endpoint
		targetNodeID string
		fromNodeID   string
		eventType    string
		allDown      bool
		reason       string
		targetMS     int64
	}

	m.mu.Lock()
	if m.paused || m.topoGen != expectedGen {
		m.mu.Unlock()
		return
	}
	cfg := m.cfg.Clone()
	nodeMap := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodeMap[n.ID] = n
	}

	var actions []action
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		queue := filterEnabledNodes(cfg.EffectiveEndpointNodeIDs(ep), nodeMap)
		if len(queue) == 0 {
			continue
		}
		epSt := m.endpoints[ep.ID]
		if epSt == nil {
			continue
		}
		current := epSt.ActiveNodeID
		if !containsString(queue, current) {
			current = queue[0]
		}

		curHealth := m.nodeStatusLocked(current)
		curIdx := indexOf(queue, current)
		isFastest := endpointGroupStrategy(cfg, ep) == config.GroupStrategyFastest

		firstHealthy := ""
		firstHealthyIdx := -1
		firstNonDown := ""
		for idx, nid := range queue {
			st := m.nodeStatusLocked(nid)
			if st == StatusHealthy && firstHealthy == "" {
				firstHealthy = nid
				firstHealthyIdx = idx
			}
			if st != StatusDown && firstNonDown == "" {
				firstNonDown = nid
			}
		}
		fastestHealthy, fastestMS := m.pickFastestHealthyLocked(queue)

		// Case 1: All nodes bound to this endpoint are down.
		if firstNonDown == "" {
			if !epSt.AllDown || !epSt.AllDownAlerted {
				actions = append(actions, action{
					endpoint:   ep,
					fromNodeID: current,
					eventType:  notify.TypeAllDown,
					allDown:    true,
				})
			}
			continue
		}

		// Case 2: Endpoint was completely down and now at least one node is healthy again.
		if epSt.AllDown && firstHealthy != "" {
			target := firstHealthy
			if isFastest && fastestHealthy != "" {
				target = fastestHealthy
			}
			actions = append(actions, action{
				endpoint:     ep,
				fromNodeID:   current,
				targetNodeID: target,
				eventType:    notify.TypeRecovered,
			})
			continue
		}

		// Case 3: Active node is down -> fail over to next available node (overrides manual pin for HA).
		if curHealth == StatusDown {
			target := firstHealthy
			if isFastest && fastestHealthy != "" {
				target = fastestHealthy
			}
			if target == "" {
				target = firstNonDown
			}
			if target != "" && target != current {
				actions = append(actions, action{
					endpoint:     ep,
					fromNodeID:   current,
					targetNodeID: target,
					eventType:    notify.TypeFailover,
				})
			}
			continue
		}

		// Case 4: Steady-state optimization (unless user manually pinned current node).
		// Respect FailThreshold: never switch away from a StatusDegraded node on a single hiccup.
		if isFastest {
			if !epSt.ManualPinned && fastestHealthy != "" && fastestHealthy != current &&
				(curHealth == StatusHealthy || curHealth == StatusUnknown) {
				curScore := m.nodeEffectiveScoreLocked(current)
				candScore := m.nodeEffectiveScoreLocked(fastestHealthy)
				margin := fastestSwitchMargin(curScore)
				betterByMargin := candScore > 0 && (curScore <= 0 || curScore-candScore >= margin)
				if curHealth == StatusUnknown || betterByMargin {
					// Background ticks require 2 consecutive wins AND a cooldown to avoid ping-pong
					// switching on volatile links, unless the candidate is drastically faster.
					cooling := false
					if background && curHealth == StatusHealthy {
						if m.fastestWinCand[ep.ID] == fastestHealthy {
							m.fastestWinStreak[ep.ID]++
						} else {
							m.fastestWinCand[ep.ID] = fastestHealthy
							m.fastestWinStreak[ep.ID] = 1
						}
						if m.fastestWinStreak[ep.ID] < 2 && curScore-candScore < 80 {
							cooling = true
						}
						if !cooling {
							if lastAt, ok := m.lastFastAt[ep.ID]; ok && time.Since(lastAt) < fastestSwitchCooldown {
								if curScore-candScore < 80 && candScore*2 > curScore {
									cooling = true
								}
							}
						}
					}
					if !cooling {
						m.fastestWinCand[ep.ID] = ""
						m.fastestWinStreak[ep.ID] = 0
						actions = append(actions, action{
							endpoint:     ep,
							fromNodeID:   current,
							targetNodeID: fastestHealthy,
							eventType:    notify.TypeFastestSwitch,
							reason:       "fastest",
							targetMS:     fastestMS,
						})
					}
				} else if background {
					m.fastestWinCand[ep.ID] = ""
					m.fastestWinStreak[ep.ID] = 0
				}
			} else if background {
				// Current node won (or no faster candidate exists) -> clear any prior candidate streak so B->A->B never falsely triggers.
				m.fastestWinCand[ep.ID] = ""
				m.fastestWinStreak[ep.ID] = 0
			}
			continue
		}

		if cfg.Health.AutoRecover && !epSt.ManualPinned && firstHealthy != "" && firstHealthyIdx < curIdx {
			// Enforce stability cooldown after a recent failover in background ticks to prevent rapid flapping.
			inRecoverCooldown := false
			if background {
				if lastFO, ok := m.lastFailoverAt[ep.ID]; ok && time.Since(lastFO) < autoRecoverCooldown {
					inRecoverCooldown = true
				}
			}
			if !inRecoverCooldown {
				actions = append(actions, action{
					endpoint:     ep,
					fromNodeID:   current,
					targetNodeID: firstHealthy,
					eventType:    notify.TypeRecovered,
				})
			}
		}
	}
	m.mu.Unlock()

	for _, act := range actions {
		if act.allDown {
			// Final safety gate: never raise "All Nodes Down" critical alerts when the host
			// has no Wi-Fi/internet connection or is waking from system sleep.
			if m.shouldSuppressAllDown(ctx) {
				continue
			}
			m.mu.Lock()
			if m.topoGen != expectedGen {
				m.mu.Unlock()
				return
			}
			st := m.endpoints[act.endpoint.ID]
			shouldAlert := false
			if st != nil {
				st.AllDown = true
				st.ManualPinned = false
				if !st.AllDownAlerted {
					st.AllDownAlerted = true
					shouldAlert = true
				}
				st.LastSwitchAt = time.Now()
				st.LastSwitchMsg = "全部节点故障"
			}
			m.mu.Unlock()

			if shouldAlert && m.notifier != nil {
				title, msg := formatAllDownMessage(cfg.Language, act.endpoint)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeAllDown,
					Severity:   notify.SeverityCritical,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   nodeDisplayName(nodeMap, act.fromNodeID),
				}, cfg.Alerts)
			}
			continue
		}

		// Verify topology generation & pause state BEFORE mutating the live core selector so stale
		// async evaluations never desynchronize sing-box's selector from monitor state.
		m.mu.RLock()
		stillValid := !m.paused && m.topoGen == expectedGen
		m.mu.RUnlock()
		if !stillValid {
			return
		}

		if m.switcher != nil {
			if err := m.switcher.SelectOutbound(ctx, act.endpoint.ID, act.targetNodeID); err != nil {
				continue
			}
		}

		fromName := nodeDisplayName(nodeMap, act.fromNodeID)
		toName := nodeDisplayName(nodeMap, act.targetNodeID)

		m.mu.Lock()
		if m.topoGen != expectedGen {
			m.mu.Unlock()
			go m.ReconcileSelectors(context.Background())
			return
		}
		st := m.endpoints[act.endpoint.ID]
		if st != nil {
			st.ActiveNodeID = act.targetNodeID
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
			st.LastSwitchAt = time.Now()
			if act.eventType == notify.TypeFailover {
				if m.lastFailoverAt == nil {
					m.lastFailoverAt = map[string]time.Time{}
				}
				m.lastFailoverAt[act.endpoint.ID] = st.LastSwitchAt
			}
			if act.reason == "fastest" {
				if m.lastFastAt == nil {
					m.lastFastAt = map[string]time.Time{}
				}
				m.lastFastAt[act.endpoint.ID] = time.Now()
				if act.targetMS > 0 {
					st.LastSwitchMsg = fmt.Sprintf("自动优选最快 → %s (%dms)", toName, act.targetMS)
				} else {
					st.LastSwitchMsg = fmt.Sprintf("自动优选最快 → %s", toName)
				}
			} else {
				st.LastSwitchMsg = fmt.Sprintf("%s -> %s", fromName, toName)
			}
		}
		m.mu.Unlock()

		if m.notifier != nil {
			if act.eventType == notify.TypeFailover {
				title, msg := formatFailoverMessage(cfg.Language, act.endpoint, fromName, toName)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeFailover,
					Severity:   notify.SeverityWarning,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   fromName,
					ToNode:     toName,
				}, cfg.Alerts)
			} else if act.reason == "fastest" {
				title, msg := formatFastestSwitchMessage(cfg.Language, act.endpoint, fromName, toName, act.targetMS)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeFastestSwitch,
					Severity:   notify.SeverityInfo,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   fromName,
					ToNode:     toName,
				}, cfg.Alerts)
			} else {
				title, msg := formatRecoveredMessage(cfg.Language, act.endpoint, fromName, toName)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeRecovered,
					Severity:   notify.SeverityInfo,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   fromName,
					ToNode:     toName,
				}, cfg.Alerts)
			}
		}
	}
}

func (m *Monitor) nodeStatusLocked(nodeID string) string {
	if st, ok := m.nodes[nodeID]; ok && st != nil {
		return st.Status
	}
	return StatusUnknown
}

func formatFailoverMessage(_ string, ep config.Endpoint, fromName, toName string) (string, string) {
	return fmt.Sprintf("HS-PRX 节点故障转移 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：节点 %s 故障，已自动切换至 %s", ep.Name, ep.Port, fromName, toName)
}

func formatRecoveredMessage(_ string, ep config.Endpoint, fromName, toName string) (string, string) {
	return fmt.Sprintf("HS-PRX 节点已自动恢复 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：高优先级节点 %s 已恢复，已从 %s 自动切回", ep.Name, ep.Port, toName, fromName)
}

func formatFastestSwitchMessage(_ string, ep config.Endpoint, fromName, toName string, targetMS int64) (string, string) {
	if targetMS > 0 {
		return fmt.Sprintf("HS-PRX 自动切换最快节点 (:%d)", ep.Port),
			fmt.Sprintf("端口 %s (:%d)：已从 %s 自动切换至更快节点 %s（%dms）", ep.Name, ep.Port, fromName, toName, targetMS)
	}
	return fmt.Sprintf("HS-PRX 自动切换最快节点 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：已从 %s 自动切换至更快节点 %s", ep.Name, ep.Port, fromName, toName)
}

func formatAllDownMessage(_ string, ep config.Endpoint) (string, string) {
	return fmt.Sprintf("HS-PRX 严重告警：全部节点故障 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d) 绑定的全部 AnyTLS 节点均已故障（已排除本机断网），请检查节点服务状态或配置。", ep.Name, ep.Port)
}

func nodeDisplayName(nodes map[string]config.Node, id string) string {
	if n, ok := nodes[id]; ok && n.Name != "" {
		return n.Name
	}
	return id
}

func filterEnabledNodes(ids []string, nodes map[string]config.Node) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, ok := nodes[id]; ok && n.Enabled {
			out = append(out, id)
		}
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func indexOf(list []string, target string) int {
	for i, s := range list {
		if s == target {
			return i
		}
	}
	return -1
}
