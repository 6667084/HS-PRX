package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

func TestAPIAuthCRUDAndSSE(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
		LogFile:    filepath.Join(dir, "hs-prx.log"),
		StateFile:  filepath.Join(dir, "updater-state.json"),
	}

	// Pre-seed token-protected config.
	cfg := config.DefaultConfig()
	cfg.API.Token = "test-secret-token"
	if err := config.NewStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}

	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	defer eng.Shutdown()

	srv := NewServer(eng, ui.FS())
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())
	base := "http://" + addr

	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthorized request must fail with 401.
	resp, err := client.Get(base + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Embedded Web UI index serves 200.
	uiResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	uiBody, _ := io.ReadAll(uiResp.Body)
	uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusOK || !strings.Contains(string(uiBody), "HS-PRX") {
		t.Fatalf("unexpected UI response: %d", uiResp.StatusCode)
	}

	authReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, r)
		req.Header.Set("Authorization", "Bearer test-secret-token")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Import 2 nodes and bind to ep-default.
	impResp := authReq(http.MethodPost, "/api/nodes/import", map[string]string{
		"input":            "anytls://supersecret@hk.example.com:443/?sni=hk.example.com#HK-01\nanytls://pass2@jp.example.com:443/#JP-02",
		"bind_endpoint_id": "ep-default",
	})
	defer impResp.Body.Close()
	if impResp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(impResp.Body)
		t.Fatalf("import failed: %d %s", impResp.StatusCode, string(b))
	}

	// Verify /api/status redacts passwords.
	stResp := authReq(http.MethodGet, "/api/status", nil)
	var snap app.StatusSnapshot
	_ = json.NewDecoder(stResp.Body).Decode(&snap)
	stResp.Body.Close()
	if len(snap.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(snap.Nodes))
	}
	if snap.Nodes[0].Node.Password != "" {
		t.Fatalf("expected redacted password in /api/status, got %q", snap.Nodes[0].Node.Password)
	}

	// Verify independent update switches can be toggled independently.
	updResp := authReq(http.MethodPut, "/api/updates", config.UpdateConfig{
		CoreAutoUpdate:     true,
		CoreIntervalHours:  12,
		RulesAutoUpdate:    false,
		RulesIntervalHours: 48,
	})
	updResp.Body.Close()
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/updates failed: %d", updResp.StatusCode)
	}
	if !eng.Config().Updates.CoreAutoUpdate || eng.Config().Updates.RulesAutoUpdate {
		t.Fatalf("unexpected independent update toggles: %+v", eng.Config().Updates)
	}

	// Verify SSE streams initial status event.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, base+"/api/events?stream=1&token=test-secret-token", nil)
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	buf := make([]byte, 512)
	n, _ := sseResp.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "event: status") {
		t.Fatalf("expected SSE status event, got %q", string(buf[:n]))
	}
}
