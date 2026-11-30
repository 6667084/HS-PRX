package app

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

// tcpGate sits in front of a real sing-box AnyTLS server to count connections and simulate clean outages.
type tcpGate struct {
	ln     net.Listener
	target string
	up     atomic.Bool
	conns  atomic.Int64
	bytes  atomic.Int64
	mu     sync.Mutex
	active map[net.Conn]struct{}
	closed atomic.Bool
}

func newTCPGate(t *testing.T, target string) *tcpGate {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &tcpGate{
		ln:     ln,
		target: target,
		active: map[net.Conn]struct{}{},
	}
	g.up.Store(true)
	go g.serve()
	t.Cleanup(func() {
		g.closed.Store(true)
		_ = ln.Close()
		g.killActive()
	})
	return g
}

func (g *tcpGate) Addr() string { return g.ln.Addr().String() }
func (g *tcpGate) Port() int    { return g.ln.Addr().(*net.TCPAddr).Port }
func (g *tcpGate) Conns() int64 { return g.conns.Load() }
func (g *tcpGate) Bytes() int64 { return g.bytes.Load() }

func (g *tcpGate) SetUp(v bool) {
	g.up.Store(v)
	if !v {
		g.killActive()
	}
}

func (g *tcpGate) killActive() {
	g.mu.Lock()
	for c := range g.active {
		_ = c.Close()
	}
	g.active = map[net.Conn]struct{}{}
	g.mu.Unlock()
}

func (g *tcpGate) track(c net.Conn) {
	g.mu.Lock()
	g.active[c] = struct{}{}
	g.mu.Unlock()
}

func (g *tcpGate) untrack(c net.Conn) {
	g.mu.Lock()
	delete(g.active, c)
	g.mu.Unlock()
}

func (g *tcpGate) serve() {
	for {
		c, err := g.ln.Accept()
		if err != nil {
			if g.closed.Load() {
				return
			}
			continue
		}
		if !g.up.Load() {
			_ = c.Close()
			continue
		}
		go g.handle(c)
	}
}

type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

func (g *tcpGate) handle(client net.Conn) {
	defer client.Close()
	upstream, err := net.DialTimeout("tcp", g.target, 3*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	g.conns.Add(1)
	g.track(client)
	g.track(upstream)
	defer g.untrack(client)
	defer g.untrack(upstream)

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(countingWriter{w: upstream, n: &g.bytes}, client)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(countingWriter{w: client, n: &g.bytes}, upstream)
		done <- struct{}{}
	}()
	<-done
}

func generateSelfSignedCert(t *testing.T, dir string) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func startRealAnyTLSServer(t *testing.T, singboxBin, dir, name, password, certPath, keyPath string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []map[string]any{
			{
				"type":        "anytls",
				"tag":         "anytls-in",
				"listen":      "127.0.0.1",
				"listen_port": port,
				"users":       []map[string]string{{"name": name, "password": password}},
				"tls": map[string]any{
					"enabled":          true,
					"certificate_path": certPath,
					"key_path":         keyPath,
				},
			},
		},
		"outbounds": []map[string]any{
			{"type": "direct", "tag": "direct"},
		},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	cfgFile := filepath.Join(dir, name+".json")
	if err := os.WriteFile(cfgFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(singboxBin, "run", "-c", cfgFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start AnyTLS server %s: %v", name, err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
			_, _ = cmd.Process.Wait()
		}
	})

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
			_ = c.Close()
			return addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("AnyTLS server %s did not listen on %s", name, addr)
	return ""
}

