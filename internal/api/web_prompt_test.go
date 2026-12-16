package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

func startIsolatedWebPromptServer(t *testing.T, webUIEnabled bool) (*app.Engine, *Server, string) {
	t.Helper()
	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:  tmp + "/cfg",
		ConfigFile: tmp + "/cfg/config.json",
		DataDir:    tmp + "/data",
		BinDir:     tmp + "/data/bin",
		RulesDir:   tmp + "/data/rules",
		RuntimeDir: tmp + "/data/runtime",
		LogFile:    tmp + "/data/hs-prx.log",
		StateFile:  tmp + "/data/updater-state.json",
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.API.SetWebUIEnabled(webUIEnabled)
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Shutdown() })

	srv := NewServer(eng, ui.FS())
	// These tests exercise the Unix prompt/cookie matrix across simulated HS_PRX_DEPLOY_ENV values
	// (Windows mandatory local auth & header-only desktop key enforcement are verified in local_auth_test.go).
	srv.requireLocalAuth = false
	srv.disableDesktopCookie = false
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return eng, srv, "http://" + addr
}

func TestWebDisabledPromptAdaptsToDeployEnv(t *testing.T) {
	_, _, base := startIsolatedWebPromptServer(t, false)
	client := &http.Client{Timeout: 5 * time.Second}

	cases := []struct {
		env          string
		mustContain  []string
		mustNotHave  []string
		plainContain []string
		plainNotHave []string
	}{
		{
			env:          app.DeployEnvMacOSDesktop,
			mustContain:  []string{"macOS 桌面版", "HS-PRX.app", "设置 → Web 管理界面", "hs-prx web on"},
			mustNotHave:  []string{"docker exec"},
			plainContain: []string{"macOS 桌面版", "macOS 默认关闭", "HS-PRX.app"},
			plainNotHave: []string{"docker exec"},
		},
		{
			env:          app.DeployEnvLinuxDesktop,
			mustContain:  []string{"Linux 桌面版", "HS-PRX 桌面端", "hs-prx web on"},
			mustNotHave:  []string{"macOS 默认关闭", "docker exec"},
			plainContain: []string{"Linux 桌面版", "HS-PRX 桌面端"},
			plainNotHave: []string{"macOS 默认关闭"},
		},
		{
			env:          app.DeployEnvDocker,
			mustContain:  []string{"Docker / 容器部署", "docker exec -it", "hs-prx web enable"},
			mustNotHave:  []string{"macOS 默认关闭", "HS-PRX.app"},
			plainContain: []string{"Docker / 容器部署", "docker exec -it"},
			plainNotHave: []string{"macOS 默认关闭", "HS-PRX 桌面端"},
		},
		{
			env:          app.DeployEnvLinuxHeadless,
			mustContain:  []string{"Linux 无头服务器版", "hs-prx web enable", "hs-prx web on"},
			mustNotHave:  []string{"macOS 默认关闭", "HS-PRX 桌面端", "docker exec"},
			plainContain: []string{"Linux 无头服务器版", "hs-prx web enable"},
			plainNotHave: []string{"macOS 默认关闭", "HS-PRX 桌面端"},
		},
		{
			env:          app.DeployEnvMacOSHeadless,
			mustContain:  []string{"macOS 命令行服务版", "hs-prx web on"},
			mustNotHave:  []string{"docker exec", "请在 HS-PRX 桌面端"},
			plainContain: []string{"macOS 命令行服务版", "hs-prx web on"},
			plainNotHave: []string{"docker exec"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.env, func(t *testing.T) {
			t.Setenv("HS_PRX_DEPLOY_ENV", tc.env)

			// Browser Accept: text/html receives structured HTML prompt page with 404.
			reqHTML, _ := http.NewRequest(http.MethodGet, base+"/", nil)
			reqHTML.Header.Set("Accept", "text/html,application/xhtml+xml")
			respHTML, err := client.Do(reqHTML)
			if err != nil {
				t.Fatal(err)
			}
			bodyHTML, _ := io.ReadAll(respHTML.Body)
			respHTML.Body.Close()
			if respHTML.StatusCode != http.StatusNotFound {
				t.Fatalf("expected 404 HTML response, got %d", respHTML.StatusCode)
			}
			if ct := respHTML.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
				t.Fatalf("expected text/html content-type, got %q", ct)
			}
			txtHTML := string(bodyHTML)
			for _, want := range tc.mustContain {
				if !strings.Contains(txtHTML, want) {
					t.Errorf("HTML prompt for %s missing %q", tc.env, want)
				}
			}
			for _, bad := range tc.mustNotHave {
				if strings.Contains(txtHTML, bad) {
					t.Errorf("HTML prompt for %s unexpectedly contained %q", tc.env, bad)
				}
			}

			// CLI / non-HTML client receives concise tailored text/plain with 404.
			reqPlain, _ := http.NewRequest(http.MethodGet, base+"/", nil)
			reqPlain.Header.Set("Accept", "*/*")
			respPlain, err := client.Do(reqPlain)
			if err != nil {
				t.Fatal(err)
			}
			bodyPlain, _ := io.ReadAll(respPlain.Body)
			respPlain.Body.Close()
			if respPlain.StatusCode != http.StatusNotFound {
				t.Fatalf("expected 404 plain response, got %d", respPlain.StatusCode)
			}
			if ct := respPlain.Header.Get("Content-Type"); !strings.Contains(ct, "text/plain") {
				t.Fatalf("expected text/plain content-type, got %q", ct)
			}
			txtPlain := string(bodyPlain)
			for _, want := range tc.plainContain {
				if !strings.Contains(txtPlain, want) {
					t.Errorf("plain prompt for %s missing %q; body=%q", tc.env, want, txtPlain)
				}
			}
			for _, bad := range tc.plainNotHave {
				if strings.Contains(txtPlain, bad) {
					t.Errorf("plain prompt for %s unexpectedly contained %q; body=%q", tc.env, bad, txtPlain)
				}
			}
		})
	}
}

