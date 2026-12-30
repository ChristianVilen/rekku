package push

import (
	"time"

	"rekku/internal/protocol"
)

// panelPace tracks per-environment broadcast pacing, retry backoff, and HTTP
// 429 strikes. Kept in memory across panel runs because the broadcast channel
// is reused.
type panelPace struct {
	lastBroadcastAt  time.Time
	retryUntil       time.Time
	rateLimitStrikes int
}

type panelPacer map[string]panelPace

func expireStrikes(pace *panelPace, now time.Time) {
	if pace.rateLimitStrikes > 0 && !now.Before(pace.retryUntil.Add(panelMinInterval)) {
		pace.rateLimitStrikes = 0
	}
}

func (p panelPacer) recordFailure(env string, err error, now time.Time) {
	pace := p[env]
	expireStrikes(&pace, now)
	delay := panelRetryDelay
	if isRateLimited(err) {
		pace.rateLimitStrikes++
		delay = min(panelRetryDelay<<min(pace.rateLimitStrikes-1, 10), panelMaxRateLimitDelay)
	}
	if ra := apnsRetryAfter(err); ra > delay {
		delay = min(ra, panelStaleAfter)
	}
	pace.retryUntil = later(pace.retryUntil, now.Add(delay))
	p[env] = pace
}

func (p panelPacer) recordSuccess(env string, now time.Time) {
	pace := p[env]
	expireStrikes(&pace, now)
	pace.lastBroadcastAt = now
	if pace.rateLimitStrikes > 0 {
		pace.retryUntil = now.Add(panelMinInterval)
		pace.rateLimitStrikes = 0
	} else {
		pace.retryUntil = time.Time{}
	}
	p[env] = pace
}

func (p panelPacer) forget(env string) {
	delete(p, env)
}

func (p panelPacer) waitingFloor(channels []panelChannel) time.Time {
	var at time.Time
	for _, ch := range channels {
		at = later(at, p[ch.env].retryUntil)
	}
	return at
}

func (p panelPacer) routineFloor(channels []panelChannel) time.Time {
	at := p.waitingFloor(channels)
	for _, ch := range channels {
		if last := p[ch.env].lastBroadcastAt; !last.IsZero() {
			at = later(at, last.Add(panelMinInterval))
		}
	}
	return at
}

type panelChanges struct {
	waitingAt    time.Time
	structuralAt time.Time
	progressAt   time.Time
}

func (c *panelChanges) clear() {
	*c = panelChanges{}
}

func (c *panelChanges) note(now time.Time, shown bool, lastSent *protocol.PanelState, current protocol.PanelState) {
	if !shown || (lastSent != nil && samePanelState(*lastSent, current)) {
		c.clear()
		return
	}
	waiting := current.Waiting > 0
	if lastSent != nil {
		waiting = waitingNeedsAttention(*lastSent, current)
	}
	if waiting {
		if c.waitingAt.IsZero() {
			c.waitingAt = now
		}
	} else {
		c.waitingAt = time.Time{}
	}
	if lastSent == nil || !samePanelStructure(*lastSent, current) {
		if c.structuralAt.IsZero() {
			c.structuralAt = now
		}
		return
	}
	if c.progressAt.IsZero() {
		if !c.structuralAt.IsZero() {
			c.progressAt = c.structuralAt
		} else {
			c.progressAt = now
		}
	}
	c.structuralAt = time.Time{}
}

// nextUpdate returns when the next panel update is due and whether it is urgent.
func (c panelChanges) nextUpdate(lastSendAt time.Time, pacer panelPacer, channels []panelChannel) (time.Time, bool) {
	waitingFloor := pacer.waitingFloor(channels)
	if !c.waitingAt.IsZero() {
		return later(c.waitingAt.Add(panelDebounce), waitingFloor), true
	}
	routineFloor := pacer.routineFloor(channels)
	if !c.structuralAt.IsZero() {
		return later(c.structuralAt.Add(panelDebounce), routineFloor), true
	}
	var heartbeatDue time.Time
	if !lastSendAt.IsZero() {
		heartbeatDue = later(lastSendAt.Add(panelHeartbeat), routineFloor)
	}
	if !c.progressAt.IsZero() {
		due := later(c.progressAt.Add(panelProgressDebounce), routineFloor)
		if !heartbeatDue.IsZero() && heartbeatDue.Before(due) {
			return heartbeatDue, false
		}
		return due, false
	}
	return heartbeatDue, false
}
