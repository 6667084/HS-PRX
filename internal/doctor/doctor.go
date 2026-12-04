// Package doctor turns facts collected about an HS-PRX installation into a list of checks,
// each with a verdict and a fix. Every Check* function is pure (no I/O) so the rules can be
// unit tested; network probes live in probe.go and are gathered by the CLI.
//
// Check details and fixes never contain passwords, tokens or node links.
package doctor

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Check verdicts.
const (
	StatusOK    = "ok"
	StatusWarn  = "warn"
	StatusError = "error"
	StatusSkip  = "skip"
)

// Item is one check result.
type Item struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
}

// Summary counts the verdicts (skipped checks are not counted).
type Summary struct {
	OK    int `json:"ok"`
	Warn  int `json:"warn"`
	Error int `json:"error"`
}

// Report is the complete doctor result (`hs-prx doctor --json`).
type Report struct {
	Items   []Item  `json:"items"`
	Summary Summary `json:"summary"`
}

// NewReport builds a report and its summary.
func NewReport(items []Item) Report {
	r := Report{Items: items}
	if r.Items == nil {
		r.Items = []Item{}
	}
	for _, it := range r.Items {
		switch it.Status {
		case StatusOK:
			r.Summary.OK++
		case StatusWarn:
			r.Summary.Warn++
		case StatusError:
			r.Summary.Error++
		}
	}
	return r
}

// ExitCode is 1 when any check failed with an error, otherwise 0.
func (r Report) ExitCode() int {
	if r.Summary.Error > 0 {
		return 1
	}
	return 0
}

// Install modes as reported by the updater (State.AppUpdateMode).
const (
	InstallModeSelf      = "self"
	InstallModePackage   = "package"
	InstallModeContainer = "container"
)

// Environment describes where HS-PRX runs; it decides which fix commands are suggested.
type Environment struct {
	GOOS        string
	InContainer bool
	InstallMode string // InstallMode* or "" when unknown
	// Autostart is the boot / login auto-start registration (nil when unknown or in a container).
	Autostart *AutostartInfo
}

// AutostartInfo is the subset of the daemon status doctor needs.
type AutostartInfo struct {
	Installed   bool
	Running     bool
	Scope       string // "system" | "user" | "both" | ""
	Mode        string // "serve" | "app" | ...
	RebootReady bool
	Detail      string
	Warning     string
}

// builder accumulates findings of one check; the worst status wins.
type builder struct {
	status string
	detail []string
	fixes  []string
}

func newBuilder() *builder { return &builder{status: StatusOK} }

var statusRank = map[string]int{StatusSkip: 0, StatusOK: 1, StatusWarn: 2, StatusError: 3}

func (b *builder) raise(status string) {
	if statusRank[status] > statusRank[b.status] {
		b.status = status
	}
}

func (b *builder) add(detail string) {
	if detail = strings.TrimSpace(detail); detail != "" {
		b.detail = append(b.detail, detail)
	}
}

func (b *builder) fix(fix string) {
	fix = strings.TrimSpace(fix)
	if fix == "" {
		return
	}
	for _, f := range b.fixes {
		if f == fix {
			return
		}
	}
	b.fixes = append(b.fixes, fix)
}

func (b *builder) item(id, title string) Item {
	return Item{ID: id, Title: title, Status: b.status, Detail: strings.Join(b.detail, "；"), Fix: strings.Join(b.fixes, "；")}
}

// ---------------------------------------------------------------------------------------------
// Configuration

// ConfigFacts describes the local configuration file.
type ConfigFacts struct {
	Path    string
	Exists  bool
	LoadErr string
	// SystemConfigDir is set when a system-wide installation (/etc/hs-prx) exists but this
	// command runs as a regular user and therefore reads another configuration.
	SystemConfigDir string
}