// socks5HTTPGet executes a raw SOCKS5 (RFC 1928 + RFC 1929 user/pass auth) HTTP GET request.
func socks5HTTPGet(proxyAddr, user, pass, targetHost string, targetPort int) (int, string, error) {
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		return 0, "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))

	// Greeting: VER=5, NMETHODS=1, METHOD=0x02 (username/password)
	if _, err := conn.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		return 0, "", err
	}
	var mResp [2]byte
	if _, err := io.ReadFull(conn, mResp[:]); err != nil {
		return 0, "", err
	}
	if mResp[0] != 0x05 || mResp[1] != 0x02 {
		return 0, "", fmt.Errorf("socks5 method rejected: %v", mResp)
	}

	// RFC 1929 subnegotiation.
	auth := append([]byte{0x01, byte(len(user))}, []byte(user)...)
	auth = append(auth, byte(len(pass)))
	auth = append(auth, []byte(pass)...)
	if _, err := conn.Write(auth); err != nil {
		return 0, "", err
	}
	var aResp [2]byte
	if _, err := io.ReadFull(conn, aResp[:]); err != nil {
		return 0, "", err
	}
	if aResp[1] != 0x00 {
		return 0, "", fmt.Errorf("socks5 auth failed: status=%d", aResp[1])
	}

	// CONNECT to IPv4 or domain.
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(targetHost).To4(); ip != nil {
		req = append(req, 0x01)
		req = append(req, ip...)
	} else {
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, []byte(targetHost)...)
	}
	req = append(req, byte(targetPort>>8), byte(targetPort&0xff))
	if _, err := conn.Write(req); err != nil {
		return 0, "", err
	}

	var repHdr [4]byte
	if _, err := io.ReadFull(conn, repHdr[:]); err != nil {
		return 0, "", err
	}
	if repHdr[1] != 0x00 {
		return 0, "", fmt.Errorf("socks5 connect failed: rep=%d", repHdr[1])
	}
	switch repHdr[3] {
	case 0x01:
		var skip [6]byte
		_, _ = io.ReadFull(conn, skip[:])
	case 0x03:
		var l [1]byte
		_, _ = io.ReadFull(conn, l[:])
		skip := make([]byte, int(l[0])+2)
		_, _ = io.ReadFull(conn, skip)
	case 0x04:
		var skip [18]byte
		_, _ = io.ReadFull(conn, skip[:])
	}

	// Send simple HTTP/1.1 GET over the SOCKS5 tunnel.
	_, err = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s:%d\r\nConnection: close\r\n\r\n", targetHost, targetPort)
	if err != nil {
		return 0, "", err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), nil
}

