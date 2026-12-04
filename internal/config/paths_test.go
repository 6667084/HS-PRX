package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withPathHooks points every OS-dependent hook of the path resolver at a sandbox: the given GOOS /
// euid, a fake passwd home (empty string = lookup fails), and system directories inside root.
// Nothing outside t.TempDir() is ever read or written.
func withPathHooks(t *testing.T, goos string, euid int, passwdHome string) (root string) {
	t.Helper()
	root = t.TempDir()

	oldGOOS, oldEUID, oldHome, oldPasswd := pathsGOOS, pathsGeteuid, pathsUserHome, pathsPasswdDir
	oldSysCfg, oldSysData, oldUnit, oldHook := SystemConfigDir, SystemDataDir, SystemUnitOverridePath, migrateCommitHook
	t.Cleanup(func() {
		pathsGOOS, pathsGeteuid, pathsUserHome, pathsPasswdDir = oldGOOS, oldEUID, oldHome, oldPasswd
		SystemConfigDir, SystemDataDir, SystemUnitOverridePath, migrateCommitHook = oldSysCfg, oldSysData, oldUnit, oldHook
	})

	pathsGOOS = goos
	pathsGeteuid = func() int { return euid }
	pathsUserHome = func() (string, error) { return "", errors.New("$HOME is not defined") }
	pathsPasswdDir = func() (string, error) {
		if passwdHome == "" {
			return "", errors.New("no passwd entry")
		}
		return passwdHome, nil
	}
	SystemConfigDir = filepath.Join(root, "etc", "hs-prx")
	SystemDataDir = filepath.Join(root, "var", "lib", "hs-prx")
	SystemUnitOverridePath = filepath.Join(root, "etc", "systemd", "system", "hs-prx.service")
	migrateCommitHook = nil

	t.Setenv("HS_PRX_CONFIG_DIR", "")
	t.Setenv("HS_PRX_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	return root
}

func mustWrite(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s: perm %o, want %o", path, got, want)
	}
}

func TestResolvePathsEnvOnlyNeedsNoHome(t *testing.T) {
	root := withPathHooks(t, "linux", 1000, "")
	cfgDir := filepath.Join(root, "cfg")
	dataDir := filepath.Join(root, "data")
	t.Setenv("HS_PRX_CONFIG_DIR", cfgDir)
	t.Setenv("HS_PRX_DATA_DIR", dataDir)

	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths with both env vars and no HOME/passwd: %v", err)
	}
	if p != PathsFromDirs(cfgDir, dataDir) {
		t.Fatalf("unexpected paths: %+v", p)
	}
	if p.ConfigFile != filepath.Join(cfgDir, "config.json") || p.BinDir != filepath.Join(dataDir, "bin") ||
		p.RuntimeDir != filepath.Join(dataDir, "runtime") || p.StateFile != filepath.Join(dataDir, "updater-state.json") {
		t.Fatalf("derived paths wrong: %+v", p)
	}

	// Only one override set and no home at all (non-root) -> clear error instead of a bogus path.
	t.Setenv("HS_PRX_DATA_DIR", "")
	if _, err := ResolvePaths(); err == nil {
		t.Fatalf("expected an error when only HS_PRX_CONFIG_DIR is set and no home can be resolved")
	}
}

func TestResolvePathsWithoutHOMEFallsBackToPasswd(t *testing.T) {
	root := withPathHooks(t, "linux", 1000, "")
	home := filepath.Join(root, "home", "alice")
	pathsPasswdDir = func() (string, error) { return home, nil }

	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths without HOME: %v", err)
	}
	want := PathsFromDirs(filepath.Join(home, ".config", "hs-prx"), filepath.Join(home, ".local", "share", "hs-prx"))
	if p != want {
		t.Fatalf("got %+v, want %+v", p, want)
	}

	// $HOME (when defined) still wins over the passwd entry.
	other := filepath.Join(root, "home", "bob")
	pathsUserHome = func() (string, error) { return other, nil }
	p, err = ResolvePaths()
	if err != nil || p.ConfigDir != filepath.Join(other, ".config", "hs-prx") {
		t.Fatalf("expected $HOME layout, got %+v err=%v", p, err)
	}

	// macOS keeps its Application Support data directory.
	pathsGOOS = "darwin"
	p, err = ResolvePaths()
	if err != nil || p.DataDir != filepath.Join(other, "Library", "Application Support", "hs-prx") {
		t.Fatalf("expected macOS data layout, got %+v err=%v", p, err)
	}
}

