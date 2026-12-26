package push

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	awayCheckTimeout = 15 * time.Second
	sendTimeout      = 15 * time.Second
	// A push that fails for a short time, for example because the Mac just
	// woke up, goes out again after pushRetryDelay, for about 10 minutes.
	pushRetryDelay = 30 * time.Second
	maxPushTries   = 20
	// sendingWait is the wait of a new push while an earlier one of the same
	// agent and kind is on its way, because its result sets the cooldown.
	sendingWait = time.Second
	// An agent must keep its new status this long before a push, so that a
	// short change sends nothing.
	waitingDwell = 5 * time.Second
	doneDwell    = 8 * time.Second
	// The shortest time between two pushes of one kind for one agent. An
	// action from Rekku ends it.
	waitingCooldown = 60 * time.Second
	doneCooldown    = 3 * time.Minute
	// After a push with sound, the other pushes to the same token are silent
	// for this long.
	soundCooldown = 30 * time.Second
	// missedCheckDelay is the time between two checks if a missed push can go
	// out, while an agent waits and a device did not get the push.
	missedCheckDelay = 30 * time.Second
	// maxActiveWait is the longest time that a waiting push waits because
	// Rekku is active on another device. Without it, an iPad that stays open
	// would silence the iPhone.
	maxActiveWait = 5 * time.Minute
	// maxTitleLength keeps the payload of a push under the limit of APNs, which
	// is 4096 bytes.
	maxTitleLength = 200
)

// stopper is the part of *time.Timer that the notifier and the panel
// scheduler use.
type stopper interface{ Stop() bool }

// notifierDeps connect the notifier to the clock, the Mac, the paired
// devices, and APNs. Tests replace them.
type notifierDeps struct {
	now       func() time.Time
	afterFunc func(time.Duration, func()) stopper
	isAway    func(context.Context) bool
	devices   func() []pair.Device
	// showsPanel reports whether the device has a Live Activity panel. The
	// notifier calls it without its lock.
	showsPanel func(deviceID string) bool
	send       func(context.Context, pair.Device, Notification) error
}

// Notifier watches agent status transitions and sends APNs pushes to paired
// devices. It is safe for concurrent use.
type Notifier struct {
	notifierDeps

	mu          sync.Mutex
	closed      bool
	seeded      bool
	prevStatus  map[string]protocol.AgentStatus
	pending     map[string]*pendingPush
	nextSeq     uint64
	outgoing    map[outgoingKey]*outgoingPush
	cooldowns   map[pushKey]*cooldown
	lastAudible map[string]time.Time // APNs token -> last push with sound
	// active holds the IDs of the devices where Rekku is active on the
	// screen, from their last appState.
	active map[string]bool
	// lastActivation is the last time when Rekku became active on a device.
	lastActivation time.Time
	// held maps device ID -> agent ID -> the push that the device did not get
	// because Rekku was active on its screen. Only an active device has held
	// pushes.
	held map[string]map[string]heldPush
	// missed maps agent ID -> the waiting push that some devices did not get
	// because the owner used the Mac, or because Rekku was active on another
	// device. An active device has no missed pushes.
	missed map[string]*missedPush
	// missedTimer starts the next check of missed, or is nil.
	missedTimer stopper
}

// pushKind is the kind of a push: the agent status that sends it.
type pushKind string

const (
	pushWaiting = pushKind(protocol.AgentWaiting)
	pushDone    = pushKind(protocol.AgentDone)
)

// pushKindOf returns the kind of push that an agent in status sends, and
// false for a status that sends no push.
func pushKindOf(status protocol.AgentStatus) (pushKind, bool) {
	switch k := pushKind(status); k {
	case pushWaiting, pushDone:
		return k, true
	default:
		return "", false
	}
}

func (k pushKind) dwell() time.Duration {
	if k == pushDone {
		return doneDwell
	}
	return waitingDwell
}

