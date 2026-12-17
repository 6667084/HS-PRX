package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/geoip"
)

const (
	CurrentVersion = 1

	ProtocolMixed  = "mixed"
	ProtocolHTTP   = "http"
	ProtocolSOCKS5 = "socks5"

	RouteBypassCN  = "bypass_cn"
	RouteWhitelist = "whitelist"
	RouteBlacklist = "blacklist"

	FinalActionProxy  = "proxy"
	FinalActionDirect = "direct"

	BlacklistActionProxy = "proxy"
	BlacklistActionBlock = "block"

	IPv6ModeReject = "reject"
	IPv6ModeAllow  = "allow"

	DefaultGroupID       = "grp-default"
	DefaultGroupName     = "默认分组"
	GroupStrategyOrder   = "order"
	GroupStrategyFastest = "fastest"

	DefaultRemoteDNS   = "1.1.1.1"
	DefaultDirectDNS   = "local"
	DNSStrategyOrder   = "order"
	DNSStrategyFastest = "fastest"

	TUNStackMixed  = "mixed"
	TUNStackSystem = "system"
	TUNStackGVisor = "gvisor"

	DefaultTUNInterfaceName = "hs-prx-tun"
	DefaultTUNAddress       = "172.19.0.1/30"
	DefaultTUNAddressIPv6   = "fdfe:dcba:9876::1/126"
	DefaultTUNMTU           = 9000
)

// DefaultRemoteDNSList provides multiple independent fast UDP/53 DNS vendors detoured strictly
// through the encrypted AnyTLS proxy tunnel (zero TLS-over-TLS overhead, zero ISP leak).
var DefaultRemoteDNSList = []string{
	"1.1.1.1",        // Cloudflare
	"8.8.8.8",        // Google
	"9.9.9.9",        // Quad9
	"94.140.14.14",   // AdGuard
	"208.67.222.222", // OpenDNS
}

// DefaultEncryptedRemoteDNSList provides multiple independent encrypted DoH DNS vendors using
// literal-IP TLS SAN endpoints (zero bootstrap lookup overhead) for users who explicitly want DoH.
var DefaultEncryptedRemoteDNSList = []string{
	"https://1.1.1.1/dns-query",      // Cloudflare
	"https://8.8.8.8/dns-query",      // Google
	"https://9.9.9.9/dns-query",      // Quad9
	"https://94.140.14.14/dns-query", // AdGuard
	"https://146.112.41.2/dns-query", // OpenDNS (verified IP SAN)
}

// DefaultDirectDNSList provides redundant domestic & local direct DNS candidates so primary
// resolution can fail over cleanly to secondary providers and be benchmarked directly from host.
var DefaultDirectDNSList = []string{
	"local",                        // 系统默认 DNS（兼容局域网 / 内网域名）
	"https://223.5.5.5/dns-query",  // 阿里 DNS DoH（防劫持）
	"https://1.12.12.12/dns-query", // 腾讯 DNSPod DoH（防劫持）
	"223.5.5.5",                    // 阿里 DNS UDP（极速直连）
	"119.29.29.29",                 // 腾讯 DNSPod UDP（极速直连）
}

type Config struct {
	Version     int               `json:"version"`
	Language    string            `json:"language"`
	API         APIConfig         `json:"api"`
	Desktop     DesktopConfig     `json:"desktop"`
	SystemProxy SystemProxyConfig `json:"system_proxy,omitempty"`
	TUN         TUNConfig         `json:"tun,omitempty"`
	Groups      []NodeGroup       `json:"groups"`
	Nodes       []Node            `json:"nodes"`
	Endpoints   []Endpoint        `json:"endpoints"`
	Routing     RoutingConfig     `json:"routing"`
	DNS         DNSConfig         `json:"dns"`
	Health      HealthConfig      `json:"health"`
	Alerts      AlertConfig       `json:"alerts"`
	Updates     UpdateConfig      `json:"updates"`
}

// SystemProxyConfig configures OS-level HTTP/HTTPS system proxy takeover (Windows WinINet).
type SystemProxyConfig struct {
	Enabled    bool     `json:"enabled"`
	EndpointID string   `json:"endpoint_id,omitempty"` // empty -> first enabled HTTP/Mixed endpoint
	Bypass     []string `json:"bypass,omitempty"`      // extra bypass patterns appended to safe loopback/LAN defaults
}

// TUNConfig configures sing-box virtual TUN interface takeover (Wintun on Windows).
type TUNConfig struct {
	Enabled       bool   `json:"enabled"`
	EndpointID    string `json:"endpoint_id,omitempty"`    // empty -> first enabled bound endpoint's outbound pool
	InterfaceName string `json:"interface_name,omitempty"` // default "hs-prx-tun"
	Address       string `json:"address,omitempty"`        // default "172.19.0.1/30"
	AddressIPv6   string `json:"address_ipv6,omitempty"`   // default "fdfe:dcba:9876::1/126" when enable_ipv6 is true
	EnableIPv6    bool   `json:"enable_ipv6,omitempty"`    // default false
	MTU           int    `json:"mtu,omitempty"`            // default 9000
	Stack         string `json:"stack,omitempty"`          // mixed (default) | system | gvisor
	AutoRoute     *bool  `json:"auto_route,omitempty"`     // default true
	StrictRoute   *bool  `json:"strict_route,omitempty"`   // default true
}

func (t TUNConfig) AutoRouteEnabled() bool   { return boolOrTrue(t.AutoRoute) }
func (t TUNConfig) StrictRouteEnabled() bool { return boolOrTrue(t.StrictRoute) }

type NodeGroup struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Strategy string `json:"strategy,omitempty"` // order | fastest
}

var DefaultPopoverOrder = []string{"control", "flow", "usage", "ports"}