func TestDesktopHeaderAuthAndPersistentCookieWhenWebDisabled(t *testing.T) {
	t.Setenv("HS_PRX_DEPLOY_ENV", app.DeployEnvMacOSDesktop)
	_, srv, base := startIsolatedWebPromptServer(t, false)

	jar, _ := cookiejar.New(nil)
	deskClient := &http.Client{Timeout: 5 * time.Second, Jar: jar}

	// Authenticate desktop WebView purely via X-HS-PRX-Desktop-Key header (even without ?dk=).
	req, _ := http.NewRequest(http.MethodGet, base+"/?desktop=1&tab=system&focus=app-update", nil)
	req.Header.Set(desktopHeaderName, srv.DesktopKey())
	resp, err := deskClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "HS-PRX") {
		t.Fatalf("expected 200 desktop HTML via header key, got %d", resp.StatusCode)
	}

	var foundDeskCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == desktopCookieName {
			foundDeskCookie = c
			break
		}
	}
	if foundDeskCookie == nil || !foundDeskCookie.HttpOnly || foundDeskCookie.MaxAge <= 0 {
		t.Fatalf("expected persistent HttpOnly %s cookie with MaxAge>0, got %+v", desktopCookieName, foundDeskCookie)
	}

	// Subsequent reload WITHOUT dk query or header still succeeds via persistent desktop cookie.
	resp2, err := deskClient.Get(base + "/?desktop=1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected subsequent desktop reload via cookie to return 200, got %d", resp2.StatusCode)
	}

	// /api/auth/info exposes client_is_desktop=true and deployment_env.
	authResp, err := deskClient.Get(base + "/api/auth/info")
	if err != nil {
		t.Fatal(err)
	}
	var authInfo map[string]any
	_ = json.NewDecoder(authResp.Body).Decode(&authInfo)
	authResp.Body.Close()
	if authInfo["client_is_desktop"] != true || authInfo["deployment_env"] != app.DeployEnvMacOSDesktop {
		t.Fatalf("unexpected auth info: %+v", authInfo)
	}

	// Wrong header key must be rejected with 404.
	badClient := &http.Client{Timeout: 5 * time.Second}
	badReq, _ := http.NewRequest(http.MethodGet, base+"/?desktop=1", nil)
	badReq.Header.Set(desktopHeaderName, "wrong-desktop-key")
	badResp, err := badClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, badResp.Body)
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected wrong desktop header to be rejected with 404, got %d", badResp.StatusCode)
	}
}

