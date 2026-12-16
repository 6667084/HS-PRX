package fileutil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
)

// DesktopActivatePipeNameFor computes the canonical per-user, per-session, per-runtimeDir
// Windows Named Pipe path shared by HS-PRX-Desktop.exe (server) and the external Windows
// update coordinator / second-instance activator (client).
func DesktopActivatePipeNameFor(sid string, sessionID uint32, runtimeDir string) string {
	s := strings.TrimSpace(sid)
	if s == "" {
		s = "local"
	}
	safeSID := strings.ReplaceAll(s, `\`, "_")
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(runtimeDir))))
	shortHash := hex.EncodeToString(sum[:8])
	return fmt.Sprintf(`\\.\pipe\hs-prx-activate-%s-s%d-%s`, safeSID, sessionID, shortHash)
}
