package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

func init() {
	// Keep PBKDF2 cheap in tests; the iteration count is stored inside each hash.
	config.PasswordHashIterations = 1000
}

// Obvious placeholders only: no real credentials in tests.
const (
	tUser      = "tester-placeholder"
	tPass      = "placeholder-pass-1"
	tToken     = "placeholder-token-0000"
	tPublic    = "panel.example.test"
	tLoopPeer  = "127.0.0.1:40001"
	tExtPeer   = "203.0.113.9:5555"
	tBasicAuth = "Basic dGVzdGVyOnBsYWNlaG9sZGVy" // base64("tester:placeholder")
)

type authEnv struct {
	srv  *Server
	eng  *app.Engine
	host string // loopback Host header value incl. port
}

func newAuthEnv(t *testing.T, mutate func(*config.Config)) *authEnv {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  filepath.Join(dir, "cfg"),
		ConfigFile: filepath.Join(dir, "cfg", "config.json"),
		DataDir:    filepath.Join(dir, "data"),
		BinDir:     filepath.Join(dir, "data", "bin"),
		RulesDir:   filepath.Join(dir, "data", "rules"),
		RuntimeDir: filepath.Join(dir, "data", "runtime"),
		LogFile:    filepath.Join(dir, "data", "hs-prx.log"),
		StateFile:  filepath.Join(dir, "data", "updater-state.json"),
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.API.SetWebUIEnabled(true)
	if mutate != nil {
		mutate(&cfg)
	}
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = eng.Shutdown() })
	srv := NewServer(eng, ui.FS())
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return &authEnv{srv: srv, eng: eng, host: addr}
}

func withCreds(c *config.Config) {
	c.API.WebUsername = tUser
	c.API.WebPassword = tPass
}

func withToken(c *config.Config) { c.API.Token = tToken }

func withPublicHost(c *config.Config) { c.API.PublicHosts = []string{tPublic} }

type reqOpt func(*http.Request)

func peer(addr string) reqOpt { return func(r *http.Request) { r.RemoteAddr = addr } }

func header(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

func cookie(c *http.Cookie) reqOpt { return func(r *http.Request) { r.AddCookie(c) } }

// do sends a request straight into the server's handler chain so the TCP peer address can be
// chosen freely (non-loopback peers cannot be produced over a real loopback socket).
func (e *authEnv) do(method, host, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, "http://"+host+path, rd)
	r.Host = host
	r.RemoteAddr = tLoopPeer
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	rec := httptest.NewRecorder()
	e.srv.http.Handler.ServeHTTP(rec, r)
	return rec
}

func loginBody(user, pass string) string {
	b, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	return string(b)
}

func sessionCookieFrom(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	return nil
}

func TestHostAndOriginPolicyForPublicHosts(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c) })

	// Undeclared hostname on a loopback listener: refused (DNS-rebinding defence).
	rec := e.do(http.MethodGet, tPublic, "/api/auth/info", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "forbidden host header") {
		t.Fatalf("undeclared host via API: %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("API host rejection must be JSON, got %q", ct)
	}
	rec = e.do(http.MethodGet, tPublic, "/", "", header("Accept", "text/html"))
	page := rec.Body.String()
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("undeclared host via browser: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(page, "hs-prx web enable --domain "+tPublic) || !strings.Contains(page, "该主机名未被允许") {
		t.Fatalf("host rejection page must name the fix:\n%s", page)
	}
	if strings.Contains(page, "HS-PRX") || strings.Contains(page, app.Version) || strings.Contains(page, "sing-box") {
		t.Fatalf("host rejection page must stay neutral:\n%s", page)
	}
	// Hostile Host values are never echoed raw.
	rec = e.do(http.MethodGet, `x"><script>alert(1)</script>.test`, "/", "", header("Accept", "text/html"))
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "<script>") {
		t.Fatalf("hostile host must be rejected without reflection: %d\n%s", rec.Code, rec.Body.String())
	}

	// Declare the domain through the live API (token-less: the local desktop key authenticates).
	rec = e.do(http.MethodPut, e.host, "/api/web/domains", `{"public_hosts":["HTTPS://Panel.Example.Test:443/"]}`,
		header(desktopHeaderName, e.srv.DesktopKey()))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+tPublic+`"`) {
		t.Fatalf("PUT /api/web/domains: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPut, e.host, "/api/web/domains", `{"public_hosts":["*.example.test"]}`,
		header(desktopHeaderName, e.srv.DesktopKey()))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wildcard domain must be refused: %d", rec.Code)
	}

	fwd := []reqOpt{header("X-Forwarded-For", "198.51.100.7"), header("X-Forwarded-Proto", "https")}
	for _, h := range []string{tPublic, tPublic + ":443", tPublic + ":8443", "PANEL.example.test"} {
		if rec := e.do(http.MethodGet, h, "/api/auth/info", "", fwd...); rec.Code != http.StatusOK {
			t.Fatalf("declared host %q must be accepted on any port: %d", h, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, "other.example.test", "/api/auth/info", "", fwd...); rec.Code != http.StatusForbidden {
		t.Fatalf("other hostnames must still be refused: %d", rec.Code)
	}

	originCases := []struct {
		host, origin string
		allowed      bool
		reason       string
	}{
		{tPublic, "https://" + tPublic, true, ""},
		{tPublic + ":8443", "https://" + tPublic + ":8443", true, ""},
		{tPublic, "http://" + tPublic, false, "HTTPS"},
		{tPublic, "https://evil.example.test", false, ""},
		{tPublic + ":8443", "https://" + tPublic, false, ""},
		{tPublic, "http://" + e.host, false, ""},
		{e.host, "https://" + tPublic, false, ""},
		{e.host, "http://" + e.host, true, ""},
	}
	for _, tc := range originCases {
		rec := e.do(http.MethodPost, tc.host, "/api/auth/login", loginBody(tUser, "wrong-placeholder"),
			append([]reqOpt{header("Origin", tc.origin)}, fwd...)...)
		denied := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "cross-origin")
		if tc.allowed == denied {
			t.Errorf("host=%s origin=%s: code=%d body=%s (want allowed=%v)", tc.host, tc.origin, rec.Code, rec.Body.String(), tc.allowed)
		}
		if tc.reason != "" && !strings.Contains(rec.Body.String(), tc.reason) {
			t.Errorf("host=%s origin=%s: refusal should explain %q: %s", tc.host, tc.origin, tc.reason, rec.Body.String())
		}
	}
}

