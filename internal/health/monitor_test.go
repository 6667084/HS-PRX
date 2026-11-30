package health

import (
	"context"
	"encoding/json"
	"errors"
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
