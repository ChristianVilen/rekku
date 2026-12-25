package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	// previewIdle is how long a port stays open without a running request.
	previewIdle = 10 * time.Minute
	// previewTimeout is how long an openPreview waits for its port. Keep it
	// shorter than requestTimeout in ServerSocket.swift.
	previewTimeout = 10 * time.Second
)

var (
	errStopping = errors.New("the server stops")
	errUnpaired = errors.New("the device is not paired")
)

// previews owns the ports on the tailnet that show the dev servers of the Mac,
// as "Previews" in PROTOCOL.md describes. It is safe for concurrent use.
type previews struct {
	host  string
	store *pair.Store
	// check returns a *chasm.Error unless the agent has a dev server on the
	// port.
	check func(agent string, port int) error
	// guard wraps the handler of each port with the owner check.
	guard  func(http.Handler) http.Handler
	listen func(port int) (net.Listener, error)
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)

	mu     sync.Mutex
	ports  map[int]*previewPort
	closed bool
	// wg counts the servers of the ports and the running requests. shutdown
	// waits for it.
	wg sync.WaitGroup
}

// previewPort is one port. previews.mu guards its fields.
type previewPort struct {
	port int
	// ready is closed when the listener is open or err is set.
	ready chan struct{}
	err   error

	ln        net.Listener
	http      *http.Server // nil until the listener is open
	transport *http.Transport
	tokens    map[string]string // by device ID
	running   map[*previewRequest]struct{}
	// idle closes the port. It runs only while no request does.
	idle    *time.Timer
	lastUse time.Time
}

// previewRequest is a running request, or an open WebSocket: its handler
// returns only when the WebSocket ends.
type previewRequest struct {
	device string
	conn   net.Conn
	cancel context.CancelFunc
}

type previewConnKey struct{}

func newPreviews(host string, store *pair.Store) *previews {
	return &previews{
		host:  host,
		store: store,
		dial:  (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		ports: map[int]*previewPort{},
	}
}

// open opens the port if it is closed, and returns the address of the page and
// the token of the device.
func (p *previews) open(ctx context.Context, device, agent string, port int) (address, token string, err error) {
	unlisted := p.check(agent, port)
	var failure *chasm.Error
	if unlisted != nil && !(errors.As(unlisted, &failure) && failure.Code == protocol.ErrorUnknownPreview) {
		return "", "", unlisted
	}
	for {
		p.mu.Lock()
		o := p.ports[port]
		switch {
		case p.closed:
			p.mu.Unlock()
			return "", "", errStopping
		case o != nil && o.http != nil:
			token, err = p.tokenLocked(o, device)
			p.mu.Unlock()
			u := url.URL{Scheme: "https", Host: p.authority(port), Path: "/"}
			return u.String(), token, err
		case o == nil && unlisted != nil:
			p.mu.Unlock()
			return "", "", unlisted
		case o == nil:
			o = &previewPort{port: port, ready: make(chan struct{})}
			p.ports[port] = o
			// Not in wg, because ListenTLS can wait for the tailnet without a
			// limit.
			go p.start(o)
		}
		p.mu.Unlock()
		select {
		case <-o.ready:
			if o.err != nil {
				return "", "", o.err
			}
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
}

func (p *previews) authority(port int) string {
	return net.JoinHostPort(p.host, strconv.Itoa(port))
}

// tokenLocked returns the token of the device, and counts as a use of the
// port.
func (p *previews) tokenLocked(o *previewPort, device string) (string, error) {
	// closeDevice ran already if the device was removed in the meantime.
	if !isPaired(p.store, device) {
		return "", errUnpaired
	}
	if o.tokens[device] == "" {
		var random [32]byte
		_, _ = rand.Read(random[:])
		o.tokens[device] = base64.RawURLEncoding.EncodeToString(random[:])
	}
	o.touch()
	return o.tokens[device], nil
}

// touch starts the idle time again.
func (o *previewPort) touch() {
	o.lastUse = time.Now()
	if len(o.running) == 0 {
		o.idle.Reset(previewIdle)
	}
}

func (p *previews) start(o *previewPort) {
	ln, err := p.listen(o.port)
	p.mu.Lock()
	defer p.mu.Unlock()
	defer close(o.ready)
	if err == nil && p.closed {
		ln.Close()
		err = errStopping
	}
	if err != nil {
		o.err = err
		delete(p.ports, o.port)
		return
	}
	o.ln = ln
	o.tokens = map[string]string{}
	o.running = map[*previewRequest]struct{}{}
	o.transport = &http.Transport{
		DialContext:         p.dial,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
		// The page gets the encoding that the dev server chose.
		DisableCompression: true,
	}
	errorLog := slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug)
	o.http = &http.Server{
		Handler:           p.guard(p.handler(o, errorLog)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       idleTimeout,
		ErrorLog:          errorLog,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, previewConnKey{}, c)
		},
	}
	o.lastUse = time.Now()
	o.idle = time.AfterFunc(previewIdle, func() { p.closeIdle(o) })
	slog.Info("preview port open", "port", o.port)
	p.wg.Go(func() {
		err := o.http.Serve(ln)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.ports[o.port] == o {
			slog.Warn("a preview port stopped", "port", o.port, "err", err)
			p.closeLocked(o)
		}
	})
}

func (p *previews) handler(o *previewPort, errorLog *log.Logger) http.Handler {
	proxy := newPreviewProxy(p.authority(o.port), o.port, o.transport, errorLog)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		req, open := p.begin(o, r, cancel)
		if !open {
			// The port can be open again already, and this is a connection from
			// before that. Without an answer, the client uses a new one.
			panic(http.ErrAbortHandler)
		}
		if req == nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		defer p.end(o, req)
		infoFrom(ctx).device = req.device
		proxy.ServeHTTP(w, r.WithContext(ctx))
	})
}

