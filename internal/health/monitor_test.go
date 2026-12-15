package health

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

type fakeProber struct {
	mu   sync.RWMutex
	up   map[string]bool
	lat  map[string]int64
}

func (f *fakeProber) set(id string, up bool, ms int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.up[id] = up
	f.lat[id] = ms
}

func (f *fakeProber) Probe(_ context.Context, nodeID, _ string, _ time.Duration) (int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.up[nodeID] {
		return f.lat[nodeID], nil
	}
	return 0, errors.New("dial timeout")
}

type fakeSwitcher struct {
	mu       sync.Mutex
	selected map[string]string
	history  []string
}

func (s *fakeSwitcher) SelectOutbound(_ context.Context, epID, nodeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selected[epID] = nodeID
	s.history = append(s.history, epID+":"+nodeID)
	return nil
}

func TestFailoverAllDownAndAutoRecovery(t *testing.T) {
	var webhookMu sync.Mutex
	var webhookEvents []notify.Event
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev notify.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err == nil {
			webhookMu.Lock()
			webhookEvents = append(webhookEvents, ev)
			webhookMu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Node-1", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Node-2", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
		{ID: "n3", Name: "Node-3", Server: "3.3.3.3", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2", "n3"}
	cfg.Health.FailThreshold = 2
	cfg.Health.RecoverThreshold = 2
	cfg.Health.AutoRecover = true
	cfg.Alerts.WebhookURL = wh.URL

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true, "n3": true},
		lat: map[string]int64{"n1": 25, "n2": 45, "n3": 65},
	}
	switcher := &fakeSwitcher{selected: map[string]string{"ep-default": "n1"}}
	disp := notify.NewDispatcher()
	disp.SetSuppressOS(true)

	mon := NewMonitor(cfg, prober, switcher, disp)
	ctx := context.Background()

	// Initial probe: all healthy, n1 active.
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("expected active n1, got %s", got)
	}

	// Single failure on n1 (threshold=2) must NOT switch yet.
	prober.set("n1", false, 0)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("expected n1 still active after 1 fail, got %s", got)
	}
	if st := mon.NodeStatuses()["n1"].Status; st != StatusDegraded {
		t.Fatalf("expected n1 degraded, got %s", st)
	}

	// Second failure on n1 -> seamless failover to n2 + failover alert.
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("expected failover to n2, got %s", got)
	}
	if switcher.selected["ep-default"] != "n2" {
		t.Fatalf("switcher did not select n2")
	}

	// n2 fails twice -> seamless failover to n3.
	prober.set("n2", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n3" {
		t.Fatalf("expected failover to n3, got %s", got)
	}

	// n3 fails twice -> ALL DOWN critical alert (and no duplicate spam on 3rd cycle).
	prober.set("n3", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	epSt := mon.EndpointStatuses()["ep-default"]
	if !epSt.AllDown {
		t.Fatal("expected AllDown=true")
	}

	criticalCount := 0
	for _, ev := range disp.Events(50) {
		if ev.Type == notify.TypeAllDown && ev.Severity == notify.SeverityCritical {
			criticalCount++
		}
	}
	if criticalCount != 1 {
		t.Fatalf("expected exactly 1 critical all_down alert, got %d", criticalCount)
	}

	// n2 recovers (2 consecutive OKs) -> leaves AllDown, activates n2.
	prober.set("n2", true, 40)
	mon.ProbeAll(ctx)
	if !mon.EndpointStatuses()["ep-default"].AllDown {
		t.Fatal("expected AllDown until recover_threshold reached")
	}
	mon.ProbeAll(ctx)
	epSt = mon.EndpointStatuses()["ep-default"]
	if epSt.AllDown || epSt.ActiveNodeID != "n2" {
		t.Fatalf("expected recovery to n2, got allDown=%v active=%s", epSt.AllDown, epSt.ActiveNodeID)
	}

	// n1 (primary!) recovers (2 consecutive OKs) -> auto-recovers back to n1!
	prober.set("n1", true, 20)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("expected auto-recovery back to n1, got %s", got)
	}

	// Verify webhook received events asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		webhookMu.Lock()
		n := len(webhookEvents)
		webhookMu.Unlock()
		if n >= 5 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	webhookMu.Lock()
	defer webhookMu.Unlock()
	if len(webhookEvents) < 5 {
		t.Fatalf("expected >=5 webhook events (2 failover + 1 all_down + 2 recovery), got %d", len(webhookEvents))
	}
}

