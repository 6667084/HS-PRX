package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestInstanceLockMutualExclusion(t *testing.T) {
	dir := t.TempDir()
	l1, err := AcquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("first lock failed: %v", err)
	}
	if _, err := AcquireInstanceLock(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning on second lock, got %v", err)
	}
	l1.Release()

	l2, err := AcquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	l2.Release()
}

func TestMacOSPlistAndLinuxSystemdGeneration(t *testing.T) {
	paths := config.Paths{
		ConfigDir: "/tmp/hs prx/cfg",
		DataDir:   "/tmp/hs prx/data",
		LogFile:   "/tmp/hs prx/data/hs-prx.log",
	}

	plistServe := buildMacOSPlist("/Applications/HS-PRX.app/Contents/MacOS/hs-prx", paths, "serve", false, "alice", "/Users/alice")
	if !strings.Contains(plistServe, "<string>serve</string>") ||
		!strings.Contains(plistServe, "<string>--daemon</string>") ||
		!strings.Contains(plistServe, "/opt/homebrew/bin") ||
		!strings.Contains(plistServe, "HS_PRX_CONFIG_DIR") ||
		!strings.Contains(plistServe, "launchd.log") ||
		strings.Contains(plistServe, "<key>UserName</key>") {
		t.Fatalf("unexpected macOS serve plist:\n%s", plistServe)
	}

	plistSystem := buildMacOSPlist("/Applications/HS-PRX.app/Contents/MacOS/hs-prx", paths, "serve", true, "alice", "/Users/alice")
	if !strings.Contains(plistSystem, "<key>UserName</key>\n  <string>alice</string>") ||
		!strings.Contains(plistSystem, "<string>/Users/alice</string>") ||
		!strings.Contains(plistSystem, "<string>--daemon</string>") {
		t.Fatalf("unexpected macOS system LaunchDaemon plist:\n%s", plistSystem)
	}

	plistApp := buildMacOSPlist("/Applications/HS-PRX.app/Contents/MacOS/hs-prx", paths, "app", false, "alice", "/Users/alice")
	if !strings.Contains(plistApp, "<string>--minimized</string>") ||
		!strings.Contains(plistApp, "<key>AbandonProcessGroup</key>\n  <true/>") {
		t.Fatalf("expected --minimized and AbandonProcessGroup in app mode plist:\n%s", plistApp)
	}
	if strings.Contains(plistSystem, "<key>AbandonProcessGroup</key>") {
		t.Fatalf("system LaunchDaemon plist should not set AbandonProcessGroup:\n%s", plistSystem)
	}

	unitUser := buildLinuxSystemdUnit("/opt/my 100%/hs-prx", paths, false, "alice", "")
	if !strings.Contains(unitUser, `ExecStart="/opt/my 100%%/hs-prx" serve --daemon`) ||
		!strings.Contains(unitUser, "Restart=always") ||
		strings.Contains(unitUser, "User=alice") {
		t.Fatalf("unexpected Linux user unit:\n%s", unitUser)
	}

	unitSys := buildLinuxSystemdUnit("/usr/local/bin/hs-prx", paths, true, "alice", "")
	if !strings.Contains(unitSys, "Wants=network-online.target") ||
		!strings.Contains(unitSys, "WantedBy=multi-user.target") ||
		!strings.Contains(unitSys, "User=alice") {
		t.Fatalf("unexpected Linux system unit:\n%s", unitSys)
	}

	if got := shellQuote("/tmp/it's here"); got != `'/tmp/it'\''s here'` {
		t.Fatalf("unexpected shellQuote: %s", got)
	}
}

func TestLaunchctlStatusParsing(t *testing.T) {
	running, pid := parseLaunchctlPrint("gui/501/io.hsprx.daemon = {\n\tstate = running\n\tpid = 4812\n}\n")
	if !running || pid != 4812 {
		t.Fatalf("expected running pid=4812, got running=%v pid=%d", running, pid)
	}
	running, pid = parseLaunchctlPrint("gui/501/io.hsprx.daemon = {\n\tstate = not running\n}\n")
	if running || pid != 0 {
		t.Fatalf("expected not running, got running=%v pid=%d", running, pid)
	}
}

func TestBoundedTailLogs(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "hs-prx.log")
	content := strings.Repeat("line-data-0123456789\n", 200)
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := TailLogs(config.Paths{LogFile: logPath}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(out, "\n"); len(lines) != 5 {
		t.Fatalf("expected 5 lines, got %d", len(lines))
	}
}

func TestDesktopLockMutualExclusionAndCoexistenceWithDaemonLock(t *testing.T) {
	dir := t.TempDir()

	// Daemon instance lock and desktop UI lock are independent so LaunchDaemon + Menu Bar Tray coexist as 1+1.
	instLock, err := AcquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("AcquireInstanceLock failed: %v", err)
	}
	defer instLock.Release()

	desk1, err := AcquireDesktopLock(dir)
	if err != nil {
		t.Fatalf("AcquireDesktopLock failed while daemon lock is held: %v", err)
	}
	if gotPID := ReadDesktopLockPID(dir); gotPID != os.Getpid() {
		t.Fatalf("expected ReadDesktopLockPID=%d, got %d", os.Getpid(), gotPID)
	}

	// A second desktop UI process (e.g. LaunchAgent firing while HS-PRX.app is already open) must be blocked!
	if _, err := AcquireDesktopLock(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning for second desktop lock, got %v", err)
	}

	desk1.Release()
	desk2, err := AcquireDesktopLock(dir)
	if err != nil {
		t.Fatalf("re-acquire desktop lock after release failed: %v", err)
	}
	desk2.Release()
}

func TestMacOSDistinctServiceLabels(t *testing.T) {
	paths := config.Paths{
		ConfigDir: "/tmp/hs-prx/cfg",
		DataDir:   "/tmp/hs-prx/data",
		LogFile:   "/tmp/hs-prx/data/hs-prx.log",
	}
	sysPlist := buildMacOSPlist("/Applications/HS-PRX.app/Contents/MacOS/hs-prx", paths, "serve", true, "alice", "/Users/alice")
	if !strings.Contains(sysPlist, "<string>"+MacOSSystemLabel+"</string>") {
		t.Fatalf("expected system LaunchDaemon plist to use label %s:\n%s", MacOSSystemLabel, sysPlist)
	}
	userPlist := buildMacOSPlist("/Applications/HS-PRX.app/Contents/MacOS/hs-prx", paths, "app", false, "alice", "/Users/alice")
	if !strings.Contains(userPlist, "<string>"+MacOSUserLabel+"</string>") {
		t.Fatalf("expected user LaunchAgent plist to use label %s:\n%s", MacOSUserLabel, userPlist)
	}
	if MacOSSystemLabel == MacOSUserLabel {
		t.Fatalf("system LaunchDaemon label and user LaunchAgent label must be distinct")
	}
}
