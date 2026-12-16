package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestMigrateConfigAndDataAtomicAndExcludesRuntimeSecrets(t *testing.T) {
	root := t.TempDir()
	srcCfg := filepath.Join(root, "user", "config")
	srcData := filepath.Join(root, "user", "data")
	dstCfg := filepath.Join(root, "system", "config")
	dstData := filepath.Join(root, "system", "data")

	// Seed valid user config via Store.
	srcPaths := config.Paths{
		ConfigDir:  srcCfg,
		ConfigFile: filepath.Join(srcCfg, "config.json"),
		DataDir:    srcData,
		BinDir:     filepath.Join(srcData, "bin"),
		RulesDir:   filepath.Join(srcData, "rules"),
		RuntimeDir: filepath.Join(srcData, "runtime"),
	}
	if err := srcPaths.Ensure(); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(srcPaths)
	if _, err := store.Update(func(c *config.Config) error {
		c.Routing.Mode = config.RouteBypassCN
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Seed valid .srs rule, invalid file, stats.json, and sensitive runtime desktop.key that MUST NOT be copied.
	_ = os.WriteFile(filepath.Join(srcPaths.RulesDir, "geoip-cn.srs"), []byte("SRS\x01payload"), 0o644)
	_ = os.WriteFile(filepath.Join(srcPaths.RulesDir, "corrupt.srs"), []byte("NOT_SRS"), 0o644)
	_ = os.WriteFile(filepath.Join(srcData, "stats.json"), []byte(`{"total":123}`), 0o600)
	_ = os.WriteFile(filepath.Join(srcPaths.RuntimeDir, "desktop.key"), []byte("user-secret-key"), 0o600)

	// Seed pre-existing destination config to verify backup creation.
	if err := os.MkdirAll(dstCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dstCfg, "config.json"), []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run must not modify destination.
	dryRep, err := MigrateConfigAndData(srcCfg, srcData, dstCfg, dstData, true)
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if dryRep.Migrated {
		t.Fatalf("dry-run should report Migrated=false")
	}
	if b, _ := os.ReadFile(filepath.Join(dstCfg, "config.json")); string(b) != `{"old":true}` {
		t.Fatalf("dry-run mutated destination config")
	}

	// 2. Real migration copies valid config, valid SRS rules, and stats, creates backup, and skips runtime secrets.
	rep, err := MigrateConfigAndData(srcCfg, srcData, dstCfg, dstData, false)
	if err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	if !rep.Migrated || rep.CopiedRules != 1 || !rep.CopiedStats || rep.BackupPath == "" {
		t.Fatalf("unexpected migration report: %+v", rep)
	}
	if _, err := os.Stat(rep.BackupPath); err != nil {
		t.Fatalf("expected backup file at %s: %v", rep.BackupPath, err)
	}
	if _, err := os.Stat(filepath.Join(dstData, "rules", "geoip-cn.srs")); err != nil {
		t.Fatalf("expected valid SRS rule copied")
	}
	if _, err := os.Stat(filepath.Join(dstData, "rules", "corrupt.srs")); err == nil {
		t.Fatalf("corrupt non-SRS file must not be copied")
	}
	if _, err := os.Stat(filepath.Join(dstData, "runtime", "desktop.key")); err == nil {
		t.Fatalf("SECURITY VIOLATION: user runtime desktop.key must NEVER be copied to system dir")
	}

	// 3. Same source/dest must fail cleanly.
	if _, err := MigrateConfigAndData(srcCfg, srcData, srcCfg, srcData, false); err == nil {
		t.Fatalf("expected same source/dest error")
	}
}
