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
	awayCheckTimeout    = 15 * time.Second
	detailTimeout       = 2 * time.Second
	missedDetailTimeout = 4 * time.Second
	missedDetailWorkers = 4
	sendTimeout         = 15 * time.Second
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
	maxActiveWait    = 5 * time.Minute
	maxPushTextRunes = 200
)

type stopper interface{ Stop() bool }

type notifierDeps struct {
	now       func() time.Time
	afterFunc func(time.Duration, func()) stopper
	isAway    func(context.Context) bool
	devices   func() []pair.Device
	// showsPanel reports whether the device has a Live Activity panel. Called without the lock.
	showsPanel func(deviceID string) bool
	// detail fetches extra push context from Chasm right before sending. Optional; called without the lock.
	detail func(context.Context, protocol.Agent) Detail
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
	active            map[string]bool
	lastActivation    time.Time
	// held maps device ID -> target ID -> push held while Rekku is active on screen.
	held map[string]map[string]heldPush
	// missed maps target ID -> waiting push delayed while the owner is at the Mac or active elsewhere.
	missed      map[string]*missedPush
	missedTimer stopper
}

type pendingPush struct {
	seq    uint64
	kind   pushKind
	target pushTarget
	timer  stopper
	// worked is true if the agent was working before this push and the pushes
	// it replaced. Only then can it turn into a done push.
	worked bool
}

type heldPush struct {
	kind   pushKind
	target pushTarget
}

type missedPush struct {
	target  pushTarget
	devices map[string]bool
	since   time.Time
}

type outgoingKey struct {
	agent  string
	device string
}

type outgoingPush struct {
	key      outgoingKey
	kind     pushKind
	target   pushTarget
	cooldown *cooldown
	tries    int
	// timer starts the next try. It is nil while a try runs.
	timer stopper
}

// cooldown tracks the rate limit for one (agent, kind). If the owner acts
// while a send is in flight, the entry is replaced so the old result updates
// only the old cooldown.
type cooldown struct {
	sending int
	last    time.Time
	agentID string // chat agent ID for automation pushes
}

type delivery struct {
	push   *outgoingPush
	device pair.Device
	notif  Notification
	at     time.Time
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
			// A try in flight holds the push back itself if it fails.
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
		n.missedTimer = nil
	}
}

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
	for deviceID, held := range n.held {
		for id, h := range held {
			if id == agentID || (h.target.isAuto && h.target.agentID == agentID) {
				delete(held, id)
			}
		}
		if len(held) == 0 {
			delete(n.held, deviceID)
		}
	}
	for k, c := range n.cooldowns {
		if k.agent == agentID || c.agentID == agentID {
			delete(n.cooldowns, k)
		}
	}
}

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

// DeviceDisconnected forgets appState for the device and sends any held pushes
// because a dropped socket can leave the app on screen without showing events.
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

// HandleAgents schedules pushes for working->done and non-waiting->waiting
// transitions. The first call only seeds prevStatus.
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

// HandleAutomations schedules pushes when an unseen run enters asks, failed,
// changes, or finding. The first call only seeds prevAutomations.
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

