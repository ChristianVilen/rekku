package push

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// panelCall is one push that the fake sender got.
type panelCall struct {
	at      time.Duration // since testStart
	kind    string        // "start", "update", or "end"
	device  string        // the device ID of a start
	channel string
	state   string // panelSummary of the state
	urgent  bool
}

func (c panelCall) String() string {
	s := fmt.Sprintf("%v %s %q", c.at, c.kind, c.state)
	if c.urgent {
		s += " urgent"
	}
	if c.device != "" {
		s += " to " + c.device
	}
	return s + " on " + c.channel
}

// prodChannel is the first channel that the fake sender makes for
// production.
const prodChannel = "production-1"

func startCall(at time.Duration, device, state string) panelCall {
	return panelCall{at: at, kind: "start", device: device, channel: prodChannel, state: state}
}

func updateCall(at time.Duration, state string, urgent bool) panelCall {
	return panelCall{at: at, kind: "update", channel: prodChannel, state: state, urgent: urgent}
}

func endCall(at time.Duration, state string) panelCall {
	return panelCall{at: at, kind: "end", channel: prodChannel, state: state}
}

func (c panelCall) on(channel string) panelCall {
	c.channel = channel
	return c
}

// fakePanelSender records the pushes. It names a new channel
// "<environment>-<n>", where n counts the channels of that environment.
type fakePanelSender struct {
	clock *fakeClock

	mu          sync.Mutex
	calls       []panelCall
	states      []protocol.PanelState
	made        map[string]int   // environment -> the number of channels made
	unknown     map[string]bool  // the channels that APNs does not know
	startErr    map[string]error // device ID -> the error of its start
	channelErrs map[string]error // channel -> the error of its update and end
	channelErr  error            // fallback error of each update and end
	createErr   error            // the error of each new channel
	creates     []time.Duration  // when each new channel was asked for, since testStart
	// While block is not nil, an update that is the only push on its way
	// sends a value to entered and then waits until block is closed.
	block    chan struct{}
	entered  chan struct{}
	inFlight int
	overlap  bool
	// Each of these runs one time, inside the next start or update.
	duringStart, duringUpdate func()
}

// begin records c, if not nil, and counts a request on its way. It returns
// the error for a push to the channel of c.
func (f *fakePanelSender) begin(c *panelCall, sandbox bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight++
	if f.inFlight > 1 {
		f.overlap = true
	}
	if c == nil {
		return nil
	}
	c.at = f.clock.Now().Sub(testStart)
	if !strings.HasPrefix(c.channel, environment(sandbox)+"-") {
		c.channel += " in the wrong environment"
	}
	f.calls = append(f.calls, *c)
	if f.unknown[c.channel] {
		return &apnsError{Status: 400, Reason: "ChannelNotRegistered"}
	}
	return nil
}

func (f *fakePanelSender) finish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight--
}

func (f *fakePanelSender) CreatePanelChannel(_ context.Context, sandbox bool) (string, error) {
	f.begin(nil, sandbox)
	defer f.finish()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, f.clock.Now().Sub(testStart))
	if f.createErr != nil {
		return "", f.createErr
	}
	env := environment(sandbox)
	f.made[env]++
	return fmt.Sprintf("%s-%d", env, f.made[env]), nil
}

func (f *fakePanelSender) StartPanel(_ context.Context, token string, sandbox bool, channel string, st protocol.PanelState, _ time.Time) error {
	// iphone gives each device the token "la-<ID>".
	device := strings.TrimPrefix(token, "la-")
	err := f.begin(&panelCall{kind: "start", device: device, channel: channel, state: panelSummary(st)}, sandbox)
	f.mu.Lock()
	f.states = append(f.states, st)
	f.mu.Unlock()
	defer f.finish()
	if during := f.duringStart; during != nil {
		f.duringStart = nil
		during()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return cmp.Or(err, f.startErr[device])
}

func (f *fakePanelSender) UpdatePanel(_ context.Context, channel string, sandbox bool, st protocol.PanelState, _ time.Time, urgent bool) error {
	err := f.begin(&panelCall{kind: "update", channel: channel, state: panelSummary(st), urgent: urgent}, sandbox)
	f.mu.Lock()
	f.states = append(f.states, st)
	f.mu.Unlock()
	defer f.finish()
	if during := f.duringUpdate; during != nil {
		f.duringUpdate = nil
		during()
	}
	f.mu.Lock()
	block, entered := f.block, f.entered
	if f.inFlight > 1 {
		block = nil
	}
	f.mu.Unlock()
	if block != nil {
		entered <- struct{}{}
		<-block
	}
	return cmp.Or(err, f.channelError(channel))
}

func (f *fakePanelSender) EndPanel(_ context.Context, channel string, sandbox bool, st protocol.PanelState, _ time.Time) error {
	err := f.begin(&panelCall{kind: "end", channel: channel, state: panelSummary(st)}, sandbox)
	defer f.finish()
	return cmp.Or(err, f.channelError(channel))
}

func (f *fakePanelSender) channelError(channel string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cmp.Or(f.channelErrs[channel], f.channelErr)
}

type panelHarness struct {
	t        *testing.T
	clock    *fakeClock
	sender   *fakePanelSender
	s        *PanelScheduler
	devices  []pair.Device
	statuses map[string]string
	// cleared has the push-to-start tokens that left the store.
	cleared []string

	mu     sync.Mutex
	stored panelRecord
}

// newPanelHarness returns a scheduler that finds stored as its record, as
// after a restart of the server.
func newPanelHarness(t *testing.T, stored panelRecord, devices ...pair.Device) *panelHarness {
	t.Helper()
	clock := &fakeClock{now: testStart}
	sender := &fakePanelSender{
		clock:       clock,
		made:        map[string]int{},
		unknown:     map[string]bool{},
		startErr:    map[string]error{},
		channelErrs: map[string]error{},
	}
	// A new channel gets the next number after the one in stored.
	for env := range stored.Channels {
		sender.made[env]++
	}
	h := &panelHarness{
		t:        t,
		clock:    clock,
		sender:   sender,
		devices:  devices,
		statuses: map[string]string{},
		stored:   stored,
	}
	h.s = newPanelScheduler(panelDeps{
		now:       clock.Now,
		afterFunc: clock.AfterFunc,
		devices:   func() []pair.Device { return slices.Clone(h.devices) },
		clearToken: func(id, token string) {
			h.cleared = append(h.cleared, id+" "+token)
			for i := range h.devices {
				if d := &h.devices[i]; d.ID == id && d.LiveActivity.Token == token {
					d.LiveActivity = pair.PushToken{}
				}
			}
		},
		sender: h.sender,
		load: func() (panelRecord, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.stored.clone(), nil
		},
		save: func(r panelRecord) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.stored = r
			return nil
		},
	})
	t.Cleanup(h.s.Close)
	return h
}

// iphone returns a paired iPhone that can show the panel. Its token and its
// panel use the production environment.
func iphone(id string) pair.Device {
	return pair.Device{ID: id, Name: "iPhone " + id, LastSeen: testStart, LiveActivity: pair.PushToken{Token: "la-" + id}, LiveActivityEnabled: true}
}

// sandboxIPhone returns a paired iPhone that can show the panel in the
// sandbox environment, as a build from Xcode does.
func sandboxIPhone(id string) pair.Device {
	d := iphone(id)
	d.LiveActivity.Sandbox = true
	return d
}

// runningRecord returns a record with the production channel and a panel on
// the production devices.
func runningRecord(started time.Time, devices ...string) panelRecord {
	r := panelRecord{
		Channels: map[string]string{"production": prodChannel},
		Running:  &panelRun{Started: started, Devices: map[string]string{}},
	}
	for _, id := range devices {
		r.Running.Devices[id] = "production"
	}
	return r
}

// set changes the status of the given agents ("a1", "working", ...), gives
// the scheduler a snapshot of all agents, and runs what is due now.
func (h *panelHarness) set(agentStatus ...string) {
	h.t.Helper()
	if len(agentStatus)%2 != 0 {
		h.t.Fatal("set needs agent and status pairs")
	}
	for i := 0; i < len(agentStatus); i += 2 {
		h.statuses[agentStatus[i]] = agentStatus[i+1]
	}
	var list []protocol.Agent
	for _, id := range slices.Sorted(maps.Keys(h.statuses)) {
		list = append(list, protocol.Agent{Agent: id, Status: protocol.AgentStatus(h.statuses[id]), Project: "rekku", Branch: "b" + id[1:]})
	}
	h.s.HandleAgents(list)
	h.flush()
}

// remove unpairs the device with the given ID, as rekku devices rm does: the
// store forgets the device, and then the scheduler hears of it.
func (h *panelHarness) remove(id string) {
	h.devices = slices.DeleteFunc(h.devices, func(d pair.Device) bool { return d.ID == id })
	h.s.DeviceRemoved(id)
}

// configure saves the Live Activity configuration of the device with the given
// ID, as the store does: a token leaves each other device.
func (h *panelHarness) configure(id, token string, enabled bool) {
	for i := range h.devices {
		d := &h.devices[i]
		switch {
		case d.ID == id:
			d.LiveActivity.Token, d.LiveActivityEnabled = token, enabled
		case d.LiveActivity.Token == token:
			d.LiveActivity = pair.PushToken{}
		}
	}
	h.s.LiveActivityConfigChanged(id, nil)
}

// report tells the scheduler that the app of the device sees a panel or not.
func (h *panelHarness) report(id string, shown bool) {
	h.s.LiveActivityConfigChanged(id, &shown)
	h.flush()
}

// flush runs the timers that are due now, as a real timer of 0 runs at once.
func (h *panelHarness) flush() {
	h.clock.advanceTo(h.clock.Now())
}

// runUntil advances the clock to at after testStart.
func (h *panelHarness) runUntil(at time.Duration) {
	h.clock.advanceTo(testStart.Add(at))
}

func (h *panelHarness) calls() []panelCall {
	h.sender.mu.Lock()
	defer h.sender.mu.Unlock()
	return slices.Clone(h.sender.calls)
}

