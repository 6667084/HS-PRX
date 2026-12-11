package app

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
