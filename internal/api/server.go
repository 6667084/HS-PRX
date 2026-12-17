package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/geoip"
	"github.com/6667084/HS-PRX/internal/health"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/updater"
)

const (
	// Cookie names are deliberately neutral so responses never identify the product.
	sessionCookieName = "sid"
	desktopCookieName = "dk"
	// legacyDesktopCookieName is still sent by local desktop/CLI clients; it is only ever
	// read (never set) and only honoured for direct loopback peers.
	legacyDesktopCookieName = "hs_prx_desktop"
	desktopHeaderName       = "X-HS-PRX-Desktop-Key"
	sessionTTL              = 7 * 24 * time.Hour
	desktopCookieTTL        = 30 * 24 * time.Hour
)

type sessionEntry struct {
	username  string
	expiresAt time.Time
	credGen   uint64
	// viaToken marks sessions obtained by exchanging the API token at sign-in; they die
	// together with that token (tokenGen) when it is rotated or replaced.
	viaToken bool
	tokenGen uint64
}

type Server struct {
	engine      *app.Engine
	uiFS        fs.FS
	http        *http.Server
	ln          net.Listener
	addr        string
	desktopKey  string
	shutdownCtx context.Context
	shutdownFn  context.CancelFunc

	authMu        sync.Mutex
	credGen       uint64
	tokenGen      uint64
	sessions      map[string]sessionEntry
	loginGuard    *loginGuard
	lastTestAlert time.Time

	// Platform-enforced local security posture (true by default on Windows, never mutable over HTTP).
	// requireLocalAuth forces authentication for every non-/healthz request even on loopback;
	// disableDesktopCookie prevents setting/accepting cross-port RFC 6265 cookies or ?dk= URL secrets.
	requireLocalAuth     bool
	disableDesktopCookie bool

	// sseHeartbeatNanos is the SSE heartbeat period (atomic so tests can shorten it safely).
	sseHeartbeatNanos atomic.Int64
}

func NewServer(engine *app.Engine, uiFS fs.FS) *Server {
	sCtx, sCancel := context.WithCancel(context.Background())
	runtimeDir := ""
	if engine != nil {
		runtimeDir = strings.TrimSpace(engine.Paths().RuntimeDir)
	}
	winStrict := runtime.GOOS == "windows"
	s := &Server{
		engine:               engine,
		uiFS:                 uiFS,
		desktopKey:           loadOrCreateDesktopKey(runtimeDir),
		shutdownCtx:          sCtx,
		shutdownFn:           sCancel,
		sessions:             map[string]sessionEntry{},
		loginGuard:           newLoginGuard(time.Now),
		requireLocalAuth:     winStrict,
		disableDesktopCookie: winStrict,
	}
	s.sseHeartbeatNanos.Store(int64(15 * time.Second))
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	s.http = &http.Server{
		Handler:           s.securityMiddleware(mux),
		BaseContext:       func(net.Listener) context.Context { return sCtx },
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	return s
}

func (s *Server) Start(listenAddr string) (string, error) {
	cfg := s.engine.Config()
	if listenAddr == "" {
		listenAddr = cfg.API.Listen
	}
	if host, _, err := net.SplitHostPort(listenAddr); err == nil {
		isLoop := host == "localhost"
		if !isLoop {
			if addr, err := netip.ParseAddr(host); err == nil {
				isLoop = addr.Unmap().IsLoopback()
			}
		}
		if !isLoop && !cfg.API.HasAuth() {
			return "", fmt.Errorf("refusing non-loopback API listen %q without web credentials or api.token", listenAddr)
		}
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", fmt.Errorf("listen API %s: %w", listenAddr, err)
	}
	s.ln = ln
	s.addr = ln.Addr().String()
	s.writeRuntimeListenFile()
	go func() {
		_ = s.http.Serve(ln)
	}()
	return s.addr, nil
}

func (s *Server) runtimeListenFile() string {
	if s.engine == nil {
		return ""
	}
	dir := strings.TrimSpace(s.engine.Paths().RuntimeDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "api-listen.json")
}

func (s *Server) DesktopKey() string {
	return s.desktopKey
}

func loadOrCreateDesktopKey(runtimeDir string) string {
	if runtimeDir == "" {
		return config.RandomSecret(16)
	}
	keyPath := filepath.Join(runtimeDir, "desktop.key")
	if raw, err := os.ReadFile(keyPath); err == nil {
		if k := strings.TrimSpace(string(raw)); len(k) >= 24 {
			_ = os.Chmod(keyPath, 0o600)
			return k
		}
	}
	k := config.RandomSecret(16)
	_ = os.MkdirAll(runtimeDir, 0o700)
	_ = writeAtomicPrivateFile(keyPath, []byte(k+"\n"))
	return k
}

func writeAtomicPrivateFile(path string, data []byte) error {
	return fileutil.WriteFileAtomic(path, data, 0o600)
}

// SetRequireLocalAuth overrides mandatory local loopback auth (used by platform startups and tests).
func (s *Server) SetRequireLocalAuth(v bool) {
	s.requireLocalAuth = v
}

// SetDisableDesktopCookie disables long-lived desktop cookies and ?dk= query auth (Windows policy / tests).
func (s *Server) SetDisableDesktopCookie(v bool) {
	s.disableDesktopCookie = v
}

func (s *Server) authenticationRequired(apiCfg config.APIConfig) bool {
	return s.requireLocalAuth || apiCfg.HasAuth()
}

func (s *Server) writeRuntimeListenFile() {
	p := s.runtimeListenFile()
	if p == "" || s.addr == "" {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"listen":      s.addr,
		"pid":         os.Getpid(),
		"desktop_key": s.desktopKey,
	})
	if err != nil {
		return
	}
	_ = writeAtomicPrivateFile(p, append(payload, '\n'))
}

func (s *Server) removeRuntimeListenFile() {
	if p := s.runtimeListenFile(); p != "" {
		_ = os.Remove(p)
	}
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) URL() string {
	return "http://" + s.addr
}

func (s *Server) Shutdown(ctx context.Context) error {
	// Cancel SSE streams and in-flight contexts immediately so Shutdown returns cleanly.
	if s.shutdownFn != nil {
		s.shutdownFn()
	}
	s.removeRuntimeListenFile()
	if s.http == nil {
		return nil
	}
	s.http.SetKeepAlivesEnabled(false)
	if err := s.http.Shutdown(ctx); err != nil {
		_ = s.http.Close()
		return err
	}
	return nil
}

// securityMiddleware enforces:
// 1. Strict Host validation (prevents DNS rebinding attacks against localhost).
// 2. Same-origin / Fetch-Metadata checks & JSON Content-Type on mutating API calls (prevents CSRF).
// 3. Constant-time Bearer token authentication when api.token is configured.
// 4. Cache-Control: no-store on all API responses.
func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCfg := s.engine.Config().API
		forwarded := hasForwardHeaders(r)

		// Liveness probe: no auth, no product details, independent of the Web UI switch.
		// Probes issued on the host itself (container HEALTHCHECK, systemd) skip Host validation.
		if r.URL.Path == "/healthz" {
			if !(isLoopbackRemote(r.RemoteAddr) && !forwarded) && !s.isAllowedHost(r.Host) {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			writeHealthz(w, r)
			return
		}

		if !s.isAllowedHost(r.Host) {
			s.writeHostRejected(w, r)
			return
		}

		// Anything arriving through a reverse proxy (declared public host or forwarding headers)
		// must be authenticated: a loopback listener without credentials is only safe while it
		// is reachable from this machine alone.
		if (forwarded || apiCfg.IsPublicHost(requestHostname(r.Host))) && !apiCfg.HasAuth() {
			s.writeProxyNeedsAuth(w, r)
			return
		}

		if !strings.HasPrefix(r.URL.Path, "/api/") {
			isDesk := s.isDesktopRequest(r)
			if isDesk && !s.disableDesktopCookie && (strings.TrimSpace(r.URL.Query().Get("dk")) != "" || strings.TrimSpace(r.Header.Get(desktopHeaderName)) != "") {
				s.setDesktopCookie(w)
			}
			if !isDesk && !apiCfg.IsWebUIEnabled() {
				if s.authenticationRequired(apiCfg) && !s.isBearerTokenValid(r, apiCfg) {
					// Unauthenticated outsiders learn nothing about what runs here.
					writeNeutralNotFound(w, r)
					return
				}
				s.writeWebUIDisabledResponse(w, r)
				return
			}
			// Never hand the application shell, scripts, styles, icons or any other page
			// (including /update-guide) to visitors who have not signed in.
			if !isDesk && s.authenticationRequired(apiCfg) && !s.isRequestAuthenticated(r, apiCfg) {
				s.writeLoginPage(w, r)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Reject cross-site browser requests (CSRF / cross-origin fetch protection).
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if ok, reason := s.checkOrigin(origin, r.Host); !ok {
				msg := "cross-origin API request denied"
				if reason != "" {
					msg += ": " + reason
				}
				writeError(w, http.StatusForbidden, msg)
				return
			}
		}
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
			writeError(w, http.StatusForbidden, "cross-site API request denied")
			return
		}

		// Require application/json on mutating requests carrying a body (blocks text/plain simple CSRF).
		if (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch) && r.ContentLength != 0 {
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if !strings.HasPrefix(ct, "application/json") {
				writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
				return
			}
		}

		// Public auth endpoints (still protected by Host, Origin, Sec-Fetch-Site, and JSON Content-Type).
		if (r.Method == http.MethodGet && r.URL.Path == "/api/auth/info") ||
			(r.Method == http.MethodPost && (r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/logout")) {
			next.ServeHTTP(w, r)
			return
		}

		if s.authenticationRequired(apiCfg) {
			if !s.isRequestAuthenticated(r, apiCfg) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isBearerTokenValid(r *http.Request, apiCfg config.APIConfig) bool {
	token := strings.TrimSpace(apiCfg.Token)
	if token == "" {
		return false
	}
	// Only a strict "Bearer <token>" header counts. Any other scheme (notably the
	// "Basic ..." header a reverse proxy with HTTP basic auth forwards) is ignored
	// rather than being mistaken for a token.
	auth := ""
	if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, "Bearer ") {
		auth = strings.TrimPrefix(hdr, "Bearer ")
	} else if r.Method == http.MethodGet && r.URL.Path == "/api/events" {
		auth = r.URL.Query().Get("token")
	}
	return auth != "" && subtle.ConstantTimeCompare([]byte(auth), []byte(token)) == 1
}

func (s *Server) isSessionCookieValid(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", false
	}
	now := time.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	ent, ok := s.sessions[cookie.Value]
	if !ok {
		return "", false
	}
	if ent.credGen != s.credGen || now.After(ent.expiresAt) || (ent.viaToken && ent.tokenGen != s.tokenGen) {
		delete(s.sessions, cookie.Value)
		return "", false
	}
	return ent.username, true
}

func isLoopbackRemote(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func (s *Server) setDesktopCookie(w http.ResponseWriter) {
	if s.desktopKey == "" || s.disableDesktopCookie {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     desktopCookieName,
		Value:    s.desktopKey,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(desktopCookieTTL.Seconds()),
	})
}

func (s *Server) isDesktopRequest(r *http.Request) bool {
	if s.desktopKey == "" || !isLoopbackRemote(r.RemoteAddr) {
		return false
	}
	if !s.hasValidDesktopKey(r) {
		return false
	}
	// A request relayed by a local reverse proxy also has a loopback peer address. It must
	// never inherit the desktop identity, even if a remote visitor somehow learned the key.
	return !s.isProxiedRequest(r)
}

func (s *Server) hasValidDesktopKey(r *http.Request) bool {
	match := func(v string) bool {
		v = strings.TrimSpace(v)
		return v != "" && subtle.ConstantTimeCompare([]byte(v), []byte(s.desktopKey)) == 1
	}
	if match(r.Header.Get(desktopHeaderName)) {
		return true
	}
	if s.disableDesktopCookie {
		// On Windows, long-lived desktop keys are strictly injected as an exact-origin header
		// via WebView2 WebResourceRequested; URL query and cross-port cookies are never honoured.
		return false
	}
	if match(r.URL.Query().Get("dk")) {
		return true
	}
	for _, name := range []string{desktopCookieName, legacyDesktopCookieName} {
		if cookie, err := r.Cookie(name); err == nil && match(cookie.Value) {
			return true
		}
	}
	return false
}

func (s *Server) isExternalWebRequest(r *http.Request) bool {
	return !s.isDesktopRequest(r) && !s.isBearerTokenValid(r, s.engine.Config().API)
}

// authGenerations returns the current credential and token generations. Sign-in captures
// them before verifying anything so a session is never issued across a concurrent change.
func (s *Server) authGenerations() (cred, tok uint64) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	return s.credGen, s.tokenGen
}

