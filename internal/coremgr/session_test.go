package coremgr

import (
	"context"
	"testing"
)

func TestSessionControllerEnsureStartedAndExitHonorsPersist(t *testing.T) {
	ctx := context.Background()

	// 1. persist = true: spawns detached and does NOT shut down on exit.
	var detachedStarts, managedStarts, shutdowns int
	alive := false
	scPersist := NewSessionController(LaunchOptions{DataDir: t.TempDir()}, false, true)
	scPersist.startDetachedFn = func(LaunchOptions) (int, error) {
		detachedStarts++
		alive = true
		return 4242, nil
	}
	scPersist.startManagedFn = func(LaunchOptions) (*ManagedProcess, error) {
		managedStarts++
		return &ManagedProcess{pid: 9999, exitedCh: make(chan error, 1)}, nil
	}
	scPersist.statusServiceFn = func(context.Context) ServiceStatus {
		return ServiceStatus{Installed: false, Running: false}
	}

	hooks := SessionHooks{
		ProbeIdentity: func(context.Context) (CoreIdentity, bool) {
			return CoreIdentity{"user", 4242, "child"}, alive
		},
		ShutdownCore: func(context.Context) error {
			shutdowns++
			alive = false
			return nil
		},
	}

	started, pid, err := scPersist.EnsureStarted(ctx, hooks)
	if err != nil || !started || pid != 4242 {
		t.Fatalf("EnsureStarted(persist=true) = (%v, %d, %v), want (true, 4242, nil)", started, pid, err)
	}
	if detachedStarts != 1 || managedStarts != 0 {
		t.Fatalf("expected 1 detached start and 0 managed starts, got %d / %d", detachedStarts, managedStarts)
	}
	st := scPersist.Status(ctx, hooks)
	if !st.Enabled || !st.Active || st.EffectiveMode != "detached" {
		t.Fatalf("expected detached active status, got %+v", st)
	}

	scPersist.OnSessionExit(ctx, hooks)
	if shutdowns != 0 {
		t.Fatalf("persist=true MUST NOT shut down Core on session exit, got %d shutdowns", shutdowns)
	}

	// 2. Switching persist to false and exiting MUST gracefully shut down our own detached user-mode Core.
	if err := scPersist.SetPersist(ctx, false, hooks); err != nil {
		t.Fatalf("SetPersist(false): %v", err)
	}
	scPersist.OnSessionExit(ctx, hooks)
	if shutdowns != 1 {
		t.Fatalf("expected graceful shutdown of user-mode Core when persist=false, got %d", shutdowns)
	}

	// 3. Service-mode Core MUST NEVER be shut down even when persist=false.
	serviceHooks := SessionHooks{
		ProbeMode: func(context.Context) (string, int, bool) {
			return "service", 1001, true
		},
		ShutdownCore: func(context.Context) error {
			shutdowns++
			return nil
		},
	}
	scService := NewSessionController(LaunchOptions{}, false, false)
	scService.statusServiceFn = func(context.Context) ServiceStatus {
		return ServiceStatus{Installed: true, Running: true}
	}
	svcSt := scService.Status(ctx, serviceHooks)
	if !svcSt.Active || svcSt.EffectiveMode != "service" {
		t.Fatalf("expected service active persistence status, got %+v", svcSt)
	}
	scService.OnSessionExit(ctx, serviceHooks)
	if shutdowns != 1 {
		t.Fatalf("service-mode Core must never be shut down on exit, got %d shutdowns", shutdowns)
	}
}

func TestSessionControllerTransitionFromSessionToDetachedPreservesScheduler(t *testing.T) {
	ctx := context.Background()
	exitedCh := make(chan error, 1)
	managed := &ManagedProcess{pid: 7777, exitedCh: exitedCh}

	var detachedStarts, shutdowns, schedStarts int
	alive := true
	schedRunning := true

	sc := NewSessionController(LaunchOptions{DataDir: t.TempDir()}, false, false)
	sc.managed = managed
	sc.startDetachedFn = func(LaunchOptions) (int, error) {
		detachedStarts++
		alive = true
		schedRunning = false // simulate manual non-autoStart scheduler before resume
		return 8888, nil
	}
	sc.statusServiceFn = func(context.Context) ServiceStatus {
		return ServiceStatus{}
	}

	hooks := SessionHooks{
		ProbeIdentity: func(context.Context) (CoreIdentity, bool) {
			if alive {
				if detachedStarts == 0 {
					return CoreIdentity{"user", 7777, "managed"}, true
				}
				return CoreIdentity{"user", 8888, "detached"}, true
			}
			return CoreIdentity{}, false
		},
		SchedulerRunning: func(context.Context) bool { return schedRunning },
		StartScheduler: func(context.Context) error {
			schedStarts++
			schedRunning = true
			return nil
		},
		ShutdownCore: func(context.Context) error {
			shutdowns++
			alive = false
			exitedCh <- nil
			return nil
		},
	}

	if err := sc.SetPersist(ctx, true, hooks); err != nil {
		t.Fatalf("SetPersist(true) transition failed: %v", err)
	}
	if shutdowns != 1 || detachedStarts != 1 {
		t.Fatalf("expected 1 graceful stop + 1 detached start, got shutdowns=%d detached=%d", shutdowns, detachedStarts)
	}
	if schedStarts != 1 {
		t.Fatalf("expected manually active scheduler to be resumed after detach transition, got %d starts", schedStarts)
	}
	if sc.managed != nil {
		t.Fatal("expected managed session child reference to be cleared after detached transition")
	}
}
