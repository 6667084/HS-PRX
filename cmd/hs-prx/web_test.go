package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func init() {
	// Keep PBKDF2 cheap in tests; the iteration count is stored inside each hash.
	config.PasswordHashIterations = 1000
}

// Obvious placeholders only.
const (
	cliTestPass   = "placeholder-cli-pass"
	cliLegacyPass = "placeholder-legacy-1"
)

func isolatedCLIEnv(t *testing.T) (map[string]string, config.Paths) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{
		"HS_PRX_CONFIG_DIR": filepath.Join(dir, "cfg"),
		"HS_PRX_DATA_DIR":   filepath.Join(dir, "data"),
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	return env, paths
}

// nonInteractive makes the CLI behave as if stdin were piped (no prompts).
func nonInteractive(t *testing.T) {
	t.Helper()
	orig := stdinIsTerminal
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminal = orig })
}

// useTestDefaultPort points the "fresh loopback listener" default at a free ephemeral port so
// tests never probe the host's real management port.
func useTestDefaultPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	orig := defaultWebListenPort
	defaultWebListenPort = p
	t.Cleanup(func() { defaultWebListenPort = orig })
	return p
}

func seedConfig(t *testing.T, paths config.Paths, mutate func(*config.Config)) {
	t.Helper()
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	mutate(&cfg)
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
}

func loadCfg(t *testing.T, paths config.Paths) config.Config {
	t.Helper()
	cfg, err := config.NewStore(paths).Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func decodeJSONOut(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, out)
	}
	return m
}

func withStdin(t *testing.T, content string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Write from a goroutine: content larger than the pipe buffer would otherwise block
	// until someone reads it.
	go func() {
		_, _ = w.WriteString(content)
		_ = w.Close()
	}()
	orig := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = orig
		_ = r.Close()
	})
}

func TestWebEnableFreshInstallDefaultsToLoopback(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	port := useTestDefaultPort(t)
	// A config whose listener has no usable port exercises the "pick the default port" path.
	seedConfig(t, paths, func(c *config.Config) { c.API.Listen = "127.0.0.1:0" })

	code, out, errOut := captureRun(t, env, "web", "enable", "--json")
	if code != 0 {
		t.Fatalf("web enable failed: %d %s", code, errOut)
	}
	res := decodeJSONOut(t, out)
	wantListen := "127.0.0.1:" + strconv.Itoa(port)
	if res["listen"] != wantListen || res["remote_enabled"] != false || res["web_ui_enabled"] != true {
		t.Fatalf("fresh enable must bind loopback %s: %v", wantListen, res)
	}
	user, _ := res["username"].(string)
	if !regexp.MustCompile(`^u[a-z0-9]{7}$`).MatchString(user) {
		t.Fatalf("non-interactive enable must generate a neutral random username, got %q", user)
	}
	pass, _ := res["password"].(string)
	if len(pass) < config.MinWebPasswordLength || res["password_generated"] != true {
		t.Fatalf("generated password must be shown exactly once: %v", res)
	}
	if tun, _ := res["ssh_tunnel"].(string); !strings.Contains(tun, "ssh -N -L "+strconv.Itoa(port)+":127.0.0.1:"+strconv.Itoa(port)) {
		t.Fatalf("loopback enable must print an SSH tunnel command, got %q", tun)
	}
	if _, ok := res["token"]; ok {
		t.Fatal("web enable must not print the API token")
	}

	cfg := loadCfg(t, paths)
	if cfg.API.Listen != wantListen || cfg.API.WebUsername != user || !config.VerifyPassword(cfg.API.WebPasswordHash, pass) {
		t.Fatalf("persisted config mismatch: %+v", cfg.API)
	}
	raw, _ := os.ReadFile(paths.ConfigFile)
	if strings.Contains(string(raw), pass) || strings.Contains(string(raw), `"web_password"`) {
		t.Fatal("plaintext password must never reach config.json")
	}

	// Human-readable output: SSH tunnel and domain hints, and a plain-HTTP risk-free message.
	code, out, _ = captureRun(t, env, "web", "enable")
	if code != 0 || !strings.Contains(out, "ssh -N -L") || !strings.Contains(out, "hs-prx web enable --domain") {
		t.Fatalf("human output must explain remote access: %s", out)
	}
	if strings.Contains(out, pass) || strings.Contains(out, cfg.API.Token) {
		t.Fatal("re-running enable must not reveal the existing password or token")
	}

	// web info never prints the password or the token.
	for _, args := range [][]string{{"web", "info", "--json"}, {"web", "info"}, {"web", "status"}} {
		code, out, errOut := captureRun(t, env, args...)
		if code != 0 {
			t.Fatalf("%v failed: %s", args, errOut)
		}
		if strings.Contains(out, pass) || strings.Contains(out, cfg.API.Token) || strings.Contains(out, cfg.API.WebPasswordHash) {
			t.Fatalf("%v leaks a secret:\n%s", args, out)
		}
	}
	code, out, _ = captureRun(t, env, "web", "info", "--json")
	info := decodeJSONOut(t, out)
	if _, ok := info["password"]; ok {
		t.Fatal("web info --json must not contain password")
	}
	if _, ok := info["token"]; ok {
		t.Fatal("web info --json must not contain token")
	}
	if info["token_protected"] != true || info["username"] != user || info["web_auth_enabled"] != true {
		t.Fatalf("unexpected web info: %v", info)
	}
}