// revokeTokenSessions invalidates every session that was obtained with the API token.
func (s *Server) revokeTokenSessions() {
	s.authMu.Lock()
	s.tokenGen++
	s.authMu.Unlock()
}

func (s *Server) revokeWebSessions() {
	s.authMu.Lock()
	s.credGen++
	s.sessions = map[string]sessionEntry{}
	s.authMu.Unlock()
}

func (s *Server) isRequestAuthenticated(r *http.Request, apiCfg config.APIConfig) bool {
	if s.isDesktopRequest(r) {
		return true
	}
	if s.isBearerTokenValid(r, apiCfg) {
		return true
	}
	if !apiCfg.IsWebUIEnabled() {
		return false
	}
	if _, ok := s.isSessionCookieValid(r); ok {
		return true
	}
	return false
}

// issueSessionCookie creates a browser session. It refuses (returns false) when the credential
// or token generation moved since the caller captured cred/tok, i.e. when the credentials that
// were just verified have been changed or revoked concurrently.
func (s *Server) issueSessionCookie(w http.ResponseWriter, r *http.Request, username string, viaToken bool, cred, tok uint64) bool {
	sid := config.RandomSecret(32)
	s.authMu.Lock()
	if s.credGen != cred || (viaToken && s.tokenGen != tok) {
		s.authMu.Unlock()
		return false
	}
	// Opportunistically prune expired sessions to keep memory bounded.
	now := time.Now()
	if len(s.sessions) > 64 {
		for k, v := range s.sessions {
			if now.After(v.expiresAt) || v.credGen != s.credGen || (v.viaToken && v.tokenGen != s.tokenGen) {
				delete(s.sessions, k)
			}
		}
	}
	s.sessions[sid] = sessionEntry{
		username:  username,
		expiresAt: now.Add(sessionTTL),
		credGen:   s.credGen,
		viaToken:  viaToken,
		tokenGen:  s.tokenGen,
	}
	s.authMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   requestIsHTTPS(r),
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return true
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		s.authMu.Lock()
		delete(s.sessions, cookie.Value)
		s.authMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   requestIsHTTPS(r),
		MaxAge:   -1,
	})
}

