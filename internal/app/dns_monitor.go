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
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

type DNSServerStatus struct {
	Address       string    `json:"address"`
	Provider      string    `json:"provider"`
	Active        bool      `json:"active"`
	Status        string    `json:"status"` // unknown | healthy | down
	LatencyMS     int64     `json:"latency_ms"`
	LastError     string    `json:"last_error,omitempty"`
	LastCheckedAt time.Time `json:"last_checked_at,omitempty"`
}

type DNSProbeSummary struct {
	Active    string            `json:"active"`
	Selected  string            `json:"selected,omitempty"`
	Changed   bool              `json:"changed,omitempty"`
	LatencyMS int64             `json:"latency_ms,omitempty"`
	Servers   []DNSServerStatus `json:"servers"`
}

func DNSProviderName(rawAddr string) string {
	low := strings.ToLower(strings.TrimSpace(rawAddr))
	switch {
	case strings.Contains(low, "1.1.1.1"), strings.Contains(low, "1.0.0.1"), strings.Contains(low, "cloudflare"):
		return "Cloudflare"
	case strings.Contains(low, "8.8.8.8"), strings.Contains(low, "8.8.4.4"), strings.Contains(low, "dns.google"):
		return "Google"
	case strings.Contains(low, "9.9.9.9"), strings.Contains(low, "149.112.112.112"), strings.Contains(low, "quad9"):
		return "Quad9"
	case strings.Contains(low, "94.140.14.14"), strings.Contains(low, "94.140.15.15"), strings.Contains(low, "adguard"):
		return "AdGuard"
	case strings.Contains(low, "208.67.222.222"), strings.Contains(low, "opendns"):
		return "OpenDNS"
	case strings.Contains(low, "nextdns"):
		return "NextDNS"
	case strings.Contains(low, "223.5.5.5"), strings.Contains(low, "223.6.6.6"), strings.Contains(low, "alidns"):
		return "阿里 DNS"
	case strings.Contains(low, "119.29.29.29"), strings.Contains(low, "doh.pub"), strings.Contains(low, "dnspod"):
		return "腾讯 DNSPod"
	default:
		return "自定义 DNS"
	}
}

