package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

func locateIsolatedSingboxForTest(t *testing.T, workDir string) (binPath, rulesSrcDir string) {
	t.Helper()
	if envBin := strings.TrimSpace(os.Getenv("HS_PRX_TEST_SINGBOX")); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin, filepath.Join("..", "..", ".cache", "bundled-assets", "rules")
		}
	}
	cacheDir := filepath.Join("..", "..", ".cache", "bundled-assets")
	pattern := filepath.Join(cacheDir, fmt.Sprintf("sing-box-*-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH))
	matches, _ := filepath.Glob(pattern)
	if len(matches) == 0 {
		t.Skipf("isolated sing-box archive not present (%s); skipping real-core DNS/Hosts test", pattern)
	}
	archive := matches[len(matches)-1]
	f, err := os.Open(archive)
	if err != nil {
		t.Fatalf("open %s: %v", archive, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip %s: %v", archive, err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	dst := filepath.Join(workDir, "hs-prx-core")
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read: %v", err)
		}
		if hdr.Typeflag == tar.TypeReg && (filepath.Base(hdr.Name) == "sing-box" || filepath.Base(hdr.Name) == "hs-prx-core") {
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				t.Fatalf("create bin: %v", err)
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				t.Fatalf("extract bin: %v", err)
			}
			_ = out.Close()
			return dst, filepath.Join(cacheDir, "rules")
		}
	}
	t.Fatalf("sing-box binary not found inside %s", archive)
	return "", ""
}

