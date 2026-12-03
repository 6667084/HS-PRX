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
}

type TrayModel struct {
	Badge           string // "ok" | "down" | "stopped"
	StatusLine      string
	Endpoints       []string
	RoutingMode     string
	AppUpdateLatest string
	Desktop         config.DesktopConfig
}

func BuildTrayModel(snap app.StatusSnapshot) TrayModel {
	m := TrayModel{
		Badge:       "stopped",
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
		if err := desktopAPIDo(opts.APIURL, opts.APIToken, opts.DesktopKey, http.MethodGet, "/api/status", nil, &snap); err == nil {
			return snap.Desktop
		}
	}
	return config.DefaultConfig().Desktop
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

// watchAttachedDaemon subscribes to an already-running HS-PRX daemon's SSE stream so that
// attached desktop instances still get real-time tray updates, desktop visibility sync, native notifications, critical popups, and coordinated self-update restarts.
func watchAttachedDaemon(ctx context.Context, baseURL, token, desktopKey string, onStatus func(app.StatusSnapshot), onCritical func(title, message string), onNotify func(title, message string, urgent bool), onAppRestart func(targetKind, targetPath, version string, serverPID int)) {
	if strings.TrimSpace(baseURL) == "" {
		return
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil},
	}
	for {
		if ctx.Err() != nil {
			return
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
					if json.Unmarshal([]byte(payload), &snap) == nil && onStatus != nil {
						onStatus(snap)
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
					var ev notify.Event
					if json.Unmarshal([]byte(payload), &ev) == nil {
						if ev.Severity == notify.SeverityCritical {
							if onNotify != nil {
								onNotify(ev.Title, ev.Message, true)
							}
							if onCritical != nil {
								onCritical(ev.Title, ev.Message)
							}
						} else if onNotify != nil && (ev.Type == notify.TypeFailover || ev.Type == notify.TypeRecovered || ev.Type == notify.TypeTest) {
							onNotify(ev.Title, ev.Message, false)
						}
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
