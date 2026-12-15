package config

import (
	"fmt"
	"net/netip"
	"strings"
)

const (
	// DNSSplitDirectProxy routes known CN/private/whitelist domains to direct DNS and forwards
	// overseas & unlisted domains directly to the remote proxy server (fastest, zero local leak).
	DNSSplitDirectProxy = "direct_proxy"

	// DNSSplitStrict evaluates unlisted domains through remote DNS first; if the answer matches
	// geoip-cn (china_ip_list), it re-resolves via direct DNS for local CDN accuracy while never
	// leaking overseas domain names to domestic resolvers.
	DNSSplitStrict = "strict"

	// DNSSplitCNWhitelist routes known overseas domains strictly via remote DNS while evaluating
	// unlisted domains against direct DNS in parallel with speculative remote DNS; valid geoip-cn
	// (china_ip_list) answers return immediately without waiting for a proxy RTT, while foreign or
	// poisoned answers seamlessly use the remote proxy result.
	DNSSplitCNWhitelist = "cn_whitelist"

	maxCustomHostEntries   = 512
	maxAddressesPerHostRow = 16
)

// HostEntry maps an exact domain name to one or more static IPv4/IPv6 addresses.
type HostEntry struct {
	Domain    string   `json:"domain"`
	Addresses []string `json:"addresses"`
	Enabled   bool     `json:"enabled"`
	Comment   string   `json:"comment,omitempty"`
}

// DNSPreset describes a curated DNS server preset shared between backend, CLI, and Web UI.
type DNSPreset struct {
	Address  string `json:"address"`
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Mode     string `json:"mode"` // "udp" | "doh" | "direct"
}

// DNSPresetCatalog provides the canonical preset lists for remote fast UDP, remote encrypted DoH,
// and domestic direct DNS servers so UI/CLI never hardcode divergent addresses.
type DNSPresetCatalog struct {
	RemoteUDP []DNSPreset `json:"remote_udp"`
	RemoteDoH []DNSPreset `json:"remote_doh"`
	Direct    []DNSPreset `json:"direct"`
	DirectDoH []DNSPreset `json:"direct_doh,omitempty"`
	DirectUDP []DNSPreset `json:"direct_udp,omitempty"`
}

// DefaultDNSPresets returns the curated DNS server presets.
// - RemoteUDP: plain UDP/53 detoured strictly through the encrypted AnyTLS proxy tunnel
//   (zero TLS-over-TLS overhead; fastest remote resolution when local remote DNS is needed).
// - RemoteDoH: literal-IP DoH endpoints (zero bootstrap DNS lookup, verified TLS IP SANs).
// - Direct: system resolver plus literal-IP Chinese DoH/UDP servers for fast & hijack-resistant CN resolution.
func DefaultDNSPresets() DNSPresetCatalog {
	return DNSPresetCatalog{
		RemoteUDP: []DNSPreset{
			{Address: "1.1.1.1", Provider: "Cloudflare", Label: "Cloudflare（代理直通 UDP · 极速）", Mode: "udp"},
			{Address: "8.8.8.8", Provider: "Google", Label: "Google（代理直通 UDP · 极速）", Mode: "udp"},
			{Address: "9.9.9.9", Provider: "Quad9", Label: "Quad9（代理直通 UDP · 极速）", Mode: "udp"},
			{Address: "94.140.14.14", Provider: "AdGuard", Label: "AdGuard（代理直通 UDP · 极速）", Mode: "udp"},
			{Address: "208.67.222.222", Provider: "OpenDNS", Label: "OpenDNS（代理直通 UDP · 极速）", Mode: "udp"},
		},
		RemoteDoH: []DNSPreset{
			{Address: "https://1.1.1.1/dns-query", Provider: "Cloudflare", Label: "Cloudflare DoH", Mode: "doh"},
			{Address: "https://8.8.8.8/dns-query", Provider: "Google", Label: "Google DoH", Mode: "doh"},
			{Address: "https://9.9.9.9/dns-query", Provider: "Quad9", Label: "Quad9 DoH", Mode: "doh"},
			{Address: "https://94.140.14.14/dns-query", Provider: "AdGuard", Label: "AdGuard DoH", Mode: "doh"},
			{Address: "https://146.112.41.2/dns-query", Provider: "OpenDNS", Label: "OpenDNS DoH（纯 IP 证书）", Mode: "doh"},
		},
		Direct: []DNSPreset{
			{Address: "local", Provider: "系统默认 DNS", Label: "系统默认（兼容局域网 / 内网域名）", Mode: "direct"},
			{Address: "https://223.5.5.5/dns-query", Provider: "阿里 DNS", Label: "阿里 DoH（防运营商劫持 · 推荐）", Mode: "direct"},
			{Address: "https://1.12.12.12/dns-query", Provider: "腾讯 DNSPod", Label: "腾讯 DNSPod DoH（防劫持 · 推荐）", Mode: "direct"},
			{Address: "223.5.5.5", Provider: "阿里 DNS", Label: "阿里 UDP（极速直连）", Mode: "direct"},
			{Address: "119.29.29.29", Provider: "腾讯 DNSPod", Label: "腾讯 DNSPod UDP（极速直连）", Mode: "direct"},
		},
		DirectDoH: []DNSPreset{
			{Address: "https://223.5.5.5/dns-query", Provider: "阿里 DNS", Label: "阿里 DoH（主用）", Mode: "doh"},
			{Address: "https://1.12.12.12/dns-query", Provider: "腾讯 DNSPod", Label: "腾讯 DNSPod DoH（备用）", Mode: "doh"},
			{Address: "local", Provider: "系统默认 DNS", Label: "系统默认 DNS（局域网兜底）", Mode: "direct"},
		},
		DirectUDP: []DNSPreset{
			{Address: "223.5.5.5", Provider: "阿里 DNS", Label: "阿里 UDP（主用）", Mode: "udp"},
			{Address: "119.29.29.29", Provider: "腾讯 DNSPod", Label: "腾讯 DNSPod UDP（备用）", Mode: "udp"},
			{Address: "local", Provider: "系统默认 DNS", Label: "系统默认 DNS（局域网兜底）", Mode: "direct"},
		},
	}
}

