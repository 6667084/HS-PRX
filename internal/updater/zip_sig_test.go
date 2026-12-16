package updater

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"strings"
	"testing"
)

func buildTestZip(t *testing.T, files map[string][]byte, symlinks map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	for name, target := range symlinks {
		hdr := &zip.FileHeader{Name: name}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip symlink %s: %v", name, err)
		}
		if _, err := w.Write([]byte(target)); err != nil {
			t.Fatalf("zip symlink body %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestValidateSafeZipPathRejectsHazards(t *testing.T) {
	badPaths := []string{
		"",
		"../evil.exe",
		"a/../../evil.exe",
		"/etc/passwd",
		`\Windows\System32\evil.dll`,
		`C:\evil.exe`,
		`\\server\share\evil.exe`,
		"hs-prx.exe:ads",
		"CON",
		"dir/nul.txt",
		"COM1.exe",
		"LPT9",
		"file. ",
		"file.",
		"bad\x00name",
		"bad\nname",
	}
	for _, p := range badPaths {
		if _, err := ValidateSafeZipPath(p); err == nil {
			t.Errorf("expected ValidateSafeZipPath(%q) to fail", p)
		}
	}
	goodPaths := []string{
		"hs-prx.exe",
		"hs-prx-1.16.0/hs-prx-core.exe",
		"rules/geosite-cn.srs",
	}
	for _, p := range goodPaths {
		if _, err := ValidateSafeZipPath(p); err != nil {
			t.Errorf("expected ValidateSafeZipPath(%q) to succeed, got %v", p, err)
		}
	}
}

func TestExtractSingboxFromZipAndAllowlistSecurity(t *testing.T) {
	// Valid Windows upstream sing-box zip
	goodZip := buildTestZip(t, map[string][]byte{
		"sing-box-1.14.6-windows-amd64/LICENSE":      []byte("GPL"),
		"sing-box-1.14.6-windows-amd64/sing-box.exe": []byte("MZ-fake-singbox"),
	}, nil)
	got, err := ExtractSingboxFromZip(goodZip)
	if err != nil || string(got) != "MZ-fake-singbox" {
		t.Fatalf("ExtractSingboxFromZip valid failed: %q, %v", string(got), err)
	}

	// Reject case-colliding entries
	collidingZip := buildTestZip(t, map[string][]byte{
		"pkg/sing-box.exe": []byte("A"),
		"pkg/SING-BOX.EXE": []byte("B"),
	}, nil)
	if _, err := ExtractSingboxFromZip(collidingZip); err == nil {
		t.Fatalf("expected case-colliding zip to be rejected")
	}

	// Reject symlink entry
	symZip := buildTestZip(t, map[string][]byte{
		"pkg/sing-box.exe": []byte("MZ"),
	}, map[string]string{
		"pkg/link": "../../outside",
	})
	if _, err := ExtractSingboxFromZip(symZip); err == nil {
		t.Fatalf("expected symlink zip to be rejected")
	}

	// Allowlisted portable ZIP extraction rejects unexpected files
	allow := map[string]bool{
		"hs-prx.exe":         true,
		"hs-prx-desktop.exe": true,
	}
	evilPortable := buildTestZip(t, map[string][]byte{
		"hs-prx.exe":  []byte("MZ1"),
		"payload.bat": []byte("evil"),
	}, nil)
	if _, err := ExtractAllowlistedZip(evilPortable, allow, t.TempDir()); err == nil {
		t.Fatalf("expected unexpected file in portable zip to be rejected")
	}

	okPortable := buildTestZip(t, map[string][]byte{
		"hs-prx-1.16.0/hs-prx.exe":         []byte("MZ1"),
		"hs-prx-1.16.0/HS-PRX-Desktop.exe": []byte("MZ2"),
	}, nil)
	out, err := ExtractAllowlistedZip(okPortable, allow, t.TempDir())
	if err != nil || len(out) != 2 {
		t.Fatalf("expected valid portable zip extraction, got (%v, %v)", out, err)
	}
}

func TestManifestSignatureAndStrictChecksums(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	validSums := []byte(
		strings.Repeat("a", 64) + "  HS-PRX-1.16.0-windows-amd64-setup.exe\n" +
			strings.Repeat("b", 64) + "  hs-prx-1.16.0-windows-amd64.zip\n",
	)
	sig := SignManifest(validSums, priv)

	// Positive verification (including key rotation list)
	if err := VerifyManifestSignature(validSums, sig, []ed25519.PublicKey{otherPub, pub}); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// Negative: tampered manifest byte
	tampered := append([]byte(nil), validSums...)
	tampered[0] = 'c'
	if err := VerifyManifestSignature(tampered, sig, []ed25519.PublicKey{pub}); err == nil {
		t.Fatalf("tampered manifest unexpectedly passed signature check")
	}
	// Negative: wrong key
	if err := VerifyManifestSignature(validSums, sig, []ed25519.PublicKey{otherPub}); err == nil {
		t.Fatalf("wrong public key unexpectedly passed signature check")
	}

	// Strict checksum parsing: accept valid, reject case-colliding duplicate filenames
	parsed, err := ParseChecksumsStrict(validSums)
	if err != nil || len(parsed) != 2 {
		t.Fatalf("ParseChecksumsStrict failed: %v", err)
	}
	dupSums := []byte(
		strings.Repeat("a", 64) + "  hs-prx-1.16.0-windows-amd64.zip\n" +
			strings.Repeat("b", 64) + "  HS-PRX-1.16.0-windows-amd64.zip\n",
	)
	if _, err := ParseChecksumsStrict(dupSums); err == nil {
		t.Fatalf("expected duplicate case-colliding checksums to be rejected")
	}
}
