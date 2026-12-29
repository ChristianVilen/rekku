package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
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
	body, err := json.Marshal(p)
	if err != nil || len(body) <= maxAPNsPayloadBytes {
		return body, err
	}
	for _, field := range []*string{&p.APS.Alert.Body, &p.APS.Alert.Subtitle, &p.APS.Alert.Title, &p.APS.ThreadID} {
		for len(body) > maxAPNsPayloadBytes && *field != "" {
			*field = shrinkRunes(*field)
			body, err = json.Marshal(p)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(body) > maxAPNsPayloadBytes {
		return nil, errors.New("APNs alert payload exceeds 4096 bytes")
	}
	return body, nil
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
