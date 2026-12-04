package doctor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Obvious placeholders only.
const (
	testProxyUser = "placeholder-user"
	testProxyPass = "placeholder-pass-123"
)

func mustStatus(t *testing.T, it Item, want string) {
	t.Helper()
	if it.Status != want {
		t.Fatalf("%s: status = %s, want %s (detail=%q fix=%q)", it.ID, it.Status, want, it.Detail, it.Fix)
	}
}

func mustFix(t *testing.T, it Item, substr string) {
	t.Helper()
	if !strings.Contains(it.Fix, substr) {
		t.Fatalf("%s: fix %q does not contain %q", it.ID, it.Fix, substr)
	}
}

func TestReportSummaryExitCodeAndJSONShape(t *testing.T) {
	rep := NewReport([]Item{
		{ID: "a", Status: StatusOK},
		{ID: "b", Status: StatusWarn},
		{ID: "c", Status: StatusSkip},
		{ID: "d", Status: StatusOK},
	})
	if rep.Summary != (Summary{OK: 2, Warn: 1, Error: 0}) || rep.ExitCode() != 0 {
		t.Fatalf("unexpected summary/exit: %+v %d", rep.Summary, rep.ExitCode())
	}
	rep = NewReport(append(rep.Items, Item{ID: "e", Status: StatusError}))
	if rep.Summary.Error != 1 || rep.ExitCode() != 1 {
		t.Fatalf("error item must yield exit code 1: %+v", rep.Summary)
	}

	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	items, ok := generic["items"].([]any)
	if !ok || len(items) != 5 {
		t.Fatalf("items missing: %s", raw)
	}
	first := items[0].(map[string]any)
	for _, k := range []string{"id", "title", "status", "detail", "fix"} {
		if _, ok := first[k]; !ok {
			t.Fatalf("item lacks key %q: %s", k, raw)
		}
	}
	sum := generic["summary"].(map[string]any)
	for _, k := range []string{"ok", "warn", "error"} {
		if _, ok := sum[k]; !ok {
			t.Fatalf("summary lacks key %q: %s", k, raw)
		}
	}
	if NewReport(nil).Items == nil {
		t.Fatal("items must serialize as [] rather than null")
	}
}

func TestCheckServiceAndStartFixes(t *testing.T) {
	it := CheckService(ServiceFacts{RuntimeFound: true, PID: 42, APIURL: "http://127.0.0.1:1", HealthzOK: true}, Environment{GOOS: "linux"})
	mustStatus(t, it, StatusOK)
	if !strings.Contains(it.Detail, "PID 42") {
		t.Fatalf("running detail must carry the PID: %q", it.Detail)
	}

	it = CheckService(ServiceFacts{RuntimeFound: true, PID: 42, HealthzErr: "超时"}, Environment{GOOS: "linux", InstallMode: InstallModePackage})
	mustStatus(t, it, StatusError)
	mustFix(t, it, "systemctl restart hs-prx")

	cases := []struct {
		env  Environment
		want string
	}{
		{Environment{GOOS: "linux", InContainer: true}, "docker compose up -d"},
		{Environment{GOOS: "linux", InstallMode: InstallModePackage}, "sudo systemctl enable --now hs-prx"},
		{Environment{GOOS: "linux", InstallMode: InstallModeSelf}, "hs-prx daemon install --system"},
		{Environment{GOOS: "linux", Autostart: &AutostartInfo{Installed: true, Scope: "system"}}, "sudo systemctl start hs-prx"},
		{Environment{GOOS: "linux", Autostart: &AutostartInfo{Installed: true, Scope: "user"}}, "systemctl --user start hs-prx"},
		{Environment{GOOS: "darwin"}, "hs-prx daemon install"},
	}
	for _, c := range cases {
		it := CheckService(ServiceFacts{}, c.env)
		mustStatus(t, it, StatusError)
		mustFix(t, it, c.want)
	}
}

func TestCheckAutostart(t *testing.T) {
	mustStatus(t, CheckAutostart(Environment{GOOS: "linux", InContainer: true}, ""), StatusSkip)
	mustStatus(t, CheckAutostart(Environment{GOOS: "linux", Autostart: &AutostartInfo{Installed: true, Detail: "运行中"}}, ""), StatusOK)
	mustStatus(t, CheckAutostart(Environment{GOOS: "linux", Autostart: &AutostartInfo{Installed: true, Warning: "未启用 linger"}}, ""), StatusWarn)
	it := CheckAutostart(Environment{GOOS: "linux", InstallMode: InstallModePackage, Autostart: &AutostartInfo{}}, "")
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "systemctl enable --now hs-prx")
	it = CheckAutostart(Environment{GOOS: "linux", Autostart: &AutostartInfo{}}, "")
	mustFix(t, it, "hs-prx daemon install --system")
	mustStatus(t, CheckAutostart(Environment{GOOS: "linux"}, "systemctl missing"), StatusWarn)
}