func TestWebEnableKeepsExistingInstallListenAndAccount(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	legacyListen := "0.0.0.0:" + strconv.Itoa(port)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.Listen = legacyListen
		c.API.WebUsername = "admin"
		c.API.WebPassword = cliLegacyPass
		c.API.Token = "placeholder-token-legacy"
	})

	code, out, errOut := captureRun(t, env, "web", "enable", "--json")
	if code != 0 {
		t.Fatalf("web enable failed: %d %s", code, errOut)
	}
	res := decodeJSONOut(t, out)
	if res["listen"] != legacyListen || res["remote_enabled"] != true {
		t.Fatalf("existing non-loopback listen must be preserved, got %v", res["listen"])
	}
	if res["username"] != "admin" || res["password_generated"] != false {
		t.Fatalf("existing account must be kept: %v", res)
	}
	if _, ok := res["password"]; ok || strings.Contains(out, cliLegacyPass) || strings.Contains(out, "placeholder-token-legacy") {
		t.Fatal("existing secrets must not be printed")
	}
	cfg := loadCfg(t, paths)
	if cfg.API.Listen != legacyListen || cfg.API.Token != "placeholder-token-legacy" || !config.VerifyPassword(cfg.API.WebPasswordHash, cliLegacyPass) {
		t.Fatalf("existing install changed unexpectedly: %+v", cfg.API)
	}

	// Human output for a public listener carries the plain-HTTP warning.
	code, out, _ = captureRun(t, env, "web", "enable")
	if code != 0 || !strings.Contains(out, "明文 HTTP") {
		t.Fatalf("public listener must come with a plain-HTTP warning:\n%s", out)
	}

	// ensureRandomWebConfig (serve --web-random) leaves configured installs alone.
	ctx := &cliContext{paths: paths, store: config.NewStore(paths)}
	if b, err := ensureRandomWebConfig(ctx); err != nil || b != nil {
		t.Fatalf("existing credentials must not be regenerated: %+v %v", b, err)
	}
	if loadCfg(t, paths).API.Listen != legacyListen {
		t.Fatal("serve --web-random must not change an existing listen address")
	}
}

