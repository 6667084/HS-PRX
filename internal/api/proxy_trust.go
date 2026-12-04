package api

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// forwardHeaderNames are the headers a reverse proxy adds. Their mere presence marks a
// request as relayed; their values are trusted only when the TCP peer is loopback, i.e.
// when they were written by a proxy running on this machine.
var forwardHeaderNames = []string{
	"X-Forwarded-For",
	"X-Forwarded-Proto",
	"X-Real-IP",
	"X-Forwarded-Host",
	"Forwarded",
}

// hasForwardHeaders reports whether any forwarding header is present at all. Presence (not a
// non-empty value) is what counts, so an empty "X-Forwarded-For:" still marks the request as
// relayed for the conservative checks that rely on this.
func hasForwardHeaders(r *http.Request) bool {
	for _, name := range forwardHeaderNames {
		if _, ok := r.Header[http.CanonicalHeaderKey(name)]; ok {
			return true
		}
	}
	return false
}

// requestHostname returns the lowercase hostname of a Host header value without port,
// brackets or trailing dot.
func requestHostname(rawHost string) string {
	host := strings.TrimSpace(rawHost)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

// isProxiedRequest reports whether the request reached us through a reverse proxy: either it
// is addressed to a declared public host, or a loopback peer attached forwarding headers.
func (s *Server) isProxiedRequest(r *http.Request) bool {
	if isLoopbackRemote(r.RemoteAddr) && hasForwardHeaders(r) {
		return true
	}
	return s.engine.Config().API.IsPublicHost(requestHostname(r.Host))
}

// requestIsHTTPS reports whether the browser reached us over HTTPS, either directly or via
// a local reverse proxy that terminated TLS. X-Forwarded-Proto from non-loopback peers is ignored.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func parseForwardedIP(raw string) (netip.Addr, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return netip.Addr{}, false
	}
	if addr, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil {
		return addr.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(v); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

// forwardedClientIP returns the right-most X-Forwarded-For entry. A single local reverse
// proxy appends the address of the peer it actually accepted, so that entry cannot be forged
// by the client; everything to its left is client-controlled and is never consulted.
func forwardedClientIP(r *http.Request) (netip.Addr, bool) {
	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	parts := strings.Split(values[len(values)-1], ",")
	return parseForwardedIP(parts[len(parts)-1])
}

func sourceKey(addr netip.Addr) string {
	if addr.Is6() {
		// One subscriber typically controls a whole /64, so throttle it as a single source.
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}

// clientRemoteKey identifies the real client for sign-in throttling. X-Forwarded-For is
// honoured only when the TCP peer is loopback; otherwise, or when it does not parse, the
// TCP peer address is used.
func clientRemoteKey(r *http.Request) string {
	if isLoopbackRemote(r.RemoteAddr) {
		if addr, ok := forwardedClientIP(r); ok {
			return sourceKey(addr)
		}
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if addr, ok := parseForwardedIP(host); ok {
		return sourceKey(addr)
	}
	return host
}

// sameOriginHost reports whether an https Origin targets the same host the request was
// addressed to. Hostnames must match exactly. Ports must match too whenever the Host header
// carries one; a bare Host (what proxies forwarding `Host $host` send) matches any port of
// that hostname.
func sameOriginHost(origin *url.URL, reqHost string) bool {
	if !strings.EqualFold(strings.TrimSuffix(origin.Hostname(), "."), requestHostname(reqHost)) {
		return false
	}
	_, reqPort, err := net.SplitHostPort(strings.TrimSpace(reqHost))
	if err != nil || reqPort == "" {
		return true
	}
	originPort := origin.Port()
	if originPort == "" {
		originPort = "443"
	}
	return reqPort == originPort
}
