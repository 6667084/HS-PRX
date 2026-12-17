package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/api"
	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/desktop"
	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/geoip"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/stats"
	"github.com/6667084/HS-PRX/internal/ui"
	"github.com/6667084/HS-PRX/internal/updater"
)

type apiHTTPError struct {
	StatusCode int
	Message    string
}

func (e *apiHTTPError) Error() string {
	return e.Message
}

// explicitAPIError is any failure talking to a service the user named with --api (unreachable,
// unreadable or undecodable response). Unlike an auto-discovered local service that is simply
// not running, it must never be answered by editing the local configuration instead.
type explicitAPIError struct {
	URL string
	Err error
}

func (e *explicitAPIError) Error() string {
	return fmt.Sprintf("--api 指定的服务 %s 请求失败：%s（未改动本地配置）", redactedAPITarget(e.URL), scrubAPIError(e.URL, e.Err))
}

func (e *explicitAPIError) Unwrap() error { return e.Err }

// redactedAPITarget shows only scheme://host of an --api value, so credentials embedded in it
// (user:pass@host) never reach stderr or logs.
func redactedAPITarget(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "（地址无法解析）"
	}
	return u.Scheme + "://" + u.Host
}

// scrubAPIError renders err without the password embedded in the --api value.
func scrubAPIError(raw string, err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Op == "parse" {
		// A parse error quotes the whole raw URL; keep only the reason.
		err = urlErr.Err
	}
	msg := err.Error()
	if u, perr := url.Parse(strings.TrimSpace(raw)); perr == nil && u.User != nil {
		// Drop the whole user-info part ("user:pass@", Go's redacted "user:***@", "user@").
		forms := []string{u.User.String() + "@"}
		if name := u.User.Username(); name != "" {
			forms = append(forms, name+":***@", url.PathEscape(name)+":***@", name+"@", url.PathEscape(name)+"@")
		}
		for _, form := range forms {
			msg = strings.ReplaceAll(msg, form, "")
		}
		if pass, ok := u.User.Password(); ok && pass != "" {
			for _, form := range []string{pass, url.PathEscape(pass), url.QueryEscape(pass)} {
				msg = strings.ReplaceAll(msg, form, "xxxxx")
			}
		}
	}
	return msg
}

type cliContext struct {
	jsonOut bool
	scope   string // "" (auto) | "user" | "system"
	apiURL  string
	// apiExplicit is set when --api was given: that target must answer, no offline fallback.
	apiExplicit bool
	token       string
	paths       config.Paths
	store       *config.Store
}

// Main is the standard CLI/daemon entry point invoked by cmd/hs-prx.
func Main(args []string) int {
	if code, handled := maybeRunWindowsService(); handled {
		return code
	}
	return run(args)
}

// MainDesktop is the Windows GUI entry point invoked by cmd/hs-prx-desktop.
// When launched with no subcommand (e.g. double-clicking HS-PRX-Desktop.exe) or
// with app flags such as --minimized, it defaults directly into the desktop app.
func MainDesktop(args []string) int {
	app.BuildMode = "desktop"
	if len(args) == 0 {
		return run([]string{"app"})
	}
	if strings.HasPrefix(args[0], "-") {
		// Allow global flags (--api/--token/--scope) or app flags (--minimized/--listen)
		// without requiring callers to type "app".
		switch args[0] {
		case "-v", "--version", "-h", "--help":
			return run(args)
		default:
			return run(append([]string{"app"}, args...))
		}
	}
	return run(args)
}

func run(rawArgs []string) int {
	// Internal Windows staged update coordinator runs completely outside the install dir and
	// must bypass config/path initialization to avoid touching locks or default directories.
	if len(rawArgs) > 0 && rawArgs[0] == "__win-apply-update" {
		if err := updater.RunWindowsUpdateCoordinator(rawArgs[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}

	ctx := &cliContext{}

	// Parse global flags (including --scope) BEFORE resolving config/data paths so
	// `hs-prx --scope system ...` never reads or writes user-scope directories.
	args, err := extractGlobalFlags(rawArgs, ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	paths, err := config.ResolvePathsForScope(ctx.scope)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	ctx.paths = paths
	ctx.store = config.NewStore(paths)

	// Read-only commands that must not touch/create config.json on disk.
	if len(args) > 0 {
		switch args[0] {
		case "version", "-v", "--version":
			return cmdVersion(ctx)
		case "help", "-h", "--help":
			printHelp()
			return 0
		case "healthcheck":
			// Liveness probe for container HEALTHCHECK / monitoring: no config writes, no HOME.
			return cmdHealthcheck(ctx, args[1:])
		}
	}

	// Detect explicit isolated environment overrides so tests and isolated sandboxes NEVER
	// accidentally fall back to dialing a live host HS-PRX daemon on default 127.0.0.1:23330.
	isolatedEnv := strings.TrimSpace(os.Getenv("HS_PRX_CONFIG_DIR")) != "" ||
		strings.TrimSpace(os.Getenv("HS_PRX_DATA_DIR")) != ""

	// Load existing config without creating a new file just to resolve default API address.
	if cfg, exists, err := ctx.store.LoadIfExists(); err == nil && exists {
		if ctx.apiURL == "" {
			if rtListen := readRuntimeAPIListen(ctx.paths); rtListen != "" {
				ctx.apiURL = clientAPIURL(rtListen)
			} else if !isolatedEnv {
				ctx.apiURL = clientAPIURL(cfg.API.Listen)
			}
		}
		if ctx.token == "" {
			ctx.token = cfg.API.Token
		}
	}
	if ctx.apiURL == "" {
		if rtListen := readRuntimeAPIListen(ctx.paths); rtListen != "" {
			ctx.apiURL = clientAPIURL(rtListen)
		} else if !isolatedEnv {
			ctx.apiURL = "http://127.0.0.1:23330"
		}
	}

	if len(args) == 0 {
		if desktop.Supported() {
			return cmdApp(ctx, nil)
		}
		return cmdServe(ctx, nil)
	}

	cmd := args[0]
	sub := args[1:]
	switch cmd {
	case "app":
		return cmdApp(ctx, sub)
	case "serve":
		return cmdServe(ctx, sub)
	case "status":
		return cmdStatus(ctx)
	case "config", "backup":
		return cmdConfig(ctx, sub)
	case "group", "groups":
		return cmdGroup(ctx, sub)
	case "node":
		return cmdNode(ctx, sub)
	case "port", "endpoint":
		return cmdPort(ctx, sub)
	case "routing", "route":
		return cmdRouting(ctx, sub)
	case "dns":
		return cmdDNS(ctx, sub)
	case "sysproxy", "system-proxy":
		return cmdSysProxy(ctx, sub)
	case "tun":
		return cmdTUN(ctx, sub)
	case "stats", "stat":
		return cmdStats(ctx, sub)
	case "web":
		return cmdWeb(ctx, sub)
	case "update":
		return cmdUpdate(ctx, sub)
	case "alerts", "alert":
		return cmdAlerts(ctx, sub)
	case "daemon":
		return cmdDaemon(ctx, sub)
	case "doctor":
		return cmdDoctor(ctx, sub)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printHelp()
		return 2
	}
}

func clientAPIURL(listen string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || port == "" {
		return "http://127.0.0.1:23330"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func extractGlobalFlags(raw []string, ctx *cliContext) ([]string, error) {
	out := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		a := raw[i]
		if a == "--" {
			out = append(out, raw[i:]...)
			break
		}
		switch {
		case a == "--json":
			ctx.jsonOut = true
		case a == "--api":
			if i+1 >= len(raw) || strings.HasPrefix(raw[i+1], "-") {
				return nil, errors.New("--api requires a value")
			}
			i++
			ctx.apiURL = normalizeAPIURL(raw[i])
			ctx.apiExplicit = ctx.apiURL != ""
		case strings.HasPrefix(a, "--api="):
			ctx.apiURL = normalizeAPIURL(strings.TrimPrefix(a, "--api="))
			ctx.apiExplicit = ctx.apiURL != ""
		case a == "--token":
			if i+1 >= len(raw) || strings.HasPrefix(raw[i+1], "-") {
				return nil, errors.New("--token requires a value")
			}
			i++
			ctx.token = raw[i]
		case strings.HasPrefix(a, "--token="):
			ctx.token = strings.TrimPrefix(a, "--token=")
		case len(out) == 0 && a == "--scope":
			if i+1 >= len(raw) || strings.HasPrefix(raw[i+1], "-") {
				return nil, errors.New("--scope requires a value (user|system)")
			}
			i++
			sc, err := normalizeScopeFlag(raw[i])
			if err != nil {
				return nil, err
			}
			ctx.scope = sc
		case len(out) == 0 && strings.HasPrefix(a, "--scope="):
			sc, err := normalizeScopeFlag(strings.TrimPrefix(a, "--scope="))
			if err != nil {
				return nil, err
			}
			ctx.scope = sc
		case strings.HasPrefix(a, "-psn_"):
			// macOS LaunchServices may pass a Process Serial Number when launching .app bundles.
		default:
			out = append(out, a)
		}
	}
	return out, nil
}

func normalizeAPIURL(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
		return "http://" + v
	}
	return strings.TrimRight(v, "/")
}

func normalizeScopeFlag(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "auto":
		return config.ScopeAuto, nil
	case "user":
		return config.ScopeUser, nil
	case "system":
		return config.ScopeSystem, nil
	default:
		return "", fmt.Errorf("无效的 --scope 值 %q（仅支持 user 或 system）", v)
	}
}

func cmdApp(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("app", flag.ContinueOnError)
	listen := fs.String("listen", "", "覆盖管理 API 与界面监听地址")
	minimized := fs.Bool("minimized", false, "启动后静默驻留顶部菜单栏")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"minimized": true}); err != nil {
		return 2
	}

	if !desktop.Supported() {
		if code, handled := launchSiblingDesktop(args); handled {
			return code
		}
		fmt.Fprintln(os.Stderr, "当前环境不支持图形桌面界面，自动切换为后台服务模式...")
		return cmdServe(ctx, args)
	}
	app.BuildMode = "desktop"

	if err := ctx.paths.Ensure(); err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		return 1
	}

	// Cache current executable / .app bundle path BEFORE any self-update can swap it on disk.
	cachedTargetKind, cachedTargetPath := updater.ResolveCurrentAppTarget()

	// Enforce strict single-instance desktop UI / menu bar icon lock so enabling both
	// system LaunchDaemon and user LaunchAgent (or double-clicking HS-PRX.app again)
	// never spawns two menu bar icons or two GUI processes.
	// When a recent in-place upgrade relaunch marker is present, wait patiently for the
	// exiting older desktop process to release the lock instead of activating the dying instance.
	relaunchPending := updater.HasRecentRelaunchMarker(ctx.paths.RuntimeDir, 45*time.Second)
	var desktopLock *daemon.InstanceLock
	var lockErr error
	desktopLockDeadline := time.Now().Add(12 * time.Second)
	for {
		desktopLock, lockErr = daemon.AcquireDesktopLock(ctx.paths.RuntimeDir)
		if lockErr == nil {
			break
		}
		if errors.Is(lockErr, daemon.ErrAlreadyRunning) && relaunchPending && time.Now().Before(desktopLockDeadline) {
			time.Sleep(150 * time.Millisecond)
			continue
		}
		break
	}
	if lockErr != nil {
		if errors.Is(lockErr, daemon.ErrAlreadyRunning) {
			if !*minimized {
				desktop.ActivateExisting(daemon.ReadDesktopLockPID(ctx.paths.RuntimeDir))
			}
			return 0
		}
		fmt.Fprintf(os.Stderr, "错误：%v\n", lockErr)
		return 1
	}
	defer desktopLock.Release()

	var (
		lock                  *daemon.InstanceLock
		eng                   *app.Engine
		srv                   *api.Server
		uiURL                 string
		attached              bool
		attachedSystemService bool
		winPipeInfo           daemon.WindowsServicePipeInfo
		err                   error
	)
	isolatedEnv := strings.TrimSpace(os.Getenv("HS_PRX_CONFIG_DIR")) != "" ||
		strings.TrimSpace(os.Getenv("HS_PRX_DATA_DIR")) != ""
	if runtime.GOOS == "windows" && !isolatedEnv && ctx.scope != config.ScopeUser && strings.TrimSpace(*listen) == "" {
		if info, perr := daemon.QueryWindowsSystemServicePipe(); perr == nil && info.OK {
			if u, uerr := url.Parse(strings.TrimSpace(info.APIURL)); uerr == nil && u.Scheme == "http" && listenIsLoopback(u.Host) {
				attached = true
				attachedSystemService = true
				winPipeInfo = info
				uiURL = buildDesktopUIURL(info.APIURL, "", info.DesktopKey)
			}
		}
	}
	if !attachedSystemService {
		lock, eng, srv, uiURL, attached, err = startOrAttachRuntime(ctx, *listen, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误：%v\n", err)
			return 1
		}
	}
	updater.ClearRelaunchMarker(ctx.paths.RuntimeDir)

	apiBase := ctx.apiURL
	apiTok := ctx.token
	deskKey := ""
	attachedDaemonPID := 0
	if attachedSystemService {
		apiBase = winPipeInfo.APIURL
		apiTok = ""
		deskKey = winPipeInfo.DesktopKey
		attachedDaemonPID = winPipeInfo.PID
	} else if !attached && srv != nil {
		apiBase = srv.URL()
		apiTok = strings.TrimSpace(eng.Config().API.Token)
		deskKey = srv.DesktopKey()
	} else if attached {
		rtListen, rtKey, rtPID := readRuntimeAPIInfoWithPID(ctx.paths)
		if rtListen != "" {
			apiBase = clientAPIURL(rtListen)
		}
		deskKey = rtKey
		attachedDaemonPID = rtPID
	}

	var restartOnce sync.Once
	triggerDesktopRestart := func(targetKind, targetPath, version string, serverPID int) {
		restartOnce.Do(func() {
			if strings.TrimSpace(targetPath) == "" {
				targetKind = cachedTargetKind
				targetPath = cachedTargetPath
			}
			_ = updater.WriteRelaunchMarker(ctx.paths.RuntimeDir, os.Getpid(), version)
			extraWaitPID := 0
			if attached {
				if serverPID > 1 && serverPID != os.Getpid() {
					extraWaitPID = serverPID
				} else if attachedDaemonPID > 1 && attachedDaemonPID != os.Getpid() {
					extraWaitPID = attachedDaemonPID
				}
			}
			if strings.TrimSpace(targetPath) != "" {
				_ = updater.SpawnRelaunchHelperWithOptions(updater.RelaunchOptions{
					TargetKind:   targetKind,
					TargetPath:   targetPath,
					OrigArgs:     os.Args[1:],
					DataDir:      ctx.paths.DataDir,
					RuntimeDir:   ctx.paths.RuntimeDir,
					WaitPID:      os.Getpid(),
					ExtraWaitPID: extraWaitPID,
				})
			}
			// Safety watchdog: ensure the exiting desktop process never hangs indefinitely
			// and blocks the relaunch helper from bringing up the upgraded app.
			time.AfterFunc(10*time.Second, func() {
				if !attached && lock != nil {
					lock.Release()
				}
				desktopLock.Release()
				os.Exit(0)
			})
			desktop.Quit()
		})
	}

	if !attached && eng != nil {
		eng.SetRestartHandler(func(res updater.AppResult) {
			if runtime.GOOS == "windows" && res.RestartPending && res.CoordinatorPID > 0 {
				// External Windows update coordinator already spawned outside installDir; exit cleanly
				// without spawning a duplicate relaunch helper.
				restartOnce.Do(func() {
					time.AfterFunc(10*time.Second, func() {
						if lock != nil {
							lock.Release()
						}
						desktopLock.Release()
						os.Exit(0)
					})
					desktop.Quit()
				})
				return
			}
			triggerDesktopRestart(res.TargetKind, res.TargetPath, res.Version, res.ServerPID)
		})
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, stopSignals()...)
	// The signal is consumed exactly once; both the desktop loop (via desktop.Quit) and the
	// service fallback below (via stopCtx) observe it.
	stopCtx := watchStopSignal(sigCh, desktop.Quit)

	var attachTarget *desktop.AttachTarget
	if attachedSystemService {
		attachTarget = desktop.NewAttachTarget(func() (string, string) {
			if info, perr := daemon.QueryWindowsSystemServicePipe(); perr == nil && info.OK {
				if u, uerr := url.Parse(strings.TrimSpace(info.APIURL)); uerr == nil && u.Scheme == "http" && listenIsLoopback(u.Host) {
					return info.APIURL, info.DesktopKey
				}
			}
			return "", ""
		}, apiBase, deskKey)
	} else if attached {
		// The daemon may restart on a new port while we stay attached: the event stream and the
		// tray's management requests look its address and desktop key up again every time.
		attachTarget = desktop.NewAttachTarget(func() (string, string) { return attachedDaemonTarget(ctx.paths) }, apiBase, deskKey)
	}
	freshDesktopURL := func() string {
		if !attached && srv != nil {
			liveTok := strings.TrimSpace(eng.Config().API.Token)
			return buildDesktopUIURL(srv.URL(), liveTok, srv.DesktopKey())
		}
		liveBase, liveKey := apiBase, deskKey
		if attachTarget != nil {
			liveBase, liveKey = attachTarget.Current()
		}
		if liveBase != "" {
			return buildDesktopUIURL(liveBase, apiTok, liveKey)
		}
		return uiURL
	}

	err = desktop.Run(desktop.Options{
		Engine:       eng,
		APIURL:       apiBase,
		APIToken:     apiTok,
		DesktopKey:   deskKey,
		AttachTarget: attachTarget,
		URL:          uiURL,
		FreshURL:     freshDesktopURL,
		Title:        "HS-PRX",
		Minimized:    *minimized,
		OnAppRestart: triggerDesktopRestart,
		OnQuit: func() {
			if !attached {
				shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutCtx)
				_ = eng.Shutdown()
				lock.Release()
			}
			desktopLock.Release()
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "桌面界面启动失败（%v），自动降级为后台服务模式\n", err)
		if attached {
			return 0
		}
		fmt.Printf("HS-PRX v%s 已启动，管理界面与 API 地址：%s\n", app.Version, srv.URL())
		<-stopCtx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = eng.Shutdown()
		lock.Release()
	}
	return 0
}