func isLoopbackAddr(addrPort string) bool {
	host, _, err := net.SplitHostPort(addrPort)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func (s *Server) isUnspecifiedBind() bool {
	if s.addr == "" {
		return false
	}
	host, _, err := net.SplitHostPort(s.addr)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsUnspecified()
}

func (s *Server) isAllowedHost(rawHost string) bool {
	if rawHost == "" || strings.ContainsAny(rawHost, " \t\r\n/@\\") {
		return false
	}
	host := rawHost
	reqPort := ""
	if h, p, err := net.SplitHostPort(rawHost); err == nil {
		host = h
		reqPort = p
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return true
	}
	// Hostnames explicitly declared for a reverse proxy are accepted on any port. Everything
	// else keeps being refused on loopback listeners, which is what defeats DNS rebinding.
	if s.engine.Config().API.IsPublicHost(host) {
		return true
	}
	if s.addr != "" {
		if lh, lp, err := net.SplitHostPort(s.addr); err == nil {
			lh = strings.ToLower(strings.Trim(lh, "[]"))
			if lh != "" && host == lh {
				return true
			}
			// When bound to 0.0.0.0 / :: for headless remote Web UI (auth is mandatory),
			// allow requests addressed to any LAN/public IP or hostname matching the bound port
			// (or standard reverse-proxy 80/443 when port is omitted).
			if s.isUnspecifiedBind() && s.engine.Config().API.HasAuth() {
				if reqPort == "" || reqPort == lp {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) isAllowedOrigin(origin, reqHost string) bool {
	ok, _ := s.checkOrigin(origin, reqHost)
	return ok
}

// checkOrigin validates the Origin header of an API request. For declared public hosts it
// demands HTTPS and strict same-origin with the request Host; reason explains a refusal
// when there is something actionable to say.
func (s *Server) checkOrigin(origin, reqHost string) (bool, string) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false, ""
	}
	apiCfg := s.engine.Config().API
	originIsPublic := apiCfg.IsPublicHost(requestHostname(u.Host))
	// Requests addressed to a declared public host, or coming from a page served under one,
	// must be strictly same-origin over HTTPS. Loopback/LAN origins never get to talk to the
	// public name (and vice versa).
	if originIsPublic || apiCfg.IsPublicHost(requestHostname(reqHost)) {
		if originIsPublic && u.Scheme != "https" {
			return false, "已声明的对外域名必须通过 HTTPS 访问，请为反向代理启用 HTTPS 后使用 https:// 地址打开"
		}
		if u.Scheme != "https" || !sameOriginHost(u, reqHost) {
			return false, "Origin 与请求 Host 不一致"
		}
		return true, ""
	}
	return s.isAllowedLocalOrigin(u, reqHost), ""
}

func (s *Server) isAllowedLocalOrigin(u *url.URL, reqHost string) bool {
	if s.isUnspecifiedBind() {
		// Enforce strict same-origin when exposed on all interfaces.
		return strings.EqualFold(u.Host, reqHost) && s.isAllowedHost(u.Host)
	}
	return s.isAllowedHost(u.Host)
}

func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/info", s.handleAuthInfo)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("PUT /api/auth/credentials", s.handleUpdateAuthCredentials)
	mux.HandleFunc("PUT /api/web", s.handlePutWeb)
	mux.HandleFunc("GET /api/web/domains", s.handleGetWebDomains)
	mux.HandleFunc("PUT /api/web/domains", s.handlePutWebDomains)
	mux.HandleFunc("POST /api/web/token/rotate", s.handleRotateAPIToken)

	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("GET /api/config/export", s.handleExportConfig)
	mux.HandleFunc("POST /api/config/import", s.handleImportConfig)
	mux.HandleFunc("PUT /api/language", s.handlePutLanguage)
	mux.HandleFunc("GET /api/desktop", s.handleGetDesktop)
	mux.HandleFunc("PUT /api/desktop", s.handlePutDesktop)
	mux.HandleFunc("PATCH /api/desktop", s.handlePutDesktop)
	mux.HandleFunc("POST /api/desktop/power-network", s.handleDesktopPowerNetwork)

	mux.HandleFunc("GET /api/sysproxy", s.handleGetSystemProxy)
	mux.HandleFunc("PUT /api/sysproxy", s.handlePutSystemProxy)
	mux.HandleFunc("PATCH /api/sysproxy", s.handlePutSystemProxy)
	mux.HandleFunc("POST /api/sysproxy/restore", s.handleRestoreSystemProxy)

	mux.HandleFunc("GET /api/tun", s.handleGetTUN)
	mux.HandleFunc("PUT /api/tun", s.handlePutTUN)
	mux.HandleFunc("PATCH /api/tun", s.handlePutTUN)

	mux.HandleFunc("GET /api/geo/countries", s.handleListCountries)

	mux.HandleFunc("GET /api/groups", s.handleListGroups)
	mux.HandleFunc("POST /api/groups", s.handleAddGroup)
	mux.HandleFunc("POST /api/groups/reorder", s.handleReorderGroups)
	mux.HandleFunc("PUT /api/groups/{id}", s.handleUpdateGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)

	mux.HandleFunc("GET /api/nodes", s.handleListNodes)
	mux.HandleFunc("POST /api/nodes", s.handleAddNode)
	mux.HandleFunc("POST /api/nodes/reorder", s.handleReorderNodes)
	mux.HandleFunc("POST /api/nodes/batch-delete", s.handleBatchDeleteNodes)
	mux.HandleFunc("POST /api/nodes/batch-move", s.handleBatchMoveNodes)
	mux.HandleFunc("PUT /api/nodes/{id}", s.handleUpdateNode)
	mux.HandleFunc("PUT /api/nodes/{id}/country", s.handleSetNodeCountry)
	mux.HandleFunc("DELETE /api/nodes/{id}", s.handleDeleteNode)
	mux.HandleFunc("GET /api/nodes/{id}/uri", s.handleNodeURI)
	mux.HandleFunc("POST /api/nodes/import", s.handleImportNodes)
	mux.HandleFunc("POST /api/nodes/probe", s.handleProbeNodes)
	mux.HandleFunc("POST /api/nodes/probe/cancel", s.handleCancelProbe)

	mux.HandleFunc("GET /api/stats", s.handleGetStats)
	mux.HandleFunc("POST /api/stats/reset", s.handleResetStats)

	mux.HandleFunc("GET /api/endpoints", s.handleListEndpoints)
	mux.HandleFunc("POST /api/endpoints", s.handleAddEndpoint)
	mux.HandleFunc("POST /api/endpoints/reorder", s.handleReorderEndpoints)
	mux.HandleFunc("POST /api/endpoints/batch-delete", s.handleBatchDeleteEndpoints)
	mux.HandleFunc("POST /api/endpoints/batch-bind-group", s.handleBatchBindEndpointsGroup)
	mux.HandleFunc("PUT /api/endpoints/{id}", s.handleUpdateEndpoint)
	mux.HandleFunc("DELETE /api/endpoints/{id}", s.handleDeleteEndpoint)
	mux.HandleFunc("POST /api/endpoints/{id}/select", s.handleSelectEndpointNode)

	mux.HandleFunc("GET /api/routing", s.handleGetRouting)
	mux.HandleFunc("PUT /api/routing", s.handlePutRouting)
	mux.HandleFunc("PATCH /api/routing", s.handlePutRouting)

	mux.HandleFunc("GET /api/dns", s.handleGetDNS)
	mux.HandleFunc("PUT /api/dns", s.handlePutDNS)
	mux.HandleFunc("PATCH /api/dns", s.handlePutDNS)
	mux.HandleFunc("POST /api/dns/probe", s.handleProbeDNS)
	mux.HandleFunc("POST /api/dns/select-fastest", s.handleSelectFastestDNS)
	mux.HandleFunc("POST /api/dns/direct/probe", s.handleProbeDirectDNS)
	mux.HandleFunc("POST /api/dns/direct/select-fastest", s.handleSelectFastestDirectDNS)
	mux.HandleFunc("GET /api/dns/cache", s.handleGetDNSCache)
	mux.HandleFunc("POST /api/dns/cache/flush", s.handleFlushDNSCache)
	mux.HandleFunc("POST /api/dns/query", s.handleQueryDNS)
	mux.HandleFunc("POST /api/dns/hosts/parse", s.handleParseDNSHosts)

	mux.HandleFunc("GET /api/health-config", s.handleGetHealthConfig)
	mux.HandleFunc("PUT /api/health-config", s.handlePutHealthConfig)
	mux.HandleFunc("PATCH /api/health-config", s.handlePutHealthConfig)

	mux.HandleFunc("GET /api/alerts", s.handleGetAlerts)
	mux.HandleFunc("PUT /api/alerts", s.handlePutAlerts)
	mux.HandleFunc("PATCH /api/alerts", s.handlePutAlerts)
	mux.HandleFunc("POST /api/alerts/test", s.handleTestAlert)
	mux.HandleFunc("GET /api/alerts/permission", s.handleGetAlertPermission)
	mux.HandleFunc("POST /api/alerts/request-permission", s.handleRequestAlertPermission)

	mux.HandleFunc("GET /api/updates", s.handleGetUpdates)
	mux.HandleFunc("PUT /api/updates", s.handlePutUpdates)
	mux.HandleFunc("PATCH /api/updates", s.handlePutUpdates)
	mux.HandleFunc("GET /api/updates/app/check", s.handleCheckAppUpdate)
	mux.HandleFunc("POST /api/updates/app/check", s.handleCheckAppUpdate)
	mux.HandleFunc("POST /api/updates/app", s.handleRunAppUpdate)
	mux.HandleFunc("POST /api/updates/core", s.handleRunCoreUpdate)
	mux.HandleFunc("POST /api/updates/rules", s.handleRunRulesUpdate)

	mux.HandleFunc("GET /api/daemon/status", s.handleDaemonStatus)
	mux.HandleFunc("POST /api/daemon/install", s.handleDaemonInstall)
	mux.HandleFunc("POST /api/daemon/uninstall", s.handleDaemonUninstall)
	mux.HandleFunc("POST /api/daemon/migrate-to-service", s.handleDaemonMigrateToService)

	mux.HandleFunc("POST /api/core/start", s.handleCoreStart)
	mux.HandleFunc("POST /api/core/stop", s.handleCoreStop)
	mux.HandleFunc("POST /api/core/restart", s.handleCoreRestart)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("GET /api/events", s.handleEvents)

	mux.HandleFunc("GET /update-guide", s.handleUpdateGuide)

	if s.uiFS != nil {
		fileServer := http.FileServer(http.FS(s.uiFS))
		mux.Handle("/", fileServer)
	}
}

func (s *Server) statusWithListen() app.StatusSnapshot {
	snap := s.engine.Status()
	if s.addr != "" {
		snap.APIListen = s.addr
	}
	return snap
}

func (s *Server) handleAuthInfo(w http.ResponseWriter, r *http.Request) {
	apiCfg := s.engine.Config().API
	isDesk := s.isDesktopRequest(r)
	if isDesk && !s.disableDesktopCookie && (strings.TrimSpace(r.URL.Query().Get("dk")) != "" || strings.TrimSpace(r.Header.Get(desktopHeaderName)) != "") {
		s.setDesktopCookie(w)
	}
	authReq := s.authenticationRequired(apiCfg)
	authed := !authReq || s.isRequestAuthenticated(r, apiCfg)
	if !authed {
		// Visitors who have not signed in learn only that sign-in is required: no username,
		// deployment environment, token flag or desktop hint.
		writeJSON(w, http.StatusOK, map[string]any{
			"auth_required": true,
			"authenticated": false,
		})
		return
	}
	user := apiCfg.WebUsername
	if u, ok := s.isSessionCookieValid(r); ok && u != "" {
		user = u
	}
	deploy := app.DetectDeployInfo()
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_required":     authReq,
		"web_ui_enabled":    apiCfg.IsWebUIEnabled(),
		"web_auth_enabled":  apiCfg.HasWebCredentials(),
		"token_protected":   strings.TrimSpace(apiCfg.Token) != "",
		"authenticated":     authed,
		"client_is_desktop": isDesk,
		"deployment_env":    deploy.Env,
		"deployment_label":  deploy.Label,
		"username":          user,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	// Capture the credential generations before reading the credentials, so a password or
	// token change racing with this request can never yield a session for the old secret.
	credGen, tokGen := s.authGenerations()
	apiCfg := s.engine.Config().API
	if !apiCfg.IsWebUIEnabled() && !s.isDesktopRequest(r) {
		writeError(w, http.StatusForbidden, "Web 管理界面已关闭，无法通过浏览器登录")
		return
	}
	if !apiCfg.HasAuth() {
		if s.requireLocalAuth {
			writeError(w, http.StatusForbidden, "尚未配置 Web 登录账号密码或 API 令牌，请先在桌面端设置或执行 hs-prx web enable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
		return
	}
	// Sign-in through a declared public hostname must arrive over HTTPS (directly or via a
	// local proxy that sets X-Forwarded-Proto), otherwise the session cookie could not be
	// marked Secure and the password would cross the network in clear text.
	if s.engine.Config().API.IsPublicHost(requestHostname(r.Host)) && !requestIsHTTPS(r) {
		writeError(w, http.StatusForbidden, "经对外域名登录必须使用 HTTPS：请为反向代理启用 HTTPS，并传递 X-Forwarded-Proto 头")
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Lockout is keyed by the real client source only (never by account), so an attacker
	// cannot lock the legitimate user out. The attempt is counted before verification so
	// parallel guesses cannot outrun the limit; a successful sign-in clears the counter.
	remoteKey := clientRemoteKey(r)
	if allowed, retrySec := s.loginGuard.begin(remoteKey); !allowed {
		s.writeLoginLocked(w, retrySec)
		return
	}

	matched, viaToken := false, false
	loggedUser := apiCfg.WebUsername
	if apiCfg.HasWebCredentials() && req.Password != "" {
		uOK := secureEqual(strings.TrimSpace(req.Username), strings.TrimSpace(apiCfg.WebUsername))
		// Always run the full hash verification, even for an unknown username, so response
		// timing does not reveal whether the username exists.
		pOK := config.VerifyPassword(apiCfg.WebPasswordHash, req.Password)
		if uOK && pOK {
			matched = true
			loggedUser = apiCfg.WebUsername
		}
	}
	if !matched && strings.TrimSpace(apiCfg.Token) != "" && strings.TrimSpace(req.Token) != "" {
		if secureEqual(strings.TrimSpace(req.Token), strings.TrimSpace(apiCfg.Token)) {
			matched, viaToken = true, true
			if loggedUser == "" {
				loggedUser = "token"
			}
		}
	}

	if !matched {
		writeError(w, http.StatusUnauthorized, "账号或密码不正确")
		return
	}

	s.loginGuard.succeed(remoteKey)
	if !s.issueSessionCookie(w, r, loggedUser, viaToken, credGen, tokGen) {
		writeError(w, http.StatusConflict, "登录凭据刚刚发生变更，请重新登录")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      loggedUser,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleUpdateAuthCredentials(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username        string `json:"username"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	nextUser := strings.TrimSpace(req.Username)
	if err := config.CheckWebUsername(nextUser); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	curCfg := s.engine.Config().API
	usedMasterToken := s.isBearerTokenValid(r, curCfg)
	// The local CLI (API token or the 0600 desktop key, both readable only by the owner of the
	// config) may reset a forgotten password by omitting current_password. Whenever
	// current_password is supplied it is verified, whoever sends it.
	trustedLocal := req.CurrentPassword == "" && (usedMasterToken || s.isDesktopRequest(r))
	if curCfg.HasWebCredentials() && !trustedLocal {
		// Guessing the current password through this endpoint is throttled like sign-in.
		remoteKey := clientRemoteKey(r)
		if allowed, retrySec := s.loginGuard.begin(remoteKey); !allowed {
			s.writeLoginLocked(w, retrySec)
			return
		}
		if !config.VerifyPassword(curCfg.WebPasswordHash, req.CurrentPassword) {
			writeError(w, http.StatusBadRequest, "当前密码不正确")
			return
		}
		s.loginGuard.succeed(remoteKey)
	}

	// An empty new_password keeps the current password and only renames the account.
	nextHash := curCfg.WebPasswordHash
	if req.NewPassword != "" {
		if err := config.CheckNewPassword(req.NewPassword); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h, err := config.HashPassword(req.NewPassword)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		nextHash = h
	} else if !curCfg.HasWebCredentials() {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("请设置新的登录密码（至少 %d 位）", config.MinWebPasswordLength))
		return
	}

	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		// The current password was verified against curCfg outside this transaction; refuse
		// if another request changed the credentials meanwhile instead of overwriting them.
		if c.API.WebUsername != curCfg.WebUsername || c.API.WebPasswordHash != curCfg.WebPasswordHash {
			return errConcurrentCredentialChange
		}
		c.API.WebUsername = nextUser
		c.API.WebPassword = ""
		c.API.WebPasswordHash = nextHash
		return nil
	}, false)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errConcurrentCredentialChange) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}

	// Revoke all previously issued browser sessions and seamlessly re-issue one for the current client.
	s.revokeWebSessions()
	if !usedMasterToken && !s.isDesktopRequest(r) && saved.API.IsWebUIEnabled() {
		credGen, tokGen := s.authGenerations()
		s.issueSessionCookie(w, r, saved.API.WebUsername, false, credGen, tokGen)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"username":         saved.API.WebUsername,
		"web_auth_enabled": saved.API.HasWebCredentials(),
		"web_ui_enabled":   saved.API.IsWebUIEnabled(),
	})
}

var errConcurrentCredentialChange = errors.New("登录凭据已被其他操作修改，请刷新后重试")

func (s *Server) handlePutWeb(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if req.Enabled && s.requireLocalAuth && !c.API.HasAuth() {
			return errors.New("开启外部 Web 管理界面前必须先设置登录账号密码或 API 令牌（请使用 hs-prx web enable 或在桌面端设置密码）")
		}
		c.API.SetWebUIEnabled(req.Enabled)
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Enabled {
		// Revoke active external Web browser sessions immediately when Web UI is switched off.
		s.revokeWebSessions()
	}
	listen := saved.API.Listen
	if s.addr != "" {
		listen = s.addr
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"web_ui_enabled":   saved.API.IsWebUIEnabled(),
		"listen":           listen,
		"web_auth_enabled": saved.API.HasWebCredentials(),
	})
}

func webDomainsPayload(apiCfg config.APIConfig) map[string]any {
	hosts := apiCfg.PublicHosts
	if hosts == nil {
		hosts = []string{}
	}
	return map[string]any{
		"public_hosts":     hosts,
		"web_auth_enabled": apiCfg.HasWebCredentials(),
		"auth_configured":  apiCfg.HasAuth(),
	}
}

func (s *Server) handleGetWebDomains(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, webDomainsPayload(s.engine.Config().API))
}

// handlePutWebDomains replaces the declared public hosts. Changes apply immediately: Host and
// Origin validation read the live config on every request, so no core reload is needed.
func (s *Server) handlePutWebDomains(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicHosts []string `json:"public_hosts"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hosts := make([]string, 0, len(req.PublicHosts))
	for _, raw := range req.PublicHosts {
		h, err := config.CleanPublicHost(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		hosts = append(hosts, h)
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.API.PublicHosts = hosts
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, webDomainsPayload(saved.API))
}

// handleRotateAPIToken replaces api.token with a fresh random value and returns it once.
// Web sessions are unaffected; scripts using the old token must switch to the new one.
func (s *Server) handleRotateAPIToken(w http.ResponseWriter, r *http.Request) {
	// A browser session must not be able to mint itself the master token: the token bypasses
	// the current-password check and the restrictions on external Web clients.
	if s.isExternalWebRequest(r) {
		writeError(w, http.StatusForbidden, "API 令牌只能在服务器上通过命令行轮换：hs-prx web token --rotate")
		return
	}
	tok := config.RandomSecret(16)
	if _, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.API.Token = tok
		return nil
	}, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.revokeTokenSessions()
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "token_protected": true})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.statusWithListen())
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.Redacted())
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	// This endpoint replaces the whole configuration: reject empty, null, array, or partial
	// payloads so truncated JSON can never wipe existing nodes and endpoints.
	var raw json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := config.ValidateFullConfigJSON(raw); err != nil {
		writeError(w, http.StatusBadRequest, "PUT /api/config "+err.Error()+"（局部修改请使用对应子资源的 PATCH 接口）")
		return
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	explicitAPIListen := false
	if apiRaw, ok := fields["api"]; ok {
		var apiFields map[string]json.RawMessage
		if json.Unmarshal(apiRaw, &apiFields) == nil {
			if listenRaw, hasListen := apiFields["listen"]; hasListen {
				var sListen string
				if json.Unmarshal(listenRaw, &sListen) == nil && strings.TrimSpace(sListen) != "" {
					explicitAPIListen = true
				}
			}
		}
	}
	next, err := config.DecodeConfigBytes(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON: %v", err))
		return
	}
	if !explicitAPIListen {
		// DecodeConfigBytes seeds DefaultConfig().API.Listen; clear it so omitted api.listen preserves c.API.Listen.
		next.API.Listen = ""
	}
	isExtWeb := s.isExternalWebRequest(r)
	prevWebUI := false
	// A plaintext web_password in the body sets a new password; it is hashed here and never
	// stored. A client-supplied web_password_hash is always ignored: GET /api/config redacts
	// the hash, so the stored one is carried over unless a new plaintext password is given.
	newWebHash := ""
	if next.API.WebPassword != "" {
		if isExtWeb {
			// Browser sessions must prove the current password via PUT /api/auth/credentials.
			writeError(w, http.StatusBadRequest, "请通过「修改账号密码」（需验证当前密码）修改 Web 登录密码")
			return
		}
		if err := config.CheckNewPassword(next.API.WebPassword); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h, err := config.HashPassword(next.API.WebPassword)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		newWebHash = h
	}
	next.API.WebPassword = ""
	if next.API.PublicHosts != nil {
		cleaned := make([]string, 0, len(next.API.PublicHosts))
		for _, raw := range next.API.PublicHosts {
			h, err := config.CleanPublicHost(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			cleaned = append(cleaned, h)
		}
		next.API.PublicHosts = cleaned
	}
	credsChanged, tokenChanged := false, false
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		prevWebUI = c.API.IsWebUIEnabled()
		// Preserve redacted secrets and immutable binary path override when omitted.
		if next.API.Token == "" || isExtWeb {
			// Browser sessions can never set the master token (it would let them skip the
			// current-password check and the external-client restrictions).
			next.API.Token = c.API.Token
		}
		tokenChanged = strings.TrimSpace(next.API.Token) != strings.TrimSpace(c.API.Token)
		next.API.WebPasswordHash = c.API.WebPasswordHash
		if newWebHash != "" {
			next.API.WebPasswordHash = newWebHash
		}
		if (next.API.WebUsername == "" && c.API.WebUsername != "") || isExtWeb {
			// Browser sessions keep the account name; renaming goes through PUT /api/auth/credentials.
			next.API.WebUsername = c.API.WebUsername
		}
		next.API.WebUsername = strings.TrimSpace(next.API.WebUsername)
		if newWebHash != "" && next.API.WebUsername == "" {
			return errors.New("设置 Web 登录密码时必须同时提供用户名")
		}
		if next.API.WebUsername != c.API.WebUsername {
			if err := config.CheckWebUsername(next.API.WebUsername); err != nil {
				return err
			}
		}
		credsChanged = newWebHash != "" || next.API.WebUsername != c.API.WebUsername
		// public_hosts omitted (null) keeps the declared hosts; send [] to clear them.
		if next.API.PublicHosts == nil {
			next.API.PublicHosts = c.API.PublicHosts
		}
		if next.API.Listen == "" {
			next.API.Listen = c.API.Listen
		}
		if next.API.WebUIEnabled == nil && !next.API.WebUIDisabled {
			next.API.WebUIEnabled = c.API.WebUIEnabled
			next.API.WebUIDisabled = c.API.WebUIDisabled
		}
		if isExtWeb {
			// External Web clients cannot mutate host-local desktop chrome or OS notification settings.
			next.Desktop = c.Desktop
			next.Alerts.DesktopNotify = c.Alerts.DesktopNotify
			next.Alerts.CriticalPopup = c.Alerts.CriticalPopup
			next.Alerts.NotifyEvents = c.Alerts.NotifyEvents
		}
		// Never allow clearing all auth credentials while the live server socket is bound non-loopback.
		if s.addr != "" && !isLoopbackAddr(s.addr) && !next.API.HasAuth() {
			return errors.New("cannot clear all API auth credentials while live API server listens on non-loopback address")
		}
		next.Updates.CoreBinaryPath = c.Updates.CoreBinaryPath

		prevNodes := make(map[string]config.Node, len(c.Nodes))
		for _, n := range c.Nodes {
			prevNodes[n.ID] = n
		}
		for i := range next.Nodes {
			if next.Nodes[i].Password == "" {
				if prev, ok := prevNodes[next.Nodes[i].ID]; ok {
					next.Nodes[i].Password = prev.Password
				}
			}
		}
		prevEPs := make(map[string]config.Endpoint, len(c.Endpoints))
		for _, ep := range c.Endpoints {
			prevEPs[ep.ID] = ep
		}
		for i := range next.Endpoints {
			if next.Endpoints[i].Auth.Enabled && next.Endpoints[i].Auth.Password == "" {
				if prev, ok := prevEPs[next.Endpoints[i].ID]; ok {
					next.Endpoints[i].Auth.Password = prev.Auth.Password
				}
			}
		}
		*c = next
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if credsChanged || (prevWebUI && !saved.API.IsWebUIEnabled()) {
		s.revokeWebSessions()
	}
	if tokenChanged {
		s.revokeTokenSessions()
	}
	writeJSON(w, http.StatusOK, saved.Redacted())
}

func (s *Server) handleExportConfig(w http.ResponseWriter, r *http.Request) {
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope == "" {
		scope = config.BackupScopeAll
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}

	cfg := s.engine.Config()
	ts := time.Now().Format("20060102-150405")

	switch scope {
	case config.BackupScopeAll:
		if format != "json" {
			writeError(w, http.StatusBadRequest, "全部配置导出仅支持 json 格式")
			return
		}
		env := config.ExportFullBackup(cfg, app.Version)
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"hs-prx-backup-%s.json\"", ts))
		writeJSON(w, http.StatusOK, env)
	case config.BackupScopeNodes:
		switch format {
		case "json":
			env := config.ExportNodesBackup(cfg, app.Version)
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"hs-prx-nodes-%s.json\"", ts))
			writeJSON(w, http.StatusOK, env)
		case "uris", "uri", "txt":
			writeJSON(w, http.StatusOK, map[string]any{
				"scope":  config.BackupScopeNodes,
				"format": "uris",
				"count":  len(cfg.Nodes),
				"uris":   config.ExportNodesURIs(cfg),
			})
		default:
			writeError(w, http.StatusBadRequest, fmt.Sprintf("不支持的节点导出格式 %q（支持 json 或 uris）", format))
		}
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("不支持的导出范围 %q（支持 all 或 nodes）", scope))
	}
}

