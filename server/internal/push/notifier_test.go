package push

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

type sentPush struct {
	at     time.Duration // since testStart
	device string
	agent  string
	kind   string
	silent bool
}

type harness struct {
	t        *testing.T
	clock    *fakeClock
	n        *Notifier
	devices  []pair.Device
	statuses map[string]string
	requests map[string]string // agent -> its open approval

	away       bool
	awayChecks int
	// duringAway runs one time, inside the next away check.
	duringAway  func()
	panels      map[string]bool // device ID -> it shows the panel
	detailFn    func(context.Context, protocol.Agent) Detail
	detailCalls int

	mu     sync.Mutex
	sent   []sentPush
	notifs []Notification
	failed []sentPush // the tries that sendErr refused
	// sendErr has the error of each push to a device.
	sendErr map[string]error
	// duringSend runs one time, inside the next send.
	duringSend func()
}

func newHarness(t *testing.T, devices ...pair.Device) *harness {
	t.Helper()
	h := &harness{
		t:        t,
		clock:    &fakeClock{now: testStart},
		devices:  devices,
		statuses: map[string]string{},
		requests: map[string]string{},
		panels:   map[string]bool{},
		sendErr:  map[string]error{},
	}
	h.n = newNotifier(notifierDeps{
		now:       h.clock.Now,
		afterFunc: h.clock.AfterFunc,
		isAway: func(context.Context) bool {
			h.awayChecks++
			if f := h.duringAway; f != nil {
				h.duringAway = nil
				f()
			}
			return h.away
		},
		devices:    func() []pair.Device { return slices.Clone(h.devices) },
		showsPanel: func(id string) bool { return h.panels[id] },
		detail: func(ctx context.Context, a protocol.Agent) Detail {
			h.mu.Lock()
			h.detailCalls++
			fn := h.detailFn
			h.mu.Unlock()
			if fn != nil {
				return fn(ctx, a)
			}
			return Detail{}
		},
		send: func(_ context.Context, d pair.Device, notif Notification) error {
			kind := "waiting"
			if !strings.HasPrefix(notif.CollapseID, "rekku-auto-") &&
				(notif.Subtitle == "Done" || strings.HasPrefix(notif.Subtitle, "Done · ") || notif.Body == "Finished") {
				kind = "done"
			}
			if want := kind == "done"; notif.Passive != want {
				t.Errorf("%s push has Passive = %v, want %v", kind, notif.Passive, want)
			}
			push := sentPush{
				at:     h.clock.Now().Sub(testStart),
				device: d.ID,
				agent:  notif.Agent,
				kind:   kind,
				silent: notif.Silent,
			}
			h.mu.Lock()
			during, err := h.duringSend, h.sendErr[d.ID]
			h.duringSend = nil
			if err != nil {
				h.failed = append(h.failed, push)
			} else {
				h.sent = append(h.sent, push)
				h.notifs = append(h.notifs, notif)
			}
			h.mu.Unlock()
			if during != nil {
				during()
			}
			return err
		},
	})
	return h
}

// phone returns a paired device with a token that gets every push.
func phone(id string) pair.Device {
	return pair.Device{ID: id, APNs: pair.PushToken{Token: "token-" + id}, NotifyAlways: true, NotifyDone: true}
}

func atMacPhone(id string) pair.Device {
	d := phone(id)
	d.NotifyAlways = false
	return d
}

// set changes the status of the given agents ("a1", "waiting", ...) and sends
// the notifier a snapshot of all agents.
func (h *harness) set(agentStatus ...string) {
	h.t.Helper()
	if len(agentStatus)%2 != 0 {
		h.t.Fatal("set needs agent and status pairs")
	}
	for i := 0; i < len(agentStatus); i += 2 {
		h.statuses[agentStatus[i]] = agentStatus[i+1]
	}
	h.snapshot()
}

// ask makes the agent wait for the given approval, or for one without a known
// ID if request is empty.
func (h *harness) ask(agent, request string) {
	h.t.Helper()
	h.requests[agent] = request
	h.set(agent, "waiting")
}

// wantRequests checks the request that the buttons of each sent push answer.
func (h *harness) wantRequests(want ...string) {
	h.t.Helper()
	var got []string
	for _, n := range h.notifs {
		got = append(got, n.Request)
	}
	if !slices.Equal(got, want) {
		h.t.Fatalf("requests of the sent pushes = %q, want %q", got, want)
	}
}

func (h *harness) drop(id string) {
	delete(h.statuses, id)
	h.snapshot()
}

func (h *harness) snapshot() {
	var list []protocol.Agent
	for _, id := range slices.Sorted(maps.Keys(h.statuses)) {
		a := protocol.Agent{
			Agent:         id,
			Status:        protocol.AgentStatus(h.statuses[id]),
			Project:       "rekku",
			Branch:        "feature",
			OpenRequestID: h.requests[id],
		}
		if a.OpenRequestID != "" {
			a.Reason = protocol.ReasonApproval
		}
		list = append(list, a)
	}
	h.n.HandleAgents(list)
}

// runUntil advances the clock to at after testStart.
func (h *harness) runUntil(at time.Duration) {
	h.clock.advanceTo(testStart.Add(at))
}

// disconnect closes the last connection of the device, and waits until its held
// pushes are due.
func (h *harness) disconnect(device string) {
	h.n.DeviceDisconnected(device)
	h.clock.advanceTo(h.clock.Now().Add(reconnectWait))
}

// wantSent checks the pushes that APNs accepted, ordered by time, device, and
// agent, because several pushes can go out at the same time.
func (h *harness) wantSent(want ...sentPush) {
	h.t.Helper()
	h.wantPushes("sent", h.sent, want)
}

func (h *harness) wantFailed(want ...sentPush) {
	h.t.Helper()
	h.wantPushes("failed", h.failed, want)
}

func (h *harness) wantPushes(what string, pushes, want []sentPush) {
	h.t.Helper()
	got := slices.SortedStableFunc(slices.Values(pushes), func(a, b sentPush) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.device, b.device), cmp.Compare(a.agent, b.agent))
	})
	if !slices.Equal(got, want) {
		h.t.Fatalf("%s pushes:\n got: %+v\nwant: %+v", what, got, want)
	}
}

const ms = time.Millisecond

func TestSeedSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "waiting", "a2", "done")
	h.runUntil(10 * time.Minute)
	h.set("a1", "waiting", "a2", "done")
	h.runUntil(20 * time.Minute)
	h.wantSent()
}

func TestWaitingPushAfterDwell(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(5*time.Second - ms)
	h.wantSent()
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"})

	want := Notification{
		Title:      "rekku · feature",
		Body:       "Waiting for your input",
		Agent:      "a1",
		CollapseID: "rekku-a1",
		ThreadID:   "rekku",
	}
	if h.notifs[0] != want {
		t.Errorf("notification = %+v, want %+v", h.notifs[0], want)
	}
}

func TestSameStatusDoesNotStartDwellAgain(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	for i := range 5 {
		h.runUntil(time.Duration(i) * time.Second)
		h.set("a1", "waiting")
	}
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"})
}

func TestAgentGoneDuringDwellSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(2 * time.Second)
	h.drop("a1")
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestWaitingPushFromAnyOtherStatus(t *testing.T) {
	for _, from := range []string{"done", "idle"} {
		t.Run(from, func(t *testing.T) {
			h := newHarness(t, phone("A"))
			h.set("a1", from)
			h.set("a1", "waiting")
			h.runUntil(time.Minute)
			h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"})
		})
	}
}

func TestNewAgentSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a2", "waiting", "a3", "done")
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestArchivedAgentComesBackWithoutAPush(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.drop("a1")
	h.set("a1", "done")
	h.runUntil(time.Minute)
	h.drop("a1")
	h.set("a1", "waiting")
	h.runUntil(2 * time.Minute)
	h.wantSent()
}

func TestSnoozeSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	until := testStart.Unix() + 3600
	for _, a := range []protocol.Agent{
		{Status: "working"},
		{Status: "done"},
		{Status: "idle", Snoozed: true, SnoozedUntil: &until},
		{Status: "idle", Snoozed: true, Title: "New title"},
		// The snooze ended, and the reply is still not read.
		{Status: "done", Title: "New title"},
	} {
		a.Agent = "a1"
		h.n.HandleAgents([]protocol.Agent{a})
	}
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestDonePushOnlyAfterWorking(t *testing.T) {
	for _, from := range []string{"waiting", "idle"} {
		t.Run(from, func(t *testing.T) {
			h := newHarness(t, phone("A"))
			h.set("a1", from)
			h.set("a1", "done")
			h.runUntil(time.Minute)
			h.wantSent()
		})
	}
	// The pending push of the waiting status does not make a later done
	// status count as a change from working.
	for _, from := range []string{"done", "idle"} {
		t.Run(from+", waiting, done", func(t *testing.T) {
			h := newHarness(t, phone("A"))
			h.set("a1", from)
			h.set("a1", "waiting")
			h.set("a1", "done")
			h.runUntil(time.Minute)
			h.wantSent()
		})
	}
}

