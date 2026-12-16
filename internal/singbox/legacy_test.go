//go:build !windows

package singbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

func testPaths(root string) config.Paths {
	return config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     filepath.Join(root, "data", "bin"),
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist (err=%v)", path, err)
	}
}

func TestBundledCoreUsesNewName(t *testing.T) {
	root := t.TempDir()
	bundledDir := filepath.Join(root, "bundled")
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)
	writeFakeSingbox(t, filepath.Join(bundledDir, CoreBinaryName), "1.14.6")

	info, err := NewManager(testPaths(root)).ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(bundledDir, CoreBinaryName) || info.Source != SourceBundled || info.Version != "1.14.6" {
		t.Fatalf("unexpected %+v", info)
	}
}

func TestLegacyManagedCoreIsRenamed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "no-bundled"))
	paths := testPaths(root)
	legacy := filepath.Join(paths.BinDir, LegacyCoreBinaryName)
	writeFakeSingbox(t, legacy, "1.13.0")

	info, err := NewManager(paths).ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(paths.BinDir, CoreBinaryName) || info.Source != SourceManaged || info.Version != "1.13.0" {
		t.Fatalf("legacy managed core not adopted: %+v", info)
	}
	assertMissing(t, legacy)

	// A stale legacy leftover next to a newer hs-prx-core is simply dropped.
	writeFakeSingbox(t, legacy, "1.12.0")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(legacy, old, old); err != nil {
		t.Fatal(err)
	}
	info, err = NewManager(paths).ResolveBinaryInfo(context.Background(), "")
	if err != nil || info.Version != "1.13.0" {
		t.Fatalf("stale legacy must not win: %+v err=%v", info, err)
	}
	assertMissing(t, legacy)
}

func TestLegacyManagedSymlinkIsKept(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "no-bundled"))
	paths := testPaths(root)
	writeFakeSingbox(t, filepath.Join(paths.BinDir, "versions", "sing-box-1.13.2"), "1.13.2")
	if err := os.Symlink(filepath.Join("versions", "sing-box-1.13.2"), filepath.Join(paths.BinDir, LegacyCoreBinaryName)); err != nil {
		t.Fatal(err)
	}
	info, err := NewManager(paths).ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(paths.BinDir, CoreBinaryName) || info.Version != "1.13.2" {
		t.Fatalf("relative legacy symlink must be adopted as a link: %+v", info)
	}
	if fi, err := os.Lstat(info.Path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected hs-prx-core to remain a symlink (err=%v)", err)
	}
}

func TestLegacyBundledCoreRenamedInDedicatedDir(t *testing.T) {
	root := t.TempDir()
	bundledDir := filepath.Join(root, "lib", "hs-prx")
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)
	legacy := filepath.Join(bundledDir, LegacyCoreBinaryName)
	writeFakeSingbox(t, legacy, "1.14.6")

	info, err := NewManager(testPaths(root)).ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(bundledDir, CoreBinaryName) || info.Source != SourceBundled || info.Version != "1.14.6" {
		t.Fatalf("legacy bundled core not renamed in place: %+v", info)
	}
	assertMissing(t, legacy)
}