func (s *Server) handleImportConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope string          `json:"scope"`
		Mode  string          `json:"mode"`
		Raw   string          `json:"raw"`
		Data  json.RawMessage `json:"data"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var payload []byte
	if strings.TrimSpace(req.Raw) != "" {
		payload = []byte(req.Raw)
	} else if len(req.Data) > 0 && strings.TrimSpace(string(req.Data)) != "null" {
		payload = req.Data
	}
	if len(payload) == 0 {
		writeError(w, http.StatusBadRequest, "导入内容不能为空")
		return
	}

	isExtWeb := s.isExternalWebRequest(r)
	var summary config.ImportSummary
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		next, sum, applyErr := config.ApplyBackupImport(*c, req.Scope, req.Mode, payload, isExtWeb)
		if applyErr != nil {
			return applyErr
		}
		summary = sum
		*c = next
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"config":  saved.Redacted(),
	})
}

func (s *Server) handlePutLanguage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Language string `json:"language"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Language != "zh" && req.Language != "en" {
		writeError(w, http.StatusBadRequest, "语言仅支持 zh 或 en")
		return
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Language = req.Language
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"language": req.Language})
}

func (s *Server) handleGetDesktop(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.Desktop)
}

func (s *Server) handlePutDesktop(w http.ResponseWriter, r *http.Request) {
	if s.isExternalWebRequest(r) {
		writeError(w, http.StatusForbidden, "Web 管理界面不支持修改桌面窗口与状态栏设置，请在桌面客户端中操作")
		return
	}
	var req struct {
		PopoverMode        *bool    `json:"popover_mode"`
		HideDockIcon       *bool    `json:"hide_dock_icon"`
		HideMenuBarIcon    *bool    `json:"hide_menu_bar_icon"`
		HideStatusBar      *bool    `json:"hide_status_bar"`
		PopoverShowSwitch  *bool    `json:"popover_show_switch"`
		PopoverShowRouting *bool    `json:"popover_show_routing"`
		PopoverUsageDays   *int     `json:"popover_usage_days"`
		PopoverOrder       []string `json:"popover_order"`
		PopoverHidden      []string `json:"popover_hidden"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.Desktop
		if req.PopoverMode != nil {
			next.PopoverMode = *req.PopoverMode
		}
		if req.HideDockIcon != nil {
			next.HideDockIcon = *req.HideDockIcon
		}
		if req.HideMenuBarIcon != nil {
			next.HideMenuBarIcon = *req.HideMenuBarIcon
		}
		if req.HideStatusBar != nil {
			next.HideStatusBar = *req.HideStatusBar
		}
		if req.PopoverShowSwitch != nil {
			v := *req.PopoverShowSwitch
			next.PopoverShowSwitch = &v
		}
		if req.PopoverShowRouting != nil {
			v := *req.PopoverShowRouting
			next.PopoverShowRouting = &v
		}
		if req.PopoverUsageDays != nil {
			next.PopoverUsageDays = *req.PopoverUsageDays
		}
		if req.PopoverOrder != nil {
			next.PopoverOrder = req.PopoverOrder
		}
		if req.PopoverHidden != nil {
			next.PopoverHidden = req.PopoverHidden
		}
		c.Desktop = next
		return nil
	}, func(_, _ config.Config) bool { return false })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, saved.Desktop)
}

func (s *Server) handleDesktopPowerNetwork(w http.ResponseWriter, r *http.Request) {
	if s.isExternalWebRequest(r) {
		writeError(w, http.StatusForbidden, "仅本地桌面客户端可上报电源与网络状态事件")
		return
	}
	var req struct {
		Event string `json:"event"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch strings.TrimSpace(req.Event) {
	case "sleep":
		s.engine.HandleSystemSleep()
	case "wake":
		s.engine.HandleSystemWake()
	case "network_online":
		s.engine.HandleNetworkPathChanged(true)
	case "network_offline":
		s.engine.HandleNetworkPathChanged(false)
	default:
		writeError(w, http.StatusBadRequest, "不支持的事件类型")
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Monitor().NetworkState())
}

func (s *Server) handleListCountries(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, geoip.CountryCatalog())
}

type groupView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Strategy    string   `json:"strategy"`
	IsDefault   bool     `json:"is_default"`
	NodeIDs     []string `json:"node_ids"`
	EndpointIDs []string `json:"endpoint_ids"`
}

func buildGroupViews(cfg config.Config) []groupView {
	defID := cfg.DefaultGroupID()
	out := make([]groupView, 0, len(cfg.Groups))
	for _, g := range cfg.Groups {
		epIDs := make([]string, 0)
		for _, ep := range cfg.Endpoints {
			if ep.GroupID == g.ID {
				epIDs = append(epIDs, ep.ID)
			}
		}
		strategy := g.Strategy
		if strategy == "" {
			strategy = config.GroupStrategyOrder
		}
		out = append(out, groupView{
			ID:          g.ID,
			Name:        g.Name,
			Strategy:    strategy,
			IsDefault:   g.ID == defID,
			NodeIDs:     cfg.GroupNodeIDs(g.ID),
			EndpointIDs: epIDs,
		})
	}
	return out
}

func effectiveQueuesChanged(a, b config.Config) bool {
	enabledA := map[string][]string{}
	for _, ep := range a.Endpoints {
		if ep.Enabled {
			enabledA[ep.ID] = a.EffectiveEndpointNodeIDs(ep)
		}
	}
	enabledB := map[string][]string{}
	for _, ep := range b.Endpoints {
		if ep.Enabled {
			enabledB[ep.ID] = b.EffectiveEndpointNodeIDs(ep)
		}
	}
	if len(enabledA) != len(enabledB) {
		return true
	}
	for id, qa := range enabledA {
		qb, ok := enabledB[id]
		if !ok || len(qa) != len(qb) {
			return true
		}
		for i := range qa {
			if qa[i] != qb[i] {
				return true
			}
		}
	}
	return false
}

