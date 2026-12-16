package api

import (
	"fmt"
	"net/http"

	"github.com/6667084/HS-PRX/internal/config"
)

func (s *Server) handleGetSystemProxy(w http.ResponseWriter, r *http.Request) {
	snap := s.statusWithListen()
	writeJSON(w, http.StatusOK, map[string]any{
		"config": snap.SystemProxyConfig,
		"status": snap.SystemProxyStatus,
	})
}

func (s *Server) handlePutSystemProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled    *bool     `json:"enabled"`
		EndpointID *string   `json:"endpoint_id"`
		Bypass     *[]string `json:"bypass"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, err := parseExpectedRevision(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		if req.Enabled != nil {
			c.SystemProxy.Enabled = *req.Enabled
		}
		if req.EndpointID != nil {
			c.SystemProxy.EndpointID = *req.EndpointID
		}
		if req.Bypass != nil {
			c.SystemProxy.Bypass = append([]string(nil), (*req.Bypass)...)
		}
		return nil
	}, func(_, _ config.Config) bool { return false })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	writeJSON(w, http.StatusOK, map[string]any{
		"config":          saved.SystemProxy,
		"status":          s.engine.SysProxy().Status(),
		"config_revision": rev,
	})
}

func (s *Server) handleRestoreSystemProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Force bool `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var err error
	if req.Force {
		err = s.engine.SysProxy().ForceRestore()
	} else {
		err = s.engine.SysProxy().Restore()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.engine.UpdateConfig(r.Context(), func(c *config.Config) error {
		c.SystemProxy.Enabled = false
		return nil
	}, false); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("系统代理已恢复，但持久化关闭配置失败（下次启动可能重新接管）：%v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"restored": true,
		"status":   s.engine.SysProxy().Status(),
	})
}

func (s *Server) handleGetTUN(w http.ResponseWriter, r *http.Request) {
	snap := s.statusWithListen()
	writeJSON(w, http.StatusOK, map[string]any{
		"config": snap.TUNConfig,
		"status": snap.TUNStatus,
	})
}

func (s *Server) handlePutTUN(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled            *bool   `json:"enabled"`
		EndpointID         *string `json:"endpoint_id"`
		InterfaceName      *string `json:"interface_name"`
		Address            *string `json:"address"`
		AddressIPv6        *string `json:"address_ipv6"`
		EnableIPv6         *bool   `json:"enable_ipv6"`
		MTU                *int    `json:"mtu"`
		Stack              *string `json:"stack"`
		AutoRoute          *bool   `json:"auto_route"`
		StrictRoute        *bool   `json:"strict_route"`
		DisableSystemProxy *bool   `json:"disable_system_proxy"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expectedRev, err := parseExpectedRevision(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, rev, err := s.engine.UpdateConfigSmartCheckedRev(r.Context(), expectedRev, func(c *config.Config) error {
		if req.Enabled != nil {
			c.TUN.Enabled = *req.Enabled
		}
		if req.EndpointID != nil {
			c.TUN.EndpointID = *req.EndpointID
		}
		if req.InterfaceName != nil {
			c.TUN.InterfaceName = *req.InterfaceName
		}
		if req.Address != nil {
			c.TUN.Address = *req.Address
		}
		if req.AddressIPv6 != nil {
			c.TUN.AddressIPv6 = *req.AddressIPv6
		}
		if req.EnableIPv6 != nil {
			c.TUN.EnableIPv6 = *req.EnableIPv6
		}
		if req.MTU != nil {
			c.TUN.MTU = *req.MTU
		}
		if req.Stack != nil {
			c.TUN.Stack = *req.Stack
		}
		if req.AutoRoute != nil {
			v := *req.AutoRoute
			c.TUN.AutoRoute = &v
		}
		if req.StrictRoute != nil {
			v := *req.StrictRoute
			c.TUN.StrictRoute = &v
		}
		if req.DisableSystemProxy != nil && *req.DisableSystemProxy && c.TUN.Enabled {
			c.SystemProxy.Enabled = false
		}
		return nil
	}, func(_, _ config.Config) bool { return true })
	if err != nil {
		writeConfigUpdateError(w, err)
		return
	}
	setConfigRevisionHeaderValue(w, rev)
	snap := s.statusWithListen()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":          saved.TUN,
		"status":          snap.TUNStatus,
		"config_revision": rev,
	})
}
