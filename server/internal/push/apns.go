package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	apnsProdHost        = "https://api.push.apple.com"
	apnsSandboxHost     = "https://api.sandbox.push.apple.com"
	jwtCacheTTL         = 45 * time.Minute
	httpTimeout         = 10 * time.Second
	maxAPNsPayloadBytes = 4096
	maxCollapseIDBytes  = 64
)

var errPermanent = errors.New("permanent APNs error")

// apnsError is an error answer from APNs.
type apnsError struct {
	Status     int
	Reason     string
	RetryAfter time.Duration
}

func (e *apnsError) Error() string {
	msg := fmt.Sprintf("APNs HTTP %d", e.Status)
	if e.Reason != "" {
		msg += " (" + e.Reason + ")"
	}
	if e.RetryAfter > 0 {
		msg += ", retry after " + max(e.RetryAfter.Round(time.Second), time.Second).String()
	}
	return msg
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

func isRefusedJWT(err error) bool {
	reason := apnsReason(err)
	return reason == "ExpiredProviderToken" || reason == "InvalidProviderToken"
}

func isRateLimited(err error) bool {
	var e *apnsError
	return errors.As(err, &e) && e.Status == http.StatusTooManyRequests
}

func apnsRetryAfter(err error) time.Duration {
	var e *apnsError
	if errors.As(err, &e) && e.RetryAfter > 0 {
		return e.RetryAfter
	}
	return 0
}

func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseUint(v, 10, 64); err == nil {
		if secs > uint64(math.MaxInt64/time.Second) {
			return time.Duration(math.MaxInt64)
		}
		return time.Duration(secs) * time.Second
	} else if errors.Is(err, strconv.ErrRange) {
		return time.Duration(math.MaxInt64)
	}
	if at, err := http.ParseTime(v); err == nil {
		if d := at.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// isTemporary reports whether the same push can work later: APNs did not
// answer, had an error of its own, or was too busy.
func isTemporary(err error) bool {
	if errors.Is(err, errPermanent) {
		return false
	}
	var e *apnsError
	if !errors.As(err, &e) {
		return true
	}
	return e.Status == http.StatusTooManyRequests || e.Status >= http.StatusInternalServerError
}

// Notification is the alert sent to a paired device.
type Notification struct {
	Title      string
	Subtitle   string
	Body       string
	Agent      string
	CollapseID string
	ThreadID   string
	Category   string
	Request    string
	// Silent leaves out the sound.
	Silent bool
	// Passive keeps the screen dark.
	Passive bool
}

// Client sends APNs push notifications over HTTP/2 using ES256 JWT auth.
// It is safe for concurrent use.
type Client struct {
	key         *ecdsa.PrivateKey
	keyID       string
	teamID      string
	topic       string
	httpClient  *http.Client
	prodHost    string
	sandboxHost string

	mu            sync.Mutex
	cachedJWT     string
	jwtIssuedUnix int64
}

// NewClient returns an APNs client for the given signing key, Key ID, Team ID,
// and bundle topic.
func NewClient(key *ecdsa.PrivateKey, keyID, teamID, topic string) *Client {
	return &Client{
		key:         key,
		keyID:       keyID,
		teamID:      teamID,
		topic:       topic,
		prodHost:    apnsProdHost,
		sandboxHost: apnsSandboxHost,
		httpClient: &http.Client{
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				IdleConnTimeout:   90 * time.Second,
				// Without pings, a connection that died, for example while
				// the Mac slept, gets each new push, and each one times out.
				HTTP2: &http.HTTP2Config{
					SendPingTimeout: 15 * time.Second,
					PingTimeout:     5 * time.Second,
				},
			},
			Timeout: httpTimeout,
		},
	}
}

type apnsPayload struct {
	APS     apnsAPS `json:"aps"`
	Agent   string  `json:"agent"`
	Request string  `json:"request,omitempty"`
}

type apnsAPS struct {
	Alert             apnsAlert `json:"alert"`
	Sound             string    `json:"sound,omitempty"`
	ThreadID          string    `json:"thread-id,omitempty"`
	Category          string    `json:"category,omitempty"`
	InterruptionLevel string    `json:"interruption-level,omitempty"`
}

type apnsAlert struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Body     string `json:"body"`
}

type apnsErrorBody struct {
	Reason string `json:"reason"`
}