func (k pushKind) cooldown() time.Duration {
	if k == pushDone {
		return doneCooldown
	}
	return waitingCooldown
}

// silent reports whether each push of kind k is silent. A push of another
// kind is silent only during the sound cooldown of its token.
func (k pushKind) silent() bool {
	return k == pushDone
}

func (k pushKind) status() protocol.AgentStatus {
	return protocol.AgentStatus(k)
}

type pushKey struct {
	agent string
	kind  pushKind
}

type pendingPush struct {
	seq   uint64
	kind  pushKind
	agent protocol.Agent
	timer stopper
	// worked is true if the agent was working before this push and the
	// pushes that it replaced. Only then can it change into a done push.
	worked bool
}

type heldPush struct {
	kind  pushKind
	agent protocol.Agent
}

type missedPush struct {
	agent   protocol.Agent
	devices map[string]bool // the IDs of the devices that did not get it
	since   time.Time       // when the first of the devices missed it
}

type outgoingKey struct {
	agent  string
	device string
}

// outgoingPush is a push that one device must get and that APNs did not accept
// yet. It ends early when the agent gets another status, or when the owner acts
// on the agent.
type outgoingPush struct {
	key      outgoingKey
	kind     pushKind
	agent    protocol.Agent
	cooldown *cooldown
	tries    int
	// timer starts the next try. It is nil while a try runs.
	timer stopper
}

// cooldown is the cooldown of one kind of push of one agent. A push keeps its
// cooldown until its result is there. If the owner acts on the agent in the
// meantime, the agent gets a new cooldown, and the result changes only the old
// one.
type cooldown struct {
	sending int       // how many tries run now
	last    time.Time // when APNs last accepted a push, or zero
}

// delivery is one try of a push.
type delivery struct {
	push   *outgoingPush
	device pair.Device
	notif  Notification
	at     time.Time
}

// NewNotifier returns a Notifier that sends pushes via client to devices in
// store. showsPanel reports whether a device has a Live Activity panel.
func NewNotifier(client *Client, store *pair.Store, showsPanel func(deviceID string) bool) *Notifier {
	return newNotifier(notifierDeps{
		// The monotonic clock of macOS stops while the Mac sleeps, so a
		// cooldown must count in wall time.
		now:        func() time.Time { return time.Now().Round(0) },
		afterFunc:  func(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) },
		isAway:     func(ctx context.Context) bool { return IsAway(ctx, defaultAwayThreshold) },
		devices:    store.Devices,
		showsPanel: showsPanel,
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
		prevStatus:   map[string]protocol.AgentStatus{},
		pending:      map[string]*pendingPush{},
		outgoing:     map[outgoingKey]*outgoingPush{},
		cooldowns:    map[pushKey]*cooldown{},
		lastAudible:  map[string]time.Time{},
		active:       map[string]bool{},
		held:         map[string]map[string]heldPush{},
		missed:       map[string]*missedPush{},
	}
}

// SetDeviceActive takes the last appState of the device. While Rekku is
// active on its screen, the device gets no push, because the app shows the
// event itself, and the notifier holds the push back. When Rekku leaves the
// screen, the owner saw the events that the app showed, so the notifier
// forgets the pushes that it held back for the device. The other devices stay
// quiet meanwhile, but a waiting push only waits: see checkMissed.
func (n *Notifier) SetDeviceActive(deviceID string, active bool) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if active {
		if !n.active[deviceID] {
			n.active[deviceID] = true
			n.lastActivation = n.now()
		}
		for _, p := range n.outgoing {
			// A try that runs holds the push back itself if it fails.
			if p.key.device == deviceID && p.timer != nil {
				n.holdLocked(p)
			}
		}
		for _, m := range n.missed {
			if m.devices[deviceID] {
				n.forgetMissedLocked(m, deviceID)
				n.holdPushLocked(deviceID, heldPush{kind: pushWaiting, agent: m.agent})
			}
		}
		return
	}
	delete(n.active, deviceID)
	delete(n.held, deviceID)
}

