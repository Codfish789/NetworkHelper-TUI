package coremgr

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAttachedOrReplacedCoreIsNotShutDown(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attached bool
		next     CoreIdentity
		want     int
	}{
		{"attached", true, CoreIdentity{"user", 41, "first"}, 0},
		{"replacement", true, CoreIdentity{"user", 52, "second"}, 0},
		{"same PID reused", false, CoreIdentity{"user", 41, "second"}, 0},
		{"service", false, CoreIdentity{"service", 41, "first"}, 0},
		{"own child", false, CoreIdentity{"user", 41, "first"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := NewSessionController(LaunchOptions{}, false, !tc.attached)
			s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
			current := CoreIdentity{"user", 41, "first"}
			alive := tc.attached
			s.startDetachedFn = func(LaunchOptions) (int, error) { alive = true; return current.PID, nil }
			s.startManagedFn = func(LaunchOptions) (*ManagedProcess, error) { t.Fatal("unexpected managed child"); return nil, nil }
			shutdowns := 0
			hooks := SessionHooks{
				ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return current, alive },
				ShutdownCore:  func(context.Context) error { shutdowns++; return nil },
			}
			started, _, err := s.EnsureStarted(ctx, hooks)
			if started == tc.attached || err != nil {
				t.Fatalf("started=%t err=%v", started, err)
			}
			if err := s.SetPersist(ctx, false, hooks); err != nil {
				t.Fatal(err)
			}
			current = tc.next
			if tc.attached {
				if st := s.Status(ctx, hooks); st.EffectiveMode != "attached" || st.Active {
					t.Fatalf("attached status=%+v", st)
				}
			}
			s.OnSessionExit(ctx, hooks)
			if shutdowns != tc.want {
				t.Fatalf("shutdowns=%d, want %d", shutdowns, tc.want)
			}
		})
	}
}

func TestFailedDetachRecoversAndRetriesScheduler(t *testing.T) {
	ctx := context.Background()
	s := NewSessionController(LaunchOptions{}, false, false)
	var current CoreIdentity
	var exited chan error
	starts, detaches, resumes := 0, 0, 0
	running := false
	s.startManagedFn = func(LaunchOptions) (*ManagedProcess, error) {
		starts++
		exited = make(chan error, 1)
		current = CoreIdentity{"user", 10 + starts, "session"}
		return &ManagedProcess{pid: current.PID, exitedCh: exited}, nil
	}
	s.startDetachedFn = func(LaunchOptions) (int, error) {
		detaches++
		if detaches == 1 {
			return 0, errors.New("detached launch failed")
		}
		current = CoreIdentity{"user", 90, "detached"}
		return 90, nil
	}
	hooks := SessionHooks{
		ProbeIdentity:    func(context.Context) (CoreIdentity, bool) { return current, current.PID != 0 },
		ShutdownCore:     func(context.Context) error { running = false; current = CoreIdentity{}; exited <- nil; return nil },
		SchedulerRunning: func(context.Context) bool { return running },
		StartScheduler: func(context.Context) error {
			resumes++
			if resumes == 2 {
				return errors.New("scheduler busy")
			}
			running = true
			return nil
		},
	}
	if _, _, err := s.EnsureStarted(ctx, hooks); err != nil {
		t.Fatal(err)
	}
	running = true
	if err := s.SetPersist(ctx, true, hooks); err == nil || s.Enabled() || s.managed == nil || !running || starts != 2 {
		t.Fatalf("launch failure did not restore previous mode: %v", err)
	}
	if err := s.SetPersist(ctx, true, hooks); err == nil || s.Enabled() || running || resumes != 2 {
		t.Fatalf("scheduler failure was not surfaced: %v", err)
	}
	s.statusServiceFn = func(context.Context) ServiceStatus { return ServiceStatus{} }
	if st := s.Status(ctx, hooks); st.EffectiveMode != "pending" || st.Active {
		t.Fatalf("failed scheduler status=%+v", st)
	}
	if err := s.SetPersist(ctx, true, hooks); err != nil || !s.Enabled() || !running || detaches != 2 || resumes != 3 {
		t.Fatalf("scheduler retry did not repair the detached instance: %v", err)
	}
}

func TestPersistenceNeedsLiveEndpointEvenWhenAlreadyEnabled(t *testing.T) {
	s := NewSessionController(LaunchOptions{}, false, true)
	s.startDetachedFn = func(LaunchOptions) (int, error) { return 41, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	hooks := SessionHooks{ProbeIdentity: func(context.Context) (CoreIdentity, bool) { return CoreIdentity{}, false }}
	if err := s.SetPersist(ctx, true, hooks); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected readiness error, got %v", err)
	}
}