func TestEnsureRandomWebConfigFreshInstall(t *testing.T) {
	_, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	ctx := &cliContext{paths: paths, store: config.NewStore(paths)}
	b, err := ensureRandomWebConfig(ctx)
	if err != nil || b == nil || b.Password == "" || !strings.HasPrefix(b.Username, "u") {
		t.Fatalf("fresh install must get generated credentials: %+v %v", b, err)
	}
	cfg := loadCfg(t, paths)
	if cfg.API.Listen != "127.0.0.1:23330" {
		t.Fatalf("fresh install must stay on the loopback default, got %s", cfg.API.Listen)
	}
	if !cfg.API.IsWebUIEnabled() || cfg.API.Token == "" || !config.VerifyPassword(cfg.API.WebPasswordHash, b.Password) {
		t.Fatalf("unexpected bootstrap config: %+v", cfg.API)
	}
	if b2, err := ensureRandomWebConfig(ctx); err != nil || b2 != nil {
		t.Fatal("second start must not regenerate credentials")
	}
}

func TestWebEnablePublicWithDomains(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	passFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(passFile, []byte(cliTestPass+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := captureRun(t, env, "web", "enable", "--public", "--domain", "panel.example.test,alt.example.test",
		"--domain", "https://Panel.Example.Test/", "--user", "ops-placeholder", "--pass-file", passFile, "--json")
	if code != 0 {
		t.Fatalf("web enable --public --domain failed: %d %s", code, errOut)
	}
	if strings.Contains(out, cliTestPass) {
		t.Fatal("user-supplied password must never be echoed")
	}
	res := decodeJSONOut(t, out)
	listen, _ := res["listen"].(string)
	if !strings.HasPrefix(listen, "0.0.0.0:") || res["remote_enabled"] != true || res["username"] != "ops-placeholder" || res["password_generated"] != false {
		t.Fatalf("unexpected public enable result: %v", res)
	}
	hosts, _ := res["public_hosts"].([]any)
	if len(hosts) != 2 || hosts[0] != "panel.example.test" || hosts[1] != "alt.example.test" {
		t.Fatalf("domains must be cleaned and de-duplicated: %v", hosts)
	}
	port := strconv.Itoa(listenPort(listen))
	nginx, _ := res["nginx_snippet"].(string)
	for _, want := range []string{"server_name panel.example.test alt.example.test;", "proxy_pass http://127.0.0.1:" + port + ";",
		"proxy_http_version 1.1;", "proxy_buffering off;", "proxy_read_timeout 3600s;", "proxy_set_header Host $host;",
		"X-Forwarded-For $proxy_add_x_forwarded_for;", "X-Forwarded-Proto $scheme;", "listen 443 ssl;"} {
		if !strings.Contains(nginx, want) {
			t.Errorf("nginx snippet missing %q", want)
		}
	}
	caddy, _ := res["caddy_snippet"].(string)
	if !strings.Contains(caddy, "panel.example.test, alt.example.test {") || !strings.Contains(caddy, "reverse_proxy 127.0.0.1:"+port) || !strings.Contains(caddy, "flush_interval -1") {
		t.Fatalf("unexpected caddy snippet:\n%s", caddy)
	}
	if guide, _ := res["onepanel_guide"].(string); !strings.Contains(guide, "1Panel") || !strings.Contains(guide, "http://127.0.0.1:"+port) {
		t.Fatalf("unexpected 1Panel guide:\n%s", guide)
	}
	cfg := loadCfg(t, paths)
	if !config.VerifyPassword(cfg.API.WebPasswordHash, cliTestPass) || len(cfg.API.PublicHosts) != 2 {
		t.Fatalf("persisted config mismatch: %+v", cfg.API)
	}

	// Short passwords are refused for every entry point.
	_ = os.WriteFile(passFile, []byte("short12\n"), 0o600)
	if code, _, _ := captureRun(t, env, "web", "enable", "--pass-file", passFile); code == 0 {
		t.Fatal("short password must be refused by web enable")
	}
	if code, _, _ := captureRun(t, env, "web", "passwd", "--pass", "short12"); code == 0 {
		t.Fatal("short password must be refused by web passwd")
	}
	if code, _, _ := captureRun(t, env, "web", "enable", "--public", "--listen", "127.0.0.1"); code == 0 {
		t.Fatal("--public with a conflicting --listen must fail")
	}
}

func TestWebDomainAndProxyConfigCommands(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.Listen = "127.0.0.1:0"
		c.API.WebUsername = "tester-placeholder"
		c.API.WebPassword = cliTestPass
	})

	code, out, errOut := captureRun(t, env, "web", "domain", "add", "panel.example.test", "alt.example.test", "--json")
	if code != 0 {
		t.Fatalf("domain add failed: %s", errOut)
	}
	res := decodeJSONOut(t, out)
	if res["live_synced"] != false || !strings.Contains(res["nginx_snippet"].(string), "server_name panel.example.test alt.example.test;") {
		t.Fatalf("unexpected domain add output: %v", res)
	}
	code, out, _ = captureRun(t, env, "web", "domain", "add", "panel.example.test")
	if code != 0 || !strings.Contains(out, "proxy_buffering off;") || !strings.Contains(out, "1Panel") {
		t.Fatalf("human domain add must print the snippets:\n%s", out)
	}
	for _, bad := range []string{"*.example.test", "user@panel.example.test", "panel.example.test/admin", "localhost"} {
		if code, _, _ := captureRun(t, env, "web", "domain", "add", bad); code == 0 {
			t.Fatalf("invalid domain %q must be refused", bad)
		}
	}
	code, out, _ = captureRun(t, env, "web", "domain", "ls", "--json")
	if code != 0 || !strings.Contains(out, "panel.example.test") || !strings.Contains(out, "alt.example.test") {
		t.Fatalf("domain ls: %s", out)
	}
	code, out, _ = captureRun(t, env, "web", "proxy-config", "--json")
	pc := decodeJSONOut(t, out)
	if code != 0 || pc["placeholder"] != false || !strings.Contains(pc["caddy_snippet"].(string), "panel.example.test, alt.example.test {") {
		t.Fatalf("proxy-config must reuse declared domains: %v", pc)
	}
	code, out, _ = captureRun(t, env, "web", "proxy-config", "--domain", "other.example.test")
	if code != 0 || !strings.Contains(out, "server_name other.example.test;") || !strings.Contains(out, "尚未声明") {
		t.Fatalf("proxy-config --domain must render the given domain and warn it is undeclared:\n%s", out)
	}
	code, _, _ = captureRun(t, env, "web", "domain", "rm", "alt.example.test", "--json")
	if code != 0 || strings.Join(loadCfg(t, paths).API.PublicHosts, ",") != "panel.example.test" {
		t.Fatalf("domain rm failed: %v", loadCfg(t, paths).API.PublicHosts)
	}
	code, _, _ = captureRun(t, env, "web", "domain", "clear")
	if code != 0 || len(loadCfg(t, paths).API.PublicHosts) != 0 {
		t.Fatal("domain clear failed")
	}
	code, out, _ = captureRun(t, env, "web", "proxy-config")
	if code != 0 || !strings.Contains(out, placeholderDomain) {
		t.Fatalf("proxy-config without domains must use a placeholder:\n%s", out)
	}
}

