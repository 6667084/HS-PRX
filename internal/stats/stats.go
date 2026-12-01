package stats

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

const (
	maxDaysRetained   = 365
	maxHoursRetained  = 72
	maxLiveSamples    = 60
	heatmapWeeks      = 52
	miniHeatmapDays   = 14
	flushInterval     = 30 * time.Second
	pollInterval      = 2 * time.Second
	persistedFileName = "stats.json"
)

type DayBucket struct {
	Date        string `json:"date"` // YYYY-MM-DD (local time)
	Upload      int64  `json:"upload_bytes"`
	Download    int64  `json:"download_bytes"`
	ProxyBytes  int64  `json:"proxy_bytes"`
	DirectBytes int64  `json:"direct_bytes"`
	Connections int64  `json:"connections"`
}

type HourBucket struct {
	Key      string `json:"key"` // YYYY-MM-DDTHH
	Upload   int64  `json:"upload_bytes"`
	Download int64  `json:"download_bytes"`
}

type NodeUsage struct {
	NodeID      string    `json:"node_id"`
	NodeName    string    `json:"node_name"`
	Upload      int64     `json:"upload_bytes"`
	Download    int64     `json:"download_bytes"`
	Total       int64     `json:"total_bytes"`
	Connections int64     `json:"connections"`
	LastUsedAt  time.Time `json:"last_used_at,omitempty"`
}

type EndpointUsage struct {
	EndpointID   string `json:"endpoint_id"`
	EndpointName string `json:"endpoint_name"`
	Upload       int64  `json:"upload_bytes"`
	Download     int64  `json:"download_bytes"`
	Total        int64  `json:"total_bytes"`
	Connections  int64  `json:"connections"`
}

type LiveSample struct {
	Timestamp   time.Time `json:"timestamp"`
	UpBPS       int64     `json:"up_bps"`
	DownBPS     int64     `json:"down_bps"`
	ActiveConns int       `json:"active_connections"`
}

type HeatmapCell struct {
	Date        string `json:"date"`
	Weekday     int    `json:"weekday"` // 0=Sun .. 6=Sat
	Upload      int64  `json:"upload_bytes"`
	Download    int64  `json:"download_bytes"`
	Total       int64  `json:"total_bytes"`
	Connections int64  `json:"connections"`
	Level       int    `json:"level"` // 0..4
}

type HourlyView struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Upload   int64  `json:"upload_bytes"`
	Download int64  `json:"download_bytes"`
	Total    int64  `json:"total_bytes"`
}

// Summary is a lightweight stats payload embedded into StatusSnapshot for popover & live status UI.
type Summary struct {
	UpBPS             int64         `json:"up_bps"`
	DownBPS           int64         `json:"down_bps"`
	ActiveConnections int           `json:"active_connections"`
	MemoryBytes       int64         `json:"memory_bytes"`
	TodayUpload       int64         `json:"today_upload"`
	TodayDownload     int64         `json:"today_download"`
	TodayTotal        int64         `json:"today_total"`
	TodayConnections  int64         `json:"today_connections"`
	TotalUpload       int64         `json:"total_upload"`
	TotalDownload     int64         `json:"total_download"`
	TotalBytes        int64         `json:"total_bytes"`
	ActiveDays        int           `json:"active_days"`
	CurrentStreakDays int           `json:"current_streak_days"`
	RecentHeatmap     []HeatmapCell `json:"recent_heatmap,omitempty"`
}