// attachedDaemonTarget reads the attached daemon's current API base URL and desktop key from its
// runtime files. Whatever cannot be read (daemon down, file missing or malformed) is returned
// empty so the caller keeps its previous value; it never guesses the default 127.0.0.1:23330.
func attachedDaemonTarget(paths config.Paths) (apiURL, desktopKey string) {
	rtListen, rtKey := readRuntimeAPIInfo(paths)
	if _, port, err := net.SplitHostPort(rtListen); err == nil && port != "" {
		apiURL = clientAPIURL(rtListen)
	}
	return apiURL, rtKey
}

// watchStopSignal waits for the first value on sigCh, then cancels the returned context and
// runs onStop. Only this goroutine receives from sigCh, so a single Ctrl-C / SIGTERM reaches
// every waiter instead of being swallowed by whichever receiver happened to read it first.
func watchStopSignal(sigCh <-chan os.Signal, onStop func()) context.Context {
	stopCtx, cancel := context.WithCancel(context.Background())
	go func() {
		<-sigCh
		cancel()
		if onStop != nil {
			onStop()
		}
	}()
	return stopCtx
}

func cmdServe(ctx *cliContext, args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "", "覆盖管理 API 与界面监听地址")
	webRandom := fs.Bool("web-random", false, "无头模式：若尚未设置 Web 登录凭据，则开启 Web 管理并自动生成账号密码（不改变监听地址，新安装默认仅本机 127.0.0.1）")
	noWeb := fs.Bool("no-web", false, "仅运行代理与本地 CLI API，禁用静态 Web 管理页面")
	daemonMode := fs.Bool("daemon", false, "以守护服务模式运行（若桌面端正在运行则静默待机接管）")
	serviceRun := fs.Bool("service-run", false, "由 Windows 服务控制管理器（SCM）调用的系统服务运行模式")
	if err := parseFlagsFlexible(fs, args, map[string]bool{"daemon": true, "web-random": true, "no-web": true, "service-run": true}); err != nil {
		return 2
	}

	var bootstrap *webBootstrap
	preStart := func() error {
		if *noWeb {
			if _, err := ctx.store.Update(func(c *config.Config) error {
				c.API.SetWebUIEnabled(false)
				return nil
			}); err != nil {
				return fmt.Errorf("应用 --no-web 参数失败：%w", err)
			}
		} else if *webRandom {
			// Also runs with --listen: a non-loopback override is refused without credentials.
			b, err := ensureRandomWebConfig(ctx)
			if err != nil {
				return fmt.Errorf("初始化无头 Web 管理配置失败：%w", err)
			}
			bootstrap = b
		}
		return nil
	}

	if *serviceRun {
		return runAsWindowsService(ctx, *listen, preStart)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, stopSignals()...)

	var (
		lock *daemon.InstanceLock
		eng  *app.Engine
		srv  *api.Server
		err  error
	)
	for {
		lock, eng, srv, _, _, err = startOrAttachRuntimeWithHook(ctx, *listen, false, preStart)
		if err == nil {
			break
		}
		if *daemonMode && errors.Is(err, daemon.ErrAlreadyRunning) {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-sigCh:
				timer.Stop()
				return 0
			case <-timer.C:
				continue
			}
		}
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		return 1
	}
	defer lock.Release()

	restartCh := make(chan struct{}, 1)
	eng.SetRestartHandler(func(res updater.AppResult) {
		if !(runtime.GOOS == "windows" && res.RestartPending && res.CoordinatorPID > 0) {
			_ = updater.SpawnRelaunchHelperWithOptions(updater.RelaunchOptions{
				TargetKind: res.TargetKind,
				TargetPath: res.TargetPath,
				OrigArgs:   os.Args[1:],
				DataDir:    ctx.paths.DataDir,
				RuntimeDir: ctx.paths.RuntimeDir,
				WaitPID:    os.Getpid(),
			})
		}
		select {
		case restartCh <- struct{}{}:
		default:
		}
	})

	// Never log API tokens or passwords. A password generated by --web-random during this very
	// start is shown once, and only when stdout is an interactive terminal (never into
	// journald / docker logs); otherwise just the username and how to set a password.
	fmt.Printf("HS-PRX v%s 已启动，控制 API 地址：%s\n", app.Version, srv.URL())
	liveCfg := eng.Config()
	if liveCfg.API.IsWebUIEnabled() {
		if urls := buildAccessibleWebURLs(srv.Addr()); len(urls) > 0 {
			for _, u := range urls {
				fmt.Printf("  Web 管理入口：%s\n", u)
			}
			if bootstrap != nil {
				printBootstrapCredentials(os.Stdout, bootstrap, liveCfg.API, stdoutIsTerminal())
			} else if liveCfg.API.HasAuth() {
				fmt.Println("  已启用身份验证保护：查看登录账号执行 hs-prx web info，忘记密码执行 hs-prx web passwd 重置")
			}
			if listenIsLoopback(srv.Addr()) {
				printRemoteAccessHints(srv.Addr(), "  ")
			}
		}
	} else {
		fmt.Println("  Web 管理界面已关闭（仅本地 API / CLI 模式；如需开启请执行：hs-prx web on 或 hs-prx web enable）")
	}

	restarting := false
	select {
	case <-sigCh:
	case <-restartCh:
		restarting = true
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	_ = eng.Shutdown()
	if restarting && updater.IsManagedByServiceManager() {
		// Return non-zero so launchd (KeepAlive: { SuccessfulExit: false }) and systemd
		// immediately restart the newly upgraded binary cleanly.
		return updater.RestartExitCode
	}
	return 0
}

func runAsWindowsService(ctx *cliContext, listenOverride string, preStart func() error) int {
	if runtime.GOOS != "windows" {
		fmt.Fprintln(os.Stderr, "错误：--service-run 仅适用于 Windows 系统服务")
		return 2
	}
	app.BuildMode = "service"
	updater.SetRunningAsWindowsService(true)
	if ctx.scope != config.ScopeSystem {
		ctx.scope = config.ScopeSystem
		if resolved, err := config.ResolvePathsForScope(config.ScopeSystem); err == nil {
			ctx.paths = resolved
			ctx.store = config.NewStore(resolved)
		}
	}
	err := daemon.RunWindowsService(func(ready func(), stopCh <-chan struct{}, powerCh <-chan int) error {
		lock, eng, srv, _, _, err := startOrAttachRuntimeWithHook(ctx, listenOverride, false, preStart)
		if err != nil {
			return err
		}
		defer lock.Release()

		svcAcct := daemon.WindowsServiceVirtualAccount
		if isElevated() {
			if st, serr := daemon.Status(true); serr == nil && strings.TrimSpace(st.ServiceAccount) != "" {
				svcAcct = st.ServiceAccount
			} else {
				svcAcct = daemon.WindowsServiceLocalSystem
			}
		}
		pipeSrv, pipeErr := daemon.StartWindowsServicePipeServer(func(clientIsAdmin bool) daemon.WindowsServicePipeInfo {
			info := daemon.WindowsServicePipeInfo{
				OK:             true,
				APIURL:         srv.URL(),
				Version:        app.Version,
				ServiceAccount: svcAcct,
				CoreRunning:    eng.Core().Status().Running,
				TUNCapable:     isElevated() && daemon.IsWindowsServiceAccountLocalSystem(svcAcct),
				AuthRequired:   true,
				PID:            os.Getpid(),
			}
			if clientIsAdmin {
				info.DesktopKey = srv.DesktopKey()
			}
			return info
		})
		if pipeErr != nil {
			fmt.Fprintf(os.Stderr, "警告：启动系统服务命名管道失败：%v\n", pipeErr)
		} else {
			defer pipeSrv.Close()
		}

		restartCh := make(chan struct{}, 1)
		eng.SetRestartHandler(func(_ updater.AppResult) {
			select {
			case restartCh <- struct{}{}:
			default:
			}
		})

		donePower := make(chan struct{})
		go func() {
			defer close(donePower)
			for {
				select {
				case ev, ok := <-powerCh:
					if !ok {
						return
					}
					if ev == daemon.WindowsPowerEventWake {
						eng.HandleSystemWake()
					}
				case <-stopCh:
					return
				}
			}
		}()

		ready()

		restarting := false
		select {
		case <-stopCh:
		case <-restartCh:
			restarting = true
		}

		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = eng.Shutdown()
		if restarting {
			return daemon.ErrServiceRestartRequested
		}
		return nil
	})
	if errors.Is(err, daemon.ErrServiceRestartRequested) {
		return updater.RestartExitCode
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		return 1
	}
	return 0
}