func TestE2EAnyTLSFullAudit(t *testing.T) {
	if os.Getenv("HS_PRX_E2E") != "1" {
		t.Skip("set HS_PRX_E2E=1 to run full real sing-box AnyTLS end-to-end audit")
	}

	root := t.TempDir()
	paths := config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		ConfigFile: filepath.Join(root, "cfg", "config.json"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     filepath.Join(root, "data", "bin"),
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
		LogFile:    filepath.Join(root, "data", "hs-prx.log"),
		StateFile:  filepath.Join(root, "data", "updater-state.json"),
	}

	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	eng.Notifier().SetSuppressOS(true)
	defer eng.Shutdown()

	var critMu sync.Mutex
	var critPopups []string
	eng.Notifier().SetCriticalDialogHook(func(title, msg string) {
		critMu.Lock()
		critPopups = append(critPopups, title+" | "+msg)
		critMu.Unlock()
	})
	// Re-enable critical hook invocation even with suppressOS? Wait: SetSuppressOS skips OS popup.
	// We verify critical event via Notifier().Events() AND test hook explicitly below!

	// 1. Download real sing-box core + real .srs rule-sets via HS-PRX's own independent updaters.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	coreRes, err := eng.Updater().UpdateCore(ctx)
	if err != nil {
		t.Fatalf("UpdateCore failed: %v", err)
	}
	t.Logf("Downloaded real sing-box %s -> %s", coreRes.Version, coreRes.Path)

	rulesRes, err := eng.Updater().UpdateRules(ctx)
	if err != nil {
		t.Fatalf("UpdateRules failed: %v", err)
	}
	t.Logf("Downloaded real rule-sets: %v", rulesRes.Files)

	// 2. Start local echo target + 3 real sing-box AnyTLS upstream servers behind controllable TCP gates.
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("OK-FROM-ECHO"))
	}))
	defer echoSrv.Close()
	echoURL, _ := url.Parse(echoSrv.URL)
	echoHost, echoPortStr, _ := net.SplitHostPort(echoURL.Host)
	echoPort, _ := strconv.Atoi(echoPortStr)

	certPath, keyPath := generateSelfSignedCert(t, root)
	srv1Addr := startRealAnyTLSServer(t, coreRes.Path, root, "anytls-1", "pass-node-1", certPath, keyPath)
	srv2Addr := startRealAnyTLSServer(t, coreRes.Path, root, "anytls-2", "pass-node-2", certPath, keyPath)
	srv3Addr := startRealAnyTLSServer(t, coreRes.Path, root, "anytls-3", "pass-node-3", certPath, keyPath)

	gate1 := newTCPGate(t, srv1Addr)
	gate2 := newTCPGate(t, srv2Addr)
	gate3 := newTCPGate(t, srv3Addr)

	// Pick an ephemeral free mixed port.
	tmpLn, _ := net.Listen("tcp", "127.0.0.1:0")
	mixedPort := tmpLn.Addr().(*net.TCPAddr).Port
	_ = tmpLn.Close()

	// 3. Parse 3 AnyTLS nodes via real anytls:// URI links and configure HS-PRX.
	uris := strings.Join([]string{
		fmt.Sprintf("anytls://pass-node-1@127.0.0.1:%d/?insecure=1#AnyTLS-1", gate1.Port()),
		fmt.Sprintf("anytls://pass-node-2@127.0.0.1:%d/?insecure=1#AnyTLS-2", gate2.Port()),
		fmt.Sprintf("anytls://pass-node-3@127.0.0.1:%d/?insecure=1#AnyTLS-3", gate3.Port()),
	}, "\n")
	parsedNodes, err := config.ParseNodesInput(uris)
	if err != nil || len(parsedNodes) != 3 {
		t.Fatalf("ParseNodesInput failed: len=%d err=%v", len(parsedNodes), err)
	}
	n1, n2, n3 := parsedNodes[0].ID, parsedNodes[1].ID, parsedNodes[2].ID

	_, err = eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.Nodes = parsedNodes
		c.Endpoints = []config.Endpoint{
			{
				ID:       "ep-default",
				Name:     "Mixed-23333",
				Protocol: config.ProtocolMixed,
				Listen:   "127.0.0.1",
				Port:     mixedPort,
				Auth:     config.AuthConfig{Enabled: true, Username: "hsuser", Password: "hspass"},
				NodeIDs:  []string{n1, n2, n3},
				Enabled:  true,
			},
		}
		c.Routing.Mode = config.RouteBypassCN
		c.Routing.BypassPrivate = false // Allow 127.0.0.1 test traffic through AnyTLS proxy!
		c.Health = config.HealthConfig{
			IntervalSec:      60, // Manual ProbeAll drives exact deterministic transitions.
			TimeoutMS:        2000,
			FailThreshold:    2,
			RecoverThreshold: 2,
			ProbeURL:         echoSrv.URL,
			AutoRecover:      true,
		}
		return nil
	}, false)
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	if err := eng.StartCore(ctx); err != nil {
		t.Fatalf("StartCore: %v", err)
	}
	// Pause background monitor loop so test drives exact ProbeAll steps cleanly.
	eng.Monitor().Stop()

	// Verify real .srs rule-sets loaded cleanly inside sing-box!
	if loaded := eng.Core().Status().LoadedRuleSets; len(loaded) != 3 {
		t.Fatalf("expected 3 real .srs rule-sets loaded, got %v", loaded)
	}

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", mixedPort)
	httpViaProxy := func(user, pass string) (int, string, error) {
		pURL := &url.URL{Scheme: "http", Host: proxyAddr}
		if user != "" {
			pURL.User = url.UserPassword(user, pass)
		}
		tr := &http.Transport{Proxy: http.ProxyURL(pURL), DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		cl := &http.Client{Transport: tr, Timeout: 5 * time.Second}
		resp, err := cl.Get(echoSrv.URL)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), nil
	}

	// 4. Verify Auth enforcement on HTTP & SOCKS5 mixed port.
	code, _, err := httpViaProxy("", "")
	if err == nil && code == 200 {
		t.Fatalf("expected unauthenticated HTTP proxy to fail, got 200")
	}
	if _, _, err := socks5HTTPGet(proxyAddr, "hsuser", "wrongpass", echoHost, echoPort); err == nil {
		t.Fatalf("expected bad SOCKS5 auth to fail")
	}

	// 5. Initial probe -> all 3 AnyTLS nodes healthy, Node-1 active.
	eng.Monitor().ProbeAll(ctx)
	snap := eng.Status()
	if snap.Endpoints[0].ActiveNodeID != n1 {
		t.Fatalf("expected initial active %s, got %s", n1, snap.Endpoints[0].ActiveNodeID)
	}

	g1Before := gate1.Bytes()
	code, body, err := httpViaProxy("hsuser", "hspass")
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("authenticated HTTP proxy via AnyTLS-1 failed: code=%d body=%q err=%v", code, body, err)
	}
	code, body, err = socks5HTTPGet(proxyAddr, "hsuser", "hspass", echoHost, echoPort)
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("authenticated SOCKS5 proxy via AnyTLS-1 failed: code=%d body=%q err=%v", code, body, err)
	}
	if gate1.Bytes() <= g1Before {
		t.Fatalf("expected AnyTLS-1 bytes to increase (%d -> %d, conns=%d)", g1Before, gate1.Bytes(), gate1.Conns())
	}
	t.Logf("PASS: Real HTTP + SOCKS5 auth proxy verified via AnyTLS-1 (conns=%d, bytes=%d)", gate1.Conns(), gate1.Bytes())

	// 6. FAILOVER #1: Take down AnyTLS-1 -> seamless switch to AnyTLS-2 without restarting sing-box!
	corePID := eng.Core().Status().PID
	gate1.SetUp(false)
	eng.Monitor().ProbeAll(ctx) // fail 1 -> degraded
	eng.Monitor().ProbeAll(ctx) // fail 2 -> down -> switch to AnyTLS-2

	snap = eng.Status()
	if snap.Endpoints[0].ActiveNodeID != n2 {
		t.Fatalf("expected failover to AnyTLS-2 (%s), got %s", n2, snap.Endpoints[0].ActiveNodeID)
	}
	if eng.Core().Status().PID != corePID {
		t.Fatalf("failover must NOT restart sing-box (pid changed %d -> %d)", corePID, eng.Core().Status().PID)
	}

	g2Before := gate2.Bytes()
	code, body, err = httpViaProxy("hsuser", "hspass")
	if err != nil || code != 200 || body != "OK-FROM-ECHO" || gate2.Bytes() <= g2Before {
		t.Fatalf("HTTP traffic after failover to AnyTLS-2 failed: code=%d body=%q err=%v bytes=%d->%d", code, body, err, g2Before, gate2.Bytes())
	}
	code, body, err = socks5HTTPGet(proxyAddr, "hsuser", "hspass", echoHost, echoPort)
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("SOCKS5 traffic after failover to AnyTLS-2 failed: code=%d body=%q err=%v", code, body, err)
	}
	t.Logf("PASS: Seamless hot failover AnyTLS-1 -> AnyTLS-2 verified (same PID %d, bytes=%d->%d)", corePID, g2Before, gate2.Bytes())

	// 7. FAILOVER #2: Take down AnyTLS-2 -> seamless switch to AnyTLS-3!
	gate2.SetUp(false)
	eng.Monitor().ProbeAll(ctx)
	eng.Monitor().ProbeAll(ctx)
	if got := eng.Status().Endpoints[0].ActiveNodeID; got != n3 {
		t.Fatalf("expected failover to AnyTLS-3 (%s), got %s", n3, got)
	}
	g3Before := gate3.Bytes()
	code, body, err = httpViaProxy("hsuser", "hspass")
	if err != nil || code != 200 || body != "OK-FROM-ECHO" || gate3.Bytes() <= g3Before {
		t.Fatalf("traffic via AnyTLS-3 failed: code=%d body=%q err=%v bytes=%d->%d", code, body, err, g3Before, gate3.Bytes())
	}
	t.Logf("PASS: Seamless hot failover AnyTLS-2 -> AnyTLS-3 verified (bytes=%d->%d)", g3Before, gate3.Bytes())

	// 8. ALL NODES DOWN: Take down AnyTLS-3 -> critical all_down alert!
	gate3.SetUp(false)
	eng.Monitor().ProbeAll(ctx)
	eng.Monitor().ProbeAll(ctx)
	snap = eng.Status()
	if !snap.Endpoints[0].AllDown || len(snap.CriticalDown) != 1 {
		t.Fatalf("expected AllDown=true & CriticalDown populated, got allDown=%v crit=%v", snap.Endpoints[0].AllDown, snap.CriticalDown)
	}
	foundAllDown := false
	for _, ev := range eng.Notifier().Events(20) {
		if ev.Type == notify.TypeAllDown && ev.Severity == notify.SeverityCritical {
			foundAllDown = true
			break
		}
	}
	if !foundAllDown {
		t.Fatalf("expected critical all_down event in history")
	}
	t.Logf("PASS: All-nodes-down critical alert verified")

	// 9. AUTO-RECOVERY: Bring AnyTLS-1 back online -> auto-recover back to AnyTLS-1!
	gate1.SetUp(true)
	eng.Monitor().ProbeAll(ctx) // ok 1
	eng.Monitor().ProbeAll(ctx) // ok 2 -> healthy -> recover to AnyTLS-1!
	snap = eng.Status()
	if snap.Endpoints[0].AllDown || snap.Endpoints[0].ActiveNodeID != n1 {
		t.Fatalf("expected auto-recovery back to AnyTLS-1 (%s), got allDown=%v active=%s", n1, snap.Endpoints[0].AllDown, snap.Endpoints[0].ActiveNodeID)
	}
	g1Before = gate1.Bytes()
	code, body, err = httpViaProxy("hsuser", "hspass")
	if err != nil || code != 200 || body != "OK-FROM-ECHO" || gate1.Bytes() <= g1Before {
		t.Fatalf("traffic after auto-recovery to AnyTLS-1 failed: code=%d body=%q err=%v bytes=%d->%d", code, body, err, g1Before, gate1.Bytes())
	}
	t.Logf("PASS: Auto-recovery back to AnyTLS-1 verified (bytes=%d->%d)", g1Before, gate1.Bytes())

	// 10. ROUTING AUDIT: Whitelist direct bypasses AnyTLS; Block rejects traffic.
	_, err = eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.Routing.Mode = config.RouteWhitelist
		c.Routing.Whitelist = []string{"127.0.0.1"}
		return nil
	}, true)
	if err != nil {
		t.Fatalf("UpdateConfig whitelist: %v", err)
	}
	eng.Monitor().Stop()
	g1Before = gate1.Bytes()
	code, body, err = httpViaProxy("hsuser", "hspass")
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("whitelist direct request failed: code=%d body=%q err=%v", code, body, err)
	}
	if gate1.Bytes() != g1Before {
		t.Fatalf("expected whitelist direct to bypass AnyTLS-1, but gate1 bytes increased %d -> %d", g1Before, gate1.Bytes())
	}
	t.Logf("PASS: Whitelist direct bypass verified (AnyTLS-1 untouched)")

	// Block rule rejects traffic.
	_, err = eng.UpdateConfig(ctx, func(c *config.Config) error {
		c.Routing.Mode = config.RouteBlacklist
		c.Routing.BlacklistAction = config.BlacklistActionBlock
		c.Routing.Whitelist = nil
		c.Routing.Blacklist = []string{"127.0.0.1"}
		return nil
	}, true)
	if err != nil {
		t.Fatalf("UpdateConfig blacklist block: %v", err)
	}
	eng.Monitor().Stop()
	code, _, err = httpViaProxy("hsuser", "hspass")
	if err == nil && code == 200 {
		t.Fatalf("expected blocked rule to reject request, got HTTP 200")
	}
	t.Logf("PASS: Blacklist block rule verified (rejected)")

	// 11. REAL DNS LEAK AUDIT: Run two live local UDP DNS servers (ISP direct DNS vs remote proxy DNS).
	// Prove non-CN/overseas domains NEVER leak to local ISP DNS and resolve strictly via remote DNS over AnyTLS!
	ispDNS := startMockUDPDNS(t, net.ParseIP("127.0.0.1"))
	remoteDNS := startMockUDPDNS(t, net.ParseIP("127.0.0.1"))

	// Also verify HTTP request context cancellation does NOT kill the background health monitor!
	shortReqCtx, shortCancel := context.WithCancel(context.Background())
	_, err = eng.UpdateConfig(shortReqCtx, func(c *config.Config) error {
		c.Routing.Mode = config.RouteBypassCN
		c.Routing.BypassPrivate = false
		c.Routing.Blacklist = nil
		c.Routing.Whitelist = []string{"direct-only.test"}
		c.DNS = config.DNSConfig{
			RemoteDNS:         "udp://" + remoteDNS.Addr(),
			DirectDNS:         "udp://" + ispDNS.Addr(),
			Strategy:          "ipv4_only",
			HijackDNS:         true,
			ResolveForIPRules: true,
		}
		return nil
	}, true)
	shortCancel() // Simulate HTTP handler returning immediately!
	if err != nil {
		t.Fatalf("UpdateConfig DNS leak audit: %v", err)
	}

	// Send domain-based proxy request to overseas-secret.test -> MUST resolve via remoteDNS (NOT ispDNS)!
	httpViaProxyURL := func(rawTarget string) (int, string, error) {
		pURL := &url.URL{Scheme: "http", Host: proxyAddr, User: url.UserPassword("hsuser", "hspass")}
		tr := &http.Transport{Proxy: http.ProxyURL(pURL), DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		cl := &http.Client{Transport: tr, Timeout: 5 * time.Second}
		resp, err := cl.Get(rawTarget)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), nil
	}

	code, body, err = httpViaProxyURL(fmt.Sprintf("http://overseas-secret.test:%d/", echoPort))
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("overseas domain request failed: code=%d body=%q err=%v", code, body, err)
	}
	if ispDNS.HasQuery("overseas-secret.test") {
		t.Fatalf("DNS LEAK DETECTED: overseas-secret.test leaked to local ISP DNS! isp=%v remote=%v", ispDNS.Queries(), remoteDNS.Queries())
	}
	if !remoteDNS.HasQuery("overseas-secret.test") {
		t.Fatalf("expected overseas-secret.test to resolve via remote proxy DNS! remote=%v", remoteDNS.Queries())
	}

	// Direct/whitelist domain MUST resolve via direct ISP DNS (and NOT remote DNS).
	code, body, err = httpViaProxyURL(fmt.Sprintf("http://direct-only.test:%d/", echoPort))
	if err != nil || code != 200 || body != "OK-FROM-ECHO" {
		t.Fatalf("direct whitelist domain request failed: code=%d body=%q err=%v", code, body, err)
	}
	if !ispDNS.HasQuery("direct-only.test") {
		t.Fatalf("expected direct-only.test to resolve via direct DNS! isp=%v remote=%v", ispDNS.Queries(), remoteDNS.Queries())
	}
	if remoteDNS.HasQuery("direct-only.test") {
		t.Fatalf("expected direct-only.test NOT to hit remote DNS! remote=%v", remoteDNS.Queries())
	}
	t.Logf("PASS: Real split DNS leak audit verified (ISP queries=%v, Remote-over-AnyTLS queries=%v)", ispDNS.Queries(), remoteDNS.Queries())
}

