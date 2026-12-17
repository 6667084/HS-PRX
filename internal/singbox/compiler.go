package singbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	TagDirect          = "direct"
	TagProbeIn         = "hs-probe-in"
	TagTunIn           = "hs-tun-in"
	TagDNSDirect       = "dns-direct"
	TagDNSDirectBackup = "dns-direct-backup"
	TagDNSRemote       = "dns-remote"
	TagDNSHosts        = "dns-hosts"
	TagDNSBootstrap    = "dns-bootstrap"
	RuleGeositePvt   = "geosite-private"
	RuleGeositeGgl   = "geosite-google"
	RuleGeositeCN    = "geosite-cn"
	RuleGeositeTLDCN = "geosite-tld-cn"
	RuleGeositeApple = "geosite-apple@cn"
	RuleGeositeNotCN = "geosite-geolocation-!cn"
	RuleGeositeAds   = "geosite-category-ads-all"
	RuleGeoIPCN      = "geoip-cn"

	defaultAnyTLSIdleCheckInterval = "30s"
	defaultAnyTLSIdleTimeout       = "90s"
	maxAutoWarmAnyTLSNodes         = 8
)

type CompileOptions struct {
	Config           config.Config
	RulesDir         string
	ClashAddr        string
	ClashSecret      string
	ProbeAddr        string
	ProbeSecret      string
	LogLevel         string
	InitialActive    map[string]string // endpointID -> nodeID
	SelfProcessPaths []string          // optional absolute paths of HS-PRX host binaries that bypass TUN hijack-dns & proxy routing for direct probes
}