func buildDesktopUIURL(baseURL, token, desktopKey string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	if u.Path == "" {
		u.Path = "/"
	}
	q := u.Query()
	q.Set("desktop", "1")
	// On Windows, WebView2 injects X-HS-PRX-Desktop-Key via exact-origin WebResourceRequested;
	// never place long-lived desktop keys or API tokens in the URL query string.
	if runtime.GOOS != "windows" {
		if desktopKey != "" {
			q.Set("dk", desktopKey)
		}
		if token != "" {
			q.Set("token", token)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func startOrAttachRuntime(ctx *cliContext, listenOverride string, allowAttach bool) (*daemon.InstanceLock, *app.Engine, *api.Server, string, bool, error) {
	return startOrAttachRuntimeWithHook(ctx, listenOverride, allowAttach, nil)
}

func startOrAttachRuntimeWithHook(ctx *cliContext, listenOverride string, allowAttach bool, preStart func() error) (*daemon.InstanceLock, *app.Engine, *api.Server, string, bool, error) {
	if err := ctx.paths.Ensure(); err != nil {
		return nil, nil, nil, "", false, err
	}

	var (
		lock *daemon.InstanceLock
		err  error
	)
	attachDeadline := time.Now().Add(15 * time.Second)
	for {
		lock, err = daemon.AcquireInstanceLock(ctx.paths.RuntimeDir)
		if err == nil {
			break
		}
		if !errors.Is(err, daemon.ErrAlreadyRunning) || !allowAttach {
			return nil, nil, nil, "", false, err
		}

		// Refresh live daemon listen address & desktop key on every attempt so we seamlessly
		// attach even if the background service just restarted or bound a new port.
		rtListen, rtKey := readRuntimeAPIInfo(ctx.paths)
		if rtListen != "" {
			ctx.apiURL = clientAPIURL(rtListen)
		}
		if ctx.apiURL != "" {
			var snap app.StatusSnapshot
			if pingErr := ctx.apiDo(http.MethodGet, "/api/status", nil, &snap); pingErr == nil {
				attachURL := buildDesktopUIURL(ctx.apiURL, ctx.token, rtKey)
				return nil, nil, nil, attachURL, true, nil
			}
		}

		// During an in-place upgrade restart or boot-time startup, the background daemon may
		// temporarily hold hs-prx.lock while shutting down or initializing sing-box before HTTP
		// comes up. Wait patiently and retry instead of exiting immediately.
		if !time.Now().Before(attachDeadline) {
			return nil, nil, nil, "", false, err
		}
		time.Sleep(250 * time.Millisecond)
	}

	if preStart != nil {
		if err := preStart(); err != nil {
			lock.Release()
			return nil, nil, nil, "", false, err
		}
	}

	eng, err := app.NewEngine(ctx.paths)
	if err != nil {
		lock.Release()
		return nil, nil, nil, "", false, err
	}
	if err := eng.Start(context.Background()); err != nil {
		_ = eng.Shutdown()
		lock.Release()
		return nil, nil, nil, "", false, err
	}

	srv := api.NewServer(eng, ui.FS())
	listenAddr := strings.TrimSpace(listenOverride)
	if listenAddr == "" {
		listenAddr = eng.Config().API.Listen
	}
	bound, err := srv.Start(listenAddr)
	if err != nil && allowAttach && runtime.GOOS == "windows" && strings.TrimSpace(listenOverride) == "" && listenIsLoopback(listenAddr) {
		// Personal Windows desktop: if default 127.0.0.1:23330 is already occupied (for example
		// by a separate Windows System Service instance or Hyper-V excluded port range), fall back
		// cleanly to an ephemeral loopback port and record it in user runtime files so the desktop
		// UI and user-scope CLI always remain reachable.
		bound, err = srv.Start("127.0.0.1:0")
	}
	if err != nil {
		_ = eng.Shutdown()
		lock.Release()
		return nil, nil, nil, "", false, err
	}
	uiURL := "http://" + bound
	tok := strings.TrimSpace(eng.Config().API.Token)
	if allowAttach {
		uiURL = buildDesktopUIURL(uiURL, tok, srv.DesktopKey())
	} else if tok != "" {
		uiURL += "/?token=" + url.QueryEscape(tok)
	}
	return lock, eng, srv, uiURL, false, nil
}

func cmdStatus(ctx *cliContext) int {
	var snap app.StatusSnapshot
	err := ctx.apiDo(http.MethodGet, "/api/status", nil, &snap)
	if err == nil {
		if ctx.jsonOut {
			return printJSON(snap)
		}
		coreStr := "stopped"
		if snap.Core.Running {
			coreStr = fmt.Sprintf("running (sing-box %s, pid %d)", snap.Core.Version, snap.Core.PID)
		}
		fmt.Printf("HS-PRX v%s | core: %s | routing: %s | remote_dns: %v\n",
			snap.Version, coreStr, snap.Routing.Mode, snap.Core.RemoteDNSEnabled)
		if !snap.HostNetwork.Online && snap.HostNetwork.Reason != "" {
			fmt.Printf("HOST NETWORK: offline (%s) - %s\n", snap.HostNetwork.Reason, snap.HostNetwork.Message)
		}
		if len(snap.CriticalDown) > 0 {
			fmt.Printf("CRITICAL ALL DOWN: %s\n", strings.Join(snap.CriticalDown, ", "))
		}
		for _, er := range snap.Endpoints {
			ep := er.Endpoint
			active := er.ActiveNodeName
			if active == "" {
				active = "(none)"
			}
			if er.AllDown {
				active = "ALL DOWN"
			}
			fmt.Printf("  %-12s %s:%d %-6s auth=%v -> %s\n", ep.ID, ep.Listen, ep.Port, ep.Protocol, ep.Auth.Enabled, active)
		}
		return 0
	}
	if !isDaemonUnreachable(err) {
		return fail(err)
	}

	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	if ctx.jsonOut {
		return printJSON(map[string]any{
			"running":   false,
			"routing":   cfg.Routing.Mode,
			"dns":       cfg.DNS,
			"endpoints": len(cfg.Endpoints),
			"nodes":     len(cfg.Nodes),
			"config":    ctx.paths.ConfigFile,
		})
	}
	fmt.Printf("HS-PRX daemon not running | routing: %s | ports: %d | nodes: %d\n", cfg.Routing.Mode, len(cfg.Endpoints), len(cfg.Nodes))
	return 0
}

func cmdNode(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hs-prx node <ls|add|import|country|rm|probe>")
		return 2
	}
	switch args[0] {
	case "ls", "list":
		var snap app.StatusSnapshot
		err := ctx.apiDo(http.MethodGet, "/api/status", nil, &snap)
		if err == nil {
			list := snap.Nodes
			if ctx.jsonOut {
				return printJSON(list)
			}
			if len(list) == 0 {
				fmt.Println("（暂无节点）")
				return 0
			}
			groupNames := map[string]string{}
			for _, g := range snap.Groups {
				groupNames[g.ID] = g.Name
			}
			for _, nr := range list {
				realLat := "-"
				if nr.Health.LatencyMS > 0 {
					realLat = fmt.Sprintf("%dms", nr.Health.LatencyMS)
				}
				tcpLat := "-"
				if nr.Health.TCPPingMS > 0 {
					tcpLat = fmt.Sprintf("%dms", nr.Health.TCPPingMS)
				} else if nr.Health.TCPPingError != "" {
					tcpLat = "失败"
				}
				spdStr := "-"
				if nr.Health.SpeedMbps > 0 {
					spdStr = fmt.Sprintf("%.1fMbps", nr.Health.SpeedMbps)
				} else if nr.Health.SpeedError != "" {
					spdStr = "失败"
				}
				nameCol := nr.Node.Name
				if nr.Health.CountryFlag != "" {
					nameCol = nr.Health.CountryFlag + " " + nameCol
				}
				grpCol := ""
				if gn := groupNames[nr.Node.GroupID]; gn != "" {
					grpCol = "[" + gn + "] "
				}
				fmt.Printf("%-14s %s%-22s %s:%d  %-8s 真实:%-7s TCP:%-7s 速度:%s\n",
					nr.Node.ID, grpCol, nameCol, nr.Node.Server, nr.Node.Port, nr.Health.Status, realLat, tcpLat, spdStr)
			}
			return 0
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(cfg.Redacted().Nodes)
		}
		for _, n := range cfg.Nodes {
			fmt.Printf("%-14s %-18s %s:%d\n", n.ID, n.Name, n.Server, n.Port)
		}
		return 0

	case "add":
		fs := flag.NewFlagSet("node add", flag.ContinueOnError)
		name := fs.String("name", "", "node display name")
		server := fs.String("server", "", "server host or IP")
		port := fs.Int("port", 443, "server port")
		password := fs.String("password", "", "AnyTLS password")
		sni := fs.String("sni", "", "TLS SNI")
		insecure := fs.Bool("insecure", false, "skip TLS cert verification")
		alpn := fs.String("alpn", "", "comma-separated ALPN list")
		fp := fs.String("fp", "", "uTLS fingerprint")
		group := fs.String("group", "", "node group ID")
		country := fs.String("country", "", "2-letter ISO country code (e.g. US, HK, JP)")
		bind := fs.String("bind", "", "endpoint ID to bind")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"insecure": true}); err != nil {
			return 2
		}
		var alpnList []string
		if *alpn != "" {
			for _, s := range strings.Split(*alpn, ",") {
				if t := strings.TrimSpace(s); t != "" {
					alpnList = append(alpnList, t)
				}
			}
		}
		payload := map[string]any{
			"name":             *name,
			"group_id":         strings.TrimSpace(*group),
			"country_code":     strings.TrimSpace(*country),
			"server":           *server,
			"port":             *port,
			"password":         *password,
			"sni":              *sni,
			"insecure":         *insecure,
			"alpn":             alpnList,
			"fingerprint":      *fp,
			"enabled":          true,
			"bind_endpoint_id": *bind,
		}
		var created config.Node
		err := ctx.apiDo(http.MethodPost, "/api/nodes", payload, &created)
		if err == nil {
			return printResult(ctx, created, fmt.Sprintf("added node %s (%s)", created.ID, created.Name))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		node := config.Node{
			ID:          config.NewID("node"),
			Name:        *name,
			GroupID:     strings.TrimSpace(*group),
			CountryCode: strings.TrimSpace(*country),
			Server:      *server,
			Port:        *port,
			Password:    *password,
			SNI:         *sni,
			Insecure:    *insecure,
			ALPN:        alpnList,
			Fingerprint: *fp,
			Enabled:     true,
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			if *bind != "" {
				found := false
				for i := range c.Endpoints {
					if c.Endpoints[i].ID == *bind {
						if err := c.BindGroupConflict(c.Endpoints[i], node.GroupID); err != nil {
							return err
						}
						if c.Endpoints[i].GroupID != "" {
							if node.GroupID == "" {
								node.GroupID = c.Endpoints[i].GroupID
							}
						} else {
							c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, node.ID)
						}
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("bind endpoint %q not found", *bind)
				}
			}
			c.Nodes = append(c.Nodes, node)
			return nil
		}); err != nil {
			return fail(err)
		}
		node.Password = ""
		return printResult(ctx, node, fmt.Sprintf("added node %s (offline)", node.ID))

	case "import":
		fs := flag.NewFlagSet("node import", flag.ContinueOnError)
		group := fs.String("group", "", "node group ID for imported nodes")
		bind := fs.String("bind", "", "endpoint ID to bind imported nodes")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		if fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx node import [--group grp-xxx] [--bind ep-default] <uri|file|url>")
			return 2
		}
		source := fs.Arg(0)
		input := source
		if info, err := os.Stat(source); err == nil && !info.IsDir() {
			b, err := os.ReadFile(source)
			if err != nil {
				return fail(err)
			}
			input = string(b)
		}
		var resp map[string]any
		err := ctx.apiDo(http.MethodPost, "/api/nodes/import", map[string]string{
			"input":            input,
			"group_id":         strings.TrimSpace(*group),
			"bind_endpoint_id": *bind,
		}, &resp)
		if err == nil {
			return printResult(ctx, resp, fmt.Sprintf("imported %v node(s)", resp["count"]))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}

		var nodes []config.Node
		if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
			nodes, err = config.FetchSubscription(context.Background(), input, &http.Client{Timeout: 20 * time.Second})
		} else {
			nodes, err = config.ParseNodesInput(input)
		}
		if err != nil {
			return fail(err)
		}
		gid := strings.TrimSpace(*group)
		if err := ctx.mutateOffline(func(c *config.Config) error {
			if gid != "" {
				for i := range nodes {
					nodes[i].GroupID = gid
				}
			}
			if *bind != "" {
				found := false
				for i := range c.Endpoints {
					if c.Endpoints[i].ID == *bind {
						if err := c.BindGroupConflict(c.Endpoints[i], gid); err != nil {
							return err
						}
						if c.Endpoints[i].GroupID != "" {
							if gid == "" {
								for j := range nodes {
									nodes[j].GroupID = c.Endpoints[i].GroupID
								}
							}
						} else {
							for _, n := range nodes {
								c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, n.ID)
							}
						}
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("bind endpoint %q not found", *bind)
				}
			}
			c.Nodes = append(c.Nodes, nodes...)
			return nil
		}); err != nil {
			return fail(err)
		}
		for i := range nodes {
			nodes[i].Password = ""
		}
		return printResult(ctx, map[string]any{"count": len(nodes), "nodes": nodes}, fmt.Sprintf("imported %d node(s) (offline)", len(nodes)))

	case "country":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx node country <node-id> <ISO-2-code|--auto>")
			return 2
		}
		id := args[1]
		code := strings.TrimSpace(args[2])
		if code == "--auto" || strings.EqualFold(code, "auto") || code == "-" {
			code = ""
		}
		var resp map[string]any
		err := ctx.apiDo(http.MethodPut, "/api/nodes/"+url.PathEscape(id)+"/country", map[string]string{
			"country_code": code,
		}, &resp)
		if err == nil {
			if code == "" {
				return printResult(ctx, resp, fmt.Sprintf("节点 %s 已恢复自动识别归属地", id))
			}
			return printResult(ctx, resp, fmt.Sprintf("节点 %s 归属地已设为 %v %v (%v)", id, resp["country_flag"], resp["country_name"], resp["country_code"]))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		norm := ""
		if code != "" {
			norm = geoip.NormalizeCountryCode(code)
			if norm == "" {
				return fail(fmt.Errorf("无效的国家代码 %q", code))
			}
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Nodes {
				if c.Nodes[i].ID == id {
					c.Nodes[i].CountryCode = norm
					return nil
				}
			}
			return fmt.Errorf("node %q not found", id)
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]string{"id": id, "country_code": norm}, fmt.Sprintf("updated node %s country=%q (offline)", id, norm))

	case "rm", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx node rm <node-id>")
			return 2
		}
		id := args[1]
		var resp map[string]any
		err := ctx.apiDo(http.MethodDelete, "/api/nodes/"+url.PathEscape(id), nil, &resp)
		if err == nil {
			return printResult(ctx, resp, "deleted node "+id)
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			idx := -1
			for i, n := range c.Nodes {
				if n.ID == id {
					idx = i
					break
				}
			}
			if idx < 0 {
				return fmt.Errorf("node %q not found", id)
			}
			c.Nodes = append(c.Nodes[:idx], c.Nodes[idx+1:]...)
			for i := range c.Endpoints {
				var keep []string
				for _, nid := range c.Endpoints[i].NodeIDs {
					if nid != id {
						keep = append(keep, nid)
					}
				}
				c.Endpoints[i].NodeIDs = keep
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]string{"deleted": id}, "deleted node "+id)

	case "probe":
		fs := flag.NewFlagSet("node probe", flag.ContinueOnError)
		mode := fs.String("mode", "", "测速模式：real | tcp | speed | all（默认 real+tcp）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		body := map[string]any{}
		if fs.NArg() > 0 {
			body["node_id"] = fs.Arg(0)
		}
		if strings.TrimSpace(*mode) != "" {
			body["mode"] = strings.TrimSpace(*mode)
		}
		var resp map[string]any
		if err := ctx.apiDo(http.MethodPost, "/api/nodes/probe", body, &resp); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(resp)
		}
		if rawSt, ok := resp["status"].(map[string]any); ok {
			printProbeStatusLine(rawSt)
			return 0
		}
		if nodesMap, ok := resp["nodes"].(map[string]any); ok {
			for _, v := range nodesMap {
				if st, ok := v.(map[string]any); ok {
					printProbeStatusLine(st)
				}
			}
			return 0
		}
		fmt.Println("节点测速完成")
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown node subcommand %q\n", args[0])
		return 2
	}
}

func cmdGroup(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法：hs-prx group <ls|add|rename|strategy|assign|reorder|rm>")
		return 2
	}
	switch args[0] {
	case "ls", "list":
		var list []map[string]any
		err := ctx.apiDo(http.MethodGet, "/api/groups", nil, &list)
		if err == nil {
			if ctx.jsonOut {
				return printJSON(list)
			}
			if len(list) == 0 {
				fmt.Println("（暂无节点分组）")
				return 0
			}
			for _, g := range list {
				nids, _ := g["node_ids"].([]any)
				epids, _ := g["endpoint_ids"].([]any)
				strat, _ := g["strategy"].(string)
				if strat == "" {
					strat = config.GroupStrategyOrder
				}
				fmt.Printf("%-14s %-18s 策略:%-8s 节点:%d  绑定端口:%d\n", g["id"], g["name"], strat, len(nids), len(epids))
			}
			return 0
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(cfg.Groups)
		}
		if len(cfg.Groups) == 0 {
			fmt.Println("（暂无节点分组）")
			return 0
		}
		for _, g := range cfg.Groups {
			fmt.Printf("%-14s %-18s 节点:%d\n", g.ID, g.Name, len(cfg.GroupNodeIDs(g.ID)))
		}
		return 0

	case "add", "create":
		fs := flag.NewFlagSet("group add", flag.ContinueOnError)
		nodesFlag := fs.String("nodes", "", "初始归入该分组的节点 ID（逗号分隔）")
		strategyFlag := fs.String("strategy", config.GroupStrategyOrder, "分组路由策略：order（按顺序）| fastest（自动最快）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		if fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group add <分组名称> [--strategy order|fastest] [--nodes node1,node2]")
			return 2
		}
		name := strings.TrimSpace(fs.Arg(0))
		strategy := strings.ToLower(strings.TrimSpace(*strategyFlag))
		if strategy == "" {
			strategy = config.GroupStrategyOrder
		}
		var nids []string
		if *nodesFlag != "" {
			for _, s := range strings.Split(*nodesFlag, ",") {
				if t := strings.TrimSpace(s); t != "" {
					nids = append(nids, t)
				}
			}
		}
		var created map[string]any
		err := ctx.apiDo(http.MethodPost, "/api/groups", map[string]any{
			"name":     name,
			"strategy": strategy,
			"node_ids": nids,
		}, &created)
		if err == nil {
			return printResult(ctx, created, fmt.Sprintf("已创建分组 %v（%v）", created["id"], created["name"]))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		gid := config.NewID("grp")
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.Groups = append(c.Groups, config.NodeGroup{ID: gid, Name: name, Strategy: strategy})
			if len(nids) > 0 {
				nodeByID := make(map[string]config.Node, len(c.Nodes))
				for _, n := range c.Nodes {
					nodeByID[n.ID] = n
				}
				seen := make(map[string]struct{}, len(nids))
				orderedMembers := make([]config.Node, 0, len(nids))
				for _, id := range nids {
					if _, dup := seen[id]; dup {
						continue
					}
					n, ok := nodeByID[id]
					if !ok {
						return fmt.Errorf("未找到节点 %q", id)
					}
					seen[id] = struct{}{}
					n.GroupID = gid
					orderedMembers = append(orderedMembers, n)
				}
				others := make([]config.Node, 0, len(c.Nodes))
				for _, n := range c.Nodes {
					if _, inNew := seen[n.ID]; !inNew {
						others = append(others, n)
					}
				}
				c.Nodes = append(others, orderedMembers...)
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, config.NodeGroup{ID: gid, Name: name}, fmt.Sprintf("已创建分组 %s（%s，离线）", gid, name))

	case "rename":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group rename <group-id> <新名称>")
			return 2
		}
		gid, name := args[1], strings.TrimSpace(args[2])
		var updated map[string]any
		err := ctx.apiDo(http.MethodPut, "/api/groups/"+url.PathEscape(gid), map[string]any{"name": name}, &updated)
		if err == nil {
			return printResult(ctx, updated, fmt.Sprintf("已重命名分组 %s → %s", gid, name))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Groups {
				if c.Groups[i].ID == gid {
					c.Groups[i].Name = name
					return nil
				}
			}
			return fmt.Errorf("未找到分组 %q", gid)
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, config.NodeGroup{ID: gid, Name: name}, fmt.Sprintf("已重命名分组 %s → %s（离线）", gid, name))

	case "strategy":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group strategy <group-id> <order|fastest>")
			return 2
		}
		gid, strat := args[1], strings.ToLower(strings.TrimSpace(args[2]))
		var updated map[string]any
		err := ctx.apiDo(http.MethodPut, "/api/groups/"+url.PathEscape(gid), map[string]any{"strategy": strat}, &updated)
		if err == nil {
			return printResult(ctx, updated, fmt.Sprintf("已更新分组 %s 策略 → %s", gid, strat))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Groups {
				if c.Groups[i].ID == gid {
					c.Groups[i].Strategy = strat
					return nil
				}
			}
			return fmt.Errorf("未找到分组 %q", gid)
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]string{"id": gid, "strategy": strat}, fmt.Sprintf("已更新分组 %s 策略 → %s（离线）", gid, strat))

	case "assign":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group assign <group-id> <node1,node2,...|--clear>")
			return 2
		}
		gid := args[1]
		// Always send a JSON array: the API treats a missing / null node_ids as "leave the
		// members unchanged", so --clear must send [] to really empty the group.
		nids := []string{}
		if args[2] != "--clear" {
			for _, s := range strings.Split(args[2], ",") {
				if t := strings.TrimSpace(s); t != "" {
					nids = append(nids, t)
				}
			}
			if len(nids) == 0 {
				return fail(errors.New("未指定任何节点；如需清空分组请使用 --clear"))
			}
		}
		var updated map[string]any
		err := ctx.apiDo(http.MethodPut, "/api/groups/"+url.PathEscape(gid), map[string]any{"node_ids": nids}, &updated)
		if err == nil {
			return printResult(ctx, updated, fmt.Sprintf("已更新分组 %s 内 %d 个节点（按指定顺序）", gid, len(nids)))
		}
		return fail(err)

	case "reorder":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group reorder <grp-id1,grp-id2,...>")
			return 2
		}
		var gids []string
		for _, s := range strings.Split(args[1], ",") {
			if t := strings.TrimSpace(s); t != "" {
				gids = append(gids, t)
			}
		}
		var resp map[string]any
		if err := ctx.apiDo(http.MethodPost, "/api/groups/reorder", map[string]any{"group_ids": gids}, &resp); err != nil {
			return fail(err)
		}
		return printResult(ctx, resp, fmt.Sprintf("已调整 %d 个分组顺序", len(gids)))

	case "rm", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx group rm <group-id>")
			return 2
		}
		gid := args[1]
		var resp map[string]any
		err := ctx.apiDo(http.MethodDelete, "/api/groups/"+url.PathEscape(gid), nil, &resp)
		if err == nil {
			return printResult(ctx, resp, "已删除分组 "+gid)
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			idx := -1
			for i, g := range c.Groups {
				if g.ID == gid {
					idx = i
					break
				}
			}
			if idx < 0 {
				return fmt.Errorf("未找到分组 %q", gid)
			}
			if gid == c.DefaultGroupID() || gid == config.DefaultGroupID || len(c.Groups) <= 1 {
				return errors.New("默认分组不可删除（可重命名或编辑组内节点）")
			}
			c.Groups = append(c.Groups[:idx], c.Groups[idx+1:]...)
			fallback := c.DefaultGroupID()
			for i := range c.Nodes {
				if c.Nodes[i].GroupID == gid {
					c.Nodes[i].GroupID = fallback
				}
			}
			for i := range c.Endpoints {
				if c.Endpoints[i].GroupID == gid {
					c.Endpoints[i].GroupID = fallback
					c.Endpoints[i].NodeIDs = []string{}
				}
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]string{"deleted": gid}, "已删除分组 "+gid)

	default:
		fmt.Fprintf(os.Stderr, "未知 group 子命令 %q\n", args[0])
		return 2
	}
}