// CheckConfig judges the configuration file itself.
func CheckConfig(f ConfigFacts, env Environment) Item {
	b := newBuilder()
	switch {
	case f.LoadErr != "":
		b.raise(StatusError)
		b.add("无法读取或校验失败：" + f.LoadErr)
		b.fix("修正 " + f.Path + " 中的错误，或用 hs-prx config import <备份文件> 恢复")
	case !f.Exists:
		b.raise(StatusWarn)
		b.add("尚不存在：" + f.Path + "（首次启动服务时自动生成）")
		b.fix(ServiceStartFix(env))
	default:
		b.add(f.Path)
	}
	if f.SystemConfigDir != "" {
		b.raise(StatusWarn)
		b.add("检测到系统级安装（" + f.SystemConfigDir + "），当前以普通用户运行，读取的是另一份配置")
		b.fix("sudo hs-prx doctor")
	}
	return b.item("config", "配置文件")
}

// ---------------------------------------------------------------------------------------------
// Service

// ServiceFacts describes whether the daemon is up.
type ServiceFacts struct {
	RuntimeFound bool   // api-listen.json exists and its PID is alive
	PID          int    // daemon PID from the runtime file
	APIURL       string // management API base URL that was probed ("" when none is known)
	HealthzOK    bool
	HealthzErr   string
}

// ServiceRunning reports whether the daemon answered its liveness probe.
func (f ServiceFacts) ServiceRunning() bool { return f.HealthzOK }

// CheckService judges whether the background service is running.
func CheckService(f ServiceFacts, env Environment) Item {
	b := newBuilder()
	switch {
	case f.HealthzOK:
		msg := "运行中"
		if f.PID > 0 {
			msg += fmt.Sprintf("（PID %d）", f.PID)
		}
		if f.APIURL != "" {
			msg += "，管理 API " + f.APIURL
		}
		b.add(msg)
		if !f.RuntimeFound {
			b.add("未找到本机运行时文件（可能以其他用户运行或通过 --api 指定了实例）")
		}
	case f.RuntimeFound:
		b.raise(StatusError)
		msg := "进程存在"
		if f.PID > 0 {
			msg += fmt.Sprintf("（PID %d）", f.PID)
		}
		msg += "，但健康检查 /healthz 无响应"
		if f.HealthzErr != "" {
			msg += "：" + f.HealthzErr
		}
		b.add(msg)
		b.fix(ServiceRestartFix(env))
	default:
		b.raise(StatusError)
		msg := "HS-PRX 服务未运行"
		if f.APIURL != "" && f.HealthzErr != "" {
			msg += "（" + f.APIURL + "/healthz：" + f.HealthzErr + "）"
		}
		b.add(msg)
		b.fix(ServiceStartFix(env))
	}
	return b.item("service", "服务状态")
}

// ServiceStartFix suggests how to start the service in env.
func ServiceStartFix(env Environment) string {
	if env.InContainer {
		return "docker compose up -d（或 docker start <容器名>），日志：docker compose logs -f"
	}
	a := env.Autostart
	switch env.GOOS {
	case "linux":
		switch {
		case a != nil && a.Installed && (a.Scope == "system" || a.Scope == "both"):
			return "sudo systemctl start hs-prx"
		case a != nil && a.Installed && a.Scope == "user":
			return "systemctl --user start hs-prx"
		case env.InstallMode == InstallModePackage:
			return "sudo systemctl enable --now hs-prx"
		default:
			return "sudo hs-prx daemon install --system（开机自启并立即启动），或前台运行 hs-prx serve"
		}
	case "darwin":
		if a != nil && a.Installed {
			return "打开 HS-PRX.app，或重新执行 hs-prx daemon install 加载开机自启"
		}
		return "打开 HS-PRX.app，或执行 hs-prx daemon install（登录后自启）/ hs-prx daemon install --system（开机即运行）"
	default:
		return "hs-prx serve"
	}
}

// ServiceRestartFix suggests how to restart a hung service in env.
func ServiceRestartFix(env Environment) string {
	if env.InContainer {
		return "docker compose restart（或 docker restart <容器名>），日志：docker compose logs -f"
	}
	a := env.Autostart
	switch {
	case env.GOOS == "linux" && a != nil && a.Installed && a.Scope == "user":
		return "systemctl --user restart hs-prx；日志：hs-prx daemon logs"
	case env.GOOS == "linux" && (env.InstallMode == InstallModePackage || (a != nil && a.Installed)):
		return "sudo systemctl restart hs-prx；日志：journalctl -u hs-prx -n 100"
	default:
		return "重启 HS-PRX（退出后重新打开，或重新执行 hs-prx serve）；日志：hs-prx daemon logs"
	}
}

