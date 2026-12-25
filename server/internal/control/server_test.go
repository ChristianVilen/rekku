package control

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"rekku/internal/pair"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Store: store}
}

// fakeListener gives out one connection, after an error for each value in
// errs.
type fakeListener struct {
	errs   []error
	conn   chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *fakeListener) Accept() (net.Conn, error) {
	if len(l.errs) > 0 {
		err := l.errs[0]
		l.errs = l.errs[1:]
		return nil, &net.OpError{Op: "accept", Net: "unix", Err: err}
	}
	select {
	case c := <-l.conn:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *fakeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *fakeListener) Addr() net.Addr { return &net.UnixAddr{} }

func TestServeAfterTemporaryAcceptErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tooMany := os.NewSyscallError("accept", syscall.EMFILE)
		ln := &fakeListener{errs: []error{tooMany, tooMany, tooMany}, conn: make(chan net.Conn), closed: make(chan struct{})}
		s := newTestServer(t)
		done := make(chan error, 1)
		go func() { done <- s.Serve(ln) }()

		client, server := net.Pipe()
		defer client.Close()
		select {
		case ln.conn <- server:
		case err := <-done:
			t.Fatalf("Serve ended: %v", err)
		}
		go client.Write([]byte(`{"cmd":"nothing"}` + "\n"))
		if _, err := bufio.NewReader(client).ReadBytes('\n'); err != nil {
			t.Error(err)
		}
		ln.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve = %v after Close", err)
		}
	})
}

func TestServeEndsAfterAnotherAcceptError(t *testing.T) {
	ln := &fakeListener{errs: []error{os.NewSyscallError("accept", syscall.EINVAL)}}
	if err := newTestServer(t).Serve(ln); err == nil {
		t.Error("Serve ended without an error")
	}
}

func TestAnswersWhileStarting(t *testing.T) {
	s := newTestServer(t)
	ask := func(cmd string) (reply struct {
		replyHeader
		Status
	}) {
		t.Helper()
		data, err := json.Marshal(s.answer(Request{Cmd: cmd}))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}

	if got := ask(CmdStatus); !got.OK || got.State != StateStarting || got.SignInURL != "" {
		t.Errorf("status at the start = %+v", got)
	}
	s.SetSignInURL("https://login.example.com/a/1")
	if got := ask(CmdStatus); got.State != StateStarting || got.SignInURL != "https://login.example.com/a/1" {
		t.Errorf("status with a sign-in link = %+v", got)
	}
	// The host is not known yet, so a code would be useless.
	if got := ask(CmdPair); got.OK || got.Error == "" {
		t.Errorf("pair while starting = %+v", got)
	}

	s.SetRunning("rekku.example.ts.net", "owner@example.com")
	got := ask(CmdStatus)
	if got.State != StateRunning || got.SignInURL != "" || got.Host != "rekku.example.ts.net" || got.Owner != "owner@example.com" {
		t.Errorf("status of the running server = %+v", got)
	}
	if got := ask(CmdPair); !got.OK {
		t.Errorf("pair = %+v", got)
	}
}