type CompiledMeta struct {
	EndpointSelectors   map[string]string   // endpointID -> selector outbound tag
	EndpointNodes       map[string][]string // endpointID -> ordered enabled node IDs
	NodeTags            map[string]string   // nodeID -> outbound tag
	LoadedRuleSets      []string
	MissingRuleSets     []string
	FinalDirectFallback bool // true when bypass_cn + final_action=direct degraded safely to proxy because overseas rule-sets are missing
	RemoteDNSEnabled    bool
	RemoteDNSActive     bool // true when active route/DNS rules actually query dns-remote
	TUNActive           bool
	TUNEndpointID       string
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

	rejectIPv6 := cfg.Routing.IPv6Mode == config.IPv6ModeReject

	inbounds := make([]map[string]any, 0, len(cfg.Endpoints)+1)
	outbounds := make([]map[string]any, 0, len(enabledNodeOrder)+len(cfg.Endpoints)+1)
	directOB := map[string]any{
		"type": "direct",
		"tag":  TagDirect,
	}
	if rejectIPv6 {
		// Direct CN / whitelisted domains resolve IPv4-only so broken local IPv6 never stalls direct connections,
		// while top-level default_domain_resolver stays unrestricted for IPv6-only AnyTLS node bootstrap.
		directOB["domain_resolver"] = map[string]any{
			"server":   TagDNSDirect,
			"strategy": "ipv4_only",
		}
	}
	outbounds = append(outbounds, directOB)

	// Identify bound nodes and top-2 primary/backup warm nodes per enabled endpoint so AnyTLS
	// keeps sessions reusable across short idle pauses without spawning idle pools for 100 unused nodes.
	boundNodeSet := make(map[string]struct{}, len(enabledNodeOrder))
	warmNodeSet := make(map[string]struct{}, maxAutoWarmAnyTLSNodes)
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		warmCount := 0
		for _, nid := range cfg.EffectiveEndpointNodeIDs(ep) {
			if _, ok := enabledNodes[nid]; !ok {
				continue
			}
			boundNodeSet[nid] = struct{}{}
			if warmCount < 2 && len(warmNodeSet) < maxAutoWarmAnyTLSNodes {
				warmNodeSet[nid] = struct{}{}
				warmCount++
			}
		}
	}

	// Compile AnyTLS outbounds (tcp_fast_open is explicitly unsupported by sing-box AnyTLS).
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
		_, isBound := boundNodeSet[n.ID]
		_, isWarm := warmNodeSet[n.ID]
		checkInterval := n.IdleSessionCheckInterval
		if checkInterval == "" && isBound {
			checkInterval = defaultAnyTLSIdleCheckInterval
		}
		if checkInterval != "" {
			ob["idle_session_check_interval"] = checkInterval
		}
		idleTimeout := n.IdleSessionTimeout
		if idleTimeout == "" && isBound {
			idleTimeout = defaultAnyTLSIdleTimeout
		}
		if idleTimeout != "" {
			ob["idle_session_timeout"] = idleTimeout
		}
		minIdle := n.MinIdleSession
		if minIdle == 0 && isWarm {
			minIdle = 1
		}
		if minIdle > 0 {
			ob["min_idle_session"] = minIdle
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
			"type":        "mixed",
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
				"interrupt_exist_connections": false,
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
	neededRuleTags := NeededRuleSets(cfg)
	ruleSets := make([]map[string]any, 0, len(neededRuleTags))
	hasRuleSet := map[string]bool{}
	for _, tag := range neededRuleTags {
		if opts.RulesDir == "" {
			meta.MissingRuleSets = append(meta.MissingRuleSets, tag)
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
		} else {
			meta.MissingRuleSets = append(meta.MissingRuleSets, tag)
		}
	}

	boundInboundTags := make([]string, 0, len(boundEndpoints)+1)
	for _, ep := range boundEndpoints {
		boundInboundTags = append(boundInboundTags, EndpointInboundTag(ep.ID))
	}

	// Optional virtual TUN inbound (e.g. Windows Wintun). Routes through the bound endpoint's
	// failover selector pool so node switches and routing/DNS rules apply seamlessly to TUN traffic.
	tunActive := false
	tunEndpointID := ""
	if cfg.TUN.Enabled {
		if len(boundEndpoints) == 0 {
			return nil, nil, fmt.Errorf("无法开启 Wintun TUN 模式：当前没有已启用且绑定可用节点的代理端口（为防止整机断网已阻止启动）")
		}
		targetEpID := strings.TrimSpace(cfg.TUN.EndpointID)
		if targetEpID != "" {
			found := false
			for _, ep := range boundEndpoints {
				if ep.ID == targetEpID {
					found = true
					break
				}
			}
			if !found {
				return nil, nil, fmt.Errorf("无法开启 Wintun TUN 模式：指定的端口 %q 未启用或未绑定可用节点", targetEpID)
			}
			tunEndpointID = targetEpID
		} else {
			tunEndpointID = boundEndpoints[0].ID
		}

		tunAddrs := []string{cfg.TUN.Address}
		if cfg.TUN.EnableIPv6 && !rejectIPv6 && strings.TrimSpace(cfg.TUN.AddressIPv6) != "" {
			tunAddrs = append(tunAddrs, cfg.TUN.AddressIPv6)
		}
		inbounds = append(inbounds, map[string]any{
			"type":           "tun",
			"tag":            TagTunIn,
			"interface_name": cfg.TUN.InterfaceName,
			"address":        tunAddrs,
			"mtu":            cfg.TUN.MTU,
			"auto_route":     cfg.TUN.AutoRouteEnabled(),
			"strict_route":   cfg.TUN.StrictRouteEnabled(),
			"stack":          cfg.TUN.Stack,
		})
		boundInboundTags = append(boundInboundTags, TagTunIn)
		tunActive = true
		meta.TUNActive = true
		meta.TUNEndpointID = tunEndpointID
	}

	epInbounds := func(epID string) []string {
		if tunActive && epID == tunEndpointID {
			return []string{EndpointInboundTag(epID), TagTunIn}
		}
		return []string{EndpointInboundTag(epID)}
	}

	// Collect CN direct domain rule-sets present on disk (cn + .cn + apple@cn).
	cnDirectRuleSets := make([]string, 0, 3)
	for _, tag := range []string{RuleGeositeCN, RuleGeositeTLDCN, RuleGeositeApple} {
		if hasRuleSet[tag] {
			cnDirectRuleSets = append(cnDirectRuleSets, tag)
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

	// Compile manual static hosts (applied both at DNS layer and as pre-sniff route-options override_address).
	customHosts := compileCustomHosts(cfg, rejectIPv6)

	// Build split DNS configuration:
	// - dns-hosts: optional user-defined static domain -> IP mappings (never merges system /etc/hosts).
	// - dns-direct (+ optional dns-direct-backup when auto_failover is enabled): used for outbound bootstrap,
	//   LAN/private, whitelist, CN domains, and unmatched direct traffic when final_action=direct, with automatic per-query fallback.
	// - dns-remote: fast UDP or encrypted DoH/DoH3/DoT detoured strictly through the active proxy pool.
	wantFinalDirect := cfg.Routing.FinalAction == config.FinalActionDirect
	finalDirect := wantFinalDirect
	if wantFinalDirect && cfg.Routing.Mode == config.RouteBypassCN && (!hasRuleSet[RuleGeositeNotCN] || !hasRuleSet[RuleGeositeGgl]) {
		// Fail-safe: bypass_cn with final_action=direct relies on geosite-google and geosite-geolocation-!cn
		// to route overseas traffic through proxy. When either rule-set is missing, fall back safely to proxy
		// catch-all instead of leaking overseas traffic & DNS directly out of the host.
		finalDirect = false
		meta.FinalDirectFallback = true
	}
	backupDirectAddr := ""
	primaryDirectTrim := strings.TrimSpace(cfg.DNS.DirectDNS)
	if cfg.DNS.AutoFailover {
		for _, cand := range cfg.DNS.DirectDNSList {
			cTrim := strings.TrimSpace(cand)
			if cTrim != "" && cTrim != primaryDirectTrim {
				backupDirectAddr = cTrim
				break
			}
		}
	}

	dnsServers := []map[string]any{}
	directBootstrap := ""
	if dnsAddrNeedsBootstrap(primaryDirectTrim) || dnsAddrNeedsBootstrap(backupDirectAddr) {
		dnsServers = append(dnsServers, map[string]any{
			"type": "local",
			"tag":  TagDNSBootstrap,
		})
		directBootstrap = TagDNSBootstrap
	}
	directServer, err := buildDNSServer(TagDNSDirect, primaryDirectTrim, "", directBootstrap)
	if err != nil {
		return nil, nil, fmt.Errorf("compile direct_dns: %w", err)
	}
	dnsServers = append(dnsServers, directServer)

	hasDirectBackup := false
	if backupDirectAddr != "" {
		backupServer, err := buildDNSServer(TagDNSDirectBackup, backupDirectAddr, "", directBootstrap)
		if err != nil {
			return nil, nil, fmt.Errorf("compile direct_dns backup: %w", err)
		}
		dnsServers = append(dnsServers, backupServer)
		hasDirectBackup = true
	}

	if len(customHosts.Predefined) > 0 {
		dnsServers = append(dnsServers, map[string]any{
			"type":       "hosts",
			"tag":        TagDNSHosts,
			"path":       []string{},
			"predefined": customHosts.Predefined,
		})
	}

	dnsRules := []map[string]any{}
	dnsFinal := TagDNSDirect

	// Helper: route matching DNS queries to TagDNSDirect, automatically failing over per-query to
	// TagDNSDirectBackup via sing-box 1.14 evaluate+match_response when a backup direct DNS exists.
	cloneMatcher := func(m map[string]any) map[string]any {
		cp := make(map[string]any, len(m)+4)
		for k, v := range m {
			cp[k] = v
		}
		return cp
	}
	appendDirectDNS := func(matcher map[string]any, tagKey string, acceptNXDomain bool) {
		if !hasDirectBackup {
			r := cloneMatcher(matcher)
			r["server"] = TagDNSDirect
			dnsRules = append(dnsRules, r)
			return
		}
		evTag := "eval-dir-" + tagKey
		evRule := cloneMatcher(matcher)
		evRule["action"] = "evaluate"
		evRule["server"] = TagDNSDirect
		evRule["tag"] = evTag
		evRule["timeout"] = "1.5s"

		// Match ONLY the evaluated response (evTag) + optional inbound scope — never carry over
		// outer response matchers (such as rule_set: ["geoip-cn"] from strict mode) onto okRule/nxRule,
		// because evTag is only populated when evRule actually matched!
		okRule := map[string]any{
			"match_response": evTag,
			"response_rcode": "NOERROR",
			"action":         "respond",
		}
		if inb, ok := matcher["inbound"]; ok {
			okRule["inbound"] = inb
		}

		dnsRules = append(dnsRules, evRule, okRule)
		if acceptNXDomain {
			nxRule := map[string]any{
				"match_response": evTag,
				"response_rcode": "NXDOMAIN",
				"action":         "respond",
			}
			if inb, ok := matcher["inbound"]; ok {
				nxRule["inbound"] = inb
			}
			dnsRules = append(dnsRules, nxRule)
		}

		fbRule := cloneMatcher(matcher)
		fbRule["action"] = "route"
		fbRule["server"] = TagDNSDirectBackup
		dnsRules = append(dnsRules, fbRule)
	}
	appendDirectParsedRules := func(p config.ParsedRules, prefix string) {
		add := func(field string, values []string, key string) {
			if len(values) == 0 {
				return
			}
			appendDirectDNS(map[string]any{field: values}, prefix+"-"+key, true)
		}
		add("domain", p.Domains, "dom")
		add("domain_suffix", p.DomainSuffixes, "suf")
		add("domain_keyword", p.DomainKeywords, "kw")
		add("domain_regex", p.DomainRegexes, "re")
	}

	if primaryPoolTag != "" {
		remoteAddr := strings.TrimSpace(cfg.DNS.RemoteDNS)
		// Pass empty domainResolver for detoured remote DNS so domain-based DoH/DoT resolves over
		// the detoured proxy instead of leaking its hostname to local ISP DNS.
		remoteServer, err := buildDNSServer(TagDNSRemote, remoteAddr, primaryPoolTag, "")
		if err != nil {
			return nil, nil, fmt.Errorf("compile remote_dns: %w", err)
		}
		dnsServers = append(dnsServers, remoteServer)
		if finalDirect {
			dnsFinal = TagDNSDirect
		} else {
			dnsFinal = TagDNSRemote
		}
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
			srv, err := buildDNSServer(tag, remoteAddr, meta.EndpointSelectors[ep.ID], "")
			if err != nil {
				return nil, nil, fmt.Errorf("compile remote_dns for %s: %w", ep.ID, err)
			}
			dnsServers = append(dnsServers, srv)
			epRemoteTag[ep.ID] = tag
		}

		// Mirror route precedence in DNS rules:
		// 0. When IPv6 is rejected, answer AAAA queries from user proxy inbounds with empty NOERROR
		//    immediately (avoids client retries and never affects AnyTLS node bootstrap resolution).
		if rejectIPv6 && len(boundInboundTags) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"inbound":    boundInboundTags,
				"query_type": []string{"AAAA"},
				"action":     "predefined",
				"rcode":      "NOERROR",
			})
		}
		// 1. Blocked domains (custom block list, or blacklist when blacklist_action==block) reject at DNS layer too!
		if !blockParsed.Empty() {
			dnsRules = append(dnsRules, buildDNSRejectRules(blockParsed)...)
		}
		if cfg.Routing.Mode != config.RouteWhitelist && cfg.Routing.BlacklistAction == config.BlacklistActionBlock && !blacklistParsed.Empty() {
			dnsRules = append(dnsRules, buildDNSRejectRules(blacklistParsed)...)
		}
		// 2. Manual custom hosts take precedence over upstream DNS servers (below explicit hard block).
		if len(customHosts.Domains) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"domain": customHosts.Domains,
				"server": TagDNSHosts,
			})
		}
		// 2.5. Enabled custom hosts whose configured addresses were completely filtered out by IPv6/IPv4
		//      strategy return empty NOERROR instead of silently leaking back to upstream DNS.
		if len(customHosts.RejectedDomains) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"domain": customHosts.RejectedDomains,
				"action": "predefined",
				"rcode":  "NOERROR",
			})
		}
		// 3. Force-proxy blacklist domains MUST resolve via remote proxy DNS (never leak to local DNS
		//    even if they also appear in whitelist/CN rules or are queried via internal /dns/query).
		if cfg.Routing.Mode != config.RouteWhitelist && cfg.Routing.BlacklistAction == config.BlacklistActionProxy && !blacklistParsed.Empty() {
			for _, ep := range boundEndpoints {
				dnsRules = append(dnsRules, buildDNSDomainRulesForInbounds(blacklistParsed, epInbounds(ep.ID), epRemoteTag[ep.ID])...)
			}
			dnsRules = append(dnsRules, buildDNSDomainRules(blacklistParsed, TagDNSRemote)...)
		}
		// 4. Explicit custom whitelist resolves via dns-direct (placed before optional ad-block so user
		//    whitelist can override ad-block false positives).
		if !whitelistParsed.Empty() {
			appendDirectParsedRules(whitelistParsed, "wl")
		}
		// 5. Optional ad-block rule-set rejects at DNS layer.
		if cfg.Routing.BlockAds && hasRuleSet[RuleGeositeAds] && len(boundInboundTags) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"inbound":  boundInboundTags,
				"rule_set": []string{RuleGeositeAds},
				"action":   "reject",
				"method":   "default",
				"no_drop":  true,
			})
		}
		// 6. Private domains resolve via dns-direct. Never leak private/intranet domain names to a
		//    public backup DNS resolver when primary fails; only allow fallback if backup is also
		//    local or on a private/LAN IP (and when primary is non-local with backup=local, let NXDOMAIN
		//    fall through to local so intranet hostnames still resolve).
		if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
			if hasDirectBackup && isPrivateOrLocalDNSAddr(backupDirectAddr) {
				acceptNX := primaryDirectTrim == "local" || backupDirectAddr != "local"
				appendDirectDNS(map[string]any{"rule_set": []string{RuleGeositePvt}}, "pvt", acceptNX)
			} else {
				dnsRules = append(dnsRules, map[string]any{
					"rule_set": []string{RuleGeositePvt},
					"server":   TagDNSDirect,
				})
			}
		}
		// 7. In bypass_cn, Google domains resolve via per-endpoint remote DNS BEFORE geosite-cn
		//    (since geosite-cn contains Google CN domains), then CN domains via dns-direct,
		//    then known non-CN domains strictly via per-endpoint remote DNS.
		if cfg.Routing.Mode == config.RouteBypassCN {
			if hasRuleSet[RuleGeositeGgl] {
				for _, ep := range boundEndpoints {
					dnsRules = append(dnsRules, map[string]any{
						"inbound":  epInbounds(ep.ID),
						"rule_set": []string{RuleGeositeGgl},
						"server":   epRemoteTag[ep.ID],
					})
				}
				// Ensure internal /dns/query for Google domains also uses remote DNS (critical when final_action=direct).
				dnsRules = append(dnsRules, map[string]any{
					"rule_set": []string{RuleGeositeGgl},
					"server":   TagDNSRemote,
				})
			}
			if len(cnDirectRuleSets) > 0 {
				appendDirectDNS(map[string]any{"rule_set": cnDirectRuleSets}, "cn", true)
			}
			if hasRuleSet[RuleGeositeNotCN] {
				for _, ep := range boundEndpoints {
					dnsRules = append(dnsRules, map[string]any{
						"inbound":  epInbounds(ep.ID),
						"rule_set": []string{RuleGeositeNotCN},
						"server":   epRemoteTag[ep.ID],
					})
				}
				// Also route internal queries (e.g. GET /dns/query) for known non-CN domains via dns-remote.
				dnsRules = append(dnsRules, map[string]any{
					"rule_set": []string{RuleGeositeNotCN},
					"server":   TagDNSRemote,
				})
			}
		} else if !finalDirect && cfg.DNS.SplitMode == config.DNSSplitCNWhitelist && hasRuleSet[RuleGeositeNotCN] {
			for _, ep := range boundEndpoints {
				dnsRules = append(dnsRules, map[string]any{
					"inbound":  epInbounds(ep.ID),
					"rule_set": []string{RuleGeositeNotCN},
					"server":   epRemoteTag[ep.ID],
				})
			}
			dnsRules = append(dnsRules, map[string]any{
				"rule_set": []string{RuleGeositeNotCN},
				"server":   TagDNSRemote,
			})
		}

		// 8. Domestic/overseas split resolution for remaining unlisted domains:
		//    - When final_action=direct, unmatched traffic routes directly out of the host, so
		//      unmatched domains resolve via direct DNS (with automatic backup fallback if configured).
		//    - When final_action=proxy, honor direct_proxy / cn_whitelist / strict split modes.
		switch {
		case finalDirect:
			if hasDirectBackup {
				appendDirectDNS(map[string]any{}, "final", true)
				dnsFinal = TagDNSDirectBackup
			} else {
				dnsFinal = TagDNSDirect
			}

		case cfg.DNS.SplitMode == config.DNSSplitCNWhitelist && hasRuleSet[RuleGeoIPCN]:
			// Secondary endpoints use their own proxy pool remote DNS with parallel speculative race.
			for idx, ep := range boundEndpoints {
				if idx == 0 {
					continue
				}
				epIn := epInbounds(ep.ID)
				dTag := "eval-direct-" + ep.ID
				rTag := "eval-remote-" + ep.ID
				dnsRules = append(dnsRules,
					map[string]any{
						"inbound": epIn,
						"action":  "evaluate",
						"server":  TagDNSDirect,
						"tag":     dTag,
						"timeout": "1.5s",
					},
					map[string]any{
						"inbound":        epIn,
						"match_response": dTag,
						"response_rcode": "NOERROR",
						"rule_set":       []string{RuleGeoIPCN},
						"action":         "respond",
						"race":           true,
					},
					map[string]any{
						"inbound":     epIn,
						"action":      "evaluate",
						"server":      epRemoteTag[ep.ID],
						"tag":         rTag,
						"speculative": true,
					},
					map[string]any{
						"inbound":        epIn,
						"match_response": rTag,
						"action":         "respond",
					},
				)
			}
			// Primary endpoint + internal DNS queries.
			dnsRules = append(dnsRules,
				map[string]any{
					"action":  "evaluate",
					"server":  TagDNSDirect,
					"tag":     "eval-direct",
					"timeout": "1.5s",
				},
				map[string]any{
					"match_response": "eval-direct",
					"response_rcode": "NOERROR",
					"rule_set":       []string{RuleGeoIPCN},
					"action":         "respond",
					"race":           true,
				},
				map[string]any{
					"action":      "evaluate",
					"server":      TagDNSRemote,
					"tag":         "eval-remote",
					"speculative": true,
				},
				map[string]any{
					"match_response": "eval-remote",
					"action":         "respond",
				},
			)

		case cfg.DNS.SplitMode == config.DNSSplitStrict && hasRuleSet[RuleGeoIPCN]:
			// Zero-leak strict mode: query remote DNS first, re-resolve via dns-direct ONLY when
			// remote response falls inside geoip-cn (china_ip_list); otherwise reuse remote response.
			for idx, ep := range boundEndpoints {
				if idx == 0 {
					continue
				}
				epIn := epInbounds(ep.ID)
				rTag := "eval-remote-" + ep.ID
				dnsRules = append(dnsRules,
					map[string]any{
						"inbound": epIn,
						"action":  "evaluate",
						"server":  epRemoteTag[ep.ID],
						"tag":     rTag,
					},
				)
				appendDirectDNS(map[string]any{
					"inbound":        epIn,
					"match_response": rTag,
					"rule_set":       []string{RuleGeoIPCN},
				}, "strict-"+ep.ID, true)
				dnsRules = append(dnsRules,
					map[string]any{
						"inbound":        epIn,
						"match_response": rTag,
						"action":         "respond",
					},
				)
			}
			dnsRules = append(dnsRules,
				map[string]any{
					"action": "evaluate",
					"server": TagDNSRemote,
					"tag":    "eval-remote",
				},
			)
			appendDirectDNS(map[string]any{
				"match_response": "eval-remote",
				"rule_set":       []string{RuleGeoIPCN},
			}, "strict", true)
			dnsRules = append(dnsRules,
				map[string]any{
					"match_response": "eval-remote",
					"action":         "respond",
				},
			)

		default:
			// Per-endpoint remote DNS routing for secondary endpoints so each endpoint uses its own pool.
			for idx, ep := range boundEndpoints {
				if idx == 0 {
					continue
				}
				dnsRules = append(dnsRules, map[string]any{
					"inbound": epInbounds(ep.ID),
					"server":  epRemoteTag[ep.ID],
				})
			}
		}
	} else {
		if len(customHosts.Domains) > 0 {
			dnsRules = append(dnsRules, map[string]any{
				"domain": customHosts.Domains,
				"server": TagDNSHosts,
			})
		}
		if hasDirectBackup {
			appendDirectDNS(map[string]any{}, "final", true)
			dnsFinal = TagDNSDirectBackup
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

	// Build route rules (fail-closed, literal IPv6 fast-reject before sniff, domain rules before resolve, IP rules after resolve).
	routeRules := make([]map[string]any, 0, 64)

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
			"method":  "default",
			"no_drop": true,
		})
	}

	// 3. Fast-reject literal IPv6 targets BEFORE sniff (avoids 300ms sniff wait and prevents IPv6 timeouts).
	//    When bypass_private is enabled, exclude private/loopback IPv6 via logical AND so local IPv6 remains
	//    accessible while public IPv6 fails immediately without degrading to silent drop.
	if rejectIPv6 && len(boundInboundTags) > 0 {
		if cfg.Routing.BypassPrivate {
			routeRules = append(routeRules, map[string]any{
				"type": "logical",
				"mode": "and",
				"rules": []map[string]any{
					{
						"inbound":    boundInboundTags,
						"ip_version": 6,
					},
					{
						"ip_is_private": true,
						"invert":        true,
					},
				},
				"action":  "reject",
				"method":  "default",
				"no_drop": true,
			})
		} else {
			routeRules = append(routeRules, map[string]any{
				"inbound":    boundInboundTags,
				"ip_version": 6,
				"action":     "reject",
				"method":     "default",
				"no_drop":    true,
			})
		}
	}

	// 3.5. Manual custom hosts route-options BEFORE sniff:
	//      - Only matches connections where the client originally requested the exact domain
	//        (never rewrites literal-IP targets via sniffed SNI).
	//      - Preserves metadata.Domain so downstream block/blacklist/whitelist/geosite rules still
	//        pick the exact intended outbound, then dials the pinned IP while keeping TLS SNI/Host intact.
	if len(boundInboundTags) > 0 && len(customHosts.RouteOverrides) > 0 {
		for _, ov := range customHosts.RouteOverrides {
			routeRules = append(routeRules, map[string]any{
				"inbound":          boundInboundTags,
				"domain":           []string{ov.Domain},
				"action":           "route-options",
				"override_address": ov.OverrideAddr,
			})
		}
	}
	// Reject enabled custom hosts whose addresses were all filtered out by ipv6_mode/strategy
	// so pinned host entries never silently fall back to normal upstream DNS resolution.
	if len(boundInboundTags) > 0 && len(customHosts.RejectedDomains) > 0 {
		routeRules = append(routeRules, map[string]any{
			"inbound": boundInboundTags,
			"domain":  customHosts.RejectedDomains,
			"action":  "reject",
			"method":  "default",
			"no_drop": true,
		})
	}

	// 3.8. When TUN virtual adapter is active, exempt ONLY the HS-PRX host process's own direct
	//      DNS probe traffic (to configured direct DNS server IPs/domains and exact DNS ports) from
	//      TUN hijack-dns and proxy catch-all rules so UDP/53 & DoH/DoT probes hit the real direct
	//      upstream instead of sing-box's in-memory cache (1ms false low latency), while keeping
	//      all other host traffic (subscriptions, webhooks, updates) strictly under user routing/block rules.
	if tunActive && len(opts.SelfProcessPaths) > 0 {
		cleanSelf := make([]string, 0, len(opts.SelfProcessPaths))
		seenSelf := make(map[string]struct{}, len(opts.SelfProcessPaths))
		for _, p := range opts.SelfProcessPaths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if _, dup := seenSelf[p]; dup {
				continue
			}
			seenSelf[p] = struct{}{}
			cleanSelf = append(cleanSelf, p)
		}
		if len(cleanSelf) > 0 {
			routeRules = append(routeRules, buildTUNSelfDirectDNSProbeRules(cleanSelf, cfg)...)
		}
	}

	// 4. Scoped protocol sniffing (avoids 300ms stalls on HTTP CONNECT / SOCKS5h domain connections
	//    and server-first protocols like SSH/SMTP while keeping DNS hijack and IP-target sniffing intact).
	if len(boundInboundTags) > 0 {
		if cfg.DNS.HijackDNS {
			routeRules = append(routeRules, map[string]any{
				"inbound": boundInboundTags,
				"port":    []int{53},
				"action":  "sniff",
				"sniffer": []string{"dns"},
				"timeout": "100ms",
			})
		} else if tunActive {
			// TUN virtual adapter always receives raw UDP/TCP port-53 DNS packets from Windows;
			// sniff + hijack DNS on TagTunIn even when proxy-port HijackDNS is off.
			routeRules = append(routeRules, map[string]any{
				"inbound": []string{TagTunIn},
				"port":    []int{53},
				"action":  "sniff",
				"sniffer": []string{"dns"},
				"timeout": "100ms",
			})
		}
		routeRules = append(routeRules, map[string]any{
			"inbound":    boundInboundTags,
			"ip_version": 4,
			"action":     "sniff",
			"timeout":    "100ms",
		})
		if !rejectIPv6 || cfg.Routing.BypassPrivate {
			routeRules = append(routeRules, map[string]any{
				"inbound":    boundInboundTags,
				"ip_version": 6,
				"action":     "sniff",
				"timeout":    "100ms",
			})
		}
	}

	// 4.5. DNS hijack for raw DNS queries arriving on user proxy ports (and always on TUN).
	if len(boundInboundTags) > 0 {
		if cfg.DNS.HijackDNS {
			routeRules = append(routeRules, map[string]any{
				"inbound":  boundInboundTags,
				"protocol": []string{"dns"},
				"action":   "hijack-dns",
			})
		} else if tunActive {
			routeRules = append(routeRules, map[string]any{
				"inbound":  []string{TagTunIn},
				"protocol": []string{"dns"},
				"action":   "hijack-dns",
			})
		}
	}

	// 5. Custom hard block rules (domains first, then IP rules below after optional resolve) + optional UDP/443 block.
	if len(boundInboundTags) > 0 {
		routeRules = append(routeRules, buildDomainMatcherRules(blockParsed, boundInboundTags, "reject", "")...)
		if cfg.Routing.BlockUDP443 {
			routeRules = append(routeRules, map[string]any{
				"inbound": boundInboundTags,
				"network": []string{"udp"},
				"port":    []int{443},
				"action":  "reject",
				"method":  "default",
				"no_drop": true,
			})
		}
	}

	// Pre-compute whether active IP-phase resolution is needed for the current routing/DNS mode.
	activeCustomIPRules := len(blockParsed.IPCIDRs) > 0 || len(whitelistParsed.IPCIDRs) > 0 ||
		(cfg.Routing.Mode != config.RouteWhitelist && len(blacklistParsed.IPCIDRs) > 0)
	needsIPRules := activeCustomIPRules ||
		(!finalDirect && cfg.Routing.BypassPrivate) ||
		(!finalDirect && cfg.Routing.Mode == config.RouteBypassCN && hasRuleSet[RuleGeoIPCN])
	splitNeedsResolve := !finalDirect &&
		(cfg.DNS.SplitMode == config.DNSSplitStrict || cfg.DNS.SplitMode == config.DNSSplitCNWhitelist) &&
		cfg.Routing.Mode == config.RouteBypassCN &&
		hasRuleSet[RuleGeoIPCN]
	shouldResolve := (cfg.DNS.ResolveForIPRules && needsIPRules) || splitNeedsResolve
	if meta.RemoteDNSEnabled && (shouldResolve || cfg.DNS.HijackDNS || tunActive) {
		meta.RemoteDNSActive = true
	}

	// 6. Domain-phase rules (matched BEFORE any DNS resolution -> zero unnecessary DNS lookups).
	if len(boundEndpoints) > 0 {
		directResolveStrategy := func() string {
			if rejectIPv6 {
				return "ipv4_only"
			}
			return cfg.DNS.Strategy
		}
		// When per-query direct DNS backup is active, resolve matched direct-bound domains through
		// dns.rules (which implements primary -> backup failover) BEFORE routing to TagDirect,
		// because outbound.domain_resolver in sing-box 1.14 only accepts a single static server tag.
		// Proxy-bound domains are never touched, preserving zero extra local RTT on proxy traffic.
		appendDirectRoute := func(matcher map[string]any) {
			if hasDirectBackup {
				res := cloneMatcher(matcher)
				res["action"] = "resolve"
				if st := directResolveStrategy(); st != "" {
					res["strategy"] = st
				}
				routeRules = append(routeRules, res)
			}
			rt := cloneMatcher(matcher)
			rt["action"] = "route"
			rt["outbound"] = TagDirect
			routeRules = append(routeRules, rt)
		}
		appendDirectDomainRules := func(p config.ParsedRules, inbounds []string) {
			rules := buildDomainMatcherRules(p, inbounds, "route", TagDirect)
			if !hasDirectBackup {
				routeRules = append(routeRules, rules...)
				return
			}
			st := directResolveStrategy()
			for _, r := range rules {
				res := cloneMatcher(r)
				delete(res, "outbound")
				res["action"] = "resolve"
				if st != "" {
					res["strategy"] = st
				}
				routeRules = append(routeRules, res, r)
			}
		}
		appendOptionalAdBlock := func() {
			if cfg.Routing.BlockAds && hasRuleSet[RuleGeositeAds] {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositeAds},
					"action":   "reject",
					"method":   "default",
					"no_drop":  true,
				})
			}
		}

		switch cfg.Routing.Mode {
		case config.RouteBypassCN:
			// Custom blacklist domain rules (honors blacklist_action consistently).
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, epInbounds(ep.ID), "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			// Custom whitelist domain rules -> direct (before optional ad-block so users can override false positives).
			appendDirectDomainRules(whitelistParsed, boundInboundTags)
			appendOptionalAdBlock()
			// Private domains -> direct.
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				appendDirectRoute(map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
				})
			}
			// Google domains -> per-endpoint proxy pool BEFORE CN direct rules (geosite-cn contains Google CN domains).
			if hasRuleSet[RuleGeositeGgl] {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, map[string]any{
						"inbound":  epInbounds(ep.ID),
						"rule_set": []string{RuleGeositeGgl},
						"action":   "route",
						"outbound": meta.EndpointSelectors[ep.ID],
					})
				}
			}
			// Mainland China domains (cn + .cn + apple@cn) -> direct.
			if len(cnDirectRuleSets) > 0 {
				appendDirectRoute(map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": cnDirectRuleSets,
				})
			}
			// Known non-CN domains -> per-endpoint proxy pool immediately when no custom IP block/whitelist/blacklist
			// rules need resolved destination IPs checked first (skips unnecessary remote DNS resolve!).
			deferNotCN := shouldResolve && activeCustomIPRules
			if hasRuleSet[RuleGeositeNotCN] && !deferNotCN {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, map[string]any{
						"inbound":  epInbounds(ep.ID),
						"rule_set": []string{RuleGeositeNotCN},
						"action":   "route",
						"outbound": meta.EndpointSelectors[ep.ID],
					})
				}
			}

		case config.RouteWhitelist:
			// Only explicit whitelist + private domains go direct.
			appendDirectDomainRules(whitelistParsed, boundInboundTags)
			appendOptionalAdBlock()
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				appendDirectRoute(map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
				})
			}

		case config.RouteBlacklist:
			// Custom blacklist domain rules -> proxy or block.
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, boundInboundTags, "reject", "")...)
			} else {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, buildDomainMatcherRules(blacklistParsed, epInbounds(ep.ID), "route", meta.EndpointSelectors[ep.ID])...)
				}
			}
			// Direct exceptions + optional ad-block + private domains.
			appendDirectDomainRules(whitelistParsed, boundInboundTags)
			appendOptionalAdBlock()
			if cfg.Routing.BypassPrivate && hasRuleSet[RuleGeositePvt] {
				appendDirectRoute(map[string]any{
					"inbound":  boundInboundTags,
					"rule_set": []string{RuleGeositePvt},
				})
			}
		}

		// 7. Optional DNS resolution before IP rules (runs only when user enables resolve_for_ip_rules
		//    or selects a geoip-cn split DNS mode; default direct_proxy skips this for maximum speed).
		if shouldResolve {
			resolveRule := map[string]any{
				"inbound": boundInboundTags,
				"action":  "resolve",
			}
			if rejectIPv6 {
				resolveRule["strategy"] = "ipv4_only"
			} else if cfg.DNS.Strategy != "" {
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
					routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, epInbounds(ep.ID), "route", meta.EndpointSelectors[ep.ID])...)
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
			// If geolocation-!cn was deferred so custom IP rules could inspect resolved IPs first,
			// route it to proxy now (before geoip-cn) so non-CN domains on CN CDNs still go through proxy.
			if hasRuleSet[RuleGeositeNotCN] && shouldResolve && activeCustomIPRules {
				for _, ep := range boundEndpoints {
					routeRules = append(routeRules, map[string]any{
						"inbound":  epInbounds(ep.ID),
						"rule_set": []string{RuleGeositeNotCN},
						"action":   "route",
						"outbound": meta.EndpointSelectors[ep.ID],
					})
				}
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
					routeRules = append(routeRules, buildIPMatcherRules(blacklistParsed, epInbounds(ep.ID), "route", meta.EndpointSelectors[ep.ID])...)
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

		// 8. Default catch-all for every bound user endpoint: either proxy via its ordered failover
		//    selector (default final_action=proxy) or direct local connection (final_action=direct).
		//    Note: unbound endpoints already rejected at step 2, and global catch-all below remains fail-closed reject.
		if finalDirect {
			if hasDirectBackup && !shouldResolve {
				appendDirectRoute(map[string]any{
					"inbound": boundInboundTags,
				})
			} else {
				routeRules = append(routeRules, map[string]any{
					"inbound":  boundInboundTags,
					"action":   "route",
					"outbound": TagDirect,
				})
			}
		} else {
			for _, ep := range boundEndpoints {
				routeRules = append(routeRules, map[string]any{
					"inbound":  epInbounds(ep.ID),
					"action":   "route",
					"outbound": meta.EndpointSelectors[ep.ID],
				})
			}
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
	if tunActive {
		routeObj["auto_detect_interface"] = true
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

// buildTUNSelfDirectDNSProbeRules builds narrow TUN route rules exempting ONLY HS-PRX's own direct
// DNS probe connections (matching process_path + configured direct DNS server IP/domain + exact port)
// from hijack-dns and proxy catch-all rules, without exempting unrelated host traffic.
func buildTUNSelfDirectDNSProbeRules(selfPaths []string, cfg config.Config) []map[string]any {
	candidates := make([]string, 0, len(cfg.DNS.DirectDNSList)+1)
	if cfg.DNS.DirectDNS != "" {
		candidates = append(candidates, cfg.DNS.DirectDNS)
	}
	candidates = append(candidates, cfg.DNS.DirectDNSList...)

	ipsByPort := map[int][]string{}
	seenIP := map[int]map[string]struct{}{}
	domsByPort := map[int][]string{}
	seenDom := map[int]map[string]struct{}{}
	portSet := map[int]struct{}{}

	addTarget := func(host string, port int) {
		host = strings.TrimSpace(strings.TrimSuffix(host, "."))
		if host == "" || port < 1 || port > 65535 {
			return
		}
		portSet[port] = struct{}{}
		if addr, err := netip.ParseAddr(host); err == nil {
			addr = addr.Unmap()
			cidr := addr.String() + "/32"
			if addr.Is6() {
				cidr = addr.String() + "/128"
			}
			if seenIP[port] == nil {
				seenIP[port] = map[string]struct{}{}
			}
			if _, dup := seenIP[port][cidr]; !dup {
				seenIP[port][cidr] = struct{}{}
				ipsByPort[port] = append(ipsByPort[port], cidr)
			}
			return
		}
		dom := strings.ToLower(host)
		if seenDom[port] == nil {
			seenDom[port] = map[string]struct{}{}
		}
		if _, dup := seenDom[port][dom]; !dup {
			seenDom[port][dom] = struct{}{}
			domsByPort[port] = append(domsByPort[port], dom)
		}
	}

	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" || strings.EqualFold(s, "local") {
			continue
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			addTarget(addr.String(), 53)
			continue
		}
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			continue
		}
		port := 0
		if pStr := u.Port(); pStr != "" {
			if p, pErr := strconv.Atoi(pStr); pErr == nil && p >= 1 && p <= 65535 {
				port = p
			}
		}
		if port == 0 {
			switch strings.ToLower(u.Scheme) {
			case "https", "h3":
				port = 443
			case "tls", "quic":
				port = 853
			case "udp", "tcp":
				port = 53
			default:
				continue
			}
		}
		addTarget(u.Hostname(), port)
	}

	ports := make([]int, 0, len(portSet))
	for p := range portSet {
		ports = append(ports, p)
	}
	slices.Sort(ports)

	rules := make([]map[string]any, 0, len(ports)*2)
	for _, port := range ports {
		if ips := ipsByPort[port]; len(ips) > 0 {
			rules = append(rules, map[string]any{
				"inbound":      []string{TagTunIn},
				"process_path": selfPaths,
				"ip_cidr":      ips,
				"port":         []int{port},
				"action":       "route",
				"outbound":     TagDirect,
			})
		}
		if doms := domsByPort[port]; len(doms) > 0 {
			rules = append(rules, map[string]any{
				"inbound":      []string{TagTunIn},
				"process_path": selfPaths,
				"domain":       doms,
				"port":         []int{port},
				"action":       "route",
				"outbound":     TagDirect,
			})
		}
	}
	return rules
}

