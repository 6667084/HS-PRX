package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/health"
	"github.com/6667084/HS-PRX/internal/notify"
)

type Options struct {
	Engine       *app.Engine
	APIURL       string
	APIToken     string
	DesktopKey   string
	URL          string
	FreshURL     func() string
	Title        string
	Minimized    bool
	OnQuit       func()
	OnAppRestart func(targetKind, targetPath, version string, serverPID int)
	AttachTarget *AttachTarget // attached mode only: where the daemon is now (see AttachTarget)
}

// AttachTarget tracks where an attached desktop reaches its daemon. The daemon may restart on
// another port or with a new desktop key while the desktop stays attached, so Current looks
// both up again every time; whatever cannot be read right now keeps the last known value, and
// a default address such as 127.0.0.1:23330 is never guessed.
type AttachTarget struct {
	resolve func() (apiURL, desktopKey string)

	mu         sync.Mutex
	apiURL     string
	desktopKey string
}

// NewAttachTarget starts from the address and desktop key used to attach; resolve returns the
// daemon's current ones, or "" for what it cannot read.
func NewAttachTarget(resolve func() (apiURL, desktopKey string), apiURL, desktopKey string) *AttachTarget {
	return &AttachTarget{resolve: resolve, apiURL: apiURL, desktopKey: desktopKey}
}

// Current returns the daemon's current API address and desktop key.
func (t *AttachTarget) Current() (apiURL, desktopKey string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.apiURL, t.desktopKey = resolveAttachTarget(t.resolve, t.apiURL, t.desktopKey)
	return t.apiURL, t.desktopKey
}

// daemonAPIDo sends a tray management request to the daemon. When attached, the daemon's
// current address and desktop key are looked up first instead of using the ones from startup.
func (o Options) daemonAPIDo(method, path string, body any, out any) error {
	baseURL, desktopKey := o.APIURL, o.DesktopKey
	if o.AttachTarget != nil {
		baseURL, desktopKey = o.AttachTarget.Current()
	}
	return desktopAPIDo(baseURL, o.APIToken, desktopKey, method, path, body, out)
}

type TrayModel struct {
	Badge           string // "ok" | "down" | "stopped"
	CoreRunning     bool
	StatusLine      string
	Endpoints       []string
	RoutingMode     string
	AppUpdateLatest string
	Desktop         config.DesktopConfig
}

func BuildTrayModel(snap app.StatusSnapshot) TrayModel {
	m := TrayModel{
		Badge:       "stopped",
		CoreRunning: snap.Core.Running,
		RoutingMode: snap.Routing.Mode,
		Desktop:     snap.Desktop,
	}
	if snap.UpdateState.AppHasUpdate && strings.TrimSpace(snap.UpdateState.AppLatest) != "" {
		m.AppUpdateLatest = strings.TrimPrefix(strings.TrimSpace(snap.UpdateState.AppLatest), "v")
	}
	if snap.Core.Running {
		if !snap.HostNetwork.Online && snap.HostNetwork.Reason != "" {
			m.Badge = "stopped"
			switch snap.HostNetwork.Reason {
			case health.NetReasonSystemWake:
				m.StatusLine = "HS-PRX · 唤醒恢复网络中"
			case health.NetReasonSystemSleep:
				m.StatusLine = "HS-PRX · 系统休眠中"
			default:
				m.StatusLine = "HS-PRX · 等待网络连接"
			}
		} else if len(snap.CriticalDown) > 0 {
			m.Badge = "down"
			m.StatusLine = "HS-PRX · 全部节点故障"
		} else {
			m.Badge = "ok"
			if snap.Core.Version != "" {
				m.StatusLine = fmt.Sprintf("HS-PRX · 运行中 (%s)", snap.Core.Version)
			} else {
				m.StatusLine = "HS-PRX · 运行中"
			}
		}
	} else {
		m.StatusLine = "HS-PRX · 已停止"
	}

	type latInfo struct {
		realMS int64
		tcpMS  int64
		flag   string
	}
	latByNode := map[string]latInfo{}
	for _, nr := range snap.Nodes {
		latByNode[nr.Node.ID] = latInfo{realMS: nr.Health.LatencyMS, tcpMS: nr.Health.TCPPingMS, flag: nr.Health.CountryFlag}
	}

	for _, er := range snap.Endpoints {
		if !er.Endpoint.Enabled {
			continue
		}
		var detail string
		if er.AllDown {
			detail = "全部故障"
		} else if er.ActiveNodeName != "" {
			li := latByNode[er.ActiveNodeID]
			nodeLabel := er.ActiveNodeName
			if li.flag != "" {
				nodeLabel = li.flag + " " + nodeLabel
			}
			switch {
			case li.realMS > 0:
				detail = fmt.Sprintf("%s · %dms", nodeLabel, li.realMS)
			default:
				detail = nodeLabel
			}
		} else if er.GroupName != "" {
			detail = fmt.Sprintf("分组「%s」暂无节点", er.GroupName)
		} else {
			detail = "未绑定节点"
		}
		grpPrefix := ""
		if er.GroupName != "" {
			grpPrefix = fmt.Sprintf("[%s] ", er.GroupName)
		}
		m.Endpoints = append(m.Endpoints, fmt.Sprintf(":%d (%s) %s→ %s", er.Endpoint.Port, er.Endpoint.Protocol, grpPrefix, detail))
	}
	if len(m.Endpoints) == 0 {
		m.Endpoints = []string{"无启用端口"}
	}
	return m
}

