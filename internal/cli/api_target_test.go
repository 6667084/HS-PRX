package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/api"
	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
)

// closedLoopbackAddr returns a loopback address on which nothing is listening.
func closedLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestGroupAssignClearEmptiesGroupThroughAPI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "no-bundled"))
	paths := config.PathsFromDirs(filepath.Join(root, "cfg"), filepath.Join(root, "data"))
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{{ID: "grp-a", Name: "A"}}
	cfg.Nodes = []config.Node{{ID: "node-a", Name: "A", GroupID: "grp-a", Server: "node.example.com", Port: 443, Password: "placeholder-node-pass", Enabled: true}}
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	engine, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	engine.Notifier().SetSuppressOS(true)
	t.Cleanup(func() { _ = engine.Shutdown() })
	server := api.NewServer(engine, nil)
	address, err := server.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	env := map[string]string{"HS_PRX_CONFIG_DIR": paths.ConfigDir, "HS_PRX_DATA_DIR": paths.DataDir}

	// An empty node list is refused instead of silently clearing (or ignoring) the group.
	if code, _, _ := captureRun(t, env, "--api", address, "group", "assign", "grp-a", ","); code == 0 {
		t.Fatal("assign with an empty node list must fail")
	}
	if nodes := engine.Config().GroupNodeIDs("grp-a"); len(nodes) != 1 {
		t.Fatalf("rejected assign changed the group: %v", nodes)
	}

	code, out, stderr := captureRun(t, env, "--api", address, "group", "assign", "grp-a", "--clear", "--json")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	if nodes := engine.Config().GroupNodeIDs("grp-a"); len(nodes) != 0 {
		t.Fatalf("--clear left members %v (output %s)", nodes, strings.TrimSpace(out))
	}
	if len(engine.Config().Nodes) != 1 {
		t.Fatal("--clear must not delete nodes")
	}
}

func TestExplicitAPIUnreachableFailsWithoutEditingLocalConfig(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	store := config.NewStore(paths)
	cfg := config.DefaultConfig()
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	address := closedLoopbackAddr(t)

	for _, args := range [][]string{
		{"--api", address, "routing", "mode", "whitelist"},
		{"--api=http://" + address, "node", "add", "--name", "X", "--server", "node.example.com", "--password", "placeholder-node-pass"},
	} {
		code, out, stderr := captureRun(t, env, args...)
		saved, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if code == 0 || saved.Routing.Mode != cfg.Routing.Mode || len(saved.Nodes) != 0 {
			t.Fatalf("%v: exit=%d mode=%q nodes=%d stdout=%q", args, code, saved.Routing.Mode, len(saved.Nodes), out)
		}
		if !strings.Contains(stderr, "--api") || !strings.Contains(stderr, address) {
			t.Fatalf("%v: error must name the unreachable --api target, got %q", args, stderr)
		}
	}

	// Without --api and no running service, configuration commands still edit the local file.
	code, _, stderr := captureRun(t, env, "routing", "mode", "whitelist")
	if code != 0 {
		t.Fatalf("offline edit failed: exit=%d stderr=%s", code, stderr)
	}
	if saved, _ := store.Load(); saved.Routing.Mode != config.RouteWhitelist {
		t.Fatalf("offline edit not saved: mode=%q", saved.Routing.Mode)
	}
}

// Any failure with an explicit --api stops the command: also a reachable service whose answer
// cannot be used (a proxy's HTML page with status 200, a body cut off mid-way).
func TestExplicitAPIBadResponseNeverFallsBackOffline(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	store := config.NewStore(paths)
	cfg := config.DefaultConfig()
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	htmlPage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	defer htmlPage.Close()
	truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 4096\r\n\r\n{\"mode\":")
		_ = buf.Flush()
	}))
	defer truncated.Close()

	for name, target := range map[string]string{
		"html error page":    htmlPage.URL,
		"truncated body":     truncated.URL,
		"connection refused": "http://" + closedLoopbackAddr(t),
	} {
		code, out, stderr := captureRun(t, env, "--api", target, "routing", "mode", "whitelist")
		saved, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if code == 0 || saved.Routing.Mode != cfg.Routing.Mode {
			t.Fatalf("%s: exit=%d local mode %q -> %q, stdout=%q stderr=%q", name, code, cfg.Routing.Mode, saved.Routing.Mode, out, stderr)
		}
		if !strings.Contains(stderr, "未改动本地配置") {
			t.Fatalf("%s: error must say the local configuration was left alone: %q", name, stderr)
		}
	}
}

