package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/6667084/HS-PRX/internal/api"
	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
	"github.com/6667084/HS-PRX/internal/desktop"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/ui"
	"github.com/6667084/HS-PRX/internal/updater"
)

type cliContext struct {
	jsonOut bool
	apiURL  string
	token   string
	paths   config.Paths
	store   *config.Store
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(rawArgs []string) int {
	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	ctx := &cliContext{
		paths: paths,
		store: config.NewStore(paths),
	}

	// Extract global flags (--json, --api, --token) anywhere in args so DX/AX stays ergonomic.
	args, err := extractGlobalFlags(rawArgs, ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	// Fill default API address & token from config when not passed via flags.
	if cfg, err := ctx.store.Load(); err == nil {
		if ctx.apiURL == "" {
			ctx.apiURL = "http://" + cfg.API.Listen
		}
		if ctx.token == "" {
			ctx.token = cfg.API.Token
		}
	} else if ctx.apiURL == "" {
		ctx.apiURL = "http://127.0.0.1:23330"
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
	case "node":
		return cmdNode(ctx, sub)
	case "port", "endpoint":
		return cmdPort(ctx, sub)
	case "routing", "route":
		return cmdRouting(ctx, sub)
	case "update":
		return cmdUpdate(ctx, sub)
	case "alerts", "alert":
		return cmdAlerts(ctx, sub)
	case "daemon":
		return cmdDaemon(ctx, sub)
	case "version", "-v", "--version":
		return cmdVersion(ctx)
	case "help", "-h", "--help":
		printHelp()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printHelp()
		return 2
	}
}

func extractGlobalFlags(raw []string, ctx *cliContext) ([]string, error) {
	out := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		a := raw[i]
		switch {
		case a == "--json":
			ctx.jsonOut = true
		case a == "--api":
			if i+1 >= len(raw) {
				return nil, errors.New("--api requires a value")
			}
			i++
			ctx.apiURL = normalizeAPIURL(raw[i])
		case strings.HasPrefix(a, "--api="):
			ctx.apiURL = normalizeAPIURL(strings.TrimPrefix(a, "--api="))
		case a == "--token":
			if i+1 >= len(raw) {
				return nil, errors.New("--token requires a value")
			}
			i++
			ctx.token = raw[i]
		case strings.HasPrefix(a, "--token="):
			ctx.token = strings.TrimPrefix(a, "--token=")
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

func cmdApp(ctx *cliContext, args []string) int {
	if !desktop.Supported() {
		fmt.Fprintln(os.Stderr, "desktop UI unavailable in this build/session; starting serve mode...")
		return cmdServe(ctx, args)
	}
	eng, srv, uiURL, err := startRuntime(ctx, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		desktop.Quit()
	}()

	err = desktop.Run(desktop.Options{
		Engine: eng,
		URL:    uiURL,
		Title:  "HS-PRX",
		OnQuit: func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
			_ = eng.Shutdown()
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "desktop error: %v\n", err)
		shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = eng.Shutdown()
		return 1
	}
	return 0
}

func cmdServe(ctx *cliContext, args []string) int {
	eng, srv, uiURL, err := startRuntime(ctx, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	fmt.Printf("HS-PRX v%s serving UI & API at %s\n", app.Version, uiURL)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	_ = eng.Shutdown()
	return 0
}

func startRuntime(ctx *cliContext, args []string) (*app.Engine, *api.Server, string, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "", "override API/UI listen address")
	if err := fs.Parse(args); err != nil {
		return nil, nil, "", err
	}

	eng, err := app.NewEngine(ctx.paths)
	if err != nil {
		return nil, nil, "", err
	}
	if err := eng.Start(context.Background()); err != nil {
		_ = eng.Shutdown()
		return nil, nil, "", err
	}

	srv := api.NewServer(eng, ui.FS())
	listenAddr := strings.TrimSpace(*listen)
	if listenAddr == "" {
		listenAddr = eng.Config().API.Listen
	}
	bound, err := srv.Start(listenAddr)
	if err != nil {
		_ = eng.Shutdown()
		return nil, nil, "", err
	}
	uiURL := "http://" + bound
	if tok := strings.TrimSpace(eng.Config().API.Token); tok != "" {
		uiURL += "/?token=" + url.QueryEscape(tok)
	}
	return eng, srv, uiURL, nil
}

func cmdStatus(ctx *cliContext) int {
	var snap app.StatusSnapshot
	if err := ctx.apiDo(http.MethodGet, "/api/status", nil, &snap); err == nil {
		if ctx.jsonOut {
			return printJSON(snap)
		}
		coreStr := "stopped"
		if snap.Core.Running {
			coreStr = fmt.Sprintf("running (sing-box %s, pid %d)", snap.Core.Version, snap.Core.PID)
		}
		fmt.Printf("HS-PRX v%s | core: %s | routing: %s\n", snap.Version, coreStr, snap.Routing.Mode)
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

	// Offline fallback from local config file.
	cfg, err := ctx.store.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if ctx.jsonOut {
		return printJSON(map[string]any{
			"running":   false,
			"routing":   cfg.Routing.Mode,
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
		fmt.Fprintln(os.Stderr, "usage: hs-prx node <ls|add|import|rm|probe>")
		return 2
	}
	switch args[0] {
	case "ls", "list":
		var list []app.NodeRuntime
		if err := ctx.apiDo(http.MethodGet, "/api/nodes", nil, &list); err == nil {
			if ctx.jsonOut {
				return printJSON(list)
			}
			if len(list) == 0 {
				fmt.Println("(no nodes)")
				return 0
			}
			for _, nr := range list {
				lat := "-"
				if nr.Health.LatencyMS > 0 {
					lat = fmt.Sprintf("%dms", nr.Health.LatencyMS)
				}
				fmt.Printf("%-14s %-18s %s:%d  %-8s %s\n", nr.Node.ID, nr.Node.Name, nr.Node.Server, nr.Node.Port, nr.Health.Status, lat)
			}
			return 0
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			for i := range cfg.Nodes {
				cfg.Nodes[i].Password = ""
			}
			return printJSON(cfg.Nodes)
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
		if err := ctx.apiDo(http.MethodPost, "/api/nodes", payload, &created); err == nil {
			return printResult(ctx, created, fmt.Sprintf("added node %s (%s)", created.ID, created.Name))
		}
		// Offline fallback.
		node := config.Node{
			ID:          config.NewID("node"),
			Name:        *name,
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
			c.Nodes = append(c.Nodes, node)
			if *bind != "" {
				for i := range c.Endpoints {
					if c.Endpoints[i].ID == *bind {
						c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, node.ID)
					}
				}
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		node.Password = ""
		return printResult(ctx, node, fmt.Sprintf("added node %s (offline)", node.ID))

	case "import":
		fs := flag.NewFlagSet("node import", flag.ContinueOnError)
		bind := fs.String("bind", "", "endpoint ID to bind imported nodes")
		if err := parseFlagsFlexible(fs, args[1:], nil); err != nil {
			return 2
		}
		if fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx node import [--bind ep-default] <uri|file|url>")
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
		if err := ctx.apiDo(http.MethodPost, "/api/nodes/import", map[string]string{
			"input":            input,
			"bind_endpoint_id": *bind,
		}, &resp); err == nil {
			return printResult(ctx, resp, fmt.Sprintf("imported %v node(s)", resp["count"]))
		}

		// Offline fallback.
		var nodes []config.Node
		var err error
		if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
			nodes, err = config.FetchSubscription(context.Background(), input, &http.Client{Timeout: 20 * time.Second})
		} else {
			nodes, err = config.ParseNodesInput(input)
		}
		if err != nil {
			return fail(err)
		}
		if err := ctx.mutateOffline(func(c *config.Config) error {
			c.Nodes = append(c.Nodes, nodes...)
			if *bind != "" {
				for i := range c.Endpoints {
					if c.Endpoints[i].ID == *bind {
						for _, n := range nodes {
							c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, n.ID)
						}
					}
				}
			}
			return nil
		}); err != nil {
			return fail(err)
		}
		for i := range nodes {
			nodes[i].Password = ""
		}
		return printResult(ctx, map[string]any{"count": len(nodes), "nodes": nodes}, fmt.Sprintf("imported %d node(s) (offline)", len(nodes)))

	case "rm", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx node rm <node-id>")
			return 2
		}
		id := args[1]
		var resp map[string]any
		if err := ctx.apiDo(http.MethodDelete, "/api/nodes/"+url.PathEscape(id), nil, &resp); err == nil {
			return printResult(ctx, resp, "deleted node "+id)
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
		body := map[string]string{}
		if len(args) > 1 {
			body["node_id"] = args[1]
		}
		var resp map[string]any
		if err := ctx.apiDo(http.MethodPost, "/api/nodes/probe", body, &resp); err != nil {
			return fail(err)
		}
		return printResult(ctx, resp, "probe completed")

	default:
		fmt.Fprintf(os.Stderr, "unknown node subcommand %q\n", args[0])
		return 2
	}
}

func cmdPort(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hs-prx port <ls|add|set|bind|use|rm>")
		return 2
	}
	switch args[0] {
	case "ls", "list":
		var list []app.EndpointRuntime
		if err := ctx.apiDo(http.MethodGet, "/api/endpoints", nil, &list); err == nil {
			if ctx.jsonOut {
				return printJSON(list)
			}
			for _, er := range list {
				ep := er.Endpoint
				fmt.Printf("%-14s %-12s %s:%d %-6s auth=%v active=%s queue=%v\n",
					ep.ID, ep.Name, ep.Listen, ep.Port, ep.Protocol, ep.Auth.Enabled, er.ActiveNodeName, ep.NodeIDs)
			}
			return 0
		}
		cfg, err := ctx.store.Load()
		if err != nil {
			return fail(err)
		}
		if ctx.jsonOut {
			for i := range cfg.Endpoints {
				cfg.Endpoints[i].Auth.Password = ""
			}
			return printJSON(cfg.Endpoints)
		}
		for _, ep := range cfg.Endpoints {
			fmt.Printf("%-14s %-12s %s:%d %-6s auth=%v queue=%v\n",
				ep.ID, ep.Name, ep.Listen, ep.Port, ep.Protocol, ep.Auth.Enabled, ep.NodeIDs)
		}
		return 0

	case "add":
		fs := flag.NewFlagSet("port add", flag.ContinueOnError)
		name := fs.String("name", "", "endpoint name")
		proto := fs.String("protocol", "mixed", "mixed | http | socks5")
		listen := fs.String("listen", "127.0.0.1", "listen IP (127.0.0.1 or 0.0.0.0)")
		port := fs.Int("port", 23334, "listen port")
		authUser := fs.String("auth-user", "", "auth username")
		authPass := fs.String("auth-pass", "", "auth password")
		nodes := fs.String("nodes", "", "comma-separated ordered node IDs")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		var nids []string
		if *nodes != "" {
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
			NodeIDs: nids,
			Enabled: true,
		}
		var created config.Endpoint
		if err := ctx.apiDo(http.MethodPost, "/api/endpoints", ep, &created); err == nil {
			return printResult(ctx, created, fmt.Sprintf("added port %s (%s:%d)", created.ID, created.Listen, created.Port))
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
			fmt.Fprintln(os.Stderr, "usage: hs-prx port set <id> [--name ...] [--protocol ...] [--listen ...] [--port ...] [--auth-user ...] [--auth-pass ...] [--auth-enabled true|false]")
			return 2
		}
		id := args[1]
		fs := flag.NewFlagSet("port set", flag.ContinueOnError)
		name := fs.String("name", "", "")
		proto := fs.String("protocol", "", "")
		listen := fs.String("listen", "", "")
		port := fs.Int("port", 0, "")
		authUser := fs.String("auth-user", "", "")
		authPass := fs.String("auth-pass", "", "")
		authEnabled := fs.String("auth-enabled", "", "true | false")
		enabled := fs.String("enabled", "", "true | false")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}

		applyEP := func(ep *config.Endpoint) {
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
				ep.Auth.Enabled = strings.EqualFold(*authEnabled, "true") || *authEnabled == "on" || *authEnabled == "1"
			}
			if *enabled != "" {
				ep.Enabled = strings.EqualFold(*enabled, "true") || *enabled == "on" || *enabled == "1"
			}
		}

		var cfg config.Config
		if err := ctx.apiDo(http.MethodGet, "/api/config", nil, &cfg); err == nil {
			ep, ok := cfg.FindEndpoint(id)
			if !ok {
				return fail(fmt.Errorf("endpoint %q not found", id))
			}
			applyEP(&ep)
			var updated config.Endpoint
			if err := ctx.apiDo(http.MethodPut, "/api/endpoints/"+url.PathEscape(id), ep, &updated); err != nil {
				return fail(err)
			}
			return printResult(ctx, updated, fmt.Sprintf("updated port %s (%s:%d)", updated.ID, updated.Listen, updated.Port))
		}
		var out config.Endpoint
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == id {
					applyEP(&c.Endpoints[i])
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
			fmt.Fprintln(os.Stderr, "usage: hs-prx port bind <ep-id> <node1,node2,...|--all>")
			return 2
		}
		epID := args[1]
		target := args[2]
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
		if err := ctx.apiDo(http.MethodGet, "/api/config", nil, &cfg); err == nil {
			ep, ok := cfg.FindEndpoint(epID)
			if !ok {
				return fail(fmt.Errorf("endpoint %q not found", epID))
			}
			ep.NodeIDs = resolveQueue(cfg)
			var updated config.Endpoint
			if err := ctx.apiDo(http.MethodPut, "/api/endpoints/"+url.PathEscape(epID), ep, &updated); err != nil {
				return fail(err)
			}
			return printResult(ctx, updated, fmt.Sprintf("bound %d node(s) to %s", len(updated.NodeIDs), epID))
		}
		var out config.Endpoint
		if err := ctx.mutateOffline(func(c *config.Config) error {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == epID {
					c.Endpoints[i].NodeIDs = resolveQueue(*c)
					out = c.Endpoints[i]
					return nil
				}
			}
			return fmt.Errorf("endpoint %q not found", epID)
		}); err != nil {
			return fail(err)
		}
		out.Auth.Password = ""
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

	case "rm", "delete":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx port rm <ep-id>")
			return 2
		}
		id := args[1]
		var resp map[string]any
		if err := ctx.apiDo(http.MethodDelete, "/api/endpoints/"+url.PathEscape(id), nil, &resp); err == nil {
			return printResult(ctx, resp, "deleted port "+id)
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
		if err := ctx.apiDo(http.MethodGet, "/api/routing", nil, &rt); err != nil {
			cfg, loadErr := ctx.store.Load()
			if loadErr != nil {
				return fail(loadErr)
			}
			rt = cfg.Routing
		}
		if ctx.jsonOut {
			return printJSON(rt)
		}
		fmt.Printf("mode=%s bypass_private=%v blacklist_action=%s whitelist=%d blacklist=%d block=%d\n",
			rt.Mode, rt.BypassPrivate, rt.BlacklistAction, len(rt.Whitelist), len(rt.Blacklist), len(rt.Block))
		return 0
	}

	switch args[0] {
	case "mode":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing mode <bypass_cn|whitelist|blacklist>")
			return 2
		}
		mode := args[1]
		return mutateRouting(ctx, func(rt *config.RoutingConfig) error {
			rt.Mode = mode
			return nil
		})
	case "add":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing add <whitelist|blacklist|block> <pattern>")
			return 2
		}
		listName, pat := args[1], args[2]
		return mutateRouting(ctx, func(rt *config.RoutingConfig) error {
			switch listName {
			case "whitelist":
				rt.Whitelist = append(rt.Whitelist, pat)
			case "blacklist":
				rt.Blacklist = append(rt.Blacklist, pat)
			case "block":
				rt.Block = append(rt.Block, pat)
			default:
				return fmt.Errorf("unknown list %q (use whitelist|blacklist|block)", listName)
			}
			return nil
		})
	case "rm":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: hs-prx routing rm <whitelist|blacklist|block> <pattern>")
			return 2
		}
		listName, pat := args[1], args[2]
		return mutateRouting(ctx, func(rt *config.RoutingConfig) error {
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
			case "blacklist":
				rt.Blacklist = remove(rt.Blacklist)
			case "block":
				rt.Block = remove(rt.Block)
			default:
				return fmt.Errorf("unknown list %q", listName)
			}
			return nil
		})
	default:
		fmt.Fprintf(os.Stderr, "unknown routing subcommand %q\n", args[0])
		return 2
	}
}

