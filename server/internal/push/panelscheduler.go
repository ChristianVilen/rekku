package push

import (
	"context"
	"iter"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	// panelDebounce collects the changes of a few seconds into one update,
	// because Apple limits the priority 10 updates for each hour.
	panelDebounce = 3 * time.Second
	// panelProgressDebounce collects frequent working-progress updates (diff
	// counts and subagents) into priority 5 updates so they do not use Apple's
	// hourly priority 10 budget.
	panelProgressDebounce = 60 * time.Second
	// panelHeartbeat is the time from the last send to the next update, also
	// without a change. Keep it shorter than panelStaleAfter.
	panelHeartbeat = 10 * time.Minute
	// panelEndDelay is how long the panel stays after the last agent stops
	// working or waiting.
	panelEndDelay = 10 * time.Minute
	// panelMaxAge ends the panel a little before iOS ends a Live Activity
	// after 8 hours, so that a new panel can take its place.
	panelMaxAge = 7*time.Hour + 50*time.Minute
	// panelRetryDelay is the shortest time between two tries of a failed
	// push.
	panelRetryDelay = time.Minute
	// panelMinInterval is the minimum spacing after a broadcast before the next
	// non-waiting update, and the cooldown after recovering from HTTP 429.
	panelMinInterval = time.Minute
	// panelMaxRateLimitDelay caps exponential backoff on consecutive HTTP 429
	// responses (1m -> 2m -> 4m -> 5m).
	panelMaxRateLimitDelay = 5 * time.Minute
	panelSendTimeout       = 30 * time.Second
	// panelMaxTimer is the longest wait of one timer. Go's timers stop while
	// the Mac sleeps, so a longer one would come late after the wake.
	panelMaxTimer = 30 * time.Second
)

// panelSender makes the APNs requests of the panel, one request for each
// call. *Client is the real one.
type panelSender interface {
	CreatePanelChannel(ctx context.Context, sandbox bool) (string, error)
	StartPanel(ctx context.Context, token string, sandbox bool, channel string, state protocol.PanelState, now time.Time) error
	UpdatePanel(ctx context.Context, channel string, sandbox bool, state protocol.PanelState, now time.Time, urgent bool) error
	EndPanel(ctx context.Context, channel string, sandbox bool, state protocol.PanelState, now time.Time) error
}

// panelDeps connect the scheduler to the clock, the paired devices, APNs,
// and the state directory. Tests replace them.
type panelDeps struct {
	now       func() time.Time
	afterFunc func(time.Duration, func()) stopper
	devices   func() []pair.Device
	// clearToken removes a push-to-start token that APNs refused.
	clearToken func(deviceID, token string)
	sender     panelSender
	load       func() (panelRecord, error)
	save       func(panelRecord) error
}

type panelKind string

const (
	panelNewChannel panelKind = "new channel"
	panelStart      panelKind = "start"
	panelUpdate     panelKind = "update"
	panelEnd        panelKind = "end"
)

// panelChannel is the broadcast channel of an APNs environment.
type panelChannel struct {
	env string
	id  string
}

func (c panelChannel) sandbox() bool { return c.env == environment(true) }

// panelPush is one push of an action. push fills in err, and the ID of a new
// channel.
type panelPush struct {
	device pair.Device // the device of a start
	// channel is the channel of an update or an end, or the channel that a
	// started panel listens to.
	channel panelChannel
	err     error
}

type panelAction struct {
	kind   panelKind
	state  protocol.PanelState
	urgent bool // an update with priority 10
	final  bool // an end of the panel, not only of the panels on some channels
	// pushes has one push for each device of a start, and for each channel
	// of an update or an end. A new channel is one request, and its pushes
	// are the starts that wait for it.
	pushes []panelPush
}

// panelTry is a failed start on a device.
type panelTry struct {
	token string
	at    time.Time
}