func copyRulesDir(t *testing.T, srcDir, dstDir string) {
	t.Helper()
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Skipf("bundled rules dir %s missing: %v", srcDir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".srs") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

type recordMockUDPDNS struct {
	pc      net.PacketConn
	records map[string][4]byte
	mu      sync.Mutex
	counts  map[string]int
}

func startRecordMockUDPDNS(t *testing.T, records map[string][4]byte) *recordMockUDPDNS {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &recordMockUDPDNS{
		pc:      pc,
		records: records,
		counts:  map[string]int{},
	}
	go s.serve()
	t.Cleanup(func() { _ = pc.Close() })
	return s
}

func (s *recordMockUDPDNS) Addr() string { return s.pc.LocalAddr().String() }

func (s *recordMockUDPDNS) QueryCount(domain string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[strings.ToLower(strings.TrimSuffix(domain, "."))]
}

func (s *recordMockUDPDNS) serve() {
	buf := make([]byte, 2048)
	for {
		n, addr, err := s.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if n < 12 {
			continue
		}
		pkt := append([]byte(nil), buf[:n]...)
		qname, qtype, qend := parseDNSQuestion(pkt)
		if qname == "" || qend <= 12 {
			continue
		}
		norm := strings.ToLower(strings.TrimSuffix(qname, "."))
		s.mu.Lock()
		s.counts[norm]++
		s.mu.Unlock()

		resp := make([]byte, 0, qend+16)
		resp = append(resp, pkt[:qend]...)
		// QR=1, RD=1, RA=1, RCODE=0
		binary.BigEndian.PutUint16(resp[2:4], 0x8180)
		binary.BigEndian.PutUint16(resp[4:6], 1) // QDCOUNT=1
		binary.BigEndian.PutUint16(resp[8:10], 0)
		binary.BigEndian.PutUint16(resp[10:12], 0)

		if ip, ok := s.records[norm]; ok && qtype == 1 {
			binary.BigEndian.PutUint16(resp[6:8], 1) // ANCOUNT=1
			resp = append(resp,
				0xc0, 0x0c, // pointer to QNAME at offset 12
				0x00, 0x01, // TYPE A
				0x00, 0x01, // CLASS IN
				0x00, 0x00, 0x00, 0x3c, // TTL 60s
				0x00, 0x04, // RDLENGTH 4
				ip[0], ip[1], ip[2], ip[3],
			)
		} else {
			binary.BigEndian.PutUint16(resp[6:8], 0) // NODATA
		}
		_, _ = s.pc.WriteTo(resp, addr)
	}
}

func parseDNSQuestion(pkt []byte) (name string, qtype uint16, end int) {
	pos := 12
	var labels []string
	for pos < len(pkt) {
		l := int(pkt[pos])
		pos++
		if l == 0 {
			break
		}
		if pos+l > len(pkt) {
			return "", 0, 0
		}
		labels = append(labels, string(pkt[pos:pos+l]))
		pos += l
	}
	if pos+4 > len(pkt) {
		return "", 0, 0
	}
	qtype = binary.BigEndian.Uint16(pkt[pos : pos+2])
	return strings.Join(labels, "."), qtype, pos + 4
}

func pickFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// TestIsolatedRealSingboxDNSSplitHostsCacheAndReload runs a real isolated sing-box 1.14.x
// core in t.TempDir() with random 127.0.0.1:0 ports, verifying:
// 1. All 3 DNS split modes (direct_proxy, cn_whitelist, strict) + custom Hosts + OpenDNS pass `sing-box check`.
// 2. Custom Hosts override works on BOTH direct and AnyTLS-proxied requests while keeping Host header intact.
// 3. Default `resolve_for_ip_rules: false` sends 0 queries to remote DNS on proxied domain requests.
// 4. Live Clash API `/dns/query` and zero-restart `POST /cache/dns/flush` work without changing core PID.
// 5. `cn_whitelist` (geoip-cn / china_ip_list) accepts CN IP from direct DNS and falls back to remote DNS for non-CN IP.
func TestIsolatedRealSingboxDNSSplitHostsCacheAndReload(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real sing-box integration test in -short mode")
	}

	workDir := t.TempDir()
	binPath, rulesSrcDir := locateIsolatedSingboxForTest(t, workDir)

	paths := config.PathsFromDirs(filepath.Join(workDir, "cfg"), filepath.Join(workDir, "data"))
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(workDir, "no-bundled"))
	copyRulesDir(t, rulesSrcDir, paths.RulesDir)

	// Start local HTTP echo target on 127.0.0.1:<echoPort>.
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "ECHO host=%s", r.Host)
	}))
	defer echoSrv.Close()
	echoURL, _ := url.Parse(echoSrv.URL)
	echoPort := echoURL.Port()

	// Start real AnyTLS upstream server behind a tcpGate so we can PROVE proxy traffic traversed AnyTLS!
	certPath, keyPath := generateSelfSignedCert(t, workDir)
	anytlsAddr := startRealAnyTLSServer(t, binPath, workDir, "test-user", "placeholder-anytls-pass", certPath, keyPath)
	gate := newTCPGate(t, anytlsAddr)
	anytlsHost := "127.0.0.1"
	anytlsPort := gate.Port()

	// Start two isolated local mock UDP DNS servers.
	// Use synthetic .net domains (not in geosite-private/geosite-cn/geosite-geolocation-!cn;
	// note RFC 2606 .test/.example are matched by geosite-private!).
	directDNS := startRecordMockUDPDNS(t, map[string][4]byte{
		"cn-site.hsprx-unit.net":      {114, 114, 114, 114}, // real CN IP inside geoip-cn.srs
		"foreign-site.hsprx-unit.net": {1, 1, 1, 1},         // non-CN IP -> must fall back to remote DNS
		"strict-cn.hsprx-unit.net":    {114, 114, 114, 115}, // CN CDN IP returned by direct DNS
	})
	remoteDNS := startRecordMockUDPDNS(t, map[string][4]byte{
		"foreign-site.hsprx-unit.net": {93, 184, 216, 34},   // authoritative remote answer
		"strict-cn.hsprx-unit.net":    {114, 114, 114, 114}, // CN IP -> triggers direct re-resolve in strict mode
		"proxied-fast.hsprx-unit.net": {93, 184, 216, 35},
		"www.gstatic.com":             {142, 250, 190, 67},  // remote DNS probe warmup domain
		"cloudflare.com":              {104, 16, 132, 229},  // remote DNS probe warm sample #1
		"github.com":                  {140, 82, 121, 4},    // remote DNS probe warm sample #2
		"www.google.com":              {142, 250, 190, 68},  // remote DNS probe warm sample #3
	})

	// 1. Validate `sing-box check` across all 3 split modes + OpenDNS + Custom Hosts.
	for _, splitMode := range []string{config.DNSSplitDirectProxy, config.DNSSplitCNWhitelist, config.DNSSplitStrict} {
		checkCfg := config.DefaultConfig()
		checkCfg.Nodes = []config.Node{{
			ID: "n1", Name: "Loopback-AnyTLS", Server: anytlsHost, Port: anytlsPort,
			Password: "placeholder-anytls-pass", SNI: "localhost", Insecure: true, Enabled: true,
		}}
		checkCfg.Endpoints[0].Port = pickFreeTCPPort(t)
		checkCfg.Endpoints[0].NodeIDs = []string{"n1"}
		checkCfg.DNS.SplitMode = splitMode
		checkCfg.DNS.RemoteDNS = "208.67.222.222"
		checkCfg.DNS.RemoteDNSList = []string{"208.67.222.222", "https://146.112.41.2/dns-query"}
		checkCfg.DNS.DirectDNS = "https://223.5.5.5/dns-query"
		checkCfg.DNS.Hosts = []config.HostEntry{
			{Domain: "host-direct.example.test", Addresses: []string{"127.0.0.1"}, Enabled: true},
			{Domain: "host-proxy.example.test", Addresses: []string{"127.0.0.1"}, Enabled: true},
		}
		checkCfg.Normalize()
		compiled, _, err := singbox.Compile(singbox.CompileOptions{
			Config:      checkCfg,
			RulesDir:    paths.RulesDir,
			ClashAddr:   fmt.Sprintf("127.0.0.1:%d", pickFreeTCPPort(t)),
			ClashSecret: "placeholder-secret",
			ProbeAddr:   fmt.Sprintf("127.0.0.1:%d", pickFreeTCPPort(t)),
		})
		if err != nil {
			t.Fatalf("Compile(%s): %v", splitMode, err)
		}
		cfgPath := filepath.Join(workDir, "check-"+splitMode+".json")
		if err := os.WriteFile(cfgPath, compiled, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(binPath, "check", "-c", cfgPath).CombinedOutput()
		if err != nil {
			t.Fatalf("sing-box check failed for split_mode=%s: %v\n%s", splitMode, err, string(out))
		}
	}

	// 2. Start isolated Engine with real sing-box core in default fast direct_proxy mode.
	proxyPort := pickFreeTCPPort(t)
	cfg := config.DefaultConfig()
	cfg.Updates.CoreBinaryPath = binPath
	cfg.Updates.CoreAutoUpdate = false
	cfg.Updates.RulesAutoUpdate = false
	cfg.Health.IntervalSec = 300
	cfg.Health.ProbeURL = echoSrv.URL // keep 400ms startup probe 100% isolated on loopback!
	cfg.Nodes = []config.Node{{
		ID: "n1", Name: "Loopback-AnyTLS", Server: anytlsHost, Port: anytlsPort,
		Password: "placeholder-anytls-pass", SNI: "localhost", Insecure: true, Enabled: true,
	}}
	cfg.Endpoints = []config.Endpoint{{
		ID: "ep-default", Name: "TestProxy", Protocol: config.ProtocolMixed,
		Listen: "127.0.0.1", Port: proxyPort, NodeIDs: []string{"n1"}, Enabled: true,
	}}
	cfg.Routing.Mode = config.RouteBypassCN
	cfg.Routing.Whitelist = []string{"full:host-direct.hsprx-unit.net"}
	cfg.Routing.Blacklist = []string{"full:host-proxy.hsprx-unit.net"}
	cfg.Routing.BlacklistAction = config.BlacklistActionProxy
	cfg.DNS.SplitMode = config.DNSSplitDirectProxy
	cfg.DNS.ResolveForIPRules = false
	cfg.DNS.DirectDNS = "udp://" + directDNS.Addr()
	cfg.DNS.RemoteDNS = "udp://" + remoteDNS.Addr()
	cfg.DNS.RemoteDNSList = []string{"udp://" + remoteDNS.Addr()}
	cfg.DNS.Hosts = []config.HostEntry{
		{Domain: "host-direct.hsprx-unit.net", Addresses: []string{"127.0.0.1"}, Enabled: true},
		{Domain: "host-proxy.hsprx-unit.net", Addresses: []string{"127.0.0.1"}, Enabled: true},
	}

	store := config.NewStore(paths)
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	eng.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = eng.Shutdown() })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Engine.Start: %v", err)
	}

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxyPort))
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}

	// 2a. Custom Host via DIRECT route must reach local echo server with Host header preserved.
	resp, err := client.Get(fmt.Sprintf("http://host-direct.hsprx-unit.net:%s/", echoPort))
	if err != nil {
		t.Fatalf("direct custom host request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "host-direct.hsprx-unit.net") {
		t.Fatalf("direct custom host mismatch: status=%d body=%q", resp.StatusCode, string(body))
	}

	// 2b. Custom Host via PROXY (AnyTLS) route must traverse tcpGate -> AnyTLS with Host preserved,
	//     and send ZERO queries to remoteDNS!
	bytesBefore := gate.Bytes()
	resp2, err := client.Get(fmt.Sprintf("http://host-proxy.hsprx-unit.net:%s/", echoPort))
	if err != nil {
		t.Fatalf("proxied custom host request failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != 200 || !strings.Contains(string(body2), "host-proxy.hsprx-unit.net") {
		t.Fatalf("proxied custom host mismatch: status=%d body=%q", resp2.StatusCode, string(body2))
	}
	if gate.Bytes() <= bytesBefore {
		t.Fatalf("expected proxied custom host traffic to traverse real AnyTLS gate (bytes %d -> %d)", bytesBefore, gate.Bytes())
	}
	if cnt := remoteDNS.QueryCount("host-proxy.hsprx-unit.net"); cnt != 0 {
		t.Fatalf("expected 0 remote DNS queries for custom host under resolve_for_ip_rules=false, got %d", cnt)
	}

	// 2c. Live Clash API `/dns/query` resolves custom host cleanly.
	qRec, err := eng.QueryDNS(ctx, "host-proxy.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS custom host failed: %v", err)
	}
	if len(qRec.Answers) == 0 || qRec.Answers[0].Data != "127.0.0.1" {
		t.Fatalf("QueryDNS expected 127.0.0.1 for custom host, got %+v", qRec)
	}

	// 2d. Mark n1 healthy via isolated loopback ProbeURL, then test real SOCKS5 UDP ASSOCIATE
	//     DNS probing via mixed hs-probe-in -> AnyTLS -> local UDP remoteDNS!
	eng.Monitor().ProbeAll(ctx)
	probeSum, err := eng.ProbeRemoteDNS(ctx)
	if err != nil {
		t.Fatalf("ProbeRemoteDNS over SOCKS5 UDP ASSOCIATE failed: %v", err)
	}
	if len(probeSum.Servers) != 1 || probeSum.Servers[0].Status != "healthy" || probeSum.Servers[0].LatencyMS <= 0 {
		t.Fatalf("expected healthy UDP remote DNS probe via SOCKS5 UDP ASSOCIATE, got %+v", probeSum)
	}

	// 2d. Zero-restart `FlushDNSCache` must succeed while keeping the exact same sing-box PID!
	pidBefore := eng.Core().Status().PID
	cacheSt, err := eng.FlushDNSCache(ctx)
	if err != nil {
		t.Fatalf("FlushDNSCache failed: %v", err)
	}
	pidAfter := eng.Core().Status().PID
	if pidBefore <= 0 || pidAfter != pidBefore {
		t.Fatalf("FlushDNSCache must not restart core: pid %d -> %d", pidBefore, pidAfter)
	}
	if cacheSt.FlushCount != 1 || cacheSt.LastFlushedAt.IsZero() {
		t.Fatalf("unexpected cache status after flush: %+v", cacheSt)
	}

	// 3. Hot-reload into `cn_whitelist` split mode (single-check Reload) and verify geoip-cn evaluation!
	if _, err := eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.DNS.SplitMode = config.DNSSplitCNWhitelist
		return nil
	}, true); err != nil {
		t.Fatalf("UpdateConfig to cn_whitelist failed: %v", err)
	}

	// 3a. CN domain returning 114.114.114.114 (inside geoip-cn.srs) must return 114.114.114.114!
	cnRec, err := eng.QueryDNS(ctx, "cn-site.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS cn-site failed: %v", err)
	}
	if len(cnRec.Answers) == 0 || cnRec.Answers[0].Data != "114.114.114.114" {
		t.Fatalf("cn_whitelist expected 114.114.114.114 for CN IP, got %+v", cnRec)
	}

	// 3b. Foreign/poisoned domain returning 1.1.1.1 on direct DNS (NOT in geoip-cn.srs) must fall back to remote DNS (93.184.216.34)!
	forRec, err := eng.QueryDNS(ctx, "foreign-site.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS foreign-site failed: %v", err)
	}
	if len(forRec.Answers) == 0 || forRec.Answers[0].Data != "93.184.216.34" {
		t.Fatalf("cn_whitelist expected remote fallback 93.184.216.34 for non-CN direct IP, got %+v", forRec)
	}

	// 4. Hot-reload into `strict` split mode and verify zero-leak remote-first + geoip-cn direct re-resolve!
	if _, err := eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.DNS.SplitMode = config.DNSSplitStrict
		return nil
	}, true); err != nil {
		t.Fatalf("UpdateConfig to strict failed: %v", err)
	}
	strictFor, err := eng.QueryDNS(ctx, "proxied-fast.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS strict foreign failed: %v", err)
	}
	if len(strictFor.Answers) == 0 || strictFor.Answers[0].Data != "93.184.216.35" {
		t.Fatalf("strict expected remote 93.184.216.35, got %+v", strictFor)
	}
	if cnt := directDNS.QueryCount("proxied-fast.hsprx-unit.net"); cnt != 0 {
		t.Fatalf("strict mode leaked foreign domain to directDNS (%d queries)", cnt)
	}
	strictCN, err := eng.QueryDNS(ctx, "strict-cn.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS strict CN failed: %v", err)
	}
	if len(strictCN.Answers) == 0 || strictCN.Answers[0].Data != "114.114.114.115" {
		t.Fatalf("strict expected CN direct re-resolve 114.114.114.115, got %+v", strictCN)
	}
}

