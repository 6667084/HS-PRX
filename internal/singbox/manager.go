package singbox

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

type Status struct {
	Running        bool      `json:"running"`
	PID            int       `json:"pid,omitempty"`
	BinaryPath     string    `json:"binary_path,omitempty"`
	Version        string    `json:"version,omitempty"`
	StartedAt      time.Time `json:"started_at,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	LoadedRuleSets []string  `json:"loaded_rule_sets,omitempty"`
}

type Manager struct {
	mu           sync.RWMutex
	paths        config.Paths
	cmd          *exec.Cmd
	running      bool
	pid          int
	binaryPath   string
	version      string
	startedAt    time.Time
	lastError    string
	clashAddr    string
	clashSecret  string
	probeAddr    string
	probeSecret  string
	clashClient  *ClashClient
	meta         *CompiledMeta
	logs         []string
	maxLogs      int
	stopping     bool
	logSink      io.Writer
	onExit       func(error)
}

func NewManager(paths config.Paths) *Manager {
	return &Manager{
		paths:   paths,
		maxLogs: 300,
	}
}

func (m *Manager) SetLogSink(w io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logSink = w
}

func (m *Manager) SetOnUnexpectedExit(fn func(error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onExit = fn
}

// ResolveBinary returns the sing-box executable path (explicit config override -> managed bin -> PATH).
func (m *Manager) ResolveBinary(override string) (string, error) {
	if s := strings.TrimSpace(override); s != "" {
		if info, err := os.Stat(s); err == nil && !info.IsDir() {
			return s, nil
		}
		return "", fmt.Errorf("configured sing-box binary not found: %s", s)
	}
	managed := filepath.Join(m.paths.BinDir, "sing-box")
	if info, err := os.Stat(managed); err == nil && !info.IsDir() {
		return managed, nil
	}
	if p, err := exec.LookPath("sing-box"); err == nil {
		return p, nil
	}
	return "", errors.New("sing-box binary not installed; run `hs-prx update core` or click Update Core")
}

func QueryBinaryVersion(ctx context.Context, binPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("sing-box version failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "sing-box version ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "sing-box version ")), nil
		}
	}
	return strings.TrimSpace(strings.Split(string(out), "\n")[0]), nil
}

func (m *Manager) Start(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	if err := m.paths.Ensure(); err != nil {
		return err
	}

	binPath, err := m.ResolveBinary(cfg.Updates.CoreBinaryPath)
	if err != nil {
		m.setError(err)
		return err
	}
	ver, _ := QueryBinaryVersion(ctx, binPath)

	clashAddr, err := allocLoopbackAddr()
	if err != nil {
		return err
	}
	probeAddr, err := allocLoopbackAddr()
	if err != nil {
		return err
	}
	clashSecret := config.RandomSecret(16)
	probeSecret := config.RandomSecret(16)

	compiled, meta, err := Compile(CompileOptions{
		Config:        cfg,
		RulesDir:      m.paths.RulesDir,
		ClashAddr:     clashAddr,
		ClashSecret:   clashSecret,
		ProbeAddr:     probeAddr,
		ProbeSecret:   probeSecret,
		LogLevel:      "warn",
		InitialActive: initialActive,
	})
	if err != nil {
		m.setError(err)
		return err
	}

	cfgPath := filepath.Join(m.paths.RuntimeDir, "sing-box.json")
	if err := writeFileAtomic(cfgPath, compiled, 0o600); err != nil {
		m.setError(err)
		return err
	}

	// Pre-flight check with `sing-box check` before spawning.
	checkCtx, checkCancel := context.WithTimeout(ctx, 10*time.Second)
	defer checkCancel()
	checkOut, checkErr := exec.CommandContext(checkCtx, binPath, "check", "-c", cfgPath).CombinedOutput()
	if checkErr != nil {
		err := fmt.Errorf("sing-box config check failed: %s", strings.TrimSpace(string(checkOut)))
		m.setError(err)
		return err
	}

	cmd := exec.Command(binPath, "run", "-c", cfgPath)
	// Start in its own process group so we only ever signal this child cleanly.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		m.setError(err)
		return fmt.Errorf("start sing-box: %w", err)
	}

	clash := NewClashClient(clashAddr, clashSecret)

	m.mu.Lock()
	m.cmd = cmd
	m.running = true
	m.stopping = false
	m.pid = cmd.Process.Pid
	m.binaryPath = binPath
	m.version = ver
	m.startedAt = time.Now()
	m.lastError = ""
	m.clashAddr = clashAddr
	m.clashSecret = clashSecret
	m.probeAddr = probeAddr
	m.probeSecret = probeSecret
	m.clashClient = clash
	m.meta = meta
	m.mu.Unlock()

	go m.pipeLogs(stdout)
	go m.pipeLogs(stderr)

	exitCh := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		exitCh <- waitErr
		m.handleExit(cmd, waitErr)
	}()

	readyCtx, readyCancel := context.WithTimeout(ctx, 8*time.Second)
	defer readyCancel()
	readyErrCh := make(chan error, 1)
	go func() {
		readyErrCh <- clash.WaitReady(readyCtx)
	}()

	select {
	case err := <-readyErrCh:
		if err != nil {
			_ = m.Stop()
			m.setError(err)
			return err
		}
		return nil
	case waitErr := <-exitCh:
		err := fmt.Errorf("sing-box exited during startup: %v (%s)", waitErr, m.tailLogLine())
		m.setError(err)
		return err
	}
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	if !m.running || m.cmd == nil || m.cmd.Process == nil {
		m.running = false
		m.pid = 0
		m.mu.Unlock()
		return nil
	}
	m.stopping = true
	cmd := m.cmd
	pid := cmd.Process.Pid
	m.mu.Unlock()

	_ = syscall.Kill(pid, syscall.SIGTERM)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.RLock()
		still := m.running && m.cmd == cmd
		m.mu.RUnlock()
		if !still {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}

	_ = syscall.Kill(pid, syscall.SIGKILL)
	// Give the wait goroutine a brief moment to clean up.
	time.Sleep(100 * time.Millisecond)
	m.mu.Lock()
	if m.cmd == cmd {
		m.running = false
		m.pid = 0
		m.cmd = nil
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) Reload(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	if err := m.Stop(); err != nil {
		return err
	}
	return m.Start(ctx, cfg, initialActive)
}

func (m *Manager) SelectOutbound(ctx context.Context, endpointID, nodeID string) error {
	m.mu.RLock()
	clash := m.clashClient
	running := m.running
	m.mu.RUnlock()
	if !running || clash == nil {
		return errors.New("sing-box is not running")
	}
	return clash.SelectOutbound(ctx, EndpointPoolTag(endpointID), NodeTag(nodeID))
}

func (m *Manager) ProbeEndpoint() (addr, secret string, ok bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.running || m.probeAddr == "" || m.probeSecret == "" {
		return "", "", false
	}
	return m.probeAddr, m.probeSecret, true
}

func (m *Manager) ClashClient() *ClashClient {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clashClient
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := Status{
		Running:    m.running,
		PID:        m.pid,
		BinaryPath: m.binaryPath,
		Version:    m.version,
		StartedAt:  m.startedAt,
		LastError:  m.lastError,
	}
	if m.meta != nil && len(m.meta.LoadedRuleSets) > 0 {
		st.LoadedRuleSets = append([]string(nil), m.meta.LoadedRuleSets...)
	}
	return st
}

func (m *Manager) Logs(limit int) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 || limit >= len(m.logs) {
		return append([]string(nil), m.logs...)
	}
	return append([]string(nil), m.logs[len(m.logs)-limit:]...)
}

func (m *Manager) handleExit(cmd *exec.Cmd, waitErr error) {
	m.mu.Lock()
	if m.cmd != cmd {
		m.mu.Unlock()
		return
	}
	wasStopping := m.stopping
	m.running = false
	m.pid = 0
	m.cmd = nil
	if !wasStopping && waitErr != nil {
		m.lastError = waitErr.Error()
	}
	cb := m.onExit
	m.mu.Unlock()

	if !wasStopping && cb != nil {
		cb(waitErr)
	}
}

func (m *Manager) setError(err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.lastError = err.Error()
	m.mu.Unlock()
}

func (m *Manager) pipeLogs(r io.Reader) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		m.mu.Lock()
		if len(m.logs) >= m.maxLogs {
			m.logs = m.logs[1:]
		}
		m.logs = append(m.logs, line)
		sink := m.logSink
		m.mu.Unlock()
		if sink != nil {
			_, _ = fmt.Fprintln(sink, "[sing-box]", line)
		}
	}
}

func (m *Manager) tailLogLine() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.logs) == 0 {
		return ""
	}
	return m.logs[len(m.logs)-1]
}

func allocLoopbackAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("allocate loopback port: %w", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".sb-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, bytes.NewReader(data)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
