package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	defaultDockerBridge   = "docker0"
	dockerPortSearchStart = 23334
	dockerPortSearchSpan  = 1000
	// dockerNoProxyBase keeps local and private-network traffic of containers off the proxy.
	dockerNoProxyBase = "localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
)

// dockerPortOptions are the `port add --docker` flags; zero values mean "not given".
type dockerPortOptions struct {
	Name          string
	Listen        string
	Bridge        string
	Protocol      string
	Port          int
	AuthUser      string
	AuthPass      string
	AuthPassGiven bool
	GroupID       string
	Nodes         string
}

// ifaceAddr is one address assigned to a local interface.
type ifaceAddr struct {
	Name string
	IP   net.IP
	Net  *net.IPNet
}

// listInterfaceAddrs lists local interface addresses (tests inject fake bridges).
var listInterfaceAddrs = func() ([]ifaceAddr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []ifaceAddr
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out = append(out, ifaceAddr{Name: iface.Name, IP: n.IP, Net: n})
			}
		}
	}
	return out, nil
}

// dockerPortFree reports whether host:port can be bound (tests inject a fake). Errors other than
// "address in use" (for example an address that is not assigned yet) do not rule the port out.
var dockerPortFree = func(host string, port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err == nil {
		_ = ln.Close()
		return true
	}
	return !errors.Is(err, syscall.EADDRINUSE)
}

// dockerListenTarget is where the new port listens.
type dockerListenTarget struct {
	IP     net.IP
	Subnet *net.IPNet // network of the interface owning IP (nil when unknown)
	Iface  string     // interface owning IP ("" when unknown)
}

func subnetOf(n *net.IPNet) *net.IPNet {
	if n == nil {
		return nil
	}
	return &net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}
}

// resolveDockerListen picks the listen address: --listen wins, else the IPv4 address of
// --bridge (default docker0).
func resolveDockerListen(o dockerPortOptions, goos string) (dockerListenTarget, error) {
	listen := strings.Trim(strings.TrimSpace(o.Listen), "[]")
	bridge := strings.TrimSpace(o.Bridge)
	if listen != "" && bridge != "" {
		return dockerListenTarget{}, errors.New("--listen 与 --bridge 只能二选一")
	}
	addrs, listErr := listInterfaceAddrs()

	if listen != "" {
		addr, err := netip.ParseAddr(listen)
		if err != nil {
			return dockerListenTarget{}, fmt.Errorf("无效的监听地址 %q（应为 IP，例如 192.168.1.10）", listen)
		}
		addr = addr.Unmap()
		switch {
		case addr.IsLoopback():
			return dockerListenTarget{}, errors.New("--docker 端口供容器或局域网设备使用，不能绑定回环地址（host 网络模式的容器可直接使用默认端口 127.0.0.1:23333）")
		case addr.IsUnspecified():
			return dockerListenTarget{}, errors.New("--docker 需要具体的网卡地址；确实要监听全部网卡请用：hs-prx port add --listen 0.0.0.0 --auth-user <用户> --auth-pass-stdin")
		}
		ip := net.IP(addr.AsSlice())
		t := dockerListenTarget{IP: ip}
		if listErr == nil {
			for _, a := range addrs {
				if a.IP.Equal(ip) {
					t.Subnet, t.Iface = subnetOf(a.Net), a.Name
					break
				}
			}
		}
		return t, nil
	}

	if bridge == "" {
		bridge = defaultDockerBridge
	}
	if listErr != nil {
		return dockerListenTarget{}, fmt.Errorf("读取本机网卡失败：%v", listErr)
	}
	found := false
	for _, a := range addrs {
		if a.Name != bridge {
			continue
		}
		found = true
		if v4 := a.IP.To4(); v4 != nil {
			return dockerListenTarget{IP: v4, Subnet: subnetOf(a.Net), Iface: bridge}, nil
		}
	}
	return dockerListenTarget{}, missingBridgeError(bridge, found, goos)
}

