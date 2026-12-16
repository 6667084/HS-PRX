package daemon

import (
	"encoding/json"
	"errors"
	"strings"
)

const (
	// WindowsSystemServicePipeName is the authenticated local-only Named Pipe hosted by the
	// HS-PRX Windows System Service so interactive HS-PRX-Desktop.exe instances can safely
	// discover and attach to the running Session 0 service without weakening %ProgramData% ACLs.
	WindowsSystemServicePipeName = `\\.\pipe\hs-prx-system-svc`

	// MaxPipeMessageBytes caps single pipe requests/responses to prevent memory exhaustion.
	MaxPipeMessageBytes = 4096
)

// WindowsServicePipeRequest is the JSON request frame accepted by the Windows System Service pipe.
type WindowsServicePipeRequest struct {
	Action string `json:"action"` // "discover"
}

// WindowsServicePipeInfo is returned to verified local desktop clients.
// DesktopKey is ONLY populated when the connecting client holds an elevated Administrator or
// SYSTEM token; standard non-admin interactive users receive an empty DesktopKey and must
// authenticate via the service's Web credentials or API token.
type WindowsServicePipeInfo struct {
	OK             bool   `json:"ok"`
	Error          string `json:"error,omitempty"`
	APIURL         string `json:"api_url,omitempty"`
	Version        string `json:"version,omitempty"`
	ServiceAccount string `json:"service_account,omitempty"`
	CoreRunning    bool   `json:"core_running"`
	TUNCapable     bool   `json:"tun_capable"`
	AuthRequired   bool   `json:"auth_required"`
	AdminClient    bool   `json:"admin_client"`
	DesktopKey     string `json:"desktop_key,omitempty"`
	PID            int    `json:"pid,omitempty"`
}

// IsTrustedWindowsServiceOwnerSID verifies that the kernel object owner of WindowsSystemServicePipeName
// is strictly LocalSystem, Builtin Administrators, or the HS-PRX virtual service SID.
// Any normal user SID is rejected to defeat local Named Pipe squatting.
func IsTrustedWindowsServiceOwnerSID(ownerSID, serviceSID string) bool {
	s := strings.ToUpper(strings.TrimSpace(ownerSID))
	if s == "" {
		return false
	}
	switch s {
	case "S-1-5-18", // NT AUTHORITY\SYSTEM
		"S-1-5-32-544": // BUILTIN\Administrators
		return true
	}
	svc := strings.ToUpper(strings.TrimSpace(serviceSID))
	if svc != "" && strings.HasPrefix(svc, "S-1-5-80-") && s == svc {
		return true
	}
	return false
}

// BuildWindowsServicePipeResponse enforces the privilege boundary: non-admin interactive clients
// NEVER receive DesktopKey even if the provider populated it.
func BuildWindowsServicePipeResponse(reqRaw []byte, clientIsAdmin bool, provider func(clientIsAdmin bool) WindowsServicePipeInfo) ([]byte, error) {
	if len(reqRaw) == 0 || len(reqRaw) > MaxPipeMessageBytes {
		return json.Marshal(WindowsServicePipeInfo{OK: false, Error: "invalid request size"})
	}
	var req WindowsServicePipeRequest
	if err := json.Unmarshal(reqRaw, &req); err != nil {
		return json.Marshal(WindowsServicePipeInfo{OK: false, Error: "invalid json request"})
	}
	if strings.ToLower(strings.TrimSpace(req.Action)) != "discover" {
		return json.Marshal(WindowsServicePipeInfo{OK: false, Error: "unsupported action"})
	}
	if provider == nil {
		return nil, errors.New("nil pipe info provider")
	}
	info := provider(clientIsAdmin)
	info.OK = true
	info.AdminClient = clientIsAdmin
	if !clientIsAdmin {
		// Hard defense-in-depth: scrub privileged key for non-admin clients unconditionally.
		info.DesktopKey = ""
	}
	return json.Marshal(info)
}
