package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

// newGuardAPIServer serves the API for cfg from isolated temporary directories (engine not
// started, so no core) and returns the server together with the store backing it.
func newGuardAPIServer(t *testing.T, cfg config.Config) (*Server, *config.Store) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(dir, "no-bundled"))
	paths := config.PathsFromDirs(filepath.Join(dir, "cfg"), filepath.Join(dir, "data"))
	store := config.NewStore(paths)
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	engine, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	engine.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = engine.Shutdown() })
	return NewServer(engine, nil), store
}

func sendGuardJSON(server *Server, method, route, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost"+route, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, req)
	return rec
}

func guardConfigWithNode() config.Config {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{{ID: "node-a", Name: "A", Server: "node.example.com", Port: 443, Password: "placeholder-node-pass", Enabled: true}}
	cfg.Endpoints[0].NodeIDs = []string{"node-a"}
	return cfg
}

func TestPutConfigRejectsEmptyOrNonObjectBody(t *testing.T) {
	server, store := newGuardAPIServer(t, guardConfigWithNode())
	for _, body := range []string{"null", "{}", " { } ", "[]", `"x"`, "1"} {
		rec := sendGuardJSON(server, http.MethodPut, "/api/config", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q: HTTP %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
		saved, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Nodes) != 1 || len(saved.Endpoints) != 1 || !slices.Equal(saved.EffectiveEndpointNodeIDs(saved.Endpoints[0]), []string{"node-a"}) {
			t.Fatalf("body %q changed the configuration: nodes=%d endpoints=%d", body, len(saved.Nodes), len(saved.Endpoints))
		}
	}

	// A real (redacted) configuration read back from the API is still accepted.
	get := sendGuardJSON(server, http.MethodGet, "/api/config", "")
	if get.Code != http.StatusOK {
		t.Fatalf("GET /api/config: HTTP %d", get.Code)
	}
	var cur config.Config
	if err := json.Unmarshal(get.Body.Bytes(), &cur); err != nil {
		t.Fatal(err)
	}
	cur.Routing.Mode = config.RouteWhitelist
	payload, _ := json.Marshal(cur)
	if rec := sendGuardJSON(server, http.MethodPut, "/api/config", string(payload)); rec.Code != http.StatusOK {
		t.Fatalf("full config PUT: HTTP %d (%s)", rec.Code, rec.Body.String())
	}
	saved, _ := store.Load()
	if saved.Routing.Mode != config.RouteWhitelist || len(saved.Nodes) != 1 || saved.Nodes[0].Password != "placeholder-node-pass" {
		t.Fatalf("valid PUT not applied correctly: mode=%q nodes=%d", saved.Routing.Mode, len(saved.Nodes))
	}
}

func groupBindingConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{{ID: "grp-a", Name: "A"}, {ID: "grp-b", Name: "B"}}
	cfg.Endpoints[0].GroupID = "grp-b"
	plain := cfg.Endpoints[0]
	plain.ID, plain.Name, plain.Port, plain.GroupID = "ep-plain", "Plain", cfg.Endpoints[0].Port+1, ""
	cfg.Endpoints = append(cfg.Endpoints, plain)
	return cfg
}

const guardImportURI = "anytls://placeholder-node-pass@node.example.com:443/?sni=node.example.com#Imported"

func TestNodeAddAndImportRejectGroupThatContradictsBoundPort(t *testing.T) {
	server, store := newGuardAPIServer(t, groupBindingConfig())
	cases := []struct{ route, body string }{
		{"/api/nodes", `{"id":"node-x","name":"X","server":"node.example.com","port":443,"password":"placeholder-node-pass","group_id":"grp-a","bind_endpoint_id":"ep-default"}`},
		{"/api/nodes/import", `{"input":"` + guardImportURI + `","group_id":"grp-a","bind_endpoint_id":"ep-default"}`},
	}
	for _, tc := range cases {
		rec := sendGuardJSON(server, http.MethodPost, tc.route, tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "跟随分组") {
			t.Fatalf("%s: HTTP %d %s, want 400 with an explanation", tc.route, rec.Code, rec.Body.String())
		}
		if saved, _ := store.Load(); len(saved.Nodes) != 0 {
			t.Fatalf("%s: rejected request still saved %d node(s)", tc.route, len(saved.Nodes))
		}
	}
}