// begin registers a request, or returns nil if it has no valid token. open is
// false if the port closed.
func (p *previews) begin(o *previewPort, r *http.Request, cancel context.CancelFunc) (req *previewRequest, open bool) {
	cookies := r.CookiesNamed(previewCookie)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ports[o.port] != o {
		return nil, false
	}
	device := ""
	for id, token := range o.tokens {
		for _, c := range cookies {
			if subtle.ConstantTimeCompare([]byte(c.Value), []byte(token)) == 1 {
				device = id
			}
		}
	}
	if device == "" || !isPaired(p.store, device) {
		return nil, true
	}
	conn, _ := r.Context().Value(previewConnKey{}).(net.Conn)
	req = &previewRequest{device: device, conn: conn, cancel: cancel}
	o.running[req] = struct{}{}
	o.idle.Stop()
	p.wg.Add(1)
	return req, true
}

func (p *previews) end(o *previewPort, req *previewRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.wg.Done()
	delete(o.running, req)
	if p.ports[o.port] == o {
		o.touch()
	}
}

// stop ends the request. The end of its context closes the connection to the
// dev server. That is not enough for a WebSocket whose phone reads nothing, so
// stop also closes the connection to the phone.
func (r *previewRequest) stop() {
	r.cancel()
	// With TLS, Close can wait for a phone that is gone.
	go r.conn.Close()
}

func (p *previews) closeIdle(o *previewPort) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// The timer can fire just before a new use stops it.
	if p.ports[o.port] != o || len(o.running) > 0 || time.Since(o.lastUse) < previewIdle {
		return
	}
	p.closeLocked(o)
}

func (p *previews) closeLocked(o *previewPort) {
	delete(p.ports, o.port)
	o.idle.Stop()
	// Under the lock, so that the next open finds the port free.
	o.ln.Close()
	for req := range o.running {
		req.stop()
	}
	p.wg.Go(func() {
		o.http.Close()
		o.transport.CloseIdleConnections()
	})
	slog.Info("preview port closed", "port", o.port)
}

// closeDevice ends the tokens and the running requests of a device that is not
// paired any more.
func (p *previews) closeDevice(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, o := range p.ports {
		delete(o.tokens, id)
		for req := range o.running {
			if req.device == id {
				req.stop()
			}
		}
	}
}

// shutdown closes all ports and their connections, and waits until the
// requests have ended or ctx ends.
func (p *previews) shutdown(ctx context.Context) error {
	p.mu.Lock()
	p.closed = true
	for _, o := range p.ports {
		if o.http != nil {
			p.closeLocked(o)
		}
	}
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.New("some previews did not close in time")
	}
}

func isPaired(store *pair.Store, id string) bool {
	return slices.ContainsFunc(store.Devices(), func(d pair.Device) bool { return d.ID == id })
}
