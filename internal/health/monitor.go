package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
	"github.com/6667084/HS-PRX/internal/singbox"
)

const (
	StatusUnknown  = "unknown"
	StatusHealthy  = "healthy"
	StatusDegraded = "degraded"
	StatusDown     = "down"

	maxProbeConcurrency = 16
)

var ErrCoreNotRunning = errors.New("sing-box 内核未运行")

type NodeStatus struct {
	NodeID           string    `json:"node_id"`
	Status           string    `json:"status"`
	LatencyMS        int64     `json:"latency_ms"`
	TCPPingMS        int64     `json:"tcp_ping_ms"`
	TCPPingError     string    `json:"tcp_ping_error,omitempty"`
	ConsecutiveFails int       `json:"consecutive_fails"`
	ConsecutiveOK    int       `json:"consecutive_ok"`
	LastError        string    `json:"last_error,omitempty"`
	LastCheckedAt    time.Time `json:"last_checked_at,omitempty"`
	LastOKAt         time.Time `json:"last_ok_at,omitempty"`
}

type EndpointStatus struct {
	EndpointID     string    `json:"endpoint_id"`
	ActiveNodeID   string    `json:"active_node_id,omitempty"`
	ManualPinned   bool      `json:"manual_pinned,omitempty"`
	AllDown        bool      `json:"all_down"`
	AllDownAlerted bool      `json:"-"`
	LastSwitchAt   time.Time `json:"last_switch_at,omitempty"`
	LastSwitchMsg  string    `json:"last_switch_msg,omitempty"`
}

type Prober interface {
	Probe(ctx context.Context, nodeID string, probeURL string, timeout time.Duration) (int64, error)
}

// TCPPinger is optionally implemented by a Prober to measure direct TCP handshake RTT
// to the upstream AnyTLS server alongside real end-to-end proxy latency.
type TCPPinger interface {
	TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error)
}

type Switcher interface {
	SelectOutbound(ctx context.Context, endpointID, nodeID string) error
}

// SingboxProber probes each AnyTLS node through sing-box's internal authenticated probe inbound
// and also measures direct TCP handshake latency to the AnyTLS server.
type SingboxProber struct {
	Manager *singbox.Manager
}

func (p *SingboxProber) TCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	return MeasureTCPPing(ctx, server, port, timeout)
}

// MeasureTCPPing measures the direct TCP 3-way handshake RTT to server:port.
func MeasureTCPPing(ctx context.Context, server string, port int, timeout time.Duration) (int64, error) {
	host := strings.TrimSpace(server)
	if host == "" || port < 1 || port > 65535 {
		return 0, errors.New("节点地址或端口无效")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: timeout}
	start := time.Now()
	conn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return 0, err
	}
	ms := time.Since(start).Milliseconds()
	_ = conn.Close()
	if ms < 1 {
		ms = 1
	}
	return ms, nil
}

func (p *SingboxProber) Probe(ctx context.Context, nodeID string, probeURL string, timeout time.Duration) (int64, error) {
	addr, secret, gen, ok := p.Manager.ProbeEndpoint()
	if !ok {
		return 0, ErrCoreNotRunning
	}
	proxyURL := &url.URL{
		Scheme: "http",
		User:   url.UserPassword(singbox.NodeTag(nodeID), secret),
		Host:   addr,
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: timeout,
		TLSHandshakeTimeout:   timeout,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "HS-PRX-Probe/1.0")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		// If core stopped or reloaded mid-probe, mark as ErrCoreNotRunning so it never poisons node health.
		if _, _, curGen, stillOK := p.Manager.ProbeEndpoint(); !stillOK || curGen != gen {
			return 0, ErrCoreNotRunning
		}
		return 0, err
	}
	_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return 0, fmt.Errorf("探测读取响应失败: %w", readErr)
	}
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("探测返回 HTTP %d", resp.StatusCode)
	}
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms, nil
}

type Monitor struct {
	mu           sync.RWMutex
	cfg          config.Config
	cfgGen       uint64
	prober       Prober
	switcher     Switcher
	notifier     *notify.Dispatcher
	nodes        map[string]*NodeStatus
	endpoints    map[string]*EndpointStatus
	onStateDelta func()
	paused       bool

	loopMu     sync.Mutex
	loopCancel context.CancelFunc
	probeMu    sync.Mutex
}