func TestWebPasswdAndTokenCommands(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.WebUsername = "tester-placeholder"
		c.API.WebPassword = cliLegacyPass
		c.API.Token = "placeholder-token-before"
	})

	// --pass-stdin (piped).
	withStdin(t, cliTestPass+"\n")
	code, out, errOut := captureRun(t, env, "web", "passwd", "--pass-stdin", "--json")
	if code != 0 {
		t.Fatalf("passwd --pass-stdin failed: %s", errOut)
	}
	if strings.Contains(out, cliTestPass) || decodeJSONOut(t, out)["username"] != "tester-placeholder" {
		t.Fatalf("passwd must keep the user and never echo a supplied password:\n%s", out)
	}
	if !config.VerifyPassword(loadCfg(t, paths).API.WebPasswordHash, cliTestPass) {
		t.Fatal("stdin password not applied")
	}
	// Generated password is shown once.
	code, out, _ = captureRun(t, env, "web", "passwd", "--user", "renamed-placeholder", "--json")
	res := decodeJSONOut(t, out)
	gen, _ := res["password"].(string)
	cfg := loadCfg(t, paths)
	if code != 0 || gen == "" || cfg.API.WebUsername != "renamed-placeholder" || !config.VerifyPassword(cfg.API.WebPasswordHash, gen) {
		t.Fatalf("generated passwd failed: %v", res)
	}
	// Two password sources at once are refused.
	pf := filepath.Join(t.TempDir(), "pw")
	_ = os.WriteFile(pf, []byte(cliTestPass), 0o600)
	if code, _, _ := captureRun(t, env, "web", "passwd", "--pass", cliTestPass, "--pass-file", pf); code == 0 {
		t.Fatal("multiple password sources must be refused")
	}

	// Token: hidden by default, shown on request, rotated explicitly (legacy alias too).
	code, out, _ = captureRun(t, env, "web", "token", "--json")
	if code != 0 || strings.Contains(out, "placeholder-token-before") || decodeJSONOut(t, out)["token_protected"] != true {
		t.Fatalf("web token must not print the token by default:\n%s", out)
	}
	code, out, _ = captureRun(t, env, "web", "token", "--show", "--json")
	if code != 0 || decodeJSONOut(t, out)["token"] != "placeholder-token-before" {
		t.Fatalf("web token --show failed:\n%s", out)
	}
	code, out, _ = captureRun(t, env, "web", "token", "--rotate", "--json")
	rotated, _ := decodeJSONOut(t, out)["token"].(string)
	if code != 0 || rotated == "" || rotated == "placeholder-token-before" || loadCfg(t, paths).API.Token != rotated {
		t.Fatalf("web token --rotate failed:\n%s", out)
	}
	code, out, _ = captureRun(t, env, "web", "rotate-token", "--json")
	again, _ := decodeJSONOut(t, out)["token"].(string)
	if code != 0 || again == "" || again == rotated {
		t.Fatalf("legacy rotate-token alias failed:\n%s", out)
	}
}