func applyGroupMembership(c *config.Config, groupID string, requestedNodeIDs []string) error {
	nodeByID := make(map[string]config.Node, len(c.Nodes))
	for _, n := range c.Nodes {
		nodeByID[n.ID] = n
	}
	seen := make(map[string]struct{}, len(requestedNodeIDs))
	orderedMembers := make([]config.Node, 0, len(requestedNodeIDs))
	for _, rawID := range requestedNodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" {
			continue
		}
		if _, dup := seen[nid]; dup {
			continue
		}
		n, ok := nodeByID[nid]
		if !ok {
			return fmt.Errorf("未找到节点 %q", nid)
		}
		seen[nid] = struct{}{}
		n.GroupID = groupID
		orderedMembers = append(orderedMembers, n)
	}

	// Preserve relative order of all nodes outside this group; place the group's ordered
	// members cleanly at the position where the group previously appeared (or at end).
	fallbackGroupID := ""
	if groupID != config.DefaultGroupID {
		// Leaving n.GroupID = "" lets Normalize() create or reuse grp-default cleanly.
		fallbackGroupID = ""
	} else {
		for _, g := range c.Groups {
			if g.ID != groupID {
				fallbackGroupID = g.ID
				break
			}
		}
	}
	insertIdx := -1
	others := make([]config.Node, 0, len(c.Nodes))
	for _, n := range c.Nodes {
		if _, inNew := seen[n.ID]; inNew {
			if insertIdx < 0 && n.GroupID == groupID {
				insertIdx = len(others)
			}
			continue
		}
		if n.GroupID == groupID {
			if insertIdx < 0 {
				insertIdx = len(others)
			}
			if groupID != config.DefaultGroupID || fallbackGroupID != "" {
				n.GroupID = fallbackGroupID
			}
		}
		others = append(others, n)
	}
	if insertIdx < 0 || insertIdx > len(others) {
		insertIdx = len(others)
	}
	rebuilt := make([]config.Node, 0, len(others)+len(orderedMembers))
	rebuilt = append(rebuilt, others[:insertIdx]...)
	rebuilt = append(rebuilt, orderedMembers...)
	rebuilt = append(rebuilt, others[insertIdx:]...)
	c.Nodes = rebuilt
	return nil
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, buildGroupViews(s.engine.Config()))
}

func (s *Server) handleAddGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Strategy string   `json:"strategy,omitempty"`
		NodeIDs  []string `json:"node_ids,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "分组名称不能为空")
		return
	}
	grpID := strings.TrimSpace(req.ID)
	if grpID == "" {
		grpID = config.NewID("grp")
	}
	strategy := strings.ToLower(strings.TrimSpace(req.Strategy))
	if strategy == "" {
		strategy = config.GroupStrategyOrder
	}

	mutate := func(c *config.Config) error {
		c.Groups = append(c.Groups, config.NodeGroup{ID: grpID, Name: name, Strategy: strategy})
		if len(req.NodeIDs) > 0 {
			return applyGroupMembership(c, grpID, req.NodeIDs)
		}
		return nil
	}

	saved, err := s.engine.UpdateConfigSmart(r.Context(), mutate, effectiveQueuesChanged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, gv := range buildGroupViews(saved) {
		if gv.ID == grpID {
			writeJSON(w, http.StatusCreated, gv)
			return
		}
	}
	writeJSON(w, http.StatusCreated, groupView{ID: grpID, Name: name, Strategy: strategy, NodeIDs: []string{}, EndpointIDs: []string{}})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name     *string   `json:"name,omitempty"`
		Strategy *string   `json:"strategy,omitempty"`
		NodeIDs  *[]string `json:"node_ids,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	mutate := func(c *config.Config) error {
		idx := -1
		for i, g := range c.Groups {
			if g.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("未找到节点分组 %q", id)
		}
		if req.Name != nil {
			nextName := strings.TrimSpace(*req.Name)
			if nextName == "" {
				return errors.New("分组名称不能为空")
			}
			c.Groups[idx].Name = nextName
		}
		if req.Strategy != nil {
			st := strings.ToLower(strings.TrimSpace(*req.Strategy))
			if st == "" {
				st = config.GroupStrategyOrder
			}
			c.Groups[idx].Strategy = st
		}
		if req.NodeIDs != nil {
			if err := applyGroupMembership(c, id, *req.NodeIDs); err != nil {
				return err
			}
		}
		return nil
	}

	saved, err := s.engine.UpdateConfigSmart(r.Context(), mutate, effectiveQueuesChanged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, gv := range buildGroupViews(saved) {
		if gv.ID == id {
			writeJSON(w, http.StatusOK, gv)
			return
		}
	}
	writeError(w, http.StatusNotFound, "group not found")
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var migratedEndpoints []string
	var fallbackGroupID string
	_, err := s.engine.UpdateConfigSmart(r.Context(), func(c *config.Config) error {
		idx := -1
		for i, g := range c.Groups {
			if g.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("未找到节点分组 %q", id)
		}
		if id == c.DefaultGroupID() || id == config.DefaultGroupID || len(c.Groups) <= 1 {
			return errors.New("默认分组不可删除（可重命名或编辑组内节点）")
		}
		c.Groups = append(c.Groups[:idx], c.Groups[idx+1:]...)
		fallbackGroupID = c.DefaultGroupID()
		for i := range c.Nodes {
			if c.Nodes[i].GroupID == id {
				c.Nodes[i].GroupID = fallbackGroupID
			}
		}
		for i := range c.Endpoints {
			if c.Endpoints[i].GroupID == id {
				c.Endpoints[i].GroupID = fallbackGroupID
				c.Endpoints[i].NodeIDs = []string{}
				migratedEndpoints = append(migratedEndpoints, c.Endpoints[i].ID)
			}
		}
		return nil
	}, effectiveQueuesChanged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":            id,
		"fallback_group_id":  fallbackGroupID,
		"migrated_endpoints": migratedEndpoints,
	})
}

func (s *Server) handleReorderGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GroupIDs []string `json:"group_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.GroupIDs) == 0 {
		writeError(w, http.StatusBadRequest, "group_ids 不能为空")
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if len(req.GroupIDs) != len(c.Groups) {
			return fmt.Errorf("分组排序列表长度不匹配（收到 %d，当前共 %d 个分组）", len(req.GroupIDs), len(c.Groups))
		}
		byID := make(map[string]config.NodeGroup, len(c.Groups))
		for _, g := range c.Groups {
			byID[g.ID] = g
		}
		seen := make(map[string]struct{}, len(req.GroupIDs))
		reordered := make([]config.NodeGroup, 0, len(c.Groups))
		for _, gid := range req.GroupIDs {
			if _, dup := seen[gid]; dup {
				return fmt.Errorf("分组排序列表包含重复 ID：%q", gid)
			}
			g, ok := byID[gid]
			if !ok {
				return fmt.Errorf("未找到节点分组 %q", gid)
			}
			seen[gid] = struct{}{}
			reordered = append(reordered, g)
		}
		c.Groups = reordered
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := make([]string, 0, len(saved.Groups))
	for _, g := range saved.Groups {
		ids = append(ids, g.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"group_ids": ids})
}

func (s *Server) handleReorderNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeIDs []string `json:"node_ids,omitempty"`
		Nodes   []struct {
			ID      string  `json:"id"`
			GroupID *string `json:"group_id,omitempty"`
		} `json:"nodes,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	type itemSpec struct {
		id         string
		hasGroupID bool
		groupID    string
	}
	var specs []itemSpec
	if len(req.Nodes) > 0 {
		specs = make([]itemSpec, 0, len(req.Nodes))
		for _, item := range req.Nodes {
			sp := itemSpec{id: strings.TrimSpace(item.ID)}
			if item.GroupID != nil {
				sp.hasGroupID = true
				sp.groupID = strings.TrimSpace(*item.GroupID)
			}
			specs = append(specs, sp)
		}
	} else if len(req.NodeIDs) > 0 {
		specs = make([]itemSpec, 0, len(req.NodeIDs))
		for _, id := range req.NodeIDs {
			specs = append(specs, itemSpec{id: strings.TrimSpace(id)})
		}
	} else {
		writeError(w, http.StatusBadRequest, "nodes 或 node_ids 不能为空")
		return
	}

	mutate := func(c *config.Config) error {
		if len(specs) != len(c.Nodes) {
			return fmt.Errorf("节点排序列表长度不匹配（收到 %d，当前共 %d 个节点）", len(specs), len(c.Nodes))
		}
		byID := make(map[string]config.Node, len(c.Nodes))
		for _, n := range c.Nodes {
			byID[n.ID] = n
		}
		seen := make(map[string]struct{}, len(specs))
		reordered := make([]config.Node, 0, len(c.Nodes))
		for _, sp := range specs {
			if _, dup := seen[sp.id]; dup {
				return fmt.Errorf("节点排序列表包含重复 ID：%q", sp.id)
			}
			n, ok := byID[sp.id]
			if !ok {
				return fmt.Errorf("未找到节点 %q", sp.id)
			}
			if sp.hasGroupID {
				n.GroupID = sp.groupID
			}
			seen[sp.id] = struct{}{}
			reordered = append(reordered, n)
		}
		c.Nodes = reordered
		return nil
	}

	saved, err := s.engine.UpdateConfigSmart(r.Context(), mutate, effectiveQueuesChanged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := make([]string, 0, len(saved.Nodes))
	for _, n := range saved.Nodes {
		ids = append(ids, n.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"node_ids": ids})
}

func (s *Server) handleSetNodeCountry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		CountryCode string `json:"country_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	raw := strings.TrimSpace(req.CountryCode)
	norm := ""
	if raw != "" {
		norm = geoip.NormalizeCountryCode(raw)
		if norm == "" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("无效的国家代码 %q（请填写 2 位 ISO 国家代码，例如 US、HK、JP）", raw))
			return
		}
	}

	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		for i := range c.Nodes {
			if c.Nodes[i].ID == id {
				c.Nodes[i].CountryCode = norm
				return nil
			}
		}
		return fmt.Errorf("未找到节点 %q", id)
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if norm == "" {
		s.engine.Monitor().RefreshGeoForNode(id)
	}

	resp := map[string]any{
		"id":           id,
		"country_code": norm,
		"country_name": "",
		"country_flag": "",
		"geo_source":   "",
	}
	if info, ok := geoip.ManualInfo(norm); ok {
		resp["country_name"] = info.CountryName
		resp["country_flag"] = info.Flag
		resp["geo_source"] = info.Source
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Status().Nodes)
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		config.Node
		EnabledPtr     *bool  `json:"enabled"`
		BindEndpointID string `json:"bind_endpoint_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	node := req.Node
	if node.ID == "" {
		node.ID = config.NewID("node")
	}
	if req.EnabledPtr != nil {
		node.Enabled = *req.EnabledPtr
	} else {
		node.Enabled = true
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if req.BindEndpointID != "" {
			found := false
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == req.BindEndpointID {
					if err := c.BindGroupConflict(c.Endpoints[i], node.GroupID); err != nil {
						return err
					}
					if c.Endpoints[i].GroupID != "" {
						if node.GroupID == "" {
							node.GroupID = c.Endpoints[i].GroupID
						}
					} else {
						c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, node.ID)
					}
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("bind_endpoint_id %q not found", req.BindEndpointID)
			}
		}
		c.Nodes = append(c.Nodes, node)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	node.Password = ""
	writeJSON(w, http.StatusCreated, node)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		config.Node
		GroupIDPtr     *string `json:"group_id"`
		CountryCodePtr *string `json:"country_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var updated config.Node
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		for i := range c.Nodes {
			if c.Nodes[i].ID == id {
				node := req.Node
				node.ID = id
				if node.Password == "" {
					node.Password = c.Nodes[i].Password
				}
				if req.GroupIDPtr != nil {
					node.GroupID = *req.GroupIDPtr
				} else {
					node.GroupID = c.Nodes[i].GroupID
				}
				if req.CountryCodePtr != nil {
					node.CountryCode = *req.CountryCodePtr
				} else {
					node.CountryCode = c.Nodes[i].CountryCode
				}
				c.Nodes[i] = node
				updated = node
				return nil
			}
		}
		return fmt.Errorf("node %q not found", id)
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated.Password = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		idx := -1
		for i, n := range c.Nodes {
			if n.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("node %q not found", id)
		}
		c.Nodes = append(c.Nodes[:idx], c.Nodes[idx+1:]...)
		for i := range c.Endpoints {
			filtered := make([]string, 0, len(c.Endpoints[i].NodeIDs))
			for _, nid := range c.Endpoints[i].NodeIDs {
				if nid != id {
					filtered = append(filtered, nid)
				}
			}
			c.Endpoints[i].NodeIDs = filtered
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func dedupeTrimmedIDs(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, s := range raw {
		id := strings.TrimSpace(s)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *Server) handleBatchDeleteNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeIDs []string `json:"node_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := dedupeTrimmedIDs(req.NodeIDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "请先选择要删除的节点")
		return
	}
	delSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		delSet[id] = struct{}{}
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		existing := make(map[string]struct{}, len(c.Nodes))
		for _, n := range c.Nodes {
			existing[n.ID] = struct{}{}
		}
		for _, id := range ids {
			if _, ok := existing[id]; !ok {
				return fmt.Errorf("未找到节点 %q", id)
			}
		}
		remaining := make([]config.Node, 0, len(c.Nodes)-len(ids))
		for _, n := range c.Nodes {
			if _, remove := delSet[n.ID]; !remove {
				remaining = append(remaining, n)
			}
		}
		c.Nodes = remaining
		for i := range c.Endpoints {
			filtered := make([]string, 0, len(c.Endpoints[i].NodeIDs))
			for _, nid := range c.Endpoints[i].NodeIDs {
				if _, remove := delSet[nid]; !remove {
					filtered = append(filtered, nid)
				}
			}
			c.Endpoints[i].NodeIDs = filtered
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": ids,
		"count":   len(ids),
	})
}

