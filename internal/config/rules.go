package config

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
)

// ParsedRules holds categorized routing entries compiled into sing-box route rules.
type ParsedRules struct {
	Domains        []string
	DomainSuffixes []string
	DomainKeywords []string
	DomainRegexes  []string
	IPCIDRs        []string
}

func (p ParsedRules) Empty() bool {
	return len(p.Domains) == 0 &&
		len(p.DomainSuffixes) == 0 &&
		len(p.DomainKeywords) == 0 &&
		len(p.DomainRegexes) == 0 &&
		len(p.IPCIDRs) == 0
}

// ParseRuleLines parses concise domain & IP rule patterns (compatible with common v2rayN rule prefixes):
//   - full:example.com      -> exact domain match
//   - domain:example.com    -> domain suffix match
//   - keyword:google        -> domain keyword match
//   - regexp:^ads\..*       -> domain regex match
//   - 1.2.3.4 / 10.0.0.0/8  -> IP CIDR match
//   - example.com           -> domain suffix match (default)
func ParseRuleLines(lines []string) (ParsedRules, error) {
	var out ParsedRules
	for idx, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "full:"):
			d := strings.TrimSpace(line[5:])
			if d == "" {
				return ParsedRules{}, fmt.Errorf("第 %d 行：full: 域名不能为空", idx+1)
			}
			out.Domains = append(out.Domains, d)
		case strings.HasPrefix(lower, "domain:"):
			d := strings.TrimPrefix(strings.TrimSpace(line[7:]), ".")
			if d == "" {
				return ParsedRules{}, fmt.Errorf("第 %d 行：domain: 域名后缀不能为空", idx+1)
			}
			out.DomainSuffixes = append(out.DomainSuffixes, d)
		case strings.HasPrefix(lower, "keyword:"):
			kw := strings.TrimSpace(line[8:])
			if kw == "" {
				return ParsedRules{}, fmt.Errorf("第 %d 行：keyword: 关键词不能为空", idx+1)
			}
			out.DomainKeywords = append(out.DomainKeywords, kw)
		case strings.HasPrefix(lower, "regexp:"):
			re := strings.TrimSpace(line[7:])
			if re == "" {
				return ParsedRules{}, fmt.Errorf("第 %d 行：regexp: 正则表达式不能为空", idx+1)
			}
			if _, err := regexp.Compile(re); err != nil {
				return ParsedRules{}, fmt.Errorf("第 %d 行：正则表达式 %q 无效：%w", idx+1, re, err)
			}
			out.DomainRegexes = append(out.DomainRegexes, re)
		case strings.HasPrefix(lower, "ip:") || strings.HasPrefix(lower, "cidr:"):
			val := strings.TrimSpace(line[strings.IndexByte(line, ':')+1:])
			cidr, err := normalizeCIDR(val)
			if err != nil {
				return ParsedRules{}, fmt.Errorf("第 %d 行：%w", idx+1, err)
			}
			out.IPCIDRs = append(out.IPCIDRs, cidr)
		case strings.HasPrefix(lower, "geosite:") || strings.HasPrefix(lower, "geoip:"):
			return ParsedRules{}, fmt.Errorf("第 %d 行：不支持前缀 %q（请使用上方分流模式或 domain:/full:/keyword:/regexp:/IP 规则）", idx+1, line)
		default:
			if cidr, err := normalizeCIDR(line); err == nil {
				out.IPCIDRs = append(out.IPCIDRs, cidr)
				continue
			}
			d := strings.TrimPrefix(line, ".")
			if strings.ContainsAny(d, " \t/*?:") {
				return ParsedRules{}, fmt.Errorf("第 %d 行：规则格式无效 %q（正则请加 regexp:，域名后缀请加 domain:）", idx+1, line)
			}
			out.DomainSuffixes = append(out.DomainSuffixes, d)
		}
	}
	return out, nil
}

func normalizeCIDR(s string) (string, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked().String(), nil
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Is4() {
			return addr.String() + "/32", nil
		}
		return addr.String() + "/128", nil
	}
	if _, ipNet, err := net.ParseCIDR(s); err == nil {
		return ipNet.String(), nil
	}
	return "", fmt.Errorf("无效的 IP 或 CIDR 地址 %q", s)
}