// CheckAutostart judges the boot / login auto-start registration.
func CheckAutostart(env Environment, statusErr string) Item {
	b := newBuilder()
	if env.InContainer {
		b.status = StatusSkip
		b.add("容器内由 Docker 的重启策略负责自启（建议 compose 中设置 restart: unless-stopped）")
		return b.item("autostart", "开机自启")
	}
	a := env.Autostart
	switch {
	case statusErr != "":
		b.raise(StatusWarn)
		b.add("无法读取开机自启状态：" + statusErr)
		b.fix("hs-prx daemon status")
	case a == nil:
		b.status = StatusSkip
		b.add("未检测")
	case a.Installed:
		msg := a.Detail
		if msg == "" {
			msg = "已开启开机自启"
		}
		b.add(msg)
		if a.Warning != "" {
			b.raise(StatusWarn)
			b.add(a.Warning)
			b.fix("hs-prx daemon status")
		}
	default:
		b.raise(StatusWarn)
		b.add("未开启开机自启，服务器重启后代理不会自动恢复")
		switch {
		case env.GOOS == "linux" && env.InstallMode == InstallModePackage:
			b.fix("sudo systemctl enable --now hs-prx")
		case env.GOOS == "linux":
			b.fix("sudo hs-prx daemon install --system")
		case env.GOOS == "darwin":
			b.fix("hs-prx daemon install（登录后自启）或 hs-prx daemon install --system（开机即运行）")
		default:
			b.fix("hs-prx daemon install")
		}
	}
	return b.item("autostart", "开机自启")
}

// ---------------------------------------------------------------------------------------------
// Web management

// WebFacts describes the management API / Web UI listener.
type WebFacts struct {
	Listen         string // effective listen address (runtime file, else configuration)
	WebUIEnabled   bool
	HasCredentials bool // Web username + password hash
	HasToken       bool
	// InContainer: inside a container a wildcard bind is normal and the real exposure is
	// decided by the published port mapping.
	InContainer bool
}

// CheckWeb judges the management listener and Web login protection.
func CheckWeb(f WebFacts) Item {
	b := newBuilder()
	loop := ListenIsLoopback(f.Listen)
	scope := "仅本机可访问"
	if !loop {
		scope = "对外开放"
	}
	b.add(fmt.Sprintf("管理端口监听 %s（%s）", f.Listen, scope))
	if f.WebUIEnabled {
		b.add("Web 管理界面已开启")
	} else {
		b.add("Web 管理界面已关闭（命令行与桌面端不受影响）")
	}
	if f.HasCredentials {
		b.add("已设置登录账号密码")
	} else {
		b.add("未设置登录账号密码")
	}
	switch {
	case !loop && f.InContainer:
		b.add("容器内监听全部网卡属正常，实际暴露范围取决于端口映射：建议映射为 127.0.0.1:端口:端口 只对宿主机开放，再经 HTTPS 反向代理或 SSH 隧道访问")
	case !loop:
		b.raise(StatusWarn)
		b.add("管理端口以明文 HTTP 对外监听，登录密码与会话可能被窃听或篡改")
		b.fix("hs-prx web enable --listen 127.0.0.1 改为仅本机监听，再通过 SSH 隧道或 hs-prx web enable --domain <域名>（HTTPS 反向代理）访问")
	}
	if !f.HasCredentials && (f.WebUIEnabled || !loop) {
		b.raise(StatusWarn)
		if !loop && !f.HasToken {
			b.raise(StatusError)
		}
		b.fix("hs-prx web passwd")
	}
	return b.item("web", "Web 管理")
}

// ---------------------------------------------------------------------------------------------
// Public hostnames (HTTPS reverse proxy)

