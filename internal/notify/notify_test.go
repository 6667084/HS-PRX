package notify

import (
	"sync"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestDesktopNotifyAndPermissionHooks(t *testing.T) {
	d := NewDispatcher()

	var (
		mu       sync.Mutex
		notified []struct {
			title  string
			msg    string
			urgent bool
		}
		dialogCalled bool
	)
	doneCh := make(chan struct{}, 4)

	d.SetDesktopNotifyHook(func(title, message string, urgent bool) bool {
		mu.Lock()
		notified = append(notified, struct {
			title  string
			msg    string
			urgent bool
		}{title: title, msg: message, urgent: urgent})
		mu.Unlock()
		doneCh <- struct{}{}
		return true
	})
	d.SetCriticalDialogHook(func(title, message string) {
		mu.Lock()
		dialogCalled = true
		mu.Unlock()
		doneCh <- struct{}{}
	})

	var modes []string
	d.SetNotifyPermissionHook(func(mode string) PermissionInfo {
		modes = append(modes, mode)
		return PermissionInfo{Status: PermAuthorized, Supported: true, Message: "ok"}
	})

	if info := d.NotificationPermissionCached(); info.Status != PermAuthorized {
		t.Fatalf("expected authorized cached status, got %+v", info)
	}
	if info := d.NotificationPermission(); info.Status != PermAuthorized {
		t.Fatalf("expected authorized refreshed status, got %+v", info)
	}
	if info := d.RequestNotificationPermission(); info.Status != PermAuthorized {
		t.Fatalf("expected authorized request status, got %+v", info)
	}
	if len(modes) != 3 || modes[0] != "cached" || modes[1] != "refresh" || modes[2] != "request" {
		t.Fatalf("unexpected permission hook modes: %v", modes)
	}

	cfg := config.AlertConfig{DesktopNotify: true, CriticalPopup: true}
	d.Emit(Event{Type: TypeFailover, Severity: SeverityWarning, Title: "DNS 切换", Message: "已切至 Google"}, cfg)
	d.Emit(Event{Type: TypeAllDown, Severity: SeverityCritical, Title: "全部故障", Message: "无可用节点"}, cfg)

	deadline := time.After(2 * time.Second)
	for i := 0; i < 3; i++ {
		select {
		case <-doneCh:
		case <-deadline:
			t.Fatalf("timed out waiting for notify/dialog callbacks (received %d/3)", i)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if !dialogCalled {
		t.Fatalf("expected critical dialog hook to be called")
	}
	if len(notified) != 2 {
		t.Fatalf("expected 2 native notifications (warning + urgent critical), got %d", len(notified))
	}
	sawUrgent := false
	sawNormal := false
	for _, n := range notified {
		if n.urgent {
			sawUrgent = true
		} else {
			sawNormal = true
		}
	}
	if !sawUrgent || !sawNormal {
		t.Fatalf("expected both normal and urgent notifications, got %+v", notified)
	}
}

func TestNotifyEventSwitchesMuteTargetedCategories(t *testing.T) {
	d := NewDispatcher()
	var (
		mu       sync.Mutex
		notified []string
		popups   []string
	)
	d.SetDesktopNotifyHook(func(title, _ string, _ bool) bool {
		mu.Lock()
		notified = append(notified, title)
		mu.Unlock()
		return true
	})
	d.SetCriticalDialogHook(func(title, _ string) {
		mu.Lock()
		popups = append(popups, title)
		mu.Unlock()
	})

	falseVal := false
	trueVal := true
	cfg := config.AlertConfig{
		DesktopNotify: true,
		CriticalPopup: true,
		NotifyEvents: config.AlertEventSwitches{
			AllDown:       &trueVal,
			Failover:      &trueVal,
			Recovered:     &trueVal,
			FastestSwitch: &falseVal,
			DNSSwitch:     &falseVal,
			Updates:       &falseVal,
			System:        &falseVal,
		},
	}

	if ShouldDesktopNotify(Event{Type: TypeFastestSwitch, Severity: SeverityInfo}, cfg) {
		t.Fatal("fastest_switch desktop notification must be muted when disabled")
	}
	if ShouldDesktopNotify(Event{Type: TypeDNSSwitch, Severity: SeverityWarning}, cfg) {
		t.Fatal("dns_switch desktop notification must be muted when disabled")
	}
	if !ShouldDesktopNotify(Event{Type: TypeFailover, Severity: SeverityWarning}, cfg) {
		t.Fatal("failover desktop notification must remain enabled")
	}
	if !ShouldDesktopNotify(Event{Type: TypeTest, Severity: SeverityInfo}, cfg) {
		t.Fatal("test notification must bypass mute switches")
	}
	if !IsEventMuted(Event{Type: TypeFastestSwitch}, cfg) {
		t.Fatal("expected fastest_switch to be reported as muted")
	}
	if !IsEventMuted(Event{Type: TypeAppUpdate}, cfg) {
		t.Fatal("expected app_update to follow updates mute switch")
	}

	// Emit a muted fastest_switch event: must still enter history, must NOT trigger OS notify.
	d.Emit(Event{Type: TypeFastestSwitch, Severity: SeverityInfo, Title: "muted-fastest", Message: "m"}, cfg)
	d.Emit(Event{Type: TypeFailover, Severity: SeverityWarning, Title: "allowed-failover", Message: "m"}, cfg)

	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(notified) != 1 || notified[0] != "allowed-failover" {
		t.Fatalf("expected only allowed-failover desktop notification, got %v", notified)
	}
	if len(popups) != 0 {
		t.Fatalf("unexpected popups: %v", popups)
	}
	evs := d.Events(10)
	if len(evs) != 2 {
		t.Fatalf("muted events must still be recorded in event history, got %d", len(evs))
	}
}
