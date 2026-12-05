package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/doctor"
	"github.com/6667084/HS-PRX/internal/singbox"
	"github.com/6667084/HS-PRX/internal/updater"
)

// doctorDeps holds everything `hs-prx doctor` reads from the outside world besides the local
// daemon API, so tests can run it fully isolated.
type doctorDeps struct {
	budget       time.Duration // total time for all network checks
	apiTimeout   time.Duration
	dialTimeout  time.Duration
	egressMax    time.Duration
	daemonStatus func() (daemon.Info, error)
	resolveCore  func(ctx context.Context, paths config.Paths, override string) (singbox.BinaryInfo, error)
	resolveHost  func(ctx context.Context, host string) ([]string, error)
	probePublic  func(ctx context.Context, host string) (int, error)
	localInstall func() (mode, hint string)
	getenv       func(string) string
	goos         string
	geteuid      func() int
	dirExists    func(path string) bool
}

var newDoctorDeps = func() doctorDeps {
	return doctorDeps{
		budget:       10 * time.Second,
		apiTimeout:   3 * time.Second,
		dialTimeout:  2 * time.Second,
		egressMax:    8 * time.Second,
		daemonStatus: daemon.CombinedStatus,
		resolveCore: func(ctx context.Context, paths config.Paths, override string) (singbox.BinaryInfo, error) {
			return singbox.NewManager(paths).ResolveBinaryInfo(ctx, override)
		},
		resolveHost: func(ctx context.Context, host string) ([]string, error) {
			return doctor.ResolveHost(ctx, net.DefaultResolver, host, 3*time.Second)
		},
		probePublic: func(ctx context.Context, host string) (int, error) {
			return doctor.ProbePublicHealthz(ctx, host, 5*time.Second)
		},
		localInstall: func() (string, string) {
			kind := updater.DetectInstallKind()
			return kind.UpdateMode(), kind.UpdateHint()
		},
		getenv:  os.Getenv,
		goos:    runtime.GOOS,
		geteuid: os.Geteuid,
		dirExists: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.IsDir()
		},
	}
}

func doctorUsage() {
	fmt.Fprint(os.Stderr, `用法：hs-prx doctor [--json]
  一次检查服务、Web 管理、对外域名、代理端口、内核、节点、代理出口与安装方式，
  每项给出结论与修复建议；存在错误项时退出码为 1。不修改任何配置，不输出密码、令牌与节点链接。
`)
}

func cmdDoctor(ctx *cliContext, args []string) int {
	for _, a := range args {
		switch a {
		case "-h", "--help", "help":
			doctorUsage()
			return 0
		default:
			fmt.Fprintf(os.Stderr, "doctor：不支持的参数 %q\n", a)
			doctorUsage()
			return 2
		}
	}
	rep := runDoctor(ctx, newDoctorDeps())
	if ctx.jsonOut {
		if code := printJSON(rep); code != 0 {
			return code
		}
		return rep.ExitCode()
	}
	printDoctorReport(os.Stdout, rep)
	return rep.ExitCode()
}

