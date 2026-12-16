package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/singbox"
)

type RuleSource struct {
	Filename string
	URL      string
}

var DefaultRuleSources = []RuleSource{
	{
		Filename: "geosite-private.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-private.srs",
	},
	{
		Filename: "geosite-google.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-google.srs",
	},
	{
		Filename: "geosite-cn.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs",
	},
	{
		Filename: "geosite-tld-cn.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-tld-cn.srs",
	},
	{
		Filename: "geosite-apple@cn.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-apple@cn.srs",
	},
	{
		Filename: "geosite-geolocation-!cn.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-geolocation-!cn.srs",
	},
	{
		Filename: "geosite-category-ads-all.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ads-all.srs",
	},
	{
		Filename: "geoip-cn.srs",
		URL:      "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs",
	},
}

type State struct {
	AppVersion    string    `json:"app_version,omitempty"`
	AppLatest     string    `json:"app_latest,omitempty"`
	AppHasUpdate  bool      `json:"app_has_update"`
	AppReleaseURL string    `json:"app_release_url,omitempty"`
	AppCheckedAt  time.Time `json:"app_checked_at,omitempty"`
	AppUpdatedAt  time.Time `json:"app_updated_at,omitempty"`
	AppError      string    `json:"app_error,omitempty"`
	AppUpdating   bool      `json:"app_updating"`
	// AppUpdateMode / AppUpdateHint describe how this installation is upgraded:
	// "self" (in-app upgrade), "package" (deb/rpm, run `sudo hs-prx update app` in a terminal) or
	// "container" (replace the image). The hint is empty for "self". Filled in by State().
	AppUpdateMode  string            `json:"app_update_mode"`
	AppUpdateHint  string            `json:"app_update_hint"`
	CoreVersion    string            `json:"core_version,omitempty"`
	CoreSource     string            `json:"core_source,omitempty"`
	CoreLatest     string            `json:"core_latest,omitempty"`
	CoreCheckedAt  time.Time         `json:"core_checked_at,omitempty"`
	CoreUpdatedAt  time.Time         `json:"core_updated_at,omitempty"`
	CoreError      string            `json:"core_error,omitempty"`
	CoreUpdating   bool              `json:"core_updating"`
	RulesCheckedAt time.Time         `json:"rules_checked_at,omitempty"`
	RulesUpdatedAt time.Time         `json:"rules_updated_at,omitempty"`
	RulesError     string            `json:"rules_error,omitempty"`
	RulesUpdating  bool              `json:"rules_updating"`
	RulesHashes    map[string]string `json:"rules_hashes,omitempty"`
	RulesInstalled []string          `json:"rules_installed,omitempty"`
	RulesTotal     int               `json:"rules_total,omitempty"`
}

func (s State) deepCopy() State {
	cp := s
	cp.RulesHashes = make(map[string]string, len(s.RulesHashes))
	for k, v := range s.RulesHashes {
		cp.RulesHashes[k] = v
	}
	cp.RulesInstalled = append([]string(nil), s.RulesInstalled...)
	return cp
}

type CoreResult struct {
	Updated bool   `json:"updated"`
	Version string `json:"version"`
	Path    string `json:"path"`
}

type RulesResult struct {
	Updated bool     `json:"updated"`
	Files   []string `json:"files"`
	Changed []string `json:"changed,omitempty"`
}

type Manager struct {
	mu                       sync.RWMutex
	saveMu                   sync.Mutex
	paths                    config.Paths
	state                    State
	httpClient               *http.Client
	getConfig                func() config.Config
	proxyProvider            func() (*url.URL, bool)
	onCoreUpdated            func(version string)
	onCoreApply              func(version string) error
	onRulesUpdated           func(changed []string)
	onBatchUpdated           func(coreVer string, changedRules []string)
	onAppUpdateFound         func(latest, releaseURL string)
	ruleSources              []RuleSource
	releaseAPIURL            string
	appReleaseAPIURL         string
	appCurrentVersion        string
	appBuildMode             string
	appInstallTargetOverride string
	installKind              InstallKind
	installKindPinned        bool // set by SetInstallKind: never re-detected
	lastCoreFail             time.Time
	lastRulesFail            time.Time
	lastAppFail              time.Time
	lastNotifiedAppVer       string
	proxyTriggerDelay        time.Duration

	proxyTriggerBusy    atomic.Bool
	installKindRedetect atomic.Bool
	schedMu             sync.Mutex
	schedCancel         context.CancelFunc
	coreOpMu            sync.Mutex
	rulesOpMu           sync.Mutex
	appOpMu             sync.Mutex
}