func TestResolvePathsRootUsesSystemDirsOnlyWhenInitialised(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	rootHome := filepath.Join(root, "root")
	pathsPasswdDir = func() (string, error) { return rootHome, nil }
	homeLayout := PathsFromDirs(filepath.Join(rootHome, ".config", "hs-prx"), filepath.Join(rootHome, ".local", "share", "hs-prx"))
	sys := SystemPaths()

	resolve := func() Paths {
		t.Helper()
		p, err := ResolvePaths()
		if err != nil {
			t.Fatalf("ResolvePaths: %v", err)
		}
		return p
	}

	// 1. Script install without /etc/hs-prx: unchanged home layout.
	if p := resolve(); p != homeLayout {
		t.Fatalf("expected home layout without system dir, got %+v", p)
	}

	// 2. Package created /etc/hs-prx (no config yet) and root has no legacy config: system layout.
	if err := os.MkdirAll(sys.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if p := resolve(); p != sys {
		t.Fatalf("expected system layout for fresh package install, got %+v", p)
	}

	// 3. Legacy home config exists but not migrated yet: keep using it (same as the old service).
	mustWrite(t, homeLayout.ConfigFile, `{"version":1}`, 0o600)
	if p := resolve(); p != homeLayout {
		t.Fatalf("expected legacy home layout before migration, got %+v", p)
	}

	// 4. /etc/hs-prx/config.json exists: system layout wins.
	mustWrite(t, sys.ConfigFile, `{"version":1}`, 0o600)
	if p := resolve(); p != sys {
		t.Fatalf("expected system layout once /etc/hs-prx/config.json exists, got %+v", p)
	}

	// 5. Explicit overrides always win.
	envCfg, envData := filepath.Join(root, "x-cfg"), filepath.Join(root, "x-data")
	t.Setenv("HS_PRX_CONFIG_DIR", envCfg)
	t.Setenv("HS_PRX_DATA_DIR", envData)
	if p := resolve(); p != PathsFromDirs(envCfg, envData) {
		t.Fatalf("expected env override layout, got %+v", p)
	}
	t.Setenv("HS_PRX_CONFIG_DIR", "")
	t.Setenv("HS_PRX_DATA_DIR", "")

	// 6. Non-root users and other platforms never switch to the system layout.
	pathsGeteuid = func() int { return 1000 }
	if p := resolve(); p != homeLayout {
		t.Fatalf("non-root must keep home layout, got %+v", p)
	}
	pathsGeteuid = func() int { return 0 }
	pathsGOOS = "darwin"
	if p := resolve(); IsSystemPaths(p) {
		t.Fatalf("macOS root must never use the Linux system layout, got %+v", p)
	}
}

func TestResolvePathsRootWithoutAnyHomeUsesSystemDirs(t *testing.T) {
	withPathHooks(t, "linux", 0, "")
	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("root without HOME/passwd should fall back to system dirs, got %v", err)
	}
	if !IsSystemPaths(p) {
		t.Fatalf("expected system layout, got %+v", p)
	}
}