func cmdPort(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hs-prx port <ls|add|set|bind|use|reorder|rm>")
		return 2
	}
	switch args[0] {
	case "ls", "list":
		var list []app.EndpointRuntime
		err := ctx.apiDo(http.MethodGet, "/api/endpoints", nil, &list)
		if err == nil {
			if ctx.jsonOut {
				return printJSON(list)
			}
			for _, er := range list {
				ep := er.Endpoint
				bindInfo := fmt.Sprintf("queue=%v", er.EffectiveNodeIDs)
				if er.GroupID != "" {
					bindInfo = fmt.Sprintf("group=%s(%s) queue=%v", er.GroupName, er.GroupID, er.EffectiveNodeIDs)
				}
				fmt.Printf("%-14s %-12s %s:%d %-6s auth=%v active=%s %s\n",
					ep.ID, ep.Name, ep.Listen, ep.Port, ep.Protocol, ep.Auth.Enabled, er.ActiveNodeName, bindInfo)
			}
			return 0
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			red := cfg.Redacted()
			groupNames := map[string]string{}
			groupStrats := map[string]string{}
			for _, g := range red.Groups {
				groupNames[g.ID] = g.Name
				groupStrats[g.ID] = g.Strategy
			}
			out := make([]app.EndpointRuntime, 0, len(red.Endpoints))
			for _, ep := range red.Endpoints {
				out = append(out, app.EndpointRuntime{
					Endpoint:         ep,
					GroupID:          ep.GroupID,
					GroupName:        groupNames[ep.GroupID],
					GroupStrategy:    groupStrats[ep.GroupID],
					EffectiveNodeIDs: cfg.EffectiveEndpointNodeIDs(ep),
				})
			}
			return printJSON(out)
		}
		for _, ep := range cfg.Endpoints {
			bindInfo := fmt.Sprintf("queue=%v", cfg.EffectiveEndpointNodeIDs(ep))
			if ep.GroupID != "" {
				bindInfo = fmt.Sprintf("group=%s queue=%v", ep.GroupID, cfg.EffectiveEndpointNodeIDs(ep))
			}
			fmt.Printf("%-14s %-12s %s:%d %-6s auth=%v %s\n",
				ep.ID, ep.Name, ep.Listen, ep.Port, ep.Protocol, ep.Auth.Enabled, bindInfo)
		}
		return 0

	case "add":
		fs := flag.NewFlagSet("port add", flag.ContinueOnError)
		name := fs.String("name", "", "endpoint name")
		proto := fs.String("protocol", "mixed", "mixed | http | socks5")
		listen := fs.String("listen", "127.0.0.1", "listen IP (127.0.0.1 or 0.0.0.0)")
		port := fs.Int("port", 23334, "listen port")
		authUser := fs.String("auth-user", "", "auth username")
		authPass := fs.String("auth-pass", "", "auth password（兼容旧用法：会留在 shell 历史与进程列表中，推荐 --auth-pass-stdin / --auth-pass-file）")
		authPassStdin := fs.Bool("auth-pass-stdin", false, "从标准输入读取端口认证密码（推荐）")
		authPassFile := fs.String("auth-pass-file", "", "从文件第一行读取端口认证密码（推荐）")
		groupID := fs.String("group", "", "node group ID to route automatically by group order")
		nodes := fs.String("nodes", "", "comma-separated ordered node IDs")
		docker := fs.Bool("docker", false, "添加给 Docker 容器 / 局域网使用的代理端口：默认绑定 docker0 网桥地址并强制账号密码认证")
		bridge := fs.String("bridge", "", "与 --docker 合用：绑定指定网桥（如 1Panel 的 br-xxxx）的 IPv4 地址")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"auth-pass-stdin": true, "docker": true}); err != nil {
			return 2
		}
		authPassValue, authPassGiven, secErr := resolveSecretFlag(*authPass, *authPassStdin, *authPassFile)
		if secErr != nil {
			return fail(secErr)
		}
		*authPass = authPassValue
		if *docker {
			set := map[string]bool{}
			fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
			opts := dockerPortOptions{
				Name:          *name,
				Bridge:        *bridge,
				AuthUser:      *authUser,
				AuthPass:      authPassValue,
				AuthPassGiven: authPassGiven,
				GroupID:       strings.TrimSpace(*groupID),
				Nodes:         *nodes,
			}
			if set["listen"] {
				opts.Listen = *listen
			}
			if set["port"] {
				opts.Port = *port
			}
			if set["protocol"] {
				opts.Protocol = *proto
			}
			return cmdPortAddDocker(ctx, opts)
		}
		if strings.TrimSpace(*bridge) != "" {
			return fail(errors.New("--bridge 只能与 --docker 一起使用"))
		}
		var nids []string
		if *nodes != "" && strings.TrimSpace(*groupID) == "" {
			for _, s := range strings.Split(*nodes, ",") {
				if t := strings.TrimSpace(s); t != "" {
					nids = append(nids, t)
				}
			}
		}
		ep := config.Endpoint{
			ID:       config.NewID("ep"),
			Name:     *name,
			Protocol: *proto,
			Listen:   *listen,
			Port:     *port,
			Auth: config.AuthConfig{
				Enabled:  *authUser != "",
				Username: *authUser,
				Password: *authPass,
			},
			GroupID: strings.TrimSpace(*groupID),
			NodeIDs: nids,
			Enabled: true,
		}
		var created config.Endpoint
		err := ctx.apiDo(http.MethodPost, "/api/endpoints", ep, &created)
		if err == nil {
			return printResult(ctx, created, fmt.Sprintf("added port %s (%s:%d)", created.ID, created.Listen, created.Port))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.Endpoints = append(c.Endpoints, ep)
			return nil
		}); err != nil {
			return fail(err)
		}
		ep.Auth.Password = ""
		return printResult(ctx, ep, fmt.Sprintf("added port %s (offline)", ep.ID))

	case "set":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port set <id> [--name ...] [--protocol ...] [--listen ...] [--port ...] [--auth-user ...] [--auth-pass-stdin | --auth-pass-file 文件 | --auth-pass ...] [--auth-enabled true|false]")
			return 2
		}
		id := args[1]
		fs := flag.NewFlagSet("port set", flag.ContinueOnError)
		name := fs.String("name", "", "")
		proto := fs.String("protocol", "", "")
		listen := fs.String("listen", "", "")
		port := fs.Int("port", 0, "")
		authUser := fs.String("auth-user", "", "")
		authPass := fs.String("auth-pass", "", "兼容旧用法：会留在 shell 历史与进程列表中，推荐 --auth-pass-stdin / --auth-pass-file")
		authPassStdin := fs.Bool("auth-pass-stdin", false, "从标准输入读取端口认证密码（推荐）")
		authPassFile := fs.String("auth-pass-file", "", "从文件第一行读取端口认证密码（推荐）")
		authEnabled := fs.String("auth-enabled", "", "true | false")
		enabled := fs.String("enabled", "", "true | false")
		if err := parseFlagsFlexible(fs, args[2:], map[string]bool{"auth-pass-stdin": true}); err != nil {
			return 2
		}
		authPassValue, _, secErr := resolveSecretFlag(*authPass, *authPassStdin, *authPassFile)
		if secErr != nil {
			return fail(secErr)
		}
		*authPass = authPassValue

		applyEP := func(ep *config.Endpoint) error {
			if *name != "" {
				ep.Name = *name
			}
			if *proto != "" {
				ep.Protocol = *proto
			}
			if *listen != "" {
				ep.Listen = *listen
			}
			if *port > 0 {
				ep.Port = *port
			}
			if *authUser != "" {
				ep.Auth.Username = *authUser
				ep.Auth.Enabled = true
			}
			if *authPass != "" {
				ep.Auth.Password = *authPass
			}
			if *authEnabled != "" {
				v, err := parseStrictBool(*authEnabled)
				if err != nil {
					return fmt.Errorf("--auth-enabled: %w", err)
				}
				ep.Auth.Enabled = v
				if !v {
					ep.Auth.Password = ""
				}
			}
			if *enabled != "" {
				v, err := parseStrictBool(*enabled)
				if err != nil {
					return fmt.Errorf("--enabled: %w", err)
				}
				ep.Enabled = v
			}
			return nil
		}

		var cfg config.Config
		err := ctx.apiDo(http.MethodGet, "/api/config", nil, &cfg)
		if err == nil {
			ep, ok := cfg.FindEndpoint(id)
			if !ok {
				return fail(fmt.Errorf("endpoint %q not found", id))
			}
			if err := applyEP(&ep); err != nil {
				return fail(err)
			}
			var updated config.Endpoint
			if err := ctx.apiDo(http.MethodPut, "/api/endpoints/"+url.PathEscape(id), ep, &updated); err != nil {
				return fail(err)
			}
			return printResult(ctx, updated, fmt.Sprintf("updated port %s (%s:%d)", updated.ID, updated.Listen, updated.Port))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		var out config.Endpoint
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == id {
					if err := applyEP(&c.Endpoints[i]); err != nil {
						return err
					}
					out = c.Endpoints[i]
					return nil
				}
			}
			return fmt.Errorf("endpoint %q not found", id)
		}); err != nil {
			return fail(err)
		}
		out.Auth.Password = ""
		return printResult(ctx, out, fmt.Sprintf("updated port %s (offline)", out.ID))

	case "bind":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port bind <ep-id> <node1,node2,...|--all|--group <group-id>>")
			return 2
		}
		epID := args[1]
		bindGroupID := ""
		target := ""
		if args[2] == "--group" {
			if len(args) < 4 || strings.TrimSpace(args[3]) == "" {
				fmt.Fprintln(os.Stderr, "usage: hs-prx port bind <ep-id> --group <group-id>")
				return 2
			}
			bindGroupID = strings.TrimSpace(args[3])
		} else if strings.HasPrefix(args[2], "--group=") {
			bindGroupID = strings.TrimSpace(strings.TrimPrefix(args[2], "--group="))
		} else {
			target = args[2]
		}
		resolveQueue := func(c config.Config) []string {
			if target == "--all" {
				out := make([]string, 0, len(c.Nodes))
				for _, n := range c.Nodes {
					if n.Enabled {
						out = append(out, n.ID)
					}
				}
				return out
			}
			var out []string
			for _, s := range strings.Split(target, ",") {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
			return out
		}

		var cfg config.Config
		err := ctx.apiDo(http.MethodGet, "/api/config", nil, &cfg)
		if err == nil {
			ep, ok := cfg.FindEndpoint(epID)
			if !ok {
				return fail(fmt.Errorf("endpoint %q not found", epID))
			}
			if bindGroupID != "" {
				ep.GroupID = bindGroupID
				ep.NodeIDs = []string{}
			} else {
				ep.GroupID = ""
				ep.NodeIDs = resolveQueue(cfg)
			}
			var updated config.Endpoint
			if err := ctx.apiDo(http.MethodPut, "/api/endpoints/"+url.PathEscape(epID), ep, &updated); err != nil {
				return fail(err)
			}
			if updated.GroupID != "" {
				return printResult(ctx, updated, fmt.Sprintf("bound group %s to %s", updated.GroupID, epID))
			}
			return printResult(ctx, updated, fmt.Sprintf("bound %d node(s) to %s", len(updated.NodeIDs), epID))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		var out config.Endpoint
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == epID {
					if bindGroupID != "" {
						c.Endpoints[i].GroupID = bindGroupID
						c.Endpoints[i].NodeIDs = []string{}
					} else {
						c.Endpoints[i].GroupID = ""
						c.Endpoints[i].NodeIDs = resolveQueue(*c)
					}
					out = c.Endpoints[i]
					return nil
				}
			}
			return fmt.Errorf("endpoint %q not found", epID)
		}); err != nil {
			return fail(err)
		}
		out.Auth.Password = ""
		if out.GroupID != "" {
			return printResult(ctx, out, fmt.Sprintf("bound group %s to %s (offline)", out.GroupID, epID))
		}
		return printResult(ctx, out, fmt.Sprintf("bound %d node(s) to %s (offline)", len(out.NodeIDs), epID))

	case "use":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port use <ep-id> <node-id>")
			return 2
		}
		var resp map[string]string
		if err := ctx.apiDo(http.MethodPost, "/api/endpoints/"+url.PathEscape(args[1])+"/select", map[string]string{
			"node_id": args[2],
		}, &resp); err != nil {
			return fail(err)
		}
		return printResult(ctx, resp, fmt.Sprintf("endpoint %s -> %s", args[1], args[2]))

	case "reorder":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port reorder <ep-id1,ep-id2,...>")
			return 2
		}
		var ids []string
		for _, s := range strings.Split(args[1], ",") {
			if t := strings.TrimSpace(s); t != "" {
				ids = append(ids, t)
			}
		}
		var resp map[string]any
		err := ctx.apiDo(http.MethodPost, "/api/endpoints/reorder", map[string]any{"endpoint_ids": ids}, &resp)
		if err == nil {
			return printResult(ctx, resp, fmt.Sprintf("reordered %d port(s)", len(ids)))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			if len(ids) != len(c.Endpoints) {
				return fmt.Errorf("端口排序列表长度不匹配（收到 %d，当前共 %d 个端口）", len(ids), len(c.Endpoints))
			}
			byID := make(map[string]config.Endpoint, len(c.Endpoints))
			for _, ep := range c.Endpoints {
				byID[ep.ID] = ep
			}
			seen := make(map[string]struct{}, len(ids))
			next := make([]config.Endpoint, 0, len(ids))
			for _, id := range ids {
				if _, dup := seen[id]; dup {
					return fmt.Errorf("重复的端口 ID：%q", id)
				}
				ep, ok := byID[id]
				if !ok {
					return fmt.Errorf("未找到端口 %q", id)
				}
				seen[id] = struct{}{}
				next = append(next, ep)
			}
			c.Endpoints = next
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]any{"endpoint_ids": ids}, fmt.Sprintf("reordered %d port(s) (offline)", len(ids)))

	case "rm", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port rm <ep-id>")
			return 2
		}
		id := args[1]
		var resp map[string]any
		err := ctx.apiDo(http.MethodDelete, "/api/endpoints/"+url.PathEscape(id), nil, &resp)
		if err == nil {
			return printResult(ctx, resp, "deleted port "+id)
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i, ep := range c.Endpoints {
				if ep.ID == id {
					c.Endpoints = append(c.Endpoints[:i], c.Endpoints[i+1:]...)
					return nil
				}
			}
			return fmt.Errorf("endpoint %q not found", id)
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]string{"deleted": id}, "deleted port "+id)

	default:
		fmt.Fprintf(os.Stderr, "unknown port subcommand %q\n", args[0])
		return 2
	}
}

