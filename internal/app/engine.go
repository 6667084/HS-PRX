package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/health"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
	"github.com/6667084/HS-PRX/internal/updater"
)

var (
	Version   = "0.1.0"
	BuildMode = "cli"
)

type StatusSnapshot struct {
	Version      string                            `json:"version"`
	BuildMode    string                            `json:"build_mode"`
	OS           string                            `json:"os"`
	Arch         string                            `json:"arch"`
	Language     string                            `json:"language"`
	Core         singbox.Status                    `json:"core"`
	Routing      config.RoutingConfig              `json:"routing"`
	Endpoints    []EndpointRuntime                 `json:"endpoints"`
	Nodes        []NodeRuntime                     `json:"nodes"`
	HealthConfig config.HealthConfig               `json:"health_config"`
	AlertConfig  config.AlertConfig                `json:"alert_config"`
	UpdateConfig config.UpdateConfig               `json:"update_config"`
	UpdateState  updater.State                     `json:"update_state"`
	RecentEvents []notify.Event                    `json:"recent_events"`
	CriticalDown []string                          `json:"critical_down,omitempty"`
	Timestamp    time.Time                         `json:"timestamp"`
}

type EndpointRuntime struct {
	Endpoint       config.Endpoint `json:"endpoint"`
	ActiveNodeID   string          `json:"active_node_id,omitempty"`
	ActiveNodeName string          `json:"active_node_name,omitempty"`
	AllDown        bool            `json:"all_down"`
	LastSwitchAt   time.Time       `json:"last_switch_at,omitempty"`
	LastSwitchMsg  string          `json:"last_switch_msg,omitempty"`
}

type NodeRuntime struct {
	Node   config.Node       `json:"node"`
	Health health.NodeStatus `json:"health"`
}

type Engine struct {
	mu         sync.RWMutex
	store      *config.Store
	cfg        config.Config
	core       *singbox.Manager
	monitor    *health.Monitor
	notifier   *notify.Dispatcher
	updater    *updater.Manager
	logFile    *os.File
	ctx        context.Context
	cancel     context.CancelFunc
	onChange   func()
	autoBooted bool
}

func NewEngine(paths config.Paths) (*Engine, error) {
	if err := paths.Ensure(); err != nil {
		return nil, err
	}
	store := config.NewStore(paths)
	cfg, err := store.Load()
	if err != nil {
		return nil, err
	}

	logFile, _ := os.OpenFile(paths.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	var logSink io.Writer
	if logFile != nil {
		logSink = logFile
	}

	coreMgr := singbox.NewManager(paths)
	coreMgr.SetLogSink(logSink)

	notifier := notify.NewDispatcher()
	notifier.SetLogSink(logSink)

	prober := &health.SingboxProber{Manager: coreMgr}
	monitor := health.NewMonitor(cfg, prober, coreMgr, notifier)

	eng := &Engine{
		store:    store,
		cfg:      cfg,
		core:     coreMgr,
		monitor:  monitor,
		notifier: notifier,
		logFile:  logFile,
	}

	upd := updater.NewManager(paths, eng.Config)
	upd.SetCallbacks(
		func(ver string) {
			c := eng.Config()
			title, msg := "HS-PRX 内核已更新", fmt.Sprintf("sing-box 已更新至 %s", ver)
			if c.Language == "en" {
				title, msg = "HS-PRX Core Updated", fmt.Sprintf("sing-box updated to %s", ver)
			}
			notifier.Emit(notify.Event{
				Type:     notify.TypeCoreUpdated,
				Severity: notify.SeverityInfo,
				Title:    title,
				Message:  msg,
			}, c.Alerts)
			if coreMgr.Status().Running {
				_ = eng.ReloadCore(context.Background())
			}
			eng.notifyChange()
		},
		func(changed []string) {
			c := eng.Config()
			title, msg := "HS-PRX 路由规则已更新", fmt.Sprintf("已更新规则集：%s", strings.Join(changed, ", "))
			if c.Language == "en" {
				title, msg = "HS-PRX Rules Updated", fmt.Sprintf("Updated rule-sets: %s", strings.Join(changed, ", "))
			}
			notifier.Emit(notify.Event{
				Type:     notify.TypeRulesUpdated,
				Severity: notify.SeverityInfo,
				Title:    title,
				Message:  msg,
			}, c.Alerts)
			if coreMgr.Status().Running {
				_ = eng.ReloadCore(context.Background())
			}
			eng.notifyChange()
		},
	)
	eng.updater = upd

	monitor.SetOnStateChange(func() {
		eng.notifyChange()
	})

	coreMgr.SetOnUnexpectedExit(func(exitErr error) {
		c := eng.Config()
		title, msg := "HS-PRX 内核异常退出", fmt.Sprintf("sing-box 退出：%v，正在尝试自动重启", exitErr)
		if c.Language == "en" {
			title, msg = "HS-PRX Core Exited", fmt.Sprintf("sing-box exited: %v; attempting restart", exitErr)
		}
		notifier.Emit(notify.Event{
			Type:     notify.TypeSystem,
			Severity: notify.SeverityWarning,
			Title:    title,
			Message:  msg,
		}, c.Alerts)
		eng.notifyChange()

		// Controlled single retry after brief backoff.
		go func() {
			time.Sleep(2 * time.Second)
			eng.mu.RLock()
			engCtx := eng.ctx
			eng.mu.RUnlock()
			if engCtx != nil && engCtx.Err() == nil && !coreMgr.Status().Running {
				_ = eng.StartCore(engCtx)
			}
		}()
	})

	return eng, nil
}

func (e *Engine) SetOnChange(fn func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onChange = fn
}

func (e *Engine) notifyChange() {
	e.mu.RLock()
	fn := e.onChange
	e.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (e *Engine) Paths() config.Paths       { return e.store.Paths() }
func (e *Engine) Notifier() *notify.Dispatcher { return e.notifier }
func (e *Engine) Monitor() *health.Monitor  { return e.monitor }
func (e *Engine) Updater() *updater.Manager { return e.updater }
func (e *Engine) Core() *singbox.Manager    { return e.core }

func (e *Engine) Config() config.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Clone()
}

// Start launches background schedulers, starts sing-box if available (or auto-bootstraps rules when enabled), and starts health monitoring.
func (e *Engine) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.ctx = runCtx
	e.cancel = cancel
	e.mu.Unlock()

	e.updater.StartScheduler(runCtx)

	// Start core if binary exists; do not fail daemon startup if user has not downloaded sing-box yet.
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
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	e.updater.StopScheduler()
	e.monitor.Stop()
	err := e.core.Stop()
	if e.logFile != nil {
		_ = e.logFile.Close()
	}
	return err
}