func NewManager(paths config.Paths, getConfig func() config.Config) *Manager {
	m := &Manager{
		paths:             paths,
		getConfig:         getConfig,
		httpClient:        &http.Client{Timeout: 180 * time.Second},
		ruleSources:       DefaultRuleSources,
		releaseAPIURL:     "https://api.github.com/repos/SagerNet/sing-box/releases/latest",
		appReleaseAPIURL:  "https://api.github.com/repos/6667084/HS-PRX/releases/latest",
		proxyTriggerDelay: 1200 * time.Millisecond,
		state: State{
			RulesHashes: map[string]string{},
		},
		installKind: DetectInstallKind(),
	}
	m.loadState()
	m.refreshLocalInventory()
	return m
}

func (m *Manager) SetCallbacks(onCore func(string), onRules func([]string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onCoreUpdated = onCore
	m.onRulesUpdated = onRules
}

// SetCoreApplyCallback registers a fallible apply hook (e.g. engine reload with verification).
// When set, UpdateCore only commits the new versioned core after fn returns nil; on error it
// quarantines the broken version and rolls back core-selection.json automatically.
func (m *Manager) SetCoreApplyCallback(fn func(version string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onCoreApply = fn
}

// SetProxyProvider registers a dynamic callback returning a healthy local proxy URL
// (typically sing-box's internal authenticated loopback proxy via an online AnyTLS node).
func (m *Manager) SetProxyProvider(fn func() (*url.URL, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxyProvider = fn
}

func (m *Manager) activeProxyURL() (*url.URL, bool) {
	m.mu.RLock()
	fn := m.proxyProvider
	m.mu.RUnlock()
	if fn == nil {
		return nil, false
	}
	u, ok := fn()
	if !ok || u == nil || u.Host == "" {
		return nil, false
	}
	return u, true
}

// SetEndpoints overrides upstream URLs (used in automated tests).
func (m *Manager) SetEndpoints(releaseAPIURL string, ruleSources []RuleSource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if releaseAPIURL != "" {
		m.releaseAPIURL = releaseAPIURL
	}
	if ruleSources != nil {
		m.ruleSources = append([]RuleSource(nil), ruleSources...)
	}
}

func (m *Manager) State() State {
	m.refreshRulesInventoryFast()
	m.mu.RLock()
	cp := m.state.deepCopy()
	m.mu.RUnlock()
	kind := m.InstallKind()
	cp.AppUpdateMode = kind.UpdateMode()
	cp.AppUpdateHint = kind.UpdateHint()
	return cp
}

// InstallKind reports how this HS-PRX installation was set up (self / deb / rpm / container).
// While the kind is InstallPackageUnverified (ownership query failed) detection is retried in the
// background, so a transient dpkg/rpm database failure does not disable upgrades until restart.
func (m *Manager) InstallKind() InstallKind {
	m.mu.RLock()
	k, pinned := m.installKind, m.installKindPinned
	m.mu.RUnlock()
	if k == InstallPackageUnverified && !pinned {
		m.redetectInstallKind()
	}
	return k
}

// redetectInstallKind re-runs detection off the caller's goroutine (DetectInstallKind throttles
// the actual queries); the result applies to later calls.
func (m *Manager) redetectInstallKind() {
	if !m.installKindRedetect.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.installKindRedetect.Store(false)
		k := DetectInstallKind()
		m.mu.Lock()
		if !m.installKindPinned {
			m.installKind = k
		}
		m.mu.Unlock()
	}()
}

// SetInstallKind overrides the detected installation kind (tests).
func (m *Manager) SetInstallKind(k InstallKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.installKind = k
	m.installKindPinned = true
}

func (m *Manager) StartScheduler(ctx context.Context) {
	m.schedMu.Lock()
	if m.schedCancel != nil {
		m.schedCancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.schedCancel = cancel
	m.schedMu.Unlock()

	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()

		select {
		case <-runCtx.Done():
			return
		case <-time.After(15 * time.Second):
			m.runDueUpdates(runCtx, false)
		}

		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				m.runDueUpdates(runCtx, false)
			}
		}
	}()
}

// NotifyProxyReady clears prior offline/direct-connect failure backoff and asynchronously
// triggers due core & rules update checks through the newly online proxy path.
func (m *Manager) NotifyProxyReady(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.lastCoreFail = time.Time{}
	m.lastRulesFail = time.Time{}
	m.lastAppFail = time.Time{}
	delay := m.proxyTriggerDelay
	m.mu.Unlock()

	if !m.proxyTriggerBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.proxyTriggerBusy.Store(false)
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		m.runDueUpdates(ctx, true)
	}()
}

func (m *Manager) StopScheduler() {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	if m.schedCancel != nil {
		m.schedCancel()
		m.schedCancel = nil
	}
}

