package singbox

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	TagDirect      = "direct"
	TagProbeIn     = "hs-probe-in"
	TagDNSDirect   = "dns-direct"
	TagDNSRemote   = "dns-remote"
	RuleGeositeCN  = "geosite-cn"
	RuleGeoIPCN    = "geoip-cn"
	RuleGeositePvt = "geosite-private"
)

type CompileOptions struct {
	Config        config.Config
	RulesDir      string
	ClashAddr     string
	ClashSecret   string
	ProbeAddr     string
	ProbeSecret   string
	LogLevel      string
	InitialActive map[string]string // endpointID -> nodeID
}

type CompiledMeta struct {
	EndpointSelectors map[string]string   // endpointID -> selector outbound tag
	EndpointNodes     map[string][]string // endpointID -> ordered enabled node IDs
	NodeTags          map[string]string   // nodeID -> outbound tag
	LoadedRuleSets    []string
	RemoteDNSEnabled  bool
}

func NodeTag(nodeID string) string {
	return "node-" + nodeID
}

func EndpointInboundTag(epID string) string {
	return "ep-" + epID
}

func EndpointPoolTag(epID string) string {
	return "pool-" + epID
}

func Compile(opts CompileOptions) ([]byte, *CompiledMeta, error) {
	cfg := opts.Config
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}

	logLevel := opts.LogLevel
	if logLevel == "" {
		logLevel = "warn"
	}

	meta := &CompiledMeta{
		EndpointSelectors: map[string]string{},
		EndpointNodes:     map[string][]string{},
		NodeTags:          map[string]string{},
	}

	enabledNodes := make(map[string]config.Node)
	enabledNodeOrder := make([]config.Node, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		if !n.Enabled {
			continue
		}
		enabledNodes[n.ID] = n
		enabledNodeOrder = append(enabledNodeOrder, n)
		meta.NodeTags[n.ID] = NodeTag(n.ID)
	}

	inbounds := make([]map[string]any, 0, len(cfg.Endpoints)+1)
	outbounds := make([]map[string]any, 0, len(enabledNodeOrder)+len(cfg.Endpoints)+1)
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  TagDirect,
	})

	// Compile AnyTLS outbounds.
	for _, n := range enabledNodeOrder {
		tlsCfg := map[string]any{
			"enabled":  true,
			"insecure": n.Insecure,
		}
		if n.SNI != "" && net.ParseIP(n.SNI) == nil {
			tlsCfg["server_name"] = n.SNI
		}
		if len(n.ALPN) > 0 {
			tlsCfg["alpn"] = n.ALPN
		}
		if n.Fingerprint != "" {
			tlsCfg["utls"] = map[string]any{
				"enabled":     true,
				"fingerprint": n.Fingerprint,
			}
		}

		ob := map[string]any{
			"type":        "anytls",
			"tag":         NodeTag(n.ID),
			"server":      n.Server,
			"server_port": n.Port,
			"password":    n.Password,
			"tls":         tlsCfg,
		}
		if n.IdleSessionCheckInterval != "" {
			ob["idle_session_check_interval"] = n.IdleSessionCheckInterval
		}
		if n.IdleSessionTimeout != "" {
			ob["idle_session_timeout"] = n.IdleSessionTimeout
		}
		if n.MinIdleSession > 0 {
			ob["min_idle_session"] = n.MinIdleSession
		}
		outbounds = append(outbounds, ob)
	}

	// Internal loopback probe inbound authenticated per node tag.
	if opts.ProbeAddr != "" && opts.ProbeSecret != "" && len(enabledNodeOrder) > 0 {
		host, portStr, err := net.SplitHostPort(opts.ProbeAddr)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid probe addr %q: %w", opts.ProbeAddr, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid probe port %q: %w", portStr, err)
		}
		probeUsers := make([]map[string]string, 0, len(enabledNodeOrder))
		for _, n := range enabledNodeOrder {
			probeUsers = append(probeUsers, map[string]string{
				"username": NodeTag(n.ID),
				"password": opts.ProbeSecret,
			})
		}
		inbounds = append(inbounds, map[string]any{
			"type":        "http",
			"tag":         TagProbeIn,
			"listen":      host,
			"listen_port": port,
			"users":       probeUsers,
		})
	}

	// Compile user proxy endpoints + per-endpoint selectors.
	var boundEndpoints []config.Endpoint
	var unboundEndpoints []config.Endpoint
	primaryPoolTag := ""

	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}

		inType := ep.Protocol
		if inType == config.ProtocolSOCKS5 {
			inType = "socks"
		}
		inb := map[string]any{
			"type":        inType,
			"tag":         EndpointInboundTag(ep.ID),
			"listen":      ep.Listen,
			"listen_port": ep.Port,
		}
		if ep.Auth.Enabled {
			inb["users"] = []map[string]string{
				{
					"username": ep.Auth.Username,
					"password": ep.Auth.Password,
				},
			}
		}
		inbounds = append(inbounds, inb)

		var epNodeIDs []string
		var epNodeTags []string
		for _, nid := range cfg.EffectiveEndpointNodeIDs(ep) {
			if _, ok := enabledNodes[nid]; ok {
				epNodeIDs = append(epNodeIDs, nid)
				epNodeTags = append(epNodeTags, NodeTag(nid))
			}
		}
		meta.EndpointNodes[ep.ID] = epNodeIDs
		if len(epNodeTags) > 0 {
			poolTag := EndpointPoolTag(ep.ID)
			defaultTag := epNodeTags[0]
			if opts.InitialActive != nil {
				if preferredID, ok := opts.InitialActive[ep.ID]; ok {
					prefTag := NodeTag(preferredID)
					for _, t := range epNodeTags {
						if t == prefTag {
							defaultTag = prefTag
							break
						}
					}
				}
			}
			outbounds = append(outbounds, map[string]any{
				"type":                        "selector",
				"tag":                         poolTag,
				"outbounds":                   epNodeTags,
				"default":                     defaultTag,
				"interrupt_exist_connections": true,
			})
			meta.EndpointSelectors[ep.ID] = poolTag
			boundEndpoints = append(boundEndpoints, ep)
			if primaryPoolTag == "" {
				primaryPoolTag = poolTag
			}
		} else {
			unboundEndpoints = append(unboundEndpoints, ep)
		}
	}

	// Detect installed local binary rule-sets (.srs regular files only).
	ruleSets := make([]map[string]any, 0, 3)
	hasRuleSet := map[string]bool{}
	for _, tag := range []string{RuleGeositePvt, RuleGeositeCN, RuleGeoIPCN} {
		if opts.RulesDir == "" {
			continue
		}
		p := filepath.Join(opts.RulesDir, tag+".srs")
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			ruleSets = append(ruleSets, map[string]any{
				"type":   "local",
				"tag":    tag,
				"format": "binary",
				"path":   p,
			})
			hasRuleSet[tag] = true
			meta.LoadedRuleSets = append(meta.LoadedRuleSets, tag)
		}
	}

	// Parse custom routing lists.
	whitelistParsed, err := config.ParseRuleLines(cfg.Routing.Whitelist)
	if err != nil {
		return nil, nil, err
	}
	blacklistParsed, err := config.ParseRuleLines(cfg.Routing.Blacklist)
	if err != nil {
		return nil, nil, err
	}
	blockParsed, err := config.ParseRuleLines(cfg.Routing.Block)
	if err != nil {
		return nil, nil, err
	}

	// Build leak-free split DNS configuration.
	// - dns-direct: used ONLY for outbound bootstrap, LAN/private, whitelist, and CN domains (in bypass_cn).
	// - dns-remote: encrypted DoH/DoT/UDP detoured strictly through the active proxy pool (zero ISP DNS leak!).
	dnsServers := []map[string]any{}
	directServer, err := buildDNSServer(TagDNSDirect, cfg.DNS.DirectDNS, "", "")
	if err != nil {
		return nil, nil, fmt.Errorf("compile direct_dns: %w", err)
	}
	dnsServers = append(dnsServers, directServer)

	dnsRules := []map[string]any{}
	dnsFinal := TagDNSDirect

	if primaryPoolTag != "" {
		remoteAddr := strings.TrimSpace(cfg.DNS.RemoteDNS)
		remoteServer, err := buildDNSServer(TagDNSRemote, remoteAddr, primaryPoolTag, TagDNSDirect)
		if err != nil {
			return nil, nil, fmt.Errorf("compile remote_dns: %w", err)
		}
		dnsServers = append(dnsServers, remoteServer)
		dnsFinal = TagDNSRemote
		meta.RemoteDNSEnabled = true

		// Per-endpoint remote DNS servers when multiple bound endpoints exist, so an outage on
		// endpoint #1 never disrupts DNS resolution for healthy endpoint #2.
		epRemoteTag := map[string]string{}
		for idx, ep := range boundEndpoints {
			if idx == 0 {
				epRemoteTag[ep.ID] = TagDNSRemote
				continue
			}
			tag := TagDNSRemote + "-" + ep.ID
			srv, err := buildDNSServer(tag, remoteAddr, meta.EndpointSelectors[ep.ID], TagDNSDirect)
			if err != nil {
				return nil, nil, fmt.Errorf("compile remote_dns for %s: %w", ep.ID, err)
			}
			dnsServers = append(dnsServers, srv)
			epRemoteTag[ep.ID] = tag
		}

		// Mirror route precedence in DNS rules:
		// 0. Blocked domains (block list, or blacklist when blacklist_action==block) reject at DNS layer too!
		if !blockParsed.Empty() {
			dnsRules = append(dnsRules, buildDNSRejectRules(blockParsed)...)
		}
		if cfg.Routing.Mode != config.RouteWhitelist && cfg.Routing.BlacklistAction == config.BlacklistActionBlock && !blacklistParsed.Empty() {
			dnsRules = append(dnsRules, buildDNSRejectRules(blacklistParsed)...)
		}
		// 1. Force-proxy blacklist domains MUST resolve via remote proxy DNS (never leak to local DNS
		//    even if they also appear in whitelist/CN rules).
		if cfg.Routing.Mode != config.RouteWhitelist && cfg.Routing.BlacklistAction == config.BlacklistActionProxy && !blacklistParsed.Empty() {
			for _, ep := range boundEndpoints {
				dnsRules = append(dnsRules, buildDNSDomainRulesForInbound(blacklistParsed, EndpointInboundTag(ep.ID), epRemoteTag[ep.ID])...)
			}
		}
		// 2. Direct domains (whitelist, private, and CN in bypass_cn) resolve via dns-direct.
		if !whitelistParsed.Empty() {
			dnsRules = append(dnsRules, buildDNSDomainRules(whitelistParsed, TagDNSDirect)...)
		}
		if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
			dnsRules = append(dnsRules, map[string]any{
				"rule_set": []string{RuleGeositePvt},
				"server":   TagDNSDirect,
			})
		}
		if cfg.Routing.Mode == config.RouteBypassCN && hasRuleSet[RuleGeositeCN] {
			dnsRules = append(dnsRules, map[string]any{
				"rule_set": []string{RuleGeositeCN},
				"server":   TagDNSDirect,
			})
		}
		// 3. Per-endpoint remote DNS routing for secondary endpoints so each endpoint uses its own pool.
		for idx, ep := range boundEndpoints {
			if idx == 0 {
				continue
			}
			dnsRules = append(dnsRules, map[string]any{
				"inbound": []string{EndpointInboundTag(ep.ID)},
				"server":  epRemoteTag[ep.ID],
			})
		}
	}

	dnsObj := map[string]any{
		"servers": dnsServers,
		"final":   dnsFinal,
	}
	if len(dnsRules) > 0 {
		dnsObj["rules"] = dnsRules
	}
	if cfg.DNS.Strategy != "" {
		dnsObj["strategy"] = cfg.DNS.Strategy
	}
	if cfg.DNS.CacheCapacity > 0 {
		dnsObj["cache_capacity"] = cfg.DNS.CacheCapacity
	}
	if cfg.DNS.OptimisticCache {
		dnsObj["optimistic"] = true
	}

	// Build route rules (fail-closed, domain rules before resolve, IP rules after resolve).
	routeRules := make([]map[string]any, 0, 48)
	routeRules = append(routeRules, map[string]any{
		"action": "sniff",
	})

	// 1. Probe inbound always routes strictly to the exact requested node outbound.
	if opts.ProbeAddr != "" && opts.ProbeSecret != "" {
		for _, n := range enabledNodeOrder {
			tag := NodeTag(n.ID)
			routeRules = append(routeRules, map[string]any{
				"inbound":   []string{TagProbeIn},
				"auth_user": []string{tag},
				"action":    "route",
				"outbound":  tag,
			})
		}
	}

	// 2. Endpoints with 0 bound nodes reject immediately BEFORE any direct bypass rules (fail-closed!).
	if len(unboundEndpoints) > 0 {
		unboundTags := make([]string, 0, len(unboundEndpoints))
		for _, ep := range unboundEndpoints {
			unboundTags = append(unboundTags, EndpointInboundTag(ep.ID))
		}
		routeRules = append(routeRules, map[string]any{
			"inbound": unboundTags,
			"action":  "reject",
		})
	}

	boundInboundTags := make([]string, 0, len(boundEndpoints))
	for _, ep := range boundEndpoints {
		boundInboundTags = append(boundInboundTags, EndpointInboundTag(ep.ID))
	}

	// 3. DNS hijack for raw DNS queries arriving on user proxy ports (prevents direct ISP DNS leaks!).
	if cfg.DNS.HijackDNS && len(boundInboundTags) > 0 {
		routeRules = append(routeRules, map[string]any{
			"inbound":  boundInboundTags,
			"protocol": []string{"dns"},
			"action":   "hijack-dns",
		})
	}

	// 4. Custom block rules (domains first, then IP rules below after optional resolve).
	if len(boundInboundTags) > 0 {
		routeRules = append(routeRules, buildDomainMatcherRules(blockParsed, boundInboundTags, "reject", "")...)
	}

	// 5. Domain-phase rules (matched BEFORE any DNS resolution -> zero unnecessary DNS lookups).
	if len(boundEndpoints) > 0 {
		switch cfg.Routing.Mode {
		case config.RouteBypassCN:
			// Custom blacklist domain rules (honors blacklist_action consistently).
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, []string{EndpointInboundTag(ep.ID)}, "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			// Custom whitelist domain rules -> direct.
			routeRules = append(routeRules, buildDomainMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			// Private domains -> direct.
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
					"action":   "route",
					"outbound": TagDirect,
				})
			}
			// Mainland China domains -> direct.
			if hasRuleSet[RuleGeositeCN] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositeCN},
					"action":   "route",
					"outbound": TagDirect,
				})
			}

		case config.RouteWhitelist:
			// Only explicit whitelist + private domains go direct.
			routeRules = append(routeRules, buildDomainMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
					"action":   "route",
					"outbound": TagDirect,
				})
			}

		case config.RouteBlacklist:
			// Custom blacklist domain rules -> proxy or block.
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, []string{EndpointInboundTag(ep.ID)}, "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			// Direct exceptions + private domains.
			routeRules = append(routeRules, buildDomainMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
					"action":   "route",
					"outbound": TagDirect,
				})
			}
		}

		// 6. Optional leak-free DNS resolution before IP rules (uses split DNS: non-CN resolves via dns-remote over proxy!).
		needsIPRules := len(blockParsed.IPCIDRs) > 0 ||
			len(whitelistParsed.IPCIDRs) > 0 ||
			len(blacklistParsed.IPCIDRs) > 0 ||
			cfg.Routing.BypassPrivate ||
			(cfg.Routing.Mode == config.RouteBypassCN && hasRuleSet[RuleGeoIPCN])
		if cfg.DNS.ResolveForIPRules && needsIPRules {
			resolveRule := map[string]any{
				"inbound": boundInboundTags,
				"action":  "resolve",
			}
			if cfg.DNS.Strategy != "" {
				resolveRule["strategy"] = cfg.DNS.Strategy
			}
			routeRules = append(routeRules, resolveRule)
		}

		// 7. IP-phase rules (evaluated on literal IPs and resolved destination IPs).
		routeRules = append(routeRules, buildIPMatcherRules(blockParsed, boundInboundTags, "reject", "")...)

		switch cfg.Routing.Mode {
		case config.RouteBypassCN:
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, []string{EndpointInboundTag(ep.ID)}, "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			routeRules = append(routeRules, buildIPMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			if cfg.Routing.BypassPrivate {
				routeRules = append(routeRules, map[string]any{
					"inbound":       boundInboundTags,
					"ip_is_private": true,
					"action":        "route",
					"outbound":      TagDirect,
				})
			}
			if hasRuleSet[RuleGeoIPCN] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeoIPCN},
					"action":   "route",
					"outbound": TagDirect,
				})
			}

		case config.RouteWhitelist:
			routeRules = append(routeRules, buildIPMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			if cfg.Routing.BypassPrivate {
				routeRules = append(routeRules, map[string]any{
					"inbound":       boundInboundTags,
					"ip_is_private": true,
					"action":        "route",
					"outbound":      TagDirect,
				})
			}

		case config.RouteBlacklist:
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, []string{EndpointInboundTag(ep.ID)}, "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			routeRules = append(routeRules, buildIPMatcherRules(whitelistParsed, boundInboundTags, "route", TagDirect)...)
			if cfg.Routing.BypassPrivate {
				routeRules = append(routeRules, map[string]any{
					"inbound":       boundInboundTags,
					"ip_is_private": true,
					"action":        "route",
					"outbound":      TagDirect,
				})
			}
		}

		// 8. Default catch-all for every bound user endpoint: proxy via its ordered failover selector (unmatched -> proxy!).
		for _, ep := range boundEndpoints {
			routeRules = append(routeRules, map[string]any{
				"inbound":  []string{EndpointInboundTag(ep.ID)},
				"action":   "route",
				"outbound": meta.EndpointSelectors[ep.ID],
			})
		}
	}

	// Fail-closed final catch-all rule so unknown/unexpected traffic never leaks direct.
	routeRules = append(routeRules, map[string]any{
		"action": "reject",
	})

	routeObj := map[string]any{
		"rules":                   routeRules,
		"default_domain_resolver": TagDNSDirect,
	}
	if len(ruleSets) > 0 {
		routeObj["rule_set"] = ruleSets
	}

	doc := map[string]any{
		"log": map[string]any{
			"level":     logLevel,
			"timestamp": true,
		},
		"dns":       dnsObj,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route":     routeObj,
	}

	if opts.ClashAddr != "" {
		clash := map[string]any{
			"external_controller": opts.ClashAddr,
		}
		if opts.ClashSecret != "" {
			clash["secret"] = opts.ClashSecret
		}
		doc["experimental"] = map[string]any{
			"clash_api": clash,
		}
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("marshal sing-box config: %w", err)
	}
	return raw, meta, nil
}

