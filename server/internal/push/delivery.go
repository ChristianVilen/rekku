package push

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"rekku/internal/pair"
)

const (
	awayCheckTimeout    = 15 * time.Second
	detailTimeout       = 2 * time.Second
	missedDetailTimeout = 4 * time.Second
	missedDetailWorkers = 4
	sendTimeout         = 15 * time.Second
	// A push that fails for a short time, for example because the Mac just
	// woke up, goes out again after pushRetryDelay, for about 10 minutes.
	pushRetryDelay    = 30 * time.Second
	maxPushRetryDelay = 5 * time.Minute
	maxPushTries      = 20
	// sendingWait is the wait of a new push while an earlier one of the same
	// agent and kind is on its way, because its result sets the cooldown.
	sendingWait = time.Second
	// After a push with sound, the other pushes to the same token are silent
	// for this long.
	soundCooldown = 30 * time.Second
	// missedCheckDelay is the time between two checks if a missed push can go
	// out, while an agent waits and a device did not get the push.
	missedCheckDelay = 30 * time.Second
	// maxActiveWait is the longest time that a missed push waits because Rekku
	// is active on another device. It counts from the push or from the last
	// time that a device became active, whichever is later. Without it, an
	// iPad that stays open would silence the iPhone.
	maxActiveWait = 5 * time.Minute
	// reconnectWait is the time that a device has to come back after its
	// connection closed with the app on screen, before its held pushes go out.
	reconnectWait = 8 * time.Second
)

// push is the push for the last event of one target. It waits until the event
// settles, and only then finds out which devices get it. It stays without
// copies when no device needs it any more, until the event is over.
type push struct {
	target pushTarget
	kind   pushKind
	since  time.Time // when the event came
	// worked is true if the agent was working before this push and the pushes
	// it replaced. Only then can it turn into a done push.
	worked bool
	timer  stopper                // ends the settle time
	copies map[string]*deviceCopy // by device ID, nil while the event settles
}

func (p *push) settling() bool {
	return p != nil && p.copies == nil
}

type copyState int

const (
	copySending  copyState = iota // a try is running
	copyRetrying                  // the timer starts the next try
	copyHeld                      // Rekku is on screen on the device
	copyMissed                    // the owner is at the Mac, or active on another device
)

// deviceCopy is the copy of a push for one device, until the device got it or
// does not need it.
type deviceCopy struct {
	push        *push
	device      string
	state       copyState
	tries       int
	timer       stopper   // only in copyRetrying
	missedSince time.Time // only in copyMissed
}

// cooldown is the rate limit of one agent and push kind. An action of the
// owner removes it from the map, so a send that is on its way changes only the
// old one.
type cooldown struct {
	target  pushTarget
	sending int
	last    time.Time
}

type delivery struct {
	copy     *deviceCopy
	device   pair.Device
	notif    Notification
	at       time.Time
	cooldown *cooldown
}

// scheduleLocked starts the push for a new event. It replaces the push for the
// last event of the target, which some devices maybe did not get.
func (n *Notifier) scheduleLocked(target pushTarget, kind pushKind, worked bool) {
	if old := n.pushes[target.id]; old != nil {
		n.cancelLocked(old)
	}
	p := &push{target: target, kind: kind, since: n.now(), worked: worked}
	n.pushes[target.id] = p
	n.armLocked(p)
}

func (n *Notifier) cancelLocked(p *push) {
	if p.timer != nil {
		p.timer.Stop()
	}
	for _, c := range p.copies {
		c.stopTimer()
	}
	delete(n.pushes, p.target.id)
}

func (n *Notifier) cancelMatchingLocked(matches func(*push) bool) {
	for _, p := range n.pushes {
		if matches(p) {
			n.cancelLocked(p)
		}
	}
}

// armLocked makes p fire after its dwell and the cooldown.
func (n *Notifier) armLocked(p *push) {
	if p.timer != nil {
		p.timer.Stop()
	}
	now := n.now()
	delay := max(timeLeft(p.since, now, p.kind.dwell()), n.cooldownLeftLocked(p, now))
	p.timer = n.afterFunc(delay, func() { n.fire(p) })
}

func (n *Notifier) cooldownLeftLocked(p *push, now time.Time) time.Duration {
	c := n.cooldowns[p.key()]
	switch {
	case c == nil:
		return 0
	case c.sending > 0:
		return sendingWait
	case c.last.IsZero():
		return 0
	default:
		return timeLeft(c.last, now, p.kind.cooldown())
	}
}

func (p *push) key() pushKey {
	return pushKey{agent: p.target.id, kind: p.kind}
}

func timeLeft(start, now time.Time, d time.Duration) time.Duration {
	passed := now.Sub(start)
	if passed < 0 {
		return 0
	}
	return max(d-passed, 0)
}