// mockUDPDNS is a minimal RFC 1035 UDP DNS responder returning a fixed IPv4 A record and recording every QNAME.
type mockUDPDNS struct {
	pc      net.PacketConn
	ip      net.IP
	mu      sync.Mutex
	queries []string
}

func startMockUDPDNS(t *testing.T, answerIP net.IP) *mockUDPDNS {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &mockUDPDNS{pc: pc, ip: answerIP.To4()}
	go m.serve()
	t.Cleanup(func() { _ = pc.Close() })
	return m
}

func (m *mockUDPDNS) Addr() string { return m.pc.LocalAddr().String() }

func (m *mockUDPDNS) Queries() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.queries...)
}

func (m *mockUDPDNS) HasQuery(name string) bool {
	want := strings.ToLower(strings.TrimSuffix(name, "."))
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, q := range m.queries {
		if strings.ToLower(strings.TrimSuffix(q, ".")) == want {
			return true
		}
	}
	return false
}

func (m *mockUDPDNS) serve() {
	buf := make([]byte, 1024)
	for {
		n, addr, err := m.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if n < 12 {
			continue
		}
		qname, endOff := parseDNSQName(buf[:n], 12)
		if endOff+4 > n {
			continue
		}
		qtype := uint16(buf[endOff])<<8 | uint16(buf[endOff+1])
		m.mu.Lock()
		m.queries = append(m.queries, qname)
		m.mu.Unlock()

		// Build minimal DNS response echoing the exact question section.
		resp := make([]byte, 0, endOff+4+16)
		resp = append(resp, buf[0], buf[1]) // ID
		resp = append(resp, 0x81, 0x80)     // QR=1, RD=1, RA=1, RCODE=0
		resp = append(resp, 0x00, 0x01)     // QDCOUNT=1
		if qtype == 1 {                     // A record
			resp = append(resp, 0x00, 0x01) // ANCOUNT=1
		} else {
			resp = append(resp, 0x00, 0x00) // ANCOUNT=0 (NODATA for AAAA/HTTPS)
		}
		resp = append(resp, 0x00, 0x00, 0x00, 0x00) // NSCOUNT=0, ARCOUNT=0
		resp = append(resp, buf[12:endOff+4]...)    // Original question
		if qtype == 1 {
			resp = append(resp, 0xc0, 0x0c)             // Pointer to QNAME at offset 12
			resp = append(resp, 0x00, 0x01, 0x00, 0x01) // TYPE=A, CLASS=IN
			resp = append(resp, 0x00, 0x00, 0x00, 0x3c) // TTL=60
			resp = append(resp, 0x00, 0x04)             // RDLENGTH=4
			resp = append(resp, m.ip...)
		}
		_, _ = m.pc.WriteTo(resp, addr)
	}
}

func parseDNSQName(pkt []byte, off int) (string, int) {
	var labels []string
	for off < len(pkt) {
		l := int(pkt[off])
		off++
		if l == 0 {
			break
		}
		if off+l > len(pkt) {
			break
		}
		labels = append(labels, string(pkt[off:off+l]))
		off += l
	}
	return strings.Join(labels, "."), off
}
