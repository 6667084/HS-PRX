//go:build !windows

package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

func withCoreAssetHooks(t *testing.T, goos, goarch string, glibc bool) {
	t.Helper()
	oldOS, oldArch, oldLoader := coreAssetGOOS, coreAssetGOARCH, glibcLoaderPresent
	t.Cleanup(func() { coreAssetGOOS, coreAssetGOARCH, glibcLoaderPresent = oldOS, oldArch, oldLoader })
	coreAssetGOOS, coreAssetGOARCH = goos, goarch
	glibcLoaderPresent = func(string) bool { return glibc }
}

// buildUpstreamCoreTarGz mimics an upstream release archive: <dir>/sing-box + LICENSE.
func buildUpstreamCoreTarGz(t *testing.T, dir, ver string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name string, body []byte, mode int64) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: dir + "/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	add(dir+"/sing-box", []byte(fmt.Sprintf("#!/bin/sh\necho \"sing-box version %s\"\n", ver)), 0o755)
	add(dir+"/LICENSE", []byte("GPL-3.0-or-later"), 0o644)
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestCoreAssetCandidates(t *testing.T) {
	mgr := NewManager(testUpdaterPaths(t.TempDir()), nil)
	cases := []struct {
		name         string
		goos, goarch string
		glibc        bool
		kind         InstallKind
		want         []string
	}{
		{"glibc host", "linux", "amd64", true, InstallSelf, []string{"sing-box-1.14.6-linux-amd64.tar.gz"}},
		{"deb host", "linux", "arm64", true, InstallDeb, []string{"sing-box-1.14.6-linux-arm64.tar.gz"}},
		{"no glibc loader", "linux", "arm64", false, InstallSelf, []string{"sing-box-1.14.6-linux-arm64-musl.tar.gz", "sing-box-1.14.6-linux-arm64.tar.gz"}},
		{"container with glibc", "linux", "amd64", true, InstallContainer, []string{"sing-box-1.14.6-linux-amd64-musl.tar.gz", "sing-box-1.14.6-linux-amd64.tar.gz"}},
		{"macOS", "darwin", "arm64", false, InstallContainer, []string{"sing-box-1.14.6-darwin-arm64.tar.gz"}},
	}
	for _, tc := range cases {
		withCoreAssetHooks(t, tc.goos, tc.goarch, tc.glibc)
		mgr.SetInstallKind(tc.kind)
		if got := mgr.coreAssetCandidates("1.14.6"); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: candidates = %v, want %v", tc.name, got, tc.want)
		}
	}
	if glibcLoaderPaths["amd64"] != "/lib64/ld-linux-x86-64.so.2" || glibcLoaderPaths["arm64"] != "/lib/ld-linux-aarch64.so.1" {
		t.Fatalf("unexpected glibc loader paths %v", glibcLoaderPaths)
	}
}

type fakeCoreRelease struct {
	srv        *httptest.Server
	mu         sync.Mutex
	downloaded []string
	digests    map[string]string // asset -> "sha256:..." ("" = no digest)
	archives   map[string][]byte
}

func newFakeCoreRelease(t *testing.T, ver string, assets map[string][]byte) *fakeCoreRelease {
	t.Helper()
	f := &fakeCoreRelease{digests: map[string]string{}, archives: assets}
	for name, data := range assets {
		sum := sha256.Sum256(data)
		f.digests[name] = "sha256:" + hex.EncodeToString(sum[:])
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/release" {
			var list []map[string]string
			f.mu.Lock()
			for name := range f.archives {
				list = append(list, map[string]string{"name": name, "browser_download_url": f.srv.URL + "/dl/" + name, "digest": f.digests[name]})
			}
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + ver, "assets": list})
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		f.mu.Lock()
		data, ok := f.archives[name]
		if ok {
			f.downloaded = append(f.downloaded, name)
		}
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCoreRelease) setDigest(asset, digest string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.digests[asset] = digest
}

func newCoreTestManager(t *testing.T, releaseURL string, kind InstallKind) (*Manager, config.Paths) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(root, "no-bundled"))
	paths := testUpdaterPaths(root)
	cfg := config.DefaultConfig()
	mgr := NewManager(paths, func() config.Config { return cfg })
	mgr.SetInstallKind(kind)
	mgr.SetEndpoints(releaseURL, []RuleSource{})
	return mgr, paths
}

