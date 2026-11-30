package singbox

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	TagDirect      = "direct"
	TagProbeIn     = "hs-probe-in"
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
	enabledEndpoints := make([]config.Endpoint, 0, len(cfg.Endpoints))
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		enabledEndpoints = append(enabledEndpoints, ep)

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
		for _, nid := range ep.NodeIDs {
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
		}
	}

	// Detect installed local binary rule-sets (.srs).
	ruleSets := make([]map[string]any, 0, 3)
	hasRuleSet := map[string]bool{}
	for _, tag := range []string{RuleGeositePvt, RuleGeositeCN, RuleGeoIPCN} {
		if opts.RulesDir == "" {
			continue
		}
		p := filepath.Join(opts.RulesDir, tag+".srs")
		if info, err := os.Stat(p); err == nil && info.Size() > 0 {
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

	// Build route rules.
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

	routeRules := make([]map[string]any, 0, 32)
	routeRules = append(routeRules, map[string]any{
		"action": "sniff",
	})

	// Probe inbound always routes strictly to the requested node outbound.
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

	// Custom block rules apply across all user endpoints.
	userInboundTags := make([]string, 0, len(enabledEndpoints))
	for _, ep := range enabledEndpoints {
		userInboundTags = append(userInboundTags, EndpointInboundTag(ep.ID))
	}
	if !blockParsed.Empty() && len(userInboundTags) > 0 {
		routeRules = append(routeRules, buildMatcherRules(blockParsed, userInboundTags, "reject", "")...)
	}

	// Per-mode rules (all modes default unmatched traffic on each endpoint to its proxy pool).
	switch cfg.Routing.Mode {
	case config.RouteBypassCN:
		// Custom blacklist forces proxy through the endpoint's pool.
		if !blacklistParsed.Empty() {
			for _, ep := range enabledEndpoints {
				routeRules = append(routeRules, buildEndpointProxyRules(blacklistParsed, ep, meta.EndpointSelectors[ep.ID])...)
			}
		}
		// Custom whitelist forces direct.
		if !whitelistParsed.Empty() && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildMatcherRules(whitelistParsed, userInboundTags, "route", TagDirect)...)
		}
		// Private/LAN bypass.
		if cfg.Routing.BypassPrivate && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildPrivateDirectRules(userInboundTags, hasRuleSet[RuleGeositePvt])...)
		}
		// Mainland China bypass.
		if len(userInboundTags) > 0 {
			var cnSets []string
			if hasRuleSet[RuleGeositeCN] {
				cnSets = append(cnSets, RuleGeositeCN)
			}
			if hasRuleSet[RuleGeoIPCN] {
				cnSets = append(cnSets, RuleGeoIPCN)
			}
			if len(cnSets) > 0 {
				routeRules = append(routeRules, map[string]any{
					"inbound":  userInboundTags,
					"rule_set": cnSets,
					"action":   "route",
					"outbound": TagDirect,
				})
			}
		}

	case config.RouteWhitelist:
		// Only explicit whitelist (+ private LAN if enabled) goes direct.
		if !whitelistParsed.Empty() && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildMatcherRules(whitelistParsed, userInboundTags, "route", TagDirect)...)
		}
		if cfg.Routing.BypassPrivate && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildPrivateDirectRules(userInboundTags, hasRuleSet[RuleGeositePvt])...)
		}

	case config.RouteBlacklist:
		// Explicit blacklist forces proxy (or reject when blacklist_action == "block").
		if !blacklistParsed.Empty() && len(userInboundTags) > 0 {
			if cfg.Routing.BlacklistAction == config.BlacklistActionBlock {
				routeRules = append(routeRules, buildMatcherRules(blacklistParsed, userInboundTags, "reject", "")...)
			} else {
				for _, ep := range enabledEndpoints {
					routeRules = append(routeRules, buildEndpointProxyRules(blacklistParsed, ep, meta.EndpointSelectors[ep.ID])...)
				}
			}
		}
		// Direct exceptions + private LAN.
		if !whitelistParsed.Empty() && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildMatcherRules(whitelistParsed, userInboundTags, "route", TagDirect)...)
		}
		if cfg.Routing.BypassPrivate && len(userInboundTags) > 0 {
			routeRules = append(routeRules, buildPrivateDirectRules(userInboundTags, hasRuleSet[RuleGeositePvt])...)
		}
	}

	// Default catch-all for every user endpoint: proxy via its selector pool (unmatched -> proxy!).
	for _, ep := range enabledEndpoints {
		poolTag := meta.EndpointSelectors[ep.ID]
		if poolTag == "" {
			routeRules = append(routeRules, map[string]any{
				"inbound": []string{EndpointInboundTag(ep.ID)},
				"action":  "reject",
			})
		} else {
			routeRules = append(routeRules, map[string]any{
				"inbound":  []string{EndpointInboundTag(ep.ID)},
				"action":   "route",
				"outbound": poolTag,
			})
		}
	}

	routeObj := map[string]any{
		"rules":                   routeRules,
		"final":                   TagDirect,
		"default_domain_resolver": "dns-local",
	}
	if len(ruleSets) > 0 {
		routeObj["rule_set"] = ruleSets
	}

	doc := map[string]any{
		"log": map[string]any{
			"level":     logLevel,
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers": []map[string]any{
				{
					"type": "local",
					"tag":  "dns-local",
				},
			},
		},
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

func buildPrivateDirectRules(inbounds []string, hasPrivateRuleSet bool) []map[string]any {
	rules := []map[string]any{
		{
			"inbound":       inbounds,
			"ip_is_private": true,
			"action":        "route",
			"outbound":      TagDirect,
		},
	}
	if hasPrivateRuleSet {
		rules = append(rules, map[string]any{
			"inbound":  inbounds,
			"rule_set": []string{RuleGeositePvt},
			"action":   "route",
			"outbound": TagDirect,
		})
	}
	return rules
}

func buildEndpointProxyRules(parsed config.ParsedRules, ep config.Endpoint, poolTag string) []map[string]any {
	inbs := []string{EndpointInboundTag(ep.ID)}
	if poolTag == "" {
		return buildMatcherRules(parsed, inbs, "reject", "")
	}
	return buildMatcherRules(parsed, inbs, "route", poolTag)
}

// buildMatcherRules creates sing-box route rules. Because multiple fields in a single sing-box
// rule are AND-ed, we emit separate rules for each matcher family (domains, suffixes, keywords, regexes, CIDRs).
func buildMatcherRules(p config.ParsedRules, inbounds []string, action, outbound string) []map[string]any {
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
	add("ip_cidr", p.IPCIDRs)
	return rules
}
