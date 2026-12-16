package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
)

// WindowsMigrateOptions controls migrating a personal user-scope HS-PRX installation into the
// machine-wide Windows System Service (%ProgramData%\HS-PRX).
type WindowsMigrateOptions struct {
	FromConfigDir string
	FromDataDir   string
	EnableTUN     bool
	DryRun        bool
}

// WindowsMigrateReport describes the result of checking or executing a Windows Service migration.
type WindowsMigrateReport struct {
	Migrated              bool   `json:"migrated"`
	DryRun                bool   `json:"dry_run,omitempty"`
	NeedsMachineInstaller bool   `json:"needs_machine_installer,omitempty"`
	SourceConfigDir       string `json:"source_config_dir,omitempty"`
	SourceDataDir         string `json:"source_data_dir,omitempty"`
	TargetConfigDir       string `json:"target_config_dir,omitempty"`
	TargetDataDir         string `json:"target_data_dir,omitempty"`
	HadExistingConfig     bool   `json:"had_existing_config,omitempty"`
	BackupPath            string `json:"backup_path,omitempty"`
	CopiedRules           int    `json:"copied_rules,omitempty"`
	CopiedStats           bool   `json:"copied_stats,omitempty"`
	ServiceRunning        bool   `json:"service_running,omitempty"`
	ServiceAccount        string `json:"service_account,omitempty"`
	TUNCapable            bool   `json:"tun_capable,omitempty"`
	Message               string `json:"message"`
}

// MigrateConfigAndData copies validated HS-PRX configuration, rule sets, and traffic statistics
// from a user-scope directory into a destination system directory atomically, creating a timestamped
// backup of any pre-existing destination config.json. Runtime locks, desktop.key, logs, and staging
// directories are deliberately never copied across privilege boundaries.
func MigrateConfigAndData(srcCfgDir, srcDataDir, dstCfgDir, dstDataDir string, dryRun bool) (WindowsMigrateReport, error) {
	rep := WindowsMigrateReport{
		DryRun:          dryRun,
		SourceConfigDir: filepath.Clean(srcCfgDir),
		SourceDataDir:   filepath.Clean(srcDataDir),
		TargetConfigDir: filepath.Clean(dstCfgDir),
		TargetDataDir:   filepath.Clean(dstDataDir),
	}
	if strings.TrimSpace(srcCfgDir) == "" || strings.TrimSpace(dstCfgDir) == "" {
		return rep, errors.New("缺少源配置目录或目标系统配置目录")
	}
	if strings.EqualFold(filepath.Clean(srcCfgDir), filepath.Clean(dstCfgDir)) {
		return rep, errors.New("源配置目录与目标系统配置目录相同，无需迁移")
	}

	srcCfgFile := filepath.Join(srcCfgDir, "config.json")
	if _, err := os.Stat(srcCfgFile); err != nil {
		return rep, fmt.Errorf("未找到个人版配置文件（%s）：%w", srcCfgFile, err)
	}

	// Validate source config via config.Store before touching destination.
	srcStore := config.NewStore(config.Paths{
		ConfigDir:  srcCfgDir,
		ConfigFile: srcCfgFile,
		DataDir:    srcDataDir,
	})
	cfg, exists, err := srcStore.LoadIfExists()
	if err != nil || !exists {
		if err == nil {
			err = errors.New("配置文件不存在")
		}
		return rep, fmt.Errorf("个人版配置校验失败，已中止迁移：%w", err)
	}
	if err := cfg.Validate(); err != nil {
		return rep, fmt.Errorf("个人版配置内容无效，已中止迁移：%w", err)
	}

	// On Windows system service, Web UI defaults off unless credentials exist; keep config intact.
	if dryRun {
		rep.Message = fmt.Sprintf("预检查通过：将从 %s 迁移配置与规则到 %s（不会复制运行锁与桌面密钥）", srcCfgDir, dstCfgDir)
		return rep, nil
	}

	if err := fileutil.EnsureSystemPrivateDir(dstCfgDir); err != nil {
		return rep, fmt.Errorf("初始化系统配置目录权限失败：%w", err)
	}
	if err := fileutil.EnsureSystemPrivateDir(dstDataDir); err != nil {
		return rep, fmt.Errorf("初始化系统数据目录权限失败：%w", err)
	}
	dstRulesDir := filepath.Join(dstDataDir, "rules")
	if err := fileutil.EnsureSystemPrivateDir(dstRulesDir); err != nil {
		return rep, fmt.Errorf("初始化系统规则目录权限失败：%w", err)
	}

	dstCfgFile := filepath.Join(dstCfgDir, "config.json")
	if oldBytes, rerr := os.ReadFile(dstCfgFile); rerr == nil && len(oldBytes) > 0 {
		rep.HadExistingConfig = true
		bakPath := filepath.Join(dstCfgDir, fmt.Sprintf("config.json.pre-migrate-%d.bak", time.Now().Unix()))
		if werr := fileutil.WriteFileAtomic(bakPath, oldBytes, 0o600); werr != nil {
			return rep, fmt.Errorf("备份现有系统配置失败：%w", werr)
		}
		rep.BackupPath = bakPath
	}

	srcRaw, err := os.ReadFile(srcCfgFile)
	if err != nil {
		return rep, fmt.Errorf("读取个人版配置失败：%w", err)
	}
	if err := fileutil.WriteFileAtomic(dstCfgFile, srcRaw, 0o600); err != nil {
		return rep, fmt.Errorf("写入系统级配置失败：%w", err)
	}

	// Copy .srs rule-sets (best-effort, verifying SRS magic header).
	srcRulesDir := filepath.Join(srcDataDir, "rules")
	if entries, err := os.ReadDir(srcRulesDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".srs") {
				continue
			}
			b, rerr := os.ReadFile(filepath.Join(srcRulesDir, e.Name()))
			if rerr != nil || len(b) < 3 || string(b[:3]) != "SRS" {
				continue
			}
			if werr := fileutil.WriteFileAtomic(filepath.Join(dstRulesDir, e.Name()), b, 0o644); werr == nil {
				rep.CopiedRules++
			}
		}
	}

	// Copy traffic stats history if present.
	srcStats := filepath.Join(srcDataDir, "stats.json")
	if b, err := os.ReadFile(srcStats); err == nil && len(b) > 0 {
		if fileutil.WriteFileAtomic(filepath.Join(dstDataDir, "stats.json"), b, 0o600) == nil {
			rep.CopiedStats = true
		}
	}

	rep.Migrated = true
	rep.Message = fmt.Sprintf("已将配置与 %d 个规则集迁移至系统目录 %s", rep.CopiedRules, dstCfgDir)
	return rep, nil
}