func TestCheckWeb(t *testing.T) {
	mustStatus(t, CheckWeb(WebFacts{Listen: "127.0.0.1:23330", WebUIEnabled: true, HasCredentials: true}), StatusOK)
	// Web UI off on loopback without credentials (macOS desktop default) is fine.
	mustStatus(t, CheckWeb(WebFacts{Listen: "127.0.0.1:23330", WebUIEnabled: false}), StatusOK)

	it := CheckWeb(WebFacts{Listen: "127.0.0.1:23330", WebUIEnabled: true})
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "hs-prx web passwd")

	it = CheckWeb(WebFacts{Listen: "0.0.0.0:23330", WebUIEnabled: true, HasCredentials: true})
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "--listen 127.0.0.1")

	it = CheckWeb(WebFacts{Listen: "[::]:23330", WebUIEnabled: true, HasToken: false})
	mustStatus(t, it, StatusError)

	// Inside a container a wildcard bind is expected; exposure is decided by the port mapping.
	it = CheckWeb(WebFacts{Listen: "0.0.0.0:23330", WebUIEnabled: true, HasCredentials: true, InContainer: true})
	mustStatus(t, it, StatusOK)
	if !strings.Contains(it.Detail, "127.0.0.1:端口:端口") {
		t.Fatalf("container hint missing: %q", it.Detail)
	}
}

func TestCheckPublicHost(t *testing.T) {
	ok := HostProbe{Host: "panel.example.com", ResolvedIPs: []string{"192.0.2.10"}, HTTPSOK: true, HTTPSStatus: 200}
	it := CheckPublicHost(ok, true)
	mustStatus(t, it, StatusOK)
	if it.ID != "public_host:panel.example.com" || !strings.Contains(it.Detail, "192.0.2.10") {
		t.Fatalf("unexpected item: %+v", it)
	}

	it = CheckPublicHost(ok, false)
	mustStatus(t, it, StatusError)
	mustFix(t, it, "hs-prx web passwd")

	it = CheckPublicHost(HostProbe{Host: "panel.example.com", ResolveErr: "域名不存在（NXDOMAIN）"}, true)
	mustStatus(t, it, StatusWarn)

	it = CheckPublicHost(HostProbe{Host: "panel.example.com", ResolvedIPs: []string{"192.0.2.10"}, HTTPSErr: "连接被拒绝"}, true)
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "hs-prx web proxy-config")

	mustStatus(t, CheckPublicHostsNone(), StatusSkip)
}

func TestCheckEndpoint(t *testing.T) {
	base := EndpointFacts{ID: "ep-x", Name: "X", Protocol: "mixed", Port: 23340, ServiceRunning: true, Dialed: true, Reachable: true}

	f := base
	f.Listen = "0.0.0.0"
	it := CheckEndpoint(f)
	mustStatus(t, it, StatusError)
	mustFix(t, it, "hs-prx port set ep-x --auth-user")

	f.InContainer = true
	it = CheckEndpoint(f)
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "127.0.0.1:23340:23340")

	f = base
	f.Listen = "172.17.0.1"
	f.AuthEnabled = true
	it = CheckEndpoint(f)
	mustStatus(t, it, StatusOK)
	if !strings.Contains(it.Detail, "防火墙") {
		t.Fatalf("non-loopback port with auth must remind about the firewall: %q", it.Detail)
	}

	f.ListenUnavailable = true
	f.Dialed, f.Reachable = false, false
	it = CheckEndpoint(f)
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "systemctl start docker")

	f = base
	f.Listen = "127.0.0.1"
	f.Reachable = false
	f.DialErr = "连接被拒绝（端口未在监听）"
	mustStatus(t, CheckEndpoint(f), StatusError)

	f = base
	f.Listen = "127.0.0.1"
	f.ServiceRunning, f.Dialed = false, false
	mustStatus(t, CheckEndpoint(f), StatusSkip)

	// Security problems are reported even while the service is down.
	f.Listen = "0.0.0.0"
	mustStatus(t, CheckEndpoint(f), StatusError)

	mustStatus(t, CheckNoEndpoints(), StatusWarn)
}