func TestLegacyBundledCoreCopiedWhenDirReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	bundledDir := filepath.Join(root, "lib", "hs-prx")
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)
	legacy := filepath.Join(bundledDir, LegacyCoreBinaryName)
	writeFakeSingbox(t, legacy, "1.14.6")
	if err := os.Chmod(bundledDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bundledDir, 0o755) })
	paths := testPaths(root)
	managed := filepath.Join(paths.BinDir, CoreBinaryName)
	mgr := NewManager(paths)

	info, err := mgr.ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != managed || info.Source != SourceManaged || info.Version != "1.14.6" {
		t.Fatalf("read-only legacy core must be copied into BinDir: %+v", info)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("read-only legacy core must stay untouched: %v", err)
	}
	st1, _ := os.Stat(managed)

	// Next start: the copy is recognised (same mtime) and not redone.
	if _, err := mgr.ResolveBinaryInfo(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(managed)
	if !os.SameFile(st1, st2) {
		t.Fatalf("legacy core copied again on the second resolve")
	}

	// Version preference still holds: a core updated by the updater (newer) is kept...
	writeFakeSingbox(t, managed, "1.15.0")
	future := time.Now().Add(-time.Minute)
	_ = os.Chtimes(managed, future, future)
	_ = os.Chmod(bundledDir, 0o755)
	writeFakeSingbox(t, legacy, "1.14.6") // legacy file rewritten -> newer mtime than the managed core
	_ = os.Chmod(bundledDir, 0o555)
	info, err = mgr.ResolveBinaryInfo(context.Background(), "")
	if err != nil || info.Version != "1.15.0" || info.Path != managed {
		t.Fatalf("newer managed core must win over an older legacy one: %+v err=%v", info, err)
	}
	// ...while a strictly newer legacy core replaces an older managed one.
	writeFakeSingbox(t, managed, "1.13.0")
	_ = os.Chtimes(managed, future, future)
	info, err = mgr.ResolveBinaryInfo(context.Background(), "")
	if err != nil || info.Version != "1.14.6" || info.Path != managed {
		t.Fatalf("newer legacy core must replace an older managed one: %+v err=%v", info, err)
	}
	entries, _ := os.ReadDir(paths.BinDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".core-adopt-") {
			t.Fatalf("temporary adopt file left behind: %s", e.Name())
		}
	}
}

func TestLegacyCoreNextToExecutableIsCopiedNotRenamed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", "")
	exeDir := filepath.Join(root, "usr-local-bin")
	if err := os.MkdirAll(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := executablePathFn
	executablePathFn = func() (string, error) { return filepath.Join(exeDir, "hs-prx"), nil }
	t.Cleanup(func() { executablePathFn = old })
	if FindBundledBinary() != "" {
		t.Skip("a system-wide hs-prx-core exists on this host")
	}
	legacy := filepath.Join(exeDir, LegacyCoreBinaryName)
	writeFakeSingbox(t, legacy, "1.14.6")
	paths := testPaths(root)

	info, err := NewManager(paths).ResolveBinaryInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(paths.BinDir, CoreBinaryName) || info.Source != SourceManaged {
		t.Fatalf("legacy core in a shared bin dir must be copied to BinDir: %+v", info)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("a sing-box next to the executable (possibly the user's own) must never be renamed: %v", err)
	}
}

func TestCustomCorePathIsUsedAsIs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "none"))
	custom := filepath.Join(root, "opt", "sing-box")
	writeFakeSingbox(t, custom, "1.12.0")
	info, err := NewManager(testPaths(root)).ResolveBinaryInfo(context.Background(), custom)
	if err != nil || info.Path != custom || info.Source != SourceCustom {
		t.Fatalf("custom core_binary_path must be respected verbatim: %+v err=%v", info, err)
	}
	if _, err := os.Stat(custom); err != nil {
		t.Fatalf("custom binary must not be renamed: %v", err)
	}
}