func printDoctorReport(w io.Writer, rep doctor.Report) {
	marks := map[string]string{
		doctor.StatusOK:    "✓",
		doctor.StatusWarn:  "!",
		doctor.StatusError: "✗",
		doctor.StatusSkip:  "-",
	}
	for _, it := range rep.Items {
		mark := marks[it.Status]
		if mark == "" {
			mark = "?"
		}
		line := mark + " " + it.Title
		if it.Detail != "" {
			line += "：" + it.Detail
		}
		if it.Fix != "" {
			line += "  → " + it.Fix
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "\n共 %d 项：正常 %d，警告 %d，错误 %d\n", len(rep.Items), rep.Summary.OK, rep.Summary.Warn, rep.Summary.Error)
}

// future is the result of one concurrent check.
type future[T any] chan T

func startFuture[T any](fn func() T) future[T] {
	ch := make(chan T, 1)
	go func() { ch <- fn() }()
	return ch
}

// wait returns the result, or ok=false when ctx expires first.
func (f future[T]) wait(ctx context.Context) (T, bool) {
	select {
	case v := <-f:
		return v, true
	case <-ctx.Done():
		select {
		case v := <-f:
			return v, true
		default:
		}
		var zero T
		return zero, false
	}
}

// doctorRuntime is what the daemon chain (liveness → status / updates / ports → egress) found.
type doctorRuntime struct {
	healthzErr  string
	statusOK    bool
	status      app.StatusSnapshot
	updates     map[string]any
	updatesOK   bool
	portResults map[string]error // endpoint ID -> dial error (nil = reachable)
	egress      doctor.EgressFacts
}

type autostartResult struct {
	info daemon.Info
	err  error
}

type coreResult struct {
	info singbox.BinaryInfo
	err  error
}

// runDoctor collects all facts (network checks run concurrently within deps.budget) and
// judges them. It never writes the configuration.
func runDoctor(c *cliContext, d doctorDeps) doctor.Report {
	budgetCtx, cancel := context.WithTimeout(context.Background(), d.budget)
	defer cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), d.budget+500*time.Millisecond)
	defer waitCancel()

	// Configuration: read-only (no default file is created, no legacy migration is written).
	cfgFacts := doctor.ConfigFacts{Path: c.paths.ConfigFile}
	cfg, exists, err := c.store.LoadIfExists()
	cfgFacts.Exists = exists
	if err != nil {
		cfgFacts.LoadErr = err.Error()
		cfg = config.DefaultConfig()
	} else if exists {
		if verr := cfg.Validate(); verr != nil {
			cfgFacts.LoadErr = verr.Error()
		}
	}
	if d.goos == "linux" && d.geteuid() != 0 && !config.IsSystemPaths(c.paths) &&
		strings.TrimSpace(d.getenv("HS_PRX_CONFIG_DIR")) == "" && strings.TrimSpace(d.getenv("HS_PRX_DATA_DIR")) == "" &&
		d.dirExists(config.SystemConfigDir) {
		cfgFacts.SystemConfigDir = config.SystemConfigDir
	}

	env := doctor.Environment{GOOS: d.goos, InContainer: containerFromEnv(d.getenv)}
	rtListen, _, rtPID := readRuntimeAPIInfoWithPID(c.paths)
	apiBase := strings.TrimRight(strings.TrimSpace(c.apiURL), "/")
	if apiBase == "" && env.InContainer && exists {
		// Same fallback as healthcheck: inside a container the configured listener is ours.
		if base := doctor.LocalBaseURL(cfg.API.Listen); base != "" {
			apiBase = base
			c.apiURL = base
		}
	}

	// Independent checks.
	var autostartF future[autostartResult]
	if !env.InContainer && d.daemonStatus != nil {
		autostartF = startFuture(func() autostartResult {
			info, err := d.daemonStatus()
			return autostartResult{info: info, err: err}
		})
	}
	hostFutures := make([]future[doctor.HostProbe], 0, len(cfg.API.PublicHosts))
	for _, h := range cfg.API.PublicHosts {
		host := h
		hostFutures = append(hostFutures, startFuture(func() doctor.HostProbe {
			return probePublicHost(budgetCtx, d, host)
		}))
	}

	// Daemon chain: everything else depends on whether the service answers.
	rtF := startFuture(func() doctorRuntime {
		return probeRuntime(budgetCtx, c, d, cfg, apiBase)
	})
	rt, rtDone := rtF.wait(waitCtx)
	if !rtDone {
		rt.healthzErr = "检查超时"
	}
	running := rtDone && rt.healthzErr == "" && apiBase != ""

	// Core: the daemon reports the core it runs; resolve locally only when it cannot tell.
	coreFacts := doctor.CoreFacts{ServiceRunning: running, StatusKnown: rt.statusOK}
	if rt.statusOK {
		st := rt.status.Core
		coreFacts.Running = st.Running
		coreFacts.PID = st.PID
		coreFacts.RunningVersion = st.Version
		coreFacts.RunningSource = st.BinarySource
		coreFacts.RunningPath = st.BinaryPath
		coreFacts.LastError = st.LastError
		if st.BinaryPath != "" {
			coreFacts.Resolved = true
		}
	}
	if !coreFacts.Resolved && d.resolveCore != nil {
		coreF := startFuture(func() coreResult {
			info, err := d.resolveCore(budgetCtx, c.paths, cfg.Updates.CoreBinaryPath)
			return coreResult{info: info, err: err}
		})
		if res, ok := coreF.wait(waitCtx); !ok {
			coreFacts.ResolveErr = "检查超时"
		} else if res.err != nil {
			coreFacts.ResolveErr = res.err.Error()
		} else {
			coreFacts.Resolved = true
			coreFacts.Path, coreFacts.Source, coreFacts.Version = res.info.Path, res.info.Source, res.info.Version
		}
	}

	// Installation mode (also refines the suggested start / autostart commands).
	install := doctor.InstallFacts{}
	if rt.updatesOK {
		install.Mode, install.Hint = updateModeFromResponse(rt.updates)
		if install.Mode != "" {
			install.Source = "api"
		}
	}
	if install.Mode == "" && !running && d.localInstall != nil {
		install.Mode, install.Hint = d.localInstall()
		if install.Mode != "" {
			install.Source = "local"
		}
	}
	env.InstallMode = install.Mode

	autostartErr := ""
	if autostartF != nil {
		if res, ok := autostartF.wait(waitCtx); !ok {
			autostartErr = "查询超时"
		} else if res.err != nil {
			autostartErr = res.err.Error()
		} else {
			env.Autostart = &doctor.AutostartInfo{
				Installed:   res.info.Installed,
				Running:     res.info.Running,
				Scope:       res.info.Scope,
				Mode:        res.info.Mode,
				RebootReady: res.info.RebootReady,
				Detail:      res.info.Detail,
				Warning:     res.info.Warning,
			}
		}
	}

	items := []doctor.Item{doctor.CheckConfig(cfgFacts, env)}
	items = append(items, doctor.CheckService(doctor.ServiceFacts{
		RuntimeFound: rtListen != "",
		PID:          rtPID,
		APIURL:       displayAPIURL(apiBase),
		HealthzOK:    running,
		HealthzErr:   scrubAPIErrorText(apiBase, rt.healthzErr),
	}, env))
	items = append(items, doctor.CheckAutostart(env, autostartErr))

	// Web management.
	web := doctor.WebFacts{
		Listen:         cfg.API.Listen,
		WebUIEnabled:   cfg.API.IsWebUIEnabled(),
		HasCredentials: cfg.API.HasWebCredentials(),
		HasToken:       strings.TrimSpace(cfg.API.Token) != "",
		InContainer:    env.InContainer,
	}
	if rt.statusOK {
		if rt.status.APIListen != "" {
			web.Listen = rt.status.APIListen
		}
		web.WebUIEnabled = rt.status.WebUIEnabled
		web.HasCredentials = rt.status.WebAuthEnabled
		web.HasToken = rt.status.TokenProtected
	}
	if rtListen != "" {
		web.Listen = rtListen
	}
	items = append(items, doctor.CheckWeb(web))

	// Public hostnames.
	if len(hostFutures) == 0 {
		items = append(items, doctor.CheckPublicHostsNone())
	}
	for i, f := range hostFutures {
		p, ok := f.wait(waitCtx)
		if !ok {
			p = doctor.HostProbe{Host: cfg.API.PublicHosts[i], ResolveErr: "检查超时"}
		}
		items = append(items, doctor.CheckPublicHost(p, web.HasCredentials))
	}

	// Proxy ports (live configuration when the daemon answered).
	enabledPorts := 0
	for _, ep := range liveEndpoints(cfg, rt) {
		if !ep.Enabled {
			continue
		}
		enabledPorts++
		f := doctor.EndpointFacts{
			ID:                ep.ID,
			Name:              ep.Name,
			Protocol:          ep.Protocol,
			Listen:            ep.Listen,
			Port:              ep.Port,
			AuthEnabled:       ep.Auth.Enabled,
			InContainer:       env.InContainer,
			ServiceRunning:    running,
			ListenUnavailable: rt.unavailable(ep.ID),
		}
		if dialErr, ok := rt.portResults[ep.ID]; ok {
			f.Dialed = true
			f.Reachable = dialErr == nil
			if dialErr != nil {
				f.DialErr = dialErr.Error()
			}
		}
		items = append(items, doctor.CheckEndpoint(f))
	}
	if enabledPorts == 0 {
		items = append(items, doctor.CheckNoEndpoints())
	}

	items = append(items, doctor.CheckCore(coreFacts))

	// Nodes.
	nodes := doctor.NodeFacts{}
	if rt.statusOK {
		nodes.StatusKnown = true
		nodes.HostOffline = !rt.status.HostNetwork.Online && rt.status.HostNetwork.Reason != ""
		for _, n := range rt.status.Nodes {
			nodes.Total++
			if n.Node.Enabled {
				nodes.Enabled++
				nodes.CountNodeHealth(n.Health.Status)
			}
		}
	} else {
		for _, n := range cfg.Nodes {
			nodes.Total++
			if n.Enabled {
				nodes.Enabled++
			}
		}
	}
	items = append(items, doctor.CheckNodes(nodes))

	egress := rt.egress
	egress.ServiceRunning = running
	items = append(items, doctor.CheckEgress(egress))
	items = append(items, doctor.CheckInstall(install))
	return doctor.NewReport(items)
}

