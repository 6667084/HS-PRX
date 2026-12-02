package health

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	NetReasonOnline      = ""
	NetReasonNoInterface = "no_interface"
	NetReasonNoInternet  = "no_internet"
	NetReasonSystemSleep = "system_sleep"
	NetReasonSystemWake  = "system_wake"
)

// NetworkState describes the local host's network connectivity status so HS-PRX can
// cleanly distinguish local Wi-Fi disconnects / sleep-wake transitions from real proxy node outages.
type NetworkState struct {
	Online    bool      `json:"online"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// NetworkMessage returns a clear Simplified Chinese explanation for an offline/transition reason.
func NetworkMessage(reason string) string {
	switch reason {
	case NetReasonNoInterface:
		return "当前未连接网络或 Wi-Fi 已断开，已暂停节点故障告警（恢复联网后自动重测）"
	case NetReasonNoInternet:
		return "当前本机无法访问互联网（断网或需完成 Wi-Fi 认证），已暂停节点故障告警"
	case NetReasonSystemSleep:
		return "系统即将进入休眠，已暂停节点故障监测"
	case NetReasonSystemWake:
		return "系统刚从休眠唤醒，正在等待网络连接恢复（已暂停节点故障告警）"
	default:
		return ""
	}
}

// NetworkChecker verifies whether the local host currently has network and direct internet access.
type NetworkChecker interface {
	// HasLocalNetwork performs a fast, zero-traffic check of local active interfaces,
	// kernel default routes, and OS network path status.
	HasLocalNetwork() (online bool, reason string)
	// CheckInternetReachable verifies whether the local host can reach public internet
	// infrastructure directly (strictly bypassing any proxy). Only invoked when node probes fail.
	CheckInternetReachable(ctx context.Context) (online bool, reason string)
}

// ConnectivityProbe defines a single direct internet reachability check endpoint.
type ConnectivityProbe struct {
	URL                string
	ExpectStatus       int
	ExpectBodyContains string
	AnyHTTPSStatus     bool // Any valid HTTP status over a verified TLS connection proves direct internet reachability.
}

// DefaultInternetChecks combines China-mainland and global direct endpoints (both HTTP 204
// captive-portal-safe probes and literal-IP TLS probes that require no local DNS).
var DefaultInternetChecks = []ConnectivityProbe{
	{URL: "http://connect.rom.miui.com/generate_204", ExpectStatus: http.StatusNoContent},
	{URL: "http://connectivitycheck.platform.hicloud.com/generate_204", ExpectStatus: http.StatusNoContent},
	{URL: "http://captive.apple.com/hotspot-detect.html", ExpectStatus: http.StatusOK, ExpectBodyContains: "Success"},
	{URL: "http://www.gstatic.com/generate_204", ExpectStatus: http.StatusNoContent},
	{URL: "https://223.5.5.5/dns-query", AnyHTTPSStatus: true},
	{URL: "https://1.1.1.1/cdn-cgi/trace", ExpectStatus: http.StatusOK},
}

// SystemNetworkChecker is the production NetworkChecker implementation for macOS and Linux.
type SystemNetworkChecker struct {
	osPathKnown  atomic.Bool
	osPathOnline atomic.Bool

	mu             sync.Mutex
	cacheEpoch     uint64
	hasCached      bool
	cachedOnline   bool
	cachedReason   string
	cachedAt       time.Time
	cacheTTL       time.Duration
	probeTimeout   time.Duration
	internetChecks []ConnectivityProbe
	routeCheckFn   func() bool
}

// NewSystemNetworkChecker creates a SystemNetworkChecker with production defaults.
func NewSystemNetworkChecker() *SystemNetworkChecker {
	return &SystemNetworkChecker{
		cacheTTL:       3 * time.Second,
		probeTimeout:   3500 * time.Millisecond,
		internetChecks: append([]ConnectivityProbe(nil), DefaultInternetChecks...),
		routeCheckFn:   hasUsableLocalRoute,
	}
}

// SetOSPathOnline records real-time OS network path status (e.g. macOS NWPathMonitor).
func (c *SystemNetworkChecker) SetOSPathOnline(online bool) {
	c.osPathKnown.Store(true)
	c.osPathOnline.Store(online)
	c.ResetCache()
}

// ResetCache invalidates any cached direct internet reachability result.
func (c *SystemNetworkChecker) ResetCache() {
	c.mu.Lock()
	c.cacheEpoch++
	c.hasCached = false
	c.cachedAt = time.Time{}
	c.mu.Unlock()
}

// HasLocalNetwork performs a zero-traffic check for an active non-loopback route or OS path.
func (c *SystemNetworkChecker) HasLocalNetwork() (bool, string) {
	if c.osPathKnown.Load() && !c.osPathOnline.Load() {
		return false, NetReasonNoInterface
	}
	fn := c.routeCheckFn
	if fn == nil {
		fn = hasUsableLocalRoute
	}
	if !fn() {
		return false, NetReasonNoInterface
	}
	return true, NetReasonOnline
}

// CheckInternetReachable races lightweight direct probes (Proxy: nil) to confirm whether
// the host actually has public internet access when proxy nodes fail.
func (c *SystemNetworkChecker) CheckInternetReachable(ctx context.Context) (bool, string) {
	if ok, reason := c.HasLocalNetwork(); !ok {
		return false, reason
	}

	c.mu.Lock()
	ttl := c.cacheTTL
	if ttl <= 0 {
		ttl = 3 * time.Second
	}
	if c.hasCached && time.Since(c.cachedAt) < ttl {
		online, reason := c.cachedOnline, c.cachedReason
		c.mu.Unlock()
		return online, reason
	}
	epoch := c.cacheEpoch
	timeout := c.probeTimeout
	if timeout <= 0 {
		timeout = 3500 * time.Millisecond
	}
	checks := append([]ConnectivityProbe(nil), c.internetChecks...)
	c.mu.Unlock()

	if len(checks) == 0 {
		return true, NetReasonOnline
	}

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resCh := make(chan bool, len(checks))
	for _, chk := range checks {
		go func(p ConnectivityProbe) {
			resCh <- runConnectivityProbe(probeCtx, p, timeout)
		}(chk)
	}

	online := false
	for range checks {
		if <-resCh {
			online = true
			cancel()
			break
		}
	}

	// If parent caller canceled the check mid-flight, do not poison cache with a false offline result.
	if !online && ctx.Err() != nil {
		return false, NetReasonNoInternet
	}

	reason := NetReasonOnline
	if !online {
		// Re-check local interface in case Wi-Fi dropped while probes were in flight.
		if localOK, localReason := c.HasLocalNetwork(); !localOK {
			reason = localReason
		} else {
			reason = NetReasonNoInternet
		}
	}

	c.mu.Lock()
	if c.cacheEpoch == epoch {
		c.hasCached = true
		c.cachedOnline = online
		c.cachedReason = reason
		c.cachedAt = time.Now()
	}
	c.mu.Unlock()
	return online, reason
}

func runConnectivityProbe(ctx context.Context, p ConnectivityProbe, timeout time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	tr := &http.Transport{
		Proxy:                 nil, // NEVER route connectivity verification through any proxy or HTTP_PROXY env var!
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		// Reject 30x redirects so captive portals redirecting to a login page cannot spoof connectivity.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "HS-PRX-NetCheck/1.8")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	if p.AnyHTTPSStatus {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return resp.StatusCode > 0 && resp.StatusCode < 500
	}
	if p.ExpectStatus > 0 && resp.StatusCode != p.ExpectStatus {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return false
	}
	if p.ExpectBodyContains != "" {
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 2048))
		if rerr != nil {
			return false
		}
		return strings.Contains(string(body), p.ExpectBodyContains)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	return true
}

// hasUsableLocalRoute performs a fast, zero-packet check verifying both:
// 1) at least one active non-loopback network interface with a non-link-local unicast IP exists, and
// 2) the OS kernel routing table has a default route to at least one public IPv4 or IPv6 address.
func hasUsableLocalRoute() bool {
	if !hasActiveUnicastInterface() {
		return false
	}
	routeTargets := []struct {
		network string
		address string
	}{
		{"udp4", "223.5.5.5:53"},
		{"udp4", "1.1.1.1:53"},
		{"udp6", "[2400:3200::1]:53"},
		{"udp6", "[2606:4700:4700::1111]:53"},
	}
	for _, tgt := range routeTargets {
		// UDP dial only invokes kernel connect(2) route lookup without transmitting any packets.
		conn, err := net.DialTimeout(tgt.network, tgt.address, 200*time.Millisecond)
		if err != nil {
			continue
		}
		udpAddr, _ := conn.LocalAddr().(*net.UDPAddr)
		_ = conn.Close()
		if udpAddr == nil {
			continue
		}
		if addr, ok := netip.AddrFromSlice(udpAddr.IP); ok {
			addr = addr.Unmap()
			if isRoutableHostAddr(addr) {
				return true
			}
		}
	}
	return false
}

func hasActiveUnicastInterface() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		// If enumerating interfaces fails in a restricted sandbox, fall back to route checks.
		return true
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if addr, ok := netip.AddrFromSlice(ip); ok {
				if isRoutableHostAddr(addr.Unmap()) {
					return true
				}
			}
		}
	}
	return false
}

func isRoutableHostAddr(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	return !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() && !a.IsMulticast() && !a.IsUnspecified()
}
