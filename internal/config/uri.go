package config

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ParseAnyTLSURI parses an anytls:// share link according to the AnyTLS URI specification.
// Format: anytls://[password@]host[:port]/?sni=...&insecure=1&alpn=h2,http/1.1&fp=chrome#name
func ParseAnyTLSURI(raw string) (Node, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(raw), "anytls://") {
		return Node{}, fmt.Errorf("not an anytls:// URI")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return Node{}, fmt.Errorf("parse anytls URI: %w", err)
	}
	if strings.ToLower(u.Scheme) != "anytls" {
		return Node{}, fmt.Errorf("unexpected scheme %q", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return Node{}, errors.New("missing host in anytls URI")
	}

	port := 443
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return Node{}, fmt.Errorf("invalid port %q", portStr)
		}
		port = p
	}

	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, hasPass := u.User.Password(); hasPass && p != "" {
			// Some exporters encode username:password or raw password containing ':'.
			password = password + ":" + p
		}
	}
	if password == "" {
		return Node{}, errors.New("missing password in anytls URI")
	}

	q := u.Query()
	sni := strings.TrimSpace(q.Get("sni"))
	if sni == "" {
		sni = strings.TrimSpace(q.Get("peer"))
	}
	// Per AnyTLS URI spec: if sni is an IP address, client must not send SNI.
	if net.ParseIP(sni) != nil {
		sni = ""
	}

	insecureVal := strings.ToLower(strings.TrimSpace(q.Get("insecure")))
	if insecureVal == "" {
		insecureVal = strings.ToLower(strings.TrimSpace(q.Get("allowInsecure")))
	}
	insecure := insecureVal == "1" || insecureVal == "true"

	var alpn []string
	if rawALPN := strings.TrimSpace(q.Get("alpn")); rawALPN != "" {
		for _, item := range strings.Split(rawALPN, ",") {
			item = strings.TrimSpace(item)
			if item != "" {
				alpn = append(alpn, item)
			}
		}
	}

	fp := strings.TrimSpace(q.Get("fp"))
	if fp == "" {
		fp = strings.TrimSpace(q.Get("fingerprint"))
	}

	name := strings.TrimSpace(u.Fragment)
	if decoded, err := url.QueryUnescape(name); err == nil && strings.TrimSpace(decoded) != "" {
		name = strings.TrimSpace(decoded)
	}
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}

	minIdle := 0
	if v := strings.TrimSpace(q.Get("min_idle_session")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
			minIdle = parsed
		}
	}

	return Node{
		ID:                       NewID("node"),
		Name:                     name,
		Server:                   host,
		Port:                     port,
		Password:                 password,
		SNI:                      sni,
		Insecure:                 insecure,
		ALPN:                     alpn,
		Fingerprint:              fp,
		IdleSessionCheckInterval: strings.TrimSpace(q.Get("idle_session_check_interval")),
		IdleSessionTimeout:       strings.TrimSpace(q.Get("idle_session_timeout")),
		MinIdleSession:           minIdle,
		Enabled:                  true,
	}, nil
}