func TestDonePushNotToDeviceWithPanel(t *testing.T) {
	withPanel := phone("A")
	withPanel.LiveActivityEnabled = true
	// iOS removed the panel of B when the owner turned Live Activities off.
	turnedOff := phone("B")
	h := newHarness(t, withPanel, turnedOff, phone("C"))
	h.panels["A"], h.panels["B"] = true, true
	h.set("a1", "working")
	h.set("a1", "done")
	h.runUntil(time.Minute)
	calls := []sentPush{
		{at: 8 * time.Second, device: "B", agent: "a1", kind: "done", silent: true},
		{at: 8 * time.Second, device: "C", agent: "a1", kind: "done", silent: true},
	}
	h.wantSent(calls...)

	h.devices = []pair.Device{withPanel}
	h.set("a1", "waiting")
	h.runUntil(2 * time.Minute)
	h.wantSent(append(calls, sentPush{at: 65 * time.Second, device: "A", agent: "a1", kind: "waiting"})...)
}

var errNetwork = errors.New("network down")

func TestFailedPushIsTriedAgain(t *testing.T) {
	first := sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"}
	at := func(p sentPush, at time.Duration) sentPush {
		p.at = at
		return p
	}
	// start leaves a failed push at 5 s that waits for its next try at 35 s.
	start := func(t *testing.T, devices ...pair.Device) *harness {
		h := newHarness(t, devices...)
		h.sendErr["A"] = errNetwork
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		h.wantFailed(first)
		return h
	}

	t.Run("only on the device that failed", func(t *testing.T) {
		h := start(t, phone("A"), phone("B"))
		h.runUntil(40 * time.Second)
		h.sendErr["A"] = nil
		h.runUntil(10 * time.Minute)
		h.wantFailed(first, at(first, 35*time.Second))
		h.wantSent(
			sentPush{at: 5 * time.Second, device: "B", agent: "a1", kind: "waiting"},
			at(first, 65*time.Second),
		)
	})
	t.Run("not without an end", func(t *testing.T) {
		h := start(t, phone("A"))
		h.runUntil(24 * time.Hour)
		if len(h.failed) != maxPushTries {
			t.Errorf("tries = %d, want %d", len(h.failed), maxPushTries)
		}
	})
	t.Run("not for a new status", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.set("a1", "working")
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not after the owner acted", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.n.ResetAgent("a1", "")
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not after the agent is gone", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.drop("a1")
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not after Close", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.n.Close()
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not to a removed device", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.devices = nil
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("held back while the app is open", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.n.SetDeviceActive("A", true)
		h.runUntil(time.Minute)
		h.wantSent()
		h.disconnect("A")
		h.wantSent(at(first, 68*time.Second))
	})
	t.Run("not after the app showed the event", func(t *testing.T) {
		h := start(t, phone("A"))
		h.sendErr["A"] = nil
		h.n.SetDeviceActive("A", true)
		h.n.SetDeviceActive("A", false)
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not when the owner is at the Mac again", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.sendErr["A"] = errNetwork
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		h.away = false
		h.sendErr["A"] = nil
		h.runUntil(time.Hour)
		h.wantFailed(first)
		h.wantSent()
	})
	// startAway leaves a failed push that asks the Mac again before its next
	// try, and runs during inside that check.
	startAway := func(t *testing.T, during func(*harness)) *harness {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.sendErr["A"] = errNetwork
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		h.sendErr["A"] = nil
		h.duringAway = func() { during(h) }
		return h
	}
	t.Run("not when the owner acts during the away check", func(t *testing.T) {
		h := startAway(t, func(h *harness) { h.n.ResetAgent("a1", "") })
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("held back when the app opens during the away check", func(t *testing.T) {
		h := startAway(t, func(h *harness) { h.n.SetDeviceActive("A", true) })
		h.runUntil(time.Minute)
		h.wantSent()
		h.disconnect("A")
		h.wantSent(at(first, 68*time.Second))
	})
	t.Run("not when APNs refused it", func(t *testing.T) {
		for _, err := range []error{
			&apnsError{Status: 410, Reason: "Unregistered"},
			&apnsError{Status: 400, Reason: "BadDeviceToken"},
			&apnsError{Status: 403, Reason: "InvalidProviderToken"},
		} {
			h := newHarness(t, phone("A"))
			h.sendErr["A"] = err
			h.set("a1", "working")
			h.set("a1", "waiting")
			h.runUntil(time.Hour)
			h.wantFailed(first)
		}
	})
	t.Run("when APNs is too busy", func(t *testing.T) {
		for _, status := range []int{429, 500, 503} {
			h := newHarness(t, phone("A"))
			h.sendErr["A"] = &apnsError{Status: status}
			h.set("a1", "working")
			h.set("a1", "waiting")
			h.runUntil(10 * time.Second)
			h.sendErr["A"] = nil
			h.runUntil(time.Minute)
			h.wantSent(at(first, 35*time.Second))
		}
	})
}

func TestFailedPushStartsNoCooldown(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.sendErr["A"] = errNetwork
	h.set("a1", "working", "a2", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.sendErr["A"] = nil
	h.set("a1", "working", "a2", "waiting")
	h.runUntil(16 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(
		// The failed push made no sound, so this one does.
		sentPush{at: 15 * time.Second, device: "A", agent: "a2", kind: "waiting"},
		sentPush{at: 21 * time.Second, device: "A", agent: "a1", kind: "waiting", silent: true},
	)
}

func TestSlowSend(t *testing.T) {
	// flap makes the agent wait a second time while the first push is on its
	// way, and lets the dwell of the second one end before the send does.
	flap := func(h *harness) func() {
		return func() {
			h.set("a1", "working")
			h.set("a1", "waiting")
			h.runUntil(12 * time.Second)
		}
	}
	first := sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"}
	t.Run("accepted: the second push waits for the cooldown", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.duringSend = flap(h)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(12 * time.Second)
		h.wantSent(first)
		h.runUntil(10 * time.Minute)
		h.wantSent(first, sentPush{at: 72 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	})
	t.Run("failed: the second push goes out", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		h.duringSend = func() {
			flap(h)()
			h.sendErr["A"] = nil
		}
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Minute)
		h.wantFailed(first)
		h.wantSent(sentPush{at: 13 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	})
	t.Run("the owner acts: no cooldown", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.duringSend = func() { h.n.ResetAgent("a1", "") }
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Minute)
		h.wantSent(first, sentPush{at: 15 * time.Second, device: "A", agent: "a1", kind: "waiting", silent: true})
	})
}

func TestHeldPushStartsCooldown(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.SetDeviceActive("A", true)
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(30 * time.Second)
	h.disconnect("A")
	h.runUntil(40 * time.Second)
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Minute)
	h.wantSent(
		sentPush{at: 38 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 98 * time.Second, device: "A", agent: "a1", kind: "waiting"},
	)
}

// A device that does not answer must not hold up the others.
func TestDevicesGetAPushAtTheSameTime(t *testing.T) {
	h := newHarness(t, phone("A"), phone("B"))
	send := h.n.send
	var both sync.WaitGroup
	both.Add(2)
	h.n.send = func(ctx context.Context, d pair.Device, notif Notification) error {
		both.Done()
		both.Wait()
		return send(ctx, d, notif)
	}
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 5 * time.Second, device: "B", agent: "a1", kind: "waiting"},
	)
}

func TestFlickerSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(2 * time.Second)
	h.set("a1", "working")
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestWaitingToDoneDuringAwayCheck(t *testing.T) {
	h := newHarness(t, atMacPhone("A"))
	h.away = true
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.duringAway = func() { h.set("a1", "done") }

	h.runUntil(13*time.Second - ms)
	h.wantSent()
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 13 * time.Second, device: "A", agent: "a1", kind: "done", silent: true})
}

func TestWaitingWorkingWaitingDuringAwayCheckSendsOne(t *testing.T) {
	h := newHarness(t, atMacPhone("A"))
	h.away = true
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.duringAway = func() {
		h.set("a1", "working")
		h.set("a1", "waiting")
	}

	h.runUntil(5 * time.Minute)
	h.wantSent(sentPush{at: 10 * time.Second, device: "A", agent: "a1", kind: "waiting"})
}

func TestDoneNotHeldByWaitingCooldown(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.set("a1", "working")
	h.runUntil(60 * time.Second)
	h.set("a1", "done")
	h.runUntil(68*time.Second - ms)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	h.runUntil(10 * time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 68 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
	)
}

func TestWaitingCooldownHoldsSecondPush(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.set("a1", "working")
	h.runUntil(20 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(65*time.Second - ms)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	h.runUntil(10 * time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 65 * time.Second, device: "A", agent: "a1", kind: "waiting"},
	)
}

