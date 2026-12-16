package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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

	// Pre-seed token-protected config with Web UI explicitly enabled.
	cfg := config.DefaultConfig()
	cfg.API.Token = "test-secret-token"
	cfg.API.SetWebUIEnabled(true)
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

	// Unauthenticated visitors only ever get the neutral sign-in page in place of the app shell.
	uiResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	uiBody, _ := io.ReadAll(uiResp.Body)
	uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusOK || strings.Contains(string(uiBody), "HS-PRX") || uiResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected unauthenticated UI response: %d", uiResp.StatusCode)
	}

	// With the API token the embedded Web UI index is served.
	uiReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	uiReq.Header.Set("Authorization", "Bearer test-secret-token")
	uiResp, err = client.Do(uiReq)
	if err != nil {
		t.Fatal(err)
	}
	uiBody, _ = io.ReadAll(uiResp.Body)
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
	if infoResp.StatusCode != http.StatusOK || info["auth_required"] != true || info["authenticated"] != false || len(info) != 2 {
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

func TestNodeCountryGroupsDragReorderAndEndpointGroupBinding(t *testing.T) {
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
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "US-Alpha", Server: "198.51.100.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "US-Beta", Server: "198.51.100.2", Port: 443, Password: "p", Enabled: true},
		{ID: "n3", Name: "JP-Tokyo", Server: "198.51.100.3", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].NodeIDs = []string{"n1"}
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
	doJSON := func(method, path, body string) (int, []byte) {
		t.Helper()
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set(desktopHeaderName, srv.DesktopKey())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// 1. Country catalog returns >= 200 entries.
	code, body := doJSON(http.MethodGet, "/api/geo/countries", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/geo/countries -> %d %s", code, body)
	}
	var countries []map[string]any
	if err := json.Unmarshal(body, &countries); err != nil || len(countries) < 200 {
		t.Fatalf("unexpected countries catalog len=%d err=%v", len(countries), err)
	}

	// 2. Manual country code set, alias normalization (uk -> GB), invalid rejection, and reset.
	code, body = doJSON(http.MethodPut, "/api/nodes/n1/country", `{"country_code":"us"}`)
	if code != http.StatusOK || !strings.Contains(string(body), `"country_code":"US"`) || !strings.Contains(string(body), "🇺🇸") {
		t.Fatalf("set country US failed: %d %s", code, body)
	}
	code, body = doJSON(http.MethodPut, "/api/nodes/n2/country", `{"country_code":"uk"}`)
	if code != http.StatusOK || !strings.Contains(string(body), `"country_code":"GB"`) {
		t.Fatalf("set country uk->GB failed: %d %s", code, body)
	}
	code, _ = doJSON(http.MethodPut, "/api/nodes/n2/country", `{"country_code":"XX"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid country XX, got %d", code)
	}
	code, _ = doJSON(http.MethodPut, "/api/nodes/n2/country", `{"country_code":"US"}`)
	if code != http.StatusOK {
		t.Fatalf("set n2 country US failed: %d", code)
	}

	// 3. Create groups "US" (n1, n2) and "JP" (n3), then reorder groups to ["JP", "US"].
	code, body = doJSON(http.MethodPost, "/api/groups", `{"name":"US","node_ids":["n1","n2"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create US group failed: %d %s", code, body)
	}
	var grpUS map[string]any
	_ = json.Unmarshal(body, &grpUS)
	usID := grpUS["id"].(string)

	code, body = doJSON(http.MethodPost, "/api/groups", `{"name":"JP","node_ids":["n3"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create JP group failed: %d %s", code, body)
	}
	var grpJP map[string]any
	_ = json.Unmarshal(body, &grpJP)
	jpID := grpJP["id"].(string)

	code, body = doJSON(http.MethodPost, "/api/groups/reorder", fmt.Sprintf(`{"group_ids":[%q,%q,%q]}`, jpID, usID, config.DefaultGroupID))
	if code != http.StatusOK {
		t.Fatalf("reorder groups failed: %d %s", code, body)
	}

	// 4. Bind ep-default directly to group US.
	epPayload := fmt.Sprintf(`{"name":"默认端口","protocol":"mixed","listen":"127.0.0.1","port":23333,"enabled":true,"auth":{"enabled":false},"group_id":%q,"node_ids":[]}`, usID)
	code, body = doJSON(http.MethodPut, "/api/endpoints/ep-default", epPayload)
	if code != http.StatusOK {
		t.Fatalf("bind endpoint to group failed: %d %s", code, body)
	}

	// Verify status reflects group binding and order [n1, n2].
	code, body = doJSON(http.MethodGet, "/api/status", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/status failed: %d", code)
	}
	var snap app.StatusSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Groups) != 3 || snap.Groups[0].ID != jpID || snap.Groups[1].ID != usID || snap.Groups[2].ID != config.DefaultGroupID {
		t.Fatalf("unexpected group order in snapshot: %+v", snap.Groups)
	}
	epRT := snap.Endpoints[0]
	if epRT.GroupID != usID || epRT.GroupName != "US" || len(epRT.EffectiveNodeIDs) != 2 || epRT.EffectiveNodeIDs[0] != "n1" || epRT.EffectiveNodeIDs[1] != "n2" {
		t.Fatalf("unexpected group-bound endpoint runtime: %+v", epRT)
	}

	// 5. Drag-reorder nodes (swap n2 before n1 in US, and move n3 into US at #3) via POST /api/nodes/reorder!
	reorderNodesBody := fmt.Sprintf(`{"nodes":[{"id":"n2","group_id":%q},{"id":"n1","group_id":%q},{"id":"n3","group_id":%q}]}`, usID, usID, usID)
	code, body = doJSON(http.MethodPost, "/api/nodes/reorder", reorderNodesBody)
	if code != http.StatusOK {
		t.Fatalf("POST /api/nodes/reorder failed: %d %s", code, body)
	}
	_, body = doJSON(http.MethodGet, "/api/status", "")
	snap = app.StatusSnapshot{}
	_ = json.Unmarshal(body, &snap)
	epRT = snap.Endpoints[0]
	if len(epRT.EffectiveNodeIDs) != 3 || epRT.EffectiveNodeIDs[0] != "n2" || epRT.EffectiveNodeIDs[1] != "n1" || epRT.EffectiveNodeIDs[2] != "n3" {
		t.Fatalf("expected endpoint effective queue to dynamically follow reordered group [n2 n1 n3], got %v", epRT.EffectiveNodeIDs)
	}
	if epRT.ActiveNodeID != "n2" {
		t.Fatalf("expected active node to switch immediately to new #1 node n2, got %q", epRT.ActiveNodeID)
	}

	// 6. Deleting group US moves its nodes and migrates ep-default cleanly to grp-default (zero outage!).
	code, body = doJSON(http.MethodDelete, "/api/groups/"+usID, "")
	if code != http.StatusOK {
		t.Fatalf("DELETE /api/groups/%s failed: %d %s", usID, code, body)
	}
	_, body = doJSON(http.MethodGet, "/api/status", "")
	snap = app.StatusSnapshot{}
	_ = json.Unmarshal(body, &snap)
	epRT = snap.Endpoints[0]
	if epRT.GroupID != config.DefaultGroupID || len(epRT.EffectiveNodeIDs) != 3 || epRT.EffectiveNodeIDs[0] != "n2" {
		t.Fatalf("expected seamless endpoint migration to default group on group deletion, got %+v", epRT)
	}
	// Deleting the default group must be rejected with 400.
	code, _ = doJSON(http.MethodDelete, "/api/groups/"+config.DefaultGroupID, "")
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting default group, got %d", code)
	}
}

func TestWebUIToggleAndDesktopKeyIsolation(t *testing.T) {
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

	extClient := &http.Client{Timeout: 5 * time.Second}
	resp, err := extClient.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected external GET / to return 404 by default on %s, got %d", runtime.GOOS, resp.StatusCode)
		}
	} else {
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected external GET / to return 200 by default on %s, got %d", runtime.GOOS, resp.StatusCode)
		}
	}

	// Spoofed ?desktop=1 without valid desktop key must NOT grant desktop access.
	spoofResp, err := extClient.Get(base + "/api/auth/info?desktop=1")
	if err != nil {
		t.Fatal(err)
	}
	var spoofInfo map[string]any
	_ = json.NewDecoder(spoofResp.Body).Decode(&spoofInfo)
	spoofResp.Body.Close()
	if spoofInfo["client_is_desktop"] == true {
		t.Fatalf("expected spoofed ?desktop=1 not to report client_is_desktop=true, got %+v", spoofInfo)
	}

	// Exercise the desktop toggle flow: on Windows header-only mode is enforced (no ?dk= or cookie);
	// temporarily allow toggling Web UI without credentials so this test covers the on/off matrix.
	srv.requireLocalAuth = false
	deskJar, _ := cookiejar.New(nil)
	deskClient := &http.Client{Timeout: 5 * time.Second, Jar: deskJar}
	if srv.disableDesktopCookie {
		deskClient.Transport = &desktopKeyTestTransport{base: http.DefaultTransport, key: srv.DesktopKey()}
		deskResp, err := deskClient.Get(base + "/?desktop=1")
		if err != nil {
			t.Fatal(err)
		}
		deskBody, _ := io.ReadAll(deskResp.Body)
		deskResp.Body.Close()
		if deskResp.StatusCode != http.StatusOK || !strings.Contains(string(deskBody), "HS-PRX") {
			t.Fatalf("expected desktop GET /?desktop=1 with header key to return 200, got %d", deskResp.StatusCode)
		}
	} else {
		deskResp, err := deskClient.Get(base + "/?desktop=1&dk=" + srv.DesktopKey())
		if err != nil {
			t.Fatal(err)
		}
		deskBody, _ := io.ReadAll(deskResp.Body)
		deskResp.Body.Close()
		if deskResp.StatusCode != http.StatusOK || !strings.Contains(string(deskBody), "HS-PRX") {
			t.Fatalf("expected desktop GET /?desktop=1&dk=... to return 200, got %d", deskResp.StatusCode)
		}
	}

	// Subsequent subresource & API requests from desktop WebView succeed via hs_prx_desktop cookie without dk in URL.
	jsResp, err := deskClient.Get(base + "/app.js")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, jsResp.Body)
	jsResp.Body.Close()
	if jsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected desktop cookie subresource GET /app.js to return 200, got %d", jsResp.StatusCode)
	}

	deskAuthResp, err := deskClient.Get(base + "/api/auth/info")
	if err != nil {
		t.Fatal(err)
	}
	var deskInfo map[string]any
	_ = json.NewDecoder(deskAuthResp.Body).Decode(&deskInfo)
	deskAuthResp.Body.Close()
	if deskInfo["client_is_desktop"] != true || deskInfo["authenticated"] != true {
		t.Fatalf("expected desktop client_is_desktop=true and authenticated=true, got %+v", deskInfo)
	}

	// Toggle Web UI ON via PUT /api/web from desktop client.
	putWeb := func(enabled bool) {
		t.Helper()
		body := fmt.Sprintf(`{"enabled":%t}`, enabled)
		req, _ := http.NewRequest(http.MethodPut, base+"/api/web", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r, err := deskClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("PUT /api/web enabled=%t failed: %d", enabled, r.StatusCode)
		}
	}

	putWeb(true)
	onResp, err := extClient.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, onResp.Body)
	onResp.Body.Close()
	if onResp.StatusCode != http.StatusOK {
		t.Fatalf("expected external GET / to return 200 after enabling Web UI, got %d", onResp.StatusCode)
	}

	// External browser must be blocked from desktop-only daemon install (mode=app).
	appDaemonReq, _ := http.NewRequest(http.MethodPost, base+"/api/daemon/install", strings.NewReader(`{"mode":"app","system":false}`))
	appDaemonReq.Header.Set("Content-Type", "application/json")
	appDaemonResp, err := extClient.Do(appDaemonReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, appDaemonResp.Body)
	appDaemonResp.Body.Close()
	if appDaemonResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected external web daemon app install to return 400, got %d", appDaemonResp.StatusCode)
	}

	// Toggle Web UI OFF again: external browser gets 404, while desktop WebView still works seamlessly.
	putWeb(false)
	offResp, err := extClient.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, offResp.Body)
	offResp.Body.Close()
	if offResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected external GET / to return 404 after disabling Web UI, got %d", offResp.StatusCode)
	}
	deskAgain, err := deskClient.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, deskAgain.Body)
	deskAgain.Body.Close()
	if deskAgain.StatusCode != http.StatusOK {
		t.Fatalf("expected desktop GET / to remain 200 when Web UI is OFF, got %d", deskAgain.StatusCode)
	}
}

func TestCodexAuditSecurityAndPersistenceFixes(t *testing.T) {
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

	// Mock Webhook receiver for synchronous Web test verification.
	webhookHits := 0
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	cfg := config.DefaultConfig()
	cfg.API.WebUsername = "admin"
	cfg.API.WebPassword = "secret123"
	cfg.API.SetWebUIEnabled(true)
	cfg.Alerts.DesktopNotify = true
	cfg.Alerts.CriticalPopup = true
	cfg.Groups = []config.NodeGroup{{ID: "grp-us", Name: "US"}}
	cfg.Nodes = []config.Node{{
		ID: "n1", Name: "US-1", GroupID: "grp-us", CountryCode: "US",
		Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true,
	}}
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
	base := "http://" + addr

	// 1. Login as external Web browser.
	webJar, _ := cookiejar.New(nil)
	webClient := &http.Client{Timeout: 5 * time.Second, Jar: webJar}
	doReq := func(cl *http.Client, method, p, body string) *http.Response {
		t.Helper()
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, base+p, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	loginResp := doReq(webClient, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"secret123"}`)
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("web login failed: %d", loginResp.StatusCode)
	}

	// 2. External Web CANNOT mutate desktop settings (403) or trigger critical host popup (403).
	rDesk := doReq(webClient, http.MethodPut, "/api/desktop", `{"popover_mode":false,"hide_dock_icon":false,"hide_menu_bar_icon":false,"hide_status_bar":true}`)
	rDesk.Body.Close()
	if rDesk.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for external Web PUT /api/desktop, got %d", rDesk.StatusCode)
	}

	rCrit := doReq(webClient, http.MethodPost, "/api/alerts/test", `{"critical":true}`)
	rCrit.Body.Close()
	if rCrit.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for external Web critical test alert, got %d", rCrit.StatusCode)
	}

	rPwrWeb := doReq(webClient, http.MethodPost, "/api/desktop/power-network", `{"event":"network_offline"}`)
	rPwrWeb.Body.Close()
	if rPwrWeb.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for external Web POST /api/desktop/power-network, got %d", rPwrWeb.StatusCode)
	}

	// 3. External Web PUT /api/alerts can set WebhookURL while preserving host desktop_notify & critical_popup!
	rAlerts := doReq(webClient, http.MethodPut, "/api/alerts", fmt.Sprintf(`{"desktop_notify":false,"critical_popup":false,"webhook_url":%q}`, whSrv.URL))
	var savedAlerts config.AlertConfig
	_ = json.NewDecoder(rAlerts.Body).Decode(&savedAlerts)
	rAlerts.Body.Close()
	if rAlerts.StatusCode != http.StatusOK || !savedAlerts.DesktopNotify || !savedAlerts.CriticalPopup || savedAlerts.WebhookURL != whSrv.URL {
		t.Fatalf("expected host alert flags preserved & webhook updated, got code=%d alerts=%+v", rAlerts.StatusCode, savedAlerts)
	}

	// Wait past 1s rate limit, then test synchronous Webhook delivery from Web client.
	time.Sleep(1100 * time.Millisecond)
	rWh := doReq(webClient, http.MethodPost, "/api/alerts/test", `{"critical":false}`)
	rWh.Body.Close()
	if rWh.StatusCode != http.StatusOK || webhookHits != 1 {
		t.Fatalf("expected synchronous webhook test 200 with 1 hit, got code=%d hits=%d", rWh.StatusCode, webhookHits)
	}

	// 4. PUT /api/nodes/{id} without group_id/country_code preserves existing group & manual country!
	rNode := doReq(webClient, http.MethodPut, "/api/nodes/n1", `{"name":"US-1-Renamed","server":"1.1.1.1","port":443,"enabled":true}`)
	var savedNode config.Node
	_ = json.NewDecoder(rNode.Body).Decode(&savedNode)
	rNode.Body.Close()
	if rNode.StatusCode != http.StatusOK || savedNode.GroupID != "grp-us" || savedNode.CountryCode != "US" {
		t.Fatalf("expected PUT /api/nodes/{id} to preserve omitted group_id/country_code, got %+v", savedNode)
	}

	// 5. Turning Web UI OFF invalidates existing Web session AND blocks fresh /api/auth/login (403)!
	deskJar, _ := cookiejar.New(nil)
	deskClient := &http.Client{Timeout: 5 * time.Second, Jar: deskJar}
	if srv.disableDesktopCookie {
		deskClient.Transport = &desktopKeyTestTransport{base: http.DefaultTransport, key: srv.DesktopKey()}
		rInitDesk := doReq(deskClient, http.MethodGet, "/?desktop=1", "")
		rInitDesk.Body.Close()
		if rInitDesk.StatusCode != http.StatusOK {
			t.Fatalf("desktop init failed: %d", rInitDesk.StatusCode)
		}
	} else {
		rInitDesk := doReq(deskClient, http.MethodGet, "/?desktop=1&dk="+srv.DesktopKey(), "")
		rInitDesk.Body.Close()
		if rInitDesk.StatusCode != http.StatusOK {
			t.Fatalf("desktop init failed: %d", rInitDesk.StatusCode)
		}
	}

	// Desktop client can report OS sleep/wake/network-offline events and set TW country cleanly.
	rPwrOff := doReq(deskClient, http.MethodPost, "/api/desktop/power-network", `{"event":"network_offline"}`)
	rPwrOff.Body.Close()
	if rPwrOff.StatusCode != http.StatusOK || eng.Monitor().NetworkState().Online {
		t.Fatalf("expected desktop power-network network_offline to mark host offline: code=%d state=%+v", rPwrOff.StatusCode, eng.Monitor().NetworkState())
	}
	rPwrOn := doReq(deskClient, http.MethodPost, "/api/desktop/power-network", `{"event":"network_online"}`)
	rPwrOn.Body.Close()
	if rPwrOn.StatusCode != http.StatusOK {
		t.Fatalf("expected desktop power-network network_online 200, got %d", rPwrOn.StatusCode)
	}
	rTW := doReq(deskClient, http.MethodPut, "/api/nodes/n1/country", `{"country_code":"TW"}`)
	var twResp map[string]string
	_ = json.NewDecoder(rTW.Body).Decode(&twResp)
	rTW.Body.Close()
	if rTW.StatusCode != http.StatusOK || twResp["country_code"] != "TW" || twResp["country_name"] != "中国台湾" || twResp["country_flag"] != "🇹🇼" {
		t.Fatalf("unexpected TW country update response: code=%d body=%+v", rTW.StatusCode, twResp)
	}

	rOff := doReq(deskClient, http.MethodPut, "/api/web", `{"enabled":false}`)
	rOff.Body.Close()
	if rOff.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/web false failed: %d", rOff.StatusCode)
	}
	rOldSess := doReq(webClient, http.MethodGet, "/api/status", "")
	rOldSess.Body.Close()
	if rOldSess.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked Web session after Web UI off, got %d", rOldSess.StatusCode)
	}
	rReLogin := doReq(webClient, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"secret123"}`)
	rReLogin.Body.Close()
	if rReLogin.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Web login while Web UI is OFF, got %d", rReLogin.StatusCode)
	}

	// 6. Changing credentials via PUT /api/auth/credentials MUST NOT re-enable a disabled Web UI!
	rCred := doReq(deskClient, http.MethodPut, "/api/auth/credentials", `{"username":"admin","current_password":"secret123","new_password":"newpass456"}`)
	rCred.Body.Close()
	if rCred.StatusCode != http.StatusOK {
		t.Fatalf("desktop PUT /api/auth/credentials failed: %d", rCred.StatusCode)
	}
	if eng.Config().API.IsWebUIEnabled() {
		t.Fatalf("PUT /api/auth/credentials silently re-enabled disabled Web UI!")
	}

	// 7. Persistent desktop.key survives server restart so existing desktop cookie stays valid!
	firstKey := srv.DesktopKey()
	_ = srv.Shutdown(context.Background())

	srv2 := NewServer(eng, ui.FS())
	if srv2.DesktopKey() != firstKey {
		t.Fatalf("expected persistent desktopKey %q across restart, got %q", firstKey, srv2.DesktopKey())
	}
	addr2, err := srv2.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Shutdown(context.Background())

	// Send previous desktop credential to new server instance while Web UI is OFF -> must succeed!
	req2, _ := http.NewRequest(http.MethodGet, "http://"+addr2+"/", nil)
	if srv2.disableDesktopCookie {
		req2.Header.Set(desktopHeaderName, firstKey)
	} else {
		req2.AddCookie(&http.Cookie{Name: desktopCookieName, Value: firstKey})
	}
	resp2, err := (&http.Client{Timeout: 5 * time.Second}).Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected persisted desktop cookie to succeed after restart, got %d", resp2.StatusCode)
	}
}

func TestAPIConfigBackupExportAndImport(t *testing.T) {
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
	cfg.API.Token = "backup-test-token"
	cfg.API.SetWebUIEnabled(true)
	cfg.Updates.CoreBinaryPath = "/local/custom/sing-box"
	cfg.Groups = []config.NodeGroup{{ID: "grp-jp", Name: "日本"}}
	cfg.Nodes = []config.Node{
		{
			ID:          "node-jp",
			Name:        "JP-Main",
			GroupID:     "grp-jp",
			CountryCode: "JP",
			Server:      "198.51.100.88",
			Port:        443,
			Password:    "jp-secret",
			SNI:         "jp.example.com",
			Enabled:     true,
		},
	}
	cfg.Endpoints[0].NodeIDs = []string{"node-jp"}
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

	doAuth := func(method, path string, body any) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, r)
		req.Header.Set("Authorization", "Bearer backup-test-token")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Node share link endpoint must return complete anytls:// URI with explicit port.
	uriResp := doAuth(http.MethodGet, "/api/nodes/node-jp/uri", nil)
	var uriRes struct {
		ID  string `json:"id"`
		URI string `json:"uri"`
	}
	_ = json.NewDecoder(uriResp.Body).Decode(&uriRes)
	uriResp.Body.Close()
	if uriResp.StatusCode != http.StatusOK || !strings.HasPrefix(uriRes.URI, "anytls://jp-secret@198.51.100.88:443/") {
		t.Fatalf("unexpected /api/nodes/{id}/uri response: status=%d body=%+v", uriResp.StatusCode, uriRes)
	}

	// 2. Export full config backup.
	expAllResp := doAuth(http.MethodGet, "/api/config/export?scope=all&format=json", nil)
	expAllRaw, _ := io.ReadAll(expAllResp.Body)
	expAllResp.Body.Close()
	if expAllResp.StatusCode != http.StatusOK {
		t.Fatalf("export all failed: %d %s", expAllResp.StatusCode, string(expAllRaw))
	}
	var allEnv config.BackupEnvelope
	if err := json.Unmarshal(expAllRaw, &allEnv); err != nil || allEnv.Scope != config.BackupScopeAll || allEnv.Config == nil {
		t.Fatalf("invalid full backup payload: err=%v env=%+v", err, allEnv)
	}
	if allEnv.Config.API.Token != "" || allEnv.Config.Updates.CoreBinaryPath != "" {
		t.Fatalf("full export must omit host API token and CoreBinaryPath")
	}

	// 3. Export nodes-only JSON and URIs.
	expNodesResp := doAuth(http.MethodGet, "/api/config/export?scope=nodes&format=json", nil)
	expNodesRaw, _ := io.ReadAll(expNodesResp.Body)
	expNodesResp.Body.Close()
	if expNodesResp.StatusCode != http.StatusOK {
		t.Fatalf("export nodes json failed: %d", expNodesResp.StatusCode)
	}
	expUrisResp := doAuth(http.MethodGet, "/api/config/export?scope=nodes&format=uris", nil)
	var urisBody struct {
		Count int    `json:"count"`
		URIs  string `json:"uris"`
	}
	_ = json.NewDecoder(expUrisResp.Body).Decode(&urisBody)
	expUrisResp.Body.Close()
	if expUrisResp.StatusCode != http.StatusOK || urisBody.Count != 1 || !strings.Contains(urisBody.URIs, "anytls://jp-secret@198.51.100.88:443/") {
		t.Fatalf("unexpected export nodes uris: status=%d body=%+v", expUrisResp.StatusCode, urisBody)
	}

	// 4. Import nodes (merge) with a new anytls:// link + duplicate existing link.
	mergeResp := doAuth(http.MethodPost, "/api/config/import", map[string]any{
		"scope": "nodes",
		"mode":  "merge",
		"raw":   urisBody.URIs + "\nanytls://sg-secret@203.0.113.55:8443/?sni=sg.example.com#SG-New",
	})
	var mergeOut struct {
		Summary config.ImportSummary `json:"summary"`
	}
	_ = json.NewDecoder(mergeResp.Body).Decode(&mergeOut)
	mergeResp.Body.Close()
	if mergeResp.StatusCode != http.StatusOK || mergeOut.Summary.ImportedNodes != 1 || mergeOut.Summary.SkippedDuplicates != 1 || mergeOut.Summary.TotalNodes != 2 {
		t.Fatalf("unexpected nodes merge import response: status=%d out=%+v", mergeResp.StatusCode, mergeOut)
	}

	// 5. Import full config backup back -> restores 1 node while preserving target API token & CoreBinaryPath.
	impAllResp := doAuth(http.MethodPost, "/api/config/import", map[string]any{
		"scope": "all",
		"raw":   string(expAllRaw),
	})
	var allOut struct {
		Summary config.ImportSummary `json:"summary"`
	}
	_ = json.NewDecoder(impAllResp.Body).Decode(&allOut)
	impAllResp.Body.Close()
	if impAllResp.StatusCode != http.StatusOK || allOut.Summary.TotalNodes != 1 {
		t.Fatalf("unexpected full config import response: status=%d out=%+v", impAllResp.StatusCode, allOut)
	}
	if cur := eng.Config(); cur.API.Token != "backup-test-token" || cur.Updates.CoreBinaryPath != "/local/custom/sing-box" {
		t.Fatalf("full import must preserve target host token and core binary path: api=%+v core=%q", cur.API, cur.Updates.CoreBinaryPath)
	}

	// 6. Nodes replace via exported nodes JSON succeeds cleanly.
	repResp := doAuth(http.MethodPost, "/api/config/import", map[string]any{
		"scope": "nodes",
		"mode":  "replace",
		"raw":   string(expNodesRaw),
	})
	repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK {
		t.Fatalf("nodes replace import failed: %d", repResp.StatusCode)
	}
}

func TestBatchNodesAndEndpointsAPI(t *testing.T) {
	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:  filepath.Join(tmp, "cfg"),
		ConfigFile: filepath.Join(tmp, "cfg", "config.json"),
		DataDir:    filepath.Join(tmp, "data"),
		BinDir:     filepath.Join(tmp, "data", "bin"),
		RulesDir:   filepath.Join(tmp, "data", "rules"),
		RuntimeDir: filepath.Join(tmp, "data", "runtime"),
		LogFile:    filepath.Join(tmp, "data", "hs-prx.log"),
		StateFile:  filepath.Join(tmp, "data", "updater-state.json"),
	}
	cfg := config.DefaultConfig()
	cfg.API.Token = "batch-test-token"
	cfg.API.SetWebUIEnabled(true)
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-a", Name: "香港分组"},
		{ID: "grp-b", Name: "日本分组"},
	}
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "HK-1", Server: "198.51.100.1", Port: 443, Password: "p1", Enabled: true, GroupID: "grp-a"},
		{ID: "n2", Name: "HK-2", Server: "198.51.100.2", Port: 443, Password: "p2", Enabled: true, GroupID: "grp-a"},
		{ID: "n3", Name: "JP-1", Server: "198.51.100.3", Port: 443, Password: "p3", Enabled: true},
	}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-1", Name: "端口1", Listen: "127.0.0.1", Port: 31001, Protocol: "mixed", Enabled: true, NodeIDs: []string{"n1", "n2", "n3"}},
		{ID: "ep-2", Name: "端口2", Listen: "127.0.0.1", Port: 31002, Protocol: "http", Enabled: true, NodeIDs: []string{"n2"}},
		{ID: "ep-3", Name: "端口3", Listen: "127.0.0.1", Port: 31003, Protocol: "socks5", Enabled: true, GroupID: "grp-a"},
	}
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

	doAuth := func(method, path string, body any) *http.Response {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, base+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer batch-test-token")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Batch move nodes to grp-b.
	resp := doAuth(http.MethodPost, "/api/nodes/batch-move", map[string]any{
		"node_ids": []string{"n1", "n3"},
		"group_id": "grp-b",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch-move failed: status=%d", resp.StatusCode)
	}
	cur := eng.Config()
	for _, n := range cur.Nodes {
		if (n.ID == "n1" || n.ID == "n3") && n.GroupID != "grp-b" {
			t.Fatalf("expected node %s in grp-b, got %q", n.ID, n.GroupID)
		}
		if n.ID == "n2" && n.GroupID != "grp-a" {
			t.Fatalf("expected node n2 unchanged in grp-a, got %q", n.GroupID)
		}
	}

	// 2. Batch move with empty group_id falls back to the default group (grp-default).
	resp = doAuth(http.MethodPost, "/api/nodes/batch-move", map[string]any{
		"node_ids": []string{"n3"},
		"group_id": "",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch-move to default group failed: status=%d", resp.StatusCode)
	}
	if n3, ok := eng.Config().FindNode("n3"); !ok || n3.GroupID != eng.Config().DefaultGroupID() {
		t.Fatalf("expected n3 in default group, got %+v", n3)
	}

	// 3. Batch move with unknown group must fail with 400.
	resp = doAuth(http.MethodPost, "/api/nodes/batch-move", map[string]any{
		"node_ids": []string{"n1"},
		"group_id": "grp-missing",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing group, got %d", resp.StatusCode)
	}

	// 4. Batch bind endpoints to grp-b, then unbind ep-1 back to manual node list.
	resp = doAuth(http.MethodPost, "/api/endpoints/batch-bind-group", map[string]any{
		"endpoint_ids": []string{"ep-1", "ep-2"},
		"group_id":     "grp-b",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch-bind-group failed: status=%d", resp.StatusCode)
	}
	cur = eng.Config()
	ep1, _ := cur.FindEndpoint("ep-1")
	ep2, _ := cur.FindEndpoint("ep-2")
	if ep1.GroupID != "grp-b" || len(ep1.NodeIDs) != 0 || ep2.GroupID != "grp-b" || len(ep2.NodeIDs) != 0 {
		t.Fatalf("unexpected endpoints after batch-bind-group: ep1=%+v ep2=%+v", ep1, ep2)
	}

	resp = doAuth(http.MethodPost, "/api/endpoints/batch-bind-group", map[string]any{
		"endpoint_ids": []string{"ep-1"},
		"group_id":     "",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("batch-bind-group with empty group_id must return 400, got status=%d", resp.StatusCode)
	}

	// 5. Batch delete nodes cleans up endpoint NodeIDs references atomically.
	resp = doAuth(http.MethodPost, "/api/nodes/batch-delete", map[string]any{
		"node_ids": []string{"n1", "n3"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch-delete nodes failed: status=%d", resp.StatusCode)
	}
	cur = eng.Config()
	if len(cur.Nodes) != 1 || cur.Nodes[0].ID != "n2" {
		t.Fatalf("expected only n2 remaining, got %+v", cur.Nodes)
	}
	ep1, _ = cur.FindEndpoint("ep-1")
	if len(ep1.NodeIDs) != 0 {
		t.Fatalf("expected deleted node references scrubbed from ep-1, got %+v", ep1.NodeIDs)
	}

	// 6. Batch delete endpoints removes selected endpoints atomically.
	resp = doAuth(http.MethodPost, "/api/endpoints/batch-delete", map[string]any{
		"endpoint_ids": []string{"ep-2", "ep-3"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch-delete endpoints failed: status=%d", resp.StatusCode)
	}
	cur = eng.Config()
	if len(cur.Endpoints) != 1 || cur.Endpoints[0].ID != "ep-1" {
		t.Fatalf("expected only ep-1 remaining, got %+v", cur.Endpoints)
	}

	// 7. Empty batch payloads must return 400.
	for _, p := range []string{"/api/nodes/batch-delete", "/api/nodes/batch-move", "/api/endpoints/batch-delete", "/api/endpoints/batch-bind-group"} {
		resp = doAuth(http.MethodPost, p, map[string]any{})
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for empty payload on %s, got %d", p, resp.StatusCode)
		}
	}
}

func TestAPIDesktopPopoverCustomizationAndPartialUpdate(t *testing.T) {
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
	cfg.API.Token = "desk-token"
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
	putDesk := func(payload map[string]any) config.DesktopConfig {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPut, base+"/api/desktop", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer desk-token")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("PUT /api/desktop failed (%d): %s", resp.StatusCode, string(body))
		}
		var out config.DesktopConfig
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Update popover preferences (hide switch, 30 days, custom order, hide flow).
	got := putDesk(map[string]any{
		"popover_mode":         true,
		"hide_dock_icon":       true,
		"popover_show_switch":  false,
		"popover_show_routing": true,
		"popover_usage_days":   30,
		"popover_order":        []string{"ports", "usage", "control", "flow"},
		"popover_hidden":       []string{"flow"},
	})
	if got.PopoverShowSwitch == nil || *got.PopoverShowSwitch {
		t.Fatalf("expected popover_show_switch=false, got %+v", got)
	}
	if got.PopoverUsageDays != 30 {
		t.Fatalf("expected popover_usage_days=30, got %d", got.PopoverUsageDays)
	}
	if len(got.PopoverOrder) != 4 || got.PopoverOrder[0] != "ports" {
		t.Fatalf("unexpected popover_order: %v", got.PopoverOrder)
	}
	if len(got.PopoverHidden) != 1 || got.PopoverHidden[0] != "flow" {
		t.Fatalf("unexpected popover_hidden: %v", got.PopoverHidden)
	}

	// 2. Partial legacy payload omitting popover fields must preserve saved popover settings!
	got2 := putDesk(map[string]any{
		"popover_mode":    true,
		"hide_dock_icon":  false,
		"hide_status_bar": true,
	})
	if got2.PopoverShowSwitch == nil || *got2.PopoverShowSwitch {
		t.Fatalf("partial PUT clobbered popover_show_switch: %+v", got2)
	}
	if got2.PopoverUsageDays != 30 {
		t.Fatalf("partial PUT clobbered popover_usage_days: %d", got2.PopoverUsageDays)
	}
	if len(got2.PopoverOrder) != 4 || got2.PopoverOrder[0] != "ports" {
		t.Fatalf("partial PUT clobbered popover_order: %v", got2.PopoverOrder)
	}
	if len(got2.PopoverHidden) != 1 || got2.PopoverHidden[0] != "flow" {
		t.Fatalf("partial PUT clobbered popover_hidden: %v", got2.PopoverHidden)
	}
}

type desktopKeyTestTransport struct {
	base http.RoundTripper
	key  string
}

func (t *desktopKeyTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set(desktopHeaderName, t.key)
	return t.base.RoundTrip(clone)
}