func (s *Server) handleBatchMoveNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeIDs []string `json:"node_ids"`
		GroupID string   `json:"group_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := dedupeTrimmedIDs(req.NodeIDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "请先选择要移动的节点")
		return
	}
	targetGroupID := strings.TrimSpace(req.GroupID)
	moveSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		moveSet[id] = struct{}{}
	}
	var targetGroupName string
	mutate := func(c *config.Config) error {
		if targetGroupID == "" {
			targetGroupID = c.DefaultGroupID()
		}
		grp, ok := c.FindGroup(targetGroupID)
		if !ok {
			return fmt.Errorf("未找到分组 %q", targetGroupID)
		}
		targetGroupName = grp.Name
		existing := make(map[string]struct{}, len(c.Nodes))
		for _, n := range c.Nodes {
			existing[n.ID] = struct{}{}
		}
		for _, id := range ids {
			if _, ok := existing[id]; !ok {
				return fmt.Errorf("未找到节点 %q", id)
			}
		}
		for i := range c.Nodes {
			if _, ok := moveSet[c.Nodes[i].ID]; ok {
				c.Nodes[i].GroupID = targetGroupID
			}
		}
		return nil
	}
	_, err := s.engine.UpdateConfigSmart(r.Context(), mutate, effectiveQueuesChanged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"moved":      ids,
		"count":      len(ids),
		"group_id":   targetGroupID,
		"group_name": targetGroupName,
	})
}

func (s *Server) handleNodeURI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.engine.Config().FindNode(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"id":  n.ID,
		"uri": config.FormatAnyTLSURI(n),
	})
}

func (s *Server) handleImportNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input          string `json:"input"`
		URL            string `json:"url"`
		GroupID        string `json:"group_id"`
		BindEndpointID string `json:"bind_endpoint_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var parsed []config.Node
	var err error
	subURL := strings.TrimSpace(req.URL)
	if subURL == "" {
		trimmed := strings.TrimSpace(req.Input)
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			subURL = trimmed
		}
	}
	if subURL != "" {
		if err := validateSubscriptionURL(subURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		client := &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many redirects")
				}
				return validateSubscriptionURL(req.URL.String())
			},
		}
		parsed, err = config.FetchSubscription(r.Context(), subURL, client)
	} else {
		parsed, err = config.ParseNodesInput(req.Input)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	groupID := strings.TrimSpace(req.GroupID)
	_, err = s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if groupID != "" {
			for i := range parsed {
				parsed[i].GroupID = groupID
			}
		}
		if req.BindEndpointID != "" {
			found := false
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == req.BindEndpointID {
					if err := c.BindGroupConflict(c.Endpoints[i], groupID); err != nil {
						return err
					}
					if c.Endpoints[i].GroupID != "" {
						if groupID == "" {
							for j := range parsed {
								parsed[j].GroupID = c.Endpoints[i].GroupID
							}
						}
					} else {
						for _, n := range parsed {
							c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, n.ID)
						}
					}
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("bind_endpoint_id %q not found", req.BindEndpointID)
			}
		}
		c.Nodes = append(c.Nodes, parsed...)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	out := make([]config.Node, len(parsed))
	for i, n := range parsed {
		n.Password = ""
		out[i] = n
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"count": len(out),
		"nodes": out,
	})
}

func validateSubscriptionURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return errors.New("invalid subscription URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("subscription URL must use http:// or https://")
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errors.New("subscription URL cannot target link-local/metadata addresses")
		}
	}
	return nil
}

func (s *Server) handleProbeNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeID  string   `json:"node_id"`
		NodeIDs []string `json:"node_ids"`
		Mode    string   `json:"mode"`
		Async   bool     `json:"async"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	mode, err := health.NormalizeProbeMode(req.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.NodeID != "" {
		st, err := s.engine.ProbeNodeWithMode(req.NodeID, mode)
		res := map[string]any{"status": st, "mode": mode}
		if err != nil {
			switch mode {
			case health.ProbeModeTCP:
				if st.TCPPingError != "" {
					res["error"] = st.TCPPingError
				} else {
					res["error"] = err.Error()
				}
			case health.ProbeModeSpeed:
				if st.SpeedError != "" {
					res["error"] = st.SpeedError
				} else {
					res["error"] = err.Error()
				}
			default:
				if st.LastError != "" {
					res["error"] = st.LastError
				} else {
					res["error"] = err.Error()
				}
			}
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	targetIDs := dedupeTrimmedIDs(req.NodeIDs)
	if req.Async {
		go func() {
			s.engine.ProbeNodesWithMode(targetIDs, mode)
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{
			"started": true,
			"mode":    mode,
			"count":   len(targetIDs),
		})
		return
	}
	all := s.engine.ProbeNodesWithMode(targetIDs, mode)
	writeJSON(w, http.StatusOK, map[string]any{"nodes": all, "mode": mode})
}

func (s *Server) handleCancelProbe(w http.ResponseWriter, r *http.Request) {
	s.engine.CancelActiveProbe()
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

func (s *Server) handleGetStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Stats().Report())
}

func (s *Server) handleResetStats(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.Stats().Reset(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.engine.NotifyChange()
	writeJSON(w, http.StatusOK, map[string]any{"reset": true})
}

func (s *Server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Status().Endpoints)
}

func (s *Server) handleAddEndpoint(w http.ResponseWriter, r *http.Request) {
	var ep config.Endpoint
	if err := decodeJSON(r, &ep); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ep.ID == "" {
		ep.ID = config.NewID("ep")
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Endpoints = append(c.Endpoints, ep)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if persisted, ok := saved.FindEndpoint(ep.ID); ok {
		ep = persisted
	}
	ep.Auth.Password = ""
	writeJSON(w, http.StatusCreated, ep)
}

func (s *Server) handleReorderEndpoints(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndpointIDs []string `json:"endpoint_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.EndpointIDs) == 0 {
		writeError(w, http.StatusBadRequest, "endpoint_ids 不能为空")
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if len(req.EndpointIDs) != len(c.Endpoints) {
			return fmt.Errorf("端口排序列表长度不匹配（收到 %d，当前共 %d 个端口）", len(req.EndpointIDs), len(c.Endpoints))
		}
		byID := make(map[string]config.Endpoint, len(c.Endpoints))
		for _, ep := range c.Endpoints {
			byID[ep.ID] = ep
		}
		seen := make(map[string]struct{}, len(req.EndpointIDs))
		reordered := make([]config.Endpoint, 0, len(c.Endpoints))
		for _, id := range req.EndpointIDs {
			if _, dup := seen[id]; dup {
				return fmt.Errorf("端口排序列表包含重复 ID：%q", id)
			}
			ep, ok := byID[id]
			if !ok {
				return fmt.Errorf("未找到代理端口 %q", id)
			}
			seen[id] = struct{}{}
			reordered = append(reordered, ep)
		}
		c.Endpoints = reordered
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := make([]string, 0, len(saved.Endpoints))
	for _, ep := range saved.Endpoints {
		ids = append(ids, ep.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoint_ids": ids})
}

func (s *Server) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req config.Endpoint
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var updated config.Endpoint
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		for i := range c.Endpoints {
			if c.Endpoints[i].ID == id {
				req.ID = id
				if !req.Auth.Enabled {
					req.Auth.Password = ""
				} else if req.Auth.Password == "" && c.Endpoints[i].Auth.Enabled {
					req.Auth.Password = c.Endpoints[i].Auth.Password
				}
				c.Endpoints[i] = req
				updated = req
				return nil
			}
		}
		return fmt.Errorf("endpoint %q not found", id)
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if persisted, ok := saved.FindEndpoint(id); ok {
		updated = persisted
	}
	updated.Auth.Password = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		idx := -1
		for i, ep := range c.Endpoints {
			if ep.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("endpoint %q not found", id)
		}
		c.Endpoints = append(c.Endpoints[:idx], c.Endpoints[idx+1:]...)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleBatchDeleteEndpoints(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndpointIDs []string `json:"endpoint_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := dedupeTrimmedIDs(req.EndpointIDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "请先选择要删除的代理端口")
		return
	}
	delSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		delSet[id] = struct{}{}
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		existing := make(map[string]struct{}, len(c.Endpoints))
		for _, ep := range c.Endpoints {
			existing[ep.ID] = struct{}{}
		}
		for _, id := range ids {
			if _, ok := existing[id]; !ok {
				return fmt.Errorf("未找到代理端口 %q", id)
			}
		}
		remaining := make([]config.Endpoint, 0, len(c.Endpoints)-len(ids))
		for _, ep := range c.Endpoints {
			if _, remove := delSet[ep.ID]; !remove {
				remaining = append(remaining, ep)
			}
		}
		c.Endpoints = remaining
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": ids,
		"count":   len(ids),
	})
}

func (s *Server) handleBatchBindEndpointsGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndpointIDs []string `json:"endpoint_ids"`
		GroupID     string   `json:"group_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := dedupeTrimmedIDs(req.EndpointIDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "请先选择要配置的代理端口")
		return
	}
	targetGroupID := strings.TrimSpace(req.GroupID)
	epSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		epSet[id] = struct{}{}
	}
	var targetGroupName string
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		if targetGroupID == "" {
			return errors.New("请选择要绑定的目标分组")
		}
		grp, ok := c.FindGroup(targetGroupID)
		if !ok {
			return fmt.Errorf("未找到分组 %q", targetGroupID)
		}
		targetGroupName = grp.Name
		existing := make(map[string]struct{}, len(c.Endpoints))
		for _, ep := range c.Endpoints {
			existing[ep.ID] = struct{}{}
		}
		for _, id := range ids {
			if _, ok := existing[id]; !ok {
				return fmt.Errorf("未找到代理端口 %q", id)
			}
		}
		for i := range c.Endpoints {
			if _, ok := epSet[c.Endpoints[i].ID]; !ok {
				continue
			}
			c.Endpoints[i].GroupID = targetGroupID
			c.Endpoints[i].NodeIDs = nil
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":    ids,
		"count":      len(ids),
		"group_id":   targetGroupID,
		"group_name": targetGroupName,
	})
}

