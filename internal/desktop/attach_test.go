package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

func TestDispatchAttachedAlertFollowsAlertSettings(t *testing.T) {
	critical := notify.Event{Severity: notify.SeverityCritical, Type: notify.TypeAllDown, Title: "t", Message: "m"}
	failover := notify.Event{Severity: notify.SeverityWarning, Type: notify.TypeFailover, Title: "t", Message: "m"}
	other := notify.Event{Severity: notify.SeverityWarning, Type: notify.TypeSystem, Title: "t", Message: "m"}
	cases := []struct {
		name          string
		ev            notify.Event
		cfg           config.AlertConfig
		notifications int
		popups        int
	}{
		{"critical, both on", critical, config.AlertConfig{DesktopNotify: true, CriticalPopup: true}, 1, 1},
		{"critical, notifications off", critical, config.AlertConfig{DesktopNotify: false, CriticalPopup: true}, 0, 1},
		{"critical, popup off", critical, config.AlertConfig{DesktopNotify: true, CriticalPopup: false}, 1, 0},
		{"critical, both off", critical, config.AlertConfig{}, 0, 0},
		{"failover, notifications on", failover, config.AlertConfig{DesktopNotify: true}, 1, 0},
		{"failover, notifications off", failover, config.AlertConfig{CriticalPopup: true}, 0, 0},
		{"other warning", other, config.AlertConfig{DesktopNotify: true, CriticalPopup: true}, 0, 0},
	}
	for _, tc := range cases {
		notes, popups := 0, 0
		dispatchAttachedAlert(tc.ev, tc.cfg,
			func(string, string) { popups++ },
			func(string, string, bool) { notes++ })
		if notes != tc.notifications || popups != tc.popups {
			t.Errorf("%s: notifications=%d popups=%d, want %d/%d", tc.name, notes, popups, tc.notifications, tc.popups)
		}
	}
}

// The attached desktop applies the alert settings carried by the daemon's latest status
// snapshot: a critical alert sent while the user has switched both off shows nothing.
func TestWatchAttachedDaemonUsesLiveAlertSettings(t *testing.T) {
	status := func(notifyOn, popupOn bool) string {
		b, _ := json.Marshal(app.StatusSnapshot{AlertConfig: config.AlertConfig{DesktopNotify: notifyOn, CriticalPopup: popupOn}})
		return string(b)
	}
	alert := func(title string) string {
		b, _ := json.Marshal(notify.Event{Severity: notify.SeverityCritical, Type: notify.TypeAllDown, Title: title, Message: "m"})
		return string(b)
	}
	var served atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/events" || served.Swap(true) {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range [][2]string{
			{"status", status(false, false)},
			{"alert", alert("while-off")},
			{"status", status(true, true)},
			{"alert", alert("while-on")},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev[0], ev[1])
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var notes, popups []string
	done := make(chan struct{})
	var doneOnce sync.Once
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		watchAttachedDaemon(ctx, nil, server.URL, "", "", nil,
			func(title, _ string) {
				mu.Lock()
				popups = append(popups, title)
				mu.Unlock()
				if title == "while-on" {
					doneOnce.Do(func() { close(done) })
				}
			},
			func(title, _ string, _ bool) {
				mu.Lock()
				notes = append(notes, title)
				mu.Unlock()
			},
			nil)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("critical alert was never shown")
	}
	cancel()
	<-finished
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 1 || notes[0] != "while-on" || len(popups) != 1 || popups[0] != "while-on" {
		t.Fatalf("notifications=%v popups=%v, want only the alert sent while enabled", notes, popups)
	}
}

// closedURL returns an http URL on a loopback port nobody listens on.
func closedURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL
	srv.Close()
	return u
}

// A restarted daemon listening on a new port (with a new desktop key) is found again: the event
// stream asks the resolver before every reconnect. While nothing can be resolved it keeps the
// last known target instead of switching to some default address.
func TestWatchAttachedDaemonReconnectsToReResolvedAddress(t *testing.T) {
	const liveKey = "live-desktop-key-placeholder-000000"
	var gotKey atomic.Value
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if k := r.Header.Get("X-HS-PRX-Desktop-Key"); k != "" {
			gotKey.Store(k)
		} else if c, err := r.Cookie("hs_prx_desktop"); err == nil {
			gotKey.Store(c.Value)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(notify.Event{Severity: notify.SeverityCritical, Type: notify.TypeAllDown, Title: "from-live", Message: "m"})
		fmt.Fprintf(w, "event: alert\ndata: %s\n\n", b)
	}))
	defer live.Close()

	stale := closedURL(t)
	var resolves atomic.Int32
	resolve := func() (string, string) {
		// First lookup: the restarted daemon has not written its runtime files yet.
		if resolves.Add(1) == 1 {
			return "", ""
		}
		return live.URL, liveKey
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan string, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		watchAttachedDaemon(ctx, NewAttachTarget(resolve, stale, "stale-desktop-key"), stale, "", "stale-desktop-key", nil,
			func(title, _ string) {
				select {
				case got <- title:
				default:
				}
			}, nil, nil)
	}()
	select {
	case title := <-got:
		if title != "from-live" {
			t.Fatalf("unexpected alert %q", title)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("watcher never reconnected to the re-resolved address")
	}
	cancel()
	<-finished
	if k, _ := gotKey.Load().(string); k != liveKey {
		t.Fatalf("reconnect used desktop key %q, want the re-read one", k)
	}
	if resolves.Load() < 2 {
		t.Fatalf("resolver asked %d times, want once per connection attempt", resolves.Load())
	}
}