func probePublicHost(ctx context.Context, d doctorDeps, host string) doctor.HostProbe {
	p := doctor.HostProbe{Host: host}
	if d.resolveHost != nil {
		ips, err := d.resolveHost(ctx, host)
		if err != nil {
			p.ResolveErr = err.Error()
			return p
		}
		p.ResolvedIPs = ips
	}
	if d.probePublic != nil {
		status, err := d.probePublic(ctx, host)
		p.HTTPSStatus = status
		if err != nil {
			p.HTTPSErr = err.Error()
		} else {
			p.HTTPSOK = true
		}
	}
	return p
}

// probeRuntime runs the daemon chain: /healthz first; only when the service answers are the
// status, updates and proxy ports queried and an end-to-end request sent through a local port
// (never towards ports of an instance that is not ours).
func probeRuntime(ctx context.Context, c *cliContext, d doctorDeps, cfg config.Config, apiBase string) doctorRuntime {
	var rt doctorRuntime
	if apiBase == "" {
		rt.healthzErr = "未找到运行中的实例（运行时文件 api-listen.json 不存在）"
		return rt
	}
	if err := doctor.ProbeHealthz(ctx, apiBase, d.apiTimeout); err != nil {
		rt.healthzErr = err.Error()
		return rt
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		actx, cancel := context.WithTimeout(ctx, d.apiTimeout)
		defer cancel()
		if err := c.apiGetCtx(actx, "/api/status", &rt.status); err == nil {
			rt.statusOK = true
		}
	}()
	go func() {
		defer wg.Done()
		actx, cancel := context.WithTimeout(ctx, d.apiTimeout)
		defer cancel()
		var m map[string]any
		if err := c.apiGetCtx(actx, "/api/updates", &m); err == nil {
			rt.updates, rt.updatesOK = m, true
		}
	}()

	wg.Wait()

	// Connect to every enabled port of the live configuration (ports waiting for their listen
	// address are not listening by design and are judged from the status alone).
	type dialRes struct {
		id  string
		err error
	}
	var dials []config.Endpoint
	for _, ep := range liveEndpoints(cfg, rt) {
		if ep.Enabled && !rt.unavailable(ep.ID) {
			dials = append(dials, ep)
		}
	}
	dialCh := make(chan dialRes, len(dials))
	for _, ep := range dials {
		ep := ep
		go func() {
			addr := net.JoinHostPort(doctor.LocalDialHost(ep.Listen), strconv.Itoa(ep.Port))
			dialCh <- dialRes{id: ep.ID, err: doctor.DialTCP(ctx, addr, d.dialTimeout)}
		}()
	}
	rt.portResults = make(map[string]error, len(dials))
	for range dials {
		r := <-dialCh
		rt.portResults[r.id] = r.err
	}

	rt.egress = probeEgress(ctx, d, cfg, rt)
	return rt
}

