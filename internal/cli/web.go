package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
)

// defaultWebListenPort is the conventional management port used when a loopback listener has
// to be chosen from scratch. Tests override it so they never touch the host's real port.
var defaultWebListenPort = 23330

// generatedPasswordLength is the length of passwords the CLI generates on the user's behalf.
const generatedPasswordLength = 16

// placeholderDomain is used by `web proxy-config` when no domain is declared yet.
const placeholderDomain = "panel.example.com"

// stringListFlag collects a repeatable string flag (e.g. --domain a --domain b).
type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }

func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func isLoopbackHostName(h string) bool {
	h = strings.Trim(strings.TrimSpace(h), "[]")
	if h == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.Unmap().IsLoopback()
}

func listenIsLoopback(listen string) bool {
	h, _, err := net.SplitHostPort(strings.TrimSpace(listen))
	return err == nil && isLoopbackHostName(h)
}

func listenPort(listen string) int {
	_, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// parseDomainArgs accepts domains given as repeated arguments and/or comma separated lists
// and returns cleaned, de-duplicated hostnames.
func parseDomainArgs(vals []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, v := range vals {
		for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			h, err := config.CleanPublicHost(part)
			if err != nil {
				return nil, err
			}
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

func mergeHosts(cur, add []string) []string {
	out := append([]string{}, cur...)
	for _, h := range add {
		dup := false
		for _, c := range out {
			if c == h {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, h)
		}
	}
	return out
}

func removeHosts(cur, rm []string) (next, removed []string) {
	drop := map[string]bool{}
	for _, h := range rm {
		drop[h] = true
	}
	next = []string{}
	for _, h := range cur {
		if drop[h] {
			removed = append(removed, h)
			continue
		}
		next = append(next, h)
	}
	return next, removed
}

// proxySnippets holds ready-to-paste reverse proxy configuration for the declared domains.
type proxySnippets struct {
	Nginx    string
	Caddy    string
	OnePanel string
}

// buildReverseProxySnippets renders Nginx / Caddy configuration and 1Panel steps that put
// HTTPS in front of the loopback management listener. The UI keeps an SSE stream open, so
// buffering must be off and read timeouts generous; Host and X-Forwarded-* are passed so the
// server can validate the declared domain, mark cookies Secure and throttle by real client IP.
//
// upstream is the host:port the proxy should connect to (see proxyUpstream).
func buildReverseProxySnippets(domains []string, upstream string) proxySnippets {
	if len(domains) == 0 {
		domains = []string{placeholderDomain}
	}
	if strings.TrimSpace(upstream) == "" {
		upstream = proxyUpstream("")
	}
	names := strings.Join(domains, " ")
	first := domains[0]

	var ng strings.Builder
	fmt.Fprintf(&ng, `# Nginx：%s → http://%s（证书路径请按实际填写）
server {
    listen 80;
    server_name %s;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name %s;

    ssl_certificate     /etc/letsencrypt/live/%s/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/%s/privkey.pem;

    client_max_body_size 8m;

    location / {
        proxy_pass http://%s;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        # 界面通过 SSE 长连接推送实时状态：必须关闭缓冲并放宽超时
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
`, strings.Join(domains, ", "), upstream, names, names, first, first, upstream)

	var cd strings.Builder
	fmt.Fprintf(&cd, `# Caddyfile：Caddy 自动申请并续期 HTTPS 证书，并自动传递 Host 与 X-Forwarded-* 头
%s {
    reverse_proxy %s {
        # 界面通过 SSE 长连接推送实时状态：立即转发，不做缓冲
        flush_interval -1
    }
}
`, strings.Join(domains, ", "), upstream)

	var op strings.Builder
	fmt.Fprintf(&op, `1Panel 面板操作：
  1. 「网站」→「创建网站」→「反向代理」：主域名填 %s`, first)
	if len(domains) > 1 {
		fmt.Fprintf(&op, `（其余域名 %s 填入「其他域名」）`, strings.Join(domains[1:], " "))
	}
	fmt.Fprintf(&op, `，代理地址填 http://%s
  2. 进入该网站的「HTTPS」页，申请或选择证书并启用 HTTPS，建议开启「HTTP 自动跳转 HTTPS」
  3. 打开「反向代理」→「源文」，确认 location 中包含以下配置（界面依赖 SSE 长连接，缺少会导致实时数据不刷新）：
       proxy_http_version 1.1;
       proxy_buffering off;
       proxy_read_timeout 3600s;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
       proxy_set_header X-Forwarded-Proto $scheme;
  4. 仅支持 OpenResty 以 host 网络运行（1Panel 默认如此）并反向代理到 127.0.0.1：服务端只信任来自本机回环的转发头。
     若你的 OpenResty 改成了容器桥接网络，请在 1Panel「应用商店 → 已安装 → OpenResty」中改回 host 网络，
     否则无法识别 HTTPS 与真实来源，经域名登录会被拒绝
`, upstream)

	return proxySnippets{Nginx: ng.String(), Caddy: cd.String(), OnePanel: op.String()}
}

// proxyUpstream turns the API listen address into the address a reverse proxy on this host
// should connect to: wildcard binds and localhost map to 127.0.0.1; a specific address
// (127.0.0.1, ::1, a LAN address, ...) is used as is, since only that address accepts.
func proxyUpstream(listen string) string {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(listen))
	port, _ := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		host, port = "", defaultWebListenPort
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "localhost" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// sshTunnelTarget returns the remote side of an SSH -L forward for a loopback listener, in
// ssh(1) syntax: the actually bound address, with IPv6 literals in brackets ("[::1]:23330").
func sshTunnelTarget(listen string) (host string, port int) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	port, _ = strconv.Atoi(p)
	if err != nil || port <= 0 {
		return "127.0.0.1", defaultWebListenPort
	}
	h = strings.Trim(h, "[]")
	switch {
	case h == "" || h == "localhost" || h == "0.0.0.0":
		h = "127.0.0.1"
	case h == "::":
		h = "[::1]"
	case strings.Contains(h, ":"):
		h = "[" + h + "]"
	}
	return h, port
}

// sshTunnelCommand builds the command an administrator runs on their own computer to reach
// the loopback-only listener, e.g. "ssh -N -L 23330:127.0.0.1:23330 <用户>@<服务器地址>".
func sshTunnelCommand(listen string) string {
	host, port := sshTunnelTarget(listen)
	p := strconv.Itoa(port)
	return "ssh -N -L " + p + ":" + host + ":" + p + " <用户>@<服务器地址>"
}

func printProxySnippets(domains []string, upstream string) {
	sn := buildReverseProxySnippets(domains, upstream)
	fmt.Println()
	fmt.Println("—— Nginx 反向代理配置（可直接粘贴）——")
	fmt.Print(sn.Nginx)
	fmt.Println()
	fmt.Println("—— Caddy 反向代理配置（可直接粘贴）——")
	fmt.Print(sn.Caddy)
	fmt.Println()
	fmt.Print(sn.OnePanel)
	fmt.Println()
	fmt.Println("要点：反向代理到 http://" + upstream + "，务必启用 HTTPS 并传递 X-Forwarded-Proto；经反代访问时必须已设置登录凭据，否则请求会被拒绝。")
}

func addSnippetFields(out map[string]any, domains []string, upstream string) {
	sn := buildReverseProxySnippets(domains, upstream)
	out["nginx_snippet"] = sn.Nginx
	out["caddy_snippet"] = sn.Caddy
	out["onepanel_guide"] = sn.OnePanel
}

// pickWebUsername decides the login name: an explicit flag wins, an existing account is kept,
// otherwise the user is asked on an interactive terminal (Enter = random) or a neutral random
// name is generated.
func pickWebUsername(current, flagUser string, allowPrompt bool) (string, error) {
	if u := strings.TrimSpace(flagUser); u != "" {
		if err := config.CheckWebUsername(u); err != nil {
			return "", err
		}
		return u, nil
	}
	if u := strings.TrimSpace(current); u != "" {
		return u, nil
	}
	if allowPrompt && stdinIsTerminal() {
		in, err := promptLine("设置 Web 登录用户名（直接回车随机生成）：")
		if err == nil {
			if u := strings.TrimSpace(in); u != "" {
				if err := config.CheckWebUsername(u); err != nil {
					return "", err
				}
				return u, nil
			}
		}
	}
	return config.RandomUsername(), nil
}

// webBootstrap describes credentials created by ensureRandomWebConfig during this run.
type webBootstrap struct {
	Username string
	Password string // only set when it was generated just now
}

// ensureRandomWebConfig backs `serve --web-random`: it guarantees that Web credentials and an
// API token exist so a headless first start is immediately usable and printable. It never
// changes the listen address (existing installs keep theirs, fresh ones stay on the loopback
// default) and leaves existing accounts untouched. It returns nil when nothing was generated.
func ensureRandomWebConfig(ctx *cliContext) (*webBootstrap, error) {
	cfg, err := ctx.store.Load()
	if err != nil {
		return nil, err
	}
	if cfg.API.HasWebCredentials() {
		return nil, nil
	}
	if readRuntimeAPIListen(ctx.paths) != "" {
		// Another instance owns the config right now; writing behind its back could be
		// overwritten by it. serve will wait for / refuse that instance anyway.
		return nil, nil
	}
	user, err := pickWebUsername(cfg.API.WebUsername, "", true)
	if err != nil {
		return nil, err
	}
	pass := config.RandomPassword(generatedPasswordLength)
	cfg.API.WebUsername = user
	cfg.API.WebPassword = pass // hashed by Normalize inside Save; never stored in clear
	cfg.API.SetWebUIEnabled(true)
	if strings.TrimSpace(cfg.API.Token) == "" {
		cfg.API.Token = config.RandomSecret(16)
	}
	if err := ctx.store.Save(cfg); err != nil {
		return nil, err
	}
	return &webBootstrap{Username: user, Password: pass}, nil
}

// printBootstrapCredentials reports credentials generated by `serve --web-random` during this
// start. The password is shown only when stdout is an interactive terminal; under systemd,
// launchd or a container the output lands in persistent logs, so only the username is printed
// together with how to set a password. live is the API config actually in effect.
func printBootstrapCredentials(w io.Writer, b *webBootstrap, live config.APIConfig, showSecret bool) {
	if b == nil {
		return
	}
	if live.WebUsername != b.Username || !config.VerifyPassword(live.WebPasswordHash, b.Password) {
		fmt.Fprintln(w, "  Web 登录凭据在启动期间已被其他操作修改，请在终端执行 hs-prx web passwd 重新设置密码")
		return
	}
	if !showSecret {
		fmt.Fprintf(w, "  已生成登录账号 %s；请在终端执行 hs-prx web passwd 设置/查看新密码\n", b.Username)
		return
	}
	fmt.Fprintln(w, "  已自动生成 Web 登录凭据（密码只显示这一次，请立即妥善保存；之后可用 hs-prx web passwd 重置）：")
	fmt.Fprintf(w, "    登录账号：%s\n", b.Username)
	fmt.Fprintf(w, "    登录密码：%s\n", b.Password)
}

// printRemoteAccessHints explains how to reach a loopback-only listener from elsewhere.
func printRemoteAccessHints(listen string, indent string) {
	_, port := sshTunnelTarget(listen)
	fmt.Printf("%s远程管理（推荐 SSH 隧道）：在你自己的电脑上执行\n", indent)
	fmt.Printf("%s    %s\n", indent, sshTunnelCommand(listen))
	fmt.Printf("%s  然后在浏览器打开 http://127.0.0.1:%d（若本机该端口已被占用，把第一个端口换成任意空闲端口）\n", indent, port)
	fmt.Printf("%s绑定域名走 HTTPS 反向代理：hs-prx web enable --domain <你的域名>\n", indent)
}

func printPlainHTTPWarning(listen string) {
	fmt.Printf("  警告：Web 管理界面正以明文 HTTP 监听 %s，登录密码与会话 Cookie 会在网络中明文传输，可能被窃听或篡改。\n", listen)
	fmt.Println("        更安全的做法：改为仅本机监听（hs-prx web enable --listen 127.0.0.1），通过 SSH 隧道访问，或配置 HTTPS 反向代理（hs-prx web enable --domain <你的域名>）。")
}

func webUsage() {
	fmt.Fprint(os.Stderr, `用法：hs-prx web <子命令> [参数]
  info                              查看 Web 状态、访问地址与登录账号（不显示密码与令牌）
  on | off                          即时开关外部浏览器访问（桌面端与命令行不受影响）
  enable [--listen 127.0.0.1] [--public] [--port 端口] [--domain 域名]...
         [--user 账号] [--pass-stdin | --pass-file 文件] [--rotate-token]
                                    开启 Web 管理（默认仅本机 127.0.0.1；--public 等同 --listen 0.0.0.0）
  passwd [--user 账号] [--pass-stdin | --pass-file 文件]
                                    修改登录账号或密码（不提供密码则自动生成并只显示这一次）
  domain <ls|add|rm|clear> [域名...] 管理经 HTTPS 反向代理访问的对外域名（可逗号分隔）
  proxy-config [--domain 域名]       重新打印 Nginx / Caddy 反代配置与 1Panel 操作说明
  token [--show | --rotate]         查看是否已设置 API 令牌；--show 显示令牌，--rotate 轮换令牌
  disable [--disable-ui]            关闭远程访问并切回仅本机监听
  rotate-token                      兼容旧命令，等同 web token --rotate
密码参数推荐 --pass-stdin（从标准输入读取一行）或 --pass-file（读取文件第一行）；
--pass <密码> 仍可用，但会留在 shell 历史与进程列表中。
`)
}

func cmdWeb(ctx *cliContext, args []string) int {
	sub := "info"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}

	switch sub {
	case "info", "status":
		return cmdWebInfo(ctx)
	case "on", "off":
		return cmdWebToggle(ctx, sub == "on")
	case "enable":
		return cmdWebEnable(ctx, rest)
	case "passwd", "set-auth":
		return cmdWebPasswd(ctx, rest)
	case "disable":
		return cmdWebDisable(ctx, rest)
	case "domain", "domains":
		return cmdWebDomain(ctx, rest)
	case "proxy-config":
		return cmdWebProxyConfig(ctx, rest)
	case "token":
		return cmdWebToken(ctx, rest)
	case "rotate-token":
		return cmdWebToken(ctx, []string{"--rotate"})
	case "help", "-h", "--help":
		webUsage()
		return 0
	default:
		webUsage()
		return 2
	}
}

func cmdWebInfo(ctx *cliContext) int {
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	listen := cfg.API.Listen
	if rt := readRuntimeAPIListen(ctx.paths); rt != "" {
		listen = rt
	}
	portNum := listenPort(listen)
	urls := buildAccessibleWebURLs(listen)
	remoteEnabled := !listenIsLoopback(listen)
	webUIEnabled := cfg.API.IsWebUIEnabled()
	hosts := cfg.API.PublicHosts
	if hosts == nil {
		hosts = []string{}
	}
	info := map[string]any{
		"web_ui_enabled":   webUIEnabled,
		"listen":           listen,
		"port":             portNum,
		"remote_enabled":   remoteEnabled,
		"web_auth_enabled": cfg.API.HasWebCredentials(),
		"username":         cfg.API.WebUsername,
		"token_protected":  strings.TrimSpace(cfg.API.Token) != "",
		"urls":             urls,
		"public_hosts":     hosts,
	}
	if ctx.jsonOut {
		return printJSON(info)
	}
	uiState := "已开启"
	if !webUIEnabled {
		uiState = "已关闭"
		if runtime.GOOS == "darwin" && cfg.API.WebUIEnabled == nil {
			uiState = "已关闭（macOS 默认）"
		}
	}
	fmt.Printf("Web 管理界面：%s · 监听：%s（远程访问：%v · 账号密码认证：%v）\n",
		uiState, listen, remoteEnabled, cfg.API.HasWebCredentials())
	if webUIEnabled {
		for _, u := range urls {
			fmt.Printf("  访问地址：%s\n", u)
		}
		for _, h := range hosts {
			fmt.Printf("  对外域名：https://%s\n", h)
		}
	} else {
		fmt.Println("  如需开启外部浏览器访问，可执行：hs-prx web on（本机）或 hs-prx web enable")
	}
	if cfg.API.HasWebCredentials() {
		fmt.Printf("  登录账号：%s\n", cfg.API.WebUsername)
		fmt.Println("  登录密码：已设置（出于安全不再显示；忘记密码可执行 hs-prx web passwd 重置）")
	}
	if strings.TrimSpace(cfg.API.Token) != "" {
		fmt.Println("  API 令牌：已设置（命令行自动读取；外部脚本需要时执行 hs-prx web token --show）")
	}
	if webUIEnabled && !remoteEnabled && portNum > 0 {
		printRemoteAccessHints(listen, "  ")
	}
	if webUIEnabled && remoteEnabled {
		printPlainHTTPWarning(listen)
	}
	return 0
}

func cmdWebToggle(ctx *cliContext, enable bool) int {
	var apiRes map[string]any
	apiErr := ctx.apiDo(http.MethodPut, "/api/web", map[string]bool{"enabled": enable}, &apiRes)
	if apiErr == nil {
		msg := "已开启 Web 管理界面（立即生效）"
		if !enable {
			msg = "已关闭 Web 管理界面（立即生效，桌面端客户端与命令行不受影响）"
		}
		return printResult(ctx, apiRes, msg)
	}
	if !isDaemonUnreachable(apiErr) {
		return fail(apiErr)
	}
	var savedListen string
	if err := ctx.mutateOffline(func(c *config.Config) error {
		if enable && runtime.GOOS == "windows" && !c.API.HasAuth() {
			return errors.New("Windows 下开启外部 Web 管理界面前必须先设置登录凭据，请执行：hs-prx web enable")
		}
		c.API.SetWebUIEnabled(enable)
		savedListen = c.API.Listen
		return nil
	}); err != nil {
		return fail(err)
	}
	msg := "已开启 Web 管理界面（离线写入，启动服务后生效）"
	if !enable {
		msg = "已关闭 Web 管理界面（离线写入，启动服务后生效）"
	}
	return printResult(ctx, map[string]any{"web_ui_enabled": enable, "listen": savedListen, "live_reloaded": false}, msg)
}

// portBindable reports whether port can be used for the API listener on host. The port the
// running daemon already listens on counts as available (it is ours).
func portBindable(ctx *cliContext, host string, port int) bool {
	if rt := readRuntimeAPIListen(ctx.paths); rt != "" && listenPort(rt) == port {
		return true
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// chooseWebListen applies the listen policy of `web enable`:
//   - an explicit --listen / --public wins;
//   - otherwise an existing non-loopback listener is kept as is (upgrades never change it);
//   - otherwise the API binds 127.0.0.1.
//
// Ports: an explicit --port wins; a loopback target keeps its current loopback port, else
// uses the default port, falling back to a random one on conflict; a non-loopback target keeps
// its current non-loopback port, else gets a random port.
func chooseWebListen(ctx *cliContext, cfg config.Config, listenFlag string, public bool, portFlag int) (string, error) {
	listenFlag = strings.Trim(strings.TrimSpace(listenFlag), "[]")
	if public {
		if listenFlag != "" && listenFlag != "0.0.0.0" {
			return "", fmt.Errorf("--public 与 --listen %s 冲突", listenFlag)
		}
		listenFlag = "0.0.0.0"
	}
	curHost, curPortStr, splitErr := net.SplitHostPort(strings.TrimSpace(cfg.API.Listen))
	curHost = strings.Trim(curHost, "[]")
	curPort, _ := strconv.Atoi(curPortStr)
	curLoop := splitErr == nil && isLoopbackHostName(curHost)
	curRemote := splitErr == nil && !curLoop

	host := listenFlag
	if host == "" {
		if curRemote {
			host = curHost
		} else {
			host = "127.0.0.1"
		}
	}
	if host != "localhost" && host != "" { // "" (e.g. a stored ":18080") means all interfaces
		if _, err := netip.ParseAddr(host); err != nil {
			return "", fmt.Errorf("无效的监听地址 %q（应为 IP，例如 127.0.0.1 或 0.0.0.0）", host)
		}
	}
	targetLoop := isLoopbackHostName(host)

	used := map[int]bool{}
	for _, ep := range cfg.Endpoints {
		used[ep.Port] = true
	}

	port := portFlag
	switch {
	case port != 0:
	case targetLoop:
		if curLoop && curPort > 0 {
			port = curPort
		} else if !used[defaultWebListenPort] && portBindable(ctx, host, defaultWebListenPort) {
			port = defaultWebListenPort
		}
	default:
		if curRemote && curPort > 0 && !used[curPort] {
			port = curPort
		}
	}
	if port == 0 {
		p, err := pickRandomAvailablePort(host, used)
		if err != nil {
			return "", err
		}
		port = p
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("无效端口号：%d", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

// syncConfigLiveOrOffline pushes cfg to the running daemon (so its in-memory copy never
// clobbers the change later) or, when no daemon is reachable, writes it to disk.
func syncConfigLiveOrOffline(ctx *cliContext, cfg config.Config) (liveSynced bool, liveListen string, err error) {
	var curSnap app.StatusSnapshot
	pingErr := ctx.apiDo(http.MethodGet, "/api/status", nil, &curSnap)
	if pingErr == nil {
		var putRes config.Config
		if putErr := ctx.apiDo(http.MethodPut, "/api/config", cfg, &putRes); putErr != nil {
			return false, "", putErr
		}
		return true, curSnap.APIListen, nil
	}
	if !isDaemonUnreachable(pingErr) {
		return false, "", pingErr
	}
	if err := ctx.store.Save(cfg); err != nil {
		return false, "", err
	}
	return false, "", nil
}

func cmdWebEnable(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("web enable", flag.ContinueOnError)
	listenHost := fs.String("listen", "", "绑定地址（默认 127.0.0.1 仅本机；已是非回环监听时保持不变；0.0.0.0 表示所有网卡）")
	public := fs.Bool("public", false, "监听所有网卡（等同 --listen 0.0.0.0，明文 HTTP，需自行承担风险）")
	port := fs.Int("port", 0, "监听端口（0 表示自动选择）")
	var domains stringListFlag
	fs.Var(&domains, "domain", "经 HTTPS 反向代理访问的对外域名（可重复或逗号分隔）")
	userFlag := fs.String("user", "", "Web 登录用户名（新安装留空：终端中询问，回车或非交互时随机生成）")
	passFlag := fs.String("pass", "", "Web 登录密码（兼容旧用法：会留在 shell 历史与进程列表中，推荐 --pass-stdin / --pass-file）")
	passStdin := fs.Bool("pass-stdin", false, "从标准输入读取登录密码（推荐）")
	passFile := fs.String("pass-file", "", "从文件第一行读取登录密码（推荐）")
	rotateToken := fs.Bool("rotate-token", false, "强制重新生成 API 访问令牌")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"rotate-token": true, "public": true, "pass-stdin": true}); err != nil {
		return 2
	}
	newPass, passProvided, err := resolveSecretFlag(*passFlag, *passStdin, *passFile)
	if err != nil {
		return fail(err)
	}
	if passProvided {
		if err := config.CheckNewPassword(newPass); err != nil {
			return fail(err)
		}
	}
	addDomains, err := parseDomainArgs(domains)
	if err != nil {
		return fail(err)
	}

	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	listen, err := chooseWebListen(ctx, cfg, *listenHost, *public, *port)
	if err != nil {
		return fail(err)
	}
	cfg.API.Listen = listen
	cfg.API.SetWebUIEnabled(true)

	user, err := pickWebUsername(cfg.API.WebUsername, *userFlag, !*passStdin)
	if err != nil {
		return fail(err)
	}
	cfg.API.WebUsername = user
	generatedPass := ""
	switch {
	case passProvided:
		cfg.API.WebPassword = newPass
	case cfg.API.WebPasswordHash == "":
		generatedPass = config.RandomPassword(generatedPasswordLength)
		cfg.API.WebPassword = generatedPass
	}
	tokenRotated := false
	if strings.TrimSpace(cfg.API.Token) == "" || *rotateToken {
		cfg.API.Token = config.RandomSecret(16)
		tokenRotated = true
	}
	cfg.API.PublicHosts = mergeHosts(cfg.API.PublicHosts, addDomains)

	liveSynced, liveListen, err := syncConfigLiveOrOffline(ctx, cfg)
	if err != nil {
		return fail(err)
	}

	chosenPort := listenPort(listen)
	loopback := listenIsLoopback(listen)
	urls := buildAccessibleWebURLs(listen)
	hosts := cfg.API.PublicHosts
	if hosts == nil {
		hosts = []string{}
	}
	out := map[string]any{
		"web_ui_enabled":     true,
		"listen":             listen,
		"port":               chosenPort,
		"remote_enabled":     !loopback,
		"web_auth_enabled":   true,
		"username":           user,
		"password_generated": generatedPass != "",
		"token_protected":    true,
		"token_rotated":      tokenRotated,
		"live_synced":        liveSynced,
		"urls":               urls,
		"public_hosts":       hosts,
	}
	if generatedPass != "" {
		out["password"] = generatedPass
	}
	if loopback {
		out["ssh_tunnel"] = sshTunnelCommand(listen)
	}
	if len(addDomains) > 0 {
		addSnippetFields(out, addDomains, proxyUpstream(listen))
	}
	if ctx.jsonOut {
		return printJSON(out)
	}

	if loopback {
		fmt.Printf("已开启 Web 管理界面：%s（仅本机可访问，外网无法直接连接）\n", listen)
	} else {
		fmt.Printf("已开启远程 Web 管理界面：%s\n", listen)
	}
	if liveSynced && liveListen != "" && liveListen != listen {
		fmt.Printf("  提示：后台服务当前监听 %s，Web 开关、账号密码与域名已即时同步；监听地址变更需重启服务后生效\n", liveListen)
	} else if !liveSynced {
		fmt.Println("  提示：未检测到运行中的后台服务，配置已写入磁盘，启动服务后生效")
	}
	for _, u := range urls {
		fmt.Printf("  管理地址：%s\n", u)
	}
	for _, h := range hosts {
		fmt.Printf("  对外域名：https://%s\n", h)
	}
	fmt.Printf("  登录账号：%s\n", user)
	switch {
	case generatedPass != "":
		fmt.Printf("  登录密码：%s（自动生成，只显示这一次，请立即妥善保存）\n", generatedPass)
	case passProvided:
		fmt.Println("  登录密码：已按你提供的值设置（不回显）")
	default:
		fmt.Println("  登录密码：沿用现有密码（不显示；如需重置：hs-prx web passwd）")
	}
	if tokenRotated {
		fmt.Println("  API 令牌：已生成新令牌（命令行自动读取；外部脚本需要时执行 hs-prx web token --show）")
	}
	fmt.Println("  修改账号密码：hs-prx web passwd --user <新账号> --pass-stdin（也可在 Web「设置」页修改）")
	if loopback {
		printRemoteAccessHints(listen, "  ")
	} else {
		printPlainHTTPWarning(listen)
		fmt.Printf("  防火墙提示：请确保系统防火墙与云服务器安全组已放行 TCP 端口 %d\n", chosenPort)
		if len(hosts) > 0 {
			fmt.Println("  已声明对外域名：建议执行 hs-prx web enable --listen 127.0.0.1，只允许经 HTTPS 反向代理访问")
		}
	}
	if len(addDomains) > 0 {
		printProxySnippets(addDomains, proxyUpstream(listen))
	}
	return 0
}

func cmdWebPasswd(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("web passwd", flag.ContinueOnError)
	userFlag := fs.String("user", "", "新的 Web 登录用户名（留空保持当前用户名）")
	passFlag := fs.String("pass", "", "新的 Web 登录密码（兼容旧用法：会留在 shell 历史与进程列表中，推荐 --pass-stdin / --pass-file）")
	passStdin := fs.Bool("pass-stdin", false, "从标准输入读取新密码（推荐）")
	passFile := fs.String("pass-file", "", "从文件第一行读取新密码（推荐）")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"pass-stdin": true}); err != nil {
		return 2
	}
	newPass, passProvided, err := resolveSecretFlag(*passFlag, *passStdin, *passFile)
	if err != nil {
		return fail(err)
	}
	if passProvided {
		if err := config.CheckNewPassword(newPass); err != nil {
			return fail(err)
		}
	}
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	nextUser, err := pickWebUsername(cfg.API.WebUsername, *userFlag, !*passStdin)
	if err != nil {
		return fail(err)
	}
	generated := ""
	if !passProvided {
		generated = config.RandomPassword(generatedPasswordLength)
		newPass = generated
	}

	report := func(live bool) int {
		out := map[string]any{
			"username":           nextUser,
			"password_generated": generated != "",
			"live_reloaded":      live,
		}
		if generated != "" {
			out["password"] = generated
		}
		if ctx.jsonOut {
			return printJSON(out)
		}
		if live {
			fmt.Println("Web 登录账号密码已更新并立即生效（已有浏览器会话需重新登录）")
		} else {
			fmt.Println("Web 登录账号密码已更新（离线写入，启动服务后生效）")
		}
		fmt.Printf("  登录账号：%s\n", nextUser)
		if generated != "" {
			fmt.Printf("  登录密码：%s（自动生成，只显示这一次，请立即妥善保存）\n", generated)
		} else {
			fmt.Println("  登录密码：已按你提供的值设置（不回显）")
		}
		return 0
	}

	// Hot-update the running daemon first so existing browser sessions are revoked at once.
	var apiRes map[string]any
	apiErr := ctx.apiDo(http.MethodPut, "/api/auth/credentials", map[string]string{
		"username":     nextUser,
		"new_password": newPass,
	}, &apiRes)
	if apiErr == nil {
		return report(true)
	}
	if !isDaemonUnreachable(apiErr) {
		return fail(apiErr)
	}
	if err := ctx.mutateOffline(func(c *config.Config) error {
		c.API.WebUsername = nextUser
		c.API.WebPassword = newPass // hashed by Normalize before it reaches the disk
		return nil
	}); err != nil {
		return fail(err)
	}
	return report(false)
}

func cmdWebDisable(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("web disable", flag.ContinueOnError)
	disableUI := fs.Bool("disable-ui", false, "同时彻底关闭静态 Web 管理页面（仅保留命令行 / API）")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"disable-ui": true}); err != nil {
		return 2
	}
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	cfg.API.Listen = "127.0.0.1:23330"
	if *disableUI {
		cfg.API.SetWebUIEnabled(false)
	}
	liveSynced, _, err := syncConfigLiveOrOffline(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	actualUIEnabled := cfg.API.IsWebUIEnabled()
	msg := "已关闭远程 Web 访问并切回仅本机监听（127.0.0.1:23330），重启服务后生效"
	if *disableUI {
		if liveSynced {
			msg = "已立即关闭 Web 管理页面（仅保留本机 CLI / API；监听地址变更需重启服务生效）"
		} else {
			msg = "已彻底关闭 Web 管理页面（仅保留本机 CLI / API），重启服务后生效"
		}
	}
	return printResult(ctx, map[string]any{
		"listen":          cfg.API.Listen,
		"remote_enabled":  false,
		"web_ui_enabled":  actualUIEnabled,
		"web_ui_disabled": !actualUIEnabled,
		"live_synced":     liveSynced,
	}, msg)
}

// currentPublicHosts reads the declared hosts from the running daemon, or from disk when no
// daemon is reachable. live reports which source answered.
func currentPublicHosts(ctx *cliContext) (hosts []string, live bool, cfg config.Config, err error) {
	cfg, err = ctx.store.Load()
	if err != nil {
		return nil, false, cfg, err
	}
	var res struct {
		PublicHosts []string `json:"public_hosts"`
	}
	apiErr := ctx.apiDo(http.MethodGet, "/api/web/domains", nil, &res)
	if apiErr == nil {
		return res.PublicHosts, true, cfg, nil
	}
	if !isDaemonUnreachable(apiErr) {
		return nil, false, cfg, apiErr
	}
	return append([]string{}, cfg.API.PublicHosts...), false, cfg, nil
}

func savePublicHosts(ctx *cliContext, hosts []string, live bool) ([]string, error) {
	if hosts == nil {
		hosts = []string{}
	}
	if live {
		var res struct {
			PublicHosts []string `json:"public_hosts"`
		}
		if err := ctx.apiDo(http.MethodPut, "/api/web/domains", map[string]any{"public_hosts": hosts}, &res); err != nil {
			return nil, err
		}
		return res.PublicHosts, nil
	}
	var saved []string
	err := ctx.mutateOffline(func(c *config.Config) error {
		c.API.PublicHosts = hosts
		saved = hosts
		return nil
	})
	return saved, err
}

// webAPIUpstream is the reverse proxy upstream for the live listener (or the configured one).
func webAPIUpstream(ctx *cliContext, cfg config.Config) string {
	if rt := readRuntimeAPIListen(ctx.paths); rt != "" && listenPort(rt) > 0 {
		return proxyUpstream(rt)
	}
	return proxyUpstream(cfg.API.Listen)
}

func cmdWebDomain(ctx *cliContext, args []string) int {
	action := "ls"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		rest = args[1:]
	}
	switch action {
	case "ls", "list":
		hosts, live, _, err := currentPublicHosts(ctx)
		if err != nil {
			return fail(err)
		}
		if hosts == nil {
			hosts = []string{}
		}
		if ctx.jsonOut {
			return printJSON(map[string]any{"public_hosts": hosts, "live": live})
		}
		if len(hosts) == 0 {
			fmt.Println("尚未声明对外域名（添加：hs-prx web domain add <你的域名>）")
			return 0
		}
		for _, h := range hosts {
			fmt.Printf("https://%s\n", h)
		}
		return 0

	case "add", "rm", "remove", "del", "clear":
		var targets []string
		if action != "clear" {
			var err error
			targets, err = parseDomainArgs(rest)
			if err != nil {
				return fail(err)
			}
			if len(targets) == 0 {
				fmt.Fprintf(os.Stderr, "用法：hs-prx web domain %s <域名> [域名...]\n", action)
				return 2
			}
		}
		cur, live, cfg, err := currentPublicHosts(ctx)
		if err != nil {
			return fail(err)
		}
		var next, changed []string
		switch action {
		case "add":
			next = mergeHosts(cur, targets)
			changed = targets
		case "clear":
			next, changed = []string{}, cur
		default:
			next, changed = removeHosts(cur, targets)
		}
		saved, err := savePublicHosts(ctx, next, live)
		if err != nil {
			return fail(err)
		}
		if saved == nil {
			saved = []string{}
		}
		if changed == nil {
			changed = []string{}
		}
		upstream := webAPIUpstream(ctx, cfg)
		out := map[string]any{"public_hosts": saved, "live_synced": live}
		if action == "add" {
			out["added"] = changed
			addSnippetFields(out, targets, upstream)
		} else {
			out["removed"] = changed
		}
		if ctx.jsonOut {
			return printJSON(out)
		}
		suffix := "（已即时生效）"
		if !live {
			suffix = "（离线写入，启动服务后生效）"
		}
		switch action {
		case "add":
			fmt.Printf("已声明对外域名：%s%s\n", strings.Join(targets, "、"), suffix)
			if !cfg.API.HasAuth() {
				fmt.Println("  注意：尚未设置登录凭据，经反向代理的访问会被一律拒绝，请先执行 hs-prx web enable 设置账号密码")
			} else if !cfg.API.IsWebUIEnabled() {
				fmt.Println("  注意：Web 管理界面当前处于关闭状态，执行 hs-prx web on 后才能通过域名访问")
			}
			printProxySnippets(targets, upstream)
		case "clear":
			fmt.Printf("已清空全部对外域名%s\n", suffix)
		default:
			if len(changed) == 0 {
				fmt.Println("未找到要移除的域名，当前列表未变化")
			} else {
				fmt.Printf("已移除对外域名：%s%s\n", strings.Join(changed, "、"), suffix)
			}
		}
		return 0

	default:
		fmt.Fprintln(os.Stderr, "用法：hs-prx web domain <ls|add|rm|clear> [域名...]")
		return 2
	}
}

