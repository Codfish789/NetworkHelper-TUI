package coremgr

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PersistenceStatus describes the live NetworkHelper-Core background persistence state.
type PersistenceStatus struct {
	Enabled          bool   `json:"enabled"`
	Active           bool   `json:"active"`
	EffectiveMode    string `json:"effectiveMode"` // "service" | "detached" | "session" | "remote" | "stopped"
	ServiceInstalled bool   `json:"serviceInstalled"`
	ServiceRunning   bool   `json:"serviceRunning"`
	ManagedPID       int    `json:"managedPid,omitempty"`
}

// ManagedProcess wraps a session-bound NetworkHelper-Core child process that terminates
// when the parent TUI/WebUI exits or crashes (via Windows Job Object / Linux PDEATHSIG).
type ManagedProcess struct {
	mu       sync.Mutex
	pid      int
	cmd      *exec.Cmd
	exitedCh <-chan error
	exited   bool
	cleanup  func()
}

// StartManaged launches networkhelper-core bound to the lifetime of the current process.
func StartManaged(opts LaunchOptions) (*ManagedProcess, error) {
	pid, cmd, exitedCh, cleanup, err := startCoreProcess(opts, false)
	if err != nil {
		return nil, err
	}
	return &ManagedProcess{
		pid:      pid,
		cmd:      cmd,
		exitedCh: exitedCh,
		cleanup:  cleanup,
	}, nil
}

// PID returns the OS process identifier of the managed child.
func (m *ManagedProcess) PID() int {
	if m == nil {
		return 0
	}
	return m.pid
}

// Running reports whether the managed child process is still alive.
func (m *ManagedProcess) Running() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.exited {
		return false
	}
	select {
	case <-m.exitedCh:
		m.exited = true
		if m.cleanup != nil {
			m.cleanup()
			m.cleanup = nil
		}
		return false
	default:
		return true
	}
}

// Stop requests graceful shutdown (via gracefulFn, typically Core's /api/v1/shutdown),
// waits up to 2.5s for clean exit, and falls back to killing the process.
func (m *ManagedProcess) Stop(gracefulFn func()) error {
	if m == nil {
		return nil
	}
	if !m.Running() {
		return nil
	}
	if gracefulFn != nil {
		gracefulFn()
		timer := time.NewTimer(2500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-m.exitedCh:
			m.mu.Lock()
			m.exited = true
			if m.cleanup != nil {
				m.cleanup()
				m.cleanup = nil
			}
			m.mu.Unlock()
			return nil
		case <-timer.C:
		}
	}
	m.mu.Lock()
	if !m.exited && m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	cleanup := m.cleanup
	m.cleanup = nil
	m.mu.Unlock()

	killTimer := time.NewTimer(1500 * time.Millisecond)
	defer killTimer.Stop()
	select {
	case <-m.exitedCh:
		m.mu.Lock()
		m.exited = true
		m.mu.Unlock()
	case <-killTimer.C:
	}
	if cleanup != nil {
		cleanup()
	}
	return nil
}

// SessionHooks binds Core API queries/actions into SessionController without introducing an import cycle.
type SessionHooks struct {
	ProbeMode        func(ctx context.Context) (mode string, pid int, alive bool)
	SchedulerRunning func(ctx context.Context) bool
	StartScheduler   func(ctx context.Context) error
	ShutdownCore     func(ctx context.Context) error
	RefreshClient    func()
}

// SessionController coordinates NetworkHelper-Core lifecycle for interactive TUI and WebUI sessions.
// When persist is enabled, Core runs completely detached so closing or crashing TUI/WebUI does
// not interrupt acceleration or scheduled optimization.
type SessionController struct {
	mu              sync.Mutex
	opts            LaunchOptions
	isRemote        bool
	persist         bool
	managed         *ManagedProcess
	startDetachedFn func(LaunchOptions) (int, error)
	startManagedFn  func(LaunchOptions) (*ManagedProcess, error)
	statusServiceFn func(context.Context) ServiceStatus
}

// NewSessionController constructs a lifecycle controller for a TUI or WebUI session.
func NewSessionController(opts LaunchOptions, isRemote, persist bool) *SessionController {
	return &SessionController{
		opts:            opts,
		isRemote:        isRemote,
		persist:         persist,
		startDetachedFn: StartDetached,
		startManagedFn:  StartManaged,
		statusServiceFn: StatusService,
	}
}

// Enabled reports whether Core persistence is currently enabled for this session.
func (s *SessionController) Enabled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persist
}