func TestDownHysteresisAndManualPinAndCoreNotRunningIgnored(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Node-1", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Node-2", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2"}
	cfg.Health.FailThreshold = 2
	cfg.Health.RecoverThreshold = 2
	cfg.Health.AutoRecover = true

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true},
		lat: map[string]int64{"n1": 20, "n2": 30},
	}
	switcher := &fakeSwitcher{selected: map[string]string{"ep-default": "n1"}}
	disp := notify.NewDispatcher()
	disp.SetSuppressOS(true)
	mon := NewMonitor(cfg, prober, switcher, disp)
	ctx := context.Background()

	mon.ProbeAll(ctx)

	// Take n1 Down.
	prober.set("n1", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if mon.NodeStatuses()["n1"].Status != StatusDown {
		t.Fatalf("expected n1 down")
	}

	// Flap: 1 OK (< recover_threshold=2) followed by 1 Fail MUST keep n1 Down (never degrade to Degraded!).
	prober.set("n1", true, 20)
	mon.ProbeAll(ctx)
	prober.set("n1", false, 0)
	mon.ProbeAll(ctx)
	if st := mon.NodeStatuses()["n1"].Status; st != StatusDown {
		t.Fatalf("hysteresis broken: flapping down node became %s", st)
	}

	// Bring n1 back healthy (2 OKs).
	prober.set("n1", true, 20)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if mon.EndpointStatuses()["ep-default"].ActiveNodeID != "n1" {
		t.Fatalf("expected recovery to n1")
	}

	// ManualSelect n2 pins n2 so AutoRecover doesn't immediately revert while n2 is healthy.
	if err := mon.ManualSelect(ctx, "ep-default", "n2"); err != nil {
		t.Fatalf("ManualSelect failed: %v", err)
	}
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("manual pin broken: expected n2 to stay active, got %s", got)
	}

	// When pinned n2 fails twice, HA failover overrides manual pin and switches to healthy n1!
	prober.set("n2", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("expected failover from failed manual node n2 -> n1, got %s", got)
	}
}

type dualProber struct {
	*fakeProber
}

func (d *dualProber) TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	return MeasureTCPPing(ctx, server, port, timeout)
}

func TestDualRealLatencyAndTCPPing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	openPort := ln.Addr().(*net.TCPAddr).Port

	// Allocate and immediately close a port so TCP ping deterministically gets connection refused.
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n-ok", Name: "Node-OK", Server: "127.0.0.1", Port: openPort, Password: "p", Enabled: true},
		{ID: "n-authfail", Name: "Node-AuthFail", Server: "127.0.0.1", Port: openPort, Password: "bad", Enabled: true},
		{ID: "n-refused", Name: "Node-Refused", Server: "127.0.0.1", Port: closedPort, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].NodeIDs = []string{"n-ok", "n-authfail", "n-refused"}
	cfg.Health.TimeoutMS = 2000

	fp := &fakeProber{
		up:  map[string]bool{"n-ok": true, "n-authfail": false, "n-refused": false},
		lat: map[string]int64{"n-ok": 88},
	}
	mon := NewMonitor(cfg, &dualProber{fakeProber: fp}, &fakeSwitcher{selected: map[string]string{}}, nil)

	statuses := mon.ProbeAll(context.Background())

	// 1. Healthy node records BOTH real proxy latency and TCP ping > 0.
	stOK := statuses["n-ok"]
	if stOK.Status != StatusHealthy || stOK.LatencyMS != 88 || stOK.TCPPingMS < 1 || stOK.TCPPingError != "" {
		t.Fatalf("unexpected healthy dual probe status: %+v", stOK)
	}

	// 2. Node with open TCP port but failing real proxy probe still reports TCP Ping > 0 while failing proxy status!
	stAuth := statuses["n-authfail"]
	if stAuth.LatencyMS != 0 || stAuth.TCPPingMS < 1 || stAuth.TCPPingError != "" || stAuth.LastError == "" {
		t.Fatalf("expected TCP ping OK + real proxy error, got %+v", stAuth)
	}

	// 3. Closed TCP port records TCP ping failure in Chinese.
	stRefused := statuses["n-refused"]
	if stRefused.TCPPingMS != 0 || stRefused.TCPPingError == "" {
		t.Fatalf("expected TCP ping error on closed port, got %+v", stRefused)
	}

	// 4. Even when monitor is paused (core stopped), ProbeNode still records TCP Ping cleanly.
	mon.SetPaused(true)
	stPaused, probeErr := mon.ProbeNode(context.Background(), "n-ok")
	if !errors.Is(probeErr, ErrCoreNotRunning) || stPaused.TCPPingMS < 1 {
		t.Fatalf("expected TCP ping while paused + ErrCoreNotRunning, got st=%+v err=%v", stPaused, probeErr)
	}
}