func (e *Engine) StartCore(ctx context.Context) error {
	cfg := e.Config()
	if err := e.core.Start(ctx, cfg, e.monitor.ActiveMap()); err != nil {
		e.notifyChange()
		return err
	}
	e.monitor.Start(ctx)
	e.notifyChange()
	return nil
}

func (e *Engine) StopCore() error {
	e.monitor.Stop()
	err := e.core.Stop()
	e.notifyChange()
	return err
}

func (e *Engine) ReloadCore(ctx context.Context) error {
	cfg := e.Config()
	wasRunning := e.core.Status().Running
	if !wasRunning {
		return e.StartCore(ctx)
	}
	if err := e.core.Reload(ctx, cfg, e.monitor.ActiveMap()); err != nil {
		e.notifyChange()
		return err
	}
	e.monitor.Start(ctx)
	e.notifyChange()
	return nil
}

// UpdateConfig atomically validates, persists, updates monitor state, and reloads sing-box if core-affecting config changed.
func (e *Engine) UpdateConfig(ctx context.Context, mutate func(*config.Config) error, reloadCore bool) (config.Config, error) {
	e.mu.Lock()
	next := e.cfg.Clone()
	if err := mutate(&next); err != nil {
		e.mu.Unlock()
		return config.Config{}, err
	}
	next.Normalize()
	if err := next.Validate(); err != nil {
		e.mu.Unlock()
		return config.Config{}, err
	}
	if err := e.store.Save(next); err != nil {
		e.mu.Unlock()
		return config.Config{}, err
	}
	e.cfg = next
	e.mu.Unlock()

	e.monitor.UpdateConfig(next)
	if reloadCore && e.core.Status().Running {
		if err := e.ReloadCore(ctx); err != nil {
			return next, err
		}
	}
	e.notifyChange()
	return next, nil
}

func (e *Engine) Status() StatusSnapshot {
	cfg := e.Config()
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
		if st.AllDown {
			criticalDown = append(criticalDown, fmt.Sprintf("%s (:%d)", ep.Name, ep.Port))
		}
		redactedEP := ep
		redactedEP.Auth.Password = ""
		epsRT = append(epsRT, EndpointRuntime{
			Endpoint:       redactedEP,
			ActiveNodeID:   st.ActiveNodeID,
			ActiveNodeName: activeName,
			AllDown:        st.AllDown,
			LastSwitchAt:   st.LastSwitchAt,
			LastSwitchMsg:  st.LastSwitchMsg,
		})
	}

	return StatusSnapshot{
		Version:      Version,
		BuildMode:    BuildMode,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Language:     cfg.Language,
		Core:         e.core.Status(),
		Routing:      cfg.Routing,
		Endpoints:    epsRT,
		Nodes:        nodesRT,
		HealthConfig: cfg.Health,
		AlertConfig:  cfg.Alerts,
		UpdateConfig: cfg.Updates,
		UpdateState:  e.updater.State(),
		RecentEvents: e.notifier.Events(40),
		CriticalDown: criticalDown,
		Timestamp:    time.Now(),
	}
}
