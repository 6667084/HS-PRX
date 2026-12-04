package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/doctor"
	"github.com/6667084/HS-PRX/internal/singbox"
)

const (
	doctorTestToken    = "placeholder-api-token-0001"
	doctorTestPortPass = "placeholder-port-pass-0001"
	doctorTestNodePass = "placeholder-node-pass-0001"
)

// stubDoctorDeps keeps doctor away from the host: no launchd / systemd queries, no core
// binaries, no DNS or public HTTPS.
func stubDoctorDeps(t *testing.T, mutate func(*doctorDeps)) {
	t.Helper()
	orig := newDoctorDeps
	newDoctorDeps = func() doctorDeps {
		d := orig()
		d.budget = 5 * time.Second
		d.goos = "linux"
		d.daemonStatus = func() (daemon.Info, error) {
			return daemon.Info{Installed: true, Scope: "system", Detail: "系统级开机后台自启运行中"}, nil
		}
		d.resolveCore = func(context.Context, config.Paths, string) (singbox.BinaryInfo, error) {
			return singbox.BinaryInfo{Path: "/opt/hs-prx/hs-prx-core", Source: singbox.SourceManaged, Version: "1.0.0-test"}, nil
		}
		d.resolveHost = func(context.Context, string) ([]string, error) { return []string{"192.0.2.10"}, nil }
		d.probePublic = func(context.Context, string) (int, error) { return 200, nil }
		d.localInstall = func() (string, string) { return doctor.InstallModeSelf, "" }
		d.geteuid = func() int { return 0 }
		d.dirExists = func(string) bool { return false }
		if mutate != nil {
			mutate(&d)
		}
		return d
	}
	t.Cleanup(func() { newDoctorDeps = orig })
}

func decodeDoctorReport(t *testing.T, out string) (doctor.Report, map[string]doctor.Item) {
	t.Helper()
	var rep doctor.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid doctor JSON: %v\n%s", err, out)
	}
	byID := map[string]doctor.Item{}
	for _, it := range rep.Items {
		byID[it.ID] = it
	}
	return rep, byID
}

func assertNoSecrets(t *testing.T, outputs ...string) {
	t.Helper()
	for _, s := range outputs {
		for _, secret := range []string{doctorTestToken, doctorTestPortPass, doctorTestNodePass, "anytls://"} {
			if strings.Contains(s, secret) {
				t.Fatalf("doctor output leaks %q:\n%s", secret, s)
			}
		}
	}
}

func seedDoctorConfig(t *testing.T) func(*config.Config) {
	base := isolatedServerConfig(t)
	return func(c *config.Config) {
		base(c)
		c.API.Token = doctorTestToken
		c.Nodes = []config.Node{{ID: "n1", Name: "节点一", Server: "node.example.com", Port: 443, Password: doctorTestNodePass, Enabled: true}}
		c.Endpoints[0].NodeIDs = []string{"n1"}
		c.Endpoints[0].Auth = config.AuthConfig{Enabled: true, Username: "placeholder-user", Password: doctorTestPortPass}
		c.API.PublicHosts = []string{"panel.example.com"}
	}
}

func TestDoctorWithoutRunningService(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	seedConfig(t, paths, seedDoctorConfig(t))
	stubDoctorDeps(t, nil)

	code, out, errOut := captureRun(t, env, "doctor", "--json")
	if code != 1 {
		t.Fatalf("a stopped service is an error, want exit 1, got %d (err=%s)", code, errOut)
	}
	rep, items := decodeDoctorReport(t, out)
	for _, id := range []string{"config", "service", "autostart", "web", "public_host:panel.example.com", "port:ep-default", "core", "nodes", "egress", "install"} {
		if _, ok := items[id]; !ok {
			t.Fatalf("missing check %q in %s", id, out)
		}
	}
	if items["service"].Status != doctor.StatusError || !strings.Contains(items["service"].Fix, "systemctl start hs-prx") {
		t.Fatalf("service check: %+v", items["service"])
	}
	if items["egress"].Status != doctor.StatusSkip || items["port:ep-default"].Status != doctor.StatusSkip {
		t.Fatalf("network checks against a stopped service must be skipped: %+v %+v", items["egress"], items["port:ep-default"])
	}
	// Declared domain without Web credentials (only a token) is an error.
	if items["public_host:panel.example.com"].Status != doctor.StatusError {
		t.Fatalf("public host without web credentials must be an error: %+v", items["public_host:panel.example.com"])
	}
	if items["install"].Status != doctor.StatusOK {
		t.Fatalf("install mode must fall back to local detection: %+v", items["install"])
	}
	want := doctor.NewReport(rep.Items).Summary
	if rep.Summary != want {
		t.Fatalf("summary %+v does not match items %+v", rep.Summary, want)
	}
	assertNoSecrets(t, out, errOut)

	// Human readable output: one line per check with the verdict marker.
	code, out, _ = captureRun(t, env, "doctor")
	if code != 1 || !strings.Contains(out, "✗ 服务状态") || !strings.Contains(out, "→ ") || !strings.Contains(out, "共 ") {
		t.Fatalf("unexpected human output (code %d):\n%s", code, out)
	}
	assertNoSecrets(t, out)

	// doctor is read-only: the configuration is byte-for-byte unchanged.
	before, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = captureRun(t, env, "doctor", "--json")
	after, err := os.ReadFile(paths.ConfigFile)
	if err != nil || string(before) != string(after) {
		t.Fatal("doctor modified the configuration")
	}
}