func (h *panelHarness) wantCalls(want ...panelCall) {
	h.t.Helper()
	if got := h.calls(); !slices.Equal(got, want) {
		h.t.Fatalf("panel calls:\n got: %v\nwant: %v", got, want)
	}
}

// wantStartsAndEnds is wantCalls without the updates.
func (h *panelHarness) wantStartsAndEnds(want ...panelCall) {
	h.t.Helper()
	got := slices.DeleteFunc(h.calls(), func(c panelCall) bool { return c.kind == "update" })
	if !slices.Equal(got, want) {
		h.t.Fatalf("panel starts and ends:\n got: %v\nwant: %v", got, want)
	}
}

// wantStored checks the devices with a panel in the stored record.
func (h *panelHarness) wantStored(devices ...string) {
	h.t.Helper()
	h.mu.Lock()
	var got []string
	if h.stored.Running != nil {
		got = slices.Sorted(maps.Keys(h.stored.Running.Devices))
	}
	h.mu.Unlock()
	if !slices.Equal(got, devices) {
		h.t.Fatalf("stored devices = %v, want %v", got, devices)
	}
}

// wantChannels checks the channels in the stored record.
func (h *panelHarness) wantChannels(want map[string]string) {
	h.t.Helper()
	h.mu.Lock()
	got := maps.Clone(h.stored.Channels)
	h.mu.Unlock()
	if !maps.Equal(got, want) {
		h.t.Fatalf("stored channels = %v, want %v", got, want)
	}
}

func TestPanelStartsWhenAnAgentIsActive(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "done", "a2", "idle")
	h.runUntil(time.Minute)
	h.wantCalls()

	h.set("a1", "working")
	h.wantCalls(startCall(time.Minute, "A", "1 working"))
	h.wantStored("A")

	h.set("a1", "working")
	h.runUntil(2 * time.Minute)
	h.set("a2", "waiting")
	h.runUntil(3 * time.Minute)
	h.wantCalls(
		startCall(time.Minute, "A", "1 working"),
		updateCall(2*time.Minute+3*time.Second, "1 needs you · 1 working", true),
	)
}

func TestPanelStartsOnlyOnDevicesThatCanShowIt(t *testing.T) {
	off := iphone("B")
	off.LiveActivityEnabled = false
	noToken := iphone("C")
	noToken.LiveActivity.Token = ""
	ipad := pair.Device{ID: "E", Name: "iPad", LastSeen: testStart, APNs: pair.PushToken{Token: "apns-E"}}
	h := newPanelHarness(t, panelRecord{}, iphone("A"), off, noToken, iphone("D"), ipad)
	h.set("a1", "working")
	h.wantCalls(startCall(0, "A", "1 working"), startCall(0, "D", "1 working"))
	h.wantStored("A", "D")
}

func TestPanelUpdateWaitsForChangesToSettle(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(10 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(11 * time.Second)
	h.set("a2", "working")
	h.runUntil(12 * time.Second)
	h.set("a2", "waiting")
	h.runUntil(13*time.Second - ms)
	h.wantCalls(startCall(0, "A", "1 working"))
	h.runUntil(time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		updateCall(13*time.Second, "2 need you", true),
	)

	// A change back to the content sent last sends nothing.
	h.set("a2", "working")
	h.runUntil(61 * time.Second)
	h.set("a2", "waiting")
	h.runUntil(2 * time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		updateCall(13*time.Second, "2 need you", true),
	)
}

func TestPanelHeartbeat(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(10*time.Minute - ms)
	h.wantCalls(startCall(0, "A", "1 working"))
	h.runUntil(15 * time.Minute)
	h.set("a1", "waiting")
	h.runUntil(26 * time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		updateCall(10*time.Minute, "1 working", false),
		updateCall(15*time.Minute+3*time.Second, "1 needs you", true),
		updateCall(25*time.Minute+3*time.Second, "1 needs you", false),
	)
}

func TestPanelEndsAfterAgentsStop(t *testing.T) {
	t.Run("10 minutes after the last active agent", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working", "a2", "working")
		h.runUntil(time.Minute)
		h.set("a1", "done")
		h.runUntil(2 * time.Minute)
		h.set("a2", "done")
		h.runUntil(12*time.Minute - ms)
		calls := []panelCall{
			startCall(0, "A", "2 working"),
			updateCall(time.Minute+3*time.Second, "1 working · 1 done", true),
			updateCall(2*time.Minute+3*time.Second, "2 done", true),
		}
		h.wantCalls(calls...)
		h.runUntil(time.Hour)
		h.wantCalls(append(calls, endCall(12*time.Minute, "2 done"))...)
		h.wantStored()
	})
	t.Run("an archived agent leaves no row", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working", "a2", "done")
		h.runUntil(time.Minute)
		delete(h.statuses, "a2")
		h.set("a1", "idle")
		h.runUntil(2 * time.Minute)
		delete(h.statuses, "a1")
		h.set()
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 working · 1 done"),
			updateCall(time.Minute+3*time.Second, "No agents running", true),
			endCall(11*time.Minute, "No agents running"),
		)
	})
	t.Run("an active agent cancels the end", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.set("a1", "done")
		h.runUntil(8 * time.Minute)
		h.set("a1", "working")
		h.runUntil(9 * time.Minute)
		h.set("a1", "done")
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(time.Minute+3*time.Second, "1 done", true),
			updateCall(8*time.Minute+3*time.Second, "1 working", true),
			updateCall(9*time.Minute+3*time.Second, "1 done", true),
			endCall(19*time.Minute, "1 done"),
		)
	})
	t.Run("changes during the wait are sent", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.set("a1", "done")
		h.runUntil(5 * time.Minute)
		h.set("a2", "done")
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(time.Minute+3*time.Second, "1 done", true),
			updateCall(5*time.Minute+3*time.Second, "2 done", true),
			endCall(11*time.Minute, "2 done"),
		)
	})
}

func TestPanelEightHourLimit(t *testing.T) {
	const limit = 7*time.Hour + 50*time.Minute
	t.Run("agent active: end, then start again", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.runUntil(limit - ms)
		h.wantStartsAndEnds(startCall(0, "A", "1 working"))
		h.runUntil(16 * time.Hour)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(limit, "1 working"),
			startCall(limit, "A", "1 working"),
			endCall(2*limit, "1 working"),
			startCall(2*limit, "A", "1 working"),
		)
		h.wantStored("A")
	})
	t.Run("no agent active: end only", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.runUntil(limit - 5*time.Minute)
		h.set("a1", "done")
		h.runUntil(10 * time.Hour)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(limit, "1 done"),
		)
		h.wantStored()
	})
}

func TestPanelAfterServerRestart(t *testing.T) {
	young := runningRecord(testStart.Add(-time.Hour), "A")
	old := runningRecord(testStart.Add(-8*time.Hour), "A")

	t.Run("nothing before the first snapshot", func(t *testing.T) {
		h := newPanelHarness(t, old, iphone("A"))
		h.runUntil(time.Hour)
		h.wantCalls()
	})
	t.Run("young record: no start, one update", func(t *testing.T) {
		h := newPanelHarness(t, young, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.wantCalls(updateCall(3*time.Second, "1 working", true))
		// panelMaxAge counts from the stored start.
		h.runUntil(7 * time.Hour)
		h.wantStartsAndEnds(
			endCall(6*time.Hour+50*time.Minute, "1 working"),
			startCall(6*time.Hour+50*time.Minute, "A", "1 working"),
		)
	})
	t.Run("young record, no agent active", func(t *testing.T) {
		h := newPanelHarness(t, young, iphone("A"))
		h.set("a1", "done")
		h.runUntil(time.Hour)
		h.wantCalls(
			updateCall(3*time.Second, "1 done", true),
			endCall(10*time.Minute, "1 done"),
		)
		h.wantStored()
	})
	t.Run("old record, agent active: end, then start", func(t *testing.T) {
		h := newPanelHarness(t, old, iphone("A"))
		h.set("a1", "working")
		h.wantCalls(endCall(0, "1 working"), startCall(0, "A", "1 working"))
		h.wantStored("A")
	})
	t.Run("old record, no agent active: end only", func(t *testing.T) {
		h := newPanelHarness(t, old, iphone("A"))
		h.set("a1", "done")
		h.runUntil(time.Hour)
		h.wantCalls(endCall(0, "1 done"))
		h.wantStored()
	})
}

func TestPanelNewDeviceWhileRunning(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.devices = append(h.devices, iphone("B"))
	h.s.LiveActivityConfigChanged("B", nil)
	h.flush()
	calls := []panelCall{
		startCall(0, "A", "1 working"),
		startCall(time.Minute, "B", "1 working"),
	}
	h.wantCalls(calls...)
	h.wantStored("A", "B")

	// A device that already has a panel gets no second start for a new
	// token.
	h.runUntil(2 * time.Minute)
	h.devices[0].LiveActivity.Token = "la-A-2"
	h.s.LiveActivityConfigChanged("A", nil)
	h.flush()
	h.wantCalls(calls...)
}

func TestPanelMovesWithItsToken(t *testing.T) {
	// pairAgain pairs the phone of A a second time, as B.
	pairAgain := func(h *panelHarness, token string, enabled bool) {
		h.devices = append(h.devices, pair.Device{ID: "B", Name: "iPhone", LastSeen: testStart})
		h.configure("B", token, enabled)
	}
	t.Run("no second start, and no end when the old device goes", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		pairAgain(h, "la-A", true)
		h.flush()
		h.wantStored("B")
		if h.s.ShowsOn("A") || !h.s.ShowsOn("B") {
			t.Errorf("shows on A = %v, on B = %v, want only B", h.s.ShowsOn("A"), h.s.ShowsOn("B"))
		}
		h.remove("A")
		h.runUntil(11 * time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"), updateCall(10*time.Minute, "1 working", false))
	})
	t.Run("after a new token", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.configure("A", "la-A-2", true)
		h.flush()
		pairAgain(h, "la-A-2", true)
		h.runUntil(time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.wantStored("B")
	})
	t.Run("after a restart, from a record without tokens", func(t *testing.T) {
		h := newPanelHarness(t, runningRecord(testStart, "A"), iphone("A"))
		h.set("a1", "working")
		pairAgain(h, "la-A", true)
		h.runUntil(time.Minute)
		h.wantCalls(updateCall(3*time.Second, "1 working", true))
		h.wantStored("B")
	})
	t.Run("in the sandbox", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, sandboxIPhone("A"))
		h.set("a1", "working")
		b := pair.Device{ID: "B", Name: "iPhone", LastSeen: testStart}
		b.LiveActivity.Sandbox = true
		h.devices = append(h.devices, b)
		h.configure("B", "la-A", true)
		h.runUntil(time.Minute)
		h.wantCalls(startCall(0, "A", "1 working").on("sandbox-1"))
		h.wantStored("B")
	})
	t.Run("while the start is on its way", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.sender.duringStart = func() { pairAgain(h, "la-A", true) }
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.wantStored("B")
	})
	t.Run("the phone turned Live Activities off", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		pairAgain(h, "la-A", false)
		h.runUntil(time.Hour)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.wantStored()
	})
}