func TestReverseProxyWithoutCredentialsIsRefused(t *testing.T) {
	e := newAuthEnv(t, withPublicHost)

	// Plain local use without any credentials keeps working on Unix; on Windows mandatory local auth enforces 401.
	wantLocalCode := http.StatusOK
	if e.srv.requireLocalAuth {
		wantLocalCode = http.StatusUnauthorized
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", ""); rec.Code != wantLocalCode {
		t.Fatalf("local unauthenticated API: got %d, want %d", rec.Code, wantLocalCode)
	}
	cases := []struct {
		name string
		host string
		opts []reqOpt
	}{
		{"forwarded headers", e.host, []reqOpt{header("X-Forwarded-For", "198.51.100.7")}},
		{"x-real-ip", e.host, []reqOpt{header("X-Real-IP", "198.51.100.7")}},
		{"proto only", e.host, []reqOpt{header("X-Forwarded-Proto", "https")}},
		{"empty forwarded header", e.host, []reqOpt{header("Forwarded", "")}},
		{"declared host", tPublic, nil},
	}
	for _, tc := range cases {
		if rec := e.do(http.MethodGet, tc.host, "/api/status", "", tc.opts...); rec.Code != http.StatusForbidden {
			t.Errorf("%s: API must be refused without credentials, got %d", tc.name, rec.Code)
		}
		rec := e.do(http.MethodGet, tc.host, "/", "", append([]reqOpt{header("Accept", "text/html")}, tc.opts...)...)
		if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "HS-PRX") {
			t.Errorf("%s: page must be refused neutrally, got %d", tc.name, rec.Code)
		}
	}
}

