package control

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"time"

	"rekku/internal/pair"
)

const (
	maxRequestSize = 64 << 10
	connTimeout    = 5 * time.Second
)

// Listen claims the control socket at path. If another server answers on
// the socket, it returns an error. It removes a socket file that nothing
// answers on. Closing the listener removes the socket file.
func Listen(path string) (net.Listener, error) {
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		conn.Close()
		return nil, fmt.Errorf("another rekku server is running: it answers on %s", path)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&fs.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is not a socket; remove it and try again", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Server answers the requests on the control socket.
type Server struct {
	Store   *pair.Store
	Version string
	Started time.Time
	// Host is the HTTPS name of the server, rekku.<tailnet>.ts.net.
	Host string
	// Owner is the Tailscale login of the owner.
	Owner string
	// DeviceRemoved, if not nil, is called with the ID of each device that
	// CmdRemoveDevice removes.
	DeviceRemoved func(id string)
	// Keep-awake callbacks for CmdAwakeStatus, CmdAwake, and CmdAwakeOff.
	AwakeStatus func() AwakeStatus
	SetAwake    func(d time.Duration) AwakeStatus
	AwakeOff    func() AwakeStatus
	// ChasmStatus, if not nil, gives the state of the connection to Chasm
	// for CmdStatus.
	ChasmStatus func() (state, message string)
}

// Serve answers requests on ln until ln is closed.
func (s *Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(connTimeout))
	line, err := bufio.NewReader(io.LimitReader(conn, maxRequestSize)).ReadBytes('\n')
	if err != nil && (err != io.EOF || len(line) == 0) {
		return
	}
	var reply any
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		reply = failure("The request is not valid JSON.")
	} else {
		reply = s.answer(req)
	}
	data, err := json.Marshal(reply)
	if err != nil {
		slog.Error("control reply", "cmd", req.Cmd, "err", err)
		return
	}
	conn.Write(append(data, '\n'))
}

var okReply = replyHeader{OK: true}

func failure(message string) replyHeader {
	return replyHeader{Error: message}
}

func (s *Server) answer(req Request) any {
	switch req.Cmd {
	case CmdStatus:
		st := Status{
			Version: s.Version,
			PID:     os.Getpid(),
			Started: wireTime(s.Started),
			Host:    s.Host,
			Owner:   s.Owner,
			Devices: len(s.Store.Devices()),
		}
		if s.ChasmStatus != nil {
			st.Chasm, st.ChasmMessage = s.ChasmStatus()
		}
		return struct {
			replyHeader
			Status
		}{okReply, st}
	case CmdPair:
		code, expires := s.Store.NewCode()
		slog.Info("pairing code made", "expires", expires.Format(time.TimeOnly))
		return struct {
			replyHeader
			PairCode
		}{okReply, PairCode{Code: code, Expires: wireTime(expires), URL: pairURL(s.Host, code)}}
	case CmdDevices:
		list := deviceList{Devices: []Device{}}
		for _, d := range s.Store.Devices() {
			list.Devices = append(list.Devices, Device{
				ID:       d.ID,
				Name:     d.Name,
				PairedAt: wireTime(d.PairedAt),
				LastSeen: wireTime(d.LastSeen),
			})
		}
		return struct {
			replyHeader
			deviceList
		}{okReply, list}
	case CmdRemoveDevice:
		err := s.Store.Remove(req.ID)
		if errors.Is(err, pair.ErrNoDevice) {
			return failure(fmt.Sprintf("No device with ID %s.", req.ID))
		}
		if err != nil {
			slog.Error("remove device", "device", req.ID, "err", err)
			return failure(fmt.Sprintf("The device was not removed: %v.", err))
		}
		slog.Info("device removed", "device", req.ID)
		if s.DeviceRemoved != nil {
			s.DeviceRemoved(req.ID)
		}
		return okReply
	case CmdAwakeStatus:
		if s.AwakeStatus == nil {
			return failure("Keep-awake is not available.")
		}
		return awakeReply(s.AwakeStatus())
	case CmdAwake:
		if s.SetAwake == nil {
			return failure("Keep-awake is not available.")
		}
		if req.Seconds <= 0 || req.Seconds > 86400 {
			return failure("Keep-awake duration must be between 1 second and 24 hours.")
		}
		return awakeReply(s.SetAwake(time.Duration(req.Seconds) * time.Second))
	case CmdAwakeOff:
		if s.AwakeOff == nil {
			return failure("Keep-awake is not available.")
		}
		return awakeReply(s.AwakeOff())
	default:
		return failure(fmt.Sprintf("Unknown command %q.", req.Cmd))
	}
}

func awakeReply(st AwakeStatus) any {
	if !st.ManualUntil.IsZero() {
		st.ManualUntil = wireTime(st.ManualUntil.UTC())
	}
	return struct {
		replyHeader
		AwakeStatus
	}{okReply, st}
}

// wireTime drops the fraction of a second, because Swift's default ISO 8601
// date decoder fails on it.
func wireTime(t time.Time) time.Time {
	return t.Truncate(time.Second)
}
