package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const maxPublicHosts = 32

// CleanPublicHost turns loose user input ("https://Panel.Example.com:443/") into the bare
// lowercase hostname stored in api.public_hosts, and validates it. A scheme, a port and a
// trailing slash are tolerated and dropped; paths, queries and fragments are refused because
// the management UI must own the whole origin (sub-path proxying is not supported).
func CleanPublicHost(raw string) (string, error) {
	h := strings.TrimSpace(raw)
	if i := strings.Index(h, "://"); i >= 0 {
		scheme := strings.ToLower(h[:i])
		if scheme != "http" && scheme != "https" {
			return "", fmt.Errorf("对外域名 %q 无效：只填主机名，例如 panel.example.com", raw)
		}
		h = h[i+3:]
	}
	h = strings.TrimSuffix(h, "/")
	if strings.ContainsAny(h, "/?#") {
		return "", fmt.Errorf("对外域名 %q 无效：只填主机名，不支持路径（请为管理界面使用独立的域名或子域名）", raw)
	}
	if hostOnly, port, err := net.SplitHostPort(h); err == nil {
		if n, convErr := strconv.Atoi(port); convErr != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", fmt.Errorf("对外域名 %q 无效：端口不正确（只填主机名即可）", raw)
		}
		h = hostOnly
	}
	h = normalizePublicHost(h)
	if err := ValidatePublicHost(h); err != nil {
		return "", err
	}
	return h, nil
}

func normalizePublicHost(raw string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

func normalizePublicHosts(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		h := normalizePublicHost(raw)
		if h == "" {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidatePublicHost accepts a bare lowercase DNS hostname or IPv4 literal: no scheme, port,
// path, userinfo, wildcard or whitespace. Loopback names are refused because declaring them
// would make local desktop/CLI traffic look like reverse-proxied traffic.
func ValidatePublicHost(h string) error {
	if h == "" {
		return errors.New("对外域名不能为空")
	}
	if len(h) > 253 {
		return fmt.Errorf("对外域名 %q 过长", h)
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return fmt.Errorf("对外域名不能是本机回环名称 %q", h)
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		if !addr.Is4() {
			return fmt.Errorf("对外域名 %q 无效：不支持 IPv6 字面量，请使用域名", h)
		}
		if addr.IsLoopback() || addr.IsUnspecified() {
			return fmt.Errorf("对外域名不能是回环或未指定地址 %q", h)
		}
		return nil
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("对外域名 %q 无效：只填主机名，不含协议、端口和路径", h)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("对外域名 %q 无效：标签不能以连字符开头或结尾", h)
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
				continue
			}
			return fmt.Errorf("对外域名 %q 无效：只允许小写字母、数字、连字符和点（不含协议、端口、路径、通配符；中文域名请填 Punycode）", h)
		}
	}
	return nil
}

// IsPublicHost reports whether host (already lowercased, without port) is a declared public host.
func (a APIConfig) IsPublicHost(host string) bool {
	if host == "" || len(a.PublicHosts) == 0 {
		return false
	}
	host = strings.TrimSuffix(host, ".")
	for _, h := range a.PublicHosts {
		if h == host {
			return true
		}
	}
	return false
}
