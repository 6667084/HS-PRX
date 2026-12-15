package stats

import (
	"sync/atomic"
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

func TestRecentRoutesKeepLastUsedPathAfterIdleAndRestart(t *testing.T) {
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

	baseTime := time.Date(2026, 12, 5, 9, 0, 0, 0, time.Local)
	curTime := baseTime
	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }

	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)
	if got := col.Summary().RecentRoutes; len(got) != 0 {
		t.Fatalf("expected no recent routes before any traffic, got %+v", got)
	}

	// ep-1 → n1 and ep-1 → direct carry traffic together.
	curTime = baseTime.Add(1 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   2000,
		DownloadTotal: 8000,
		Connections: []singbox.ConnectionEntry{
			{ID: "c1", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-1"}, Upload: 1500, Download: 6000, Chains: []string{"node-n1", "pool-ep-1"}},
			{ID: "c2", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-1"}, Upload: 500, Download: 2000, Chains: []string{singbox.TagDirect}},
		},
	}, 0, 0)

	// Traffic stops; after the hold window the live view is empty but the recent set remains.
	curTime = baseTime.Add(10 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 2000, DownloadTotal: 8000}, 0, 0)
	sum := col.Summary()
	if len(sum.LiveRoutes) != 0 {
		t.Fatalf("expected no live routes once idle, got %+v", sum.LiveRoutes)
	}
	if len(sum.RecentRoutes) != 2 {
		t.Fatalf("expected 2 recent routes kept after idle, got %+v", sum.RecentRoutes)
	}
	seen := map[string]bool{}
	for _, r := range sum.RecentRoutes {
		if r.EndpointID != "ep-1" || !r.LastActiveAt.Equal(baseTime.Add(1*time.Second)) {
			t.Fatalf("unexpected recent route: %+v", r)
		}
		if r.IsDirect {
			if r.NodeID != "" {
				t.Fatalf("direct recent route must not carry a node id: %+v", r)
			}
			seen["direct"] = true
		} else {
			seen[r.NodeID] = true
		}
	}
	if !seen["n1"] || !seen["direct"] {
		t.Fatalf("expected recent routes ep-1→n1 and ep-1→direct, got %+v", sum.RecentRoutes)
	}

	// Later only ep-2 → n2 is used: the older ep-1 routes fall out of the recent set.
	curTime = baseTime.Add(30 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   3000,
		DownloadTotal: 9000,
		Connections: []singbox.ConnectionEntry{
			{ID: "c3", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-2"}, Upload: 1000, Download: 1000, Chains: []string{"node-n2", "pool-ep-2"}},
		},
	}, 0, 0)
	sum = col.Summary()
	if len(sum.RecentRoutes) != 1 || sum.RecentRoutes[0].EndpointID != "ep-2" || sum.RecentRoutes[0].NodeID != "n2" {
		t.Fatalf("expected recent set replaced by ep-2→n2, got %+v", sum.RecentRoutes)
	}

	// Core stopped: live state clears, recent set stays.
	col.RecordIdle()
	if got := col.Summary().RecentRoutes; len(got) != 1 {
		t.Fatalf("expected recent routes to survive core stop, got %+v", got)
	}

	// Persisted across restarts.
	if err := col.Flush(); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	reloaded := NewCollector(dir, func() config.Config { return cfg })
	reloaded.nowFunc = func() time.Time { return curTime }
	if got := reloaded.Summary().RecentRoutes; len(got) != 1 || got[0].EndpointID != "ep-2" || got[0].NodeID != "n2" {
		t.Fatalf("expected recent routes reloaded from disk, got %+v", got)
	}

	// Summary must hand out a copy, not the internal slice.
	s1 := reloaded.Summary()
	s1.RecentRoutes[0].EndpointID = "mutated"
	if got := reloaded.Summary().RecentRoutes[0].EndpointID; got != "ep-2" {
		t.Fatalf("summary leaked internal recent routes slice, got %q", got)
	}

	if err := reloaded.Reset(); err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	if got := reloaded.Summary().RecentRoutes; len(got) != 0 {
		t.Fatalf("expected reset to clear recent routes, got %+v", got)
	}
}