func cmdRouting(ctx *cliContext, args []string) int {
	if len(args) == 0 || args[0] == "get" {
		var rt config.RoutingConfig
		err := ctx.apiDo(http.MethodGet, "/api/routing", nil, &rt)
		if err != nil {
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			cfg, loadErr := ctx.store.Load()
			if loadErr != nil {
				return fail(loadErr)
			}
			rt = cfg.Routing
		}
		if ctx.jsonOut {
			return printJSON(rt)
		}
		fmt.Printf("mode=%s final=%s ipv6=%s bypass_private=%v block_ads=%v block_udp_443=%v blacklist_action=%s whitelist=%d blacklist=%d block=%d\n",
			rt.Mode, rt.FinalAction, rt.IPv6Mode, rt.BypassPrivate, rt.BlockAds, rt.BlockUDP443, rt.BlacklistAction, len(rt.Whitelist), len(rt.Blacklist), len(rt.Block))
		return 0
	}

	switch args[0] {
	case "mode":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing mode <bypass_cn|whitelist|blacklist>")
			return 2
		}
		mode := args[1]
		return patchRouting(ctx, map[string]any{"mode": mode}, func(rt *config.RoutingConfig) error {
			rt.Mode = mode
			return nil
		})
	case "final":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing final <proxy|direct>")
			return 2
		}
		finalAct := strings.ToLower(strings.TrimSpace(args[1]))
		return patchRouting(ctx, map[string]any{"final_action": finalAct}, func(rt *config.RoutingConfig) error {
			rt.FinalAction = finalAct
			return nil
		})
	case "ipv6":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing ipv6 <reject|allow>")
			return 2
		}
		mode := strings.ToLower(strings.TrimSpace(args[1]))
		return patchRouting(ctx, map[string]any{"ipv6_mode": mode}, func(rt *config.RoutingConfig) error {
			rt.IPv6Mode = mode
			return nil
		})
	case "ads":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing ads <on|off>")
			return 2
		}
		v, err := parseStrictBool(args[1])
		if err != nil {
			return fail(fmt.Errorf("routing ads: %w", err))
		}
		return patchRouting(ctx, map[string]any{"block_ads": v}, func(rt *config.RoutingConfig) error {
			rt.BlockAds = v
			return nil
		})
	case "udp443":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing udp443 <on|off>")
			return 2
		}
		v, err := parseStrictBool(args[1])
		if err != nil {
			return fail(fmt.Errorf("routing udp443: %w", err))
		}
		return patchRouting(ctx, map[string]any{"block_udp_443": v}, func(rt *config.RoutingConfig) error {
			rt.BlockUDP443 = v
			return nil
		})
	case "add":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing add <whitelist|blacklist|block> <pattern>")
			return 2
		}
		listName, pat := args[1], args[2]
		return mutateRoutingList(ctx, listName, func(rt *config.RoutingConfig) ([]string, error) {
			switch listName {
			case "whitelist":
				rt.Whitelist = append(rt.Whitelist, pat)
				return rt.Whitelist, nil
			case "blacklist":
				rt.Blacklist = append(rt.Blacklist, pat)
				return rt.Blacklist, nil
			case "block":
				rt.Block = append(rt.Block, pat)
				return rt.Block, nil
			default:
				return nil, fmt.Errorf("unknown list %q (use whitelist|blacklist|block)", listName)
			}
		})
	case "rm":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing rm <whitelist|blacklist|block> <pattern>")
			return 2
		}
		listName, pat := args[1], args[2]
		return mutateRoutingList(ctx, listName, func(rt *config.RoutingConfig) ([]string, error) {
			remove := func(list []string) []string {
				out := make([]string, 0, len(list))
				for _, s := range list {
					if s != pat {
						out = append(out, s)
					}
				}
				return out
			}
			switch listName {
			case "whitelist":
				rt.Whitelist = remove(rt.Whitelist)
				return rt.Whitelist, nil
			case "blacklist":
				rt.Blacklist = remove(rt.Blacklist)
				return rt.Blacklist, nil
			case "block":
				rt.Block = remove(rt.Block)
				return rt.Block, nil
			default:
				return nil, fmt.Errorf("unknown list %q", listName)
			}
		})
	default:
		fmt.Fprintf(os.Stderr, "unknown routing subcommand %q\n", args[0])
		return 2
	}
}

func patchRouting(ctx *cliContext, patch map[string]any, offlineFn func(*config.RoutingConfig) error) int {
	var saved config.RoutingConfig
	err := ctx.apiDo(http.MethodPatch, "/api/routing", patch, &saved)
	if err == nil {
		return printResult(ctx, saved, "routing updated: mode="+saved.Mode)
	}
	if !isDaemonUnreachable(err) {
		return fail(err)
	}
	var out config.RoutingConfig
	if err := ctx.mutateOffline(func(c *config.Config) error {
		if err := offlineFn(&c.Routing); err != nil {
			return err
		}
		out = c.Routing
		return nil
	}); err != nil {
		return fail(err)
	}
	return printResult(ctx, out, "routing updated (offline): mode="+out.Mode)
}

func mutateRoutingList(ctx *cliContext, field string, fn func(*config.RoutingConfig) ([]string, error)) int {
	var rt config.RoutingConfig
	rev, err := ctx.apiDoWithRev(http.MethodGet, "/api/routing", "", nil, &rt)
	if err == nil {
		list, mutErr := fn(&rt)
		if mutErr != nil {
			return fail(mutErr)
		}
		if list == nil {
			list = []string{}
		}
		var saved config.RoutingConfig
		if _, err := ctx.apiDoWithRev(http.MethodPatch, "/api/routing", rev, map[string]any{field: list}, &saved); err != nil {
			return fail(err)
		}
		return printResult(ctx, saved, "routing updated: mode="+saved.Mode)
	}
	if !isDaemonUnreachable(err) {
		return fail(err)
	}
	var out config.RoutingConfig
	if err := ctx.mutateOffline(func(c *config.Config) error {
		if _, err := fn(&c.Routing); err != nil {
			return err
		}
		out = c.Routing
		return nil
	}); err != nil {
		return fail(err)
	}
	return printResult(ctx, out, "routing updated (offline): mode="+out.Mode)
}

func cmdDNS(ctx *cliContext, args []string) int {
	if len(args) == 0 || args[0] == "get" {
		var d config.DNSConfig
		err := ctx.apiDo(http.MethodGet, "/api/dns", nil, &d)
		if err != nil {
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			cfg, loadErr := ctx.store.Load()
			if loadErr != nil {
				return fail(loadErr)
			}
			d = cfg.DNS
		}
		if ctx.jsonOut {
			return printJSON(d)
		}
		fmt.Printf("当前远端 DNS：%s\n远端候选池：%s\n当前直连 DNS：%s\n直连候选池：%s\n国内外分流：%s | 策略：%s | 缓存：%d（乐观缓存=%v）| 自动故障切换=%v | 劫持 DNS=%v | IP 规则预解析=%v | 手动 Hosts：%d 条\n",
			d.RemoteDNS, strings.Join(d.RemoteDNSList, ", "), d.DirectDNS, strings.Join(d.DirectDNSList, ", "), d.SplitMode, d.Strategy,
			d.CacheCapacity, d.OptimisticCache, d.AutoFailover, d.HijackDNS, d.ResolveForIPRules, len(d.Hosts))
		return 0
	}

	switch args[0] {
	case "cache":
		if len(args) >= 2 && args[1] == "flush" {
			var st app.DNSCacheStatus
			if err := ctx.apiDo(http.MethodPost, "/api/dns/cache/flush", map[string]any{}, &st); err != nil {
				return fail(err)
			}
			return printResult(ctx, st, "已清空内核 DNS 缓存（免重启生效）")
		}
		var st app.DNSCacheStatus
		if err := ctx.apiDo(http.MethodGet, "/api/dns/cache", nil, &st); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(st)
		}
		fmt.Printf("缓存容量：%d（乐观缓存=%v）| 已清空次数：%d | 最近查询：%d 条\n说明：%s\n范围：%s\n",
			st.Capacity, st.OptimisticCache, st.FlushCount, len(st.RecentQueries), st.EnumerationNote, st.CacheScopeNote)
		return 0

	case "query":
		fs := flag.NewFlagSet("dns query", flag.ContinueOnError)
		qtype := fs.String("type", "A", "查询记录类型（A | AAAA | CNAME | TXT | MX | HTTPS）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		pos := fs.Args()
		if len(pos) == 0 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx dns query <域名> [--type A|AAAA|HTTPS]")
			return 2
		}
		var rec app.DNSCacheQueryRecord
		if err := ctx.apiDo(http.MethodPost, "/api/dns/query", map[string]string{"domain": pos[0], "type": *qtype}, &rec); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(rec)
		}
		fmt.Printf("域名：%s (%s) · %d ms · RCODE=%d\n", rec.Domain, rec.Type, rec.LatencyMS, rec.Status)
		for _, a := range rec.Answers {
			fmt.Printf("  %s  TTL=%ds  %s\n", a.Name, a.TTL, a.Data)
		}
		return 0

	case "hosts":
		return cmdDNSHosts(ctx, args[1:])

	case "probe":
		fs := flag.NewFlagSet("dns probe", flag.ContinueOnError)
		isDirect := fs.Bool("direct", false, "测速直连 DNS 候选池（本机直连探测）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		endpoint := "/api/dns/probe"
		if *isDirect {
			endpoint = "/api/dns/direct/probe"
		}
		var sum app.DNSProbeSummary
		if err := ctx.apiDo(http.MethodPost, endpoint, map[string]string{}, &sum); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(sum)
		}
		for _, srv := range sum.Servers {
			mark := "  "
			if srv.Active {
				mark = "* "
			}
			lat := "-"
			if srv.Status == "healthy" && srv.LatencyMS > 0 {
				lat = fmt.Sprintf("%d ms", srv.LatencyMS)
			} else if srv.LastError != "" {
				lat = "失败（" + srv.LastError + "）"
			}
			fmt.Printf("%s%-12s %-38s %s\n", mark, srv.Provider, srv.Address, lat)
		}
		return 0

	case "fastest":
		fs := flag.NewFlagSet("dns fastest", flag.ContinueOnError)
		isDirect := fs.Bool("direct", false, "优选最快直连 DNS 候选")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		endpoint := "/api/dns/select-fastest"
		label := "远端 DNS"
		if *isDirect {
			endpoint = "/api/dns/direct/select-fastest"
			label = "直连 DNS"
		}
		var sum app.DNSProbeSummary
		if err := ctx.apiDo(http.MethodPost, endpoint, map[string]string{}, &sum); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(sum)
		}
		action := "保持当前最快"
		if sum.Changed {
			action = "已自动切换至最快"
		}
		fmt.Printf("%s%s：%s（%s，%d ms）\n", action, label, app.DNSProviderName(sum.Active), sum.Active, sum.LatencyMS)
		for _, srv := range sum.Servers {
			mark := "  "
			if srv.Active {
				mark = "* "
			}
			lat := "-"
			if srv.Status == "healthy" && srv.LatencyMS > 0 {
				lat = fmt.Sprintf("%d ms", srv.LatencyMS)
			} else if srv.LastError != "" {
				lat = "失败（" + srv.LastError + "）"
			}
			fmt.Printf("%s%-12s %-38s %s\n", mark, srv.Provider, srv.Address, lat)
		}
		return 0

	case "set":
		// handled below
	default:
		fmt.Fprintln(os.Stderr, "用法：hs-prx dns <get|set|probe|fastest|cache|query|hosts> [--remote ...] [--fallbacks 逗号分隔] [--remote-strategy order|fastest] [--direct ...] [--direct-fallbacks 逗号分隔] [--direct-strategy order|fastest] [--split-mode direct_proxy|strict|cn_whitelist] [--strategy ...] [--optimistic true|false] [--auto-failover true|false] [--cache-capacity 8192] [--hijack true|false] [--resolve-ip true|false]")
		return 2
	}

	fs := flag.NewFlagSet("dns set", flag.ContinueOnError)
	remote := fs.String("remote", "", "当前主远端 DNS（经代理出口）")
	fallbacks := fs.String("fallbacks", "", "逗号分隔的按优先级排序远端 DNS 候选列表")
	remoteStrategy := fs.String("remote-strategy", "", "远端 DNS 选路策略：order（顺序优先）| fastest（自动选优最快）")
	direct := fs.String("direct", "", "主直连 DNS（local 或国内 IP/DoH）")
	directFallbacks := fs.String("direct-fallbacks", "", "逗号分隔的按优先级排序直连 DNS 候选列表")
	directStrategy := fs.String("direct-strategy", "", "直连 DNS 选路策略：order（顺序优先）| fastest（自动选优最快）")
	splitMode := fs.String("split-mode", "", "国内外分流模式：direct_proxy | strict | cn_whitelist")
	strategy := fs.String("strategy", "", "解析策略：prefer_ipv4 | ipv4_only | prefer_ipv6 | ipv6_only | 空字符串(自动)")
	hijack := fs.String("hijack", "", "true | false")
	resolveIP := fs.String("resolve-ip", "", "true | false")
	optimistic := fs.String("optimistic", "", "RFC 8767 乐观缓存：true | false")
	autoFailover := fs.String("auto-failover", "", "多厂商自动故障切换：true | false")
	cacheCap := fs.Int("cache-capacity", 0, "DNS 缓存条目上限（512-65536）")
	if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
		return 2
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	patch := map[string]any{}
	apply := func(d *config.DNSConfig) error {
		if visited["remote"] {
			d.RemoteDNS = *remote
			patch["remote_dns"] = *remote
		}
		if visited["fallbacks"] {
			list := []string{}
			for _, item := range strings.Split(*fallbacks, ",") {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					list = append(list, trimmed)
				}
			}
			d.RemoteDNSList = list
			patch["remote_dns_list"] = list
		}
		if visited["remote-strategy"] {
			d.RemoteStrategy = *remoteStrategy
			patch["remote_strategy"] = *remoteStrategy
		}
		if visited["direct"] {
			d.DirectDNS = *direct
			patch["direct_dns"] = *direct
		}
		if visited["direct-fallbacks"] {
			list := []string{}
			for _, item := range strings.Split(*directFallbacks, ",") {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					list = append(list, trimmed)
				}
			}
			d.DirectDNSList = list
			patch["direct_dns_list"] = list
		}
		if visited["direct-strategy"] {
			d.DirectStrategy = *directStrategy
			patch["direct_strategy"] = *directStrategy
		}
		if visited["split-mode"] {
			d.SplitMode = *splitMode
			patch["split_mode"] = *splitMode
		}
		if visited["strategy"] {
			d.Strategy = *strategy
			patch["strategy"] = *strategy
		}
		if visited["hijack"] {
			v, err := parseStrictBool(*hijack)
			if err != nil {
				return fmt.Errorf("--hijack: %w", err)
			}
			d.HijackDNS = v
			patch["hijack_dns"] = v
		}
		if visited["resolve-ip"] {
			v, err := parseStrictBool(*resolveIP)
			if err != nil {
				return fmt.Errorf("--resolve-ip: %w", err)
			}
			d.ResolveForIPRules = v
			patch["resolve_for_ip_rules"] = v
		}
		if visited["optimistic"] {
			v, err := parseStrictBool(*optimistic)
			if err != nil {
				return fmt.Errorf("--optimistic: %w", err)
			}
			d.OptimisticCache = v
			patch["optimistic_cache"] = v
		}
		if visited["auto-failover"] {
			v, err := parseStrictBool(*autoFailover)
			if err != nil {
				return fmt.Errorf("--auto-failover: %w", err)
			}
			d.AutoFailover = v
			patch["auto_failover"] = v
		}
		if visited["cache-capacity"] {
			d.CacheCapacity = *cacheCap
			patch["cache_capacity"] = *cacheCap
		}
		return nil
	}

	var dummy config.DNSConfig
	if err := apply(&dummy); err != nil {
		return fail(err)
	}
	var saved config.DNSConfig
	if err := ctx.apiDo(http.MethodPatch, "/api/dns", patch, &saved); err == nil {
		return printResult(ctx, saved, fmt.Sprintf("DNS 已更新：主远端=%s（候选池 %d 家）", saved.RemoteDNS, len(saved.RemoteDNSList)))
	} else if !isDaemonUnreachable(err) {
		return fail(err)
	}
	if err := ctx.mutateOffline(func(c *config.Config) error {
		return apply(&c.DNS)
	}); err != nil {
		return fail(err)
	}
	if reloaded, loadErr := ctx.store.Load(); loadErr == nil {
		saved = reloaded.DNS
	}
	return printResult(ctx, saved, fmt.Sprintf("DNS 已更新（离线）：主远端=%s（候选池 %d 家）", saved.RemoteDNS, len(saved.RemoteDNSList)))
}