func buildDNSServer(tag, rawAddr, detour, domainResolver string) (map[string]any, error) {
	s := strings.TrimSpace(rawAddr)
	if s == "local" {
		return map[string]any{
			"type": "local",
			"tag":  tag,
		}, nil
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		srv := map[string]any{
			"type":        "udp",
			"tag":         tag,
			"server":      addr.String(),
			"server_port": 53,
		}
		if detour != "" {
			srv["detour"] = detour
		}
		return srv, nil
	}

	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid DNS address %q", rawAddr)
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	port := 0
	if pStr := u.Port(); pStr != "" {
		p, err := strconv.Atoi(pStr)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid DNS port in %q", rawAddr)
		}
		port = p
	}

	srv := map[string]any{
		"type":   scheme,
		"tag":    tag,
		"server": host,
	}
	if port > 0 {
		srv["server_port"] = port
	}
	if (scheme == "https" || scheme == "h3") && u.Path != "" && u.Path != "/" {
		srv["path"] = u.Path
	}
	if detour != "" {
		srv["detour"] = detour
	}
	// If DNS server uses a domain name instead of literal IP, specify direct bootstrap resolver to avoid circular resolution.
	if net.ParseIP(host) == nil && domainResolver != "" {
		srv["domain_resolver"] = domainResolver
	}
	return srv, nil
}

