package coremgr

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PersistenceStatus describes the live NetworkHelper-Core background persistence state.
type PersistenceStatus struct {
	Enabled          bool   `json:"enabled"`
	Active           bool   `json:"active"`
	EffectiveMode    string `json:"effectiveMode"` // "service" | "detached" | "session" | "attached" | "remote" | "stopped" | "pending"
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

// CoreIdentity identifies a single process, even when the OS reuses its PID.
type CoreIdentity struct {
	Mode       string
	PID        int
	InstanceID string
}

func (id CoreIdentity) matches(current CoreIdentity) bool {
	return id.PID > 0 && id.PID == current.PID && id.InstanceID != "" && strings.EqualFold(current.Mode, "user") &&
		id.InstanceID == current.InstanceID
}

// A PID alone is only evidence while starting a child or holding its live
// process handle. Detached ownership cannot be inferred from a later retry.
func (id CoreIdentity) launching(current CoreIdentity) bool {
	if id.InstanceID == "" {
		id.InstanceID = current.InstanceID
	}
	return id.matches(current)
}

// SessionHooks binds Core API queries/actions into SessionController without introducing an import cycle.
type SessionHooks struct {
	ProbeIdentity    func(context.Context) (CoreIdentity, bool)
	ProbeMode        func(ctx context.Context) (mode string, pid int, alive bool) // status only, cannot establish ownership
	SchedulerRunning func(ctx context.Context) bool
	StartScheduler   func(ctx context.Context) error
	ShutdownCore     func(ctx context.Context) error
	RefreshClient    func()
}

func (h SessionHooks) probe(ctx context.Context) (CoreIdentity, bool) {
	if h.ProbeIdentity != nil {
		return h.ProbeIdentity(ctx)
	}
	if h.ProbeMode != nil {
		mode, pid, alive := h.ProbeMode(ctx)
		return CoreIdentity{Mode: mode, PID: pid}, alive
	}
	return CoreIdentity{}, false
}

// Remember the original runtime until the new process, scheduler and
// preference have all been committed, including across scheduler retries.
type launchRollback struct {
	managed   bool
	scheduler bool
}

// SessionController coordinates NetworkHelper-Core lifecycle for interactive TUI and WebUI sessions.
// When persist is enabled, Core runs completely detached so closing or crashing TUI/WebUI does
// not interrupt acceleration or scheduled optimization.
type SessionController struct {
	// Never take ownership of a Core merely because a probe found it.
	owned             CoreIdentity
	resumeScheduler   bool
	unconfirmedLaunch bool
	pendingLaunch     *launchRollback
	mu                sync.Mutex
	opts              LaunchOptions
	isRemote          bool
	persist           bool
	managed           *ManagedProcess
	startDetachedFn   func(LaunchOptions) (int, error)
	startManagedFn    func(LaunchOptions) (*ManagedProcess, error)
	statusServiceFn   func(context.Context) ServiceStatus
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, alive := hooks.probe(ctx); alive {
		return false, current.PID, nil
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	if s.isRemote {
		return false, 0, nil
	}
	if s.managed != nil && s.managed.Running() {
		return false, s.managed.PID(), nil
	}
	if err := s.start(ctx, hooks, s.persist); err != nil {
		return false, 0, err
	}
	if s.persist {
		pid := s.owned.PID
		return true, pid, s.awaitDetached(ctx, hooks)
	}
	return true, s.owned.PID, nil
}

// start records only children this controller actually launched. Callers hold mu.
func (s *SessionController) start(ctx context.Context, hooks SessionHooks, detached bool) error {
	var pid int
	if detached {
		if hooks.ProbeIdentity == nil {
			return fmt.Errorf("cannot start a detached Core without an instance identity probe")
		}
		child, err := s.startDetachedFn(s.opts)
		if err != nil {
			return err
		}
		s.managed = nil
		pid = child
	} else {
		child, err := s.startManagedFn(s.opts)
		if err != nil {
			return err
		}
		s.managed = child
		s.unconfirmedLaunch = false
		pid = child.PID()
	}
	s.owned = CoreIdentity{PID: pid}
	if hooks.RefreshClient != nil {
		hooks.RefreshClient()
	}
	if !detached && hooks.ProbeIdentity != nil {
		if current, alive := hooks.probe(ctx); alive && s.owned.launching(current) {
			s.owned = current
		}
	}
	return nil
}

func (s *SessionController) awaitDetached(ctx context.Context, hooks SessionHooks) error {
	err := s.awaitReady(ctx, hooks)
	s.unconfirmedLaunch = err != nil
	if err != nil {
		// Never convert this PID into ownership later. Delayed readiness
		// and a different process reusing that PID are indistinguishable.
		s.owned = CoreIdentity{}
	}
	return err
}

// A managed child can always be stopped by handle. The graceful API request
// additionally requires the endpoint to identify that same live child.
func (s *SessionController) stopManaged(ctx context.Context, hooks SessionHooks) {
	child := s.managed
	id := s.owned
	id.PID = child.PID()
	s.managed = nil
	s.owned = CoreIdentity{}
	if !child.Running() {
		return
	}
	var shutdown func()
	if hooks.ShutdownCore != nil {
		probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		current, alive := hooks.probe(probeCtx)
		cancel()
		if alive && id.launching(current) {
			shutdown = func() {
				shutCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
				defer stop()
				_ = hooks.ShutdownCore(shutCtx)
			}
		}
	}
	_ = child.Stop(shutdown)
}

// Only a confirmed detached child may receive shutdown. Re-check the identity
// after the service query and wait for the endpoint to drain before replacing it.
func (s *SessionController) stopDetached(ctx context.Context, hooks SessionHooks, wait bool) error {
	id := s.owned
	if id.PID <= 0 || id.InstanceID == "" || hooks.ShutdownCore == nil {
		return fmt.Errorf("detached Core ownership is unconfirmed")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if s.statusServiceFn != nil && s.statusServiceFn(probeCtx).Running {
		return fmt.Errorf("a Core system service is running")
	}
	current, alive := hooks.probe(probeCtx)
	if !alive || !id.matches(current) || probeCtx.Err() != nil {
		return fmt.Errorf("detached Core instance changed or is unavailable")
	}
	shutCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if err := hooks.ShutdownCore(shutCtx); err != nil {
		return fmt.Errorf("stop detached Core: %w", err)
	}
	if wait {
		for {
			current, alive := hooks.probe(ctx)
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("wait for detached Core shutdown: %w", err)
			}
			if !alive {
				break
			}
			if !id.matches(current) {
				return fmt.Errorf("Core endpoint replaced during rollback")
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("wait for detached Core shutdown: %w", ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	s.owned = CoreIdentity{}
	return nil
}

func (s *SessionController) awaitReady(ctx context.Context, hooks SessionHooks) error {
	waitCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for {
		current, alive := hooks.probe(waitCtx)
		if err := waitCtx.Err(); err != nil {
			return fmt.Errorf("Core PID %d is not ready: %w", s.owned.PID, err)
		}
		if alive {
			if current.InstanceID == "" {
				return fmt.Errorf("Core PID %d did not supply an instance ID", current.PID)
			}
			if !s.owned.launching(current) {
				return fmt.Errorf("Core endpoint changed during startup (expected PID %d, got %d)", s.owned.PID, current.PID)
			}
			s.owned = current
			return nil
		}
		if hooks.RefreshClient != nil {
			hooks.RefreshClient()
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("Core PID %d is not ready: %w", s.owned.PID, waitCtx.Err())
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (s *SessionController) resume(ctx context.Context, hooks SessionHooks) error {
	if !s.resumeScheduler {
		return nil
	}
	if hooks.SchedulerRunning == nil || !hooks.SchedulerRunning(ctx) {
		if hooks.StartScheduler == nil {
			return fmt.Errorf("cannot resume Core scheduler")
		}
		if current, alive := hooks.probe(ctx); !alive || !s.owned.matches(current) {
			return fmt.Errorf("Core instance changed before scheduler recovery")
		}
		if err := hooks.StartScheduler(ctx); err != nil {
			return fmt.Errorf("resume Core scheduler: %w", err)
		}
		if hooks.SchedulerRunning != nil && !hooks.SchedulerRunning(ctx) {
			return fmt.Errorf("Core scheduler did not resume")
		}
	}
	s.resumeScheduler = false
	return nil
}

// SetPersist updates the live preference without a separate disk write.
func (s *SessionController) SetPersist(ctx context.Context, enabled bool, hooks SessionHooks) error {
	return s.SetPersistWithCommit(ctx, enabled, hooks, nil)
}

// SetPersistWithCommit serializes a live transition with its durable preference.
// The commit callback must not re-enter this controller. On save failure only a
// detached child created by this transition is stopped. Existing attached and
// already-persistent instances are left alone.
func (s *SessionController) SetPersistWithCommit(ctx context.Context, enabled bool, hooks SessionHooks, commit func() error) error {
	if s == nil {
		if commit != nil {
			return commit()
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if enabled && !s.isRemote {
		if err := s.enterPersistent(ctx, hooks); err != nil {
			return err
		}
		if s.pendingLaunch != nil {
			if current, alive := hooks.probe(ctx); ctx.Err() == nil && (!alive || !s.owned.matches(current)) {
				return fmt.Errorf("Core instance changed before saving the preference")
			}
		}
	} else if !enabled && s.pendingLaunch != nil {
		if err := s.undoLaunch(hooks); err != nil {
			return err
		}
	}

	err := ctx.Err()
	if err == nil && commit != nil {
		err = commit()
	}
	if err != nil {
		if undoErr := s.undoLaunch(hooks); undoErr != nil {
			return fmt.Errorf("%w (Core rollback failed: %v)", err, undoErr)
		}
		return err
	}
	s.persist = enabled
	s.pendingLaunch = nil
	s.unconfirmedLaunch = false
	if !enabled {
		s.resumeScheduler = false
	}
	return nil
}

// enterPersistent runs under mu. A failed scheduler restart leaves a confirmed
// child pending, so an identical retry can repair it without another launch.
func (s *SessionController) enterPersistent(ctx context.Context, hooks SessionHooks) error {
	replacing := s.managed != nil && s.managed.Running()
	current, alive := hooks.probe(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if replacing {
		child := s.owned
		child.PID = s.managed.PID()
		if !alive || !child.launching(current) {
			return fmt.Errorf("Core instance changed or is unavailable before persistence transition")
		}
		s.owned = current
		s.resumeScheduler = s.resumeScheduler || (hooks.SchedulerRunning != nil && hooks.SchedulerRunning(ctx))
		if err := ctx.Err(); err != nil {
			return err
		}
		s.stopManaged(ctx, hooks)
	} else {
		s.managed = nil
		if alive {
			if s.unconfirmedLaunch {
				return fmt.Errorf("the current Core endpoint does not belong to the unverified startup")
			}
			if s.pendingLaunch != nil || s.resumeScheduler {
				if !s.owned.matches(current) {
					return fmt.Errorf("Core instance changed before persistence retry")
				}
				return s.resume(ctx, hooks)
			}
			// A preference for future sessions grants no ownership of an
			// already-running external Core.
			return nil
		}
	}

	previous := launchRollback{managed: replacing, scheduler: s.resumeScheduler}
	if s.pendingLaunch != nil {
		previous = *s.pendingLaunch
		s.resumeScheduler = previous.scheduler
	}
	if err := s.start(ctx, hooks, true); err != nil {
		if replacing {
			recoveryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if restoreErr := s.restoreManaged(recoveryCtx, hooks, previous.scheduler); restoreErr != nil {
				return fmt.Errorf("start detached Core: %w (session recovery failed: %v)", err, restoreErr)
			}
		}
		return fmt.Errorf("start detached Core: %w", err)
	}
	if err := s.awaitDetached(ctx, hooks); err != nil {
		s.pendingLaunch = nil
		return err
	}
	s.pendingLaunch = &previous
	return s.resume(ctx, hooks)
}

func (s *SessionController) restoreManaged(ctx context.Context, hooks SessionHooks, scheduler bool) error {
	s.resumeScheduler = scheduler
	if err := s.start(ctx, hooks, false); err != nil {
		s.unconfirmedLaunch = true
		return err
	}
	if err := s.awaitReady(ctx, hooks); err != nil {
		return err
	}
	return s.resume(ctx, hooks)
}

func (s *SessionController) undoLaunch(hooks SessionHooks) error {
	previous := s.pendingLaunch
	if previous == nil {
		return nil
	}
	// A disconnected browser must not cancel rollback halfway through.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.stopDetached(ctx, hooks, true); err != nil {
		return err
	}
	s.pendingLaunch = nil
	s.resumeScheduler = false
	if previous.managed {
		return s.restoreManaged(ctx, hooks, previous.scheduler)
	}
	return nil
}

// OnSessionExit cleans up only our own non-persistent child. Attaching to an
// existing Desktop, service, remote or other nhctl Core grants no ownership.
func (s *SessionController) OnSessionExit(ctx context.Context, hooks SessionHooks) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.persist && !s.isRemote {
		if s.managed != nil {
			s.stopManaged(ctx, hooks)
		} else if s.owned.PID > 0 {
			_ = s.stopDetached(ctx, hooks, false)
		}
	}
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
	owned, pending := s.owned, s.resumeScheduler || s.pendingLaunch != nil || s.unconfirmedLaunch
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
	current, alive := hooks.probe(ctx)
	mode := current.Mode
	if st.ServiceRunning || (alive && strings.EqualFold(strings.TrimSpace(mode), "service")) {
		st.EffectiveMode = "service"
		st.Active = true
		return st
	}
	if managed != nil && managed.Running() {
		owned.PID = managed.PID()
		if alive && !owned.launching(current) {
			st.EffectiveMode = "attached"
			return st
		}
		st.ManagedPID = managed.PID()
		st.EffectiveMode = "session"
		if pending {
			st.EffectiveMode = "pending"
		}
		return st
	}
	if alive {
		if !owned.matches(current) {
			st.EffectiveMode = "attached"
			return st
		}
		if pending {
			st.EffectiveMode = "pending"
			return st
		}
		if enabled {
			st.EffectiveMode = "detached"
			st.Active = true
		} else {
			st.EffectiveMode = "session"
			st.Active = false
		}
		return st
	}
	if pending {
		st.EffectiveMode = "pending"
	} else {
		st.EffectiveMode = "stopped"
	}
	st.Active = false
	return st
}
