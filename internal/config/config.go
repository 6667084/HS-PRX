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
	"syscall"
	"time"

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

	BlacklistActionProxy = "proxy"
	BlacklistActionBlock = "block"

	DefaultRemoteDNS = "https://1.1.1.1/dns-query"
	DefaultDirectDNS = "local"
)

// DefaultRemoteDNSList provides multiple independent encrypted DNS vendors using literal-IP DoH
// so there is zero bootstrap lookup overhead and no single-provider point of failure.
var DefaultRemoteDNSList = []string{
	"https://1.1.1.1/dns-query",      // Cloudflare
	"https://8.8.8.8/dns-query",      // Google
	"https://9.9.9.9/dns-query",      // Quad9
	"https://94.140.14.14/dns-query", // AdGuard
}

type Config struct {
	Version   int           `json:"version"`
	Language  string        `json:"language"`
	API       APIConfig     `json:"api"`
	Desktop   DesktopConfig `json:"desktop"`
	Groups    []NodeGroup   `json:"groups"`
	Nodes     []Node        `json:"nodes"`
	Endpoints []Endpoint    `json:"endpoints"`
	Routing   RoutingConfig `json:"routing"`
	DNS       DNSConfig     `json:"dns"`
	Health    HealthConfig  `json:"health"`
	Alerts    AlertConfig   `json:"alerts"`
	Updates   UpdateConfig  `json:"updates"`
}

type NodeGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DesktopConfig struct {
	PopoverMode     bool `json:"popover_mode"`
	HideDockIcon    bool `json:"hide_dock_icon"`
	HideMenuBarIcon bool `json:"hide_menu_bar_icon"`
	HideStatusBar   bool `json:"hide_status_bar"`
}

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
	return runtime.GOOS != "darwin"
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
	Mode            string   `json:"mode"` // bypass_cn | whitelist | blacklist
	BypassPrivate   bool     `json:"bypass_private"`
	BlacklistAction string   `json:"blacklist_action"` // proxy | block
	Whitelist       []string `json:"whitelist"`
	Blacklist       []string `json:"blacklist"`
	Block           []string `json:"block"`
}

type DNSConfig struct {
	RemoteDNS         string   `json:"remote_dns"`           // Active/preferred encrypted DoH/DoH3/DoT routed via proxy pool
	RemoteDNSList     []string `json:"remote_dns_list"`      // Multi-vendor backup encrypted DNS pool for failover & fastest selection
	DirectDNS         string   `json:"direct_dns"`           // "local" or udp://IP / https://... used only for CN/LAN/bootstrap
	Strategy          string   `json:"strategy"`             // "" | prefer_ipv4 | ipv4_only | prefer_ipv6
	HijackDNS         bool     `json:"hijack_dns"`           // Intercept raw DNS traffic sent through proxy ports
	ResolveForIPRules bool     `json:"resolve_for_ip_rules"` // Resolve domain via leak-free split DNS before geoip-cn / ip_cidr / ip_is_private
	CacheCapacity     int      `json:"cache_capacity"`       // DNS in-memory cache capacity (default 8192)
	OptimisticCache   bool     `json:"optimistic_cache"`     // RFC 8767 optimistic cache: instant 0ms hit with background refresh
	AutoFailover      bool     `json:"auto_failover"`        // Automatically fail over to healthy backup DNS vendor on outage
}

type HealthConfig struct {
	IntervalSec      int    `json:"interval_sec"`
	TimeoutMS        int    `json:"timeout_ms"`
	FailThreshold    int    `json:"fail_threshold"`
	RecoverThreshold int    `json:"recover_threshold"`
	ProbeURL         string `json:"probe_url"`
	AutoRecover      bool   `json:"auto_recover"`
}

type AlertConfig struct {
	DesktopNotify bool   `json:"desktop_notify"`
	CriticalPopup bool   `json:"critical_popup"`
	WebhookURL    string `json:"webhook_url,omitempty"`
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

func ResolvePaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home dir: %w", err)
	}

	cfgDir := strings.TrimSpace(os.Getenv("HS_PRX_CONFIG_DIR"))
	if cfgDir == "" {
		cfgDir = filepath.Join(home, ".config", "hs-prx")
	}

	dataDir := strings.TrimSpace(os.Getenv("HS_PRX_DATA_DIR"))
	if dataDir == "" {
		if runtime.GOOS == "darwin" {
			dataDir = filepath.Join(home, "Library", "Application Support", "hs-prx")
		} else {
			xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
			if xdg != "" {
				dataDir = filepath.Join(xdg, "hs-prx")
			} else {
				dataDir = filepath.Join(home, ".local", "share", "hs-prx")
			}
		}
	}

	return Paths{
		ConfigDir:  cfgDir,
		ConfigFile: filepath.Join(cfgDir, "config.json"),
		DataDir:    dataDir,
		BinDir:     filepath.Join(dataDir, "bin"),
		RulesDir:   filepath.Join(dataDir, "rules"),
		RuntimeDir: filepath.Join(dataDir, "runtime"),
		LogFile:    filepath.Join(dataDir, "hs-prx.log"),
		StateFile:  filepath.Join(dataDir, "updater-state.json"),
	}, nil
}

