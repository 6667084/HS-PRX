package app

import (
	"encoding/json"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
)

// fakeAddrs is a mutable, concurrency-safe stand-in for the local interface address list.
type fakeAddrs struct {
	mu    sync.Mutex
	addrs map[netip.Addr]struct{}
}

func newFakeAddrs(ips ...string) *fakeAddrs {
	f := &fakeAddrs{addrs: map[netip.Addr]struct{}{}}
	for _, ip := range ips {
		f.add(ip)
	}
	return f
}

func (f *fakeAddrs) add(ip string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addrs[netip.MustParseAddr(ip)] = struct{}{}
}

func (f *fakeAddrs) list() (map[netip.Addr]struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[netip.Addr]struct{}, len(f.addrs))
	for a := range f.addrs {
		out[a] = struct{}{}
	}
	return out, nil
}

func isolatedTestPaths(t *testing.T) config.Paths {
	t.Helper()
	dir := t.TempDir()
	return config.PathsFromDirs(filepath.Join(dir, "cfg"), filepath.Join(dir, "data"))
}

func listenGuardTestConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.API.Listen = "127.0.0.1:0"
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "N1", Server: "node.example.com", Port: 443, Password: "placeholder-node-pass", Enabled: true},
	}
	auth := config.AuthConfig{Enabled: true, Username: "placeholder-user", Password: "placeholder-port-pass"}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-loop", Name: "本机", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 41001, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-docker", Name: "Docker", Protocol: config.ProtocolMixed, Listen: "172.17.0.1", Port: 41002, Auth: auth, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-lan", Name: "局域网", Protocol: config.ProtocolMixed, Listen: "10.20.30.40", Port: 41003, Auth: auth, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-any", Name: "全部网卡", Protocol: config.ProtocolMixed, Listen: "0.0.0.0", Port: 41004, Auth: auth, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-off", Name: "停用", Protocol: config.ProtocolMixed, Listen: "172.18.0.1", Port: 41005, Auth: auth, NodeIDs: []string{"n1"}, Enabled: false},
	}
	return cfg
}