func cmdWebProxyConfig(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("web proxy-config", flag.ContinueOnError)
	var domains stringListFlag
	fs.Var(&domains, "domain", "生成配置使用的域名（可重复或逗号分隔；默认使用已声明的对外域名）")
	if err := parseFlagsFlexible(fs, args, nil); err != nil {
		return 2
	}
	list, err := parseDomainArgs(append([]string(domains), fs.Args()...))
	if err != nil {
		return fail(err)
	}
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	if len(list) == 0 {
		list = append([]string{}, cfg.API.PublicHosts...)
	}
	placeholder := len(list) == 0
	upstream := webAPIUpstream(ctx, cfg)
	if ctx.jsonOut {
		out := map[string]any{"domains": list, "upstream": upstream, "placeholder": placeholder}
		addSnippetFields(out, list, upstream)
		return printJSON(out)
	}
	if placeholder {
		fmt.Printf("提示：尚未声明对外域名，以下配置使用占位域名 %s，请替换为你的域名，并执行 hs-prx web domain add <你的域名> 声明它\n", placeholderDomain)
	} else {
		declared := map[string]bool{}
		for _, h := range cfg.API.PublicHosts {
			declared[h] = true
		}
		var missing []string
		for _, h := range list {
			if !declared[h] {
				missing = append(missing, h)
			}
		}
		if len(missing) > 0 {
			fmt.Printf("提示：%s 尚未声明，请执行 hs-prx web domain add %s，否则请求会因主机名未被允许而被拒绝\n", strings.Join(missing, "、"), strings.Join(missing, " "))
		}
	}
	printProxySnippets(list, upstream)
	return 0
}