func TestCooldownStartsOnlyAfterASentPush(t *testing.T) {
	h := newHarness(t, atMacPhone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.wantSent()
	h.set("a1", "working")
	h.away = true
	h.runUntil(20 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 25 * time.Second, device: "A", agent: "a1", kind: "waiting"})
}

func TestResetAgentEndsCooldown(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.set("a1", "working")
	h.runUntil(20 * time.Second)
	h.set("a1", "done")
	h.runUntil(30 * time.Second)
	h.set("a1", "working")
	h.n.ResetAgent("a1", "")
	h.runUntil(40 * time.Second)
	h.set("a1", "waiting")
	h.runUntil(50 * time.Second)
	h.set("a1", "working")
	h.runUntil(60 * time.Second)
	h.set("a1", "done")
	h.runUntil(10 * time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 28 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
		sentPush{at: 45 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 68 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
	)
}

// askers give an agent, or the chat of an automation run, a new open request.
// Both must get the same pushes.
var askers = map[string]func(h *harness, request string){
	"agent": func(h *harness, request string) { h.ask("a1", request) },
	"automation": func(h *harness, request string) {
		h.n.HandleAutomations([]protocol.AutomationRun{{
			Automation: "auto-1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Bash: ls",
			Chat: &protocol.Agent{Agent: "a1", Status: "waiting", Reason: protocol.ReasonApproval, OpenRequestID: request},
		}})
	},
}

func TestNextRequestGetsItsOwnPush(t *testing.T) {
	a := sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"}
	at := func(at time.Duration, silent bool) sentPush {
		return sentPush{at: at, device: "A", agent: "a1", kind: "waiting", silent: silent}
	}
	for name, ask := range askers {
		// start leaves the agent with request 1:A since testStart.
		start := func(t *testing.T, d pair.Device) *harness {
			h := newHarness(t, d)
			h.set("a1", "working")
			h.n.HandleAutomations(nil)
			ask(h, "1:A")
			return h
		}
		t.Run(name, func(t *testing.T) {
			t.Run("the owner answered the first one", func(t *testing.T) {
				h := start(t, phone("A"))
				h.runUntil(10 * time.Second)
				h.n.ResetAgent("a1", "1:A")
				ask(h, "1:B")
				h.runUntil(time.Hour)
				h.wantSent(a, at(15*time.Second, true))
				h.wantRequests("1:A", "1:B")
			})
			t.Run("it comes before the answer to the first one returns", func(t *testing.T) {
				h := start(t, phone("A"))
				h.runUntil(10 * time.Second)
				ask(h, "1:B")
				h.runUntil(12 * time.Second)
				h.n.ResetAgent("a1", "1:A")
				h.runUntil(time.Hour)
				h.wantSent(a, at(15*time.Second, true))
				h.wantRequests("1:A", "1:B")
			})
			t.Run("the answer returns after the wait of the second one", func(t *testing.T) {
				h := start(t, phone("A"))
				h.runUntil(10 * time.Second)
				ask(h, "1:B")
				h.runUntil(18 * time.Second)
				h.n.ResetAgent("a1", "1:A")
				h.runUntil(time.Hour)
				h.wantSent(a, at(18*time.Second, true))
			})
			t.Run("without an answer from Rekku, after the cooldown", func(t *testing.T) {
				h := start(t, phone("A"))
				h.runUntil(10 * time.Second)
				ask(h, "1:B")
				h.runUntil(time.Hour)
				h.wantSent(a, at(65*time.Second, false))
				h.wantRequests("1:A", "1:B")
			})
			t.Run("the first one was on its way", func(t *testing.T) {
				h := newHarness(t, phone("A"))
				h.sendErr["A"] = errNetwork
				h.duringSend = func() {
					ask(h, "1:B")
					h.sendErr["A"] = nil
				}
				h.set("a1", "working")
				h.n.HandleAutomations(nil)
				ask(h, "1:A")
				h.runUntil(time.Hour)
				h.wantRequests("1:B")
			})

			// In each state, only the push for the second request goes out.
			for state, tt := range map[string]struct {
				hold, release func(*harness) // before the first push is due, and after 20 s
				device        pair.Device
				second        time.Duration // when the second request comes
			}{
				"settling": {device: phone("A"), second: 2 * time.Second},
				"held": {
					device:  phone("A"),
					hold:    func(h *harness) { h.n.SetDeviceActive("A", true) },
					release: func(h *harness) { h.disconnect("A") },
				},
				"missed": {
					device:  atMacPhone("A"),
					release: func(h *harness) { h.away = true },
				},
				"retried": {
					device:  phone("A"),
					hold:    func(h *harness) { h.sendErr["A"] = errNetwork },
					release: func(h *harness) { h.sendErr["A"] = nil },
				},
			} {
				t.Run("the first one is "+state, func(t *testing.T) {
					for _, answered := range []string{"before the second", "after the second", "never"} {
						t.Log("answered", answered)
						h := start(t, tt.device)
						if tt.hold != nil {
							tt.hold(h)
						}
						h.runUntil(cmp.Or(tt.second, 10*time.Second))
						if answered == "before the second" {
							h.n.ResetAgent("a1", "1:A")
						}
						ask(h, "1:B")
						if tt.second == 0 {
							h.runUntil(20 * time.Second)
						}
						if answered == "after the second" {
							h.n.ResetAgent("a1", "1:A")
						}
						if tt.release != nil {
							tt.release(h)
						}
						h.runUntil(time.Hour)
						h.wantRequests("1:B")
					}
				})
			}

			t.Run("one push when the ID of the request comes later", func(t *testing.T) {
				h := newHarness(t, phone("A"))
				h.set("a1", "working")
				h.n.HandleAutomations(nil)
				ask(h, "")
				h.runUntil(10 * time.Second)
				ask(h, "1:A")
				h.runUntil(2 * time.Minute)
				ask(h, "")
				ask(h, "1:A")
				h.runUntil(time.Hour)
				h.wantSent(a)
				ask(h, "")
				ask(h, "1:B")
				h.runUntil(2 * time.Hour)
				h.wantRequests("", "1:B")
			})
			t.Run("the owner answered a request without a known ID", func(t *testing.T) {
				h := newHarness(t, phone("A"))
				h.set("a1", "working")
				h.n.HandleAutomations(nil)
				ask(h, "")
				h.runUntil(10 * time.Second)
				h.n.ResetAgent("a1", "1:A")
				ask(h, "1:A") // a list from before the answer
				ask(h, "1:B")
				h.runUntil(time.Hour)
				h.wantSent(a, at(15*time.Second, true))
				h.wantRequests("", "1:B")
			})
		})
	}
}

// An answer cancels only the pushes that it makes old.
func TestAnswerKeepsADonePush(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.ask("a1", "1:A")
	h.runUntil(10 * time.Second)
	h.requests["a1"] = ""
	h.set("a1", "working")
	h.set("a1", "done")
	h.runUntil(12 * time.Second)
	h.n.ResetAgent("a1", "1:A")
	h.runUntil(time.Hour)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 18 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
	)
}

