package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"

	TypeFailover      = "failover"
	TypeRecovered     = "recovered"
	TypeFastestSwitch = "fastest_switch"
	TypeDNSSwitch     = "dns_switch"
	TypeAllDown       = "all_down"
	TypeCoreUpdated   = "core_updated"
	TypeRulesUpdated  = "rules_updated"
	TypeAppUpdate     = "app_update"
	TypeSystem        = "system"
	TypeTest          = "test"

	PermAuthorized    = "authorized"
	PermDenied        = "denied"
	PermNotDetermined = "not_determined"
	PermSystemNative  = "system_native"
	PermUnsupported   = "unsupported"
)

type PermissionInfo struct {
	Status    string `json:"status"`
	Supported bool   `json:"supported"`
	Message   string `json:"message"`
}

type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Severity   string    `json:"severity"` // info | warning | critical
	Title      string    `json:"title"`
	Message    string    `json:"message"`
	EndpointID string    `json:"endpoint_id,omitempty"`
	Port       int       `json:"port,omitempty"`
	FromNode   string    `json:"from_node,omitempty"`
	ToNode     string    `json:"to_node,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

type CriticalDialogFunc func(title, message string)
type DesktopNotifyFunc func(title, message string, urgent bool) bool
type NotifyPermissionFunc func(mode string) PermissionInfo // mode: "cached" | "refresh" | "request"

// DispatchedEvent pairs an emitted Event with a sanitized snapshot of the alert switches
// in effect at the exact moment the event was emitted (never carrying WebhookURL).
type DispatchedEvent struct {
	Event  Event
	Alerts config.AlertConfig
}

type Dispatcher struct {
	mu             sync.RWMutex
	history        []Event
	maxHistory     int
	subs           map[chan Event]struct{}
	dispatchedSubs map[chan DispatchedEvent]struct{}
	criticalDialog CriticalDialogFunc
	desktopNotify  DesktopNotifyFunc
	notifyPerm     NotifyPermissionFunc
	logSink        io.Writer
	httpClient     *http.Client
	suppressOS     bool
	dialogActive   atomic.Bool
	webhookSem     chan struct{}
}

func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		maxHistory:     200,
		subs:           map[chan Event]struct{}{},
		dispatchedSubs: map[chan DispatchedEvent]struct{}{},
		httpClient:     &http.Client{Timeout: 8 * time.Second},
		webhookSem:     make(chan struct{}, 16),
	}
}

func (d *Dispatcher) SetSuppressOS(v bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.suppressOS = v
}

func (d *Dispatcher) SetLogSink(w io.Writer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.logSink = w
}

// SetCriticalDialogHook registers a native desktop alert hook (NSAlert / GtkMessageDialog).
func (d *Dispatcher) SetCriticalDialogHook(fn CriticalDialogFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.criticalDialog = fn
}

// SetDesktopNotifyHook registers a native OS notification center hook (macOS UNUserNotificationCenter / Linux libnotify).
func (d *Dispatcher) SetDesktopNotifyHook(fn DesktopNotifyFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.desktopNotify = fn
}

// SetNotifyPermissionHook registers a native OS notification authorization query/request hook.
func (d *Dispatcher) SetNotifyPermissionHook(fn NotifyPermissionFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notifyPerm = fn
}

func (d *Dispatcher) NotificationPermissionCached() PermissionInfo {
	return d.queryPermission("cached")
}

func (d *Dispatcher) NotificationPermission() PermissionInfo {
	return d.queryPermission("refresh")
}

func (d *Dispatcher) RequestNotificationPermission() PermissionInfo {
	return d.queryPermission("request")
}

func (d *Dispatcher) queryPermission(mode string) PermissionInfo {
	d.mu.RLock()
	hook := d.notifyPerm
	d.mu.RUnlock()
	if hook != nil {
		return hook(mode)
	}
	return defaultPlatformPermission()
}

func defaultPlatformPermission() PermissionInfo {
	switch runtime.GOOS {
	case "linux":
		if hasLinuxDesktop() {
			if _, err := exec.LookPath("notify-send"); err == nil {
				return PermissionInfo{
					Status:    PermSystemNative,
					Supported: true,
					Message:   "Linux 桌面原生通知服务已就绪（由系统通知中心直接展示）",
				}
			}
			return PermissionInfo{
				Status:    PermUnsupported,
				Supported: false,
				Message:   "未检测到 notify-send，请安装 libnotify（如 sudo apt install libnotify-bin）以启用系统通知",
			}
		}
		return PermissionInfo{
			Status:    PermUnsupported,
			Supported: false,
			Message:   "当前为无头服务器模式（未检测到桌面会话），已自动回退为日志与 Webhook 告警",
		}
	case "darwin":
		return PermissionInfo{
			Status:    PermUnsupported,
			Supported: false,
			Message:   "当前以命令行无头模式运行；请通过 HS-PRX.app 桌面应用启动以启用 macOS 原生系统通知权限",
		}
	case "windows":
		return PermissionInfo{
			Status:    PermUnsupported,
			Supported: false,
			Message:   "当前以命令行或系统服务模式运行；请通过 HS-PRX 桌面版启用 Windows 通知中心提醒（受系统勿扰与通知策略控制）",
		}
	default:
		return PermissionInfo{
			Status:    PermUnsupported,
			Supported: false,
			Message:   "当前运行环境不支持系统原生通知中心",
		}
	}
}

func (d *Dispatcher) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	d.mu.Lock()
	d.subs[ch] = struct{}{}
	d.mu.Unlock()

	cancel := func() {
		d.mu.Lock()
		if _, ok := d.subs[ch]; ok {
			delete(d.subs, ch)
			close(ch)
		}
		d.mu.Unlock()
	}
	return ch, cancel
}

// SubscribeDispatched subscribes to emitted events together with the alert switches
// captured at emission time (with WebhookURL stripped).
func (d *Dispatcher) SubscribeDispatched() (<-chan DispatchedEvent, func()) {
	ch := make(chan DispatchedEvent, 32)
	d.mu.Lock()
	if d.dispatchedSubs == nil {
		d.dispatchedSubs = map[chan DispatchedEvent]struct{}{}
	}
	d.dispatchedSubs[ch] = struct{}{}
	d.mu.Unlock()

	cancel := func() {
		d.mu.Lock()
		if _, ok := d.dispatchedSubs[ch]; ok {
			delete(d.dispatchedSubs, ch)
			close(ch)
		}
		d.mu.Unlock()
	}
	return ch, cancel
}

func sanitizeAlertSnapshot(cfg config.AlertConfig) config.AlertConfig {
	snap := config.AlertConfig{
		DesktopNotify: cfg.DesktopNotify,
		CriticalPopup: cfg.CriticalPopup,
		NotifyEvents:  cfg.NotifyEvents,
	}
	snap.NotifyEvents.Normalize()
	return snap
}

func (d *Dispatcher) Events(limit int) []Event {
	d.mu.RLock()
	defer d.mu.RUnlock()
	n := len(d.history)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]Event, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, d.history[i])
	}
	return out
}

// ShouldDesktopNotify reports whether ev should trigger a native OS notification under cfg.
func ShouldDesktopNotify(ev Event, cfg config.AlertConfig) bool {
	if !cfg.DesktopNotify || !cfg.IsEventEnabled(ev.Type) {
		return false
	}
	switch ev.Severity {
	case SeverityCritical:
		return true
	case SeverityWarning, SeverityInfo:
		switch ev.Type {
		case TypeFailover, TypeRecovered, TypeFastestSwitch, TypeDNSSwitch,
			TypeCoreUpdated, TypeRulesUpdated, TypeAppUpdate, TypeTest:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// ShouldCriticalPopup reports whether ev should trigger a modal critical popup under cfg.
func ShouldCriticalPopup(ev Event, cfg config.AlertConfig) bool {
	return ev.Severity == SeverityCritical && cfg.CriticalPopup && cfg.IsEventEnabled(ev.Type)
}

// ShouldWebhook reports whether ev should be delivered to the configured webhook URL under cfg.
func ShouldWebhook(ev Event, cfg config.AlertConfig) bool {
	return strings.TrimSpace(cfg.WebhookURL) != "" && cfg.IsEventEnabled(ev.Type)
}

// IsEventMuted reports whether user notification preferences silence ev's interactive alerts.
func IsEventMuted(ev Event, cfg config.AlertConfig) bool {
	return !cfg.IsEventEnabled(ev.Type)
}

func (d *Dispatcher) Emit(ev Event, cfg config.AlertConfig) Event {
	if ev.ID == "" {
		ev.ID = config.NewID("evt")
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.Severity == "" {
		ev.Severity = SeverityInfo
	}

	snapAlerts := sanitizeAlertSnapshot(cfg)
	d.mu.Lock()
	if len(d.history) >= d.maxHistory {
		d.history = d.history[1:]
	}
	d.history = append(d.history, ev)
	for ch := range d.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	for ch := range d.dispatchedSubs {
		select {
		case ch <- DispatchedEvent{Event: ev, Alerts: snapAlerts}:
		default:
		}
	}
	sink := d.logSink
	dialogHook := d.criticalDialog
	notifyHook := d.desktopNotify
	suppressOS := d.suppressOS
	d.mu.Unlock()

	if sink != nil {
		_, _ = fmt.Fprintf(sink, "[%s] [%s] %s: %s\n",
			ev.Timestamp.Format(time.RFC3339), ev.Severity, ev.Title, ev.Message)
	}

	if !suppressOS {
		if ShouldDesktopNotify(ev, cfg) {
			urgent := ev.Severity == SeverityCritical
			go d.dispatchDesktopNotification(ev.Title, ev.Message, urgent, notifyHook)
		}
		if ShouldCriticalPopup(ev, cfg) {
			go d.showCriticalPopup(ev.Title, ev.Message, dialogHook, notifyHook)
		}
	}

	if ShouldWebhook(ev, cfg) {
		go d.postWebhook(cfg.WebhookURL, ev)
	}
	return ev
}

func (d *Dispatcher) dispatchDesktopNotification(title, message string, urgent bool, hook DesktopNotifyFunc) {
	if hook != nil && hook(title, message, urgent) {
		return
	}
	showDesktopNotification(title, message, urgent)
}

func (d *Dispatcher) showCriticalPopup(title, message string, hook CriticalDialogFunc, notifyHook DesktopNotifyFunc) {
	// Coalesce simultaneous critical modal popups so multi-endpoint outages never stack dialogs.
	if !d.dialogActive.CompareAndSwap(false, true) {
		d.dispatchDesktopNotification(title, message, true, notifyHook)
		return
	}
	defer d.dialogActive.Store(false)

	if hook != nil {
		hook(title, message)
		return
	}
	switch runtime.GOOS {
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		script := `on run argv
display alert (item 1 of argv) message (item 2 of argv) as critical buttons {"确定"} default button "确定" giving up after 30
end run`
		_ = exec.CommandContext(ctx, "osascript", "-e", script, title, message).Run()
	case "linux":
		if !hasLinuxDesktop() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		if _, err := exec.LookPath("zenity"); err == nil {
			_ = exec.CommandContext(ctx, "zenity", "--error", "--title", title, "--text", message, "--timeout=30").Run()
			return
		}
		if _, err := exec.LookPath("kdialog"); err == nil {
			_ = exec.CommandContext(ctx, "kdialog", "--title", title, "--error", message).Run()
			return
		}
		d.dispatchDesktopNotification(title, message, true, notifyHook)
	}
}

func showDesktopNotification(title, message string, urgent bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		// Fallback used only when running outside the macOS HS-PRX.app bundle.
		script := `on run argv
