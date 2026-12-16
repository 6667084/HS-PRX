package daemon

import (
	"strings"
	"testing"
)

func TestQuoteWindowsArg(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", `""`},
		{"simple", `simple`},
		{`C:\Program Files\HS-PRX\hs-prx.exe`, `"C:\Program Files\HS-PRX\hs-prx.exe"`},
		{`C:\Program Files\dir\`, `"C:\Program Files\dir\\"`},
		{`say "hi"`, `"say \"hi\""`},
		{`a\"b c`, `"a\\\"b c"`},
	}
	for _, tc := range cases {
		if got := QuoteWindowsArg(tc.in); got != tc.want {
			t.Errorf("QuoteWindowsArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildWindowsServiceCommandAlwaysQuoted(t *testing.T) {
	cmd1 := BuildWindowsServiceCommand(`C:\Program Files\HS-PRX\hs-prx.exe`)
	want1 := `"C:\Program Files\HS-PRX\hs-prx.exe" --scope system serve --service-run`
	if cmd1 != want1 {
		t.Fatalf("got %q, want %q", cmd1, want1)
	}

	// Even paths without spaces must be quoted for SCM hardening.
	cmd2 := BuildWindowsServiceCommand(`C:\HSPRX\hs-prx.exe`)
	want2 := `"C:\HSPRX\hs-prx.exe" --scope system serve --service-run`
	if cmd2 != want2 {
		t.Fatalf("got %q, want %q", cmd2, want2)
	}
}

func TestBuildWindowsUserRunCommand(t *testing.T) {
	appCmd := BuildWindowsUserRunCommand(`C:\Users\alice\AppData\Local\Programs\HS-PRX\HS-PRX-Desktop.exe`, "app")
	if !strings.HasSuffix(appCmd, `" app --minimized`) {
		t.Fatalf("unexpected app run command: %q", appCmd)
	}
	serveCmd := BuildWindowsUserRunCommand(`C:\HSPRX\hs-prx.exe`, "serve")
	if serveCmd != `"C:\HSPRX\hs-prx.exe" serve --daemon` {
		t.Fatalf("unexpected serve run command: %q", serveCmd)
	}
}

func TestSelectWindowsServiceAccount(t *testing.T) {
	acct, label := SelectWindowsServiceAccount(false)
	if acct != WindowsServiceVirtualAccount || label != WindowsServiceVirtualAccount {
		t.Fatalf("default account must be NT SERVICE\\HS-PRX, got (%q, %q)", acct, label)
	}
	if IsWindowsServiceAccountLocalSystem(acct) {
		t.Fatalf("virtual service account must not be detected as LocalSystem")
	}

	tunAcct, tunLabel := SelectWindowsServiceAccount(true)
	if tunAcct != "" || tunLabel != WindowsServiceLocalSystem {
		t.Fatalf("TUN service account must be LocalSystem, got (%q, %q)", tunAcct, tunLabel)
	}
	if !IsWindowsServiceAccountLocalSystem(tunAcct) || !IsWindowsServiceAccountLocalSystem("LocalSystem") || !IsWindowsServiceAccountLocalSystem(`NT AUTHORITY\SYSTEM`) {
		t.Fatalf("LocalSystem variants must be detected as LocalSystem")
	}
}

func TestValidateWindowsServiceInstallPath(t *testing.T) {
	// Positive: admin-protected hs-prx.exe
	if err := ValidateWindowsServiceInstallPath(`C:\Program Files\HS-PRX\hs-prx.exe`, false); err != nil {
		t.Fatalf("expected valid service binary, got error: %v", err)
	}
	// Negative: user-writable directory MUST be rejected (prevents privilege escalation)
	if err := ValidateWindowsServiceInstallPath(`C:\Users\alice\AppData\Local\Programs\HS-PRX\hs-prx.exe`, true); err == nil {
		t.Fatalf("expected user-writable directory to be rejected")
	}
	// Negative: GUI binary HS-PRX-Desktop.exe MUST be rejected as SCM service
	if err := ValidateWindowsServiceInstallPath(`C:\Program Files\HS-PRX\HS-PRX-Desktop.exe`, false); err == nil {
		t.Fatalf("expected HS-PRX-Desktop.exe to be rejected as SCM service")
	}
	// Negative: non-.exe / empty path rejected
	if err := ValidateWindowsServiceInstallPath(`C:\Program Files\HS-PRX\hs-prx`, false); err == nil {
		t.Fatalf("expected non-.exe binary to be rejected")
	}
	if err := ValidateWindowsServiceInstallPath("", false); err == nil {
		t.Fatalf("expected empty path to be rejected")
	}
}