// Report is the full payload returned by GET /api/stats.
type Report struct {
	Summary
	Last7DaysBytes   int64           `json:"last_7d_bytes"`
	Last30DaysBytes  int64           `json:"last_30d_bytes"`
	TotalConnections int64           `json:"total_connections"`
	ProxyBytes       int64           `json:"proxy_bytes"`
	DirectBytes      int64           `json:"direct_bytes"`
	PeakDayDate      string          `json:"peak_day_date,omitempty"`
	PeakDayBytes     int64           `json:"peak_day_bytes"`
	Heatmap          []HeatmapCell   `json:"heatmap"`
	Hourly           []HourlyView    `json:"hourly"`
	Live             []LiveSample    `json:"live"`
	Nodes            []NodeUsage     `json:"nodes"`
	Endpoints        []EndpointUsage `json:"endpoints"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

type persistedStore struct {
	Version          int                       `json:"version"`
	TotalUpload      int64                     `json:"total_upload"`
	TotalDownload    int64                     `json:"total_download"`
	TotalConnections int64                     `json:"total_connections"`
	ProxyBytes       int64                     `json:"proxy_bytes"`
	DirectBytes      int64                     `json:"direct_bytes"`
	Days             map[string]*DayBucket     `json:"days"`
	Hours            map[string]*HourBucket    `json:"hours"`
	Nodes            map[string]*NodeUsage     `json:"nodes"`
	Endpoints        map[string]*EndpointUsage `json:"endpoints"`
}

type connTrack struct {
	upload     int64
	download   int64
	nodeID     string
	endpointID string
	isDirect   bool
}

type Collector struct {
	mu           sync.RWMutex
	saveMu       sync.Mutex
	filePath     string
	store        persistedStore
	dirty        bool
	lastFlushAt  time.Time
	nowFunc      func() time.Time
	getConfig    func() config.Config
	probeBytesFn func() (up int64, down int64)

	lastGen      uint64
	lastSampleAt time.Time
	lastTotalUp  int64
	lastTotalDn  int64
	seenConns    map[string]*connTrack

	upBPS       int64
	downBPS     int64
	activeConns int
	memoryBytes int64
	live        []LiveSample

	loopMu     sync.Mutex
	loopCancel context.CancelFunc
	onTick     func()
}

func NewCollector(dataDir string, getConfig func() config.Config) *Collector {
	filePath := ""
	if strings.TrimSpace(dataDir) != "" {
		filePath = filepath.Join(dataDir, persistedFileName)
	}
	c := &Collector{
		filePath:  filePath,
		nowFunc:   time.Now,
		getConfig: getConfig,
		seenConns: map[string]*connTrack{},
		store: persistedStore{
			Version:   1,
			Days:      map[string]*DayBucket{},
			Hours:     map[string]*HourBucket{},
			Nodes:     map[string]*NodeUsage{},
			Endpoints: map[string]*EndpointUsage{},
		},
	}
	c.load()
	return c
}

func (c *Collector) SetProbeBytesConsumer(fn func() (up int64, down int64)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.probeBytesFn = fn
}

func (c *Collector) SetOnTick(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onTick = fn
}

func (c *Collector) Start(ctx context.Context, core *singbox.Manager) {
	c.loopMu.Lock()
	if c.loopCancel != nil {
		c.loopCancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.loopCancel = cancel
	c.loopMu.Unlock()

	go func() {
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				c.Flush()
				return
			case <-ticker.C:
				c.pollOnce(runCtx, core)
			}
		}
	}()
}

func (c *Collector) Stop() {
	c.loopMu.Lock()
	if c.loopCancel != nil {
		c.loopCancel()
		c.loopCancel = nil
	}
	c.loopMu.Unlock()
	c.Flush()
}

func (c *Collector) pollOnce(ctx context.Context, core *singbox.Manager) {
	if core == nil {
		return
	}
	st := core.Status()
	clash := core.ClashClient()
	if !st.Running || clash == nil {
		c.RecordIdle()
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	snap, err := clash.GetConnections(reqCtx)
	cancel()
	if err != nil {
		return
	}
	var probeUp, probeDn int64
	c.mu.RLock()
	fn := c.probeBytesFn
	c.mu.RUnlock()
	if fn != nil {
		probeUp, probeDn = fn()
	}
	changed := c.Ingest(st.Generation, snap, probeUp, probeDn)

	c.mu.RLock()
	shouldFlush := c.dirty && time.Since(c.lastFlushAt) >= flushInterval
	cb := c.onTick
	c.mu.RUnlock()
	if shouldFlush {
		c.Flush()
	}
	if changed && cb != nil {
		cb()
	}
}

// RecordIdle zeroes live speed & active connection counters when core is stopped.
func (c *Collector) RecordIdle() {
	c.mu.Lock()
	c.upBPS = 0
	c.downBPS = 0
	c.activeConns = 0
	c.memoryBytes = 0
	c.seenConns = map[string]*connTrack{}
	c.mu.Unlock()
}

// Ingest processes one /connections snapshot from sing-box and returns true if meaningful stats changed.
func (c *Collector) Ingest(generation uint64, snap singbox.ConnectionsSnapshot, excludeUp, excludeDown int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFunc()
	dayKey := now.Format("2006-01-02")
	hourKey := now.Format("2006-01-02T15")

	elapsed := pollInterval.Seconds()
	if !c.lastSampleAt.IsZero() {
		dt := now.Sub(c.lastSampleAt).Seconds()
		if dt >= 0.25 && dt <= 60 {
			elapsed = dt
		}
	}

	var deltaUp, deltaDn int64
	if generation != c.lastGen || c.lastSampleAt.IsZero() {
		// New sing-box generation started; reset baseline cleanly without jumping.
		c.lastGen = generation
		c.lastTotalUp = snap.UploadTotal
		c.lastTotalDn = snap.DownloadTotal
		c.seenConns = map[string]*connTrack{}
		deltaUp = 0
		deltaDn = 0
	} else {
		if snap.UploadTotal >= c.lastTotalUp {
			deltaUp = snap.UploadTotal - c.lastTotalUp
		} else {
			deltaUp = snap.UploadTotal
		}
		if snap.DownloadTotal >= c.lastTotalDn {
			deltaDn = snap.DownloadTotal - c.lastTotalDn
		} else {
			deltaDn = snap.DownloadTotal
		}
		c.lastTotalUp = snap.UploadTotal
		c.lastTotalDn = snap.DownloadTotal
	}
	c.lastSampleAt = now

	// Subtract internal probe/speed-test traffic so probes never inflate user statistics.
	if excludeUp > 0 {
		if deltaUp > excludeUp {
			deltaUp -= excludeUp
		} else {
			deltaUp = 0
		}
	}
	if excludeDown > 0 {
		if deltaDn > excludeDown {
			deltaDn -= excludeDown
		} else {
			deltaDn = 0
		}
	}

	// Build name lookups from live config when available.
	nodeNames := map[string]string{}
	epNames := map[string]string{}
	if c.getConfig != nil {
		cfg := c.getConfig()
		for _, n := range cfg.Nodes {
			nodeNames[n.ID] = n.Name
		}
		for _, ep := range cfg.Endpoints {
			epNames[ep.ID] = ep.Name
		}
	}

	// Track per-connection breakdown (excluding hs-probe-in internal health/speed checks).
	activeUserConns := 0
	newUserConns := int64(0)
	var trackedProxyBytes, trackedDirectBytes int64
	activeIDs := make(map[string]struct{}, len(snap.Connections))

	for _, conn := range snap.Connections {
		if isProbeInbound(conn.Metadata.Type) {
			continue
		}
		activeUserConns++
		activeIDs[conn.ID] = struct{}{}

		nodeID, isDirect := parseChainTarget(conn.Chains)
		epID := parseEndpointID(conn.Metadata.Type)

		prev, exists := c.seenConns[conn.ID]
		var cDeltaUp, cDeltaDn int64
		if !exists {
			newUserConns++
			cDeltaUp = conn.Upload
			cDeltaDn = conn.Download
			c.seenConns[conn.ID] = &connTrack{
				upload:     conn.Upload,
				download:   conn.Download,
				nodeID:     nodeID,
				endpointID: epID,
				isDirect:   isDirect,
			}
		} else {
			if conn.Upload >= prev.upload {
				cDeltaUp = conn.Upload - prev.upload
			}
			if conn.Download >= prev.download {
				cDeltaDn = conn.Download - prev.download
			}
			prev.upload = conn.Upload
			prev.download = conn.Download
			if nodeID != "" {
				prev.nodeID = nodeID
			}
			if epID != "" {
				prev.endpointID = epID
			}
			prev.isDirect = isDirect
		}

		cDeltaTotal := cDeltaUp + cDeltaDn
		if cDeltaTotal > 0 {
			if isDirect {
				trackedDirectBytes += cDeltaTotal
			} else {
				trackedProxyBytes += cDeltaTotal
			}
		}

		if nodeID != "" && (cDeltaUp > 0 || cDeltaDn > 0 || !exists) {
			nu := c.store.Nodes[nodeID]
			if nu == nil {
				nu = &NodeUsage{NodeID: nodeID}
				c.store.Nodes[nodeID] = nu
			}
			if nm := nodeNames[nodeID]; nm != "" {
				nu.NodeName = nm
			} else if nu.NodeName == "" {
				nu.NodeName = nodeID
			}
			nu.Upload += cDeltaUp
			nu.Download += cDeltaDn
			nu.Total = nu.Upload + nu.Download
			if !exists {
				nu.Connections++
			}
			nu.LastUsedAt = now
		}

		if epID != "" && (cDeltaUp > 0 || cDeltaDn > 0 || !exists) {
			eu := c.store.Endpoints[epID]
			if eu == nil {
				eu = &EndpointUsage{EndpointID: epID}
				c.store.Endpoints[epID] = eu
			}
			if nm := epNames[epID]; nm != "" {
				eu.EndpointName = nm
			} else if eu.EndpointName == "" {
				eu.EndpointName = epID
			}
			eu.Upload += cDeltaUp
			eu.Download += cDeltaDn
			eu.Total = eu.Upload + eu.Download
			if !exists {
				eu.Connections++
			}
		}
	}

	// Prune closed connections from active tracking map.
	for id := range c.seenConns {
		if _, ok := activeIDs[id]; !ok {
			delete(c.seenConns, id)
		}
	}

	// Account for total bytes including short-lived connections that closed between polls.
	deltaTotal := deltaUp + deltaDn
	trackedTotal := trackedProxyBytes + trackedDirectBytes
	untracked := deltaTotal - trackedTotal
	if untracked > 0 {
		// Attribute short-lived untracked bytes to proxy by default when no direct split is known.
		trackedProxyBytes += untracked
	}

	// If traffic flowed via short-lived connections without being caught open in /connections,
	// count at least 1 logical connection for the active window.
	if newUserConns == 0 && deltaTotal > 0 {
		newUserConns = 1
	}

	if deltaUp > 0 || deltaDn > 0 || newUserConns > 0 {
		c.store.TotalUpload += deltaUp
		c.store.TotalDownload += deltaDn
		c.store.TotalConnections += newUserConns
		c.store.ProxyBytes += trackedProxyBytes
		c.store.DirectBytes += trackedDirectBytes

		db := c.store.Days[dayKey]
		if db == nil {
			db = &DayBucket{Date: dayKey}
			c.store.Days[dayKey] = db
		}
		db.Upload += deltaUp
		db.Download += deltaDn
		db.ProxyBytes += trackedProxyBytes
		db.DirectBytes += trackedDirectBytes
		db.Connections += newUserConns

		hb := c.store.Hours[hourKey]
		if hb == nil {
			hb = &HourBucket{Key: hourKey}
			c.store.Hours[hourKey] = hb
		}
		hb.Upload += deltaUp
		hb.Download += deltaDn

		c.pruneLocked(now)
		c.dirty = true
	}

	upBPS := int64(math.Round(float64(deltaUp) / elapsed))
	downBPS := int64(math.Round(float64(deltaDn) / elapsed))
	prevUp, prevDn, prevActive := c.upBPS, c.downBPS, c.activeConns
	c.upBPS = upBPS
	c.downBPS = downBPS
	c.activeConns = activeUserConns
	c.memoryBytes = snap.Memory

	c.live = append(c.live, LiveSample{
		Timestamp:   now,
		UpBPS:       upBPS,
		DownBPS:     downBPS,
		ActiveConns: activeUserConns,
	})
	if len(c.live) > maxLiveSamples {
		c.live = c.live[len(c.live)-maxLiveSamples:]
	}

	return deltaTotal > 0 || newUserConns > 0 || prevUp != upBPS || prevDn != downBPS || prevActive != activeUserConns
}

func (c *Collector) Summary() Summary {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.buildSummaryLocked(c.nowFunc())
}

func (c *Collector) Report() Report {
	c.mu.RLock()
	defer c.mu.RUnlock()

	now := c.nowFunc()
	sum := c.buildSummaryLocked(now)
	heatmap, peakDate, peakBytes := c.buildHeatmapLocked(now, heatmapWeeks)

	var last7, last30 int64
	for i := 0; i < 30; i++ {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		if b := c.store.Days[d]; b != nil {
			tot := b.Upload + b.Download
			last30 += tot
			if i < 7 {
				last7 += tot
			}
		}
	}

	hourly := make([]HourlyView, 0, 24)
	curHour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
	for i := 23; i >= 0; i-- {
		t := curHour.Add(-time.Duration(i) * time.Hour)
		k := t.Format("2006-01-02T15")
		hv := HourlyView{
			Key:   k,
			Label: t.Format("15:00"),
		}
		if b := c.store.Hours[k]; b != nil {
			hv.Upload = b.Upload
			hv.Download = b.Download
			hv.Total = b.Upload + b.Download
		}
		hourly = append(hourly, hv)
	}

	// Refresh latest display names from live config.
	nodeNames := map[string]string{}
	epNames := map[string]string{}
	if c.getConfig != nil {
		cfg := c.getConfig()
		for _, n := range cfg.Nodes {
			nodeNames[n.ID] = n.Name
		}
		for _, ep := range cfg.Endpoints {
			epNames[ep.ID] = ep.Name
		}
	}

	nodes := make([]NodeUsage, 0, len(c.store.Nodes))
	for _, nu := range c.store.Nodes {
		cp := *nu
		if nm := nodeNames[cp.NodeID]; nm != "" {
			cp.NodeName = nm
		}
		cp.Total = cp.Upload + cp.Download
		nodes = append(nodes, cp)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Total != nodes[j].Total {
			return nodes[i].Total > nodes[j].Total
		}
		return nodes[i].Connections > nodes[j].Connections
	})

	endpoints := make([]EndpointUsage, 0, len(c.store.Endpoints))
	for _, eu := range c.store.Endpoints {
		cp := *eu
		if nm := epNames[cp.EndpointID]; nm != "" {
			cp.EndpointName = nm
		}
		cp.Total = cp.Upload + cp.Download
		endpoints = append(endpoints, cp)
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].Total != endpoints[j].Total {
			return endpoints[i].Total > endpoints[j].Total
		}
		return endpoints[i].Connections > endpoints[j].Connections
	})

	liveCopy := make([]LiveSample, len(c.live))
	copy(liveCopy, c.live)

	return Report{
		Summary:          sum,
		Last7DaysBytes:   last7,
		Last30DaysBytes:  last30,
		TotalConnections: c.store.TotalConnections,
		ProxyBytes:       c.store.ProxyBytes,
		DirectBytes:      c.store.DirectBytes,
		PeakDayDate:      peakDate,
		PeakDayBytes:     peakBytes,
		Heatmap:          heatmap,
		Hourly:           hourly,
		Live:             liveCopy,
		Nodes:            nodes,
		Endpoints:        endpoints,
		UpdatedAt:        now,
	}
}

func (c *Collector) Reset() error {
	c.mu.Lock()
	c.store = persistedStore{
		Version:   1,
		Days:      map[string]*DayBucket{},
		Hours:     map[string]*HourBucket{},
		Nodes:     map[string]*NodeUsage{},
		Endpoints: map[string]*EndpointUsage{},
	}
	c.live = nil
	c.seenConns = map[string]*connTrack{}
	c.dirty = true
	c.mu.Unlock()
	return c.Flush()
}

func (c *Collector) Flush() error {
	c.mu.RLock()
	if !c.dirty || c.filePath == "" {
		c.mu.RUnlock()
		return nil
	}
	raw, err := json.MarshalIndent(c.store, "", "  ")
	path := c.filePath
	c.mu.RUnlock()
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stats-tmp-*")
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
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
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

	c.mu.Lock()
	c.dirty = false
	c.lastFlushAt = time.Now()
	c.mu.Unlock()
	return nil
}

func (c *Collector) load() {
	if c.filePath == "" {
		return
	}
	raw, err := os.ReadFile(c.filePath)
	if err != nil {
		return
	}
	var loaded persistedStore
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return
	}
	if loaded.Days == nil {
		loaded.Days = map[string]*DayBucket{}
	}
	if loaded.Hours == nil {
		loaded.Hours = map[string]*HourBucket{}
	}
	if loaded.Nodes == nil {
		loaded.Nodes = map[string]*NodeUsage{}
	}
	if loaded.Endpoints == nil {
		loaded.Endpoints = map[string]*EndpointUsage{}
	}
	c.store = loaded
}

func (c *Collector) pruneLocked(now time.Time) {
	minDay := now.AddDate(0, 0, -maxDaysRetained).Format("2006-01-02")
	for k := range c.store.Days {
		if k < minDay {
			delete(c.store.Days, k)
		}
	}
	minHour := now.Add(-time.Duration(maxHoursRetained) * time.Hour).Format("2006-01-02T15")
	for k := range c.store.Hours {
		if k < minHour {
			delete(c.store.Hours, k)
		}
	}
}

func (c *Collector) buildSummaryLocked(now time.Time) Summary {
	todayKey := now.Format("2006-01-02")
	var todayUp, todayDn, todayConns int64
	if b := c.store.Days[todayKey]; b != nil {
		todayUp = b.Upload
		todayDn = b.Download
		todayConns = b.Connections
	}

	activeDays := 0
	for _, b := range c.store.Days {
		if b != nil && (b.Upload+b.Download > 0 || b.Connections > 0) {
			activeDays++
		}
	}

	streak := 0
	cursor := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// If today has no usage yet, allow streak ending yesterday.
	if b := c.store.Days[cursor.Format("2006-01-02")]; b == nil || (b.Upload+b.Download == 0 && b.Connections == 0) {
		cursor = cursor.AddDate(0, 0, -1)
	}
	for i := 0; i < maxDaysRetained; i++ {
		k := cursor.AddDate(0, 0, -i).Format("2006-01-02")
		b := c.store.Days[k]
		if b != nil && (b.Upload+b.Download > 0 || b.Connections > 0) {
			streak++
		} else {
			break
		}
	}

	fullHeat, _, _ := c.buildHeatmapLocked(now, heatmapWeeks)
	miniStart := len(fullHeat) - miniHeatmapDays
	if miniStart < 0 {
		miniStart = 0
	}
	mini := make([]HeatmapCell, len(fullHeat)-miniStart)
	copy(mini, fullHeat[miniStart:])

	return Summary{
		UpBPS:             c.upBPS,
		DownBPS:           c.downBPS,
		ActiveConnections: c.activeConns,
		MemoryBytes:       c.memoryBytes,
		TodayUpload:       todayUp,
		TodayDownload:     todayDn,
		TodayTotal:        todayUp + todayDn,
		TodayConnections:  todayConns,
		TotalUpload:       c.store.TotalUpload,
		TotalDownload:     c.store.TotalDownload,
		TotalBytes:        c.store.TotalUpload + c.store.TotalDownload,
		ActiveDays:        activeDays,
		CurrentStreakDays: streak,
		RecentHeatmap:     mini,
	}
}

func (c *Collector) buildHeatmapLocked(now time.Time, weeks int) ([]HeatmapCell, string, int64) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// Align start date to Sunday (weeks-1) full weeks before the Sunday of today's week.
	thisSunday := today.AddDate(0, 0, -int(today.Weekday()))
	startDate := thisSunday.AddDate(0, 0, -(weeks-1)*7)

	totalDays := int(today.Sub(startDate).Hours()/24) + 1
	cells := make([]HeatmapCell, 0, totalDays)
	var nonZero []int64
	var peakBytes int64
	peakDate := ""

	for i := 0; i < totalDays; i++ {
		d := startDate.AddDate(0, 0, i)
		k := d.Format("2006-01-02")
		cell := HeatmapCell{
			Date:    k,
			Weekday: int(d.Weekday()),
		}
		if b := c.store.Days[k]; b != nil {
			cell.Upload = b.Upload
			cell.Download = b.Download
			cell.Total = b.Upload + b.Download
			cell.Connections = b.Connections
			if cell.Total > 0 {
				nonZero = append(nonZero, cell.Total)
				if cell.Total > peakBytes {
					peakBytes = cell.Total
					peakDate = k
				}
			}
		}
		cells = append(cells, cell)
	}

	// Compute smooth quantile thresholds for levels 1..4.
	var q1, q2, q3 int64
	if len(nonZero) > 0 {
		sort.Slice(nonZero, func(i, j int) bool { return nonZero[i] < nonZero[j] })
		if len(nonZero) < 4 {
			q1 = peakBytes / 4
			q2 = peakBytes / 2
			q3 = (peakBytes * 3) / 4
		} else {
			q1 = nonZero[len(nonZero)/4]
			q2 = nonZero[len(nonZero)/2]
			q3 = nonZero[(len(nonZero)*3)/4]
		}
		for i := range cells {
			v := cells[i].Total
			if v <= 0 {
				if cells[i].Connections > 0 {
					cells[i].Level = 1
				} else {
					cells[i].Level = 0
				}
				continue
			}
			switch {
			case v >= q3 && v > 0:
				cells[i].Level = 4
			case v >= q2 && v > 0:
				cells[i].Level = 3
			case v >= q1 && v > 0:
				cells[i].Level = 2
			default:
				cells[i].Level = 1
			}
		}
	}

	return cells, peakDate, peakBytes
}

func isProbeInbound(metaType string) bool {
	return strings.HasSuffix(metaType, "/"+singbox.TagProbeIn) || metaType == singbox.TagProbeIn
}

func parseEndpointID(metaType string) string {
	idx := strings.Index(metaType, "/ep-")
	if idx < 0 {
		return ""
	}
	return metaType[idx+4:]
}

func parseChainTarget(chains []string) (nodeID string, isDirect bool) {
	for _, ch := range chains {
		if strings.HasPrefix(ch, "node-") {
			return strings.TrimPrefix(ch, "node-"), false
		}
		if ch == singbox.TagDirect {
			isDirect = true
		}
	}
	return "", isDirect
}
