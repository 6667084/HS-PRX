package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

func newStrictLocalAuthTestServer(t *testing.T) (*Server, *app.Engine) {
	t.Helper()
	dir := t.TempDir()
	paths := config.PathsFromDirs(dir+"/cfg", dir+"/data")
	store := config.NewStore(paths)
	cfg := config.DefaultConfig()
	cfg.API.SetWebUIEnabled(false)
	if err := store.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })
	srv := NewServer(eng, ui.FS())
	srv.SetRequireLocalAuth(true)
	srv.SetDisableDesktopCookie(true)
	return srv, eng
}

func TestStrictLocalAuthDeniesAllAnonymousBranches(t *testing.T) {
	srv, _ := newStrictLocalAuthTestServer(t)
	h := srv.http.Handler

	// 1. /healthz stays accessible with zero sensitive info.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/healthz", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200", rec.Code)
	}

	// 2. Anonymous /api/status must return 401.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/status", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /api/status = %d, want 401", rec.Code)
	}

	// 3. Anonymous /api/events?stream=1 must return 401.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/events?stream=1", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /api/events = %d, want 401", rec.Code)
	}

	// 4. Anonymous /api/auth/info must report authenticated=false and auth_required=true.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/auth/info", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/info = %d, want 200", rec.Code)
	}
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode auth/info: %v", err)
	}
	if info["authenticated"] != false || info["auth_required"] != true {
		t.Fatalf("unexpected anonymous auth/info: %+v", info)
	}
	if _, leaked := info["deployment_env"]; leaked {
		t.Fatalf("anonymous auth/info leaked deployment_env: %+v", info)
	}

	// 5. Anonymous POST /api/auth/login must be refused (never return authenticated=true without creds).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:23330/api/auth/login", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous POST /api/auth/login = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}

	// 6. Anonymous GET / with Web UI disabled returns neutral 404 (hides presence).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("anonymous GET / = %d, want 404", rec.Code)
	}

	// 7. streamStillAuthorized must return false for anonymous request.
	anonReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/events?stream=1", nil)
	anonReq.RemoteAddr = "127.0.0.1:54321"
	if srv.streamStillAuthorized(anonReq) {
		t.Fatalf("streamStillAuthorized returned true for anonymous request under requireLocalAuth")
	}
}

func TestDisableDesktopCookieRequiresExactHeaderAndBlocksQueryOrCookies(t *testing.T) {
	srv, _ := newStrictLocalAuthTestServer(t)
	h := srv.http.Handler
	dk := srv.DesktopKey()

	// Reject ?dk= query secret when disableDesktopCookie is active.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/status?dk="+dk, nil)
	req.RemoteAddr = "127.0.0.1:54321"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("?dk= query auth = %d, want 401 when disableDesktopCookie=true", rec.Code)
	}

	// Reject dk / hs_prx_desktop cookie when disableDesktopCookie is active.
	for _, cname := range []string{desktopCookieName, legacyDesktopCookieName} {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/status", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.AddCookie(&http.Cookie{Name: cname, Value: dk})
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("cookie %s auth = %d, want 401 when disableDesktopCookie=true", cname, rec.Code)
		}
	}

	// Accept X-HS-PRX-Desktop-Key header and NEVER emit a Set-Cookie for dk!
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/?desktop=1", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set(desktopHeaderName, dk)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("header desktop GET / = %d, want 200", rec.Code)
	}
	for _, sc := range rec.Header().Values("Set-Cookie") {
		if strings.Contains(sc, desktopCookieName+"=") || strings.Contains(sc, legacyDesktopCookieName+"=") {
			t.Fatalf("unexpected desktop Set-Cookie emitted under disableDesktopCookie=true: %q", sc)
		}
	}

	// Accept API requests with X-HS-PRX-Desktop-Key header.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23330/api/status", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set(desktopHeaderName, dk)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("header desktop GET /api/status = %d, want 200", rec.Code)
	}
	if !srv.streamStillAuthorized(req) {
		t.Fatalf("streamStillAuthorized returned false for valid desktop header request")
	}

	// Enabling external Web UI via PUT /api/web without credentials must be refused.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:23330/api/web", bytes.NewBufferString(`{"enabled":true}`))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(desktopHeaderName, dk)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/web enabled=true without credentials = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
}