func TestResetAgentCancelsPendingPush(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(2 * time.Second)
	h.n.ResetAgent("a1", "")
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestActiveDeviceKeepsOtherDevicesQuiet(t *testing.T) {
	waiting := func(at time.Duration, device, agent string) sentPush {
		return sentPush{at: at, device: device, agent: agent, kind: "waiting"}
	}
	atMacOnly := atMacPhone("B")
	// start leaves a1 waiting since 5 s, while Rekku is active on A. The next
	// checks come at 35 s, 65 s, and so on.
	start := func(t *testing.T, b pair.Device) *harness {
		h := newHarness(t, phone("A"), b)
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working", "a2", "working")
		h.set("a1", "waiting")
		h.runUntil(40 * time.Second)
		h.wantSent()
		return h
	}

	t.Run("sent after the other device leaves the screen", func(t *testing.T) {
		h := start(t, phone("B"))
		h.n.SetDeviceActive("A", false)
		h.runUntil(time.Hour)
		h.wantSent(waiting(65*time.Second, "B", "a1"))
	})
	t.Run("sent after the other device disconnects", func(t *testing.T) {
		h := start(t, phone("B"))
		h.disconnect("A")
		h.runUntil(time.Hour)
		h.wantSent(waiting(48*time.Second, "A", "a1"), waiting(65*time.Second, "B", "a1"))
	})
	t.Run("sent after 5 minutes for each agent", func(t *testing.T) {
		h := start(t, phone("B"))
		h.runUntil(100 * time.Second)
		h.set("a2", "waiting")
		h.runUntil(305*time.Second - ms)
		h.wantSent()
		h.runUntil(time.Hour)
		h.wantSent(waiting(305*time.Second, "B", "a1"), waiting(425*time.Second, "B", "a2"))
	})
	t.Run("the 5 minutes start again when the owner goes from the Mac to the other device", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"), atMacOnly)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(4 * time.Minute)
		h.n.SetDeviceActive("A", true)
		h.away = true
		h.runUntil(9 * time.Minute)
		h.wantSent()
		h.runUntil(time.Hour)
		h.wantSent(waiting(545*time.Second, "B", "a1"))
	})
	for name, jump := range map[string]time.Duration{
		"the Mac sleeps":      time.Hour,
		"the clock goes back": -time.Hour,
	} {
		t.Run("sent after "+name, func(t *testing.T) {
			h := start(t, phone("B"))
			h.clock.macSleep(jump)
			h.runUntil(jump + time.Minute + 5*time.Second)
			h.wantSent(waiting(jump+65*time.Second, "B", "a1"))
		})
	}
	t.Run("not while the owner is at the Mac", func(t *testing.T) {
		h := start(t, atMacOnly)
		h.n.SetDeviceActive("A", false)
		h.runUntil(70 * time.Second)
		h.wantSent()
		h.away = true
		h.runUntil(time.Hour)
		h.wantSent(waiting(95*time.Second, "B", "a1"))
	})
	t.Run("held back when the device becomes active itself", func(t *testing.T) {
		h := start(t, phone("B"))
		h.n.SetDeviceActive("B", true)
		h.runUntil(10 * time.Minute)
		h.wantSent()
		h.disconnect("B")
		h.wantSent(waiting(10*time.Minute+8*time.Second, "B", "a1"))
	})
	t.Run("another device becomes active during the away check", func(t *testing.T) {
		h := newHarness(t, phone("A"), atMacOnly)
		h.away = true
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.duringAway = func() { h.n.SetDeviceActive("A", true) }
		h.runUntil(40 * time.Second)
		h.wantSent()
		h.n.SetDeviceActive("A", false)
		h.runUntil(time.Hour)
		h.wantSent(waiting(65*time.Second, "B", "a1"))
	})
	t.Run("another device becomes active during a later away check", func(t *testing.T) {
		h := start(t, atMacOnly)
		h.n.SetDeviceActive("A", false)
		h.away = true
		h.duringAway = func() { h.n.SetDeviceActive("A", true) }
		h.runUntil(365*time.Second - ms)
		h.wantSent()
		h.runUntil(time.Hour)
		h.wantSent(waiting(365*time.Second, "B", "a1"))
	})
	t.Run("not for a done push", func(t *testing.T) {
		h := newHarness(t, phone("A"), phone("B"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "done")
		h.runUntil(10 * time.Second)
		h.n.SetDeviceActive("A", false)
		h.runUntil(time.Hour)
		h.wantSent()
	})
	t.Run("not for a done push, during the away check", func(t *testing.T) {
		h := newHarness(t, phone("A"), atMacOnly)
		h.away = true
		h.set("a1", "working")
		h.set("a1", "done")
		h.duringAway = func() { h.n.SetDeviceActive("A", true) }
		h.runUntil(time.Hour)
		h.wantSent()
	})

	for name, stop := range map[string]func(*harness){
		"not for a new status":        func(h *harness) { h.set("a1", "working") },
		"not after the agent is gone": func(h *harness) { h.drop("a1") },
		"not after the owner acted":   func(h *harness) { h.n.ResetAgent("a1", "") },
		"not after the app showed the event": func(h *harness) {
			h.n.SetDeviceActive("B", true)
			h.n.SetDeviceActive("B", false)
		},
		"not to a removed device": func(h *harness) { h.devices = h.devices[:1] },
		"not after Close":         func(h *harness) { h.n.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t, phone("B"))
			stop(h)
			h.n.SetDeviceActive("A", false)
			h.runUntil(time.Hour)
			h.wantSent()
		})
	}
}

func TestDeviceLeftWhileActive(t *testing.T) {
	t.Run("agent still waiting", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(30 * time.Second)
		h.wantSent()

		h.disconnect("A")
		h.wantSent(sentPush{at: 38 * time.Second, device: "A", agent: "a1", kind: "waiting"})
		h.disconnect("A")
		h.wantSent(sentPush{at: 38 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	})
	t.Run("agent moved on", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(20 * time.Second)
		h.set("a1", "working")
		h.runUntil(30 * time.Second)
		h.disconnect("A")
		h.wantSent()
	})
	t.Run("agent gone", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(20 * time.Second)
		h.drop("a1")
		h.disconnect("A")
		h.wantSent()
	})
	t.Run("owner at the Mac", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(30 * time.Second)
		h.disconnect("A")
		h.wantSent()
		if h.awayChecks != 1 {
			t.Errorf("away checks = %d, want 1", h.awayChecks)
		}
	})
	t.Run("done stays silent", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "done")
		h.runUntil(30 * time.Second)
		h.disconnect("A")
		h.wantSent(sentPush{at: 38 * time.Second, device: "A", agent: "a1", kind: "done", silent: true})
	})
}

func TestShortDisconnectSendsNothing(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.SetDeviceActive("A", true)
	h.set("a1", "working", "a2", "working")
	h.set("a1", "waiting", "a2", "done")
	h.runUntil(time.Minute)
	for i := range 3 {
		h.n.DeviceDisconnected("A")
		h.runUntil(time.Duration(i+1)*time.Minute + reconnectWait - ms)
		h.n.SetDeviceActive("A", true)
		h.runUntil(time.Duration(i+2) * time.Minute)
	}
	h.wantSent()

	// The pushes are still held for a disconnect that lasts.
	h.disconnect("A")
	h.wantSent(
		sentPush{at: 4*time.Minute + reconnectWait, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 4*time.Minute + reconnectWait, device: "A", agent: "a2", kind: "done", silent: true},
	)
}

func TestDeviceInactiveForgetsHeldPushes(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.SetDeviceActive("A", true)
	h.set("a1", "working")
	h.set("a1", "waiting")
	h.runUntil(30 * time.Second)
	h.n.SetDeviceActive("A", false)
	// Active again, so that only the forgotten held push can stop a push at
	// the disconnect.
	h.n.SetDeviceActive("A", true)
	h.disconnect("A")
	h.wantSent()
}

func TestActiveChangesWhilePushIsPrepared(t *testing.T) {
	t.Run("device becomes inactive", func(t *testing.T) {
		h := newHarness(t, phone("A"), phone("B"))
		h.n.SetDeviceActive("A", true)
		// While A is active, no away check runs, so A leaves the screen while
		// the notifier reads the devices.
		devices := h.n.devices
		h.n.devices = func() []pair.Device {
			h.n.SetDeviceActive("A", false)
			return devices()
		}
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(30 * time.Second)
		// A held push for A would go out at this disconnect.
		h.n.SetDeviceActive("A", true)
		h.disconnect("A")
		h.runUntil(time.Hour)
		h.wantSent(sentPush{at: 35 * time.Second, device: "B", agent: "a1", kind: "waiting"})
	})
	t.Run("device becomes active", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.duringAway = func() { h.n.SetDeviceActive("A", true) }
		h.runUntil(30 * time.Second)
		h.wantSent()
		h.disconnect("A")
		h.wantSent(sentPush{at: 38 * time.Second, device: "A", agent: "a1", kind: "waiting"})
	})
}

func TestSendWhenAtMac(t *testing.T) {
	h := newHarness(t, atMacPhone("A"), phone("B"))
	h.set("a1", "working", "a2", "working")
	h.set("a1", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 5 * time.Second, device: "B", agent: "a1", kind: "waiting"})

	h.away = true
	h.set("a1", "working", "a2", "waiting")
	h.runUntil(2 * time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "B", agent: "a1", kind: "waiting"},
		sentPush{at: 65 * time.Second, device: "A", agent: "a2", kind: "waiting"},
		sentPush{at: 65 * time.Second, device: "B", agent: "a2", kind: "waiting"},
	)
	// One for each push, and one at 35 s, while a1 still waited.
	if h.awayChecks != 3 {
		t.Errorf("away checks = %d, want 3", h.awayChecks)
	}
}