func buildDNSRejectRules(p config.ParsedRules) []map[string]any {
	var rules []map[string]any
	add := func(field string, values []string) {
		if len(values) == 0 {
			return
		}
		rules = append(rules, map[string]any{
			field:    values,
			"action": "reject",
		})
	}
	add("domain", p.Domains)
	add("domain_suffix", p.DomainSuffixes)
	add("domain_keyword", p.DomainKeywords)
	add("domain_regex", p.DomainRegexes)
	return rules
}

func buildDNSDomainRules(p config.ParsedRules, serverTag string) []map[string]any {
	return buildDNSDomainRulesForInbound(p, "", serverTag)
}

func buildDNSDomainRulesForInbound(p config.ParsedRules, inboundTag, serverTag string) []map[string]any {
	var rules []map[string]any
	add := func(field string, values []string) {
		if len(values) == 0 {
			return
		}
		r := map[string]any{
			field:    values,
			"server": serverTag,
		}
		if inboundTag != "" {
			r["inbound"] = []string{inboundTag}
		}
		rules = append(rules, r)
	}
	add("domain", p.Domains)
	add("domain_suffix", p.DomainSuffixes)
	add("domain_keyword", p.DomainKeywords)
	add("domain_regex", p.DomainRegexes)
	return rules
}

func buildDomainMatcherRules(p config.ParsedRules, inbounds []string, action, outbound string) []map[string]any {
	var rules []map[string]any
	add := func(field string, values []string) {
		if len(values) == 0 {
			return
		}
		r := map[string]any{
			"inbound": inbounds,
			field:     values,
			"action":  action,
		}
		if outbound != "" {
			r["outbound"] = outbound
		}
		rules = append(rules, r)
	}
	add("domain", p.Domains)
	add("domain_suffix", p.DomainSuffixes)
	add("domain_keyword", p.DomainKeywords)
	add("domain_regex", p.DomainRegexes)
	return rules
}

func buildIPMatcherRules(p config.ParsedRules, inbounds []string, action, outbound string) []map[string]any {
	if len(p.IPCIDRs) == 0 {
		return nil
	}
	r := map[string]any{
		"inbound": inbounds,
		"ip_cidr": p.IPCIDRs,
		"action":  action,
	}
	if outbound != "" {
		r["outbound"] = outbound
	}
	return []map[string]any{r}
}
