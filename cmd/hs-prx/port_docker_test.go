package main

import (
	"net"
	"regexp"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

const dockerTestPass = "placeholder-docker-pass-01"

func mustCIDR(t *testing.T, s string) (net.IP, *net.IPNet) {
	t.Helper()
	ip, n, err := net.ParseCIDR(s)
	if err != nil {
		t.Fatal(err)
	}
	n.IP = ip // keep the host address like Interface.Addrs does
	return ip, n
}

// fakeInterfaces replaces the interface list and the bind probe for one test.
func fakeInterfaces(t *testing.T, busy map[int]bool, entries map[string]string) {
	t.Helper()
	var list []ifaceAddr
	for name, cidr := range entries {
		ip, n := mustCIDR(t, cidr)
		list = append(list, ifaceAddr{Name: name, IP: ip, Net: n})
	}
	origList, origFree := listInterfaceAddrs, dockerPortFree
	listInterfaceAddrs = func() ([]ifaceAddr, error) { return list, nil }
	dockerPortFree = func(_ string, port int) bool { return !busy[port] }
	t.Cleanup(func() {
		listInterfaceAddrs, dockerPortFree = origList, origFree
	})
}

func findEndpointByListen(t *testing.T, cfg config.Config, listen string) config.Endpoint {
	t.Helper()
	for _, ep := range cfg.Endpoints {
		if ep.Listen == listen {
			return ep
		}
	}
	t.Fatalf("no endpoint listening on %s: %+v", listen, cfg.Endpoints)
	return config.Endpoint{}
}

func TestPortAddDockerGeneratesCredentialsAndUsage(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.Listen = "127.0.0.1:0"
		c.Nodes = []config.Node{{ID: "n1", Name: "N1", Server: "node.example.com", Port: 443, Password: "placeholder-node-pass", Enabled: true}}
		c.Endpoints[0].NodeIDs = []string{"n1"}
		c.Endpoints = append(c.Endpoints, config.Endpoint{ID: "ep-other", Name: "其他", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23335, NodeIDs: []string{}, Enabled: true})
	})
	// 23334 is taken by another program, 23335 by a configured port -> 23336.
	fakeInterfaces(t, map[int]bool{23334: true}, map[string]string{
		"docker0": "172.17.0.1/16",
		"eth0":    "192.168.1.10/24",
	})

	code, out, errOut := captureRun(t, env, "port", "add", "--docker", "--json")
	if code != 0 {
		t.Fatalf("port add --docker failed: %d %s", code, errOut)
	}
	res := decodeJSONOut(t, out)
	if res["listen"] != "172.17.0.1" || res["port"] != float64(23336) || res["interface"] != "docker0" || res["subnet"] != "172.17.0.0/16" {
		t.Fatalf("unexpected listen target: %v", res)
	}
	user, _ := res["username"].(string)
	if !regexp.MustCompile(`^u[a-z0-9]{7}$`).MatchString(user) {
		t.Fatalf("username must be generated, got %q", user)
	}
	pass, _ := res["password"].(string)
	if len(pass) < 12 || res["password_generated"] != true {
		t.Fatalf("generated password must be returned once: %v", res)
	}
	tmpl, _ := res["proxy_url_template"].(string)
	if tmpl != "http://"+user+":<密码>@172.17.0.1:23336" {
		t.Fatalf("unexpected proxy_url_template %q", tmpl)
	}
	if res["proxy_url"] != "http://"+user+":"+pass+"@172.17.0.1:23336" {
		t.Fatalf("unexpected proxy_url %v", res["proxy_url"])
	}
	envEx, _ := res["env_example"].(string)
	for _, want := range []string{"HTTP_PROXY=", "HTTPS_PROXY=", "ALL_PROXY=", "NO_PROXY=localhost,127.0.0.1,::1"} {
		if !strings.Contains(envEx, want) {
			t.Fatalf("env_example lacks %q:\n%s", want, envEx)
		}
	}
	fw, _ := res["firewall"].(map[string]any)
	if fw["ufw"] != "sudo ufw allow from 172.17.0.0/16 to 172.17.0.1 port 23336 proto tcp" {
		t.Fatalf("unexpected ufw hint: %v", fw["ufw"])
	}

	cfg := loadCfg(t, paths)
	ep := findEndpointByListen(t, cfg, "172.17.0.1")
	if !ep.Auth.Enabled || ep.Auth.Username != user || ep.Auth.Password != pass || ep.Port != 23336 || ep.Protocol != config.ProtocolMixed {
		t.Fatalf("persisted endpoint mismatch: %+v", ep)
	}
	eff := cfg.EffectiveEndpointNodeIDs(ep)
	if ep.GroupID != config.DefaultGroupID || len(eff) != 1 || eff[0] != "n1" {
		t.Fatalf("node queue must follow ep-default group: ep=%+v eff=%v", ep, eff)
	}
	if def, _ := cfg.FindEndpoint("ep-default"); def.Listen != "127.0.0.1" || def.Auth.Enabled {
		t.Fatal("the default port must stay untouched")
	}
}

