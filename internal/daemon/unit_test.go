//go:build !windows

package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

var hardeningDirectives = []string{
	"NoNewPrivileges=yes",
	"ProtectSystem=strict",
	"ReadWritePaths=-/etc/hs-prx /var/lib/hs-prx",
	"ProtectHome=read-only",
	"PrivateTmp=yes",
	"ProtectKernelTunables=yes",
	"ProtectKernelModules=yes",
	"ProtectControlGroups=yes",
	"RestrictSUIDSGID=yes",
	"LockPersonality=yes",
	"RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK",
	"StateDirectory=hs-prx",
}

// The deb/rpm unit must be byte-for-byte what `hs-prx daemon install --system` generates for the
// packaged binary, so both installation paths behave identically.
func TestPackagedSystemUnitMatchesGenerator(t *testing.T) {
	want, err := LinuxSystemUnit(PackagedBinaryPath, config.SystemPaths(), true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("..", "..", "packaging", "linux", "hs-prx.service")
	if os.Getenv("HS_PRX_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("packaging/linux/hs-prx.service is out of date; regenerate it with HS_PRX_UPDATE_GOLDEN=1 go test ./internal/daemon/ -run TestPackagedSystemUnitMatchesGenerator.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	for _, must := range append([]string{
		`Environment="HS_PRX_CONFIG_DIR=/etc/hs-prx"`,
		`Environment="HS_PRX_DATA_DIR=/var/lib/hs-prx"`,
		"WorkingDirectory=/var/lib/hs-prx",
		`ExecStart="/usr/bin/hs-prx" serve --daemon`,
	}, hardeningDirectives...) {
		if !strings.Contains(want, must+"\n") {
			t.Fatalf("packaged unit misses %q:\n%s", must, want)
		}
	}
	if strings.Contains(want, "MemoryMax=") || strings.Contains(want, "User=") || strings.Contains(want, "-/usr") {
		t.Fatalf("packaged unit must not limit memory, switch user or open /usr for writing:\n%s", want)
	}
}

// The packaged user unit runs under the user's own systemd manager, which always provides HOME.
func TestPackagedUserUnitNeedsNoExtraEnvironment(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "linux", "hs-prx-user.service"))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(data)
	if !strings.Contains(unit, "ExecStart=/usr/bin/hs-prx serve --daemon") || !strings.Contains(unit, "WantedBy=default.target") {
		t.Fatalf("unexpected user unit:\n%s", unit)
	}
	if strings.Contains(unit, "After=default.target") || strings.Contains(unit, "ProtectSystem") {
		t.Fatalf("user unit must not order after default.target nor carry system hardening:\n%s", unit)
	}
}

func TestSystemUnitHardeningScopeAndMemoryMax(t *testing.T) {
	sys := config.SystemPaths()

	withMem, err := LinuxSystemUnit(PackagedBinaryPath, sys, true, "", "512m")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withMem, "\nMemoryMax=512M\n") {
		t.Fatalf("--memory-max not written:\n%s", withMem)
	}
	if _, err := LinuxSystemUnit(PackagedBinaryPath, sys, true, "", "lots"); err == nil {
		t.Fatalf("invalid memory limit must be rejected")
	}

	// Script/tarball install on the system layout: in-app upgrade must still be able to replace
	// its own files, and nothing else under /usr becomes writable.
	selfUnit := buildLinuxSystemdUnit("/usr/local/bin/hs-prx", sys, true, "", "")
	if !strings.Contains(selfUnit, "ReadWritePaths=-/usr/local/bin -/usr/local/lib/hs-prx -/usr/local/share/hs-prx\n") {
		t.Fatalf("self-installed unit must allow in-place upgrade of its own files:\n%s", selfUnit)
	}
	// Below a home directory: home stays readable (custom core paths keep working) and the
	// deeper ReadWritePaths= entries still let the binary upgrade itself.
	homeBin := buildLinuxSystemdUnit("/root/bin/hs-prx", sys, true, "", "")
	if !strings.Contains(homeBin, "\nProtectHome=read-only\n") || strings.Contains(homeBin, "ProtectHome=yes") ||
		!strings.Contains(homeBin, "ReadWritePaths=-/root/bin -/root/lib/hs-prx -/root/share/hs-prx\n") {
		t.Fatalf("home-installed binary must get read-only home plus its own writable dirs:\n%s", homeBin)
	}

	// Legacy home layout, non-root users and user units keep the previous, unhardened unit.
	legacy := config.PathsFromDirs("/root/.config/hs-prx", "/root/.local/share/hs-prx")
	for name, unit := range map[string]string{
		"legacy-root-home": buildLinuxSystemdUnit(PackagedBinaryPath, legacy, true, "", ""),
		"system-user":      buildLinuxSystemdUnit(PackagedBinaryPath, sys, true, "alice", ""),
		"user-unit":        buildLinuxSystemdUnit(PackagedBinaryPath, sys, false, "", ""),
	} {
		for _, d := range hardeningDirectives {
			if strings.Contains(unit, d) {
				t.Fatalf("%s: unexpected hardening directive %q:\n%s", name, d, unit)
			}
		}
	}
}