func TestCoreCommandLineHidesUpstreamName(t *testing.T) {
	sleepBin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not available")
	}
	paths := testPaths(t.TempDir())
	mgr := NewManager(paths)
	cfgPath := mgr.runtimeConfigPath()
	if cfgPath != filepath.Join(paths.RuntimeDir, "core.json") || mgr.pidFilePath() != filepath.Join(paths.RuntimeDir, "core.pid") {
		t.Fatalf("unexpected runtime file names: %s %s", cfgPath, mgr.pidFilePath())
	}
	run := coreCommand(nil, "/opt/whatever/sing-box", "run", "-c", cfgPath)
	if got := strings.Join(run.Args, " "); got != "hs-prx-core run -c "+cfgPath {
		t.Fatalf("unexpected core argv: %q", got)
	}

	// A real (non-script) executable keeps the substituted argv[0] in the process table.
	cmd := coreCommand(nil, sleepBin, "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var cmdline string
	for i := 0; i < 40; i++ {
		if c, ok := processCmdline(cmd.Process.Pid); ok {
			cmdline = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.HasPrefix(cmdline, "hs-prx-core 30") || strings.Contains(cmdline, "sing-box") {
		t.Fatalf("process listing should show hs-prx-core, got %q", cmdline)
	}
}

// startFakeCore starts a long-running shell script (its own process group) whose command line is
// "<script> run -c <cfgPath>", just like a real core child.
func startFakeCore(t *testing.T, dir, name, cfgPath string) *exec.Cmd {
	t.Helper()
	script := filepath.Join(dir, name)
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 0.1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, "run", "-c", cfgPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	})
	// Wait until the command line is visible.
	for i := 0; i < 40; i++ {
		if c, ok := processCmdline(cmd.Process.Pid); ok && strings.Contains(c, cfgPath) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return cmd
}

func waitExited(cmd *exec.Cmd, d time.Duration) bool {
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

func TestReapStalePIDHandlesNewAndLegacyRuntimeFiles(t *testing.T) {
	root := t.TempDir()
	paths := testPaths(root)
	if err := os.MkdirAll(paths.RuntimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths)
	rt := paths.RuntimeDir
	scripts := filepath.Join(root, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}

	newCore := startFakeCore(t, scripts, CoreBinaryName, filepath.Join(rt, "core.json"))
	legacyCore := startFakeCore(t, scripts, LegacyCoreBinaryName, filepath.Join(rt, "sing-box.json"))
	// A process of ANOTHER instance (different runtime dir) recorded in our legacy pid file must
	// survive: only this instance's runtime config path qualifies.
	otherRT := filepath.Join(root, "other", "runtime")
	foreign := startFakeCore(t, scripts, "foreign-core", filepath.Join(otherRT, "core.json"))

	writePID := func(name string, pid int) {
		if err := os.WriteFile(filepath.Join(rt, name), []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writePID("core.pid", newCore.Process.Pid)
	writePID("sing-box.pid", legacyCore.Process.Pid)
	for _, f := range []string{"sing-box.json", "sing-box.check.json"} {
		if err := os.WriteFile(filepath.Join(rt, f), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr.reapStalePID()

	if !waitExited(newCore, 5*time.Second) {
		t.Fatalf("orphaned hs-prx-core (core.pid) was not terminated")
	}
	if !waitExited(legacyCore, 5*time.Second) {
		t.Fatalf("orphaned legacy core (sing-box.pid) was not terminated")
	}
	for _, f := range []string{"core.pid", "sing-box.pid", "sing-box.json", "sing-box.check.json"} {
		assertMissing(t, filepath.Join(rt, f))
	}

	// Foreign process recorded in our pid file: pid file removed, process untouched.
	writePID("core.pid", foreign.Process.Pid)
	mgr.reapStalePID()
	if err := syscall.Kill(foreign.Process.Pid, 0); err != nil {
		t.Fatalf("a process running another instance's config must never be killed: %v", err)
	}
	assertMissing(t, filepath.Join(rt, "core.pid"))
	_ = syscall.Kill(-foreign.Process.Pid, syscall.SIGTERM)
	waitExited(foreign, 3*time.Second)
}

func TestCmdlineRunsConfig(t *testing.T) {
	cfg := "/var/lib/hs-prx/runtime/core.json"
	cases := map[string]bool{
		"hs-prx-core run -c " + cfg:                               true,
		"/usr/lib/hs-prx/sing-box run -c " + cfg + " --extra":     true,
		"/bin/sh /x/hs-prx-core run -c " + cfg:                    true,
		"hs-prx-core run -c " + cfg + ".bak":                      false,
		"hs-prx-core check -c " + cfg:                             false,
		"sing-box run -c /var/lib/hs-prx/other/runtime/core.json": false,
		"vim " + cfg: false,
		"hs-prx-core run -c /var/lib/hs-prx/runtime/core.json.old": false,
	}
	for cmdline, want := range cases {
		if got := cmdlineRunsConfig(cmdline, cfg); got != want {
			t.Errorf("cmdlineRunsConfig(%q) = %v, want %v", cmdline, got, want)
		}
	}
}