type DesktopConfig struct {
	PopoverMode        bool     `json:"popover_mode"`
	HideDockIcon       bool     `json:"hide_dock_icon"`
	HideMenuBarIcon    bool     `json:"hide_menu_bar_icon"`
	HideStatusBar      bool     `json:"hide_status_bar"`
	PopoverShowSwitch  *bool    `json:"popover_show_switch,omitempty"`
	PopoverShowRouting *bool    `json:"popover_show_routing,omitempty"`
	PopoverUsageDays   int      `json:"popover_usage_days,omitempty"` // 7 | 14 | 30
	PopoverOrder       []string `json:"popover_order,omitempty"`
	PopoverHidden      []string `json:"popover_hidden,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

type APIConfig struct {
	Listen        string `json:"listen"`
	Token         string `json:"token,omitempty"`
	WebUIEnabled  *bool  `json:"web_ui_enabled,omitempty"`
	WebUIDisabled bool   `json:"web_ui_disabled,omitempty"`
	WebUsername   string `json:"web_username,omitempty"`
	// WebPassword is input-only plaintext: Normalize converts it into WebPasswordHash and
	// clears it, so it is never persisted or returned by the API.
	WebPassword     string `json:"web_password,omitempty"`
	WebPasswordHash string `json:"web_password_hash,omitempty"`
	// PublicHosts lists externally visible hostnames (lowercase, no scheme/port) that a
	// local HTTPS reverse proxy forwards to this API.
	PublicHosts []string `json:"public_hosts,omitempty"`
}

// IsWebUIEnabled reports whether external browser access to the Web Management UI is enabled.
// Explicit WebUIEnabled takes precedence, followed by legacy WebUIDisabled, explicit remote
// Web credentials / non-loopback listen, and finally platform default (OFF on macOS, ON on Linux).
func (a APIConfig) IsWebUIEnabled() bool {
	if a.WebUIEnabled != nil {
		return *a.WebUIEnabled
	}
	if a.WebUIDisabled {
		return false
	}
	if a.HasWebCredentials() {
		return true
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(a.Listen)); err == nil {
		host = strings.Trim(host, "[]")
		if host == "" {
			return true
		}
		if host != "localhost" {
			if addr, parseErr := netip.ParseAddr(host); parseErr == nil && !addr.Unmap().IsLoopback() {
				return true
			}
		}
	}
	return runtime.GOOS != "darwin" && runtime.GOOS != "windows"
}

// SetWebUIEnabled explicitly enables or disables the external Web Management UI.
func (a *APIConfig) SetWebUIEnabled(enabled bool) {
	v := enabled
	a.WebUIEnabled = &v
	a.WebUIDisabled = !enabled
}

func (a APIConfig) HasWebCredentials() bool {
	return strings.TrimSpace(a.WebUsername) != "" && a.WebPasswordHash != ""
}

func (a APIConfig) HasAuth() bool {
	return strings.TrimSpace(a.Token) != "" || a.HasWebCredentials()
}

type Node struct {
	ID                       string   `json:"id"`
	Name                     string   `json:"name"`
	GroupID                  string   `json:"group_id,omitempty"`
	CountryCode              string   `json:"country_code,omitempty"`
	Server                   string   `json:"server"`
	Port                     int      `json:"port"`
	Password                 string   `json:"password"`
	SNI                      string   `json:"sni,omitempty"`
	Insecure                 bool     `json:"insecure,omitempty"`
	ALPN                     []string `json:"alpn,omitempty"`
	Fingerprint              string   `json:"fingerprint,omitempty"`
	IdleSessionCheckInterval string   `json:"idle_session_check_interval,omitempty"`
	IdleSessionTimeout       string   `json:"idle_session_timeout,omitempty"`
	MinIdleSession           int      `json:"min_idle_session,omitempty"`
	Enabled                  bool     `json:"enabled"`
}

type Endpoint struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Protocol string     `json:"protocol"` // mixed | http | socks5
	Listen   string     `json:"listen"`   // 127.0.0.1 | 0.0.0.0 | custom IP
	Port     int        `json:"port"`
	Auth     AuthConfig `json:"auth"`
	GroupID  string     `json:"group_id,omitempty"`
	NodeIDs  []string   `json:"node_ids"`
	Enabled  bool       `json:"enabled"`
}

type AuthConfig struct {
	Enabled  bool   `json:"enabled"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type RoutingConfig struct {
	Mode            string   `json:"mode"`                   // bypass_cn | whitelist | blacklist
	FinalAction     string   `json:"final_action,omitempty"` // proxy (default) | direct
	BypassPrivate   bool     `json:"bypass_private"`
	IPv6Mode        string   `json:"ipv6_mode"` // reject | allow
	BlockAds        bool     `json:"block_ads"`
	BlockUDP443     bool     `json:"block_udp_443"`
	BlacklistAction string   `json:"blacklist_action"` // proxy | block
	Whitelist       []string `json:"whitelist"`
	Blacklist       []string `json:"blacklist"`
	Block           []string `json:"block"`
}

type DNSConfig struct {
	RemoteDNS         string      `json:"remote_dns"`                // Active/preferred remote DNS (UDP/DoH/DoH3/DoT) routed via proxy pool
	RemoteDNSList     []string    `json:"remote_dns_list"`           // Ordered multi-vendor remote DNS pool for failover & fastest selection
	RemoteStrategy    string      `json:"remote_strategy,omitempty"` // order (default, follow list priority) | fastest (auto-select lowest latency)
	DirectDNS         string      `json:"direct_dns"`                // Primary direct DNS ("local", IP, udp://, https://...) for CN/LAN/bootstrap
	DirectDNSList     []string    `json:"direct_dns_list,omitempty"` // Ordered redundant direct DNS pool for automatic failover & speed testing
	DirectStrategy    string      `json:"direct_strategy,omitempty"` // order (default, follow list priority) | fastest (auto-select lowest latency)
	Strategy          string      `json:"strategy"`                  // "" | prefer_ipv4 | ipv4_only | prefer_ipv6 | ipv6_only
	SplitMode         string      `json:"split_mode,omitempty"`      // direct_proxy (default) | strict | cn_whitelist
	HijackDNS         bool        `json:"hijack_dns"`                // Intercept raw DNS traffic sent through proxy ports
	ResolveForIPRules bool        `json:"resolve_for_ip_rules"`      // Resolve domain via split DNS before geoip-cn / ip_cidr / ip_is_private
	CacheCapacity     int         `json:"cache_capacity"`            // DNS in-memory cache capacity (default 8192)
	OptimisticCache   bool        `json:"optimistic_cache"`          // RFC 8767 optimistic cache: instant 0ms hit with background refresh
	AutoFailover      bool        `json:"auto_failover"`             // Automatically fail over to healthy backup DNS vendor on outage
	Hosts             []HostEntry `json:"hosts,omitempty"`           // Manual static domain -> IP mappings applied across direct & proxy traffic
}

type HealthConfig struct {
	IntervalSec      int    `json:"interval_sec"`
	TimeoutMS        int    `json:"timeout_ms"`
	FailThreshold    int    `json:"fail_threshold"`
	RecoverThreshold int    `json:"recover_threshold"`
	ProbeURL         string `json:"probe_url"`
	AutoRecover      bool   `json:"auto_recover"`
}

type AlertEventSwitches struct {
	AllDown       *bool `json:"all_down,omitempty"`       // 全部节点故障
	Failover      *bool `json:"failover,omitempty"`       // 节点故障转移
	Recovered     *bool `json:"recovered,omitempty"`      // 高优先级节点恢复切回
	FastestSwitch *bool `json:"fastest_switch,omitempty"` // 分组自动切换最快节点
	DNSSwitch     *bool `json:"dns_switch,omitempty"`     // 远端加密 DNS 自动切换
	Updates       *bool `json:"updates,omitempty"`        // 应用 / 内核 / 规则更新
	System        *bool `json:"system,omitempty"`         // 内核异常与端口监听提醒
}

func (s *AlertEventSwitches) Normalize() {
	if s.AllDown == nil {
		s.AllDown = boolPtr(true)
	}
	if s.Failover == nil {
		s.Failover = boolPtr(true)
	}
	if s.Recovered == nil {
		s.Recovered = boolPtr(true)
	}
	if s.FastestSwitch == nil {
		s.FastestSwitch = boolPtr(true)
	}
	if s.DNSSwitch == nil {
		s.DNSSwitch = boolPtr(true)
	}
	if s.Updates == nil {
		s.Updates = boolPtr(true)
	}
	if s.System == nil {
		s.System = boolPtr(true)
	}
}

func boolOrTrue(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

type AlertConfig struct {
	DesktopNotify bool               `json:"desktop_notify"`
	CriticalPopup bool               `json:"critical_popup"`
	WebhookURL    string             `json:"webhook_url,omitempty"`
	NotifyEvents  AlertEventSwitches `json:"notify_events"`
}

// IsEventEnabled reports whether notifications for the given event type are enabled.
// Unset (nil) pointers default to true so legacy configs remain fully backward-compatible.
func (a AlertConfig) IsEventEnabled(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "all_down":
		return boolOrTrue(a.NotifyEvents.AllDown)
	case "failover":
		return boolOrTrue(a.NotifyEvents.Failover)
	case "recovered":
		return boolOrTrue(a.NotifyEvents.Recovered)
	case "fastest_switch":
		return boolOrTrue(a.NotifyEvents.FastestSwitch)
	case "dns_switch":
		return boolOrTrue(a.NotifyEvents.DNSSwitch)
	case "core_updated", "rules_updated", "app_update":
		return boolOrTrue(a.NotifyEvents.Updates)
	case "system":
		return boolOrTrue(a.NotifyEvents.System)
	case "test":
		return true
	default:
		return true
	}
}

type UpdateConfig struct {
	CoreAutoUpdate     bool   `json:"core_auto_update"`
	CoreIntervalHours  int    `json:"core_interval_hours"`
	RulesAutoUpdate    bool   `json:"rules_auto_update"`
	RulesIntervalHours int    `json:"rules_interval_hours"`
	CoreBinaryPath     string `json:"core_binary_path,omitempty"`
	GitHubMirror       string `json:"github_mirror,omitempty"`
}

type Paths struct {
	ConfigDir  string `json:"config_dir"`
	ConfigFile string `json:"config_file"`
	DataDir    string `json:"data_dir"`
	BinDir     string `json:"bin_dir"`
	RulesDir   string `json:"rules_dir"`
	RuntimeDir string `json:"runtime_dir"`
	LogFile    string `json:"log_file"`
	StateFile  string `json:"state_file"`
}

func (p Paths) Ensure() error {
	sys := IsSystemPaths(p)
	for _, dir := range []string{p.ConfigDir, p.DataDir, p.BinDir, p.RulesDir, p.RuntimeDir} {
		var err error
		if sys {
			err = fileutil.EnsureSystemPrivateDir(dir)
		} else {
			err = fileutil.MkdirAllPrivate(dir, 0o700)
		}
		if err != nil {
			return fmt.Errorf("create dir %s: %w", dir, err)
		}
	}
	return nil
}

func DefaultConfig() Config {
	return Config{
		Version:  CurrentVersion,
		Language: "zh",
		API: APIConfig{
			Listen: "127.0.0.1:23330",
		},
		Desktop: DesktopConfig{
			PopoverMode:        true,
			HideDockIcon:       true,
			HideMenuBarIcon:    false,
			HideStatusBar:      false,
			PopoverShowSwitch:  boolPtr(true),
			PopoverShowRouting: boolPtr(true),
			PopoverUsageDays:   14,
			PopoverOrder:       append([]string(nil), DefaultPopoverOrder...),
			PopoverHidden:      []string{},
		},
		SystemProxy: SystemProxyConfig{
			Enabled: false,
			Bypass:  []string{},
		},
		TUN: TUNConfig{
			Enabled:       false,
			InterfaceName: DefaultTUNInterfaceName,
			Address:       DefaultTUNAddress,
			AddressIPv6:   DefaultTUNAddressIPv6,
			EnableIPv6:    false,
			MTU:           DefaultTUNMTU,
			Stack:         TUNStackMixed,
			AutoRoute:     boolPtr(true),
			StrictRoute:   boolPtr(true),
		},
		Groups: []NodeGroup{
			{
				ID:       DefaultGroupID,
				Name:     DefaultGroupName,
				Strategy: GroupStrategyOrder,
			},
		},
		Nodes: []Node{},
		Endpoints: []Endpoint{
			{
				ID:       "ep-default",
				Name:     "默认端口",
				Protocol: ProtocolMixed,
				Listen:   "127.0.0.1",
				Port:     23333,
				Auth:     AuthConfig{},
				GroupID:  DefaultGroupID,
				NodeIDs:  []string{},
				Enabled:  true,
			},
		},
		Routing: RoutingConfig{
			Mode:            RouteBypassCN,
			FinalAction:     FinalActionProxy,
			BypassPrivate:   true,
			IPv6Mode:        IPv6ModeReject,
			BlockAds:        false,
			BlockUDP443:     false,
			BlacklistAction: BlacklistActionProxy,
			Whitelist:       []string{},
			Blacklist:       []string{},
			Block:           []string{},
		},
		DNS: DNSConfig{
			RemoteDNS:         DefaultRemoteDNS,
			RemoteDNSList:     append([]string(nil), DefaultRemoteDNSList...),
			RemoteStrategy:    DNSStrategyOrder,
			DirectDNS:         DefaultDirectDNS,
			DirectDNSList:     append([]string(nil), DefaultDirectDNSList...),
			DirectStrategy:    DNSStrategyOrder,
			Strategy:          "prefer_ipv4",
			SplitMode:         DNSSplitDirectProxy,
			HijackDNS:         true,
			ResolveForIPRules: false,
			CacheCapacity:     8192,
			OptimisticCache:   true,
			AutoFailover:      true,
			Hosts:             []HostEntry{},
		},
		Health: HealthConfig{
			IntervalSec:      10,
			TimeoutMS:        5000,
			FailThreshold:    3,
			RecoverThreshold: 3,
			ProbeURL:         "https://www.gstatic.com/generate_204",
			AutoRecover:      true,
		},
		Alerts: AlertConfig{
			DesktopNotify: true,
			CriticalPopup: true,
			NotifyEvents: AlertEventSwitches{
				AllDown:       boolPtr(true),
				Failover:      boolPtr(true),
				Recovered:     boolPtr(true),
				FastestSwitch: boolPtr(true),
				DNSSwitch:     boolPtr(true),
				Updates:       boolPtr(true),
				System:        boolPtr(true),
			},
		},
		Updates: UpdateConfig{
			CoreAutoUpdate:     true,
			CoreIntervalHours:  24,
			RulesAutoUpdate:    true,
			RulesIntervalHours: 24,
		},
	}
}

func NewID(prefix string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b[:]))
}

