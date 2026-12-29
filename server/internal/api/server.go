// Package api is the HTTPS side of the rekku server. It joins the tailnet
// with tsnet and serves the Rekku HTTP and WebSocket API.
package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// Version is the version of the rekku server and CLI.
const Version = "0.2.0"

// idleTimeout is how long a connection stays open between two requests.
const idleTimeout = 2 * time.Minute

// Server is the HTTPS server on the tailnet.
type Server struct {
	ts            *tsnet.Server
	lc            *local.Client
	ln            net.Listener
	http          *http.Server
	store         *pair.Store
	hub           *Hub
	previews      *previews
	act           func(context.Context, protocol.ClientMessage) error
	actionSemOnce sync.Once
	actionSem     chan struct{}
	host          string
	owner         tailcfg.UserID
	ownerLogin    string
}

func (s *Server) acquireActionSlot() (release func(), ok bool) {
	s.actionSemOnce.Do(func() {
		s.actionSem = make(chan struct{}, maxRequests)
	})
	select {
	case s.actionSem <- struct{}{}:
		return func() { <-s.actionSem }, true
	default:
		return nil, false
	}
}

// Start joins the tailnet as the device rekku, with the tsnet state in dir,
// and opens the HTTPS listener. If the state is not logged in, tsnet prints
// a login URL, and Start gives the URL to onSignIn and waits for the login
// until ctx ends. The WebSocket connections use hub. verbose turns on the
// tsnet logs.
func Start(ctx context.Context, dir string, store *pair.Store, hub *Hub, onSignIn func(url string), verbose bool) (*Server, error) {
	ts := &tsnet.Server{Hostname: "rekku", Dir: dir, Logf: func(string, ...any) {}, UserLogf: logOnce()}
	if verbose {
		ts.Logf = log.Printf
	}
	s, err := start(ctx, ts, store, hub, onSignIn)
	if err != nil {
		ts.Close()
		return nil, err
	}
	return s, nil
}

// logOnce returns a log function that leaves out a line that repeats the last
// one. tsnet prints the login URL every 5 seconds until somebody logs in, which
// would fill the log file.
func logOnce() func(format string, args ...any) {
	var mu sync.Mutex
	last := ""
	return func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		mu.Lock()
		defer mu.Unlock()
		if line != last {
			last = line
			log.Print(line)
		}
	}
}

// watchSignIn gives each login URL to onSignIn until ctx ends.
func watchSignIn(ctx context.Context, lc *local.Client, onSignIn func(url string)) {
	// The first message has the URL that is already there.
	w, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		return
	}
	defer w.Close()
	for {
		n, err := w.Next()
		if err != nil {
			return
		}
		if n.BrowseToURL != nil && *n.BrowseToURL != "" {
			onSignIn(*n.BrowseToURL)
		}
	}
}

func start(ctx context.Context, ts *tsnet.Server, store *pair.Store, hub *Hub, onSignIn func(url string)) (*Server, error) {
	lc, err := ts.LocalClient()
	if err != nil {
		return nil, fmt.Errorf("join the tailnet: %w", err)
	}
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go watchSignIn(watchCtx, lc, onSignIn)
	st, err := ts.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("join the tailnet: %w", err)
	}
	// The owner is the user who added the rekku device to the tailnet. A
	// tagged device belongs to no user, so it has no owner.
	self := st.Self
	if self == nil || self.UserID.IsZero() || (self.Tags != nil && self.Tags.Len() > 0) {
		return nil, errors.New("the tailnet device rekku has tags, so it has no owner; remove the tags in the Tailscale admin console, or log rekku in again as yourself")
	}
	ownerLogin := st.User[self.UserID].LoginName
	if ownerLogin == "" {
		ownerLogin = "user " + strconv.FormatInt(int64(self.UserID), 10)
	}
	domains := ts.CertDomains()
	if len(domains) == 0 {
		return nil, errors.New("the tailnet has no HTTPS name for rekku; turn on MagicDNS and HTTPS certificates in the Tailscale admin console")
	}
	ln, err := ts.ListenTLS("tcp", ":443")
	if err != nil {
		return nil, err
	}

	s := &Server{
		ts:         ts,
		lc:         lc,
		ln:         ln,
		store:      store,
		hub:        hub,
		host:       domains[0],
		owner:      self.UserID,
		ownerLogin: ownerLogin,
	}
	s.previews = newPreviews(s.host, store)
	s.previews.check = hub.chasm.CheckPreview
	s.previews.listen = func(port int) (net.Listener, error) {
		return ts.ListenTLS("tcp", ":"+strconv.Itoa(port))
	}
	s.previews.guard = func(next http.Handler) http.Handler {
		// A page makes many requests.
		return s.logRequests(slog.LevelDebug, s.requireOwner(next))
	}
	s.http = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	return s, nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/pair", s.handlePair)
	mux.Handle("/", s.requireDevice(s.deviceRoutes()))
	return s.logRequests(slog.LevelInfo, s.requireOwner(mux))
}

// deviceRoutes returns the routes that need a device token.
func (s *Server) deviceRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ws", s.handleWS)
	mux.HandleFunc("POST /v1/action", s.handleAction)
	mux.HandleFunc("POST /v1/images", s.handleUploadImage)
	mux.HandleFunc("GET /v1/images/{image}", s.handleImage)
	return mux
}

// Host returns the HTTPS name of the server, rekku.<tailnet>.ts.net.
func (s *Server) Host() string { return s.host }

// Owner returns the Tailscale login of the owner.
func (s *Server) Owner() string { return s.ownerLogin }

// Serve answers HTTPS requests until Shutdown.
func (s *Server) Serve() error {
	err := s.http.Serve(s.ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// CloseDevice closes each connection of a device that is not paired any more.
func (s *Server) CloseDevice(id string) {
	s.hub.CloseDevice(id)
	s.previews.closeDevice(id)
}

// Shutdown closes the previews and the WebSocket connections, stops the HTTPS
// server, waits for running requests until ctx ends, and leaves the tailnet.
func (s *Server) Shutdown(ctx context.Context) error {
	// http.Server.Shutdown does not close the WebSocket connections,
	// because they are hijacked. They must close before tsnet does, so that
	// the phones get the going-away status. All three run at the same time, so
	// that one slow request does not take the time of the others.
	stops := []func(context.Context) error{s.previews.shutdown, s.http.Shutdown, s.hub.Shutdown}
	errs := make([]error, len(stops))
	var wg sync.WaitGroup
	for i, stop := range stops {
		wg.Go(func() { errs[i] = stop(ctx) })
	}
	wg.Wait()
	return errors.Join(errors.Join(errs...), s.ts.Close())
}
