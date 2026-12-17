package singbox

import (
	"bufio"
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
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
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
	TUNActive        bool      `json:"tun_active"`
	TUNEndpointID    string    `json:"tun_endpoint_id,omitempty"`
	Generation       uint64    `json:"generation"`
}

type Manager struct {
	opMu sync.Mutex // Serializes Start / Stop / Reload completely.

	mu                sync.RWMutex
	paths             config.Paths
	strictSystemTrust bool
	proc              *coreProcess
	waitDone          chan struct{}
	running           bool
	ready             bool
	generation        uint64
	pid               int
	binaryPath        string
	binarySource      string
	version           string
	startedAt         time.Time
	lastError         string
	clashAddr         string
	clashSecret       string
	probeAddr         string
	probeSecret       string
	clashClient       *ClashClient
	meta              *CompiledMeta
	logs              []string
	maxLogs           int
	stopping          bool
	logSink           io.Writer
	onExit            func(error)
}

func NewManager(paths config.Paths) *Manager {
	return &Manager{
		paths:   paths,
		maxLogs: 300,
	}
}

// SetStrictSystemTrust enforces system-service binary trust rules: disables PATH lookup and
// HS_PRX_BUNDLED_DIR overrides, and rejects custom core_binary_path located in user-writable dirs.
func (m *Manager) SetStrictSystemTrust(strict bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.strictSystemTrust = strict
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

// Runtime file names. The pre-1.11 names are only read to clean up after an upgrade.
const (
	runtimeConfigName       = "core.json"
	pidFileName             = "core.pid"
	checkConfigName         = "core.check.json"
	legacyRuntimeConfigName = "sing-box.json"
	legacyPIDFileName       = "sing-box.pid"
	legacyCheckConfigName   = "sing-box.check.json"
)

func (m *Manager) pidFilePath() string {
	return filepath.Join(m.paths.RuntimeDir, pidFileName)
}

func (m *Manager) runtimeConfigPath() string {
	return filepath.Join(m.paths.RuntimeDir, runtimeConfigName)
}

// coreCommand builds an exec.Cmd for the core whose argv[0] is always "hs-prx-core", so process
// listings never show the upstream name even for custom or PATH-provided binaries.
func coreCommand(ctx context.Context, binPath string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if ctx != nil {
		cmd = exec.CommandContext(ctx, binPath, args...)
	} else {
		cmd = exec.Command(binPath, args...)
	}
	cmd.Args[0] = CoreBinaryName
	configureShortCommand(cmd)
	return cmd
}

// ResolveBinary returns the best available core executable path.
func (m *Manager) ResolveBinary(override string) (string, error) {
	info, err := m.ResolveBinaryInfo(context.Background(), override)
	if err != nil {
		return "", err
	}
	return info.Path, nil
}

// ResolveBinaryInfo resolves the active core executable using priority:
//  1. Explicit user override (core_binary_path), used as-is
//  2. Managed updated binary (BinDir/hs-prx-core) vs installer-bundled hs-prx-core — whichever has
//     the higher valid version (legacy "sing-box" files are renamed / copied first, never executed)
//  3. System PATH fallback (hs-prx-core, then sing-box) reported as source "system"
func (m *Manager) ResolveBinaryInfo(ctx context.Context, override string) (BinaryInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.RLock()
	strictSystem := m.strictSystemTrust
	m.mu.RUnlock()

	if s := strings.TrimSpace(override); s != "" {
		if strictSystem {
			writable, werr := fileutil.IsDirWritableByNonAdmins(filepath.Dir(s))
			if werr != nil || writable {
				return BinaryInfo{}, fmt.Errorf("系统服务模式拒绝使用普通用户可写目录中的自定义内核：%s", s)
			}
		}
		if info, err := os.Stat(s); err == nil && !info.IsDir() {
			ver, _ := cachedBinaryVersion(ctx, s)
			return BinaryInfo{Path: s, Source: SourceCustom, Version: ver}, nil
		}
		return BinaryInfo{}, fmt.Errorf("configured core binary not found: %s", s)
	}

	m.adoptLegacyCores(ctx)

	sel := LoadCoreSelection(m.paths.RuntimeDir)
	managedPath := m.findManagedBinary(sel)
	bundledPath := findBundledBinaryStrict(strictSystem)

	switch {
	case managedPath != "" && bundledPath != "":
		managedVer, managedErr := cachedBinaryVersion(ctx, managedPath)
		bundledVer, bundledErr := cachedBinaryVersion(ctx, bundledPath)
		if managedErr == nil && sel.IsVersionQuarantined(managedVer) {
			return BinaryInfo{Path: bundledPath, Source: SourceBundled, Version: bundledVer}, nil
		}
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

	if strictSystem {
		return BinaryInfo{}, errors.New("系统服务模式未找到受信任的代理内核（已禁用 PATH 搜索），请修复安装目录中的 hs-prx-core")
	}

	// Lowest priority: a core from PATH (development builds, environments without a bundled core).
	for _, name := range []string{CoreBinaryFilename(), LegacyCoreBinaryFilename()} {
		if p, err := exec.LookPath(name); err == nil {
			ver, _ := cachedBinaryVersion(ctx, p)
			return BinaryInfo{Path: p, Source: SourceSystem, Version: ver}, nil
		}
	}
	return BinaryInfo{}, errors.New("未找到代理内核（hs-prx-core），请在设置页点击「立即更新」或执行 hs-prx update core")
}

// findManagedBinary locates the active managed core binary, checking versioned directories
// referenced by core-selection.json (active -> verified -> rollback) before falling back
// to the flat BinDir/hs-prx-core[.exe] layout for backward compatibility.
func (m *Manager) findManagedBinary(sel CoreSelection) string {
	if m.paths.BinDir == "" {
		return ""
	}
	for _, ver := range []string{sel.ActiveVersion, sel.VerifiedVersion, sel.RollbackVersion} {
		ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
		if ver == "" || sel.IsVersionQuarantined(ver) {
			continue
		}
		cand := ManagedVersionedBinaryPath(m.paths.BinDir, ver)
		if isExecutableFile(cand) {
			return cand
		}
	}
	flat := filepath.Join(m.paths.BinDir, CoreBinaryFilename())
	if isExecutableFile(flat) {
		return flat
	}
	return ""
}

func QueryBinaryVersion(ctx context.Context, binPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := coreCommand(ctx, binPath, "version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("core version query failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "sing-box version ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "sing-box version ")), nil
		}
	}
	return strings.TrimSpace(strings.Split(string(out), "\n")[0]), nil
}

// PreparedConfig holds a compiled and pre-checked runtime sing-box configuration so Reload can
// execute hs-prx-core check exactly ONCE (before stopping the live core) and start the verified
// artifact directly without repeating checks during the downtime window.
type PreparedConfig struct {
	compiled    []byte
	meta        *CompiledMeta
	binInfo     BinaryInfo
	version     string
	clashAddr   string
	clashSecret string
	probeAddr   string
	probeSecret string
}

// PrepareConfig compiles cfg and validates it once via `hs-prx-core check` without touching any running child.
func (m *Manager) PrepareConfig(ctx context.Context, cfg config.Config, initialActive map[string]string) (*PreparedConfig, error) {
	if err := m.paths.Ensure(); err != nil {
		return nil, err
	}
	_, _ = SeedBundledRules(m.paths.RulesDir)
	binInfo, err := m.ResolveBinaryInfo(ctx, cfg.Updates.CoreBinaryPath)
	if err != nil {
		return nil, err
	}
	ver := binInfo.Version
	if ver == "" {
		ver, _ = QueryBinaryVersion(ctx, binInfo.Path)
	}
	clashAddr, probeAddr, err := allocTwoLoopbackAddrs()
	if err != nil {
		return nil, err
	}
	clashSecret := config.RandomSecret(16)
	probeSecret := config.RandomSecret(16)

	var selfPaths []string
	if cfg.TUN.Enabled {
		selfPaths = currentSelfProcessPaths()
	}
	compiled, meta, err := Compile(CompileOptions{
		Config:           cfg,
		RulesDir:         m.paths.RulesDir,
		ClashAddr:        clashAddr,
		ClashSecret:      clashSecret,
		ProbeAddr:        probeAddr,
		ProbeSecret:      probeSecret,
		LogLevel:         "warn",
		InitialActive:    initialActive,
		SelfProcessPaths: selfPaths,
	})
	if err != nil {
		return nil, err
	}
	tmpCfg := filepath.Join(m.paths.RuntimeDir, checkConfigName)
	if err := writeFileAtomic(tmpCfg, compiled, 0o600); err != nil {
		return nil, err
	}
	defer os.Remove(tmpCfg)

	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := coreCommand(checkCtx, binInfo.Path, "check", "-c", tmpCfg).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("sing-box config check failed: %s", strings.TrimSpace(string(out)))
	}
	return &PreparedConfig{
		compiled:    compiled,
		meta:        meta,
		binInfo:     binInfo,
		version:     ver,
		clashAddr:   clashAddr,
		clashSecret: clashSecret,
		probeAddr:   probeAddr,
		probeSecret: probeSecret,
	}, nil
}