display notification (item 2 of argv) with title (item 1 of argv)
end run`
		_ = exec.CommandContext(ctx, "osascript", "-e", script, title, message).Run()
	case "linux":
		if !hasLinuxDesktop() {
			return
		}
		if _, err := exec.LookPath("notify-send"); err != nil {
			return
		}
		urgency := "normal"
		if urgent {
			urgency = "critical"
		}
		// Use Freedesktop desktop-entry & icon hints so GNOME/KDE Notification Center binds alerts to HS-PRX.
		_ = exec.CommandContext(ctx, "notify-send",
			"-u", urgency,
			"-a", "HS-PRX",
			"-i", "hs-prx",
			"-h", "string:desktop-entry:hs-prx",
			"--", title, message,
		).Run()
	}
}

func hasLinuxDesktop() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// SendWebhookTest records a test event and synchronously delivers it to webhookURL,
// verifying the HTTP status code without triggering any local OS notifications or dialogs.
func (d *Dispatcher) SendWebhookTest(ctx context.Context, webhookURL string, ev Event) (Event, error) {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return Event{}, errors.New("未配置告警回调地址（Webhook）")
	}
	if ev.ID == "" {
		ev.ID = config.NewID("evt")
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.Severity == "" {
		ev.Severity = SeverityInfo
	}

	d.mu.Lock()
	if len(d.history) >= d.maxHistory {
		d.history = d.history[1:]
	}
	d.history = append(d.history, ev)
	for ch := range d.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	for ch := range d.dispatchedSubs {
		select {
		case ch <- DispatchedEvent{Event: ev, Alerts: config.AlertConfig{}}:
		default:
		}
	}
	sink := d.logSink
	d.mu.Unlock()

	if sink != nil {
		_, _ = fmt.Fprintf(sink, "[%s] [%s] %s: %s\n",
			ev.Timestamp.Format(time.RFC3339), ev.Severity, ev.Title, ev.Message)
	}

	if err := d.sendWebhookHTTP(ctx, webhookURL, ev); err != nil {
		if sink != nil {
			_, _ = fmt.Fprintf(sink, "[%s] [warning] Webhook 测试发送失败：%v\n", time.Now().Format(time.RFC3339), err)
		}
		return ev, err
	}
	return ev, nil
}

func (d *Dispatcher) sendWebhookHTTP(ctx context.Context, webhookURL string, ev Event) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("编码 Webhook 载荷失败：%w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("构造 Webhook 请求失败：%w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "HS-PRX/1.0")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("Webhook 请求失败：%w", err)
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(bodyBytes))
		if snippet != "" {
			return fmt.Errorf("Webhook 返回 HTTP %d：%s", resp.StatusCode, snippet)
		}
		return fmt.Errorf("Webhook 返回非成功状态码 HTTP %d", resp.StatusCode)
	}
	return nil
}

func (d *Dispatcher) postWebhook(webhookURL string, ev Event) {
	select {
	case d.webhookSem <- struct{}{}:
		defer func() { <-d.webhookSem }()
	default:
		d.mu.RLock()
		sink := d.logSink
		d.mu.RUnlock()
		if sink != nil {
			_, _ = fmt.Fprintf(sink, "[%s] [warning] Webhook 并发队列已满，已跳过投递：%s\n", time.Now().Format(time.RFC3339), ev.Title)
		}
		return
	}

	if err := d.sendWebhookHTTP(context.Background(), webhookURL, ev); err != nil {
		d.mu.RLock()
		sink := d.logSink
		d.mu.RUnlock()
		if sink != nil {
			_, _ = fmt.Fprintf(sink, "[%s] [warning] Webhook 投递失败：%v\n", time.Now().Format(time.RFC3339), err)
		}
	}
}