func TestWaitingPushAfterTheOwnerLeavesTheMac(t *testing.T) {
	waiting := func(at time.Duration, device, agent string) sentPush {
		return sentPush{at: at, device: device, agent: agent, kind: "waiting"}
	}
	// start leaves a1 waiting since 5 s, while the owner uses the Mac. The
	// next checks come at 35 s, 65 s, and so on.
	start := func(t *testing.T, devices ...pair.Device) *harness {
		h := newHarness(t, devices...)
		h.set("a1", "working", "a2", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		return h
	}

	t.Run("one time, to each device that did not get it", func(t *testing.T) {
		h := start(t, atMacPhone("A"), phone("B"), atMacPhone("C"))
		h.runUntil(40 * time.Second)
		h.wantSent(waiting(5*time.Second, "B", "a1"))
		h.away = true
		h.runUntil(time.Hour)
		h.wantSent(
			waiting(5*time.Second, "B", "a1"),
			waiting(65*time.Second, "A", "a1"),
			waiting(65*time.Second, "C", "a1"),
		)
	})
	t.Run("one away check for all agents", func(t *testing.T) {
		h := start(t, atMacPhone("A"))
		h.set("a2", "waiting")
		h.runUntil(40 * time.Second)
		// The first push of each agent, and the check at 35 s.
		if h.awayChecks != 3 {
			t.Errorf("away checks = %d, want 3", h.awayChecks)
		}
		h.away = true
		h.runUntil(time.Hour)
		if h.awayChecks != 4 {
			t.Errorf("away checks = %d, want 4", h.awayChecks)
		}
		second := waiting(65*time.Second, "A", "a2")
		second.silent = true
		h.wantSent(waiting(65*time.Second, "A", "a1"), second)
	})
	t.Run("with the last reason", func(t *testing.T) {
		h := start(t, atMacPhone("A"))
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Status: "waiting", Reason: protocol.ReasonQuestion}})
		h.away = true
		h.runUntil(time.Minute)
		if len(h.notifs) != 1 || h.notifs[0].Body != "Has a question" {
			t.Errorf("notifications = %+v, want one with the new reason", h.notifs)
		}
	})
	t.Run("it starts the cooldown", func(t *testing.T) {
		h := start(t, atMacPhone("A"))
		h.away = true
		h.runUntil(40 * time.Second)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(time.Hour)
		h.wantSent(waiting(35*time.Second, "A", "a1"), waiting(95*time.Second, "A", "a1"))
	})
	t.Run("also a failed push that found the owner at the Mac", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.sendErr["A"] = errNetwork
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(10 * time.Second)
		h.away = false
		h.sendErr["A"] = nil
		h.runUntil(40 * time.Second)
		h.away = true
		h.runUntil(time.Hour)
		h.wantSent(waiting(65*time.Second, "A", "a1"))
	})
	t.Run("also a held push that found the owner at the Mac", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(30 * time.Second)
		h.disconnect("A")
		h.away = true
		h.runUntil(time.Hour)
		h.wantSent(waiting(68*time.Second, "A", "a1"))
	})
	t.Run("held back while the app is open", func(t *testing.T) {
		h := start(t, atMacPhone("A"))
		h.n.SetDeviceActive("A", true)
		h.away = true
		h.runUntil(time.Minute)
		h.wantSent()
		h.disconnect("A")
		h.wantSent(waiting(68*time.Second, "A", "a1"))
	})
	t.Run("the app opens during the check", func(t *testing.T) {
		h := start(t, atMacPhone("A"))
		h.away = true
		h.duringAway = func() { h.n.SetDeviceActive("A", true) }
		h.runUntil(time.Minute)
		h.wantSent()
		h.disconnect("A")
		h.wantSent(waiting(68*time.Second, "A", "a1"))
	})

	for name, stop := range map[string]func(*harness){
		"not for a new status":        func(h *harness) { h.set("a1", "working") },
		"not after the agent is gone": func(h *harness) { h.drop("a1") },
		"not after the owner acted":   func(h *harness) { h.n.ResetAgent("a1", "") },
		"not after the app showed the event": func(h *harness) {
			h.n.SetDeviceActive("A", true)
			h.n.SetDeviceActive("A", false)
		},
		"not to a removed device": func(h *harness) { h.devices = nil },
		"not after Close":         func(h *harness) { h.n.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t, atMacPhone("A"))
			stop(h)
			h.away = true
			h.runUntil(time.Hour)
			h.wantSent()
			if h.awayChecks != 1 {
				t.Errorf("away checks = %d, want only the first", h.awayChecks)
			}
		})
		if name == "not to a removed device" {
			continue // the check reads the devices before it asks the Mac
		}
		t.Run(name+", during the check", func(t *testing.T) {
			h := start(t, atMacPhone("A"))
			h.away = true
			h.duringAway = func() { stop(h) }
			h.runUntil(time.Hour)
			h.wantSent()
		})
	}
	t.Run("not for a done push", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.set("a1", "working")
		h.set("a1", "done")
		h.runUntil(10 * time.Second)
		h.away = true
		h.runUntil(time.Hour)
		h.wantSent()
	})
}

func TestDoneCooldownHoldsSecondPush(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working")
	h.set("a1", "done")
	h.runUntil(10 * time.Second)
	h.set("a1", "working")
	h.runUntil(20 * time.Second)
	h.set("a1", "done")
	h.runUntil(time.Hour)
	h.wantSent(
		sentPush{at: 8 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
		sentPush{at: 188 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
	)
}

func TestCooldownsWhenTheClockJumps(t *testing.T) {
	for name, jump := range map[string]time.Duration{
		"the Mac sleeps":      time.Hour,
		"the clock goes back": -time.Hour,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, phone("A"))
			h.set("a1", "working")
			h.set("a1", "waiting")
			h.runUntil(10 * time.Second)
			h.set("a1", "working")
			h.clock.macSleep(jump)
			h.set("a1", "waiting")
			h.runUntil(jump + time.Minute)
			want := []sentPush{
				{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
				{at: jump + 15*time.Second, device: "A", agent: "a1", kind: "waiting"},
			}
			slices.SortFunc(want, func(a, b sentPush) int { return cmp.Compare(a.at, b.at) })
			h.wantSent(want...)
		})
	}
}

func TestAwayCheckRunsOnlyWhenNeeded(t *testing.T) {
	t.Run("two devices need it", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"), atMacPhone("B"))
		h.away = true
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(time.Minute)
		if h.awayChecks != 1 {
			t.Errorf("away checks = %d, want 1", h.awayChecks)
		}
		if len(h.sent) != 2 {
			t.Errorf("sent %d pushes, want 2", len(h.sent))
		}
	})
	t.Run("no device needs it", func(t *testing.T) {
		h := newHarness(t, phone("A"), atMacPhone("B"))
		h.n.SetDeviceActive("B", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(time.Minute)
		if h.awayChecks != 0 {
			t.Errorf("away checks = %d, want 0", h.awayChecks)
		}
	})
	t.Run("all pushes wait for another device", func(t *testing.T) {
		h := newHarness(t, phone("A"), atMacPhone("B"))
		h.away = true
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(305*time.Second - ms)
		if h.awayChecks != 0 {
			t.Errorf("away checks = %d, want 0", h.awayChecks)
		}
		h.runUntil(time.Hour)
		if h.awayChecks != 1 {
			t.Errorf("away checks = %d, want 1", h.awayChecks)
		}
	})
}

func TestDonePushIsSilent(t *testing.T) {
	noDone := phone("B")
	noDone.NotifyDone = false
	h := newHarness(t, phone("A"), noDone)
	h.set("a1", "working", "a2", "working")
	h.set("a1", "done")
	h.runUntil(10 * time.Second)
	h.set("a2", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(
		sentPush{at: 8 * time.Second, device: "A", agent: "a1", kind: "done", silent: true},
		sentPush{at: 15 * time.Second, device: "A", agent: "a2", kind: "waiting"},
		sentPush{at: 15 * time.Second, device: "B", agent: "a2", kind: "waiting"},
	)
}

func TestSoundCooldownPerToken(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("a1", "working", "a2", "working", "a3", "working")
	h.set("a1", "waiting")
	h.runUntil(10 * time.Second)
	h.set("a2", "waiting")
	h.runUntil(40 * time.Second)
	h.set("a3", "waiting")
	h.runUntil(time.Minute)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "a1", kind: "waiting"},
		sentPush{at: 15 * time.Second, device: "A", agent: "a2", kind: "waiting", silent: true},
		sentPush{at: 45 * time.Second, device: "A", agent: "a3", kind: "waiting"},
	)
}

func TestNoSendsAfterClose(t *testing.T) {
	t.Run("pending push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.n.Close()
		h.runUntil(time.Minute)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(2 * time.Minute)
		h.wantSent()
	})
	t.Run("during the away check", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.duringAway = h.n.Close
		h.runUntil(time.Minute)
		h.wantSent()
	})
	t.Run("held push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.set("a1", "working")
		h.set("a1", "waiting")
		h.runUntil(time.Minute)
		h.n.Close()
		h.disconnect("A")
		h.wantSent()
	})
}