func NewMonitor(cfg config.Config, prober Prober, switcher Switcher, notifier *notify.Dispatcher) *Monitor {
	m := &Monitor{
		prober:    prober,
		switcher:  switcher,
		notifier:  notifier,
		nodes:     map[string]*NodeStatus{},
		endpoints: map[string]*EndpointStatus{},
	}
	m.UpdateConfig(cfg)
	return m
}

func (m *Monitor) SetOnStateChange(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStateDelta = fn
}

// SetPaused temporarily suspends applying probe results during controlled core reloads.
func (m *Monitor) SetPaused(p bool) {
	m.mu.Lock()
	m.paused = p
	if p {
		m.cfgGen++
	}
	m.mu.Unlock()
}

func (m *Monitor) UpdateConfig(cfg config.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg.Clone()
	m.cfgGen++

	validNodes := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		validNodes[n.ID] = n
		if _, exists := m.nodes[n.ID]; !exists {
			m.nodes[n.ID] = &NodeStatus{
				NodeID: n.ID,
				Status: StatusUnknown,
			}
		}
	}
	for id := range m.nodes {
		if _, ok := validNodes[id]; !ok {
			delete(m.nodes, id)
		}
	}

	validEps := make(map[string]struct{}, len(cfg.Endpoints))
	for _, ep := range cfg.Endpoints {
		validEps[ep.ID] = struct{}{}
		enabledBound := filterEnabledNodes(ep.NodeIDs, validNodes)
		st, exists := m.endpoints[ep.ID]
		if !exists {
			st = &EndpointStatus{EndpointID: ep.ID}
			m.endpoints[ep.ID] = st
		}
		if !ep.Enabled || len(enabledBound) == 0 {
			st.ActiveNodeID = ""
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
			continue
		}
		if !containsString(enabledBound, st.ActiveNodeID) {
			st.ActiveNodeID = enabledBound[0]
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
		}
		// If user moved a node to #1, unpin previous manual choice so new primary order takes effect.
		if st.ActiveNodeID == enabledBound[0] {
			st.ManualPinned = false
		}
	}
	for id := range m.endpoints {
		if _, ok := validEps[id]; !ok {
			delete(m.endpoints, id)
		}
	}
}

func (m *Monitor) ActiveMap() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]string, len(m.endpoints))
	for id, st := range m.endpoints {
		if st.ActiveNodeID != "" {
			out[id] = st.ActiveNodeID
		}
	}
	return out
}

func (m *Monitor) NodeStatuses() map[string]NodeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]NodeStatus, len(m.nodes))
	for id, st := range m.nodes {
		out[id] = *st
	}
	return out
}

func (m *Monitor) EndpointStatuses() map[string]EndpointStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]EndpointStatus, len(m.endpoints))
	for id, st := range m.endpoints {
		out[id] = *st
	}
	return out
}

