package power

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type fakeCaffeinate struct {
	mu       sync.Mutex
	running  bool
	starts   int
	stops    int
	startErr error
}

func (f *fakeCaffeinate) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if f.startErr != nil {
		return f.startErr
	}
	f.running = true
	return nil
}

func (f *fakeCaffeinate) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.running = false
}

func (f *fakeCaffeinate) stats() (running bool, starts, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running, f.starts, f.stops
}

func TestActiveAgentsStartStopCaffeinate(t *testing.T) {
	caff := &fakeCaffeinate{}
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(caff, func() time.Time { return now }, "")
	defer m.Close()

	var changes []State
	m.OnChange(func(st State) {
		changes = append(changes, st)
	})

	if st := m.State(); st.Active || st.ActiveAgents != 0 || !st.ManualUntil.IsZero() {
		t.Fatalf("initial state = %+v", st)
	}

	// Starting agents alone does not start caffeinate (manual-only keep-awake).
	m.SetActiveAgents(2)
	running, starts, stops := caff.stats()
	if running || starts != 0 || stops != 0 {
		t.Fatalf("after SetActiveAgents(2): running=%v starts=%d stops=%d", running, starts, stops)
	}
	if st := m.State(); st.Active || st.ActiveAgents != 2 {
		t.Fatalf("state = %+v", st)
	}

	// Same count does not fire OnChange.
	m.SetActiveAgents(2)
	if len(changes) != 1 {
		t.Fatalf("changes = %d, want 1", len(changes))
	}

	// Changing from 2 -> 1 notifies without starting caffeinate.
	m.SetActiveAgents(1)
	running, starts, stops = caff.stats()
	if running || starts != 0 || stops != 0 {
		t.Fatalf("after SetActiveAgents(1): running=%v starts=%d stops=%d", running, starts, stops)
	}
	if len(changes) != 2 || changes[1].ActiveAgents != 1 || changes[1].Active {
		t.Fatalf("changes = %+v", changes)
	}

	// Dropping to 0 notifies with Active=false.
	m.SetActiveAgents(0)
	running, starts, stops = caff.stats()
	if running || starts != 0 || stops != 0 {
		t.Fatalf("after SetActiveAgents(0): running=%v starts=%d stops=%d", running, starts, stops)
	}
	if len(changes) != 3 || changes[2].Active || changes[2].ActiveAgents != 0 {
		t.Fatalf("changes = %+v", changes)
	}
}

func TestManualTimerStartStopAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caff := &fakeCaffeinate{}
		m := newManager(caff, time.Now, "")
		defer m.Close()

		ch := make(chan State, 4)
		m.OnChange(func(st State) {
			ch <- st
		})

		m.SetManual(2 * time.Hour)
		if st := <-ch; !st.Active || st.ManualUntil.IsZero() {
			t.Fatalf("first change = %+v, want active with manualUntil", st)
		}
		time.Sleep(2*time.Hour - time.Second)
		synctest.Wait()
		running, starts, stops := caff.stats()
		if !running || starts != 1 || stops != 0 {
			t.Fatalf("during manual timer: running=%v starts=%d stops=%d", running, starts, stops)
		}

		time.Sleep(time.Second)
		if st := <-ch; st.Active || !st.ManualUntil.IsZero() {
			t.Fatalf("expiry change = %+v, want inactive without manualUntil", st)
		}
		running, starts, stops = caff.stats()
		if running || starts != 1 || stops != 1 {
			t.Fatalf("after expiry: running=%v starts=%d stops=%d", running, starts, stops)
		}

		m.SetManual(time.Hour)
		<-ch
		m.SetManual(0)
		if st := <-ch; st.Active || !st.ManualUntil.IsZero() {
			t.Fatalf("cancel change = %+v, want inactive", st)
		}
		running, starts, stops = caff.stats()
		if running || starts != 2 || stops != 2 {
			t.Fatalf("after cancel: running=%v starts=%d stops=%d", running, starts, stops)
		}
	})
}

// While macOS sleeps, wall time goes on, but Go's timers stop.
func TestManualTimerEndsSoonAfterMacSleep(t *testing.T) {
	tests := []struct {
		name  string
		sleep time.Duration
		// ends is how long the Mac is awake after the sleep before
		// keep-awake ends.
		ends time.Duration
	}{
		{"deadline passed during the sleep", 3 * time.Hour, time.Minute},
		{"deadline comes after the sleep", 90 * time.Minute, 20 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				caff := &fakeCaffeinate{}
				var slept atomic.Int64
				m := newManager(caff, func() time.Time {
					return time.Now().Round(0).Add(time.Duration(slept.Load()))
				}, "")
				defer m.Close()
				ch := make(chan State, 4)
				m.OnChange(func(st State) {
					ch <- st
				})

				m.SetManual(2 * time.Hour)
				<-ch
				time.Sleep(10 * time.Minute)
				slept.Store(int64(tc.sleep))

				time.Sleep(tc.ends)
				synctest.Wait()
				select {
				case st := <-ch:
					if st.Active || !st.ManualUntil.IsZero() {
						t.Errorf("change = %+v, want inactive without manualUntil", st)
					}
				default:
					t.Errorf("no change %v after the wake", tc.ends)
				}
				if running, _, stops := caff.stats(); running || stops != 1 {
					t.Errorf("caffeinate: running=%v stops=%d, want stopped", running, stops)
				}
			})
		})
	}
}

