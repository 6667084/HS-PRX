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