func TestPanelTurnedOffAndOn(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.configure("A", "la-A", false)
	h.flush()
	h.wantStored("B")
	h.runUntil(2 * time.Minute)
	h.configure("A", "la-A", true)
	h.runUntil(3 * time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		startCall(0, "B", "1 working"),
		startCall(2*time.Minute, "A", "1 working"),
	)
	h.wantStored("A", "B")
}

func TestPanelRefusedTokenLeavesTheStore(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
	h.sender.startErr["A"] = &apnsError{Status: 410, Reason: "Unregistered"}
	h.sender.startErr["B"] = errors.New("network down")
	h.set("a1", "working")
	if want := []string{"A la-A"}; !slices.Equal(h.cleared, want) {
		t.Errorf("cleared tokens = %v, want %v", h.cleared, want)
	}
	h.runUntil(time.Hour)
	starts := 0
	for _, c := range h.calls() {
		if c.device == "A" {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("%d starts with the refused token, want 1", starts)
	}
}

func TestPanelAfterMacSleep(t *testing.T) {
	t.Run("a change goes out after the usual wait", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.clock.macSleep(2 * time.Hour)
		h.set("a1", "waiting")
		h.runUntil(2*time.Hour + 5*time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(2*time.Hour+time.Minute+3*time.Second, "1 needs you", true),
		)
	})
	t.Run("a grey panel gets an update without a new list", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.clock.macSleep(2 * time.Hour)
		h.runUntil(2*time.Hour + 5*time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(2*time.Hour+time.Minute+30*time.Second, "1 working", true),
		)
	})
	t.Run("a panel over its age is replaced", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.clock.macSleep(9 * time.Hour)
		h.runUntil(9*time.Hour + 5*time.Minute)
		at := 9*time.Hour + time.Minute + 30*time.Second
		h.wantCalls(
			startCall(0, "A", "1 working"),
			endCall(at, "1 working"),
			startCall(at, "A", "1 working"),
		)
	})
}

func TestPanelFailedStartIsTriedAgain(t *testing.T) {
	t.Run("panel runs on another device", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.sender.startErr["B"] = errors.New("network down")
		h.set("a1", "working")
		h.wantStored("A")
		h.runUntil(30 * time.Second)
		h.set("a1", "waiting")
		h.runUntil(70 * time.Second)
		h.set("a2", "working")
		h.runUntil(80 * time.Second)
		delete(h.sender.startErr, "B")
		h.runUntil(100 * time.Second)
		h.set("a2", "waiting")
		h.runUntil(15 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			updateCall(33*time.Second, "1 needs you", true),
			// The change at 70 s is the first one a minute after the failure.
			startCall(70*time.Second, "B", "1 needs you · 1 working"),
			updateCall(93*time.Second, "1 needs you · 1 working", true),
			updateCall(103*time.Second, "2 need you", true),
			// The heartbeat.
			startCall(11*time.Minute+43*time.Second, "B", "2 need you"),
			updateCall(11*time.Minute+43*time.Second, "2 need you", false),
		)
		h.wantStored("A", "B")
	})
	t.Run("no panel runs", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.sender.startErr["A"] = errors.New("network down")
		h.set("a1", "working")
		h.runUntil(30 * time.Second)
		h.set("a1", "waiting")
		h.runUntil(70 * time.Second)
		h.set("a2", "working")
		h.runUntil(11*time.Minute + 10*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(70*time.Second, "A", "1 needs you · 1 working"),
		}
		h.wantCalls(calls...)
		h.wantStored()
		delete(h.sender.startErr, "A")
		h.runUntil(12 * time.Minute)
		h.wantCalls(append(calls, startCall(11*time.Minute+10*time.Second, "A", "1 needs you · 1 working"))...)
		h.wantStored("A")
	})
}

func TestPanelFailedUpdateIsTriedAgainAfterAMinute(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(10 * time.Second)
	h.setChannelErr(errors.New("network down"))
	h.set("a1", "waiting")
	h.runUntil(20 * time.Second)
	h.set("a2", "working")
	h.runUntil(73*time.Second - ms)
	calls := []panelCall{
		startCall(0, "A", "1 working"),
		updateCall(13*time.Second, "1 needs you", true),
	}
	h.wantCalls(calls...)
	h.setChannelErr(nil)
	h.runUntil(2 * time.Minute)
	h.wantCalls(append(calls, updateCall(73*time.Second, "1 needs you · 1 working", true))...)
}

func TestPanelFailedChannelIsTriedAgain(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.sender.createErr = errors.New("network down")
	h.set("a1", "working")
	h.runUntil(30 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	if want := []time.Duration{0}; !slices.Equal(h.sender.creates, want) {
		t.Fatalf("new channels asked for at %v, want %v", h.sender.creates, want)
	}
	h.wantStored()

	h.sender.createErr = nil
	h.runUntil(20 * time.Minute)
	if want := []time.Duration{0, 10 * time.Minute}; !slices.Equal(h.sender.creates, want) {
		t.Errorf("new channels asked for at %v, want %v", h.sender.creates, want)
	}
	h.wantStartsAndEnds(startCall(10*time.Minute, "A", "1 needs you"))
}

func TestPanelFailedEndIsTriedAgain(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.set("a1", "done")
	h.runUntil(2 * time.Minute)
	h.setChannelErr(errors.New("network down"))
	h.runUntil(12*time.Minute - ms)
	calls := []panelCall{
		startCall(0, "A", "1 working"),
		endCall(11*time.Minute, "1 done"),
	}
	h.wantStartsAndEnds(calls...)
	h.wantStored("A")

	h.setChannelErr(nil)
	h.runUntil(time.Hour)
	h.wantStartsAndEnds(append(calls, endCall(12*time.Minute, "1 done"))...)
	h.wantStored()
}

func TestPanelLostChannelStartsOnlyItsPanelsAgain(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"), sandboxIPhone("S"))
	h.set("a1", "working")
	h.runUntil(10 * time.Second)
	h.sender.unknown[prodChannel] = true
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		startCall(0, "S", "1 working").on("sandbox-1"),
		updateCall(13*time.Second, "1 needs you", true),
		updateCall(13*time.Second, "1 needs you", true).on("sandbox-1"),
		startCall(13*time.Second, "A", "1 needs you").on("production-2"),
	)
	h.wantStored("A", "S")
	h.wantChannels(map[string]string{"production": "production-2", "sandbox": "sandbox-1"})
}

func TestPanelPushesOnlyToChannelsWithAPanel(t *testing.T) {
	// Both channels are left from earlier panels, and only the production
	// device can show the panel now.
	stored := panelRecord{Channels: map[string]string{"production": prodChannel, "sandbox": "sandbox-1"}}
	off := sandboxIPhone("S")
	off.LiveActivityEnabled = false
	h := newPanelHarness(t, stored, iphone("A"), off)
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.set("a1", "done")
	h.runUntil(time.Hour)
	h.wantCalls(
		startCall(0, "A", "1 working"),
		updateCall(time.Minute+3*time.Second, "1 done", true),
		endCall(11*time.Minute, "1 done"),
	)
	h.wantStored()
	// The channels stay for the next panel.
	h.wantChannels(stored.Channels)
}

func TestPanelRemovedDevice(t *testing.T) {
	t.Run("another device also has a panel", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.remove("A")
		h.flush()
		h.runUntil(time.Hour)
		// The end reaches both panels on the channel, so B gets a new one.
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			endCall(time.Minute, "1 working"),
			startCall(time.Minute, "B", "1 working"),
			updateCall(11*time.Minute, "1 working", false),
			updateCall(21*time.Minute, "1 working", false),
			updateCall(31*time.Minute, "1 working", false),
			updateCall(41*time.Minute, "1 working", false),
			updateCall(51*time.Minute, "1 working", false),
		)
		h.wantStored("B")
	})
	t.Run("the only device with a panel", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.remove("A")
		h.flush()
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			endCall(time.Minute, "1 working"),
		)
		h.wantStored()
	})
	t.Run("a device without a panel", func(t *testing.T) {
		off := iphone("C")
		off.LiveActivityEnabled = false
		h := newPanelHarness(t, panelRecord{}, iphone("A"), off)
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.remove("C")
		h.flush()
		h.wantCalls(startCall(0, "A", "1 working"))
		h.wantStored("A")
	})
	t.Run("a device in another environment", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), sandboxIPhone("S"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.remove("S")
		h.flush()
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "S", "1 working").on("sandbox-1"),
			endCall(time.Minute, "1 working").on("sandbox-1"),
		)
		h.wantStored("A")
		h.wantChannels(map[string]string{"production": prodChannel, "sandbox": "sandbox-1"})
	})
	t.Run("during the end wait", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.set("a1", "done")
		h.runUntil(5 * time.Minute)
		h.remove("A")
		h.flush()
		h.runUntil(time.Hour)
		// The new panel on B ends when the first one would have ended.
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			updateCall(time.Minute+3*time.Second, "1 done", true),
			endCall(5*time.Minute, "1 done"),
			startCall(5*time.Minute, "B", "1 done"),
			endCall(11*time.Minute, "1 done"),
		)
		h.wantStored()
	})
	t.Run("a failed end is tried again", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.setChannelErr(errors.New("network down"))
		h.remove("A")
		h.flush()
		h.runUntil(2*time.Minute - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			endCall(time.Minute, "1 working"),
		}
		h.wantCalls(calls...)
		h.wantStored("A", "B")
		h.setChannelErr(nil)
		h.runUntil(3 * time.Minute)
		h.wantCalls(append(calls,
			endCall(2*time.Minute, "1 working"),
			startCall(2*time.Minute, "B", "1 working"),
		)...)
		h.wantStored("B")
	})
}

