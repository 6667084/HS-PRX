package app

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

// listenAddrPollInterval is how often local addresses are re-checked while at least one proxy
// port waits for its listen address. Nothing is polled when no port is waiting.
const listenAddrPollInterval = 15 * time.Second

// listenGuard keeps proxy ports whose listen address is not (yet) assigned to any local
// interface out of the configuration handed to the core. Binding such an address fails and
// would stop the whole core, so every other port would go down too. Typical case: at boot
// HS-PRX starts before Docker has created docker0 and a port listens on 172.17.0.1.
type listenGuard struct {
	mu sync.Mutex
	// localAddrs lists the addresses currently assigned to local interfaces (injectable).
	localAddrs func() (map[netip.Addr]struct{}, error)
	// bindCheck verifies that addr:port can be bound right now before a reload is attempted, so
	// an address that appeared but is still unusable never takes the running core down.
	bindCheck func(addr netip.Addr, port int) error
	interval  time.Duration
	// onAppear replaces the default reload when a waiting address shows up (tests only).
	onAppear func(ids []string)

	skipped    map[string]skippedListen // endpoint ID -> waiting port
	pollCancel context.CancelFunc
}

type skippedListen struct {
	Addr netip.Addr
	Port int
	Name string
}

func newListenGuard() *listenGuard {
	return &listenGuard{
		localAddrs: systemLocalAddrs,
		bindCheck:  tcpBindCheck,
		interval:   listenAddrPollInterval,
		skipped:    map[string]skippedListen{},
	}
}

// systemLocalAddrs returns every address assigned to a local interface, including interfaces
// that are administratively down (an address on a down bridge can still be bound).
func systemLocalAddrs() (map[netip.Addr]struct{}, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	out := make(map[netip.Addr]struct{}, len(addrs))
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if addr, ok := netip.AddrFromSlice(ip); ok {
			out[addr.Unmap()] = struct{}{}
		}
	}
	return out, nil
}

func tcpBindCheck(addr netip.Addr, port int) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(addr.String(), strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return ln.Close()
}

// specificListenAddr returns the address a proxy port listens on when that address must exist
// on a local interface before it can be bound: a concrete IP that is neither loopback nor a
// wildcard. Loopback and wildcard listeners are always bindable and never skipped.
func specificListenAddr(listen string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(listen))
	if err != nil {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsUnspecified() {
		return netip.Addr{}, false
	}
	return addr.WithZone(""), true
}

// missingListenEndpoints returns the enabled proxy ports whose specific listen address is not
// present in local.
func missingListenEndpoints(cfg config.Config, local map[netip.Addr]struct{}) map[string]skippedListen {
	out := map[string]skippedListen{}
	for _, ep := range cfg.Endpoints {
		if !ep.Enabled {
			continue
		}
		addr, ok := specificListenAddr(ep.Listen)
		if !ok {
			continue
		}
		if _, present := local[addr]; present {
			continue
		}
		out[ep.ID] = skippedListen{Addr: addr, Port: ep.Port, Name: ep.Name}
	}
	return out
}

// filter returns cfg with every port whose listen address is missing disabled (so the core
// neither binds it nor routes for it) together with those ports. A port that is already waiting
// keeps waiting until its address exists AND can be bound: when several waiting addresses show
// up at once, one that is still occupied must not be handed back to the core, where its bind
// failure would stop every other port. Ports the running core already serves are never
// bind-checked (the core itself holds them). When local addresses cannot be read the
// configuration is returned unchanged, exactly as before this guard existed.
func (g *listenGuard) filter(cfg config.Config) (config.Config, map[string]skippedListen) {
	g.mu.Lock()
	lister := g.localAddrs
	bind := g.bindCheck
	waiting := make(map[string]struct{}, len(g.skipped))
	for id := range g.skipped {
		waiting[id] = struct{}{}
	}
	g.mu.Unlock()
	if lister == nil {
		return cfg, nil
	}
	local, err := lister()
	if err != nil {
		return cfg, nil
	}
	missing := missingListenEndpoints(cfg, local)
	if bind != nil && len(waiting) > 0 {
		for _, ep := range cfg.Endpoints {
			if _, wasWaiting := waiting[ep.ID]; !wasWaiting || !ep.Enabled {
				continue
			}
			if _, stillMissing := missing[ep.ID]; stillMissing {
				continue
			}
			addr, ok := specificListenAddr(ep.Listen)
			if !ok {
				continue
			}
			if bind(addr, ep.Port) != nil {
				missing[ep.ID] = skippedListen{Addr: addr, Port: ep.Port, Name: ep.Name}
			}
		}
	}
	if len(missing) == 0 {
		return cfg, nil
	}
	view := cfg.Clone()
	for i := range view.Endpoints {
		if _, skip := missing[view.Endpoints[i].ID]; skip {
			view.Endpoints[i].Enabled = false
		}
	}
	return view, missing
}

