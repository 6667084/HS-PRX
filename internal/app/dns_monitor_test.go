package app

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

func buildMockDNSAnswer(query []byte) []byte {
	resp := make([]byte, 0, len(query)+16)
	resp = append(resp, query...)
	// Set QR=1 (response), RD=1, RA=1, RCODE=0, ANCOUNT=1
	binary.BigEndian.PutUint16(resp[2:4], 0x8180)
	binary.BigEndian.PutUint16(resp[6:8], 1)
	resp = append(resp,
		0xc0, 0x0c, // compression pointer to QNAME at offset 12
		0x00, 0x01, // TYPE A
		0x00, 0x01, // CLASS IN
		0x00, 0x00, 0x00, 0x3c, // TTL 60s
		0x00, 0x04, // RDLENGTH 4
		93, 184, 216, 34, // example IP
	)
	return resp
}

func TestRemoteDNSWireProbeAndProviderNames(t *testing.T) {
	if got := DNSProviderName("https://1.1.1.1/dns-query"); got != "Cloudflare" {
		t.Fatalf("expected Cloudflare, got %s", got)
	}
	if got := DNSProviderName("https://8.8.8.8/dns-query"); got != "Google" {
		t.Fatalf("expected Google, got %s", got)
	}
	if got := DNSProviderName("https://9.9.9.9/dns-query"); got != "Quad9" {
		t.Fatalf("expected Quad9, got %s", got)
	}
	if got := DNSProviderName("https://94.140.14.14/dns-query"); got != "AdGuard" {
		t.Fatalf("expected AdGuard, got %s", got)
	}

	// Verify RFC 1035 query & response validation directly.
	pkt := buildDNSQueryPacket(0x1234, "www.gstatic.com")
	if len(pkt) < 20 {
		t.Fatalf("query packet too short: %d", len(pkt))
	}
	ans := buildMockDNSAnswer(pkt)
	if err := validateDNSResponsePacket(ans, 0x1234); err != nil {
		t.Fatalf("valid DNS answer rejected: %v", err)
	}
	if err := validateDNSResponsePacket(ans, 0x9999); err == nil {
		t.Fatal("expected TxID mismatch error")
	}

	// Verify DoH HTTP wire-format probe against a real local TLS DoH server (using insecure? Wait: use TCP-53 or HTTP server test).
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/dns-message" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		q, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer dohSrv.Close()

	ms, err := probeDoHViaProxy(context.Background(), dohSrv.URL+"/dns-query", nil, 3*time.Second, pkt, 0x1234)
	if err != nil || ms < 1 {
		t.Fatalf("expected healthy DoH probe, got ms=%d err=%v", ms, err)
	}
	if _, err := probeDoHViaProxy(context.Background(), dohSrv.URL+"/fail", nil, 3*time.Second, pkt, 0x1234); err == nil {
		t.Fatal("expected error on 503 DoH server")
	}
}

