package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func init() {
	// PBKDF2 at the production work factor is slow under -race; hashes record their own
	// iteration count, so a lower test value exercises exactly the same code paths.
	PasswordHashIterations = minPasswordHashIterations
}

const (
	testLegacyPass = "placeholder-legacy-pass"
	testShortPass  = "pw12"
)

func TestHashAndVerifyPassword(t *testing.T) {
	h, err := HashPassword(testLegacyPass)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$1000$") || strings.Contains(h, testLegacyPass) {
		t.Fatalf("unexpected hash encoding: %q", h)
	}
	if !VerifyPassword(h, testLegacyPass) {
		t.Fatal("correct password must verify")
	}
	for _, wrong := range []string{"", "placeholder-legacy-pasS", testLegacyPass + " "} {
		if VerifyPassword(h, wrong) {
			t.Fatalf("wrong password %q must not verify", wrong)
		}
	}
	h2, _ := HashPassword(testLegacyPass)
	if h2 == h {
		t.Fatal("hashes of the same password must use different random salts")
	}
	if _, err := HashPassword(""); err == nil {
		t.Fatal("empty password must not be hashed")
	}
	// Older versions had no length limit: long legacy passwords must still migrate and verify.
	long := strings.Repeat("placeholder-", 200)
	lh, err := HashPassword(long)
	if err != nil || !VerifyPassword(lh, long) {
		t.Fatalf("long legacy password must survive hashing: %v", err)
	}
	if err := CheckNewPassword(long); err == nil {
		t.Fatal("new passwords keep the 1024 byte limit")
	}
}

func TestVerifyPasswordRejectsMalformedOrAbusiveHashes(t *testing.T) {
	good, _ := HashPassword(testLegacyPass)
	parts := strings.Split(good, "$")
	salt, sum := parts[2], parts[3]
	cases := map[string]string{
		"empty":            "",
		"wrong scheme":     "pbkdf2-sha1$1000$" + salt + "$" + sum,
		"missing field":    "pbkdf2-sha256$1000$" + salt,
		"extra field":      good + "$x",
		"zero iterations":  "pbkdf2-sha256$0$" + salt + "$" + sum,
		"too few":          "pbkdf2-sha256$999$" + salt + "$" + sum,
		"too many (DoS)":   "pbkdf2-sha256$99999999$" + salt + "$" + sum,
		"leading zero":     "pbkdf2-sha256$01000$" + salt + "$" + sum,
		"signed":           "pbkdf2-sha256$+1000$" + salt + "$" + sum,
		"non numeric":      "pbkdf2-sha256$1e3$" + salt + "$" + sum,
		"bad salt base64":  "pbkdf2-sha256$1000$!!!$" + sum,
		"short salt":       "pbkdf2-sha256$1000$AAAA$" + sum,
		"bad hash base64":  "pbkdf2-sha256$1000$" + salt + "$%%%",
		"short hash":       "pbkdf2-sha256$1000$" + salt + "$AAAA",
		"plaintext stored": testLegacyPass,
	}
	for name, enc := range cases {
		if IsValidPasswordHash(enc) {
			t.Errorf("%s: %q must be reported invalid", name, enc)
		}
		if VerifyPassword(enc, testLegacyPass) {
			t.Errorf("%s: %q must never verify", name, enc)
		}
	}
	if !IsValidPasswordHash(good) {
		t.Fatal("well-formed hash reported invalid")
	}
}

func TestCheckNewPasswordAndUsername(t *testing.T) {
	if err := CheckNewPassword("1234567"); err == nil {
		t.Fatal("7 characters must be rejected")
	}
	if err := CheckNewPassword("12345678"); err != nil {
		t.Fatalf("8 characters must be accepted: %v", err)
	}
	if err := CheckNewPassword("密码密码密码密码"); err != nil {
		t.Fatalf("length counts characters, not bytes: %v", err)
	}
	if err := CheckNewPassword("line1\nline2x"); err == nil {
		t.Fatal("newlines must be rejected")
	}
	if err := CheckWebUsername(""); err == nil {
		t.Fatal("empty username must be rejected")
	}
	re := regexp.MustCompile(`^u[a-z0-9]{7}$`)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		u := RandomUsername()
		if !re.MatchString(u) || strings.Contains(u, "admin") {
			t.Fatalf("unexpected random username %q", u)
		}
		seen[u] = true
	}
	if len(seen) < 45 {
		t.Fatalf("random usernames collide too often: %d unique of 50", len(seen))
	}
}