func RandomSecret(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// RandomPassword generates a cryptographically random, visually unambiguous password
// (excluding 0/O/1/l/I) suitable for terminal display and manual browser login.
func RandomPassword(length int) string {
	if length <= 0 {
		length = 16
	}
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, length)
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		return RandomSecret(length / 2)
	}
	for i := 0; i < length; i++ {
		out[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(out)
}

func (c *Config) Normalize() {
	if c.Version <= 0 {
		c.Version = CurrentVersion
	}
	if c.Language != "zh" && c.Language != "en" {
		c.Language = "zh"
	}
	if strings.TrimSpace(c.API.Listen) == "" {
		c.API.Listen = "127.0.0.1:23330"
	}
	c.API.WebUsername = strings.TrimSpace(c.API.WebUsername)
	c.API.WebPasswordHash = strings.TrimSpace(c.API.WebPasswordHash)
	// Converge every plaintext entry point (legacy config on disk, PUT /api/config, offline
	// mutation) onto the salted hash. On the practically impossible hashing failure the
	// plaintext is left in place so Validate refuses to persist it.
	if c.API.WebPassword != "" {
		if h, err := HashPassword(c.API.WebPassword); err == nil {
			c.API.WebPasswordHash = h
			c.API.WebPassword = ""
		}
	}
	// Legacy compatibility only: configs written by hand with a password but no username
	// always meant "admin". New installs get a username from the CLI (prompt or RandomUsername).
	if c.API.WebPasswordHash != "" && c.API.WebUsername == "" {
		c.API.WebUsername = "admin"
	}
	c.API.PublicHosts = normalizePublicHosts(c.API.PublicHosts)
	if c.API.WebUIEnabled != nil {
		c.API.WebUIDisabled = !*c.API.WebUIEnabled
	} else if c.API.WebUIDisabled {
		v := false
		c.API.WebUIEnabled = &v
	}
	// Safety invariant: never hide both the top menu bar icon and Dock icon simultaneously.
	if c.Desktop.HideMenuBarIcon {
		c.Desktop.HideDockIcon = false
		c.Desktop.PopoverMode = false
	}
	if c.Desktop.PopoverShowSwitch == nil {
		c.Desktop.PopoverShowSwitch = boolPtr(true)
	}
	if c.Desktop.PopoverShowRouting == nil {
		c.Desktop.PopoverShowRouting = boolPtr(true)
	}
	switch c.Desktop.PopoverUsageDays {
	case 7, 14, 30:
	default:
		c.Desktop.PopoverUsageDays = 14
	}
	c.Desktop.PopoverOrder = normalizePopoverOrder(c.Desktop.PopoverOrder)
	c.Desktop.PopoverHidden = normalizePopoverHidden(c.Desktop.PopoverHidden)
	c.SystemProxy.EndpointID = strings.TrimSpace(c.SystemProxy.EndpointID)
	c.SystemProxy.Bypass = dedupeStrings(c.SystemProxy.Bypass)
	c.TUN.EndpointID = strings.TrimSpace(c.TUN.EndpointID)
	c.TUN.InterfaceName = strings.TrimSpace(c.TUN.InterfaceName)
	if c.TUN.InterfaceName == "" {
		c.TUN.InterfaceName = DefaultTUNInterfaceName
	}
	c.TUN.Address = strings.TrimSpace(c.TUN.Address)
	if c.TUN.Address == "" {
		c.TUN.Address = DefaultTUNAddress
	}
	c.TUN.AddressIPv6 = strings.TrimSpace(c.TUN.AddressIPv6)
	if c.TUN.AddressIPv6 == "" {
		c.TUN.AddressIPv6 = DefaultTUNAddressIPv6
	}
	if c.TUN.MTU == 0 {
		c.TUN.MTU = DefaultTUNMTU
	}
	c.TUN.Stack = strings.ToLower(strings.TrimSpace(c.TUN.Stack))
	if c.TUN.Stack == "" {
		c.TUN.Stack = TUNStackMixed
	}
	if c.TUN.AutoRoute == nil {
		c.TUN.AutoRoute = boolPtr(true)
	}
	if c.TUN.StrictRoute == nil {
		c.TUN.StrictRoute = boolPtr(true)
	}
	if c.Groups == nil {
		c.Groups = []NodeGroup{}
	}
	for i := range c.Groups {
		c.Groups[i].ID = strings.TrimSpace(c.Groups[i].ID)
		if c.Groups[i].ID == "" {
			c.Groups[i].ID = NewID("grp")
		}
		c.Groups[i].Name = strings.TrimSpace(c.Groups[i].Name)
		c.Groups[i].Strategy = strings.ToLower(strings.TrimSpace(c.Groups[i].Strategy))
		if c.Groups[i].Strategy == "" {
			c.Groups[i].Strategy = GroupStrategyOrder
		}
	}
	if c.Nodes == nil {
		c.Nodes = []Node{}
	}
	if c.Endpoints == nil {
		c.Endpoints = []Endpoint{}
	}
	for i := range c.Nodes {
		c.Nodes[i].ID = strings.TrimSpace(c.Nodes[i].ID)
		if c.Nodes[i].ID == "" {
			c.Nodes[i].ID = NewID("node")
		}
		c.Nodes[i].Name = strings.TrimSpace(c.Nodes[i].Name)
		c.Nodes[i].GroupID = strings.TrimSpace(c.Nodes[i].GroupID)
		cc := strings.ToUpper(strings.TrimSpace(c.Nodes[i].CountryCode))
		if cc == "UK" {
			cc = "GB"
		}
		c.Nodes[i].CountryCode = cc
		c.Nodes[i].Server = strings.TrimSpace(c.Nodes[i].Server)
		c.Nodes[i].SNI = strings.TrimSpace(c.Nodes[i].SNI)
		if c.Nodes[i].Port == 0 {
			c.Nodes[i].Port = 443
		}
		if c.Nodes[i].Name == "" {
			c.Nodes[i].Name = fmt.Sprintf("%s:%d", c.Nodes[i].Server, c.Nodes[i].Port)
		}
	}
	for i := range c.Endpoints {
		c.Endpoints[i].ID = strings.TrimSpace(c.Endpoints[i].ID)
		if c.Endpoints[i].ID == "" {
			c.Endpoints[i].ID = NewID("ep")
		}
		c.Endpoints[i].Name = strings.TrimSpace(c.Endpoints[i].Name)
		if c.Endpoints[i].Name == "" {
			c.Endpoints[i].Name = fmt.Sprintf("端口 %d", c.Endpoints[i].Port)
		}
		c.Endpoints[i].Protocol = strings.ToLower(strings.TrimSpace(c.Endpoints[i].Protocol))
		if c.Endpoints[i].Protocol == "" {
			c.Endpoints[i].Protocol = ProtocolMixed
		}
		c.Endpoints[i].Listen = strings.TrimSpace(c.Endpoints[i].Listen)
		if c.Endpoints[i].Listen == "" {
			c.Endpoints[i].Listen = "127.0.0.1"
		}
		if !c.Endpoints[i].Auth.Enabled {
			c.Endpoints[i].Auth.Password = ""
		}
		c.Endpoints[i].GroupID = strings.TrimSpace(c.Endpoints[i].GroupID)
		if c.Endpoints[i].NodeIDs == nil {
			c.Endpoints[i].NodeIDs = []string{}
		}
		c.Endpoints[i].NodeIDs = dedupeStrings(c.Endpoints[i].NodeIDs)
	}
	c.normalizeGroupsAndBindings()
	if c.Routing.Mode == "" {
		c.Routing.Mode = RouteBypassCN
	}
	c.Routing.FinalAction = strings.ToLower(strings.TrimSpace(c.Routing.FinalAction))
	if c.Routing.FinalAction == "" {
		c.Routing.FinalAction = FinalActionProxy
	}
	c.Routing.IPv6Mode = strings.ToLower(strings.TrimSpace(c.Routing.IPv6Mode))
	if c.Routing.IPv6Mode == "" {
		// Upgrade compatibility: preserve IPv6 for configs explicitly configured to prefer/require IPv6.
		if s := strings.ToLower(strings.TrimSpace(c.DNS.Strategy)); s == "prefer_ipv6" || s == "ipv6_only" {
			c.Routing.IPv6Mode = IPv6ModeAllow
		} else {
			c.Routing.IPv6Mode = IPv6ModeReject
		}
	}
	if c.Routing.BlacklistAction == "" {
		c.Routing.BlacklistAction = BlacklistActionProxy
	}
	if c.Routing.Whitelist == nil {
		c.Routing.Whitelist = []string{}
	}
	if c.Routing.Blacklist == nil {
		c.Routing.Blacklist = []string{}
	}
	if c.Routing.Block == nil {
		c.Routing.Block = []string{}
	}
	c.DNS.RemoteDNS = strings.TrimSpace(c.DNS.RemoteDNS)
	if c.DNS.RemoteDNS == "" {
		c.DNS.RemoteDNS = DefaultRemoteDNS
	}
	if len(c.DNS.RemoteDNSList) == 0 {
		c.DNS.RemoteDNSList = append([]string{c.DNS.RemoteDNS}, DefaultRemoteDNSList...)
	} else {
		c.DNS.RemoteDNSList = append([]string{c.DNS.RemoteDNS}, c.DNS.RemoteDNSList...)
	}
	c.DNS.RemoteDNSList = dedupeStrings(c.DNS.RemoteDNSList)
	c.DNS.DirectDNS = strings.TrimSpace(c.DNS.DirectDNS)
	if c.DNS.DirectDNS == "" {
		c.DNS.DirectDNS = DefaultDirectDNS
	}
	if len(c.DNS.DirectDNSList) == 0 {
		// Preserve strict DNS trust boundary on legacy upgrades & explicit clear:
		// do NOT silently inject public DNS resolvers when DirectDNSList is absent/empty;
		// new installations get DefaultDirectDNSList via DefaultConfig().
		c.DNS.DirectDNSList = []string{c.DNS.DirectDNS}
	} else {
		c.DNS.DirectDNSList = append([]string{c.DNS.DirectDNS}, c.DNS.DirectDNSList...)
	}
	c.DNS.DirectDNSList = dedupeStrings(c.DNS.DirectDNSList)
	c.DNS.RemoteStrategy = strings.ToLower(strings.TrimSpace(c.DNS.RemoteStrategy))
	if c.DNS.RemoteStrategy == "" {
		c.DNS.RemoteStrategy = DNSStrategyOrder
	}
	c.DNS.DirectStrategy = strings.ToLower(strings.TrimSpace(c.DNS.DirectStrategy))
	if c.DNS.DirectStrategy == "" {
		c.DNS.DirectStrategy = DNSStrategyOrder
	}
	c.DNS.Strategy = strings.TrimSpace(c.DNS.Strategy)
	c.DNS.SplitMode = strings.ToLower(strings.TrimSpace(c.DNS.SplitMode))
	if c.DNS.SplitMode == "" {
		c.DNS.SplitMode = DNSSplitDirectProxy
	}
	c.DNS.Hosts = NormalizeHostEntries(c.DNS.Hosts)
	if c.DNS.CacheCapacity == 0 {
		c.DNS.CacheCapacity = 8192
	}
	if c.Health.IntervalSec == 0 {
		c.Health.IntervalSec = 10
	}
	if c.Health.TimeoutMS == 0 {
		c.Health.TimeoutMS = 5000
	}
	if c.Health.FailThreshold == 0 {
		c.Health.FailThreshold = 3
	}
	if c.Health.RecoverThreshold == 0 {
		c.Health.RecoverThreshold = 3
	}
	if strings.TrimSpace(c.Health.ProbeURL) == "" {
		c.Health.ProbeURL = "https://www.gstatic.com/generate_204"
	}
	c.Alerts.NotifyEvents.Normalize()
	if c.Updates.CoreIntervalHours == 0 {
		c.Updates.CoreIntervalHours = 24
	}
	if c.Updates.RulesIntervalHours == 0 {
		c.Updates.RulesIntervalHours = 24
	}
}

func (c Config) Validate() error {
	apiHost, apiPortStr, err := net.SplitHostPort(c.API.Listen)
	if err != nil {
		return fmt.Errorf("无效的管理 API 监听地址 %q：%w", c.API.Listen, err)
	}
	apiPort, err := strconv.Atoi(apiPortStr)
	if err != nil || apiPort < 0 || apiPort > 65535 {
		return fmt.Errorf("无效的管理 API 端口 %q", apiPortStr)
	}
	if c.API.WebPassword != "" {
		return errors.New("Web 登录密码未能转换为哈希，拒绝保存明文密码")
	}
	if c.API.WebUsername != "" && c.API.WebPasswordHash == "" {
		return errors.New("开启 Web 账号密码认证时必须设置密码")
	}
	if len(c.API.PublicHosts) > maxPublicHosts {
		return fmt.Errorf("对外域名最多 %d 个", maxPublicHosts)
	}
	for _, h := range c.API.PublicHosts {
		if err := ValidatePublicHost(h); err != nil {
			return err
		}
	}
	if apiHost != "" && apiHost != "localhost" {
		addr, err := netip.ParseAddr(apiHost)
		if err != nil {
			return fmt.Errorf("无效的管理 API 监听主机 %q", apiHost)
		}
		if !addr.Unmap().IsLoopback() && !c.API.HasAuth() {
			return fmt.Errorf("管理 API 监听非本机地址（%s）时必须配置 Web 账号密码或 api.token", c.API.Listen)
		}
	} else if apiHost == "" && !c.API.HasAuth() {
		return fmt.Errorf("管理 API 监听全部网卡（%s）时必须配置 Web 账号密码或 api.token", c.API.Listen)
	}

	if len(c.Groups) == 0 {
		return errors.New("至少需要保留一个节点分组")
	}
	groupSet := make(map[string]struct{}, len(c.Groups))
	groupNames := make(map[string]struct{}, len(c.Groups))
	for _, g := range c.Groups {
		if g.ID == "" {
			return errors.New("节点分组 ID 不能为空")
		}
		if _, dup := groupSet[g.ID]; dup {
			return fmt.Errorf("节点分组 ID 重复：%q", g.ID)
		}
		groupSet[g.ID] = struct{}{}
		if g.Name == "" {
			return fmt.Errorf("节点分组 %q 名称不能为空", g.ID)
		}
		switch g.Strategy {
		case "", GroupStrategyOrder, GroupStrategyFastest:
		default:
			return fmt.Errorf("节点分组 %q 不支持的路由策略 %q（仅支持 order 或 fastest）", g.ID, g.Strategy)
		}
		nameKey := strings.ToLower(g.Name)
		if _, dup := groupNames[nameKey]; dup {
			return fmt.Errorf("节点分组名称重复：%q", g.Name)
		}
		groupNames[nameKey] = struct{}{}
	}

	nodeSet := make(map[string]struct{}, len(c.Nodes))
	for _, n := range c.Nodes {
		if n.ID == "" {
			return errors.New("节点 ID 不能为空")
		}
		if _, dup := nodeSet[n.ID]; dup {
			return fmt.Errorf("节点 ID 重复：%q", n.ID)
		}
		nodeSet[n.ID] = struct{}{}
		if n.GroupID == "" {
			return fmt.Errorf("节点 %q 必须属于一个节点分组", n.ID)
		}
		if _, ok := groupSet[n.GroupID]; !ok {
			return fmt.Errorf("节点 %q 引用了不存在的分组 %q", n.ID, n.GroupID)
		}
		if n.CountryCode != "" && geoip.NormalizeCountryCode(n.CountryCode) == "" {
			return fmt.Errorf("节点 %q 的国家代码无效：%q（请填写 2 位 ISO 国家代码，如 US、HK、JP）", n.ID, n.CountryCode)
		}
		if n.Server == "" {
			return fmt.Errorf("节点 %q 缺少服务器地址", n.ID)
		}
		if n.Port < 1 || n.Port > 65535 {
			return fmt.Errorf("节点 %q 端口 %d 超出范围（1-65535）", n.ID, n.Port)
		}
		if n.Password == "" {
			return fmt.Errorf("节点 %q 缺少密码", n.ID)
		}
		if n.IdleSessionCheckInterval != "" {
			if d, err := time.ParseDuration(n.IdleSessionCheckInterval); err != nil || d <= 0 {
				return fmt.Errorf("节点 %q 空闲会话检测间隔格式无效或必须大于 0", n.ID)
			}
		}
		if n.IdleSessionTimeout != "" {
			if d, err := time.ParseDuration(n.IdleSessionTimeout); err != nil || d <= 0 {
				return fmt.Errorf("节点 %q 空闲会话超时格式无效或必须大于 0", n.ID)
			}
		}
		if n.MinIdleSession < 0 {
			return fmt.Errorf("节点 %q 最小空闲会话数不能为负数", n.ID)
		}
	}

	epSet := make(map[string]struct{}, len(c.Endpoints))
	type bindEntry struct {
		owner string
		addr  netip.Addr
		port  int
	}
	var binds []bindEntry
	if apiPort > 0 {
		apiAddr := canonicalListenAddr(apiHost)
		binds = append(binds, bindEntry{owner: "管理 API", addr: apiAddr, port: apiPort})
	}

	for _, ep := range c.Endpoints {
		if ep.ID == "" {
			return errors.New("代理端口 ID 不能为空")
		}
		if _, dup := epSet[ep.ID]; dup {
			return fmt.Errorf("代理端口 ID 重复：%q", ep.ID)
		}
		epSet[ep.ID] = struct{}{}
		switch ep.Protocol {
		case ProtocolMixed, ProtocolHTTP, ProtocolSOCKS5:
		default:
			return fmt.Errorf("代理端口 %q 不支持的协议 %q", ep.ID, ep.Protocol)
		}
		if ep.Port < 1 || ep.Port > 65535 {
			return fmt.Errorf("代理端口 %q 端口号 %d 超出范围（1-65535）", ep.ID, ep.Port)
		}
		addr, err := netip.ParseAddr(ep.Listen)
		if err != nil {
			return fmt.Errorf("代理端口 %q 监听地址无效：%q", ep.ID, ep.Listen)
		}
		addr = addr.Unmap()
		if ep.Auth.Enabled {
			if strings.TrimSpace(ep.Auth.Username) == "" {
				return fmt.Errorf("代理端口 %q 开启认证后必须填写用户名", ep.ID)
			}
			if ep.Auth.Password == "" {
				return fmt.Errorf("代理端口 %q 开启认证后必须填写密码", ep.ID)
			}
		}
		for _, nid := range ep.NodeIDs {
			if _, ok := nodeSet[nid]; !ok {
				return fmt.Errorf("代理端口 %q 引用了不存在的节点 %q", ep.ID, nid)
			}
		}
		if ep.GroupID == "" && len(ep.NodeIDs) == 0 {
			return fmt.Errorf("代理端口 %q 必须绑定一个节点分组或指定节点队列", ep.ID)
		}
		if ep.GroupID != "" {
			if _, ok := groupSet[ep.GroupID]; !ok {
				return fmt.Errorf("代理端口 %q 引用了不存在的节点分组 %q", ep.ID, ep.GroupID)
			}
		}
		if ep.Enabled {
			for _, prev := range binds {
				if prev.port != ep.Port {
					continue
				}
				if addrsConflict(prev.addr, addr) {
					return fmt.Errorf("代理端口 %q（%s:%d）与 %s（%s:%d）监听冲突", ep.ID, addr, ep.Port, prev.owner, prev.addr, prev.port)
				}
			}
			binds = append(binds, bindEntry{owner: ep.ID, addr: addr, port: ep.Port})
		}
	}

	switch c.Routing.Mode {
	case RouteBypassCN, RouteWhitelist, RouteBlacklist:
	default:
		return fmt.Errorf("不支持的分流模式 %q", c.Routing.Mode)
	}
	switch c.Routing.FinalAction {
	case "", FinalActionProxy, FinalActionDirect:
	default:
		return fmt.Errorf("不支持的未命中兜底策略 %q（仅支持 proxy 或 direct）", c.Routing.FinalAction)
	}
	switch c.Routing.IPv6Mode {
	case IPv6ModeReject, IPv6ModeAllow:
	default:
		return fmt.Errorf("不支持的 IPv6 处理模式 %q（仅支持 reject 或 allow）", c.Routing.IPv6Mode)
	}
	switch c.Routing.BlacklistAction {
	case BlacklistActionProxy, BlacklistActionBlock:
	default:
		return fmt.Errorf("不支持的黑名单动作 %q", c.Routing.BlacklistAction)
	}
	if _, err := ParseRuleLines(c.Routing.Whitelist); err != nil {
		return fmt.Errorf("白名单规则格式错误：%w", err)
	}
	if _, err := ParseRuleLines(c.Routing.Blacklist); err != nil {
		return fmt.Errorf("黑名单规则格式错误：%w", err)
	}
	if _, err := ParseRuleLines(c.Routing.Block); err != nil {
		return fmt.Errorf("拦截规则格式错误：%w", err)
	}

	if err := validateDNSAddress(c.DNS.RemoteDNS, false); err != nil {
		return fmt.Errorf("远端加密 DNS 无效：%w", err)
	}
	if len(c.DNS.RemoteDNSList) > 16 {
		return fmt.Errorf("候选远端加密 DNS 最多支持 16 个")
	}
	for _, r := range c.DNS.RemoteDNSList {
		if err := validateDNSAddress(r, false); err != nil {
			return fmt.Errorf("备选远端加密 DNS %q 无效：%w", redactDNSAddress(r), err)
		}
	}
	if c.DNS.CacheCapacity < 0 || c.DNS.CacheCapacity > 65536 {
		return fmt.Errorf("DNS 缓存容量必须在 0 到 65536 之间")
	}
	if err := validateDNSAddress(c.DNS.DirectDNS, true); err != nil {
		return fmt.Errorf("直连 DNS 无效：%w", err)
	}
	if len(c.DNS.DirectDNSList) > 16 {
		return fmt.Errorf("候选直连 DNS 最多支持 16 个")
	}
	for _, d := range c.DNS.DirectDNSList {
		if err := validateDNSAddress(d, true); err != nil {
			return fmt.Errorf("备选直连 DNS %q 无效：%w", redactDNSAddress(d), err)
		}
	}
	switch c.DNS.RemoteStrategy {
	case "", DNSStrategyOrder, DNSStrategyFastest:
	default:
		return fmt.Errorf("不支持的远端 DNS 选路策略 %q（仅支持 order 或 fastest）", c.DNS.RemoteStrategy)
	}
	switch c.DNS.DirectStrategy {
	case "", DNSStrategyOrder, DNSStrategyFastest:
	default:
		return fmt.Errorf("不支持的直连 DNS 选路策略 %q（仅支持 order 或 fastest）", c.DNS.DirectStrategy)
	}
	switch c.DNS.Strategy {
	case "", "prefer_ipv4", "ipv4_only", "prefer_ipv6", "ipv6_only":
	default:
		return fmt.Errorf("不支持的 DNS 解析策略 %q", c.DNS.Strategy)
	}
	switch c.DNS.SplitMode {
	case "", DNSSplitDirectProxy, DNSSplitStrict, DNSSplitCNWhitelist:
	default:
		return fmt.Errorf("不支持的国内外分流解析模式 %q（仅支持 direct_proxy、strict 或 cn_whitelist）", c.DNS.SplitMode)
	}
	if err := ValidateHostEntries(c.DNS.Hosts); err != nil {
		return err
	}

	if c.Health.IntervalSec < 1 || c.Health.IntervalSec > 3600 {
		return fmt.Errorf("健康检测间隔必须在 1 到 3600 秒之间")
	}
	if c.Health.TimeoutMS < 200 || c.Health.TimeoutMS > 60000 {
		return fmt.Errorf("健康检测超时必须在 200 到 60000 毫秒之间")
	}
	if c.Health.FailThreshold < 1 || c.Health.FailThreshold > 20 {
		return fmt.Errorf("故障阈值必须在 1 到 20 之间")
	}
	if c.Health.RecoverThreshold < 1 || c.Health.RecoverThreshold > 20 {
		return fmt.Errorf("恢复阈值必须在 1 到 20 之间")
	}
	probeU, err := url.Parse(c.Health.ProbeURL)
	if err != nil || (probeU.Scheme != "http" && probeU.Scheme != "https") || probeU.Host == "" {
		return fmt.Errorf("探测 URL 必须是有效的 http:// 或 https:// 地址")
	}

	if wh := strings.TrimSpace(c.Alerts.WebhookURL); wh != "" {
		u, err := url.Parse(wh)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("Webhook URL 必须是有效的 http:// 或 https:// 地址")
		}
	}

	if c.Updates.CoreIntervalHours < 1 || c.Updates.CoreIntervalHours > 8760 {
		return fmt.Errorf("内核更新间隔必须在 1 到 8760 小时之间")
	}
	if c.Updates.RulesIntervalHours < 1 || c.Updates.RulesIntervalHours > 8760 {
		return fmt.Errorf("规则更新间隔必须在 1 到 8760 小时之间")
	}
	if mirror := strings.TrimSpace(c.Updates.GitHubMirror); mirror != "" {
		u, err := url.Parse(mirror)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("GitHub 镜像前缀必须使用 https://")
		}
	}

	if c.SystemProxy.EndpointID != "" {
		if _, ok := epSet[c.SystemProxy.EndpointID]; !ok {
			return fmt.Errorf("系统代理引用了不存在的端口 %q", c.SystemProxy.EndpointID)
		}
	}
	if c.TUN.EndpointID != "" {
		if _, ok := epSet[c.TUN.EndpointID]; !ok {
			return fmt.Errorf("TUN 模式引用了不存在的端口 %q", c.TUN.EndpointID)
		}
	}
	if strings.ContainsAny(c.TUN.InterfaceName, " \t\r\n/\\:*?\"<>|") || len(c.TUN.InterfaceName) > 32 {
		return fmt.Errorf("TUN 虚拟网卡名称 %q 无效（仅支持 1-32 位不含空白与路径特殊字符的名称）", c.TUN.InterfaceName)
	}
	if pfx, err := netip.ParsePrefix(c.TUN.Address); err != nil || !pfx.Addr().Is4() {
		return fmt.Errorf("TUN IPv4 地址段 %q 无效（示例：%s）", c.TUN.Address, DefaultTUNAddress)
	}
	if c.TUN.EnableIPv6 {
		if pfx, err := netip.ParsePrefix(c.TUN.AddressIPv6); err != nil || !pfx.Addr().Is6() {
			return fmt.Errorf("TUN IPv6 地址段 %q 无效（示例：%s）", c.TUN.AddressIPv6, DefaultTUNAddressIPv6)
		}
	}
	if c.TUN.MTU < 576 || c.TUN.MTU > 65535 {
		return fmt.Errorf("TUN MTU 必须在 576 到 65535 之间")
	}
	switch c.TUN.Stack {
	case TUNStackMixed, TUNStackSystem, TUNStackGVisor:
	default:
		return fmt.Errorf("不支持的 TUN 协议栈 %q（仅支持 mixed、system 或 gvisor）", c.TUN.Stack)
	}

	return nil
}

