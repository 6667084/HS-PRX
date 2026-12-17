package api

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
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
	req.Header.Set(desktopHeaderName, server.DesktopKey())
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
	sseReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/events?stream=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set(desktopHeaderName, server.DesktopKey())
	resp, err := http.DefaultClient.Do(sseReq)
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
	// Allow unauthenticated loopback Web request here to test the non-desktop filter across platforms.
	server.requireLocalAuth = false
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

func TestPatchEndpointsRevisionConflictDNSHostsAndIncrementalSSE(t *testing.T) {
	cfg := guardConfigWithNode()
	cfg.Routing.Whitelist = []string{"domain:keep.cn"}
	cfg.DNS.DirectDNS = "https://223.5.5.5/dns-query"
	cfg.DNS.Hosts = []config.HostEntry{{Domain: "svc.internal.example", Addresses: []string{"10.0.0.5"}, Enabled: true}}
	cfg.Health.IntervalSec = 25
	cfg.Updates.GitHubMirror = "https://mirror.example.com/"
	server, store := newGuardAPIServer(t, cfg)

	// 1. PATCH /api/routing changing only mode must preserve whitelist rules.
	rec := sendGuardJSON(server, http.MethodPatch, "/api/routing", `{"mode":"whitelist"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/routing status=%d body=%s", rec.Code, rec.Body.String())
	}
	rev1 := rec.Header().Get("X-Config-Revision")
	if rev1 == "" {
		t.Fatal("expected X-Config-Revision header on PATCH /api/routing")
	}
	saved, _ := store.Load()
	if saved.Routing.Mode != config.RouteWhitelist || !slices.Equal(saved.Routing.Whitelist, []string{"domain:keep.cn"}) {
		t.Fatalf("PATCH /api/routing clobbered untouched fields: %+v", saved.Routing)
	}

	// 2. PATCH /api/dns changing only split_mode must preserve direct_dns and custom hosts!
	recDNS := sendGuardJSON(server, http.MethodPatch, "/api/dns", `{"split_mode":"cn_whitelist"}`)
	if recDNS.Code != http.StatusOK {
		t.Fatalf("PATCH /api/dns status=%d body=%s", recDNS.Code, recDNS.Body.String())
	}
	saved, _ = store.Load()
	if saved.DNS.SplitMode != config.DNSSplitCNWhitelist || saved.DNS.DirectDNS != "https://223.5.5.5/dns-query" || len(saved.DNS.Hosts) != 1 {
		t.Fatalf("PATCH /api/dns clobbered untouched fields: %+v", saved.DNS)
	}

	// 3. Stale If-Match revision must return 409 Conflict without modifying config.
	reqConflict := httptest.NewRequest(http.MethodPatch, "http://localhost/api/health-config", strings.NewReader(`{"auto_recover":false}`))
	reqConflict.RemoteAddr = "127.0.0.1:0"
	reqConflict.Header.Set("Content-Type", "application/json")
	reqConflict.Header.Set("If-Match", `"`+rev1+`"`)
	reqConflict.Header.Set(desktopHeaderName, server.DesktopKey())
	recConflict := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(recConflict, reqConflict)
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on stale If-Match=%s, got %d (%s)", rev1, recConflict.Code, recConflict.Body.String())
	}

	// 4. PATCH /api/updates changing only core_auto_update must keep github_mirror untouched.
	recUpd := sendGuardJSON(server, http.MethodPatch, "/api/updates", `{"core_auto_update":false}`)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("PATCH /api/updates status=%d body=%s", recUpd.Code, recUpd.Body.String())
	}
	saved, _ = store.Load()
	if saved.Updates.CoreAutoUpdate || saved.Updates.GitHubMirror != "https://mirror.example.com/" {
		t.Fatalf("PATCH /api/updates clobbered untouched mirror: %+v", saved.Updates)
	}

	// 5. PUT /api/config rejects partial JSON and null core sections (S2), and preserves custom api.listen when omitted (M5).
	for _, bad := range []string{`{"language":"en"}`, `{"routing":null,"dns":null}`, `{"nodes":null,"endpoints":[]}`} {
		if recPartial := sendGuardJSON(server, http.MethodPut, "/api/config", bad); recPartial.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for malformed PUT /api/config %s, got %d (%s)", bad, recPartial.Code, recPartial.Body.String())
		}
	}
	// Invalid If-Match header must be rejected with 400 (never silently degrade to unconditional write, M2).
	for _, badRev := range []string{`"bogus"`, `"0"`} {
		reqBadRev := httptest.NewRequest(http.MethodPatch, "http://localhost/api/health-config", strings.NewReader(`{"auto_recover":false}`))
		reqBadRev.RemoteAddr = "127.0.0.1:0"
		reqBadRev.Header.Set("Content-Type", "application/json")
		reqBadRev.Header.Set("If-Match", badRev)
		reqBadRev.Header.Set(desktopHeaderName, server.DesktopKey())
		recBadRev := httptest.NewRecorder()
		server.http.Handler.ServeHTTP(recBadRev, reqBadRev)
		if recBadRev.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on invalid If-Match=%s, got %d (%s)", badRev, recBadRev.Code, recBadRev.Body.String())
		}
	}

	// 6. POST /api/dns/hosts/parse & GET /api/dns/cache work cleanly.
	recParse := sendGuardJSON(server, http.MethodPost, "/api/dns/hosts/parse", `{"text":"10.0.0.9 app.example # prod"}`)
	if recParse.Code != http.StatusOK || !strings.Contains(recParse.Body.String(), "app.example") {
		t.Fatalf("POST /api/dns/hosts/parse failed: %d %s", recParse.Code, recParse.Body.String())
	}
	recCache := sendGuardJSON(server, http.MethodGet, "/api/dns/cache", "")
	if recCache.Code != http.StatusOK || !strings.Contains(recCache.Body.String(), `"enumeration_supported":false`) {
		t.Fatalf("GET /api/dns/cache failed: %d %s", recCache.Code, recCache.Body.String())
	}

	// 7. SSE stream emits lightweight heartbeat events (not full status snapshots).
	server.sseHeartbeatNanos.Store(int64(40 * time.Millisecond))
	ts := httptest.NewServer(server.http.Handler)
	defer ts.Close()
	sseReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/events?stream=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set(desktopHeaderName, server.DesktopKey())
	resp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	gotHeartbeat := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			if sc.Text() == "event: heartbeat" {
				gotHeartbeat <- true
				return
			}
		}
	}()
	select {
	case <-gotHeartbeat:
	case <-time.After(2 * time.Second):
		t.Fatal("expected lightweight event: heartbeat on SSE stream")
	}
}

func startAPIMockUDPDNS(t *testing.T, delay time.Duration) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			pkt := append([]byte(nil), buf[:n]...)
			go func(q []byte, to net.Addr) {
				if delay > 0 {
					time.Sleep(delay)
				}
				resp := make([]byte, 0, len(q)+16)
				resp = append(resp, q...)
				binary.BigEndian.PutUint16(resp[2:4], 0x8180)
				binary.BigEndian.PutUint16(resp[6:8], 1)
				resp = append(resp,
					0xc0, 0x0c,
					0x00, 0x01,
					0x00, 0x01,
					0x00, 0x00, 0x00, 0x3c,
					0x00, 0x04,
					93, 184, 216, 34,
				)
				_, _ = pc.WriteTo(resp, to)
			}(pkt, addr)
		}
	}()
	return "udp://" + pc.LocalAddr().String()
}

func TestDirectDNSAndFinalActionAPIEndpoints(t *testing.T) {
	slowAddr := startAPIMockUDPDNS(t, 45*time.Millisecond)
	fastAddr := startAPIMockUDPDNS(t, 2*time.Millisecond)

	cfg := guardConfigWithNode()
	cfg.Routing.Whitelist = []string{"domain:keep.cn"}
	cfg.DNS.DirectDNS = slowAddr
	cfg.DNS.DirectDNSList = []string{slowAddr, fastAddr}
	cfg.DNS.Hosts = []config.HostEntry{{Domain: "svc.internal.example", Addresses: []string{"10.0.0.5"}, Enabled: true}}
	server, store := newGuardAPIServer(t, cfg)

	// 1. PATCH /api/routing final_action=direct preserves mode & whitelist; bogus value returns 400.
	recBad := sendGuardJSON(server, http.MethodPatch, "/api/routing", `{"final_action":"bogus"}`)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bogus final_action, got %d (%s)", recBad.Code, recBad.Body.String())
	}
	recFinal := sendGuardJSON(server, http.MethodPatch, "/api/routing", `{"final_action":"direct"}`)
	if recFinal.Code != http.StatusOK {
		t.Fatalf("PATCH /api/routing final_action=direct failed: %d (%s)", recFinal.Code, recFinal.Body.String())
	}
	saved, _ := store.Load()
	if saved.Routing.FinalAction != config.FinalActionDirect || !slices.Equal(saved.Routing.Whitelist, []string{"domain:keep.cn"}) {
		t.Fatalf("PATCH final_action mismatch: %+v", saved.Routing)
	}

	// 2. PATCH /api/dns updating direct_dns_list preserves hosts & remote_dns.
	recList := sendGuardJSON(server, http.MethodPatch, "/api/dns", `{"direct_dns_list":["`+slowAddr+`","`+fastAddr+`"]}`)
	if recList.Code != http.StatusOK {
		t.Fatalf("PATCH /api/dns direct_dns_list failed: %d (%s)", recList.Code, recList.Body.String())
	}
	saved, _ = store.Load()
	if len(saved.DNS.DirectDNSList) != 2 || len(saved.DNS.Hosts) != 1 {
		t.Fatalf("PATCH direct_dns_list clobbered fields: %+v", saved.DNS)
	}

	// 3. POST /api/dns/direct/probe returns both mock direct DNS servers healthy.
	recProbe := sendGuardJSON(server, http.MethodPost, "/api/dns/direct/probe", `{}`)
	if recProbe.Code != http.StatusOK {
		t.Fatalf("POST /api/dns/direct/probe failed: %d (%s)", recProbe.Code, recProbe.Body.String())
	}
	if !strings.Contains(recProbe.Body.String(), fastAddr) || !strings.Contains(recProbe.Body.String(), `"healthy"`) {
		t.Fatalf("unexpected direct probe body: %s", recProbe.Body.String())
	}

	// 4. POST /api/dns/direct/select-fastest enforces If-Match 409 Conflict on stale revision (M1)
	//    and succeeds with current revision, persisting fastAddr.
	staleReq := httptest.NewRequest(http.MethodPost, "http://localhost/api/dns/direct/select-fastest", strings.NewReader(`{}`))
	staleReq.RemoteAddr = "127.0.0.1:0"
	staleReq.Header.Set("Content-Type", "application/json")
	staleReq.Header.Set("If-Match", `"999999"`)
	staleReq.Header.Set(desktopHeaderName, server.DesktopKey())
	staleRec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for stale If-Match on select-fastest direct DNS, got %d (%s)", staleRec.Code, staleRec.Body.String())
	}

	recFast := sendGuardJSON(server, http.MethodPost, "/api/dns/direct/select-fastest", `{}`)
	if recFast.Code != http.StatusOK {
		t.Fatalf("POST /api/dns/direct/select-fastest failed: %d (%s)", recFast.Code, recFast.Body.String())
	}
	if recFast.Header().Get("X-Config-Revision") == "" {
		t.Fatal("expected X-Config-Revision header on select-fastest direct DNS")
	}
	saved, _ = store.Load()
	if saved.DNS.DirectDNS != fastAddr {
		t.Fatalf("expected select-fastest to persist %s, got %s", fastAddr, saved.DNS.DirectDNS)
	}

	// 5. PATCH /api/dns supports remote_strategy, direct_strategy, and explicit order updates.
	recStrat := sendGuardJSON(server, http.MethodPatch, "/api/dns", `{
		"remote_strategy":"fastest",
		"direct_strategy":"fastest",
		"remote_dns":"9.9.9.9",
		"remote_dns_list":["9.9.9.9","8.8.8.8","1.1.1.1"],
		"direct_dns":"`+slowAddr+`",
		"direct_dns_list":["`+slowAddr+`","`+fastAddr+`"]
	}`)
	if recStrat.Code != http.StatusOK {
		t.Fatalf("PATCH /api/dns strategy+order failed: %d (%s)", recStrat.Code, recStrat.Body.String())
	}
	saved, _ = store.Load()
	if saved.DNS.RemoteStrategy != config.DNSStrategyFastest || saved.DNS.DirectStrategy != config.DNSStrategyFastest {
		t.Fatalf("expected fastest strategies persisted, got %+v", saved.DNS)
	}
	if !slices.Equal(saved.DNS.RemoteDNSList, []string{"9.9.9.9", "8.8.8.8", "1.1.1.1"}) {
		t.Fatalf("unexpected remote_dns_list order: %+v", saved.DNS.RemoteDNSList)
	}
	if !slices.Equal(saved.DNS.DirectDNSList, []string{slowAddr, fastAddr}) {
		t.Fatalf("unexpected direct_dns_list order: %+v", saved.DNS.DirectDNSList)
	}
	// Reject invalid strategy with 400.
	recBadStrat := sendGuardJSON(server, http.MethodPatch, "/api/dns", `{"remote_strategy":"bogus"}`)
	if recBadStrat.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid remote_strategy, got %d (%s)", recBadStrat.Code, recBadStrat.Body.String())
	}
}