func (m TrayModel) LinesJoined() string {
	all := make([]string, 0, 1+len(m.Endpoints))
	all = append(all, m.StatusLine)
	all = append(all, m.Endpoints...)
	return strings.Join(all, "\n")
}

// resolveInitialDesktopConfig retrieves initial DesktopConfig from the in-process engine or remote daemon API.
func resolveInitialDesktopConfig(opts Options) config.DesktopConfig {
	if opts.Engine != nil {
		return opts.Engine.Config().Desktop
	}
	if opts.APIURL != "" {
		var snap app.StatusSnapshot
		if err := opts.daemonAPIDo(http.MethodGet, "/api/status", nil, &snap); err == nil {
			return snap.Desktop
		}
	}
	return config.DefaultConfig().Desktop
}

// resolveAttachTarget asks resolve for the attached daemon's current address and desktop key.
// Whatever it cannot find (no resolver, empty address or key) keeps the previous value, so a
// daemon that is momentarily down never sends the desktop to some default address.
func resolveAttachTarget(resolve func() (string, string), baseURL, desktopKey string) (string, string) {
	if resolve == nil {
		return baseURL, desktopKey
	}
	liveURL, liveKey := resolve()
	if strings.TrimSpace(liveURL) == "" {
		return baseURL, desktopKey
	}
	if strings.TrimSpace(liveKey) == "" {
		liveKey = desktopKey
	}
	return liveURL, liveKey
}

