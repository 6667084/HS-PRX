package daemon

import (
	"encoding/json"
	"testing"
)

func TestIsTrustedWindowsServiceOwnerSID(t *testing.T) {
	const fakeSvcSID = "S-1-5-80-123456789-987654321-111111111-222222222-333333333"

	// Positive cases: LocalSystem, Builtin Administrators, matching NT SERVICE\HS-PRX SID.
	for _, sid := range []string{"S-1-5-18", "S-1-5-32-544", fakeSvcSID, "s-1-5-18"} {
		if !IsTrustedWindowsServiceOwnerSID(sid, fakeSvcSID) {
			t.Errorf("expected SID %q to be trusted", sid)
		}
	}

	// Negative cases: standard user SID, Everyone, Authenticated Users, other service SID, empty.
	for _, sid := range []string{
		"",
		"S-1-1-0",
		"S-1-5-11",
		"S-1-5-21-3623811015-3361044348-30300820-1001",
		"S-1-5-80-999999-888888-777777-666666-555555",
	} {
		if IsTrustedWindowsServiceOwnerSID(sid, fakeSvcSID) {
			t.Errorf("expected untrusted SID %q to be rejected (anti-squatting)", sid)
		}
	}
}

func TestBuildWindowsServicePipeResponseScrubsDesktopKeyForNonAdmins(t *testing.T) {
	req, _ := json.Marshal(WindowsServicePipeRequest{Action: "discover"})
	provider := func(_ bool) WindowsServicePipeInfo {
		return WindowsServicePipeInfo{
			APIURL:         "http://127.0.0.1:23330",
			Version:        "1.16.0",
			ServiceAccount: WindowsServiceLocalSystem,
			CoreRunning:    true,
			TUNCapable:     true,
			AuthRequired:   true,
			DesktopKey:     "secret-desktop-key-never-leak-to-non-admin",
			PID:            4242,
		}
	}

	// Non-admin interactive user MUST NEVER receive DesktopKey.
	nonAdminRaw, err := BuildWindowsServicePipeResponse(req, false, provider)
	if err != nil {
		t.Fatalf("non-admin response error: %v", err)
	}
	var nonAdmin WindowsServicePipeInfo
	if err := json.Unmarshal(nonAdminRaw, &nonAdmin); err != nil {
		t.Fatal(err)
	}
	if !nonAdmin.OK || nonAdmin.AdminClient {
		t.Fatalf("unexpected non-admin flags: %+v", nonAdmin)
	}
	if nonAdmin.DesktopKey != "" {
		t.Fatalf("SECURITY VIOLATION: DesktopKey leaked to non-admin client: %q", nonAdmin.DesktopKey)
	}
	if nonAdmin.APIURL != "http://127.0.0.1:23330" || !nonAdmin.TUNCapable {
		t.Fatalf("expected public discovery metadata preserved: %+v", nonAdmin)
	}

	// Elevated administrator client receives DesktopKey.
	adminRaw, err := BuildWindowsServicePipeResponse(req, true, provider)
	if err != nil {
		t.Fatalf("admin response error: %v", err)
	}
	var admin WindowsServicePipeInfo
	if err := json.Unmarshal(adminRaw, &admin); err != nil {
		t.Fatal(err)
	}
	if !admin.OK || !admin.AdminClient || admin.DesktopKey != "secret-desktop-key-never-leak-to-non-admin" {
		t.Fatalf("expected admin client to receive DesktopKey, got %+v", admin)
	}

	// Unsupported action rejected.
	badReq, _ := json.Marshal(WindowsServicePipeRequest{Action: "exec"})
	badRaw, _ := BuildWindowsServicePipeResponse(badReq, true, provider)
	var badResp WindowsServicePipeInfo
	_ = json.Unmarshal(badRaw, &badResp)
	if badResp.OK {
		t.Fatalf("expected unsupported action to fail")
	}
}
