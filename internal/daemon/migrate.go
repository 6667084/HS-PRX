package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

// MigrateOptions controls MigrateSystemDirs.
type MigrateOptions struct {
	// DryRun only reports whether a migration is needed.
	DryRun bool
	// NoRestart leaves a service that had to be stopped for the copy stopped afterwards, so the
	// caller (package postinstall, `daemon install`) can restart it exactly once.
	NoRestart bool
	// IgnoreLegacyUnit migrates even if a script-generated /etc/systemd/system/hs-prx.service still
	// pins the old directories (used by `daemon install --system`, which rewrites that unit).
	IgnoreLegacyUnit bool
}

// MigrateReport is the result of `hs-prx daemon migrate`.
type MigrateReport struct {
	config.MigrationResult
	ServiceStopped   bool `json:"service_stopped"`
	ServiceRestarted bool `json:"service_restarted"`
}

// Test hooks.
var (
	migrateDirsFn    = config.MigrateRootToSystemDirs
	systemdAvailable = func() bool {
		if _, err := exec.LookPath("systemctl"); err != nil {
			return false
		}
		st, err := os.Stat("/run/systemd/system")
		return err == nil && st.IsDir()
	}
)

func systemServiceActive() bool {
	_, err := systemctlRun("is-active", "--quiet", linuxUnit)
	return err == nil
}

// MigrateSystemDirs moves a pre-1.11 root installation (/root/.config/hs-prx +
// /root/.local/share/hs-prx) to /etc/hs-prx + /var/lib/hs-prx. When a migration is needed and the
// system service is running it is stopped first so the copy is consistent, and started again
// afterwards unless opts.NoRestart is set. If the migration fails the service is deliberately left
// stopped: the (new) unit points at the system directories and would otherwise come up with an
// empty configuration while the real one still sits in the untouched legacy directory.
func MigrateSystemDirs(opts MigrateOptions) (MigrateReport, error) {
	plan, err := migrateDirsFn(true, opts.IgnoreLegacyUnit)
	rep := MigrateReport{MigrationResult: plan}
	if err != nil || !plan.Needed || opts.DryRun {
		return rep, err
	}

	if systemdAvailable() && systemServiceActive() {
		if out, err := systemctlRun("stop", linuxUnit); err != nil {
			return rep, fmt.Errorf("迁移前停止 hs-prx 服务失败：%w（%s）", err, strings.TrimSpace(string(out)))
		}
		rep.ServiceStopped = true
	}

	res, err := migrateDirsFn(false, opts.IgnoreLegacyUnit)
	rep.MigrationResult = res
	if err != nil {
		if rep.ServiceStopped {
			return rep, fmt.Errorf("迁移失败：%w；为避免服务以空配置启动，hs-prx 服务保持停止，旧目录未改动。排查后请重新执行：sudo hs-prx daemon migrate", err)
		}
		return rep, fmt.Errorf("迁移失败：%w（旧目录未改动，可排查后重新执行 sudo hs-prx daemon migrate）", err)
	}
	if rep.ServiceStopped && !opts.NoRestart {
		if out, err := systemctlRun("start", linuxUnit); err != nil {
			return rep, fmt.Errorf("迁移已完成，但重新启动 hs-prx 服务失败：%w（%s）", err, strings.TrimSpace(string(out)))
		}
		rep.ServiceRestarted = true
	}
	return rep, nil
}