// HostProbe is the result of probing one declared public hostname.
type HostProbe struct {
	Host        string
	ResolvedIPs []string
	ResolveErr  string
	HTTPSOK     bool
	HTTPSStatus int
	HTTPSErr    string
}

// CheckPublicHostsNone is reported when no public hostname is declared.
func CheckPublicHostsNone() Item {
	return Item{ID: "public_hosts", Title: "对外域名", Status: StatusSkip, Detail: "未声明对外域名（api.public_hosts），跳过反向代理检查"}
}

// CheckPublicHost judges one declared public hostname.
func CheckPublicHost(p HostProbe, hasCredentials bool) Item {
	b := newBuilder()
	if !hasCredentials {
		b.raise(StatusError)
		b.add("已声明对外域名但未设置 Web 登录账号密码，经反向代理的访问会被拒绝")
		b.fix("hs-prx web passwd")
	}
	switch {
	case p.ResolveErr != "":
		b.raise(StatusWarn)
		b.add("域名无法解析：" + p.ResolveErr)
		b.fix("在 DNS 服务商处添加 A / AAAA 记录指向本服务器")
	case len(p.ResolvedIPs) > 0:
		b.add("解析到 " + strings.Join(p.ResolvedIPs, ", "))
	}
	switch {
	case p.HTTPSOK:
		b.add("https://" + p.Host + "/healthz 可访问，反向代理已就绪")
	case p.HTTPSErr != "" || p.HTTPSStatus != 0:
		b.raise(StatusWarn)
		msg := "https://" + p.Host + "/healthz 不可用"
		if p.HTTPSStatus != 0 {
			msg += fmt.Sprintf("（HTTP %d）", p.HTTPSStatus)
		}
		if p.HTTPSErr != "" {
			msg += "：" + p.HTTPSErr
		}
		b.add(msg + "（若本机无法回环访问自身公网地址，请在其他设备上打开该地址确认）")
		b.fix("hs-prx web proxy-config 打印 Nginx / Caddy / 1Panel 反向代理配置，确认证书有效并反代到管理端口")
	}
	return b.item("public_host:"+p.Host, "对外域名 "+p.Host)
}

// ---------------------------------------------------------------------------------------------
// Proxy ports

// EndpointFacts describes one enabled proxy port.
type EndpointFacts struct {
	ID          string
	Name        string
	Protocol    string
	Listen      string
	Port        int
	AuthEnabled bool
	InContainer bool
	// ServiceRunning: connectivity was only tested while the service is up.
	ServiceRunning bool
	// ListenUnavailable mirrors the status snapshot: the address is not on any local interface.
	ListenUnavailable bool
	Dialed            bool
	Reachable         bool
	DialErr           string
}

// ListenClass classifies a proxy port listen address.
type ListenClass int

const (
	ListenLoopback ListenClass = iota
	ListenAllInterfaces
	ListenSpecific
)

// ClassifyListen returns the class of a proxy port listen IP.
func ClassifyListen(listen string) ListenClass {
	addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(listen), "[]"))
	if err != nil {
		if strings.TrimSpace(listen) == "localhost" {
			return ListenLoopback
		}
		return ListenSpecific
	}
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		return ListenLoopback
	case addr.IsUnspecified():
		return ListenAllInterfaces
	default:
		return ListenSpecific
	}
}