func TestNormalizeHashesPlaintextOnce(t *testing.T) {
	cfg := DefaultConfig()
	cfg.API.WebUsername = "tester"
	cfg.API.WebPassword = testLegacyPass
	cfg.Normalize()
	if cfg.API.WebPassword != "" || !VerifyPassword(cfg.API.WebPasswordHash, testLegacyPass) {
		t.Fatalf("plaintext must be converted to a hash: %+v", cfg.API)
	}
	if !cfg.API.HasWebCredentials() || !cfg.API.HasAuth() {
		t.Fatal("hash-only credentials must count as configured")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := cfg.API.WebPasswordHash
	cfg.Normalize()
	if cfg.API.WebPasswordHash != h {
		t.Fatal("Normalize must not re-hash an existing hash")
	}

	// A legacy short password keeps working after migration (min length applies to new ones only).
	short := DefaultConfig()
	short.API.WebUsername = "tester"
	short.API.WebPassword = testShortPass
	short.Normalize()
	if !VerifyPassword(short.API.WebPasswordHash, testShortPass) {
		t.Fatal("legacy short password must survive migration")
	}

	// Legacy hand-written configs without a username still default to admin.
	legacy := DefaultConfig()
	legacy.API.WebPassword = testLegacyPass
	legacy.Normalize()
	if legacy.API.WebUsername != "admin" {
		t.Fatalf("legacy username fallback lost: %q", legacy.API.WebUsername)
	}

	red := cfg.Redacted()
	if red.API.WebPasswordHash != "" || red.API.WebPassword != "" {
		t.Fatal("Redacted must drop both the password and its hash")
	}
}

func writeLegacyConfig(t *testing.T, paths Paths, plain string) {
	t.Helper()
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	raw := map[string]any{
		"version": CurrentVersion,
		"api": map[string]any{
			"listen":       "127.0.0.1:23330",
			"web_username": "tester",
			"web_password": plain,
		},
	}
	data, _ := json.MarshalIndent(raw, "", "  ")
	if err := os.WriteFile(paths.ConfigFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func testPaths(t *testing.T) Paths {
	dir := t.TempDir()
	return Paths{
		ConfigDir:  filepath.Join(dir, "cfg"),
		ConfigFile: filepath.Join(dir, "cfg", "config.json"),
		DataDir:    filepath.Join(dir, "data"),
		BinDir:     filepath.Join(dir, "data", "bin"),
		RulesDir:   filepath.Join(dir, "data", "rules"),
		RuntimeDir: filepath.Join(dir, "data", "runtime"),
		LogFile:    filepath.Join(dir, "data", "hs-prx.log"),
		StateFile:  filepath.Join(dir, "data", "updater-state.json"),
	}
}

func TestStoreLoadMigratesPlaintextPassword(t *testing.T) {
	paths := testPaths(t)
	writeLegacyConfig(t, paths, testLegacyPass)
	store := NewStore(paths)

	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.WebPassword != "" || !VerifyPassword(cfg.API.WebPasswordHash, testLegacyPass) {
		t.Fatalf("in-memory config not migrated: %+v", cfg.API)
	}
	disk, _ := os.ReadFile(paths.ConfigFile)
	if strings.Contains(string(disk), testLegacyPass) || strings.Contains(string(disk), `"web_password"`) {
		t.Fatalf("plaintext must be gone from disk after migration:\n%s", disk)
	}
	if !strings.Contains(string(disk), `"web_password_hash"`) {
		t.Fatalf("hash must be persisted:\n%s", disk)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(paths.ConfigFile); st.Mode().Perm() != 0o600 {
			t.Fatalf("migrated config must stay 0600, got %v", st.Mode().Perm())
		}
	}

	again, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.API.WebPasswordHash != cfg.API.WebPasswordHash {
		t.Fatal("repeated loads must be idempotent (hash unchanged)")
	}
	disk2, _ := os.ReadFile(paths.ConfigFile)
	if string(disk2) != string(disk) {
		t.Fatal("a second load must not rewrite an already migrated file")
	}
}

func TestStoreLoadMigrationFailureKeepsOriginal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows directories ignore POSIX os.Chmod(0o500) read-only mode bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	paths := testPaths(t)
	writeLegacyConfig(t, paths, testLegacyPass)
	store := NewStore(paths)
	// Read-only directory without a lock file (e.g. a read-only mount of an old install): the
	// lock file cannot be created and the atomic rewrite (temp file + rename) cannot happen.
	_ = os.Remove(filepath.Join(paths.ConfigDir, ".config.lock"))
	before, _ := os.ReadFile(paths.ConfigFile)
	if err := os.Chmod(paths.ConfigDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(paths.ConfigDir, 0o700) })

	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("load must succeed even if the migration cannot be persisted: %v", err)
	}
	if cfg.API.WebPassword != "" || !VerifyPassword(cfg.API.WebPasswordHash, testLegacyPass) {
		t.Fatal("in-memory config must still be migrated")
	}
	after, _ := os.ReadFile(paths.ConfigFile)
	if string(after) != string(before) {
		t.Fatal("original file must remain untouched when persisting fails")
	}
	entries, _ := os.ReadDir(paths.ConfigDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".hs-prx-tmp-") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}

	// Once writable again, the next load completes the migration.
	_ = os.Chmod(paths.ConfigDir, 0o700)
	if _, err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if disk, _ := os.ReadFile(paths.ConfigFile); strings.Contains(string(disk), testLegacyPass) {
		t.Fatal("migration must be retried on the next load")
	}
}