func TestRecentRoutesIgnoreZeroByteAndEstimatedTraffic(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{{ID: "n1", Name: "HK-01", Server: "198.51.100.1", Port: 443, Password: "p1", Enabled: true}}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-only", Name: "默认代理", Protocol: "mixed", Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
	}
	baseTime := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	curTime := baseTime
	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }
	col.SetActiveNodesProvider(func() map[string]string { return map[string]string{"ep-only": "n1"} })
	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)

	// A freshly opened connection that has not moved any bytes yet.
	curTime = baseTime.Add(1 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{
		Connections: []singbox.ConnectionEntry{
			{ID: "idle", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-only"}, Chains: []string{"node-n1", "pool-ep-only"}},
		},
	}, 0, 0)
	if got := col.Summary().RecentRoutes; len(got) != 0 {
		t.Fatalf("zero-byte connection must not be recorded as recent use, got %+v", got)
	}

	// Bytes seen only in the totals (connection closed between polls): attributed by guess.
	curTime = baseTime.Add(2 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 4096, DownloadTotal: 8192}, 0, 0)
	sum := col.Summary()
	if len(sum.LiveRoutes) == 0 {
		t.Fatalf("expected the guessed burst to still animate the live view")
	}
	if len(sum.RecentRoutes) != 0 {
		t.Fatalf("guessed exit must not be recorded as recent use, got %+v", sum.RecentRoutes)
	}
}

func TestResetDoesNotRecountOpenConnections(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	baseTime := time.Date(2026, 12, 5, 11, 0, 0, 0, time.Local)
	curTime := baseTime
	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }
	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)

	open := singbox.ConnectionEntry{ID: "long", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-default"}, Upload: 5000, Download: 50000, Chains: []string{"node-n1", "pool-ep-default"}}
	curTime = baseTime.Add(1 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 5000, DownloadTotal: 50000, Connections: []singbox.ConnectionEntry{open}}, 0, 0)

	if err := col.Reset(); err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	// The same connection is still open and idle after the reset.
	curTime = baseTime.Add(2 * time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{UploadTotal: 5000, DownloadTotal: 50000, Connections: []singbox.ConnectionEntry{open}}, 0, 0)
	rep := col.Report()
	if rep.TotalBytes != 0 || len(rep.Nodes) != 0 || len(rep.Endpoints) != 0 || len(rep.RecentRoutes) != 0 {
		t.Fatalf("reset must not re-count bytes of still-open connections, got total=%d nodes=%+v eps=%+v recent=%+v",
			rep.TotalBytes, rep.Nodes, rep.Endpoints, rep.RecentRoutes)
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

// recentRoutesCollector returns a collector (persisting into dir) that has one recent route.
func recentRoutesCollector(t *testing.T, dir string) *Collector {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{{ID: "n1", Name: "JP-01", Server: "198.51.100.1", Port: 443, Password: "p1", Enabled: true}}
	cfg.Endpoints = []config.Endpoint{{ID: "ep-1", Name: "主力端口", Protocol: "mixed", Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true}}
	col := NewCollector(dir, func() config.Config { return cfg })
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.Local)
	col.nowFunc = func() time.Time { return now }
	col.Ingest(1, singbox.ConnectionsSnapshot{}, 0, 0)
	now = now.Add(time.Second)
	col.Ingest(1, singbox.ConnectionsSnapshot{
		UploadTotal:   100,
		DownloadTotal: 400,
		Connections: []singbox.ConnectionEntry{
			{ID: "c1", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-1"}, Upload: 100, Download: 400, Chains: []string{"node-n1", "pool-ep-1"}},
		},
	}, 0, 0)
	if len(col.Summary().RecentRoutes) != 1 {
		t.Fatalf("setup: expected one recent route, got %+v", col.Summary().RecentRoutes)
	}
	return col
}

// blockFirstFlushWrite makes the next Flush stop after taking its snapshot until release is called.
func blockFirstFlushWrite(t *testing.T) (reached <-chan struct{}, release func()) {
	t.Helper()
	reachedCh := make(chan struct{})
	gate := make(chan struct{})
	var first atomic.Bool
	flushWriteHook = func() {
		// Only the first flush stalls; later ones pass straight through (sync.Once would make
		// them wait for the first one as well and hide the ordering under test).
		if first.CompareAndSwap(false, true) {
			close(reachedCh)
			<-gate
		}
	}
	t.Cleanup(func() { flushWriteHook = nil })
	return reachedCh, func() { close(gate) }
}

func TestFlushInProgressCannotOverwriteReset(t *testing.T) {
	dir := t.TempDir()
	col := recentRoutesCollector(t, dir)
	reached, release := blockFirstFlushWrite(t)

	oldDone := make(chan error, 1)
	go func() { oldDone <- col.Flush() }() // periodic flush holding the pre-reset snapshot
	<-reached
	resetDone := make(chan error, 1)
	go func() { resetDone <- col.Reset() }()
	// Second sync point: Reset has cleared the in-memory store and is now in its own flush.
	deadline := time.Now().Add(3 * time.Second)
	for {
		col.mu.RLock()
		cleared := len(col.store.RecentRoutes) == 0
		col.mu.RUnlock()
		if cleared {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Reset never cleared the store")
		}
		time.Sleep(time.Millisecond)
	}
	// A correct Flush keeps Reset waiting for the stalled write; a broken one lets it write its
	// snapshot first. Give the latter every chance to finish before the stalled write resumes.
	resetFinishedEarly := false
	select {
	case err := <-resetDone:
		resetFinishedEarly = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(300 * time.Millisecond):
	}
	release()
	if err := <-oldDone; err != nil {
		t.Fatal(err)
	}
	if !resetFinishedEarly {
		if err := <-resetDone; err != nil {
			t.Fatal(err)
		}
	}

	reloaded := NewCollector(dir, func() config.Config { return config.DefaultConfig() })
	if got := reloaded.Summary().RecentRoutes; len(got) != 0 {
		t.Fatalf("an older snapshot overwrote the reset on disk: %+v", got)
	}
}

func TestChangesDuringFlushArePersistedNextTime(t *testing.T) {
	dir := t.TempDir()
	col := recentRoutesCollector(t, dir)
	if err := col.Flush(); err != nil {
		t.Fatal(err)
	}
	reached, release := blockFirstFlushWrite(t)

	// Make the collector dirty, then let a flush take its snapshot and stall before writing.
	col.mu.Lock()
	col.dirty = true
	col.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- col.Flush() }()
	<-reached
	// A new route arrives while that flush is writing the older snapshot.
	col.mu.Lock()
	col.updateRecentRoutesLocked([]RecentRoute{{EndpointID: "ep-2", IsDirect: true}},
		time.Date(2026, 12, 5, 9, 0, 5, 0, time.Local))
	col.mu.Unlock()
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	col.mu.RLock()
	stillDirty := col.dirty
	col.mu.RUnlock()
	if !stillDirty {
		t.Fatal("a change made during the write must keep the collector dirty")
	}
	if err := col.Flush(); err != nil {
		t.Fatal(err)
	}
	reloaded := NewCollector(dir, func() config.Config { return config.DefaultConfig() })
	found := false
	for _, r := range reloaded.Summary().RecentRoutes {
		if r.EndpointID == "ep-2" && r.IsDirect {
			found = true
		}
	}
	if !found {
		t.Fatalf("route recorded during the write was not persisted: %+v", reloaded.Summary().RecentRoutes)
	}
}