// liveEndpoints returns the daemon's endpoints when its status was read, else the local ones.
func liveEndpoints(cfg config.Config, rt doctorRuntime) []config.Endpoint {
	if !rt.statusOK {
		return cfg.Endpoints
	}
	out := make([]config.Endpoint, 0, len(rt.status.Endpoints))
	for _, er := range rt.status.Endpoints {
		out = append(out, er.Endpoint)
	}
	return out
}

func (rt doctorRuntime) unavailable(endpointID string) bool {
	if !rt.statusOK {
		return false
	}
	for _, er := range rt.status.Endpoints {
		if er.Endpoint.ID == endpointID {
			return er.ListenUnavailable
		}
	}
	return false
}

// probeEgress sends the health probe URL through the first enabled loopback (or wildcard)
// mixed / http port, authenticating with the port credentials from the local configuration.
func probeEgress(ctx context.Context, d doctorDeps, cfg config.Config, rt doctorRuntime) doctor.EgressFacts {
	f := doctor.EgressFacts{ProbeURL: cfg.Health.ProbeURL}
	if rt.statusOK && rt.status.HealthConfig.ProbeURL != "" {
		f.ProbeURL = rt.status.HealthConfig.ProbeURL
	}
	if f.ProbeURL == "" {
		f.ProbeURL = config.DefaultConfig().Health.ProbeURL
	}
	endpoints := liveEndpoints(cfg, rt)
	var chosen *config.Endpoint
	unreachable := 0
	for i := range endpoints {
		ep := endpoints[i]
		if !ep.Enabled || rt.unavailable(ep.ID) {
			continue
		}
		if ep.Protocol != config.ProtocolMixed && ep.Protocol != config.ProtocolHTTP {
			continue
		}
		if doctor.ClassifyListen(ep.Listen) == doctor.ListenSpecific {
			continue
		}
		if err, dialed := rt.portResults[ep.ID]; dialed && err != nil {
			unreachable++
			continue
		}
		chosen = &endpoints[i]
		break
	}
	if chosen == nil {
		f.SkipReason = "没有可用于本机测试的 mixed / http 回环代理端口"
		if unreachable > 0 {
			f.SkipReason = "本机 mixed / http 代理端口均无法连接（见代理端口检查），跳过出口测试"
		}
		return f
	}
	user, pass := "", ""
	if chosen.Auth.Enabled {
		local, ok := cfg.FindEndpoint(chosen.ID)
		if !ok || local.Auth.Password == "" {
			f.SkipReason = "端口 " + chosen.ID + " 开启了认证，但本机配置中读取不到其密码（可能以其他用户运行），跳过出口测试"
			return f
		}
		user, pass = local.Auth.Username, local.Auth.Password
	}
	timeout := d.egressMax
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline) - 100*time.Millisecond; remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		f.SkipReason = "检查时间已用完，跳过出口测试"
		return f
	}
	f.Attempted = true
	f.PortID = chosen.ID
	f.ProxyAddr = net.JoinHostPort(doctor.LocalDialHost(chosen.Listen), strconv.Itoa(chosen.Port))
	res := doctor.ProbeViaProxy(ctx, f.ProxyAddr, user, pass, f.ProbeURL, timeout)
	f.OK = res.OK()
	f.StatusCode = res.StatusCode
	f.Elapsed = res.Elapsed
	f.Timeout = res.Timeout
	if res.Err != nil {
		f.Err = doctor.Redact(res.Err.Error(), pass)
	}
	return f
}