func TestPortAuthPasswordFromFileAndStdin(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	pf := filepath.Join(t.TempDir(), "auth-pw")
	if err := os.WriteFile(pf, []byte("placeholder-port-pass\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := captureRun(t, env, "port", "set", "ep-default", "--auth-user", "proxy-user", "--auth-pass-file", pf, "--json")
	if code != 0 || strings.Contains(out, "placeholder-port-pass") {
		t.Fatalf("port set --auth-pass-file failed: %d %s %s", code, out, errOut)
	}
	if ep, _ := loadCfg(t, paths).FindEndpoint("ep-default"); ep.Auth.Password != "placeholder-port-pass" || !ep.Auth.Enabled {
		t.Fatalf("port auth password not applied: %+v", ep.Auth)
	}
	withStdin(t, "placeholder-port-pass-2\n")
	code, _, errOut = captureRun(t, env, "port", "add", "--port", "23999", "--auth-user", "proxy-user", "--auth-pass-stdin", "--json")
	if code != 0 {
		t.Fatalf("port add --auth-pass-stdin failed: %s", errOut)
	}
	found := false
	for _, ep := range loadCfg(t, paths).Endpoints {
		if ep.Port == 23999 && ep.Auth.Password == "placeholder-port-pass-2" {
			found = true
		}
	}
	if !found {
		t.Fatal("port add --auth-pass-stdin did not store the password")
	}
}

func TestResolveSecretFlag(t *testing.T) {
	nonInteractive(t)
	if _, ok, err := resolveSecretFlag("", false, ""); ok || err != nil {
		t.Fatal("no source must report not provided")
	}
	if v, ok, err := resolveSecretFlag("inline-placeholder", false, ""); !ok || err != nil || v != "inline-placeholder" {
		t.Fatal("inline value must be returned")
	}
	f := filepath.Join(t.TempDir(), "s")
	_ = os.WriteFile(f, []byte(" spaced placeholder \r\nsecond line\n"), 0o600)
	if v, ok, err := resolveSecretFlag("", false, f); !ok || err != nil || v != " spaced placeholder " {
		t.Fatalf("file: only the line terminator is stripped, got %q %v", v, err)
	}
	_ = os.WriteFile(f, []byte("\n"), 0o600)
	if _, _, err := resolveSecretFlag("", false, f); err == nil {
		t.Fatal("empty first line must be an error")
	}
	if _, _, err := resolveSecretFlag("", false, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file must be an error")
	}
	withStdin(t, "stdin-placeholder\nignored\n")
	if v, ok, err := resolveSecretFlag("", true, ""); !ok || err != nil || v != "stdin-placeholder" {
		t.Fatalf("stdin: got %q %v", v, err)
	}
	withStdin(t, "")
	if _, _, err := resolveSecretFlag("", true, ""); err == nil {
		t.Fatal("empty stdin must be an error")
	}
	if _, _, err := resolveSecretFlag("a", true, f); err == nil {
		t.Fatal("several sources must be an error")
	}
}

func TestBuildReverseProxySnippetsDefaults(t *testing.T) {
	sn := buildReverseProxySnippets(nil, "")
	if !strings.Contains(sn.Nginx, "server_name "+placeholderDomain+";") || !strings.Contains(sn.Nginx, "127.0.0.1:"+strconv.Itoa(defaultWebListenPort)) {
		t.Fatalf("defaults not applied:\n%s", sn.Nginx)
	}
	for listen, want := range map[string]string{
		"127.0.0.1:24567":   "127.0.0.1:24567",
		"0.0.0.0:24567":     "127.0.0.1:24567",
		":24567":            "127.0.0.1:24567",
		"[::]:24567":        "127.0.0.1:24567",
		"[::1]:24567":       "[::1]:24567",
		"192.0.2.10:24567":  "192.0.2.10:24567",
		"127.0.0.1:0":       "127.0.0.1:" + strconv.Itoa(defaultWebListenPort),
		"localhost:24567":   "127.0.0.1:24567",
		"127.0.0.2:24567":   "127.0.0.2:24567",
		"not-a-listen-addr": "127.0.0.1:" + strconv.Itoa(defaultWebListenPort),
	} {
		if got := proxyUpstream(listen); got != want {
			t.Errorf("proxyUpstream(%q) = %q, want %q", listen, got, want)
		}
	}
	sn = buildReverseProxySnippets([]string{"panel.example.test"}, "127.0.0.1:24567")
	for _, s := range []string{sn.Nginx, sn.Caddy, sn.OnePanel} {
		if !strings.Contains(s, "127.0.0.1:24567") || !strings.Contains(s, "panel.example.test") {
			t.Fatalf("snippet missing upstream or domain:\n%s", s)
		}
	}
	if !strings.Contains(sn.Nginx, "return 301 https://$host$request_uri;") || !strings.Contains(sn.Nginx, "/etc/letsencrypt/live/panel.example.test/fullchain.pem") {
		t.Fatalf("nginx snippet must redirect to HTTPS and reference the certificate:\n%s", sn.Nginx)
	}
}

func TestWebEnableKeepsWildcardListenWithoutHost(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	nonInteractive(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	listen := ":" + strconv.Itoa(port)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.Listen = listen
		c.API.Token = "placeholder-token-wildcard"
	})
	code, out, errOut := captureRun(t, env, "web", "enable", "--json")
	if code != 0 {
		t.Fatalf("web enable with a stored %q listen failed: %s", listen, errOut)
	}
	if res := decodeJSONOut(t, out); res["listen"] != listen || res["remote_enabled"] != true {
		t.Fatalf("a wildcard listen must be preserved: %v", res)
	}
	if loadCfg(t, paths).API.Listen != listen {
		t.Fatal("persisted listen changed")
	}
}

func TestSSHTunnelUsesActualLoopbackAddress(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:23330": "ssh -N -L 23330:127.0.0.1:23330 ",
		"[::1]:23330":     "ssh -N -L 23330:[::1]:23330 ",
		"localhost:24001": "ssh -N -L 24001:127.0.0.1:24001 ",
		"127.0.0.2:24002": "ssh -N -L 24002:127.0.0.2:24002 ",
		"[::]:24003":      "ssh -N -L 24003:[::1]:24003 ",
	}
	for listen, want := range cases {
		if got := sshTunnelCommand(listen); !strings.HasPrefix(got, want) {
			t.Errorf("sshTunnelCommand(%q) = %q, want prefix %q", listen, got, want)
		}
	}
}