func TestDoHProbeWarmupExcludesColdHandshakeSkew(t *testing.T) {
	var hits int
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		q, _ := io.ReadAll(r.Body)
		if hits == 1 {
			// Simulate slow cold TLS/connection handshake on first request.
			time.Sleep(110 * time.Millisecond)
		} else {
			// Steady-state warm queries are fast (~5ms).
			time.Sleep(5 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer dohSrv.Close()

	pkt := buildDNSQueryPacket(0x4321, "www.gstatic.com")
	ms, jitter, err := probeDoHViaProxyDetailed(context.Background(), dohSrv.URL+"/dns-query", nil, 4*time.Second, pkt, 0x4321)
	if err != nil {
		t.Fatalf("expected healthy DoH probe, got err=%v", err)
	}
	if hits < 3 {
		t.Fatalf("expected warmup + at least 2 warm queries, got %d hits", hits)
	}
	if ms >= 80 {
		t.Fatalf("expected warm steady-state latency (<80ms, excluding 110ms cold warmup), got %dms (jitter=%dms)", ms, jitter)
	}

	med, jit := summarizeDNSSamples([]int64{18, 22, 180})
	if med != 22 || jit <= 0 {
		t.Fatalf("expected median 22 with positive jitter, got med=%d jit=%d", med, jit)
	}

	// Follow-up HTTP 503 failure on warm queries must NOT be masked as healthy.
	var failHits int
	flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failHits++
		q, _ := io.ReadAll(r.Body)
		if failHits == 1 {
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(buildMockDNSAnswer(q))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer flakySrv.Close()

	if _, _, err := probeDoHViaProxyDetailed(context.Background(), flakySrv.URL+"/dns-query", nil, 3*time.Second, pkt, 0x4321); err == nil {
		t.Fatal("expected error when follow-up warm DoH queries return 503")
	}
}

func TestDNSProviderNamesOpenDNSAndDNSCacheStatusMetadata(t *testing.T) {
	cases := map[string]string{
		"1.1.1.1":                         "Cloudflare",
		"208.67.222.222":                  "OpenDNS",
		"208.67.220.220":                  "OpenDNS",
		"https://146.112.41.2/dns-query":  "OpenDNS",
		"https://146.112.41.3/dns-query":  "OpenDNS",
		"https://223.5.5.5/dns-query":     "阿里 DNS",
		"https://1.12.12.12/dns-query":    "腾讯 DNSPod",
		"https://120.53.53.53/dns-query":  "腾讯 DNSPod",
		"local":                           "系统默认 DNS",
		"https://custom-dns.example/dnsq": "自定义 DNS",
	}
	for addr, want := range cases {
		if got := DNSProviderName(addr); got != want {
			t.Fatalf("DNSProviderName(%q) = %q, want %q", addr, got, want)
		}
	}

	// Verify Engine DNSCacheStatus exposes presets, honest enumeration disclosure, and runtime failover flag
	// without mutating persisted cfg.DNS.RemoteDNS.
	dir := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", dir)
	paths := config.PathsFromDirs(dir+"/cfg", dir+"/data")
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })

	st := eng.DNSCacheStatus()
	if st.EnumerationSupported {
		t.Fatal("expected EnumerationSupported=false (sing-box Clash API does not expose full cache enumeration)")
	}
	if st.EnumerationNote == "" || st.CacheScopeNote == "" {
		t.Fatalf("expected honest non-empty cache notes, got %+v", st)
	}
	if len(st.Presets.RemoteUDP) < 5 || len(st.Presets.RemoteDoH) < 5 || len(st.Presets.Direct) < 3 {
		t.Fatalf("expected complete preset catalog including OpenDNS, got %+v", st.Presets)
	}
	if st.PreferredRemoteDNS != "1.1.1.1" || st.ActiveRemoteDNS != "1.1.1.1" || st.RuntimeFailover {
		t.Fatalf("unexpected default remote DNS cache status: %+v", st)
	}

	// Simulate runtime DNS failover to OpenDNS while persisted preference stays 1.1.1.1.
	eng.mu.Lock()
	eng.runtimeRemoteDNS = "208.67.222.222"
	eng.mu.Unlock()
	stFailover := eng.DNSCacheStatus()
	if !stFailover.RuntimeFailover || stFailover.ActiveRemoteDNS != "208.67.222.222" || stFailover.PreferredRemoteDNS != "1.1.1.1" {
		t.Fatalf("unexpected runtime failover status: %+v", stFailover)
	}
	if got := eng.Config().DNS.RemoteDNS; got != "1.1.1.1" {
		t.Fatalf("runtime failover must not mutate persisted cfg.DNS.RemoteDNS, got %q", got)
	}
}

func startDelayedMockUDPDNS(t *testing.T, delay time.Duration) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			q := append([]byte(nil), buf[:n]...)
			go func(pkt []byte, to net.Addr) {
				if delay > 0 {
					time.Sleep(delay)
				}
				_, _ = pc.WriteTo(buildMockDNSAnswer(pkt), to)
			}(q, addr)
		}
	}()
	return "udp://" + pc.LocalAddr().String()
}

func startSilentDeadUDPDNS(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := pc.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	return "udp://" + pc.LocalAddr().String()
}