func TestDetailFetchedOnlyWhenPushGoesOut(t *testing.T) {
	t.Run("not fetched while owner at Mac, fetched when owner leaves", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			return Detail{RequestDetail: "Bash: go test ./..."}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval}})
		h.runUntil(20 * time.Second)
		if h.detailCalls != 0 {
			t.Fatalf("detailCalls while at Mac = %d, want 0", h.detailCalls)
		}

		h.away = true
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after leaving Mac = %d, want 1", h.detailCalls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Subtitle != "Needs approval" || h.notifs[0].Body != "Bash: go test ./..." {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("not fetched while app active, fetched on disconnect", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			return Detail{ReplyPreview: "All green."}
		}
		h.n.SetDeviceActive("A", true)
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentDone}})
		h.runUntil(20 * time.Second)
		if h.detailCalls != 0 {
			t.Fatalf("detailCalls while active = %d, want 0", h.detailCalls)
		}

		h.disconnect("A")
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after disconnect = %d, want 1", h.detailCalls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Subtitle != "Done" || h.notifs[0].Body != "All green." {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("retry reuses fetched detail without calling detail again", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			return Detail{ErrorMessage: "API Error: 529 — Overloaded"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed}})
		h.runUntil(10 * time.Second)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after first try = %d, want 1", h.detailCalls)
		}

		h.sendErr["A"] = nil
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after retry = %d, want 1", h.detailCalls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Subtitle != "Turn failed" || h.notifs[0].Body != "API Error: 529 — Overloaded" {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("stale detail discarded when OpenRequestID changes during fetchDetail", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			h.n.HandleAgents([]protocol.Agent{{
				Agent: "a1", Project: "rekku", Branch: "feat",
				Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
				OpenRequestID: "2:req-new", OpenRequest: "Bash: new command",
			}})
			return Detail{RequestDetail: "Bash: old command"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			OpenRequestID: "1:req-old",
		}})
		h.runUntil(time.Minute)
		if len(h.notifs) != 1 || h.notifs[0].Body != "Bash: new command" {
			t.Errorf("notif = %+v, want fresh request without stale detail", h.notifs)
		}
	})

	t.Run("stale detail discarded when Reason changes during fire fetch", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			h.n.HandleAgents([]protocol.Agent{{
				Agent: "a1", Project: "rekku", Branch: "feat",
				Status: protocol.AgentWaiting, Reason: protocol.ReasonQuestion,
				OpenRequestID: "1:req-1", OpenRequest: "Which branch?",
			}})
			return Detail{RequestDetail: "Bash: old command"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			OpenRequestID: "1:req-1",
		}})
		h.runUntil(time.Minute)
		if len(h.notifs) != 1 || h.notifs[0].Subtitle != "Question" || h.notifs[0].Body != "Which branch?" {
			t.Errorf("notif = %+v, want Question with fresh openRequest", h.notifs)
		}
	})

	t.Run("empty detail on live-fetch reason retries instead of caching", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		calls := 0
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			calls++
			if calls == 1 {
				return Detail{}
			}
			return Detail{RequestDetail: "Bash: recovered"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
		}})
		h.runUntil(10 * time.Second)
		if calls != 1 {
			t.Fatalf("calls after first try = %d, want 1", calls)
		}
		h.sendErr["A"] = nil
		h.runUntil(time.Minute)
		if calls != 2 {
			t.Fatalf("calls after retry = %d, want 2", calls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Body != "Bash: recovered" {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("empty detail on non-live-fetch reason caches and does not re-fetch on retry", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			return Detail{}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed,
		}})
		h.runUntil(10 * time.Second)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after first try = %d, want 1", h.detailCalls)
		}
		h.sendErr["A"] = nil
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after retry = %d, want 1", h.detailCalls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Body != "The last turn failed" {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("fire preserves fetched detail on held push", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.away = true
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			h.n.SetDeviceActive("A", true)
			return Detail{RequestDetail: "Bash: fetched-before-hold"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
		}})
		h.runUntil(20 * time.Second)
		h.wantSent()
		h.disconnect("A")
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls = %d, want 1 (should reuse detail from hold)", h.detailCalls)
		}
		if len(h.notifs) != 1 || h.notifs[0].Body != "Bash: fetched-before-hold" {
			t.Errorf("notif = %+v", h.notifs)
		}
	})

	t.Run("HandleAgents preserves cached detail on missed push when request unchanged", func(t *testing.T) {
		h := newHarness(t, phone("A"), atMacPhone("B"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			return Detail{RequestDetail: "Bash: cached-detail"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
		}})
		h.runUntil(10 * time.Second)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after first push = %d, want 1", h.detailCalls)
		}
		// Another snapshot with the same Status/Reason/OpenRequestID must keep cached detail.
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat", Title: "Updated title",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
		}})
		h.away = true
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls after checkMissed = %d, want 1", h.detailCalls)
		}
		if len(h.notifs) != 2 || h.notifs[1].Body != "Bash: cached-detail" || h.notifs[1].Subtitle != "Needs approval · Updated title" {
			t.Errorf("notifs = %+v", h.notifs)
		}
	})

	t.Run("checkMissed fetches details concurrently", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		var both sync.WaitGroup
		both.Add(2)
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			both.Done()
			both.Wait()
			return Detail{RequestDetail: "Bash: " + ag.Agent}
		}
		h.n.HandleAgents([]protocol.Agent{
			{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking},
			{Agent: "a2", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking},
		})
		h.n.HandleAgents([]protocol.Agent{
			{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:r1"},
			{Agent: "a2", Project: "rekku", Branch: "feat", Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:r2"},
		})
		h.runUntil(10 * time.Second)
		h.away = true
		h.runUntil(time.Minute)
		if len(h.notifs) != 2 {
			t.Fatalf("got %d notifs, want 2", len(h.notifs))
		}
	})

	t.Run("Close during checkMissed sends nothing and leaves missedTimer nil", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			h.n.Close()
			return Detail{RequestDetail: "Bash: after-close"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:r1",
		}})
		h.runUntil(10 * time.Second)
		h.away = true
		h.runUntil(time.Minute)
		if h.detailCalls != 1 {
			t.Fatalf("detailCalls = %d, want 1", h.detailCalls)
		}
		h.wantSent()
		h.n.mu.Lock()
		timer := h.n.missedTimer
		h.n.mu.Unlock()
		if timer != nil {
			t.Errorf("missedTimer should be nil after Close")
		}
	})

	t.Run("checkMissed discards stale detail when OpenRequestID changes mid-fetch", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			if ag.OpenRequestID != "1:r-old" {
				return Detail{}
			}
			h.n.HandleAgents([]protocol.Agent{{
				Agent: "a1", Project: "rekku", Branch: "feat",
				Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
				OpenRequestID: "2:r-new", OpenRequest: "Bash: fresh",
			}})
			return Detail{RequestDetail: "Bash: stale"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:r-old",
		}})
		h.runUntil(10 * time.Second)
		h.away = true
		h.runUntil(time.Minute)
		if len(h.notifs) != 1 || h.notifs[0].Body != "Bash: fresh" {
			t.Errorf("notifs = %+v, want fresh openRequest without stale detail", h.notifs)
		}
	})

	t.Run("checkMissed discards stale detail when Reason changes mid-fetch", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.detailFn = func(_ context.Context, ag protocol.Agent) Detail {
			h.n.HandleAgents([]protocol.Agent{{
				Agent: "a1", Project: "rekku", Branch: "feat",
				Status: protocol.AgentWaiting, Reason: protocol.ReasonQuestion,
				OpenRequestID: "1:r-1", OpenRequest: "Continue?",
			}})
			return Detail{RequestDetail: "Bash: stale"}
		}
		h.n.HandleAgents([]protocol.Agent{{Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}})
		h.n.HandleAgents([]protocol.Agent{{
			Agent: "a1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, OpenRequestID: "1:r-1",
		}})
		h.runUntil(10 * time.Second)
		h.away = true
		h.runUntil(time.Minute)
		if len(h.notifs) != 1 || h.notifs[0].Subtitle != "Question" || h.notifs[0].Body != "Continue?" {
			t.Errorf("notifs = %+v, want Question with Continue?", h.notifs)
		}
	})
}

