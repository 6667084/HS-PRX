package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
)

type Server struct {
	engine *app.Engine
	uiFS   fs.FS
	http   *http.Server
	ln     net.Listener
	addr   string
}

func NewServer(engine *app.Engine, uiFS fs.FS) *Server {
	s := &Server{
		engine: engine,
		uiFS:   uiFS,
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	s.http = &http.Server{
		Handler:           s.authMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) Start(listenAddr string) (string, error) {
	if listenAddr == "" {
		listenAddr = s.engine.Config().API.Listen
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", fmt.Errorf("listen API %s: %w", listenAddr, err)
	}
	s.ln = ln
	s.addr = ln.Addr().String()
	go func() {
		_ = s.http.Serve(ln)
	}()
	return s.addr, nil
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) URL() string {
	return "http://" + s.addr
}

func (s *Server) Shutdown(ctx context.Context) error {
	if s.http == nil {
		return nil
	}
	return s.http.Shutdown(ctx)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		token := strings.TrimSpace(s.engine.Config().API.Token)
		if token != "" {
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if auth == "" {
				auth = r.URL.Query().Get("token")
			}
			if subtle.ConstantTimeCompare([]byte(auth), []byte(token)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("PUT /api/language", s.handlePutLanguage)

	mux.HandleFunc("GET /api/nodes", s.handleListNodes)
	mux.HandleFunc("POST /api/nodes", s.handleAddNode)
	mux.HandleFunc("PUT /api/nodes/{id}", s.handleUpdateNode)
	mux.HandleFunc("DELETE /api/nodes/{id}", s.handleDeleteNode)
	mux.HandleFunc("GET /api/nodes/{id}/uri", s.handleNodeURI)
	mux.HandleFunc("POST /api/nodes/import", s.handleImportNodes)
	mux.HandleFunc("POST /api/nodes/probe", s.handleProbeNodes)

	mux.HandleFunc("GET /api/endpoints", s.handleListEndpoints)
	mux.HandleFunc("POST /api/endpoints", s.handleAddEndpoint)
	mux.HandleFunc("PUT /api/endpoints/{id}", s.handleUpdateEndpoint)
	mux.HandleFunc("DELETE /api/endpoints/{id}", s.handleDeleteEndpoint)
	mux.HandleFunc("POST /api/endpoints/{id}/select", s.handleSelectEndpointNode)

	mux.HandleFunc("GET /api/routing", s.handleGetRouting)
	mux.HandleFunc("PUT /api/routing", s.handlePutRouting)

	mux.HandleFunc("GET /api/health-config", s.handleGetHealthConfig)
	mux.HandleFunc("PUT /api/health-config", s.handlePutHealthConfig)

	mux.HandleFunc("GET /api/alerts", s.handleGetAlerts)
	mux.HandleFunc("PUT /api/alerts", s.handlePutAlerts)
	mux.HandleFunc("POST /api/alerts/test", s.handleTestAlert)

	mux.HandleFunc("GET /api/updates", s.handleGetUpdates)
	mux.HandleFunc("PUT /api/updates", s.handlePutUpdates)
	mux.HandleFunc("POST /api/updates/core", s.handleRunCoreUpdate)
	mux.HandleFunc("POST /api/updates/rules", s.handleRunRulesUpdate)

	mux.HandleFunc("POST /api/core/start", s.handleCoreStart)
	mux.HandleFunc("POST /api/core/stop", s.handleCoreStop)
	mux.HandleFunc("POST /api/core/restart", s.handleCoreRestart)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("GET /api/events", s.handleEvents)

	if s.uiFS != nil {
		fileServer := http.FileServer(http.FS(s.uiFS))
		mux.Handle("/", fileServer)
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Status())
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Config())
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var next config.Config
	if err := decodeJSON(r, &next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		*c = next
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handlePutLanguage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Language string `json:"language"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Language != "zh" && req.Language != "en" {
		writeError(w, http.StatusBadRequest, "language must be zh or en")
		return
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Language = req.Language
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"language": req.Language})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Status().Nodes)
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		config.Node
		BindEndpointID string `json:"bind_endpoint_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	node := req.Node
	if node.ID == "" {
		node.ID = config.NewID("node")
	}
	node.Enabled = true
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Nodes = append(c.Nodes, node)
		if req.BindEndpointID != "" {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == req.BindEndpointID {
					c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, node.ID)
				}
			}
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	node.Password = ""
	writeJSON(w, http.StatusCreated, node)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req config.Node
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var updated config.Node
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		for i := range c.Nodes {
			if c.Nodes[i].ID == id {
				req.ID = id
				if req.Password == "" {
					req.Password = c.Nodes[i].Password
				}
				c.Nodes[i] = req
				updated = req
				return nil
			}
		}
		return fmt.Errorf("node %q not found", id)
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated.Password = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		idx := -1
		for i, n := range c.Nodes {
			if n.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("node %q not found", id)
		}
		c.Nodes = append(c.Nodes[:idx], c.Nodes[idx+1:]...)
		for i := range c.Endpoints {
			filtered := make([]string, 0, len(c.Endpoints[i].NodeIDs))
			for _, nid := range c.Endpoints[i].NodeIDs {
				if nid != id {
					filtered = append(filtered, nid)
				}
			}
			c.Endpoints[i].NodeIDs = filtered
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleNodeURI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.engine.Config().FindNode(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"id":  n.ID,
		"uri": config.FormatAnyTLSURI(n),
	})
}

func (s *Server) handleImportNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input          string `json:"input"`
		URL            string `json:"url"`
		BindEndpointID string `json:"bind_endpoint_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var parsed []config.Node
	var err error
	if strings.TrimSpace(req.URL) != "" {
		parsed, err = config.FetchSubscription(r.Context(), req.URL, &http.Client{Timeout: 20 * time.Second})
	} else {
		trimmed := strings.TrimSpace(req.Input)
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			parsed, err = config.FetchSubscription(r.Context(), trimmed, &http.Client{Timeout: 20 * time.Second})
		} else {
			parsed, err = config.ParseNodesInput(trimmed)
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	_, err = s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Nodes = append(c.Nodes, parsed...)
		if req.BindEndpointID != "" {
			for i := range c.Endpoints {
				if c.Endpoints[i].ID == req.BindEndpointID {
					for _, n := range parsed {
						c.Endpoints[i].NodeIDs = append(c.Endpoints[i].NodeIDs, n.ID)
					}
				}
			}
		}
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	out := make([]config.Node, len(parsed))
	for i, n := range parsed {
		n.Password = ""
		out[i] = n
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"count": len(out),
		"nodes": out,
	})
}

func (s *Server) handleProbeNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeID string `json:"node_id"`
	}
	_ = decodeJSON(r, &req)
	if req.NodeID != "" {
		st, err := s.engine.Monitor().ProbeNode(r.Context(), req.NodeID)
		res := map[string]any{"status": st}
		if err != nil {
			res["error"] = err.Error()
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	all := s.engine.Monitor().ProbeAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"nodes": all})
}

func (s *Server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Status().Endpoints)
}

func (s *Server) handleAddEndpoint(w http.ResponseWriter, r *http.Request) {
	var ep config.Endpoint
	if err := decodeJSON(r, &ep); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ep.ID == "" {
		ep.ID = config.NewID("ep")
	}
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Endpoints = append(c.Endpoints, ep)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ep.Auth.Password = ""
	writeJSON(w, http.StatusCreated, ep)
}

func (s *Server) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req config.Endpoint
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var updated config.Endpoint
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		for i := range c.Endpoints {
			if c.Endpoints[i].ID == id {
				req.ID = id
				if req.Auth.Enabled && req.Auth.Password == "" {
					req.Auth.Password = c.Endpoints[i].Auth.Password
				}
				c.Endpoints[i] = req
				updated = req
				return nil
			}
		}
		return fmt.Errorf("endpoint %q not found", id)
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated.Auth.Password = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		idx := -1
		for i, ep := range c.Endpoints {
			if ep.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("endpoint %q not found", id)
		}
		c.Endpoints = append(c.Endpoints[:idx], c.Endpoints[idx+1:]...)
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleSelectEndpointNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		NodeID string `json:"node_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.engine.Monitor().ManualSelect(r.Context(), id, req.NodeID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"endpoint_id": id, "active_node_id": req.NodeID})
}

func (s *Server) handleGetRouting(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Config().Routing)
}

func (s *Server) handlePutRouting(w http.ResponseWriter, r *http.Request) {
	var rt config.RoutingConfig
	if err := decodeJSON(r, &rt); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Routing = rt
		return nil
	}, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved.Routing)
}