func (s *Server) handleSelectEndpointNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		NodeID string `json:"node_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.engine.Monitor().ManualSelect(r.Context(), id, req.NodeID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"endpoint_id": id, "active_node_id": req.NodeID})
}

func parseExpectedRevision(r *http.Request) (uint64, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("X-Config-Revision"))
	}
	if raw == "" || raw == "*" {
		return 0, nil
	}
	raw = strings.TrimPrefix(raw, "W/")
	raw = strings.Trim(raw, `"`)
	rev, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || rev == 0 {
		return 0, errors.New("无效的 If-Match / X-Config-Revision 版本号")
	}
	return rev, nil
}

func setConfigRevisionHeaderValue(w http.ResponseWriter, rev uint64) {
	revStr := strconv.FormatUint(rev, 10)
	w.Header().Set("X-Config-Revision", revStr)
	w.Header().Set("ETag", `"`+revStr+`"`)
}

func writeConfigUpdateError(w http.ResponseWriter, err error) {
	var conflict *app.ConfigConflictError
	if errors.As(err, &conflict) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":            conflict.Error(),
			"current_revision": conflict.Current,
		})
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) handleGetRouting(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.Routing)
}

func (s *Server) handlePutRouting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode            *string   `json:"mode"`
		FinalAction     *string   `json:"final_action"`
		BypassPrivate   *bool     `json:"bypass_private"`
		IPv6Mode        *string   `json:"ipv6_mode"`
		BlockAds        *bool     `json:"block_ads"`
		BlockUDP443     *bool     `json:"block_udp_443"`
		BlacklistAction *string   `json:"blacklist_action"`
		Whitelist       *[]string `json:"whitelist"`
		Blacklist       *[]string `json:"blacklist"`
		Block           *[]string `json:"block"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.Routing
		if req.Mode != nil {
			next.Mode = strings.TrimSpace(*req.Mode)
		}
		if req.FinalAction != nil && strings.TrimSpace(*req.FinalAction) != "" {
			next.FinalAction = strings.TrimSpace(*req.FinalAction)
		}
		if req.BypassPrivate != nil {
			next.BypassPrivate = *req.BypassPrivate
		}
		if req.IPv6Mode != nil && strings.TrimSpace(*req.IPv6Mode) != "" {
			next.IPv6Mode = strings.TrimSpace(*req.IPv6Mode)
		}
		if req.BlockAds != nil {
			next.BlockAds = *req.BlockAds
		}
		if req.BlockUDP443 != nil {
			next.BlockUDP443 = *req.BlockUDP443
		}
		if req.BlacklistAction != nil && strings.TrimSpace(*req.BlacklistAction) != "" {
			next.BlacklistAction = strings.TrimSpace(*req.BlacklistAction)
		}
		if req.Whitelist != nil {
			next.Whitelist = append([]string(nil), (*req.Whitelist)...)
		}
		if req.Blacklist != nil {
			next.Blacklist = append([]string(nil), (*req.Blacklist)...)
		}
		if req.Block != nil {
			next.Block = append([]string(nil), (*req.Block)...)
		}
		c.Routing = next
		return nil
	}, func(_, _ config.Config) bool { return true })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, saved.Routing)
}

func (s *Server) handleGetDNS(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.DNS)
}

func (s *Server) handlePutDNS(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RemoteDNS         *string             `json:"remote_dns"`
		RemoteDNSList     *[]string           `json:"remote_dns_list"`
		RemoteStrategy    *string             `json:"remote_strategy"`
		DirectDNS         *string             `json:"direct_dns"`
		DirectDNSList     *[]string           `json:"direct_dns_list"`
		DirectStrategy    *string             `json:"direct_strategy"`
		Strategy          *string             `json:"strategy"`
		SplitMode         *string             `json:"split_mode"`
		HijackDNS         *bool               `json:"hijack_dns"`
		ResolveForIPRules *bool               `json:"resolve_for_ip_rules"`
		CacheCapacity     *int                `json:"cache_capacity"`
		OptimisticCache   *bool               `json:"optimistic_cache"`
		AutoFailover      *bool               `json:"auto_failover"`
		Hosts             *[]config.HostEntry `json:"hosts"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.DNS
		if req.RemoteDNS != nil {
			next.RemoteDNS = strings.TrimSpace(*req.RemoteDNS)
		}
		if req.RemoteDNSList != nil {
			next.RemoteDNSList = append([]string(nil), (*req.RemoteDNSList)...)
		}
		if req.RemoteStrategy != nil {
			next.RemoteStrategy = strings.TrimSpace(*req.RemoteStrategy)
		}
		if req.DirectDNS != nil {
			next.DirectDNS = strings.TrimSpace(*req.DirectDNS)
		}
		if req.DirectDNSList != nil {
			next.DirectDNSList = append([]string(nil), (*req.DirectDNSList)...)
		}
		if req.DirectStrategy != nil {
			next.DirectStrategy = strings.TrimSpace(*req.DirectStrategy)
		}
		if req.Strategy != nil {
			next.Strategy = strings.TrimSpace(*req.Strategy)
		}
		if req.SplitMode != nil {
			next.SplitMode = strings.TrimSpace(*req.SplitMode)
		}
		if req.HijackDNS != nil {
			next.HijackDNS = *req.HijackDNS
		}
		if req.ResolveForIPRules != nil {
			next.ResolveForIPRules = *req.ResolveForIPRules
		}
		if req.CacheCapacity != nil {
			next.CacheCapacity = *req.CacheCapacity
		}
		if req.OptimisticCache != nil {
			next.OptimisticCache = *req.OptimisticCache
		}
		if req.AutoFailover != nil {
			next.AutoFailover = *req.AutoFailover
		}
		if req.Hosts != nil {
			next.Hosts = append([]config.HostEntry(nil), (*req.Hosts)...)
		}
		c.DNS = next
		return nil
	}, func(_, _ config.Config) bool { return true })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, saved.DNS)
}

func (s *Server) handleGetDNSCache(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.DNSCacheStatus())
}

func (s *Server) handleFlushDNSCache(w http.ResponseWriter, r *http.Request) {
	st, err := s.engine.FlushDNSCache(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleQueryDNS(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
		Type   string `json:"type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := s.engine.QueryDNS(r.Context(), req.Domain, req.Type)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleParseDNSHosts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := config.ParseHostsText(req.Text)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": entries, "count": len(entries)})
}

func (s *Server) handleProbeDNS(w http.ResponseWriter, r *http.Request) {
	sum, err := s.engine.ProbeRemoteDNS(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSelectFastestDNS(w http.ResponseWriter, r *http.Request) {
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	sum, rev, err := s.engine.SelectFastestRemoteDNSChecked(r.Context(), expectedRev)
	if err != nil {
		if errors.Is(err, app.ErrDNSConfigChanged) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":            err.Error(),
				"current_revision": rev,
			})
			return
		}
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleProbeDirectDNS(w http.ResponseWriter, r *http.Request) {
	sum, err := s.engine.ProbeDirectDNS(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSelectFastestDirectDNS(w http.ResponseWriter, r *http.Request) {
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	sum, rev, err := s.engine.SelectFastestDirectDNSChecked(r.Context(), expectedRev)
	if err != nil {
		if errors.Is(err, app.ErrDNSConfigChanged) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":            err.Error(),
				"current_revision": rev,
			})
			return
		}
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleGetHealthConfig(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.Health)
}

func (s *Server) handlePutHealthConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IntervalSec      *int    `json:"interval_sec"`
		TimeoutMS        *int    `json:"timeout_ms"`
		FailThreshold    *int    `json:"fail_threshold"`
		RecoverThreshold *int    `json:"recover_threshold"`
		ProbeURL         *string `json:"probe_url"`
		AutoRecover      *bool   `json:"auto_recover"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.Health
		if req.IntervalSec != nil {
			next.IntervalSec = *req.IntervalSec
		}
		if req.TimeoutMS != nil {
			next.TimeoutMS = *req.TimeoutMS
		}
		if req.FailThreshold != nil {
			next.FailThreshold = *req.FailThreshold
		}
		if req.RecoverThreshold != nil {
			next.RecoverThreshold = *req.RecoverThreshold
		}
		if req.ProbeURL != nil {
			next.ProbeURL = strings.TrimSpace(*req.ProbeURL)
		}
		if req.AutoRecover != nil {
			next.AutoRecover = *req.AutoRecover
		}
		c.Health = next
		return nil
	}, func(_, _ config.Config) bool { return false })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, saved.Health)
}

func (s *Server) handleGetAlerts(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, cfg.Alerts)
}

func (s *Server) handlePutAlerts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DesktopNotify *bool                      `json:"desktop_notify"`
		CriticalPopup *bool                      `json:"critical_popup"`
		WebhookURL    *string                    `json:"webhook_url"`
		NotifyEvents  *config.AlertEventSwitches `json:"notify_events"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	isExtWeb := s.isExternalWebRequest(r)
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.Alerts
		if !isExtWeb {
			if req.DesktopNotify != nil {
				next.DesktopNotify = *req.DesktopNotify
			}
			if req.CriticalPopup != nil {
				next.CriticalPopup = *req.CriticalPopup
			}
			if req.NotifyEvents != nil {
				ev := req.NotifyEvents
				if ev.AllDown != nil {
					v := *ev.AllDown
					next.NotifyEvents.AllDown = &v
				}
				if ev.Failover != nil {
					v := *ev.Failover
					next.NotifyEvents.Failover = &v
				}
				if ev.Recovered != nil {
					v := *ev.Recovered
					next.NotifyEvents.Recovered = &v
				}
				if ev.FastestSwitch != nil {
					v := *ev.FastestSwitch
					next.NotifyEvents.FastestSwitch = &v
				}
				if ev.DNSSwitch != nil {
					v := *ev.DNSSwitch
					next.NotifyEvents.DNSSwitch = &v
				}
				if ev.Updates != nil {
					v := *ev.Updates
					next.NotifyEvents.Updates = &v
				}
				if ev.System != nil {
					v := *ev.System
					next.NotifyEvents.System = &v
				}
			}
		}
		if req.WebhookURL != nil {
			next.WebhookURL = strings.TrimSpace(*req.WebhookURL)
		}
		c.Alerts = next
		return nil
	}, func(_, _ config.Config) bool { return false })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, saved.Alerts)
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Critical bool `json:"critical"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	s.authMu.Lock()
	if !s.lastTestAlert.IsZero() && time.Since(s.lastTestAlert) < time.Second {
		s.authMu.Unlock()
		writeError(w, http.StatusTooManyRequests, "测试告警触发过于频繁，请 1 秒后再试")
		return
	}
	s.lastTestAlert = time.Now()
	s.authMu.Unlock()

	isExtWeb := s.isExternalWebRequest(r)
	if isExtWeb && req.Critical {
		writeError(w, http.StatusForbidden, "Web 管理界面不支持触发宿主机强提醒弹窗，请在桌面客户端中测试")
		return
	}

	cfg := s.engine.Config()
	if isExtWeb {
		wh := strings.TrimSpace(cfg.Alerts.WebhookURL)
		if wh == "" {
			writeError(w, http.StatusBadRequest, "请先填写并保存告警回调地址（Webhook）")
			return
		}
		ev := notify.Event{
			Type:     notify.TypeTest,
			Severity: notify.SeverityWarning,
			Title:    "HS-PRX Webhook 测试告警",
			Message:  "这是一条来自 Web 管理界面的告警回调连通性测试。",
		}
		emitted, err := s.engine.Notifier().SendWebhookTest(r.Context(), wh, ev)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, emitted)
		return
	}

	ev := notify.Event{
		Type:     notify.TypeTest,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 测试通知",
		Message:  "故障转移系统通知工作正常。",
	}
	if req.Critical {
		ev.Severity = notify.SeverityCritical
		ev.Title = "HS-PRX 全部节点故障强提醒测试"
		ev.Message = "这是一条模拟全节点故障的置顶强提醒弹窗。"
	}
	emitted := s.engine.Notifier().Emit(ev, cfg.Alerts)
	writeJSON(w, http.StatusOK, emitted)
}

