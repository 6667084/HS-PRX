package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/geoip"
	"github.com/6667084/HS-PRX/internal/health"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
	"github.com/6667084/HS-PRX/internal/stats"
	"github.com/6667084/HS-PRX/internal/sysproxy"
	"github.com/6667084/HS-PRX/internal/updater"
)

var (
	Version   = "1.16.0"
	BuildMode = "cli"
)

const (
	maxLogSizeBytes       = 10 << 20 // 10 MiB log rotation threshold
	maxSupervisorFailures = 5
	stableUptimeReset     = 60 * time.Second
)

type RuntimeCapabilities struct {
	DesktopUI           bool   `json:"desktop_ui"`
	WebDaemonSystem     bool   `json:"web_daemon_system"`
	NativeNotifications bool   `json:"native_notifications"`
	CriticalPopupDialog bool   `json:"critical_popup_dialog"`
	InAppUpgrade        bool   `json:"in_app_upgrade"`
	WebUpdateHint       bool   `json:"web_update_hint"`
	SystemProxyTakeover bool   `json:"system_proxy_takeover"`
	WintunTUN           bool   `json:"wintun_tun"`
	WintunPrivileged    bool   `json:"wintun_privileged"`
	WindowsService      bool   `json:"windows_service"`
	RuntimeMode         string `json:"runtime_mode,omitempty"`
	InstallType         string `json:"install_type,omitempty"`
	Scope               string `json:"scope,omitempty"`
}

type TUNStatus struct {
	Supported      bool   `json:"supported"`
	Active         bool   `json:"active"`
	Privileged     bool   `json:"privileged"`
	NeedsElevation bool   `json:"needs_elevation,omitempty"`
	EndpointID     string `json:"endpoint_id,omitempty"`
	InterfaceName  string `json:"interface_name,omitempty"`
	Address        string `json:"address,omitempty"`
	Stack          string `json:"stack,omitempty"`
	LastError      string `json:"last_error,omitempty"`
}

var ErrConfigConflict = errors.New("配置已被其他客户端更新，请刷新后重试")

// ConfigConflictError is returned when an optimistic concurrency check (If-Match / expected_revision) fails.
type ConfigConflictError struct {
	Expected uint64
	Current  uint64
}

func (e *ConfigConflictError) Error() string {
	return fmt.Sprintf("%s（期望版本 %d，当前版本 %d）", ErrConfigConflict.Error(), e.Expected, e.Current)
}

func (e *ConfigConflictError) Unwrap() error { return ErrConfigConflict }

type StatusSnapshot struct {
	Version                string                `json:"version"`
	ConfigRevision         uint64                `json:"config_revision"`
	BuildMode              string                `json:"build_mode"`
	DeploymentEnv          string                `json:"deployment_env"`
	DeploymentLabel        string                `json:"deployment_label"`
	InContainer            bool                  `json:"in_container,omitempty"`
	OS                     string                `json:"os"`
	Arch                   string                `json:"arch"`
	Language               string                `json:"language"`
	APIListen              string                `json:"api_listen,omitempty"`
	TokenProtected         bool                  `json:"token_protected,omitempty"`
	WebUIEnabled           bool                  `json:"web_ui_enabled"`
	WebAuthEnabled         bool                  `json:"web_auth_enabled,omitempty"`
	WebUsername            string                `json:"web_username,omitempty"`
	WebUIDisabled          bool                  `json:"web_ui_disabled,omitempty"`
	Capabilities           RuntimeCapabilities      `json:"capabilities"`
	Desktop                config.DesktopConfig     `json:"desktop"`
	SystemProxyConfig      config.SystemProxyConfig `json:"system_proxy_config"`
	SystemProxyStatus      sysproxy.Status          `json:"system_proxy_status"`
	TUNConfig              config.TUNConfig         `json:"tun_config"`
	TUNStatus              TUNStatus                `json:"tun_status"`
	Core                   singbox.Status           `json:"core"`
	HostNetwork            health.NetworkState   `json:"host_network"`
	Routing                config.RoutingConfig  `json:"routing"`
	DNS                    config.DNSConfig      `json:"dns"`
	DNSStatus              []DNSServerStatus     `json:"dns_status,omitempty"`
	DirectDNSStatus        []DNSServerStatus     `json:"direct_dns_status,omitempty"`
	DNSCache               DNSCacheStatus        `json:"dns_cache"`
	Groups                 []config.NodeGroup    `json:"groups"`
	Endpoints              []EndpointRuntime     `json:"endpoints"`
	Nodes                  []NodeRuntime         `json:"nodes"`
	ProbeProgress          health.ProbeProgress  `json:"probe_progress"`
	Stats                  stats.Summary         `json:"stats"`
	HealthConfig           config.HealthConfig   `json:"health_config"`
	AlertConfig            config.AlertConfig    `json:"alert_config"`
	NotificationPermission notify.PermissionInfo `json:"notification_permission"`
	UpdateConfig           config.UpdateConfig   `json:"update_config"`
	UpdateState            updater.State         `json:"update_state"`
	RecentEvents           []notify.Event        `json:"recent_events"`
	CriticalDown           []string              `json:"critical_down,omitempty"`
	Timestamp              time.Time             `json:"timestamp"`
}

type EndpointRuntime struct {
	Endpoint         config.Endpoint `json:"endpoint"`
	GroupID          string          `json:"group_id,omitempty"`
	GroupName        string          `json:"group_name,omitempty"`
	GroupStrategy    string          `json:"group_strategy,omitempty"`
	EffectiveNodeIDs []string        `json:"effective_node_ids"`
	ActiveNodeID     string          `json:"active_node_id,omitempty"`
	ActiveNodeName   string          `json:"active_node_name,omitempty"`
	ManualPinned     bool            `json:"manual_pinned,omitempty"`
	AllDown          bool            `json:"all_down"`
	LastSwitchAt     time.Time       `json:"last_switch_at,omitempty"`
	LastSwitchMsg    string          `json:"last_switch_msg,omitempty"`
	// ListenUnavailable marks an enabled port that is not listening because its listen address
	// is not assigned to any local interface yet (see listenGuard).
	ListenUnavailable bool `json:"listen_unavailable,omitempty"`
}

type NodeRuntime struct {
	Node   config.Node       `json:"node"`
	Health health.NodeStatus `json:"health"`
}

type Engine struct {
	lifeMu sync.Mutex // Serializes lifecycle operations (Start/Stop/Reload/UpdateConfig).

	mu               sync.RWMutex
	store            *config.Store
	cfg              config.Config
	configRev        uint64
	core             *singbox.Manager
	monitor          *health.Monitor
	prober           *health.SingboxProber
	stats            *stats.Collector
	notifier         *notify.Dispatcher
	updater          *updater.Manager
	sysProxy         *sysproxy.Manager
	logFile          *os.File
	ctx              context.Context
	cancel           context.CancelFunc
	onChange         func()
	restartHandler   func(updater.AppResult)
	changeSubs       map[chan struct{}]struct{}
	trafficSubs      map[chan struct{}]struct{}
	restartSubs      map[chan updater.AppResult]struct{}
	desiredRunning   bool
	shuttingDown     bool
	hadHealthyNodes  bool
	dnsStates                   map[string]DNSServerStatus
	dnsProbeGen                 map[string]uint64
	dnsProbeSeq                 uint64
	dnsFailStreak               int
	dnsFailAddr                 string
	runtimeRemoteDNS            string
	dnsLastSwitchAt             time.Time
	dnsFastestLastCheckAt       time.Time
	directDNSStates             map[string]DNSServerStatus
	directDNSProbeGen           map[string]uint64
	directDNSProbeSeq           uint64
	directDNSFailStreak         int
	directDNSFailAddr           string
	runtimeDirectDNS            string
	directDNSLastSwitchAt       time.Time
	directDNSFastestLastCheckAt time.Time
	dnsLastFlushAt              time.Time
	dnsFlushCount               int
	dnsRecentQueries            []DNSCacheQueryRecord

	dnsMonMu          sync.Mutex
	dnsMonCancel      context.CancelFunc
	dnsReverifyCancel context.CancelFunc

	supMu       sync.Mutex
	supCancel   context.CancelFunc
	crashStreak int
	lastStartAt time.Time
	lastCrashAt time.Time

	listen *listenGuard // proxy ports waiting for their listen address to appear
}