// Send posts a push notification to APNs for deviceToken. Use isInvalidToken
// on the error to find out whether APNs rejected the token.
func (c *Client) Send(ctx context.Context, deviceToken string, sandbox bool, n Notification) error {
	aps := apnsAPS{
		Alert: apnsAlert{
			Title:    capRunes(n.Title, maxPushTextRunes),
			Subtitle: n.Subtitle,
			Body:     n.Body,
		},
		Sound:             "default",
		ThreadID:          capRunes(n.ThreadID, maxPushTextRunes),
		Category:          n.Category,
		InterruptionLevel: "active",
	}
	if n.Silent {
		aps.Sound = ""
	}
	if n.Passive {
		aps.InterruptionLevel = "passive"
	}
	payload := apnsPayload{
		APS:     aps,
		Agent:   n.Agent,
		Request: n.Request,
	}
	body, err := fitAlertPayload(payload)
	if err != nil {
		return err
	}
	header := http.Header{}
	header.Set("apns-topic", c.topic)
	header.Set("apns-push-type", "alert")
	priority := "10"
	if n.Passive && n.Silent {
		priority = "5"
	}
	header.Set("apns-priority", priority)
	if n.CollapseID != "" {
		header.Set("apns-collapse-id", capUTF8Bytes(n.CollapseID, maxCollapseIDBytes))
	}
	_, err = c.postBytes(ctx, c.deviceHost(sandbox)+"/3/device/"+deviceToken, header, body)
	return err
}

func fitAlertPayload(p apnsPayload) ([]byte, error) {
	return shrinkToFit(&p, "alert",
		shrinkStrings(&p.APS.Alert.Body),
		shrinkStrings(&p.APS.Alert.Subtitle),
		shrinkStrings(&p.APS.Alert.Title),
		shrinkStrings(&p.APS.ThreadID),
	)
}

func shrinkToFit(payload any, kind string, steps ...func() bool) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil || len(body) <= maxAPNsPayloadBytes {
		return body, err
	}
	for _, shrink := range steps {
		for len(body) > maxAPNsPayloadBytes && shrink() {
			body, err = json.Marshal(payload)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(body) > maxAPNsPayloadBytes {
		return nil, fmt.Errorf("%w: APNs %s payload exceeds %d bytes", errPermanent, kind, maxAPNsPayloadBytes)
	}
	return body, nil
}

func shrinkStrings(fields ...*string) func() bool {
	return func() bool {
		changed := false
		for _, f := range fields {
			if *f != "" {
				*f = shrinkRunes(*f)
				changed = true
			}
		}
		return changed
	}
}

func capUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func shrinkRunes(s string) string {
	r := []rune(s)
	if len(r) <= 2 {
		return ""
	}
	return string(r[:len(r)/2]) + "…"
}

func (c *Client) jwt(now time.Time) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	nowUnix := now.Unix()
	age := nowUnix - c.jwtIssuedUnix
	if c.cachedJWT != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
		return c.cachedJWT, nil
	}

	headerJSON, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}{Alg: "ES256", Kid: c.keyID})
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
	}{Iss: c.teamID, Iat: nowUnix})
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)
	hash := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, c.key, hash[:])
	if err != nil {
		return "", err
	}
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])

	tok := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig[:])
	c.cachedJWT = tok
	c.jwtIssuedUnix = nowUnix
	return tok, nil
}

// forgetJWT makes the next request sign a new JWT, unless another request
// replaced tok already.
func (c *Client) forgetJWT(tok string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cachedJWT == tok {
		c.cachedJWT = ""
	}
}

func (c *Client) deviceHost(sandbox bool) string {
	if sandbox {
		return c.sandboxHost
	}
	return c.prodHost
}

func (c *Client) post(ctx context.Context, rawURL string, header http.Header, payload any) (http.Header, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return c.postBytes(ctx, rawURL, header, body)
}

// postBytes retries once with a fresh JWT if APNs rejects the cached token, such as after a Mac clock change.
func (c *Client) postBytes(ctx context.Context, rawURL string, header http.Header, body []byte) (http.Header, error) {
	for retry := false; ; retry = true {
		tok, err := c.jwt(time.Now())
		if err != nil {
			return nil, fmt.Errorf("sign APNs JWT: %w", err)
		}
		answer, err := c.postOnce(ctx, rawURL, header, body, tok)
		if !isRefusedJWT(err) {
			return answer, err
		}
		c.forgetJWT(tok)
		if retry {
			return nil, err
		}
	}
}

func (c *Client) postOnce(ctx context.Context, rawURL string, header http.Header, body []byte, tok string) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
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
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			err = ue.Err
		}
		return nil, fmt.Errorf("no answer from APNs: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Header, nil
	}
	var errBody apnsErrorBody
	_ = json.Unmarshal(respBody, &errBody)
	var retryAfter time.Duration
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	return nil, &apnsError{
		Status:     resp.StatusCode,
		Reason:     errBody.Reason,
		RetryAfter: retryAfter,
	}
}