func TestPanelWithoutChasm(t *testing.T) {
	t.Run("a long time: no heartbeat, then an urgent update", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.s.SetConnected(false)
		h.runUntil(30 * time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.s.SetConnected(true)
		h.runUntil(35 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(30*time.Minute+3*time.Second, "1 working", true),
		)
	})
	t.Run("the update after a long time has the new list", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.s.SetConnected(false)
		h.runUntil(30 * time.Minute)
		h.s.SetConnected(true)
		h.runUntil(30*time.Minute + time.Second)
		h.set("a1", "waiting")
		h.runUntil(35 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(30*time.Minute+4*time.Second, "1 needs you", true),
		)
	})
	t.Run("a short time changes nothing", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.s.SetConnected(false)
		h.runUntil(65 * time.Second)
		h.s.SetConnected(true)
		h.set("a1", "working")
		h.runUntil(11 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(10*time.Minute, "1 working", false),
		)
	})
	t.Run("no start", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.s.SetConnected(false)
		h.devices = append(h.devices, iphone("B"))
		h.s.LiveActivityConfigChanged("B", nil)
		h.runUntil(5 * time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.s.SetConnected(true)
		h.runUntil(6 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(5*time.Minute+3*time.Second, "B", "1 working"),
		)
	})
	t.Run("no restart at the 8-hour limit", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.s.SetConnected(false)
		h.runUntil(9 * time.Hour)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.s.SetConnected(true)
		h.runUntil(9*time.Hour + time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			endCall(9*time.Hour+3*time.Second, "1 working"),
			startCall(9*time.Hour+3*time.Second, "A", "1 working"),
		)
	})
	t.Run("a panel without active agents still ends", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.set("a1", "done")
		h.runUntil(2 * time.Minute)
		h.s.SetConnected(false)
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(time.Minute+3*time.Second, "1 done", true),
			endCall(11*time.Minute, "1 done"),
		)
	})
}

func (h *panelHarness) setChannelErr(err error) {
	h.sender.mu.Lock()
	h.sender.channelErr = err
	h.sender.mu.Unlock()
}

func (h *panelHarness) setChannelErrFor(channel string, err error) {
	h.sender.mu.Lock()
	if err == nil {
		delete(h.sender.channelErrs, channel)
	} else {
		h.sender.channelErrs[channel] = err
	}
	h.sender.mu.Unlock()
}

func (h *panelHarness) setAgent(a protocol.Agent) {
	if a.Agent == "" {
		a.Agent = "a1"
	}
	if a.Project == "" {
		a.Project = "rekku"
	}
	if a.Branch == "" {
		a.Branch = "feat"
	}
	h.s.HandleAgents([]protocol.Agent{a})
}

func TestPanelShowsOn(t *testing.T) {
	if (*PanelScheduler)(nil).ShowsOn("A") {
		t.Error("(*PanelScheduler)(nil).ShowsOn(\"A\") = true, want false")
	}
	h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
	h.sender.startErr["B"] = errors.New("network down")
	want := func(when string, a, b bool) {
		t.Helper()
		if gotA, gotB := h.s.ShowsOn("A"), h.s.ShowsOn("B"); gotA != a || gotB != b {
			t.Errorf("%s: shows on A = %v, on B = %v, want %v, %v", when, gotA, gotB, a, b)
		}
	}
	want("before the start", false, false)
	h.set("a1", "working")
	want("after the start, which failed on B", true, false)
	h.set("a1", "done")
	h.runUntil(time.Hour)
	want("after the end", false, false)
}

func TestPanelThatTheOwnerRemoved(t *testing.T) {
	const limit = 7*time.Hour + 50*time.Minute
	wantShown := func(t *testing.T, h *panelHarness, id string, want bool) {
		t.Helper()
		if got := h.s.ShowsOn(id); got != want {
			t.Errorf("shows on %s = %v, want %v", id, got, want)
		}
	}
	// start leaves a panel on A that the owner removed after a minute.
	start := func(t *testing.T, devices ...pair.Device) *panelHarness {
		h := newPanelHarness(t, panelRecord{}, devices...)
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.report("A", false)
		wantShown(t, h, "A", false)
		return h
	}

	t.Run("comes back with the next start", func(t *testing.T) {
		h := start(t, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.runUntil(2 * time.Minute)
		h.report("A", false)
		h.set("a1", "waiting")
		h.runUntil(limit - ms)
		h.wantStartsAndEnds(startCall(0, "A", "1 working"))
		wantShown(t, h, "A", false)
		h.runUntil(limit)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(limit, "1 needs you"),
			startCall(limit, "A", "1 needs you"),
		)
		wantShown(t, h, "A", true)
	})
	t.Run("the app sees it again", func(t *testing.T) {
		h := start(t, iphone("A"))
		h.report("A", true)
		wantShown(t, h, "A", true)
	})
	t.Run("an app that does not report changes nothing", func(t *testing.T) {
		h := start(t, iphone("A"))
		h.configure("A", "la-A", true)
		wantShown(t, h, "A", false)
	})
	t.Run("only on that device", func(t *testing.T) {
		h := start(t, iphone("A"), iphone("B"))
		wantShown(t, h, "B", true)
	})
	t.Run("also after a restart of the server", func(t *testing.T) {
		h := start(t, iphone("A"))
		again := newPanelHarness(t, h.stored, iphone("A"))
		again.set("a1", "working")
		again.runUntil(time.Minute)
		again.wantStartsAndEnds()
		wantShown(t, again, "A", false)
	})
	t.Run("the phone pairs again", func(t *testing.T) {
		h := start(t, iphone("A"))
		h.devices = append(h.devices, pair.Device{ID: "B", Name: "iPhone", LastSeen: testStart})
		h.configure("B", "la-A", true)
		wantShown(t, h, "B", false)
		h.report("B", true)
		wantShown(t, h, "B", true)
	})
	t.Run("the phone pairs again and reports at once", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.devices = []pair.Device{
			{ID: "A", LastSeen: testStart, LiveActivityEnabled: true},
			{ID: "B", LastSeen: testStart, LiveActivity: pair.PushToken{Token: "la-A"}, LiveActivityEnabled: true},
		}
		h.report("B", false)
		h.runUntil(time.Hour)
		h.wantStartsAndEnds(startCall(0, "A", "1 working"))
		wantShown(t, h, "B", false)
	})
	t.Run("a report from before the start does not count", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.report("A", false)
		h.sender.duringStart = func() { h.report("A", false) }
		h.set("a1", "working")
		wantShown(t, h, "A", true)
	})
	t.Run("a report without a panel of the server", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.report("A", true)
		wantShown(t, h, "A", false)
	})
	for what, inFlight := range map[string]func(*panelHarness, func()){
		"a start": func(h *panelHarness, during func()) {
			h.sender.duringStart = during
			h.set("a1", "working")
		},
		"an update": func(h *panelHarness, during func()) {
			h.set("a1", "working")
			h.sender.duringUpdate = during
			h.set("a1", "waiting")
		},
	} {
		t.Run("Live Activities turned off and on during "+what+" start it again", func(t *testing.T) {
			h := newPanelHarness(t, panelRecord{}, iphone("A"))
			inFlight(h, func() {
				h.configure("A", "la-A", false)
				wantShown(t, h, "A", false)
				h.configure("A", "la-A", true)
			})
			h.runUntil(time.Minute)
			starts := 0
			for _, c := range h.calls() {
				if c.kind == "start" {
					starts++
				}
			}
			if starts != 2 {
				t.Errorf("%d starts, want the first and one new one: %v", starts, h.calls())
			}
			h.wantStored("A")
			wantShown(t, h, "A", true)
		})
		t.Run("Live Activities turned off during "+what, func(t *testing.T) {
			h := newPanelHarness(t, panelRecord{}, iphone("A"))
			inFlight(h, func() { h.configure("A", "la-A", false) })
			h.runUntil(time.Hour)
			h.wantStartsAndEnds(startCall(0, "A", "1 working"))
			h.wantStored()
		})
	}
	t.Run("Live Activities turned off and on start it again", func(t *testing.T) {
		h := start(t, iphone("A"))
		// Both messages come before the scheduler evaluates.
		h.configure("A", "la-A", false)
		h.configure("A", "la-A", true)
		h.report("A", false)
		h.wantCalls(startCall(0, "A", "1 working"), startCall(time.Minute, "A", "1 working"))
		wantShown(t, h, "A", true)
	})
}

func TestPanelSendsNothingAfterClose(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, iphone("A"))
	h.set("a1", "working")
	h.runUntil(10 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(11 * time.Second)
	h.s.Close()
	h.runUntil(time.Hour)
	h.set("a1", "done")
	h.devices = append(h.devices, iphone("B"))
	h.s.LiveActivityConfigChanged("B", nil)
	h.runUntil(10 * time.Hour)
	h.wantCalls(startCall(0, "A", "1 working"))
	// The server does not end the panel when it stops.
	h.wantStored("A")
}