func TestDirectDNSProbeSelectFastestAndRuntimeFailover(t *testing.T) {
	// Verify newly added domestic DNS provider labels.
	for addr, want := range map[string]string{
		"114.114.114.114": "114 DNS",
		"180.76.76.76":    "百度 DNS",
		"117.50.10.10":    "OneDNS",
		"101.226.4.6":     "DNSPai",
	} {
		if got := DNSProviderName(addr); got != want {
			t.Fatalf("DNSProviderName(%q) = %q, want %q", addr, got, want)
		}
	}

	slowAddr := startDelayedMockUDPDNS(t, 55*time.Millisecond)
	fastAddr := startDelayedMockUDPDNS(t, 2*time.Millisecond)
	deadAddr := startSilentDeadUDPDNS(t)

	dir := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", dir)
	paths := config.PathsFromDirs(dir+"/cfg", dir+"/data")
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })

	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.DNS.DirectDNS = slowAddr
		c.DNS.DirectDNSList = []string{slowAddr, fastAddr, deadAddr}
		return nil
	}, false); err != nil {
		t.Fatalf("UpdateConfig direct DNS list failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	// 1. ProbeDirectDNS tests all 3 local candidates without requiring a running proxy.
	sum, err := eng.ProbeDirectDNS(ctx)
	if err != nil {
		t.Fatalf("ProbeDirectDNS failed: %v", err)
	}
	if len(sum.Servers) != 3 {
		t.Fatalf("expected 3 direct DNS results, got %+v", sum.Servers)
	}
	byAddr := map[string]DNSServerStatus{}
	for _, s := range sum.Servers {
		byAddr[s.Address] = s
	}
	if byAddr[fastAddr].Status != "healthy" || byAddr[slowAddr].Status != "healthy" || byAddr[deadAddr].Status != "down" {
		t.Fatalf("unexpected direct probe statuses: %+v", byAddr)
	}
	if byAddr[fastAddr].LatencyMS >= byAddr[slowAddr].LatencyMS {
		t.Fatalf("expected fast (%dms) < slow (%dms)", byAddr[fastAddr].LatencyMS, byAddr[slowAddr].LatencyMS)
	}

	// 2. SelectFastestDirectDNS switches persisted DirectDNS to fastAddr (gap > 10ms).
	res, err := eng.SelectFastestDirectDNS(ctx)
	if err != nil {
		t.Fatalf("SelectFastestDirectDNS failed: %v", err)
	}
	if !res.Changed || res.Active != fastAddr {
		t.Fatalf("expected switch to fastAddr=%s, got %+v", fastAddr, res)
	}
	if got := eng.Config().DNS.DirectDNS; got != fastAddr {
		t.Fatalf("expected persisted DirectDNS=%s, got %s", fastAddr, got)
	}

	// 3. Re-running SelectFastestDirectDNS stays on fastAddr with Changed=false.
	res2, err := eng.SelectFastestDirectDNS(ctx)
	if err != nil {
		t.Fatalf("second SelectFastestDirectDNS failed: %v", err)
	}
	if res2.Changed || res2.Active != fastAddr {
		t.Fatalf("expected no-op on already-fastest direct DNS, got %+v", res2)
	}

	// 4. applyDirectRuntimeView rotates failed primary to tail so sing-box's 1st backup is healthy.
	viewCfg := config.DefaultConfig()
	viewCfg.DNS.DirectDNS = deadAddr
	viewCfg.DNS.DirectDNSList = []string{deadAddr, fastAddr, slowAddr}
	applyDirectRuntimeView(&viewCfg, fastAddr)
	if viewCfg.DNS.DirectDNS != fastAddr || len(viewCfg.DNS.DirectDNSList) != 3 || viewCfg.DNS.DirectDNSList[0] != fastAddr || viewCfg.DNS.DirectDNSList[1] != slowAddr || viewCfg.DNS.DirectDNSList[2] != deadAddr {
		t.Fatalf("unexpected direct runtime view ordering: %+v", viewCfg.DNS)
	}

	// 5. Runtime direct DNS failover flag does NOT mutate persisted cfg.DNS.DirectDNS
	//    and ActiveDirectBackupDNS matches sing-box's runtime backup order (L1).
	eng.mu.Lock()
	eng.runtimeDirectDNS = slowAddr
	eng.mu.Unlock()
	st := eng.DNSCacheStatus()
	if !st.DirectRuntimeFailover || st.ActiveDirectDNS != slowAddr || st.PreferredDirectDNS != fastAddr {
		t.Fatalf("unexpected direct runtime failover cache status: %+v", st)
	}
	if st.ActiveDirectBackupDNS != deadAddr {
		t.Fatalf("expected ActiveDirectBackupDNS=%s (rotated away from failed preferred %s), got %q", deadAddr, fastAddr, st.ActiveDirectBackupDNS)
	}
	if got := eng.Config().DNS.DirectDNS; got != fastAddr {
		t.Fatalf("runtime direct failover must not overwrite persisted DirectDNS, got %s", got)
	}

	// 6. M1: SelectFastestDirectDNSChecked rejects stale If-Match revision with ConfigConflictError.
	_, curRev := eng.ConfigWithRevision()
	if _, _, err := eng.SelectFastestDirectDNSChecked(ctx, curRev+99); err == nil {
		t.Fatal("expected ConfigConflictError for stale expectedRev on SelectFastestDirectDNSChecked")
	} else {
		var conflict *ConfigConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected ConfigConflictError, got %T: %v", err, err)
		}
	}

	// 7. M4: h3:// must NOT spoof TCP HTTPS health checks; return explicit unsupported error.
	if _, _, err := probeSingleDirectDNSDetailed(ctx, "h3://1.1.1.1/dns-query", 2*time.Second); !errors.Is(err, errDNSHTTP3ProbeUnsupported) {
		t.Fatalf("expected errDNSHTTP3ProbeUnsupported for h3:// direct probe, got %v", err)
	}
	if _, _, err := probeSingleRemoteDNSDetailed(ctx, "h3://1.1.1.1/dns-query", nil, 2*time.Second); !errors.Is(err, errDNSHTTP3ProbeUnsupported) {
		t.Fatalf("expected errDNSHTTP3ProbeUnsupported for h3:// remote probe, got %v", err)
	}

	// 8. L2: Removing a candidate prunes stale entries from directDNSStates & disabling auto_failover clears ActiveDirectBackupDNS.
	if _, err := eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.DNS.DirectDNS = fastAddr
		c.DNS.DirectDNSList = []string{fastAddr}
		c.DNS.AutoFailover = false
		return nil
	}, false); err != nil {
		t.Fatalf("UpdateConfig prune test failed: %v", err)
	}
	eng.mu.RLock()
	_, hasRemovedSlow := eng.directDNSStates[slowAddr]
	_, hasRemovedDead := eng.directDNSStates[deadAddr]
	eng.mu.RUnlock()
	if hasRemovedSlow || hasRemovedDead {
		t.Fatalf("L2 regression: removed direct DNS candidates still lingered in directDNSStates")
	}
	if st2 := eng.DNSCacheStatus(); st2.ActiveDirectBackupDNS != "" {
		t.Fatalf("expected empty ActiveDirectBackupDNS when auto_failover=false, got %q", st2.ActiveDirectBackupDNS)
	}
}