// CheckEndpoint judges one enabled proxy port.
func CheckEndpoint(f EndpointFacts) Item {
	b := newBuilder()
	addr := net.JoinHostPort(f.Listen, strconv.Itoa(f.Port))
	proto := f.Protocol
	if proto == "" {
		proto = "mixed"
	}
	class := ClassifyListen(f.Listen)
	switch class {
	case ListenLoopback:
		b.add(fmt.Sprintf("监听 %s（%s，仅本机）", addr, proto))
	case ListenAllInterfaces:
		b.add(fmt.Sprintf("监听 %s（%s，全部网卡）", addr, proto))
	default:
		b.add(fmt.Sprintf("监听 %s（%s，指定网卡地址）", addr, proto))
	}
	if f.AuthEnabled {
		b.add("已开启账号密码认证")
	} else {
		b.add("未开启认证")
	}

	switch {
	case class != ListenLoopback && !f.AuthEnabled && f.InContainer:
		// Exposure depends on the published port mapping, which cannot be seen from inside.
		b.raise(StatusWarn)
		b.add("容器内非本机监听且未开启认证：若端口映射到宿主机全部网卡（如 23333:23333），任何能访问宿主机的人都能使用你的代理")
		b.fix(fmt.Sprintf("端口映射改为 127.0.0.1:%d:%d，或 hs-prx port set %s --auth-user <用户名> --auth-pass-stdin", f.Port, f.Port, f.ID))
	case class != ListenLoopback && !f.AuthEnabled:
		b.raise(StatusError)
		b.add("非本机监听且未开启认证：任何能访问该地址的人都能使用你的代理（公网开放代理会被扫描滥用）")
		b.fix(fmt.Sprintf("hs-prx port set %s --auth-user <用户名> --auth-pass-stdin，或 hs-prx port set %s --listen 127.0.0.1", f.ID, f.ID))
	}

	switch {
	case f.ListenUnavailable:
		b.raise(StatusWarn)
		b.add("监听地址 " + f.Listen + " 当前不在本机任何网卡上（例如 Docker 尚未启动），该端口暂未监听，地址出现后会自动开始监听")
		b.fix(fmt.Sprintf("确认 Docker 已启动（sudo systemctl start docker），或用 hs-prx port set %s --listen <本机 IP> 改为现有地址", f.ID))
	case !f.ServiceRunning:
		if b.status == StatusOK {
			b.status = StatusSkip
		}
		b.add("服务未运行，未检测连通性")
	case f.Dialed && !f.Reachable:
		b.raise(StatusError)
		msg := "无法连接该端口"
		if f.DialErr != "" {
			msg += "：" + f.DialErr
		}
		b.add(msg)
		b.fix("hs-prx status 查看内核状态，检查端口是否被其他程序占用（Linux：ss -ltnp | grep :" + strconv.Itoa(f.Port) + "）")
	case f.Dialed && f.Reachable:
		b.add("连接正常")
	}

	if class != ListenLoopback && f.AuthEnabled && b.status == StatusOK {
		b.add("请确认防火墙只放行可信来源访问该端口")
	}
	title := "代理端口 " + f.ID
	if f.Name != "" {
		title = fmt.Sprintf("代理端口 %s（%s）", f.ID, f.Name)
	}
	return b.item("port:"+f.ID, title)
}

// CheckNoEndpoints is reported when no proxy port is enabled.
func CheckNoEndpoints() Item {
	return Item{ID: "ports", Title: "代理端口", Status: StatusWarn, Detail: "没有启用的代理端口", Fix: "hs-prx port add --port <端口>，或 hs-prx port set ep-default --enabled true"}
}

// ---------------------------------------------------------------------------------------------
// Core

// CoreFacts describes the proxy core binary and its runtime state.
type CoreFacts struct {
	Resolved   bool
	ResolveErr string
	Path       string
	Source     string // custom | managed | bundled | system
	Version    string

	ServiceRunning bool
	StatusKnown    bool // the daemon status was read
	Running        bool
	PID            int
	RunningVersion string
	RunningSource  string
	RunningPath    string
	LastError      string
}

// SourceSystem is the core source meaning "found in PATH" (upstream binary name).
const SourceSystem = "system"