func NewEngine(paths config.Paths) (*Engine, error) {
	if err := paths.Ensure(); err != nil {
		return nil, err
	}
	// Seed pre-packaged .srs routing rules into RulesDir on first run (never overwrites existing valid files).
	_, _ = singbox.SeedBundledRules(paths.RulesDir)

	store := config.NewStore(paths)
	cfg, err := store.Load()
	if err != nil {
		return nil, err
	}

	logFile := openRotatedLog(paths.LogFile)
	var logSink io.Writer
	if logFile != nil {
		logSink = logFile
	}

	coreMgr := singbox.NewManager(paths)
	coreMgr.SetLogSink(logSink)
	if runtime.GOOS == "windows" && (strings.EqualFold(BuildMode, "service") || config.IsSystemPaths(paths)) {
		coreMgr.SetStrictSystemTrust(true)
	}

	notifier := notify.NewDispatcher()
	notifier.SetLogSink(logSink)

	prober := &health.SingboxProber{Manager: coreMgr}
	monitor := health.NewMonitor(cfg, prober, coreMgr, notifier)
	monitor.SetNetworkChecker(health.NewSystemNetworkChecker())
	monitor.SetGeoCache(geoip.NewCache(paths.DataDir))

	initRev := uint64(time.Now().Unix()) * 1_000_000
	if initRev == 0 {
		initRev = 1
	}
	eng := &Engine{
		store:       store,
		cfg:         cfg,
		configRev:   initRev,
		core:        coreMgr,
		monitor:         monitor,
		prober:          prober,
		notifier:        notifier,
		sysProxy:        sysproxy.NewManager(paths.RuntimeDir),
		logFile:         logFile,
		changeSubs:  map[chan struct{}]struct{}{},
		trafficSubs: map[chan struct{}]struct{}{},
		restartSubs: map[chan updater.AppResult]struct{}{},
		dnsStates:       map[string]DNSServerStatus{},
		directDNSStates: map[string]DNSServerStatus{},
		listen:          newListenGuard(),
	}
	prober.HostsProvider = func() []config.HostEntry { return eng.Config().DNS.Hosts }

	statsCol := stats.NewCollector(paths.DataDir, eng.Config)
	statsCol.SetProbeBytesConsumer(prober.ConsumeProbeBytes)
	statsCol.SetActiveNodesProvider(monitor.ActiveMap)
	statsCol.SetOnTick(func() {
		if !eng.isShuttingDown() {
			eng.notifyTraffic()
		}
	})
	eng.stats = statsCol
	monitor.SetPassiveLiveness(coreMgr.Generation, statsCol.RecentNodeDownload)

	upd := updater.NewManager(paths, eng.Config)
	upd.SetAppInfo(Version, BuildMode)
	upd.SetProxyProvider(eng.updaterProxyURL)
	upd.SetAppUpdateFoundCallback(func(latest, releaseURL string) {
		if eng.isShuttingDown() {
			return
		}
		c := eng.Config()
		deploy := DetectDeployInfo()
		msg := fmt.Sprintf("检测到新版本 HS-PRX v%s，可在「设置 → HS-PRX 应用程序」中一键升级", latest)
		switch kind := upd.InstallKind(); {
		case kind == updater.InstallContainer || deploy.Env == DeployEnvDocker:
			msg = fmt.Sprintf("检测到新版本 HS-PRX v%s，当前为 Docker / 容器部署，请拉取最新镜像并重建容器完成升级", latest)
		case kind == updater.InstallWinMachineInstaller:
			msg = fmt.Sprintf("检测到新版本 HS-PRX v%s，当前为 Windows 机器级 / 系统服务安装，请以管理员身份运行新版 machine-setup.exe 或执行 hs-prx --scope system update app", latest)
		case kind.IsPackage():
			msg = fmt.Sprintf("检测到新版本 HS-PRX v%s，当前通过系统包安装，请在服务器终端执行：%s", latest, updater.PackageUpdateCommand)
		case kind == updater.InstallPackageUnverified:
			msg = fmt.Sprintf("检测到新版本 HS-PRX v%s。%s", latest, kind.UpdateHint())
		case deploy.Env == DeployEnvLinuxHeadless || deploy.Env == DeployEnvMacOSHeadless || deploy.Env == DeployEnvWindowsHeadless:
			msg = fmt.Sprintf("检测到新版本 HS-PRX v%s，可在 Web「设置 → HS-PRX 应用程序」升级或执行 hs-prx update app", latest)
		}
		notifier.Emit(notify.Event{
			Type:     notify.TypeAppUpdate,
			Severity: notify.SeverityInfo,
			Title:    "HS-PRX 发现新版本",
			Message:  msg,
		}, c.Alerts)
		eng.notifyChange()
	})
	shouldReloadForRules := func(changed []string) bool {
		if len(changed) == 0 {
			return false
		}
		// Match against all rule sets the CURRENT config wants (not only previously loaded ones),
		// so downloading a previously missing .srs (e.g. geoip-cn or ads) immediately takes effect.
		needed := singbox.NeededRuleSets(eng.Config())
		if len(needed) == 0 {
			return false
		}
		neededSet := make(map[string]struct{}, len(needed)*2)
		for _, tag := range needed {
			neededSet[tag+".srs"] = struct{}{}
			neededSet[tag] = struct{}{}
		}
		for _, f := range changed {
			if _, ok := neededSet[f]; ok {
				return true
			}
		}
		return false
	}
	upd.SetCallbacks(
		func(ver string) {
			if eng.isShuttingDown() {
				return
			}
			c := eng.Config()
			notifier.Emit(notify.Event{
				Type:     notify.TypeCoreUpdated,
				Severity: notify.SeverityInfo,
				Title:    "HS-PRX 内核已更新",
				Message:  fmt.Sprintf("代理内核（sing-box）已更新至 %s", ver),
			}, c.Alerts)
			if coreMgr.Status().Running {
				_ = eng.ReloadCoreIfRunning(eng.baseContext())
			} else if eng.isDesiredRunning() {
				_ = eng.StartCore(eng.baseContext())
			}
			eng.notifyChange()
		},
		func(changed []string) {
			if eng.isShuttingDown() {
				return
			}
			c := eng.Config()
			notifier.Emit(notify.Event{
				Type:     notify.TypeRulesUpdated,
				Severity: notify.SeverityInfo,
				Title:    "HS-PRX 路由规则已更新",
				Message:  fmt.Sprintf("已更新规则集：%s", strings.Join(changed, ", ")),
			}, c.Alerts)
			if coreMgr.Status().Running && shouldReloadForRules(changed) {
				_ = eng.ReloadCoreIfRunning(eng.baseContext())
			}
			eng.notifyChange()
		},
	)
	upd.SetBatchCallback(func(coreVer string, changedRules []string) {
		if eng.isShuttingDown() {
			return
		}
		c := eng.Config()
		if len(changedRules) > 0 {
			notifier.Emit(notify.Event{
				Type:     notify.TypeRulesUpdated,
				Severity: notify.SeverityInfo,
				Title:    "HS-PRX 路由规则已更新",
				Message:  fmt.Sprintf("已更新规则集：%s", strings.Join(changedRules, ", ")),
			}, c.Alerts)
		}
		if coreVer != "" {
			notifier.Emit(notify.Event{
				Type:     notify.TypeCoreUpdated,
				Severity: notify.SeverityInfo,
				Title:    "HS-PRX 内核已更新",
				Message:  fmt.Sprintf("代理内核（sing-box）已更新至 %s", coreVer),
			}, c.Alerts)
		}
		needReload := coreVer != "" || shouldReloadForRules(changedRules)
		if needReload {
			if coreMgr.Status().Running {
				_ = eng.ReloadCoreIfRunning(eng.baseContext())
			} else if coreVer != "" && eng.isDesiredRunning() {
				_ = eng.StartCore(eng.baseContext())
			}
		}
		eng.notifyChange()
	})
	upd.SetCoreApplyCallback(func(ver string) error {
		if eng.isShuttingDown() {
			return nil
		}
		if coreMgr.Status().Running {
			if err := eng.ReloadCoreIfRunning(eng.baseContext()); err != nil {
				return err
			}
		} else if eng.isDesiredRunning() {
			if err := eng.StartCore(eng.baseContext()); err != nil {
				return err
			}
		}
		c := eng.Config()
		notifier.Emit(notify.Event{
			Type:     notify.TypeCoreUpdated,
			Severity: notify.SeverityInfo,
			Title:    "HS-PRX 内核已更新",
			Message:  fmt.Sprintf("代理内核（sing-box）已更新至 %s", ver),
		}, c.Alerts)
		eng.notifyChange()
		return nil
	})
	eng.updater = upd

	// Recover any stale Windows system proxy left over from a prior abrupt process crash.
	if recovered, rerr := eng.sysProxy.RecoverStale(); recovered && rerr == nil {
		notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityInfo,
			Title:    "HS-PRX 已自动清理上次残留的系统代理",
			Message:  "检测到上次异常退出残留的 Windows 系统代理设置，已自动恢复原状以防断网。",
		}, cfg.Alerts)
	}

	monitor.SetOnStateChange(func() {
		hasHealthy := eng.hasHealthyNode()
		eng.mu.Lock()
		prevHealthy := eng.hadHealthyNodes
		eng.hadHealthyNodes = hasHealthy
		shutting := eng.shuttingDown
		eng.mu.Unlock()
		if !prevHealthy && hasHealthy && !shutting {
			eng.updater.NotifyProxyReady(eng.baseContext())
			eng.notifyDNSProxyReady(eng.baseContext())
		}
		eng.notifyChange()
	})

	coreMgr.SetOnUnexpectedExit(func(exitErr error) {
		eng.handleCoreCrash(exitErr)
	})

	return eng, nil
}

