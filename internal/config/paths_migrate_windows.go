//go:build windows

package config

import "errors"

// Migration outcome reasons (shared identifiers with Unix for --json consumers).
const (
	MigrateReasonMigrated      = "migrated"
	MigrateReasonAlreadyDone   = "already_migrated"
	MigrateReasonNoLegacy      = "no_legacy_data"
	MigrateReasonNotApplicable = "not_applicable"
	MigrateReasonLegacyUnit    = "legacy_unit_in_use"
	MigrateReasonNeeded        = "needed"
)

const MigratedMarkerName = "MIGRATED.txt"

// SystemUnitOverridePath is unused on Windows; kept for cross-platform compilation symmetry.
var SystemUnitOverridePath = ""

// MigrationResult reports what `hs-prx daemon migrate` did (or would do).
type MigrationResult struct {
	Migrated      bool   `json:"migrated"`
	Needed        bool   `json:"needed"`
	Reason        string `json:"reason"`
	FromConfigDir string `json:"from_config_dir,omitempty"`
	FromDataDir   string `json:"from_data_dir,omitempty"`
	ToConfigDir   string `json:"to_config_dir,omitempty"`
	ToDataDir     string `json:"to_data_dir,omitempty"`
	Files         int    `json:"files"`
	Message       string `json:"message"`
}

func LegacyRootPaths() (Paths, error) {
	return Paths{}, errors.New("Windows 无 Linux 历史 root 目录布局")
}

// MigrateRootToSystemDirs is a Linux-only pre-1.11 root migration; on Windows it is an explicit no-op.
// User-to-Windows-Service migration uses the dedicated Windows service migration workflow.
func MigrateRootToSystemDirs(dryRun, ignoreLegacyUnit bool) (MigrationResult, error) {
	_ = dryRun
	_ = ignoreLegacyUnit
	return MigrationResult{
		Reason:  MigrateReasonNotApplicable,
		Message: "当前系统为 Windows，无需执行 Linux 历史 root 目录迁移",
	}, nil
}