func TestCheckCore(t *testing.T) {
	it := CheckCore(CoreFacts{ResolveErr: "未找到代理内核（hs-prx-core）"})
	mustStatus(t, it, StatusError)
	mustFix(t, it, "hs-prx update core")
	if strings.Count(it.Detail, "未找到代理内核") != 1 {
		t.Fatalf("detail repeats the reason: %q", it.Detail)
	}

	it = CheckCore(CoreFacts{Resolved: true, Path: "/usr/bin/sing-box", Source: SourceSystem, Version: "1.12.0"})
	mustStatus(t, it, StatusWarn)

	it = CheckCore(CoreFacts{Resolved: true, ServiceRunning: true, StatusKnown: true, Running: true, PID: 7, RunningPath: "/opt/hs-prx/hs-prx-core", RunningSource: "bundled", RunningVersion: "1.12.0"})
	mustStatus(t, it, StatusOK)
	if !strings.Contains(it.Detail, "1.12.0") || !strings.Contains(it.Detail, "PID 7") {
		t.Fatalf("running core detail incomplete: %q", it.Detail)
	}

	it = CheckCore(CoreFacts{Resolved: true, Path: "/x/hs-prx-core", ServiceRunning: true, StatusKnown: true, Running: false, LastError: "config check failed"})
	mustStatus(t, it, StatusError)

	it = CheckCore(CoreFacts{Resolved: true, ServiceRunning: true, StatusKnown: true, Running: true, RunningSource: SourceSystem, RunningPath: "/usr/bin/sing-box"})
	mustStatus(t, it, StatusWarn)
}

func TestCheckNodes(t *testing.T) {
	it := CheckNodes(NodeFacts{})
	mustStatus(t, it, StatusError)
	mustFix(t, it, `hs-prx node import "<节点链接>"`)

	mustStatus(t, CheckNodes(NodeFacts{Total: 2, Enabled: 0}), StatusError)
	mustStatus(t, CheckNodes(NodeFacts{Total: 2, Enabled: 2}), StatusOK) // service down: counts only

	f := NodeFacts{Total: 3, Enabled: 3, StatusKnown: true}
	for _, s := range []string{NodeDown, NodeDown, NodeDown} {
		f.CountNodeHealth(s)
	}
	it = CheckNodes(f)
	mustStatus(t, it, StatusError)
	mustFix(t, it, "hs-prx node probe")

	f.HostOffline = true
	mustStatus(t, CheckNodes(f), StatusWarn)

	f = NodeFacts{Total: 3, Enabled: 3, StatusKnown: true}
	for _, s := range []string{NodeHealthy, NodeDegraded, NodeDown} {
		f.CountNodeHealth(s)
	}
	it = CheckNodes(f)
	mustStatus(t, it, StatusWarn)
	if !strings.Contains(it.Detail, "在线 2，离线 1") {
		t.Fatalf("unexpected counters: %q", it.Detail)
	}

	f = NodeFacts{Total: 1, Enabled: 1, StatusKnown: true}
	f.CountNodeHealth(NodeHealthy)
	mustStatus(t, CheckNodes(f), StatusOK)
}

func TestCheckEgress(t *testing.T) {
	mustStatus(t, CheckEgress(EgressFacts{}), StatusSkip)
	mustStatus(t, CheckEgress(EgressFacts{ServiceRunning: true}), StatusSkip)
	it := CheckEgress(EgressFacts{ServiceRunning: true, Attempted: true, OK: true, StatusCode: 204, Elapsed: 321 * time.Millisecond, PortID: "ep-default", ProxyAddr: "127.0.0.1:1", ProbeURL: "https://probe.example/generate_204"})
	mustStatus(t, it, StatusOK)
	if !strings.Contains(it.Detail, "321 ms") {
		t.Fatalf("success must report elapsed time: %q", it.Detail)
	}
	it = CheckEgress(EgressFacts{ServiceRunning: true, Attempted: true, Timeout: true, Err: "超时"})
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "hs-prx node probe")
	mustStatus(t, CheckEgress(EgressFacts{ServiceRunning: true, Attempted: true, Err: "连接被拒绝"}), StatusError)
}

