package push

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	// An agent must keep its new status this long before a push, so that a
	// short change sends nothing.
	waitingDwell = 5 * time.Second
	doneDwell    = 8 * time.Second
	// The shortest time between two pushes of one kind for one agent. An
	// action from Rekku ends it.
	waitingCooldown  = 60 * time.Second
	doneCooldown     = 3 * time.Minute
	maxPushTextRunes = 200
	// Devices inactive in the background for this long receive no pushes or
	// Live Activities until the owner opens the app or acts on a notification.
	deviceInactivityTimeout = 4 * time.Hour
)

func deviceEligibleForPush(d pair.Device, now time.Time) bool {
	return !d.AppClosed && !d.LastSeen.IsZero() && now.Before(d.LastSeen.Add(deviceInactivityTimeout))
}

type stopper interface{ Stop() bool }

type notifierDeps struct {
	now       func() time.Time
	afterFunc func(time.Duration, func()) stopper
	isAway    func(context.Context) bool
	devices   func() []pair.Device
	// showsPanel reports whether the device has a Live Activity panel. It is
	// called without the lock.
	showsPanel func(deviceID string) bool
	// detail gets more text for a push from Chasm right before the push goes
	// out. It is optional, and called without the lock.
	detail func(context.Context, protocol.Agent) Detail
	send   func(context.Context, pair.Device, Notification) error
}

// Notifier watches agent and automation transitions and sends APNs pushes to
// paired devices. It is safe for concurrent use.
type Notifier struct {
	notifierDeps

	mu              sync.Mutex
	closed          bool
	prevAgents      map[string]event // by target ID
	prevAutomations map[string]event // by target ID, nil before the first list
	pushes          map[string]*push // by target ID
	cooldowns       map[pushKey]*cooldown
	lastAudible     map[string]time.Time // APNs token -> last push with sound
	active          map[string]bool      // the devices with Rekku on screen
	lastActivation  time.Time
	missedTimer     stopper
}

// event is what the last list said about an agent, or about an automation run
// that needs the owner.
type event struct {
	agent  string // the agent, or the chat of the run
	status protocol.AgentStatus
	// request is the last known request of this wait. A list can leave it out.
	request string
}

func (e event) after(prev event) event {
	if e.status == protocol.AgentWaiting && prev.status == protocol.AgentWaiting {
		e.request = cmp.Or(e.request, prev.request)
	}
	return e
}

// asksAgain reports whether the agent waits for another request than in prev.
func (e event) asksAgain(prev event) bool {
	return e.status == protocol.AgentWaiting && prev.status == protocol.AgentWaiting &&
		prev.request != "" && e.request != prev.request
}

func NewNotifier(client *Client, store *pair.Store, showsPanel func(deviceID string) bool, detail func(context.Context, protocol.Agent) Detail) *Notifier {
	return newNotifier(notifierDeps{
		// macOS monotonic clock stops during sleep, so cooldowns use wall time.
		now:        func() time.Time { return time.Now().Round(0) },
		afterFunc:  func(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) },
		isAway:     func(ctx context.Context) bool { return IsAway(ctx, defaultAwayThreshold) },
		devices:    store.Devices,
		showsPanel: showsPanel,
		detail:     detail,
		send: func(ctx context.Context, d pair.Device, notif Notification) error {
			err := client.Send(ctx, d.APNs.Token, d.APNs.Sandbox, notif)
			if isInvalidToken(err) {
				slog.Info("clearing invalid APNs token", "device", d.ID)
				store.ClearAPNsToken(d.ID, d.APNs.Token)
			}
			return err
		},
	})
}

func newNotifier(deps notifierDeps) *Notifier {
	return &Notifier{
		notifierDeps: deps,
		pushes:       map[string]*push{},
		cooldowns:    map[pushKey]*cooldown{},
		lastAudible:  map[string]time.Time{},
		active:       map[string]bool{},
	}
}

func (n *Notifier) SetDeviceActive(deviceID string, active bool) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !active {
		delete(n.active, deviceID)
	} else if !n.active[deviceID] {
		n.active[deviceID] = true
		n.lastActivation = n.now()
	}
	for _, p := range n.pushes {
		c := p.copies[deviceID]
		switch {
		case c == nil:
		case !active && c.state == copyHeld:
			delete(p.copies, deviceID)
		// A try that is running holds the copy itself if it fails.
		case active && (c.state == copyRetrying || c.state == copyMissed):
			n.setCopyLocked(p, deviceID, copyHeld)
		}
	}
}

// DeviceDisconnected forgets appState for the device and sends any held pushes
// because a dropped socket can leave the app on screen without showing events.
// SetDeviceActive takes them back if the device reconnects in time.
func (n *Notifier) DeviceDisconnected(deviceID string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.active, deviceID)
	for _, p := range n.pushes {
		if c := p.copies[deviceID]; c != nil && c.state == copyHeld {
			n.tryLaterLocked(c, reconnectWait)
		}
	}
}

// DeviceClosed forgets active state and cancels any held, retrying, or missed
// push copies for the device because the owner closed the app.
func (n *Notifier) DeviceClosed(deviceID string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.active, deviceID)
	for _, p := range n.pushes {
		if c := p.copies[deviceID]; c != nil {
			c.stopTimer()
			delete(p.copies, deviceID)
		}
	}
}