// NormalizeHostDomain normalizes and validates an exact domain name for custom static hosts.
// Unlike routing rules (where bare domains act as suffix matchers), custom hosts strictly match
// exact domain names and reject wildcards, IP literals, schemes, ports, and whitespace.
func NormalizeHostDomain(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return "", fmt.Errorf("域名不能为空")
	}
	if len(s) > 253 {
		return "", fmt.Errorf("域名 %q 长度超过 253 字符", raw)
	}
	if strings.ContainsAny(s, " \t\r\n/:*?@\\") {
		return "", fmt.Errorf("域名 %q 包含非法字符（仅支持精确域名，不支持通配符或端口）", raw)
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return "", fmt.Errorf("域名 %q 不能是 IP 地址", raw)
	}
	labels := strings.Split(s, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", fmt.Errorf("域名 %q 格式无效", raw)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("域名 %q 标签不能以连字符开头或结尾", raw)
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			valid := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_'
			if !valid {
				return "", fmt.Errorf("域名 %q 包含非法字符 %q", raw, string(ch))
			}
		}
	}
	return s, nil
}

// NormalizeHostEntries trims domains/comments, canonicalizes valid IPs, and deduplicates addresses per entry.
func NormalizeHostEntries(in []HostEntry) []HostEntry {
	if len(in) == 0 {
		return []HostEntry{}
	}
	out := make([]HostEntry, 0, len(in))
	for _, entry := range in {
		dom := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(entry.Domain), "."))
		comment := strings.TrimSpace(entry.Comment)
		seenAddr := make(map[string]struct{}, len(entry.Addresses))
		addrs := make([]string, 0, len(entry.Addresses))
		for _, rawAddr := range entry.Addresses {
			for _, part := range strings.Split(rawAddr, ",") {
				a := strings.TrimSpace(part)
				if a == "" {
					continue
				}
				if parsed, err := netip.ParseAddr(a); err == nil {
					a = parsed.Unmap().String()
				}
				if _, dup := seenAddr[a]; dup {
					continue
				}
				seenAddr[a] = struct{}{}
				addrs = append(addrs, a)
			}
		}
		out = append(out, HostEntry{
			Domain:    dom,
			Addresses: addrs,
			Enabled:   entry.Enabled,
			Comment:   comment,
		})
	}
	return out
}

// ValidateHostEntries validates all configured custom static host entries.
func ValidateHostEntries(in []HostEntry) error {
	if len(in) > maxCustomHostEntries {
		return fmt.Errorf("手动解析记录最多支持 %d 条", maxCustomHostEntries)
	}
	seenDomains := make(map[string]struct{}, len(in))
	for idx, entry := range in {
		dom, err := NormalizeHostDomain(entry.Domain)
		if err != nil {
			return fmt.Errorf("第 %d 条手动解析记录无效：%w", idx+1, err)
		}
		if len(entry.Addresses) == 0 {
			return fmt.Errorf("手动解析域名 %q 至少需要配置一个 IP 地址", dom)
		}
		if len(entry.Addresses) > maxAddressesPerHostRow {
			return fmt.Errorf("手动解析域名 %q 最多支持 %d 个 IP 地址", dom, maxAddressesPerHostRow)
		}
		for _, rawAddr := range entry.Addresses {
			addr, err := netip.ParseAddr(strings.TrimSpace(rawAddr))
			if err != nil || !addr.IsValid() {
				return fmt.Errorf("手动解析域名 %q 的 IP 地址无效：%q", dom, rawAddr)
			}
		}
		if _, dup := seenDomains[dom]; dup {
			return fmt.Errorf("手动解析域名 %q 存在重复记录", dom)
		}
		seenDomains[dom] = struct{}{}
	}
	return nil
}