// Close cancels all pushes that wait and stops future ones. It does not wait
// for a try that runs.
func (n *Notifier) Close() {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	for id, p := range n.pending {
		p.timer.Stop()
		delete(n.pending, id)
	}
	for _, p := range n.outgoing {
		n.dropLocked(p)
	}
	clear(n.missed)
	if n.missedTimer != nil {
		n.missedTimer.Stop()
	}
}

// ResetAgent cancels the pushes of the agent that are not out yet and ends its
// cooldowns. Call it when the owner acts on the agent from Rekku, so that its
// next push does not wait.
func (n *Notifier) ResetAgent(agentID string) {
	if n == nil || agentID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if p, ok := n.pending[agentID]; ok {
		p.timer.Stop()
		delete(n.pending, agentID)
	}
	for _, p := range n.outgoing {
		if p.key.agent == agentID {
			n.dropLocked(p)
		}
	}
	delete(n.missed, agentID)
	delete(n.cooldowns, pushKey{agent: agentID, kind: pushWaiting})
	delete(n.cooldowns, pushKey{agent: agentID, kind: pushDone})
}

// DeviceDisconnected tells the notifier that the last connection of the
// device closed, so the notifier forgets its appState. A socket can die with
// the app on the screen, and the server sees that only when its ping fails,
// so the owner may not have seen the events. If Rekku was active on the
// screen of the device, the notifier sends the device the pushes that it held
// back, for agents that are still in the same state. It does not wait for the
// pushes.
func (n *Notifier) DeviceDisconnected(deviceID string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	held := n.held[deviceID]
	delete(n.active, deviceID)
	delete(n.held, deviceID)
	if n.closed {
		return
	}
	for id, h := range held {
		p := n.addOutgoingLocked(outgoingKey{agent: id, device: deviceID}, h.kind, h.agent)
		n.tryLaterLocked(p, 0)
	}
}

// HandleAgents inspects the latest agent snapshot and schedules pushes for
// working -> done transitions, and for each known agent that changes to
// waiting. The first call only seeds the status map so server startup never
// blasts notifications.
func (n *Notifier) HandleAgents(list []protocol.Agent) {
	if n == nil {
		return
	}

	next := make(map[string]protocol.AgentStatus, len(list))

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	now := n.now()
	if !n.seeded {
		for _, a := range list {
			next[a.Agent] = a.Status
		}
		n.prevStatus = next
		n.seeded = true
		return
	}

	for _, a := range list {
		next[a.Agent] = a.Status
		prev, known := n.prevStatus[a.Agent]
		kind, pushes := pushKindOf(a.Status)

		if m, ok := n.missed[a.Agent]; ok {
			m.agent = a
		}
		if p, ok := n.pending[a.Agent]; ok {
			switch {
			case kind == p.kind:
				p.agent = a
			case pushes:
				p.timer.Stop()
				delete(n.pending, a.Agent)
				if kind == pushWaiting || p.worked {
					n.scheduleLocked(kind, a, p.worked, now)
				}
			default:
				p.timer.Stop()
				delete(n.pending, a.Agent)
			}
			continue
		}

		worked := prev == protocol.AgentWorking
		needsOwner := kind == pushWaiting && known && prev != protocol.AgentWaiting
		if needsOwner || (kind == pushDone && worked) {
			n.scheduleLocked(kind, a, worked, now)
		}
	}

	for id, p := range n.pending {
		if _, alive := next[id]; !alive {
			p.timer.Stop()
			delete(n.pending, id)
		}
	}
	for _, p := range n.outgoing {
		if next[p.key.agent] != p.kind.status() {
			n.dropLocked(p)
		}
	}
	for id := range n.missed {
		if next[id] != protocol.AgentWaiting {
			delete(n.missed, id)
		}
	}
	for k := range n.cooldowns {
		if _, alive := next[k.agent]; !alive {
			delete(n.cooldowns, k)
		}
	}
	for deviceID, held := range n.held {
		for id, h := range held {
			if next[id] != h.kind.status() {
				delete(held, id)
			}
		}
		if len(held) == 0 {
			delete(n.held, deviceID)
		}
	}
	n.prevStatus = next
}