func (m *Monitor) ManualSelect(ctx context.Context, endpointID, nodeID string) error {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return ErrCoreNotRunning
	}
	gen := m.cfgGen
	ep, ok := m.cfg.FindEndpoint(endpointID)
	node, nodeOK := m.cfg.FindNode(nodeID)
	nodeSt := m.nodeStatusLocked(nodeID)
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("未找到代理端口 %q", endpointID)
	}
	if !nodeOK || !node.Enabled {
		return fmt.Errorf("节点 %q 不存在或已停用", nodeID)
	}
	if !containsString(ep.NodeIDs, nodeID) {
		return fmt.Errorf("节点 %q 未绑定到端口 %q", nodeID, endpointID)
	}
	if m.switcher != nil {
		if err := m.switcher.SelectOutbound(ctx, endpointID, nodeID); err != nil {
			return err
		}
	}

	m.mu.Lock()
	if m.paused || m.cfgGen != gen {
		m.mu.Unlock()
		return errors.New("手动切换期间内核已重载，请重试")
	}
	st, ok := m.endpoints[endpointID]
	if !ok {
		st = &EndpointStatus{EndpointID: endpointID}
		m.endpoints[endpointID] = st
	}
	st.ActiveNodeID = nodeID
	// Pin manual choice so AutoRecover won't immediately snap back until the chosen node fails
	// (or user selects the primary node #1 again).
	st.ManualPinned = len(ep.NodeIDs) > 0 && ep.NodeIDs[0] != nodeID
	if nodeSt != StatusDown {
		st.AllDown = false
		st.AllDownAlerted = false
	}
	st.LastSwitchAt = time.Now()
	st.LastSwitchMsg = fmt.Sprintf("手动切换 → %s", node.Name)
	cb := m.onStateDelta
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// Start launches the periodic health probe loop tied strictly to the provided long-lived engine ctx.
func (m *Monitor) Start(ctx context.Context) {
	m.loopMu.Lock()
	if m.loopCancel != nil {
		m.loopCancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.loopCancel = cancel
	m.loopMu.Unlock()

	go func() {
		select {
		case <-runCtx.Done():
			return
		case <-time.After(400 * time.Millisecond):
		}
		m.ProbeAll(runCtx)

		lastTick := time.Now()
		for {
			m.mu.RLock()
			interval := time.Duration(m.cfg.Health.IntervalSec) * time.Second
			m.mu.RUnlock()
			if interval < time.Second {
				interval = 5 * time.Second
			}
			timer := time.NewTimer(interval)
			select {
			case <-runCtx.Done():
				timer.Stop()
				return
			case now := <-timer.C:
				// Detect host sleep/wake clock jumps and wait a brief grace window for Wi-Fi/NIC recovery.
				if now.Sub(lastTick) > interval*2+5*time.Second {
					select {
					case <-runCtx.Done():
						return
					case <-time.After(3 * time.Second):
					}
				}
				lastTick = time.Now()
				m.ProbeAll(runCtx)
			}
		}
	}()
}

func (m *Monitor) Stop() {
	m.loopMu.Lock()
	defer m.loopMu.Unlock()
	if m.loopCancel != nil {
		m.loopCancel()
		m.loopCancel = nil
	}
}

type probeSample struct {
	nodeID    string
	realMS    int64
	realErr   error
	tcpTested bool
	tcpMS     int64
	tcpErr    error
}

func (m *Monitor) probeNodePair(ctx context.Context, n config.Node, probeURL string, timeout time.Duration) probeSample {
	res := probeSample{nodeID: n.ID}
	pinger, hasTCP := m.prober.(TCPPinger)

	if !hasTCP {
		res.realMS, res.realErr = m.prober.Probe(ctx, n.ID, probeURL, timeout)
		return res
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		res.realMS, res.realErr = m.prober.Probe(ctx, n.ID, probeURL, timeout)
	}()
	go func() {
		defer wg.Done()
		res.tcpTested = true
		res.tcpMS, res.tcpErr = pinger.TCPPing(ctx, n.Server, n.Port, timeout)
	}()
	wg.Wait()
	return res
}

// ProbeNode probes a single node immediately (both real proxy latency and direct TCP ping)
// and re-evaluates affected endpoints.
func (m *Monitor) ProbeNode(ctx context.Context, nodeID string) (NodeStatus, error) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	m.mu.RLock()
	paused := m.paused
	cfg := m.cfg.Clone()
	gen := m.cfgGen
	n, ok := cfg.FindNode(nodeID)
	m.mu.RUnlock()
	if !ok {
		return NodeStatus{}, fmt.Errorf("未找到节点 %q", nodeID)
	}
	if !n.Enabled {
		return NodeStatus{}, fmt.Errorf("节点 %q 已停用", nodeID)
	}

	timeout := time.Duration(cfg.Health.TimeoutMS) * time.Millisecond
	// Even when core is stopped/paused, still allow direct TCP ping so users get immediate reachability feedback.
	if paused {
		if pinger, hasTCP := m.prober.(TCPPinger); hasTCP {
			tcpMS, tcpErr := pinger.TCPPing(ctx, n.Server, n.Port, timeout)
			m.recordTCPPingResult(n.ID, tcpMS, tcpErr, gen)
			m.mu.RLock()
			var st NodeStatus
			if cur, exists := m.nodes[n.ID]; exists && cur != nil {
				st = *cur
			} else {
				st = NodeStatus{NodeID: n.ID, Status: StatusUnknown}
			}
			cb := m.onStateDelta
			m.mu.RUnlock()
			if cb != nil {
				cb()
			}
			return st, ErrCoreNotRunning
		}
		return NodeStatus{}, ErrCoreNotRunning
	}

	sample := m.probeNodePair(ctx, n, cfg.Health.ProbeURL, timeout)
	if isIgnorableProbeErr(ctx, sample.realErr) {
		if sample.tcpTested {
			m.recordTCPPingResult(n.ID, sample.tcpMS, sample.tcpErr, gen)
		}
		m.mu.RLock()
		var st NodeStatus
		if cur, exists := m.nodes[n.ID]; exists && cur != nil {
			st = *cur
		} else {
			st = NodeStatus{NodeID: n.ID, Status: StatusUnknown}
		}
		cb := m.onStateDelta
		m.mu.RUnlock()
		if cb != nil {
			cb()
		}
		return st, sample.realErr
	}

	m.recordProbeResult(sample, cfg.Health, gen)
	m.evaluateEndpoints(ctx, gen)

	m.mu.RLock()
	var st NodeStatus
	if cur, exists := m.nodes[n.ID]; exists && cur != nil {
		st = *cur
	} else {
		st = NodeStatus{NodeID: n.ID, Status: StatusUnknown}
	}
	cb := m.onStateDelta
	m.mu.RUnlock()
	if cb != nil {
		cb()
	}
	return st, sample.realErr
}