// TestIsolatedRealSingboxDirectDNSBackupAndFinalDirect runs a real isolated sing-box 1.14.x core
// verifying:
// 1. All 3 routing modes with final_action=direct + direct DNS backup pass `sing-box check`.
// 2. When the primary direct DNS is a silent blackhole, sing-box's in-core `evaluate` fallback
//    seamlessly resolves via `dns-direct-backup` without needing a restart.
// 3. With routing.mode=blacklist, blacklist_action=proxy, final_action=direct:
//    - Unmatched traffic goes DIRECT (AnyTLS tcpGate bytes unchanged).
//    - Blacklisted traffic traverses real AnyTLS proxy (tcpGate bytes increase).
//    - An enabled unbound endpoint STILL fails closed (connection rejected).
func TestIsolatedRealSingboxDirectDNSBackupAndFinalDirect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real sing-box integration test in -short mode")
	}

	workDir := t.TempDir()
	binPath, rulesSrcDir := locateIsolatedSingboxForTest(t, workDir)

	paths := config.PathsFromDirs(filepath.Join(workDir, "cfg"), filepath.Join(workDir, "data"))
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(workDir, "no-bundled"))
	copyRulesDir(t, rulesSrcDir, paths.RulesDir)

	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "ECHO host=%s", r.Host)
	}))
	defer echoSrv.Close()
	echoURL, _ := url.Parse(echoSrv.URL)
	echoPort := echoURL.Port()

	certPath, keyPath := generateSelfSignedCert(t, workDir)
	anytlsAddr := startRealAnyTLSServer(t, binPath, workDir, "test-user", "placeholder-anytls-pass", certPath, keyPath)
	gate := newTCPGate(t, anytlsAddr)

	// Dead primary direct DNS (silent UDP sink) + healthy backup direct DNS + remote DNS.
	deadPrimaryDirect := startSilentDeadUDPDNS(t)
	backupDirect := startRecordMockUDPDNS(t, map[string][4]byte{
		"cn-fallback.hsprx-unit.net":       {114, 114, 114, 119},
		"direct-via-backup.hsprx-unit.net": {127, 0, 0, 1},
	})
	remoteDNS := startRecordMockUDPDNS(t, map[string][4]byte{
		"proxy-only.hsprx-unit.net": {93, 184, 216, 44},
	})

	// 1. `sing-box check` across all 3 routing modes with final_action=direct + direct DNS backup.
	for _, mode := range []string{config.RouteBypassCN, config.RouteWhitelist, config.RouteBlacklist} {
		checkCfg := config.DefaultConfig()
		checkCfg.Nodes = []config.Node{{
			ID: "n1", Name: "Loopback-AnyTLS", Server: "127.0.0.1", Port: gate.Port(),
			Password: "placeholder-anytls-pass", SNI: "localhost", Insecure: true, Enabled: true,
		}}
		checkCfg.Endpoints = []config.Endpoint{
			{ID: "ep-default", Name: "Bound", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: pickFreeTCPPort(t), NodeIDs: []string{"n1"}, Enabled: true},
			{ID: "ep-unbound", Name: "Unbound", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: pickFreeTCPPort(t), NodeIDs: nil, Enabled: true},
		}
		checkCfg.Routing.Mode = mode
		checkCfg.Routing.FinalAction = config.FinalActionDirect
		checkCfg.Routing.Blacklist = []string{"full:proxy-only.hsprx-unit.net"}
		checkCfg.Routing.BlacklistAction = config.BlacklistActionProxy
		checkCfg.DNS.DirectDNS = deadPrimaryDirect
		checkCfg.DNS.DirectDNSList = []string{deadPrimaryDirect, "udp://" + backupDirect.Addr()}
		checkCfg.DNS.RemoteDNS = "udp://" + remoteDNS.Addr()
		checkCfg.DNS.RemoteDNSList = []string{"udp://" + remoteDNS.Addr()}
		checkCfg.Normalize()

		compiled, _, err := singbox.Compile(singbox.CompileOptions{
			Config:      checkCfg,
			RulesDir:    paths.RulesDir,
			ClashAddr:   fmt.Sprintf("127.0.0.1:%d", pickFreeTCPPort(t)),
			ClashSecret: "placeholder-secret",
			ProbeAddr:   fmt.Sprintf("127.0.0.1:%d", pickFreeTCPPort(t)),
		})
		if err != nil {
			t.Fatalf("Compile(mode=%s, final=direct): %v", mode, err)
		}
		cfgPath := filepath.Join(workDir, "check-direct-"+mode+".json")
		if err := os.WriteFile(cfgPath, compiled, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(binPath, "check", "-c", cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("sing-box check failed for mode=%s final=direct: %v\n%s", mode, err, string(out))
		}
	}

	// 2. Start isolated Engine with dead primary direct DNS + healthy backup + final_action=direct + unbound endpoint.
	boundPort := pickFreeTCPPort(t)
	unboundPort := pickFreeTCPPort(t)
	cfg := config.DefaultConfig()
	cfg.Updates.CoreBinaryPath = binPath
	cfg.Updates.CoreAutoUpdate = false
	cfg.Updates.RulesAutoUpdate = false
	cfg.Health.IntervalSec = 300
	cfg.Health.ProbeURL = echoSrv.URL
	cfg.Nodes = []config.Node{{
		ID: "n1", Name: "Loopback-AnyTLS", Server: "127.0.0.1", Port: gate.Port(),
		Password: "placeholder-anytls-pass", SNI: "localhost", Insecure: true, Enabled: true,
	}}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-default", Name: "BoundProxy", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: boundPort, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-unbound", Name: "UnboundProxy", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: unboundPort, NodeIDs: nil, Enabled: true},
	}
	cfg.Routing.Mode = config.RouteBlacklist
	cfg.Routing.BlacklistAction = config.BlacklistActionProxy
	cfg.Routing.FinalAction = config.FinalActionDirect
	cfg.Routing.Blacklist = []string{"full:proxy-only.hsprx-unit.net"}
	cfg.DNS.DirectDNS = deadPrimaryDirect
	cfg.DNS.DirectDNSList = []string{deadPrimaryDirect, "udp://" + backupDirect.Addr()}
	cfg.DNS.RemoteDNS = "udp://" + remoteDNS.Addr()
	cfg.DNS.RemoteDNSList = []string{"udp://" + remoteDNS.Addr()}
	cfg.DNS.Hosts = []config.HostEntry{
		{Domain: "direct-default.hsprx-unit.net", Addresses: []string{"127.0.0.1"}, Enabled: true},
		{Domain: "proxy-only.hsprx-unit.net", Addresses: []string{"127.0.0.1"}, Enabled: true},
	}

	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	eng.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = eng.Shutdown() })

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Engine.Start: %v", err)
	}

	// 2a. Dead primary direct DNS must seamlessly fall back in-core to backup direct DNS!
	fbRec, err := eng.QueryDNS(ctx, "cn-fallback.hsprx-unit.net", "A")
	if err != nil {
		t.Fatalf("QueryDNS with dead primary direct DNS failed: %v", err)
	}
	if len(fbRec.Answers) == 0 || fbRec.Answers[0].Data != "114.114.114.119" {
		t.Fatalf("expected backup direct DNS answer 114.114.114.119, got %+v", fbRec)
	}
	if backupDirect.QueryCount("cn-fallback.hsprx-unit.net") == 0 {
		t.Fatalf("expected backup direct DNS to receive fallback query")
	}

	// 2b. Unmatched domain goes DIRECT — physically sever AnyTLS gate so proxy traversal is impossible!
	gate.SetUp(false)
	boundURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", boundPort))
	boundClient := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(boundURL)},
		Timeout:   5 * time.Second,
	}
	respDirect, err := boundClient.Get(fmt.Sprintf("http://direct-default.hsprx-unit.net:%s/", echoPort))
	if err != nil {
		t.Fatalf("unmatched direct-fallback HTTP request failed with AnyTLS severed: %v", err)
	}
	bodyDirect, _ := io.ReadAll(respDirect.Body)
	_ = respDirect.Body.Close()
	if respDirect.StatusCode != 200 || !strings.Contains(string(bodyDirect), "direct-default.hsprx-unit.net") {
		t.Fatalf("direct-fallback mismatch: status=%d body=%q", respDirect.StatusCode, string(bodyDirect))
	}

	// 2b-bis (M3 real e2e): Ordinary unmatched HTTP domain WITHOUT static Hosts must ALSO succeed
	// directly while AnyTLS gate is severed AND primary direct DNS is dead, via action=resolve -> dns.rules -> dns-direct-backup!
	respBackupDial, err := boundClient.Get(fmt.Sprintf("http://direct-via-backup.hsprx-unit.net:%s/", echoPort))
	if err != nil {
		t.Fatalf("M3: ordinary direct HTTP request with dead primary direct DNS failed: %v", err)
	}
	bodyBackupDial, _ := io.ReadAll(respBackupDial.Body)
	_ = respBackupDial.Body.Close()
	if respBackupDial.StatusCode != 200 || !strings.Contains(string(bodyBackupDial), "direct-via-backup.hsprx-unit.net") {
		t.Fatalf("M3: backup-resolved direct HTTP mismatch: status=%d body=%q", respBackupDial.StatusCode, string(bodyBackupDial))
	}
	if backupDirect.QueryCount("direct-via-backup.hsprx-unit.net") == 0 {
		t.Fatalf("M3: expected backup direct DNS to resolve direct-via-backup.hsprx-unit.net during ordinary HTTP dial")
	}
	if remoteDNS.QueryCount("direct-via-backup.hsprx-unit.net") != 0 {
		t.Fatalf("M3: direct fallback domain must not leak to remote DNS")
	}

	// 2c. Re-enable AnyTLS gate: blacklisted domain traverses real AnyTLS proxy (tcpGate bytes increase).
	gate.SetUp(true)
	bytesBeforeProxy := gate.Bytes()
	respProxy, err := boundClient.Get(fmt.Sprintf("http://proxy-only.hsprx-unit.net:%s/", echoPort))
	if err != nil {
		t.Fatalf("blacklisted proxy HTTP request failed: %v", err)
	}
	bodyProxy, _ := io.ReadAll(respProxy.Body)
	_ = respProxy.Body.Close()
	if respProxy.StatusCode != 200 || !strings.Contains(string(bodyProxy), "proxy-only.hsprx-unit.net") {
		t.Fatalf("blacklisted proxy mismatch: status=%d body=%q", respProxy.StatusCode, string(bodyProxy))
	}
	if gate.Bytes() <= bytesBeforeProxy {
		t.Fatalf("blacklisted traffic under final_action=direct must traverse AnyTLS proxy (gate bytes %d -> %d)", bytesBeforeProxy, gate.Bytes())
	}

	// 2d. Fail-closed check: enabled unbound endpoint MUST reject requests even when final_action=direct!
	unboundURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", unboundPort))
	unboundClient := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(unboundURL)},
		Timeout:   3 * time.Second,
	}
	respUnbound, err := unboundClient.Get(fmt.Sprintf("http://direct-default.hsprx-unit.net:%s/", echoPort))
	if err == nil {
		_ = respUnbound.Body.Close()
		if respUnbound.StatusCode == 200 {
			t.Fatalf("security failure: unbound endpoint allowed traffic through under final_action=direct (status 200)")
		}
	}
}