func redactDNSAddress(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		if idx := strings.IndexAny(s, "?#"); idx >= 0 {
			s = s[:idx]
		}
		return s
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func validateDNSAddress(raw string, allowLocal bool) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("不能为空")
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return fmt.Errorf("地址不能包含空白字符")
	}
	if allowLocal && s == "local" {
		return nil
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("地址格式无效 %q", redactDNSAddress(raw))
	}
	if u.User != nil {
		return errors.New("DNS 地址不支持凭据段（user:pass@）")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("DNS 地址不支持查询参数或片段（仅支持路径）")
	}
	if pStr := u.Port(); pStr != "" {
		p, pErr := strconv.Atoi(pStr)
		if pErr != nil || p < 1 || p > 65535 {
			return fmt.Errorf("DNS 端口无效（需在 1-65535 之间）%q", redactDNSAddress(raw))
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "h3", "tls", "udp", "tcp":
		return nil
	default:
		return fmt.Errorf("不支持的协议 %q（仅支持 https://、h3://、tls://、udp://、tcp:// 或 local）", u.Scheme)
	}
}

func canonicalListenAddr(host string) netip.Addr {
	if host == "" {
		return netip.IPv6Unspecified()
	}
	if host == "localhost" {
		return netip.MustParseAddr("127.0.0.1")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap()
	}
	return netip.IPv4Unspecified()
}