// ProbeAll probes every enabled node (real proxy latency + direct TCP ping) with bounded concurrency
// and evaluates failover/recovery.
func (m *Monitor) ProbeAll(ctx context.Context) map[string]NodeStatus {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return m.NodeStatuses()
	}
	cfg := m.cfg.Clone()
	gen := m.cfgGen
	m.mu.RUnlock()

	enabled := make([]config.Node, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		if n.Enabled {
			enabled = append(enabled, n)
		}
	}
	if len(enabled) == 0 {
		return m.NodeStatuses()
	}

	timeout := time.Duration(cfg.Health.TimeoutMS) * time.Millisecond
	results := make([]probeSample, len(enabled))
	sem := make(chan struct{}, maxProbeConcurrency)
	var wg sync.WaitGroup
	for i, n := range enabled {
		wg.Add(1)
		go func(idx int, node config.Node) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = probeSample{nodeID: node.ID, realErr: ctx.Err()}
				return
			}
			results[idx] = m.probeNodePair(ctx, node, cfg.Health.ProbeURL, timeout)
		}(i, n)
	}
	wg.Wait()

	// Discard stale batch if caller canceled, core stopped, or config reloaded mid-probe.
	if ctx.Err() != nil {
		return m.NodeStatuses()
	}

	appliedReal := false
	appliedTCP := false
	for _, r := range results {
		if isIgnorableProbeErr(ctx, r.realErr) {
			if r.tcpTested && ctx.Err() == nil {
				m.recordTCPPingResult(r.nodeID, r.tcpMS, r.tcpErr, gen)
				appliedTCP = true
			}
			continue
		}
		m.recordProbeResult(r, cfg.Health, gen)
		appliedReal = true
	}
	if !appliedReal && !appliedTCP {
		return m.NodeStatuses()
	}

	if appliedReal {
		m.evaluateEndpoints(ctx, gen)
	}

	m.mu.RLock()
	cb := m.onStateDelta
	m.mu.RUnlock()
	if cb != nil {
		cb()
	}
	return m.NodeStatuses()
}

func isIgnorableProbeErr(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, ErrCoreNotRunning) || errors.Is(err, context.Canceled)
}

func (m *Monitor) recordTCPPingResult(nodeID string, tcpMS int64, tcpErr error, expectedGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfgGen != expectedGen {
		return
	}
	st, ok := m.nodes[nodeID]
	if !ok || st == nil {
		return
	}
	st.LastCheckedAt = time.Now()
	if tcpErr == nil {
		st.TCPPingMS = tcpMS
		st.TCPPingError = ""
	} else {
		st.TCPPingMS = 0
		st.TCPPingError = formatProbeErrorZH(tcpErr, true)
	}
}

func (m *Monitor) recordProbeResult(sample probeSample, hcfg config.HealthConfig, expectedGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paused || m.cfgGen != expectedGen {
		return
	}
	st, ok := m.nodes[sample.nodeID]
	if !ok || st == nil {
		// Node was deleted concurrently; never resurrect it.
		return
	}
	now := time.Now()
	st.LastCheckedAt = now

	if sample.tcpTested {
		if sample.tcpErr == nil {
			st.TCPPingMS = sample.tcpMS
			st.TCPPingError = ""
		} else {
			st.TCPPingMS = 0
			st.TCPPingError = formatProbeErrorZH(sample.tcpErr, true)
		}
	}

	if sample.realErr == nil {
		st.ConsecutiveFails = 0
		st.ConsecutiveOK++
		st.LatencyMS = sample.realMS
		st.LastError = ""
		st.LastOKAt = now

		if st.Status == StatusUnknown || st.Status == StatusDegraded || st.ConsecutiveOK >= hcfg.RecoverThreshold {
			st.Status = StatusHealthy
		}
		return
	}

	st.ConsecutiveOK = 0
	st.ConsecutiveFails++
	st.LatencyMS = 0
	st.LastError = formatProbeErrorZH(sample.realErr, false)
	// Hysteresis protection: a node already marked Down MUST stay Down until RecoverThreshold
	// consecutive successes are reached (never downgrade Down -> Degraded on intermittent flap).
	if st.Status == StatusDown || st.ConsecutiveFails >= hcfg.FailThreshold {
		st.Status = StatusDown
	} else {
		st.Status = StatusDegraded
	}
}

