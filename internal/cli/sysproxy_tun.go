package cli

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/sysproxy"
)

func cmdSysProxy(ctx *cliContext, args []string) int {
	sub := "status"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}

	switch sub {
	case "status", "info":
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodGet, "/api/sysproxy", nil, &apiRes); err == nil {
			return printResult(ctx, apiRes, formatSysProxyText(apiRes))
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		st := sysproxy.NewManager(ctx.paths.RuntimeDir).Status()
		res := map[string]any{
			"config":        cfg.SystemProxy,
			"status":        st,
			"daemon_online": false,
		}
		return printResult(ctx, res, formatSysProxyText(res))

	case "on", "enable":
		fs := flag.NewFlagSet("sysproxy on", flag.ContinueOnError)
		epID := fs.String("endpoint", "", "绑定的本地 HTTP/Mixed 代理端口 ID（默认自动选择首个可用端口）")
		var bypassList stringListFlag
		fs.Var(&bypassList, "bypass", "额外免代理规则（可重复或逗号/分号分隔）")
		if err := parseFlagsFlexible(fs, rest, nil); err != nil {
			return 2
		}
		body := map[string]any{"enabled": true}
		if strings.TrimSpace(*epID) != "" {
			body["endpoint_id"] = strings.TrimSpace(*epID)
		}
		if len(bypassList) > 0 {
			body["bypass"] = splitListArg(bypassList)
		}
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodPut, "/api/sysproxy", body, &apiRes); err == nil {
			return printResult(ctx, apiRes, "已开启系统代理自动接管（立即生效）")
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.SystemProxy.Enabled = true
			if strings.TrimSpace(*epID) != "" {
				c.SystemProxy.EndpointID = strings.TrimSpace(*epID)
			}
			if len(bypassList) > 0 {
				c.SystemProxy.Bypass = splitListArg(bypassList)
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]any{"enabled": true, "live_reloaded": false}, "已开启系统代理自动接管（离线写入，启动服务后生效）")

	case "off", "disable":
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodPut, "/api/sysproxy", map[string]any{"enabled": false}, &apiRes); err == nil {
			return printResult(ctx, apiRes, "已关闭系统代理自动接管并恢复原设置")
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		// Offline: also restore any stale OS proxy directly so user regains connectivity immediately.
		_ = sysproxy.NewManager(ctx.paths.RuntimeDir).Restore()
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.SystemProxy.Enabled = false
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]any{"enabled": false, "restored": true, "live_reloaded": false}, "已关闭系统代理自动接管并恢复系统设置")

	case "restore":
		fs := flag.NewFlagSet("sysproxy restore", flag.ContinueOnError)
		force := fs.Bool("force", false, "强制关闭或恢复系统代理（即使当前指向其他地址）")
		if err := parseFlagsFlexible(fs, rest, map[string]bool{"force": true}); err != nil {
			return 2
		}
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodPost, "/api/sysproxy/restore", map[string]any{"force": *force}, &apiRes); err == nil {
			return printResult(ctx, apiRes, "已恢复系统代理设置")
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		mgr := sysproxy.NewManager(ctx.paths.RuntimeDir)
		var rerr error
		if *force {
			rerr = mgr.ForceRestore()
		} else {
			rerr = mgr.Restore()
		}
		if rerr != nil {
			return fail(rerr)
		}
		if cerr := ctx.mutateOffline(func(c *config.Config) error {
			c.SystemProxy.Enabled = false
			return nil
		}); cerr != nil {
			return fail(fmt.Errorf("系统代理已恢复，但更新本地配置关闭自动接管失败：%w", cerr))
		}
		return printResult(ctx, map[string]any{"restored": true, "enabled": false, "status": mgr.Status()}, "已恢复系统代理设置并关闭自动接管")

	case "help", "-h", "--help":
		fmt.Fprintln(os.Stderr, "用法：hs-prx sysproxy <status|on|off|restore> [--endpoint <id>] [--bypass <规则>] [--json]")
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知 sysproxy 子命令：%q（支持 status / on / off / restore）\n", sub)
		return 2
	}
}