// PanelScheduler starts, updates, and ends the Live Activity panel from the
// agent and automation snapshots, and keeps the record of the panel and its
// channels. Only one goroutine at a time sends a push, and it evaluates the
// state again after each push, so a push never overtakes an older one. It is
// safe for concurrent use.
type PanelScheduler struct {
	panelDeps

	mu      sync.Mutex
	closed  bool
	sending bool
	timer   stopper
	timerAt time.Time // when run must evaluate next

	seeded      bool // the first agent snapshot came
	agents      []protocol.Agent
	automations []protocol.AutomationRun
	awakeUntil  int64
	current     protocol.PanelState
	// active is true while an agent works or waits, or an automation run asks,
	// or failed and is not seen. Other automation runs do not count. idleSince
	// is when the last one stopped, or zero while active.
	active    bool
	idleSince time.Time

	// lost is true while the server has no connection to Chasm. resumeAt is
	// when the scheduler goes on after the connection came back, or zero.
	lost     bool
	resumeAt time.Time

	// Only the goroutine that sends saves rec, so that the saves come in
	// order. unsaved tells it that another goroutine changed rec.
	rec     panelRecord
	unsaved bool
	// lastSent is the content that the panels show, or nil if the server
	// does not know it.
	lastSent *protocol.PanelState
	// lastSendAt is when the first panel started, or the last update that
	// reached the panels.
	lastSendAt time.Time
	// lastBroadcastAt is when the last broadcast update or end succeeded. It
	// persists across panel runs because the broadcast channel persists.
	lastBroadcastAt time.Time
	// waitingChangeAt is when a change that needs attention started, or zero.
	waitingChangeAt time.Time
	// changeAt is when the panels started to show old structural content, or zero.
	changeAt time.Time
	// progressChangeAt is when only working progress (diff counts or subagents)
	// changed since lastSent, or zero.
	progressChangeAt time.Time
	// retryAt holds back the next update or end after one failed.
	retryAt time.Time
	// rateLimitedUntil holds back even waiting updates after a 429 recovery so
	// they do not immediately hit 429 again on an empty bucket.
	rateLimitedUntil time.Time
	rateLimitStrikes int
	tried            map[string]panelTry // device ID -> its last failed start
	// turnedOff has the devices that turned Live Activities off while a push
	// was on its way. A start that ends then shows no panel, also if the
	// device turned them on again in the meantime.
	turnedOff map[string]bool
}

// NewPanelScheduler returns a scheduler that sends with client to the
// devices in store, and keeps its record in the state directory dir.
func NewPanelScheduler(client *Client, store *pair.Store, dir string) *PanelScheduler {
	return newPanelScheduler(panelDeps{
		// The monotonic clock of macOS stops while the Mac sleeps, but the
		// phone counts the 8 hours of a Live Activity in real time.
		now:        func() time.Time { return time.Now().Round(0) },
		afterFunc:  func(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) },
		devices:    store.Devices,
		clearToken: store.ClearLiveActivityToken,
		sender:     client,
		load:       func() (panelRecord, error) { return loadPanelRecord(dir) },
		save:       func(r panelRecord) error { return savePanelRecord(filepath.Join(dir, panelRecordFile), r) },
	})
}

func newPanelScheduler(deps panelDeps) *PanelScheduler {
	rec, err := deps.load()
	if err != nil {
		slog.Warn("cannot read or save the panel record", "err", err)
	}
	rec = rec.normalized()
	if rec.Running != nil {
		slog.Info("the panel from before the restart runs on", "started", rec.Running.Started, "devices", len(rec.Running.Devices))
	}
	return &PanelScheduler{panelDeps: deps, rec: rec, tried: map[string]panelTry{}, turnedOff: map[string]bool{}}
}

// HandleAgents takes the latest agent snapshot. It does not wait for a push.
func (s *PanelScheduler) HandleAgents(list []protocol.Agent) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.agents = list
	s.seeded = true
	s.rebuildLocked(s.now())
}

// HandleAutomations takes the latest automation snapshot. It does not wait for
// a push.
func (s *PanelScheduler) HandleAutomations(list []protocol.AutomationRun) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.automations = list
	if s.seeded {
		s.rebuildLocked(s.now())
	}
}

func (s *PanelScheduler) HandleAwake(until int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.awakeUntil == until {
		return
	}
	s.awakeUntil = until
	if s.seeded {
		s.rebuildLocked(s.now())
	}
}