func (n *Notifier) fire(p *push) {
	n.mu.Lock()
	if n.pushes[p.target.id] != p || !p.settling() {
		n.mu.Unlock()
		return
	}
	target := p.target
	wasActive := maps.Clone(n.active)
	n.mu.Unlock()

	devices := n.pushDevices(wasActive)
	var targets []pair.Device
	if len(wasActive) == 0 {
		targets = n.wantPush(devices, p.kind)
	}
	var fetched detailFetch
	if len(targets) > 0 {
		fetched = n.fetchDetail(context.Background(), target)
	}

	n.mu.Lock()
	if n.pushes[p.target.id] != p || !p.settling() {
		n.mu.Unlock()
		return
	}
	if n.cooldownLeftLocked(p, n.now()) > 0 {
		n.armLocked(p)
		n.mu.Unlock()
		return
	}
	p.target.applyDetail(fetched)
	p.copies = map[string]*deviceCopy{}
	var deliveries []delivery
	for _, d := range devices {
		switch {
		case n.active[d.ID]:
			n.setCopyLocked(p, d.ID, copyHeld)
		case wasActive[d.ID]:
		case len(n.active) == 0 && hasDevice(targets, d.ID):
			deliveries = append(deliveries, n.startTryLocked(n.setCopyLocked(p, d.ID, copySending), d))
		case p.kind == pushWaiting:
			n.missLocked(p, d.ID)
		}
	}
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

// setCopyLocked gives the device a new copy of p. A try that is on its way for
// the old copy changes nothing when it ends.
func (n *Notifier) setCopyLocked(p *push, deviceID string, state copyState) *deviceCopy {
	if old := p.copies[deviceID]; old != nil {
		old.stopTimer()
	}
	c := &deviceCopy{push: p, device: deviceID, state: state}
	p.copies[deviceID] = c
	return c
}

func (n *Notifier) isCurrentLocked(c *deviceCopy) bool {
	return n.pushes[c.push.target.id] == c.push && c.push.copies[c.device] == c
}

func (c *deviceCopy) stopTimer() {
	if c.timer != nil {
		c.timer.Stop()
	}
}

func (n *Notifier) missLocked(p *push, deviceID string) {
	n.setCopyLocked(p, deviceID, copyMissed).missedSince = n.now()
	n.checkMissedLaterLocked()
}

func (n *Notifier) checkMissedLaterLocked() {
	if n.missedTimer == nil && len(n.missedLocked()) > 0 {
		n.missedTimer = n.afterFunc(missedCheckDelay, n.checkMissed)
	}
}

// missedLocked returns the missed copies, ordered by target.
func (n *Notifier) missedLocked() []*deviceCopy {
	var out []*deviceCopy
	for _, id := range slices.Sorted(maps.Keys(n.pushes)) {
		for _, c := range n.pushes[id].copies {
			if c.state == copyMissed {
				out = append(out, c)
			}
		}
	}
	return out
}

// dueLocked returns the missed copies that do not wait for an active device.
func (n *Notifier) dueLocked() []*deviceCopy {
	now := n.now()
	return slices.DeleteFunc(n.missedLocked(), func(c *deviceCopy) bool {
		start := c.missedSince
		if n.lastActivation.After(start) {
			start = n.lastActivation
		}
		return len(n.active) > 0 && timeLeft(start, now, maxActiveWait) > 0
	})
}

func (n *Notifier) checkMissed() {
	n.mu.Lock()
	n.missedTimer = nil
	missing := map[string]bool{}
	for _, c := range n.dueLocked() {
		missing[c.device] = true
	}
	if len(missing) == 0 {
		n.checkMissedLaterLocked()
		n.mu.Unlock()
		return
	}
	n.mu.Unlock()

	devices := slices.DeleteFunc(n.pushDevices(nil), func(d pair.Device) bool { return !missing[d.ID] })
	targets := n.wantPush(devices, pushWaiting)

	n.mu.Lock()
	toFetch := map[string]pushTarget{}
	for _, c := range n.dueLocked() {
		if hasDevice(targets, c.device) {
			toFetch[c.push.target.id] = c.push.target
		}
	}
	n.mu.Unlock()
	fetched := n.fetchDetails(toFetch)

	n.mu.Lock()
	var deliveries []delivery
	for _, c := range n.dueLocked() {
		if i := slices.IndexFunc(targets, func(d pair.Device) bool { return d.ID == c.device }); i >= 0 {
			c.push.target.applyDetail(fetched[c.push.target.id])
			sending := n.setCopyLocked(c.push, c.device, copySending)
			deliveries = append(deliveries, n.startTryLocked(sending, targets[i]))
		} else if missing[c.device] && !hasDevice(devices, c.device) {
			delete(c.push.copies, c.device)
		}
	}
	n.checkMissedLaterLocked()
	n.mu.Unlock()
	n.deliverAll(deliveries)
}

type detailFetch struct {
	target pushTarget
	detail Detail
}

// fetchDetail gets the detail of an agent from Chasm if the target needs it.
func (n *Notifier) fetchDetail(ctx context.Context, target pushTarget) detailFetch {
	if n.detail == nil || target.isAuto || target.detailFetched {
		return detailFetch{}
	}
	ctx, cancel := context.WithTimeout(ctx, detailTimeout)
	defer cancel()
	return detailFetch{target: target, detail: n.detail(ctx, target.agent)}
}

func (n *Notifier) fetchDetails(targets map[string]pushTarget) map[string]detailFetch {
	ctx, cancel := context.WithTimeout(context.Background(), missedDetailTimeout)
	defer cancel()

	out := make(map[string]detailFetch, len(targets))
	var mu sync.Mutex
	sem := make(chan struct{}, missedDetailWorkers)
	var wg sync.WaitGroup
	for id, target := range targets {
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			res := n.fetchDetail(ctx, target)
			mu.Lock()
			out[id] = res
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// pushDevices returns the paired devices that can get a push.
func (n *Notifier) pushDevices(active map[string]bool) []pair.Device {
	now := n.now()
	return slices.DeleteFunc(n.devices(), func(d pair.Device) bool {
		return d.APNs.Token == "" || (!active[d.ID] && !deviceEligibleForPush(d, now))
	})
}

func hasDevice(devices []pair.Device, id string) bool {
	return slices.ContainsFunc(devices, func(d pair.Device) bool { return d.ID == id })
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

func (n *Notifier) tryLaterLocked(c *deviceCopy, delay time.Duration) {
	c.state = copyRetrying
	c.timer = n.afterFunc(delay, func() { n.try(c) })
}

func (n *Notifier) try(c *deviceCopy) {
	p := c.push
	n.mu.Lock()
	if !n.isCurrentLocked(c) {
		n.mu.Unlock()
		return
	}
	c.state = copySending
	target := p.target
	n.mu.Unlock()

	device := slices.DeleteFunc(n.pushDevices(nil), func(d pair.Device) bool { return d.ID != c.device })
	targets := n.wantPush(device, p.kind)
	var fetched detailFetch
	if len(targets) > 0 {
		fetched = n.fetchDetail(context.Background(), target)
	}

	n.mu.Lock()
	switch {
	case !n.isCurrentLocked(c):
	case n.active[c.device]:
		n.setCopyLocked(p, c.device, copyHeld)
	case len(targets) > 0:
		p.target.applyDetail(fetched)
		d := n.startTryLocked(c, targets[0])
		n.mu.Unlock()
		n.deliver(d)
		return
	case len(device) > 0 && p.kind == pushWaiting:
		n.missLocked(p, c.device)
	default:
		delete(p.copies, c.device)
	}
	n.mu.Unlock()
}

func (n *Notifier) startTryLocked(c *deviceCopy, d pair.Device) delivery {
	p, now := c.push, n.now()
	c.tries++
	cool := n.cooldowns[p.key()]
	if cool == nil {
		cool = &cooldown{}
		n.cooldowns[p.key()] = cool
	}
	cool.target = p.target
	cool.sending++
	maps.DeleteFunc(n.lastAudible, func(_ string, last time.Time) bool { return timeLeft(last, now, soundCooldown) == 0 })
	notif := p.target.notification(p.kind, now)
	_, heard := n.lastAudible[d.APNs.Token]
	notif.Silent = p.kind.silent() || heard
	if !notif.Silent {
		n.lastAudible[d.APNs.Token] = now
	}
	return delivery{copy: c, device: d, notif: notif, at: now, cooldown: cool}
}

func (n *Notifier) deliverAll(deliveries []delivery) {
	var wg sync.WaitGroup
	for _, d := range deliveries {
		wg.Go(func() { n.deliver(d) })
	}
	wg.Wait()
}

func (n *Notifier) deliver(d delivery) {
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	err := n.send(ctx, d.device, d.notif)
	c := d.copy

	n.mu.Lock()
	defer n.mu.Unlock()
	attrs := []any{"device", d.device.ID, "agent", c.push.target.id, "kind", c.push.kind}
	d.cooldown.sending--
	current := n.isCurrentLocked(c)
	if err == nil {
		slog.Debug("APNs push sent", append(attrs, "silent", d.notif.Silent)...)
		d.cooldown.last = n.now()
		if current {
			delete(c.push.copies, c.device)
		}
		return
	}
	slog.Warn("APNs push failed", append(attrs, "err", err)...)
	if token := d.device.APNs.Token; !d.notif.Silent && n.lastAudible[token].Equal(d.at) {
		delete(n.lastAudible, token)
	}
	switch {
	case !current:
	case !isTemporary(err) || c.tries >= maxPushTries:
		delete(c.push.copies, c.device)
	case n.active[c.device]:
		n.setCopyLocked(c.push, c.device, copyHeld)
	default:
		delay := pushRetryDelay
		if ra := apnsRetryAfter(err); ra > delay {
			delay = min(ra, maxPushRetryDelay)
		}
		n.tryLaterLocked(c, delay)
	}
}