func (n *Notifier) Close() {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	n.cancelMatchingLocked(func(*push) bool { return true })
	if n.missedTimer != nil {
		n.missedTimer.Stop()
		n.missedTimer = nil
	}
}

// ResetAgent cancels the pushes of an agent that are not out yet and ends its
// cooldowns, because the owner acted on it. If the owner answered a request,
// requestID names it, and the pushes for later events stay.
func (n *Notifier) ResetAgent(agentID, requestID string) {
	if n == nil || agentID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	maps.DeleteFunc(n.cooldowns, func(_ pushKey, c *cooldown) bool { return c.target.matchesAgent(agentID) })
	for _, p := range n.pushes {
		if !p.target.matchesAgent(agentID) {
			continue
		}
		request := p.target.request
		later := requestID != "" && (p.kind == pushDone || (request != "" && request != requestID))
		if !later {
			n.cancelLocked(p)
		} else if p.settling() {
			n.armLocked(p) // without the cooldown
		}
	}
	// If the lists did not name the request so far, a later one is new.
	for _, prev := range []map[string]event{n.prevAgents, n.prevAutomations} {
		for id, e := range prev {
			if e.agent == agentID && e.status == protocol.AgentWaiting && e.request == "" {
				e.request = requestID
				prev[id] = e
			}
		}
	}
}

func (n *Notifier) ResetAutomationRun(runID string) {
	if n == nil || runID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	maps.DeleteFunc(n.cooldowns, func(_ pushKey, c *cooldown) bool { return c.target.run == runID })
	n.cancelMatchingLocked(func(p *push) bool { return p.target.run == runID })
}

// wantedPush is what a list says about the push of one target.
type wantedPush struct {
	target pushTarget
	kind   pushKind
	isNew  bool // the event is new, so the target gets a new push
	worked bool // see push
}

// HandleAgents schedules a push when an agent goes from working to done, starts
// to wait, or waits for another request. The first call only fills prevAgents,
// and a new agent gets no push.
func (n *Notifier) HandleAgents(list []protocol.Agent) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	next := make(map[string]event, len(list))
	var wanted []wantedPush
	for _, a := range list {
		prev, known := n.prevAgents[a.Agent]
		e := event{agent: a.Agent, status: a.Status, request: a.OpenRequestID}.after(prev)
		next[a.Agent] = e
		kind, pushes := pushKindOf(a.Status)
		if !pushes || a.Muted {
			continue
		}
		w := wantedPush{target: agentTarget(a), kind: kind, worked: prev.status == protocol.AgentWorking}
		if p := n.pushes[a.Agent]; p.settling() {
			w.worked = w.worked || p.worked
		}
		if kind == pushDone {
			w.isNew = w.worked && prev.status != protocol.AgentDone
		} else {
			w.isNew = known && (prev.status != protocol.AgentWaiting || e.asksAgain(prev))
		}
		wanted = append(wanted, w)
	}
	n.prevAgents = next
	n.applyLocked(wanted, false)
	maps.DeleteFunc(n.cooldowns, func(k pushKey, c *cooldown) bool { return !c.target.isAuto && !hasKey(next, k.agent) })
}

// HandleAutomations schedules pushes when an unseen run enters asks, failed,
// changes, or finding, or asks for another request. The first call only fills
// prevAutomations.
func (n *Notifier) HandleAutomations(list []protocol.AutomationRun) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	// next also has the seen and the muted runs, so that the next run with the
	// same failure, or the end of the mute, is no new event.
	next := make(map[string]event, len(list))
	liveRuns := make(map[string]bool, len(list))
	wanted := map[string]wantedPush{}
	for _, run := range list {
		liveRuns[runKey(run)] = true
		if !isPushableAutomation(run.Kind) {
			continue
		}
		key := automationKey(run)
		target := automationTarget(key, run)
		prev, known := n.prevAutomations[key]
		e := event{agent: target.autoNotif.Agent, status: protocol.AgentWaiting, request: target.request}.after(prev)
		next[key] = e
		if !run.Seen && !run.Muted {
			isNew := n.prevAutomations != nil && (!known || e.asksAgain(prev))
			wanted[key] = wantedPush{target: target, kind: pushWaiting, isNew: isNew}
		}
	}
	n.prevAutomations = next
	var sorted []wantedPush
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		sorted = append(sorted, wanted[key])
	}
	n.applyLocked(sorted, true)
	maps.DeleteFunc(n.cooldowns, func(k pushKey, c *cooldown) bool {
		return c.target.isAuto && !liveRuns[c.target.run] && !hasKey(next, k.agent)
	})
}

// applyLocked makes the pushes of all agents, or of all automation runs, match
// wanted.
func (n *Notifier) applyLocked(wanted []wantedPush, isAuto bool) {
	keep := make(map[string]bool, len(wanted))
	for _, w := range wanted {
		p := n.pushes[w.target.id]
		sameKind := p != nil && p.kind == w.kind
		switch {
		case w.isNew && !(sameKind && p.settling()):
			n.scheduleLocked(w.target, w.kind, w.worked)
		case sameKind:
			p.target.refresh(w.target)
		default:
			continue
		}
		keep[w.target.id] = true
	}
	n.cancelMatchingLocked(func(p *push) bool { return p.target.isAuto == isAuto && !keep[p.target.id] })
}

func hasKey[V any](m map[string]V, key string) bool {
	_, ok := m[key]
	return ok
}
