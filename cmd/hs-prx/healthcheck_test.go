package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/api"
	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/ui"
)

// freeLoopbackPort returns a currently unused loopback port (never the host's real ports).
func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

// isolatedServerConfig keeps every listener of a seeded config on ephemeral loopback ports.
func isolatedServerConfig(t *testing.T) func(*config.Config) {
	return func(c *config.Config) {
		c.API.Listen = "127.0.0.1:0"
		for i := range c.Endpoints {
			c.Endpoints[i].Port = freeLoopbackPort(t)
		}
	}
}

// startIsolatedAPIServer runs a real management API (engine not started, so no core) inside
// the isolated directories; it writes runtime/api-listen.json like the daemon does.
func startIsolatedAPIServer(t *testing.T, paths config.Paths) (*api.Server, string) {
	t.Helper()
	eng, err := app.NewEngine(paths)
	if err != nil {
		t.Fatal(err)
	}
	eng.Notifier().SetSuppressOS(true)
	srv := api.NewServer(eng, ui.FS())
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		_ = eng.Shutdown()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = eng.Shutdown()
	})
	return srv, addr
}

func writeRuntimeListen(t *testing.T, paths config.Paths, listen string) {
	t.Helper()
	if err := os.MkdirAll(paths.RuntimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"listen": listen, "pid": os.Getpid()})
	if err := os.WriteFile(filepath.Join(paths.RuntimeDir, "api-listen.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

type healthzStub struct {
	srv  *httptest.Server
	hits atomic.Int64
	code atomic.Int64
	port int
}

func newHealthzStub(t *testing.T) *healthzStub {
	t.Helper()
	h := &healthzStub{}
	h.code.Store(http.StatusOK)
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hits.Add(1)
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(int(h.code.Load()))
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(h.srv.Close)
	h.port = h.srv.Listener.Addr().(*net.TCPAddr).Port
	return h
}

func TestHealthcheckAgainstRealAPIServer(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	seedConfig(t, paths, isolatedServerConfig(t))
	srv, _ := startIsolatedAPIServer(t, paths)

	code, out, errOut := captureRun(t, env, "healthcheck")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("healthy daemon: want silent exit 0, got code=%d out=%q err=%q", code, out, errOut)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx) // removes the runtime file
	code, out, errOut = captureRun(t, env, "healthcheck")
	if code != 1 || out != "" || strings.Count(strings.TrimSpace(errOut), "\n") != 0 || !strings.Contains(errOut, "healthcheck") {
		t.Fatalf("stopped daemon: want one stderr line and exit 1, got code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestHealthcheckMapsWildcardListenToLoopback(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	stub := newHealthzStub(t)
	writeRuntimeListen(t, paths, "0.0.0.0:"+strconv.Itoa(stub.port))

	code, out, errOut := captureRun(t, env, "healthcheck")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("0.0.0.0 must be probed via 127.0.0.1: code=%d out=%q err=%q", code, out, errOut)
	}
	if stub.hits.Load() != 1 {
		t.Fatalf("expected one probe, got %d", stub.hits.Load())
	}

	stub.code.Store(http.StatusServiceUnavailable)
	code, _, errOut = captureRun(t, env, "healthcheck")
	if code != 1 || !strings.Contains(errOut, "503") {
		t.Fatalf("non-200 must fail with the status in the reason: code=%d err=%q", code, errOut)
	}
}

func TestHealthcheckConfigFallbackOnlyInContainer(t *testing.T) {
	env, paths := isolatedCLIEnv(t)
	stub := newHealthzStub(t)
	seedConfig(t, paths, func(c *config.Config) {
		c.API.Listen = "0.0.0.0:" + strconv.Itoa(stub.port)
		c.API.Token = "placeholder-api-token"
		c.Endpoints[0].Port = freeLoopbackPort(t)
	})

	// Isolated directories outside a container: never fall back to a configured address.
	code, _, errOut := captureRun(t, env, "healthcheck")
	if code != 1 || !strings.Contains(errOut, "api-listen.json") {
		t.Fatalf("isolated env without runtime file must fail: code=%d err=%q", code, errOut)
	}
	if stub.hits.Load() != 0 {
		t.Fatal("isolated environment must not dial the configured address")
	}

	cenv := map[string]string{"HS_PRX_CONTAINER": "1"}
	for k, v := range env {
		cenv[k] = v
	}
	code, out, errOut := captureRun(t, cenv, "healthcheck")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("container must fall back to api.listen: code=%d out=%q err=%q", code, out, errOut)
	}
	if stub.hits.Load() != 1 {
		t.Fatalf("expected one probe via config fallback, got %d", stub.hits.Load())
	}
}

func TestHealthcheckRejectsArguments(t *testing.T) {
	env, _ := isolatedCLIEnv(t)
	if code, _, _ := captureRun(t, env, "healthcheck", "--bogus"); code != 2 {
		t.Fatalf("unknown argument must exit 2, got %d", code)
	}
}