func formatProbeErrorZH(err error, isTCP bool) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrCoreNotRunning) {
		return "sing-box 内核未运行"
	}
	low := strings.ToLower(err.Error())
	prefix := ""
	if isTCP {
		prefix = "TCP "
	}
	switch {
	case strings.Contains(low, "context deadline exceeded"), strings.Contains(low, "client.timeout"), strings.Contains(low, "i/o timeout"):
		return prefix + "连接超时"
	case strings.Contains(low, "connection refused"):
		return prefix + "连接被拒绝"
	case strings.Contains(low, "no such host"):
		return prefix + "域名解析失败"
	case strings.Contains(low, "network is unreachable"), strings.Contains(low, "no route to host"):
		return prefix + "网络不可达"
	case strings.Contains(low, "connection reset"):
		return prefix + "连接被重置"
	case strings.Contains(low, "tls:"), strings.Contains(low, "x509:"), strings.Contains(low, "certificate"):
		return "TLS 握手或证书校验失败"
	case strings.Contains(low, "eof"):
		return "连接断开（请检查密码或 TLS 配置）"
	case strings.Contains(low, "proxyconnect"):
		return "代理通道连接失败"
	default:
		return err.Error()
	}
}

func (m *Monitor) evaluateEndpoints(ctx context.Context, expectedGen uint64) {
	type action struct {
		endpoint     config.Endpoint
		targetNodeID string
		fromNodeID   string
		eventType    string
		allDown      bool
	}

	m.mu.RLock()
	if m.paused || m.cfgGen != expectedGen {
		m.mu.RUnlock()
		return
	}
	cfg := m.cfg.Clone()
	nodeMap := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		nodeMap[n.ID] = n
	}

	var actions []action
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		queue := filterEnabledNodes(ep.NodeIDs, nodeMap)
		if len(queue) == 0 {
			continue
		}
		epSt := m.endpoints[ep.ID]
		if epSt == nil {
			continue
		}
		current := epSt.ActiveNodeID
		if !containsString(queue, current) {
			current = queue[0]
		}

		curHealth := m.nodeStatusLocked(current)
		curIdx := indexOf(queue, current)

		firstHealthy := ""
		firstHealthyIdx := -1
		firstNonDown := ""
		for idx, nid := range queue {
			st := m.nodeStatusLocked(nid)
			if st == StatusHealthy && firstHealthy == "" {
				firstHealthy = nid
				firstHealthyIdx = idx
			}
			if st != StatusDown && firstNonDown == "" {
				firstNonDown = nid
			}
		}

		// Case 1: All nodes bound to this endpoint are down.
		if firstNonDown == "" {
			if !epSt.AllDown || !epSt.AllDownAlerted {
				actions = append(actions, action{
					endpoint:   ep,
					fromNodeID: current,
					eventType:  notify.TypeAllDown,
					allDown:    true,
				})
			}
			continue
		}

		// Case 2: Endpoint was completely down and now at least one node is healthy again.
		if epSt.AllDown && firstHealthy != "" {
			actions = append(actions, action{
				endpoint:     ep,
				fromNodeID:   current,
				targetNodeID: firstHealthy,
				eventType:    notify.TypeRecovered,
			})
			continue
		}

		// Case 3: Active node is down -> fail over to next available node (overrides manual pin for HA).
		if curHealth == StatusDown {
			target := firstHealthy
			if target == "" {
				target = firstNonDown
			}
			if target != "" && target != current {
				actions = append(actions, action{
					endpoint:     ep,
					fromNodeID:   current,
					targetNodeID: target,
					eventType:    notify.TypeFailover,
				})
			}
			continue
		}

		// Case 4: Auto-recovery to a higher-priority healthy node (unless user manually pinned current node).
		if cfg.Health.AutoRecover && !epSt.ManualPinned && firstHealthy != "" && firstHealthyIdx < curIdx {
			actions = append(actions, action{
				endpoint:     ep,
				fromNodeID:   current,
				targetNodeID: firstHealthy,
				eventType:    notify.TypeRecovered,
			})
		}
	}
	m.mu.RUnlock()

	for _, act := range actions {
		if act.allDown {
			m.mu.Lock()
			if m.cfgGen != expectedGen {
				m.mu.Unlock()
				return
			}
			st := m.endpoints[act.endpoint.ID]
			shouldAlert := false
			if st != nil {
				st.AllDown = true
				st.ManualPinned = false
				if !st.AllDownAlerted {
					st.AllDownAlerted = true
					shouldAlert = true
				}
				st.LastSwitchAt = time.Now()
				st.LastSwitchMsg = "全部节点故障"
			}
			m.mu.Unlock()

			if shouldAlert && m.notifier != nil {
				title, msg := formatAllDownMessage(cfg.Language, act.endpoint)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeAllDown,
					Severity:   notify.SeverityCritical,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   nodeDisplayName(nodeMap, act.fromNodeID),
				}, cfg.Alerts)
			}
			continue
		}

		if m.switcher != nil {
			if err := m.switcher.SelectOutbound(ctx, act.endpoint.ID, act.targetNodeID); err != nil {
				continue
			}
		}

		fromName := nodeDisplayName(nodeMap, act.fromNodeID)
		toName := nodeDisplayName(nodeMap, act.targetNodeID)

		m.mu.Lock()
		if m.cfgGen != expectedGen {
			m.mu.Unlock()
			return
		}
		st := m.endpoints[act.endpoint.ID]
		if st != nil {
			st.ActiveNodeID = act.targetNodeID
			st.ManualPinned = false
			st.AllDown = false
			st.AllDownAlerted = false
			st.LastSwitchAt = time.Now()
			st.LastSwitchMsg = fmt.Sprintf("%s -> %s", fromName, toName)
		}
		m.mu.Unlock()

		if m.notifier != nil {
			if act.eventType == notify.TypeFailover {
				title, msg := formatFailoverMessage(cfg.Language, act.endpoint, fromName, toName)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeFailover,
					Severity:   notify.SeverityWarning,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   fromName,
					ToNode:     toName,
				}, cfg.Alerts)
			} else {
				title, msg := formatRecoveredMessage(cfg.Language, act.endpoint, fromName, toName)
				m.notifier.Emit(notify.Event{
					Type:       notify.TypeRecovered,
					Severity:   notify.SeverityInfo,
					Title:      title,
					Message:    msg,
					EndpointID: act.endpoint.ID,
					Port:       act.endpoint.Port,
					FromNode:   fromName,
					ToNode:     toName,
				}, cfg.Alerts)
			}
		}
	}
}

