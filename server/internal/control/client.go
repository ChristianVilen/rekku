package control

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"syscall"
	"time"
)

const replyTimeout = 5 * time.Second

// ErrNotRunning means that the socket is missing or that nothing listens on
// it.
var ErrNotRunning = errors.New("the rekku server is not running")

// ReplyError is an error reply from the server. Message is a sentence for
// the user.
type ReplyError struct {
	Message string
}

func (e *ReplyError) Error() string { return e.Message }

// Client sends requests to the control socket at Path.
type Client struct {
	Path string
}

// Status asks for the server status.
func (c Client) Status() (Status, error) {
	var st Status
	err := c.call(Request{Cmd: CmdStatus}, &st)
	return st, err
}

// Pair asks for a new pairing code.
func (c Client) Pair() (PairCode, error) {
	var code PairCode
	err := c.call(Request{Cmd: CmdPair}, &code)
	return code, err
}

// Devices asks for the paired devices.
func (c Client) Devices() ([]Device, error) {
	var list deviceList
	err := c.call(Request{Cmd: CmdDevices}, &list)
	return list.Devices, err
}

// RemoveDevice removes the device with the given ID.
func (c Client) RemoveDevice(id string) error {
	return c.call(Request{Cmd: CmdRemoveDevice, ID: id}, nil)
}

// AwakeStatus asks for the current keep-awake status.
func (c Client) AwakeStatus() (AwakeStatus, error) {
	var st AwakeStatus
	err := c.call(Request{Cmd: CmdAwakeStatus}, &st)
	return st, err
}

// Awake sets the manual keep-awake timer to d from now.
func (c Client) Awake(d time.Duration) (AwakeStatus, error) {
	var st AwakeStatus
	err := c.call(Request{Cmd: CmdAwake, Seconds: int(d / time.Second)}, &st)
	return st, err
}

// AwakeOff cancels the manual keep-awake timer.
func (c Client) AwakeOff() (AwakeStatus, error) {
	var st AwakeStatus
	err := c.call(Request{Cmd: CmdAwakeOff}, &st)
	return st, err
}

func (c Client) call(req Request, result any) error {
	conn, err := net.DialTimeout("unix", c.Path, time.Second)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return ErrNotRunning
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(replyTimeout))

	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(data, '\n')); err != nil {
		return err
	}
	reply, err := bufio.NewReader(conn).ReadBytes('\n')
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return errors.New("the rekku server did not answer; it may still be joining the tailnet")
	}
	if err != nil {
		return fmt.Errorf("read the reply of the rekku server: %w", err)
	}
	var head replyHeader
	if err := json.Unmarshal(reply, &head); err != nil {
		return fmt.Errorf("read the reply of the rekku server: %w", err)
	}
	if !head.OK {
		return &ReplyError{Message: head.Error}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply, result)
}