func TestPortAddDockerExplicitPasswordIsNeverEchoed(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) { c.API.Listen = "127.0.0.1:0" })
	fakeInterfaces(t, nil, map[string]string{"br-1panel": "172.18.0.1/16"})

	withStdin(t, dockerTestPass+"\n")
	code, out, errOut := captureRun(t, env, "port", "add", "--docker", "--bridge", "br-1panel", "--auth-user", "dockeruser", "--auth-pass-stdin", "--port", "24000", "--name", "1Panel 容器")
	if code != 0 {
		t.Fatalf("explicit credentials failed: %d %s", code, errOut)
	}
	if strings.Contains(out, dockerTestPass) || strings.Contains(errOut, dockerTestPass) {
		t.Fatalf("an explicitly supplied password must never be echoed:\n%s%s", out, errOut)
	}
	for _, want := range []string{"172.18.0.1:24000", "dockeruser", "http://dockeruser:<密码>@172.18.0.1:24000", "docker compose", "ufw", "不回显"} {
		if !strings.Contains(out, want) {
			t.Fatalf("human output lacks %q:\n%s", want, out)
		}
	}
	ep := findEndpointByListen(t, loadCfg(t, paths), "172.18.0.1")
	if ep.Auth.Password != dockerTestPass || ep.Auth.Username != "dockeruser" || ep.Port != 24000 || ep.Name != "1Panel 容器" {
		t.Fatalf("persisted endpoint mismatch: %+v", ep)
	}

	// JSON output must not carry the password either.
	withStdin(t, dockerTestPass+"\n")
	code, out, errOut = captureRun(t, env, "port", "add", "--docker", "--bridge", "br-1panel", "--auth-user", "dockeruser", "--auth-pass-stdin", "--port", "24001", "--json")
	if code != 0 {
		t.Fatalf("json run failed: %s", errOut)
	}
	res := decodeJSONOut(t, out)
	if _, ok := res["password"]; ok || res["password_generated"] != false || strings.Contains(out, dockerTestPass) {
		t.Fatalf("JSON must not contain a user supplied password: %s", out)
	}
}

func TestPortAddDockerListenLAN(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) { c.API.Listen = "127.0.0.1:0" })
	fakeInterfaces(t, nil, map[string]string{"eth0": "192.168.1.10/24"})

	code, out, errOut := captureRun(t, env, "port", "add", "--docker", "--listen", "192.168.1.10", "--json")
	if code != 0 {
		t.Fatalf("LAN listen failed: %d %s", code, errOut)
	}
	res := decodeJSONOut(t, out)
	if res["listen"] != "192.168.1.10" || res["port"] != float64(23334) || res["subnet"] != "192.168.1.0/24" || res["name"] != "局域网代理" {
		t.Fatalf("unexpected LAN result: %v", res)
	}
	fw, _ := res["firewall"].(map[string]any)
	if !strings.Contains(fw["ufw"].(string), "from 192.168.1.0/24 to 192.168.1.10 port 23334") {
		t.Fatalf("firewall hint must use the interface subnet: %v", fw)
	}
	_ = paths
}