func (s *Server) handleGetHealthConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Config().Health)
}

func (s *Server) handlePutHealthConfig(w http.ResponseWriter, r *http.Request) {
	var hc config.HealthConfig
	if err := decodeJSON(r, &hc); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Health = hc
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved.Health)
}

func (s *Server) handleGetAlerts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Config().Alerts)
}

func (s *Server) handlePutAlerts(w http.ResponseWriter, r *http.Request) {
	var ac config.AlertConfig
	if err := decodeJSON(r, &ac); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Alerts = ac
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved.Alerts)
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Critical bool `json:"critical"`
	}
	_ = decodeJSON(r, &req)
	cfg := s.engine.Config()
	ev := notify.Event{
		Type:     notify.TypeTest,
		Severity: notify.SeverityWarning,
		Title:    "HS-PRX 测试通知",
		Message:  "故障转移系统通知工作正常。",
	}
	if cfg.Language == "en" {
		ev.Title = "HS-PRX Test Notification"
		ev.Message = "Failover desktop notifications are working."
	}
	if req.Critical {
		ev.Severity = notify.SeverityCritical
		if cfg.Language == "en" {
			ev.Title = "HS-PRX Critical Alert Test"
			ev.Message = "This is a simulated all-nodes-down critical popup alert."
		} else {
			ev.Title = "HS-PRX 全部节点故障强提醒测试"
			ev.Message = "这是一条模拟全节点故障的置顶强提醒弹窗。"
		}
	}
	emitted := s.engine.Notifier().Emit(ev, cfg.Alerts)
	writeJSON(w, http.StatusOK, emitted)
}

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.engine.Config().Updates,
		"state":  s.engine.Updater().State(),
	})
}