func TestForwardedHeaderTrust(t *testing.T) {
	mk := func(remote string, hdr map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://"+tPublic+"/", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}
	spoof := map[string]string{"X-Forwarded-For": "198.51.100.1", "X-Forwarded-Proto": "https"}

	// Non-loopback peers cannot influence the source key or the Secure flag.
	if k := clientRemoteKey(mk(tExtPeer, spoof)); k != "203.0.113.9" {
		t.Fatalf("spoofed XFF from non-loopback peer must be ignored, key=%q", k)
	}
	if requestIsHTTPS(mk(tExtPeer, spoof)) {
		t.Fatal("spoofed X-Forwarded-Proto from non-loopback peer must be ignored")
	}
	// A local reverse proxy: the right-most XFF entry is the real client.
	r := mk(tLoopPeer, map[string]string{"X-Forwarded-For": "203.0.113.50, 198.51.100.23", "X-Forwarded-Proto": "https"})
	if k := clientRemoteKey(r); k != "198.51.100.23" {
		t.Fatalf("expected right-most XFF entry, got %q", k)
	}
	if !requestIsHTTPS(r) {
		t.Fatal("X-Forwarded-Proto: https from a loopback proxy must mark the request HTTPS")
	}
	r.Header.Add("X-Forwarded-For", "192.0.2.77")
	if k := clientRemoteKey(r); k != "192.0.2.77" {
		t.Fatalf("multiple XFF headers: last value wins, got %q", k)
	}
	if k := clientRemoteKey(mk(tLoopPeer, map[string]string{"X-Forwarded-For": "not-an-ip"})); k != "127.0.0.1" {
		t.Fatalf("unparsable XFF must fall back to the peer, got %q", k)
	}
	if k := clientRemoteKey(mk(tLoopPeer, map[string]string{"X-Forwarded-For": "2001:db8:1:2:3:4:5:6"})); k != "2001:db8:1:2::/64" {
		t.Fatalf("IPv6 clients are throttled per /64, got %q", k)
	}

	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withPublicHost(c) })
	dk := e.srv.DesktopKey()

	// Desktop identity: only for direct loopback requests, never via a proxy or a remote peer.
	deskReq := func(remote, host string, hdr map[string]string) *http.Request {
		r := mk(remote, hdr)
		r.Host = host
		r.Header.Set(desktopHeaderName, dk)
		return r
	}
	if !e.srv.isDesktopRequest(deskReq(tLoopPeer, e.host, nil)) {
		t.Fatal("direct loopback request with desktop key must be a desktop request")
	}
	if e.srv.isDesktopRequest(deskReq(tLoopPeer, e.host, map[string]string{"X-Forwarded-For": "198.51.100.1"})) {
		t.Fatal("proxied request must never be treated as desktop")
	}
	if e.srv.isDesktopRequest(deskReq(tLoopPeer, tPublic, nil)) {
		t.Fatal("request for a declared public host must never be treated as desktop")
	}
	if e.srv.isDesktopRequest(deskReq(tExtPeer, e.host, spoof)) {
		t.Fatal("remote peer must never be treated as desktop")
	}
	if e.srv.isDesktopRequest(deskReq(tLoopPeer, e.host, map[string]string{"X-Forwarded-For": ""})) {
		t.Fatal("an empty forwarding header still marks the request as proxied")
	}
	legacy := mk(tLoopPeer, nil)
	legacy.Host = e.host
	legacy.AddCookie(&http.Cookie{Name: legacyDesktopCookieName, Value: dk})
	if e.srv.disableDesktopCookie {
		if e.srv.isDesktopRequest(legacy) {
			t.Fatal("legacy desktop cookie must be rejected when disableDesktopCookie is enabled")
		}
	} else if !e.srv.isDesktopRequest(legacy) {
		t.Fatal("legacy desktop cookie from a direct loopback client must keep working")
	}

	// Through the proxy: login works, the cookie is Secure and named neutrally.
	via := []reqOpt{header("X-Forwarded-For", "198.51.100.23"), header("X-Forwarded-Proto", "https"), header("Origin", "https://"+tPublic)}
	rec := e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, tPass), via...)
	sc := sessionCookieFrom(rec)
	if rec.Code != http.StatusOK || sc == nil || !sc.Secure || !sc.HttpOnly || sc.Name != "sid" {
		t.Fatalf("proxied HTTPS login must issue a Secure sid cookie: %d %+v", rec.Code, sc)
	}
	rec = e.do(http.MethodPost, tPublic, "/api/auth/logout", "", append(via, cookie(sc))...)
	cleared := sessionCookieFrom(rec)
	if cleared == nil || !cleared.Secure || cleared.MaxAge >= 0 {
		t.Fatalf("logout must clear the cookie with the same Secure attribute: %+v", cleared)
	}
	// Direct HTTP on loopback: not Secure.
	rec = e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass))
	if sc := sessionCookieFrom(rec); rec.Code != http.StatusOK || sc == nil || sc.Secure {
		t.Fatalf("plain loopback login must not set Secure: %d %+v", rec.Code, sc)
	}
	// A remote peer spoofing X-Forwarded-Proto is not HTTPS: sign-in via the public name is refused.
	rec = e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, tPass), peer(tExtPeer), header("X-Forwarded-Proto", "https"))
	if rec.Code != http.StatusForbidden || sessionCookieFrom(rec) != nil || !strings.Contains(rec.Body.String(), "HTTPS") {
		t.Fatalf("spoofed proto must not count as HTTPS: %d %s", rec.Code, rec.Body.String())
	}
	// Same for a local proxy that forgot X-Forwarded-Proto (or terminates plain HTTP).
	rec = e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, tPass), header("X-Forwarded-For", "198.51.100.23"))
	if rec.Code != http.StatusForbidden || sessionCookieFrom(rec) != nil {
		t.Fatalf("plain-HTTP sign-in via the public name must be refused: %d", rec.Code)
	}

	// Lockout follows the real client behind the proxy, not the proxy's loopback address.
	clientA := []reqOpt{header("X-Forwarded-For", "198.51.100.61"), header("X-Forwarded-Proto", "https")}
	clientB := []reqOpt{header("X-Forwarded-For", "198.51.100.62"), header("X-Forwarded-Proto", "https")}
	for i := 0; i < loginMaxFailures; i++ {
		if rec := e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, "wrong-placeholder"), clientA...); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}
	rec = e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, tPass), clientA...)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "retry_after") {
		t.Fatalf("locked client must get 429 with remaining seconds: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, tPublic, "/api/auth/login", loginBody(tUser, tPass), clientB...); rec.Code != http.StatusOK {
		t.Fatalf("other clients behind the same proxy must not be locked out: %d", rec.Code)
	}
}