func (e *Engine) dnsStatusesLocked(cfg config.Config) []DNSServerStatus {
	list := cfg.DNS.RemoteDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.RemoteDNS}
	}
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
		st.Active = addr == cfg.DNS.RemoteDNS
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
	cfg := e.Config()
	if !cfg.DNS.AutoFailover {
		return
	}
	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return
	}
	activeAddr := cfg.DNS.RemoteDNS
	ms, err := probeSingleRemoteDNS(ctx, activeAddr, proxyURL, 5*time.Second)
	now := time.Now()

	e.mu.Lock()
	if e.dnsStates == nil {
		e.dnsStates = map[string]DNSServerStatus{}
	}
	if err == nil {
		e.dnsFailStreak = 0
		e.dnsStates[activeAddr] = DNSServerStatus{
			Address:       activeAddr,
			Provider:      DNSProviderName(activeAddr),
			Active:        true,
			Status:        "healthy",
			LatencyMS:     ms,
			LastCheckedAt: now,
		}
		e.mu.Unlock()
		e.notifyChange()
		return
	}

	e.dnsFailStreak++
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

	// Active remote DNS failed consecutively -> probe all backup vendors concurrently and switch to fastest healthy!
	servers, _ := e.probeRemoteDNSWithProxy(ctx, cfg, proxyURL)
	var best *DNSServerStatus
	for i := range servers {
		s := &servers[i]
		if s.Address == activeAddr || s.Status != "healthy" || s.LatencyMS <= 0 {
			continue
		}
		if best == nil || s.LatencyMS < best.LatencyMS {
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

	_, updErr := e.UpdateConfig(ctx, func(c *config.Config) error {
		c.DNS.RemoteDNS = nextAddr
		return nil
	}, true)
	if updErr != nil {
		return
	}

	e.mu.Lock()
	e.dnsFailStreak = 0
	e.mu.Unlock()

	c := e.Config()
	e.notifier.Emit(notify.Event{
		Type:     notify.TypeFailover,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 远端加密 DNS 已自动切换",
		Message:  fmt.Sprintf("远端 DNS %s 异常，已自动切换至 %s（%d ms）", prevProvider, nextProvider, nextMS),
	}, c.Alerts)
	e.notifyChange()
}

// ProbeRemoteDNS concurrently benchmarks every configured remote encrypted DNS server through the
// active AnyTLS proxy and returns real resolution latencies in milliseconds.
func (e *Engine) ProbeRemoteDNS(ctx context.Context) (DNSProbeSummary, error) {
	cfg := e.Config()
	proxyURL, ok := e.updaterProxyURL()
	if !ok {
		return DNSProbeSummary{}, errors.New("当前没有在线的代理节点，无法经代理测试远端加密 DNS")
	}
	servers, err := e.probeRemoteDNSWithProxy(ctx, cfg, proxyURL)
	if err != nil {
		return DNSProbeSummary{}, err
	}
	return DNSProbeSummary{
		Active:  cfg.DNS.RemoteDNS,
		Servers: servers,
	}, nil
}

// SelectFastestRemoteDNS benchmarks all configured remote DNS vendors via the active proxy and
// activates the fastest healthy provider automatically.
func (e *Engine) SelectFastestRemoteDNS(ctx context.Context) (DNSProbeSummary, error) {
	sum, err := e.ProbeRemoteDNS(ctx)
	if err != nil {
		return DNSProbeSummary{}, err
	}
	var best *DNSServerStatus
	for i := range sum.Servers {
		s := &sum.Servers[i]
		if s.Status == "healthy" && s.LatencyMS > 0 {
			if best == nil || s.LatencyMS < best.LatencyMS {
				best = s
			}
		}
	}
	if best == nil {
		return sum, errors.New("所有候选远端加密 DNS 均探测失败，请检查代理节点或网络连通性")
	}

	changed := best.Address != sum.Active
	if changed {
		if _, err := e.UpdateConfig(ctx, func(c *config.Config) error {
			c.DNS.RemoteDNS = best.Address
			return nil
		}, true); err != nil {
			return sum, err
		}
		e.mu.Lock()
		e.dnsFailStreak = 0
		e.mu.Unlock()
	}

	sum.Active = best.Address
	sum.Selected = best.Address
	sum.Changed = changed
	sum.LatencyMS = best.LatencyMS
	for i := range sum.Servers {
		sum.Servers[i].Active = sum.Servers[i].Address == best.Address
	}
	e.notifyChange()
	return sum, nil
}

func (e *Engine) probeRemoteDNSWithProxy(ctx context.Context, cfg config.Config, proxyURL *url.URL) ([]DNSServerStatus, error) {
	list := cfg.DNS.RemoteDNSList
	if len(list) == 0 {
		list = []string{cfg.DNS.RemoteDNS}
	}
	results := make([]DNSServerStatus, len(list))
	var wg sync.WaitGroup
	for i, addr := range list {
		wg.Add(1)
		go func(idx int, dnsAddr string) {
			defer wg.Done()
			ms, err := probeSingleRemoteDNS(ctx, dnsAddr, proxyURL, 5*time.Second)
			st := DNSServerStatus{
				Address:       dnsAddr,
				Provider:      DNSProviderName(dnsAddr),
				Active:        dnsAddr == cfg.DNS.RemoteDNS,
				LastCheckedAt: time.Now(),
			}
			if err == nil {
				st.Status = "healthy"
				st.LatencyMS = ms
			} else {
				st.Status = "down"
				st.LastError = formatDNSErrorZH(err)
			}
			results[idx] = st
		}(i, addr)
	}
	wg.Wait()

	e.mu.Lock()
	if e.dnsStates == nil {
		e.dnsStates = map[string]DNSServerStatus{}
	}
	for _, st := range results {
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
	return nil
}

func probeSingleRemoteDNS(ctx context.Context, rawAddr string, proxyURL *url.URL, timeout time.Duration) (int64, error) {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return 0, errors.New("DNS 地址为空")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	const txID uint16 = 0x5A3C
	query := buildDNSQueryPacket(txID, "www.gstatic.com")

	// Literal IP -> probe via TCP-53 over proxy CONNECT tunnel.
	if addr, err := netip.ParseAddr(s); err == nil {
		return probeDNSTCPViaProxy(reqCtx, net.JoinHostPort(addr.String(), "53"), "", false, proxyURL, query, txID)
	}

	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return 0, fmt.Errorf("DNS 地址无效：%s", rawAddr)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https", "h3":
		targetURL := s
		if scheme == "h3" {
			// Probe h3:// endpoints using HTTPS DoH on the same host/path through the HTTP loopback proxy.
			uCopy := *u
			uCopy.Scheme = "https"
			targetURL = uCopy.String()
		}
		return probeDoHViaProxy(reqCtx, targetURL, proxyURL, timeout, query, txID)
	case "tls":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "853"
		}
		return probeDNSTCPViaProxy(reqCtx, net.JoinHostPort(host, port), host, true, proxyURL, query, txID)
	case "tcp", "udp":
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "53"
		}
		return probeDNSTCPViaProxy(reqCtx, net.JoinHostPort(host, port), "", false, proxyURL, query, txID)
	default:
		return 0, fmt.Errorf("不支持的远程 DNS 协议：%s", scheme)
	}
}

func probeDoHViaProxy(ctx context.Context, dohURL string, proxyURL *url.URL, timeout time.Duration, query []byte, txID uint16) (int64, error) {
	tr := &http.Transport{
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dohURL, bytes.NewReader(query))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("User-Agent", "HS-PRX-DNSProbe/1.4")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if readErr != nil {
		return 0, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("DoH 返回 HTTP %d", resp.StatusCode)
	}
	if err := validateDNSResponsePacket(body, txID); err != nil {
		return 0, err
	}
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms, nil
}

func probeDNSTCPViaProxy(ctx context.Context, targetAddr, tlsServerName string, useTLS bool, proxyURL *url.URL, query []byte, txID uint16) (int64, error) {
	start := time.Now()
	var conn net.Conn
	var err error
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if proxyURL != nil {
		conn, err = dialViaHTTPConnect(ctx, dialer, proxyURL, targetAddr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", targetAddr)
	}
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if useTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: tlsServerName, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return 0, err
		}
		conn = tlsConn
	}

	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(query)))
	if _, err := conn.Write(append(lenBuf[:], query...)); err != nil {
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
	if err := validateDNSResponsePacket(resp, txID); err != nil {
		return 0, err
	}
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms, nil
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
