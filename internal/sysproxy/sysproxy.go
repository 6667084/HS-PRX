package sysproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
)

const backupFilename = "sysproxy-backup.json"

// DefaultBypassList guarantees local loopback, management UI, and private LAN traffic never loop
// back into the proxy when OS system proxy takeover is enabled.
var DefaultBypassList = []string{
	"localhost",
	"127.*",
	"10.*",
	"172.16.*",
	"172.17.*",
	"172.18.*",
	"172.19.*",
	"172.20.*",
	"172.21.*",
	"172.22.*",
	"172.23.*",
	"172.24.*",
	"172.25.*",
	"172.26.*",
	"172.27.*",
	"172.28.*",
	"172.29.*",
	"172.30.*",
	"172.31.*",
	"192.168.*",
	"169.254.*",
	"[::1]",
	"<local>",
}

// Status describes the live OS system proxy takeover state.
type Status struct {
	Supported     bool     `json:"supported"`
	Active        bool     `json:"active"`
	Managed       bool     `json:"managed"`
	EndpointID    string   `json:"endpoint_id,omitempty"`
	Server        string   `json:"server,omitempty"`
	Bypass        []string `json:"bypass,omitempty"`
	StaleDetected bool     `json:"stale_detected,omitempty"`
	LastError     string   `json:"last_error,omitempty"`
}

type osProxyState struct {
	ProxyEnable   uint32 `json:"proxy_enable"`
	ProxyServer   string `json:"proxy_server"`
	ProxyOverride string `json:"proxy_override"`
	HasServer     bool   `json:"has_server"`
	HasOverride   bool   `json:"has_override"`
}

type backupRecord struct {
	Original      osProxyState `json:"original"`
	ManagedServer string       `json:"managed_server"`
	EndpointID    string       `json:"endpoint_id,omitempty"`
	SavedAt       time.Time    `json:"saved_at"`
}

type backend interface {
	Supported() bool
	Read() (osProxyState, error)
	Write(state osProxyState) error
}

// Manager coordinates safe, recoverable OS system proxy takeover.
type Manager struct {
	mu         sync.Mutex
	runtimeDir string
	be         backend
	managed    bool
	endpointID string
	server     string
	bypass     []string
	lastError  string
}

func NewManager(runtimeDir string) *Manager {
	return &Manager{
		runtimeDir: runtimeDir,
		be:         defaultBackend(),
	}
}

func newManagerWithBackend(runtimeDir string, be backend) *Manager {
	return &Manager{
		runtimeDir: runtimeDir,
		be:         be,
	}
}

func (m *Manager) Supported() bool {
	return m != nil && m.be != nil && m.be.Supported()
}

func (m *Manager) backupPath() string {
	if strings.TrimSpace(m.runtimeDir) == "" {
		return ""
	}
	return filepath.Join(m.runtimeDir, backupFilename)
}

// ResolveTargetEndpoint selects the local HTTP/Mixed proxy address to advertise to Windows WinINet.
func ResolveTargetEndpoint(cfg config.Config) (endpointID, serverAddr string, err error) {
	wantID := strings.TrimSpace(cfg.SystemProxy.EndpointID)
	var chosen *config.Endpoint
	for i := range cfg.Endpoints {
		ep := &cfg.Endpoints[i]
		if wantID != "" {
			if ep.ID == wantID {
				chosen = ep
				break
			}
			continue
		}
		if !ep.Enabled {
			continue
		}
		if ep.Protocol == config.ProtocolMixed || ep.Protocol == config.ProtocolHTTP {
			chosen = ep
			break
		}
	}
	if chosen == nil {
		if wantID != "" {
			return "", "", fmt.Errorf("系统代理指定的端口 %q 不存在", wantID)
		}
		return "", "", errors.New("未找到可用的 HTTP 或 Mixed 代理端口（Windows 系统代理不支持纯 SOCKS5 端口）")
	}
	if !chosen.Enabled {
		return "", "", fmt.Errorf("系统代理指定的端口 %q 未启用", chosen.ID)
	}
	if chosen.Protocol != config.ProtocolMixed && chosen.Protocol != config.ProtocolHTTP {
		return "", "", fmt.Errorf("端口 %q 协议为 %s，Windows 系统代理仅支持 mixed 或 http 协议端口", chosen.ID, chosen.Protocol)
	}
	if chosen.Auth.Enabled {
		return "", "", fmt.Errorf("端口 %q 开启了代理密码认证，Windows WinINet 系统代理不支持在注册表中透传凭据；请改选免认证本机端口", chosen.ID)
	}
	host := strings.TrimSpace(chosen.Listen)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return chosen.ID, net.JoinHostPort(host, strconv.Itoa(chosen.Port)), nil
}

// BuildBypassList combines mandatory loopback/LAN exclusions with optional user patterns.
func BuildBypassList(extra []string) []string {
	seen := make(map[string]struct{}, len(DefaultBypassList)+len(extra))
	out := make([]string, 0, len(DefaultBypassList)+len(extra))
	add := func(raw string) {
		for _, part := range strings.Split(raw, ";") {
			p := strings.TrimSpace(part)
			if p == "" || strings.ContainsAny(p, "\r\n\t") {
				continue
			}
			key := strings.ToLower(p)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, p)
		}
	}
	for _, d := range DefaultBypassList {
		add(d)
	}
	for _, e := range extra {
		add(e)
	}
	return out
}