func TestPublicHostsCleanValidateAndNormalize(t *testing.T) {
	good := map[string]string{
		"panel.example.test":               "panel.example.test",
		" Panel.Example.Test. ":            "panel.example.test",
		"https://panel.example.test:8443/": "panel.example.test",
		"http://panel.example.test":        "panel.example.test",
		"203.0.113.10":                     "203.0.113.10",
		"xn--fiqs8s.example.test":          "xn--fiqs8s.example.test",
	}
	for in, want := range good {
		got, err := CleanPublicHost(in)
		if err != nil || got != want {
			t.Errorf("CleanPublicHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "   ", "*.example.test", "user@panel.example.test", "panel example.test",
		"panel.example.test/path", "panel_example.test", "-panel.example.test", "panel..example.test",
		"https://panel.example.test/x", "panel.example.test/?q=1", "ftp://panel.example.test",
		"panel.example.test:abc", "panel.example.test:0", "panel.example.test:70000",
		"localhost", "app.localhost", "127.0.0.1", "0.0.0.0", "[::1]", "2001:db8::1", "中文.example.test",
	}
	for _, in := range bad {
		if h, err := CleanPublicHost(in); err == nil {
			t.Errorf("CleanPublicHost(%q) = %q, want error", in, h)
		}
	}

	cfg := DefaultConfig()
	cfg.API.PublicHosts = []string{"Panel.Example.Test", "panel.example.test.", "", "alt.example.test"}
	cfg.Normalize()
	if strings.Join(cfg.API.PublicHosts, ",") != "panel.example.test,alt.example.test" {
		t.Fatalf("normalize must lowercase and dedupe: %v", cfg.API.PublicHosts)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.API.IsPublicHost("panel.example.test") || cfg.API.IsPublicHost("other.example.test") {
		t.Fatal("IsPublicHost mismatch")
	}
	cfg.API.PublicHosts = []string{"panel.example.test/admin"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate must reject hosts with a path")
	}
	cfg.API.PublicHosts = []string{"*.example.test"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate must reject wildcards")
	}
}