func startMockTCPDNS(t *testing.T, closeAfterOne bool, delay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					var lenBuf [2]byte
					if _, err := io.ReadFull(c, lenBuf[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(lenBuf[:]))
					if n < 12 || n > 4096 {
						return
					}
					q := make([]byte, n)
					if _, err := io.ReadFull(c, q); err != nil {
						return
					}
					if delay > 0 {
						time.Sleep(delay)
					}
					ans := buildMockDNSAnswer(q)
					frame := make([]byte, 2+len(ans))
					binary.BigEndian.PutUint16(frame[:2], uint16(len(ans)))
					copy(frame[2:], ans)
					if _, err := c.Write(frame); err != nil {
						return
					}
					if closeAfterOne {
						return
					}
				}
			}(conn)
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestPickFailoverDNSOrderVsFastest(t *testing.T) {
	servers := []DNSServerStatus{
		{Address: "1.1.1.1", Status: "down"},
		{Address: "8.8.8.8", Status: "healthy", LatencyMS: 85, JitterMS: 4},
		{Address: "9.9.9.9", Status: "healthy", LatencyMS: 18, JitterMS: 2},
	}

	gotOrder := pickFailoverDNS(servers, "1.1.1.1", config.DNSStrategyOrder)
	if gotOrder == nil || gotOrder.Address != "8.8.8.8" {
		t.Fatalf("order strategy must pick first healthy backup (8.8.8.8), got %+v", gotOrder)
	}

	gotFastest := pickFailoverDNS(servers, "1.1.1.1", config.DNSStrategyFastest)
	if gotFastest == nil || gotFastest.Address != "9.9.9.9" {
		t.Fatalf("fastest strategy must pick lowest-score backup (9.9.9.9), got %+v", gotFastest)
	}
}

