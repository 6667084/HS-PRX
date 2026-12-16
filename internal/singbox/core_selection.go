package singbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/fileutil"
)

const coreSelectionFilename = "core-selection.json"

// CoreSelection tracks verified/active/rollback/quarantined versioned managed core binaries
// stored under <DataDir>/bin/<version>/hs-prx-core[.exe].
type CoreSelection struct {
	ActiveVersion   string            `json:"active_version,omitempty"`
	VerifiedVersion string            `json:"verified_version,omitempty"`
	RollbackVersion string            `json:"rollback_version,omitempty"`
	Quarantined     map[string]string `json:"quarantined,omitempty"`
	UpdatedAt       time.Time         `json:"updated_at,omitempty"`
}

func coreSelectionPath(runtimeDir string) string {
	return filepath.Join(runtimeDir, coreSelectionFilename)
}

// LoadCoreSelection reads runtime/core-selection.json. Missing or corrupt files return an empty selection.
func LoadCoreSelection(runtimeDir string) CoreSelection {
	if strings.TrimSpace(runtimeDir) == "" {
		return CoreSelection{}
	}
	data, err := os.ReadFile(coreSelectionPath(runtimeDir))
	if err != nil {
		return CoreSelection{}
	}
	var sel CoreSelection
	if err := json.Unmarshal(data, &sel); err != nil {
		return CoreSelection{}
	}
	return sel
}

// SaveCoreSelection atomically persists runtime/core-selection.json.
func SaveCoreSelection(runtimeDir string, sel CoreSelection) error {
	if strings.TrimSpace(runtimeDir) == "" {
		return nil
	}
	sel.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(sel, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fileutil.WriteFileAtomic(coreSelectionPath(runtimeDir), data, 0o600)
}

// ManagedVersionedBinaryPath returns <binDir>/<ver>/<CoreBinaryFilename()>.
func ManagedVersionedBinaryPath(binDir, ver string) string {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	return filepath.Join(binDir, cleanVer, CoreBinaryFilename())
}

// CommitCoreSelection records ver as the verified active managed core version, preserving the
// previous verified version as rollback target and clearing any prior quarantine for ver.
func CommitCoreSelection(runtimeDir, ver string) error {
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if ver == "" {
		return nil
	}
	sel := LoadCoreSelection(runtimeDir)
	if sel.VerifiedVersion != "" && sel.VerifiedVersion != ver {
		sel.RollbackVersion = sel.VerifiedVersion
	}
	sel.ActiveVersion = ver
	sel.VerifiedVersion = ver
	if sel.Quarantined != nil {
		delete(sel.Quarantined, ver)
	}
	return SaveCoreSelection(runtimeDir, sel)
}

// QuarantineCoreVersion marks ver as failed so future startups never blindly re-select it,
// and reverts ActiveVersion back to VerifiedVersion/RollbackVersion when available.
func QuarantineCoreVersion(runtimeDir, ver, reason string) error {
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if ver == "" {
		return nil
	}
	sel := LoadCoreSelection(runtimeDir)
	if sel.Quarantined == nil {
		sel.Quarantined = map[string]string{}
	}
	sel.Quarantined[ver] = strings.TrimSpace(reason)
	if sel.ActiveVersion == ver {
		if sel.VerifiedVersion != "" && sel.VerifiedVersion != ver {
			sel.ActiveVersion = sel.VerifiedVersion
		} else if sel.RollbackVersion != "" && sel.RollbackVersion != ver {
			sel.ActiveVersion = sel.RollbackVersion
		} else {
			sel.ActiveVersion = ""
		}
	}
	return SaveCoreSelection(runtimeDir, sel)
}

// IsVersionQuarantined reports whether ver is marked quarantined in sel.
func (s CoreSelection) IsVersionQuarantined(ver string) bool {
	if len(s.Quarantined) == 0 {
		return false
	}
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	_, ok := s.Quarantined[ver]
	return ok
}

// CleanupOldManagedVersions removes unused versioned subdirectories under binDir,
// keeping the active, verified, and rollback versions intact. Best-effort because Windows
// may briefly hold locks on recently exited binaries.
func CleanupOldManagedVersions(binDir, runtimeDir string, extraKeep ...string) {
	if strings.TrimSpace(binDir) == "" {
		return
	}
	sel := LoadCoreSelection(runtimeDir)
	keep := map[string]struct{}{}
	for _, v := range append([]string{sel.ActiveVersion, sel.VerifiedVersion, sel.RollbackVersion}, extraKeep...) {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if v != "" {
			keep[v] = struct{}{}
		}
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if _, ok := keep[name]; ok {
			continue
		}
		// Only prune directories that actually contain our core binary (never touch unrelated user dirs).
		if _, err := os.Stat(filepath.Join(binDir, name, CoreBinaryFilename())); err == nil {
			_ = os.RemoveAll(filepath.Join(binDir, name))
		}
	}
}