// legacyFixture creates a realistic pre-1.11 root installation and returns its layout.
func legacyFixture(t *testing.T, root string) Paths {
	t.Helper()
	rootHome := filepath.Join(root, "root")
	pathsPasswdDir = func() (string, error) { return rootHome, nil }
	legacy := PathsFromDirs(filepath.Join(rootHome, ".config", "hs-prx"), filepath.Join(rootHome, ".local", "share", "hs-prx"))

	mustWrite(t, legacy.ConfigFile, `{"version":1,"nodes":[{"id":"n1","name":"node-a"}]}`, 0o644)
	mustWrite(t, filepath.Join(legacy.ConfigDir, ".config.lock"), "", 0o600)
	mustWrite(t, filepath.Join(legacy.DataDir, "stats.json"), `{"total":123}`, 0o600)
	mustWrite(t, filepath.Join(legacy.DataDir, "updater-state.json"), `{}`, 0o600)
	mustWrite(t, filepath.Join(legacy.DataDir, "hs-prx.log"), "log line\n", 0o600)
	mustWrite(t, filepath.Join(legacy.RulesDir, "geoip-cn.srs"), "SRS-legacy-geoip-0123456789", 0o644)
	mustWrite(t, filepath.Join(legacy.BinDir, "hs-prx-core"), "#!/bin/sh\necho core\n", 0o755)
	mustWrite(t, filepath.Join(legacy.RuntimeDir, "core.pid"), "4242\n", 0o600)
	mustWrite(t, filepath.Join(legacy.RuntimeDir, "desktop.key"), "secret-ish", 0o600)
	mustWrite(t, filepath.Join(legacy.DataDir, ".stats-tmp-123"), "partial", 0o600)
	if err := os.Chmod(legacy.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return legacy
}

func TestMigrateRootToSystemDirsCopiesEverythingWithPerms(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	legacy := legacyFixture(t, root)
	sys := SystemPaths()

	plan, err := MigrateRootToSystemDirs(true, false)
	if err != nil || !plan.Needed || plan.Migrated {
		t.Fatalf("dry run should report a needed migration, got %+v err=%v", plan, err)
	}
	if _, err := os.Stat(sys.ConfigDir); !os.IsNotExist(err) {
		t.Fatalf("dry run must not create anything, stat err=%v", err)
	}

	res, err := MigrateRootToSystemDirs(false, false)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !res.Migrated || res.Reason != MigrateReasonMigrated || res.Files < 5 {
		t.Fatalf("unexpected result: %+v", res)
	}

	if got := mustRead(t, sys.ConfigFile); !strings.Contains(got, "node-a") {
		t.Fatalf("config not migrated: %q", got)
	}
	assertPerm(t, sys.ConfigDir, 0o700)
	assertPerm(t, sys.DataDir, 0o700)
	assertPerm(t, sys.ConfigFile, 0o600)
	assertPerm(t, filepath.Join(sys.BinDir, "hs-prx-core"), 0o755)
	assertPerm(t, filepath.Join(sys.RulesDir, "geoip-cn.srs"), 0o644)
	for _, rel := range []string{"stats.json", "updater-state.json", "hs-prx.log"} {
		if _, err := os.Stat(filepath.Join(sys.DataDir, rel)); err != nil {
			t.Fatalf("%s not migrated: %v", rel, err)
		}
	}
	for _, skipped := range []string{
		sys.RuntimeDir,
		filepath.Join(sys.DataDir, ".stats-tmp-123"),
		filepath.Join(sys.ConfigDir, ".config.lock"),
	} {
		if _, err := os.Stat(skipped); !os.IsNotExist(err) {
			t.Fatalf("%s must not be migrated (err=%v)", skipped, err)
		}
	}
	assertNoStages(t, sys)

	// Legacy directories are kept intact (rollback) and carry a note pointing to the new location.
	if got := mustRead(t, legacy.ConfigFile); !strings.Contains(got, "node-a") {
		t.Fatalf("legacy config modified: %q", got)
	}
	if _, err := os.Stat(filepath.Join(legacy.RuntimeDir, "core.pid")); err != nil {
		t.Fatalf("legacy runtime dir must stay untouched: %v", err)
	}
	if note := mustRead(t, filepath.Join(legacy.ConfigDir, MigratedMarkerName)); !strings.Contains(note, sys.ConfigDir) {
		t.Fatalf("MIGRATED.txt should mention the new location: %q", note)
	}

	// Idempotent: a second run is a no-op and leaves the migrated files alone.
	mustWrite(t, sys.ConfigFile, `{"version":1,"edited":"after-migration"}`, 0o600)
	again, err := MigrateRootToSystemDirs(false, false)
	if err != nil || again.Migrated || again.Reason != MigrateReasonAlreadyDone {
		t.Fatalf("second run should be a no-op, got %+v err=%v", again, err)
	}
	if got := mustRead(t, sys.ConfigFile); !strings.Contains(got, "after-migration") {
		t.Fatalf("second run overwrote the system config: %q", got)
	}
}

func TestMigrateNeverOverwritesExistingTarget(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	legacyFixture(t, root)
	sys := SystemPaths()

	// A previous start already created data entries (but no config): merge without overwriting.
	mustWrite(t, filepath.Join(sys.RulesDir, "geoip-cn.srs"), "SRS-system-newer-0123456789", 0o644)
	if err := os.MkdirAll(sys.BinDir, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := MigrateRootToSystemDirs(false, false)
	if err != nil || !res.Migrated {
		t.Fatalf("migrate: %+v err=%v", res, err)
	}
	if got := mustRead(t, filepath.Join(sys.RulesDir, "geoip-cn.srs")); got != "SRS-system-newer-0123456789" {
		t.Fatalf("existing target file was overwritten: %q", got)
	}
	if _, err := os.Stat(filepath.Join(sys.BinDir, "hs-prx-core")); err != nil {
		t.Fatalf("files must be merged into an existing (empty) target directory: %v", err)
	}

	// Target config present -> nothing happens at all.
	root2 := withPathHooks(t, "linux", 0, "")
	legacyFixture(t, root2)
	sys2 := SystemPaths()
	mustWrite(t, sys2.ConfigFile, `{"version":1,"mine":true}`, 0o600)
	res, err = MigrateRootToSystemDirs(false, false)
	if err != nil || res.Migrated || res.Reason != MigrateReasonAlreadyDone {
		t.Fatalf("expected already_migrated, got %+v err=%v", res, err)
	}
	if got := mustRead(t, sys2.ConfigFile); !strings.Contains(got, "mine") {
		t.Fatalf("target config overwritten: %q", got)
	}
	if _, err := os.Stat(filepath.Join(sys2.DataDir, "stats.json")); !os.IsNotExist(err) {
		t.Fatalf("no data may be copied when the target config already exists (err=%v)", err)
	}
}

func TestMigrateFailureLeavesNoHalfWrittenTarget(t *testing.T) {
	for _, step := range []string{"data", "config"} {
		t.Run(step, func(t *testing.T) {
			root := withPathHooks(t, "linux", 0, "")
			legacy := legacyFixture(t, root)
			sys := SystemPaths()
			migrateCommitHook = func(s string) error {
				if s == step {
					return errors.New("injected failure at " + s)
				}
				return nil
			}
			if _, err := MigrateRootToSystemDirs(false, false); err == nil {
				t.Fatalf("expected injected failure")
			}
			if _, err := os.Stat(sys.ConfigFile); !os.IsNotExist(err) {
				t.Fatalf("target config must not exist after a failed migration (err=%v)", err)
			}
			for _, dir := range []string{sys.ConfigDir, sys.DataDir} {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					entries, _ := os.ReadDir(dir)
					t.Fatalf("target dir %s left behind after failure: %v", dir, entries)
				}
			}
			if got := mustRead(t, legacy.ConfigFile); !strings.Contains(got, "node-a") {
				t.Fatalf("legacy config damaged: %q", got)
			}
			if _, err := os.Stat(filepath.Join(legacy.ConfigDir, MigratedMarkerName)); !os.IsNotExist(err) {
				t.Fatalf("MIGRATED.txt must only be written on success (err=%v)", err)
			}

			// A retry after the failure succeeds.
			migrateCommitHook = nil
			res, err := MigrateRootToSystemDirs(false, false)
			if err != nil || !res.Migrated {
				t.Fatalf("retry after failure: %+v err=%v", res, err)
			}
		})
	}
}

func TestMigrateSkipsWhenScriptUnitPinsLegacyDirs(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	legacy := legacyFixture(t, root)
	mustWrite(t, SystemUnitOverridePath, "[Service]\nEnvironment=\"HS_PRX_CONFIG_DIR="+legacy.ConfigDir+"\"\n", 0o644)

	res, err := MigrateRootToSystemDirs(false, false)
	if err != nil || res.Migrated || res.Reason != MigrateReasonLegacyUnit {
		t.Fatalf("expected legacy_unit_in_use, got %+v err=%v", res, err)
	}
	if _, err := os.Stat(SystemConfigDir); !os.IsNotExist(err) {
		t.Fatalf("nothing may be created while a legacy unit pins the old dirs (err=%v)", err)
	}

	// `daemon install --system` rewrites the unit and therefore ignores the guard.
	res, err = MigrateRootToSystemDirs(false, true)
	if err != nil || !res.Migrated {
		t.Fatalf("expected migration when ignoring the legacy unit, got %+v err=%v", res, err)
	}

	// A unit that already points at the system dirs does not block anything.
	root2 := withPathHooks(t, "linux", 0, "")
	legacyFixture(t, root2)
	mustWrite(t, SystemUnitOverridePath, "[Service]\nEnvironment=\"HS_PRX_CONFIG_DIR="+SystemConfigDir+"\"\n", 0o644)
	res, err = MigrateRootToSystemDirs(false, false)
	if err != nil || !res.Migrated {
		t.Fatalf("unit pinned to system dirs must not block migration, got %+v err=%v", res, err)
	}
}

func TestMigrateNotApplicable(t *testing.T) {
	root := withPathHooks(t, "linux", 1000, "")
	legacyFixture(t, root)
	res, err := MigrateRootToSystemDirs(false, false)
	if err != nil || res.Reason != MigrateReasonNotApplicable {
		t.Fatalf("non-root: expected not_applicable, got %+v err=%v", res, err)
	}

	pathsGeteuid = func() int { return 0 }
	t.Setenv("HS_PRX_CONFIG_DIR", filepath.Join(root, "custom"))
	res, err = MigrateRootToSystemDirs(false, false)
	if err != nil || res.Reason != MigrateReasonNotApplicable {
		t.Fatalf("env override: expected not_applicable, got %+v err=%v", res, err)
	}
	t.Setenv("HS_PRX_CONFIG_DIR", "")

	root2 := withPathHooks(t, "linux", 0, filepath.Join(t.TempDir(), "empty-root-home"))
	_ = root2
	res, err = MigrateRootToSystemDirs(false, false)
	if err != nil || res.Reason != MigrateReasonNoLegacy || res.Migrated {
		t.Fatalf("no legacy data: expected no_legacy_data, got %+v err=%v", res, err)
	}
}

func assertNoStages(t *testing.T, p Paths) {
	t.Helper()
	for _, dir := range []string{p.ConfigDir, p.DataDir} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), migrateStagePrefix) {
				t.Fatalf("stage directory %s left in %s", e.Name(), dir)
			}
		}
	}
}

