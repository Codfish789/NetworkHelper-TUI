package coremgr

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Only the three in-memory process hooks below launch, stop or inspect a
// simulated child. No system service or real Core is used.
func TestPersistenceCommitRestoresPreviousRuntime(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		managed, scheduler, retry bool
	}{
		{name: "stopped"},
		{name: "session", managed: true},
		{name: "manual scheduler", managed: true, scheduler: true},
		{name: "scheduler retry", managed: true, scheduler: true, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSessionController(LaunchOptions{}, false, false)
			s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
			var current CoreIdentity
			var exited chan error
			var scheduler bool
			var sessions, starts, stops, resumes, saves int
			s.startManagedFn = func(LaunchOptions) (*ManagedProcess, error) {
				if current.PID != 0 {
					t.Fatal("detached process has not stopped")
				}
				sessions++
				current = CoreIdentity{"user", 100 + sessions, "session"}
				exited = make(chan error, 1)
				return &ManagedProcess{pid: current.PID, exitedCh: exited}, nil
			}
			s.startDetachedFn = func(LaunchOptions) (int, error) {
				if current.PID != 0 {
					t.Fatal("managed process has not stopped")
				}
				starts++
				current = CoreIdentity{"user", 200 + starts, "background"}
				return current.PID, nil
			}
			h := SessionHooks{
				ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return current, current.PID != 0 },
				ShutdownCore: func(ctx context.Context) error {
					if err := ctx.Err(); err != nil {
						return err
					}
					stops++
					if exited != nil {
						exited <- nil
						exited = nil
					}
					current = CoreIdentity{}
					scheduler = false
					return nil
				},
				SchedulerRunning: func(context.Context) bool { return scheduler },
				StartScheduler: func(context.Context) error {
					resumes++
					if tc.retry && resumes == 1 {
						return errors.New("scheduler unavailable")
					}
					scheduler = true
					return nil
				},
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.managed {
				if _, _, err := s.EnsureStarted(ctx, h); err != nil {
					t.Fatal(err)
				}
				scheduler = tc.scheduler
			}
			saveErr := errors.New("disk full")
			save := func() error {
				saves++
				if current.InstanceID != "background" || scheduler != tc.scheduler {
					t.Fatal("save before process and scheduler ready")
				}
				cancel() // A lost client must not interrupt rollback.
				return saveErr
			}
			if tc.retry {
				if err := s.SetPersistWithCommit(ctx, true, h, save); err == nil || saves != 0 {
					t.Fatal("failed scheduler must not commit")
				}
			}
			if err := s.SetPersistWithCommit(ctx, true, h, save); !errors.Is(err, saveErr) {
				t.Fatalf("expected disk failure: %v", err)
			}
			ctx = context.Background()
			if s.Enabled() || s.pendingLaunch != nil || starts != 1 || saves != 1 || scheduler != tc.scheduler {
				t.Fatalf("rollback incomplete: status=%+v, starts=%d saves=%d scheduler=%t", s.Status(ctx, h), starts, saves, scheduler)
			}
			if tc.managed {
				if sessions != 2 || stops != 2 || s.Status(ctx, h).EffectiveMode != "session" || current.InstanceID != "session" {
					t.Fatal("did not restore session child")
				}
			} else if current.PID != 0 || stops != 1 || s.Status(ctx, h).EffectiveMode != "stopped" {
				t.Fatal("failed save leaked newly started child")
			}
			if err := s.SetPersistWithCommit(ctx, true, h, func() error { saves++; return nil }); err != nil || !s.Enabled() || saves != 2 || starts != 2 {
				t.Fatalf("retry failed: %v", err)
			}
		})
	}
}

func TestPersistenceCanceledBeforeWriteUndoesLaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionController(LaunchOptions{}, false, false)
	s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
	var alive bool
	var probes, stops int
	s.startDetachedFn = func(LaunchOptions) (int, error) { alive = true; return 410, nil }
	h := SessionHooks{
		ProbeIdentity: func(context.Context) (CoreIdentity, bool) {
			if alive {
				probes++
				if probes == 2 {
					cancel() // The browser disconnects during the last pre-write check.
					return CoreIdentity{}, false
				}
			}
			return CoreIdentity{"user", 410, "child"}, alive
		},
		ShutdownCore: func(context.Context) error { stops++; alive = false; return nil },
	}
	err := s.SetPersistWithCommit(ctx, true, h, func() error { t.Fatal("canceled write"); return nil })
	if !errors.Is(err, context.Canceled) || stops != 1 || alive || s.Enabled() {
		t.Fatalf("expected cancellation and rollback: %v stops=%d alive=%v", err, stops, alive)
	}
}

func TestPersistencePIDAloneDoesNotEstablishOwnership(t *testing.T) {
	ctx := context.Background()
	s := NewSessionController(LaunchOptions{}, false, true)
	s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
	s.startDetachedFn = func(LaunchOptions) (int, error) { t.Fatal("cannot verify child"); return 410, nil }
	var alive bool
	h := SessionHooks{
		ProbeMode:    func(context.Context) (string, int, bool) { return "user", 410, alive },
		ShutdownCore: func(context.Context) error { t.Fatal("unverified shutdown"); return nil },
	}
	if _, _, err := s.EnsureStarted(ctx, h); err == nil {
		t.Fatal("allowed an unverifiable detached startup")
	}
	alive = true
	s.owned = CoreIdentity{PID: 410}
	if st := s.Status(ctx, h); st.Active || st.EffectiveMode != "attached" {
		t.Fatalf("PID-only endpoint reported as owned: %+v", st)
	}
	if err := s.SetPersist(ctx, false, h); err != nil {
		t.Fatal(err)
	}
	s.OnSessionExit(ctx, h)
}