func (m *Manager) SetBatchCallback(fn func(coreVer string, changedRules []string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onBatchUpdated = fn
}

func (m *Manager) runDueUpdates(ctx context.Context, proxyReady bool) {
	if m.getConfig == nil {
		return
	}
	cfg := m.getConfig()
	st := m.State()

	_, hasProxy := m.activeProxyURL()
	onlineViaProxy := proxyReady || hasProxy
	hasMirror := strings.TrimSpace(cfg.Updates.GitHubMirror) != ""

	m.mu.RLock()
	ruleCount := len(m.ruleSources)
	lastCoreFail := m.lastCoreFail
	lastRulesFail := m.lastRulesFail
	lastAppFail := m.lastAppFail
	hasAppVer := m.appCurrentVersion != ""
	hasBatchCB := m.onBatchUpdated != nil
	m.mu.RUnlock()

	// When bundled core & all rule-sets are already installed and no proxy node is online yet
	// (and no mirror is configured), wait quietly for the user to connect a node instead of
	// hitting blocked direct GitHub connections and polluting UI status with offline errors.
	hasCore := st.CoreVersion != ""
	hasAllRules := len(st.RulesInstalled) >= ruleCount
	if !onlineViaProxy && !hasMirror && hasCore && hasAllRules {
		return
	}

	const failRetryBackoff = 30 * time.Minute

	if hasAppVer && time.Since(lastAppFail) >= failRetryBackoff {
		if st.AppCheckedAt.IsZero() || time.Since(st.AppCheckedAt) >= 24*time.Hour {
			_, _ = m.CheckAppUpdate(ctx)
		}
	}

	// Re-read fresh config before each slow step so disabling auto-update mid-cycle takes effect immediately,
	// and coalesce same-cycle rules + core updates into a single core reload when a batch callback is registered.
	var changedRules []string
	var updatedCoreVer string

	cfg = m.getConfig()
	if cfg.Updates.RulesAutoUpdate && time.Since(lastRulesFail) >= failRetryBackoff {
		interval := time.Duration(cfg.Updates.RulesIntervalHours) * time.Hour
		if len(st.RulesInstalled) < ruleCount || time.Since(st.RulesCheckedAt) >= interval {
			if res, err := m.updateRulesInternal(ctx, !hasBatchCB); err == nil && res.Updated {
				changedRules = res.Changed
			}
		}
	}

	cfg = m.getConfig()
	if cfg.Updates.CoreAutoUpdate && time.Since(lastCoreFail) >= failRetryBackoff {
		interval := time.Duration(cfg.Updates.CoreIntervalHours) * time.Hour
		if st.CoreVersion == "" || time.Since(st.CoreCheckedAt) >= interval {
			if res, err := m.updateCoreInternal(ctx, !hasBatchCB); err == nil && res.Updated {
				updatedCoreVer = res.Version
			}
		}
	}

	if hasBatchCB && (updatedCoreVer != "" || len(changedRules) > 0) {
		m.mu.RLock()
		cb := m.onBatchUpdated
		m.mu.RUnlock()
		if cb != nil {
			cb(updatedCoreVer, changedRules)
		}
	}
}

// UpdateCore downloads, SHA-256 verifies (when GitHub provides asset digest), validates, and
// atomically installs the latest upstream core release for the host OS/arch as BinDir/hs-prx-core.
// Everything (including the temporary file) is written inside BinDir, i.e. the data directory, so
// it also works with a read-only root filesystem (containers, hardened systemd unit).
func (m *Manager) UpdateCore(ctx context.Context) (CoreResult, error) {
	return m.updateCoreInternal(ctx, true)
}

func (m *Manager) updateCoreInternal(ctx context.Context, invokeCallback bool) (CoreResult, error) {
	m.coreOpMu.Lock()
	defer m.coreOpMu.Unlock()

	if err := m.paths.Ensure(); err != nil {
		return CoreResult{}, err
	}

	m.mu.Lock()
	m.state.CoreUpdating = true
	m.state.CoreError = ""
	apiURL := m.releaseAPIURL
	m.mu.Unlock()

	succeeded := false
	defer func() {
		m.mu.Lock()
		m.state.CoreUpdating = false
		if succeeded {
			m.state.CoreCheckedAt = time.Now()
			m.lastCoreFail = time.Time{}
		} else {
			m.lastCoreFail = time.Now()
		}
		m.mu.Unlock()
		m.saveState()
	}()

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		m.setCoreErr(err)
		return CoreResult{}, err
	}

	ver := strings.TrimPrefix(rel.TagName, "v")
	m.mu.Lock()
	m.state.CoreLatest = ver
	m.mu.Unlock()

	destPath := filepath.Join(m.paths.BinDir, singbox.CoreBinaryFilename())
	if curInfo, err := singbox.NewManager(m.paths).ResolveBinaryInfo(ctx, ""); err == nil && curInfo.Version != "" {
		if singbox.CompareVersions(curInfo.Version, ver) >= 0 {
			m.mu.Lock()
			m.state.CoreVersion = curInfo.Version
			m.state.CoreSource = curInfo.Source
			m.mu.Unlock()
			succeeded = true
			return CoreResult{Updated: false, Version: curInfo.Version, Path: curInfo.Path}, nil
		}
	}

	candidates := m.coreAssetCandidates(ver)
	assetName := ""
	officialURL := ""
	expectedDigest := ""
	for _, want := range candidates {
		for _, a := range rel.Assets {
			if a.Name == want {
				assetName = want
				officialURL = a.BrowserDownloadURL
				expectedDigest = strings.TrimSpace(a.Digest)
				break
			}
		}
		if officialURL != "" {
			break
		}
	}
	if officialURL == "" {
		err := fmt.Errorf("版本 %s 缺少适配当前架构的文件 %s", rel.TagName, candidates[0])
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	mirrorPrefix := ""
	if m.getConfig != nil {
		mirrorPrefix = strings.TrimSpace(m.getConfig().Updates.GitHubMirror)
	}
	if mirrorPrefix != "" && !strings.HasPrefix(expectedDigest, "sha256:") {
		err := errors.New("官方未提供 SHA-256 校验摘要，出于安全原因拒绝通过镜像下载内核")
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	mirrorURL := applyMirrorPrefix(officialURL, mirrorPrefix)

	archiveBytes, err := m.downloadWithFallback(ctx, officialURL, mirrorURL, 128<<20)
	if err != nil {
		m.setCoreErr(err)
		return CoreResult{}, err
	}

	// Verify official SHA-256 digest before extracting or executing a single byte!
	if strings.HasPrefix(expectedDigest, "sha256:") {
		want := strings.ToLower(strings.TrimPrefix(expectedDigest, "sha256:"))
		sum := sha256.Sum256(archiveBytes)
		got := hex.EncodeToString(sum[:])
		if got != want {
			err := fmt.Errorf("内核安装包 %s SHA-256 校验不匹配（实得 %s，期望 %s）", assetName, got, want)
			m.setCoreErr(err)
			return CoreResult{}, err
		}
	}

	binBytes, err := extractSingboxBinaryForAsset(archiveBytes, assetName)
	if err != nil {
		m.setCoreErr(err)
		return CoreResult{}, err
	}

	tmpPattern := ".core-new-*"
	if runtime.GOOS == "windows" {
		tmpPattern = ".core-new-*.exe"
	}
	tmpFile, err := os.CreateTemp(m.paths.BinDir, tmpPattern)
	if err != nil {
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(binBytes); err != nil {
		_ = tmpFile.Close()
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	if err := tmpFile.Chmod(0o755); err != nil {
		_ = tmpFile.Close()
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	_ = tmpFile.Close()

	verifiedVer, err := singbox.QueryBinaryVersion(ctx, tmpPath)
	if err != nil {
		m.setCoreErr(fmt.Errorf("downloaded core failed verification: %w", err))
		return CoreResult{}, err
	}
	if singbox.CompareVersions(verifiedVer, ver) != 0 {
		err := fmt.Errorf("downloaded core version mismatch: got %q expected %q", verifiedVer, ver)
		m.setCoreErr(err)
		return CoreResult{}, err
	}

	useVersioned := runtime.GOOS == "windows"
	if useVersioned {
		destPath = singbox.ManagedVersionedBinaryPath(m.paths.BinDir, verifiedVer)
		if err := fileutil.MkdirAllPrivate(filepath.Dir(destPath), 0o700); err != nil {
			m.setCoreErr(err)
			return CoreResult{}, err
		}
	}
	if err := fileutil.WriteFileAtomic(destPath, binBytes, 0o755); err != nil {
		m.setCoreErr(err)
		return CoreResult{}, err
	}
	_ = os.Remove(tmpPath)
	cleanup = false
	syncDir(filepath.Dir(destPath))
	if !useVersioned {
		_ = os.Remove(filepath.Join(m.paths.BinDir, singbox.LegacyCoreBinaryName))
	} else {
		sel := singbox.LoadCoreSelection(m.paths.RuntimeDir)
		sel.ActiveVersion = strings.TrimPrefix(strings.TrimSpace(verifiedVer), "v")
		if sel.Quarantined != nil {
			delete(sel.Quarantined, sel.ActiveVersion)
		}
		if err := singbox.SaveCoreSelection(m.paths.RuntimeDir, sel); err != nil {
			m.setCoreErr(err)
			return CoreResult{}, err
		}
	}

	m.mu.RLock()
	applyCB := m.onCoreApply
	legacyCB := m.onCoreUpdated
	m.mu.RUnlock()

	if invokeCallback && applyCB != nil {
		if applyErr := applyCB(verifiedVer); applyErr != nil {
			if useVersioned {
				_ = singbox.QuarantineCoreVersion(m.paths.RuntimeDir, verifiedVer, applyErr.Error())
			}
			m.setCoreErr(fmt.Errorf("新内核 %s 激活失败，已自动回滚：%w", verifiedVer, applyErr))
			return CoreResult{}, fmt.Errorf("新内核 %s 激活失败，已自动回滚：%w", verifiedVer, applyErr)
		}
	}
	if useVersioned {
		_ = singbox.CommitCoreSelection(m.paths.RuntimeDir, verifiedVer)
		go singbox.CleanupOldManagedVersions(m.paths.BinDir, m.paths.RuntimeDir, verifiedVer)
	}

	m.mu.Lock()
	m.state.CoreVersion = verifiedVer
	m.state.CoreSource = singbox.SourceManaged
	m.state.CoreLatest = verifiedVer
	m.state.CoreUpdatedAt = time.Now()
	m.state.CoreError = ""
	m.mu.Unlock()
	succeeded = true
	m.saveState()

	if invokeCallback && applyCB == nil && legacyCB != nil {
		legacyCB(verifiedVer)
	}
	return CoreResult{Updated: true, Version: verifiedVer, Path: destPath}, nil
}

// UpdateRules stages and validates ALL binary .srs rule-sets before atomically swapping any file.
func (m *Manager) UpdateRules(ctx context.Context) (RulesResult, error) {
	return m.updateRulesInternal(ctx, true)
}

func (m *Manager) updateRulesInternal(ctx context.Context, invokeCallback bool) (RulesResult, error) {
	m.rulesOpMu.Lock()
	defer m.rulesOpMu.Unlock()

	if err := m.paths.Ensure(); err != nil {
		return RulesResult{}, err
	}

	m.mu.Lock()
	m.state.RulesUpdating = true
	m.state.RulesError = ""
	sources := append([]RuleSource(nil), m.ruleSources...)
	m.mu.Unlock()

	succeeded := false
	defer func() {
		m.mu.Lock()
		m.state.RulesUpdating = false
		if succeeded {
			m.state.RulesCheckedAt = time.Now()
			m.lastRulesFail = time.Time{}
		} else {
			m.lastRulesFail = time.Now()
		}
		m.mu.Unlock()
		m.refreshRulesInventoryFast()
		m.saveState()
	}()

	type stagedRule struct {
		name string
		data []byte
		hash string
		dest string
	}
	staged := make([]stagedRule, 0, len(sources))

	// Stage 1: Download & validate every rule-set BEFORE mutating RulesDir.
	for _, src := range sources {
		if filepath.Base(src.Filename) != src.Filename || strings.Contains(src.Filename, "..") {
			err := fmt.Errorf("invalid rule filename %q", src.Filename)
			m.setRulesErr(err)
			return RulesResult{}, err
		}
		dlURL := m.applyMirror(src.URL)
		data, err := m.downloadWithFallback(ctx, src.URL, dlURL, 32<<20)
		if err != nil {
			m.setRulesErr(fmt.Errorf("download %s: %w", src.Filename, err))
			return RulesResult{}, err
		}
		// sing-box binary rule-set (.srs) files always start with the 3-byte magic header "SRS".
		if len(data) < 16 || !bytes.HasPrefix(data, []byte("SRS")) {
			err := fmt.Errorf("invalid binary .srs rule-set payload for %s", src.Filename)
			m.setRulesErr(err)
			return RulesResult{}, err
		}
		sum := sha256.Sum256(data)
		staged = append(staged, stagedRule{
			name: src.Filename,
			data: data,
			hash: hex.EncodeToString(sum[:]),
			dest: filepath.Join(m.paths.RulesDir, src.Filename),
		})
	}

	// Stage 2: Commit the changed files as one batch: all of them are replaced or none is.
	var changed []string
	var installed []string
	var updates []ruleFileUpdate
	newHashes := make(map[string]string, len(staged))
	for _, item := range staged {
		if fileSHA256(item.dest) != item.hash {
			updates = append(updates, ruleFileUpdate{dest: item.dest, data: item.data})
			changed = append(changed, item.name)
		}
		newHashes[item.name] = item.hash
		installed = append(installed, item.name)
	}
	if len(updates) > 0 {
		err := commitRuleFiles(updates)
		syncDir(m.paths.RulesDir)
		if err != nil {
			m.setRulesErr(err)
			return RulesResult{}, err
		}
	}

	m.mu.Lock()
	if m.state.RulesHashes == nil {
		m.state.RulesHashes = map[string]string{}
	}
	for k, v := range newHashes {
		m.state.RulesHashes[k] = v
	}
	if len(changed) > 0 {
		m.state.RulesUpdatedAt = time.Now()
		m.state.RulesError = ""
	}
	cb := m.onRulesUpdated
	m.mu.Unlock()
	succeeded = true
	m.saveState()

	if invokeCallback && len(changed) > 0 && cb != nil {
		cb(changed)
	}

	return RulesResult{
		Updated: len(changed) > 0,
		Files:   installed,
		Changed: changed,
	}, nil
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

func (m *Manager) fetchLatestRelease(ctx context.Context, apiURL string) (ghRelease, error) {
	data, err := m.downloadWithFallback(ctx, apiURL, apiURL, 4<<20)
	if err != nil {
		return ghRelease{}, fmt.Errorf("查询最新版本失败：%w", err)
	}
	var rel ghRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return ghRelease{}, fmt.Errorf("解析版本信息失败：%w", err)
	}
	if rel.TagName == "" {
		return ghRelease{}, errors.New("未获取到有效版本号")
	}
	return rel, nil
}

// Core release asset selection (test hooks; production code never reassigns them).
var (
	coreAssetGOOS   = runtime.GOOS
	coreAssetGOARCH = runtime.GOARCH
	// glibcLoaderPresent reports whether the glibc dynamic loader needed by the default
	// (glibc-linked) upstream Linux build exists on this host.
	glibcLoaderPresent = func(goarch string) bool {
		p, ok := glibcLoaderPaths[goarch]
		if !ok {
			return true // unknown architecture: keep the default asset
		}
		_, err := os.Stat(p)
		return err == nil
	}
)

var glibcLoaderPaths = map[string]string{
	"amd64": "/lib64/ld-linux-x86-64.so.2",
	"arm64": "/lib/ld-linux-aarch64.so.1",
}

// coreAssetCandidates lists the upstream release assets for the core, most preferred first.
// The default Linux build is linked against glibc and cannot start in scratch / Alpine images
// ("no such file or directory" from the missing loader), so containers and hosts without the glibc
// loader use the fully static "-musl" build; the default asset remains a fallback for releases
// that do not publish one. The archive layout is identical (<name>/sing-box), and the asset digest
// is verified the same way.
func (m *Manager) coreAssetCandidates(ver string) []string {
	base := fmt.Sprintf("sing-box-%s-%s-%s", ver, coreAssetGOOS, coreAssetGOARCH)
	if coreAssetGOOS == "windows" {
		return []string{base + ".zip"}
	}
	if m.preferMuslCore() {
		return []string{base + "-musl.tar.gz", base + ".tar.gz"}
	}
	return []string{base + ".tar.gz"}
}

func (m *Manager) preferMuslCore() bool {
	if coreAssetGOOS != "linux" {
		return false
	}
	if m.InstallKind() == InstallContainer {
		return true
	}
	return !glibcLoaderPresent(coreAssetGOARCH)
}

func extractSingboxBinaryForAsset(archiveBytes []byte, assetName string) ([]byte, error) {
	if strings.HasSuffix(strings.ToLower(assetName), ".zip") {
		return ExtractSingboxFromZip(archiveBytes)
	}
	return extractSingboxBinary(archiveBytes)
}

// extractSingboxBinary returns the core executable from an upstream release archive. Upstream names
// the file "sing-box"; the caller stores it as hs-prx-core.
func extractSingboxBinary(archiveBytes []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archiveBytes))
	if err != nil {
		return nil, fmt.Errorf("open sing-box gzip: %w", err)
	}
	defer gz.Close()

	const maxDecompressedTotal int64 = 256 << 20
	tr := tar.NewReader(io.LimitReader(gz, maxDecompressedTotal))
	var binBytes []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read sing-box tar: %w", err)
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == singbox.LegacyCoreBinaryName && binBytes == nil {
			const maxBin int64 = 180 << 20
			data, err := readAllStrict(tr, maxBin)
			if err != nil {
				return nil, err
			}
			binBytes = data
		}
	}
	if len(binBytes) == 0 {
		return nil, errors.New("sing-box binary not found inside release archive")
	}
	return binBytes, nil
}

func (m *Manager) downloadWithFallback(ctx context.Context, officialURL, mirrorURL string, maxBytes int64) ([]byte, error) {
	if mirrorURL == "" {
		mirrorURL = officialURL
	}
	// Never route loopback test/local URLs through an external AnyTLS node proxy.
	if isLoopbackURL(officialURL) {
		return m.downloadBytesWithClient(ctx, m.httpClient, mirrorURL, maxBytes)
	}

	proxyURL, hasProxy := m.activeProxyURL()
	useMirror := mirrorURL != officialURL

	if useMirror {
		data, err := m.downloadBytesWithClient(ctx, m.httpClient, mirrorURL, maxBytes)
		if err == nil || !hasProxy || ctx.Err() != nil {
			return data, err
		}
		return m.downloadBytesViaProxy(ctx, proxyURL, officialURL, maxBytes)
	}

	if hasProxy {
		data, err := m.downloadBytesViaProxy(ctx, proxyURL, officialURL, maxBytes)
		if err == nil || ctx.Err() != nil {
			return data, err
		}
		// Fallback to direct if the proxy tunnel had a transient error.
		directData, directErr := m.downloadBytesWithClient(ctx, m.httpClient, officialURL, maxBytes)
		if directErr == nil {
			return directData, nil
		}
		return nil, fmt.Errorf("代理通道下载失败（%v），直连回退也失败（%w）", err, directErr)
	}

	return m.downloadBytesWithClient(ctx, m.httpClient, officialURL, maxBytes)
}

func (m *Manager) downloadBytesViaProxy(ctx context.Context, proxyURL *url.URL, rawURL string, maxBytes int64) ([]byte, error) {
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
	}
	defer tr.CloseIdleConnections()
	cl := &http.Client{
		Transport: tr,
		Timeout:   180 * time.Second,
	}
	return m.downloadBytesWithClient(ctx, cl, rawURL, maxBytes)
}

func (m *Manager) downloadBytesWithClient(ctx context.Context, cl *http.Client, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HS-PRX/1.7")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, rawURL)
	}
	return readAllStrict(resp.Body, maxBytes)
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func readAllStrict(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download exceeded size limit (%d bytes)", maxBytes)
	}
	return data, nil
}