func TestHandleAutomationsPushes(t *testing.T) {
	d := phone("A")
	d.LiveActivityEnabled = true
	h := newHarness(t, d)
	h.panels["A"] = true

	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a0", Run: "r0", Name: "Existing", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Old failure"},
	})
	h.runUntil(time.Minute)
	h.wantSent()

	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a0", Run: "r0", Name: "Existing", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Old failure"},
		{Automation: "a1", Run: "r1", Name: "Security scan", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found 2 CVEs"},
		{Automation: "a2", Run: "r2", Name: "Nightly check", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow git push", Chat: &protocol.Agent{Agent: "chat-2", Reason: protocol.ReasonApproval}},
		{Automation: "a3", Run: "r3", Name: "Already seen", Project: "rekku", Kind: protocol.AutomationChanges, Summary: "Left 1 file", Seen: true},
		{Automation: "a4", Run: "r4", Name: "Busy", Project: "rekku", Kind: protocol.AutomationWorking, Summary: "Working"},
	})
	h.set("agent-1", "idle")
	h.runUntil(2 * time.Minute)

	h.wantSent(
		sentPush{at: time.Minute + 5*time.Second, device: "A", agent: "", kind: "waiting"},
		sentPush{at: time.Minute + 5*time.Second, device: "A", agent: "chat-2", kind: "waiting", silent: true},
	)
	var foundFinding, foundAsks bool
	for _, n := range h.notifs {
		switch n.CollapseID {
		case "rekku-auto-r1":
			foundFinding = true
			if n.Title != "rekku · Security scan" || n.Subtitle != "Automation finding" || n.Body != "Found 2 CVEs" || n.Agent != "" || n.ThreadID != "rekku" || n.Passive {
				t.Errorf("finding notif = %+v", n)
			}
		case "rekku-auto-r2":
			foundAsks = true
			if n.Title != "rekku · Nightly check" || n.Subtitle != "Needs approval" || n.Body != "Allow git push" || n.Agent != "chat-2" || n.ThreadID != "rekku" || n.Passive {
				t.Errorf("asks notif = %+v", n)
			}
		}
	}
	if !foundFinding || !foundAsks {
		t.Fatalf("missing notifications: %+v", h.notifs)
	}
	if h.detailCalls != 0 {
		t.Errorf("detailCalls for automations = %d, want 0", h.detailCalls)
	}
}

func TestHandleAutomationsCancelledWhenSeenDuringDwell(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.HandleAutomations(nil)
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Check", Project: "rekku", Kind: protocol.AutomationChanges, Summary: "Left 2 files"},
	})
	h.runUntil(2 * time.Second)
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Check", Project: "rekku", Kind: protocol.AutomationChanges, Summary: "Left 2 files", Seen: true},
	})
	h.runUntil(time.Minute)
	h.wantSent()
}

func TestHandleAutomationsMissedWhileAtMac(t *testing.T) {
	t.Run("sent by checkMissed when owner leaves", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(20 * time.Second)
		h.wantSent()

		h.away = true
		h.runUntil(time.Minute)
		h.wantSent(sentPush{at: 35 * time.Second, device: "A", agent: "", kind: "waiting"})
	})

	t.Run("cancelled when seen before checkMissed", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(20 * time.Second)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue", Seen: true},
		})
		h.away = true
		h.runUntil(time.Minute)
		h.wantSent()
	})
}

func TestHandleAutomationsHeldWhileActive(t *testing.T) {
	t.Run("sent on DeviceDisconnected", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Failed"},
		})
		h.runUntil(20 * time.Second)
		h.wantSent()

		h.disconnect("A")
		h.runUntil(time.Minute)
		h.wantSent(sentPush{at: 28 * time.Second, device: "A", agent: "", kind: "waiting"})
	})

	t.Run("cancelled when seen while active", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Failed"},
		})
		h.runUntil(20 * time.Second)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Failed", Seen: true},
		})
		h.disconnect("A")
		h.runUntil(time.Minute)
		h.wantSent()
	})
}

func TestHandleAutomationsOutgoingRetryCancelledWhenSeen(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.sendErr["A"] = errors.New("network down")
	h.n.HandleAutomations(nil)
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationChanges, Summary: "Left 1 file"},
	})
	h.runUntil(10 * time.Second)
	h.wantSent()

	h.sendErr["A"] = nil
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationChanges, Summary: "Left 1 file", Seen: true},
	})
	h.runUntil(2 * time.Minute)
	h.wantSent()
}

func TestResetAgentCancelsAutomationChatPush(t *testing.T) {
	t.Run("pending push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
		})
		h.runUntil(2 * time.Second)
		h.n.ResetAgent("chat-1", "")
		h.runUntil(time.Minute)
		h.wantSent()
	})

	t.Run("missed push", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
		})
		h.runUntil(10 * time.Second)
		h.n.ResetAgent("chat-1", "")
		h.away = true
		h.runUntil(time.Minute)
		h.wantSent()
	})

	t.Run("outgoing push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
		})
		h.runUntil(10 * time.Second)
		h.n.ResetAgent("chat-1", "")
		h.sendErr["A"] = nil
		h.runUntil(2 * time.Minute)
		h.wantSent()
	})

	t.Run("held push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a2", Run: "r2", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
		})
		h.runUntil(20 * time.Second)
		h.n.ResetAgent("chat-1", "")
		h.disconnect("A")
		h.runUntil(time.Minute)
		h.wantSent()
	})

	t.Run("ends cooldown", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.HandleAutomations(nil)
		asks := []protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
		}
		working := []protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationWorking, Summary: "Working", Chat: &protocol.Agent{Agent: "chat-1"}},
		}
		h.n.HandleAutomations(asks)
		h.runUntil(10 * time.Second)
		h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "chat-1", kind: "waiting"})

		h.n.ResetAgent("chat-1", "")
		h.n.HandleAutomations(working)
		h.runUntil(15 * time.Second)
		h.n.HandleAutomations(asks)
		h.runUntil(25 * time.Second)
		h.wantSent(
			sentPush{at: 5 * time.Second, device: "A", agent: "chat-1", kind: "waiting"},
			sentPush{at: 20 * time.Second, device: "A", agent: "chat-1", kind: "waiting", silent: true},
		)
	})
}

func TestResetAutomationRun(t *testing.T) {
	t.Run("cancels pending push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(2 * time.Second)
		h.n.ResetAutomationRun("r1")
		h.runUntil(time.Minute)
		h.wantSent()
	})

	t.Run("missed push", func(t *testing.T) {
		h := newHarness(t, atMacPhone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a1", Run: "r1", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(10 * time.Second)
		h.n.ResetAutomationRun("r1")
		h.away = true
		h.runUntil(time.Minute)
		h.wantSent()
	})

	t.Run("outgoing push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.sendErr["A"] = errNetwork
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a2", Run: "r2", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(10 * time.Second)
		h.n.ResetAutomationRun("r2")
		h.sendErr["A"] = nil
		h.runUntil(2 * time.Minute)
		h.wantSent()
	})

	t.Run("held push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.SetDeviceActive("A", true)
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{
			{Automation: "a3", Run: "r3", Name: "Audit", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"},
		})
		h.runUntil(20 * time.Second)
		h.n.ResetAutomationRun("r3")
		h.disconnect("A")
		h.runUntil(time.Minute)
		h.wantSent()
	})
}

func TestResetAutomationRunEndsCooldown(t *testing.T) {
	h := newHarness(t, phone("A"))
	run := protocol.AutomationRun{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Found issue"}
	working := run
	working.Kind = protocol.AutomationWorking
	h.n.HandleAutomations(nil)
	h.n.HandleAutomations([]protocol.AutomationRun{run})
	h.runUntil(10 * time.Second)
	h.n.ResetAutomationRun("r1")
	h.n.HandleAutomations([]protocol.AutomationRun{working})
	h.runUntil(15 * time.Second)
	h.n.HandleAutomations([]protocol.AutomationRun{run})
	h.runUntil(time.Hour)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", kind: "waiting"},
		sentPush{at: 20 * time.Second, device: "A", kind: "waiting", silent: true},
	)
}

// The same request can get a new text, or an ID for the buttons, before the
// push goes out.
func TestAutomationPushHasTheLastContent(t *testing.T) {
	asks := func(summary, request string) []protocol.AutomationRun {
		return []protocol.AutomationRun{{
			Automation: "auto-1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: summary,
			Chat: &protocol.Agent{Agent: "chat-1", Reason: protocol.ReasonApproval, OpenRequestID: request},
		}}
	}
	for state, tt := range map[string]struct{ hold, release func(*harness) }{
		"settling": {func(*harness) {}, func(*harness) {}},
		"held":     {func(h *harness) { h.n.SetDeviceActive("A", true) }, func(h *harness) { h.disconnect("A") }},
		"missed":   {func(h *harness) { h.devices = []pair.Device{atMacPhone("A")} }, func(h *harness) { h.away = true }},
		"retried":  {func(h *harness) { h.sendErr["A"] = errNetwork }, func(h *harness) { h.sendErr["A"] = nil }},
	} {
		t.Run(state, func(t *testing.T) {
			h := newHarness(t, phone("A"))
			tt.hold(h)
			h.n.HandleAutomations(nil)
			h.n.HandleAutomations(asks("Needs your approval", ""))
			if state != "settling" {
				h.runUntil(10 * time.Second)
			}
			h.n.HandleAutomations(asks("Bash: ls", "1:A"))
			tt.release(h)
			h.runUntil(time.Hour)
			h.wantRequests("1:A")
			if h.notifs[0].Body != "Bash: ls" {
				t.Errorf("body = %q, want the last one", h.notifs[0].Body)
			}
		})
	}
}