type fullTestProber struct {
	*fakeProber
	mu     sync.Mutex
	speeds map[string]SpeedResult
	order  []string
}

func (p *fullTestProber) TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	p.mu.Lock()
	p.order = append(p.order, "tcp:"+server)
	p.mu.Unlock()
	return MeasureTCPPing(ctx, server, port, timeout)
}

func (p *fullTestProber) SpeedTest(_ context.Context, nodeID string, _ time.Duration) (SpeedResult, error) {
	p.mu.Lock()
	p.order = append(p.order, "speed:"+nodeID)
	res, ok := p.speeds[nodeID]
	p.mu.Unlock()
	if !ok {
		return SpeedResult{}, errors.New("speed endpoint unreachable")
	}
	return res, nil
}

func TestSelectiveAndSequentialProbeModes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	openPort := ln.Addr().(*net.TCPAddr).Port

	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "节点A", Server: "127.0.0.1", Port: openPort, Password: "p", Enabled: true},
		{ID: "n2", Name: "节点B", Server: "127.0.0.1", Port: openPort, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2"}

	fp := &fullTestProber{
		fakeProber: &fakeProber{
			up:  map[string]bool{"n1": true, "n2": true},
			lat: map[string]int64{"n1": 42, "n2": 85},
		},
		speeds: map[string]SpeedResult{
			"n1": {BytesPerSec: 12_500_000, Mbps: 100.0, Bytes: 10 << 20, DurationMS: 800},
			"n2": {BytesPerSec: 5_000_000, Mbps: 40.0, Bytes: 5 << 20, DurationMS: 1000},
		},
	}
	mon := NewMonitor(cfg, fp, &fakeSwitcher{selected: map[string]string{}}, nil)
	ctx := context.Background()

	// 1. Real-only mode on n1 should ONLY populate LatencyMS (TCPPingMS & SpeedMbps remain 0).
	st, err := mon.ProbeNodeWithMode(ctx, "n1", ProbeModeReal)
	if err != nil || st.LatencyMS != 42 || st.TCPPingMS != 0 || st.SpeedMbps != 0 {
		t.Fatalf("real-only probe unexpected: st=%+v err=%v", st, err)
	}

	// 2. TCP-only mode on n1 should populate TCPPingMS without touching SpeedMbps.
	st, err = mon.ProbeNodeWithMode(ctx, "n1", ProbeModeTCP)
	if err != nil || st.TCPPingMS < 1 || st.SpeedMbps != 0 {
		t.Fatalf("tcp-only probe unexpected: st=%+v err=%v", st, err)
	}

	// 3. Speed-only mode on n1 should populate SpeedMbps=100.
	st, err = mon.ProbeNodeWithMode(ctx, "n1", ProbeModeSpeed)
	if err != nil || st.SpeedMbps != 100.0 || st.SpeedBPS != 12_500_000 {
		t.Fatalf("speed-only probe unexpected: st=%+v err=%v", st, err)
	}

	// 4. Sequential "all" mode across all nodes populates all 3 metrics for n1 and n2 in order.
	fp.mu.Lock()
	fp.order = nil
	fp.mu.Unlock()
	all := mon.ProbeAllWithMode(ctx, ProbeModeAll)
	if all["n2"].LatencyMS != 85 || all["n2"].TCPPingMS < 1 || all["n2"].SpeedMbps != 40.0 {
		t.Fatalf("sequential all probe missed metrics on n2: %+v", all["n2"])
	}
	fp.mu.Lock()
	gotOrder := append([]string(nil), fp.order...)
	fp.mu.Unlock()
	// n1's tcp & speed must occur strictly before n2's speed.
	if len(gotOrder) < 4 || gotOrder[0] != "tcp:127.0.0.1" || gotOrder[1] != "speed:n1" || gotOrder[3] != "speed:n2" {
		t.Fatalf("expected sequential order n1 then n2, got %v", gotOrder)
	}
	if p := mon.ProbeProgress(); p.Active {
		t.Fatalf("expected progress cleared after batch completion, got %+v", p)
	}
}

