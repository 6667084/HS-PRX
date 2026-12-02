package stats

import (
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

func TestCollectorIngestHeatmapPersistenceAndReset(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "香港-01", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
	}

	baseTime := time.Date(2026, 12, 1, 15, 30, 0, 0, time.Local)
	curTime := baseTime

	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }

	// Baseline ingest for generation 1
	col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   100,
		DownloadTotal: 200,
		Memory:        4 << 20,
	}, 0, 0)

	// 2 seconds later: real user traffic + internal probe traffic that must be excluded.
	curTime = baseTime.Add(2 * time.Second)
	changed := col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   100 + 2048 + 512,
		DownloadTotal: 200 + 10240 + 1024,
		Memory:        5 << 20,
		Connections: []singbox.ConnectionEntry{
			{
				ID:       "conn-user-1",
				Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-default"},
				Upload:   2048,
				Download: 10240,
				Chains:   []string{"node-n1", "pool-ep-default"},
			},
			{
				ID:       "conn-probe-1",
				Metadata: singbox.ConnectionMeta{Type: "http/" + singbox.TagProbeIn},
				Upload:   512,
				Download: 1024,
				Chains:   []string{"node-n1"},
			},
		},
	}, 512, 1024)
	if !changed {
		t.Fatal("expected changed=true on real traffic delta")
	}

	rep := col.Report()
	if rep.TodayUpload != 2048 || rep.TodayDownload != 10240 {
		t.Fatalf("expected probe bytes excluded (up=2048 dn=10240), got up=%d dn=%d", rep.TodayUpload, rep.TodayDownload)
	}
	if rep.ActiveConnections != 1 {
		t.Fatalf("expected active_connections=1 (excluding hs-probe-in), got %d", rep.ActiveConnections)
	}
	if rep.UpBPS != 1024 || rep.DownBPS != 5120 {
		t.Fatalf("expected up_bps=1024 down_bps=5120, got up=%d dn=%d", rep.UpBPS, rep.DownBPS)
	}
	if rep.ActiveDays != 1 || rep.CurrentStreakDays != 1 {
		t.Fatalf("expected 1 active day / 1 streak, got %d / %d", rep.ActiveDays, rep.CurrentStreakDays)
	}
	if len(rep.Heatmap) < 25*7 {
		t.Fatalf("expected ~26-week heatmap, got %d cells", len(rep.Heatmap))
	}
	lastCell := rep.Heatmap[len(rep.Heatmap)-1]
	if lastCell.Date != "2026-12-01" || lastCell.Total != 12288 || lastCell.Level < 1 {
		t.Fatalf("unexpected today heatmap cell: %+v", lastCell)
	}
	if len(rep.Nodes) != 1 || rep.Nodes[0].NodeName != "香港-01" || rep.Nodes[0].Total != 12288 {
		t.Fatalf("unexpected node breakdown: %+v", rep.Nodes)
	}
	if len(rep.Endpoints) != 1 || rep.Endpoints[0].EndpointID != "ep-default" {
		t.Fatalf("unexpected endpoint breakdown: %+v", rep.Endpoints)
	}

	// Simulate sing-box core restart (generation 2 resets totals to 0) -> must NOT underflow!
	curTime = curTime.Add(2 * time.Second)
	col.Ingest(2, singbox.ConnectionsSnapshot{UploadTotal: 0, DownloadTotal: 0}, 0, 0)
	curTime = curTime.Add(2 * time.Second)
	col.Ingest(2, singbox.ConnectionsSnapshot{UploadTotal: 500, DownloadTotal: 1500}, 0, 0)
	if sum := col.Summary(); sum.TotalUpload != 2548 || sum.TotalDownload != 11740 {
		t.Fatalf("unexpected post-restart totals: %+v", sum)
	}

	// Flush to disk and reload in a fresh collector instance.
	if err := col.Flush(); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	reloaded := NewCollector(dir, func() config.Config { return cfg })
	reloaded.nowFunc = func() time.Time { return curTime }
	rSum := reloaded.Summary()
	if rSum.TotalUpload != 2548 || rSum.TotalDownload != 11740 {
		t.Fatalf("persisted reload mismatch: %+v", rSum)
	}

	// Reset wipes stats cleanly on disk and in memory.
	if err := reloaded.Reset(); err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	if s := reloaded.Summary(); s.TotalBytes != 0 || s.ActiveDays != 0 {
		t.Fatalf("expected zeroed stats after reset, got %+v", s)
	}
}

