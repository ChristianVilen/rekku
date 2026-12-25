// Package control is the Unix socket between the rekku CLI and the rekku
// server. A client sends one JSON request on one line. The server sends one
// JSON reply on one line and closes the connection.
//
// A reply has "ok": true and the fields of the answer, or "ok": false and
// "error", a sentence that a client can show to the user as it is.
package control

import (
	"fmt"
	"net/url"
	"time"
)

// Commands of the control socket.
const (
	CmdStatus       = "status"
	CmdPair         = "pair"
	CmdDevices      = "devices"
	CmdRemoveDevice = "removeDevice"
	CmdAwakeStatus  = "awakeStatus"
	CmdAwake        = "awake"
	CmdAwakeOff     = "awakeOff"
)

// Request is one request on the control socket.
type Request struct {
	Cmd string `json:"cmd"`
	// ID is the device ID for CmdRemoveDevice.
	ID string `json:"id,omitempty"`
	// Seconds is the manual keep-awake duration for CmdAwake.
	Seconds int `json:"seconds,omitempty"`
}

// The states of the server in Status.
const (
	// StateStarting means that the server waits for Tailscale. It then answers
	// only CmdStatus.
	StateStarting = "starting"
	StateRunning  = "running"
)

// Status is the answer to CmdStatus.
type Status struct {
	State string `json:"state"`
	// SignInURL is there while the server waits until somebody signs it in to
	// Tailscale.
	SignInURL string `json:"signInURL,omitempty"`

	Version string    `json:"version"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	// Host is the HTTPS name of the server, rekku.<tailnet>.ts.net. It is
	// empty while the server starts.
	Host string `json:"host"`
	// Owner is the Tailscale login of the owner. It is empty while the server
	// starts.
	Owner   string `json:"owner"`
	Devices int    `json:"devices"`
	// Chasm is the state of the connection to Chasm: connected, connecting,
	// or outdated. ChasmMessage is a sentence about it for the owner.
	Chasm        string `json:"chasm,omitempty"`
	ChasmMessage string `json:"chasmMessage,omitempty"`
}

// PairCode is the answer to CmdPair.
type PairCode struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
	// URL goes into the QR code.
	URL string `json:"url"`
}

// Device is one paired device in the answer to CmdDevices.
type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	PairedAt time.Time `json:"pairedAt"`
	// LastSeen is zero, and absent in JSON, if the device made no request
	// after pairing.
	LastSeen time.Time `json:"lastSeen,omitzero"`
}

// AwakeStatus is the answer to CmdAwakeStatus, CmdAwake, and CmdAwakeOff.
type AwakeStatus struct {
	Active       bool      `json:"active"`
	ActiveAgents int       `json:"activeAgents"`
	ManualUntil  time.Time `json:"manualUntil,omitzero"`
}

type deviceList struct {
	Devices []Device `json:"devices"`
}

type replyHeader struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// pairURL is the URL in the QR code of rekku pair.
func pairURL(host, code string) string {
	return fmt.Sprintf("rekku://pair?host=%s&code=%s", url.QueryEscape(host), url.QueryEscape(code))
}
