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

type Config struct {
	Version   int           `json:"version"`
	Language  string        `json:"language"`
	API       APIConfig     `json:"api"`
	Nodes     []Node        `json:"nodes"`
	Endpoints []Endpoint    `json:"endpoints"`
	Routing   RoutingConfig `json:"routing"`
	DNS       DNSConfig     `json:"dns"`
	Health    HealthConfig  `json:"health"`
	Alerts    AlertConfig   `json:"alerts"`
	Updates   UpdateConfig  `json:"updates"`
}

type APIConfig struct {
	Listen string `json:"listen"`
	Token  string `json:"token,omitempty"`
}

type Node struct {
	ID                       string   `json:"id"`
	Name                     string   `json:"name"`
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
	RemoteDNS         string `json:"remote_dns"`          // Encrypted DoH/DoT or udp:// routed via proxy pool (default https://1.1.1.1/dns-query)
	DirectDNS         string `json:"direct_dns"`          // "local" or udp://IP / https://... used only for CN/LAN/bootstrap
	Strategy          string `json:"strategy"`            // "" | prefer_ipv4 | ipv4_only | prefer_ipv6
	HijackDNS         bool   `json:"hijack_dns"`          // Intercept raw DNS traffic sent through proxy ports
	ResolveForIPRules bool   `json:"resolve_for_ip_rules"` // Resolve domain via leak-free split DNS before geoip-cn / ip_cidr / ip_is_private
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
		Nodes: []Node{},
		Endpoints: []Endpoint{
			{
				ID:       "ep-default",
				Name:     "Default",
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
			DirectDNS:         DefaultDirectDNS,
			Strategy:          "prefer_ipv4",
			HijackDNS:         true,
			ResolveForIPRules: true,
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
			CoreAutoUpdate:     false,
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
			c.Endpoints[i].Name = fmt.Sprintf("Port %d", c.Endpoints[i].Port)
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
		if c.Endpoints[i].NodeIDs == nil {
			c.Endpoints[i].NodeIDs = []string{}
		}
		c.Endpoints[i].NodeIDs = dedupeStrings(c.Endpoints[i].NodeIDs)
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
	c.DNS.DirectDNS = strings.TrimSpace(c.DNS.DirectDNS)
	if c.DNS.DirectDNS == "" {
		c.DNS.DirectDNS = DefaultDirectDNS
	}
	c.DNS.Strategy = strings.TrimSpace(c.DNS.Strategy)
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
		return fmt.Errorf("invalid api.listen %q: %w", c.API.Listen, err)
	}
	apiPort, err := strconv.Atoi(apiPortStr)
	if err != nil || apiPort < 0 || apiPort > 65535 {
		return fmt.Errorf("invalid api.listen port %q", apiPortStr)
	}
	if apiHost != "" && apiHost != "localhost" {
		addr, err := netip.ParseAddr(apiHost)
		if err != nil {
			return fmt.Errorf("invalid api.listen host %q", apiHost)
		}
		if !addr.Unmap().IsLoopback() && strings.TrimSpace(c.API.Token) == "" {
			return fmt.Errorf("api.token is required when api.listen (%s) binds non-loopback", c.API.Listen)
		}
	} else if apiHost == "" && strings.TrimSpace(c.API.Token) == "" {
		return fmt.Errorf("api.token is required when api.listen (%s) binds all interfaces", c.API.Listen)
	}

	nodeSet := make(map[string]struct{}, len(c.Nodes))
	for _, n := range c.Nodes {
		if n.ID == "" {
			return errors.New("node id is required")
		}
		if _, dup := nodeSet[n.ID]; dup {
			return fmt.Errorf("duplicate node id %q", n.ID)
		}
		nodeSet[n.ID] = struct{}{}
		if n.Server == "" {
			return fmt.Errorf("node %q: server is required", n.ID)
		}
		if n.Port < 1 || n.Port > 65535 {
			return fmt.Errorf("node %q: port %d out of range (1-65535)", n.ID, n.Port)
		}
		if n.Password == "" {
			return fmt.Errorf("node %q: password is required", n.ID)
		}
		if n.IdleSessionCheckInterval != "" {
			if _, err := time.ParseDuration(n.IdleSessionCheckInterval); err != nil {
				return fmt.Errorf("node %q: invalid idle_session_check_interval: %w", n.ID, err)
			}
		}
		if n.IdleSessionTimeout != "" {
			if _, err := time.ParseDuration(n.IdleSessionTimeout); err != nil {
				return fmt.Errorf("node %q: invalid idle_session_timeout: %w", n.ID, err)
			}
		}
		if n.MinIdleSession < 0 {
			return fmt.Errorf("node %q: min_idle_session cannot be negative", n.ID)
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
		binds = append(binds, bindEntry{owner: "api", addr: apiAddr, port: apiPort})
	}

	for _, ep := range c.Endpoints {
		if ep.ID == "" {
			return errors.New("endpoint id is required")
		}
		if _, dup := epSet[ep.ID]; dup {
			return fmt.Errorf("duplicate endpoint id %q", ep.ID)
		}
		epSet[ep.ID] = struct{}{}
		switch ep.Protocol {
		case ProtocolMixed, ProtocolHTTP, ProtocolSOCKS5:
		default:
			return fmt.Errorf("endpoint %q: unsupported protocol %q", ep.ID, ep.Protocol)
		}
		if ep.Port < 1 || ep.Port > 65535 {
			return fmt.Errorf("endpoint %q: port %d out of range (1-65535)", ep.ID, ep.Port)
		}
		addr, err := netip.ParseAddr(ep.Listen)
		if err != nil {
			return fmt.Errorf("endpoint %q: invalid listen IP %q", ep.ID, ep.Listen)
		}
		addr = addr.Unmap()
		if ep.Auth.Enabled {
			if strings.TrimSpace(ep.Auth.Username) == "" {
				return fmt.Errorf("endpoint %q: auth.username is required when auth is enabled", ep.ID)
			}
			if ep.Auth.Password == "" {
				return fmt.Errorf("endpoint %q: auth.password is required when auth is enabled", ep.ID)
			}
		}
		for _, nid := range ep.NodeIDs {
			if _, ok := nodeSet[nid]; !ok {
				return fmt.Errorf("endpoint %q: references unknown node %q", ep.ID, nid)
			}
		}
		if ep.Enabled {
			for _, prev := range binds {
				if prev.port != ep.Port {
					continue
				}
				if addrsConflict(prev.addr, addr) {
					return fmt.Errorf("endpoint %q (%s:%d) conflicts with %s (%s:%d)", ep.ID, addr, ep.Port, prev.owner, prev.addr, prev.port)
				}
			}
			binds = append(binds, bindEntry{owner: ep.ID, addr: addr, port: ep.Port})
		}
	}

	switch c.Routing.Mode {
	case RouteBypassCN, RouteWhitelist, RouteBlacklist:
	default:
		return fmt.Errorf("unsupported routing.mode %q", c.Routing.Mode)
	}
	switch c.Routing.BlacklistAction {
	case BlacklistActionProxy, BlacklistActionBlock:
	default:
		return fmt.Errorf("unsupported routing.blacklist_action %q", c.Routing.BlacklistAction)
	}
	if _, err := ParseRuleLines(c.Routing.Whitelist); err != nil {
		return fmt.Errorf("routing.whitelist: %w", err)
	}
	if _, err := ParseRuleLines(c.Routing.Blacklist); err != nil {
		return fmt.Errorf("routing.blacklist: %w", err)
	}
	if _, err := ParseRuleLines(c.Routing.Block); err != nil {
		return fmt.Errorf("routing.block: %w", err)
	}

	if err := validateDNSAddress(c.DNS.RemoteDNS, false); err != nil {
		return fmt.Errorf("dns.remote_dns: %w", err)
	}
	if err := validateDNSAddress(c.DNS.DirectDNS, true); err != nil {
		return fmt.Errorf("dns.direct_dns: %w", err)
	}
	switch c.DNS.Strategy {
	case "", "prefer_ipv4", "ipv4_only", "prefer_ipv6", "ipv6_only":
	default:
		return fmt.Errorf("unsupported dns.strategy %q", c.DNS.Strategy)
	}

	if c.Health.IntervalSec < 1 || c.Health.IntervalSec > 3600 {
		return fmt.Errorf("health.interval_sec must be between 1 and 3600")
	}
	if c.Health.TimeoutMS < 200 || c.Health.TimeoutMS > 60000 {
		return fmt.Errorf("health.timeout_ms must be between 200 and 60000")
	}
	if c.Health.FailThreshold < 1 || c.Health.FailThreshold > 20 {
		return fmt.Errorf("health.fail_threshold must be between 1 and 20")
	}
	if c.Health.RecoverThreshold < 1 || c.Health.RecoverThreshold > 20 {
		return fmt.Errorf("health.recover_threshold must be between 1 and 20")
	}
	probeU, err := url.Parse(c.Health.ProbeURL)
	if err != nil || (probeU.Scheme != "http" && probeU.Scheme != "https") || probeU.Host == "" {
		return fmt.Errorf("health.probe_url must be a valid http:// or https:// URL")
	}

	if wh := strings.TrimSpace(c.Alerts.WebhookURL); wh != "" {
		u, err := url.Parse(wh)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("alerts.webhook_url must be a valid http:// or https:// URL")
		}
	}

	if c.Updates.CoreIntervalHours < 1 || c.Updates.CoreIntervalHours > 8760 {
		return fmt.Errorf("updates.core_interval_hours must be between 1 and 8760")
	}
	if c.Updates.RulesIntervalHours < 1 || c.Updates.RulesIntervalHours > 8760 {
		return fmt.Errorf("updates.rules_interval_hours must be between 1 and 8760")
	}
	if mirror := strings.TrimSpace(c.Updates.GitHubMirror); mirror != "" {
		u, err := url.Parse(mirror)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("updates.github_mirror must use https://")
		}
	}

	return nil
}

func validateDNSAddress(raw string, allowLocal bool) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("cannot be empty")
	}
	if allowLocal && s == "local" {
		return nil
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid DNS endpoint %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "tls", "udp", "tcp":
		return nil
	default:
		return fmt.Errorf("unsupported DNS scheme %q (use https://, tls://, udp://, tcp://, or local)", u.Scheme)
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
	for i := range cp.Nodes {
		cp.Nodes[i].Password = ""
	}
	for i := range cp.Endpoints {
		cp.Endpoints[i].Auth.Password = ""
	}
	return cp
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
		cfg.Normalize()
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("invalid config %s: %w", s.paths.ConfigFile, err)
		}
		return nil
	})
	return cfg, err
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