func (m *Manager) applyMirror(rawURL string) string {
	if m.getConfig == nil {
		return rawURL
	}
	return applyMirrorPrefix(rawURL, strings.TrimSpace(m.getConfig().Updates.GitHubMirror))
}

func applyMirrorPrefix(rawURL, mirror string) string {
	if mirror == "" || !strings.HasPrefix(mirror, "https://") {
		return rawURL
	}
	if !strings.HasPrefix(rawURL, "https://github.com/") && !strings.HasPrefix(rawURL, "https://raw.githubusercontent.com/") {
		return rawURL
	}
	if !strings.HasSuffix(mirror, "/") {
		mirror += "/"
	}
	return mirror + rawURL
}

func (m *Manager) setCoreErr(err error) {
	m.mu.Lock()
	m.state.CoreError = err.Error()
	m.mu.Unlock()
}

func (m *Manager) setRulesErr(err error) {
	m.mu.Lock()
	m.state.RulesError = err.Error()
	m.mu.Unlock()
}

func (m *Manager) refreshRulesInventoryFast() {
	m.mu.RLock()
	sources := append([]RuleSource(nil), m.ruleSources...)
	m.mu.RUnlock()

	var installed []string
	for _, src := range sources {
		p := filepath.Join(m.paths.RulesDir, src.Filename)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			installed = append(installed, src.Filename)
		}
	}

	m.mu.Lock()
	m.state.RulesInstalled = installed
	m.state.RulesTotal = len(sources)
	m.mu.Unlock()
}