func TestPanelSlowUpdateKeepsOrder(t *testing.T) {
	// slowUpdates makes the next update wait until the returned func runs.
	slowUpdates := func(h *panelHarness) (entered chan struct{}, release func()) {
		block := make(chan struct{})
		entered = make(chan struct{}, 1)
		h.sender.mu.Lock()
		h.sender.block, h.sender.entered = block, entered
		h.sender.mu.Unlock()
		return entered, func() {
			h.sender.mu.Lock()
			h.sender.block = nil
			h.sender.mu.Unlock()
			close(block)
		}
	}

	t.Run("newer content comes during the update", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		h.set("a1", "waiting")
		entered, release := slowUpdates(h)
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.clock.advanceTo(testStart.Add(13 * time.Second))
		}()
		<-entered

		h.set("a2", "working")
		h.clock.advanceTo(testStart.Add(20 * time.Second))
		h.set("a2", "waiting")
		release()
		<-done

		h.runUntil(time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(20*time.Second, "2 need you", true),
		)
		if h.sender.overlap {
			t.Error("two panel pushes were on their way at the same time")
		}
	})
	t.Run("a device is removed during the update", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		h.set("a1", "waiting")
		entered, release := slowUpdates(h)
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.clock.advanceTo(testStart.Add(13 * time.Second))
		}()
		<-entered

		h.remove("A")
		release()
		<-done

		h.runUntil(time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			endCall(13*time.Second, "1 needs you"),
			startCall(13*time.Second, "B", "1 needs you"),
		)
		h.wantStored("B")
		if h.sender.overlap {
			t.Error("two panel pushes were on their way at the same time")
		}
	})
}

func TestPanelSchedulerWithAutomations(t *testing.T) {
	t.Run("starts, updates, and drops automation waiting count", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "idle")
		h.runUntil(10 * time.Second)
		h.wantCalls()

		h.s.HandleAutomations([]protocol.AutomationRun{
			{Automation: "auto-1", Run: "run-1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks},
		})
		h.runUntil(20 * time.Second)
		h.wantCalls(startCall(10*time.Second, "A", "1 needs you"))

		h.set("a1", "working")
		h.runUntil(30 * time.Second)
		h.wantCalls(
			startCall(10*time.Second, "A", "1 needs you"),
			updateCall(23*time.Second, "1 needs you · 1 working", true),
		)

		h.s.HandleAutomations([]protocol.AutomationRun{
			{Automation: "auto-1", Run: "run-1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFinding},
		})
		h.runUntil(90 * time.Second)
		h.wantCalls(
			startCall(10*time.Second, "A", "1 needs you"),
			updateCall(23*time.Second, "1 needs you · 1 working", true),
			updateCall(83*time.Second, "1 working", true),
		)
	})

	t.Run("automation-only panel ends after panelEndDelay", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "idle")
		h.s.HandleAutomations([]protocol.AutomationRun{
			{Automation: "auto-1", Run: "run-1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed},
		})
		h.runUntil(time.Minute)
		h.wantCalls(startCall(0, "A", "1 needs you"))

		h.s.HandleAutomations([]protocol.AutomationRun{
			{Automation: "auto-1", Run: "run-1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed, Seen: true},
		})
		h.runUntil(11*time.Minute - ms)
		h.wantCalls(
			startCall(0, "A", "1 needs you"),
			updateCall(time.Minute+3*time.Second, "No agents running", true),
		)
		h.runUntil(time.Hour)
		h.wantCalls(
			startCall(0, "A", "1 needs you"),
			updateCall(time.Minute+3*time.Second, "No agents running", true),
			endCall(11*time.Minute, "No agents running"),
		)
		h.wantStored()
	})

	for age, want := range map[time.Duration][]panelCall{
		time.Hour:     {updateCall(15*time.Minute+3*time.Second, "1 working", true)},
		8 * time.Hour: {endCall(15*time.Minute, "1 working"), startCall(15*time.Minute, "A", "1 working")},
	} {
		t.Run("after a restart, a panel of "+age.String()+" waits for the first agent list", func(t *testing.T) {
			h := newPanelHarness(t, runningRecord(testStart.Add(-age), "A"), iphone("A"))
			h.s.HandleAutomations(nil)
			h.runUntil(15 * time.Minute)
			h.wantCalls()

			h.set("a1", "working")
			h.runUntil(16 * time.Minute)
			h.wantCalls(want...)
			h.wantStored("A")
		})
	}
}

func (h *panelHarness) state(i int) protocol.PanelState {
	h.t.Helper()
	h.sender.mu.Lock()
	defer h.sender.mu.Unlock()
	return h.sender.states[i]
}

func TestPanelSchedulerAwake(t *testing.T) {
	t.Run("updates running panel urgently on awake change and clear", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		h.wantCalls(startCall(0, "A", "1 working"))

		until := testStart.Add(2 * time.Hour)
		h.s.HandleAwake(until.Unix())
		h.runUntil(20 * time.Second)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 working", true),
		)
		if got := h.state(1).AwakeUntil; got != until.Unix() {
			t.Errorf("AwakeUntil = %d, want %d", got, until.Unix())
		}

		h.s.HandleAwake(until.Unix())
		h.runUntil(30 * time.Second)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 working", true),
		)

		h.s.HandleAwake(0)
		h.runUntil(80 * time.Second)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 working", true),
			updateCall(73*time.Second, "1 working", true),
		)
		if got := h.state(2).AwakeUntil; got != 0 {
			t.Errorf("cleared AwakeUntil = %d, want 0", got)
		}
	})

	t.Run("awake before agents is included on panel start without starting early", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		until := testStart.Add(time.Hour)
		h.s.HandleAwake(until.Unix())
		h.runUntil(10 * time.Second)
		h.wantCalls()

		h.set("a1", "working")
		h.wantCalls(startCall(10*time.Second, "A", "1 working"))
		if got := h.state(0).AwakeUntil; got != until.Unix() {
			t.Errorf("start AwakeUntil = %d, want %d", got, until.Unix())
		}
	})
}

func TestPanelEnvironmentSwitchDropsOldRecord(t *testing.T) {
	h := newPanelHarness(t, panelRecord{}, sandboxIPhone("A"))
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.wantCalls(startCall(0, "A", "1 working").on("sandbox-1"))

	h.devices[0].LiveActivity.Sandbox = false
	h.s.LiveActivityConfigChanged("A", nil)
	h.flush()
	h.set("a1", "waiting")
	h.runUntil(2 * time.Minute)
	h.wantCalls(
		startCall(0, "A", "1 working").on("sandbox-1"),
		startCall(time.Minute, "A", "1 working"),
		updateCall(time.Minute+3*time.Second, "1 needs you", true),
	)
	h.wantStored("A")
	h.mu.Lock()
	env := h.stored.Running.Devices["A"]
	h.mu.Unlock()
	if env != "production" {
		t.Errorf("stored environment = %q, want production", env)
	}
}

func TestPanelSchedulerProgressDebounce(t *testing.T) {
	t.Run("progress-only changes debounce 60s and send priority 5", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(10 * time.Second)
		h.wantCalls(startCall(0, "A", "1 working"))

		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 20, Deleted: 3})
		h.runUntil(15 * time.Second)
		h.setAgent(protocol.Agent{
			Status: protocol.AgentWorking, Added: 45, Deleted: 10,
			Subagents: []protocol.Subagent{{Title: "helper"}},
		})
		h.runUntil(70*time.Second - ms)
		h.wantCalls(startCall(0, "A", "1 working"))

		h.runUntil(2 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(70*time.Second, "1 working", false),
		)
		row := h.state(1).Rows[0]
		if row.Added != 45 || row.Deleted != 10 || row.Subagents != 1 {
			t.Errorf("progress row = %+v, want Added=45 Deleted=10 Subagents=1", row)
		}
	})

	t.Run("structural change supersedes pending progress update with 3s priority 10", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(10 * time.Second)

		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 30})
		h.runUntil(12 * time.Second)

		h.setAgent(protocol.Agent{Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval})
		h.runUntil(30 * time.Second)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(15*time.Second, "1 needs you", true),
		)
		if got := h.state(1).Rows[0].Reason; got != protocol.ReasonApproval {
			t.Errorf("reason = %q, want approval", got)
		}
	})

	t.Run("progress revert within 60s sends nothing", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(10 * time.Second)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.runUntil(time.Minute)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(5 * time.Minute)
		h.wantCalls(startCall(0, "A", "1 working"))
	})

	t.Run("structural revert leaving only progress preserves original timestamp", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(10 * time.Second)
		h.setAgent(protocol.Agent{Branch: "feat-2", Status: protocol.AgentWorking, Added: 25})
		h.runUntil(11 * time.Second)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.runUntil(70*time.Second - ms)
		h.wantCalls(startCall(0, "A", "1 working"))
		h.runUntil(2 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(70*time.Second, "1 working", false),
		)
	})

	t.Run("failed priority 5 retry upgrades to priority 10 on structural change", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(time.Second)
		h.setChannelErr(&apnsError{Status: 500})
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.runUntil(65 * time.Second)
		h.wantCalls(startCall(0, "A", "1 working"), updateCall(61*time.Second, "1 working", false))

		h.setChannelErr(nil)
		h.setAgent(protocol.Agent{Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval})
		h.runUntil(3 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(61*time.Second, "1 working", false),
			updateCall(121*time.Second, "1 needs you", true),
		)
	})

	t.Run("pending progress debounce yields when heartbeat is due", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(panelHeartbeat - 5*time.Second)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.runUntil(panelHeartbeat + 30*time.Second)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(panelHeartbeat, "1 working", false),
		)
		if got := h.state(1).Rows[0].Added; got != 25 {
			t.Errorf("heartbeat Added = %d, want 25", got)
		}
	})

	t.Run("pending progress debounce sends urgent update immediately when panel is grey", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(time.Minute)
		h.clock.macSleep(20 * time.Minute)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.flush()
		h.runUntil(22 * time.Minute)
		h.wantCalls(
			startCall(0, "A", "1 working"),
			updateCall(21*time.Minute, "1 working", true),
		)
		if got := h.state(1).Rows[0].Added; got != 25 {
			t.Errorf("grey update Added = %d, want 25", got)
		}
	})
}