// FormatAnyTLSURI encodes a Node back into a canonical anytls:// URI.
func FormatAnyTLSURI(n Node) string {
	hostPort := net.JoinHostPort(n.Server, strconv.Itoa(n.Port))
	if n.Port == 443 {
		if ip := net.ParseIP(n.Server); ip != nil && ip.To4() == nil {
			hostPort = "[" + n.Server + "]"
		} else {
			hostPort = n.Server
		}
	}
	u := &url.URL{
		Scheme:   "anytls",
		User:     url.User(n.Password),
		Host:     hostPort,
		Path:     "/",
		Fragment: n.Name,
	}
	q := url.Values{}
	if n.SNI != "" && net.ParseIP(n.SNI) == nil {
		q.Set("sni", n.SNI)
	}
	if n.Insecure {
		q.Set("insecure", "1")
	}
	if len(n.ALPN) > 0 {
		q.Set("alpn", strings.Join(n.ALPN, ","))
	}
	if n.Fingerprint != "" {
		q.Set("fp", n.Fingerprint)
	}
	if n.IdleSessionCheckInterval != "" {
		q.Set("idle_session_check_interval", n.IdleSessionCheckInterval)
	}
	if n.IdleSessionTimeout != "" {
		q.Set("idle_session_timeout", n.IdleSessionTimeout)
	}
	if n.MinIdleSession > 0 {
		q.Set("min_idle_session", strconv.Itoa(n.MinIdleSession))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// ParseNodesInput parses one or more anytls:// URIs from plain text, base64 subscription text,
// or minimal Clash/Mihomo YAML proxy blocks containing type: anytls.
func ParseNodesInput(input string) ([]Node, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil, errors.New("empty input")
	}

	if nodes := extractURIs(trimmed); len(nodes) > 0 {
		return nodes, nil
	}

	// Attempt base64 decode (common subscription format).
	if decoded, ok := tryDecodeBase64(trimmed); ok {
		if nodes := extractURIs(decoded); len(nodes) > 0 {
			return nodes, nil
		}
		if nodes := parseClashAnyTLSYAML(decoded); len(nodes) > 0 {
			return nodes, nil
		}
	}

	// Attempt Clash/Mihomo YAML parsing directly.
	if nodes := parseClashAnyTLSYAML(trimmed); len(nodes) > 0 {
		return nodes, nil
	}

	return nil, errors.New("no valid anytls:// nodes found in input")
}

// FetchSubscription downloads a subscription URL and parses anytls nodes from its body.
func FetchSubscription(ctx context.Context, subURL string, client *http.Client) ([]Node, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(subURL), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HS-PRX/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("subscription HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return ParseNodesInput(string(body))
}

func extractURIs(text string) []Node {
	var nodes []Node
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(line), "anytls://") {
			continue
		}
		if n, err := ParseAnyTLSURI(line); err == nil {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

func tryDecodeBase64(s string) (string, bool) {
	clean := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if len(clean) < 12 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(clean); err == nil && len(b) > 0 {
			return string(b), true
		}
	}
	return "", false
}

// parseClashAnyTLSYAML extracts basic `type: anytls` proxy entries from Clash/Mihomo YAML without
// external YAML dependencies (supports both inline `{name: ..., type: anytls, ...}` and multi-line list items).
func parseClashAnyTLSYAML(text string) []Node {
	var nodes []Node
	lines := strings.Split(text, "\n")

	var cur map[string]string
	flush := func() {
		if cur == nil {
			return
		}
		if strings.EqualFold(cur["type"], "anytls") && cur["server"] != "" && cur["password"] != "" {
			port := 443
			if p, err := strconv.Atoi(cur["port"]); err == nil && p >= 1 && p <= 65535 {
				port = p
			}
			sni := cur["sni"]
			if net.ParseIP(sni) != nil {
				sni = ""
			}
			insecure := strings.EqualFold(cur["skip-cert-verify"], "true")
			var alpn []string
			if raw := strings.Trim(cur["alpn"], "[] "); raw != "" {
				for _, part := range strings.Split(raw, ",") {
					p := strings.Trim(strings.TrimSpace(part), `"'`)
					if p != "" {
						alpn = append(alpn, p)
					}
				}
			}
			name := cur["name"]
			if name == "" {
				name = fmt.Sprintf("%s:%d", cur["server"], port)
			}
			nodes = append(nodes, Node{
				ID:          NewID("node"),
				Name:        name,
				Server:      cur["server"],
				Port:        port,
				Password:    cur["password"],
				SNI:         sni,
				Insecure:    insecure,
				ALPN:        alpn,
				Fingerprint: cur["client-fingerprint"],
				Enabled:     true,
			})
		}
		cur = nil
	}

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- {") && strings.HasSuffix(trimmed, "}") {
			flush()
			inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "- {"), "}")
			cur = parseInlineKV(inner)
			flush()
			continue
		}
		if strings.HasPrefix(trimmed, "- ") {
			flush()
			cur = map[string]string{}
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		}
		if cur != nil {
			if k, v, ok := splitYAMLKV(trimmed); ok {
				cur[strings.ToLower(k)] = v
			}
		}
	}
	flush()
	return nodes
}

func parseInlineKV(inner string) map[string]string {
	m := map[string]string{}
	// Split on commas outside brackets/quotes.
	var parts []string
	var buf strings.Builder
	depth := 0
	var quote rune
	for _, r := range inner {
		switch {
		case quote != 0:
			buf.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			buf.WriteRune(r)
		case r == '[':
			depth++
			buf.WriteRune(r)
		case r == ']':
			if depth > 0 {
				depth--
			}
			buf.WriteRune(r)
		case r == ',' && depth == 0:
			parts = append(parts, buf.String())
			buf.Reset()
		default:
			buf.WriteRune(r)
		}
	}
	if buf.Len() > 0 {
		parts = append(parts, buf.String())
	}
	for _, p := range parts {
		if k, v, ok := splitYAMLKV(strings.TrimSpace(p)); ok {
			m[strings.ToLower(k)] = v
		}
	}
	return m
}

func splitYAMLKV(s string) (string, string, bool) {
	idx := strings.IndexByte(s, ':')
	if idx <= 0 {
		return "", "", false
	}
	k := strings.TrimSpace(s[:idx])
	v := strings.TrimSpace(s[idx+1:])
	v = strings.Trim(v, `"'`)
	return k, v, true
}