func (s *PanelScheduler) rebuildLocked(now time.Time) {
	state := BuildPanelState(s.agents, s.automations, s.awakeUntil)
	s.current = state
	s.active = state.Waiting > 0 || state.Working > 0
	switch {
	case s.active:
		s.idleSince = time.Time{}
	case s.idleSince.IsZero():
		s.idleSince = now
	}
	s.noteChangeLocked(now)
	s.wakeLocked(now)
}

// SetConnected takes whether the server has a connection to Chasm. Without
// one, the scheduler does not know the agents, so it starts and updates
// nothing. It only ends a panel without active agents, or the panel of a
// removed device. The panels then turn grey at their stale date.
// After the connection comes back, it waits panelDebounce for the new list.
func (s *PanelScheduler) SetConnected(connected bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || connected != s.lost {
		return
	}
	s.lost = !connected
	s.resumeAt = time.Time{}
	if connected {
		s.resumeAt = s.now().Add(panelDebounce)
		s.wakeLocked(s.resumeAt)
	}
}

// ShowsOn reports whether the owner can see the panel on the device. A panel
// that the server does not know gets no updates, so it does not count, also if
// the app reports it.
func (s *PanelScheduler) ShowsOn(deviceID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasPanelLocked(deviceID) && !s.rec.Running.Dismissed[deviceID]
}

// LiveActivityConfigChanged tells the scheduler that a device saved its Live
// Activity configuration. If the panel runs, and the device can show it but
// has none, the scheduler starts the panel on that device. If the device took
// the token of another device ID, or turned Live Activities off, the scheduler
// corrects the record of the panel.
//
// panelShown is what the app reports, or nil if it reports nothing. If the
// owner removed the panel, only the next start for another reason brings it
// back.
func (s *PanelScheduler) LiveActivityConfigChanged(deviceID string, panelShown *bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	// run can come after the next message, and then does not see that the
	// owner turned Live Activities off and on.
	devices := s.devices()
	if s.followDevicesLocked(devices) {
		s.unsaved = true
	}
	if s.sending {
		for _, d := range devices {
			if !d.LiveActivityEnabled {
				s.turnedOff[d.ID] = true
			}
		}
	}
	// Without a panel in the record, the report is from before a start.
	if panelShown != nil && s.hasPanelLocked(deviceID) && s.rec.Running.setDismissed(deviceID, !*panelShown) {
		s.unsaved = true
	}
	s.wakeLocked(s.now())
}

// DeviceRemoved tells the scheduler that the store no longer has the device.
// If the device has a panel, the scheduler ends the panels on its channel,
// because a broadcast end reaches each panel on the channel. Then it starts
// the panel again on the other devices of that channel, while the panel
// runs.
func (s *PanelScheduler) DeviceRemoved(deviceID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.hasPanelLocked(deviceID) {
		s.wakeLocked(s.now())
	}
}

// Close stops the timer. An action that is on its way sends all its pushes, but
// no other action follows. Close does not end the panel.
func (s *PanelScheduler) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// run sends the pushes that are due, one at a time, and then sets the timer
// for the next one.
func (s *PanelScheduler) run() {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The goroutine that sends evaluates again after its push, so it sees
	// what changed in the meantime.
	if s.sending || s.closed {
		return
	}
	// An early evaluation is not harmless: it tries a failed start again
	// before its time.
	if s.now().Before(s.timerAt) {
		s.armLocked(s.timerAt)
		return
	}
	s.sending = true
	for {
		if s.closed {
			break
		}
		devices := s.devices()
		if s.followDevicesLocked(devices) || s.unsaved {
			s.saveLocked()
			continue
		}
		act, ok := s.nextLocked(s.now(), devices)
		if !ok {
			break
		}
		s.sendLocked(act)
	}
	s.sending = false
	s.armLocked(s.nextDeadlineLocked(s.devices()))
}