func TestMultiPortLiveFlowsAndHoldWindowDecay(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "JP-01", Server: "198.51.100.1", Port: 443, Password: "p1", Enabled: true},
		{ID: "n2", Name: "SG-02", Server: "198.51.100.2", Port: 443, Password: "p2", Enabled: true},
	}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-1", Name: "主力端口", Protocol: "mixed", Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-2", Name: "备用端口", Protocol: "mixed", Listen: "127.0.0.1", Port: 23334, NodeIDs: []string{"n2"}, Enabled: true},
	}

	baseTime := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	curTime := baseTime

	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }

	// Baseline snapshot
	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)

	// Simultaneous traffic on BOTH ep-1 -> n1 and ep-2 (matched via pool- fallback) -> n2 + direct route!
	curTime = baseTime.Add(1 * time.Second)
	changed := col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   3000,
		DownloadTotal: 15000,
		Connections: []singbox.ConnectionEntry{
			{
				ID:       "c1",
				Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-1"},
				Upload:   1000,
				Download: 10000,
				Chains:   []string{"node-n1", "pool-ep-1"},
			},
			{
				ID:       "c2",
				Metadata: singbox.ConnectionMeta{Type: "socks5"},
				Upload:   1500,
				Download: 4000,
				Chains:   []string{"node-n2", "pool-ep-2"},
			},
			{
				ID:       "c3",
				Metadata: singbox.ConnectionMeta{Type: "http/ep-ep-1"},
				Upload:   500,
				Download: 1000,
				Chains:   []string{singbox.TagDirect},
			},
		},
	}, 0, 0)
	if !changed {
		t.Fatal("expected changed=true for simultaneous multi-port live flow")
	}

	sum := col.Summary()
	if len(sum.LiveEndpoints) != 2 {
		t.Fatalf("expected 2 live endpoints simultaneously, got %+v", sum.LiveEndpoints)
	}
	if len(sum.LiveNodes) != 2 {
		t.Fatalf("expected 2 live nodes simultaneously, got %+v", sum.LiveNodes)
	}
	if len(sum.LiveRoutes) != 3 {
		t.Fatalf("expected 3 live routes (ep-1->n1, ep-2->n2, ep-1->direct), got %+v", sum.LiveRoutes)
	}
	epMap := map[string]LiveEndpointFlow{}
	for _, e := range sum.LiveEndpoints {
		epMap[e.EndpointID] = e
	}
	if !epMap["ep-1"].Flowing || !epMap["ep-1"].DirectActive || len(epMap["ep-1"].ActiveNodes) != 1 || epMap["ep-1"].ActiveNodes[0] != "n1" {
		t.Fatalf("unexpected ep-1 live flow: %+v", epMap["ep-1"])
	}
	if !epMap["ep-2"].Flowing || len(epMap["ep-2"].ActiveNodes) != 1 || epMap["ep-2"].ActiveNodes[0] != "n2" {
		t.Fatalf("unexpected ep-2 live flow (pool- fallback): %+v", epMap["ep-2"])
	}

	// 1 second later: connections closed, 0 new bytes -> still within liveFlowHoldWindow (3s), so still flowing!
	curTime = baseTime.Add(2 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 3000, DownloadTotal: 15000}, 0, 0)
	sumHold := col.Summary()
	if len(sumHold.LiveEndpoints) != 2 || !sumHold.LiveEndpoints[0].Flowing {
		t.Fatalf("expected hold window to keep live endpoints smoothly flowing, got %+v", sumHold.LiveEndpoints)
	}

	// After hold window expires (>3s since last traffic): must report changed=true and clear flowing endpoints!
	curTime = baseTime.Add(5 * time.Second)
	decayed := col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 3000, DownloadTotal: 15000}, 0, 0)
	if !decayed {
		t.Fatalf("expected changed=true when live flow hold window decays to idle")
	}
	sumIdle := col.Summary()
	if len(sumIdle.LiveEndpoints) != 0 || len(sumIdle.LiveNodes) != 0 || len(sumIdle.LiveRoutes) != 0 {
		t.Fatalf("expected empty live flows after hold window expiry, got eps=%+v nodes=%+v routes=%+v",
			sumIdle.LiveEndpoints, sumIdle.LiveNodes, sumIdle.LiveRoutes)
	}
}

func TestSinglePortShortBurstAttribution(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{{ID: "n1", Name: "HK-01", Server: "198.51.100.1", Port: 443, Password: "p1", Enabled: true}}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-only", Name: "默认代理", Protocol: "mixed", Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
	}

	baseTime := time.Date(2026, 12, 2, 11, 0, 0, 0, time.Local)
	curTime := baseTime
	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }
	col.SetActiveNodesProvider(func() map[string]string { return map[string]string{"ep-only": "n1"} })

	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)
	curTime = baseTime.Add(1 * time.Second)
	// Short-lived HTTP request finished before /connections poll, so Connections is empty but totals increased.
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 4096, DownloadTotal: 32768}, 0, 0)

	sum := col.Summary()
	if len(sum.LiveEndpoints) != 1 || sum.LiveEndpoints[0].EndpointID != "ep-only" || !sum.LiveEndpoints[0].Flowing {
		t.Fatalf("expected short-lived single-port burst attributed to ep-only, got %+v", sum.LiveEndpoints)
	}
	if len(sum.LiveNodes) != 1 || sum.LiveNodes[0].NodeID != "n1" || !sum.LiveNodes[0].Flowing {
		t.Fatalf("expected short-lived burst attributed to active node n1, got %+v", sum.LiveNodes)
	}
}