// CheckCore judges the proxy core.
func CheckCore(f CoreFacts) Item {
	b := newBuilder()
	source, path, version := f.Source, f.Path, f.Version
	if f.StatusKnown && f.Running {
		if f.RunningSource != "" {
			source = f.RunningSource
		}
		if f.RunningPath != "" {
			path = f.RunningPath
		}
		if f.RunningVersion != "" {
			version = f.RunningVersion
		}
	}

	switch {
	case f.StatusKnown && f.Running:
		msg := "内核运行中"
		if f.PID > 0 {
			msg += fmt.Sprintf("（PID %d）", f.PID)
		}
		b.add(msg)
	case !f.Resolved:
		b.raise(StatusError)
		msg := "未找到代理内核"
		if f.ResolveErr != "" {
			msg = f.ResolveErr
			if !strings.Contains(msg, "内核") {
				msg = "未找到代理内核：" + msg
			}
		}
		b.add(msg)
		b.fix("hs-prx update core")
	}
	if path != "" {
		desc := path
		if version != "" {
			desc += "，版本 " + version
		}
		if label := coreSourceLabel(source); label != "" {
			desc += "，来源：" + label
		}
		b.add(desc)
	}
	if source == SourceSystem {
		b.raise(StatusWarn)
		b.add("正在使用 PATH 中的上游内核，进程信息会暴露上游程序名")
		b.fix("hs-prx update core（下载由 HS-PRX 托管的 hs-prx-core）")
	}
	if f.ServiceRunning && f.StatusKnown && !f.Running {
		b.raise(StatusError)
		msg := "服务在运行但内核未运行"
		if f.LastError != "" {
			msg += "：" + f.LastError
		}
		b.add(msg)
		b.fix("hs-prx daemon logs 查看日志；内核缺失或损坏时执行 hs-prx update core")
	}
	if !f.ServiceRunning && f.Resolved {
		b.add("服务未运行，未检测内核运行状态")
	}
	return b.item("core", "代理内核")
}

func coreSourceLabel(source string) string {
	switch source {
	case "custom":
		return "自定义路径"
	case "managed":
		return "在线更新"
	case "bundled":
		return "安装包内置"
	case SourceSystem:
		return "系统 PATH"
	default:
		return source
	}
}

// ---------------------------------------------------------------------------------------------
// Nodes

// NodeFacts summarizes configured nodes and their health.
type NodeFacts struct {
	Total   int
	Enabled int
	// StatusKnown: the health counters below come from the running daemon.
	StatusKnown bool
	Online      int // healthy or degraded
	Offline     int // down
	Unknown     int // not probed yet
	HostOffline bool
}

// Node health values from the status snapshot.
const (
	NodeHealthy  = "healthy"
	NodeDegraded = "degraded"
	NodeDown     = "down"
)

// CountNodeHealth adds one enabled node's health status to f.
func (f *NodeFacts) CountNodeHealth(status string) {
	switch status {
	case NodeHealthy, NodeDegraded:
		f.Online++
	case NodeDown:
		f.Offline++
	default:
		f.Unknown++
	}
}

// CheckNodes judges the node pool.
func CheckNodes(f NodeFacts) Item {
	b := newBuilder()
	switch {
	case f.Total == 0:
		b.raise(StatusError)
		b.add("尚未导入任何节点，代理无法工作")
		b.fix(`hs-prx node import "<节点链接>"`)
		return b.item("nodes", "节点")
	case f.Enabled == 0:
		b.raise(StatusError)
		b.add(fmt.Sprintf("共 %d 个节点，全部已停用", f.Total))
		b.fix(`在 Web 管理界面启用节点，或重新导入：hs-prx node import "<节点链接>"`)
		return b.item("nodes", "节点")
	}
	b.add(fmt.Sprintf("共 %d 个节点（启用 %d 个）", f.Total, f.Enabled))
	if !f.StatusKnown {
		b.add("服务未运行，无法获取在线状态")
		return b.item("nodes", "节点")
	}
	b.add(fmt.Sprintf("在线 %d，离线 %d，未检测 %d", f.Online, f.Offline, f.Unknown))
	switch {
	case f.HostOffline:
		b.raise(StatusWarn)
		b.add("本机网络当前离线，节点状态可能不准确")
		b.fix("检查服务器网络连接")
	case f.Online == 0 && f.Offline > 0 && f.Unknown == 0:
		b.raise(StatusError)
		b.add("所有启用节点均离线")
		b.fix("hs-prx node probe 重新测速；检查节点是否过期或服务器出口网络")
	case f.Offline > 0:
		b.raise(StatusWarn)
		b.fix("hs-prx node probe 重新测速")
	}
	return b.item("nodes", "节点")
}

// ---------------------------------------------------------------------------------------------
// Egress