// sendLocked makes the pushes of act without the lock, and then takes the
// results into the state. The caller holds s.mu and has set s.sending, so no
// other goroutine changes the record, and the saves come in order.
func (s *PanelScheduler) sendLocked(act panelAction) {
	clear(s.turnedOff)
	s.mu.Unlock()
	s.push(&act)
	s.mu.Lock()
	if s.applyLocked(act, s.now()) {
		s.saveLocked()
	}
}

// saveLocked saves the record without the lock, so the caller must read the
// devices again afterwards. The caller holds s.mu and has set s.sending.
func (s *PanelScheduler) saveLocked() {
	rec := s.rec.clone()
	s.unsaved = false
	s.mu.Unlock()
	if err := s.save(rec); err != nil {
		slog.Warn("cannot save the panel record", "err", err)
	}
	s.mu.Lock()
}

// push makes the requests of act and fills in their results. The caller
// does not hold s.mu.
func (s *PanelScheduler) push(act *panelAction) {
	ctx, cancel := context.WithTimeout(context.Background(), panelSendTimeout)
	defer cancel()
	now := s.now()
	if act.kind == panelNewChannel {
		env := act.pushes[0].channel.env
		id, err := s.sender.CreatePanelChannel(ctx, act.pushes[0].channel.sandbox())
		if err != nil {
			slog.Warn("cannot create the panel channel", "environment", env, "err", err)
		} else {
			slog.Info("panel channel created", "environment", env, "channel", id)
		}
		for i := range act.pushes {
			act.pushes[i].channel.id, act.pushes[i].err = id, err
		}
		return
	}
	for i := range act.pushes {
		p := &act.pushes[i]
		ch := p.channel
		switch act.kind {
		case panelStart:
			p.err = s.sender.StartPanel(ctx, p.device.LiveActivity.Token, ch.sandbox(), ch.id, act.state, now)
			if isInvalidToken(p.err) {
				slog.Info("clearing invalid push-to-start token", "device", p.device.ID)
				s.clearToken(p.device.ID, p.device.LiveActivity.Token)
			}
		case panelUpdate:
			p.err = s.sender.UpdatePanel(ctx, ch.id, ch.sandbox(), act.state, now, act.urgent)
		case panelEnd:
			p.err = s.sender.EndPanel(ctx, ch.id, ch.sandbox(), act.state, now)
		}
		logPanelPush(*act, *p)
	}
}

// nextLocked returns the push that is due at now, if any.
func (s *PanelScheduler) nextLocked(now time.Time, devices []pair.Device) (panelAction, bool) {
	if s.closed || !s.seeded {
		return panelAction{}, false
	}
	if !now.Before(s.resumeAt) {
		s.resumeAt = time.Time{}
	}
	paused := s.pausedLocked()
	running := s.rec.Running != nil
	if running {
		// The ends come first, so that a start never goes to a channel that
		// an end then clears.
		final := !now.Before(s.endAtLocked()) && !(paused && s.active)
		ends := s.channelsToEndLocked(devices)
		if final {
			ends = s.shownChannelsLocked()
		}
		if final || len(ends) > 0 {
			if now.Before(s.retryAt) {
				return panelAction{}, false
			}
			return s.channelActionLocked(panelEnd, ends, false, final), true
		}
	}
	if paused {
		return panelAction{}, false
	}
	if running || s.active {
		if targets := s.startTargetsLocked(now, devices); len(targets) > 0 {
			return s.startActionLocked(targets), true
		}
	}
	shown := s.shownChannelsLocked()
	if len(shown) == 0 || now.Before(s.retryAt) {
		return panelAction{}, false
	}
	if !s.waitingChangeAt.IsZero() {
		due := later(s.waitingChangeAt.Add(panelDebounce), s.waitingAtLocked())
		if !now.Before(due) {
			s.waitingChangeAt = time.Time{}
			if s.waitingChangeLocked() {
				s.changeAt, s.progressChangeAt = time.Time{}, time.Time{}
				return s.channelActionLocked(panelUpdate, shown, true, false), true
			}
		} else if s.waitingChangeLocked() {
			return panelAction{}, false
		}
	}
	if !s.changeAt.IsZero() {
		// The heartbeat also waits, because the update comes soon.
		due := later(s.changeAt.Add(panelDebounce), s.routineAtLocked())
		if now.Before(due) {
			return panelAction{}, false
		}
		orig := s.changeAt
		s.changeAt = time.Time{}
		if s.structuralChangeLocked() {
			s.progressChangeAt = time.Time{}
			return s.channelActionLocked(panelUpdate, shown, true, false), true
		}
		if s.unsentLocked() && s.progressChangeAt.IsZero() {
			s.progressChangeAt = orig
		}
	}
	heartbeatDue := !now.Before(s.lastSendAt.Add(panelHeartbeat))
	if !s.progressChangeAt.IsZero() && !heartbeatDue {
		due := later(s.progressChangeAt.Add(panelProgressDebounce), s.routineAtLocked())
		if now.Before(due) {
			return panelAction{}, false
		}
		s.progressChangeAt = time.Time{}
		if s.unsentLocked() {
			return s.channelActionLocked(panelUpdate, shown, s.structuralChangeLocked(), false), true
		}
	}
	if heartbeatDue {
		s.waitingChangeAt, s.changeAt, s.progressChangeAt = time.Time{}, time.Time{}, time.Time{}
		grey := !now.Before(s.lastSendAt.Add(panelStaleAfter))
		// A panel that is grey already needs priority 10, because a locked
		// phone shows a quiet update late.
		return s.channelActionLocked(panelUpdate, shown, grey || s.structuralChangeLocked(), false), true
	}
	return panelAction{}, false
}