func TestDoHAndTCPConnReusedDetection(t *testing.T) {
	// 1. DoH with HTTP keep-alive must report ConnReused=true and exclude cold warmup latency.
	var kaHits int
	dohKeepAlive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kaHits++
		q, _ := io.ReadAll(r.Body)
		if kaHits == 1 {
			time.Sleep(80 * time.Millisecond)
		} else {
			time.Sleep(3 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer dohKeepAlive.Close()

	pkt := buildDNSQueryPacket(0x5678, dnsDirectWarmupDomain)
	mKA, err := probeDoHViaProxyMetrics(context.Background(), dohKeepAlive.URL+"/dns-query", nil, 4*time.Second, pkt, 0x5678, dnsDirectWarmProbeDomains)
	if err != nil {
		t.Fatalf("DoH keep-alive probe failed: %v", err)
	}
	if mKA.ConnReused == nil || !*mKA.ConnReused {
		t.Fatalf("expected ConnReused=true for keep-alive DoH, got %+v", mKA)
	}
	if mKA.ColdMS < 60 || mKA.LatencyMS >= 60 {
		t.Fatalf("expected cold>=60ms and warm<60ms, got %+v", mKA)
	}

	// 2. DoH sending Connection: close must report ConnReused=false (honest single-shot reconnect measurement).
	dohClose := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := io.ReadAll(r.Body)
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer dohClose.Close()

	mClose, err := probeDoHViaProxyMetrics(context.Background(), dohClose.URL+"/dns-query", nil, 4*time.Second, pkt, 0x5678, dnsDirectWarmProbeDomains)
	if err != nil {
		t.Fatalf("DoH Connection:close probe failed: %v", err)
	}
	if mClose.ConnReused == nil || *mClose.ConnReused {
		t.Fatalf("expected ConnReused=false for Connection:close DoH, got %+v", mClose)
	}

	// 3. Persistent RFC 7766 TCP DNS reports ConnReused=true; single-query TCP DNS succeeds with ConnReused=false.
	tcpPersist := startMockTCPDNS(t, false, 2*time.Millisecond)
	mTCPKeep, err := probeSingleDirectDNSMetrics(context.Background(), tcpPersist, 4*time.Second)
	if err != nil {
		t.Fatalf("persistent TCP DNS probe failed: %v", err)
	}
	if mTCPKeep.ConnReused == nil || !*mTCPKeep.ConnReused {
		t.Fatalf("expected ConnReused=true for persistent TCP DNS, got %+v", mTCPKeep)
	}

	tcpOnce := startMockTCPDNS(t, true, 2*time.Millisecond)
	mTCPOnce, err := probeSingleDirectDNSMetrics(context.Background(), tcpOnce, 4*time.Second)
	if err != nil {
		t.Fatalf("single-query TCP DNS probe should still succeed, got err=%v", err)
	}
	if mTCPOnce.ConnReused == nil || *mTCPOnce.ConnReused {
		t.Fatalf("expected ConnReused=false for single-query TCP DNS, got %+v", mTCPOnce)
	}
}

func TestWindowsSocketErrorsAndChineseFormatting(t *testing.T) {
	for _, msg := range []string{
		"wsarecv: An existing connection was forcibly closed by the remote host.",
		"wsasend: An established connection was aborted by the software in your host machine.",
		"read tcp 127.0.0.1:53: connection reset by peer",
		"write tcp: broken pipe",
	} {
		if !isConnClosedErr(errors.New(msg)) {
			t.Fatalf("isConnClosedErr(%q) = false, want true", msg)
		}
	}
	if got := formatDNSErrorZH(errors.New("lookup www.taobao.com: no such host")); got != "域名解析失败（本机 DNS 暂不可用）" {
		t.Fatalf("unexpected Chinese format for no such host: %q", got)
	}
	if got := formatDNSErrorZH(errors.New("wsarecv: An existing connection was forcibly closed by the remote host.")); got != "连接被中断" {
		t.Fatalf("unexpected Chinese format for Windows WSAECONNRESET: %q", got)
	}
	if got := formatDNSErrorZH(errors.New("wsasend: An established connection was aborted by the software in your host machine.")); got != "连接被中断" {
		t.Fatalf("unexpected Chinese format for Windows WSAECONNABORTED: %q", got)
	}
}

func TestDNSStrategyConfigAndRuntimeOverrideClearing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", dir)
	paths := config.PathsFromDirs(dir+"/cfg", dir+"/data")
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })

	// Invalid strategy must be rejected by Validate().
	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.DNS.RemoteStrategy = "invalid_mode"
		return nil
	}, false); err == nil {
		t.Fatal("expected error for invalid remote_strategy")
	}

	// Switch to fastest, simulate runtime override, then switch back to order -> override clears.
	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.DNS.RemoteStrategy = config.DNSStrategyFastest
		c.DNS.DirectStrategy = config.DNSStrategyFastest
		return nil
	}, false); err != nil {
		t.Fatalf("switch to fastest failed: %v", err)
	}
	st := eng.DNSCacheStatus()
	if st.RemoteStrategy != config.DNSStrategyFastest || st.DirectStrategy != config.DNSStrategyFastest {
		t.Fatalf("expected fastest strategies in DNSCacheStatus, got %+v", st)
	}

	eng.mu.Lock()
	eng.runtimeRemoteDNS = "8.8.8.8"
	eng.runtimeDirectDNS = "223.5.5.5"
	eng.mu.Unlock()

	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.DNS.RemoteStrategy = config.DNSStrategyOrder
		c.DNS.DirectStrategy = config.DNSStrategyOrder
		return nil
	}, false); err != nil {
		t.Fatalf("switch back to order failed: %v", err)
	}
	st2 := eng.DNSCacheStatus()
	if st2.RuntimeFailover || st2.DirectRuntimeFailover {
		t.Fatalf("switching fastest->order should clear runtime overrides, got %+v", st2)
	}
}