func missingBridgeError(bridge string, exists bool, goos string) error {
	var b strings.Builder
	if exists {
		fmt.Fprintf(&b, "网桥 %s 没有 IPv4 地址", bridge)
	} else {
		fmt.Fprintf(&b, "未找到网桥 %s", bridge)
	}
	if bridge == defaultDockerBridge {
		b.WriteString("：Docker 可能未安装或未运行。")
	} else {
		b.WriteString("。")
	}
	if goos == "darwin" {
		b.WriteString("\n  macOS 的 Docker Desktop 没有 docker0 网桥：容器内可直接用 host.docker.internal 访问本机 127.0.0.1 上的端口（例如 http://host.docker.internal:23333），无需添加专用端口。")
		b.WriteString("\n  给局域网设备使用：hs-prx port add --docker --listen <本机局域网 IP>")
		return errors.New(b.String())
	}
	b.WriteString("\n  · 启动 Docker 后重试：sudo systemctl start docker")
	b.WriteString("\n  · 容器在 compose / 1Panel 自建网络中：用 --bridge br-xxxx 指定该网络的网桥（ip -br addr 可查看）")
	b.WriteString("\n  · 给局域网设备使用：用 --listen <本机局域网 IP>（例如 192.168.1.10）")
	return errors.New(b.String())
}

// pickDockerPort returns the first free port from 23334 that no configured port or the API uses.
func pickDockerPort(cfg config.Config, host string, free func(host string, port int) bool) (int, error) {
	used := map[int]bool{}
	for _, ep := range cfg.Endpoints {
		used[ep.Port] = true
	}
	if p := listenPort(cfg.API.Listen); p > 0 {
		used[p] = true
	}
	for p := dockerPortSearchStart; p < dockerPortSearchStart+dockerPortSearchSpan && p <= 65535; p++ {
		if used[p] {
			continue
		}
		if free != nil && !free(host, p) {
			continue
		}
		return p, nil
	}
	return 0, fmt.Errorf("从 %d 起未找到可用端口，请用 --port 指定", dockerPortSearchStart)
}

// checkProxyUsername rejects names that cannot be carried in a proxy URL / Basic auth.
func checkProxyUsername(u string) error {
	if u == "" || len(u) > 64 {
		return errors.New("代理用户名不能为空且长度不能超过 64 个字符")
	}
	for _, r := range u {
		if r == ':' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("代理用户名不能包含冒号、空白或控制字符")
		}
	}
	return nil
}

// dockerNodeBinding decides the node queue like `port add`: --group, else --nodes; without
// either the new port follows ep-default (or the first port) so it works immediately.
func dockerNodeBinding(cfg config.Config, groupID, nodes string) (gid string, nids []string, desc string) {
	if g := strings.TrimSpace(groupID); g != "" {
		return g, []string{}, "分组 " + g
	}
	if strings.TrimSpace(nodes) != "" {
		for _, s := range strings.Split(nodes, ",") {
			if t := strings.TrimSpace(s); t != "" {
				nids = append(nids, t)
			}
		}
		return "", nids, fmt.Sprintf("指定的 %d 个节点", len(nids))
	}
	src, ok := cfg.FindEndpoint("ep-default")
	if !ok && len(cfg.Endpoints) > 0 {
		src, ok = cfg.Endpoints[0], true
	}
	if !ok {
		return "", []string{}, "未绑定节点（请用 hs-prx port bind 绑定）"
	}
	if src.GroupID != "" {
		return src.GroupID, []string{}, fmt.Sprintf("沿用 %s（分组 %s）", src.ID, src.GroupID)
	}
	nids = append([]string{}, src.NodeIDs...)
	if len(nids) == 0 {
		return "", nids, fmt.Sprintf("沿用 %s（当前未绑定节点，请用 hs-prx port bind 绑定）", src.ID)
	}
	return "", nids, fmt.Sprintf("沿用 %s（%d 个节点）", src.ID, len(nids))
}

// dockerUsage is the ready-to-paste guidance printed after the port is added.
type dockerUsage struct {
	ProxyURLTemplate string   `json:"proxy_url_template"`
	ProxyURL         string   `json:"proxy_url,omitempty"`
	NoProxy          string   `json:"no_proxy"`
	EnvExample       string   `json:"env_example"`
	DockerRunExample string   `json:"docker_run_example"`
	ComposeExample   string   `json:"compose_example"`
	UFW              string   `json:"ufw"`
	Firewalld        string   `json:"firewalld"`
	Notes            []string `json:"notes"`
}