func TestNodeAddAndImportBindCompatibleGroups(t *testing.T) {
	server, store := newGuardAPIServer(t, groupBindingConfig())
	ok := []struct{ route, body string }{
		// Same group as the port: the node reaches the port through the group.
		{"/api/nodes", `{"id":"node-same","name":"S","server":"node.example.com","port":443,"password":"placeholder-node-pass","group_id":"grp-b","bind_endpoint_id":"ep-default"}`},
		// No group: the node joins the port's group.
		{"/api/nodes", `{"id":"node-none","name":"N","server":"node.example.com","port":443,"password":"placeholder-node-pass","bind_endpoint_id":"ep-default"}`},
		// Any group on a port that lists nodes directly: the node is queued on the port.
		{"/api/nodes", `{"id":"node-plain","name":"P","server":"node.example.com","port":443,"password":"placeholder-node-pass","group_id":"grp-a","bind_endpoint_id":"ep-plain"}`},
		{"/api/nodes/import", `{"input":"` + guardImportURI + `","group_id":"grp-b","bind_endpoint_id":"ep-default"}`},
	}
	for _, tc := range ok {
		if rec := sendGuardJSON(server, http.MethodPost, tc.route, tc.body); rec.Code != http.StatusCreated {
			t.Fatalf("%s %s: HTTP %d %s", tc.route, tc.body, rec.Code, rec.Body.String())
		}
	}
	saved, _ := store.Load()
	ep, _ := saved.FindEndpoint("ep-default")
	routed := saved.EffectiveEndpointNodeIDs(ep)
	for _, id := range []string{"node-same", "node-none"} {
		if !slices.Contains(routed, id) {
			t.Fatalf("port ep-default does not route %s: %v", id, routed)
		}
	}
	if len(routed) != 3 {
		t.Fatalf("port ep-default should route 3 nodes (two added, one imported), got %v", routed)
	}
	plain, _ := saved.FindEndpoint("ep-plain")
	if !slices.Contains(saved.EffectiveEndpointNodeIDs(plain), "node-plain") {
		t.Fatalf("plain port does not route node-plain: %v", plain.NodeIDs)
	}
}

