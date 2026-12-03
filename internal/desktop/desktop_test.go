package desktop

import (
	"testing"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/health"
	"github.com/6667084/HS-PRX/internal/singbox"
	"github.com/6667084/HS-PRX/internal/updater"
)

func TestBuildTrayModelHostOfflineStates(t *testing.T) {
	// Host Wi-Fi offline: badge must stay neutral ("stopped"), NOT red "down".
	snap := app.StatusSnapshot{
		Core: singbox.Status{Running: true, Version: "1.12.0"},
		HostNetwork: health.NetworkState{
			Online:  false,
			Reason:  health.NetReasonNoInterface,
			Message: health.NetworkMessage(health.NetReasonNoInterface),
		},
		CriticalDown: []string{"US-NTT (:1666)"},
	}
	m := BuildTrayModel(snap)
	if m.Badge != "stopped" || m.StatusLine != "HS-PRX · 等待网络连接" {
		t.Fatalf("unexpected offline tray model: %+v", m)
	}

	// Host waking from sleep: neutral badge with wake status line.
	snap.HostNetwork.Reason = health.NetReasonSystemWake
	m = BuildTrayModel(snap)
	if m.Badge != "stopped" || m.StatusLine != "HS-PRX · 唤醒恢复网络中" {
		t.Fatalf("unexpected wake tray model: %+v", m)
	}

	// Online + critical outage -> red "down" badge.
	snap.HostNetwork = health.NetworkState{Online: true}
	m = BuildTrayModel(snap)
	if m.Badge != "down" || m.StatusLine != "HS-PRX · 全部节点故障" {
		t.Fatalf("unexpected online outage tray model: %+v", m)
	}
}

func TestBuildTrayModelAppUpdateLatest(t *testing.T) {
	snap := app.StatusSnapshot{
		UpdateState: updater.State{
			AppHasUpdate: true,
			AppLatest:    "v1.10.2",
		},
	}
	m := BuildTrayModel(snap)
	if m.AppUpdateLatest != "1.10.2" {
		t.Fatalf("expected AppUpdateLatest=1.10.2, got %q", m.AppUpdateLatest)
	}
	snap.UpdateState.AppHasUpdate = false
	m = BuildTrayModel(snap)
	if m.AppUpdateLatest != "" {
		t.Fatalf("expected empty AppUpdateLatest when no update, got %q", m.AppUpdateLatest)
	}
}