func TestManualCountryOverrideAndGroupBoundRoutingOrder(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-us", Name: "US"},
		{ID: "grp-jp", Name: "JP"},
	}
	cfg.Nodes = []config.Node{
		{ID: "n-us1", Name: "US-1", GroupID: "grp-us", CountryCode: "us", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n-us2", Name: "US-2", GroupID: "grp-us", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
		{ID: "n-jp1", Name: "JP-1", GroupID: "grp-jp", CountryCode: "JP", Server: "3.3.3.3", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = "grp-us"
	cfg.Endpoints[0].NodeIDs = nil
	cfg.Health.FailThreshold = 1
	cfg.Health.RecoverThreshold = 1
	cfg.Health.AutoRecover = true
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n-us1": true, "n-us2": true, "n-jp1": true},
		lat: map[string]int64{"n-us1": 30, "n-us2": 40, "n-jp1": 50},
	}
	switcher := &fakeSwitcher{selected: map[string]string{}}
	mon := NewMonitor(cfg, prober, switcher, nil)
	ctx := context.Background()

	// 1. Manual country code populates CountryFlag/CountryName/GeoSource="manual" immediately.
	stUS1 := mon.NodeStatuses()["n-us1"]
	if stUS1.CountryCode != "US" || stUS1.CountryFlag != "🇺🇸" || stUS1.CountryName != "美国" || stUS1.GeoSource != "manual" {
		t.Fatalf("unexpected manual geo status on n-us1: %+v", stUS1)
	}

	// 2. Group-bound endpoint routes to #1 node in grp-us (n-us1), and fails over to #2 (n-us2) on outage.
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-us1" {
		t.Fatalf("expected active n-us1, got %s", got)
	}
	prober.set("n-us1", false, 0)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-us2" {
		t.Fatalf("expected group failover to n-us2, got %s", got)
	}
	// Recover n-us1 -> auto-recovers to #1 in group.
	prober.set("n-us1", true, 25)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-us1" {
		t.Fatalf("expected group auto-recovery to n-us1, got %s", got)
	}

	// 3. Reordering nodes inside grp-us (n-us2 before n-us1) immediately aligns ActiveNodeID to n-us2!
	reordered := cfg.Clone()
	reordered.Nodes = []config.Node{reordered.Nodes[1], reordered.Nodes[0], reordered.Nodes[2]}
	mon.UpdateConfig(reordered)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-us2" {
		t.Fatalf("expected active node to follow new group order (n-us2), got %s", got)
	}

	// 4. Switching endpoint to grp-jp immediately aligns ActiveNodeID to n-jp1,
	// and clearing manual country code clears manual geo cleanly.
	switched := reordered.Clone()
	switched.Endpoints[0].GroupID = "grp-jp"
	switched.Nodes[1].CountryCode = "" // n-us1
	mon.UpdateConfig(switched)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-jp1" {
		t.Fatalf("expected active node after switching group to grp-jp -> n-jp1, got %s", got)
	}
	if stCleared := mon.NodeStatuses()["n-us1"]; stCleared.CountryCode != "" || stCleared.GeoSource != "" {
		t.Fatalf("expected cleared manual country on n-us1, got %+v", stCleared)
	}

	// 5. Deleting a group while preserving effective queue keeps manual pin aligned with sing-box!
	pinCfg := cfg.Clone()
	pinCfg.Nodes = append(pinCfg.Nodes, config.Node{ID: "n-us3", Name: "US-3", GroupID: "grp-us", Server: "4.4.4.4", Port: 443, Password: "p", Enabled: true})
	prober.set("n-us3", true, 35)
	mon.UpdateConfig(pinCfg)
	if err := mon.ManualSelect(ctx, "ep-default", "n-us3"); err != nil {
		t.Fatalf("ManualSelect n-us3 failed: %v", err)
	}
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n-us3" {
		t.Fatalf("expected pinned n-us3, got %s", got)
	}
	deletedGrp := pinCfg.Clone()
	deletedGrp.Groups = []config.NodeGroup{{ID: "grp-jp", Name: "JP"}}
	for i := range deletedGrp.Nodes {
		if deletedGrp.Nodes[i].GroupID == "grp-us" {
			deletedGrp.Nodes[i].GroupID = ""
		}
	}
	deletedGrp.Endpoints[0].GroupID = ""
	deletedGrp.Endpoints[0].NodeIDs = []string{"n-us1", "n-us2", "n-us3"}
	mon.UpdateConfig(deletedGrp)
	epSt := mon.EndpointStatuses()["ep-default"]
	if epSt.ActiveNodeID != "n-us3" || !epSt.ManualPinned {
		t.Fatalf("deleting group with identical effective queue must preserve manual pin n-us3, got %+v", epSt)
	}
}