func cmdDNSHosts(ctx *cliContext, args []string) int {
	if len(args) == 0 || args[0] == "ls" || args[0] == "list" {
		var d config.DNSConfig
		if err := ctx.apiDo(http.MethodGet, "/api/dns", nil, &d); err != nil {
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			cfg, loadErr := ctx.store.Load()
			if loadErr != nil {
				return fail(loadErr)
			}
			d = cfg.DNS
		}
		if ctx.jsonOut {
			return printJSON(d.Hosts)
		}
		if len(d.Hosts) == 0 {
			fmt.Println("当前未配置手动 Hosts 解析记录")
			return 0
		}
		for _, h := range d.Hosts {
			state := "启用"
			if !h.Enabled {
				state = "停用"
			}
			fmt.Printf("[%s] %-32s -> %s\n", state, h.Domain, strings.Join(h.Addresses, ", "))
		}
		return 0
	}

	mutateHosts := func(fn func([]config.HostEntry) ([]config.HostEntry, error)) ([]config.HostEntry, bool, error) {
		for attempt := 0; attempt < 2; attempt++ {
			var cur config.DNSConfig
			rev, err := ctx.apiDoWithRev(http.MethodGet, "/api/dns", "", nil, &cur)
			if err == nil {
				nextHosts, fnErr := fn(cur.Hosts)
				if fnErr != nil {
					return nil, false, fnErr
				}
				var saved config.DNSConfig
				_, patchErr := ctx.apiDoWithRev(http.MethodPatch, "/api/dns", rev, map[string]any{"hosts": nextHosts}, &saved)
				if patchErr != nil {
					var httpErr *apiHTTPError
					if errors.As(patchErr, &httpErr) && httpErr.StatusCode == http.StatusConflict && attempt == 0 {
						continue
					}
					return nil, false, patchErr
				}
				return saved.Hosts, false, nil
			}
			if !isDaemonUnreachable(err) {
				return nil, false, err
			}
			break
		}
		var out []config.HostEntry
		if err := ctx.mutateOffline(func(c *config.Config) error {
			nextHosts, err := fn(c.DNS.Hosts)
			if err != nil {
				return err
			}
			c.DNS.Hosts = nextHosts
			return nil
		}); err != nil {
			return nil, true, err
		}
		if reloaded, err := ctx.store.Load(); err == nil {
			out = reloaded.DNS.Hosts
		}
		return out, true, nil
	}

	switch args[0] {
	case "add", "set":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx dns hosts set <域名> <IP[,IP2]>")
			return 2
		}
		dom, err := config.NormalizeHostDomain(args[1])
		if err != nil {
			return fail(err)
		}
		addrs := strings.Split(args[2], ",")
		hosts, offline, err := mutateHosts(func(cur []config.HostEntry) ([]config.HostEntry, error) {
			entry := config.HostEntry{Domain: dom, Addresses: addrs, Enabled: true}
			replaced := false
			out := make([]config.HostEntry, 0, len(cur)+1)
			for _, h := range cur {
				if strings.EqualFold(h.Domain, dom) {
					out = append(out, entry)
					replaced = true
				} else {
					out = append(out, h)
				}
			}
			if !replaced {
				out = append(out, entry)
			}
			return out, nil
		})
		if err != nil {
			return fail(err)
		}
		suffix := ""
		if offline {
			suffix = "（离线）"
		}
		return printResult(ctx, hosts, fmt.Sprintf("已保存手动解析%s：%s -> %s", suffix, dom, strings.Join(addrs, ", ")))

	case "rm", "del", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx dns hosts rm <域名>")
			return 2
		}
		target := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(args[1]), "."))
		hosts, offline, err := mutateHosts(func(cur []config.HostEntry) ([]config.HostEntry, error) {
			out := make([]config.HostEntry, 0, len(cur))
			removed := false
			for _, h := range cur {
				if strings.EqualFold(h.Domain, target) {
					removed = true
					continue
				}
				out = append(out, h)
			}
			if !removed {
				return nil, fmt.Errorf("未找到手动解析域名 %q", target)
			}
			return out, nil
		})
		if err != nil {
			return fail(err)
		}
		suffix := ""
		if offline {
			suffix = "（离线）"
		}
		return printResult(ctx, hosts, fmt.Sprintf("已删除手动解析%s：%s", suffix, target))

	default:
		fmt.Fprintln(os.Stderr, "用法：hs-prx dns hosts <ls|set|rm>")
		return 2
	}
}

func cmdUpdate(ctx *cliContext, args []string) int {
	if len(args) == 0 || args[0] == "status" {
		var resp map[string]any
		err := ctx.apiDo(http.MethodGet, "/api/updates", nil, &resp)
		if err == nil {
			if ctx.jsonOut {
				return printJSON(resp)
			}
			b, _ := json.MarshalIndent(resp, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
		out := map[string]any{"config": cfg.Updates, "state": upd.State()}
		if ctx.jsonOut {
			return printJSON(out)
		}
		st := upd.State()
		fmt.Printf("core: version=%s auto=%v (%dh) | rules: installed=%d auto=%v (%dh)\n",
			st.CoreVersion, cfg.Updates.CoreAutoUpdate, cfg.Updates.CoreIntervalHours,
			len(st.RulesInstalled), cfg.Updates.RulesAutoUpdate, cfg.Updates.RulesIntervalHours)
		return 0
	}

	target := args[0]
	if target == "app" {
		fs := flag.NewFlagSet("update app", flag.ContinueOnError)
		checkOnly := fs.Bool("check", false, "仅检查是否有新版本，不执行下载安装")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"check": true}); err != nil {
			return 2
		}
		kind := updater.DetectInstallKind()
		upgradeHint := "执行 hs-prx update app 即可一键升级"
		switch {
		case kind == updater.InstallWinMachineInstaller:
			upgradeHint = "以管理员终端执行 hs-prx --scope system update app 或运行新版 machine-setup.exe 升级"
		case kind.IsPackage():
			upgradeHint = "执行 " + updater.PackageUpdateCommand + " 通过系统包升级"
		case kind == updater.InstallContainer:
			upgradeHint = "请更换为新版本镜像后重建容器"
		case kind == updater.InstallPackageUnverified:
			upgradeHint = "但暂时无法确认是否为系统包安装（包数据库查询失败），请稍后重试"
		}
		if !*checkOnly && !apiFlagGiven(os.Args[1:]) {
			// An explicit --api targets another instance: let that instance decide (below).
			switch {
			case kind == updater.InstallContainer:
				return fail(errors.New(kind.UpdateHint()))
			case kind == updater.InstallPackageUnverified:
				// /usr/bin/hs-prx whose dpkg/rpm ownership query failed: never replace it in place.
				return fail(fmt.Errorf("无法确认 %s 是否由系统包（dpkg / rpm）管理：%s。为避免就地替换包管理的文件，已停止升级；"+
					"请等待正在运行的 apt / dpkg 或 dnf / yum / rpm 结束后重新执行 %s",
					updater.PackagedExecutable, updater.InstallKindDetail(), updater.PackageUpdateCommand))
			case kind.IsPackage():
				// deb/rpm: upgrade locally through dpkg/rpm (never via the hardened service, which
				// cannot and must not write /usr).
				return cmdUpdateAppViaPackage(ctx)
			}
		}
		if *checkOnly {
			var chk updater.AppCheckResult
			err := ctx.apiDo(http.MethodPost, "/api/updates/app/check", map[string]string{}, &chk)
			if err == nil {
				msg := fmt.Sprintf("当前已是最新版 HS-PRX v%s", chk.CurrentVersion)
				if chk.HasUpdate {
					msg = fmt.Sprintf("发现新版本：HS-PRX v%s（当前 v%s），%s", chk.LatestVersion, chk.CurrentVersion, upgradeHint)
				}
				return printResult(ctx, chk, msg)
			}
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			cfg, loadErr := ctx.store.Load()
			if loadErr != nil {
				return fail(loadErr)
			}
			upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
			buildMode := "headless"
			if desktop.Supported() {
				buildMode = "desktop"
			}
			upd.SetAppInfo(app.Version, buildMode)
			chk, err = upd.CheckAppUpdate(context.Background())
			if err != nil {
				return fail(err)
			}
			msg := fmt.Sprintf("当前已是最新版 HS-PRX v%s", chk.CurrentVersion)
			if chk.HasUpdate {
				msg = fmt.Sprintf("发现新版本：HS-PRX v%s（当前 v%s），%s", chk.LatestVersion, chk.CurrentVersion, upgradeHint)
			}
			return printResult(ctx, chk, msg)
		}

		var res updater.AppResult
		err := ctx.apiDo(http.MethodPost, "/api/updates/app", map[string]string{}, &res)
		if err == nil {
			return printResult(ctx, res, res.Message)
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, loadErr := ctx.store.Load()
		if loadErr != nil {
			return fail(loadErr)
		}
		upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
		buildMode := "headless"
		if desktop.Supported() {
			buildMode = "desktop"
		}
		upd.SetAppInfo(app.Version, buildMode)
		res, err = upd.UpdateApp(context.Background())
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, res, res.Message)
	}

	if target != "core" && target != "rules" {
		fmt.Fprintln(os.Stderr, "用法：hs-prx update <status|app|core|rules> [--check] [--auto on|off] [--interval 小时]")
		return 2
	}

	fs := flag.NewFlagSet("update "+target, flag.ContinueOnError)
	autoFlag := fs.String("auto", "", "on | off")
	interval := fs.Int("interval", 0, "auto-update interval in hours")
	if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
		return 2
	}
	if *interval < 0 {
		return fail(errors.New("--interval must be positive"))
	}

	if *autoFlag != "" || *interval > 0 {
		applyUpd := func(u *config.UpdateConfig) error {
			if *autoFlag != "" {
				v, err := parseStrictBool(*autoFlag)
				if err != nil {
					return fmt.Errorf("--auto: %w", err)
				}
				if target == "core" {
					u.CoreAutoUpdate = v
				} else {
					u.RulesAutoUpdate = v
				}
			}
			if *interval > 0 {
				if target == "core" {
					u.CoreIntervalHours = *interval
				} else {
					u.RulesIntervalHours = *interval
				}
			}
			return nil
		}

		var cur struct {
			Config config.UpdateConfig `json:"config"`
		}
		err := ctx.apiDo(http.MethodGet, "/api/updates", nil, &cur)
		if err == nil {
			if err := applyUpd(&cur.Config); err != nil {
				return fail(err)
			}
			var saved map[string]any
			if err := ctx.apiDo(http.MethodPut, "/api/updates", cur.Config, &saved); err != nil {
				return fail(err)
			}
			return printResult(ctx, saved, fmt.Sprintf("updated %s auto-update settings", target))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		var savedCfg config.UpdateConfig
		if err := ctx.mutateOffline(func(c *config.Config) error {
			if err := applyUpd(&c.Updates); err != nil {
				return err
			}
			savedCfg = c.Updates
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, savedCfg, fmt.Sprintf("updated %s auto-update settings (offline)", target))
	}

	if target == "core" {
		var res updater.CoreResult
		err := ctx.apiDo(http.MethodPost, "/api/updates/core", nil, &res)
		if err == nil {
			return printResult(ctx, res, fmt.Sprintf("内核 %s（updated=%v）", res.Version, res.Updated))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
		res, err = upd.UpdateCore(context.Background())
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, res, fmt.Sprintf("内核 %s 已安装到 %s", res.Version, res.Path))
	}

	var res updater.RulesResult
	err := ctx.apiDo(http.MethodPost, "/api/updates/rules", nil, &res)
	if err == nil {
		return printResult(ctx, res, fmt.Sprintf("rules updated=%v files=%d", res.Updated, len(res.Files)))
	}
	if !isDaemonUnreachable(err) {
		return fail(err)
	}
	cfg, err := ctx.store.Load()
	if err != nil {
		return fail(err)
	}
	upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
	res, err = upd.UpdateRules(context.Background())
	if err != nil {
		return fail(err)
	}
	return printResult(ctx, res, fmt.Sprintf("rules updated=%v files=%d", res.Updated, len(res.Files)))
}

// apiFlagGiven reports whether the global --api flag was passed explicitly.
func apiFlagGiven(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--api" || strings.HasPrefix(a, "--api=") {
			return true
		}
	}
	return false
}

// cmdUpdateAppViaPackage upgrades a deb/rpm installation in this (root) process: download the
// matching package of the latest release, verify SHA-256 and install it with dpkg / rpm. The
// package's postinstall restarts a running service.
func cmdUpdateAppViaPackage(ctx *cliContext) int {
	if !isElevated() {
		if runtime.GOOS == "windows" {
			return fail(errors.New("当前为 Windows 机器级 / 系统服务安装，升级需要管理员权限，请以管理员终端执行：hs-prx --scope system update app"))
		}
		return fail(fmt.Errorf("当前通过系统包安装，升级需要 root 权限，请执行：%s", updater.PackageUpdateCommand))
	}
	cfg, _, err := ctx.store.LoadIfExists()
	if err != nil {
		return fail(err)
	}
	upd := updater.NewManager(ctx.paths, func() config.Config { return cfg })
	// The package to download (hs-prx vs hs-prx-desktop) is taken from the package database by the
	// updater, not from the build mode: over SSH / sudo without DISPLAY a desktop build would look
	// headless here.
	buildMode := "headless"
	if desktop.Supported() {
		buildMode = "desktop"
	}
	upd.SetAppInfo(app.Version, buildMode)
	// Like the service, try the gateway's own nodes first (via a local proxy port) when GitHub is
	// not directly reachable; mirror and direct download remain the fallbacks.
	if proxyURL, ok := updater.LocalEndpointProxy(cfg); ok {
		upd.SetProxyProvider(func() (*url.URL, bool) { return proxyURL, true })
	}
	if !ctx.jsonOut {
		fmt.Println("正在下载并校验新版本安装包，随后交给系统包管理器安装…")
	}
	res, err := upd.UpdateAppViaPackage(context.Background())
	if err != nil {
		return fail(err)
	}
	return printResult(ctx, res, res.Message)
}

func cmdAlerts(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hs-prx alerts <get|set|test|events>")
		return 2
	}
	switch args[0] {
	case "get", "status":
		var ac config.AlertConfig
		if err := ctx.apiDo(http.MethodGet, "/api/alerts", nil, &ac); err != nil {
			if !isDaemonUnreachable(err) {
				return fail(err)
			}
			cfg, lerr := ctx.store.Load()
			if lerr != nil {
				return fail(lerr)
			}
			ac = cfg.Alerts
		}
		if ctx.jsonOut {
			return printJSON(ac)
		}
		onOff := func(v bool) string {
			if v {
				return "开"
			}
			return "关"
		}
		fmt.Printf("系统通知: %s · 强提醒弹窗: %s\n", onOff(ac.DesktopNotify), onOff(ac.CriticalPopup))
		if ac.WebhookURL != "" {
			fmt.Printf("Webhook: %s\n", ac.WebhookURL)
		}
		fmt.Printf("通知分类: 全节点故障=%s 故障转移=%s 恢复切回=%s 自动最快=%s DNS切换=%s 更新=%s 系统异常=%s\n",
			onOff(ac.IsEventEnabled(notify.TypeAllDown)),
			onOff(ac.IsEventEnabled(notify.TypeFailover)),
			onOff(ac.IsEventEnabled(notify.TypeRecovered)),
			onOff(ac.IsEventEnabled(notify.TypeFastestSwitch)),
			onOff(ac.IsEventEnabled(notify.TypeDNSSwitch)),
			onOff(ac.IsEventEnabled(notify.TypeCoreUpdated)),
			onOff(ac.IsEventEnabled(notify.TypeSystem)),
		)
		return 0

	case "set":
		fs := flag.NewFlagSet("alerts set", flag.ContinueOnError)
		desktopStr := fs.String("desktop", "", "on|off：系统通知总开关")
		criticalStr := fs.String("critical", "", "on|off：全部节点故障置顶强提醒弹窗")
		webhookStr := fs.String("webhook", "", "Webhook 回调地址（传 clear 清空）")
		evAllDown := fs.String("event-all-down", "", "on|off：全部节点故障通知")
		evFailover := fs.String("event-failover", "", "on|off：节点故障转移通知")
		evRecovered := fs.String("event-recovered", "", "on|off：高优先级节点恢复切回通知")
		evFastest := fs.String("event-fastest", "", "on|off：分组自动切换最快节点通知")
		evDNS := fs.String("event-dns", "", "on|off：远端加密 DNS 自动切换通知")
		evUpdates := fs.String("event-updates", "", "on|off：应用/内核/规则更新通知")
		evSystem := fs.String("event-system", "", "on|off：内核异常与端口监听提醒")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		parseOptBool := func(name, raw string) (*bool, error) {
			raw = strings.ToLower(strings.TrimSpace(raw))
			if raw == "" {
				return nil, nil
			}
			switch raw {
			case "on", "true", "1", "yes":
				v := true
				return &v, nil
			case "off", "false", "0", "no":
				v := false
				return &v, nil
			default:
				return nil, fmt.Errorf("--%s 仅支持 on/off（收到 %q）", name, raw)
			}
		}
		reqBody := map[string]any{}
		evBody := map[string]bool{}
		var deskPtr, critPtr *bool
		var whPtr *string
		var err error
		if deskPtr, err = parseOptBool("desktop", *desktopStr); err != nil {
			return fail(err)
		}
		if deskPtr != nil {
			reqBody["desktop_notify"] = *deskPtr
		}
		if critPtr, err = parseOptBool("critical", *criticalStr); err != nil {
			return fail(err)
		}
		if critPtr != nil {
			reqBody["critical_popup"] = *critPtr
		}
		if strings.TrimSpace(*webhookStr) != "" {
			v := strings.TrimSpace(*webhookStr)
			if strings.EqualFold(v, "clear") || strings.EqualFold(v, "none") {
				v = ""
			}
			whPtr = &v
			reqBody["webhook_url"] = v
		}
		evSpecs := []struct {
			flagName string
			jsonKey  string
			raw      string
		}{
			{"event-all-down", "all_down", *evAllDown},
			{"event-failover", "failover", *evFailover},
			{"event-recovered", "recovered", *evRecovered},
			{"event-fastest", "fastest_switch", *evFastest},
			{"event-dns", "dns_switch", *evDNS},
			{"event-updates", "updates", *evUpdates},
			{"event-system", "system", *evSystem},
		}
		for _, sp := range evSpecs {
			ptr, perr := parseOptBool(sp.flagName, sp.raw)
			if perr != nil {
				return fail(perr)
			}
			if ptr != nil {
				evBody[sp.jsonKey] = *ptr
			}
		}
		if len(evBody) > 0 {
			reqBody["notify_events"] = evBody
		}
		if len(reqBody) == 0 {
			return fail(errors.New("请至少指定一个要修改的通知选项（例如 --event-fastest off）"))
		}
		var saved config.AlertConfig
		var rawCur map[string]any
		getErr := ctx.apiDo(http.MethodGet, "/api/alerts", nil, &rawCur)
		if getErr == nil {
			_, supportsEvents := rawCur["notify_events"]
			if !supportsEvents {
				if len(evBody) > 0 {
					return fail(errors.New("当前运行中的服务端版本不支持通知分类开关，请先升级服务端"))
				}
				// Legacy server decodes full AlertConfig; merge untouched fields to avoid wiping them.
				if _, ok := reqBody["desktop_notify"]; !ok {
					if v, ok2 := rawCur["desktop_notify"]; ok2 {
						reqBody["desktop_notify"] = v
					}
				}
				if _, ok := reqBody["critical_popup"]; !ok {
					if v, ok2 := rawCur["critical_popup"]; ok2 {
						reqBody["critical_popup"] = v
					}
				}
				if _, ok := reqBody["webhook_url"]; !ok {
					if v, ok2 := rawCur["webhook_url"]; ok2 {
						reqBody["webhook_url"] = v
					}
				}
			}
			if err := ctx.apiDo(http.MethodPut, "/api/alerts", reqBody, &saved); err != nil {
				return fail(err)
			}
		} else {
			if !isDaemonUnreachable(getErr) {
				return fail(getErr)
			}
			if lerr := ctx.mutateOffline(func(c *config.Config) error {
				if deskPtr != nil {
					c.Alerts.DesktopNotify = *deskPtr
				}
				if critPtr != nil {
					c.Alerts.CriticalPopup = *critPtr
				}
				if whPtr != nil {
					c.Alerts.WebhookURL = *whPtr
				}
				setBoolPtr := func(dst **bool, key string) {
					if v, ok := evBody[key]; ok {
						cp := v
						*dst = &cp
					}
				}
				setBoolPtr(&c.Alerts.NotifyEvents.AllDown, "all_down")
				setBoolPtr(&c.Alerts.NotifyEvents.Failover, "failover")
				setBoolPtr(&c.Alerts.NotifyEvents.Recovered, "recovered")
				setBoolPtr(&c.Alerts.NotifyEvents.FastestSwitch, "fastest_switch")
				setBoolPtr(&c.Alerts.NotifyEvents.DNSSwitch, "dns_switch")
				setBoolPtr(&c.Alerts.NotifyEvents.Updates, "updates")
				setBoolPtr(&c.Alerts.NotifyEvents.System, "system")
				saved = c.Alerts
				return nil
			}); lerr != nil {
				return fail(lerr)
			}
		}
		return printResult(ctx, saved, "已更新通知设置")

	case "test":
		fs := flag.NewFlagSet("alerts test", flag.ContinueOnError)
		critical := fs.Bool("critical", false, "trigger critical all-nodes-down popup")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"critical": true}); err != nil {
			return 2
		}
		var ev notify.Event
		if err := ctx.apiDo(http.MethodPost, "/api/alerts/test", map[string]bool{"critical": *critical}, &ev); err != nil {
			return fail(err)
		}
		return printResult(ctx, ev, "alert emitted: "+ev.Title)

	case "events":
		fs := flag.NewFlagSet("alerts events", flag.ContinueOnError)
		limit := fs.Int("limit", 30, "max events")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		var evs []notify.Event
		if err := ctx.apiDo(http.MethodGet, "/api/events?limit="+strconv.Itoa(*limit), nil, &evs); err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(evs)
		}
		for _, ev := range evs {
			fmt.Printf("%s [%-8s] %s: %s\n", ev.Timestamp.Format(time.RFC3339), ev.Severity, ev.Title, ev.Message)
		}
		return 0
	default:
		return 2
	}
}