func TestUpdateCoreInstallsMuslBuildInContainers(t *testing.T) {
	withCoreAssetHooks(t, "linux", "arm64", true)
	const ver = "1.14.99"
	musl := "sing-box-" + ver + "-linux-arm64-musl"
	glibc := "sing-box-" + ver + "-linux-arm64"
	rel := newFakeCoreRelease(t, ver, map[string][]byte{
		musl + ".tar.gz":  buildUpstreamCoreTarGz(t, musl, ver),
		glibc + ".tar.gz": buildUpstreamCoreTarGz(t, glibc, ver),
	})

	mgr, paths := newCoreTestManager(t, rel.srv.URL+"/release", InstallContainer)
	res, err := mgr.UpdateCore(context.Background())
	if err != nil {
		t.Fatalf("UpdateCore: %v", err)
	}
	if !res.Updated || res.Version != ver || res.Path != filepath.Join(paths.BinDir, singbox.CoreBinaryName) {
		t.Fatalf("unexpected result %+v", res)
	}
	if !reflect.DeepEqual(rel.downloaded, []string{musl + ".tar.gz"}) {
		t.Fatalf("container must download the static musl build, downloaded %v", rel.downloaded)
	}
	entries, _ := os.ReadDir(paths.BinDir)
	if len(entries) != 1 || entries[0].Name() != singbox.CoreBinaryName {
		t.Fatalf("musl core must land as BinDir/hs-prx-core only, got %v", entries)
	}
}

func TestUpdateCoreMuslWhenGlibcLoaderMissingAndDigestVerified(t *testing.T) {
	withCoreAssetHooks(t, "linux", "amd64", false)
	const ver = "1.14.99"
	musl := "sing-box-" + ver + "-linux-amd64-musl"
	rel := newFakeCoreRelease(t, ver, map[string][]byte{
		musl + ".tar.gz": buildUpstreamCoreTarGz(t, musl, ver),
	})
	// A wrong published digest for the musl asset must be rejected before anything is written.
	rel.setDigest(musl+".tar.gz", "sha256:"+strings.Repeat("0", 64))

	mgr, paths := newCoreTestManager(t, rel.srv.URL+"/release", InstallSelf)
	if _, err := mgr.UpdateCore(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") || !strings.Contains(err.Error(), musl) {
		t.Fatalf("expected SHA-256 mismatch for the musl asset, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.BinDir, singbox.CoreBinaryName)); !os.IsNotExist(err) {
		t.Fatalf("nothing may be installed after a digest mismatch (err=%v)", err)
	}

	sum := sha256.Sum256(rel.archives[musl+".tar.gz"])
	rel.setDigest(musl+".tar.gz", "sha256:"+hex.EncodeToString(sum[:]))
	res, err := mgr.UpdateCore(context.Background())
	if err != nil || !res.Updated || res.Version != ver {
		t.Fatalf("musl update with valid digest failed: %+v err=%v", res, err)
	}
}

func TestUpdateCoreKeepsGlibcAssetOnGlibcHostsAndFallsBack(t *testing.T) {
	const ver = "1.14.99"
	glibc := "sing-box-" + ver + "-linux-amd64"
	musl := glibc + "-musl"

	// Regular glibc host: the default asset is used even if a musl build exists.
	withCoreAssetHooks(t, "linux", "amd64", true)
	rel := newFakeCoreRelease(t, ver, map[string][]byte{
		glibc + ".tar.gz": buildUpstreamCoreTarGz(t, glibc, ver),
		musl + ".tar.gz":  buildUpstreamCoreTarGz(t, musl, ver),
	})
	mgr, _ := newCoreTestManager(t, rel.srv.URL+"/release", InstallDeb)
	if _, err := mgr.UpdateCore(context.Background()); err != nil {
		t.Fatalf("UpdateCore: %v", err)
	}
	if !reflect.DeepEqual(rel.downloaded, []string{glibc + ".tar.gz"}) {
		t.Fatalf("glibc host must keep the default asset, downloaded %v", rel.downloaded)
	}

	// Container + release without a musl build: fall back to the default asset.
	rel2 := newFakeCoreRelease(t, ver, map[string][]byte{
		glibc + ".tar.gz": buildUpstreamCoreTarGz(t, glibc, ver),
	})
	mgr2, _ := newCoreTestManager(t, rel2.srv.URL+"/release", InstallContainer)
	if _, err := mgr2.UpdateCore(context.Background()); err != nil {
		t.Fatalf("UpdateCore fallback: %v", err)
	}
	if !reflect.DeepEqual(rel2.downloaded, []string{glibc + ".tar.gz"}) {
		t.Fatalf("expected fallback to the default asset, downloaded %v", rel2.downloaded)
	}
}