func TestDoctorWithRunningService(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	seedConfig(t, paths, func(c *config.Config) {
		seedDoctorConfig(t)(c)
		c.API.PublicHosts = nil
		c.API.WebUsername = "placeholder-admin"
		c.API.WebPassword = "placeholder-web-pass-0001"
	})
	startIsolatedAPIServer(t, paths)
	stubDoctorDeps(t, nil)

	code, out, errOut := captureRun(t, env, "doctor", "--json")
	_, items := decodeDoctorReport(t, out)
	if items["service"].Status != doctor.StatusOK {
		t.Fatalf("service must be detected as running: %+v (err=%s)", items["service"], errOut)
	}
	// The engine is not started in this test, so the daemon reports a stopped core.
	if items["core"].Status != doctor.StatusError || !strings.Contains(items["core"].Detail, "内核未运行") {
		t.Fatalf("core check must use the daemon status: %+v", items["core"])
	}
	// Nothing listens on the configured proxy port.
	if items["port:ep-default"].Status != doctor.StatusError {
		t.Fatalf("unreachable proxy port while running must be an error: %+v", items["port:ep-default"])
	}
	if items["egress"].Status != doctor.StatusSkip {
		t.Fatalf("egress must be skipped when no local port is reachable: %+v", items["egress"])
	}
	if items["install"].Status != doctor.StatusOK || !strings.Contains(items["install"].Detail, "独立安装") {
		t.Fatalf("install mode must come from /api/updates: %+v", items["install"])
	}
	if items["web"].Status != doctor.StatusOK || items["public_hosts"].Status != doctor.StatusSkip {
		t.Fatalf("web: %+v public_hosts: %+v", items["web"], items["public_hosts"])
	}
	if items["nodes"].Status != doctor.StatusOK || !strings.Contains(items["nodes"].Detail, "未检测 1") {
		t.Fatalf("nodes: %+v", items["nodes"])
	}
	if code != 1 {
		t.Fatalf("errors present, want exit 1, got %d", code)
	}
	assertNoSecrets(t, out, errOut)
	if strings.Contains(out, "placeholder-web-pass-0001") {
		t.Fatal("doctor leaked the web password")
	}
}

func TestDoctorEgressThroughLocalPort(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	// A stand-in for the core's mixed inbound: an HTTP proxy that requires the port credentials.
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("placeholder-user:"+doctorTestPortPass))
	var proxyHits atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		if r.Header.Get("Proxy-Authorization") != wantAuth || r.URL.Host != "probe.invalid" {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	proxyPort := proxy.Listener.Addr().(*net.TCPAddr).Port

	seedConfig(t, paths, func(c *config.Config) {
		seedDoctorConfig(t)(c)
		c.API.PublicHosts = nil
		c.Endpoints[0].Port = proxyPort
		c.Health.ProbeURL = "http://probe.invalid/generate_204"
	})
	startIsolatedAPIServer(t, paths)
	stubDoctorDeps(t, nil)

	_, out, errOut := captureRun(t, env, "doctor", "--json")
	_, items := decodeDoctorReport(t, out)
	if items["port:ep-default"].Status != doctor.StatusOK {
		t.Fatalf("listening port must be reachable: %+v (err=%s)", items["port:ep-default"], errOut)
	}
	eg := items["egress"]
	if eg.Status != doctor.StatusOK || !strings.Contains(eg.Detail, "HTTP 204") || !strings.Contains(eg.Detail, " ms") {
		t.Fatalf("egress through the local port must succeed with its timing: %+v", eg)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected exactly one proxied probe, got %d", proxyHits.Load())
	}
	assertNoSecrets(t, out, errOut)
}

func TestDoctorContainerSuggestions(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	seedConfig(t, paths, isolatedServerConfig(t))
	called := false
	stubDoctorDeps(t, func(d *doctorDeps) {
		d.getenv = func(k string) string {
			if k == "HS_PRX_CONTAINER" {
				return "1"
			}
			return ""
		}
		d.daemonStatus = func() (daemon.Info, error) {
			called = true
			return daemon.Info{}, errors.New("must not be called")
		}
		d.resolveCore = func(context.Context, config.Paths, string) (singbox.BinaryInfo, error) {
			return singbox.BinaryInfo{}, errors.New("未找到代理内核（hs-prx-core）")
		}
		d.localInstall = func() (string, string) {
			return doctor.InstallModeContainer, "请更换为新版本镜像后重建容器"
		}
	})
	code, out, _ := captureRun(t, env, "doctor", "--json")
	_, items := decodeDoctorReport(t, out)
	if called {
		t.Fatal("systemd / launchd status must not be queried inside a container")
	}
	if items["autostart"].Status != doctor.StatusSkip {
		t.Fatalf("autostart must be skipped in a container: %+v", items["autostart"])
	}
	if !strings.Contains(items["service"].Fix, "docker compose up -d") {
		t.Fatalf("container start suggestion missing: %+v", items["service"])
	}
	if items["core"].Status != doctor.StatusError || items["nodes"].Status != doctor.StatusError {
		t.Fatalf("missing core / nodes are errors: %+v %+v", items["core"], items["nodes"])
	}
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
}

func TestUpdateModeFromResponse(t *testing.T) {
	mode, hint := updateModeFromResponse(map[string]any{"state": map[string]any{"app_update_mode": "package", "app_update_hint": "sudo hs-prx update app"}})
	if mode != "package" || hint != "sudo hs-prx update app" {
		t.Fatalf("nested fields: %q %q", mode, hint)
	}
	mode, _ = updateModeFromResponse(map[string]any{"app_update_mode": "container"})
	if mode != "container" {
		t.Fatalf("top-level field: %q", mode)
	}
	if mode, _ := updateModeFromResponse(map[string]any{"config": map[string]any{}}); mode != "" {
		t.Fatalf("missing fields must yield empty mode, got %q", mode)
	}
}