// buildDockerUsage renders the proxy environment for containers. The password only appears
// when it was generated in this run (shown once); otherwise "<密码>" stands in for it.
func buildDockerUsage(t dockerListenTarget, port int, user, pass string, generated bool) dockerUsage {
	hostPort := net.JoinHostPort(t.IP.String(), strconv.Itoa(port))
	u := dockerUsage{
		ProxyURLTemplate: "http://" + url.User(user).String() + ":<密码>@" + hostPort,
	}
	effective := u.ProxyURLTemplate
	if generated {
		u.ProxyURL = "http://" + url.UserPassword(user, pass).String() + "@" + hostPort
		effective = u.ProxyURL
	}

	noProxy := dockerNoProxyBase
	if t.Subnet != nil && !coveredByPrivateRanges(t.Subnet) {
		noProxy += "," + t.Subnet.String()
	}
	u.NoProxy = noProxy

	vars := [][2]string{
		{"HTTP_PROXY", effective},
		{"HTTPS_PROXY", effective},
		{"ALL_PROXY", effective},
		{"NO_PROXY", noProxy},
	}
	var env, run, compose strings.Builder
	run.WriteString("docker run -d \\\n")
	compose.WriteString("services:\n  <服务名>:\n    environment:\n")
	for _, kv := range vars {
		fmt.Fprintf(&env, "%s=%s\n", kv[0], kv[1])
		fmt.Fprintf(&run, "  -e %s=\"%s\" \\\n", kv[0], kv[1])
		fmt.Fprintf(&compose, "      %s: \"%s\"\n", kv[0], kv[1])
	}
	run.WriteString("  <镜像名>\n")
	u.EnvExample = env.String()
	u.DockerRunExample = run.String()
	u.ComposeExample = compose.String()

	source := "<来源网段>"
	if t.Subnet != nil {
		source = t.Subnet.String()
	}
	family := "ipv4"
	if t.IP.To4() == nil {
		family = "ipv6"
	}
	u.UFW = fmt.Sprintf("sudo ufw allow from %s to %s port %d proto tcp", source, t.IP, port)
	u.Firewalld = fmt.Sprintf(`sudo firewall-cmd --permanent --add-rich-rule='rule family="%s" source address="%s" destination address="%s" port port="%d" protocol="tcp" accept' && sudo firewall-cmd --reload`, family, source, t.IP, port)

	u.Notes = []string{
		"密码含 @ : / # % 等特殊字符时需先做 URL 编码（例如 @ 写成 %40，: 写成 %3A）",
		"部分程序只读取小写变量（http_proxy / https_proxy / all_proxy / no_proxy），建议同时设置一份小写",
		"NO_PROXY 请再加上 compose 中其他服务的名称（例如 db,redis），避免容器之间的访问也走代理",
		"宿主机启用了 ufw / firewalld 时需放行来源网段访问该端口（命令见下）",
	}
	if t.Iface == defaultDockerBridge {
		u.Notes = append(u.Notes,
			"compose / 1Panel 自建网络（br-xxxx，常见 172.18～172.31 网段）里的容器同样通过该地址访问，防火墙放行的来源网段可放宽为 172.16.0.0/12",
			"开机时若 HS-PRX 先于 Docker 启动，该端口会在 docker0 出现后自动开始监听，其余端口不受影响")
	}
	return u
}

func coveredByPrivateRanges(n *net.IPNet) bool {
	for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		_, priv, _ := net.ParseCIDR(cidr)
		ones, _ := n.Mask.Size()
		pOnes, _ := priv.Mask.Size()
		if priv.Contains(n.IP) && ones >= pOnes {
			return true
		}
	}
	return false
}

