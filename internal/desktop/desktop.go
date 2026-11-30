package desktop

import (
	"fmt"
	"strings"

	"github.com/6667084/HS-PRX/internal/app"
)

type Options struct {
	Engine    *app.Engine
	URL       string
	Title     string
	Minimized bool
	OnQuit    func()
}

type TrayModel struct {
	Badge       string // "ok" | "down" | "stopped"
	StatusLine  string
	Endpoints   []string
	RoutingMode string
	Language    string
}

func BuildTrayModel(snap app.StatusSnapshot) TrayModel {
	m := TrayModel{
		Badge:       "stopped",
		RoutingMode: snap.Routing.Mode,
		Language:    snap.Language,
	}
	if snap.Core.Running {
		if len(snap.CriticalDown) > 0 {
			m.Badge = "down"
			if snap.Language == "en" {
				m.StatusLine = "HS-PRX · All Nodes Down"
			} else {
				m.StatusLine = "HS-PRX · 全部节点故障"
			}
		} else {
			m.Badge = "ok"
			if snap.Language == "en" {
				m.StatusLine = fmt.Sprintf("HS-PRX · Running (%s)", snap.Core.Version)
			} else {
				m.StatusLine = fmt.Sprintf("HS-PRX · 运行中 (%s)", snap.Core.Version)
			}
		}
	} else {
		if snap.Language == "en" {
			m.StatusLine = "HS-PRX · Stopped"
		} else {
			m.StatusLine = "HS-PRX · 已停止"
		}
	}

	latByNode := map[string]int64{}
	for _, nr := range snap.Nodes {
		latByNode[nr.Node.ID] = nr.Health.LatencyMS
	}

	for _, er := range snap.Endpoints {
		if !er.Endpoint.Enabled {
			continue
		}
		var detail string
		if er.AllDown {
			if snap.Language == "en" {
				detail = "ALL DOWN"
			} else {
				detail = "全部故障"
			}
		} else if er.ActiveNodeName != "" {
			if ms := latByNode[er.ActiveNodeID]; ms > 0 {
				detail = fmt.Sprintf("%s · %dms", er.ActiveNodeName, ms)
			} else {
				detail = er.ActiveNodeName
			}
		} else {
			if snap.Language == "en" {
				detail = "No nodes"
			} else {
				detail = "未绑定节点"
			}
		}
		m.Endpoints = append(m.Endpoints, fmt.Sprintf(":%d (%s) → %s", er.Endpoint.Port, er.Endpoint.Protocol, detail))
	}
	if len(m.Endpoints) == 0 {
		if snap.Language == "en" {
			m.Endpoints = []string{"No active ports"}
		} else {
			m.Endpoints = []string{"无启用端口"}
		}
	}
	return m
}

func (m TrayModel) LinesJoined() string {
	all := make([]string, 0, 1+len(m.Endpoints))
	all = append(all, m.StatusLine)
	all = append(all, m.Endpoints...)
	return strings.Join(all, "\n")
}
