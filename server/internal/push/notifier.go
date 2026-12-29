package push

import (
	"cmp"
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
	detailTimeout    = 2 * time.Second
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
	// detail fetches extra push context from Chasm right before sending. It is
	// optional and called without the lock.
	detail func(context.Context, protocol.Agent) PushDetail
	send   func(context.Context, pair.Device, Notification) error
}

// Notifier watches agent and automation transitions and sends APNs pushes to
// paired devices. It is safe for concurrent use.
type Notifier struct {
	notifierDeps

	mu                sync.Mutex
	closed            bool
	seeded            bool
	prevStatus        map[string]protocol.AgentStatus
	seededAutomations bool
	prevAutomations   map[string]bool
	pending           map[string]*pendingPush
	nextSeq           uint64
	outgoing          map[outgoingKey]*outgoingPush
	cooldowns         map[pushKey]*cooldown
	lastAudible       map[string]time.Time // APNs token -> last push with sound
	// active holds the IDs of the devices where Rekku is active on the
	// screen, from their last appState.
	active map[string]bool
	// lastActivation is the last time when Rekku became active on a device.
	lastActivation time.Time
	// held maps device ID -> target ID (agent ID or automation key) -> the push
	// that the device did not get because Rekku was active on its screen. Only
	// an active device has held pushes.
	held map[string]map[string]heldPush
	// missed maps target ID (agent ID or automation key) -> the waiting push
	// that some devices did not get because the owner used the Mac, or because
	// Rekku was active on another device. An active device has no missed pushes.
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

type pushTarget struct {
	id            string
	isAuto        bool
	title         string
	subtitle      string
	body          string
	agentID       string
	collapseID    string
	threadID      string
	category      string
	request       string
	agent         protocol.Agent
	detail        PushDetail
	detailFetched bool
}

func isAutoKey(id string) bool {
	return strings.HasPrefix(id, "auto:")
}

func autoRunKey(id string) string {
	rest, ok := strings.CutPrefix(id, "auto:")
	if !ok {
		return ""
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		return rest[:i]
	}
	return ""
}

func isPushableAutomation(k protocol.AutomationState) bool {
	return k == protocol.AutomationAsks ||
		k == protocol.AutomationFailed ||
		k == protocol.AutomationChanges ||
		k == protocol.AutomationFinding
}

func agentTarget(a protocol.Agent) pushTarget {
	return pushTarget{id: a.Agent, agent: a}
}

func automationTarget(key string, run protocol.AutomationRun) pushTarget {
	chatAgent := ""
	var chatReason protocol.AgentReason
	if run.Chat != nil {
		chatAgent = run.Chat.Agent
		chatReason = run.Chat.Reason
	}
	var subtitle string
	switch run.Kind {
	case protocol.AutomationAsks:
		if chatReason != "" {
			subtitle = waitingReasonLabel(chatReason)
		} else {
			subtitle = "Needs input"
		}
	case protocol.AutomationFailed:
		subtitle = "Automation failed"
	case protocol.AutomationChanges:
		subtitle = "Left changes"
	case protocol.AutomationFinding:
		subtitle = "Automation finding"
	}
	var category, request string
	if run.Kind == protocol.AutomationAsks && run.Chat != nil {
		category, request = notificationAction(pushWaiting, *run.Chat)
	}
	body := capRunes(strings.TrimSpace(run.Summary), maxTitleLength)
	if body == "" {
		body = "Needs your attention"
	}
	return pushTarget{
		id:         key,
		isAuto:     true,
		title:      formatTitle(run.Project, run.Name, ""),
		subtitle:   subtitle,
		body:       body,
		agentID:    chatAgent,
		collapseID: "rekku-auto-" + cmp.Or(run.Run, run.Automation),
		threadID:   formatThreadID(run.Project),
		category:   category,
		request:    request,
	}
}

func (t pushTarget) notification(kind pushKind, now time.Time) Notification {
	if t.isAuto {
		return Notification{
			Title:      t.title,
			Subtitle:   t.subtitle,
			Body:       t.body,
			Agent:      t.agentID,
			CollapseID: t.collapseID,
			ThreadID:   t.threadID,
			Category:   t.category,
			Request:    t.request,
		}
	}
	return newNotification(kind, t.agent, t.detail, now)
}

type pendingPush struct {
	seq    uint64
	kind   pushKind
	target pushTarget
	timer  stopper
	// worked is true if the agent was working before this push and the
	// pushes that it replaced. Only then can it change into a done push.
	worked bool
}

type heldPush struct {
	kind   pushKind
	target pushTarget
}

type missedPush struct {
	target  pushTarget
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
	target   pushTarget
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
	agentID string    // chat agent ID for automation pushes
}

// delivery is one try of a push.
type delivery struct {
	push   *outgoingPush
	device pair.Device
	notif  Notification
	at     time.Time
}

// NewNotifier returns a Notifier that sends pushes via client to devices in
// store. showsPanel reports whether a device has a Live Activity panel. detail
// fetches extra context from Chasm right before a push is sent and may be nil.
func NewNotifier(client *Client, store *pair.Store, showsPanel func(deviceID string) bool, detail func(context.Context, protocol.Agent) PushDetail) *Notifier {
	return newNotifier(notifierDeps{
		// The monotonic clock of macOS stops while the Mac sleeps, so a
		// cooldown must count in wall time.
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
		notifierDeps:    deps,
		prevStatus:      map[string]protocol.AgentStatus{},
		prevAutomations: map[string]bool{},
		pending:         map[string]*pendingPush{},
		outgoing:        map[outgoingKey]*outgoingPush{},
		cooldowns:       map[pushKey]*cooldown{},
		lastAudible:     map[string]time.Time{},
		active:          map[string]bool{},
		held:            map[string]map[string]heldPush{},
		missed:          map[string]*missedPush{},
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
				n.holdPushLocked(deviceID, heldPush{kind: pushWaiting, target: m.target})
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

// ResetAgent cancels the pushes of the agent (and any automation chat pushes
// targeting it) that are not out yet and ends its cooldowns. Call it when the
// owner acts on the agent from Rekku, so that its next push does not wait.
func (n *Notifier) ResetAgent(agentID string) {
	if n == nil || agentID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, p := range n.pending {
		if id == agentID || (p.target.isAuto && p.target.agentID == agentID) {
			p.timer.Stop()
			delete(n.pending, id)
		}
	}
	for _, p := range n.outgoing {
		if p.key.agent == agentID || (p.target.isAuto && p.target.agentID == agentID) {
			n.dropLocked(p)
		}
	}
	for id, m := range n.missed {
		if id == agentID || (m.target.isAuto && m.target.agentID == agentID) {
			delete(n.missed, id)
		}
	}
	for k, c := range n.cooldowns {
		if k.agent == agentID || c.agentID == agentID {
			delete(n.cooldowns, k)
		}
	}
}

// ResetAutomationRun cancels pending, outgoing, missed, held, and cooldown
// state for the given automation run ID after the owner marks it seen.
func (n *Notifier) ResetAutomationRun(runID string) {
	if n == nil || runID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	prefix := "auto:" + runID + ":"
	n.pruneLocked(
		func(id string) bool { return strings.HasPrefix(id, prefix) },
		func(string, pushKind) bool { return false },
		func(string) bool { return false },
	)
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
		p := n.addOutgoingLocked(outgoingKey{agent: id, device: deviceID}, h.kind, h.target)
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
		target := agentTarget(a)

		if m, ok := n.missed[a.Agent]; ok {
			m.target = target
		}
		if p, ok := n.pending[a.Agent]; ok {
			switch {
			case kind == p.kind:
				p.target = target
			case pushes:
				p.timer.Stop()
				delete(n.pending, a.Agent)
				if kind == pushWaiting || p.worked {
					n.scheduleLocked(kind, target, p.worked, now)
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
			n.scheduleLocked(kind, target, worked, now)
		}
	}

	n.pruneLocked(
		func(id string) bool { return !isAutoKey(id) },
		func(id string, kind pushKind) bool { return next[id] == kind.status() },
		func(id string) bool { _, alive := next[id]; return alive },
	)
	n.prevStatus = next
}

// HandleAutomations inspects the latest automation runs and schedules pushes
// when a run newly enters asks, failed, changes, or finding while unseen. The
// first call only seeds the initial snapshot so server startup never blasts
// pushes.
func (n *Notifier) HandleAutomations(list []protocol.AutomationRun) {
	if n == nil {
		return
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	now := n.now()
	next := make(map[string]protocol.AutomationRun, len(list))
	nextKeys := make(map[string]bool, len(list))
	liveRuns := make(map[string]bool, len(list))
	for _, run := range list {
		runKey := cmp.Or(run.Run, run.Automation)
		liveRuns[runKey] = true
		if !isPushableAutomation(run.Kind) || run.Seen {
			continue
		}
		key := "auto:" + runKey + ":" + string(run.Kind)
		next[key] = run
		nextKeys[key] = true
	}

	if !n.seededAutomations {
		n.prevAutomations = nextKeys
		n.seededAutomations = true
		return
	}

	for _, key := range slices.Sorted(maps.Keys(next)) {
		run := next[key]
		target := automationTarget(key, run)
		if m, ok := n.missed[key]; ok {
			m.target = target
		}
		if p, ok := n.pending[key]; ok {
			p.target = target
			continue
		}
		if !n.prevAutomations[key] {
			n.scheduleLocked(pushWaiting, target, false, now)
		}
	}

	n.pruneLocked(
		isAutoKey,
		func(id string, _ pushKind) bool { return nextKeys[id] },
		func(id string) bool { return liveRuns[autoRunKey(id)] },
	)
	n.prevAutomations = nextKeys
}

func (n *Notifier) pruneLocked(match func(id string) bool, keepStatus func(id string, kind pushKind) bool, keepCooldown func(id string) bool) {
	for id, p := range n.pending {
		if match(id) && !keepStatus(id, p.kind) {
			p.timer.Stop()
			delete(n.pending, id)
		}
	}
	for _, p := range n.outgoing {
		if match(p.key.agent) && !keepStatus(p.key.agent, p.kind) {
			n.dropLocked(p)
		}
	}
	for id := range n.missed {
		if match(id) && !keepStatus(id, pushWaiting) {
			delete(n.missed, id)
		}
	}
	for k := range n.cooldowns {
		if match(k.agent) && !keepCooldown(k.agent) {
			delete(n.cooldowns, k)
		}
	}
	for deviceID, held := range n.held {
		for id, h := range held {
			if match(id) && !keepStatus(id, h.kind) {
				delete(held, id)
			}
		}
		if len(held) == 0 {
			delete(n.held, deviceID)
		}
	}
}

func (n *Notifier) stillMatchesLocked(id string, kind pushKind) bool {
	if isAutoKey(id) {
		return n.prevAutomations[id]
	}
	return n.prevStatus[id] == kind.status()
}

func (n *Notifier) scheduleLocked(kind pushKind, target pushTarget, worked bool, now time.Time) {
	id := target.id
	delay := max(kind.dwell(), n.cooldownLeftLocked(pushKey{agent: id, kind: kind}, now))

	n.nextSeq++
	seq := n.nextSeq
	n.pending[id] = &pendingPush{
		seq:    seq,
		kind:   kind,
		target: target,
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
	isAuto := p.target.isAuto
	agent := p.target.agent
	n.mu.Unlock()

	devices := deduplicateDevices(n.devices())
	var targets []pair.Device
	if len(wasActive) == 0 {
		targets = n.wantPush(devices, kind)
	}
	var detail PushDetail
	detailFetched := false
	if len(targets) > 0 && !isAuto {
		detail = n.fetchDetail(agent)
		detailFetched = true
	}

	n.mu.Lock()
	if n.closed || n.pending[id] != p {
		n.mu.Unlock()
		return
	}
	if !n.stillMatchesLocked(id, kind) {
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
	sendTarget := p.target
	if detailFetched {
		sendTarget.detail = detail
		sendTarget.detailFetched = true
	}
	// An appState can arrive while fire works without the lock. A device
	// where Rekku became active gets a held push instead of this one. A
	// device where Rekku left the screen gets nothing, because the app
	// showed the event. The other devices miss the push if Rekku was or is
	// active on any device.
	var deliveries []delivery
	for _, d := range devices {
		switch {
		case n.active[d.ID]:
			n.holdPushLocked(d.ID, heldPush{kind: kind, target: p.target})
		case wasActive[d.ID]:
		case len(n.active) == 0 && hasDevice(targets, d.ID):
			push := n.addOutgoingLocked(outgoingKey{agent: id, device: d.ID}, kind, sendTarget)
			deliveries = append(deliveries, n.startTryLocked(push, d, now))
		case kind == pushWaiting:
			n.missLocked(d.ID, p.target)
		}
	}
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

func (n *Notifier) fetchDetail(agent protocol.Agent) PushDetail {
	if n.detail == nil {
		return PushDetail{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), detailTimeout)
	defer cancel()
	return n.detail(ctx, agent)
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

// missLocked notes that the device did not get the waiting push of the target,
// because the owner uses the Mac, or because Rekku is active on another device.
func (n *Notifier) missLocked(deviceID string, target pushTarget) {
	m := n.missed[target.id]
	if m == nil {
		m = &missedPush{target: target, devices: map[string]bool{}, since: n.now()}
		n.missed[target.id] = m
	}
	m.devices[deviceID] = true
	n.checkMissedLaterLocked()
}

func (n *Notifier) forgetMissedLocked(m *missedPush, deviceID string) {
	delete(m.devices, deviceID)
	if len(m.devices) == 0 {
		delete(n.missed, m.target.id)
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

	var fetched map[string]PushDetail
	if n.detail != nil && len(targets) > 0 {
		n.mu.Lock()
		now = n.now()
		var toFetch []protocol.Agent
		for _, id := range slices.Sorted(maps.Keys(n.missed)) {
			m := n.missed[id]
			if m.target.isAuto || m.target.detailFetched || n.waitsForActiveLocked(m, now) {
				continue
			}
			if slices.ContainsFunc(targets, func(d pair.Device) bool { return m.devices[d.ID] }) {
				toFetch = append(toFetch, m.target.agent)
			}
		}
		n.mu.Unlock()
		if len(toFetch) > 0 {
			fetched = make(map[string]PushDetail, len(toFetch))
			for _, a := range toFetch {
				fetched[a.Agent] = n.fetchDetail(a)
			}
		}
	}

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
		if d, ok := fetched[id]; ok && !m.target.detailFetched {
			m.target.detail = d
			m.target.detailFetched = true
		}
		for _, d := range targets {
			if m.devices[d.ID] {
				n.forgetMissedLocked(m, d.ID)
				push := n.addOutgoingLocked(outgoingKey{agent: id, device: d.ID}, pushWaiting, m.target)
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
	n.held[deviceID][h.target.id] = h
}

// holdLocked holds back an outgoing push, because Rekku is active on the
// screen of its device.
func (n *Notifier) holdLocked(p *outgoingPush) {
	n.dropLocked(p)
	n.holdPushLocked(p.key.device, heldPush{kind: p.kind, target: p.target})
}

func (n *Notifier) dropLocked(p *outgoingPush) {
	if p.timer != nil {
		p.timer.Stop()
	}
	delete(n.outgoing, p.key)
}

func (n *Notifier) addOutgoingLocked(key outgoingKey, kind pushKind, target pushTarget) *outgoingPush {
	k := pushKey{agent: key.agent, kind: kind}
	c := n.cooldowns[k]
	if c == nil {
		c = &cooldown{}
		n.cooldowns[k] = c
	}
	if target.isAuto && target.agentID != "" {
		c.agentID = target.agentID
	}
	p := &outgoingPush{key: key, kind: kind, target: target, cooldown: c}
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
	agent := p.target.agent
	needDetail := !p.target.isAuto && !p.target.detailFetched
	n.mu.Unlock()

	device := slices.DeleteFunc(deduplicateDevices(n.devices()), func(d pair.Device) bool { return d.ID != p.key.device })
	targets := n.wantPush(device, p.kind)
	var detail PushDetail
	detailFetched := false
	if len(targets) > 0 && needDetail {
		detail = n.fetchDetail(agent)
		detailFetched = true
	}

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
			n.missLocked(p.key.device, p.target)
		}
		n.mu.Unlock()
		return
	}
	if detailFetched {
		p.target.detail = detail
		p.target.detailFetched = true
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
	notif := p.target.notification(p.kind, now)
	_, heard := n.lastAudible[d.APNs.Token]
	notif.Silent = p.kind.silent() || heard
	if !notif.Silent {
		// If the push fails, deliver takes this back.
		n.lastAudible[d.APNs.Token] = now
	}
	return delivery{push: p, device: d, notif: notif, at: now}
}