func openRotatedLog(path string) *os.File {
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogSizeBytes {
		backup := path + ".1"
		_ = os.Remove(backup)
		if err := os.Rename(path, backup); err != nil {
			if tf, terr := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); terr == nil {
				return tf
			}
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil
	}
	return f
}

func (e *Engine) SetOnChange(fn func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onChange = fn
}

func (e *Engine) SetRestartHandler(fn func(updater.AppResult)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.restartHandler = fn
}

func (e *Engine) HasRestartHandler() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.restartHandler != nil
}

func (e *Engine) TriggerAppRestart(res updater.AppResult) bool {
	e.mu.RLock()
	fn := e.restartHandler
	e.mu.RUnlock()
	if fn == nil {
		return false
	}
	fn(res)
	return true
}

func (e *Engine) SubscribeAppRestart() (<-chan updater.AppResult, func()) {
	ch := make(chan updater.AppResult, 1)
	e.mu.Lock()
	if e.restartSubs == nil {
		e.restartSubs = map[chan updater.AppResult]struct{}{}
	}
	e.restartSubs[ch] = struct{}{}
	e.mu.Unlock()
	unsub := func() {
		e.mu.Lock()
		if _, ok := e.restartSubs[ch]; ok {
			delete(e.restartSubs, ch)
			close(ch)
		}
		e.mu.Unlock()
	}
	return ch, unsub
}

func (e *Engine) NotifyAppRestarting(res updater.AppResult) {
	e.mu.RLock()
	for ch := range e.restartSubs {
		select {
		case ch <- res:
		default:
		}
	}
	e.mu.RUnlock()
}

func (e *Engine) SubscribeChanges() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	if e.changeSubs == nil {
		e.changeSubs = map[chan struct{}]struct{}{}
	}
	e.changeSubs[ch] = struct{}{}
	e.mu.Unlock()
	unsub := func() {
		e.mu.Lock()
		if _, ok := e.changeSubs[ch]; ok {
			delete(e.changeSubs, ch)
			close(ch)
		}
		e.mu.Unlock()
	}
	return ch, unsub
}

func (e *Engine) SubscribeTraffic() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	if e.trafficSubs == nil {
		e.trafficSubs = map[chan struct{}]struct{}{}
	}
	e.trafficSubs[ch] = struct{}{}
	e.mu.Unlock()
	unsub := func() {
		e.mu.Lock()
		if _, ok := e.trafficSubs[ch]; ok {
			delete(e.trafficSubs, ch)
			close(ch)
		}
		e.mu.Unlock()
	}
	return ch, unsub
}

func (e *Engine) notifyTraffic() {
	e.mu.RLock()
	hasTrafficSubs := len(e.trafficSubs) > 0
	for ch := range e.trafficSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	// Preserve backwards compatibility for listeners subscribed only to SubscribeChanges().
	if !hasTrafficSubs {
		for ch := range e.changeSubs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	e.mu.RUnlock()
}

func (e *Engine) notifyChange() {
	e.mu.RLock()
	fn := e.onChange
	for ch := range e.changeSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	e.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// ConfigRevision returns the current monotonic configuration revision counter.
func (e *Engine) ConfigRevision() uint64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.configRev
}

// NotifyChange triggers SSE subscribers and desktop tray listeners to re-read status.
func (e *Engine) NotifyChange() {
	e.notifyChange()
}

func (e *Engine) baseContext() context.Context {
	e.mu.RLock()
	ctx := e.ctx
	e.mu.RUnlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (e *Engine) isShuttingDown() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.shuttingDown
}

func (e *Engine) isDesiredRunning() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.desiredRunning
}

func (e *Engine) hasHealthyNode() bool {
	cfg := e.Config()
	nodeHealth := e.monitor.NodeStatuses()
	for _, n := range cfg.Nodes {
		if !n.Enabled {
			continue
		}
		if st, ok := nodeHealth[n.ID]; ok && st.Status == health.StatusHealthy {
			return true
		}
	}
	return false
}

// updaterProxyURL returns an authenticated local loopback HTTP proxy routed strictly through
// an active healthy AnyTLS node so core/rules auto-updates succeed even when direct GitHub access is blocked.
func (e *Engine) updaterProxyURL() (*url.URL, bool) {
	probeAddr, probeSecret, _, ok := e.core.ProbeEndpoint()
	if !ok {
		return nil, false
	}
	cfg := e.Config()
	nodeHealth := e.monitor.NodeStatuses()
	epState := e.monitor.EndpointStatuses()

	enabledNodes := make(map[string]struct{}, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		if n.Enabled {
			enabledNodes[n.ID] = struct{}{}
		}
	}

	selectedID := ""
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		activeID := epState[ep.ID].ActiveNodeID
		if activeID == "" {
			continue
		}
		if _, enabled := enabledNodes[activeID]; !enabled {
			continue
		}
		if st, exists := nodeHealth[activeID]; exists && st.Status == health.StatusHealthy {
			selectedID = activeID
			break
		}
	}
	if selectedID == "" {
		for _, n := range cfg.Nodes {
			if !n.Enabled {
				continue
			}
			if st, exists := nodeHealth[n.ID]; exists && st.Status == health.StatusHealthy {
				selectedID = n.ID
				break
			}
		}
	}
	if selectedID == "" {
		return nil, false
	}
	return &url.URL{
		Scheme: "http",
		User:   url.UserPassword(singbox.NodeTag(selectedID), probeSecret),
		Host:   probeAddr,
	}, true
}

