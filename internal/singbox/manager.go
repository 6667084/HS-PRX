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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

type Status struct {
	Running          bool      `json:"running"`
	PID              int       `json:"pid,omitempty"`
	BinaryPath       string    `json:"binary_path,omitempty"`
	BinarySource     string    `json:"binary_source,omitempty"`
	Version          string    `json:"version,omitempty"`
	StartedAt        time.Time `json:"started_at,omitempty"`
	LastError        string    `json:"last_error,omitempty"`
	LoadedRuleSets   []string  `json:"loaded_rule_sets,omitempty"`
	RemoteDNSEnabled bool      `json:"remote_dns_enabled"`
	Generation       uint64    `json:"generation"`
}

type Manager struct {
	opMu sync.Mutex // Serializes Start / Stop / Reload completely.

	mu           sync.RWMutex
	paths        config.Paths
	cmd          *exec.Cmd
	waitDone     chan struct{}
	running      bool
	ready        bool
	generation   uint64
	pid          int
	binaryPath   string
	binarySource string
	version      string
	startedAt   time.Time
	lastError   string
	clashAddr   string
	clashSecret string
	probeAddr   string
	probeSecret string
	clashClient *ClashClient
	meta        *CompiledMeta
	logs        []string
	maxLogs     int
	stopping    bool
	logSink     io.Writer
	onExit      func(error)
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

func (m *Manager) pidFilePath() string {
	return filepath.Join(m.paths.RuntimeDir, "sing-box.pid")
}

func (m *Manager) runtimeConfigPath() string {
	return filepath.Join(m.paths.RuntimeDir, "sing-box.json")
}

// ResolveBinary returns the best available sing-box executable path.
func (m *Manager) ResolveBinary(override string) (string, error) {
	info, err := m.ResolveBinaryInfo(context.Background(), override)
	if err != nil {
		return "", err
	}
	return info.Path, nil
}

// ResolveBinaryInfo resolves the active sing-box executable using priority:
// 1. Explicit user override (core_binary_path)
// 2. Managed updated binary (BinDir/sing-box) vs installer-bundled binary — whichever has the higher valid version
// 3. System PATH fallback
func (m *Manager) ResolveBinaryInfo(ctx context.Context, override string) (BinaryInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s := strings.TrimSpace(override); s != "" {
		if info, err := os.Stat(s); err == nil && !info.IsDir() {
			ver, _ := cachedBinaryVersion(ctx, s)
			return BinaryInfo{Path: s, Source: SourceCustom, Version: ver}, nil
		}
		return BinaryInfo{}, fmt.Errorf("configured sing-box binary not found: %s", s)
	}

	managedPath := ""
	if m.paths.BinDir != "" {
		cand := filepath.Join(m.paths.BinDir, "sing-box")
		if isExecutableFile(cand) {
			managedPath = cand
		}
	}
	bundledPath := FindBundledBinary()

	switch {
	case managedPath != "" && bundledPath != "":
		managedVer, managedErr := cachedBinaryVersion(ctx, managedPath)
		bundledVer, bundledErr := cachedBinaryVersion(ctx, bundledPath)
		if managedErr != nil && bundledErr == nil {
			return BinaryInfo{Path: bundledPath, Source: SourceBundled, Version: bundledVer}, nil
		}
		if bundledErr != nil && managedErr == nil {
			return BinaryInfo{Path: managedPath, Source: SourceManaged, Version: managedVer}, nil
		}
		if managedErr == nil && bundledErr == nil && CompareVersions(bundledVer, managedVer) > 0 {
			return BinaryInfo{Path: bundledPath, Source: SourceBundled, Version: bundledVer}, nil
		}
		return BinaryInfo{Path: managedPath, Source: SourceManaged, Version: managedVer}, nil

	case managedPath != "":
		ver, _ := cachedBinaryVersion(ctx, managedPath)
		return BinaryInfo{Path: managedPath, Source: SourceManaged, Version: ver}, nil

	case bundledPath != "":
		ver, _ := cachedBinaryVersion(ctx, bundledPath)
		return BinaryInfo{Path: bundledPath, Source: SourceBundled, Version: ver}, nil
	}

	if p, err := exec.LookPath("sing-box"); err == nil {
		ver, _ := cachedBinaryVersion(ctx, p)
		return BinaryInfo{Path: p, Source: SourceSystem, Version: ver}, nil
	}
	return BinaryInfo{}, errors.New("sing-box binary not installed; run `hs-prx update core` or click Update Core")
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

// ValidateConfig compiles and checks cfg against sing-box without touching any running child.
func (m *Manager) ValidateConfig(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	if err := m.paths.Ensure(); err != nil {
		return err
	}
	_, _ = SeedBundledRules(m.paths.RulesDir)
	binInfo, err := m.ResolveBinaryInfo(ctx, cfg.Updates.CoreBinaryPath)
	if err != nil {
		return err
	}
	binPath := binInfo.Path
	clashAddr, probeAddr, err := allocTwoLoopbackAddrs()
	if err != nil {
		return err
	}
	compiled, _, err := Compile(CompileOptions{
		Config:        cfg,
		RulesDir:      m.paths.RulesDir,
		ClashAddr:     clashAddr,
		ClashSecret:   "check-secret",
		ProbeAddr:     probeAddr,
		ProbeSecret:   "check-probe",
		LogLevel:      "warn",
		InitialActive: initialActive,
	})
	if err != nil {
		return err
	}
	tmpCfg := filepath.Join(m.paths.RuntimeDir, "sing-box.check.json")
	if err := writeFileAtomic(tmpCfg, compiled, 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpCfg)

	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(checkCtx, binPath, "check", "-c", tmpCfg).CombinedOutput()
	if err != nil {
		return fmt.Errorf("sing-box config check failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *Manager) Start(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.startLocked(ctx, cfg, initialActive)
}

func (m *Manager) Stop() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.stopLocked()
}

// Reload validates the new config BEFORE stopping the currently running sing-box, so an invalid
// candidate never takes down a working gateway.
func (m *Manager) Reload(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if err := m.ValidateConfig(ctx, cfg, initialActive); err != nil {
		m.setError(err)
		return err
	}
	if err := m.stopLocked(); err != nil {
		return err
	}
	return m.startLocked(ctx, cfg, initialActive)
}

func (m *Manager) startLocked(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.mu.RLock()
	alreadyRunning := m.running
	m.mu.RUnlock()
	if alreadyRunning {
		return nil
	}

	if err := m.paths.Ensure(); err != nil {
		return err
	}
	_, _ = SeedBundledRules(m.paths.RulesDir)

	// Reap any verified orphaned sing-box child left over from a previous abrupt crash.
	m.reapStalePID()

	binInfo, err := m.ResolveBinaryInfo(ctx, cfg.Updates.CoreBinaryPath)
	if err != nil {
		m.setError(err)
		return err
	}
	binPath := binInfo.Path
	ver := binInfo.Version
	if ver == "" {
		ver, _ = QueryBinaryVersion(ctx, binPath)
	}

	clashAddr, probeAddr, err := allocTwoLoopbackAddrs()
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

	cfgPath := m.runtimeConfigPath()
	if err := writeFileAtomic(cfgPath, compiled, 0o600); err != nil {
		m.setError(err)
		return err
	}

	checkCtx, checkCancel := context.WithTimeout(ctx, 10*time.Second)
	defer checkCancel()
	checkOut, checkErr := exec.CommandContext(checkCtx, binPath, "check", "-c", cfgPath).CombinedOutput()
	if checkErr != nil {
		err := fmt.Errorf("sing-box config check failed: %s", strings.TrimSpace(string(checkOut)))
		m.setError(err)
		return err
	}

	cmd := exec.Command(binPath, "run", "-c", cfgPath)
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
	waitDone := make(chan struct{})

	m.mu.Lock()
	m.generation++
	gen := m.generation
	m.cmd = cmd
	m.waitDone = waitDone
	m.running = true
	m.ready = false
	m.stopping = false
	m.pid = cmd.Process.Pid
	m.binaryPath = binPath
	m.binarySource = binInfo.Source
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

	_ = writeFileAtomic(m.pidFilePath(), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() { defer pipeWG.Done(); m.pipeLogs(stdout, gen) }()
	go func() { defer pipeWG.Done(); m.pipeLogs(stderr, gen) }()

	exitCh := make(chan error, 1)
	go func() {
		pipeWG.Wait()
		waitErr := cmd.Wait()
		m.handleExit(cmd, gen, waitErr)
		close(waitDone)
		exitCh <- waitErr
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
			_ = m.stopLocked()
			m.setError(err)
			return err
		}
		m.mu.Lock()
		if m.cmd == cmd {
			m.ready = true
		}
		m.mu.Unlock()
		return nil
	case waitErr := <-exitCh:
		err := fmt.Errorf("sing-box exited during startup: %v (%s)", waitErr, m.tailLogLine())
		m.setError(err)
		return err
	}
}

func (m *Manager) stopLocked() error {
	m.mu.Lock()
	if m.cmd == nil || m.cmd.Process == nil {
		m.running = false
		m.ready = false
		m.pid = 0
		m.mu.Unlock()
		_ = os.Remove(m.pidFilePath())
		return nil
	}
	m.stopping = true
	m.ready = false
	cmd := m.cmd
	pid := cmd.Process.Pid
	waitDone := m.waitDone
	m.mu.Unlock()

	// Signal the dedicated child process group first, then PID fallback.
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}

	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(4 * time.Second):
			if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			select {
			case <-waitDone:
			case <-time.After(2 * time.Second):
			}
		}
	}

	m.mu.Lock()
	if m.cmd == cmd {
		m.running = false
		m.ready = false
		m.pid = 0
		m.cmd = nil
		m.waitDone = nil
	}
	m.mu.Unlock()
	_ = os.Remove(m.pidFilePath())
	return nil
}