type fakeNetworkChecker struct {
	mu             sync.RWMutex
	localOnline    bool
	localReason    string
	internetOnline bool
	internetReason string
	osPathCalls    []bool
	internetCalls  int
}

func (f *fakeNetworkChecker) HasLocalNetwork() (bool, string) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.localOnline {
		return true, NetReasonOnline
	}
	r := f.localReason
	if r == "" {
		r = NetReasonNoInterface
	}
	return false, r
}

func (f *fakeNetworkChecker) CheckInternetReachable(_ context.Context) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.internetCalls++
	if !f.localOnline {
		r := f.localReason
		if r == "" {
			r = NetReasonNoInterface
		}
		return false, r
	}
	if f.internetOnline {
		return true, NetReasonOnline
	}
	r := f.internetReason
	if r == "" {
		r = NetReasonNoInternet
	}
	return false, r
}

func (f *fakeNetworkChecker) SetOSPathOnline(online bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.osPathCalls = append(f.osPathCalls, online)
	f.localOnline = online
}

func (f *fakeNetworkChecker) setState(localOK, internetOK bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.localOnline = localOK
	f.internetOnline = internetOK
}

func TestHostOfflineAndSleepWakeSuppressAllDownAlerts(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "US-NTT-1", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "US-NTT-2", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].Name = "US-NTT"
	cfg.Endpoints[0].Port = 1666
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2"}
	cfg.Health.FailThreshold = 2
	cfg.Health.RecoverThreshold = 1

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true},
		lat: map[string]int64{"n1": 35, "n2": 45},
	}
	switcher := &fakeSwitcher{selected: map[string]string{"ep-default": "n1"}}
	disp := notify.NewDispatcher()
	disp.SetSuppressOS(true)
	nc := &fakeNetworkChecker{localOnline: true, internetOnline: true}

	mon := NewMonitor(cfg, prober, switcher, disp)
	mon.SetNetworkChecker(nc)
	ctx := context.Background()

	// Initial healthy state.
	mon.ProbeAll(ctx)
	if !mon.NetworkState().Online {
		t.Fatalf("expected initial host network online")
	}

	countCritical := func() int {
		n := 0
		for _, ev := range disp.Events(50) {
			if ev.Type == notify.TypeAllDown && ev.Severity == notify.SeverityCritical {
				n++
			}
		}
		return n
	}

	// 1. User turns off Wi-Fi (no local interface/route) -> MUST NOT trigger AllDown or critical popup.
	nc.setState(false, false)
	prober.set("n1", false, 0)
	prober.set("n2", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if ns := mon.NetworkState(); ns.Online || ns.Reason != NetReasonNoInterface {
		t.Fatalf("expected offline no_interface, got %+v", ns)
	}
	if mon.EndpointStatuses()["ep-default"].AllDown || countCritical() != 0 {
		t.Fatalf("Wi-Fi off must never trigger AllDown critical alert: ep=%+v crit=%d", mon.EndpointStatuses()["ep-default"], countCritical())
	}

	// 2. Wi-Fi connected to router/captive portal without internet -> MUST NOT trigger AllDown.
	nc.setState(true, false)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	mon.ProbeAllWithMode(ctx, ProbeModeReal)
	if ns := mon.NetworkState(); ns.Online || ns.Reason != NetReasonNoInternet {
		t.Fatalf("expected offline no_internet, got %+v", ns)
	}
	if mon.EndpointStatuses()["ep-default"].AllDown || countCritical() != 0 {
		t.Fatalf("host no-internet must never trigger AllDown critical alert: ep=%+v crit=%d", mon.EndpointStatuses()["ep-default"], countCritical())
	}

	// 3. Lid-close sleep + wake grace window suppresses transient failures even if internet check flips true early.
	nc.setState(true, true)
	mon.NotifySystemSleep()
	mon.ProbeAll(ctx)
	mon.NotifySystemWake(10 * time.Second)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if mon.EndpointStatuses()["ep-default"].AllDown || countCritical() != 0 {
		t.Fatalf("sleep/wake grace must suppress AllDown critical alert: ep=%+v crit=%d", mon.EndpointStatuses()["ep-default"], countCritical())
	}

	// First healthy probe clears wake grace and restores online immediately.
	prober.set("n1", true, 30)
	mon.ProbeAll(ctx)
	if ns := mon.NetworkState(); !ns.Online || ns.Reason != NetReasonOnline {
		t.Fatalf("expected online after healthy probe post-wake, got %+v", ns)
	}

	// 4. Genuine node outage while host internet IS reachable -> MUST trigger critical AllDown alert!
	prober.set("n1", false, 0)
	prober.set("n2", false, 0)
	mon.ProbeAll(ctx)
	mon.ProbeAll(ctx)
	if !mon.EndpointStatuses()["ep-default"].AllDown || countCritical() != 1 {
		t.Fatalf("real all-nodes outage while online must trigger 1 critical alert: ep=%+v crit=%d", mon.EndpointStatuses()["ep-default"], countCritical())
	}
}