func desktopAPIDo(baseURL, token, desktopKey, method, path string, body any, out any) error {
	if strings.TrimSpace(baseURL) == "" {
		return fmt.Errorf("missing API URL")
	}
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	req, err := http.NewRequest(method, strings.TrimRight(baseURL, "/")+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if desktopKey != "" {
		req.Header.Set("X-HS-PRX-Desktop-Key", desktopKey)
		req.AddCookie(&http.Cookie{Name: "hs_prx_desktop", Value: desktopKey})
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// dispatchAttachedAlert shows a daemon alert on this desktop exactly like the in-process
// notifier would (notify.Dispatcher.Emit): native notifications only when desktop_notify is on,
// the modal popup only when critical_popup is on.
func dispatchAttachedAlert(ev notify.Event, alerts config.AlertConfig, onCritical func(title, message string), onNotify func(title, message string, urgent bool)) {
	switch ev.Severity {
	case notify.SeverityCritical:
		if alerts.DesktopNotify && onNotify != nil {
			onNotify(ev.Title, ev.Message, true)
		}
		if alerts.CriticalPopup && onCritical != nil {
			onCritical(ev.Title, ev.Message)
		}
	case notify.SeverityWarning, notify.SeverityInfo:
		if alerts.DesktopNotify && onNotify != nil &&
			(ev.Type == notify.TypeFailover || ev.Type == notify.TypeRecovered || ev.Type == notify.TypeTest) {
			onNotify(ev.Title, ev.Message, false)
		}
	}
}

// watchAttachedDaemon subscribes to an already-running HS-PRX daemon's SSE stream so that
// attached desktop instances still get real-time tray updates, desktop visibility sync, native notifications, critical popups, and coordinated self-update restarts.
// target (Options.AttachTarget, may be nil) is asked for the daemon's address and desktop key
// before every (re)connect, because a restarted daemon may listen on another port.
func watchAttachedDaemon(ctx context.Context, target *AttachTarget, baseURL, token, desktopKey string, onStatus func(app.StatusSnapshot), onCritical func(title, message string), onNotify func(title, message string, urgent bool), onAppRestart func(targetKind, targetPath, version string, serverPID int)) {
	if strings.TrimSpace(baseURL) == "" {
		return
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil},
	}
	// Alert settings of the attached daemon, refreshed from every status snapshot. Until the
	// first snapshot arrives the defaults apply (the daemon sends one as soon as the stream opens).
	alerts := config.DefaultConfig().Alerts
	for {
		if ctx.Err() != nil {
			return
		}
		// Re-resolve on every (re)connect: a restarted daemon may listen on a new port.
		if target != nil {
			baseURL, desktopKey = target.Current()
		}
		streamURL := strings.TrimRight(baseURL, "/") + "/api/events?stream=1"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if desktopKey != "" {
			req.AddCookie(&http.Cookie{Name: "hs_prx_desktop", Value: desktopKey})
		}
		resp, err := client.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			reader := bufio.NewReaderSize(resp.Body, 32*1024)
			var eventName string
			var dataLines []string
			flush := func() {
				if len(dataLines) == 0 {
					eventName = ""
					return
				}
				payload := strings.Join(dataLines, "\n")
				switch eventName {
				case "status":
					var snap app.StatusSnapshot
					if json.Unmarshal([]byte(payload), &snap) == nil {
						// The daemon sends a snapshot when the stream opens and after every config
						// change, so this always reflects the user's current alert settings.
						alerts = snap.AlertConfig
						if onStatus != nil {
							onStatus(snap)
						}
					}
				case "app_restarting":
					var info struct {
						TargetKind string `json:"target_kind"`
						TargetPath string `json:"target_path"`
						Version    string `json:"version"`
						ServerPID  int    `json:"server_pid"`
					}
					if json.Unmarshal([]byte(payload), &info) == nil && onAppRestart != nil {
						go onAppRestart(info.TargetKind, info.TargetPath, info.Version, info.ServerPID)
					}
				case "alert":
					var msg struct {
						notify.Event
						// Settings in force when the daemon sent the alert (newer daemons); they
						// win over the last snapshot, which may predate a switch just flipped.
						AlertConfig *config.AlertConfig `json:"alert_config"`
					}
					if json.Unmarshal([]byte(payload), &msg) == nil {
						if msg.AlertConfig != nil {
							alerts = *msg.AlertConfig
						}
						dispatchAttachedAlert(msg.Event, alerts, onCritical, onNotify)
					}
				}
				eventName = ""
				dataLines = nil
			}
			for {
				line, rerr := reader.ReadString('\n')
				trimmed := strings.TrimRight(line, "\r\n")
				switch {
				case trimmed == "":
					flush()
				case strings.HasPrefix(trimmed, "event:"):
					eventName = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				case strings.HasPrefix(trimmed, "data:"):
					dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
				}
				if rerr != nil {
					break
				}
			}
			_ = resp.Body.Close()
		} else if resp != nil {
			_ = resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
