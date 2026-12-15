package app

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

func buildMockDNSAnswer(query []byte) []byte {
	resp := make([]byte, len(query))
	copy(resp, query)
	// Set QR=1 (response), RD=1, RA=1, RCODE=0
	binary.BigEndian.PutUint16(resp[2:4], 0x8180)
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