func (m *Monitor) nodeStatusLocked(nodeID string) string {
	if st, ok := m.nodes[nodeID]; ok && st != nil {
		return st.Status
	}
	return StatusUnknown
}

func formatFailoverMessage(_ string, ep config.Endpoint, fromName, toName string) (string, string) {
	return fmt.Sprintf("HS-PRX 节点故障转移 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：节点 %s 故障，已自动切换至 %s", ep.Name, ep.Port, fromName, toName)
}

func formatRecoveredMessage(_ string, ep config.Endpoint, fromName, toName string) (string, string) {
	return fmt.Sprintf("HS-PRX 节点已自动恢复 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：高优先级节点 %s 已恢复，已从 %s 自动切回", ep.Name, ep.Port, toName, fromName)
}

func formatAllDownMessage(_ string, ep config.Endpoint) (string, string) {
	return fmt.Sprintf("HS-PRX 严重告警：全部节点故障 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d) 绑定的全部 AnyTLS 节点均已故障，请检查节点状态或网络连接。", ep.Name, ep.Port)
}

func nodeDisplayName(nodes map[string]config.Node, id string) string {
	if n, ok := nodes[id]; ok && n.Name != "" {
		return n.Name
	}
	return id
}

func filterEnabledNodes(ids []string, nodes map[string]config.Node) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, ok := nodes[id]; ok && n.Enabled {
			out = append(out, id)
		}
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func indexOf(list []string, target string) int {
	for i, s := range list {
		if s == target {
			return i
		}
	}
	return -1
}
