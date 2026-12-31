package api

import (
	"log/slog"
	"strings"
	"time"

	"rekku/internal/protocol"
)

const (
	// maxAwakeSeconds is the longest manual keep-awake timer (24 hours).
	maxAwakeSeconds = 86400
	// maxAPNsTokenLength is the longest accepted APNs hex token.
	maxAPNsTokenLength = 256
)

func (c *conn) setAwakeReq(m protocol.SetAwake) {
	if m.Seconds < 0 || m.Seconds > maxAwakeSeconds {
		c.replyError(&m.ID, protocol.ErrorBadMessage, "Keep-awake seconds must be between 0 and 86400.")
		return
	}
	if c.hub.power != nil {
		c.hub.power.SetManual(time.Duration(m.Seconds) * time.Second)
	}
	c.replyOK(m.ID)
}

func (c *conn) pushConfigReq(m protocol.PushConfig) {
	if !isValidHexToken(m.Token) {
		c.replyError(&m.ID, protocol.ErrorBadMessage, "The APNs token must be hexadecimal and at most 256 characters.")
		return
	}
	if err := c.store.SetPushConfig(c.device, strings.ToLower(m.Token), m.Sandbox, m.NotifyAlways, m.NotifyDone); err != nil {
		slog.Warn("pushConfig save failed", "device", c.device, "err", err)
		c.replyError(&m.ID, protocol.ErrorServer, "The server could not save the push settings.")
		return
	}
	c.replyOK(m.ID)
}

func (c *conn) liveActivityConfigReq(m protocol.LiveActivityConfig) {
	if !isValidHexToken(m.Token) {
		c.replyError(&m.ID, protocol.ErrorBadMessage, "The push-to-start token must be hexadecimal and at most 256 characters.")
		return
	}
	if err := c.store.SetLiveActivityConfig(c.device, strings.ToLower(m.Token), m.Sandbox, m.Enabled); err != nil {
		slog.Warn("liveActivityConfig save failed", "device", c.device, "err", err)
		c.replyError(&m.ID, protocol.ErrorServer, "The server could not save the Live Activity settings.")
		return
	}
	c.hub.liveActivityConfigChanged(c.device, m.PanelShown)
	c.replyOK(m.ID)
}

func (c *conn) appStateReq(m protocol.AppState) {
	switch {
	case m.Closed:
		if err := c.store.SetAppClosed(c.device, true); err != nil {
			slog.Warn("appState closed save failed", "device", c.device, "err", err)
		}
		c.hub.setDeviceClosed(c.device)
	case m.Active:
		if err := c.store.RecordActivity(c.device); err != nil {
			slog.Warn("appState active save failed", "device", c.device, "err", err)
		}
		c.hub.setDeviceActive(c.device, true)
	default:
		c.store.TouchLastSeen(c.device)
		c.hub.setDeviceActive(c.device, false)
	}
	c.replyOK(m.ID)
}

func isValidHexToken(token string) bool {
	if len(token) > maxAPNsTokenLength || len(token)%2 != 0 {
		return false
	}
	for i := range len(token) {
		b := token[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
			return false
		}
	}
	return true
}