func TestSystemNetworkCheckerDirectProbesAndCaptivePortalRejection(t *testing.T) {
	portalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://192.168.1.1/login", http.StatusFound)
	}))
	defer portalSrv.Close()

	ok204Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ok204Srv.Close()

	// Captive portal redirect alone must be treated as offline.
	nc := NewSystemNetworkChecker()
	nc.routeCheckFn = func() bool { return true }
	nc.probeTimeout = time.Second
	nc.internetChecks = []ConnectivityProbe{
		{URL: portalSrv.URL, ExpectStatus: http.StatusNoContent},
	}
	if ok, reason := nc.CheckInternetReachable(context.Background()); ok || reason != NetReasonNoInternet {
		t.Fatalf("expected captive portal redirect to be treated as offline, got ok=%v reason=%q", ok, reason)
	}

	// Valid 204 direct endpoint proves host internet reachability.
	nc.ResetCache()
	nc.internetChecks = []ConnectivityProbe{
		{URL: portalSrv.URL, ExpectStatus: http.StatusNoContent},
		{URL: ok204Srv.URL, ExpectStatus: http.StatusNoContent},
	}
	if ok, reason := nc.CheckInternetReachable(context.Background()); !ok || reason != NetReasonOnline {
		t.Fatalf("expected valid 204 endpoint to report online, got ok=%v reason=%q", ok, reason)
	}

	// OS path monitor reporting offline immediately short-circuits without network requests.
	nc.SetOSPathOnline(false)
	if ok, reason := nc.HasLocalNetwork(); ok || reason != NetReasonNoInterface {
		t.Fatalf("expected OS path offline -> no_interface, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := nc.CheckInternetReachable(context.Background()); ok || reason != NetReasonNoInterface {
		t.Fatalf("expected OS path offline to short-circuit internet check, got ok=%v reason=%q", ok, reason)
	}
}

func TestGroupFastestStrategyAndHysteresis(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-fast", Name: "极速组", Strategy: config.GroupStrategyFastest},
	}
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Node-1", GroupID: "grp-fast", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Node-2", GroupID: "grp-fast", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
		{ID: "n3", Name: "Node-3", GroupID: "grp-fast", Server: "3.3.3.3", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = "grp-fast"
	cfg.Health.FailThreshold = 1
	cfg.Health.RecoverThreshold = 1
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true, "n3": true},
		lat: map[string]int64{"n1": 120, "n2": 45, "n3": 80},
	}
	switcher := &fakeSwitcher{selected: map[string]string{}}
	disp := notify.NewDispatcher()
	disp.SetSuppressOS(true)
	mon := NewMonitor(cfg, prober, switcher, disp)
	ctx := context.Background()

	// 1. First probe: n2 (45ms) is much faster than initial n1 (120ms, diff 75ms >= 30ms) -> auto-switch to n2!
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("expected fastest node n2 (45ms) to be active, got %s", got)
	}
	if switcher.selected["ep-default"] != "n2" {
		t.Fatalf("expected switcher to select n2, got %q", switcher.selected["ep-default"])
	}

	// 2. Hysteresis check: n3 becomes slightly faster (30ms vs n2 45ms, diff 15ms < 30ms) -> MUST NOT flap!
	prober.set("n3", true, 30)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("hysteresis violated: switched on 15ms diff, got %s", got)
	}

	// 3. Single transient spike on n3 (10ms after 80ms & 30ms -> smoothed median 30ms) must NOT cause hasty flap,
	//    but a second confirmed low reading (10ms -> smoothed median 10ms) immediately switches to n3!
	prober.set("n3", true, 10)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("single spike should be smoothed out by median window, got %s", got)
	}
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n3" {
		t.Fatalf("expected switch to n3 after confirmed 10ms vs 45ms, got %s", got)
	}

	// 4. Manual pin to n1 stays pinned even though n3 is much faster.
	if err := mon.ManualSelect(ctx, "ep-default", "n1"); err != nil {
		t.Fatalf("ManualSelect n1 failed: %v", err)
	}
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("manual pin violated in fastest mode: expected n1, got %s", got)
	}

	// 5. Pinned n1 goes down -> immediately fails over to the fastest healthy node (n3, 10ms), not n2!
	prober.set("n1", false, 0)
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n3" {
		t.Fatalf("expected failover to fastest healthy n3, got %s", got)
	}
}

