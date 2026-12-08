package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wwhsaber/surge-vif-lockdown/internal/lockdown"
)

type fakeService struct {
	mu            sync.Mutex
	snap          lockdown.Snapshot
	lockCalls     int
	rebindCalls   int
	releaseCalls  int
	lastLockOpts  lockdown.LockOptions
	installCalled bool
}

func (f *fakeService) Inspect(context.Context) lockdown.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

func (f *fakeService) Lock(_ context.Context, opts lockdown.LockOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lockCalls++
	f.lastLockOpts = opts
	f.snap.RejectV4Count = 2
	if opts.BlockIPv6 {
		f.snap.RejectV6Count = 2
	}
	if f.snap.VIFInterface != "" {
		f.snap.VIFRouteCount = 4
		f.snap.State = lockdown.StateProtected
	} else {
		f.snap.State = lockdown.StateBlocked
	}
	return nil
}

func (f *fakeService) Rebind(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebindCalls++
	f.snap.VIFRouteCount = 4
	f.snap.State = lockdown.StateProtected
	return nil
}

func (f *fakeService) Release(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releaseCalls++
	f.snap.RejectV4Count = 0
	f.snap.RejectV6Count = 0
	f.snap.VIFRouteCount = 0
	f.snap.State = lockdown.StateUnlocked
	return nil
}

func (f *fakeService) InstallHelper(context.Context, string, bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installCalled = true
	f.snap.HelperInstalled = true
	return nil
}

func (f *fakeService) UninstallHelper(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap.HelperInstalled = false
	return nil
}

func (f *fakeService) stats() (lockCalls, rebindCalls, releaseCalls int, lastOpts lockdown.LockOptions) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lockCalls, f.rebindCalls, f.releaseCalls, f.lastLockOpts
}

func TestViewReadyDirectWithoutModule(t *testing.T) {
	svc := &fakeService{
		snap: lockdown.Snapshot{
			State:             lockdown.StateUnlocked,
			VIFRouteCount:     0,
			VIFDefaultActive:  true,
			VIFInterface:      "utun8",
			PhysicalInterface: "en0",
			PhysicalGateway:   "192.168.1.1",
			PhysicalScoped:    true,
			Probe:             lockdown.ProbeResult{Interface: "utun8", Mask: "default"},
		},
	}
	a := newLockdownApp(svc)
	a.snap = svc.snap
	a.onQuit = func() {}

	tt := ui.NewTester(a.view, 364, 446)
	if !tt.HasText("断路保护未开启") {
		t.Fatalf("expected unlocked hero title, got %q", tt.Texts())
	}
	if err := tt.Click("同步封堵 IPv6"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Lockdown 开关"); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		lc, _, _, _ := svc.stats()
		if lc > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	lc, _, _, lastOpts := svc.stats()
	if lc != 1 || !lastOpts.BlockIPv6 {
		t.Fatalf("lockCalls=%d lastOpts=%+v, want 1 with BlockIPv6=true", lc, lastOpts)
	}
}

func TestViewBlockedShowsRelease(t *testing.T) {
	svc := &fakeService{
		snap: lockdown.Snapshot{
			State:         lockdown.StateBlocked,
			VIFRouteCount: 0,
			RejectV4Count: 2,
			Probe:         lockdown.ProbeResult{Interface: "lo0", Rejected: true},
		},
	}
	a := newLockdownApp(svc)
	a.snap = svc.snap
	a.onQuit = func() {}

	tt := ui.NewTester(a.view, 364, 446)
	if !tt.HasText("外网已阻断") || !tt.HasText("Release 解除阻断") {
		t.Fatalf("expected blocked banner & Release button, got %q", tt.Texts())
	}
	if err := tt.Click("Release 解除阻断"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_, _, rc, _ := svc.stats()
		if rc > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, _, rc, _ := svc.stats()
	if rc != 1 {
		t.Fatalf("releaseCalls=%d, want 1", rc)
	}
}

func TestViewRecoverableShowsRebind(t *testing.T) {
	svc := &fakeService{
		snap: lockdown.Snapshot{
			State:            lockdown.StateRecoverable,
			VIFDefaultActive: true,
			VIFInterface:     "utun9",
			RejectV4Count:    2,
			Probe:            lockdown.ProbeResult{Interface: "lo0", Rejected: true},
		},
	}
	a := newLockdownApp(svc)
	a.snap = svc.snap
	a.onQuit = func() {}

	tt := ui.NewTester(a.view, 364, 446)
	if !tt.HasText("重新绑定 utun9") {
		t.Fatalf("expected rebind button, got %q", tt.Texts())
	}
	if err := tt.Click("重新绑定 utun9"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_, rbc, _, _ := svc.stats()
		if rbc > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, rbc, _, _ := svc.stats()
	if rbc != 1 {
		t.Fatalf("rebindCalls=%d, want 1", rbc)
	}
}

func TestTransientBounceDoesNotImmediatelyAlert(t *testing.T) {
	svc := &fakeService{
		snap: lockdown.Snapshot{
			State:         lockdown.StateProtected,
			VIFRouteCount: 4,
			VIFInterface:  "utun8",
			RejectV4Count: 2,
		},
	}
	a := newLockdownApp(svc)
	a.applySnapshot(svc.snap)

	// Simulate Surge momentarily bouncing utun8 while toggling System Proxy.
	a.applySnapshot(lockdown.Snapshot{
		State:         lockdown.StateBlocked,
		VIFRouteCount: 0,
		RejectV4Count: 2,
	})
	if a.pendingAlertTimer == nil {
		t.Fatalf("expected pending grace timer on transient Protected->Blocked bounce")
	}
	if a.blockedNotified {
		t.Fatalf("expected no immediate alert during transient grace window")
	}

	// Simulate Helper rebinding within ~50ms.
	a.applySnapshot(lockdown.Snapshot{
		State:         lockdown.StateProtected,
		VIFRouteCount: 4,
		VIFInterface:  "utun8",
		RejectV4Count: 2,
	})
	if a.pendingAlertTimer != nil {
		t.Fatalf("expected pending grace timer to be canceled upon recovery")
	}
	if a.blockedNotified {
		t.Fatalf("expected blockedNotified to remain false after silent transient recovery")
	}
}

func TestTrayIconsRenderValidPNG(t *testing.T) {
	for _, st := range []lockdown.State{
		lockdown.StateUnlocked,
		lockdown.StateProtected,
		lockdown.StateBlocked,
		lockdown.StateRecoverable,
		lockdown.StatePartial,
	} {
		data, tmpl := trayIconForState(st)
		if len(data) < 64 {
			t.Errorf("tray icon for %s too small (%d bytes)", st, len(data))
		}
		if st == lockdown.StateProtected && tmpl {
			t.Errorf("StateProtected icon should be non-template green shield")
		}
		if st == lockdown.StateUnlocked && !tmpl {
			t.Errorf("StateUnlocked icon should be monochrome template shield")
		}
	}
}