// EnsureStarted connects to any already-running Core or starts a local Core honoring persist.
// Returns (startedBySession, pid, err). If the Core binary is absent on a remote-only workstation,
// callers may log and continue offline so TUI/WebUI still launch cleanly.
func (s *SessionController) EnsureStarted(ctx context.Context, hooks SessionHooks) (bool, int, error) {
	if s == nil {
		return false, 0, nil
	}
	if hooks.ProbeMode != nil {
		if _, pid, alive := hooks.ProbeMode(ctx); alive {
			return false, pid, nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isRemote {
		return false, 0, nil
	}
	if s.managed != nil && s.managed.Running() {
		return false, s.managed.PID(), nil
	}
	if s.persist {
		pid, err := s.startDetachedFn(s.opts)
		if err != nil {
			return false, 0, err
		}
		if hooks.RefreshClient != nil {
			hooks.RefreshClient()
		}
		return true, pid, nil
	}
	proc, err := s.startManagedFn(s.opts)
	if err != nil {
		return false, 0, err
	}
	s.managed = proc
	if hooks.RefreshClient != nil {
		hooks.RefreshClient()
	}
	return true, proc.PID(), nil
}

// SetPersist updates the session persistence flag and, when enabling persistence while a
// session-bound Core is running (or when local Core is stopped), transitions Core into detached
// persistent background mode while preserving any active scheduler runtime state.
func (s *SessionController) SetPersist(ctx context.Context, enabled bool, hooks SessionHooks) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.persist = enabled
	managed := s.managed
	isRemote := s.isRemote
	opts := s.opts
	startDetached := s.startDetachedFn
	if enabled && managed != nil && managed.Running() {
		s.managed = nil
	} else {
		managed = nil
	}
	s.mu.Unlock()

	if !enabled || isRemote {
		return nil
	}

	if managed != nil {
		schedWasRunning := hooks.SchedulerRunning != nil && hooks.SchedulerRunning(ctx)
		_ = managed.Stop(func() {
			if hooks.ShutdownCore != nil {
				shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = hooks.ShutdownCore(shutCtx)
			}
		})
		if _, err := startDetached(opts); err != nil {
			return err
		}
		if hooks.RefreshClient != nil {
			hooks.RefreshClient()
		}
		// Wait briefly for detached Core to come online and resume manual scheduler if needed.
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if hooks.ProbeMode == nil {
				break
			}
			if _, _, alive := hooks.ProbeMode(ctx); alive {
				break
			}
			if hooks.RefreshClient != nil {
				hooks.RefreshClient()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		if schedWasRunning && hooks.SchedulerRunning != nil && hooks.StartScheduler != nil {
			if !hooks.SchedulerRunning(ctx) {
				_ = hooks.StartScheduler(ctx)
			}
		}
		return nil
	}

	// If local Core is not currently running at all, start it detached so persistence takes effect immediately.
	if hooks.ProbeMode != nil {
		if _, _, alive := hooks.ProbeMode(ctx); alive {
			return nil
		}
	}
	if _, err := startDetached(opts); err != nil {
		// Non-fatal if binary isn't installed locally on a control-only host; preference is already saved.
		return nil
	}
	if hooks.RefreshClient != nil {
		hooks.RefreshClient()
	}
	return nil
}

// OnSessionExit runs when TUI or WebUI terminates cleanly.
// When persist is true, Core is left running in the background.
// When persist is false, any session-bound managed Core OR re-attached local user-mode Core
// is gracefully shut down (never shutting down OS services, service-mode Core, or remote Core).
func (s *SessionController) OnSessionExit(ctx context.Context, hooks SessionHooks) {
	if s == nil {
		return
	}
	s.mu.Lock()
	persist := s.persist
	managed := s.managed
	s.managed = nil
	isRemote := s.isRemote
	statusSvc := s.statusServiceFn
	s.mu.Unlock()

	if persist {
		return
	}
	if managed != nil {
		_ = managed.Stop(func() {
			if hooks.ShutdownCore != nil {
				shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = hooks.ShutdownCore(shutCtx)
			}
		})
		return
	}
	if isRemote || hooks.ProbeMode == nil || hooks.ShutdownCore == nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	mode, _, alive := hooks.ProbeMode(probeCtx)
	if !alive || !strings.EqualFold(strings.TrimSpace(mode), "user") {
		return
	}
	if statusSvc != nil {
		svc := statusSvc(probeCtx)
		if svc.Installed && svc.Running {
			return
		}
	}
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutCancel()
	_ = hooks.ShutdownCore(shutCtx)
}

// Status reports the live persistence status for TUI dashboard, CLI, and WebUI Settings.
func (s *SessionController) Status(ctx context.Context, hooks SessionHooks) PersistenceStatus {
	if s == nil {
		return PersistenceStatus{EffectiveMode: "stopped"}
	}
	s.mu.Lock()
	enabled := s.persist
	isRemote := s.isRemote
	managed := s.managed
	statusSvc := s.statusServiceFn
	s.mu.Unlock()

	st := PersistenceStatus{
		Enabled: enabled,
	}
	if isRemote {
		st.EffectiveMode = "remote"
		st.Active = true
		return st
	}
	if statusSvc != nil {
		svc := statusSvc(ctx)
		st.ServiceInstalled = svc.Installed
		st.ServiceRunning = svc.Running
	}
	if managed != nil && managed.Running() {
		st.ManagedPID = managed.PID()
		st.EffectiveMode = "session"
		st.Active = false
		return st
	}
	var mode string
	var alive bool
	if hooks.ProbeMode != nil {
		mode, _, alive = hooks.ProbeMode(ctx)
	}
	if st.ServiceRunning || (alive && strings.EqualFold(strings.TrimSpace(mode), "service")) {
		st.EffectiveMode = "service"
		st.Active = true
		return st
	}
	if alive {
		if enabled {
			st.EffectiveMode = "detached"
			st.Active = true
		} else {
			st.EffectiveMode = "session"
			st.Active = false
		}
		return st
	}
	st.EffectiveMode = "stopped"
	st.Active = false
	return st
}