// ValidateConfig compiles and checks cfg against sing-box without touching any running child.
func (m *Manager) ValidateConfig(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	_, err := m.PrepareConfig(ctx, cfg, initialActive)
	return err
}

func (m *Manager) Start(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.startLocked(ctx, cfg, initialActive, nil)
}

func (m *Manager) Stop() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.stopLocked()
}

// Reload validates the new config ONCE BEFORE stopping the currently running sing-box, then swaps
// directly to the verified config without repeating sing-box check during the blackout window.
func (m *Manager) Reload(ctx context.Context, cfg config.Config, initialActive map[string]string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	prep, err := m.PrepareConfig(ctx, cfg, initialActive)
	if err != nil {
		m.setError(err)
		return err
	}
	if err := m.stopLocked(); err != nil {
		return err
	}
	return m.startLocked(ctx, cfg, initialActive, prep)
}

// ReloadPrepared swaps directly to an already-prepared and pre-checked configuration without
// running another sing-box check.
func (m *Manager) ReloadPrepared(ctx context.Context, cfg config.Config, initialActive map[string]string, prep *PreparedConfig) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if prep == nil {
		var err error
		prep, err = m.PrepareConfig(ctx, cfg, initialActive)
		if err != nil {
			m.setError(err)
			return err
		}
	}
	if err := m.stopLocked(); err != nil {
		return err
	}
	return m.startLocked(ctx, cfg, initialActive, prep)
}