func (s *Server) handlePutUpdates(w http.ResponseWriter, r *http.Request) {
	var uc config.UpdateConfig
	if err := decodeJSON(r, &uc); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.Updates = uc
		return nil
	}, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": saved.Updates,
		"state":  s.engine.Updater().State(),
	})
}

func (s *Server) handleRunCoreUpdate(w http.ResponseWriter, r *http.Request) {
	res, err := s.engine.Updater().UpdateCore(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRunRulesUpdate(w http.ResponseWriter, r *http.Request) {
	res, err := s.engine.Updater().UpdateRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCoreStart(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.StartCore(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleCoreStop(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.StopCore(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleCoreRestart(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.ReloadCore(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.engine.Core().Status())
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": s.engine.Core().Logs(limit),
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") || r.URL.Query().Get("stream") == "1" {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch, unsub := s.engine.Notifier().Subscribe()
		defer unsub()

		// Send initial snapshot so UI syncs immediately.
		if snap, err := json.Marshal(s.engine.Status()); err == nil {
			_, _ = fmt.Fprintf(w, "event: status\ndata: %s\n\n", snap)
			flusher.Flush()
		}

		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case ev, open := <-ch:
				if !open {
					return
				}
				if b, err := json.Marshal(ev); err == nil {
					_, _ = fmt.Fprintf(w, "event: alert\ndata: %s\n\n", b)
				}
				if snap, err := json.Marshal(s.engine.Status()); err == nil {
					_, _ = fmt.Fprintf(w, "event: status\ndata: %s\n\n", snap)
				}
				flusher.Flush()
			case <-heartbeat.C:
				if snap, err := json.Marshal(s.engine.Status()); err == nil {
					_, _ = fmt.Fprintf(w, "event: status\ndata: %s\n\n", snap)
					flusher.Flush()
				}
			}
		}
	}

	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, s.engine.Notifier().Events(limit))
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