func buildDNSRejectRules(p config.ParsedRules) []map[string]any {
	var rules []map[string]any
	add := func(field string, values []string) {
		if len(values) == 0 {
			return
		}
		rules = append(rules, map[string]any{
			field:     values,
			"action":  "reject",
			"method":  "default",
			"no_drop": true,
		})
	}
	add("domain", p.Domains)
	add("domain_suffix", p.DomainSuffixes)
	add("domain_keyword", p.DomainKeywords)
	add("domain_regex", p.DomainRegexes)
	return rules
}

func buildDNSDomainRules(p config.ParsedRules, serverTag string) []map[string]any {
	return buildDNSDomainRulesForInbounds(p, nil, serverTag)
}

func buildDNSDomainRulesForInbounds(p config.ParsedRules, inboundTags []string, serverTag string) []map[string]any {
	var rules []map[string]any
	add := func(field string, values []string) {
		if len(values) == 0 {
			return
		}
		r := map[string]any{
			field:    values,
			"server": serverTag,
		}
		if len(inboundTags) > 0 {
			r["inbound"] = inboundTags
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
		if action == "reject" {
			r["method"] = "default"
			r["no_drop"] = true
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
	if action == "reject" {
		r["method"] = "default"
		r["no_drop"] = true
	}
	if outbound != "" {
		r["outbound"] = outbound
	}
	return []map[string]any{r}
}

type hostRouteOverride struct {
	Domain       string
	OverrideAddr string
}

type compiledCustomHosts struct {
	Predefined      map[string]any
	Domains         []string
	RejectedDomains []string
	RouteOverrides  []hostRouteOverride
}

// NeededRuleSets returns the ordered list of .srs rule-set tags required by cfg.
func NeededRuleSets(cfg config.Config) []string {
	allRuleTags := []string{
		RuleGeositePvt,
		RuleGeositeGgl,
		RuleGeositeCN,
		RuleGeositeTLDCN,
		RuleGeositeApple,
		RuleGeositeNotCN,
		RuleGeositeAds,
		RuleGeoIPCN,
	}
	neededSet := make(map[string]struct{}, len(allRuleTags))
	addNeededRule := func(tags ...string) {
		for _, t := range tags {
			neededSet[t] = struct{}{}
		}
	}
	if cfg.Routing.BypassPrivate {
		addNeededRule(RuleGeositePvt)
	}
	if cfg.Routing.BlockAds {
		addNeededRule(RuleGeositeAds)
	}
	if cfg.Routing.Mode == config.RouteBypassCN {
		addNeededRule(
			RuleGeositeGgl,
			RuleGeositeCN,
			RuleGeositeTLDCN,
			RuleGeositeApple,
			RuleGeositeNotCN,
			RuleGeoIPCN,
		)
	}
	if cfg.Routing.FinalAction != config.FinalActionDirect && (cfg.DNS.SplitMode == config.DNSSplitStrict || cfg.DNS.SplitMode == config.DNSSplitCNWhitelist) {
		addNeededRule(RuleGeoIPCN)
		if cfg.DNS.SplitMode == config.DNSSplitCNWhitelist {
			addNeededRule(RuleGeositeNotCN)
		}
	}
	out := make([]string, 0, len(neededSet))
	for _, tag := range allRuleTags {
		if _, ok := neededSet[tag]; ok {
			out = append(out, tag)
		}
	}
	return out
}

func compileCustomHosts(cfg config.Config, rejectIPv6 bool) compiledCustomHosts {
	out := compiledCustomHosts{
		Predefined: map[string]any{},
	}
	if len(cfg.DNS.Hosts) == 0 {
		return out
	}
	preferV6 := cfg.DNS.Strategy == "prefer_ipv6" || cfg.DNS.Strategy == "ipv6_only"
	onlyV6 := cfg.DNS.Strategy == "ipv6_only"
	onlyV4 := cfg.DNS.Strategy == "ipv4_only"

	for _, entry := range cfg.DNS.Hosts {
		if !entry.Enabled {
			continue
		}
		dom := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(entry.Domain), "."))
		if dom == "" {
			continue
		}
		var v4s, v6s, allowed []string
		for _, rawAddr := range entry.Addresses {
			addr, err := netip.ParseAddr(strings.TrimSpace(rawAddr))
			if err != nil || !addr.IsValid() {
				continue
			}
			addr = addr.Unmap()
			if addr.Is6() {
				if onlyV4 {
					continue
				}
				if rejectIPv6 && (!cfg.Routing.BypassPrivate || !isPrivateOrLocalAddr(addr)) {
					continue
				}
				v6s = append(v6s, addr.String())
				allowed = append(allowed, addr.String())
			} else {
				if onlyV6 {
					continue
				}
				v4s = append(v4s, addr.String())
				allowed = append(allowed, addr.String())
			}
		}
		if len(allowed) == 0 {
			// Record explicitly so DNS & route layers fail closed instead of falling back to normal DNS.
			out.RejectedDomains = append(out.RejectedDomains, dom)
			continue
		}
		out.Predefined[dom] = allowed
		out.Domains = append(out.Domains, dom)

		overrideIP := ""
		switch {
		case preferV6 && len(v6s) > 0:
			overrideIP = v6s[0]
		case len(v4s) > 0:
			overrideIP = v4s[0]
		case len(v6s) > 0:
			overrideIP = v6s[0]
		}
		if overrideIP != "" {
			out.RouteOverrides = append(out.RouteOverrides, hostRouteOverride{
				Domain:       dom,
				OverrideAddr: overrideIP,
			})
		}
	}
	return out
}

func isPrivateOrLocalAddr(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast()
}

func isPrivateOrLocalDNSAddr(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "local" {
		return true
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return isPrivateOrLocalAddr(addr.Unmap())
	}
	if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
		if addr, err := netip.ParseAddr(u.Hostname()); err == nil {
			return isPrivateOrLocalAddr(addr.Unmap())
		}
	}
	return false
}

func dnsAddrNeedsBootstrap(rawAddr string) bool {
	s := strings.TrimSpace(rawAddr)
	if s == "" || s == "local" {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return net.ParseIP(u.Hostname()) == nil
}

// CompileFingerprint computes a deterministic SHA-256 fingerprint of the effective sing-box data-plane
// configuration (excluding ephemeral Clash/Probe ports, secrets, and InitialActive selector state,
// and including loaded .srs rule-set sizes/mtimes) so Engine.UpdateConfigSmart can skip core restarts
// whenever a config change produces the exact same sing-box runtime config.
func CompileFingerprint(cfg config.Config, rulesDir string) (string, error) {
	raw, meta, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:1",
		ClashSecret: "fp-clash",
		ProbeAddr:   "127.0.0.1:2",
		ProbeSecret: "fp-probe",
		LogLevel:    "warn",
	})
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, _ = h.Write(raw)
	if meta != nil && rulesDir != "" {
		for _, tag := range meta.LoadedRuleSets {
			p := filepath.Join(rulesDir, tag+".srs")
			if info, statErr := os.Stat(p); statErr == nil {
				_, _ = fmt.Fprintf(h, "\nrs:%s:%d:%d", tag, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