func cmdPortAddDocker(ctx *cliContext, o dockerPortOptions) int {
	if p := strings.ToLower(strings.TrimSpace(o.Protocol)); p != "" && p != config.ProtocolMixed {
		return fail(errors.New("--docker 端口固定使用 mixed 协议（同时支持 HTTP 与 SOCKS5）"))
	}
	target, err := resolveDockerListen(o, runtime.GOOS)
	if err != nil {
		return fail(err)
	}
	user := strings.TrimSpace(o.AuthUser)
	if user == "" {
		user = config.RandomUsername()
	}
	if err := checkProxyUsername(user); err != nil {
		return fail(err)
	}
	pass := o.AuthPass
	generated := false
	if !o.AuthPassGiven {
		pass = config.RandomPassword(generatedPasswordLength)
		generated = true
	}

	var cfg config.Config
	live := true
	if err := ctx.apiDo(http.MethodGet, "/api/config", nil, &cfg); err != nil {
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		live = false
		if cfg, err = ctx.store.Load(); err != nil {
			return fail(err)
		}
	}

	port := o.Port
	if port == 0 {
		if port, err = pickDockerPort(cfg, target.IP.String(), dockerPortFree); err != nil {
			return fail(err)
		}
	} else if port < 1 || port > 65535 {
		return fail(fmt.Errorf("无效端口号：%d", port))
	}

	gid, nids, bindDesc := dockerNodeBinding(cfg, o.GroupID, o.Nodes)
	name := strings.TrimSpace(o.Name)
	if name == "" {
		if target.Iface == defaultDockerBridge || strings.HasPrefix(target.Iface, "br-") {
			name = "Docker 容器代理"
		} else {
			name = "局域网代理"
		}
	}
	ep := config.Endpoint{
		ID:       config.NewID("ep"),
		Name:     name,
		Protocol: config.ProtocolMixed,
		Listen:   target.IP.String(),
		Port:     port,
		Auth:     config.AuthConfig{Enabled: true, Username: user, Password: pass},
		GroupID:  gid,
		NodeIDs:  nids,
		Enabled:  true,
	}

	if live {
		var created config.Endpoint
		if err := ctx.apiDo(http.MethodPost, "/api/endpoints", ep, &created); err != nil {
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			live = false
		} else if created.ID != "" {
			ep.ID = created.ID
		}
	}
	if !live {
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.Endpoints = append(c.Endpoints, ep)
			return nil
		}); err != nil {
			return fail(err)
		}
	}

	usage := buildDockerUsage(target, port, user, pass, generated)
	if ctx.jsonOut {
		out := map[string]any{
			"id":                 ep.ID,
			"name":               ep.Name,
			"protocol":           ep.Protocol,
			"listen":             ep.Listen,
			"port":               ep.Port,
			"auth_enabled":       true,
			"username":           user,
			"password_generated": generated,
			"group_id":           ep.GroupID,
			"node_ids":           ep.NodeIDs,
			"node_binding":       bindDesc,
			"live_applied":       live,
			"proxy_url_template": usage.ProxyURLTemplate,
			"no_proxy":           usage.NoProxy,
			"env_example":        usage.EnvExample,
			"docker_run_example": usage.DockerRunExample,
			"compose_example":    usage.ComposeExample,
			"firewall":           map[string]string{"ufw": usage.UFW, "firewalld": usage.Firewalld},
			"notes":              usage.Notes,
		}
		if target.Iface != "" {
			out["interface"] = target.Iface
		}
		if target.Subnet != nil {
			out["subnet"] = target.Subnet.String()
		}
		if generated {
			out["password"] = pass
			out["proxy_url"] = usage.ProxyURL
		}
		return printJSON(out)
	}

	where := ep.Listen + ":" + strconv.Itoa(ep.Port)
	if target.Iface != "" {
		where += "，网卡 " + target.Iface
	}
	fmt.Printf("已添加代理端口 %s「%s」：%s（mixed，已强制开启账号密码认证）\n", ep.ID, ep.Name, where)
	if !live {
		fmt.Println("  服务未运行：已写入配置，下次启动服务后生效")
	}
	fmt.Printf("  用户名：%s\n", user)
	if generated {
		fmt.Printf("  密码：%s（自动生成，只显示这一次，请立即保存；之后可用 hs-prx port set %s --auth-pass-stdin 修改）\n", pass, ep.ID)
	} else {
		fmt.Println("  密码：使用你提供的密码（不回显）")
	}
	fmt.Printf("  节点队列：%s\n", bindDesc)
	fmt.Println()
	fmt.Printf("在容器（或局域网设备）中使用，代理地址：%s\n", usage.ProxyURLTemplate)
	fmt.Println("  环境变量：")
	printIndented(usage.EnvExample, "    ")
	fmt.Println("  docker run：")
	printIndented(usage.DockerRunExample, "    ")
	fmt.Println("  docker compose：")
	printIndented(usage.ComposeExample, "    ")
	fmt.Println("注意：")
	for _, n := range usage.Notes {
		fmt.Println("  · " + n)
	}
	fmt.Println("  ufw：      " + usage.UFW)
	fmt.Println("  firewalld：" + usage.Firewalld)
	return 0
}

func printIndented(text, indent string) {
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		fmt.Println(indent + line)
	}
}
