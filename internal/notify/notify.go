package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"

	TypeFailover     = "failover"
	TypeRecovered    = "recovered"
	TypeAllDown      = "all_down"
	TypeCoreUpdated  = "core_updated"
	TypeRulesUpdated = "rules_updated"
	TypeSystem       = "system"
	TypeTest         = "test"
)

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

type Dispatcher struct {
	mu             sync.RWMutex
	history        []Event
	maxHistory     int
	subs           map[chan Event]struct{}
	criticalDialog CriticalDialogFunc
	logSink        io.Writer
	httpClient     *http.Client
	suppressOS     bool
	dialogActive   atomic.Bool
	webhookSem     chan struct{}
}

func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		maxHistory: 200,
		subs:       map[chan Event]struct{}{},
		httpClient: &http.Client{Timeout: 8 * time.Second},
		webhookSem: make(chan struct{}, 4),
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
	sink := d.logSink
	dialogHook := d.criticalDialog
	suppressOS := d.suppressOS
	d.mu.Unlock()

	if sink != nil {
		_, _ = fmt.Fprintf(sink, "[%s] [%s] %s: %s\n",
			ev.Timestamp.Format(time.RFC3339), ev.Severity, ev.Title, ev.Message)
	}

	if !suppressOS {
		switch ev.Severity {
		case SeverityCritical:
			if cfg.CriticalPopup {
				go d.showCriticalPopup(ev.Title, ev.Message, dialogHook)
			} else if cfg.DesktopNotify {
				go showDesktopNotification(ev.Title, ev.Message, true)
			}
		case SeverityWarning, SeverityInfo:
			if cfg.DesktopNotify && (ev.Type == TypeFailover || ev.Type == TypeRecovered || ev.Type == TypeTest) {
				go showDesktopNotification(ev.Title, ev.Message, false)
			}
		}
	}

	if cfg.WebhookURL != "" {
		go d.postWebhook(cfg.WebhookURL, ev)
	}
	return ev
}

func (d *Dispatcher) showCriticalPopup(title, message string, hook CriticalDialogFunc) {
	// Coalesce simultaneous critical modal popups so multi-endpoint outages never stack dialogs.
	if !d.dialogActive.CompareAndSwap(false, true) {
		showDesktopNotification(title, message, true)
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
display alert (item 1 of argv) message (item 2 of argv) as critical buttons {"OK"} default button "OK" giving up after 30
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
		showDesktopNotification(title, message, true)
	}
}

func showDesktopNotification(title, message string, urgent bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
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
		// Pass "--" option terminator so dynamic title/message starting with '-' are never parsed as flags.
		_ = exec.CommandContext(ctx, "notify-send", "-u", urgency, "-a", "HS-PRX", "--", title, message).Run()
	}
}

func hasLinuxDesktop() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func (d *Dispatcher) postWebhook(webhookURL string, ev Event) {
	select {
	case d.webhookSem <- struct{}{}:
		defer func() { <-d.webhookSem }()
	default:
		return
	}

	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "HS-PRX/1.0")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}