func (e *Engine) Paths() config.Paths          { return e.store.Paths() }
func (e *Engine) Notifier() *notify.Dispatcher { return e.notifier }
func (e *Engine) Monitor() *health.Monitor     { return e.monitor }
func (e *Engine) Updater() *updater.Manager    { return e.updater }
func (e *Engine) Core() *singbox.Manager       { return e.core }
func (e *Engine) Stats() *stats.Collector      { return e.stats }
func (e *Engine) SysProxy() *sysproxy.Manager  { return e.sysProxy }

func (e *Engine) Config() config.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Clone()
}

// Start launches background schedulers, starts sing-box if available, and starts health monitoring.
func (e *Engine) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.ctx = runCtx
	e.cancel = cancel
	e.shuttingDown = false
	e.desiredRunning = true
	e.mu.Unlock()

	e.updater.StartScheduler(runCtx)
	e.startDNSMonitor(runCtx)
	e.stats.Start(runCtx, e.core)

	if err := e.StartCore(runCtx); err != nil {
		e.notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityWarning,
			Title:    "HS-PRX",
			Message:  err.Error(),
		}, e.Config().Alerts)
	}
	return nil
}

func (e *Engine) Shutdown() error {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()

	e.mu.Lock()
	e.shuttingDown = true
	e.desiredRunning = false
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()

	e.dnsMonMu.Lock()
	if e.dnsReverifyCancel != nil {
		e.dnsReverifyCancel()
		e.dnsReverifyCancel = nil
	}
	e.dnsMonMu.Unlock()
	e.cancelSupervisor()
	if cancel != nil {
		cancel()
	}
	e.updater.StopScheduler()
	e.stopDNSMonitor()
	e.stats.Stop()
	e.monitor.SetPaused(true)
	e.monitor.Stop()
	if e.sysProxy != nil {
		_ = e.sysProxy.Restore()
	}
	err := e.core.Stop()

	// Clear log sinks BEFORE closing file descriptor to prevent writes to closed fd.
	e.core.SetLogSink(nil)
	e.notifier.SetLogSink(nil)
	if e.logFile != nil {
		_ = e.logFile.Close()
		e.logFile = nil
	}
	return err
}

func (e *Engine) StartCore(_ context.Context) error {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()
	if e.isShuttingDown() {
		return errors.New("服务正在停止")
	}

	e.mu.Lock()
	e.desiredRunning = true
	e.mu.Unlock()
	e.dnsMonMu.Lock()
	if e.dnsReverifyCancel != nil {
		e.dnsReverifyCancel()
		e.dnsReverifyCancel = nil
	}
	e.dnsMonMu.Unlock()
	e.cancelSupervisor()

	return e.startCoreLocked()
}

func (e *Engine) startCoreLocked() error {
	baseCtx := e.baseContext()
	opCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	cfg := e.coreConfigLocked(e.Config())
	if cfg.TUN.Enabled && runtime.GOOS == "windows" && !isProcessElevated() {
		err := errors.New("开启 Wintun TUN 虚拟网卡模式需要管理员权限或 Windows 系统服务（LocalSystem）运行")
		e.notifyChange()
		return err
	}
	e.monitor.SetPaused(true)
	if err := e.core.Start(opCtx, cfg, e.monitor.ActiveMap()); err != nil {
		e.monitor.SetPaused(false)
		e.notifyChange()
		return err
	}

	e.supMu.Lock()
	e.lastStartAt = time.Now()
	e.supMu.Unlock()

	e.syncSystemProxyLocked(cfg, true)
	e.monitor.SetPaused(false)
	e.monitor.ReconcileSelectors(opCtx)
	// Always bind monitor lifetime strictly to long-lived Engine context (NEVER an HTTP request ctx!).
	e.monitor.Start(baseCtx)
	e.notifyChange()
	return nil
}

func (e *Engine) syncSystemProxyLocked(cfg config.Config, coreRunning bool) {
	if e.sysProxy == nil || !e.sysProxy.Supported() {
		return
	}
	if !coreRunning || !cfg.SystemProxy.Enabled {
		_ = e.sysProxy.Restore()
		return
	}
	epID, addr, err := sysproxy.ResolveTargetEndpoint(cfg)
	if err != nil {
		e.notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityWarning,
			Title:    "HS-PRX 系统代理接管未生效",
			Message:  err.Error(),
		}, cfg.Alerts)
		_ = e.sysProxy.Restore()
		return
	}
	if err := e.sysProxy.Apply(epID, addr, cfg.SystemProxy.Bypass); err != nil {
		e.notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityWarning,
			Title:    "HS-PRX 系统代理设置失败",
			Message:  err.Error(),
		}, cfg.Alerts)
	}
}

func (e *Engine) StopCore() error {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()

	e.mu.Lock()
	e.desiredRunning = false
	e.mu.Unlock()
	e.dnsMonMu.Lock()
	if e.dnsReverifyCancel != nil {
		e.dnsReverifyCancel()
		e.dnsReverifyCancel = nil
	}
	e.dnsMonMu.Unlock()
	e.cancelSupervisor()

	e.monitor.SetPaused(true)
	e.monitor.Stop()
	if e.sysProxy != nil {
		_ = e.sysProxy.Restore()
	}
	err := e.core.Stop()
	e.notifyChange()
	return err
}

func (e *Engine) ReloadCore(_ context.Context) error {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()
	if e.isShuttingDown() {
		return errors.New("服务正在停止")
	}
	return e.reloadCoreLocked(nil)
}

// ConfigWithRevision returns a cloned config snapshot together with its exact matching config revision
// captured atomically under a single read lock.
func (e *Engine) ConfigWithRevision() (config.Config, uint64) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Clone(), e.configRev
}

type dnsApplyConstraint struct {
	expectedRev         uint64
	expectedActive      string
	expectedPreferred   string
	expectedList        []string
	expectedStrategy    string
	requireAutoFailover bool
	requireFastest      bool
}

// applyRuntimeRemoteDNSIfRunning updates the ephemeral runtime DNS override and hot-reloads the core
// atomically under lifeMu ONLY while the user still wants the core running and it is actually running.
// If reload fails, the previous runtime override is rolled back cleanly (and the core is restarted on
// the previous config if the failed reload had already stopped the old process).
func (e *Engine) applyRuntimeRemoteDNSIfRunning(_ context.Context, nextRuntimeDNS string, expectedActive string, requireAutoFailover bool) (applied bool, err error) {
	applied, _, err = e.applyRuntimeRemoteDNSWithConstraint(nextRuntimeDNS, dnsApplyConstraint{
		expectedActive:      expectedActive,
		requireAutoFailover: requireAutoFailover,
	})
	return applied, err
}