func TestNormalizeMemoryMax(t *testing.T) {
	ok := map[string]string{"": "", "512M": "512M", "512m": "512M", "1g": "1G", "1.5G": "1.5G", "80%": "80%", "infinity": "infinity", "1048576": "1048576"}
	for in, want := range ok {
		got, err := NormalizeMemoryMax(in)
		if err != nil || got != want {
			t.Errorf("NormalizeMemoryMax(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"512MB", "-1G", "1 G", "abc", "1000%x", "1G\nExecStartPre=/bin/sh"} {
		if _, err := NormalizeMemoryMax(bad); err == nil {
			t.Errorf("NormalizeMemoryMax(%q) should fail", bad)
		}
	}
}

func stubMigration(t *testing.T, needed bool, migrateErr error, active bool) *[]string {
	t.Helper()
	oldMigrate, oldRun, oldAvail := migrateDirsFn, systemctlRun, systemdAvailable
	t.Cleanup(func() { migrateDirsFn, systemctlRun, systemdAvailable = oldMigrate, oldRun, oldAvail })

	var calls []string
	systemdAvailable = func() bool { return true }
	systemctlRun = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "is-active" && !active {
			return nil, errors.New("inactive")
		}
		return nil, nil
	}
	migrateDirsFn = func(dryRun, ignoreLegacyUnit bool) (config.MigrationResult, error) {
		if dryRun {
			calls = append(calls, "plan")
			return config.MigrationResult{Needed: needed, Reason: "needed"}, nil
		}
		calls = append(calls, "migrate")
		if migrateErr != nil {
			return config.MigrationResult{}, migrateErr
		}
		return config.MigrationResult{Migrated: true, Reason: config.MigrateReasonMigrated}, nil
	}
	return &calls
}

func TestMigrateSystemDirsStopsAndRestartsService(t *testing.T) {
	calls := stubMigration(t, true, nil, true)
	rep, err := MigrateSystemDirs(MigrateOptions{})
	if err != nil || !rep.Migrated || !rep.ServiceStopped || !rep.ServiceRestarted {
		t.Fatalf("unexpected report %+v err=%v", rep, err)
	}
	want := []string{"plan", "is-active --quiet hs-prx.service", "stop hs-prx.service", "migrate", "start hs-prx.service"}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("calls = %v, want %v", *calls, want)
	}

	// Package scripts restart the service themselves.
	calls = stubMigration(t, true, nil, true)
	rep, err = MigrateSystemDirs(MigrateOptions{NoRestart: true})
	if err != nil || !rep.ServiceStopped || rep.ServiceRestarted {
		t.Fatalf("NoRestart: unexpected report %+v err=%v", rep, err)
	}
	if last := (*calls)[len(*calls)-1]; last != "migrate" {
		t.Fatalf("NoRestart must not start the service, calls=%v", *calls)
	}
}

func TestMigrateSystemDirsLeavesServiceStoppedOnFailure(t *testing.T) {
	calls := stubMigration(t, true, errors.New("disk full"), true)
	rep, err := MigrateSystemDirs(MigrateOptions{})
	if err == nil || !strings.Contains(err.Error(), "保持停止") || rep.ServiceRestarted {
		t.Fatalf("expected failure with stopped service, got %+v err=%v", rep, err)
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, "start") {
			t.Fatalf("service must stay stopped after a failed migration, calls=%v", *calls)
		}
	}
}

func TestMigrateSystemDirsNoopWhenNotNeeded(t *testing.T) {
	calls := stubMigration(t, false, nil, true)
	rep, err := MigrateSystemDirs(MigrateOptions{})
	if err != nil || rep.ServiceStopped {
		t.Fatalf("unexpected %+v err=%v", rep, err)
	}
	if !reflect.DeepEqual(*calls, []string{"plan"}) {
		t.Fatalf("nothing but the plan may run when no migration is needed, calls=%v", *calls)
	}

	// Inactive service: migrate without touching systemd.
	calls = stubMigration(t, true, nil, false)
	rep, err = MigrateSystemDirs(MigrateOptions{})
	if err != nil || rep.ServiceStopped || rep.ServiceRestarted || !rep.Migrated {
		t.Fatalf("inactive service: unexpected %+v err=%v", rep, err)
	}
}

func TestLooksGeneratedUnit(t *testing.T) {
	legacyGenerated := buildLinuxSystemdUnit("/usr/bin/hs-prx", config.PathsFromDirs("/root/.config/hs-prx", "/root/.local/share/hs-prx"), true, "", "")
	if !looksGeneratedUnit([]byte(legacyGenerated)) {
		t.Fatalf("a unit generated by daemon install must be recognised")
	}
	handWritten := "[Unit]\nDescription=My proxy\n[Service]\nExecStart=/usr/bin/hs-prx serve --daemon\n"
	if looksGeneratedUnit([]byte(handWritten)) {
		t.Fatalf("hand-written units must not be treated as generated")
	}
}