// startActionLocked returns the start of the panel on targets, or first the
// creation of a channel that a target needs.
func (s *PanelScheduler) startActionLocked(targets []pair.Device) panelAction {
	pushes := make([]panelPush, 0, len(targets))
	for _, d := range targets {
		env := environment(d.LiveActivity.Sandbox)
		pushes = append(pushes, panelPush{device: d, channel: panelChannel{env: env, id: s.rec.Channels[env]}})
	}
	if i := slices.IndexFunc(pushes, func(p panelPush) bool { return p.channel.id == "" }); i >= 0 {
		env := pushes[i].channel.env
		return panelAction{kind: panelNewChannel, pushes: slices.DeleteFunc(pushes, func(p panelPush) bool { return p.channel.env != env })}
	}
	return panelAction{kind: panelStart, state: s.current, pushes: pushes}
}

func (s *PanelScheduler) channelActionLocked(kind panelKind, channels []panelChannel, urgent, final bool) panelAction {
	act := panelAction{kind: kind, state: s.current, urgent: urgent, final: final}
	for _, ch := range channels {
		act.pushes = append(act.pushes, panelPush{channel: ch})
	}
	return act
}

func (s *PanelScheduler) shownChannelsLocked() []panelChannel {
	if s.rec.Running == nil {
		return nil
	}
	return s.channelsLocked(maps.Values(s.rec.Running.Devices))
}

// channelsToEndLocked returns the channels with a panel that must end before
// the panel ends: the panel of a device that is no longer paired. The other
// panels on such a channel end too, and get a new start.
func (s *PanelScheduler) channelsToEndLocked(devices []pair.Device) []panelChannel {
	var envs []string
	for id, env := range s.rec.Running.Devices {
		if !slices.ContainsFunc(devices, func(d pair.Device) bool { return d.ID == id }) {
			envs = append(envs, env)
		}
	}
	return s.channelsLocked(slices.Values(envs))
}

// channelsLocked returns the channels of the APNs environments envs, each
// one time, in a fixed order.
func (s *PanelScheduler) channelsLocked(envs iter.Seq[string]) []panelChannel {
	var out []panelChannel
	for _, env := range slices.Compact(slices.Sorted(envs)) {
		out = append(out, panelChannel{env: env, id: s.rec.Channels[env]})
	}
	return out
}