func cmdTUN(ctx *cliContext, args []string) int {
	sub := "status"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}

	switch sub {
	case "status", "info":
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodGet, "/api/tun", nil, &apiRes); err == nil {
			return printResult(ctx, apiRes, formatTUNText(apiRes))
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		res := map[string]any{
			"config":        cfg.TUN,
			"daemon_online": false,
		}
		return printResult(ctx, res, formatTUNText(res))

	case "on", "enable":
		fs := flag.NewFlagSet("tun on", flag.ContinueOnError)
		epID := fs.String("endpoint", "", "跟随指定代理端口的节点池与故障转移（默认自动选首个绑定节点的启用端口）")
		iface := fs.String("interface", "", "虚拟网卡名称（默认 hs-prx-tun）")
		addr := fs.String("address", "", "TUN IPv4 CIDR（默认 172.19.0.1/30）")
		mtu := fs.Int("mtu", 0, "TUN MTU（默认 9000）")
		stack := fs.String("stack", "", "协议栈：mixed | system | gvisor（默认 mixed）")
		strictRoute := fs.String("strict-route", "", "是否开启严格路由防 DNS 泄漏（on|off，默认 on）")
		keepSysProxy := fs.Bool("keep-sysproxy", false, "开启 TUN 时保留系统代理（默认自动关闭系统代理避免双重代理）")
		if err := parseFlagsFlexible(fs, rest, map[string]bool{"keep-sysproxy": true}); err != nil {
			return 2
		}
		body := map[string]any{
			"enabled":              true,
			"disable_system_proxy": !*keepSysProxy,
		}
		if strings.TrimSpace(*epID) != "" {
			body["endpoint_id"] = strings.TrimSpace(*epID)
		}
		if strings.TrimSpace(*iface) != "" {
			body["interface_name"] = strings.TrimSpace(*iface)
		}
		if strings.TrimSpace(*addr) != "" {
			body["address"] = strings.TrimSpace(*addr)
		}
		if *mtu > 0 {
			body["mtu"] = *mtu
		}
		if strings.TrimSpace(*stack) != "" {
			body["stack"] = strings.TrimSpace(*stack)
		}
		var parsedStrict *bool
		if strings.TrimSpace(*strictRoute) != "" {
			b, err := parseStrictBool(*strictRoute)
			if err != nil {
				return fail(err)
			}
			parsedStrict = &b
			body["strict_route"] = b
		}
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodPut, "/api/tun", body, &apiRes); err == nil {
			return printResult(ctx, apiRes, "已开启 Wintun TUN 虚拟网卡模式（立即生效）")
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.TUN.Enabled = true
			if !*keepSysProxy {
				c.SystemProxy.Enabled = false
			}
			if strings.TrimSpace(*epID) != "" {
				c.TUN.EndpointID = strings.TrimSpace(*epID)
			}
			if strings.TrimSpace(*iface) != "" {
				c.TUN.InterfaceName = strings.TrimSpace(*iface)
			}
			if strings.TrimSpace(*addr) != "" {
				c.TUN.Address = strings.TrimSpace(*addr)
			}
			if *mtu > 0 {
				c.TUN.MTU = *mtu
			}
			if strings.TrimSpace(*stack) != "" {
				c.TUN.Stack = strings.TrimSpace(*stack)
			}
			if parsedStrict != nil {
				c.TUN.StrictRoute = parsedStrict
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]any{"enabled": true, "live_reloaded": false}, "已开启 Wintun TUN 模式（离线写入；启动时需管理员权限或系统服务）")

	case "off", "disable":
		var apiRes map[string]any
		if err := ctx.apiDo(http.MethodPut, "/api/tun", map[string]any{"enabled": false}, &apiRes); err == nil {
			return printResult(ctx, apiRes, "已关闭 Wintun TUN 虚拟网卡模式")
		} else if !isDaemonUnreachable(err) {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.TUN.Enabled = false
			return nil
		}); err != nil {
			return fail(err)
		}
		return printResult(ctx, map[string]any{"enabled": false, "live_reloaded": false}, "已关闭 Wintun TUN 模式（离线写入）")

	case "help", "-h", "--help":
		fmt.Fprintln(os.Stderr, "用法：hs-prx tun <status|on|off> [--endpoint <id>] [--stack mixed|system|gvisor] [--mtu 9000] [--json]")
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知 tun 子命令：%q（支持 status / on / off）\n", sub)
		return 2
	}
}

func splitListArg(in []string) []string {
	var out []string
	for _, raw := range in {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' }) {
			if s := strings.TrimSpace(part); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func formatSysProxyText(res map[string]any) string {
	b, _ := res["status"].(map[string]any)
	if b != nil {
		if active, _ := b["active"].(bool); active {
			srv, _ := b["server"].(string)
			return fmt.Sprintf("系统代理：已开启（%s）", srv)
		}
	}
	return "系统代理：未开启"
}

func formatTUNText(res map[string]any) string {
	st, _ := res["status"].(map[string]any)
	if st != nil {
		if active, _ := st["active"].(bool); active {
			iface, _ := st["interface_name"].(string)
			addr, _ := st["address"].(string)
			return fmt.Sprintf("Wintun TUN：运行中（网卡 %s · %s）", iface, addr)
		}
	}
	return "Wintun TUN：未开启"
}