func (m *Manager) startLocked(ctx context.Context, cfg config.Config, initialActive map[string]string, prep *PreparedConfig) error {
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

	// Reap any verified orphaned core child left over from a previous abrupt crash (including one
	// started by a pre-1.11 version under the old runtime file names).
	m.reapStalePID()

	var (
		binInfo     BinaryInfo
		ver         string
		clashAddr   string
		clashSecret string
		probeAddr   string
		probeSecret string
		compiled    []byte
		meta        *CompiledMeta
	)

	if prep != nil {
		binInfo = prep.binInfo
		ver = prep.version
		clashAddr = prep.clashAddr
		clashSecret = prep.clashSecret
		probeAddr = prep.probeAddr
		probeSecret = prep.probeSecret
		compiled = prep.compiled
		meta = prep.meta
	} else {
		var err error
		prep, err = m.PrepareConfig(ctx, cfg, initialActive)
		if err != nil {
			m.setError(err)
			return err
		}
		binInfo = prep.binInfo
		ver = prep.version
		clashAddr = prep.clashAddr
		clashSecret = prep.clashSecret
		probeAddr = prep.probeAddr
		probeSecret = prep.probeSecret
		compiled = prep.compiled
		meta = prep.meta
	}
	binPath := binInfo.Path

	cfgPath := m.runtimeConfigPath()
	if err := writeFileAtomic(cfgPath, compiled, 0o600); err != nil {
		m.setError(err)
		return err
	}

	// Command line: hs-prx-core run -c <DataDir>/runtime/core.json
	proc, stdout, stderr, err := startCoreProcess(binPath, "run", "-c", cfgPath)
	if err != nil {
		m.setError(err)
		return fmt.Errorf("start sing-box: %w", err)
	}

	clash := NewClashClient(clashAddr, clashSecret)
	waitDone := make(chan struct{})

	m.mu.Lock()
	m.generation++
	gen := m.generation
	m.proc = proc
	m.waitDone = waitDone
	m.running = true
	m.ready = false
	m.stopping = false
	m.pid = proc.PID()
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

	_ = writeFileAtomic(m.pidFilePath(), []byte(strconv.Itoa(proc.PID())+"\n"), 0o600)

	pipeDone := make(chan struct{})
	go func() {
		var pipeWG sync.WaitGroup
		pipeWG.Add(2)
		go func() { defer pipeWG.Done(); m.pipeLogs(stdout, gen); _ = stdout.Close() }()
		go func() { defer pipeWG.Done(); m.pipeLogs(stderr, gen); _ = stderr.Close() }()
		pipeWG.Wait()
		close(pipeDone)
	}()

	exitCh := make(chan error, 1)
	go func() {
		waitErr := proc.Wait()
		// Drain remaining log lines with a bounded timeout so an inherited pipe handle can never stall shutdown.
		select {
		case <-pipeDone:
		case <-time.After(1 * time.Second):
			_ = stdout.Close()
			_ = stderr.Close()
		}
		proc.Close()
		m.handleExit(proc, gen, waitErr)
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
		if m.proc == proc {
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
	if m.proc == nil {
		m.running = false
		m.ready = false
		m.pid = 0
		m.mu.Unlock()
		_ = os.Remove(m.pidFilePath())
		return nil
	}
	m.stopping = true
	m.ready = false
	proc := m.proc
	waitDone := m.waitDone
	m.mu.Unlock()

	proc.TerminateGraceful()

	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(4 * time.Second):
			proc.TerminateForce()
			select {
			case <-waitDone:
			case <-time.After(2 * time.Second):
			}
		}
	}

	m.mu.Lock()
	if m.proc == proc {
		m.running = false
		m.ready = false
		m.pid = 0
		m.proc = nil
		m.waitDone = nil
	}
	m.mu.Unlock()
	_ = os.Remove(m.pidFilePath())
	return nil
}

