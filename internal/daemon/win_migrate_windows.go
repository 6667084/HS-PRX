//go:build windows

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
)

// MigrateWindowsToService migrates a personal user-scope HS-PRX installation into the machine-wide
// Windows System Service (%ProgramData%\HS-PRX + SCM HS-PRX service).
//
// Security invariant: NEVER elevates a binary located in a user-writable directory. If no trusted
// admin-protected Program Files installation exists, it returns NeedsMachineInstaller=true with
// clear guidance instead of triggering UAC on an untrusted path.
func MigrateWindowsToService(currentBin string, opts WindowsMigrateOptions) (WindowsMigrateReport, error) {
	srcCfg := strings.TrimSpace(opts.FromConfigDir)
	srcData := strings.TrimSpace(opts.FromDataDir)
	if srcCfg == "" || srcData == "" {
		userPaths, err := config.ResolvePathsForScope(config.ScopeUser)
		if err != nil {
			return WindowsMigrateReport{}, fmt.Errorf("定位个人版配置目录失败：%w", err)
		}
		if srcCfg == "" {
			srcCfg = userPaths.ConfigDir
		}
		if srcData == "" {
			srcData = userPaths.DataDir
		}
	}
	sysPaths := config.SystemPaths()

	svcBin, err := FindTrustedWindowsServiceBinary(currentBin)
	if err != nil {
		return WindowsMigrateReport{
			NeedsMachineInstaller: true,
			SourceConfigDir:       srcCfg,
			SourceDataDir:         srcData,
			TargetConfigDir:       sysPaths.ConfigDir,
			TargetDataDir:         sysPaths.DataDir,
			Message:               "尚未检测到受管理员保护的 Program Files 机器级安装。为保证提权安全，请先下载并安装 HS-PRX-*-machine-setup.exe，再一键迁移配置并启动系统服务。",
		}, err
	}

	if opts.DryRun {
		rep, derr := MigrateConfigAndData(srcCfg, srcData, sysPaths.ConfigDir, sysPaths.DataDir, true)
		if derr != nil {
			return rep, derr
		}
		_, acctLabel := SelectWindowsServiceAccount(opts.EnableTUN)
		rep.ServiceAccount = acctLabel
		rep.TUNCapable = opts.EnableTUN
		return rep, nil
	}

	if !isProcessElevated() {
		args := []string{
			"--scope", "system",
			"daemon", "migrate-windows",
			"--from-config-dir", srcCfg,
			"--from-data-dir", srcData,
		}
		if opts.EnableTUN {
			args = append(args, "--tun")
		}
		if err := runWindowsElevatedHelper(svcBin, args); err != nil {
			return WindowsMigrateReport{
				SourceConfigDir: srcCfg,
				SourceDataDir:   srcData,
				TargetConfigDir: sysPaths.ConfigDir,
				TargetDataDir:   sysPaths.DataDir,
			}, err
		}
		// Inspect live service status after elevated helper completes.
		st, _ := statusWindows(true)
		rep := WindowsMigrateReport{
			Migrated:        true,
			SourceConfigDir: srcCfg,
			SourceDataDir:   srcData,
			TargetConfigDir: sysPaths.ConfigDir,
			TargetDataDir:   sysPaths.DataDir,
			ServiceRunning:  st.Running,
			ServiceAccount:  st.ServiceAccount,
			TUNCapable:      IsWindowsServiceAccountLocalSystem(st.ServiceAccount),
			Message:         fmt.Sprintf("已成功迁移配置并启动 Windows 系统服务（账号：%s），桌面客户端重启后将自动附着到系统服务。", st.ServiceAccount),
		}
		return rep, nil
	}

	// Elevated path: ensure system dirs, copy & validate config/data atomically, register & start service.
	if err := ensureWindowsSystemDirs(sysPaths); err != nil {
		return WindowsMigrateReport{}, fmt.Errorf("初始化系统服务目录失败：%w", err)
	}
	rep, err := MigrateConfigAndData(srcCfg, srcData, sysPaths.ConfigDir, sysPaths.DataDir, false)
	if err != nil {
		return rep, err
	}

	st, err := installWindowsSystem(svcBin, sysPaths, InstallOptions{
		Mode:      "serve",
		System:    true,
		EnableTUN: opts.EnableTUN,
	})
	if err != nil {
		// Rollback destination config.json accurately based on whether a prior system config existed.
		dstCfgFile := filepath.Join(sysPaths.ConfigDir, "config.json")
		var rbErr error
		if rep.HadExistingConfig && rep.BackupPath != "" {
			bakBytes, rerr := os.ReadFile(rep.BackupPath)
			if rerr != nil {
				rbErr = fmt.Errorf("读取备份 %s 失败：%w", rep.BackupPath, rerr)
			} else if werr := fileutil.WriteFileAtomic(dstCfgFile, bakBytes, 0o600); werr != nil {
				rbErr = fmt.Errorf("写回备份 %s 失败：%w", rep.BackupPath, werr)
			}
		} else if !rep.HadExistingConfig {
			if rerr := os.Remove(dstCfgFile); rerr != nil && !os.IsNotExist(rerr) {
				rbErr = fmt.Errorf("清理新建系统配置 %s 失败：%w", dstCfgFile, rerr)
			}
		}
		rep.Migrated = false
		if rbErr != nil {
			return rep, fmt.Errorf("安装或启动 Windows 系统服务失败（%w）；且配置回滚未完全成功（%v）", err, rbErr)
		}
		return rep, fmt.Errorf("安装或启动 Windows 系统服务失败（已回滚系统配置）：%w", err)
	}

	// Briefly wait for the authenticated service Named Pipe to respond so attach mode is immediately ready.
	pipeReady := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if pinfo, perr := QueryWindowsSystemServicePipe(); perr == nil && pinfo.OK {
			pipeReady = true
			rep.TUNCapable = pinfo.TUNCapable
			break
		}
		time.Sleep(300 * time.Millisecond)
	}

	rep.ServiceRunning = st.Running || pipeReady
	rep.ServiceAccount = st.ServiceAccount
	if !pipeReady {
		rep.TUNCapable = IsWindowsServiceAccountLocalSystem(st.ServiceAccount)
	}
	rep.Message = fmt.Sprintf("配置迁移完成，Windows 系统服务已启动（账号：%s，Wintun TUN 可用：%v）", rep.ServiceAccount, rep.TUNCapable)
	return rep, nil
}