func (n *Notifier) scheduleLocked(kind pushKind, a protocol.Agent, worked bool, now time.Time) {
	delay := max(kind.dwell(), n.cooldownLeftLocked(pushKey{agent: a.Agent, kind: kind}, now))

	n.nextSeq++
	seq := n.nextSeq
	id := a.Agent
	n.pending[id] = &pendingPush{
		seq:    seq,
		kind:   kind,
		agent:  a,
		worked: worked,
		timer: n.afterFunc(delay, func() {
			n.fire(id, seq)
		}),
	}
}

func (n *Notifier) cooldownLeftLocked(k pushKey, now time.Time) time.Duration {
	c := n.cooldowns[k]
	switch {
	case c == nil:
		return 0
	case c.sending > 0:
		return sendingWait
	case c.last.IsZero():
		return 0
	default:
		return timeLeft(c.last, now, k.kind.cooldown())
	}
}

// timeLeft returns how much is left at now of a cooldown of length d that began
// at start. A clock that went back ends the cooldown, because it could hold a
// push for as long as the clock went back.
func timeLeft(start, now time.Time, d time.Duration) time.Duration {
	passed := now.Sub(start)
	if passed < 0 {
		return 0
	}
	return max(d-passed, 0)
}

// fire runs when the dwell of a pending push ends. The pending push stays in
// n.pending while fire reads the devices and checks if the owner is away,
// without the lock, so a new snapshot can still refresh, replace, or cancel
// it. fire sends only if the same pending push is still there afterwards.
func (n *Notifier) fire(id string, seq uint64) {
	n.mu.Lock()
	p, ok := n.pending[id]
	if n.closed || !ok || p.seq != seq {
		n.mu.Unlock()
		return
	}
	kind := p.kind
	wasActive := maps.Clone(n.active)
	n.mu.Unlock()

	devices := deduplicateDevices(n.devices())
	var targets []pair.Device
	if len(wasActive) == 0 {
		targets = n.wantPush(devices, kind)
	}

	n.mu.Lock()
	if n.closed || n.pending[id] != p {
		n.mu.Unlock()
		return
	}
	if n.prevStatus[id] != kind.status() {
		delete(n.pending, id)
		n.mu.Unlock()
		return
	}
	now := n.now()
	if wait := n.cooldownLeftLocked(pushKey{agent: id, kind: kind}, now); wait > 0 {
		p.timer = n.afterFunc(wait, func() {
			n.fire(id, seq)
		})
		n.mu.Unlock()
		return
	}
	delete(n.pending, id)
	// An appState can arrive while fire works without the lock. A device
	// where Rekku became active gets a held push instead of this one. A
	// device where Rekku left the screen gets nothing, because the app
	// showed the event. The other devices miss the push if Rekku was or is
	// active on any device.
	var deliveries []delivery
	for _, d := range devices {
		switch {
		case n.active[d.ID]:
			n.holdPushLocked(d.ID, heldPush{kind: kind, agent: p.agent})
		case wasActive[d.ID]:
		case len(n.active) == 0 && hasDevice(targets, d.ID):
			push := n.addOutgoingLocked(outgoingKey{agent: id, device: d.ID}, kind, p.agent)
			deliveries = append(deliveries, n.startTryLocked(push, d, now))
		case kind == pushWaiting:
			n.missLocked(d.ID, p.agent)
		}
	}
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

func (n *Notifier) deliverAll(deliveries []delivery) {
	var wg sync.WaitGroup
	for _, d := range deliveries {
		wg.Go(func() { n.deliver(d) })
	}
	wg.Wait()
}

func hasDevice(devices []pair.Device, id string) bool {
	return slices.ContainsFunc(devices, func(d pair.Device) bool { return d.ID == id })
}

// missLocked notes that the device did not get the waiting push of the agent,
// because the owner uses the Mac, or because Rekku is active on another device.
func (n *Notifier) missLocked(deviceID string, agent protocol.Agent) {
	m := n.missed[agent.Agent]
	if m == nil {
		m = &missedPush{agent: agent, devices: map[string]bool{}, since: n.now()}
		n.missed[agent.Agent] = m
	}
	m.devices[deviceID] = true
	n.checkMissedLaterLocked()
}

func (n *Notifier) forgetMissedLocked(m *missedPush, deviceID string) {
	delete(m.devices, deviceID)
	if len(m.devices) == 0 {
		delete(n.missed, m.agent.Agent)
	}
}

func (n *Notifier) checkMissedLaterLocked() {
	if n.missedTimer == nil && len(n.missed) > 0 {
		n.missedTimer = n.afterFunc(missedCheckDelay, n.checkMissed)
	}
}

// waitsForActiveLocked reports whether m must still wait because Rekku is
// active on a device. That is always another device, because an active device
// has no missed pushes. The owner can go from the Mac to another device long
// after the push was missed, so the time starts again when Rekku becomes active.
func (n *Notifier) waitsForActiveLocked(m *missedPush, now time.Time) bool {
	start := m.since
	if n.lastActivation.After(start) {
		start = n.lastActivation
	}
	return len(n.active) > 0 && timeLeft(start, now, maxActiveWait) > 0
}

// checkMissed sends the missed pushes that do not wait for an active device, if
// the owner left the Mac. One check of the Mac counts for all agents. As in
// fire, the check runs without the lock, and a push can leave n.missed
// meanwhile.
func (n *Notifier) checkMissed() {
	n.mu.Lock()
	n.missedTimer = nil
	now := n.now()
	missing := map[string]bool{}
	for _, m := range n.missed {
		if !n.waitsForActiveLocked(m, now) {
			maps.Copy(missing, m.devices)
		}
	}
	if len(missing) == 0 {
		n.checkMissedLaterLocked()
		n.mu.Unlock()
		return
	}
	n.mu.Unlock()

	devices := slices.DeleteFunc(deduplicateDevices(n.devices()), func(d pair.Device) bool { return !missing[d.ID] })
	targets := n.wantPush(devices, pushWaiting)

	n.mu.Lock()
	now = n.now()
	var deliveries []delivery
	for _, id := range slices.Sorted(maps.Keys(n.missed)) {
		m := n.missed[id]
		for deviceID := range m.devices {
			if missing[deviceID] && !hasDevice(devices, deviceID) {
				n.forgetMissedLocked(m, deviceID) // no longer paired, or without a token
			}
		}
		if n.waitsForActiveLocked(m, now) {
			continue
		}
		for _, d := range targets {
			if m.devices[d.ID] {
				n.forgetMissedLocked(m, d.ID)
				push := n.addOutgoingLocked(outgoingKey{agent: id, device: d.ID}, pushWaiting, m.agent)
				deliveries = append(deliveries, n.startTryLocked(push, d, now))
			}
		}
	}
	n.checkMissedLaterLocked()
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

// wantPush returns the devices that get a push of kind by their settings. It
// checks at most one time if the owner is away from the Mac.
func (n *Notifier) wantPush(devices []pair.Device, kind pushKind) []pair.Device {
	away := sync.OnceValue(func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), awayCheckTimeout)
		defer cancel()
		return n.isAway(ctx)
	})
	var out []pair.Device
	for _, d := range devices {
		if kind == pushDone && (!d.NotifyDone || n.seesPanel(d)) {
			continue
		}
		if d.NotifyAlways || away() {
			out = append(out, d)
		}
	}
	return out
}

