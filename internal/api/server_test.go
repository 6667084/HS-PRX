package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

func TestAPIAuthCRUDAndSSE(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
		LogFile:    filepath.Join(dir, "hs-prx.log"),
		StateFile:  filepath.Join(dir, "updater-state.json"),
	}

	// Pre-seed token-protected config.
	cfg := config.DefaultConfig()
	cfg.API.Token = "test-secret-token"
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}

	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	defer eng.Shutdown()

	srv := NewServer(eng, ui.FS())
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())
	base := "http://" + addr

	client := &http.Client{Timeout: 5 * time.Second}

	drainClose := func(r *http.Response) {
		if r != nil && r.Body != nil {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}
	}

	// Unauthorized request must fail with 401.
	resp, err := client.Get(base + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	drainClose(resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Embedded Web UI index serves 200.
	uiResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	uiBody, _ := io.ReadAll(uiResp.Body)
	uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusOK || !strings.Contains(string(uiBody), "HS-PRX") {
		t.Fatalf("unexpected UI response: %d", uiResp.StatusCode)
	}

	authReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, r)
		req.Header.Set("Authorization", "Bearer test-secret-token")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Import 2 nodes and bind to ep-default.
	impResp := authReq(http.MethodPost, "/api/nodes/import", map[string]string{
		"input":            "anytls://supersecret@hk.example.com:443/?sni=hk.example.com#HK-01\nanytls://pass2@jp.example.com:443/#JP-02",
		"bind_endpoint_id": "ep-default",
	})
	if impResp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(impResp.Body)
		impResp.Body.Close()
		t.Fatalf("import failed: %d %s", impResp.StatusCode, string(b))
	}
	drainClose(impResp)

	// Verify /api/status redacts passwords.
	stResp := authReq(http.MethodGet, "/api/status", nil)
	var snap app.StatusSnapshot
	_ = json.NewDecoder(stResp.Body).Decode(&snap)
	stResp.Body.Close()
	if len(snap.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(snap.Nodes))
	}
	if snap.Nodes[0].Node.Password != "" {
		t.Fatalf("expected redacted password in /api/status, got %q", snap.Nodes[0].Node.Password)
	}

	// Verify /api/config redacts secrets and blocks DNS rebinding & cross-origin CSRF.
	cfgResp := authReq(http.MethodGet, "/api/config", nil)
	var gotCfg config.Config
	_ = json.NewDecoder(cfgResp.Body).Decode(&gotCfg)
	cfgResp.Body.Close()
	if gotCfg.API.Token != "" || gotCfg.Nodes[0].Password != "" {
		t.Fatalf("expected /api/config to redact token and node password")
	}

	// DNS rebinding check: evil Host header must get 403.
	rebindReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	rebindReq.Host = "evil.example.com"
	rebindReq.Header.Set("Authorization", "Bearer test-secret-token")
	rebindResp, err := client.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	drainClose(rebindResp)
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for forbidden Host header, got %d", rebindResp.StatusCode)
	}

	// Cross-origin CSRF check: foreign Origin header must get 403.
	csrfReq, _ := http.NewRequest(http.MethodPost, base+"/api/core/stop", nil)
	csrfReq.Header.Set("Origin", "https://attacker.example")
	csrfReq.Header.Set("Authorization", "Bearer test-secret-token")
	csrfResp, err := client.Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	drainClose(csrfResp)
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin request, got %d", csrfResp.StatusCode)
	}

	// Simple-request text/plain CSRF check: must get 415.
	plainReq, _ := http.NewRequest(http.MethodPut, base+"/api/dns", strings.NewReader(`{"remote_dns":"https://8.8.8.8/dns-query"}`))
	plainReq.Header.Set("Content-Type", "text/plain")
	plainReq.Header.Set("Authorization", "Bearer test-secret-token")
	plainResp, err := client.Do(plainReq)
	if err != nil {
		t.Fatal(err)
	}
	drainClose(plainResp)
	if plainResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain body, got %d", plainResp.StatusCode)
	}

	// Verify /api/dns PUT + GET works cleanly.
	dnsResp := authReq(http.MethodPut, "/api/dns", config.DNSConfig{
		RemoteDNS:         "https://8.8.8.8/dns-query",
		DirectDNS:         "local",
		Strategy:          "ipv4_only",
		HijackDNS:         true,
		ResolveForIPRules: true,
	})
	drainClose(dnsResp)
	if dnsResp.StatusCode != http.StatusOK || eng.Config().DNS.RemoteDNS != "https://8.8.8.8/dns-query" {
		t.Fatalf("PUT /api/dns failed: %d", dnsResp.StatusCode)
	}

	// Verify /api/desktop GET/PUT and safety invariant (HideMenuBarIcon forces HideDockIcon=false & PopoverMode=false).
	deskResp := authReq(http.MethodPut, "/api/desktop", config.DesktopConfig{
		PopoverMode:     true,
		HideDockIcon:    true,
		HideMenuBarIcon: true,
		HideStatusBar:   true,
	})
	var gotDesk config.DesktopConfig
	_ = json.NewDecoder(deskResp.Body).Decode(&gotDesk)
	deskResp.Body.Close()
	if deskResp.StatusCode != http.StatusOK || !gotDesk.HideMenuBarIcon || gotDesk.HideDockIcon || gotDesk.PopoverMode || !gotDesk.HideStatusBar {
		t.Fatalf("unexpected desktop safety invariant result: status=%d desk=%+v", deskResp.StatusCode, gotDesk)
	}

	// Verify CoreBinaryPath cannot be overwritten over HTTP API.
	updResp := authReq(http.MethodPut, "/api/updates", config.UpdateConfig{
		CoreAutoUpdate:     true,
		CoreIntervalHours:  12,
		RulesAutoUpdate:    false,
		RulesIntervalHours: 48,
		CoreBinaryPath:     "/bin/sh",
	})
	drainClose(updResp)
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/updates failed: %d", updResp.StatusCode)
	}
	if !eng.Config().Updates.CoreAutoUpdate || eng.Config().Updates.RulesAutoUpdate || eng.Config().Updates.CoreBinaryPath != "" {
		t.Fatalf("unexpected update config (CoreBinaryPath must be immutable over API): %+v", eng.Config().Updates)
	}

	// Verify /api/stats and /api/stats/reset return valid heatmap report.
	statsResp := authReq(http.MethodGet, "/api/stats", nil)
	var statsBody struct {
		Heatmap []any `json:"heatmap"`
		Hourly  []any `json:"hourly"`
	}
	_ = json.NewDecoder(statsResp.Body).Decode(&statsBody)
	statsResp.Body.Close()
	if statsResp.StatusCode != http.StatusOK || len(statsBody.Heatmap) < 25*7 || len(statsBody.Hourly) != 24 {
		t.Fatalf("unexpected /api/stats response: status=%d heatmap=%d hourly=%d", statsResp.StatusCode, len(statsBody.Heatmap), len(statsBody.Hourly))
	}
	resetResp := authReq(http.MethodPost, "/api/stats/reset", map[string]any{})
	drainClose(resetResp)
	if resetResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/stats/reset failed: %d", resetResp.StatusCode)
	}

	// Verify /api/nodes/probe rejects invalid mode and /api/nodes/probe/cancel succeeds.
	badProbe := authReq(http.MethodPost, "/api/nodes/probe", map[string]string{"mode": "invalid"})
	drainClose(badProbe)
	if badProbe.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid probe mode, got %d", badProbe.StatusCode)
	}
	cancelProbe := authReq(http.MethodPost, "/api/nodes/probe/cancel", map[string]any{})
	drainClose(cancelProbe)
	if cancelProbe.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for probe cancel, got %d", cancelProbe.StatusCode)
	}

	// Verify SSE streams initial status event AND closes immediately on Server.Shutdown.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, base+"/api/events?stream=1&token=test-secret-token", nil)
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	buf := make([]byte, 512)
	n, _ := sseResp.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "event: status") {
		t.Fatalf("expected SSE status event, got %q", string(buf[:n]))
	}
	client.CloseIdleConnections()
	shutStart := time.Now()
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if elapsed := time.Since(shutStart); elapsed > time.Second {
		t.Fatalf("expected instant SSE shutdown (<1s), took %s", elapsed)
	}
}