func TestCaffeinateDoesNotStart(t *testing.T) {
	caff := &fakeCaffeinate{startErr: errors.New("no caffeinate")}
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(caff, func() time.Time { return now }, "")
	defer m.Close()

	if st := m.SetManual(time.Hour); st.Active {
		t.Fatalf("SetManual returned %+v, want inactive", st)
	}
	if st := m.State(); st.Active {
		t.Fatalf("state = %+v, want inactive", st)
	}
}

func TestManualAndAgentsOverlap(t *testing.T) {
	caff := &fakeCaffeinate{}
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(caff, func() time.Time { return now }, "")
	defer m.Close()

	m.SetActiveAgents(2)
	m.SetManual(time.Hour)

	running, starts, stops := caff.stats()
	if !running || starts != 1 || stops != 0 {
		t.Fatalf("both active: running=%v starts=%d stops=%d", running, starts, stops)
	}

	// Turn off manual timer while agents are active -> caffeinate stops (manual-only).
	m.SetManual(0)
	running, starts, stops = caff.stats()
	if running || starts != 1 || stops != 1 {
		t.Fatalf("manual off with active agents: running=%v starts=%d stops=%d", running, starts, stops)
	}
	if st := m.State(); st.Active || st.ActiveAgents != 2 || !st.ManualUntil.IsZero() {
		t.Fatalf("state = %+v", st)
	}

	// Turn manual back on, then drop active agents to 0 -> caffeinate stays running.
	m.SetManual(time.Hour)
	m.SetActiveAgents(0)
	running, starts, stops = caff.stats()
	if !running || starts != 2 || stops != 1 {
		t.Fatalf("agents 0 with manual active: running=%v starts=%d stops=%d", running, starts, stops)
	}
	if st := m.State(); !st.Active || st.ActiveAgents != 0 || st.ManualUntil.IsZero() {
		t.Fatalf("state = %+v", st)
	}

	// Now turn off manual -> caffeinate stops.
	m.SetManual(0)
	running, starts, stops = caff.stats()
	if running || starts != 2 || stops != 2 {
		t.Fatalf("both off: running=%v starts=%d stops=%d", running, starts, stops)
	}
}

func TestStateTreatsExpiredManualAsInactive(t *testing.T) {
	caff := &fakeCaffeinate{}
	var mu sync.Mutex
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(caff, func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}, "")
	defer m.Close()

	m.SetManual(time.Hour)
	if st := m.State(); !st.Active || st.ManualUntil.IsZero() {
		t.Fatalf("before expiry: %+v", st)
	}

	// Advance fake clock past manualUntil without waiting for time.AfterFunc.
	mu.Lock()
	now = now.Add(time.Hour)
	mu.Unlock()

	if st := m.State(); st.Active || !st.ManualUntil.IsZero() {
		t.Fatalf("after expiry: %+v, want inactive and zero manualUntil", st)
	}
}

func TestAwakeJSONAtomicAndRemovedOnClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "awake.json")
	caff := &fakeCaffeinate{}
	// Include sub-second nanoseconds to verify truncation to whole UTC seconds.
	now := time.Date(2026, 12, 10, 21, 30, 0, 456_000_000, time.FixedZone("EET", 2*3600))
	m := newManager(caff, func() time.Time { return now }, path)

	readRaw := func() []byte {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("mode = %o, want 0600", mode)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return data
	}

	// Initial awake.json has manualUntil omitted.
	raw := readRaw()
	if bytes.Contains(raw, []byte("manualUntil")) {
		t.Fatalf("initial awake.json should omit manualUntil: %s", raw)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal initial: %v", err)
	}
	if int(got["pid"].(float64)) != os.Getpid() || got["active"] != false {
		t.Fatalf("initial JSON = %v", got)
	}

	m.SetActiveAgents(2)
	m.SetManual(2 * time.Hour)
	raw = readRaw()
	got = nil
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal active: %v", err)
	}
	if int(got["pid"].(float64)) != os.Getpid() ||
		got["active"] != true ||
		got["manualUntil"] != "2026-12-10T21:30:00Z" {
		t.Fatalf("active JSON = %s", raw)
	}

	// Cancel manual timer -> manualUntil omitted again.
	m.SetManual(0)
	raw = readRaw()
	if bytes.Contains(raw, []byte("manualUntil")) {
		t.Fatalf("manualUntil should be omitted after cancel: %s", raw)
	}

	// Close stops caffeinate and removes awake.json.
	m.Close()
	running, _, stops := caff.stats()
	if running || stops != 1 {
		t.Fatalf("after Close: running=%v stops=%d", running, stops)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("awake.json still exists after Close: %v", err)
	}

	m.Close()
}

