package daemon

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// stubSystemctl replaces systemctlRun for the duration of the test (no real systemctl is ever
// run) and records every invocation; the call whose joined arguments equal failOn fails.
func stubSystemctl(t *testing.T, failOn string) *[]string {
	t.Helper()
	orig := systemctlRun
	t.Cleanup(func() { systemctlRun = orig })
	var calls []string
	systemctlRun = func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		calls = append(calls, joined)
		if joined == failOn {
			return []byte("Job for hs-prx.service failed."), errors.New("exit status 1")
		}
		return nil, nil
	}
	return &calls
}

func TestEnableAndRestartLinuxUnitStartsExactlyOnce(t *testing.T) {
	for _, tc := range []struct {
		system bool
		want   []string
	}{
		{true, []string{"daemon-reload", "enable hs-prx.service", "restart hs-prx.service"}},
		{false, []string{"--user daemon-reload", "--user enable hs-prx.service", "--user restart hs-prx.service"}},
	} {
		calls := stubSystemctl(t, "")
		if err := enableAndRestartLinuxUnit(tc.system); err != nil {
			t.Fatalf("system=%v: %v", tc.system, err)
		}
		if !reflect.DeepEqual(*calls, tc.want) {
			t.Fatalf("system=%v: calls = %v, want %v", tc.system, *calls, tc.want)
		}
	}
}

func TestEnableAndRestartLinuxUnitReportsEveryFailure(t *testing.T) {
	for _, tc := range []struct {
		system  bool
		failOn  string
		wantMsg string
		calls   int
	}{
		{true, "restart hs-prx.service", "启动系统自启服务失败", 3},
		{false, "--user restart hs-prx.service", "启动用户自启服务失败", 3},
		{true, "enable hs-prx.service", "启用系统自启服务失败", 2},
		{true, "daemon-reload", "重载 systemd 失败", 1},
		{false, "--user daemon-reload", "重载用户 systemd 失败", 1},
	} {
		calls := stubSystemctl(t, tc.failOn)
		err := enableAndRestartLinuxUnit(tc.system)
		if err == nil || !strings.Contains(err.Error(), tc.wantMsg) || !strings.Contains(err.Error(), "Job for hs-prx.service failed.") {
			t.Fatalf("fail on %q: err = %v, want %q with systemctl output", tc.failOn, err, tc.wantMsg)
		}
		if len(*calls) != tc.calls {
			t.Fatalf("fail on %q: must stop at the failing step, calls = %v", tc.failOn, *calls)
		}
	}
}