// refreshLocalInventory runs once on startup (never under lock during exec).
func (m *Manager) refreshLocalInventory() {
	_, _ = singbox.SeedBundledRules(m.paths.RulesDir)
	m.refreshRulesInventoryFast()

	override := ""
	if m.getConfig != nil {
		override = m.getConfig().Updates.CoreBinaryPath
	}
	if info, err := singbox.NewManager(m.paths).ResolveBinaryInfo(context.Background(), override); err == nil {
		ver := info.Version
		if ver == "" {
			ver, _ = singbox.QueryBinaryVersion(context.Background(), info.Path)
		}
		if ver != "" {
			m.mu.Lock()
			m.state.CoreVersion = ver
			m.state.CoreSource = info.Source
			m.mu.Unlock()
		}
	}
}

func (m *Manager) loadState() {
	data, err := os.ReadFile(m.paths.StateFile)
	if err != nil {
		return
	}
	var st State
	if err := json.Unmarshal(data, &st); err == nil {
		st.AppUpdating = false
		st.CoreUpdating = false
		st.RulesUpdating = false
		if st.RulesHashes == nil {
			st.RulesHashes = map[string]string{}
		}
		m.state = st
	}
}

func (m *Manager) saveState() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()

	m.mu.RLock()
	st := m.state.deepCopy()
	m.mu.RUnlock()

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = m.paths.Ensure()
	_ = writeAtomicBytes(m.paths.StateFile, append(data, '\n'), 0o600)
}