func TestPortAddDockerErrors(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) { c.API.Listen = "127.0.0.1:0" })
	fakeInterfaces(t, nil, map[string]string{"eth0": "192.168.1.10/24"})

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"port", "add", "--docker"}, "未找到网桥 docker0"},
		{[]string{"port", "add", "--docker", "--bridge", "br-nope"}, "未找到网桥 br-nope"},
		{[]string{"port", "add", "--docker", "--listen", "127.0.0.1"}, "不能绑定回环地址"},
		{[]string{"port", "add", "--docker", "--listen", "0.0.0.0"}, "具体的网卡地址"},
		{[]string{"port", "add", "--docker", "--listen", "192.168.1.10", "--bridge", "docker0"}, "二选一"},
		{[]string{"port", "add", "--docker", "--listen", "192.168.1.10", "--protocol", "socks5"}, "mixed"},
		{[]string{"port", "add", "--docker", "--listen", "192.168.1.10", "--auth-user", "bad:name"}, "冒号"},
		{[]string{"port", "add", "--bridge", "docker0"}, "--bridge 只能与 --docker 一起使用"},
	}
	before := len(loadCfg(t, paths).Endpoints)
	for _, c := range cases {
		code, _, errOut := captureRun(t, env, c.args...)
		if code == 0 || !strings.Contains(errOut, c.want) {
			t.Fatalf("%v: want failure mentioning %q, got code=%d err=%q", c.args, c.want, code, errOut)
		}
	}
	if got := len(loadCfg(t, paths).Endpoints); got != before {
		t.Fatalf("failed invocations must not add ports (%d -> %d)", before, got)
	}
}

func TestMissingBridgeErrorMentionsDockerDesktopOnMac(t *testing.T) {
	err := missingBridgeError("docker0", false, "darwin")
	if !strings.Contains(err.Error(), "host.docker.internal") {
		t.Fatalf("macOS hint missing: %v", err)
	}
	err = missingBridgeError("docker0", false, "linux")
	if !strings.Contains(err.Error(), "systemctl start docker") || !strings.Contains(err.Error(), "--listen") {
		t.Fatalf("linux hint incomplete: %v", err)
	}
}

func TestPickDockerPortSkipsUsedAndBusy(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.API.Listen = "127.0.0.1:23334"
	cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{ID: "x", Port: 23335})
	p, err := pickDockerPort(cfg, "172.17.0.1", func(_ string, port int) bool { return port != 23336 })
	if err != nil || p != 23337 {
		t.Fatalf("want 23337, got %d %v", p, err)
	}
	if _, err := pickDockerPort(cfg, "172.17.0.1", func(string, int) bool { return false }); err == nil {
		t.Fatal("exhausted search must fail")
	}
}

func TestBuildDockerUsageNoProxyAndIPv6(t *testing.T) {
	ip, n := mustCIDR(t, "100.64.0.1/24")
	u := buildDockerUsage(dockerListenTarget{IP: ip, Subnet: subnetOf(n), Iface: "tailscale0"}, 23334, "user1", "", false)
	if !strings.HasSuffix(u.NoProxy, ",100.64.0.0/24") {
		t.Fatalf("non-RFC1918 subnet must be added to NO_PROXY: %q", u.NoProxy)
	}
	if u.ProxyURL != "" || strings.Contains(u.EnvExample, "user1:@") {
		t.Fatalf("no password may appear when it was not generated: %+v", u)
	}
	ip6, n6 := mustCIDR(t, "fd00::1/64")
	u = buildDockerUsage(dockerListenTarget{IP: ip6, Subnet: subnetOf(n6)}, 23334, "user1", "", false)
	if !strings.Contains(u.ProxyURLTemplate, "@[fd00::1]:23334") || !strings.Contains(u.Firewalld, `family="ipv6"`) {
		t.Fatalf("IPv6 formatting wrong: %+v", u)
	}
}