func cmdDaemon(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法：hs-prx daemon <install|uninstall|status|logs|migrate|migrate-windows|attach-info|unit>")
		return 2
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("daemon install", flag.ContinueOnError)
		mode := fs.String("mode", "serve", "serve（后台代理服务）| app（登录后托盘自启）")
		system := fs.Bool("system", false, "安装系统级开机自启服务（重启无需登录即运行，自动弹窗获取管理员权限）")
		targetUser := fs.String("user", "", "系统级服务运行用户名（默认当前用户）")
		cfgDir := fs.String("config-dir", "", "覆盖配置目录路径")
		dataDir := fs.String("data-dir", "", "覆盖数据目录路径")
		memoryMax := fs.String("memory-max", "", "systemd 内存上限（写入 MemoryMax=，如 512M、1G；默认不限制，仅 Linux）")
		enableTUN := fs.Bool("tun", false, "Windows 系统服务以 LocalSystem 运行以支持 Wintun TUN 模式（默认使用最小权限 NT SERVICE\\HS-PRX）")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"system": true, "tun": true}); err != nil {
			return 2
		}
		paths := ctx.paths
		if strings.TrimSpace(*cfgDir) != "" || strings.TrimSpace(*dataDir) != "" {
			if strings.TrimSpace(*cfgDir) != "" {
				_ = os.Setenv("HS_PRX_CONFIG_DIR", strings.TrimSpace(*cfgDir))
			}
			if strings.TrimSpace(*dataDir) != "" {
				_ = os.Setenv("HS_PRX_DATA_DIR", strings.TrimSpace(*dataDir))
			}
			if resolved, err := config.ResolvePaths(); err == nil {
				paths = resolved
			}
		} else if useLinuxSystemDirs(*system, *targetUser) || (runtime.GOOS == "windows" && *system) {
			// Root system service on Linux or SCM service on Windows: fixed machine-wide layout.
			paths = config.SystemPaths()
		}
		exe, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		opts := daemon.InstallOptions{Mode: *mode, System: *system, User: *targetUser, MemoryMax: *memoryMax, EnableTUN: *enableTUN}
		var info daemon.Info
		if *system && !isElevated() {
			info, err = daemon.InstallPrivileged(exe, paths, opts)
		} else {
			info, err = daemon.Install(exe, paths, opts)
		}
		if err != nil {
			return fail(err)
		}
		msg := fmt.Sprintf("开机自启已安装（范围：%s，模式：%s，重启就绪：%v）：%s", info.Scope, info.Mode, info.RebootReady, info.ServiceFile)
		if info.Detail != "" {
			msg += "\n状态：" + info.Detail
		}
		if info.Warning != "" {
			msg += "\n提示：" + info.Warning
		}
		return printResult(ctx, info, msg)

	case "uninstall":
		fs := flag.NewFlagSet("daemon uninstall", flag.ContinueOnError)
		system := fs.Bool("system", false, "卸载系统级开机自启服务")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"system": true}); err != nil {
			return 2
		}
		var (
			info daemon.Info
			err  error
		)
		if *system {
			if isElevated() {
				info, err = daemon.Uninstall(true)
			} else {
				exe, eerr := os.Executable()
				if eerr != nil {
					return fail(eerr)
				}
				info, err = daemon.UninstallPrivileged(exe)
			}
		} else {
			exe, eerr := os.Executable()
			if eerr != nil {
				return fail(eerr)
			}
			info, err = daemon.UninstallPrivileged(exe)
		}
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, info, "已卸载开机自启服务")

	case "status":
		fs := flag.NewFlagSet("daemon status", flag.ContinueOnError)
		system := fs.Bool("system", false, "仅查询系统级开机自启服务")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"system": true}); err != nil {
			return 2
		}
		var (
			info daemon.Info
			err  error
		)
		if *system {
			info, err = daemon.Status(true)
		} else {
			info, err = daemon.CombinedStatus()
		}
		if err != nil {
			return fail(err)
		}
		msg := fmt.Sprintf("已安装=%v 运行中=%v 重启就绪=%v 范围=%s 文件=%s", info.Installed, info.Running, info.RebootReady, info.Scope, info.ServiceFile)
		if info.Detail != "" {
			msg += "\n状态：" + info.Detail
		}
		if info.Warning != "" {
			msg += "\n提示：" + info.Warning
		}
		return printResult(ctx, info, msg)

	case "migrate-windows":
		fs := flag.NewFlagSet("daemon migrate-windows", flag.ContinueOnError)
		fromCfg := fs.String("from-config-dir", "", "个人版源配置目录（默认当前用户配置目录）")
		fromData := fs.String("from-data-dir", "", "个人版源数据目录（默认当前用户数据目录）")
		enableTUN := fs.Bool("tun", false, "以 LocalSystem 权限注册系统服务以支持 Wintun TUN 模式")
		dryRun := fs.Bool("dry-run", false, "只检查配置与权限，不做任何修改")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"tun": true, "dry-run": true}); err != nil {
			return 2
		}
		exe, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		rep, err := daemon.MigrateWindowsToService(exe, daemon.WindowsMigrateOptions{
			FromConfigDir: *fromCfg,
			FromDataDir:   *fromData,
			EnableTUN:     *enableTUN,
			DryRun:        *dryRun,
		})
		if err != nil {
			if ctx.jsonOut {
				_ = printJSON(map[string]any{"error": err.Error(), "result": rep})
				return 1
			}
			if rep.NeedsMachineInstaller && rep.Message != "" {
				return fail(errors.New(rep.Message))
			}
			return fail(err)
		}
		return printResult(ctx, rep, rep.Message)

	case "attach-info":
		info, err := daemon.QueryWindowsSystemServicePipe()
		if err != nil {
			if ctx.jsonOut {
				return printJSON(map[string]any{"reachable": false, "error": err.Error()})
			}
			fmt.Printf("Windows 系统服务命名管道不可达：%v\n", err)
			return 0
		}
		// Never dump raw desktop_key to terminal stdout.
		redacted := info
		redacted.DesktopKey = ""
		if ctx.jsonOut {
			return printJSON(map[string]any{
				"reachable": true,
				"service":   redacted,
			})
		}
		fmt.Printf("已发现可信 Windows 系统服务：%s（版本 v%s，账号 %s，TUN可用=%v，管理员凭据=%v）\n",
			redacted.APIURL, redacted.Version, redacted.ServiceAccount, redacted.TUNCapable, redacted.AdminClient)
		return 0

	case "logs":
		fs := flag.NewFlagSet("daemon logs", flag.ContinueOnError)
		lines := fs.Int("n", 100, "显示最后行数")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		text, err := daemon.TailLogs(ctx.paths, *lines)
		if err != nil {
			return fail(err)
		}
		fmt.Println(text)
		return 0

	case "migrate":
		fs := flag.NewFlagSet("daemon migrate", flag.ContinueOnError)
		dryRun := fs.Bool("dry-run", false, "只检查是否需要迁移，不做任何改动")
		noRestart := fs.Bool("no-restart", false, "迁移时若停止了服务，完成后不自动重新启动（供安装包脚本统一重启）")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"dry-run": true, "no-restart": true}); err != nil {
			return 2
		}
		rep, err := daemon.MigrateSystemDirs(daemon.MigrateOptions{DryRun: *dryRun, NoRestart: *noRestart})
		if err != nil {
			if ctx.jsonOut {
				_ = printJSON(map[string]any{"error": err.Error(), "result": rep})
			}
			return fail(err)
		}
		msg := rep.Message
		if rep.ServiceStopped && rep.ServiceRestarted {
			msg += "\n已在迁移前停止并于迁移后重新启动 hs-prx 服务"
		} else if rep.ServiceStopped {
			msg += "\n迁移前已停止 hs-prx 服务，请稍后重新启动：systemctl start hs-prx"
		}
		return printResult(ctx, rep, msg)

	case "unit":
		fs := flag.NewFlagSet("daemon unit", flag.ContinueOnError)
		system := fs.Bool("system", false, "输出系统级 systemd 单元（默认输出用户级单元）")
		targetUser := fs.String("user", "", "系统级服务运行用户名（默认 root，使用 /etc/hs-prx 与 /var/lib/hs-prx）")
		binPath := fs.String("bin", "", "单元中 ExecStart 使用的程序路径（默认当前程序）")
		memoryMax := fs.String("memory-max", "", "systemd 内存上限（如 512M）")
		if err := parseFlagsFlexible(fs, args[1:], map[string]bool{"system": true}); err != nil {
			return 2
		}
		absBin := strings.TrimSpace(*binPath)
		if absBin == "" {
			exe, err := os.Executable()
			if err != nil {
				return fail(err)
			}
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			absBin = exe
		}
		paths := ctx.paths
		if *system && (strings.TrimSpace(*targetUser) == "" || strings.TrimSpace(*targetUser) == "root") && !config.HasPathEnvOverride() {
			paths = config.SystemPaths()
		}
		unit, err := daemon.LinuxSystemUnit(absBin, paths, *system, strings.TrimSpace(*targetUser), *memoryMax)
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			return printJSON(map[string]string{"unit": unit})
		}
		fmt.Print(unit)
		return 0

	default:
		return 2
	}
}

// useLinuxSystemDirs reports whether `daemon install --system` should use the fixed system layout:
// Linux, running as root, service user root (or unspecified) and no path overrides.
func useLinuxSystemDirs(system bool, targetUser string) bool {
	u := strings.TrimSpace(targetUser)
	return system && runtime.GOOS == "linux" && isElevated() && (u == "" || u == "root") && !config.HasPathEnvOverride()
}

func cmdVersion(ctx *cliContext) int {
	mode := "headless"
	if desktop.Supported() {
		mode = "desktop"
	}
	info := map[string]string{
		"version":    app.Version,
		"build_mode": mode,
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
	}
	if ctx.jsonOut {
		return printJSON(info)
	}
	fmt.Printf("hs-prx %s (%s/%s, %s)\n", app.Version, runtime.GOOS, runtime.GOARCH, mode)
	return 0
}

func (c *cliContext) apiDo(method, path string, body any, out any) error {
	_, err := c.apiDoWithRev(method, path, "", body, out)
	return err
}

func (c *cliContext) apiDoWithRev(method, path, ifMatch string, body any, out any) (string, error) {
	// With an explicit --api every failure (including an unreadable or undecodable response, e.g.
	// a proxy's HTML error page with status 200) must stop the command: never go offline.
	explicitErr := func(err error) error {
		if c.apiExplicit {
			return &explicitAPIError{URL: c.apiURL, Err: err}
		}
		return err
	}
	if strings.TrimSpace(c.apiURL) == "" {
		return "", errors.New("no running daemon in isolated environment")
	}
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", explicitErr(err)
		}
		r = bytes.NewReader(b)
	}
	client := &http.Client{
		Timeout: 120 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
	req, err := http.NewRequest(method, c.apiURL+path, r)
	if err != nil {
		return "", explicitErr(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(ifMatch) != "" {
		req.Header.Set("If-Match", `"`+strings.Trim(strings.TrimSpace(ifMatch), `"`)+`"`)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if u, parseErr := url.Parse(c.apiURL); parseErr == nil {
		h := strings.Trim(u.Hostname(), "[]")
		if h == "127.0.0.1" || h == "localhost" || h == "::1" {
			rtListen, rtKey := readRuntimeAPIInfo(c.paths)
			// Only attach this instance's desktop.key when targeting our own local instance,
			// never to an arbitrary explicit --api loopback port belonging to another service.
			sameTarget := !c.apiExplicit
			if c.apiExplicit && rtListen != "" {
				if rtURL, rerr := url.Parse(clientAPIURL(rtListen)); rerr == nil {
					sameTarget = strings.EqualFold(rtURL.Host, u.Host)
				}
			}
			if sameTarget && rtKey != "" {
				req.Header.Set("X-HS-PRX-Desktop-Key", rtKey)
				if runtime.GOOS != "windows" {
					req.AddCookie(&http.Cookie{Name: "dk", Value: rtKey})
				}
			}
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", explicitErr(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", &apiProtocolError{err: explicitErr(err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errBody map[string]string
		if json.Unmarshal(data, &errBody) == nil && errBody["error"] != "" {
			return "", &apiHTTPError{StatusCode: resp.StatusCode, Message: errBody["error"]}
		}
		return "", &apiHTTPError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return "", &apiProtocolError{err: explicitErr(err)}
		}
	}
	return strings.TrimSpace(resp.Header.Get("X-Config-Revision")), nil
}

type apiProtocolError struct{ err error }

func (e *apiProtocolError) Error() string { return e.err.Error() }
func (e *apiProtocolError) Unwrap() error { return e.err }

// isDaemonUnreachable returns true ONLY for transport/dial errors when the daemon is not running,
// never for HTTP 4xx/5xx API responses, response read/decode errors (request may have already
// applied on the server!), timeouts, or explicit --api targets.
func isDaemonUnreachable(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *apiHTTPError
	if errors.As(err, &httpErr) {
		return false
	}
	var protoErr *apiProtocolError
	if errors.As(err, &protoErr) {
		return false
	}
	var explicitErr *explicitAPIError
	if errors.As(err, &explicitErr) {
		return false
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Timeout() {
		return false
	}
	return true
}

func (c *cliContext) mutateOffline(fn func(*config.Config) error) error {
	err := daemon.WithInstanceLock(c.paths.RuntimeDir, func() error {
		_, uErr := c.store.Update(fn)
		return uErr
	})
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		return errors.New("检测到后台服务正在运行但管理接口暂不可达，已拒绝离线直接写盘以防配置覆盖，请稍后重试")
	}
	return err
}

// writePrivateFileAtomic writes data to path with mode 0600 even when path already exists with
// wider permissions (os.WriteFile keeps an existing file's mode): the data goes to a 0600
// temporary file in the same directory, which then atomically replaces path.
func writePrivateFileAtomic(path string, data []byte) error {
	return fileutil.WriteFileAtomic(path, data, 0o600)
}

func parseStrictBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "on", "1", "yes":
		return true, nil
	case "false", "off", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q (use true|false|on|off)", raw)
	}
}

func parseFlagsFlexible(fs *flag.FlagSet, args []string, boolFlags map[string]bool) error {
	var flagsPart, posPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagsPart = append(flagsPart, a)
			if !strings.Contains(a, "=") {
				name := strings.TrimLeft(a, "-")
				if !boolFlags[name] && i+1 < len(args) {
					i++
					flagsPart = append(flagsPart, args[i])
				}
			}
			continue
		}
		posPart = append(posPart, a)
	}
	return fs.Parse(append(flagsPart, posPart...))
}

func printResult(ctx *cliContext, data any, human string) int {
	if ctx.jsonOut {
		return printJSON(data)
	}
	fmt.Println(human)
	return 0
}

func printJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fail(err)
	}
	return 0
}