func timeLeft(start, now time.Time, d time.Duration) time.Duration {
	passed := now.Sub(start)
	if passed < 0 {
		return 0
	}
	return max(d-passed, 0)
}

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
	origReqID := agent.OpenRequestID
	origReason := agent.Reason
	n.mu.Unlock()

	devices := deduplicateDevices(n.devices())
	var targets []pair.Device
	if len(wasActive) == 0 {
		targets = n.wantPush(devices, kind)
	}
	var detail Detail
	detailFetched := false
	if len(targets) > 0 && !isAuto {
		detail = n.fetchDetail(context.Background(), agent)
		detailFetched = !detail.empty() || !needsLiveFetch(agent)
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
	if detailFetched && sendTarget.agent.OpenRequestID == origReqID && sendTarget.agent.Reason == origReason {
		sendTarget.detail = detail
		sendTarget.detailFetched = true
	}
	var deliveries []delivery
	for _, d := range devices {
		switch {
		case n.active[d.ID]:
			n.holdPushLocked(d.ID, heldPush{kind: kind, target: sendTarget})
		case wasActive[d.ID]:
		case len(n.active) == 0 && hasDevice(targets, d.ID):
			push := n.addOutgoingLocked(outgoingKey{agent: id, device: d.ID}, kind, sendTarget)
			deliveries = append(deliveries, n.startTryLocked(push, d, now))
		case kind == pushWaiting:
			n.missLocked(d.ID, sendTarget)
		}
	}
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

func (n *Notifier) fetchDetail(ctx context.Context, agent protocol.Agent) Detail {
	if n.detail == nil {
		return Detail{}
	}
	ctx, cancel := context.WithTimeout(ctx, detailTimeout)
	defer cancel()
	return n.detail(ctx, agent)
}

type detailResult struct {
	agent      protocol.Agent
	origReqID  string
	origReason protocol.AgentReason
	detail     Detail
}

func (n *Notifier) fetchDetailsConcurrent(reqs map[string]protocol.Agent) map[string]detailResult {
	ctx, cancel := context.WithTimeout(context.Background(), missedDetailTimeout)
	defer cancel()

	out := make(map[string]detailResult, len(reqs))
	var mu sync.Mutex
	sem := make(chan struct{}, missedDetailWorkers)
	var wg sync.WaitGroup
	for id, agent := range reqs {
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			detail := n.fetchDetail(ctx, agent)
			mu.Lock()
			out[id] = detailResult{
				agent:      agent,
				origReqID:  agent.OpenRequestID,
				origReason: agent.Reason,
				detail:     detail,
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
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

func (n *Notifier) waitsForActiveLocked(m *missedPush, now time.Time) bool {
	start := m.since
	if n.lastActivation.After(start) {
		start = n.lastActivation
	}
	return len(n.active) > 0 && timeLeft(start, now, maxActiveWait) > 0
}

func (n *Notifier) checkMissed() {
	n.mu.Lock()
	n.missedTimer = nil
	if n.closed {
		n.mu.Unlock()
		return
	}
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

	var fetched map[string]detailResult
	if n.detail != nil && len(targets) > 0 {
		n.mu.Lock()
		now = n.now()
		toFetch := map[string]protocol.Agent{}
		for id, m := range n.missed {
			if m.target.isAuto || m.target.detailFetched || n.waitsForActiveLocked(m, now) {
				continue
			}
			if slices.ContainsFunc(targets, func(d pair.Device) bool { return m.devices[d.ID] }) {
				toFetch[id] = m.target.agent
			}
		}
		n.mu.Unlock()
		if len(toFetch) > 0 {
			fetched = n.fetchDetailsConcurrent(toFetch)
		}
	}

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	now = n.now()
	var deliveries []delivery
	for _, id := range slices.Sorted(maps.Keys(n.missed)) {
		m := n.missed[id]
		for deviceID := range m.devices {
			if missing[deviceID] && !hasDevice(devices, deviceID) {
				n.forgetMissedLocked(m, deviceID)
			}
		}
		if n.waitsForActiveLocked(m, now) {
			continue
		}
		if res, ok := fetched[id]; ok && !m.target.detailFetched &&
			m.target.agent.OpenRequestID == res.origReqID && m.target.agent.Reason == res.origReason {
			if !res.detail.empty() || !needsLiveFetch(res.agent) {
				m.target.detail = res.detail
				m.target.detailFetched = true
			}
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

func (n *Notifier) seesPanel(d pair.Device) bool {
	return d.LiveActivityEnabled && n.showsPanel(d.ID)
}

func (n *Notifier) holdPushLocked(deviceID string, h heldPush) {
	if n.held[deviceID] == nil {
		n.held[deviceID] = map[string]heldPush{}
	}
	n.held[deviceID][h.target.id] = h
}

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

func (n *Notifier) try(p *outgoingPush) {
	n.mu.Lock()
	if n.outgoing[p.key] != p {
		n.mu.Unlock()
		return
	}
	p.timer = nil
	agent := p.target.agent
	origReqID := agent.OpenRequestID
	origReason := agent.Reason
	needDetail := !p.target.isAuto && !p.target.detailFetched
	n.mu.Unlock()

	device := slices.DeleteFunc(deduplicateDevices(n.devices()), func(d pair.Device) bool { return d.ID != p.key.device })
	targets := n.wantPush(device, p.kind)
	var detail Detail
	detailFetched := false
	if len(targets) > 0 && needDetail {
		detail = n.fetchDetail(context.Background(), agent)
		detailFetched = !detail.empty() || !needsLiveFetch(agent)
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
	if detailFetched && p.target.agent.OpenRequestID == origReqID && p.target.agent.Reason == origReason {
		p.target.detail = detail
		p.target.detailFetched = true
	}
	d := n.startTryLocked(p, targets[0], n.now())
	n.mu.Unlock()
	n.deliver(d)
}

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

func (n *Notifier) startTryLocked(p *outgoingPush, d pair.Device, now time.Time) delivery {
	p.tries++
	p.cooldown.sending++
	maps.DeleteFunc(n.lastAudible, func(_ string, last time.Time) bool { return timeLeft(last, now, soundCooldown) == 0 })
	notif := p.target.notification(p.kind, now)
	_, heard := n.lastAudible[d.APNs.Token]
	notif.Silent = p.kind.silent() || heard
	if !notif.Silent {
		n.lastAudible[d.APNs.Token] = now
	}
	return delivery{push: p, device: d, notif: notif, at: now}
}