func TestUpdateGroupEmptyListClearsMembersButNullKeepsThem(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{{ID: "grp-a", Name: "A"}}
	cfg.Nodes = []config.Node{{ID: "node-a", Name: "A", GroupID: "grp-a", Server: "node.example.com", Port: 443, Password: "placeholder-node-pass", Enabled: true}}
	server, store := newGuardAPIServer(t, cfg)

	if rec := sendGuardJSON(server, http.MethodPut, "/api/groups/grp-a", `{"node_ids":null}`); rec.Code != http.StatusOK {
		t.Fatalf("null node_ids: HTTP %d %s", rec.Code, rec.Body.String())
	}
	if saved, _ := store.Load(); len(saved.GroupNodeIDs("grp-a")) != 1 {
		t.Fatal("null node_ids must leave the members unchanged")
	}
	if rec := sendGuardJSON(server, http.MethodPut, "/api/groups/grp-a", `{"node_ids":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("empty node_ids: HTTP %d %s", rec.Code, rec.Body.String())
	}
	saved, _ := store.Load()
	if members := saved.GroupNodeIDs("grp-a"); len(members) != 0 {
		t.Fatalf("[] must clear the group, members=%v", members)
	}
	if len(saved.Nodes) != 1 {
		t.Fatal("clearing a group must not delete its nodes")
	}
}

// Alerts on the event stream carry the desktop switches in force when they are sent, so an
// attached desktop never decides from an older status snapshot. The webhook URL is not included.
func TestEventStreamAlertCarriesCurrentAlertSwitches(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Alerts = config.AlertConfig{DesktopNotify: true, CriticalPopup: true, WebhookURL: "https://hooks.example.com/placeholder-token"}
	server, _ := newGuardAPIServer(t, cfg)
	ts := httptest.NewServer(server.http.Handler)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/events?stream=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("event stream: HTTP %d", resp.StatusCode)
	}
	alerts := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		isAlert := false
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "event: alert":
				isAlert = true
			case isAlert && strings.HasPrefix(line, "data: "):
				alerts <- strings.TrimPrefix(line, "data: ")
				return
			case line == "":
				isAlert = false
			}
		}
	}()
	// The user switches system notifications off while the stream is open.
	if _, err := server.engine.UpdateConfig(context.Background(), func(c *config.Config) error {
		c.Alerts.DesktopNotify = false
		return nil
	}, false); err != nil {
		t.Fatal(err)
	}
	// Give the stream a moment to subscribe, then emit (OS notifications are suppressed).
	deadline := time.Now().Add(5 * time.Second)
	var payload string
	for payload == "" && time.Now().Before(deadline) {
		server.engine.Notifier().Emit(notify.Event{Type: notify.TypeAllDown, Severity: notify.SeverityCritical, Title: "t", Message: "m"}, server.engine.Config().Alerts)
		select {
		case payload = <-alerts:
		case <-time.After(100 * time.Millisecond):
		}
	}
	if payload == "" {
		t.Fatal("no alert received on the event stream")
	}
	var got struct {
		Title       string         `json:"title"`
		Muted       bool           `json:"muted"`
		AlertConfig map[string]any `json:"alert_config"`
	}
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "t" || got.AlertConfig["desktop_notify"] != false || got.AlertConfig["critical_popup"] != true {
		t.Fatalf("alert payload %s does not carry the current switches", payload)
	}
	if strings.Contains(payload, "hooks.example.com") || len(got.AlertConfig) != 3 {
		t.Fatalf("alert payload must carry only desktop switches and notify_events (never webhook_url): %s", payload)
	}
	if _, ok := got.AlertConfig["notify_events"]; !ok {
		t.Fatalf("alert payload missing notify_events: %s", payload)
	}
	if got.Muted {
		t.Fatalf("expected all_down not muted by default, got %s", payload)
	}
}

func TestPutAlertsPartialNotifyEventsAndMutedSSE(t *testing.T) {
	server, _ := newGuardAPIServer(t, guardConfigWithNode())
	ts := httptest.NewServer(server.http.Handler)
	defer ts.Close()

	// Partially disable fastest_switch while preserving webhook_url and other switches.
	reqBody := `{"webhook_url":"https://hooks.example.com/a","notify_events":{"fastest_switch":false}}`
	req, err := http.NewRequest(http.MethodPut, ts.URL+"/api/alerts", strings.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-HS-PRX-Desktop-Key", server.DesktopKey())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/alerts status=%d", resp.StatusCode)
	}
	var saved config.AlertConfig
	if err := json.NewDecoder(resp.Body).Decode(&saved); err != nil {
		t.Fatal(err)
	}
	if saved.IsEventEnabled(notify.TypeFastestSwitch) {
		t.Fatal("expected fastest_switch to be disabled")
	}
	if !saved.IsEventEnabled(notify.TypeFailover) || !saved.IsEventEnabled(notify.TypeAllDown) {
		t.Fatalf("other notify_events should remain enabled: %+v", saved.NotifyEvents)
	}
	if saved.WebhookURL != "https://hooks.example.com/a" {
		t.Fatalf("unexpected webhook_url: %q", saved.WebhookURL)
	}

	// Second partial update toggling only dns_switch must keep fastest_switch=false and webhook_url intact.
	req2, err := http.NewRequest(http.MethodPut, ts.URL+"/api/alerts", strings.NewReader(`{"notify_events":{"dns_switch":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-HS-PRX-Desktop-Key", server.DesktopKey())
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second PUT /api/alerts status=%d", resp2.StatusCode)
	}
	var saved2 config.AlertConfig
	if err := json.NewDecoder(resp2.Body).Decode(&saved2); err != nil {
		t.Fatal(err)
	}
	if saved2.IsEventEnabled(notify.TypeFastestSwitch) || saved2.IsEventEnabled(notify.TypeDNSSwitch) {
		t.Fatalf("expected both fastest_switch and dns_switch disabled: %+v", saved2.NotifyEvents)
	}
	if saved2.WebhookURL != "https://hooks.example.com/a" {
		t.Fatalf("webhook_url was overwritten by partial PUT: %q", saved2.WebhookURL)
	}

	// External Web request (no desktop key, no bearer token) must NOT be able to mute host notify_events.
	extReq, err := http.NewRequest(http.MethodPut, ts.URL+"/api/alerts", strings.NewReader(`{"desktop_notify":false,"critical_popup":false,"notify_events":{"all_down":false},"webhook_url":"https://hooks.example.com/web"}`))
	if err != nil {
		t.Fatal(err)
	}
	extReq.Header.Set("Content-Type", "application/json")
	extResp, err := http.DefaultClient.Do(extReq)
	if err != nil {
		t.Fatal(err)
	}
	defer extResp.Body.Close()
	if extResp.StatusCode != http.StatusOK {
		t.Fatalf("external PUT /api/alerts status=%d", extResp.StatusCode)
	}
	var savedExt config.AlertConfig
	if err := json.NewDecoder(extResp.Body).Decode(&savedExt); err != nil {
		t.Fatal(err)
	}
	if !savedExt.DesktopNotify || !savedExt.CriticalPopup || !savedExt.IsEventEnabled(notify.TypeAllDown) {
		t.Fatalf("external Web must not mutate host notification switches or notify_events: %+v", savedExt)
	}
	if savedExt.WebhookURL != "https://hooks.example.com/web" {
		t.Fatalf("external Web should still be able to update webhook_url, got %q", savedExt.WebhookURL)
	}
}