// seesPanel reports whether d shows the Live Activity panel. When the owner
// turns Live Activities off, iOS removes the panel, and the server learns that
// only from the setting.
func (n *Notifier) seesPanel(d pair.Device) bool {
	return d.LiveActivityEnabled && n.showsPanel(d.ID)
}

func (n *Notifier) holdPushLocked(deviceID string, h heldPush) {
	if n.held[deviceID] == nil {
		n.held[deviceID] = map[string]heldPush{}
	}
	n.held[deviceID][h.agent.Agent] = h
}

// holdLocked holds back an outgoing push, because Rekku is active on the
// screen of its device.
func (n *Notifier) holdLocked(p *outgoingPush) {
	n.dropLocked(p)
	n.holdPushLocked(p.key.device, heldPush{kind: p.kind, agent: p.agent})
}

func (n *Notifier) dropLocked(p *outgoingPush) {
	if p.timer != nil {
		p.timer.Stop()
	}
	delete(n.outgoing, p.key)
}

func (n *Notifier) addOutgoingLocked(key outgoingKey, kind pushKind, agent protocol.Agent) *outgoingPush {
	k := pushKey{agent: key.agent, kind: kind}
	if n.cooldowns[k] == nil {
		n.cooldowns[k] = &cooldown{}
	}
	p := &outgoingPush{key: key, kind: kind, agent: agent, cooldown: n.cooldowns[k]}
	n.outgoing[key] = p
	return p
}