func (p Paths) Ensure() error {
	for _, dir := range []string{p.ConfigDir, p.DataDir, p.BinDir, p.RulesDir, p.RuntimeDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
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
			PopoverMode:     true,
			HideDockIcon:    true,
			HideMenuBarIcon: false,
			HideStatusBar:   false,
		},
		Groups: []NodeGroup{},
		Nodes:  []Node{},
		Endpoints: []Endpoint{
			{
				ID:       "ep-default",
				Name:     "默认端口",
				Protocol: ProtocolMixed,
				Listen:   "127.0.0.1",
				Port:     23333,
				Auth:     AuthConfig{},
				NodeIDs:  []string{},
				Enabled:  true,
			},
		},
		Routing: RoutingConfig{
			Mode:            RouteBypassCN,
			BypassPrivate:   true,
			BlacklistAction: BlacklistActionProxy,
			Whitelist:       []string{},
			Blacklist:       []string{},
			Block:           []string{},
		},
		DNS: DNSConfig{
			RemoteDNS:         DefaultRemoteDNS,
			RemoteDNSList:     append([]string(nil), DefaultRemoteDNSList...),
			DirectDNS:         DefaultDirectDNS,
			Strategy:          "prefer_ipv4",
			HijackDNS:         true,
			ResolveForIPRules: true,
			CacheCapacity:     8192,
			OptimisticCache:   true,
			AutoFailover:      true,
		},
		Health: HealthConfig{
			IntervalSec:      10,
			TimeoutMS:        5000,
			FailThreshold:    2,
			RecoverThreshold: 2,
			ProbeURL:         "https://www.gstatic.com/generate_204",
			AutoRecover:      true,
		},
		Alerts: AlertConfig{
			DesktopNotify: true,
			CriticalPopup: true,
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
	if c.Groups == nil {
		c.Groups = []NodeGroup{}
	}
	for i := range c.Groups {
		c.Groups[i].ID = strings.TrimSpace(c.Groups[i].ID)
		if c.Groups[i].ID == "" {
			c.Groups[i].ID = NewID("grp")
		}
		c.Groups[i].Name = strings.TrimSpace(c.Groups[i].Name)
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
		if c.Endpoints[i].GroupID != "" {
			c.Endpoints[i].NodeIDs = []string{}
		} else {
			if c.Endpoints[i].NodeIDs == nil {
				c.Endpoints[i].NodeIDs = []string{}
			}
			c.Endpoints[i].NodeIDs = dedupeStrings(c.Endpoints[i].NodeIDs)
		}
	}
	if c.Routing.Mode == "" {
		c.Routing.Mode = RouteBypassCN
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
	c.DNS.Strategy = strings.TrimSpace(c.DNS.Strategy)
	if c.DNS.CacheCapacity <= 0 {
		c.DNS.CacheCapacity = 8192
	}
	if c.Health.IntervalSec <= 0 {
		c.Health.IntervalSec = 10
	}
	if c.Health.TimeoutMS <= 0 {
		c.Health.TimeoutMS = 5000
	}
	if c.Health.FailThreshold <= 0 {
		c.Health.FailThreshold = 2
	}
	if c.Health.RecoverThreshold <= 0 {
		c.Health.RecoverThreshold = 2
	}
	if strings.TrimSpace(c.Health.ProbeURL) == "" {
		c.Health.ProbeURL = "https://www.gstatic.com/generate_204"
	}
	if c.Updates.CoreIntervalHours <= 0 {
		c.Updates.CoreIntervalHours = 24
	}
	if c.Updates.RulesIntervalHours <= 0 {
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
		if n.GroupID != "" {
			if _, ok := groupSet[n.GroupID]; !ok {
				return fmt.Errorf("节点 %q 引用了不存在的分组 %q", n.ID, n.GroupID)
			}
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
			if _, err := time.ParseDuration(n.IdleSessionCheckInterval); err != nil {
				return fmt.Errorf("节点 %q 空闲会话检测间隔格式无效：%w", n.ID, err)
			}
		}
		if n.IdleSessionTimeout != "" {
			if _, err := time.ParseDuration(n.IdleSessionTimeout); err != nil {
				return fmt.Errorf("节点 %q 空闲会话超时格式无效：%w", n.ID, err)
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
		if ep.GroupID != "" {
			if _, ok := groupSet[ep.GroupID]; !ok {
				return fmt.Errorf("代理端口 %q 引用了不存在的节点分组 %q", ep.ID, ep.GroupID)
			}
		}
		for _, nid := range ep.NodeIDs {
			if _, ok := nodeSet[nid]; !ok {
				return fmt.Errorf("代理端口 %q 引用了不存在的节点 %q", ep.ID, nid)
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
	for _, r := range c.DNS.RemoteDNSList {
		if err := validateDNSAddress(r, false); err != nil {
			return fmt.Errorf("备选远端加密 DNS %q 无效：%w", r, err)
		}
	}
	if c.DNS.CacheCapacity < 0 || c.DNS.CacheCapacity > 65536 {
		return fmt.Errorf("DNS 缓存容量必须在 0 到 65536 之间")
	}
	if err := validateDNSAddress(c.DNS.DirectDNS, true); err != nil {
		return fmt.Errorf("直连 DNS 无效：%w", err)
	}
	switch c.DNS.Strategy {
	case "", "prefer_ipv4", "ipv4_only", "prefer_ipv6", "ipv6_only":
	default:
		return fmt.Errorf("不支持的 DNS 解析策略 %q", c.DNS.Strategy)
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

	return nil
}

func validateDNSAddress(raw string, allowLocal bool) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("不能为空")
	}
	if allowLocal && s == "local" {
		return nil
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return fmt.Errorf("地址格式无效 %q", raw)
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

func (c Config) Clone() Config {
	raw, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(raw, &out)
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
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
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
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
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
		cfg = DefaultConfig()
		if err := json.Unmarshal(data, &cfg); err != nil {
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
		disk := DefaultConfig()
		if err := json.Unmarshal(data, &disk); err != nil {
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

func writeAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".hs-prx-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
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