func TestMutedProjectGetsNoPush(t *testing.T) {
	agent := func(status protocol.AgentStatus, request string, muted bool) func(*harness) {
		return func(h *harness) {
			h.n.HandleAgents([]protocol.Agent{{
				Agent: "a1", Project: "rekku", Branch: "feature", Muted: muted,
				Status: status, Reason: protocol.ReasonApproval, OpenRequestID: request,
			}})
		}
	}
	run := func(kind protocol.AutomationState, request string, muted bool) func(*harness) {
		return func(h *harness) {
			h.n.HandleAutomations([]protocol.AutomationRun{{
				Automation: "auto-1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: kind, Summary: "Bash: ls", Muted: muted,
				Chat: &protocol.Agent{Agent: "a1", Status: "waiting", Reason: protocol.ReasonApproval, OpenRequestID: request},
			}})
		}
	}
	for name, tt := range map[string]struct{ quiet, asks, asksMuted, asksNext func(*harness) }{
		"agent": {
			quiet:     agent("working", "", false),
			asks:      agent("waiting", "1:A", false),
			asksMuted: agent("waiting", "1:A", true),
			asksNext:  agent("waiting", "1:B", false),
		},
		"automation": {
			quiet:     run(protocol.AutomationWorking, "", false),
			asks:      run(protocol.AutomationAsks, "1:A", false),
			asksMuted: run(protocol.AutomationAsks, "1:A", true),
			asksNext:  run(protocol.AutomationAsks, "1:B", false),
		},
	} {
		t.Run(name+" muted, then not muted", func(t *testing.T) {
			h := newHarness(t, phone("A"))
			tt.quiet(h)
			tt.asksMuted(h)
			h.runUntil(time.Minute)
			tt.asks(h)
			h.runUntil(2 * time.Minute)
			h.wantSent()
			tt.asksNext(h)
			h.runUntil(time.Hour)
			h.wantRequests("1:B")
		})
		for state, prepare := range map[string]func(*harness){
			"settling": func(*harness) {},
			"held":     func(h *harness) { h.n.SetDeviceActive("A", true); h.runUntil(10 * time.Second) },
			"missed":   func(h *harness) { h.devices = []pair.Device{atMacPhone("A")}; h.runUntil(10 * time.Second) },
			"retried":  func(h *harness) { h.sendErr["A"] = errNetwork; h.runUntil(10 * time.Second) },
		} {
			t.Run(name+" muted while its push is "+state, func(t *testing.T) {
				h := newHarness(t, phone("A"))
				tt.quiet(h)
				tt.asks(h)
				prepare(h)
				tt.asksMuted(h)
				tt.asks(h)
				h.sendErr["A"], h.away = nil, true
				h.disconnect("A")
				h.runUntil(time.Hour)
				h.wantSent()
			})
		}
	}
	t.Run("done in a muted project", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		agent("working", "", true)(h)
		agent("done", "", true)(h)
		h.runUntil(time.Minute)
		agent("done", "", false)(h)
		h.runUntil(time.Hour)
		h.wantSent()
	})
}

func TestRepeatedFailureSendsOnePush(t *testing.T) {
	failed := func(run, failure string) protocol.AutomationRun {
		return protocol.AutomationRun{Automation: "auto-1", Run: run, Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "Failed: " + run, FailureID: failure}
	}
	seen := func(r protocol.AutomationRun) protocol.AutomationRun {
		r.Seen = true
		return r
	}
	lists := func(h *harness, runs ...protocol.AutomationRun) {
		for _, r := range runs {
			h.n.HandleAutomations([]protocol.AutomationRun{r})
			h.runUntil(h.clock.Now().Sub(testStart) + 10*time.Minute)
		}
	}
	first := sentPush{at: 5 * time.Second, device: "A", kind: "waiting"}
	second := sentPush{at: 10*time.Minute + 5*time.Second, device: "A", kind: "waiting"}
	third := sentPush{at: 20*time.Minute + 5*time.Second, device: "A", kind: "waiting"}
	for name, tt := range map[string]struct {
		runs []protocol.AutomationRun
		want []sentPush
	}{
		"for one reason":                 {[]protocol.AutomationRun{failed("r1", "f1"), failed("r2", "f1")}, []sentPush{first}},
		"after the owner saw the first":  {[]protocol.AutomationRun{failed("r1", "f1"), seen(failed("r1", "f1")), failed("r2", "f1")}, []sentPush{first}},
		"for another reason":             {[]protocol.AutomationRun{failed("r1", "f1"), failed("r2", "f2")}, []sentPush{first, second}},
		"again after it worked":          {[]protocol.AutomationRun{failed("r1", "f1"), {Automation: "auto-1", Run: "r2", Kind: protocol.AutomationFinding, Seen: true}, failed("r3", "f1")}, []sentPush{first, third}},
		"without a failure ID, each run": {[]protocol.AutomationRun{failed("r1", ""), failed("r2", "")}, []sentPush{first, second}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, phone("A"))
			h.n.HandleAutomations(nil)
			lists(h, tt.runs...)
			h.wantSent(tt.want...)
		})
	}

	t.Run("two automations with the same failure ID", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		other := failed("r2", "f1")
		other.Automation = "auto-2"
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{failed("r1", "f1"), other})
		h.runUntil(time.Minute)
		silent := first
		silent.silent = true
		h.wantSent(first, silent)
	})
	t.Run("the owner saw the run before the push", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{failed("r1", "f1")})
		h.runUntil(2 * time.Second)
		h.n.ResetAutomationRun("r1")
		lists(h, seen(failed("r1", "f1")), failed("r2", "f1"))
		h.wantSent()
	})
	t.Run("the push has the last run", func(t *testing.T) {
		h := newHarness(t, phone("A"))
		h.n.HandleAutomations(nil)
		h.n.HandleAutomations([]protocol.AutomationRun{failed("r1", "f1")})
		h.runUntil(2 * time.Second)
		h.n.HandleAutomations([]protocol.AutomationRun{failed("r2", "f1")})
		h.runUntil(time.Hour)
		h.wantSent(first)
		if h.notifs[0].CollapseID != "rekku-auto-r2" || h.notifs[0].Body != "Failed: r2" {
			t.Errorf("notification = %+v, want the one of r2", h.notifs[0])
		}
	})
}

func TestHandleAutomationsPreservesCooldownAcrossWorking(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.HandleAutomations(nil)
	asks := []protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push", Chat: &protocol.Agent{Agent: "chat-1"}},
	}
	working := []protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationWorking, Summary: "Working", Chat: &protocol.Agent{Agent: "chat-1"}},
	}
	h.n.HandleAutomations(asks)
	h.runUntil(10 * time.Second)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "chat-1", kind: "waiting"})

	h.n.HandleAutomations(working)
	h.runUntil(15 * time.Second)
	h.n.HandleAutomations(asks)
	h.runUntil(64 * time.Second)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "chat-1", kind: "waiting"})

	h.runUntil(70 * time.Second)
	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "chat-1", kind: "waiting"},
		sentPush{at: 65 * time.Second, device: "A", agent: "chat-1", kind: "waiting"},
	)
}

func TestHandleAutomationsFallbacksAndFinishedSummary(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.n.HandleAutomations(nil)
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "", Name: "Empty summary", Project: "rekku", Kind: protocol.AutomationFailed, Summary: "   "},
		{Automation: "a2", Run: "r2", Name: "Done chat", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Finished", Chat: &protocol.Agent{Agent: "chat-2"}},
	})
	h.runUntil(time.Minute)

	h.wantSent(
		sentPush{at: 5 * time.Second, device: "A", agent: "", kind: "waiting"},
		sentPush{at: 5 * time.Second, device: "A", agent: "chat-2", kind: "waiting", silent: true},
	)
	byCollapse := map[string]Notification{}
	for _, n := range h.notifs {
		byCollapse[n.CollapseID] = n
	}
	if n := byCollapse["rekku-auto-a1"]; n.Subtitle != "Automation failed" || n.Body != "Needs your attention" || n.Passive {
		t.Errorf("empty summary notif = %+v", n)
	}
	if n := byCollapse["rekku-auto-r2"]; n.Subtitle != "Automation finding" || n.Body != "Finished" || n.Passive || n.Agent != "chat-2" {
		t.Errorf("finished automation notif = %+v", n)
	}
}

func TestHandleAutomationsIsolatedFromAgents(t *testing.T) {
	h := newHarness(t, phone("A"))
	h.set("agent-1", "working")
	h.n.HandleAutomations(nil)

	h.set("agent-1", "waiting")
	h.n.HandleAutomations([]protocol.AutomationRun{
		{Automation: "a1", Run: "r1", Name: "Nightly", Project: "rekku", Kind: protocol.AutomationFinding, Summary: "Alert"},
	})
	h.runUntil(2 * time.Second)
	// Clearing automations must not cancel the ordinary agent push.
	h.n.HandleAutomations(nil)
	h.runUntil(time.Minute)
	h.wantSent(sentPush{at: 5 * time.Second, device: "A", agent: "agent-1", kind: "waiting"})
}