// reapStalePID checks runtime/sing-box.pid and terminates ONLY a verified orphaned sing-box
// process whose command line explicitly references this instance's runtime/sing-box.json.
func (m *Manager) reapStalePID() {
	raw, err := os.ReadFile(m.pidFilePath())
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		_ = os.Remove(m.pidFilePath())
		return
	}
	// Verify exact process command line before touching it.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		_ = os.Remove(m.pidFilePath())
		return
	}
	cmdline := strings.TrimSpace(string(out))
	if strings.Contains(cmdline, "sing-box") && strings.Contains(cmdline, m.runtimeConfigPath()) {
		if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if syscall.Kill(pid, 0) != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if syscall.Kill(pid, 0) == nil {
			if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
	_ = os.Remove(m.pidFilePath())
}

func (m *Manager) SelectOutbound(ctx context.Context, endpointID, nodeID string) error {
	m.mu.RLock()
	clash := m.clashClient
	ready := m.running && m.ready
	m.mu.RUnlock()
	if !ready || clash == nil {
		return errors.New("sing-box is not running")
	}
	return clash.SelectOutbound(ctx, EndpointPoolTag(endpointID), NodeTag(nodeID))
}

func (m *Manager) ProbeEndpoint() (addr, secret string, generation uint64, ok bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.running || !m.ready || m.probeAddr == "" || m.probeSecret == "" {
		return "", "", 0, false
	}
	return m.probeAddr, m.probeSecret, m.generation, true
}

func (m *Manager) Generation() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.generation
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
		Running:      m.running && m.ready,
		PID:          m.pid,
		BinaryPath:   m.binaryPath,
		BinarySource: m.binarySource,
		Version:      m.version,
		StartedAt:    m.startedAt,
		LastError:    m.lastError,
		Generation:   m.generation,
	}
	if m.meta != nil {
		st.RemoteDNSEnabled = m.meta.RemoteDNSEnabled
		if len(m.meta.LoadedRuleSets) > 0 {
			st.LoadedRuleSets = append([]string(nil), m.meta.LoadedRuleSets...)
		}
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

func (m *Manager) handleExit(cmd *exec.Cmd, gen uint64, waitErr error) {
	m.mu.Lock()
	if m.cmd != cmd || m.generation != gen {
		m.mu.Unlock()
		return
	}
	wasStopping := m.stopping
	wasReady := m.ready
	m.running = false
	m.ready = false
	m.pid = 0
	m.cmd = nil
	if !wasStopping && waitErr != nil {
		m.lastError = waitErr.Error()
	}
	cb := m.onExit
	m.mu.Unlock()

	_ = os.Remove(m.pidFilePath())

	// Only notify unexpected exit if startup actually finished WaitReady and stop wasn't requested.
	if !wasStopping && wasReady && cb != nil {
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

func (m *Manager) pipeLogs(r io.Reader, gen uint64) {
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			clean := strings.TrimRight(line, "\r\n")
			if len(clean) > 4096 {
				clean = clean[:4096] + "..."
			}
			m.mu.Lock()
			if m.generation == gen {
				if len(m.logs) >= m.maxLogs {
					m.logs = m.logs[1:]
				}
				m.logs = append(m.logs, clean)
			}
			sink := m.logSink
			m.mu.Unlock()
			if sink != nil {
				_, _ = fmt.Fprintln(sink, "[sing-box]", clean)
			}
		}
		if err != nil {
			return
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

// allocTwoLoopbackAddrs holds both ephemeral listeners open simultaneously before closing so
// clashAddr and probeAddr can never receive the same port.
func allocTwoLoopbackAddrs() (string, string, error) {
	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", fmt.Errorf("allocate clash port: %w", err)
	}
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = ln1.Close()
		return "", "", fmt.Errorf("allocate probe port: %w", err)
	}
	a1 := ln1.Addr().String()
	a2 := ln2.Addr().String()
	_ = ln1.Close()
	_ = ln2.Close()
	return a1, a2, nil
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