// record stores the current set of waiting ports and returns the ones that were not waiting
// before (so each outage is announced once).
func (g *listenGuard) record(missing map[string]skippedListen) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var fresh []string
	for id, s := range missing {
		if prev, ok := g.skipped[id]; !ok || prev.Addr != s.Addr || prev.Port != s.Port {
			fresh = append(fresh, id)
		}
	}
	sort.Strings(fresh)
	g.skipped = make(map[string]skippedListen, len(missing))
	for id, s := range missing {
		g.skipped[id] = s
	}
	return fresh
}

func (g *listenGuard) isSkipped(endpointID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.skipped[endpointID]
	return ok
}

// appeared returns the waiting ports whose address is now assigned locally and bindable.
func (g *listenGuard) appeared() []string {
	g.mu.Lock()
	lister := g.localAddrs
	bind := g.bindCheck
	waiting := make(map[string]skippedListen, len(g.skipped))
	for id, s := range g.skipped {
		waiting[id] = s
	}
	g.mu.Unlock()
	if len(waiting) == 0 || lister == nil {
		return nil
	}
	local, err := lister()
	if err != nil {
		return nil
	}
	var ids []string
	for id, s := range waiting {
		if _, present := local[s.Addr]; !present {
			continue
		}
		if bind != nil && bind(s.Addr, s.Port) != nil {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// coreConfigLocked returns the configuration to hand to the core. Ports whose listen address
// is missing are left out and announced once, and the address poller is armed while any port
// is waiting (and stopped otherwise). Callers hold e.lifeMu.
func (e *Engine) coreConfigLocked(cfg config.Config) config.Config {
	view, missing := e.listen.filter(cfg)
	e.mu.RLock()
	effRemote := e.effectiveRemoteDNSLocked(view)
	effDirect := e.effectiveDirectDNSLocked(view)
	e.mu.RUnlock()
	if effRemote != "" && effRemote != view.DNS.RemoteDNS {
		view.DNS.RemoteDNS = effRemote
	}
	if effDirect != "" && effDirect != view.DNS.DirectDNS {
		applyDirectRuntimeView(&view, effDirect)
	}
	fresh := e.listen.record(missing)
	for _, id := range fresh {
		s := missing[id]
		e.notifier.Emit(notify.Event{
			Type:       notify.TypeSystem,
			Severity:   notify.SeverityWarning,
			Title:      "HS-PRX 代理端口暂未监听",
			Message:    fmt.Sprintf("端口「%s」的监听地址 %s 当前不在本机任何网卡上（例如 Docker 尚未启动、docker0 网桥还未创建），已暂时跳过该端口（:%d），其余端口照常工作；地址出现后会自动开始监听。", s.Name, s.Addr, s.Port),
			EndpointID: id,
			Port:       s.Port,
		}, cfg.Alerts)
	}
	e.armListenPoller(len(missing) > 0)
	return view
}

// armListenPoller starts the light address poller when ports are waiting and stops it when
// none are.
func (e *Engine) armListenPoller(active bool) {
	g := e.listen
	g.mu.Lock()
	defer g.mu.Unlock()
	if !active {
		if g.pollCancel != nil {
			g.pollCancel()
			g.pollCancel = nil
		}
		return
	}
	if g.pollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(e.baseContext())
	g.pollCancel = cancel
	interval := g.interval
	if interval <= 0 {
		interval = listenAddrPollInterval
	}
	go e.pollListenAddrs(ctx, interval)
}

func (e *Engine) pollListenAddrs(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return
		}
		if ids := e.listen.appeared(); len(ids) > 0 {
			e.handleListenAddrsAppeared(ids)
		}
	}
}

// handleListenAddrsAppeared reloads the running core once a waiting address exists, then
// announces the ports that are listening now. A stopped core (by the user or during shutdown)
// is never started from here.
func (e *Engine) handleListenAddrsAppeared(ids []string) {
	e.listen.mu.Lock()
	hook := e.listen.onAppear
	before := make(map[string]skippedListen, len(ids))
	for _, id := range ids {
		if s, ok := e.listen.skipped[id]; ok {
			before[id] = s
		}
	}
	e.listen.mu.Unlock()
	if hook != nil {
		hook(ids)
		return
	}
	if err := e.ReloadCoreIfRunning(e.baseContext()); err != nil {
		return
	}
	alerts := e.Config().Alerts
	for _, id := range ids {
		s, ok := before[id]
		if !ok || e.listen.isSkipped(id) {
			continue
		}
		e.notifier.Emit(notify.Event{
			Type:       notify.TypeSystem,
			Severity:   notify.SeverityInfo,
			Title:      "HS-PRX 代理端口已开始监听",
			Message:    fmt.Sprintf("端口「%s」的监听地址 %s 已出现，已开始监听 :%d。", s.Name, s.Addr, s.Port),
			EndpointID: id,
			Port:       s.Port,
		}, alerts)
	}
}