func TestLoginGuardLockoutPolicy(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	g := newLoginGuard(func() time.Time { return now })
	fail5 := func(key string) {
		t.Helper()
		for i := 0; i < loginMaxFailures; i++ {
			if ok, _ := g.begin(key); !ok {
				t.Fatalf("attempt %d for %s unexpectedly locked", i+1, key)
			}
		}
	}

	fail5("a")
	ok, rem := g.begin("a")
	if ok || rem != 60 {
		t.Fatalf("first lockout must last 60s, got ok=%v rem=%d", ok, rem)
	}
	if ok, _ := g.begin("b"); !ok {
		t.Fatal("other sources must not be affected")
	}
	now = now.Add(30 * time.Second)
	if ok, rem := g.begin("a"); ok || rem != 30 {
		t.Fatalf("remaining time must count down, got ok=%v rem=%d", ok, rem)
	}
	now = now.Add(31 * time.Second)
	fail5("a") // unlocked again; five more failures
	if ok, rem := g.begin("a"); ok || rem != 120 {
		t.Fatalf("second lockout must double to 120s, got ok=%v rem=%d", ok, rem)
	}
	// Escalation is capped at 15 minutes.
	for i := 0; i < 6; i++ {
		now = now.Add(loginMaxLock + time.Second)
		fail5("a")
	}
	if ok, rem := g.begin("a"); ok || rem != int(loginMaxLock/time.Second) {
		t.Fatalf("lockout must be capped at %v, got ok=%v rem=%d", loginMaxLock, ok, rem)
	}

	// Success clears everything for that source.
	now = now.Add(loginMaxLock + time.Second)
	if ok, _ := g.begin("a"); !ok {
		t.Fatal("expected unlock")
	}
	g.succeed("a")
	fail5("a")
	if ok, rem := g.begin("a"); ok || rem != 60 {
		t.Fatalf("after a success the escalation restarts at 60s, got ok=%v rem=%d", ok, rem)
	}

	// Idle entries expire.
	now = now.Add(loginEntryIdleTTL + 2*time.Minute)
	if ok, _ := g.begin("a"); !ok {
		t.Fatal("stale entries must expire")
	}

	// Bounded table: unlocked entries are evicted before locked ones.
	g2 := newLoginGuard(func() time.Time { return now })
	g2.maxEntries = 3
	for i := 0; i < loginMaxFailures; i++ {
		g2.begin("locked")
	}
	for i := 0; i < 10; i++ {
		now = now.Add(time.Second)
		g2.begin(fmt.Sprintf("src-%d", i))
	}
	if g2.size() > 3 {
		t.Fatalf("table must stay bounded, size=%d", g2.size())
	}
	if ok, _ := g2.begin("locked"); ok {
		t.Fatal("a locked source must survive eviction pressure")
	}

	// Table full of active lockouts: they are never evicted; newcomers share one bucket.
	g3 := newLoginGuard(func() time.Time { return now })
	g3.maxEntries = 2
	for _, k := range []string{"x", "y"} {
		for i := 0; i < loginMaxFailures; i++ {
			g3.begin(k)
		}
	}
	for i := 0; i < loginMaxFailures; i++ {
		if ok, _ := g3.begin(fmt.Sprintf("new-%d", i)); !ok {
			t.Fatalf("overflow attempt %d must be allowed", i+1)
		}
	}
	if ok, _ := g3.begin("new-late"); ok {
		t.Fatal("the shared overflow bucket must lock after the failure limit")
	}
	for _, k := range []string{"x", "y"} {
		if ok, _ := g3.begin(k); ok {
			t.Fatalf("active lockout %s must not be evicted", k)
		}
	}
}