func cmdStats(ctx *cliContext, args []string) int {
	if len(args) > 0 && args[0] == "reset" {
		var resp map[string]any
		if err := ctx.apiDo(http.MethodPost, "/api/stats/reset", map[string]any{}, &resp); err != nil {
			return fail(err)
		}
		return printResult(ctx, resp, "已清空流量统计与热力图记录")
	}
	var rep stats.Report
	if err := ctx.apiDo(http.MethodGet, "/api/stats", nil, &rep); err != nil {
		return fail(err)
	}
	if ctx.jsonOut {
		return printJSON(rep)
	}
	fmt.Printf("今日流量：%s（上传 %s / 下载 %s） · 活跃连接：%d\n",
		formatBytesCLI(rep.TodayTotal), formatBytesCLI(rep.TodayUpload), formatBytesCLI(rep.TodayDownload), rep.ActiveConnections)
	fmt.Printf("累计流量：%s（近 7 天 %s / 近 30 天 %s） · 活跃天数：%d 天（连续 %d 天）\n",
		formatBytesCLI(rep.TotalBytes), formatBytesCLI(rep.Last7DaysBytes), formatBytesCLI(rep.Last30DaysBytes), rep.ActiveDays, rep.CurrentStreakDays)
	fmt.Printf("实时速率：↑ %s/s  ↓ %s/s · 内核内存：%s\n",
		formatBytesCLI(rep.UpBPS), formatBytesCLI(rep.DownBPS), formatBytesCLI(rep.MemoryBytes))
	return 0
}

func formatBytesCLI(b int64) string {
	const (
		kb = 1024.0
		mb = 1024.0 * kb
		gb = 1024.0 * mb
		tb = 1024.0 * gb
	)
	v := float64(b)
	switch {
	case v >= tb:
		return fmt.Sprintf("%.2f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.2f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.1f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func printProbeStatusLine(st map[string]any) {
	id, _ := st["node_id"].(string)
	status, _ := st["status"].(string)
	realMS, _ := st["latency_ms"].(float64)
	tcpMS, _ := st["tcp_ping_ms"].(float64)
	speedMbps, _ := st["speed_mbps"].(float64)
	lastErr, _ := st["last_error"].(string)
	tcpErr, _ := st["tcp_ping_error"].(string)
	speedErr, _ := st["speed_error"].(string)

	realStr := "-"
	if realMS > 0 {
		realStr = fmt.Sprintf("%.0fms", realMS)
	} else if lastErr != "" {
		realStr = "失败（" + lastErr + "）"
	}
	tcpStr := "-"
	if tcpMS > 0 {
		tcpStr = fmt.Sprintf("%.0fms", tcpMS)
	} else if tcpErr != "" {
		tcpStr = "失败（" + tcpErr + "）"
	}
	spdStr := "-"
	if speedMbps > 0 {
		spdStr = fmt.Sprintf("%.2f Mbps", speedMbps)
	} else if speedErr != "" {
		spdStr = "失败（" + speedErr + "）"
	}
	fmt.Printf("%-14s 状态:%-8s 真实延迟:%-16s TCP Ping:%-14s 真实速度:%s\n", id, status, realStr, tcpStr, spdStr)
}

func readRuntimeAPIInfoWithPID(paths config.Paths) (listen, desktopKey string, pid int) {
	if paths.RuntimeDir != "" {
		if rawKey, err := os.ReadFile(filepath.Join(paths.RuntimeDir, "desktop.key")); err == nil {
			if k := strings.TrimSpace(string(rawKey)); len(k) >= 24 {
				desktopKey = k
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(paths.RuntimeDir, "api-listen.json"))
	if err != nil {
		return "", desktopKey, 0
	}
	var payload struct {
		Listen     string `json:"listen"`
		PID        int    `json:"pid"`
		DesktopKey string `json:"desktop_key"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || strings.TrimSpace(payload.Listen) == "" {
		return "", desktopKey, 0
	}
	if payload.PID > 0 {
		if !isProcessAlive(payload.PID) {
			return "", desktopKey, 0
		}
	}
	if k := strings.TrimSpace(payload.DesktopKey); k != "" {
		desktopKey = k
	}
	return strings.TrimSpace(payload.Listen), desktopKey, payload.PID
}

func readRuntimeAPIInfo(paths config.Paths) (listen, desktopKey string) {
	listen, desktopKey, _ = readRuntimeAPIInfoWithPID(paths)
	return listen, desktopKey
}

func readRuntimeAPIListen(paths config.Paths) string {
	listen, _ := readRuntimeAPIInfo(paths)
	return listen
}

func pickRandomAvailablePort(bindHost string, usedPorts map[int]bool) (int, error) {
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	const minPort, maxPort = 20000, 59999
	span := big.NewInt(maxPort - minPort + 1)
	for i := 0; i < 64; i++ {
		n, err := rand.Int(rand.Reader, span)
		if err != nil {
			break
		}
		p := minPort + int(n.Int64())
		if usedPorts[p] {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, strconv.Itoa(p)))
		if err == nil {
			_ = ln.Close()
			return p, nil
		}
	}
	// Fallback to OS-assigned ephemeral TCP port.
	ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, "0"))
	if err != nil {
		return 0, fmt.Errorf("无法分配可用随机端口：%w", err)
	}
	defer ln.Close()
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(portStr)
}

func buildAccessibleWebURLs(listenAddr string) []string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil || port == "" || port == "0" {
		return nil
	}
	host = strings.Trim(host, "[]")
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	var urls []string
	seen := map[string]bool{}
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				var ip net.IP
				switch v := a.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
					continue
				}
				if v4 := ip.To4(); v4 != nil {
					s := v4.String()
					if !seen[s] {
						seen[s] = true
						urls = append(urls, "http://"+net.JoinHostPort(s, port))
					}
				}
			}
		}
	}
	if len(urls) == 0 {
		urls = append(urls, "http://"+net.JoinHostPort("127.0.0.1", port))
	}
	return urls
}

func cmdConfig(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法：hs-prx config <export|import> [--scope all|nodes] [--format json|uris] [--mode merge|replace] [-o 文件]")
		return 2
	}
	switch args[0] {
	case "export":
		fs := flag.NewFlagSet("config export", flag.ContinueOnError)
		scopeFlag := fs.String("scope", config.BackupScopeAll, "导出范围：all（全部配置）或 nodes（仅节点与分组）")
		formatFlag := fs.String("format", "json", "导出格式：json（默认）或 uris（仅当 scope=nodes 时支持）")
		outFlag := fs.String("o", "", "写入目标文件路径（留空输出到标准输出）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		scope := strings.ToLower(strings.TrimSpace(*scopeFlag))
		format := strings.ToLower(strings.TrimSpace(*formatFlag))

		var content []byte
		var meta map[string]any
		query := fmt.Sprintf("/api/config/export?scope=%s&format=%s", url.QueryEscape(scope), url.QueryEscape(format))
		if scope == config.BackupScopeNodes && (format == "uris" || format == "uri" || format == "txt") {
			var res struct {
				Scope  string `json:"scope"`
				Format string `json:"format"`
				Count  int    `json:"count"`
				URIs   string `json:"uris"`
			}
			err := ctx.apiDo(http.MethodGet, query, nil, &res)
			if err != nil {
				if !isDaemonUnreachable(err) {
					return fail(err)
				}
				cfg, lerr := ctx.store.Load()
				if lerr != nil {
					return fail(lerr)
				}
				res.Scope = config.BackupScopeNodes
				res.Format = "uris"
				res.Count = len(cfg.Nodes)
				res.URIs = config.ExportNodesURIs(cfg)
			}
			if res.URIs != "" {
				content = []byte(res.URIs + "\n")
			}
			meta = map[string]any{"scope": res.Scope, "format": res.Format, "count": res.Count, "uris": res.URIs}
		} else {
			var env config.BackupEnvelope
			err := ctx.apiDo(http.MethodGet, query, nil, &env)
			if err != nil {
				if !isDaemonUnreachable(err) {
					return fail(err)
				}
				cfg, lerr := ctx.store.Load()
				if lerr != nil {
					return fail(lerr)
				}
				if scope == config.BackupScopeNodes {
					env = config.ExportNodesBackup(cfg, app.Version)
				} else if scope == config.BackupScopeAll {
					env = config.ExportFullBackup(cfg, app.Version)
				} else {
					return fail(fmt.Errorf("不支持的导出范围 %q（支持 all 或 nodes）", scope))
				}
			}
			b, merr := json.MarshalIndent(env, "", "  ")
			if merr != nil {
				return fail(merr)
			}
			content = append(b, '\n')
			meta = map[string]any{"scope": env.Scope, "format": "json"}
		}

		outPath := strings.TrimSpace(*outFlag)
		if outPath != "" {
			if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
				return fail(err)
			}
			if err := writePrivateFileAtomic(outPath, content); err != nil {
				return fail(err)
			}
			meta["file"] = outPath
			meta["bytes"] = len(content)
			return printResult(ctx, meta, fmt.Sprintf("已导出配置到 %s（%d 字节，权限 0600）", outPath, len(content)))
		}
		if ctx.jsonOut && scope == config.BackupScopeNodes && (format == "uris" || format == "uri" || format == "txt") {
			return printResult(ctx, meta, "")
		}
		_, _ = os.Stdout.Write(content)
		return 0

	case "import":
		fs := flag.NewFlagSet("config import", flag.ContinueOnError)
		scopeFlag := fs.String("scope", config.BackupScopeAll, "导入范围：all（全部配置）或 nodes（仅节点与分组）")
		modeFlag := fs.String("mode", "", "导入模式：nodes 默认 merge（合并去重），可选 replace（替换）")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		if fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "用法：hs-prx config import [--scope all|nodes] [--mode merge|replace] <备份文件 | ->")
			return 2
		}
		src := fs.Arg(0)
		var raw []byte
		var err error
		if src == "-" {
			raw, err = io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
		} else {
			raw, err = os.ReadFile(src)
		}
		if err != nil {
			return fail(err)
		}
		scope := strings.ToLower(strings.TrimSpace(*scopeFlag))
		mode := strings.ToLower(strings.TrimSpace(*modeFlag))

		var res struct {
			Summary config.ImportSummary `json:"summary"`
		}
		err = ctx.apiDo(http.MethodPost, "/api/config/import", map[string]any{
			"scope": scope,
			"mode":  mode,
			"raw":   string(raw),
		}, &res)
		if err == nil {
			s := res.Summary
			if s.Scope == config.BackupScopeAll {
				return printResult(ctx, s, fmt.Sprintf("已导入全部配置并热重载：%d 个分组、%d 个节点、%d 个监听端口", s.ImportedGroups, s.ImportedNodes, s.ImportedEndpoints))
			}
			return printResult(ctx, s, fmt.Sprintf("已导入节点（模式 %s）：新增 %d 个节点、跳过重复 %d 个，当前共 %d 个节点", s.Mode, s.ImportedNodes, s.SkippedDuplicates, s.TotalNodes))
		}
		if !isDaemonUnreachable(err) {
			return fail(err)
		}
		var sum config.ImportSummary
		if err := ctx.mutateOffline(func(c *config.Config) error {
			next, s, applyErr := config.ApplyBackupImport(*c, scope, mode, raw, false)
			if applyErr != nil {
				return applyErr
			}
			sum = s
			*c = next
			return nil
		}); err != nil {
			return fail(err)
		}
		if sum.Scope == config.BackupScopeAll {
			return printResult(ctx, sum, fmt.Sprintf("已离线导入全部配置：%d 个分组、%d 个节点、%d 个监听端口", sum.ImportedGroups, sum.ImportedNodes, sum.ImportedEndpoints))
		}
		return printResult(ctx, sum, fmt.Sprintf("已离线导入节点（模式 %s）：新增 %d 个节点、跳过重复 %d 个，当前共 %d 个节点", sum.Mode, sum.ImportedNodes, sum.SkippedDuplicates, sum.TotalNodes))

	default:
		fmt.Fprintln(os.Stderr, "用法：hs-prx config <export|import> [--scope all|nodes] [--format json|uris] [--mode merge|replace] [-o 文件]")
		return 2
	}
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "错误：%v\n", err)
	return 1
}

func printHelp() {
	fmt.Print(`HS-PRX — AnyTLS 代理网关与原生菜单栏桌面应用

用法：
  hs-prx [命令] [--json] [--api http://127.0.0.1:23330]

常用命令：
  app [--minimized]           启动 Magpie 风格菜单栏桌面应用（如后台服务已运行则自动附着）
  serve [--listen 地址] [--web-random] [--no-web]
                              运行代理引擎、本地/远程 Web 管理界面与 API
  web <info|on|off|enable|passwd|domain|proxy-config|token|disable>
                              开关或配置 Web 管理界面：enable 默认仅本机 127.0.0.1（远程用 SSH 隧道，
                              或 --domain 域名 走 HTTPS 反向代理；--public 明文对外），
                              密码推荐 --pass-stdin / --pass-file 输入（hs-prx web help 查看详细用法）
  status                      查看内核、端口、节点、分流与 DNS 状态
  config <export|import> [--scope all|nodes] [--format json|uris] [--mode merge|replace] [-o 文件]
                              导出或导入全部配置或仅节点信息（便于跨设备一键迁移）
  stats [reset]               查看流量统计、实时速率与用量热力图（或清空统计）
  group <ls|add|rename|assign|reorder|rm>
                              管理节点分组与组内节点归类排序
  node <ls|add|import|country|rm|probe>
                              管理 AnyTLS 节点、手动指定国家代码及分别/逐一测速
  port <ls|add|set|bind|use|reorder|rm>
                              管理多端口代理监听、排序、认证与节点/分组路由绑定
  port add --docker [--bridge 网桥 | --listen IP] [--port 端口] [--name 名称]
           [--auth-user 用户] [--auth-pass-stdin | --auth-pass-file 文件]
                              添加给 Docker 容器 / 局域网用的代理端口：默认绑定 docker0 网桥地址、
                              强制账号密码认证（未提供时自动生成，密码只显示一次），并给出容器内代理环境变量写法
  routing <get|mode|add|rm>   管理绕过中国大陆 / 白名单 / 黑名单分流规则
  dns <get|set|probe|fastest> 配置多厂商加密 DNS、经代理测速优选与 RFC 8767 乐观缓存
  update <status|app|core|rules>
                              一键在线升级 HS-PRX 应用本身（deb/rpm 安装请用 sudo hs-prx update app），或管理代理内核与 .srs 规则集自动更新
  alerts <get|set|test|events> 查询/设置通知开关、测试通知或查看告警事件流
  daemon <install|uninstall|status|logs|migrate|unit> [--mode serve|app] [--system] [--memory-max 512M]
                              管理系统开机自启（--system 自动弹窗获取管理员权限；Linux root 使用 /etc/hs-prx 与 /var/lib/hs-prx）
  doctor [--json]             一次检查服务、Web 管理、对外域名、代理端口、内核、节点、出口与安装方式，
                              逐项给出结论与修复命令（有错误项时退出码为 1，不修改任何配置）
  healthcheck                 健康检查（供容器 HEALTHCHECK / 监控使用）：服务正常时静默退出 0，否则输出原因并退出 1
  version                     查看版本号与构建模式
`)
}