// ParseHostsText parses standard /etc/hosts lines ("IP domain1 domain2 # comment") as well as
// domain-first lines ("domain IP1,IP2 # comment") into validated HostEntry records.
func ParseHostsText(raw string) ([]HostEntry, error) {
	lines := strings.Split(raw, "\n")
	order := make([]string, 0)
	byDomain := make(map[string]*HostEntry)
	seenIPs := make(map[string]map[string]struct{})

	addMapping := func(dom string, ip netip.Addr, comment string) error {
		ipStr := ip.Unmap().String()
		if existing, ok := byDomain[dom]; ok {
			ipSet := seenIPs[dom]
			if _, dup := ipSet[ipStr]; dup {
				return nil
			}
			if len(existing.Addresses) >= maxAddressesPerHostRow {
				return fmt.Errorf("手动解析域名 %q 最多支持 %d 个 IP 地址", dom, maxAddressesPerHostRow)
			}
			ipSet[ipStr] = struct{}{}
			existing.Addresses = append(existing.Addresses, ipStr)
			if existing.Comment == "" && comment != "" {
				existing.Comment = comment
			}
			return nil
		}
		if len(order) >= maxCustomHostEntries {
			return fmt.Errorf("手动解析记录最多支持 %d 条", maxCustomHostEntries)
		}
		entry := &HostEntry{
			Domain:    dom,
			Addresses: []string{ipStr},
			Enabled:   true,
			Comment:   comment,
		}
		byDomain[dom] = entry
		seenIPs[dom] = map[string]struct{}{ipStr: {}}
		order = append(order, dom)
		return nil
	}

	for lineNo, line := range lines {
		comment := ""
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			comment = strings.TrimSpace(line[idx+1:])
			line = line[:idx]
		}
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 {
			return nil, fmt.Errorf("第 %d 行格式无效：%q（请按「IP 域名」或「域名 IP」格式填写）", lineNo+1, strings.TrimSpace(line))
		}
		if ip, err := netip.ParseAddr(fields[0]); err == nil {
			for _, rawDom := range fields[1:] {
				dom, domErr := NormalizeHostDomain(rawDom)
				if domErr != nil {
					return nil, fmt.Errorf("第 %d 行：%w", lineNo+1, domErr)
				}
				if err := addMapping(dom, ip, comment); err != nil {
					return nil, fmt.Errorf("第 %d 行：%w", lineNo+1, err)
				}
			}
			continue
		}
		dom, domErr := NormalizeHostDomain(fields[0])
		if domErr != nil {
			return nil, fmt.Errorf("第 %d 行：%w", lineNo+1, domErr)
		}
		parsedAny := false
		for _, tok := range fields[1:] {
			for _, part := range strings.Split(tok, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				ip, ipErr := netip.ParseAddr(part)
				if ipErr != nil {
					return nil, fmt.Errorf("第 %d 行 IP 地址无效：%q", lineNo+1, part)
				}
				if err := addMapping(dom, ip, comment); err != nil {
					return nil, fmt.Errorf("第 %d 行：%w", lineNo+1, err)
				}
				parsedAny = true
			}
		}
		if !parsedAny {
			return nil, fmt.Errorf("第 %d 行域名 %q 缺少有效 IP 地址", lineNo+1, dom)
		}
	}

	out := make([]HostEntry, 0, len(order))
	for _, dom := range order {
		out = append(out, *byDomain[dom])
	}
	if err := ValidateHostEntries(out); err != nil {
		return nil, err
	}
	return out, nil
}

// LookupCustomHost returns the configured IP addresses for an exact enabled custom host entry.
func LookupCustomHost(hosts []HostEntry, host string) ([]netip.Addr, bool) {
	if len(hosts) == 0 {
		return nil, false
	}
	target := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if target == "" {
		return nil, false
	}
	for _, entry := range hosts {
		if !entry.Enabled {
			continue
		}
		dom := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(entry.Domain), "."))
		if dom != target {
			continue
		}
		addrs := make([]netip.Addr, 0, len(entry.Addresses))
		for _, raw := range entry.Addresses {
			if addr, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil {
				addrs = append(addrs, addr.Unmap())
			}
		}
		if len(addrs) > 0 {
			return addrs, true
		}
	}
	return nil, false
}