func TestUpdateGuideByDeployEnvAndDockerGuard(t *testing.T) {
	eng, _, base := startIsolatedWebPromptServer(t, true)
	client := &http.Client{Timeout: 5 * time.Second}

	// Docker deployment: /update-guide shows Docker commands; POST /api/updates/app is safely guarded.
	t.Run("docker", func(t *testing.T) {
		t.Setenv("HS_PRX_DEPLOY_ENV", app.DeployEnvDocker)
		resp, err := client.Get(base + "/update-guide")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on /update-guide, got %d", resp.StatusCode)
		}
		txt := string(raw)
		for _, want := range []string{"Docker / 容器部署", "docker compose pull", "HS_PRX_CONFIG_DIR"} {
			if !strings.Contains(txt, want) {
				t.Errorf("docker /update-guide missing %q", want)
			}
		}

		// Attempting in-place app self-update inside Docker must fail cleanly with 400.
		upReq, _ := http.NewRequest(http.MethodPost, base+"/api/updates/app", strings.NewReader(`{}`))
		upReq.Header.Set("Content-Type", "application/json")
		upResp, err := client.Do(upReq)
		if err != nil {
			t.Fatal(err)
		}
		upBody, _ := io.ReadAll(upResp.Body)
		upResp.Body.Close()
		if upResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(upBody), "/update-guide") {
			t.Fatalf("expected 400 docker self-update guard, got code=%d body=%s", upResp.StatusCode, string(upBody))
		}
	})

	// Linux headless deployment: /update-guide shows headless CLI/systemd upgrade instructions.
	t.Run("linux_headless", func(t *testing.T) {
		t.Setenv("HS_PRX_DEPLOY_ENV", app.DeployEnvLinuxHeadless)
		resp, err := client.Get(base + "/update-guide")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on /update-guide, got %d", resp.StatusCode)
		}
		txt := string(raw)
		for _, want := range []string{"Linux 无头服务器版", "hs-prx update app", "install.sh"} {
			if !strings.Contains(txt, want) {
				t.Errorf("linux_headless /update-guide missing %q", want)
			}
		}
		if strings.Contains(txt, "docker compose pull") {
			t.Errorf("linux_headless /update-guide should not show docker commands")
		}
	})

	// Auth-protected Web UI: unauthenticated GET /update-guide gets the neutral sign-in page
	// (like every other page), never the deployment-specific guide.
	t.Run("auth_protected_login_page", func(t *testing.T) {
		t.Setenv("HS_PRX_DEPLOY_ENV", app.DeployEnvDocker)
		_, err := eng.UpdateConfig(context.Background(), func(c *config.Config) error {
			c.API.WebUsername = "admin"
			c.API.WebPassword = "secret123"
			return nil
		}, false)
		if err != nil {
			t.Fatal(err)
		}
		noRedirectClient := &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := noRedirectClient.Get(base + "/update-guide")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" ||
			!strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("expected the no-store sign-in page for unauthenticated /update-guide, got %d %v", resp.StatusCode, resp.Header)
		}
		for _, leak := range []string{"Docker / 容器部署", "docker compose pull", "HS-PRX", "hs-prx"} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("unauthenticated /update-guide leaks %q", leak)
			}
		}
	})
}
