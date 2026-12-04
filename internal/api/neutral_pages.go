package api

import (
	"html"
	"io/fs"
	"net/http"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

// Pages in this file are shown to visitors who are not signed in (or not even addressed to
// an allowed host). Their chrome must stay neutral: no product name, version or deployment
// details. Only the repair command an administrator has to run is mentioned.

const loginPageName = "login.html"

// fallbackLoginPage is used only if the embedded login.html is missing from the UI bundle.
const fallbackLoginPage = `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow"><title>登录</title></head>
<body><p>需要登录后才能继续。</p></body></html>
`

func setNeutralHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
}

func writeHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte("ok"))
	}
}

// wantsHTMLPage reports whether the client is a browser navigating to a page rather than
// an API consumer expecting JSON.
func wantsHTMLPage(r *http.Request) bool {
	return !strings.HasPrefix(r.URL.Path, "/api/") || acceptsHTML(r)
}

func writeNeutralPage(w http.ResponseWriter, status int, title, message, command string) {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</title>
<style>body{margin:0;font:15px/1.6 system-ui,-apple-system,"Segoe UI",sans-serif;background:#f5f5f7;color:#1d1d1f}
main{max-width:560px;margin:12vh auto;padding:28px 32px;background:#fff;border-radius:14px;box-shadow:0 2px 14px rgba(0,0,0,.08)}
h1{font-size:20px;margin:0 0 12px}p{margin:0 0 12px;color:#444}
pre{margin:0;padding:12px 14px;background:#f0f0f3;border-radius:8px;overflow:auto;font:13px/1.5 ui-monospace,Menlo,Consolas,monospace}
@media(prefers-color-scheme:dark){body{background:#111;color:#eee}main{background:#1c1c1e}p{color:#bbb}pre{background:#2a2a2d}}</style>
</head><body><main><h1>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</h1><p>`)
	b.WriteString(html.EscapeString(message))
	b.WriteString(`</p>`)
	if command != "" {
		b.WriteString(`<pre>`)
		b.WriteString(html.EscapeString(command))
		b.WriteString(`</pre>`)
	}
	b.WriteString("</main></body></html>\n")

	setNeutralHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(b.String()))
}

// writeHostRejected answers a request whose Host header is not allowed. Browsers get a
// neutral page naming the fix; API clients keep the stable JSON error.
func (s *Server) writeHostRejected(w http.ResponseWriter, r *http.Request) {
	if !wantsHTMLPage(r) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		writeError(w, http.StatusForbidden, "forbidden host header")
		return
	}
	// Echo the hostname only when it is a syntactically clean hostname, so the page can
	// never display (and an administrator can never paste) attacker-chosen shell text.
	domain := "<你的域名>"
	if h, err := config.CleanPublicHost(r.Host); err == nil {
		domain = h
	}
	writeNeutralPage(w, http.StatusForbidden,
		"该主机名未被允许",
		"当前访问使用的主机名不在允许列表中，请求已被拒绝。如果这是你为本服务绑定的域名，请在服务器终端执行下面的命令声明它，然后通过 HTTPS 重新访问：",
		"hs-prx web enable --domain "+domain)
}

// writeProxyNeedsAuth refuses reverse-proxied traffic while no credentials are configured.
func (s *Server) writeProxyNeedsAuth(w http.ResponseWriter, r *http.Request) {
	if !wantsHTMLPage(r) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		writeError(w, http.StatusForbidden, "reverse-proxied access requires credentials to be configured")
		return
	}
	writeNeutralPage(w, http.StatusForbidden,
		"尚未设置登录凭据",
		"此地址经由反向代理访问，但服务端还没有设置登录账号与密码，为避免未经认证的公网访问，请求已被拒绝。请在服务器终端执行下面的命令设置凭据后重试：",
		"hs-prx web enable")
}

// writeNeutralNotFound is the answer for unauthenticated visitors while the Web UI is off.
func writeNeutralNotFound(w http.ResponseWriter, r *http.Request) {
	if acceptsHTML(r) {
		writeNeutralPage(w, http.StatusNotFound, "页面不存在", "请求的页面不存在或当前不可用。", "")
		return
	}
	setNeutralHeaders(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("404 not found\n"))
}

// writeLoginPage serves the self-contained sign-in page in place of every static asset for
// visitors who are not signed in. It is always 200 + no-store so that, once signed in, a
// plain reload of the same URL yields the real application.
func (s *Server) writeLoginPage(w http.ResponseWriter, r *http.Request) {
	page := []byte(fallbackLoginPage)
	if s.uiFS != nil {
		if data, err := fs.ReadFile(s.uiFS, loginPageName); err == nil && len(data) > 0 {
			page = data
		}
	}
	setNeutralHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(page)
	}
}
