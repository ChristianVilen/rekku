package push

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"rekku/internal/protocol"
)

const (
	apnsManageProdHost    = "https://api-manage-broadcast.push.apple.com:2196"
	apnsManageSandboxHost = "https://api-manage-broadcast.sandbox.push.apple.com:2195"
	// panelAttributesType is the name of AgentPanelAttributes in
	// ios/Shared/AgentPanelAttributes.swift. Keep the two the same.
	panelAttributesType = "AgentPanelAttributes"
	panelStaleAfter     = 15 * time.Minute
	// panelEndExpiry is how long APNs keeps an end for a phone that is
	// offline. It is the longest that a panel can run.
	panelEndExpiry = 8 * time.Hour
)

type liveActivityPayload struct {
	APS liveActivityAPS `json:"aps"`
}

type liveActivityAPS struct {
	Timestamp        int64               `json:"timestamp"`
	Event            string              `json:"event"`
	ContentState     protocol.PanelState `json:"content-state"`
	StaleDate        int64               `json:"stale-date,omitempty"`
	DismissalDate    int64               `json:"dismissal-date,omitempty"`
	AttributesType   string              `json:"attributes-type,omitempty"`
	Attributes       *struct{}           `json:"attributes,omitempty"`
	InputPushChannel string              `json:"input-push-channel,omitempty"`
	Alert            *apnsAlert          `json:"alert,omitempty"`
}

// StartPanel starts the panel on one device with a push to its push-to-start
// token. The panel then takes its updates from the broadcast channel.
func (c *Client) StartPanel(ctx context.Context, token string, sandbox bool, channel string, state protocol.PanelState, now time.Time) error {
	alert := panelStartAlert(state)
	payload := liveActivityPayload{APS: liveActivityAPS{
		Timestamp:        now.Unix(),
		Event:            "start",
		ContentState:     state,
		StaleDate:        now.Add(panelStaleAfter).Unix(),
		AttributesType:   panelAttributesType,
		Attributes:       &struct{}{},
		InputPushChannel: channel,
		// APNs requires an alert in a start push. It has no sound, because
		// the panel never makes a sound.
		Alert: &alert,
	}}
	header := http.Header{}
	header.Set("apns-topic", c.topic+".push-type.liveactivity")
	header.Set("apns-push-type", "liveactivity")
	header.Set("apns-priority", "10")
	body, err := fitPanelPayload(payload)
	if err != nil {
		return err
	}
	_, err = c.postBytes(ctx, c.deviceHost(sandbox)+"/3/device/"+token, header, body)
	return err
}

// CreatePanelChannel creates a broadcast channel that stores the most recent
// message for a phone that is offline, and returns the channel ID.
func (c *Client) CreatePanelChannel(ctx context.Context, sandbox bool) (string, error) {
	host := apnsManageProdHost
	if sandbox {
		host = apnsManageSandboxHost
	}
	body := struct {
		MessageStoragePolicy int    `json:"message-storage-policy"`
		PushType             string `json:"push-type"`
	}{MessageStoragePolicy: 1, PushType: "LiveActivity"}
	header, err := c.post(ctx, host+"/1/apps/"+c.topic+"/channels", nil, body)
	if err != nil {
		return "", err
	}
	channel := header.Get("apns-channel-id")
	if channel == "" {
		return "", errors.New("APNs created a channel but sent no apns-channel-id")
	}
	return channel, nil
}

// UpdatePanel sends state to each panel on the channel. An urgent update has
// priority 10, which APNs delivers at once; it counts against the hourly
// update budget.
func (c *Client) UpdatePanel(ctx context.Context, channel string, sandbox bool, state protocol.PanelState, now time.Time, urgent bool) error {
	stale := now.Add(panelStaleAfter)
	aps := liveActivityAPS{
		Timestamp:    now.Unix(),
		Event:        "update",
		ContentState: state,
		StaleDate:    stale.Unix(),
	}
	// Priority 5 does not count against the hourly update budget. An update
	// that arrives after its stale date shows old content, so APNs keeps it
	// only until then.
	priority := "5"
	if urgent {
		priority = "10"
	}
	return c.broadcast(ctx, channel, sandbox, aps, priority, stale)
}

// EndPanel ends each panel on the channel with state as the last content,
// and removes it from the lock screen at once.
func (c *Client) EndPanel(ctx context.Context, channel string, sandbox bool, state protocol.PanelState, now time.Time) error {
	aps := liveActivityAPS{
		Timestamp:    now.Unix(),
		Event:        "end",
		ContentState: state,
		// A dismissal date in the past removes the ended panel at once.
		DismissalDate: now.Unix(),
	}
	return c.broadcast(ctx, channel, sandbox, aps, "10", now.Add(panelEndExpiry))
}

func (c *Client) broadcast(ctx context.Context, channel string, sandbox bool, aps liveActivityAPS, priority string, expires time.Time) error {
	header := http.Header{}
	header.Set("apns-channel-id", channel)
	header.Set("apns-push-type", "liveactivity")
	header.Set("apns-priority", priority)
	header.Set("apns-expiration", strconv.FormatInt(expires.Unix(), 10))
	body, err := fitPanelPayload(liveActivityPayload{APS: aps})
	if err != nil {
		return err
	}
	_, err = c.postBytes(ctx, c.deviceHost(sandbox)+"/4/broadcasts/apps/"+c.topic, header, body)
	return err
}

func fitPanelPayload(p liveActivityPayload) ([]byte, error) {
	p.APS.ContentState.Rows = slices.Clone(p.APS.ContentState.Rows)
	rowFields := func(get func(*protocol.PanelRow) *string) func() bool {
		fields := make([]*string, len(p.APS.ContentState.Rows))
		for i := range p.APS.ContentState.Rows {
			fields[i] = get(&p.APS.ContentState.Rows[i])
		}
		return shrinkStrings(fields...)
	}
	steps := []func() bool{
		rowFields(func(r *protocol.PanelRow) *string { return &r.RequestSummary }),
	}
	if p.APS.Alert != nil {
		alert := *p.APS.Alert
		p.APS.Alert = &alert
		steps = append(steps,
			shrinkStrings(&alert.Body),
			shrinkStrings(&alert.Subtitle),
			shrinkStrings(&alert.Title),
		)
	}
	steps = append(steps,
		rowFields(func(r *protocol.PanelRow) *string { return &r.Branch }),
		rowFields(func(r *protocol.PanelRow) *string { return &r.Project }),
	)
	return shrinkToFit(&p, "panel", steps...)
}