func TestSessionsAreBoundToCredentialAndTokenGenerations(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withToken(c) })

	// A session is never issued across a concurrent credential change.
	cred, tok := e.srv.authGenerations()
	e.srv.revokeWebSessions()
	if e.srv.issueSessionCookie(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), tUser, false, cred, tok) {
		t.Fatal("issuing with a stale credential generation must fail")
	}
	cred, tok = e.srv.authGenerations()
	e.srv.revokeTokenSessions()
	if e.srv.issueSessionCookie(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), tUser, true, cred, tok) {
		t.Fatal("token sign-in with a stale token generation must fail")
	}

	pwSess := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass)))
	tokSess := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", `{"token":"`+tToken+`"}`))
	if pwSess == nil || tokSess == nil {
		t.Fatal("logins failed")
	}

	// Browser sessions cannot obtain or replace the master token.
	if rec := e.do(http.MethodPost, e.host, "/api/web/token/rotate", "", cookie(pwSess)); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "token\"") {
		t.Fatalf("browser session must not rotate the token: %d %s", rec.Code, rec.Body.String())
	}
	var cfg map[string]any
	_ = json.Unmarshal(e.do(http.MethodGet, e.host, "/api/config", "", cookie(pwSess)).Body.Bytes(), &cfg)
	cfg["api"].(map[string]any)["token"] = "placeholder-token-chosen-by-session"
	body, _ := json.Marshal(cfg)
	if rec := e.do(http.MethodPut, e.host, "/api/config", string(body), cookie(pwSess)); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config from session: %d %s", rec.Code, rec.Body.String())
	}
	if e.eng.Config().API.Token != tToken {
		t.Fatal("a browser session must not be able to replace api.token")
	}
	// Bearer holders must still prove a supplied current password.
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"`+tUser+`","current_password":"wrong-placeholder","new_password":"placeholder-new-pass-9"}`,
		header("Authorization", "Bearer "+tToken)); rec.Code != http.StatusBadRequest {
		t.Fatalf("explicit wrong current password must be refused even with the token: %d", rec.Code)
	}

	// Rotating the token kills token-derived sessions but keeps password sessions.
	if rec := e.do(http.MethodPost, e.host, "/api/web/token/rotate", "", header(desktopHeaderName, e.srv.DesktopKey())); rec.Code != http.StatusOK {
		t.Fatalf("local rotation failed: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", cookie(tokSess)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session obtained with the old token must die with it: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", cookie(pwSess)); rec.Code != http.StatusOK {
		t.Fatalf("password session must survive token rotation: %d", rec.Code)
	}
}

func TestBasicAuthorizationHeaderIsIgnored(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withToken(c) })

	rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass), header("Authorization", tBasicAuth))
	sc := sessionCookieFrom(rec)
	if rec.Code != http.StatusOK || sc == nil {
		t.Fatalf("login with a stray Basic header must still work: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", cookie(sc), header("Authorization", tBasicAuth)); rec.Code != http.StatusOK {
		t.Fatalf("Basic header must not break cookie sessions: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/", "", cookie(sc), header("Authorization", tBasicAuth)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "HS-PRX") {
		t.Fatalf("signed-in page load with Basic header must serve the app: %d", rec.Code)
	}
	for _, v := range []string{tBasicAuth, "Basic " + tToken, "bearer " + tToken, "Token " + tToken, tToken} {
		if rec := e.do(http.MethodGet, e.host, "/api/status", "", header("Authorization", v)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("Authorization %q must not authenticate: %d", v, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", header("Authorization", "Bearer "+tToken)); rec.Code != http.StatusOK {
		t.Fatalf("strict Bearer token must authenticate: %d", rec.Code)
	}
}

func assertNeutral(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	forbidden := []string{"HS-PRX", "hs-prx", "Hs-Prx", "sing-box", app.Version, "v" + app.Version, tUser, tToken, tPass}
	body := rec.Body.String()
	for _, f := range forbidden {
		if strings.Contains(body, f) {
			t.Errorf("%s: body leaks %q", what, f)
		}
		for name, vals := range rec.Header() {
			for _, v := range vals {
				if strings.Contains(name, f) || strings.Contains(v, f) {
					t.Errorf("%s: header %s: %s leaks %q", what, name, v, f)
				}
			}
		}
	}
}

func TestUnauthenticatedVisitorsLearnNothing(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withToken(c); withPublicHost(c) })
	via := []reqOpt{header("X-Forwarded-For", "198.51.100.23"), header("X-Forwarded-Proto", "https")}

	for _, host := range []string{e.host, tPublic} {
		for _, path := range []string{"/", "/index.html", "/app.js", "/app.css", "/favicon.ico", "/does-not-exist", "/login.html"} {
			rec := e.do(http.MethodGet, host, path, "", via...)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s%s: expected the no-store sign-in page, got %d %q %q", host, path, rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"))
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Errorf("%s%s: no cookies for anonymous visitors", host, path)
			}
			assertNeutral(t, host+path, rec)
		}
		rec := e.do(http.MethodGet, host, "/api/auth/info", "", via...)
		var info map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &info)
		if rec.Code != http.StatusOK || len(info) != 2 || info["auth_required"] != true || info["authenticated"] != false {
			t.Errorf("%s: anonymous auth info must be minimal: %d %v", host, rec.Code, info)
		}
		assertNeutral(t, host+" /api/auth/info", rec)
		rec = e.do(http.MethodGet, host, "/api/status", "", via...)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: anonymous API must be 401, got %d", host, rec.Code)
		}
		assertNeutral(t, host+" /api/status", rec)
	}

	// Signed in (or with the token) the full information is back.
	rec := e.do(http.MethodGet, e.host, "/api/auth/info", "", header("Authorization", "Bearer "+tToken))
	if !strings.Contains(rec.Body.String(), `"username"`) || !strings.Contains(rec.Body.String(), `"deployment_env"`) {
		t.Fatalf("authenticated auth info must keep the full payload: %s", rec.Body.String())
	}
	// Desktop: full payload and the real app, no password needed.
	rec = e.do(http.MethodGet, e.host, "/", "", header(desktopHeaderName, e.srv.DesktopKey()))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "HS-PRX") {
		t.Fatalf("desktop must still get the app: %d", rec.Code)
	}
	var dc *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == desktopCookieName {
			dc = c
		}
	}
	if e.srv.disableDesktopCookie {
		if dc != nil {
			t.Fatalf("desktop cookie must NOT be issued when disableDesktopCookie is enabled: %+v", dc)
		}
		if rec := e.do(http.MethodGet, e.host, "/app.js", "", header(desktopHeaderName, e.srv.DesktopKey())); rec.Code != http.StatusOK || strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("desktop header must unlock static assets: %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
	} else {
		if desktopCookieName != "dk" || dc == nil || !dc.HttpOnly {
			t.Fatalf("desktop cookie must be the neutral HttpOnly dk cookie: %+v", dc)
		}
		if rec := e.do(http.MethodGet, e.host, "/app.js", "", cookie(dc)); rec.Code != http.StatusOK || strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("desktop cookie must unlock static assets: %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
	}

	// Web UI switched off: anonymous visitors get a neutral 404, not the product prompt.
	if _, err := e.eng.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.API.SetWebUIEnabled(false)
		return nil
	}, false); err != nil {
		t.Fatal(err)
	}
	for _, accept := range []string{"text/html", "*/*"} {
		rec := e.do(http.MethodGet, e.host, "/", "", header("Accept", accept))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("disabled UI must answer 404, got %d", rec.Code)
		}
		assertNeutral(t, "disabled UI ("+accept+")", rec)
		for _, leak := range []string{"Docker", "macOS", "Linux", "Web 管理界面"} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Errorf("disabled UI page leaks deployment details %q", leak)
			}
		}
	}
	// The token holder still gets the helpful prompt.
	rec = e.do(http.MethodGet, e.host, "/", "", header("Accept", "text/html"), header("Authorization", "Bearer "+tToken))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Web 管理界面未启用") {
		t.Fatalf("authenticated clients keep the descriptive prompt: %d", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); c.API.SetWebUIEnabled(false) })

	for _, host := range []string{e.host, "container-name", "anything.example.test"} {
		rec := e.do(http.MethodGet, host, "/healthz", "")
		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("local probe via Host %q: %d %q", host, rec.Code, rec.Body.String())
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("healthz must be bare text/plain without cookies: %v", rec.Header())
		}
		assertNeutral(t, "healthz", rec)
	}
	if rec := e.do(http.MethodHead, e.host, "/healthz", ""); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD /healthz: %d %q", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, e.host, "/healthz", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz: %d", rec.Code)
	}
	// Proxied or remote probes go through normal Host validation.
	if rec := e.do(http.MethodGet, "anything.example.test", "/healthz", "", header("X-Forwarded-For", "198.51.100.1")); rec.Code != http.StatusForbidden {
		t.Fatalf("proxied probe with unknown Host must be refused: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, "anything.example.test", "/healthz", "", peer(tExtPeer)); rec.Code != http.StatusForbidden {
		t.Fatalf("remote probe with unknown Host must be refused: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/healthz", "", peer(tExtPeer)); rec.Code != http.StatusOK {
		t.Fatalf("remote probe with allowed Host: %d", rec.Code)
	}
}

func TestPasswordChangesAndConfigRoundTrip(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withToken(c) })
	bearer := header("Authorization", "Bearer "+tToken)
	origHash := e.eng.Config().API.WebPasswordHash
	if origHash == "" || e.eng.Config().API.WebPassword != "" {
		t.Fatal("seeded plaintext must be hashed")
	}

	// GET /api/config never exposes the password or its hash.
	rec := e.do(http.MethodGet, e.host, "/api/config", "", bearer)
	if strings.Contains(rec.Body.String(), "web_password") || strings.Contains(rec.Body.String(), origHash) {
		t.Fatalf("GET /api/config leaks credentials: %s", rec.Body.String())
	}
	// PUT it back unchanged: the stored hash is preserved.
	rec = e.do(http.MethodPut, e.host, "/api/config", rec.Body.String(), bearer)
	if rec.Code != http.StatusOK || e.eng.Config().API.WebPasswordHash != origHash {
		t.Fatalf("round trip must keep the hash: %d %s", rec.Code, rec.Body.String())
	}
	// A client-supplied hash is ignored.
	forged, _ := config.HashPassword("placeholder-forged-1")
	var cfg map[string]any
	_ = json.Unmarshal([]byte(e.do(http.MethodGet, e.host, "/api/config", "", bearer).Body.String()), &cfg)
	cfg["api"].(map[string]any)["web_password_hash"] = forged
	body, _ := json.Marshal(cfg)
	if rec := e.do(http.MethodPut, e.host, "/api/config", string(body), bearer); rec.Code != http.StatusOK || e.eng.Config().API.WebPasswordHash != origHash {
		t.Fatalf("client-supplied hash must be ignored: %d", rec.Code)
	}
	// A short new password is refused everywhere.
	cfg["api"].(map[string]any)["web_password"] = "short12"
	body, _ = json.Marshal(cfg)
	if rec := e.do(http.MethodPut, e.host, "/api/config", string(body), bearer); rec.Code != http.StatusBadRequest {
		t.Fatalf("short password via PUT /api/config must be 400, got %d", rec.Code)
	}
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"`+tUser+`","current_password":"`+tPass+`","new_password":"short12"}`, bearer); rec.Code != http.StatusBadRequest {
		t.Fatalf("short password via credentials must be 400, got %d", rec.Code)
	}

	// Signed-in browser session: cannot set a password through PUT /api/config.
	sc := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass)))
	if sc == nil {
		t.Fatal("login failed")
	}
	cfg["api"].(map[string]any)["web_password"] = "placeholder-new-pass-2"
	body, _ = json.Marshal(cfg)
	if rec := e.do(http.MethodPut, e.host, "/api/config", string(body), cookie(sc)); rec.Code != http.StatusBadRequest {
		t.Fatalf("browser session must use the credentials endpoint, got %d", rec.Code)
	}
	// Wrong current password is refused; right one changes it and revokes old sessions.
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"`+tUser+`","current_password":"wrong-placeholder","new_password":"placeholder-new-pass-2"}`, cookie(sc)); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong current password must be refused: %d", rec.Code)
	}
	rec = e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"renamed-placeholder","current_password":"`+tPass+`","new_password":"placeholder-new-pass-2"}`, cookie(sc))
	if rec.Code != http.StatusOK {
		t.Fatalf("credential change failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", cookie(sc)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old session must be revoked: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody("renamed-placeholder", "placeholder-new-pass-2")); rec.Code != http.StatusOK {
		t.Fatalf("new credentials must work: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old credentials must stop working: %d", rec.Code)
	}
	// Rename only (empty new_password keeps the password).
	sc = sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody("renamed-placeholder", "placeholder-new-pass-2")))
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"again-placeholder","current_password":"placeholder-new-pass-2","new_password":""}`, cookie(sc)); rec.Code != http.StatusOK {
		t.Fatalf("rename only failed: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody("again-placeholder", "placeholder-new-pass-2")); rec.Code != http.StatusOK {
		t.Fatalf("rename must keep the password: %d", rec.Code)
	}
	// The local CLI (desktop key) may reset without the current password.
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"again-placeholder","new_password":"placeholder-new-pass-3"}`, header(desktopHeaderName, e.srv.DesktopKey())); rec.Code != http.StatusOK {
		t.Fatalf("local reset without current password failed: %d %s", rec.Code, rec.Body.String())
	}
	// ...but a wrong current password, when supplied, is still checked.
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"again-placeholder","current_password":"wrong-placeholder","new_password":"placeholder-new-pass-4"}`, header(desktopHeaderName, e.srv.DesktopKey())); rec.Code != http.StatusBadRequest {
		t.Fatalf("supplied wrong current password must be refused: %d", rec.Code)
	}

	// Token rotation endpoint.
	rec = e.do(http.MethodPost, e.host, "/api/web/token/rotate", "", bearer)
	var rot map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &rot)
	newTok, _ := rot["token"].(string)
	if rec.Code != http.StatusOK || newTok == "" || newTok == tToken {
		t.Fatalf("token rotation failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", bearer); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token must stop working: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, e.host, "/api/status", "", header("Authorization", "Bearer "+newTok)); rec.Code != http.StatusOK {
		t.Fatalf("new token must work: %d", rec.Code)
	}
}

func TestLegacyShortPasswordStillSignsIn(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) {
		c.API.WebUsername = tUser
		c.API.WebPassword = "pw12" // legacy short password from an older version
	})
	if rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, "pw12")); rec.Code != http.StatusOK {
		t.Fatalf("legacy short password must still sign in after hashing: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, e.host, "/api/auth/login", loginBody("someone-else", "pw12")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong username must fail: %d", rec.Code)
	}
}

type sseStream struct {
	events chan string
	closed chan struct{}
}

func openSSE(t *testing.T, e *authEnv, query string, mod func(*http.Request)) *sseStream {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+e.host+"/api/events?stream=1"+query, nil)
	if mod != nil {
		mod(req)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("opening SSE stream failed: %d", resp.StatusCode)
	}
	st := &sseStream{events: make(chan string, 256), closed: make(chan struct{})}
	go func() {
		defer close(st.closed)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			if line := sc.Text(); strings.HasPrefix(line, "event: ") {
				select {
				case st.events <- line:
				default:
				}
			}
		}
	}()
	t.Cleanup(func() { resp.Body.Close() })
	return st
}

func (st *sseStream) drain() {
	for {
		select {
		case <-st.events:
		default:
			return
		}
	}
}

func (st *sseStream) mustReceive(t *testing.T, what string) {
	t.Helper()
	select {
	case <-st.events:
	case <-st.closed:
		t.Fatalf("%s: stream closed unexpectedly", what)
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no event received", what)
	}
}

func (st *sseStream) mustClose(t *testing.T, what string) {
	t.Helper()
	select {
	case <-st.closed:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: stream still open after its credentials were revoked", what)
	}
}

func TestEventStreamEndsWhenCredentialsAreRevoked(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c); withToken(c) })
	e.srv.sseHeartbeatNanos.Store(int64(50 * time.Millisecond))
	desk := header(desktopHeaderName, e.srv.DesktopKey())

	login := func() *http.Cookie {
		sc := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass)))
		if sc == nil {
			t.Fatal("login failed")
		}
		return sc
	}
	sess := login()
	sessStream := openSSE(t, e, "", func(r *http.Request) { r.AddCookie(sess) })
	tokStream := openSSE(t, e, "&token="+tToken, nil)
	deskStream := openSSE(t, e, "", func(r *http.Request) { r.Header.Set(desktopHeaderName, e.srv.DesktopKey()) })
	for name, st := range map[string]*sseStream{"session": sessStream, "token": tokStream, "desktop": deskStream} {
		st.mustReceive(t, name+" initial")
	}

	// Password change (local reset) revokes browser sessions: the open session stream ends at
	// its next event or heartbeat, the token and desktop streams keep running.
	if rec := e.do(http.MethodPut, e.host, "/api/auth/credentials", `{"username":"`+tUser+`","new_password":"`+tPass+`-2"}`, desk); rec.Code != http.StatusOK {
		t.Fatalf("credential change failed: %d %s", rec.Code, rec.Body.String())
	}
	sessStream.mustClose(t, "session stream after password change")
	tokStream.drain()
	deskStream.drain()
	tokStream.mustReceive(t, "token stream after password change")
	deskStream.mustReceive(t, "desktop stream after password change")

	// Token rotation ends streams authorized by the old token.
	if rec := e.do(http.MethodPost, e.host, "/api/web/token/rotate", "", desk); rec.Code != http.StatusOK {
		t.Fatalf("token rotation failed: %d", rec.Code)
	}
	tokStream.mustClose(t, "token stream after rotation")
	deskStream.drain()
	deskStream.mustReceive(t, "desktop stream after rotation")

	// Switching the Web UI off ends browser session streams.
	tPassNow := tPass + "-2"
	sc := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPassNow)))
	if sc == nil {
		t.Fatal("re-login failed")
	}
	webStream := openSSE(t, e, "", func(r *http.Request) { r.AddCookie(sc) })
	webStream.mustReceive(t, "new session stream")
	if rec := e.do(http.MethodPut, e.host, "/api/web", `{"enabled":false}`, desk); rec.Code != http.StatusOK {
		t.Fatalf("disabling Web UI failed: %d", rec.Code)
	}
	webStream.mustClose(t, "session stream after Web UI was switched off")
	deskStream.drain()
	deskStream.mustReceive(t, "desktop stream after Web UI was switched off")
}

func TestUpdateGuideAndHealthzRefusalsAreNeutral(t *testing.T) {
	e := newAuthEnv(t, func(c *config.Config) { withCreds(c) })
	rec := e.do(http.MethodGet, e.host, "/update-guide", "", header("Accept", "text/html"))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Location") != "" {
		t.Fatalf("anonymous /update-guide must get the sign-in page directly: %d %v", rec.Code, rec.Header())
	}
	assertNeutral(t, "/update-guide", rec)
	sc := sessionCookieFrom(e.do(http.MethodPost, e.host, "/api/auth/login", loginBody(tUser, tPass)))
	if rec := e.do(http.MethodGet, e.host, "/update-guide", "", cookie(sc)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hs-prx") {
		t.Fatalf("signed-in /update-guide must show the guide: %d", rec.Code)
	}
	rec = e.do(http.MethodGet, "anything.example.test", "/healthz", "", peer(tExtPeer))
	if rec.Code != http.StatusForbidden || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("healthz refusal must be no-store: %d %v", rec.Code, rec.Header())
	}
}