// Apply enables Windows system proxy pointing at serverAddr while preserving the original
// user proxy settings in runtime/sysproxy-backup.json on first takeover.
func (m *Manager) Apply(endpointID, serverAddr string, extraBypass []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Supported() {
		return fmt.Errorf("当前平台（%s）暂不支持自动接管系统代理", runtime.GOOS)
	}
	if _, _, err := net.SplitHostPort(strings.TrimSpace(serverAddr)); err != nil {
		return fmt.Errorf("无效的系统代理地址 %q：%w", serverAddr, err)
	}

	bypass := BuildBypassList(extraBypass)
	overrideStr := strings.Join(bypass, ";")

	// Save original user settings ONLY if no un-restored backup already exists.
	rec, hasBackup := m.readBackupLocked()
	if !hasBackup {
		cur, err := m.be.Read()
		if err != nil {
			m.lastError = err.Error()
			return fmt.Errorf("读取当前系统代理设置失败：%w", err)
		}
		rec = backupRecord{
			Original: cur,
			SavedAt:  time.Now().UTC(),
		}
	}
	rec.ManagedServer = serverAddr
	rec.EndpointID = endpointID
	if err := m.writeBackupLocked(rec); err != nil {
		m.lastError = err.Error()
		return fmt.Errorf("保存系统代理备份失败：%w", err)
	}

	if err := m.be.Write(osProxyState{
		ProxyEnable:   1,
		ProxyServer:   serverAddr,
		ProxyOverride: overrideStr,
		HasServer:     true,
		HasOverride:   true,
	}); err != nil {
		m.lastError = err.Error()
		return fmt.Errorf("写入系统代理设置失败：%w", err)
	}

	m.managed = true
	m.endpointID = endpointID
	m.server = serverAddr
	m.bypass = bypass
	m.lastError = ""
	return nil
}

// Restore reverts the Windows system proxy to the pre-takeover backup unless the user
// explicitly changed the system proxy to a different server in the meantime.
func (m *Manager) Restore() error {
	return m.restore(false)
}

// ForceRestore unconditionally reverts the system proxy to the saved backup (or turns it off).
func (m *Manager) ForceRestore() error {
	return m.restore(true)
}

func (m *Manager) restore(force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Supported() {
		m.managed = false
		return nil
	}

	rec, hasBackup := m.readBackupLocked()
	if !hasBackup {
		if !m.managed && !force {
			return nil
		}
		if err := m.be.Write(osProxyState{ProxyEnable: 0}); err != nil {
			m.lastError = err.Error()
			return fmt.Errorf("关闭系统代理失败：%w", err)
		}
		m.managed = false
		m.endpointID = ""
		m.server = ""
		m.bypass = nil
		m.lastError = ""
		return nil
	}

	shouldWrite := force
	if !shouldWrite {
		cur, err := m.be.Read()
		if err != nil {
			m.lastError = err.Error()
			return fmt.Errorf("读取当前系统代理设置失败，已保留原始备份未覆盖：%w", err)
		}
		if cur.ProxyEnable != 0 && strings.EqualFold(strings.TrimSpace(cur.ProxyServer), strings.TrimSpace(rec.ManagedServer)) {
			// Safe to restore: still actively pointing at our managed proxy.
			// If the user already disabled the proxy (ProxyEnable == 0) or switched it to another
			// proxy server, respect their manual change instead of re-enabling the pre-HS-PRX proxy.
			shouldWrite = true
		}
	}
	if shouldWrite {
		if err := m.be.Write(rec.Original); err != nil {
			m.lastError = err.Error()
			return fmt.Errorf("恢复原系统代理设置失败：%w", err)
		}
	}
	m.removeBackupLocked()
	m.managed = false
	m.endpointID = ""
	m.server = ""
	m.bypass = nil
	m.lastError = ""
	return nil
}

// RecoverStale restores any leftover system proxy state left behind by an abrupt crash.
func (m *Manager) RecoverStale() (bool, error) {
	m.mu.Lock()
	_, hasBackup := m.readBackupLocked()
	managed := m.managed
	m.mu.Unlock()
	if !hasBackup || managed {
		return false, nil
	}
	if err := m.Restore(); err != nil {
		return true, err
	}
	return true, nil
}

// Status returns the live system proxy state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{
		Supported:  m.Supported(),
		Managed:    m.managed,
		EndpointID: m.endpointID,
		Server:     m.server,
		Bypass:     append([]string(nil), m.bypass...),
		LastError:  m.lastError,
	}
	if !st.Supported {
		return st
	}
	if cur, err := m.be.Read(); err == nil {
		st.Active = cur.ProxyEnable != 0
		if st.Active && st.Server == "" {
			st.Server = cur.ProxyServer
		}
		if st.Active && len(st.Bypass) == 0 && strings.TrimSpace(cur.ProxyOverride) != "" {
			st.Bypass = strings.Split(cur.ProxyOverride, ";")
		}
		if rec, ok := m.readBackupLocked(); ok && !m.managed {
			if cur.ProxyEnable != 0 && strings.EqualFold(strings.TrimSpace(cur.ProxyServer), strings.TrimSpace(rec.ManagedServer)) {
				st.StaleDetected = true
			}
		}
	}
	return st
}

func (m *Manager) readBackupLocked() (backupRecord, bool) {
	p := m.backupPath()
	if p == "" {
		return backupRecord{}, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return backupRecord{}, false
	}
	var rec backupRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return backupRecord{}, false
	}
	return rec, true
}

func (m *Manager) writeBackupLocked(rec backupRecord) error {
	p := m.backupPath()
	if p == "" {
		return nil
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fileutil.WriteFileAtomic(p, data, 0o600)
}

func (m *Manager) removeBackupLocked() {
	if p := m.backupPath(); p != "" {
		_ = os.Remove(p)
	}
}