func TestExplicitAPIErrorNeverShowsEmbeddedPassword(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	if err := config.NewStore(paths).Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	const secret = "placeholder-secret-pw"
	addr := closedLoopbackAddr(t)
	for _, target := range []string{
		"http://admin:" + secret + "@" + addr,
		"admin:" + secret + "@" + addr,
		"http://admin:" + secret + "@[::1", // unparsable: the parse error quotes the raw URL
	} {
		code, out, stderr := captureRun(t, env, "--api", target, "routing", "mode", "whitelist")
		if code == 0 {
			t.Fatalf("%q: command unexpectedly succeeded", target)
		}
		if strings.Contains(stderr+out, secret) {
			t.Fatalf("%q: password leaked into the output: %q", target, stderr)
		}
	}
	code, _, stderr := captureRun(t, env, "--api", "http://admin:"+secret+"@"+addr, "routing", "mode", "whitelist")
	if code == 0 || !strings.Contains(stderr, "http://"+addr) {
		t.Fatalf("the redacted target must still name the host: %q", stderr)
	}

	// Inner errors that echo the URL are scrubbed too, including Go's "user:***@" form.
	err := &explicitAPIError{URL: "http://admin:" + secret + "@" + addr, Err: errors.New("dial http://admin:" + secret + "@" + addr + ": refused")}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("explicitAPIError leaks the password: %q", err.Error())
	}
	err = &explicitAPIError{URL: "http://admin:" + secret + "@" + addr, Err: errors.New(`Get "http://admin:***@` + addr + `/api/status": refused`)}
	if strings.Contains(err.Error(), "admin") {
		t.Fatalf("explicitAPIError leaks the user name: %q", err.Error())
	}

	// doctor shows the probed address and its error without the user-info part.
	if got := displayAPIURL("http://admin:" + secret + "@" + addr); got != "http://"+addr {
		t.Fatalf("displayAPIURL = %q", got)
	}
	if got := scrubAPIErrorText("http://admin:"+secret+"@"+addr, `Get "http://admin:***@`+addr+`/healthz": refused`); strings.Contains(got, "admin") || strings.Contains(got, secret) {
		t.Fatalf("scrubAPIErrorText leaks credentials: %q", got)
	}
}

func TestWebTokenRotateEmptyTokenDoesNotRewriteLocalConfig(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	cfg := config.DefaultConfig()
	cfg.API.Token = "placeholder-token-before"
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`)) // 200 without a token
	}))
	defer srv.Close()
	code, _, stderr := captureRun(t, env, "--api", srv.URL, "web", "token", "--rotate")
	if code == 0 {
		t.Fatal("rotate must fail when the service returns no token")
	}
	got, err := config.NewStore(paths).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.API.Token != "placeholder-token-before" {
		t.Fatalf("local config was rewritten (token %q), stderr=%q", got.API.Token, stderr)
	}
}

func TestConfigExportReplacesExistingFileWithPrivateMode(t *testing.T) {
	env, _ := isolatedCLIEnv(t)
	dir := t.TempDir()
	backup := filepath.Join(dir, "backup.json")
	if err := os.WriteFile(backup, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := captureRun(t, env, "config", "export", "-o", backup)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	info, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("exported file mode %#o, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	var env2 config.BackupEnvelope
	if err := json.Unmarshal(data, &env2); err != nil {
		t.Fatalf("exported file is not a backup: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temporary files left next to the export: %d entries", len(entries))
	}
}

func TestNodeAddOfflineRejectsGroupContradictingBoundPort(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{{ID: "grp-a", Name: "A"}, {ID: "grp-b", Name: "B"}}
	cfg.Endpoints[0].GroupID = "grp-b"
	store := config.NewStore(paths)
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := captureRun(t, env, "node", "add", "--name", "X", "--server", "node.example.com",
		"--password", "placeholder-node-pass", "--group", "grp-a", "--bind", cfg.Endpoints[0].ID)
	if code == 0 || !strings.Contains(stderr, "跟随分组") {
		t.Fatalf("exit=%d stderr=%q, want a refusal", code, stderr)
	}
	if saved, _ := store.Load(); len(saved.Nodes) != 0 {
		t.Fatal("refused node was saved")
	}
}

func TestAttachedDaemonTargetFollowsRuntimeFiles(t *testing.T) {
	root := t.TempDir()
	paths := config.PathsFromDirs(filepath.Join(root, "cfg"), filepath.Join(root, "data"))
	// Nothing readable: report nothing (the desktop keeps its last target), never a default address.
	if u, k := attachedDaemonTarget(paths); u != "" || k != "" {
		t.Fatalf("without runtime files nothing may be resolved, got %q %q", u, k)
	}
	writeRuntimeListen(t, paths, "not-a-listen-address")
	if u, _ := attachedDaemonTarget(paths); u != "" {
		t.Fatalf("a malformed listen address must not resolve (got %q), in particular not to 127.0.0.1:23330", u)
	}
	// The daemon restarted on another port with a new desktop key.
	writeRuntimeListen(t, paths, "0.0.0.0:42222")
	const newKey = "restart-desktop-key-placeholder-111"
	if err := os.WriteFile(filepath.Join(paths.RuntimeDir, "desktop.key"), []byte(newKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if u, k := attachedDaemonTarget(paths); u != "http://127.0.0.1:42222" || k != newKey {
		t.Fatalf("runtime files not followed: %q %q", u, k)
	}
}

func TestWatchStopSignalReachesEveryWaiterOnce(t *testing.T) {
	sigCh := make(chan os.Signal, 2)
	var stops atomic.Int32
	stopCtx := watchStopSignal(sigCh, func() { stops.Add(1) })
	select {
	case <-stopCtx.Done():
		t.Fatal("stopped without a signal")
	case <-time.After(20 * time.Millisecond):
	}

	sigCh <- syscall.SIGTERM
	// Both the desktop loop (onStop) and the service fallback (context) see the single signal.
	select {
	case <-stopCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("a single signal did not cancel the stop context")
	}
	deadline := time.Now().Add(2 * time.Second)
	for stops.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if stops.Load() != 1 {
		t.Fatalf("onStop ran %d times, want 1", stops.Load())
	}
	// Later signals are not consumed by the watcher (only the first one is needed).
	sigCh <- syscall.SIGINT
	time.Sleep(20 * time.Millisecond)
	if len(sigCh) != 1 || stops.Load() != 1 {
		t.Fatalf("watcher consumed more than one signal: pending=%d stops=%d", len(sigCh), stops.Load())
	}
}