// EgressFacts is the result of an end-to-end request through a local proxy port.
type EgressFacts struct {
	ServiceRunning bool
	Attempted      bool
	SkipReason     string
	PortID         string
	ProxyAddr      string
	ProbeURL       string
	OK             bool
	StatusCode     int
	Elapsed        time.Duration
	Err            string
	Timeout        bool
}

// CheckEgress judges the end-to-end proxy request.
func CheckEgress(f EgressFacts) Item {
	b := newBuilder()
	switch {
	case !f.ServiceRunning:
		b.status = StatusSkip
		b.add("服务未运行，跳过")
	case !f.Attempted:
		b.status = StatusSkip
		reason := f.SkipReason
		if reason == "" {
			reason = "没有可用于本机测试的 mixed / http 代理端口"
		}
		b.add(reason)
	case f.OK:
		b.add(fmt.Sprintf("经端口 %s（%s）访问 %s 成功：HTTP %d，耗时 %d ms", f.PortID, f.ProxyAddr, f.ProbeURL, f.StatusCode, f.Elapsed.Milliseconds()))
	default:
		if f.Timeout {
			b.raise(StatusWarn)
		} else {
			b.raise(StatusError)
		}
		msg := fmt.Sprintf("经端口 %s（%s）访问 %s 失败", f.PortID, f.ProxyAddr, f.ProbeURL)
		if f.StatusCode != 0 {
			msg += fmt.Sprintf("：HTTP %d", f.StatusCode)
		}
		if f.Err != "" {
			msg += "：" + f.Err
		}
		b.add(msg)
		b.fix("hs-prx node probe 查看各节点延迟与错误；hs-prx status 查看当前出口节点")
	}
	return b.item("egress", "代理出口")
}

// ---------------------------------------------------------------------------------------------
// Installation & upgrade

// InstallFacts carries the installation mode reported by the daemon (or detected locally).
type InstallFacts struct {
	Mode   string // InstallMode* ; "" when unknown
	Hint   string
	Source string // "api" | "local"
}

// CheckInstall reports the installation mode and how to upgrade.
func CheckInstall(f InstallFacts) Item {
	b := newBuilder()
	if f.Mode == "" {
		b.status = StatusSkip
		b.add("当前版本未提供安装方式信息")
		return b.item("install", "安装方式与升级")
	}
	switch f.Mode {
	case InstallModePackage:
		b.add("系统包（deb / rpm）安装，通过包管理器升级")
	case InstallModeContainer:
		b.add("容器部署，应用随镜像升级（内核与规则集可在线更新）")
	case InstallModeSelf:
		b.add("独立安装（安装脚本 / 压缩包 / macOS 应用），支持应用内一键升级")
	default:
		b.add("安装方式：" + f.Mode)
	}
	if f.Source == "local" {
		b.add("服务未运行，按本机程序检测")
	}
	hint := f.Hint
	if hint == "" {
		switch f.Mode {
		case InstallModeSelf:
			hint = "hs-prx update app --check 检查新版本，hs-prx update app 一键升级"
		case InstallModeContainer:
			hint = "docker compose pull && docker compose up -d"
		}
	}
	b.fix(hint)
	return b.item("install", "安装方式与升级")
}

// ---------------------------------------------------------------------------------------------
// Helpers

// ListenIsLoopback reports whether a host:port listen address only accepts local connections.
func ListenIsLoopback(listen string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return false
	}
	return ClassifyListen(host) == ListenLoopback
}

// LocalDialHost maps a listen host to the address a local client should connect to: wildcard
// binds map to the matching loopback address; anything else is used as is.
func LocalDialHost(host string) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	switch host {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::":
		return "::1"
	default:
		return host
	}
}

// LocalBaseURL turns a management listen address (host:port) into the http:// base URL a local
// client should use; "" when listen is unusable.
func LocalBaseURL(listen string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || port == "" || port == "0" {
		return ""
	}
	return "http://" + net.JoinHostPort(LocalDialHost(host), port)
}

// Redact replaces every non-empty secret in s with "***".
func Redact(s string, secrets ...string) string {
	for _, sec := range secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "***")
		}
	}
	return s
}