func TestPersistenceRetryAfterRollbackFailure(t *testing.T) {
	ctx := context.Background()
	s := NewSessionController(LaunchOptions{}, false, false)
	s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
	var starts, stops int
	s.startDetachedFn = func(LaunchOptions) (int, error) { starts++; return 410, nil }
	h := SessionHooks{
		ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return CoreIdentity{"user", 410, "owned"}, starts > 0 },
		ShutdownCore:  func(context.Context) error { stops++; return errors.New("still shutting down") },
	}
	saveErr := errors.New("disk full")
	if err := s.SetPersistWithCommit(ctx, true, h, func() error { return saveErr }); !errors.Is(err, saveErr) || err == saveErr {
		t.Fatalf("save and shutdown failure must both be reported: %v", err)
	}
	if st := s.Status(ctx, h); st.Active || st.Enabled || st.EffectiveMode != "pending" {
		t.Fatalf("status=%+v", st)
	}
	if err := s.SetPersistWithCommit(ctx, true, h, func() error { return nil }); err != nil || starts != 1 || stops != 1 || !s.Enabled() {
		t.Fatalf("confirmed instance was not reused on retry: %v", err)
	}
}

func TestPersistenceRechecksIdentityWhileResuming(t *testing.T) {
	ctx := context.Background()
	s := NewSessionController(LaunchOptions{}, false, false)
	s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
	s.resumeScheduler = true
	s.owned = CoreIdentity{"user", 410, "owned"}
	current := s.owned
	var saves, resumes, stops int
	h := SessionHooks{
		ProbeIdentity:    func(context.Context) (CoreIdentity, bool) { return current, true },
		SchedulerRunning: func(context.Context) bool { current.InstanceID = "replacement"; return false },
		StartScheduler:   func(context.Context) error { resumes++; return nil },
		ShutdownCore:     func(context.Context) error { stops++; return nil },
	}
	if err := s.SetPersistWithCommit(ctx, true, h, func() error { saves++; return nil }); err == nil {
		t.Fatal("replacement accepted during scheduler resume")
	}
	s.OnSessionExit(ctx, h)
	if resumes != 0 || saves != 0 || stops != 0 {
		t.Fatalf("unexpected changes: resumes=%d saves=%d stops=%d", resumes, saves, stops)
	}
}

func TestPersistenceUnconfirmedLaunchNeverAdoptsEndpoint(t *testing.T) {
	for _, scenario := range []string{"wrong PID", "timeout and PID reuse", "EnsureStarted timeout", "missing instance ID"} {
		t.Run(scenario, func(t *testing.T) {
			ensure := scenario == "EnsureStarted timeout"
			s := NewSessionController(LaunchOptions{}, false, ensure)
			s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
			var current CoreIdentity
			var starts, stops, saves int
			s.startDetachedFn = func(LaunchOptions) (int, error) {
				starts++
				switch scenario {
				case "wrong PID":
					current = CoreIdentity{"user", 411, "external"}
				case "missing instance ID":
					current = CoreIdentity{"user", 410, ""}
				}
				return 410, nil
			}
			h := SessionHooks{
				ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return current, current.PID != 0 },
				ShutdownCore:  func(context.Context) error { stops++; return nil },
			}
			save := func() error { saves++; return nil }
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			if ensure {
				if started, pid, err := s.EnsureStarted(ctx, h); !started || pid != 410 || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("unexpected startup: %t %d %v", started, pid, err)
				}
			} else if err := s.SetPersistWithCommit(ctx, true, h, save); err == nil {
				t.Fatal("unconfirmed launch accepted")
			}
			if scenario != "wrong PID" {
				current = CoreIdentity{"user", 410, "replacement"}
			}
			ctx = context.Background()
			if err := s.SetPersistWithCommit(ctx, true, h, save); err == nil || starts != 1 || saves != 0 {
				t.Fatalf("adopted external endpoint on retry: %v", err)
			}
			if st := s.Status(ctx, h); st.Active || st.EffectiveMode != "attached" {
				t.Fatalf("unverified endpoint status: %+v", st)
			}
			if err := s.SetPersist(ctx, false, h); err != nil {
				t.Fatal(err)
			}
			s.OnSessionExit(ctx, h)
			if stops != 0 {
				t.Fatal("shutdown was sent to an unverified endpoint")
			}
		})
	}
}

func TestPersistenceRollbackLeavesExternalCoreAlone(t *testing.T) {
	for _, scenario := range []string{"attached", "already detached", "replacement", "service"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s := NewSessionController(LaunchOptions{}, false, false)
			var current CoreIdentity
			var stops int
			var service bool
			s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{Installed: service, Running: service} }
			s.startDetachedFn = func(LaunchOptions) (int, error) { current = CoreIdentity{"user", 410, "original"}; return 410, nil }
			h := SessionHooks{
				ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return current, current.PID != 0 },
				ShutdownCore:  func(context.Context) error { stops++; return nil },
			}
			if scenario == "attached" {
				current = CoreIdentity{"user", 411, "external"}
			}
			if scenario == "already detached" {
				if err := s.SetPersist(ctx, true, h); err != nil {
					t.Fatal(err)
				}
			}
			saveErr := errors.New("failed write")
			err := s.SetPersistWithCommit(ctx, true, h, func() error {
				if scenario == "replacement" {
					current.InstanceID = "replacement"
				}
				if scenario == "service" {
					service = true
				}
				return saveErr
			})
			if !errors.Is(err, saveErr) || stops != 0 || s.Enabled() != (scenario == "already detached") {
				t.Fatalf("preexisting or replacement process affected: %v stops=%d", err, stops)
			}
			s.OnSessionExit(ctx, h)
			if stops != 0 {
				t.Fatal("external endpoint shutdown during cleanup")
			}
		})
	}
}
