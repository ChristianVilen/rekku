// Package power keeps the Mac awake with caffeinate while a manual keep-awake
// timer is running. It also counts the active agents, for its state.
package power

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"rekku/internal/atomicfile"
)

// deadlineCheck is the longest time between two checks of the manual timer.
// Go's timers stop while the Mac sleeps, so one timer for the whole time would
// end too late by the length of the sleep.
const deadlineCheck = time.Minute

// State is the current keep-awake state.
type State struct {
	Active       bool
	ActiveAgents int
	// ManualUntil is when the manual keep-awake timer expires. Zero means no
	// manual timer is active.
	ManualUntil time.Time
}

// Equal reports whether s and other represent the same keep-awake state.
func (s State) Equal(other State) bool {
	return s.Active == other.Active &&
		s.ActiveAgents == other.ActiveAgents &&
		s.ManualUntil.Equal(other.ManualUntil)
}

// Caffeinate controls the underlying keep-awake process.
type Caffeinate interface {
	Start() error
	Stop()
}

type osCaffeinate struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (c *osCaffeinate) Start() error {
	if c.cmd != nil {
		return nil
	}
	cmd := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	c.cmd = cmd
	c.done = done
	return nil
}

func (c *osCaffeinate) Stop() {
	if c.cmd == nil {
		return
	}
	_ = c.cmd.Process.Kill()
	<-c.done
	c.cmd = nil
	c.done = nil
}

// Manager runs caffeinate while a manual timer is active, and mirrors the
// state to awake.json, without the count of active agents. It counts them only
// to report them. It is safe for concurrent use.
type Manager struct {
	mu   sync.Mutex
	caff Caffeinate
	// now is the wall clock, without a monotonic reading.
	now          func() time.Time
	stateFile    string
	running      bool
	activeAgents int
	manualUntil  time.Time
	timer        *time.Timer
	timerGen     uint64
	lastState    State
	written      State // in stateFile, which does not have the count
	onChange     func(State)
	closed       bool

	// notifyMu serializes the OnChange callbacks, which run without mu, so
	// that an older state never arrives after a newer one.
	notifyMu     sync.Mutex
	hasNotified  bool
	lastNotified State
}

// New returns a Manager that runs caffeinate -i -w <pid> and writes state to
// stateFile (if non-empty).
func New(stateFile string) *Manager {
	// The monotonic clock of macOS stops while the Mac sleeps, so the
	// deadline must compare in wall time.
	return newManager(&osCaffeinate{}, func() time.Time { return time.Now().Round(0) }, stateFile)
}

func newManager(caff Caffeinate, now func() time.Time, stateFile string) *Manager {
	m := &Manager{
		caff:      caff,
		now:       now,
		stateFile: stateFile,
	}
	if stateFile != "" {
		if err := m.writeStateFile(State{}); err != nil {
			slog.Warn("write awake state failed", "path", stateFile, "err", err)
		}
	}
	return m
}

// OnChange registers a callback invoked whenever Active, ActiveAgents, or
// ManualUntil changes.
func (m *Manager) OnChange(fn func(State)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

// SetActiveAgents updates the count of active (working or waiting) agents.
func (m *Manager) SetActiveAgents(n int) {
	if n < 0 {
		n = 0
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.activeAgents = n
	_, changed := m.reconcileLocked()
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

// SetManual sets the manual keep-awake timer to d from now and returns the
// resulting state. If d <= 0, the manual timer is canceled.
func (m *Manager) SetManual(d time.Duration) State {
	m.mu.Lock()
	if m.closed {
		st := m.currentStateLocked(m.now())
		m.mu.Unlock()
		return st
	}
	m.stopTimerLocked()
	if d > 0 {
		now := m.now()
		m.manualUntil = now.Add(d).UTC()
		m.armTimerLocked(d, now)
	} else {
		m.manualUntil = time.Time{}
	}
	st, changed := m.reconcileLocked()
	m.mu.Unlock()
	if changed {
		m.notify()
	}
	return st
}

// State returns the current keep-awake state, treating an expired manual timer
// as inactive.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentStateLocked(m.now())
}

// Close stops the expiry timer, stops caffeinate, and removes awake.json.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.stopTimerLocked()
	if m.running {
		m.caff.Stop()
		m.running = false
	}
	path := m.stateFile
	m.mu.Unlock()

	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("remove awake state failed", "path", path, "err", err)
		}
	}
}