func (e *Engine) applyRuntimeRemoteDNSWithConstraint(nextRuntimeDNS string, c dnsApplyConstraint) (applied bool, currentRev uint64, err error) {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()

	if e.isShuttingDown() || !e.isDesiredRunning() || !e.core.Status().Running {
		_, curRev := e.ConfigWithRevision()
		return false, curRev, nil
	}
	e.mu.Lock()
	curCfg := e.cfg
	curRev := e.configRev
	if c.expectedRev > 0 && curRev != c.expectedRev {
		e.mu.Unlock()
		return false, curRev, &ConfigConflictError{Expected: c.expectedRev, Current: curRev}
	}
	if c.expectedPreferred != "" && curCfg.DNS.RemoteDNS != c.expectedPreferred {
		e.mu.Unlock()
		return false, curRev, ErrDNSConfigChanged
	}
	if len(c.expectedList) > 0 && !slices.Equal(curCfg.DNS.RemoteDNSList, c.expectedList) {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.expectedStrategy != "" && curCfg.DNS.RemoteStrategy != c.expectedStrategy {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.requireAutoFailover && !curCfg.DNS.AutoFailover {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.requireFastest && curCfg.DNS.RemoteStrategy != config.DNSStrategyFastest {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.expectedActive != "" && e.effectiveRemoteDNSLocked(curCfg) != c.expectedActive {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if nextRuntimeDNS != "" && !containsDNSAddr(curCfg.DNS.RemoteDNSList, nextRuntimeDNS) {
		e.mu.Unlock()
		return false, curRev, nil
	}
	prevRuntime := e.runtimeRemoteDNS
	prevLastSwitch := e.dnsLastSwitchAt
	e.runtimeRemoteDNS = nextRuntimeDNS
	e.dnsFailStreak = 0
	e.dnsFailAddr = ""
	e.dnsLastSwitchAt = time.Now()
	e.mu.Unlock()

	if reloadErr := e.reloadCoreLocked(nil); reloadErr != nil {
		e.mu.Lock()
		e.runtimeRemoteDNS = prevRuntime
		e.dnsLastSwitchAt = prevLastSwitch
		e.mu.Unlock()
		// Full rollback: if the failed reload had already stopped the old core process, restart it
		// on the restored previous runtime DNS so proxy traffic is not left down.
		if !e.core.Status().Running && e.isDesiredRunning() && !e.isShuttingDown() {
			if rbErr := e.reloadCoreLocked(nil); rbErr != nil {
				return false, curRev, fmt.Errorf("%w（回滚重启内核也失败：%v）", reloadErr, rbErr)
			}
		}
		return false, curRev, reloadErr
	}
	return true, curRev, nil
}

// applyRuntimeDirectDNSIfRunning updates the ephemeral runtime direct DNS override and hot-reloads
// the core atomically under lifeMu ONLY while the user still wants the core running and it is running.
func (e *Engine) applyRuntimeDirectDNSIfRunning(_ context.Context, nextRuntimeDNS string, expectedActive string, requireAutoFailover bool) (applied bool, err error) {
	applied, _, err = e.applyRuntimeDirectDNSWithConstraint(nextRuntimeDNS, dnsApplyConstraint{
		expectedActive:      expectedActive,
		requireAutoFailover: requireAutoFailover,
	})
	return applied, err
}

func (e *Engine) applyRuntimeDirectDNSWithConstraint(nextRuntimeDNS string, c dnsApplyConstraint) (applied bool, currentRev uint64, err error) {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()

	if e.isShuttingDown() || !e.isDesiredRunning() || !e.core.Status().Running {
		_, curRev := e.ConfigWithRevision()
		return false, curRev, nil
	}
	e.mu.Lock()
	curCfg := e.cfg
	curRev := e.configRev
	if c.expectedRev > 0 && curRev != c.expectedRev {
		e.mu.Unlock()
		return false, curRev, &ConfigConflictError{Expected: c.expectedRev, Current: curRev}
	}
	if c.expectedPreferred != "" && curCfg.DNS.DirectDNS != c.expectedPreferred {
		e.mu.Unlock()
		return false, curRev, ErrDNSConfigChanged
	}
	if len(c.expectedList) > 0 && !slices.Equal(curCfg.DNS.DirectDNSList, c.expectedList) {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.expectedStrategy != "" && curCfg.DNS.DirectStrategy != c.expectedStrategy {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.requireAutoFailover && !curCfg.DNS.AutoFailover {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.requireFastest && curCfg.DNS.DirectStrategy != config.DNSStrategyFastest {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if c.expectedActive != "" && e.effectiveDirectDNSLocked(curCfg) != c.expectedActive {
		e.mu.Unlock()
		return false, curRev, nil
	}
	if nextRuntimeDNS != "" && !containsDNSAddr(curCfg.DNS.DirectDNSList, nextRuntimeDNS) {
		e.mu.Unlock()
		return false, curRev, nil
	}
	prevRuntime := e.runtimeDirectDNS
	prevLastSwitch := e.directDNSLastSwitchAt
	e.runtimeDirectDNS = nextRuntimeDNS
	e.directDNSFailStreak = 0
	e.directDNSFailAddr = ""
	e.directDNSLastSwitchAt = time.Now()
	e.mu.Unlock()

	if reloadErr := e.reloadCoreLocked(nil); reloadErr != nil {
		e.mu.Lock()
		e.runtimeDirectDNS = prevRuntime
		e.directDNSLastSwitchAt = prevLastSwitch
		e.mu.Unlock()
		if !e.core.Status().Running && e.isDesiredRunning() && !e.isShuttingDown() {
			if rbErr := e.reloadCoreLocked(nil); rbErr != nil {
				return false, curRev, fmt.Errorf("%w（回滚重启内核也失败：%v）", reloadErr, rbErr)
			}
		}
		return false, curRev, reloadErr
	}
	return true, curRev, nil
}

// ReloadCoreIfRunning reloads the core ONLY if the user still wants it running and it is currently
// running, preventing background triggers (listenGuard, auto-updater) from restarting a stopped core.
func (e *Engine) ReloadCoreIfRunning(_ context.Context) error {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()
	if e.isShuttingDown() || !e.isDesiredRunning() || !e.core.Status().Running {
		return nil
	}
	return e.reloadCoreLocked(nil)
}

func (e *Engine) reloadCoreLocked(prep *singbox.PreparedConfig) error {
	baseCtx := e.baseContext()
	opCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	cfg := e.Config()
	if !e.core.Status().Running {
		e.mu.Lock()
		e.desiredRunning = true
		e.mu.Unlock()
		return e.startCoreLocked()
	}

	// Pause & stop health probing BEFORE restarting core so in-flight probes never trigger false failovers.
	e.monitor.SetPaused(true)
	e.monitor.Stop()

	var reloadErr error
	if prep != nil {
		reloadErr = e.core.ReloadPrepared(opCtx, e.coreConfigLocked(cfg), e.monitor.ActiveMap(), prep)
	} else {
		reloadErr = e.core.Reload(opCtx, e.coreConfigLocked(cfg), e.monitor.ActiveMap())
	}
	if reloadErr != nil {
		// If Reload rejected candidate during preflight, core is still running -> resume monitor cleanly.
		if e.core.Status().Running {
			e.monitor.SetPaused(false)
			e.monitor.Start(baseCtx)
		}
		e.notifyChange()
		return reloadErr
	}

	e.supMu.Lock()
	e.lastStartAt = time.Now()
	e.supMu.Unlock()

	e.syncSystemProxyLocked(cfg, true)
	e.monitor.SetPaused(false)
	e.monitor.ReconcileSelectors(opCtx)
	e.monitor.Start(baseCtx)
	e.notifyChange()
	return nil
}

// UpdateConfig atomically validates (including sing-box preflight when running), persists,
// updates monitor state, and reloads sing-box if core-affecting config changed.
func (e *Engine) UpdateConfig(ctx context.Context, mutate func(*config.Config) error, reloadCore bool) (config.Config, error) {
	return e.UpdateConfigSmartChecked(ctx, 0, mutate, func(_, _ config.Config) bool { return reloadCore })
}

// UpdateConfigSmart behaves like UpdateConfig while computing reloadCore inside the engine
// lifecycle lock against the exact previous and normalized next configs to avoid TOCTOU races.
func (e *Engine) UpdateConfigSmart(ctx context.Context, mutate func(*config.Config) error, shouldReload func(prev, next config.Config) bool) (config.Config, error) {
	return e.UpdateConfigSmartChecked(ctx, 0, mutate, shouldReload)
}

// UpdateConfigSmartChecked adds optional optimistic concurrency checking (expectedRev > 0) and
// eliminates redundant sing-box reloads/checks via CompileFingerprint + PrepareConfig.
func (e *Engine) UpdateConfigSmartChecked(ctx context.Context, expectedRev uint64, mutate func(*config.Config) error, shouldReload func(prev, next config.Config) bool) (config.Config, error) {
	cfg, _, err := e.UpdateConfigSmartCheckedRev(ctx, expectedRev, mutate, shouldReload)
	return cfg, err
}

// UpdateConfigSmartCheckedRev behaves like UpdateConfigSmartChecked and additionally returns the
// exact config revision committed by this mutation (captured atomically inside the lifecycle lock).
func (e *Engine) UpdateConfigSmartCheckedRev(_ context.Context, expectedRev uint64, mutate func(*config.Config) error, shouldReload func(prev, next config.Config) bool) (config.Config, uint64, error) {
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()

	if e.isShuttingDown() {
		return config.Config{}, 0, errors.New("服务正在停止")
	}

	e.mu.RLock()
	curRev := e.configRev
	prev := e.cfg.Clone()
	prevRuntimeDNS := e.runtimeRemoteDNS
	prevRuntimeDirectDNS := e.runtimeDirectDNS
	e.mu.RUnlock()
	if expectedRev > 0 && expectedRev != curRev {
		return config.Config{}, curRev, &ConfigConflictError{Expected: expectedRev, Current: curRev}
	}

	next := prev.Clone()
	if err := mutate(&next); err != nil {
		return config.Config{}, curRev, err
	}
	next.Normalize()
	if err := next.Validate(); err != nil {
		return config.Config{}, curRev, err
	}
	if next.TUN.Enabled && runtime.GOOS == "windows" && !isProcessElevated() {
		return config.Config{}, curRev, errors.New("开启 Wintun TUN 虚拟网卡模式需要管理员权限或以 Windows 系统服务（LocalSystem）运行")
	}
	if next.SystemProxy.Enabled && e.sysProxy != nil && e.sysProxy.Supported() {
		if _, _, err := sysproxy.ResolveTargetEndpoint(next); err != nil {
			return config.Config{}, curRev, err
		}
	}

	// Clear any temporary runtime DNS override when the user explicitly changes primary DNS,
	// switches strategy (e.g. fastest -> order), disables both auto_failover and fastest strategy,
	// or removes the active runtime candidate from the list.
	nextRuntimeDNS := prevRuntimeDNS
	if prev.DNS.RemoteDNS != next.DNS.RemoteDNS ||
		prev.DNS.RemoteStrategy != next.DNS.RemoteStrategy ||
		(!next.DNS.AutoFailover && next.DNS.RemoteStrategy != config.DNSStrategyFastest) ||
		(nextRuntimeDNS != "" && !containsDNSAddr(next.DNS.RemoteDNSList, nextRuntimeDNS)) {
		nextRuntimeDNS = ""
	}
	nextRuntimeDirectDNS := prevRuntimeDirectDNS
	if prev.DNS.DirectDNS != next.DNS.DirectDNS ||
		prev.DNS.DirectStrategy != next.DNS.DirectStrategy ||
		(!next.DNS.AutoFailover && next.DNS.DirectStrategy != config.DNSStrategyFastest) ||
		(nextRuntimeDirectDNS != "" && !containsDNSAddr(next.DNS.DirectDNSList, nextRuntimeDirectDNS)) {
		nextRuntimeDirectDNS = ""
	}

	reloadCore := false
	if shouldReload != nil {
		reloadCore = shouldReload(prev, next)
	}
	if prevRuntimeDNS != nextRuntimeDNS || prevRuntimeDirectDNS != nextRuntimeDirectDNS {
		reloadCore = true
	}
	if !tunConfigsEqual(prev.TUN, next.TUN) {
		reloadCore = true
	}

	wasRunning := e.core.Status().Running
	var prepared *singbox.PreparedConfig

	// Skip needless core restart when the effective compiled sing-box configuration is byte-identical
	// (e.g. renaming nodes/ports, editing DNS backup pool without changing active DNS).
	if reloadCore && wasRunning && prev.Updates.CoreBinaryPath == next.Updates.CoreBinaryPath {
		prevView, _ := e.listen.filter(prev)
		if prevRuntimeDNS != "" && containsDNSAddr(prevView.DNS.RemoteDNSList, prevRuntimeDNS) {
			prevView.DNS.RemoteDNS = prevRuntimeDNS
		}
		if prevRuntimeDirectDNS != "" && containsDNSAddr(prevView.DNS.DirectDNSList, prevRuntimeDirectDNS) {
			applyDirectRuntimeView(&prevView, prevRuntimeDirectDNS)
		}
		nextView, _ := e.listen.filter(next)
		if nextRuntimeDNS != "" && containsDNSAddr(nextView.DNS.RemoteDNSList, nextRuntimeDNS) {
			nextView.DNS.RemoteDNS = nextRuntimeDNS
		}
		if nextRuntimeDirectDNS != "" && containsDNSAddr(nextView.DNS.DirectDNSList, nextRuntimeDirectDNS) {
			applyDirectRuntimeView(&nextView, nextRuntimeDirectDNS)
		}
		rulesDir := e.store.Paths().RulesDir
		fpPrev, errPrev := singbox.CompileFingerprint(prevView, rulesDir)
		fpNext, errNext := singbox.CompileFingerprint(nextView, rulesDir)
		if errPrev == nil && errNext == nil && fpPrev == fpNext {
			reloadCore = false
		}
	}

	// Stage & validate against sing-box EXACTLY ONCE before persisting if core is running and reload is needed.
	// Use Monitor.PreviewActiveMap(next) so queue priority changes are honored in the pre-compiled selector defaults.
	if reloadCore && wasRunning {
		valCtx, cancel := context.WithTimeout(e.baseContext(), 10*time.Second)
		coreView, _ := e.listen.filter(next)
		if nextRuntimeDNS != "" && containsDNSAddr(coreView.DNS.RemoteDNSList, nextRuntimeDNS) {
			coreView.DNS.RemoteDNS = nextRuntimeDNS
		}
		if nextRuntimeDirectDNS != "" && containsDNSAddr(coreView.DNS.DirectDNSList, nextRuntimeDirectDNS) {
			applyDirectRuntimeView(&coreView, nextRuntimeDirectDNS)
		}
		var valErr error
		prepared, valErr = e.core.PrepareConfig(valCtx, coreView, e.monitor.PreviewActiveMap(next))
		cancel()
		if valErr != nil {
			return config.Config{}, curRev, valErr
		}
	}

	if err := e.store.Save(next); err != nil {
		return config.Config{}, curRev, err
	}

	e.mu.Lock()
	e.cfg = next
	e.configRev++
	committedRev := e.configRev
	e.runtimeRemoteDNS = nextRuntimeDNS
	if nextRuntimeDNS == "" && prevRuntimeDNS != "" {
		e.dnsFailStreak = 0
		e.dnsFailAddr = ""
	}
	e.runtimeDirectDNS = nextRuntimeDirectDNS
	if nextRuntimeDirectDNS == "" && prevRuntimeDirectDNS != "" {
		e.directDNSFailStreak = 0
		e.directDNSFailAddr = ""
	}
	e.pruneDNSStatesLocked(next)
	e.mu.Unlock()

	e.monitor.UpdateConfig(next)
	if len(next.Nodes) > 0 && wasRunning {
		e.monitor.RefreshGeoForAll()
	}
	if reloadCore && wasRunning {
		if err := e.reloadCoreLocked(prepared); err != nil {
			// Roll back persisted & active config and restore last-known-good core if live bind/start failed!
			saveErr := e.store.Save(prev)
			e.mu.Lock()
			e.cfg = prev
			e.configRev++
			rollbackRev := e.configRev
			e.runtimeRemoteDNS = prevRuntimeDNS
			e.runtimeDirectDNS = prevRuntimeDirectDNS
			e.mu.Unlock()
			e.monitor.UpdateConfig(prev)
			var restartErr error
			if !e.core.Status().Running {
				restartErr = e.startCoreLocked()
			}
			e.notifyChange()
			if saveErr != nil || restartErr != nil {
				return prev, rollbackRev, fmt.Errorf("内核重载失败（%w）；回滚异常：保存=%v 重启=%v", err, saveErr, restartErr)
			}
			return prev, rollbackRev, fmt.Errorf("内核重载失败（已自动回滚到上一份配置）：%w", err)
		}
	} else if reloadCore && !wasRunning && e.isDesiredRunning() {
		if _, binErr := e.core.ResolveBinary(next.Updates.CoreBinaryPath); binErr == nil {
			_ = e.startCoreLocked()
		}
	} else if !reloadCore && wasRunning {
		// Keep listenGuard and OS system proxy synchronized even when sing-box itself didn't restart.
		_ = e.coreConfigLocked(next)
		e.syncSystemProxyLocked(next, true)
		if groupStrategiesChanged(prev, next) {
			go e.monitor.EvaluateNow(e.baseContext())
		}
	} else if !wasRunning {
		e.syncSystemProxyLocked(next, false)
	}
	if prev.DNS.RemoteStrategy != config.DNSStrategyFastest && next.DNS.RemoteStrategy == config.DNSStrategyFastest && wasRunning {
		go e.evaluateFastestRemoteDNS(e.baseContext(), true)
	}
	if prev.DNS.DirectStrategy != config.DNSStrategyFastest && next.DNS.DirectStrategy == config.DNSStrategyFastest && wasRunning {
		go e.evaluateFastestDirectDNS(e.baseContext(), true)
	}
	e.notifyChange()
	return next, committedRev, nil
}

func tunConfigsEqual(a, b config.TUNConfig) bool {
	return a.Enabled == b.Enabled &&
		a.EndpointID == b.EndpointID &&
		a.InterfaceName == b.InterfaceName &&
		a.Address == b.Address &&
		a.AddressIPv6 == b.AddressIPv6 &&
		a.EnableIPv6 == b.EnableIPv6 &&
		a.MTU == b.MTU &&
		a.Stack == b.Stack &&
		a.AutoRouteEnabled() == b.AutoRouteEnabled() &&
		a.StrictRouteEnabled() == b.StrictRouteEnabled()
}

func groupStrategiesChanged(prev, next config.Config) bool {
	prevMap := make(map[string]string, len(prev.Groups))
	for _, g := range prev.Groups {
		prevMap[g.ID] = g.Strategy
	}
	for _, g := range next.Groups {
		if prevMap[g.ID] != g.Strategy {
			return true
		}
	}
	return false
}

// ProbeAll runs an on-demand probe using the Engine's long-lived context so a client HTTP disconnect
// never cancels probes and poisons node health.
func (e *Engine) ProbeAll() map[string]health.NodeStatus {
	return e.ProbeAllWithMode(health.ProbeModeDefault)
}

func (e *Engine) ProbeAllWithMode(mode string) map[string]health.NodeStatus {
	return e.ProbeNodesWithMode(nil, mode)
}

// ProbeNodesWithMode probes the requested subset of node IDs (or all enabled nodes when nodeIDs is empty).
func (e *Engine) ProbeNodesWithMode(nodeIDs []string, mode string) map[string]health.NodeStatus {
	timeout := 30 * time.Second
	norm, err := health.NormalizeProbeMode(mode)
	if err == nil && (norm == health.ProbeModeSpeed || norm == health.ProbeModeAll) {
		nodeCount := len(nodeIDs)
		if nodeCount == 0 {
			nodeCount = len(e.Config().Nodes)
		}
		if nodeCount < 1 {
			nodeCount = 1
		}
		timeout = time.Duration(nodeCount)*20*time.Second + 30*time.Second
	}
	ctx, cancel := context.WithTimeout(e.baseContext(), timeout)
	defer cancel()
	return e.monitor.ProbeNodesManual(ctx, nodeIDs, mode)
}

func (e *Engine) ProbeNode(nodeID string) (health.NodeStatus, error) {
	return e.ProbeNodeWithMode(nodeID, health.ProbeModeDefault)
}

func (e *Engine) ProbeNodeWithMode(nodeID, mode string) (health.NodeStatus, error) {
	timeout := 15 * time.Second
	if norm, err := health.NormalizeProbeMode(mode); err == nil && (norm == health.ProbeModeSpeed || norm == health.ProbeModeAll) {
		timeout = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(e.baseContext(), timeout)
	defer cancel()
	return e.monitor.ProbeNodeManual(ctx, nodeID, mode)
}

func (e *Engine) CancelActiveProbe() {
	e.monitor.CancelActiveProbe()
}

// HandleSystemSleep notifies the health monitor that the host is entering sleep (e.g. macOS lid close).
func (e *Engine) HandleSystemSleep() {
	e.monitor.NotifySystemSleep()
}

// HandleSystemWake notifies the health monitor that the host has woken from sleep and grants a grace window.
func (e *Engine) HandleSystemWake() {
	e.monitor.NotifySystemWake(15 * time.Second)
	e.scheduleDNSReverify(16 * time.Second)
}

// HandleNetworkPathChanged propagates real-time OS network availability changes (e.g. macOS NWPathMonitor).
func (e *Engine) HandleNetworkPathChanged(online bool) {
	e.monitor.NotifyNetworkPathChanged(online)
	if online {
		e.scheduleDNSReverify(3 * time.Second)
	}
}

func (e *Engine) handleCoreCrash(exitErr error) {
	// Immediately pause health probing so missing core does not produce false "All Nodes Down" alerts.
	e.monitor.SetPaused(true)
	e.monitor.Stop()
	// Immediately release Windows system proxy takeover while the core is down so user applications
	// never hang pointing at a dead loopback port; startCoreLocked() re-applies it upon recovery.
	_ = e.sysProxy.Restore()

	if e.isShuttingDown() || !e.isDesiredRunning() {
		return
	}

	e.supMu.Lock()
	now := time.Now()
	// Reset crash streak ONLY if a successful start ran stably for >= stableUptimeReset AFTER the previous crash.
	if e.lastStartAt.After(e.lastCrashAt) && now.Sub(e.lastStartAt) >= stableUptimeReset {
		e.crashStreak = 0
	}
	e.lastCrashAt = now
	e.crashStreak++
	streak := e.crashStreak
	if e.supCancel != nil {
		e.supCancel()
	}
	supCtx, supCancel := context.WithCancel(e.baseContext())
	e.supCancel = supCancel
	e.supMu.Unlock()

	c := e.Config()
	if streak > maxSupervisorFailures {
		e.notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityCritical,
			Title:    "HS-PRX 内核连续崩溃已停止重试",
			Message:  fmt.Sprintf("sing-box 连续异常退出 %d 次：%v，请检查日志并手动启动。", streak, exitErr),
		}, c.Alerts)
		e.notifyChange()
		return
	}

	backoff := time.Duration(1<<uint(streak-1)) * 2 * time.Second
	if backoff > 30*time.Second {
		backoff = 30 * time.Second
	}

	e.notifier.Emit(notify.Event{
		Type:     notify.TypeSystem,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 内核异常退出",
		Message:  fmt.Sprintf("sing-box 退出：%v，将在 %s 后自动重启（第 %d/%d 次）", exitErr, backoff, streak, maxSupervisorFailures),
	}, c.Alerts)
	e.notifyChange()

	go func() {
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-supCtx.Done():
			return
		case <-timer.C:
		}
		if e.isShuttingDown() || !e.isDesiredRunning() {
			return
		}
		e.lifeMu.Lock()
		defer e.lifeMu.Unlock()
		if e.isShuttingDown() || !e.isDesiredRunning() || e.core.Status().Running {
			return
		}
		if err := e.startCoreLocked(); err != nil {
			go e.handleCoreCrash(err)
		}
	}()
}

func (e *Engine) cancelSupervisor() {
	e.supMu.Lock()
	if e.supCancel != nil {
		e.supCancel()
		e.supCancel = nil
	}
	e.crashStreak = 0
	e.supMu.Unlock()
}

func (e *Engine) Status() StatusSnapshot {
	cfg, cfgRev := e.ConfigWithRevision()
	nodeHealth := e.monitor.NodeStatuses()
	epState := e.monitor.EndpointStatuses()

	nodeMap := make(map[string]config.Node, len(cfg.Nodes))
	nodesRT := make([]NodeRuntime, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodeMap[n.ID] = n
		h, ok := nodeHealth[n.ID]
		if !ok {
			h = health.NodeStatus{NodeID: n.ID, Status: health.StatusUnknown}
		}
		redacted := n
		redacted.Password = ""
		nodesRT = append(nodesRT, NodeRuntime{
			Node:   redacted,
			Health: h,
		})
	}

	groupNames := make(map[string]string, len(cfg.Groups))
	groupStrategies := make(map[string]string, len(cfg.Groups))
	for _, g := range cfg.Groups {
		groupNames[g.ID] = g.Name
		st := g.Strategy
		if st == "" {
			st = config.GroupStrategyOrder
		}
		groupStrategies[g.ID] = st
	}

	hostNet := e.monitor.NetworkState()

	epsRT := make([]EndpointRuntime, 0, len(cfg.Endpoints))
	var criticalDown []string
	for _, ep := range cfg.Endpoints {
		st := epState[ep.ID]
		activeName := ""
		if st.ActiveNodeID != "" {
			if n, ok := nodeMap[st.ActiveNodeID]; ok {
				activeName = n.Name
			}
		}
		// Only enabled endpoints contribute to active outage aggregation while the host is online.
		if ep.Enabled && st.AllDown && hostNet.Online {
			criticalDown = append(criticalDown, fmt.Sprintf("%s (:%d)", ep.Name, ep.Port))
		}
		redactedEP := ep
		redactedEP.Auth.Password = ""
		effectiveIDs := cfg.EffectiveEndpointNodeIDs(ep)
		epsRT = append(epsRT, EndpointRuntime{
			Endpoint:         redactedEP,
			GroupID:          ep.GroupID,
			GroupName:        groupNames[ep.GroupID],
			GroupStrategy:    groupStrategies[ep.GroupID],
			EffectiveNodeIDs: effectiveIDs,
			ActiveNodeID:     st.ActiveNodeID,
			ActiveNodeName:   activeName,
			ManualPinned:     st.ManualPinned,
			AllDown:          ep.Enabled && st.AllDown && hostNet.Online,
			LastSwitchAt:     st.LastSwitchAt,
			LastSwitchMsg:    st.LastSwitchMsg,
			// A port waiting for its listen address is not listening; only enabled ports wait.
			ListenUnavailable: ep.Enabled && e.listen.isSkipped(ep.ID),
		})
	}

	e.mu.RLock()
	dnsStatus := e.dnsStatusesLocked(cfg)
	directDNSStatus := e.directDNSStatusesLocked(cfg)
	e.mu.RUnlock()
	dnsCache := e.DNSCacheStatus()

	groupsOut := make([]config.NodeGroup, len(cfg.Groups))
	copy(groupsOut, cfg.Groups)

	perm := e.notifier.NotificationPermissionCached()
	webUIOn := cfg.API.IsWebUIEnabled()
	deploy := DetectDeployInfo()
	updKind := e.updater.InstallKind()
	updMode := updKind.UpdateMode()
	elevated := isProcessElevated()
	coreSt := e.core.Status()
	sysProxySt := sysproxy.Status{}
	if e.sysProxy != nil {
		sysProxySt = e.sysProxy.Status()
	}
	tunSt := TUNStatus{
		Supported:      runtime.GOOS == "windows",
		Active:         coreSt.Running && coreSt.TUNActive,
		Privileged:     elevated,
		NeedsElevation: runtime.GOOS == "windows" && !elevated,
		EndpointID:     coreSt.TUNEndpointID,
		InterfaceName:  cfg.TUN.InterfaceName,
		Address:        cfg.TUN.Address,
		Stack:          cfg.TUN.Stack,
	}
	if tunSt.EndpointID == "" {
		tunSt.EndpointID = cfg.TUN.EndpointID
	}
	scopeName := config.ScopeUser
	if config.IsSystemPaths(e.store.Paths()) {
		scopeName = config.ScopeSystem
	}
	caps := RuntimeCapabilities{
		DesktopUI:           BuildMode == "desktop",
		WebDaemonSystem:     daemon.WebSystemManageable(),
		NativeNotifications: perm.Supported,
		CriticalPopupDialog: BuildMode == "desktop" || (runtime.GOOS == "linux" && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "")),
		InAppUpgrade:        deploy.InAppUpgrade && (updMode == updater.AppUpdateModeSelf || updMode == updater.AppUpdateModeInstaller),
		WebUpdateHint:       deploy.WebUpdateHint,
		SystemProxyTakeover: sysProxySt.Supported,
		WintunTUN:           runtime.GOOS == "windows",
		WintunPrivileged:    runtime.GOOS == "windows" && elevated,
		WindowsService:      runtime.GOOS == "windows",
		RuntimeMode:         deploy.RuntimeMode,
		InstallType:         string(updKind),
		Scope:               scopeName,
	}

	return StatusSnapshot{
		Version:                Version,
		ConfigRevision:         cfgRev,
		BuildMode:              BuildMode,
		DeploymentEnv:          deploy.Env,
		DeploymentLabel:        deploy.Label,
		InContainer:            deploy.InContainer,
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		Language:               cfg.Language,
		APIListen:              cfg.API.Listen,
		TokenProtected:         strings.TrimSpace(cfg.API.Token) != "",
		WebUIEnabled:           webUIOn,
		WebAuthEnabled:         cfg.API.HasWebCredentials(),
		WebUsername:            cfg.API.WebUsername,
		WebUIDisabled:          !webUIOn,
		Capabilities:           caps,
		Desktop:                cfg.Desktop,
		SystemProxyConfig:      cfg.SystemProxy,
		SystemProxyStatus:      sysProxySt,
		TUNConfig:              cfg.TUN,
		TUNStatus:              tunSt,
		Core:                   coreSt,
		HostNetwork:            hostNet,
		Routing:                cfg.Routing,
		DNS:                    cfg.DNS,
		DNSStatus:              dnsStatus,
		DirectDNSStatus:        directDNSStatus,
		DNSCache:               dnsCache,
		Groups:                 groupsOut,
		Endpoints:              epsRT,
		Nodes:                  nodesRT,
		ProbeProgress:          e.monitor.ProbeProgress(),
		Stats:                  e.stats.Summary(),
		HealthConfig:           cfg.Health,
		AlertConfig:            cfg.Alerts,
		NotificationPermission: perm,
		UpdateConfig:           cfg.Updates,
		UpdateState:            e.updater.State(),
		RecentEvents:           e.notifier.Events(40),
		CriticalDown:           criticalDown,
		Timestamp:              time.Now(),
	}
}
