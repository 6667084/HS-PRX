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
				return ParsedRules{}, fmt.Errorf("line %d: empty full: domain", idx+1)
			}
			out.Domains = append(out.Domains, d)
		case strings.HasPrefix(lower, "domain:"):
			d := strings.TrimPrefix(strings.TrimSpace(line[7:]), ".")
			if d == "" {
				return ParsedRules{}, fmt.Errorf("line %d: empty domain: suffix", idx+1)
			}
			out.DomainSuffixes = append(out.DomainSuffixes, d)
		case strings.HasPrefix(lower, "keyword:"):
			kw := strings.TrimSpace(line[8:])
			if kw == "" {
				return ParsedRules{}, fmt.Errorf("line %d: empty keyword:", idx+1)
			}
			out.DomainKeywords = append(out.DomainKeywords, kw)
		case strings.HasPrefix(lower, "regexp:"):
			re := strings.TrimSpace(line[7:])
			if re == "" {
				return ParsedRules{}, fmt.Errorf("line %d: empty regexp:", idx+1)
			}
			if _, err := regexp.Compile(re); err != nil {
				return ParsedRules{}, fmt.Errorf("line %d: invalid regexp %q: %w", idx+1, re, err)
			}
			out.DomainRegexes = append(out.DomainRegexes, re)
		case strings.HasPrefix(lower, "ip:") || strings.HasPrefix(lower, "cidr:"):
			val := strings.TrimSpace(line[strings.IndexByte(line, ':')+1:])
			cidr, err := normalizeCIDR(val)
			if err != nil {
				return ParsedRules{}, fmt.Errorf("line %d: %w", idx+1, err)
			}
			out.IPCIDRs = append(out.IPCIDRs, cidr)
		case strings.HasPrefix(lower, "geosite:") || strings.HasPrefix(lower, "geoip:"):
			return ParsedRules{}, fmt.Errorf("line %d: unsupported prefix in %q (use routing modes or domain:/full:/keyword:/regexp:/IP rules)", idx+1, line)
		default:
			if cidr, err := normalizeCIDR(line); err == nil {
				out.IPCIDRs = append(out.IPCIDRs, cidr)
				continue
			}
			d := strings.TrimPrefix(line, ".")
			if strings.ContainsAny(d, " \t/*?:") {
				return ParsedRules{}, fmt.Errorf("line %d: invalid rule %q (use regexp: for patterns or domain: for suffixes)", idx+1, line)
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
	return "", fmt.Errorf("invalid IP/CIDR %q", s)
}