func TestMigrateConcurrentRunsAreSerialised(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	legacyFixture(t, root)

	type outcome struct {
		res MigrationResult
		err error
	}
	results := make(chan outcome, 4)
	for i := 0; i < 4; i++ {
		go func() {
			res, err := MigrateRootToSystemDirs(false, false)
			results <- outcome{res, err}
		}()
	}
	migrated := 0
	for i := 0; i < 4; i++ {
		o := <-results
		if o.err != nil {
			t.Fatalf("concurrent migration failed: %v", o.err)
		}
		if o.res.Migrated {
			migrated++
		} else if o.res.Reason != MigrateReasonAlreadyDone {
			t.Fatalf("unexpected concurrent result %+v", o.res)
		}
	}
	if migrated != 1 {
		t.Fatalf("exactly one run may migrate, got %d", migrated)
	}
	assertNoStages(t, SystemPaths())
	if _, err := os.Stat(filepath.Join(SystemPaths().BinDir, "hs-prx-core")); err != nil {
		t.Fatalf("data incomplete after concurrent runs: %v", err)
	}
}

func TestMigrateWarnsAboutCoreBinaryInHomeDir(t *testing.T) {
	root := withPathHooks(t, "linux", 0, "")
	legacy := legacyFixture(t, root)
	mustWrite(t, legacy.ConfigFile, `{"version":1,"updates":{"core_binary_path":"/root/bin/my-core"}}`, 0o600)
	res, err := MigrateRootToSystemDirs(false, false)
	if err != nil || !res.Migrated {
		t.Fatalf("migrate: %+v err=%v", res, err)
	}
	if !strings.Contains(res.Message, "/root/bin/my-core") || !strings.Contains(res.Message, "ProtectHome") {
		t.Fatalf("expected a ProtectHome warning for core_binary_path, got %q", res.Message)
	}
	for p, want := range map[string]bool{"/root": true, "/root/x": true, "/home/a/b": true, "/run/user/0/x": true, "/rootfs/x": false, "/usr/local/lib/hs-prx/c": false, "/homework": false} {
		if got := HomeDirPath(p); got != want {
			t.Errorf("HomeDirPath(%q) = %v, want %v", p, got, want)
		}
	}
}