func cmdWebToken(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("web token", flag.ContinueOnError)
	show := fs.Bool("show", false, "显示当前 API 令牌（供外部脚本使用）")
	rotate := fs.Bool("rotate", false, "生成新的 API 令牌（旧令牌立即失效）")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"show": true, "rotate": true}); err != nil {
		return 2
	}
	if *show && *rotate {
		return fail(errors.New("--show 与 --rotate 不能同时使用"))
	}
	if *rotate {
		var res struct {
			Token string `json:"token"`
		}
		apiErr := ctx.apiDo(http.MethodPost, "/api/web/token/rotate", nil, &res)
		if apiErr == nil && strings.TrimSpace(res.Token) == "" {
			// The service answered but returned no token: never fall back to rewriting the local
			// config behind a running service.
			return fail(errors.New("服务已处理请求但没有返回新令牌，本地配置未改动；请用 hs-prx web token --show 查看当前令牌"))
		}
		live := apiErr == nil
		newTok := res.Token
		if !live {
			if apiErr != nil && !isDaemonUnreachable(apiErr) {
				return fail(apiErr)
			}
			newTok = config.RandomSecret(16)
			if err := ctx.mutateOffline(func(c *config.Config) error {
				c.API.Token = newTok
				return nil
			}); err != nil {
				return fail(err)
			}
		}
		msg := fmt.Sprintf("已轮换 API 令牌（立即生效，旧令牌已失效）：%s", newTok)
		if !live {
			msg = fmt.Sprintf("已轮换 API 令牌（离线写入，启动服务后生效）：%s", newTok)
		}
		return printResult(ctx, map[string]any{"token": newTok, "token_protected": true, "live_reloaded": live}, msg+"\n  令牌只在本次显示；之后需要时可执行 hs-prx web token --show")
	}
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	tok := strings.TrimSpace(cfg.API.Token)
	if *show {
		if tok == "" {
			return fail(errors.New("尚未设置 API 令牌（生成：hs-prx web token --rotate）"))
		}
		return printResult(ctx, map[string]any{"token": tok, "token_protected": true}, tok)
	}
	msg := "API 令牌：未设置（生成：hs-prx web token --rotate）"
	if tok != "" {
		msg = "API 令牌：已设置（命令行会自动从本机配置读取，无需手动填写；外部脚本需要时执行 hs-prx web token --show，轮换执行 hs-prx web token --rotate）"
	}
	return printResult(ctx, map[string]any{"token_protected": tok != ""}, msg)
}
