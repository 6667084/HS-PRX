package updater

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func newRulesTestManager(t *testing.T, files ...string) (*Manager, config.Paths) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "no-bundled"))
	paths := config.PathsFromDirs(filepath.Join(root, "cfg"), filepath.Join(root, "data"))
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("SRS-test-fixture-new:" + strings.TrimPrefix(r.URL.Path, "/")))
	}))
	t.Cleanup(server.Close)
	sources := make([]RuleSource, 0, len(files))
	for _, f := range files {
		sources = append(sources, RuleSource{Filename: f, URL: server.URL + "/" + f})
	}
	manager := NewManager(paths, config.DefaultConfig)
	manager.SetEndpoints(server.URL, sources)
	return manager, paths
}

func noTempFilesLeft(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upd-tmp-") || strings.HasPrefix(e.Name(), ".upd-bak-") {
			t.Fatalf("temporary or backup file left behind: %s", e.Name())
		}
	}
}

func TestUpdateRulesLeavesEveryFileUntouchedWhenOneCannotBeReplaced(t *testing.T) {
	manager, paths := newRulesTestManager(t, "geosite-cn.srs", "geoip-cn.srs")
	first := filepath.Join(paths.RulesDir, "geosite-cn.srs")
	const previous = "SRS-test-fixture-old-rule"
	if err := os.WriteFile(first, []byte(previous), 0o644); err != nil {
		t.Fatal(err)
	}
	// The second destination is occupied by a directory, so it can never be replaced.
	if err := os.Mkdir(filepath.Join(paths.RulesDir, "geoip-cn.srs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.UpdateRules(context.Background()); err == nil {
		t.Fatal("update must fail")
	}
	if got, _ := os.ReadFile(first); string(got) != previous {
		t.Fatalf("failed batch replaced geosite-cn.srs: %q", got)
	}
	if manager.State().RulesError == "" {
		t.Fatal("the failure must be recorded in the update state")
	}
	noTempFilesLeft(t, paths.RulesDir)
}

func TestCommitRuleFilesRollsBackWhenARenameFails(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "a.srs")
	created := filepath.Join(dir, "b.srs")
	failing := filepath.Join(dir, "c.srs")
	if err := os.WriteFile(existing, []byte("old-a"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(failing, []byte("old-c"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := renameRuleFile
	t.Cleanup(func() { renameRuleFile = orig })
	renameRuleFile = func(from, to string) error {
		if to == failing {
			return errors.New("simulated rename failure")
		}
		return os.Rename(from, to)
	}

	err := commitRuleFiles([]ruleFileUpdate{
		{dest: existing, data: []byte("new-a")},
		{dest: created, data: []byte("new-b")},
		{dest: failing, data: []byte("new-c")},
	})
	if err == nil || !strings.Contains(err.Error(), "simulated rename failure") {
		t.Fatalf("commit error = %v", err)
	}
	if got, _ := os.ReadFile(existing); string(got) != "old-a" {
		t.Fatalf("a.srs not restored: %q", got)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(existing); info == nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("a.srs permissions not restored: %v", info)
		}
	}
	if _, statErr := os.Stat(created); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("b.srs did not exist before and must be removed again (stat err %v)", statErr)
	}
	if got, _ := os.ReadFile(failing); string(got) != "old-c" {
		t.Fatalf("c.srs changed: %q", got)
	}
	noTempFilesLeft(t, dir)

	// Without the injected failure the whole batch is applied.
	renameRuleFile = orig
	if err := commitRuleFiles([]ruleFileUpdate{
		{dest: existing, data: []byte("new-a")},
		{dest: created, data: []byte("new-b")},
	}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{existing: "new-a", created: "new-b"} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Fatalf("%s = %q, want %q", filepath.Base(path), got, want)
		}
	}
	noTempFilesLeft(t, dir)
}

// failMidBatch makes the rename onto failing fail and, from then on, every attempt to write a
// file fail as on a full disk. It returns how many writes were refused.
func failMidBatch(t *testing.T, failing string) *atomic.Int32 {
	t.Helper()
	origRename, origWrite := renameRuleFile, writeRuleTemp
	t.Cleanup(func() { renameRuleFile, writeRuleTemp = origRename, origWrite })
	var diskFull atomic.Bool
	refused := &atomic.Int32{}
	renameRuleFile = func(from, to string) error {
		if to == failing {
			diskFull.Store(true)
			return errors.New("simulated rename failure")
		}
		return os.Rename(from, to)
	}
	writeRuleTemp = func(dir string, data []byte, perm os.FileMode) (string, error) {
		if diskFull.Load() {
			refused.Add(1)
			return "", errors.New("no space left on device")
		}
		return writeTempBytes(dir, data, perm)
	}
	return refused
}

// Once the batch has started replacing files the disk may be full: the rollback must not need
// to write anything (it only renames the backups prepared before the first replacement).
func TestCommitRuleFilesRollsBackWithoutWritingWhenDiskIsFull(t *testing.T) {
	for _, linkWorks := range []bool{true, false} {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a.srs"), filepath.Join(dir, "b.srs")
		if err := os.WriteFile(a, []byte("old-a"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b, []byte("old-b"), 0o644); err != nil {
			t.Fatal(err)
		}
		origA, err := os.Stat(a)
		if err != nil {
			t.Fatal(err)
		}
		refused := failMidBatch(t, b)
		if !linkWorks {
			origLink := linkRuleBackup
			linkRuleBackup = func(string, string) error { return errors.New("links not supported") }
			t.Cleanup(func() { linkRuleBackup = origLink })
		}

		err = commitRuleFiles([]ruleFileUpdate{{dest: a, data: []byte("new-a")}, {dest: b, data: []byte("new-b")}})
		if err == nil || !strings.Contains(err.Error(), "已恢复") {
			t.Fatalf("link=%v: commit error = %v, want a restored batch", linkWorks, err)
		}
		if got, _ := os.ReadFile(a); string(got) != "old-a" {
			t.Fatalf("link=%v: a.srs not restored: %q", linkWorks, got)
		}
		if runtime.GOOS != "windows" {
			if info, _ := os.Stat(a); info == nil || info.Mode().Perm() != 0o640 {
				t.Fatalf("link=%v: a.srs permissions not restored: %v", linkWorks, info)
			}
		}
		if got, _ := os.ReadFile(b); string(got) != "old-b" {
			t.Fatalf("link=%v: b.srs changed: %q", linkWorks, got)
		}
		if cur, _ := os.Stat(a); linkWorks && (cur == nil || !os.SameFile(cur, origA)) {
			t.Fatal("with hard links the original file itself must be put back (no content rewritten)")
		}
		if refused.Load() != 0 {
			t.Fatalf("link=%v: the rollback tried to write %d file(s)", linkWorks, refused.Load())
		}
		noTempFilesLeft(t, dir)
	}
}