func TestOnePanelGuideRequiresHostNetwork(t *testing.T) {
	guide := buildReverseProxySnippets([]string{"panel.example.test"}, "127.0.0.1:24567").OnePanel
	if !strings.Contains(guide, "host 网络") || !strings.Contains(guide, "改回 host 网络") || strings.Contains(guide, "宿主机可达地址") {
		t.Fatalf("1Panel guide must only support host networking:\n%s", guide)
	}
}

func TestBootstrapPasswordOnlyShownOnTerminal(t *testing.T) {
	const genPass = "placeholder-generated-pass"
	h, err := config.HashPassword(genPass)
	if err != nil {
		t.Fatal(err)
	}
	b := &webBootstrap{Username: "u-placeholder", Password: genPass}
	live := config.APIConfig{WebUsername: "u-placeholder", WebPasswordHash: h}

	var term, logs, changed strings.Builder
	printBootstrapCredentials(&term, b, live, true)
	if !strings.Contains(term.String(), genPass) || !strings.Contains(term.String(), "u-placeholder") {
		t.Fatalf("interactive terminal must show the generated password once:\n%s", term.String())
	}
	printBootstrapCredentials(&logs, b, live, false)
	if strings.Contains(logs.String(), genPass) {
		t.Fatalf("non-terminal output (journald / docker logs) must never contain the password:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "已生成登录账号 u-placeholder") || !strings.Contains(logs.String(), "hs-prx web passwd") {
		t.Fatalf("non-terminal output must name the account and how to set a password:\n%s", logs.String())
	}
	other, _ := config.HashPassword("placeholder-other-pass")
	printBootstrapCredentials(&changed, b, config.APIConfig{WebUsername: "u-placeholder", WebPasswordHash: other}, true)
	if strings.Contains(changed.String(), genPass) || !strings.Contains(changed.String(), "hs-prx web passwd") {
		t.Fatalf("credentials changed meanwhile: must not print a stale password:\n%s", changed.String())
	}
}

func TestOverlongSecretInputIsRejected(t *testing.T) {
	nonInteractive(t)
	exact := strings.Repeat("p", maxSecretInputBytes)
	tooLong := exact + "p"
	dir := t.TempDir()

	f := filepath.Join(dir, "exact")
	_ = os.WriteFile(f, []byte(exact+"\n"), 0o600)
	if v, ok, err := resolveSecretFlag("", false, f); err != nil || !ok || v != exact {
		t.Fatalf("a line of exactly the limit must be accepted: len=%d err=%v", len(v), err)
	}
	for name, content := range map[string]string{"with newline": tooLong + "\n", "without newline": tooLong, "crlf": tooLong + "\r\n"} {
		_ = os.WriteFile(f, []byte(content), 0o600)
		if v, _, err := resolveSecretFlag("", false, f); err == nil {
			t.Fatalf("file %s: over-long line must fail instead of being truncated (got len %d)", name, len(v))
		}
	}

	withStdin(t, tooLong+"\n")
	if v, _, err := resolveSecretFlag("", true, ""); err == nil {
		t.Fatalf("stdin: over-long line must fail instead of being truncated (got len %d)", len(v))
	}
	withStdin(t, exact+"\nnext\n")
	if v, _, err := resolveSecretFlag("", true, ""); err != nil || v != exact {
		t.Fatalf("stdin: a line of exactly the limit must be accepted: len=%d err=%v", len(v), err)
	}
}