func TestPanelSchedulerBroadcastPacing(t *testing.T) {
	afterFirstBroadcast := func(t *testing.T) (*panelHarness, []panelCall) {
		t.Helper()
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		h.set("a2", "working")
		h.runUntil(20 * time.Second)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "2 working", true),
		}
		h.wantCalls(calls...)
		return h, calls
	}

	t.Run("first broadcast sends after 3s, next non-waiting waits 60s, quiet change sends after 3s", func(t *testing.T) {
		h, calls := afterFirstBroadcast(t)

		h.set("a2", "done")
		h.runUntil(73*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(73 * time.Second)
		calls = append(calls, updateCall(73*time.Second, "1 working · 1 done", true))
		h.wantCalls(calls...)

		h.runUntil(140 * time.Second)
		h.set("a1", "done")
		h.runUntil(150 * time.Second)
		calls = append(calls, updateCall(143*time.Second, "2 done", true))
		h.wantCalls(calls...)
	})

	t.Run("waiting changes bypass 60s pacing and batch within 3s", func(t *testing.T) {
		h, calls := afterFirstBroadcast(t)

		h.set("a1", "waiting")
		h.runUntil(21 * time.Second)
		h.set("a2", "waiting")
		h.runUntil(23*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(time.Minute)
		h.wantCalls(append(calls, updateCall(23*time.Second, "2 need you", true))...)
	})

	t.Run("waiting change supersedes pending routine update without duplicate", func(t *testing.T) {
		h, calls := afterFirstBroadcast(t)

		h.set("a2", "done")
		h.runUntil(25 * time.Second)
		h.set("a1", "waiting")
		h.runUntil(2 * time.Minute)
		h.wantCalls(append(calls, updateCall(28*time.Second, "1 needs you · 1 done", true))...)
	})

	t.Run("waiting change reverting to non-waiting structural change within 3s falls back to 60s pacing", func(t *testing.T) {
		h, calls := afterFirstBroadcast(t)

		h.set("a1", "waiting")
		h.runUntil(21 * time.Second)
		h.set("a1", "done")
		h.runUntil(73*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(80 * time.Second)
		h.wantCalls(append(calls, updateCall(73*time.Second, "1 working · 1 done", true))...)
	})

	t.Run("brief revert during 60s pacing does not bypass 3s debounce later", func(t *testing.T) {
		h, calls := afterFirstBroadcast(t)

		h.set("a2", "done")
		h.runUntil(25 * time.Second)
		h.set("a2", "working")
		h.runUntil(75 * time.Second)
		h.set("a2", "done")
		h.runUntil(78*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(80 * time.Second)
		h.wantCalls(append(calls, updateCall(78*time.Second, "1 working · 1 done", true))...)
	})

	t.Run("clean panelEnd paces a non-waiting update on a new panel started right after", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		h.set("a1", "done")
		h.runUntil(10*time.Minute + 15*time.Second)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 done", true),
			endCall(10*time.Minute+10*time.Second, "1 done"),
		}
		h.wantCalls(calls...)

		h.set("a1", "working")
		calls = append(calls, startCall(10*time.Minute+15*time.Second, "A", "1 working"))
		h.wantCalls(calls...)

		h.runUntil(10*time.Minute + 20*time.Second)
		h.set("a2", "working")
		h.runUntil(11*time.Minute + 10*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(11*time.Minute + 10*time.Second)
		h.wantCalls(append(calls, updateCall(11*time.Minute+10*time.Second, "2 working", true))...)
	})

	t.Run("heartbeat obeys routine floor after a recent broadcast on another channel", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), sandboxIPhone("S"))
		h.set("a1", "working")
		h.runUntil(9*time.Minute + 30*time.Second)
		h.remove("S")
		h.flush()
		h.runUntil(9*time.Minute + 40*time.Second)
		h.devices = append(h.devices, sandboxIPhone("S2"))
		h.s.LiveActivityConfigChanged("S2", nil)
		h.flush()
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(0, "S", "1 working").on("sandbox-1"),
			endCall(9*time.Minute+30*time.Second, "1 working").on("sandbox-1"),
			startCall(9*time.Minute+40*time.Second, "S2", "1 working").on("sandbox-1"),
		}
		h.runUntil(10*time.Minute + 30*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(10*time.Minute + 30*time.Second)
		h.wantCalls(append(calls,
			updateCall(10*time.Minute+30*time.Second, "1 working", false),
			updateCall(10*time.Minute+30*time.Second, "1 working", false).on("sandbox-1"),
		)...)
	})
}