func mutateRouting(ctx *cliContext, fn func(*config.RoutingConfig) error) int {
	var rt config.RoutingConfig
	if err := ctx.apiDo(http.MethodGet, "/api/routing", nil, &rt); err == nil {
		if err := fn(&rt); err != nil {
			return fail(err)
		}
		var saved config.RoutingConfig
		if err := ctx.apiDo(http.MethodPut, "/api/routing", rt, &saved); err != nil {
			return fail(err)
		}
		return printResult(ctx, saved, "routing updated: mode="+saved.Mode)
	}
	var out config.RoutingConfig
	if err := ctx.mutateOffline(func(c *config.Config) error {
		if err := fn(&c.Routing); err != nil {
			return err
		}
		out = c.Routing
		return nil
	}); err != nil {
		return fail(err)
	}
	return printResult(ctx, out, "routing updated (offline): mode="+out.Mode)
}

func cmdUpdate(ctx *cliContext, args []string) int {
	if len(args) == 0 || args[0] == "status" {
		var resp map[string]any
		if err := ctx.apiDo(http.MethodGet, "/api/updates", nil, &resp); err == nil {
			if ctx.jsonOut {
				return printJSON(resp)
			}
			b, _ := json.MarshalIndent(resp, "", "  ")
			fmt.Println(string(b))
			return 0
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
	if target != "core" && target != "rules" {
		fmt.Fprintln(os.Stderr, "usage: hs-prx update <status|core|rules> [--auto on|off] [--interval hours]")
		return 2
	}

	fs := flag.NewFlagSet("update "+target, flag.ContinueOnError)
	autoFlag := fs.String("auto", "", "on | off")
	interval := fs.Int("interval", 0, "auto-update interval in hours")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	// If --auto or --interval specified, update independent auto-update config.
	if *autoFlag != "" || *interval > 0 {
		applyUpd := func(u *config.UpdateConfig) error {
			if *autoFlag != "" {
				on := strings.EqualFold(*autoFlag, "on") || strings.EqualFold(*autoFlag, "true") || *autoFlag == "1"
				off := strings.EqualFold(*autoFlag, "off") || strings.EqualFold(*autoFlag, "false") || *autoFlag == "0"
				if !on && !off {
					return fmt.Errorf("invalid --auto value %q (use on|off)", *autoFlag)
				}
				if target == "core" {
					u.CoreAutoUpdate = on
				} else {
					u.RulesAutoUpdate = on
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
		if err := ctx.apiDo(http.MethodGet, "/api/updates", nil, &cur); err == nil {
			if err := applyUpd(&cur.Config); err != nil {
				return fail(err)
			}
			var saved map[string]any
			if err := ctx.apiDo(http.MethodPut, "/api/updates", cur.Config, &saved); err != nil {
				return fail(err)
			}
			return printResult(ctx, saved, fmt.Sprintf("updated %s auto-update settings", target))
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

	// Trigger immediate update via daemon if running, else run updater directly offline.
	if target == "core" {
		var res updater.CoreResult
		if err := ctx.apiDo(http.MethodPost, "/api/updates/core", nil, &res); err == nil {
			return printResult(ctx, res, fmt.Sprintf("sing-box %s (updated=%v)", res.Version, res.Updated))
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
		return printResult(ctx, res, fmt.Sprintf("sing-box %s installed at %s", res.Version, res.Path))
	}

	var res updater.RulesResult
	if err := ctx.apiDo(http.MethodPost, "/api/updates/rules", nil, &res); err == nil {
		return printResult(ctx, res, fmt.Sprintf("rules updated=%v files=%d", res.Updated, len(res.Files)))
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

func cmdAlerts(ctx *cliContext, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hs-prx alerts <test|events>")
		return 2
	}
	switch args[0] {
	case "test":
		fs := flag.NewFlagSet("alerts test", flag.ContinueOnError)
		critical := fs.Bool("critical", false, "trigger critical all-nodes-down popup")
		if err := fs.Parse(args[1:]); err != nil {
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
		if err := fs.Parse(args[1:]); err != nil {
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
		fmt.Fprintln(os.Stderr, "usage: hs-prx daemon <install|uninstall|status|logs>")
		return 2
	}
	switch args[0] {
	case "install":
		exe, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		info, err := daemon.Install(exe, ctx.paths)
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, info, fmt.Sprintf("installed daemon (%s): %s", info.Platform, info.ServiceFile))
	case "uninstall":
		info, err := daemon.Uninstall()
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, info, "uninstalled daemon")
	case "status":
		info, err := daemon.Status()
		if err != nil {
			return fail(err)
		}
		return printResult(ctx, info, fmt.Sprintf("installed=%v running=%v file=%s", info.Installed, info.Running, info.ServiceFile))
	case "logs":
		fs := flag.NewFlagSet("daemon logs", flag.ContinueOnError)
		lines := fs.Int("n", 100, "lines to display")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		text, err := daemon.TailLogs(ctx.paths, *lines)
		if err != nil {
			return fail(err)
		}
		fmt.Println(text)
		return 0
	default:
		return 2
	}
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
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	client := &http.Client{
		Timeout: 120 * time.Second,
		Transport: &http.Transport{
			Proxy: nil, // Never route localhost control API through system proxy.
		},
	}
	req, err := http.NewRequest(method, c.apiURL+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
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
		var errBody map[string]string
		if json.Unmarshal(data, &errBody) == nil && errBody["error"] != "" {
			return errors.New(errBody["error"])
		}
		return fmt.Errorf("API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (c *cliContext) mutateOffline(fn func(*config.Config) error) error {
	cfg, err := c.store.Load()
	if err != nil {
		return err
	}
	if err := fn(&cfg); err != nil {
		return err
	}
	return c.store.Save(cfg)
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

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	return 1
}

func printHelp() {
	fmt.Print(`HS-PRX — AnyTLS Proxy Gateway & Desktop App

Usage:
  hs-prx [command] [--json] [--api http://127.0.0.1:23330]

Commands:
  app                         Launch desktop tray & window app
  serve [--listen addr]       Run proxy engine, API and embedded Web UI
  status                      Show core, port, node and routing status
  node <ls|add|import|rm|probe>
  port <ls|add|set|bind|use|rm>
  routing <get|mode|add|rm>
  update <status|core|rules>  Manage independent core & rules updates
  alerts <test|events>        Test notifications or inspect alert history
  daemon <install|uninstall|status|logs>
  version                     Print version and build mode
`)
}