func TestResolveAttachTargetKeepsLastKnownValues(t *testing.T) {
	const prevURL, prevKey = "http://127.0.0.1:42222", "prev-desktop-key"
	cases := []struct {
		name             string
		resolve          func() (string, string)
		wantURL, wantKey string
	}{
		{"no resolver", nil, prevURL, prevKey},
		{"nothing readable", func() (string, string) { return "", "" }, prevURL, prevKey},
		{"key only", func() (string, string) { return "", "new-key" }, prevURL, prevKey},
		{"address only", func() (string, string) { return "http://127.0.0.1:43333", "" }, "http://127.0.0.1:43333", prevKey},
		{"both", func() (string, string) { return "http://127.0.0.1:43333", "new-key" }, "http://127.0.0.1:43333", "new-key"},
	}
	for _, tc := range cases {
		u, k := resolveAttachTarget(tc.resolve, prevURL, prevKey)
		if u != tc.wantURL || k != tc.wantKey {
			t.Errorf("%s: got %q %q, want %q %q", tc.name, u, k, tc.wantURL, tc.wantKey)
		}
	}
}

// The tray's management requests follow the daemon too, and once a new address was found it is
// kept while the runtime files are briefly unreadable (never the attach-time or a default one).
func TestTrayRequestsFollowAttachTarget(t *testing.T) {
	const liveKey = "live-desktop-key-placeholder-222222"
	var hits atomic.Int32
	var gotKey atomic.Value
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotKey.Store(r.Header.Get("X-HS-PRX-Desktop-Key"))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer live.Close()
	stale := closedURL(t)

	readable := atomic.Bool{}
	readable.Store(true)
	target := NewAttachTarget(func() (string, string) {
		if !readable.Load() {
			return "", ""
		}
		return live.URL, liveKey
	}, stale, "stale-key")
	opts := Options{APIURL: stale, DesktopKey: "stale-key", AttachTarget: target}

	if err := opts.daemonAPIDo(http.MethodPost, "/api/nodes/probe", map[string]string{}, nil); err != nil {
		t.Fatalf("probe did not reach the re-resolved daemon: %v", err)
	}
	if k, _ := gotKey.Load().(string); k != liveKey {
		t.Fatalf("desktop key sent = %q, want the re-read one", k)
	}
	readable.Store(false)
	if err := opts.daemonAPIDo(http.MethodGet, "/api/desktop", nil, nil); err != nil {
		t.Fatalf("unreadable runtime files must keep the last known address: %v", err)
	}
	if u, k := target.Current(); u != live.URL || k != liveKey {
		t.Fatalf("last known target lost: %q %q", u, k)
	}
	if hits.Load() != 2 {
		t.Fatalf("live daemon got %d requests, want 2", hits.Load())
	}

	// Not attached (no target): the given address is used unchanged.
	if err := (Options{APIURL: stale}).daemonAPIDo(http.MethodGet, "/api/desktop", nil, nil); err == nil {
		t.Fatal("without an attach target the stale address must be used")
	}
}

// The user switches notifications off and an alert follows before the status snapshot of that
// change: the settings sent along with the alert decide, not the older snapshot.
func TestWatchAttachedDaemonPrefersSettingsSentWithAlert(t *testing.T) {
	status, _ := json.Marshal(app.StatusSnapshot{AlertConfig: config.AlertConfig{DesktopNotify: true, CriticalPopup: true}})
	alertWith := func(title string, notifyOn, popupOn bool) string {
		b, _ := json.Marshal(struct {
			notify.Event
			AlertConfig config.AlertConfig `json:"alert_config"`
		}{
			notify.Event{Severity: notify.SeverityCritical, Type: notify.TypeAllDown, Title: title, Message: "m"},
			config.AlertConfig{DesktopNotify: notifyOn, CriticalPopup: popupOn},
		})
		return string(b)
	}
	var served atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if served.Swap(true) {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: status\ndata: %s\n\n", status)
		fmt.Fprintf(w, "event: alert\ndata: %s\n\n", alertWith("switched-off", false, false))
		fmt.Fprintf(w, "event: alert\ndata: %s\n\n", alertWith("popup-only", false, true))
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var notes, popups []string
	done := make(chan struct{})
	var once sync.Once
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		watchAttachedDaemon(ctx, nil, server.URL, "", "", nil,
			func(title, _ string) {
				mu.Lock()
				popups = append(popups, title)
				mu.Unlock()
				if title == "popup-only" {
					once.Do(func() { close(done) })
				}
			},
			func(title, _ string, _ bool) {
				mu.Lock()
				notes = append(notes, title)
				mu.Unlock()
			}, nil)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the popup-only alert was never shown")
	}
	cancel()
	<-finished
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 0 || len(popups) != 1 || popups[0] != "popup-only" {
		t.Fatalf("notifications=%v popups=%v; the settings sent with each alert must decide", notes, popups)
	}
}