func TestPanelSchedulerRateLimitBackoff(t *testing.T) {
	tooMany := &apnsError{Status: 429, Reason: "TooManyRequests"}
	startWorking := func(t *testing.T, devices ...pair.Device) *panelHarness {
		t.Helper()
		if len(devices) == 0 {
			devices = []pair.Device{iphone("A")}
		}
		h := newPanelHarness(t, panelRecord{}, devices...)
		h.set("a1", "working")
		h.runUntil(10 * time.Second)
		return h
	}

	t.Run("consecutive 429 errors back off 1m, 2m, 4m, 5m and reset after success", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErr(tooMany)
		h.set("a1", "waiting")

		h.runUntil(17*time.Minute + 13*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(1*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(3*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(7*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(12*time.Minute+13*time.Second, "1 needs you", true),
		}
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(19 * time.Minute)
		calls = append(calls, updateCall(17*time.Minute+13*time.Second, "1 needs you", true))
		h.wantCalls(calls...)

		h.setChannelErr(tooMany)
		h.set("a2", "waiting")
		h.runUntil(20*time.Minute + 3*time.Second - ms)
		calls = append(calls, updateCall(19*time.Minute+3*time.Second, "2 need you", true))
		h.wantCalls(calls...)
		h.setChannelErr(nil)
		h.runUntil(21 * time.Minute)
		calls = append(calls, updateCall(20*time.Minute+3*time.Second, "2 need you", true))
		h.wantCalls(calls...)
	})

	t.Run("RetryAfter honors server delay with 1m floor and 15m cap", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			status     int
			reason     string
			retryAfter time.Duration
			wantDelay  time.Duration
		}{
			{"429 10s uses 1m floor", 429, "TooManyRequests", 10 * time.Second, time.Minute},
			{"429 3m", 429, "TooManyRequests", 3 * time.Minute, 3 * time.Minute},
			{"429 30m caps at 15m", 429, "TooManyRequests", 30 * time.Minute, 15 * time.Minute},
			{"503 3m", 503, "ServiceUnavailable", 3 * time.Minute, 3 * time.Minute},
			{"503 30m caps at 15m", 503, "ServiceUnavailable", 30 * time.Minute, 15 * time.Minute},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := startWorking(t)
				h.setChannelErr(&apnsError{Status: tc.status, Reason: tc.reason, RetryAfter: tc.retryAfter})
				h.set("a1", "waiting")

				retryAt := 13*time.Second + tc.wantDelay
				h.runUntil(retryAt - ms)
				calls := []panelCall{
					startCall(0, "A", "1 working"),
					updateCall(13*time.Second, "1 needs you", true),
				}
				h.wantCalls(calls...)

				h.setChannelErr(nil)
				h.runUntil(retryAt + time.Second)
				h.wantCalls(append(calls, updateCall(retryAt, "1 needs you", true))...)
			})
		}
	})

	t.Run("non-429 errors retry after fixed 1m without backoff", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErr(&apnsError{Status: 500, Reason: "InternalServerError"})
		h.set("a1", "waiting")

		h.runUntil(3*time.Minute + 13*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(1*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(2*time.Minute+13*time.Second, "1 needs you", true),
		}
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(4 * time.Minute)
		h.wantCalls(append(calls, updateCall(3*time.Minute+13*time.Second, "1 needs you", true))...)
	})

	t.Run("waiting change during recovery cooldown waits 60s then next waiting change is fast", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErr(tooMany)
		h.set("a1", "waiting")
		h.runUntil(70 * time.Second)
		h.setChannelErr(nil)
		h.runUntil(73 * time.Second)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(73*time.Second, "1 needs you", true),
		}
		h.wantCalls(calls...)

		h.runUntil(80 * time.Second)
		h.set("a2", "waiting")
		h.runUntil(133*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(133 * time.Second)
		calls = append(calls, updateCall(133*time.Second, "2 need you", true))
		h.wantCalls(calls...)

		h.runUntil(140 * time.Second)
		h.set("a3", "waiting")
		h.runUntil(150 * time.Second)
		calls = append(calls, updateCall(143*time.Second, "3 need you", true))
		h.wantCalls(calls...)
	})

	t.Run("brief revert during 429 backoff does not bypass 3s debounce later", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErr(tooMany)
		h.set("a1", "waiting")
		h.runUntil(40 * time.Second)
		h.setChannelErr(nil)
		h.set("a1", "working")
		h.runUntil(75 * time.Second)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
		}
		h.wantCalls(calls...)

		h.set("a1", "waiting")
		h.runUntil(78*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(80 * time.Second)
		h.wantCalls(append(calls, updateCall(78*time.Second, "1 needs you", true))...)
	})

	t.Run("rate limit strikes expire after quiet period past retryUntil plus 1m", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErr(tooMany)
		h.set("a1", "waiting")
		h.runUntil(20 * time.Second)
		h.setChannelErr(nil)
		h.set("a1", "working")

		// retryUntil is 1m13s, so strikes expire at 2m13s; a healthy broadcast
		// after that imposes no 60s recovery cooldown on urgent waiting updates.
		h.runUntil(2*time.Minute + 20*time.Second)
		h.set("a2", "working")
		h.runUntil(2*time.Minute + 30*time.Second)
		h.set("a1", "waiting")
		h.runUntil(2*time.Minute + 40*time.Second)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(2*time.Minute+23*time.Second, "2 working", true),
			updateCall(2*time.Minute+33*time.Second, "1 needs you · 1 working", true),
		}
		h.wantCalls(calls...)

		// A later 429 whose change reverts also expires its strike after the
		// quiet period, so the next 429 starts at strike 1 (1m) rather than 2m.
		h.runUntil(3 * time.Minute)
		h.setChannelErr(tooMany)
		h.set("a2", "waiting")
		h.runUntil(3*time.Minute + 10*time.Second)
		h.set("a2", "working")
		calls = append(calls, updateCall(3*time.Minute+3*time.Second, "2 need you", true))
		h.wantCalls(calls...)

		h.runUntil(5*time.Minute + 10*time.Second)
		h.set("a2", "waiting")
		h.runUntil(6*time.Minute + 13*time.Second - ms)
		calls = append(calls, updateCall(5*time.Minute+13*time.Second, "2 need you", true))
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(6*time.Minute + 15*time.Second)
		h.wantCalls(append(calls, updateCall(6*time.Minute+13*time.Second, "2 need you", true))...)
	})

	t.Run("panelEnd 429 backs off and recovery cooldown persists across restart", func(t *testing.T) {
		h := startWorking(t)
		h.set("a1", "done")
		h.runUntil(2 * time.Minute)
		h.setChannelErr(tooMany)

		h.runUntil(13*time.Minute + 10*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 done", true),
			endCall(10*time.Minute+10*time.Second, "1 done"),
			endCall(11*time.Minute+10*time.Second, "1 done"),
		}
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(13*time.Minute + 15*time.Second)
		calls = append(calls, endCall(13*time.Minute+10*time.Second, "1 done"))
		h.wantCalls(calls...)

		h.set("a1", "working")
		calls = append(calls, startCall(13*time.Minute+15*time.Second, "A", "1 working"))
		h.wantCalls(calls...)

		h.runUntil(13*time.Minute + 20*time.Second)
		h.set("a1", "waiting")
		h.runUntil(14*time.Minute + 10*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(14*time.Minute + 10*time.Second)
		h.wantCalls(append(calls, updateCall(14*time.Minute+10*time.Second, "1 needs you", true))...)
	})

	t.Run("panelEnd deferred by active recovery cooldown", func(t *testing.T) {
		t.Run("final end", func(t *testing.T) {
			h := startWorking(t)
			h.set("a1", "done")
			h.runUntil(8*time.Minute + 50*time.Second)
			h.setChannelErr(tooMany)
			h.set("a2", "done")
			h.runUntil(9*time.Minute + 50*time.Second)
			h.setChannelErr(nil)
			h.runUntil(10*time.Minute + 53*time.Second - ms)
			calls := []panelCall{
				startCall(0, "A", "1 working"),
				updateCall(13*time.Second, "1 done", true),
				updateCall(8*time.Minute+53*time.Second, "2 done", true),
				updateCall(9*time.Minute+53*time.Second, "2 done", true),
			}
			h.wantCalls(calls...)
			h.wantStored("A")

			h.runUntil(11 * time.Minute)
			h.wantCalls(append(calls, endCall(10*time.Minute+53*time.Second, "2 done"))...)
			h.wantStored()
		})

		t.Run("removed-device end", func(t *testing.T) {
			h := startWorking(t, iphone("A"), iphone("B"))
			h.setChannelErr(tooMany)
			h.set("a1", "waiting")
			h.runUntil(70 * time.Second)
			h.setChannelErr(nil)
			h.runUntil(80 * time.Second)
			h.remove("A")
			h.flush()

			h.runUntil(2*time.Minute + 13*time.Second - ms)
			calls := []panelCall{
				startCall(0, "A", "1 working"),
				startCall(0, "B", "1 working"),
				updateCall(13*time.Second, "1 needs you", true),
				updateCall(73*time.Second, "1 needs you", true),
			}
			h.wantCalls(calls...)
			h.wantStored("A", "B")

			h.runUntil(2*time.Minute + 15*time.Second)
			h.wantCalls(append(calls,
				endCall(2*time.Minute+13*time.Second, "1 needs you"),
				startCall(2*time.Minute+13*time.Second, "B", "1 needs you"),
			)...)
			h.wantStored("B")
		})
	})

	t.Run("removed-device panelEnd 429 backs off before restarting remaining devices", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(time.Minute)
		h.setChannelErr(tooMany)
		h.remove("A")
		h.flush()

		h.runUntil(4*time.Minute - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			endCall(time.Minute, "1 working"),
			endCall(2*time.Minute, "1 working"),
		}
		h.wantCalls(calls...)
		h.wantStored("A", "B")

		h.setChannelErr(nil)
		h.runUntil(4*time.Minute + time.Second)
		h.wantCalls(append(calls,
			endCall(4*time.Minute, "1 working"),
			startCall(4*time.Minute, "B", "1 working"),
		)...)
		h.wantStored("B")
	})

	t.Run("progress-only change is held past 60s by active 429 RetryAfter", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 5})
		h.runUntil(10 * time.Second)
		h.setChannelErr(&apnsError{Status: 429, Reason: "TooManyRequests", RetryAfter: 3 * time.Minute})
		h.setAgent(protocol.Agent{Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval})
		h.runUntil(20 * time.Second)

		h.setChannelErr(nil)
		h.setAgent(protocol.Agent{Status: protocol.AgentWorking, Added: 25})
		h.runUntil(3*time.Minute + 13*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
		}
		h.wantCalls(calls...)

		h.runUntil(3*time.Minute + 15*time.Second)
		h.wantCalls(append(calls, updateCall(3*time.Minute+13*time.Second, "1 working", false))...)
		if got := h.state(2).Rows[0].Added; got != 25 {
			t.Errorf("progress Added = %d, want 25", got)
		}
	})

	t.Run("heartbeat 429 backs off and upgrades to urgent once panel turns grey", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(9 * time.Minute)
		h.setChannelErr(tooMany)

		h.runUntil(17*time.Minute - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(10*time.Minute, "1 working", false),
			updateCall(11*time.Minute, "1 working", false),
			updateCall(13*time.Minute, "1 working", false),
		}
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(18 * time.Minute)
		h.wantCalls(append(calls, updateCall(17*time.Minute, "1 working", true))...)
	})

	t.Run("active 429 and 503 RetryAfter survives panel off and on restart", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			status int
			reason string
		}{
			{"http 429", 429, "TooManyRequests"},
			{"http 503", 503, "ServiceUnavailable"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := startWorking(t)
				h.setChannelErr(&apnsError{Status: tc.status, Reason: tc.reason, RetryAfter: 3 * time.Minute})
				h.set("a1", "waiting")
				h.runUntil(20 * time.Second)

				h.setChannelErr(nil)
				h.configure("A", "la-A", false)
				h.flush()
				h.configure("A", "la-A", true)
				h.flush()
				calls := []panelCall{
					startCall(0, "A", "1 working"),
					updateCall(13*time.Second, "1 needs you", true),
					startCall(20*time.Second, "A", "1 needs you"),
				}
				h.wantCalls(calls...)

				h.runUntil(30 * time.Second)
				h.set("a2", "waiting")
				h.runUntil(3*time.Minute + 13*time.Second - ms)
				h.wantCalls(calls...)
				h.runUntil(3*time.Minute + 13*time.Second)
				h.wantCalls(append(calls, updateCall(3*time.Minute+13*time.Second, "2 need you", true))...)
			})
		}
	})

	t.Run("multi-channel partial 429 uses max RetryAfter and tracks strikes per environment", func(t *testing.T) {
		h := startWorking(t, iphone("A"), sandboxIPhone("S"))
		h.setChannelErrFor("production-1", tooMany)
		h.setChannelErrFor("sandbox-1", &apnsError{Status: 429, Reason: "TooManyRequests", RetryAfter: 3 * time.Minute})
		h.set("a1", "waiting")

		h.runUntil(3*time.Minute + 13*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(0, "S", "1 working").on("sandbox-1"),
			updateCall(13*time.Second, "1 needs you", true),
			updateCall(13*time.Second, "1 needs you", true).on("sandbox-1"),
		}
		h.wantCalls(calls...)

		h.setChannelErrFor("production-1", nil)
		h.setChannelErrFor("sandbox-1", tooMany)
		h.runUntil(5*time.Minute + 13*time.Second - ms)
		calls = append(calls,
			updateCall(3*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(3*time.Minute+13*time.Second, "1 needs you", true).on("sandbox-1"),
		)
		h.wantCalls(calls...)

		h.setChannelErrFor("sandbox-1", nil)
		h.runUntil(6 * time.Minute)
		calls = append(calls,
			updateCall(5*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(5*time.Minute+13*time.Second, "1 needs you", true).on("sandbox-1"),
		)
		h.wantCalls(calls...)
	})

	t.Run("multi-channel final panelEnd retries only the rate-limited channel", func(t *testing.T) {
		h := startWorking(t, iphone("A"), sandboxIPhone("S"))
		h.set("a1", "done")
		h.runUntil(2 * time.Minute)
		h.setChannelErrFor("sandbox-1", tooMany)

		h.runUntil(11*time.Minute + 10*time.Second - ms)
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			startCall(0, "S", "1 working").on("sandbox-1"),
			updateCall(13*time.Second, "1 done", true),
			updateCall(13*time.Second, "1 done", true).on("sandbox-1"),
			endCall(10*time.Minute+10*time.Second, "1 done"),
			endCall(10*time.Minute+10*time.Second, "1 done").on("sandbox-1"),
		}
		h.wantCalls(calls...)
		h.wantStored("S")

		h.setChannelErrFor("sandbox-1", nil)
		h.runUntil(12 * time.Minute)
		h.wantCalls(append(calls, endCall(11*time.Minute+10*time.Second, "1 done").on("sandbox-1"))...)
		h.wantStored()
		h.mu.Lock()
		running := h.stored.Running
		h.mu.Unlock()
		if running != nil {
			t.Errorf("stored.Running = %+v, want nil", running)
		}
	})

	t.Run("cross-environment new channel and end do not disturb another environment pace", func(t *testing.T) {
		h := startWorking(t)
		h.setChannelErrFor("production-1", &apnsError{Status: 429, Reason: "TooManyRequests", RetryAfter: 3 * time.Minute})
		h.set("a1", "waiting")
		h.runUntil(20 * time.Second)

		h.setChannelErrFor("production-1", nil)
		h.devices = append(h.devices, sandboxIPhone("S"))
		h.s.LiveActivityConfigChanged("S", nil)
		h.flush()
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "1 needs you", true),
			startCall(20*time.Second, "S", "1 needs you").on("sandbox-1"),
		}
		h.runUntil(3*time.Minute + 13*time.Second - ms)
		h.wantCalls(calls...)

		// At 3m13s production recovers and enters its 1m recovery cooldown
		// (3m13s..4m13s). Removing S at 3m20s ends sandbox-1 immediately
		// without clearing production's recovery cooldown.
		h.runUntil(3*time.Minute + 20*time.Second)
		calls = append(calls,
			updateCall(3*time.Minute+13*time.Second, "1 needs you", true),
			updateCall(3*time.Minute+13*time.Second, "1 needs you", true).on("sandbox-1"),
		)
		h.remove("S")
		h.flush()
		calls = append(calls, endCall(3*time.Minute+20*time.Second, "1 needs you").on("sandbox-1"))
		h.wantCalls(calls...)

		h.runUntil(3*time.Minute + 30*time.Second)
		h.set("a2", "waiting")
		h.runUntil(4*time.Minute + 13*time.Second - ms)
		h.wantCalls(calls...)
		h.runUntil(4*time.Minute + 13*time.Second)
		h.wantCalls(append(calls, updateCall(4*time.Minute+13*time.Second, "2 need you", true))...)
	})

	t.Run("sandbox 429 or 503 does not block production removed-device end or updates after sandbox turns off", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"http 429", &apnsError{Status: 429, Reason: "TooManyRequests", RetryAfter: 3 * time.Minute}},
			{"http 503", &apnsError{Status: 503, Reason: "ServiceUnavailable", RetryAfter: 3 * time.Minute}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := startWorking(t, iphone("A"), iphone("B"), sandboxIPhone("S"))
				h.setChannelErrFor("sandbox-1", tc.err)
				h.set("a1", "waiting")
				h.runUntil(20 * time.Second)
				calls := []panelCall{
					startCall(0, "A", "1 working"),
					startCall(0, "B", "1 working"),
					startCall(0, "S", "1 working").on("sandbox-1"),
					updateCall(13*time.Second, "1 needs you", true),
					updateCall(13*time.Second, "1 needs you", true).on("sandbox-1"),
				}
				h.wantCalls(calls...)

				h.remove("A")
				h.flush()
				calls = append(calls,
					endCall(20*time.Second, "1 needs you"),
					startCall(20*time.Second, "B", "1 needs you"),
				)
				h.wantCalls(calls...)

				h.runUntil(25 * time.Second)
				h.configure("S", "la-S", false)
				h.flush()
				calls = append(calls, updateCall(25*time.Second, "1 needs you", true))
				h.wantCalls(calls...)

				h.runUntil(30 * time.Second)
				h.set("a2", "waiting")
				h.runUntil(35 * time.Second)
				h.wantCalls(append(calls, updateCall(33*time.Second, "2 need you", true))...)
			})
		}
	})

	t.Run("lost channel replacement resets backoff and broadcast pacing", func(t *testing.T) {
		h := startWorking(t)
		// Complete one broadcast at 13s so lastBroadcastAt would pace routine
		// updates until 1m13s.
		h.set("a2", "working")
		h.runUntil(20 * time.Second)

		// Hit 429 at 23s so retryUntil (1m23s) and rateLimitStrikes (1) are
		// both active alongside lastBroadcastAt (13s).
		h.setChannelErr(tooMany)
		h.set("a1", "waiting")
		h.runUntil(30 * time.Second)

		// Replace production-1 via ChannelNotRegistered on a new device start
		// while both lastBroadcastAt and retryUntil are still in the future.
		h.setChannelErr(nil)
		h.sender.unknown["production-1"] = true
		h.devices = append(h.devices, iphone("B"))
		h.s.LiveActivityConfigChanged("B", nil)
		h.flush()
		h.remove("B")
		calls := []panelCall{
			startCall(0, "A", "1 working"),
			updateCall(13*time.Second, "2 working", true),
			updateCall(23*time.Second, "1 needs you · 1 working", true),
			startCall(30*time.Second, "B", "1 needs you · 1 working"),
			startCall(30*time.Second, "A", "1 needs you · 1 working").on("production-2"),
		}
		h.wantCalls(calls...)

		// Non-waiting change sends after 3s (38s < 1m13s and < 1m23s), proving
		// both lastBroadcastAt and active retryUntil were reset.
		h.runUntil(35 * time.Second)
		h.set("a2", "done")
		h.runUntil(40 * time.Second)
		calls = append(calls, updateCall(38*time.Second, "1 needs you · 1 done", true).on("production-2"))
		h.wantCalls(calls...)

		// Next 429 backs off 1m (strike 1), not 2m, proving strikes reset too.
		h.setChannelErr(tooMany)
		h.set("a2", "waiting")
		h.runUntil(1*time.Minute + 43*time.Second - ms)
		calls = append(calls, updateCall(43*time.Second, "2 need you", true).on("production-2"))
		h.wantCalls(calls...)

		h.setChannelErr(nil)
		h.runUntil(2 * time.Minute)
		h.wantCalls(append(calls, updateCall(1*time.Minute+43*time.Second, "2 need you", true).on("production-2"))...)
	})
}