func TestProbeNodesWithModeSubset(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-a", Name: "展开组"},
		{ID: "grp-b", Name: "折叠组"},
	}
	cfg.Nodes = []config.Node{
		{ID: "n-a1", Name: "A-1", GroupID: "grp-a", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n-b1", Name: "B-1", GroupID: "grp-b", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = "grp-a"
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n-a1": true, "n-b1": true},
		lat: map[string]int64{"n-a1": 35, "n-b1": 60},
	}
	mon := NewMonitor(cfg, prober, &fakeSwitcher{selected: map[string]string{}}, nil)
	ctx := context.Background()

	// Probe only expanded group's node n-a1: n-b1 must stay StatusUnknown with 0 latency.
	st := mon.ProbeNodesWithMode(ctx, []string{"n-a1"}, ProbeModeReal)
	if st["n-a1"].Status != StatusHealthy || st["n-a1"].LatencyMS != 35 {
		t.Fatalf("expected n-a1 probed healthy 35ms, got %+v", st["n-a1"])
	}
	if st["n-b1"].Status != StatusUnknown || st["n-b1"].LatencyMS != 0 {
		t.Fatalf("collapsed group node n-b1 must not be probed, got %+v", st["n-b1"])
	}
}

func TestFastestSwitchEmitsFastestEventTypeAndStableLatency(t *testing.T) {
	if got := stableLatencyValue([]int64{45, 220, 48}); got != 48 {
		t.Fatalf("expected median 48 rejecting 220ms spike, got %d", got)
	}
	if got := stableLatencyValue([]int64{40, 44}); got != 42 {
		t.Fatalf("expected rounded mean 42 for 2 samples, got %d", got)
	}

	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-fast", Name: "极速组", Strategy: config.GroupStrategyFastest},
	}
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Node-1", GroupID: "grp-fast", Server: "1.1.1.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Node-2", GroupID: "grp-fast", Server: "2.2.2.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = "grp-fast"
	cfg.Health.FailThreshold = 1
	cfg.Health.RecoverThreshold = 1
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true},
		lat: map[string]int64{"n1": 140, "n2": 40},
	}
	switcher := &fakeSwitcher{selected: map[string]string{}}
	disp := notify.NewDispatcher()
	disp.SetSuppressOS(true)
	mon := NewMonitor(cfg, prober, switcher, disp)
	mon.ProbeAll(context.Background())

	evs := disp.Events(10)
	foundFastest := false
	for _, ev := range evs {
		if ev.Type == notify.TypeFastestSwitch {
			foundFastest = true
			break
		}
	}
	if !foundFastest {
		t.Fatalf("expected fastest_switch event type, got events: %+v", evs)
	}

	// Verify jitter computation across multiple samples.
	prober.set("n1", true, 240)
	mon.ProbeAll(context.Background())
	st := mon.NodeStatuses()["n1"]
	if st.LatencyJitterMS <= 0 || st.SmoothedLatencyMS <= 0 {
		t.Fatalf("expected non-zero jitter and smoothed latency after varying samples, got %+v", st)
	}
}