func (s *Server) handleGetAlertPermission(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Notifier().NotificationPermission())
}

func (s *Server) handleRequestAlertPermission(w http.ResponseWriter, r *http.Request) {
	if !s.isDesktopRequest(r) && !s.isBearerTokenValid(r, s.engine.Config().API) {
		writeError(w, http.StatusBadRequest, "Web 管理界面不支持请求本机桌面通知权限，请在桌面客户端中操作")
		return
	}
	info := s.engine.Notifier().RequestNotificationPermission()
	s.engine.NotifyChange()
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) {
	cfg, rev := s.engine.ConfigWithRevision()
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, map[string]any{
		"config": cfg.Updates,
		"state":  s.engine.Updater().State(),
	})
}

func (s *Server) handlePutUpdates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CoreAutoUpdate     *bool   `json:"core_auto_update"`
		CoreIntervalHours  *int    `json:"core_interval_hours"`
		RulesAutoUpdate    *bool   `json:"rules_auto_update"`
		RulesIntervalHours *int    `json:"rules_interval_hours"`
		GitHubMirror       *string `json:"github_mirror"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, revErr := parseExpectedRevision(r)
	if revErr != nil {
		writeError(w, http.StatusBadRequest, revErr.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		next := c.Updates
		// CoreBinaryPath is never mutable over HTTP API (config-file only) to prevent local RCE.
		if req.CoreAutoUpdate != nil {
			next.CoreAutoUpdate = *req.CoreAutoUpdate
		}
		if req.CoreIntervalHours != nil {
			next.CoreIntervalHours = *req.CoreIntervalHours
		}
		if req.RulesAutoUpdate != nil {
			next.RulesAutoUpdate = *req.RulesAutoUpdate
		}
		if req.RulesIntervalHours != nil {
			next.RulesIntervalHours = *req.RulesIntervalHours
		}
		if req.GitHubMirror != nil {
			next.GitHubMirror = strings.TrimSpace(*req.GitHubMirror)
		}
		c.Updates = next
		return nil
	}, func(_, _ config.Config) bool { return false })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, map[string]any{
		"config": saved.Updates,
		"state":  s.engine.Updater().State(),
	})
}

func (s *Server) handleCheckAppUpdate(w http.ResponseWriter, r *http.Request) {
	res, err := s.engine.Updater().CheckAppUpdate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.engine.NotifyChange()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRunAppUpdate(w http.ResponseWriter, r *http.Request) {
	if deploy := app.DetectDeployInfo(); !deploy.InAppUpgrade {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("当前运行在 %s 环境，不支持直接原地替换主进程；请访问 /update-guide 查看对应环境的升级步骤", deploy.Label))
		return
	}
	res, err := s.engine.Updater().UpdateApp(r.Context())
	if err != nil {
		s.engine.NotifyChange()
		status := http.StatusInternalServerError
		if updater.IsAppUpdateUnsupported(err) {
			// System package / container installs upgrade outside the app; the message carries the command.
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	willRestart := res.Updated && s.engine.HasRestartHandler()
	if willRestart {
		res.ServerPID = os.Getpid()
		res.Restarting = true
		res.Message = fmt.Sprintf("HS-PRX 已升级至 v%s，正在自动重启应用…", res.Version)
	}
	if res.Updated {
		c := s.engine.Config()
		s.engine.Notifier().Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityInfo,
			Title:    "HS-PRX 应用已升级",
			Message:  res.Message,
		}, c.Alerts)
	}
	s.engine.NotifyChange()
	writeJSON(w, http.StatusOK, res)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	if willRestart {
		s.engine.NotifyAppRestarting(res)
		go func() {
			time.Sleep(450 * time.Millisecond)
			s.engine.TriggerAppRestart(res)
		}()
	}
}

func (s *Server) handleRunCoreUpdate(w http.ResponseWriter, r *http.Request) {
	res, err := s.engine.Updater().UpdateCore(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRunRulesUpdate(w http.ResponseWriter, r *http.Request) {
	res, err := s.engine.Updater().UpdateRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDaemonStatus(w http.ResponseWriter, r *http.Request) {
	info, err := daemon.CombinedStatus()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDaemonInstall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode      string `json:"mode"`
		System    *bool  `json:"system,omitempty"`
		EnableTUN bool   `json:"enable_tun,omitempty"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "serve"
	}
	useSystem := mode == "serve"
	if req.System != nil {
		useSystem = *req.System
	}
	isWebBrowser := !s.isDesktopRequest(r) && !s.isBearerTokenValid(r, s.engine.Config().API)
	if isWebBrowser {
		if mode == "app" {
			writeError(w, http.StatusBadRequest, "Web 管理界面不支持配置桌面托盘自启，请在桌面客户端或本机终端操作")
			return
		}
		if !useSystem || !daemon.WebSystemManageable() {
			writeError(w, http.StatusBadRequest, "当前环境不支持在 Web 管理界面直接配置系统开机自启，请在本机终端使用 hs-prx daemon 命令或在桌面端操作")
			return
		}
	}
	exe, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	info, err := daemon.InstallPrivileged(exe, s.engine.Paths(), daemon.InstallOptions{
		Mode:      mode,
		System:    useSystem,
		EnableTUN: req.EnableTUN,
	})
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, daemon.ErrAuthCanceled) {
			code = http.StatusBadRequest
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDaemonUninstall(w http.ResponseWriter, r *http.Request) {
	isWebBrowser := !s.isDesktopRequest(r) && !s.isBearerTokenValid(r, s.engine.Config().API)
	if isWebBrowser && !daemon.WebSystemManageable() {
		writeError(w, http.StatusBadRequest, "当前环境不支持在 Web 管理界面直接卸载系统开机自启，请在本机终端执行 hs-prx daemon uninstall 或在桌面端操作")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	info, err := daemon.UninstallPrivileged(exe)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, daemon.ErrAuthCanceled) {
			code = http.StatusBadRequest
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDaemonMigrateToService(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		writeError(w, http.StatusBadRequest, "仅 Windows 支持一键迁移为 Windows 系统服务")
		return
	}
	isWebBrowser := !s.isDesktopRequest(r) && !s.isBearerTokenValid(r, s.engine.Config().API)
	if isWebBrowser && !daemon.WebSystemManageable() {
		writeError(w, http.StatusBadRequest, "请在 Windows 桌面客户端或本机管理员终端执行系统服务迁移")
		return
	}
	var req struct {
		EnableTUN bool `json:"enable_tun"`
		DryRun    bool `json:"dry_run"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	exe, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	paths := s.engine.Paths()
	rep, err := daemon.MigrateWindowsToService(exe, daemon.WindowsMigrateOptions{
		FromConfigDir: paths.ConfigDir,
		FromDataDir:   paths.DataDir,
		EnableTUN:     req.EnableTUN,
		DryRun:        req.DryRun,
	})
	if err != nil {
		if rep.NeedsMachineInstaller {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":                   rep.Message,
				"needs_machine_installer": true,
				"result":                  rep,
			})
			return
		}
		code := http.StatusInternalServerError
		if errors.Is(err, daemon.ErrAuthCanceled) {
			code = http.StatusBadRequest
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleCoreStart(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.StartCore(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleCoreStop(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.StopCore(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleCoreRestart(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.ReloadCore(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": s.engine.Core().Logs(limit),
	})
}

// sseAlert is an alert as sent on the event stream: the event plus the alert settings in force
// when it is written. An attached desktop decides on notification / popup from these instead of
// the last status snapshot, which may still predate a switch the user just flipped (both share
// one stream, and the snapshot of that change can be sent after the alert).
type sseAlert struct {
	notify.Event
	AlertConfig sseAlertConfig `json:"alert_config"`
	Muted       bool           `json:"muted,omitempty"`
}

// sseAlertConfig carries only the desktop & event switches (never the webhook URL).
type sseAlertConfig struct {
	DesktopNotify bool                      `json:"desktop_notify"`
	CriticalPopup bool                      `json:"critical_popup"`
	NotifyEvents  config.AlertEventSwitches `json:"notify_events"`
}

func sseAlertConfigFrom(a config.AlertConfig) sseAlertConfig {
	a.NotifyEvents.Normalize()
	return sseAlertConfig{
		DesktopNotify: a.DesktopNotify,
		CriticalPopup: a.CriticalPopup,
		NotifyEvents:  a.NotifyEvents,
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") || r.URL.Query().Get("stream") == "1" {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch, unsub := s.engine.Notifier().SubscribeDispatched()
		defer unsub()
		changeCh, unsubChanges := s.engine.SubscribeChanges()
		defer unsubChanges()
		trafficCh, unsubTraffic := s.engine.SubscribeTraffic()
		defer unsubTraffic()
		restartCh, unsubRestart := s.engine.SubscribeAppRestart()
		defer unsubRestart()

		// The stream was authorized when it was opened, but credentials can change while it
		// stays open (password change, token rotation, Web UI switched off). Re-check against
		// the live config before every event and heartbeat and end the stream once revoked.
		writeSSE := func(eventName string, payload []byte) bool {
			if !s.streamStillAuthorized(r) {
				return false
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, payload); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}

		if snap, err := json.Marshal(s.statusWithListen()); err == nil {
			if !writeSSE("status", snap) {
				return
			}
		}

		heartbeat := time.NewTicker(time.Duration(s.sseHeartbeatNanos.Load()))
		defer heartbeat.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.shutdownCtx.Done():
				return
			case res, open := <-restartCh:
				if !open {
					return
				}
				if b, err := json.Marshal(res); err == nil {
					if !writeSSE("app_restarting", b) {
						return
					}
				}
			case dispatched, open := <-ch:
				if !open {
					return
				}
				ev := dispatched.Event
				evAlerts := dispatched.Alerts
				if b, err := json.Marshal(sseAlert{
					Event:       ev,
					AlertConfig: sseAlertConfigFrom(evAlerts),
					Muted:       notify.IsEventMuted(ev, evAlerts),
				}); err == nil {
					if !writeSSE("alert", b) {
						return
					}
				}
				if snap, err := json.Marshal(s.statusWithListen()); err == nil {
					if !writeSSE("status", snap) {
						return
					}
				}
			case _, open := <-changeCh:
				if !open {
					return
				}
				if snap, err := json.Marshal(s.statusWithListen()); err == nil {
					if !writeSSE("status", snap) {
						return
					}
				}
			case _, open := <-trafficCh:
				if !open {
					return
				}
				if b, err := json.Marshal(map[string]any{
					"config_revision": s.engine.ConfigRevision(),
					"stats":           s.engine.Stats().Summary(),
					"timestamp":       time.Now(),
				}); err == nil {
					if !writeSSE("traffic", b) {
						return
					}
				}
			case <-heartbeat.C:
				if !s.streamStillAuthorized(r) {
					return
				}
				if b, err := json.Marshal(map[string]any{
					"config_revision": s.engine.ConfigRevision(),
					"timestamp":       time.Now(),
				}); err == nil {
					if !writeSSE("heartbeat", b) {
						return
					}
				}
			}
		}
	}

	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, s.engine.Notifier().Events(limit))
}

// streamStillAuthorized re-evaluates, against the current config, whether a long-lived request
// may keep receiving data: the same rules the middleware applies when a request starts.
// Desktop clients and valid Bearer tokens keep passing; browser sessions stop once revoked.
func (s *Server) streamStillAuthorized(r *http.Request) bool {
	apiCfg := s.engine.Config().API
	if !s.authenticationRequired(apiCfg) {
		// Credential-free mode is only acceptable for direct local access.
		return !hasForwardHeaders(r) && !apiCfg.IsPublicHost(requestHostname(r.Host))
	}
	return s.isRequestAuthenticated(r, apiCfg)
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	// Reject trailing garbage after the first JSON object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data after JSON body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
