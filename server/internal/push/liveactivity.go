package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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

// apnsError is an error answer from APNs.
type apnsError struct {
	Status int
	Reason string
}

func (e *apnsError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("APNs HTTP %d (%s)", e.Status, e.Reason)
	}
	return fmt.Sprintf("APNs HTTP %d", e.Status)
}

// apnsReason returns the reason of an APNs error answer, or "".
func apnsReason(err error) string {
	var e *apnsError
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

func isInvalidToken(err error) bool {
	var e *apnsError
	if !errors.As(err, &e) {
		return false
	}
	return e.Status == http.StatusGone ||
		(e.Status == http.StatusBadRequest && (e.Reason == "BadDeviceToken" || e.Reason == "Unregistered"))
}

// isRefusedJWT reports whether APNs refused the JWT of the request.
func isRefusedJWT(err error) bool {
	reason := apnsReason(err)
	return reason == "ExpiredProviderToken" || reason == "InvalidProviderToken"
}

// isTemporary reports whether the same push can work later: APNs did not
// answer, or it was too busy.
func isTemporary(err error) bool {
	var e *apnsError
	if !errors.As(err, &e) {
		return true
	}
	return e.Status == http.StatusTooManyRequests || e.Status >= http.StatusInternalServerError
}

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
	body, err := json.Marshal(p)
	if err != nil || len(body) <= maxAPNsPayloadBytes {
		return body, err
	}
	p.APS.ContentState.Rows = slices.Clone(p.APS.ContentState.Rows)
	shrinkField := func(get func(i int) *string) error {
		for len(body) > maxAPNsPayloadBytes {
			changed := false
			for i := range p.APS.ContentState.Rows {
				f := get(i)
				if *f != "" {
					*f = shrinkRunes(*f)
					changed = true
				}
			}
			if !changed {
				return nil
			}
			var mErr error
			body, mErr = json.Marshal(p)
			if mErr != nil {
				return mErr
			}
		}
		return nil
	}
	if err := shrinkField(func(i int) *string { return &p.APS.ContentState.Rows[i].RequestSummary }); err != nil {
		return nil, err
	}
	if p.APS.Alert != nil {
		for _, field := range []*string{&p.APS.Alert.Body, &p.APS.Alert.Subtitle, &p.APS.Alert.Title} {
			for len(body) > maxAPNsPayloadBytes && *field != "" {
				*field = shrinkRunes(*field)
				body, err = json.Marshal(p)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if err := shrinkField(func(i int) *string { return &p.APS.ContentState.Rows[i].Branch }); err != nil {
		return nil, err
	}
	if err := shrinkField(func(i int) *string { return &p.APS.ContentState.Rows[i].Project }); err != nil {
		return nil, err
	}
	if len(body) > maxAPNsPayloadBytes {
		return nil, errors.New("APNs panel payload exceeds 4096 bytes")
	}
	return body, nil
}

func (c *Client) deviceHost(sandbox bool) string {
	if sandbox {
		return c.sandboxHost
	}
	return c.prodHost
}

func (c *Client) post(ctx context.Context, url string, header http.Header, payload any) (http.Header, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return c.postBytes(ctx, url, header, body)
}

// postBytes sends body as JSON with the JWT and extra headers, retrying once
// with a fresh JWT if APNs rejects the cached token.
func (c *Client) postBytes(ctx context.Context, url string, header http.Header, body []byte) (http.Header, error) {
	for retry := false; ; retry = true {
		tok, err := c.jwt(time.Now())
		if err != nil {
			return nil, fmt.Errorf("sign APNs JWT: %w", err)
		}
		answer, err := c.postOnce(ctx, url, header, body, tok)
		if !isRefusedJWT(err) {
			return answer, err
		}
		c.forgetJWT(tok)
		if retry {
			return nil, err
		}
	}
}

func (c *Client) postOnce(ctx context.Context, url string, header http.Header, body []byte, tok string) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, header)
	req.Header.Set("authorization", "bearer "+tok)
	req.Header.Set("content-type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// A url.Error names the URL, which has the device token, and the caller
		// logs the error.
		return nil, fmt.Errorf("no answer from APNs: %w", errors.Unwrap(err))
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Header, nil
	}
	var errBody apnsErrorBody
	_ = json.Unmarshal(respBody, &errBody)
	return nil, &apnsError{Status: resp.StatusCode, Reason: errBody.Reason}
}