func compiledInboundTags(t *testing.T, cfg config.Config) map[string]bool {
	t.Helper()
	raw, _, err := singbox.Compile(singbox.CompileOptions{Config: cfg})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	var doc struct {
		Inbounds []struct {
			Tag string `json:"tag"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	tags := map[string]bool{}
	for _, in := range doc.Inbounds {
		tags[in.Tag] = true
	}
	return tags
}

func newGuardTestEngine(t *testing.T, cfg config.Config) *Engine {
	t.Helper()
	paths := isolatedTestPaths(t)
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = eng.Shutdown() })
	return eng
}

func listenWarnings(eng *Engine, endpointID string) int {
	n := 0
	for _, ev := range eng.Notifier().Events(100) {
		if ev.EndpointID == endpointID && ev.Severity == notify.SeverityWarning && strings.Contains(ev.Title, "暂未监听") {
			n++
		}
	}
	return n
}

func TestSpecificListenAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":        false,
		"127.0.0.2":        false,
		"::1":              false,
		"0.0.0.0":          false,
		"::":               false,
		"172.17.0.1":       true,
		"192.168.1.10":     true,
		"fd00::1":          true,
		"::ffff:10.0.0.1":  true,
		"not-an-ip":        false,
		"":                 false,
		"::ffff:127.0.0.1": false,
	}
	for in, want := range cases {
		if _, got := specificListenAddr(in); got != want {
			t.Errorf("specificListenAddr(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestListenGuardSkipsMissingAddressAndWarnsOnce(t *testing.T) {
	cfg := listenGuardTestConfig()
	eng := newGuardTestEngine(t, cfg)
	addrs := newFakeAddrs("127.0.0.1", "10.20.30.40")
	eng.listen.localAddrs = addrs.list
	// The fake addresses are not really on this host: treat a reappeared address as bindable.
	eng.listen.bindCheck = func(netip.Addr, int) error { return nil }
	eng.listen.interval = time.Hour // the poller must not fire in this test

	view := eng.coreConfigLocked(eng.Config())
	t.Cleanup(func() { eng.armListenPoller(false) })

	enabled := map[string]bool{}
	for _, ep := range view.Endpoints {
		enabled[ep.ID] = ep.Enabled
	}
	if enabled["ep-docker"] {
		t.Fatal("port on a missing address must be left out of the core config")
	}
	for _, id := range []string{"ep-loop", "ep-lan", "ep-any"} {
		if !enabled[id] {
			t.Fatalf("port %s must stay enabled (loopback, present or wildcard address)", id)
		}
	}
	// The persisted / live configuration itself is never modified.
	if live, _ := eng.Config().FindEndpoint("ep-docker"); !live.Enabled {
		t.Fatal("the guard must not change the user's configuration")
	}

	tags := compiledInboundTags(t, view)
	if tags[singbox.EndpointInboundTag("ep-docker")] {
		t.Fatalf("compiled core config must not contain the skipped inbound: %v", tags)
	}
	for _, id := range []string{"ep-loop", "ep-lan", "ep-any"} {
		if !tags[singbox.EndpointInboundTag(id)] {
			t.Fatalf("compiled core config lost inbound %s: %v", id, tags)
		}
	}

	if got := listenWarnings(eng, "ep-docker"); got != 1 {
		t.Fatalf("expected exactly one warning event for the skipped port, got %d", got)
	}
	if listenWarnings(eng, "ep-off") != 0 {
		t.Fatal("disabled ports are never reported")
	}

	snap := eng.Status()
	for _, er := range snap.Endpoints {
		want := er.Endpoint.ID == "ep-docker"
		if er.ListenUnavailable != want {
			t.Fatalf("listen_unavailable for %s = %v, want %v", er.Endpoint.ID, er.ListenUnavailable, want)
		}
	}

	// A second compilation (e.g. any reload) must not repeat the warning.
	_ = eng.coreConfigLocked(eng.Config())
	if got := listenWarnings(eng, "ep-docker"); got != 1 {
		t.Fatalf("warning must be emitted once per outage, got %d", got)
	}

	eng.listen.mu.Lock()
	polling := eng.listen.pollCancel != nil
	eng.listen.mu.Unlock()
	if !polling {
		t.Fatal("the address poller must run while a port is waiting")
	}

	// Once the address exists the port is compiled again and polling stops.
	addrs.add("172.17.0.1")
	view = eng.coreConfigLocked(eng.Config())
	if ep, _ := view.FindEndpoint("ep-docker"); !ep.Enabled {
		t.Fatal("port must be compiled again once its address exists")
	}
	if !compiledInboundTags(t, view)[singbox.EndpointInboundTag("ep-docker")] {
		t.Fatal("compiled config must contain the restored inbound")
	}
	eng.listen.mu.Lock()
	polling = eng.listen.pollCancel != nil
	eng.listen.mu.Unlock()
	if polling {
		t.Fatal("no polling may run when no port is waiting")
	}
	for _, er := range eng.Status().Endpoints {
		if er.ListenUnavailable {
			t.Fatalf("port %s still reported unavailable", er.Endpoint.ID)
		}
	}
}

func TestListenGuardPollerTriggersReloadWhenAddressAppears(t *testing.T) {
	cfg := listenGuardTestConfig()
	eng := newGuardTestEngine(t, cfg)
	addrs := newFakeAddrs("127.0.0.1", "10.20.30.40")
	eng.listen.localAddrs = addrs.list
	eng.listen.bindCheck = func(netip.Addr, int) error { return nil }
	eng.listen.interval = 10 * time.Millisecond
	appeared := make(chan []string, 1)
	eng.listen.onAppear = func(ids []string) {
		select {
		case appeared <- ids:
		default:
		}
	}

	_ = eng.coreConfigLocked(eng.Config())
	// The engine is never started here, so stop the poller explicitly.
	t.Cleanup(func() { eng.armListenPoller(false) })

	select {
	case ids := <-appeared:
		t.Fatalf("reload must not be triggered while the address is still missing: %v", ids)
	case <-time.After(60 * time.Millisecond):
	}

	addrs.add("172.17.0.1")
	select {
	case ids := <-appeared:
		if len(ids) != 1 || ids[0] != "ep-docker" {
			t.Fatalf("unexpected appeared ports: %v", ids)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("poller did not notice the new address")
	}
}

func TestListenGuardPollerWaitsUntilBindable(t *testing.T) {
	g := newListenGuard()
	addrs := newFakeAddrs("172.17.0.1")
	g.localAddrs = addrs.list
	bindable := false
	g.bindCheck = func(netip.Addr, int) error {
		if bindable {
			return nil
		}
		return errTestBind
	}
	g.record(map[string]skippedListen{"ep-docker": {Addr: netip.MustParseAddr("172.17.0.1"), Port: 41002, Name: "Docker"}})
	if ids := g.appeared(); len(ids) != 0 {
		t.Fatalf("an address that cannot be bound yet must not trigger a reload: %v", ids)
	}
	bindable = true
	if ids := g.appeared(); len(ids) != 1 {
		t.Fatalf("bindable address must be reported, got %v", ids)
	}
}

// Two waiting ports whose addresses show up together: only the one that can really be bound
// goes back to the core; the occupied one keeps waiting (and keeps the poller running) instead
// of being compiled in, where its bind failure would take every other port down with it.
func TestListenGuardRecoveryKeepsBusyPortWaiting(t *testing.T) {
	cfg := listenGuardTestConfig()
	eng := newGuardTestEngine(t, cfg)
	addrs := newFakeAddrs("127.0.0.1")
	eng.listen.localAddrs = addrs.list
	eng.listen.interval = time.Hour
	busy := map[int]bool{41003: true}
	var bindMu sync.Mutex
	eng.listen.bindCheck = func(_ netip.Addr, port int) error {
		bindMu.Lock()
		defer bindMu.Unlock()
		if busy[port] {
			return errTestBind
		}
		return nil
	}
	t.Cleanup(func() { eng.armListenPoller(false) })

	initial := compiledInboundTags(t, eng.coreConfigLocked(eng.Config()))
	if initial[singbox.EndpointInboundTag("ep-lan")] || initial[singbox.EndpointInboundTag("ep-docker")] {
		t.Fatal("both ports must wait while their addresses are missing")
	}

	addrs.add("10.20.30.40")
	addrs.add("172.17.0.1")
	if got := eng.listen.appeared(); len(got) != 1 || got[0] != "ep-docker" {
		t.Fatalf("only the bindable port may trigger a recovery, got %v", got)
	}
	tags := compiledInboundTags(t, eng.coreConfigLocked(eng.Config()))
	if !tags[singbox.EndpointInboundTag("ep-docker")] {
		t.Fatal("the bindable port must be compiled again")
	}
	if tags[singbox.EndpointInboundTag("ep-lan")] {
		t.Fatal("the occupied port must not be handed back to the core")
	}
	if !eng.listen.isSkipped("ep-lan") || eng.listen.isSkipped("ep-docker") {
		t.Fatalf("waiting state wrong: ep-lan=%v ep-docker=%v", eng.listen.isSkipped("ep-lan"), eng.listen.isSkipped("ep-docker"))
	}
	eng.listen.mu.Lock()
	polling := eng.listen.pollCancel != nil
	eng.listen.mu.Unlock()
	if !polling {
		t.Fatal("the poller must keep running while the occupied port waits")
	}
	if got := listenWarnings(eng, "ep-lan"); got != 1 {
		t.Fatalf("the still-waiting port must not be announced again, got %d warnings", got)
	}

	// Once the port is free it is recovered like any other waiting port.
	bindMu.Lock()
	busy[41003] = false
	bindMu.Unlock()
	if got := eng.listen.appeared(); len(got) != 1 || got[0] != "ep-lan" {
		t.Fatalf("freed port must be reported, got %v", got)
	}
	tags = compiledInboundTags(t, eng.coreConfigLocked(eng.Config()))
	if !tags[singbox.EndpointInboundTag("ep-lan")] || eng.listen.isSkipped("ep-lan") {
		t.Fatal("freed port must be compiled again and stop waiting")
	}
}

type testBindError struct{}

func (testBindError) Error() string { return "address in use" }

var errTestBind error = testBindError{}

func TestListenGuardKeepsConfigWhenAddressesUnknown(t *testing.T) {
	g := newListenGuard()
	g.localAddrs = func() (map[netip.Addr]struct{}, error) { return nil, errTestBind }
	cfg := listenGuardTestConfig()
	view, missing := g.filter(cfg)
	if len(missing) != 0 {
		t.Fatalf("unknown local addresses must not skip anything: %v", missing)
	}
	if ep, _ := view.FindEndpoint("ep-docker"); !ep.Enabled {
		t.Fatal("configuration must be unchanged when addresses cannot be listed")
	}
}

func TestListenGuardNoPollingWithoutSpecificAddresses(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.API.Listen = "127.0.0.1:0"
	cfg.Endpoints[0].Port = 41010
	eng := newGuardTestEngine(t, cfg)
	eng.listen.localAddrs = newFakeAddrs().list
	_ = eng.coreConfigLocked(eng.Config())
	eng.listen.mu.Lock()
	defer eng.listen.mu.Unlock()
	if eng.listen.pollCancel != nil || len(eng.listen.skipped) != 0 {
		t.Fatal("loopback-only configurations never skip ports nor poll")
	}
}

func TestListenGuardNeverStartsAStoppedCore(t *testing.T) {
	cfg := listenGuardTestConfig()
	eng := newGuardTestEngine(t, cfg)
	addrs := newFakeAddrs("127.0.0.1", "10.20.30.40")
	eng.listen.localAddrs = addrs.list
	eng.listen.interval = time.Hour
	_ = eng.coreConfigLocked(eng.Config())
	t.Cleanup(func() { eng.armListenPoller(false) })

	addrs.add("172.17.0.1")
	eng.handleListenAddrsAppeared([]string{"ep-docker"})
	if eng.core.Status().Running {
		t.Fatal("a core that is not running must not be started by the address poller")
	}
	for _, ev := range eng.Notifier().Events(100) {
		if strings.Contains(ev.Title, "已开始监听") {
			t.Fatal("no listening event may be emitted without a reload")
		}
	}
}