func TestValidateDNSResponsePacketRejectsEmptyTruncatedAndCorrupt(t *testing.T) {
	q := buildDNSQueryPacket(0x2233, "www.gstatic.com")

	// Valid A record answer passes.
	valid := buildMockDNSAnswer(q)
	if err := validateDNSResponsePacket(valid, 0x2233); err != nil {
		t.Fatalf("expected valid DNS answer to pass, got %v", err)
	}

	// Zero answers (ANCOUNT=0) must be rejected so broken resolvers aren't marked healthy 1ms.
	empty := append([]byte(nil), q...)
	binary.BigEndian.PutUint16(empty[2:4], 0x8180)
	if err := validateDNSResponsePacket(empty, 0x2233); err == nil {
		t.Fatal("expected ANCOUNT=0 response to be rejected")
	}

	// Truncated response (TC=1) must be rejected.
	truncFlag := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(truncFlag[2:4], 0x8380) // TC=1
	if err := validateDNSResponsePacket(truncFlag, 0x2233); err == nil {
		t.Fatal("expected TC=1 truncated response to be rejected")
	}

	// Truncated RDATA payload must be rejected.
	if err := validateDNSResponsePacket(valid[:len(valid)-2], 0x2233); err == nil {
		t.Fatal("expected truncated RDATA response to be rejected")
	}

	// io.ErrUnexpectedEOF must NOT be classified as a normal single-query server close.
	if isConnClosedErr(io.ErrUnexpectedEOF) {
		t.Fatal("io.ErrUnexpectedEOF must not be treated as normal server close")
	}
}