func TestEndpointReorderAndHeadlessRemoteWebAccess(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
		LogFile:    filepath.Join(dir, "hs-prx.log"),
		StateFile:  filepath.Join(dir, "updater-state.json"),
	}

	cfg := config.DefaultConfig()
	cfg.API.Listen = "0.0.0.0:0"
	cfg.API.Token = "headless-token-xyz"
	cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{
		ID:       "ep-lan",
		Name:     "局域网端口",
		Protocol: config.ProtocolMixed,
		Listen:   "127.0.0.1",
		Port:     23334,
		Enabled:  true,
	})
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}

	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	defer eng.Shutdown()

	srv := NewServer(eng, ui.FS())
	addr, err := srv.Start("0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" || port == "0" {
		t.Fatalf("expected random non-zero bound port, got %q", addr)
	}

	// Verify runtime api-listen.json was written.
	listenFile := filepath.Join(paths.RuntimeDir, "api-listen.json")
	if _, err := os.Stat(listenFile); err != nil {
		t.Fatalf("expected api-listen.json to exist while running: %v", err)
	}

	base := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Remote LAN Host + matching same-origin + valid Bearer token must succeed.
	remoteHost := "192.168.10.50:" + port
	req, _ := http.NewRequest(http.MethodPost, base+"/api/endpoints/reorder", strings.NewReader(`{"endpoint_ids":["ep-lan","ep-default"]}`))
	req.Host = remoteHost
	req.Header.Set("Origin", "http://"+remoteHost)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer headless-token-xyz")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for remote same-origin reorder, got %d: %s", resp.StatusCode, string(bodyBytes))
	}
	gotEps := eng.Config().Endpoints
	if len(gotEps) != 2 || gotEps[0].ID != "ep-lan" || gotEps[1].ID != "ep-default" {
		t.Fatalf("unexpected reordered endpoints: %+v", gotEps)
	}

	// 2. Incomplete endpoint list must fail with 400.
	badReq, _ := http.NewRequest(http.MethodPost, base+"/api/endpoints/reorder", strings.NewReader(`{"endpoint_ids":["ep-lan"]}`))
	badReq.Host = remoteHost
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Authorization", "Bearer headless-token-xyz")
	badResp, err := client.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for incomplete reorder list, got %d", badResp.StatusCode)
	}

	// 3. Cross-origin request against 0.0.0.0 server must still be blocked with 403.
	csrfReq, _ := http.NewRequest(http.MethodPost, base+"/api/endpoints/reorder", strings.NewReader(`{"endpoint_ids":["ep-default","ep-lan"]}`))
	csrfReq.Host = remoteHost
	csrfReq.Header.Set("Origin", "http://evil.example.com")
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Authorization", "Bearer headless-token-xyz")
	csrfResp, err := client.Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin on 0.0.0.0 bind, got %d", csrfResp.StatusCode)
	}

	// 4. StatusSnapshot exposes live bound api_listen & token_protected=true without leaking token.
	stReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	stReq.Host = remoteHost
	stReq.Header.Set("Authorization", "Bearer headless-token-xyz")
	stResp, err := client.Do(stReq)
	if err != nil {
		t.Fatal(err)
	}
	rawSt, _ := io.ReadAll(stResp.Body)
	stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on remote status, got %d", stResp.StatusCode)
	}
	if strings.Contains(string(rawSt), "headless-token-xyz") {
		t.Fatalf("status payload leaked raw api token!")
	}
	var snap app.StatusSnapshot
	if err := json.Unmarshal(rawSt, &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.TokenProtected || !strings.HasSuffix(snap.APIListen, ":"+port) {
		t.Fatalf("unexpected status web metadata: listen=%q token_protected=%v", snap.APIListen, snap.TokenProtected)
	}

	// 5. Shutdown removes api-listen.json cleanly.
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(listenFile); !os.IsNotExist(err) {
		t.Fatalf("expected api-listen.json to be removed on shutdown")
	}
}