func (n *Notifier) tryLaterLocked(p *outgoingPush, delay time.Duration) {
	p.timer = n.afterFunc(delay, func() { n.try(p) })
}

// try sends an outgoing push now, if the device still wants it. As in fire,
// the checks run without the lock, and the push can end or change meanwhile.
func (n *Notifier) try(p *outgoingPush) {
	n.mu.Lock()
	if n.outgoing[p.key] != p {
		n.mu.Unlock()
		return
	}
	p.timer = nil
	n.mu.Unlock()

	device := slices.DeleteFunc(deduplicateDevices(n.devices()), func(d pair.Device) bool { return d.ID != p.key.device })
	targets := n.wantPush(device, p.kind)

	n.mu.Lock()
	switch {
	case n.outgoing[p.key] != p:
		n.mu.Unlock()
		return
	case n.active[p.key.device]:
		n.holdLocked(p)
		n.mu.Unlock()
		return
	case len(targets) == 0:
		n.dropLocked(p)
		if len(device) > 0 && p.kind == pushWaiting {
			n.missLocked(p.key.device, p.agent)
		}
		n.mu.Unlock()
		return
	}
	d := n.startTryLocked(p, targets[0], n.now())
	n.mu.Unlock()
	n.deliver(d)
}

// deliver makes one try of a push and takes its result.
func (n *Notifier) deliver(d delivery) {
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	err := n.send(ctx, d.device, d.notif)
	p := d.push
	attrs := []any{"device", d.device.ID, "agent", p.key.agent, "kind", p.kind}

	n.mu.Lock()
	defer n.mu.Unlock()
	p.cooldown.sending--
	current := n.outgoing[p.key] == p
	if err == nil {
		slog.Debug("APNs push sent", append(attrs, "silent", d.notif.Silent)...)
		p.cooldown.last = n.now()
		if current {
			n.dropLocked(p)
		}
		return
	}
	slog.Warn("APNs push failed", append(attrs, "err", err)...)
	if token := d.device.APNs.Token; !d.notif.Silent && n.lastAudible[token].Equal(d.at) {
		delete(n.lastAudible, token)
	}
	switch {
	case !current:
	case !isTemporary(err) || p.tries >= maxPushTries:
		n.dropLocked(p)
	case n.active[p.key.device]:
		n.holdLocked(p)
	default:
		n.tryLaterLocked(p, pushRetryDelay)
	}
}

