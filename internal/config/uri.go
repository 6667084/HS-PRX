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
		return Node{}, fmt.Errorf("不是有效的 anytls:// 节点链接")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return Node{}, fmt.Errorf("解析 anytls 链接失败：%w", err)
	}
	if strings.ToLower(u.Scheme) != "anytls" {
		return Node{}, fmt.Errorf("不支持的协议类型 %q", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return Node{}, errors.New("anytls 链接缺少服务器地址")
	}

	port := 443
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return Node{}, fmt.Errorf("无效端口号 %q", portStr)
		}
		port = p
	}

	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, hasPass := u.User.Password(); hasPass {
			password = password + ":" + p
		}
	}
	if password == "" {
		return Node{}, errors.New("anytls 链接缺少密码")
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

	// url.Parse already percent-decodes u.Fragment; do not call QueryUnescape (which corrupts '+' and literal '%').
	name := strings.TrimSpace(u.Fragment)
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}

	minIdle := 0
	if v := strings.TrimSpace(q.Get("min_idle_session")); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 {
			return Node{}, fmt.Errorf("无效的 min_idle_session 参数：%q", v)
		}
		minIdle = parsed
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

// FormatAnyTLSURI encodes a Node back into a canonical anytls:// share link URI
// (always preserving explicit host:port so it can be imported directly on any device/client).
func FormatAnyTLSURI(n Node) string {
	port := n.Port
	if port <= 0 {
		port = 443
	}
	hostPort := net.JoinHostPort(n.Server, strconv.Itoa(port))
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
		return nil, errors.New("输入内容不能为空")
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

	return nil, errors.New("未识别到有效的 anytls:// 节点或 Clash AnyTLS 配置")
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
	req.Header.Set("User-Agent", "HS-PRX/1.4")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("拉取订阅失败（HTTP %d）", resp.StatusCode)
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

	// Node boundaries follow indentation. dashIndent is the column of the "- " that opened the
	// current node and keyIndent the column of its keys: first taken from the key on the dash line,
	// then from the first plain key line (which also copes with a pasted fragment whose first line
	// lost its indentation). A "- item" indented at least to keyIndent is a block list under the
	// node's last key (e.g. multi-line alpn), not a new node; deeper plain lines are nested options.
	dashIndent, keyIndent, learned, listKey := -1, -1, false, ""
	endNode := func() {
		flush()
		dashIndent, keyIndent, learned, listKey = -1, -1, false, ""
	}
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(stripYAMLComment(rawLine))
		if trimmed == "" {
			continue
		}
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
		isDash := trimmed == "-" || strings.HasPrefix(trimmed, "- ")
		if isDash && cur != nil && keyIndent >= 0 && indent >= keyIndent {
			if listKey != "" {
				if item := yamlScalar(strings.TrimPrefix(trimmed, "-")); item != "" {
					if cur[listKey] != "" {
						cur[listKey] += "," + item
					} else {
						cur[listKey] = item
					}
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "- {") && strings.HasSuffix(trimmed, "}") {
			endNode()
			inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "- {"), "}")
			cur = parseInlineKV(inner)
			endNode()
			continue
		}
		if isDash {
			endNode()
			cur = map[string]string{}
			rest := strings.TrimPrefix(trimmed, "-")
			dashIndent = indent
			keyIndent = indent + 1 + len(rest) - len(strings.TrimLeft(rest, " \t"))
			trimmed = strings.TrimSpace(rest)
		} else if cur != nil {
			switch {
			case indent <= dashIndent:
				// A line at or left of the node's dash closes the node (e.g. "proxy-groups:").
				endNode()
				continue
			case !learned:
				keyIndent, learned = indent, true
			case indent > keyIndent:
				// Nested mapping below a node key (e.g. smux options): not a node field.
				continue
			case indent < keyIndent:
				endNode()
				continue
			}
		}
		if cur != nil {
			if k, v, ok := splitYAMLKV(trimmed); ok {
				k = strings.ToLower(k)
				cur[k] = v
				listKey = ""
				if v == "" {
					listKey = k
				}
			}
		}
	}
	flush()
	return nodes
}

// stripYAMLComment removes a YAML comment from line: a "#" at the start or after whitespace,
// outside quoted scalars (a#b, or "pass # x" in quotes, are values, not comments). A quote only
// opens a quoted scalar where one can start, so the apostrophe in  name: Bob's  is plain text.
// Inside double quotes a backslash escapes the next character; inside single quotes a doubled
// single quote is a literal quote. The scan is byte-wise: every byte it looks at is ASCII, and UTF-8 continuation
// bytes never collide with them.
func stripYAMLComment(line string) string {
	var quote byte
	prev := byte(' ')
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '"':
			if c == '\\' {
				i++ // the escaped character cannot close the scalar
				prev = 'x'
				continue
			}
			if c == '"' {
				quote = 0
			}
		case quote == '\'':
			if c == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
					prev = 'x'
					continue
				}
				quote = 0
			}
		case (c == '"' || c == '\'') && strings.IndexByte(" \t:,[{-", prev) >= 0:
			quote = c
		case c == '#' && (prev == ' ' || prev == '\t'):
			return line[:i]
		}
		prev = c
	}
	return line
}

// yamlScalar returns the value of a YAML scalar: double-quoted scalars have their escapes
// resolved, single-quoted ones their doubled single quotes; anything else only loses stray
// surrounding quotes.
func yamlScalar(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if u, err := strconv.Unquote(v); err == nil {
			return u
		}
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return strings.Trim(v, `"'`)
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
	return k, yamlScalar(s[idx+1:]), true
}