func TestCheckInstallAndConfig(t *testing.T) {
	mustStatus(t, CheckInstall(InstallFacts{}), StatusSkip)
	it := CheckInstall(InstallFacts{Mode: InstallModePackage, Hint: "当前通过系统包安装，请在服务器终端执行：sudo hs-prx update app", Source: "api"})
	mustStatus(t, it, StatusOK)
	mustFix(t, it, "sudo hs-prx update app")
	mustFix(t, CheckInstall(InstallFacts{Mode: InstallModeSelf}), "hs-prx update app")

	mustStatus(t, CheckConfig(ConfigFacts{Path: "/x/config.json", Exists: true}, Environment{}), StatusOK)
	mustStatus(t, CheckConfig(ConfigFacts{Path: "/x/config.json"}, Environment{GOOS: "linux"}), StatusWarn)
	mustStatus(t, CheckConfig(ConfigFacts{Path: "/x/config.json", Exists: true, LoadErr: "bad json"}, Environment{}), StatusError)
	it = CheckConfig(ConfigFacts{Path: "/home/u/.config/hs-prx/config.json", Exists: true, SystemConfigDir: "/etc/hs-prx"}, Environment{GOOS: "linux"})
	mustStatus(t, it, StatusWarn)
	mustFix(t, it, "sudo hs-prx doctor")
}

func TestListenHelpers(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:23330":   "http://127.0.0.1:23330",
		":23330":          "http://127.0.0.1:23330",
		"[::]:23330":      "http://[::1]:23330",
		"127.0.0.1:23330": "http://127.0.0.1:23330",
		"10.0.0.5:8080":   "http://10.0.0.5:8080",
		"127.0.0.1:0":     "",
		"garbage":         "",
	}
	for in, want := range cases {
		if got := LocalBaseURL(in); got != want {
			t.Errorf("LocalBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
	if !ListenIsLoopback("127.0.0.1:1") || !ListenIsLoopback("[::1]:1") || ListenIsLoopback("0.0.0.0:1") || ListenIsLoopback(":1") {
		t.Fatal("ListenIsLoopback misclassified")
	}
	if ClassifyListen("0.0.0.0") != ListenAllInterfaces || ClassifyListen("172.17.0.1") != ListenSpecific || ClassifyListen("::1") != ListenLoopback {
		t.Fatal("ClassifyListen misclassified")
	}
	if got := Redact("user:"+testProxyPass+"@x", testProxyPass); strings.Contains(got, testProxyPass) {
		t.Fatalf("Redact leaked secret: %q", got)
	}
}

func TestProbeHealthz(t *testing.T) {
	body := "ok"
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	if err := ProbeHealthz(context.Background(), srv.URL, time.Second); err != nil {
		t.Fatalf("healthy server reported unhealthy: %v", err)
	}
	body = "not-hs-prx"
	if err := ProbeHealthz(context.Background(), srv.URL, time.Second); err == nil {
		t.Fatal("unexpected body must fail")
	}
	body, code = "ok", http.StatusServiceUnavailable
	if err := ProbeHealthz(context.Background(), srv.URL, time.Second); err == nil {
		t.Fatal("non-200 must fail")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String()
	_ = ln.Close()
	if err := ProbeHealthz(context.Background(), dead, time.Second); err == nil || !strings.Contains(err.Error(), "连接被拒绝") {
		t.Fatalf("closed port must report a refused connection, got %v", err)
	}
}

func TestProbeViaProxyAuthenticatesAndRedacts(t *testing.T) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testProxyUser+":"+testProxyPass))
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Plain http:// targets arrive as absolute-URI requests at the proxy.
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.URL.Host != "probe.invalid" || r.URL.Path != "/generate_204" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	addr := strings.TrimPrefix(proxy.URL, "http://")

	res := ProbeViaProxy(context.Background(), addr, testProxyUser, testProxyPass, "http://probe.invalid/generate_204", 2*time.Second)
	if !res.OK() || res.StatusCode != http.StatusNoContent {
		t.Fatalf("authenticated probe failed: %+v", res)
	}
	res = ProbeViaProxy(context.Background(), addr, testProxyUser, "wrong-placeholder", "http://probe.invalid/generate_204", 2*time.Second)
	if res.OK() || res.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("wrong credentials must fail: %+v", res)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := ln.Addr().String()
	_ = ln.Close()
	res = ProbeViaProxy(context.Background(), dead, testProxyUser, testProxyPass, "http://probe.invalid/generate_204", time.Second)
	if res.OK() || res.Err == nil {
		t.Fatalf("closed proxy port must fail: %+v", res)
	}
	if strings.Contains(res.Err.Error(), testProxyPass) {
		t.Fatalf("error leaks the proxy password: %v", res.Err)
	}
}