func fileSHA256(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeAtomicBytes(path string, data []byte, perm os.FileMode) error {
	return fileutil.WriteFileAtomic(path, data, perm)
}

// writeTempBytes writes data to a new, synced temporary file in dir and returns its path.
func writeTempBytes(dir string, data []byte, perm os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(dir, ".upd-tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	fail := func(err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

// ruleFileUpdate is one rule-set file replaced as part of a batch.
type ruleFileUpdate struct {
	dest string
	data []byte
}

// Hooks for tests: renameRuleFile moves a staged rule file into place, writeRuleTemp stages new
// contents (or a copy of the old ones), linkRuleBackup keeps the old file under a second name.
var (
	renameRuleFile = os.Rename
	writeRuleTemp  = writeTempBytes
	linkRuleBackup = os.Link
)

// reserveTempName returns an unused name for a hidden file in dir.
func reserveTempName(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	_ = f.Close()
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// commitRuleFiles replaces every file in updates or none of them. Before anything is replaced,
// the new contents are written to temporary files next to their destinations and each existing
// file gets a backup in the same directory (a hard link, which needs no space; a copy only when
// linking is not possible). Only then are the files renamed into place. When a rename fails, the
// files already replaced are restored by renaming their backups back (or removed if they did not
// exist before): the rollback itself never has to write file contents, so it also works when
// the disk is full.
func commitRuleFiles(updates []ruleFileUpdate) error {
	type preparedRule struct {
		dest   string
		tmp    string
		backup string // "" when dest did not exist before
	}
	prepared := make([]preparedRule, 0, len(updates))
	keepBackups := map[string]bool{}
	defer func() {
		for _, p := range prepared {
			if p.tmp != "" {
				_ = os.Remove(p.tmp)
			}
			if p.backup != "" && !keepBackups[p.backup] {
				_ = os.Remove(p.backup)
			}
		}
	}()

	for _, u := range updates {
		dir, name := filepath.Dir(u.dest), filepath.Base(u.dest)
		p := preparedRule{dest: u.dest}
		info, err := os.Stat(u.dest)
		switch {
		case err == nil && info.IsDir():
			return fmt.Errorf("规则文件 %s 的位置被目录占用，已取消本次更新", name)
		case err == nil:
			backup, rerr := reserveTempName(dir, ".upd-bak-*")
			if rerr == nil {
				rerr = linkRuleBackup(u.dest, backup)
			}
			if rerr != nil {
				// No hard links here: keep a copy instead (this one needs space, but it is made
				// before anything is replaced, so running out of space just cancels the update).
				old, readErr := os.ReadFile(u.dest)
				if readErr != nil {
					return fmt.Errorf("读取现有规则文件 %s 失败，已取消本次更新：%w", name, readErr)
				}
				if backup, rerr = writeRuleTemp(dir, old, info.Mode().Perm()); rerr != nil {
					return fmt.Errorf("备份现有规则文件 %s 失败，已取消本次更新：%w", name, rerr)
				}
			}
			p.backup = backup
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("检查规则文件 %s 失败，已取消本次更新：%w", name, err)
		}
		// Record the backup before staging, so the deferred cleanup removes it on failure.
		prepared = append(prepared, p)
		tmp, err := writeRuleTemp(dir, u.data, 0o644)
		if err != nil {
			return fmt.Errorf("写入规则文件 %s 失败，已取消本次更新：%w", name, err)
		}
		prepared[len(prepared)-1].tmp = tmp
	}

	for i := range prepared {
		err := renameRuleFile(prepared[i].tmp, prepared[i].dest)
		if err == nil {
			prepared[i].tmp = ""
			continue
		}
		var rollbackErrs []error
		for j := i - 1; j >= 0; j-- {
			p := prepared[j]
			if p.backup != "" {
				if rerr := os.Rename(p.backup, p.dest); rerr != nil {
					keepBackups[p.backup] = true
					rollbackErrs = append(rollbackErrs, fmt.Errorf("恢复 %s 失败（旧文件保留在 %s）：%w", filepath.Base(p.dest), p.backup, rerr))
				}
			} else if rerr := os.Remove(p.dest); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("移除 %s 失败：%w", filepath.Base(p.dest), rerr))
			}
		}
		if len(rollbackErrs) > 0 {
			return fmt.Errorf("替换规则文件 %s 失败：%w；且恢复本批次已替换的文件时出错：%w",
				filepath.Base(prepared[i].dest), err, errors.Join(rollbackErrs...))
		}
		return fmt.Errorf("替换规则文件 %s 失败，本批次已替换的文件已恢复：%w", filepath.Base(prepared[i].dest), err)
	}
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