func TestPanelDeviceInactivityAndClosed(t *testing.T) {
	t.Run("nil scheduler methods are safe", func(t *testing.T) {
		var s *PanelScheduler
		s.SetDeviceActive("A", true)
		s.DeviceClosed("A")
		s.DeviceDisconnected("A")
		s.DeviceActivityChanged("A")
	})

	t.Run("does not start when closed, zero LastSeen, or inactive 4h", func(t *testing.T) {
		closed := iphone("A")
		closed.AppClosed = true
		zero := iphone("B")
		zero.LastSeen = time.Time{}
		stale := iphone("C")
		stale.LastSeen = testStart.Add(-4 * time.Hour)

		h := newPanelHarness(t, panelRecord{}, closed, zero, stale)
		h.set("a1", "working")
		h.runUntil(time.Hour)
		h.wantCalls()
		h.wantStored()
	})

	t.Run("running panel ends automatically at LastSeen + 4h", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(4*time.Hour - ms)
		h.wantStartsAndEnds(startCall(0, "A", "1 working"))
		h.wantStored("A")

		h.runUntil(5 * time.Hour)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(4*time.Hour, "1 working"),
		)
		h.wantStored()
	})

	t.Run("running panel ends immediately on DeviceClosed", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)

		h.devices[0].AppClosed = true
		h.s.DeviceClosed("A")
		h.flush()
		h.wantCalls(
			startCall(0, "A", "1 working"),
			endCall(time.Minute, "1 working"),
		)
		h.wantStored()
	})

	t.Run("multi-device channel restarts on remaining active device on DeviceClosed", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"), iphone("B"))
		h.set("a1", "working")
		h.runUntil(time.Minute)

		h.devices[0].AppClosed = true
		h.s.DeviceClosed("A")
		h.flush()
		h.wantCalls(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			endCall(time.Minute, "1 working"),
			startCall(time.Minute, "B", "1 working"),
		)
		h.wantStored("B")
	})

	t.Run("multi-device channel restarts on fresher device when one hits 4h timeout", func(t *testing.T) {
		b := iphone("B")
		b.LastSeen = testStart.Add(2 * time.Hour)
		h := newPanelHarness(t, panelRecord{}, iphone("A"), b)
		h.set("a1", "working")
		h.runUntil(4*time.Hour + time.Minute)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			startCall(0, "B", "1 working"),
			endCall(4*time.Hour, "1 working"),
			startCall(4*time.Hour, "B", "1 working"),
		)
		h.wantStored("B")
	})

	t.Run("active-on-screen device stays alive past 4h and ends when backgrounded without fresh LastSeen", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.s.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.runUntil(5 * time.Hour)
		h.wantStartsAndEnds(startCall(0, "A", "1 working"))
		h.wantStored("A")

		h.s.DeviceDisconnected("A")
		h.flush()
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(5*time.Hour, "1 working"),
		)
		h.wantStored()
	})

	t.Run("reopening or lock-screen activity restarts panel while agents are active", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(time.Minute)

		h.devices[0].AppClosed = true
		h.s.DeviceClosed("A")
		h.flush()
		h.wantStored()

		h.runUntil(2 * time.Minute)
		h.devices[0].AppClosed = false
		h.devices[0].LastSeen = h.clock.Now()
		h.s.DeviceActivityChanged("A")
		h.flush()
		h.wantCalls(
			startCall(0, "A", "1 working"),
			endCall(time.Minute, "1 working"),
			startCall(2*time.Minute, "A", "1 working"),
		)
		h.wantStored("A")
	})

	t.Run("inactivity end retries cleanly after 429 without spinning", func(t *testing.T) {
		h := newPanelHarness(t, panelRecord{}, iphone("A"))
		h.set("a1", "working")
		h.runUntil(4*time.Hour - time.Minute)
		h.setChannelErr(&apnsError{Status: 429, Reason: "TooManyRequests"})
		h.runUntil(4*time.Hour + 30*time.Second)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(4*time.Hour, "1 working"),
		)
		h.wantStored("A")

		h.setChannelErr(nil)
		h.runUntil(4*time.Hour + 2*time.Minute)
		h.wantStartsAndEnds(
			startCall(0, "A", "1 working"),
			endCall(4*time.Hour, "1 working"),
			endCall(4*time.Hour+time.Minute, "1 working"),
		)
		h.wantStored()
	})
}