// reapStalePID terminates ONLY a verified orphaned core process recorded in runtime/core.pid (or
// the pre-1.11 runtime/sing-box.pid) whose command line explicitly runs THIS instance's runtime
// config ("run -c <RuntimeDir>/core.json", resp. sing-box.json). Processes are never matched by
// name. Afterwards the legacy runtime files are removed for good.
func (m *Manager) reapStalePID() {
	rt := m.paths.RuntimeDir
	reapPIDFile(m.pidFilePath(), m.runtimeConfigPath())
	reapPIDFile(filepath.Join(rt, legacyPIDFileName), filepath.Join(rt, legacyRuntimeConfigName))
	_ = os.Remove(filepath.Join(rt, legacyRuntimeConfigName))
	_ = os.Remove(filepath.Join(rt, legacyCheckConfigName))
}

// cmdlineRunsConfig reports whether a process command line is "<core> run -c <cfgPath>".
func cmdlineRunsConfig(cmdline, cfgPath string) bool {
	if cfgPath == "" {
		return false
	}
	needle := " run -c " + cfgPath
	idx := strings.Index(cmdline, needle)
	if idx < 0 {
		return false
	}
	rest := cmdline[idx+len(needle):]
	return rest == "" || rest[0] == ' '
}

func (m *Manager) SelectOutbound(ctx context.Context, endpointID, nodeID string) error {
	m.mu.RLock()
	clash := m.clashClient
	ready := m.running && m.ready
	m.mu.RUnlock()
	if !ready || clash == nil {
		return errors.New("代理内核未运行")
	}
	return clash.SelectOutbound(ctx, EndpointPoolTag(endpointID), NodeTag(nodeID))
}

// GetSelectedNode queries the live sing-box selector for endpointID and returns the active node ID.
func (m *Manager) GetSelectedNode(ctx context.Context, endpointID string) (string, error) {
	m.mu.RLock()
	clash := m.clashClient
	ready := m.running && m.ready
	m.mu.RUnlock()
	if !ready || clash == nil {
		return "", errors.New("代理内核未运行")
	}
	info, err := clash.GetProxy(ctx, EndpointPoolTag(endpointID))
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(info.Now), "node-"), nil
}

// FlushDNSCache clears sing-box's live DNS cache without restarting the core.
func (m *Manager) FlushDNSCache(ctx context.Context) error {
	m.mu.RLock()
	clash := m.clashClient
	ready := m.running && m.ready
	m.mu.RUnlock()
	if !ready || clash == nil {
		return errors.New("代理内核未运行")
	}
	return clash.FlushDNSCache(ctx)
}

// QueryDNS queries sing-box's live DNS router via Clash API GET /dns/query.
func (m *Manager) QueryDNS(ctx context.Context, name, qtype string) (DNSQueryResult, error) {
	m.mu.RLock()
	clash := m.clashClient
	ready := m.running && m.ready
	m.mu.RUnlock()
	if !ready || clash == nil {
		return DNSQueryResult{}, errors.New("代理内核未运行")
	}
	return clash.QueryDNS(ctx, name, qtype)
}

// RemoteDNSActive reports whether the currently compiled running core actively routes traffic to dns-remote.
func (m *Manager) RemoteDNSActive() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running && m.ready && m.meta != nil && m.meta.RemoteDNSActive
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
		st.TUNActive = m.meta.TUNActive
		st.TUNEndpointID = m.meta.TUNEndpointID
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

func (m *Manager) handleExit(proc *coreProcess, gen uint64, waitErr error) {
	m.mu.Lock()
	if m.proc != proc || m.generation != gen {
		m.mu.Unlock()
		return
	}
	wasStopping := m.stopping
	wasReady := m.ready
	m.running = false
	m.ready = false
	m.pid = 0
	m.proc = nil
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
// clashAddr and probeAddr can never receive the same port. Retries briefly on transient bind races.
func allocTwoLoopbackAddrs() (string, string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		ln1, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			lastErr = fmt.Errorf("allocate clash port: %w", err)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		ln2, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			_ = ln1.Close()
			lastErr = fmt.Errorf("allocate probe port: %w", err)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		a1 := ln1.Addr().String()
		a2 := ln2.Addr().String()
		_ = ln1.Close()
		_ = ln2.Close()
		return a1, a2, nil
	}
	return "", "", lastErr
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fileutil.WriteFileAtomic(path, data, perm)
}

func currentSelfProcessPaths() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	exe = strings.TrimSpace(exe)
	if exe == "" {
		return nil
	}
	out := []string{exe}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		resolved = strings.TrimSpace(resolved)
		if resolved != "" && resolved != exe {
			out = append(out, resolved)
		}
	}
	return out
}