// armTimerLocked sets the timer for the next check of the manual timer. left
// is how long the Mac may still be awake until the end. It ends keep-awake
// also when the wall clock went back.
func (m *Manager) armTimerLocked(left time.Duration, now time.Time) {
	gen := m.timerGen
	wait := min(left, deadlineCheck, m.manualUntil.Sub(now))
	m.timer = time.AfterFunc(wait, func() {
		m.checkTimer(gen, left-wait)
	})
}

// checkTimer ends the manual timer if its time is over, and sets the timer for
// the next check if not.
func (m *Manager) checkTimer(gen uint64, left time.Duration) {
	m.mu.Lock()
	if m.closed || m.timerGen != gen {
		m.mu.Unlock()
		return
	}
	if now := m.now(); left > 0 && now.Before(m.manualUntil) {
		m.armTimerLocked(left, now)
		m.mu.Unlock()
		return
	}
	m.timer = nil
	m.manualUntil = time.Time{}
	_, changed := m.reconcileLocked()
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

func (m *Manager) notify() {
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()

	m.mu.Lock()
	if m.closed || m.onChange == nil {
		m.mu.Unlock()
		return
	}
	st := m.lastState
	fn := m.onChange
	m.mu.Unlock()

	if m.hasNotified && st.Equal(m.lastNotified) {
		return
	}
	m.hasNotified = true
	m.lastNotified = st
	fn(st)
}

func (m *Manager) stopTimerLocked() {
	m.timerGen++
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

func (m *Manager) currentStateLocked(now time.Time) State {
	manualUntil := m.manualUntil
	if !manualUntil.IsZero() && !now.Before(manualUntil) {
		manualUntil = time.Time{}
	}
	wantActive := !manualUntil.IsZero()
	return State{
		Active:       m.running && wantActive,
		ActiveAgents: m.activeAgents,
		ManualUntil:  manualUntil,
	}
}

func (m *Manager) reconcileLocked() (State, bool) {
	now := m.now()
	if !m.manualUntil.IsZero() && !now.Before(m.manualUntil) {
		m.manualUntil = time.Time{}
		m.stopTimerLocked()
	}
	wantActive := !m.manualUntil.IsZero()
	if wantActive && !m.running {
		if err := m.caff.Start(); err != nil {
			slog.Warn("start caffeinate failed", "err", err)
		} else {
			m.running = true
		}
	} else if !wantActive && m.running {
		m.caff.Stop()
		m.running = false
	}

	st := m.currentStateLocked(now)
	if st.Equal(m.lastState) {
		return st, false
	}
	m.lastState = st
	// Each write wakes the menu-bar app, so a new count alone is not worth one.
	if m.stateFile != "" && (st.Active != m.written.Active || !st.ManualUntil.Equal(m.written.ManualUntil)) {
		if err := m.writeStateFile(st); err != nil {
			slog.Warn("write awake state failed", "path", m.stateFile, "err", err)
		} else {
			m.written = st
		}
	}
	return st, true
}

type stateFileRecord struct {
	PID         int       `json:"pid"`
	Active      bool      `json:"active"`
	ManualUntil time.Time `json:"manualUntil,omitzero"`
}

func (m *Manager) writeStateFile(st State) error {
	var manualUntil time.Time
	if !st.ManualUntil.IsZero() {
		manualUntil = st.ManualUntil.Truncate(time.Second).UTC()
	}
	rec := stateFileRecord{
		PID:         os.Getpid(),
		Active:      st.Active,
		ManualUntil: manualUntil,
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(m.stateFile, append(data, '\n'))
}