// Each write of awake.json wakes the menu-bar app.
func TestAwakeJSONIsNotWrittenForAgentCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "awake.json")
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(&fakeCaffeinate{}, func() time.Time { return now }, path)
	defer m.Close()
	var counts []int
	m.OnChange(func(st State) { counts = append(counts, st.ActiveAgents) })
	last, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// A write replaces the file, so the new one is not the same.
	wantWritten := func(when string, want bool) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if written := !os.SameFile(last, info); written != want {
			t.Errorf("%s: written = %v, want %v", when, written, want)
		}
		last = info
	}

	m.SetActiveAgents(1)
	wantWritten("a new count", false)
	m.SetManual(time.Hour)
	wantWritten("manual timer on", true)
	m.SetActiveAgents(2)
	wantWritten("a new count with the timer on", false)
	m.SetManual(2 * time.Hour)
	wantWritten("another end of the timer", true)
	m.SetManual(0)
	wantWritten("manual timer off", true)

	if want := []int{1, 1, 2, 2, 2}; !slices.Equal(counts, want) {
		t.Errorf("OnChange got the counts %v, want %v", counts, want)
	}
	if got := m.State().ActiveAgents; got != 2 {
		t.Errorf("State has %d agents, want 2", got)
	}
}

func TestExpireTimerClearsManualEvenBeforeWallClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caff := &fakeCaffeinate{}
		// Fixed clock never advances, simulating a wall-clock step backward or
		// early timer wake relative to wall time.
		now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
		m := newManager(caff, func() time.Time { return now }, "")
		defer m.Close()

		ch := make(chan State, 4)
		m.OnChange(func(st State) {
			ch <- st
		})

		st := m.SetManual(time.Hour)
		if !st.Active || st.ManualUntil.IsZero() {
			t.Fatalf("SetManual returned %+v, want active with manualUntil", st)
		}
		<-ch

		time.Sleep(time.Hour)
		synctest.Wait()
		select {
		case st := <-ch:
			if st.Active || !st.ManualUntil.IsZero() {
				t.Fatalf("expiry change = %+v, want inactive with zero manualUntil", st)
			}
		default:
			t.Fatal("keep-awake did not end after its hour")
		}

		running, starts, stops := caff.stats()
		if running || starts != 1 || stops != 1 {
			t.Fatalf("after expiry: running=%v starts=%d stops=%d", running, starts, stops)
		}
	})
}

func TestOnChangeDeliveredInMonotonicOrder(t *testing.T) {
	caff := &fakeCaffeinate{}
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	m := newManager(caff, func() time.Time { return now }, "")
	defer m.Close()

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var (
		mu       sync.Mutex
		inFlight int
		overlap  bool
		seen     []State
	)
	m.OnChange(func(st State) {
		mu.Lock()
		inFlight++
		if inFlight > 1 {
			overlap = true
		}
		isFirst := len(seen) == 0
		seen = append(seen, st)
		mu.Unlock()

		if isFirst {
			close(firstStarted)
			<-releaseFirst
		}

		mu.Lock()
		inFlight--
		mu.Unlock()
	})

	var wg sync.WaitGroup
	wg.Go(func() { m.SetActiveAgents(1) })
	<-firstStarted

	// While callback 1 is blocked, update state twice concurrently.
	// Neither update blocks on m.mu, and callbacks must serialize without
	// delivering an older snapshot after a newer one.
	deadline := time.Now().Add(10 * time.Second)
	for _, n := range []int{2, 3} {
		wg.Go(func() { m.SetActiveAgents(n) })
		for m.State().ActiveAgents != n {
			if time.Now().After(deadline) {
				close(releaseFirst)
				t.Fatalf("SetActiveAgents(%d) waits for the callback", n)
			}
			time.Sleep(time.Millisecond)
		}
	}

	close(releaseFirst)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Fatal("OnChange callbacks ran concurrently")
	}
	if len(seen) < 2 {
		t.Fatalf("seen = %+v, want at least 2 notifications", seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i].ActiveAgents <= seen[i-1].ActiveAgents {
			t.Fatalf("non-monotonic notifications: %+v", seen)
		}
	}
	if last := seen[len(seen)-1]; last.ActiveAgents != 3 {
		t.Fatalf("last notified = %+v, want ActiveAgents=3", last)
	}
}
