package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

var ErrCoreNotRunning = errors.New("sing-box core is not running")

type NodeStatus struct {
	NodeID           string    `json:"node_id"`
	Status           string    `json:"status"`
	LatencyMS        int64     `json:"latency_ms"`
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

type Switcher interface {
	SelectOutbound(ctx context.Context, endpointID, nodeID string) error
}

// SingboxProber probes each AnyTLS node through sing-box's internal authenticated probe inbound.
type SingboxProber struct {
	Manager *singbox.Manager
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
		return 0, fmt.Errorf("probe read body: %w", readErr)
	}
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("probe HTTP %d", resp.StatusCode)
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
		return fmt.Errorf("endpoint %q not found", endpointID)
	}
	if !nodeOK || !node.Enabled {
		return fmt.Errorf("node %q not found or disabled", nodeID)
	}
	if !containsString(ep.NodeIDs, nodeID) {
		return fmt.Errorf("node %q is not bound to endpoint %q", nodeID, endpointID)
	}
	if m.switcher != nil {
		if err := m.switcher.SelectOutbound(ctx, endpointID, nodeID); err != nil {
			return err
		}
	}

	m.mu.Lock()
	if m.paused || m.cfgGen != gen {
		m.mu.Unlock()
		return errors.New("core reloaded during manual selection; retry")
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
	st.LastSwitchMsg = fmt.Sprintf("manual -> %s", node.Name)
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

// ProbeNode probes a single node immediately and re-evaluates affected endpoints.
func (m *Monitor) ProbeNode(ctx context.Context, nodeID string) (NodeStatus, error) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()

	m.mu.RLock()
	if m.paused {
		m.mu.RUnlock()
		return NodeStatus{}, ErrCoreNotRunning
	}
	cfg := m.cfg.Clone()
	gen := m.cfgGen
	n, ok := cfg.FindNode(nodeID)
	m.mu.RUnlock()
	if !ok {
		return NodeStatus{}, fmt.Errorf("node %q not found", nodeID)
	}
	if !n.Enabled {
		return NodeStatus{}, fmt.Errorf("node %q is disabled", nodeID)
	}

	timeout := time.Duration(cfg.Health.TimeoutMS) * time.Millisecond
	ms, err := m.prober.Probe(ctx, n.ID, cfg.Health.ProbeURL, timeout)
	if isIgnorableProbeErr(ctx, err) {
		return NodeStatus{NodeID: nodeID, Status: StatusUnknown}, err
	}

	m.recordProbeResult(n.ID, ms, err, cfg.Health, gen)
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
	return st, err
}

// ProbeAll probes every enabled node with bounded concurrency and evaluates failover/recovery.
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
	type res struct {
		id  string
		ms  int64
		err error
	}
	results := make([]res, len(enabled))
	sem := make(chan struct{}, maxProbeConcurrency)
	var wg sync.WaitGroup
	for i, n := range enabled {
		wg.Add(1)
		go func(idx int, nodeID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = res{id: nodeID, err: ctx.Err()}
				return
			}
			ms, err := m.prober.Probe(ctx, nodeID, cfg.Health.ProbeURL, timeout)
			results[idx] = res{id: nodeID, ms: ms, err: err}
		}(i, n.ID)
	}
	wg.Wait()

	// Discard stale batch if caller canceled, core stopped, or config reloaded mid-probe.
	if ctx.Err() != nil {
		return m.NodeStatuses()
	}

	appliedAny := false
	for _, r := range results {
		if isIgnorableProbeErr(ctx, r.err) {
			continue
		}
		m.recordProbeResult(r.id, r.ms, r.err, cfg.Health, gen)
		appliedAny = true
	}
	if !appliedAny {
		return m.NodeStatuses()
	}

	m.evaluateEndpoints(ctx, gen)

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

func (m *Monitor) recordProbeResult(nodeID string, latencyMS int64, err error, hcfg config.HealthConfig, expectedGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paused || m.cfgGen != expectedGen {
		return
	}
	st, ok := m.nodes[nodeID]
	if !ok || st == nil {
		// Node was deleted concurrently; never resurrect it.
		return
	}
	now := time.Now()
	st.LastCheckedAt = now

	if err == nil {
		st.ConsecutiveFails = 0
		st.ConsecutiveOK++
		st.LatencyMS = latencyMS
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
	st.LastError = err.Error()
	// Hysteresis protection: a node already marked Down MUST stay Down until RecoverThreshold
	// consecutive successes are reached (never downgrade Down -> Degraded on intermittent flap).
	if st.Status == StatusDown || st.ConsecutiveFails >= hcfg.FailThreshold {
		st.Status = StatusDown
	} else {
		st.Status = StatusDegraded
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
				st.LastSwitchMsg = "all nodes down"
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

func formatFailoverMessage(lang string, ep config.Endpoint, fromName, toName string) (string, string) {
	if lang == "en" {
		return fmt.Sprintf("HS-PRX Failover (:%d)", ep.Port),
			fmt.Sprintf("Endpoint %s (:%d): %s failed, switched to %s", ep.Name, ep.Port, fromName, toName)
	}
	return fmt.Sprintf("HS-PRX 节点故障转移 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：节点 %s 故障，已自动切换至 %s", ep.Name, ep.Port, fromName, toName)
}

func formatRecoveredMessage(lang string, ep config.Endpoint, fromName, toName string) (string, string) {
	if lang == "en" {
		return fmt.Sprintf("HS-PRX Node Recovered (:%d)", ep.Port),
			fmt.Sprintf("Endpoint %s (:%d): higher-priority node %s recovered (from %s)", ep.Name, ep.Port, toName, fromName)
	}
	return fmt.Sprintf("HS-PRX 节点已自动恢复 (:%d)", ep.Port),
		fmt.Sprintf("端口 %s (:%d)：高优先级节点 %s 已恢复，已从 %s 自动切回", ep.Name, ep.Port, toName, fromName)
}

func formatAllDownMessage(lang string, ep config.Endpoint) (string, string) {
	if lang == "en" {
		return fmt.Sprintf("HS-PRX Critical: All Nodes Down (:%d)", ep.Port),
			fmt.Sprintf("Endpoint %s (:%d) has no healthy AnyTLS nodes remaining. Check upstream servers or network.", ep.Name, ep.Port)
	}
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