// nextDeadlineLocked returns when a push can fall due without a new event,
// or zero if none can.
func (s *PanelScheduler) nextDeadlineLocked(devices []pair.Device) time.Time {
	if s.closed || !s.seeded {
		return time.Time{}
	}
	var next time.Time
	add := func(t time.Time) {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	paused := s.pausedLocked()
	if s.rec.Running != nil {
		if !(paused && s.active) {
			add(later(s.endAtLocked(), s.retryAt))
		}
		// An end that failed is tried again after the wait.
		if len(s.channelsToEndLocked(devices)) > 0 {
			add(s.retryAt)
		}
	}
	if paused {
		add(s.resumeAt)
		return next
	}
	switch {
	case s.rec.shown():
		// A failed start is tried again at the next change or heartbeat.
		switch {
		case !s.waitingChangeAt.IsZero():
			add(later(s.waitingChangeAt.Add(panelDebounce), s.waitingAtLocked()))
		case !s.changeAt.IsZero():
			add(later(s.changeAt.Add(panelDebounce), s.routineAtLocked()))
		case !s.progressChangeAt.IsZero():
			add(later(s.progressChangeAt.Add(panelProgressDebounce), s.routineAtLocked()))
			add(later(s.lastSendAt.Add(panelHeartbeat), s.retryAt))
		default:
			add(later(s.lastSendAt.Add(panelHeartbeat), s.retryAt))
		}
	case s.rec.Running != nil || s.active:
		// No heartbeat runs while no device shows the panel, so a failed
		// start is tried again after the same time.
		for _, d := range devices {
			if t, ok := s.tried[d.ID]; ok && canShowPanel(d) && t.token == d.LiveActivity.Token {
				add(t.at.Add(panelHeartbeat))
			}
		}
	}
	return next
}

// pausedLocked reports whether the agents that the scheduler knows can be
// old, because of a lost connection to Chasm.
func (s *PanelScheduler) pausedLocked() bool {
	return s.lost || !s.resumeAt.IsZero()
}

// endAtLocked returns when the running panel must end: after panelMaxAge, or
// panelEndDelay after the last agent stopped.
func (s *PanelScheduler) endAtLocked() time.Time {
	at := s.rec.Running.Started.Add(panelMaxAge)
	if idle := s.idleSince.Add(panelEndDelay); !s.active && idle.Before(at) {
		at = idle
	}
	return at
}

// startTargetsLocked returns the devices that can show the panel but have
// none. A device whose start failed less than a minute ago with the same
// token waits.
func (s *PanelScheduler) startTargetsLocked(now time.Time, devices []pair.Device) []pair.Device {
	var out []pair.Device
	for _, d := range devices {
		if !canShowPanel(d) || s.hasPanelLocked(d.ID) {
			continue
		}
		if t, ok := s.tried[d.ID]; ok && t.token == d.LiveActivity.Token && now.Before(t.at.Add(panelRetryDelay)) {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (s *PanelScheduler) hasPanelLocked(deviceID string) bool {
	if s.rec.Running == nil {
		return false
	}
	_, ok := s.rec.Running.Devices[deviceID]
	return ok
}

// applyLocked takes the results of act into the state. It reports whether
// the record changed.
func (s *PanelScheduler) applyLocked(act panelAction, now time.Time) bool {
	wasShown := s.rec.shown()
	changed, failed, rateLimited, broadcastSent := false, false, false, false
	var maxRetryAfter time.Duration
	for _, p := range act.pushes {
		lost := isChannelLost(p.err)
		if lost {
			slog.Info("APNs does not know the panel channel; the next start makes a new one", "environment", p.channel.env)
			s.forgetChannelLocked(p.channel.env)
			changed = true
		}
		if p.err == nil && (act.kind == panelUpdate || act.kind == panelEnd) {
			broadcastSent = true
		}
		switch {
		case p.err != nil && (act.kind == panelNewChannel || act.kind == panelStart):
			s.tried[p.device.ID] = panelTry{token: p.device.LiveActivity.Token, at: now}
		case p.err != nil && !lost:
			failed = true
			if isRateLimited(p.err) {
				rateLimited = true
				maxRetryAfter = max(maxRetryAfter, apnsRetryAfter(p.err))
			}
		case act.kind == panelNewChannel:
			s.rec.Channels[p.channel.env] = p.channel.id
			s.rateLimitStrikes = 0
			changed = true
		case act.kind == panelStart:
			delete(s.tried, p.device.ID)
			if s.turnedOff[p.device.ID] {
				continue
			}
			if s.rec.Running == nil {
				s.rec.Running = newPanelRun(now)
			}
			s.rec.Running.Devices[p.device.ID] = p.channel.env
			s.rec.Running.Tokens[p.device.ID] = p.device.LiveActivity.Token
			changed = true
		case act.kind == panelEnd:
			s.dropPanelsLocked(p.channel.env)
			changed = true
		}
	}
	switch {
	case rateLimited:
		s.rateLimitStrikes++
		delay := min(panelRetryDelay<<min(s.rateLimitStrikes-1, 3), panelMaxRateLimitDelay)
		if maxRetryAfter > delay {
			delay = min(maxRetryAfter, panelStaleAfter)
		}
		s.retryAt = now.Add(delay)
	case failed:
		s.retryAt = now.Add(panelRetryDelay)
	case act.kind == panelUpdate:
		state := act.state
		s.lastSent, s.lastSendAt, s.retryAt = &state, now, time.Time{}
		if broadcastSent {
			s.recordBroadcastLocked(now)
		}
	case act.kind == panelEnd:
		s.retryAt = time.Time{}
		if broadcastSent {
			s.recordBroadcastLocked(now)
		}
		if act.final {
			s.rec.Running = nil
			changed = true
		}
	}
	switch {
	case !s.rec.shown():
		s.lastSent, s.lastSendAt = nil, time.Time{}
		s.waitingChangeAt, s.changeAt, s.progressChangeAt, s.retryAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	case !wasShown:
		state := act.state
		s.lastSent, s.lastSendAt = &state, now
		s.waitingChangeAt, s.changeAt, s.progressChangeAt, s.retryAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	}
	s.noteChangeLocked(now)
	return changed
}

func (s *PanelScheduler) recordBroadcastLocked(now time.Time) {
	s.lastBroadcastAt = now
	if s.rateLimitStrikes > 0 {
		s.rateLimitedUntil = now.Add(panelMinInterval)
		s.rateLimitStrikes = 0
	}
}

// forgetChannelLocked removes the channel of env and the panels that listen
// to it, so that the next start makes a new channel.
func (s *PanelScheduler) forgetChannelLocked(env string) {
	delete(s.rec.Channels, env)
	s.dropPanelsLocked(env)
}

func (s *PanelScheduler) dropPanelsLocked(env string) {
	if s.rec.Running != nil {
		s.rec.Running.dropEnv(env)
	}
}

// followDevicesLocked brings the running panel in step with what the devices
// last reported, and reports whether the record changed. A panel moves to the
// device ID that now has its push-to-start token. The record loses the panel of
// a device in two cases: the owner turned Live Activities off, so iOS or the
// app removed it, or the app now uses the other APNs environment, so it needs a
// new start on a channel there.
func (s *PanelScheduler) followDevicesLocked(devices []pair.Device) bool {
	run := s.rec.Running
	if run == nil {
		return false
	}
	changed := false
	for _, d := range devices {
		token := d.LiveActivity.Token
		if old := run.deviceWithToken(token); old != "" && !s.hasPanelLocked(d.ID) {
			slog.Info("the panel moved to a new device ID", "from", old, "to", d.ID)
			run.move(old, d.ID)
			changed = true
		}
		switch {
		case !s.hasPanelLocked(d.ID):
		case !d.LiveActivityEnabled:
			slog.Info("the panel is gone, because Live Activities are off", "device", d.ID)
			run.drop(d.ID)
			changed = true
		case token == "":
			// The environment of a cleared token is not known. The device that
			// now has the token can still take the panel over.
		case environment(d.LiveActivity.Sandbox) != run.Devices[d.ID]:
			slog.Info("Live Activity environment changed; dropping old panel record", "device", d.ID, "from", run.Devices[d.ID], "to", environment(d.LiveActivity.Sandbox))
			run.drop(d.ID)
			changed = true
		case run.Tokens[d.ID] != token:
			run.Tokens[d.ID] = token
			changed = true
		}
	}
	return changed
}

// noteChangeLocked starts the wait for an update when the panels do not show
// the current state.
func (s *PanelScheduler) noteChangeLocked(now time.Time) {
	if !s.rec.shown() || !s.unsentLocked() {
		return
	}
	if s.waitingChangeLocked() && s.waitingChangeAt.IsZero() {
		s.waitingChangeAt = now
	}
	if s.structuralChangeLocked() {
		if s.changeAt.IsZero() {
			s.changeAt = now
		}
		return
	}
	if s.changeAt.IsZero() && s.progressChangeAt.IsZero() {
		s.progressChangeAt = now
	}
}

func (s *PanelScheduler) unsentLocked() bool {
	return s.lastSent == nil || !samePanelState(*s.lastSent, s.current)
}

func (s *PanelScheduler) structuralChangeLocked() bool {
	return s.lastSent == nil || !samePanelStructure(*s.lastSent, s.current)
}

func (s *PanelScheduler) waitingChangeLocked() bool {
	if s.lastSent == nil {
		return s.current.Waiting > 0
	}
	return waitingNeedsAttention(*s.lastSent, s.current)
}

func (s *PanelScheduler) waitingAtLocked() time.Time {
	return later(s.rateLimitedUntil, s.retryAt)
}

func (s *PanelScheduler) routineAtLocked() time.Time {
	if s.lastBroadcastAt.IsZero() {
		return s.retryAt
	}
	return later(s.lastBroadcastAt.Add(panelMinInterval), s.retryAt)
}

// wakeLocked makes run evaluate no later than at. While a push is on its
// way, the goroutine that sends it evaluates afterwards, so no timer is
// needed.
func (s *PanelScheduler) wakeLocked(at time.Time) {
	if s.sending {
		return
	}
	if s.timer != nil && s.timerAt.Before(at) {
		at = s.timerAt
	}
	s.armLocked(at)
}

// armLocked replaces the timer with one for at, or with none if at is zero.
// The timer of a long wait ends early, after panelMaxTimer, and run then sets
// it again.
func (s *PanelScheduler) armLocked(at time.Time) {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.closed || at.IsZero() {
		return
	}
	s.timerAt = at
	s.timer = s.afterFunc(min(max(at.Sub(s.now()), 0), panelMaxTimer), s.run)
}

func logPanelPush(act panelAction, p panelPush) {
	target := p.channel.env + " channel " + p.channel.id
	if act.kind == panelStart {
		target = panelTarget(p.device)
	}
	switch {
	case p.err != nil:
		slog.Warn("panel push failed", "push", act.kind, "target", target, "err", p.err)
	case act.kind == panelUpdate:
		slog.Debug("panel push sent", "push", act.kind, "target", target, "urgent", act.urgent)
	default:
		slog.Info("panel push sent", "push", act.kind, "target", target)
	}
}

func samePanelState(a, b protocol.PanelState) bool {
	return a.Waiting == b.Waiting && a.Working == b.Working && a.Done == b.Done &&
		a.More == b.More && a.AwakeUntil == b.AwakeUntil && slices.Equal(a.Rows, b.Rows)
}

func samePanelStructure(a, b protocol.PanelState) bool {
	return a.Waiting == b.Waiting && a.Working == b.Working && a.Done == b.Done &&
		a.More == b.More && a.AwakeUntil == b.AwakeUntil &&
		slices.EqualFunc(a.Rows, b.Rows, samePanelRowStructure)
}

func samePanelRowStructure(a, b protocol.PanelRow) bool {
	return a.Agent == b.Agent && a.Project == b.Project && a.Branch == b.Branch &&
		a.Status == b.Status && a.Reason == b.Reason && a.Automation == b.Automation &&
		a.Since == b.Since && a.Request == b.Request && a.RequestSummary == b.RequestSummary
}

func waitingNeedsAttention(prev, curr protocol.PanelState) bool {
	if curr.Waiting > prev.Waiting {
		return true
	}
	for _, row := range curr.Rows {
		if row.Status != protocol.AgentWaiting {
			continue
		}
		if !slices.ContainsFunc(prev.Rows, func(old protocol.PanelRow) bool {
			return samePanelRowStructure(old, row)
		}) {
			return true
		}
	}
	return false
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