func TestDoHAndTCPPropagateErrorsAfterWarmSampleAndNilConnReusedOnTightBudget(t *testing.T) {
	// 1. DoH succeeding on warmup + 1st warm query then failing with HTTP 500 on 2nd warm query MUST fail.
	var hits int
	flakyDoH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		q, _ := io.ReadAll(r.Body)
		if hits == 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if hits == 1 {
			time.Sleep(5 * time.Millisecond)
		} else if hits == 2 {
			// Ensure diff > threshold so the 3rd query actually runs!
			time.Sleep(40 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer flakyDoH.Close()

	pkt := buildDNSQueryPacket(0x7711, dnsDirectWarmupDomain)
	// Force warm #1 vs warm #2 (hits 2 vs 3): hits 2 succeeds, hits 3 fails 500 -> must fail!
	if _, err := probeDoHViaProxyMetrics(context.Background(), flakyDoH.URL+"/dns-query", nil, 4*time.Second, pkt, 0x7711, dnsDirectWarmProbeDomains); err == nil {
		t.Fatal("expected HTTP 500 on 2nd warm DoH query to fail probe instead of being swallowed")
	}

	// 2. When warmup consumes nearly all budget (<300ms remaining), follow-up never runs -> ConnReused MUST be nil (unknown), NOT false!
	slowWarmDoH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := io.ReadAll(r.Body)
		time.Sleep(350 * time.Millisecond)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(buildMockDNSAnswer(q))
	}))
	defer slowWarmDoH.Close()

	tightCtx, cancel := context.WithTimeout(context.Background(), 550*time.Millisecond)
	defer cancel()
	mTight, err := probeDoHViaProxyMetrics(tightCtx, slowWarmDoH.URL+"/dns-query", nil, 550*time.Millisecond, pkt, 0x7711, dnsDirectWarmProbeDomains)
	if err != nil {
		t.Fatalf("expected warmup-only tight-budget DoH probe to succeed, got %v", err)
	}
	if mTight.ConnReused != nil {
		t.Fatalf("expected ConnReused=nil when budget skipped follow-up queries, got %v", *mTight.ConnReused)
	}
}

func TestProbeGenerationPreventsStaleOverwriteAndSingleCandidateReverify(t *testing.T) {
	fastAddr := startDelayedMockUDPDNS(t, 2*time.Millisecond)

	dir := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", dir)
	paths := config.PathsFromDirs(dir+"/cfg", dir+"/data")
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })

	// 1. Stale generation cannot overwrite a newer healthy result.
	oldGen := eng.nextDirectProbeGen()
	newGen := eng.nextDirectProbeGen()
	eng.mu.Lock()
	eng.storeDirectDNSStateLocked(newGen, DNSServerStatus{
		Address:   fastAddr,
		Status:    "healthy",
		LatencyMS: 5,
	})
	if ok := eng.storeDirectDNSStateLocked(oldGen, DNSServerStatus{
		Address:   fastAddr,
		Status:    "down",
		LastError: "stale timeout",
	}); ok {
		eng.mu.Unlock()
		t.Fatal("stale probe generation must not overwrite newer state")
	}
	got := eng.directDNSStates[fastAddr]
	eng.mu.Unlock()
	if got.Status != "healthy" || got.LatencyMS != 5 || got.EffectiveScoreMS != 5 {
		t.Fatalf("unexpected state after rejected stale overwrite: %+v", got)
	}

	// 2. Single-candidate direct DNS marked down heals via reverifyDownDNSCandidates even when AutoFailover=false.
	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.DNS.DirectDNS = fastAddr
		c.DNS.DirectDNSList = []string{fastAddr}
		c.DNS.AutoFailover = false
		c.DNS.DirectStrategy = config.DNSStrategyOrder
		return nil
	}, false); err != nil {
		t.Fatalf("UpdateConfig single direct candidate failed: %v", err)
	}
	eng.mu.Lock()
	eng.storeDirectDNSStateLocked(eng.directDNSProbeSeq+1, DNSServerStatus{
		Address:   fastAddr,
		Status:    "down",
		LastError: "域名解析失败（本机 DNS 暂不可用）",
	})
	eng.directDNSProbeSeq++
	eng.mu.Unlock()

	eng.reverifyDownDNSCandidates(context.Background())

	eng.mu.RLock()
	healed := eng.directDNSStates[fastAddr]
	eng.mu.RUnlock()
	if healed.Status != "healthy" || healed.LatencyMS < 1 {
		t.Fatalf("expected single-candidate down direct DNS to heal on reverify, got %+v", healed)
	}

	// 3. Config rejects DNS URL query params and never echoes secret tokens in validation error.
	badCfg := config.DefaultConfig()
	badCfg.DNS.RemoteDNS = "https://dns.example.com/dns-query?token=super-secret-value"
	err = badCfg.Validate()
	if err == nil {
		t.Fatal("expected DNS URL with query params to fail validation")
	}
	if errText := err.Error(); len(errText) == 0 || (len(errText) > 0 && containsSubstr(errText, "super-secret-value")) {
		t.Fatalf("validation error must not leak query token: %q", errText)
	}
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