// startTryLocked counts a try of p and makes its notification. The caller must
// then call deliver.
func (n *Notifier) startTryLocked(p *outgoingPush, d pair.Device, now time.Time) delivery {
	p.tries++
	p.cooldown.sending++
	maps.DeleteFunc(n.lastAudible, func(_ string, last time.Time) bool { return timeLeft(last, now, soundCooldown) == 0 })
	notif := newNotification(p.kind, p.agent)
	_, heard := n.lastAudible[d.APNs.Token]
	notif.Silent = p.kind.silent() || heard
	if !notif.Silent {
		// If the push fails, deliver takes this back.
		n.lastAudible[d.APNs.Token] = now
	}
	return delivery{push: p, device: d, notif: notif, at: now}
}

func newNotification(kind pushKind, agent protocol.Agent) Notification {
	return Notification{
		Title:      formatTitle(agent.Project, agent.Worktree, agent.Branch),
		Body:       formatBody(kind, agent),
		Agent:      agent.Agent,
		CollapseID: "rekku-" + agent.Agent,
		ThreadID:   formatThreadID(agent.Project),
		Passive:    kind == pushDone,
	}
}

type tokenKey struct {
	token   string
	sandbox bool
}

// deduplicateDevices returns devices with non-empty APNs tokens, keeping only
// the most recently active record when multiple paired entries share the same
// APNs token and environment.
func deduplicateDevices(devices []pair.Device) []pair.Device {
	byToken := make(map[tokenKey]int, len(devices))
	out := make([]pair.Device, 0, len(devices))
	for _, d := range devices {
		if d.APNs.Token == "" {
			continue
		}
		k := tokenKey{token: d.APNs.Token, sandbox: d.APNs.Sandbox}
		if idx, exists := byToken[k]; exists {
			if newerDevice(d, out[idx]) {
				out[idx] = d
			}
			continue
		}
		byToken[k] = len(out)
		out = append(out, d)
	}
	return out
}

func newerDevice(a, b pair.Device) bool {
	if !a.LastSeen.Equal(b.LastSeen) {
		return a.LastSeen.After(b.LastSeen)
	}
	if !a.PairedAt.Equal(b.PairedAt) {
		return a.PairedAt.After(b.PairedAt)
	}
	return true
}

func formatThreadID(project string) string {
	project = strings.TrimSpace(project)
	if project != "" {
		return project
	}
	return "rekku"
}

func formatTitle(project, worktree, branch string) string {
	project = strings.TrimSpace(project)
	worktree = strings.TrimSpace(worktree)
	branch = strings.TrimSpace(branch)

	secondary := ""
	switch {
	case worktree != "" && !strings.EqualFold(worktree, project):
		secondary = worktree
	case branch != "" && !strings.EqualFold(branch, project):
		secondary = branch
	}

	switch {
	case project != "" && secondary != "":
		return project + " · " + secondary
	case project != "":
		return project
	case secondary != "":
		return secondary
	default:
		return "Rekku"
	}
}

func formatBody(kind pushKind, a protocol.Agent) string {
	title := strings.TrimSpace(a.Title)
	redundant := title == "" ||
		strings.EqualFold(title, strings.TrimSpace(a.Project)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Worktree)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Branch))
	if r := []rune(title); len(r) > maxTitleLength {
		title = string(r[:maxTitleLength-1]) + "…"
	}

	if kind != pushWaiting {
		if redundant {
			return "Finished"
		}
		return "Done: " + title
	}
	text, ok := waitingBodies[a.Reason]
	switch {
	case !ok && redundant:
		return "Waiting for your input"
	case !ok:
		return "Needs your input: " + title
	case redundant:
		return text
	default:
		return text + ": " + title
	}
}

var waitingBodies = map[protocol.AgentReason]string{
	protocol.ReasonApproval:     "Needs your approval",
	protocol.ReasonQuestion:     "Has a question",
	protocol.ReasonTurnFailed:   "The last turn failed",
	protocol.ReasonRunLost:      "Stopped unexpectedly",
	protocol.ReasonRateLimited:  "Rate limit reached",
	protocol.ReasonSignedOut:    "Needs a new sign-in",
	protocol.ReasonSetupStopped: "The setup stopped",
}