func TestWebPasswordLoginChangeLogoutAndOptionalUI(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
		LogFile:    filepath.Join(dir, "hs-prx.log"),
		StateFile:  filepath.Join(dir, "updater-state.json"),
	}

	cfg := config.DefaultConfig()
	cfg.API.Listen = "0.0.0.0:0"
	cfg.API.WebUsername = "admin"
	cfg.API.WebPassword = "InitialPass#1"
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}

	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	defer eng.Shutdown()

	srv := NewServer(eng, ui.FS())
	addr, err := srv.Start("0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())

	_, port, _ := net.SplitHostPort(addr)
	base := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. /api/auth/info is public and reports password auth required.
	infoResp, err := client.Get(base + "/api/auth/info")
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(infoResp.Body).Decode(&info)
	infoResp.Body.Close()
	if infoResp.StatusCode != http.StatusOK || info["web_auth_enabled"] != true || info["authenticated"] != false {
		t.Fatalf("unexpected auth info: %d %+v", infoResp.StatusCode, info)
	}

	// 2. Wrong password returns 401.
	badLogin, err := client.Post(base+"/api/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	if err != nil {
		t.Fatal(err)
	}
	badLogin.Body.Close()
	if badLogin.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", badLogin.StatusCode)
	}

	// 3. Valid login sets HttpOnly session cookie.
	okLogin, err := client.Post(base+"/api/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"InitialPass#1"}`))
	if err != nil {
		t.Fatal(err)
	}
	okLogin.Body.Close()
	if okLogin.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid login, got %d", okLogin.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, c := range okLogin.Cookies() {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.Value == "" {
		t.Fatalf("expected HttpOnly session cookie, got %+v", sessCookie)
	}

	// 4. Authenticated GET /api/status succeeds and never leaks WebPassword.
	stReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	stReq.AddCookie(sessCookie)
	stResp, err := client.Do(stReq)
	if err != nil {
		t.Fatal(err)
	}
	stRaw, _ := io.ReadAll(stResp.Body)
	stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d", stResp.StatusCode)
	}
	if strings.Contains(string(stRaw), "InitialPass#1") {
		t.Fatalf("status response leaked raw web password!")
	}

	// 5. Update username & password via PUT /api/auth/credentials (revokes old cookie, issues fresh cookie).
	updReq, _ := http.NewRequest(http.MethodPut, base+"/api/auth/credentials", strings.NewReader(`{"username":"ops","current_password":"InitialPass#1","new_password":"NewSecurePass#2"}`))
	updReq.Header.Set("Content-Type", "application/json")
	updReq.AddCookie(sessCookie)
	updResp, err := client.Do(updReq)
	if err != nil {
		t.Fatal(err)
	}
	updResp.Body.Close()
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 updating credentials, got %d", updResp.StatusCode)
	}
	var newCookie *http.Cookie
	for _, c := range updResp.Cookies() {
		if c.Name == sessionCookieName {
			newCookie = c
		}
	}
	if newCookie == nil || newCookie.Value == sessCookie.Value {
		t.Fatalf("expected rotated session cookie after credential update")
	}

	// Old cookie must be rejected immediately.
	oldReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	oldReq.AddCookie(sessCookie)
	oldResp, err := client.Do(oldReq)
	if err != nil {
		t.Fatal(err)
	}
	oldResp.Body.Close()
	if oldResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old cookie to be revoked (401), got %d", oldResp.StatusCode)
	}

	// New cookie works cleanly.
	newReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	newReq.AddCookie(newCookie)
	newResp, err := client.Do(newReq)
	if err != nil {
		t.Fatal(err)
	}
	newResp.Body.Close()
	if newResp.StatusCode != http.StatusOK {
		t.Fatalf("expected new cookie to succeed (200), got %d", newResp.StatusCode)
	}

	// 6. Logout revokes new cookie.
	outReq, _ := http.NewRequest(http.MethodPost, base+"/api/auth/logout", nil)
	outReq.AddCookie(newCookie)
	outResp, err := client.Do(outReq)
	if err != nil {
		t.Fatal(err)
	}
	outResp.Body.Close()
	afterOutReq, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	afterOutReq.AddCookie(newCookie)
	afterOutResp, err := client.Do(afterOutReq)
	if err != nil {
		t.Fatal(err)
	}
	afterOutResp.Body.Close()
	if afterOutResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterOutResp.StatusCode)
	}

	// 7. Optional Web UI disabled returns 404 for static index.
	if _, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.API.WebUIDisabled = true
		return nil
	}, false); err != nil {
		t.Fatal(err)
	}
	uiResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when WebUIDisabled=true, got %d", uiResp.StatusCode)
	}
}