// updateModeFromResponse extracts app_update_mode / app_update_hint from GET /api/updates
// (top level or inside "state").
func updateModeFromResponse(m map[string]any) (mode, hint string) {
	pick := func(src map[string]any) {
		if v, ok := src["app_update_mode"].(string); ok && mode == "" {
			mode = strings.TrimSpace(v)
		}
		if v, ok := src["app_update_hint"].(string); ok && hint == "" {
			hint = strings.TrimSpace(v)
		}
	}
	pick(m)
	if st, ok := m["state"].(map[string]any); ok {
		pick(st)
	}
	return mode, hint
}

// apiGetCtx is a context-bound GET against the local management API with the same
// authentication as apiDo (bearer token, desktop key on loopback).
func (c *cliContext) apiGetCtx(ctx context.Context, path string, out any) error {
	if strings.TrimSpace(c.apiURL) == "" {
		return errors.New("no running daemon")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.apiURL, "/")+path, nil)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if u, perr := url.Parse(c.apiURL); perr == nil && isLoopbackHostName(u.Hostname()) {
		if _, rtKey := readRuntimeAPIInfo(c.paths); rtKey != "" {
			req.Header.Set("X-HS-PRX-Desktop-Key", rtKey)
			req.AddCookie(&http.Cookie{Name: "dk", Value: rtKey})
		}
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &apiHTTPError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("API HTTP %d", resp.StatusCode)}
	}
	return json.Unmarshal(data, out)
}

// displayAPIURL drops any user:password@ part of an API address before it is shown in a report.
func displayAPIURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// scrubAPIErrorText removes the credentials of raw (if any) from an error message.
func scrubAPIErrorText(raw, msg string) string {
	if msg == "" {
		return ""
	}
	return scrubAPIError(raw, errors.New(msg))
}