func addrsConflict(a, b netip.Addr) bool {
	if a == b {
		return true
	}
	// :: (dual-stack) conflicts with any IPv4 or IPv6 bind on the same port.
	if a.IsUnspecified() && a.Is6() || b.IsUnspecified() && b.Is6() {
		return true
	}
	// 0.0.0.0 conflicts with any IPv4 bind on the same port.
	if (a.IsUnspecified() && a.Is4() && b.Is4()) || (b.IsUnspecified() && b.Is4() && a.Is4()) {
		return true
	}
	return false
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func (c Config) Clone() Config {
	out := c
	out.API.WebUIEnabled = cloneBoolPtr(c.API.WebUIEnabled)
	out.API.PublicHosts = cloneStrings(c.API.PublicHosts)

	out.Desktop.PopoverShowSwitch = cloneBoolPtr(c.Desktop.PopoverShowSwitch)
	out.Desktop.PopoverShowRouting = cloneBoolPtr(c.Desktop.PopoverShowRouting)
	out.Desktop.PopoverOrder = cloneStrings(c.Desktop.PopoverOrder)
	out.Desktop.PopoverHidden = cloneStrings(c.Desktop.PopoverHidden)
	out.SystemProxy.Bypass = cloneStrings(c.SystemProxy.Bypass)
	out.TUN.AutoRoute = cloneBoolPtr(c.TUN.AutoRoute)
	out.TUN.StrictRoute = cloneBoolPtr(c.TUN.StrictRoute)

	if c.Groups != nil {
		out.Groups = make([]NodeGroup, len(c.Groups))
		copy(out.Groups, c.Groups)
	}
	if c.Nodes != nil {
		out.Nodes = make([]Node, len(c.Nodes))
		for i, n := range c.Nodes {
			n.ALPN = cloneStrings(n.ALPN)
			out.Nodes[i] = n
		}
	}
	if c.Endpoints != nil {
		out.Endpoints = make([]Endpoint, len(c.Endpoints))
		for i, ep := range c.Endpoints {
			ep.NodeIDs = cloneStrings(ep.NodeIDs)
			out.Endpoints[i] = ep
		}
	}

	out.Routing.Whitelist = cloneStrings(c.Routing.Whitelist)
	out.Routing.Blacklist = cloneStrings(c.Routing.Blacklist)
	out.Routing.Block = cloneStrings(c.Routing.Block)

	out.DNS.RemoteDNSList = cloneStrings(c.DNS.RemoteDNSList)
	out.DNS.DirectDNSList = cloneStrings(c.DNS.DirectDNSList)
	if c.DNS.Hosts != nil {
		out.DNS.Hosts = make([]HostEntry, len(c.DNS.Hosts))
		for i, h := range c.DNS.Hosts {
			h.Addresses = cloneStrings(h.Addresses)
			out.DNS.Hosts[i] = h
		}
	}

	out.Alerts.NotifyEvents = AlertEventSwitches{
		AllDown:       cloneBoolPtr(c.Alerts.NotifyEvents.AllDown),
		Failover:      cloneBoolPtr(c.Alerts.NotifyEvents.Failover),
		Recovered:     cloneBoolPtr(c.Alerts.NotifyEvents.Recovered),
		FastestSwitch: cloneBoolPtr(c.Alerts.NotifyEvents.FastestSwitch),
		DNSSwitch:     cloneBoolPtr(c.Alerts.NotifyEvents.DNSSwitch),
		Updates:       cloneBoolPtr(c.Alerts.NotifyEvents.Updates),
		System:        cloneBoolPtr(c.Alerts.NotifyEvents.System),
	}
	return out
}

func (c Config) Redacted() Config {
	cp := c.Clone()
	cp.API.Token = ""
	cp.API.WebPassword = ""
	cp.API.WebPasswordHash = ""
	for i := range cp.Nodes {
		cp.Nodes[i].Password = ""
	}
	for i := range cp.Endpoints {
		cp.Endpoints[i].Auth.Password = ""
	}
	return cp
}

// DefaultGroupID returns the active default group ID (grp-default if present, otherwise the first group).
func (c Config) DefaultGroupID() string {
	for _, g := range c.Groups {
		if g.ID == DefaultGroupID {
			return g.ID
		}
	}
	if len(c.Groups) > 0 {
		return c.Groups[0].ID
	}
	return DefaultGroupID
}

// normalizeGroupsAndBindings ensures every node belongs to a group and every endpoint binds to a group,
// smoothly migrating legacy ungrouped nodes and direct node_ids endpoint bindings into groups.
func (c *Config) normalizeGroupsAndBindings() {
	uniqueGroupName := func(base string) string {
		base = strings.TrimSpace(base)
		if base == "" {
			base = DefaultGroupName
		}
		taken := make(map[string]struct{}, len(c.Groups))
		for _, g := range c.Groups {
			taken[strings.ToLower(g.Name)] = struct{}{}
		}
		if _, ok := taken[strings.ToLower(base)]; !ok {
			return base
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s %d", base, n)
			if _, ok := taken[strings.ToLower(cand)]; !ok {
				return cand
			}
		}
	}
	ensureDefaultGroup := func() string {
		for _, g := range c.Groups {
			if g.ID == DefaultGroupID {
				return g.ID
			}
		}
		def := NodeGroup{
			ID:       DefaultGroupID,
			Name:     uniqueGroupName(DefaultGroupName),
			Strategy: GroupStrategyOrder,
		}
		c.Groups = append([]NodeGroup{def}, c.Groups...)
		return def.ID
	}
	if len(c.Groups) == 0 {
		ensureDefaultGroup()
	}

	nodeIdxByID := make(map[string]int, len(c.Nodes))
	for i, n := range c.Nodes {
		nodeIdxByID[n.ID] = i
	}
	sameStringSlice := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	groupIDExists := func(id string) bool {
		for _, g := range c.Groups {
			if g.ID == id {
				return true
			}
		}
		return false
	}

	// 1. Migrate legacy endpoints bound directly via node_ids (when group_id is empty, or when
	//    caller populated node_ids on top of DefaultConfig's grp-default).
	for i := range c.Endpoints {
		ep := &c.Endpoints[i]
		if ep.GroupID != "" && len(ep.NodeIDs) > 0 && ep.GroupID == DefaultGroupID {
			ep.GroupID = ""
		}
		if ep.GroupID != "" {
			if ep.GroupID == DefaultGroupID && !groupIDExists(DefaultGroupID) {
				ep.GroupID = c.DefaultGroupID()
			}
			ep.NodeIDs = []string{}
			continue
		}
		if len(ep.NodeIDs) == 0 {
			continue
		}
		allExist := true
		for _, nid := range ep.NodeIDs {
			if _, ok := nodeIdxByID[nid]; !ok {
				allExist = false
				break
			}
		}
		if !allExist {
			// Leave invalid node_ids intact so Validate() reports the dangling node reference.
			continue
		}

		// Reuse an existing group if its ordered node list already matches exactly.
		matchedGID := ""
		for _, g := range c.Groups {
			if sameStringSlice(c.GroupNodeIDs(g.ID), ep.NodeIDs) {
				matchedGID = g.ID
				break
			}
		}
		if matchedGID != "" {
			ep.GroupID = matchedGID
			ep.NodeIDs = []string{}
			continue
		}

		// If all referenced nodes are currently ungrouped, group them in their exact priority order.
		allUngrouped := true
		for _, nid := range ep.NodeIDs {
			if c.Nodes[nodeIdxByID[nid]].GroupID != "" {
				allUngrouped = false
				break
			}
		}
		if allUngrouped {
			var targetGID string
			if len(c.GroupNodeIDs(DefaultGroupID)) == 0 && (ep.ID == "ep-default" || !groupIDExists(DefaultGroupID) || len(c.Groups) == 1) {
				targetGID = ensureDefaultGroup()
			} else {
				targetGID = "grp-mig-" + ep.ID
				if groupIDExists(targetGID) {
					targetGID = NewID("grp")
				}
				c.Groups = append(c.Groups, NodeGroup{
					ID:       targetGID,
					Name:     uniqueGroupName(ep.Name + " 分组"),
					Strategy: GroupStrategyOrder,
				})
			}
			wantedSet := make(map[string]struct{}, len(ep.NodeIDs))
			ordered := make([]Node, 0, len(ep.NodeIDs))
			for _, nid := range ep.NodeIDs {
				wantedSet[nid] = struct{}{}
				n := c.Nodes[nodeIdxByID[nid]]
				n.GroupID = targetGID
				ordered = append(ordered, n)
			}
			others := make([]Node, 0, len(c.Nodes)-len(ordered))
			for _, n := range c.Nodes {
				if _, ok := wantedSet[n.ID]; !ok {
					others = append(others, n)
				}
			}
			c.Nodes = append(ordered, others...)
			nodeIdxByID = make(map[string]int, len(c.Nodes))
			for idx, n := range c.Nodes {
				nodeIdxByID[n.ID] = idx
			}
			ep.GroupID = targetGID
			ep.NodeIDs = []string{}
			continue
		}

		// Preserve explicit custom node queue (subset or cross-group selection) intact instead of
		// silently replacing it with an unrelated whole group.
		ep.GroupID = ""
	}

	// 2. Assign any remaining ungrouped nodes to the default group.
	for i := range c.Nodes {
		if c.Nodes[i].GroupID == "" {
			c.Nodes[i].GroupID = ensureDefaultGroup()
		}
	}

	// 3. Assign any remaining endpoints without a group_id (and without invalid node_ids).
	// Security guard: if the default group already contains nodes (e.g. legacy ungrouped nodes),
	// keep an intentionally unbound legacy endpoint isolated in an empty group instead of
	// unexpectedly granting it outbound access on upgrade.
	for i := range c.Endpoints {
		if c.Endpoints[i].GroupID == "" && len(c.Endpoints[i].NodeIDs) == 0 {
			defID := c.DefaultGroupID()
			if len(c.GroupNodeIDs(defID)) == 0 {
				c.Endpoints[i].GroupID = defID
			} else {
				emptyGID := "grp-unbound-" + c.Endpoints[i].ID
				if groupIDExists(emptyGID) {
					emptyGID = NewID("grp")
				}
				c.Groups = append(c.Groups, NodeGroup{
					ID:       emptyGID,
					Name:     uniqueGroupName(c.Endpoints[i].Name + "（未绑定）"),
					Strategy: GroupStrategyOrder,
				})
				c.Endpoints[i].GroupID = emptyGID
			}
		}
		if c.Endpoints[i].GroupID != "" {
			c.Endpoints[i].NodeIDs = []string{}
		}
	}
}

func (c Config) FindGroup(id string) (NodeGroup, bool) {
	for _, g := range c.Groups {
		if g.ID == id {
			return g, true
		}
	}
	return NodeGroup{}, false
}

// GroupNodeIDs returns the ordered node IDs belonging to groupID, following Config.Nodes order.
func (c Config) GroupNodeIDs(groupID string) []string {
	if groupID == "" {
		return []string{}
	}
	out := make([]string, 0)
	for _, n := range c.Nodes {
		if n.GroupID == groupID {
			out = append(out, n.ID)
		}
	}
	return out
}

// EffectiveEndpointNodeIDs resolves the ordered node IDs routed by ep.
// When ep.GroupID is specified, it follows the group's ordered nodes; otherwise it uses ep.NodeIDs.
func (c Config) EffectiveEndpointNodeIDs(ep Endpoint) []string {
	if ep.GroupID != "" {
		return c.GroupNodeIDs(ep.GroupID)
	}
	out := make([]string, len(ep.NodeIDs))
	copy(out, ep.NodeIDs)
	return out
}

// BindGroupConflict reports whether new nodes placed in groupID can be bound to ep. A port that
// follows a group only routes that group's members, so binding nodes of another group to it would
// look successful while the port never gets them.
func (c Config) BindGroupConflict(ep Endpoint, groupID string) error {
	groupID = strings.TrimSpace(groupID)
	if ep.GroupID == "" || groupID == "" || groupID == ep.GroupID {
		return nil
	}
	groupLabel := func(id string) string {
		if g, ok := c.FindGroup(id); ok && strings.TrimSpace(g.Name) != "" {
			return fmt.Sprintf("「%s」（%s）", g.Name, id)
		}
		return fmt.Sprintf("「%s」", id)
	}
	return fmt.Errorf("端口 %s 跟随分组%s，节点却被指定到分组%s，该端口不会使用这些节点；请不指定分组、改选分组%s，或绑定到其他端口",
		ep.ID, groupLabel(ep.GroupID), groupLabel(groupID), groupLabel(ep.GroupID))
}

func (c Config) FindNode(id string) (Node, bool) {
	for _, n := range c.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

func (c Config) FindEndpoint(id string) (Endpoint, bool) {
	for _, ep := range c.Endpoints {
		if ep.ID == id {
			return ep, true
		}
	}
	return Endpoint{}, false
}

type Store struct {
	mu    sync.RWMutex
	paths Paths
}

func NewStore(paths Paths) *Store {
	return &Store{paths: paths}
}

func (s *Store) Paths() Paths {
	return s.paths
}

func (s *Store) withFileLock(exclusive bool, fn func() error) error {
	if err := s.paths.Ensure(); err != nil {
		return err
	}
	lockPath := filepath.Join(s.paths.ConfigDir, ".config.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil && !exclusive {
		// Read-only config directory or mount: readers still lock an existing lock file
		// read-only, or proceed unlocked when even that is impossible (nobody can write).
		if f, err = os.Open(lockPath); err != nil {
			return fn()
		}
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := fileutil.LockFile(f, exclusive, false); err != nil {
		return err
	}
	defer func() { _ = fileutil.UnlockFile(f) }()
	return fn()
}

// DecodeConfigBytes unmarshals persisted or imported JSON into a clean Config baseline so
// DefaultConfig's slice defaults (such as ep-default.GroupID or ipv6_mode=reject) never leak
// into legacy or customized configs across Load, LoadIfExists, Update, and BackupImport.
func DecodeConfigBytes(data []byte) (Config, error) {
	cfg := DefaultConfig()
	cfg.Groups = nil
	cfg.Endpoints = nil
	cfg.Routing.IPv6Mode = ""
	cfg.DNS.RemoteDNSList = nil
	cfg.DNS.DirectDNSList = nil
	cfg.DNS.Hosts = nil
	cfg.Desktop.PopoverOrder = nil
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadIfExists reads config.json without creating one on disk (used by read-only CLI commands like help/version).
func (s *Store) LoadIfExists() (Config, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(s.paths.ConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	cfg, err := DecodeConfigBytes(data)
	if err != nil {
		return Config{}, false, err
	}
	cfg.Normalize()
	return cfg, true, nil
}

func (s *Store) Load() (Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var cfg Config
	legacyPlain := ""
	err := s.withFileLock(false, func() error {
		data, err := os.ReadFile(s.paths.ConfigFile)
		if errors.Is(err, os.ErrNotExist) {
			cfg = DefaultConfig()
			return writeAtomic(s.paths.ConfigFile, cfg)
		}
		if err != nil {
			return fmt.Errorf("read config: %w", err)
		}
		cfg, err = DecodeConfigBytes(data)
		if err != nil {
			return fmt.Errorf("parse config %s: %w", s.paths.ConfigFile, err)
		}
		legacyPlain = cfg.API.WebPassword
		cfg.Normalize()
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("invalid config %s: %w", s.paths.ConfigFile, err)
		}
		return nil
	})
	if err != nil || legacyPlain == "" {
		return cfg, err
	}
	// The file still carries a plaintext Web password from an older version. The in-memory
	// config above is already migrated; persisting is best effort (a read-only directory
	// must not break startup) and is simply retried on the next load.
	_ = s.withFileLock(true, func() error {
		data, err := os.ReadFile(s.paths.ConfigFile)
		if err != nil {
			return err
		}
		disk, err := DecodeConfigBytes(data)
		if err != nil {
			return err
		}
		alreadyMigrated := disk.API.WebPassword == ""
		if disk.API.WebPassword == legacyPlain {
			// Unchanged since the shared-lock read: reuse the hash computed above.
			disk.API.WebPassword = ""
			disk.API.WebPasswordHash = cfg.API.WebPasswordHash
		}
		disk.Normalize()
		if err := disk.Validate(); err != nil {
			return err
		}
		if !alreadyMigrated {
			if err := writeAtomic(s.paths.ConfigFile, disk); err != nil {
				return err
			}
		}
		cfg = disk
		return nil
	})
	return cfg, nil
}

func (s *Store) Save(cfg Config) error {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withFileLock(true, func() error {
		return writeAtomic(s.paths.ConfigFile, cfg)
	})
}

// Update atomically loads, mutates, validates, and persists the config under a single
// cross-process exclusive file lock so concurrent offline CLI writes never overwrite each other.
func (s *Store) Update(fn func(*Config) error) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Config
	err := s.withFileLock(true, func() error {
		var cfg Config
		data, err := os.ReadFile(s.paths.ConfigFile)
		if errors.Is(err, os.ErrNotExist) {
			cfg = DefaultConfig()
		} else if err != nil {
			return fmt.Errorf("read config: %w", err)
		} else {
			cfg, err = DecodeConfigBytes(data)
			if err != nil {
				return fmt.Errorf("parse config %s: %w", s.paths.ConfigFile, err)
			}
			cfg.Normalize()
		}
		if err := fn(&cfg); err != nil {
			return err
		}
		cfg.Normalize()
		if err := cfg.Validate(); err != nil {
			return err
		}
		if err := writeAtomic(s.paths.ConfigFile, cfg); err != nil {
			return err
		}
		out = cfg
		return nil
	})
	return out, err
}

func writeAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	data = append(data, '\n')
	return fileutil.WriteFileAtomic(path, data, 0o600)
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func isKnownPopoverBlock(id string) bool {
	for _, def := range DefaultPopoverOrder {
		if id == def {
			return true
		}
	}
	return false
}

func normalizePopoverOrder(in []string) []string {
	seen := make(map[string]struct{}, len(DefaultPopoverOrder))
	out := make([]string, 0, len(DefaultPopoverOrder))
	for _, raw := range in {
		id := strings.ToLower(strings.TrimSpace(raw))
		if !isKnownPopoverBlock(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, def := range DefaultPopoverOrder {
		if _, ok := seen[def]; !ok {
			out = append(out, def)
		}
	}
	return out
}

func normalizePopoverHidden(in []string) []string {
	seen := make(map[string]struct{}, len(DefaultPopoverOrder))
	out := make([]string, 0)
	for _, raw := range in {
		id := strings.ToLower(strings.TrimSpace(raw))
		if !isKnownPopoverBlock(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