func TestCollectorPassiveLivenessAndLongLivedConnNotDoubleCounted(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Node-1", Server: "198.51.100.1", Port: 443, Password: "p", Enabled: true},
	}
	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	curTime := baseTime
	col := NewCollector(dir, func() config.Config { return cfg })
	col.nowFunc = func() time.Time { return curTime }

	// Baseline snapshot for gen 3.
	col.Ingest(3, singbox.ConnectionsSnapshot{}, 0, 0)

	// Tick 1: one long-lived connection starts and downloads 4096 bytes.
	curTime = baseTime.Add(2 * time.Second)
	col.Ingest(3, singbox.ConnectionsSnapshot{
		UploadTotal:   512,
		DownloadTotal: 4096,
		Connections: []singbox.ConnectionEntry{
			{ID: "long-conn-1", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-default"}, Upload: 512, Download: 4096, Chains: []string{"node-n1"}},
		},
	}, 0, 0)
	if got := col.Report().TotalConnections; got != 1 {
		t.Fatalf("expected 1 total connection after tick 1, got %d", got)
	}
	if !col.RecentNodeDownload("n1", 3, 20*time.Second) {
		t.Fatal("expected RecentNodeDownload=true for gen 3")
	}
	// Wrong generation must return false.
	if col.RecentNodeDownload("n1", 4, 20*time.Second) {
		t.Fatal("expected RecentNodeDownload=false on mismatched gen")
	}

	// Tick 2: SAME long-lived connection sends more data -> TotalConnections must stay 1 (not double-counted!).
	curTime = baseTime.Add(4 * time.Second)
	col.Ingest(3, singbox.ConnectionsSnapshot{
		UploadTotal:   1024,
		DownloadTotal: 12288,
		Connections: []singbox.ConnectionEntry{
			{ID: "long-conn-1", Metadata: singbox.ConnectionMeta{Type: "mixed/ep-ep-default"}, Upload: 1024, Download: 12288, Chains: []string{"node-n1"}},
		},
	}, 0, 0)
	if got := col.Report().TotalConnections; got != 1 {
		t.Fatalf("long-lived connection was double-counted: TotalConnections=%d, want 1", got)
	}

	// Marking stats stale must return false for passive liveness so stale snapshots never mask real outages.
	col.mu.Lock()
	col.stale = true
	col.mu.Unlock()
	if col.RecentNodeDownload("n1", 3, 20*time.Second) {
		t.Fatal("expected RecentNodeDownload=false when collector is stale")
	}
	if !col.Summary().Stale {
		t.Fatal("expected Summary().Stale=true when stale")
	}
}