func TestMonitorManualProbeIsolationPassiveLivenessAndConfigGen(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Primary", Server: "198.51.100.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Backup", Server: "198.51.100.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = ""
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2"}
	cfg.Health.FailThreshold = 2
	cfg.Health.RecoverThreshold = 2
	cfg.Health.AutoRecover = true
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n1": true, "n2": true},
		lat: map[string]int64{"n1": 40, "n2": 60},
	}
	switcher := &fakeSwitcher{selected: map[string]string{}}
	mon := NewMonitor(cfg, prober, switcher, nil)
	ctx := context.Background()

	// Seed healthy state on n1 and n2.
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("expected active n1, got %s", got)
	}

	// 1. Manual probe failures must NOT increment production failover counter or switch away from n1!
	prober.set("n1", false, 0)
	for i := 0; i < 4; i++ {
		if _, err := mon.ProbeNodeManual(ctx, "n1", ProbeModeReal); err == nil {
			t.Fatal("expected ProbeNodeManual to return probe error for down node")
		}
	}
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("manual probe should not trigger production failover, active=%s", got)
	}
	if st := mon.NodeStatuses()["n1"]; st.ConsecutiveFails != 0 {
		t.Fatalf("manual probe should not bump production ConsecutiveFails, got %d", st.ConsecutiveFails)
	}

	// 2. Passive real-traffic liveness grants +2 grace to the active node carrying real downloads.
	var liveDownload bool = true
	mon.SetPassiveLiveness(func() uint64 { return 7 }, func(nodeID string, coreGen uint64, _ time.Duration) bool {
		return nodeID == "n1" && coreGen == 7 && liveDownload
	})
	// FailThreshold=2, with passive liveness effective threshold = 4 on background probes: 2 failures keep n1 degraded & active!
	mon.probeAllBackground(ctx)
	mon.probeAllBackground(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n1" {
		t.Fatalf("passive liveness should protect active n1 on 2 transient failures, active=%s", got)
	}
	// Once real traffic stops and failures continue, failover triggers cleanly to n2.
	liveDownload = false
	mon.probeAllBackground(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("expected failover to n2 after traffic stopped and threshold exceeded, active=%s", got)
	}

	// 2b. Manual probe SUCCESS on Down node n1 must NOT reset production failover counters or promote it to Healthy (M14)!
	prober.set("n1", true, 35)
	for i := 0; i < 3; i++ {
		stMan, err := mon.ProbeNodeManual(ctx, "n1", ProbeModeReal)
		if err != nil || stMan.LatencyMS != 35 {
			t.Fatalf("ProbeNodeManual expected 35ms display update, got st=%+v err=%v", stMan, err)
		}
	}
	if st := mon.NodeStatuses()["n1"]; st.Status != StatusDown || st.ConsecutiveOK != 0 {
		t.Fatalf("manual probe success must not mutate production Status/ConsecutiveOK on Down node, got %+v", st)
	}

	// 3. Unrelated UpdateConfig (e.g. changing DNS) must NOT bump topoGen or reset active selection!
	topoBefore := mon.topoGen
	cfgCopy := cfg.Clone()
	cfgCopy.DNS.CacheCapacity = 16384
	mon.UpdateConfig(cfgCopy)
	if mon.topoGen != topoBefore {
		t.Fatalf("unrelated config update bumped topoGen (%d -> %d)", topoBefore, mon.topoGen)
	}

	// 4. Editing a node's server address must reset its stale health counters & status.
	cfgEdit := cfgCopy.Clone()
	cfgEdit.Nodes[0].Server = "198.51.100.99"
	mon.UpdateConfig(cfgEdit)
	if st := mon.NodeStatuses()["n1"]; st.Status != StatusUnknown || st.ConsecutiveFails != 0 || st.LatencyMS != 0 {
		t.Fatalf("expected n1 health state reset after Server edit, got %+v", st)
	}
}

func TestMonitorAutoRecoverBackgroundCooldownPreventsFlapping(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "Primary", Server: "198.51.100.1", Port: 443, Password: "p", Enabled: true},
		{ID: "n2", Name: "Backup", Server: "198.51.100.2", Port: 443, Password: "p", Enabled: true},
	}
	cfg.Endpoints[0].GroupID = ""
	cfg.Endpoints[0].NodeIDs = []string{"n1", "n2"}
	cfg.Health.FailThreshold = 1
	cfg.Health.RecoverThreshold = 1
	cfg.Health.AutoRecover = true
	cfg.Normalize()

	prober := &fakeProber{
		up:  map[string]bool{"n1": false, "n2": true},
		lat: map[string]int64{"n1": 40, "n2": 60},
	}
	switcher := &fakeSwitcher{selected: map[string]string{}}
	mon := NewMonitor(cfg, prober, switcher, nil)
	ctx := context.Background()

	// Failover from n1 -> n2.
	mon.ProbeAll(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("expected failover to n2, got %s", got)
	}

	// Immediately mark n1 healthy again and run a background evaluation: cooldown (90s) must prevent flapping back right away.
	prober.set("n1", true, 40)
	mon.probeAllBackground(ctx)
	if got := mon.EndpointStatuses()["ep-default"].ActiveNodeID; got != "n2" {
		t.Fatalf("background auto-recover should honor cooldown and avoid rapid flapping, active=%s", got)
	}
}
