package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	previewAgent = "agent-orchard-1"
	previewHost  = "rekku.example.ts.net"
	// waitLimit is long, because a loaded machine can be slow.
	waitLimit = 30 * time.Second
)

// previewTest has a Mac with dev servers, and phones that open them. The
// ports are not on a tailnet, but they have TLS as there.
type previewTest struct {
	*testing.T
	p      *previews
	store  *pair.Store
	a, b   string // the IDs of two paired phones
	client *http.Client

	// newListener returns a listener and a function that dials it.
	newListener func() (net.Listener, func(context.Context) (net.Conn, error), error)

	mu      sync.Mutex
	listed  map[int]bool // the ports in previews
	public  map[int]func(context.Context) (net.Conn, error)
	listens int
	refuse  error // what the next listen returns
}

func newPreviewTest(t *testing.T) *previewTest {
	t.Helper()
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	pt := &previewTest{T: t, store: store, listed: map[int]bool{}, public: map[int]func(context.Context) (net.Conn, error){}}
	for _, id := range []*string{&pt.a, &pt.b} {
		code, _ := store.NewCode()
		d, _, err := store.Redeem(code, "phone")
		if err != nil {
			t.Fatal(err)
		}
		*id = d.ID
	}
	pt.newListener = func() (net.Listener, func(context.Context) (net.Conn, error), error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, nil, err
		}
		return ln, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
		}, nil
	}

	certs := httptest.NewUnstartedServer(nil)
	certs.StartTLS()
	config := &tls.Config{Certificates: certs.TLS.Certificates}
	certs.Close()

	p := newPreviews(previewHost, store)
	s := &Server{}
	p.guard = func(next http.Handler) http.Handler { return s.logRequests(slog.LevelDebug, next) }
	p.check = func(agent string, port int) error {
		pt.mu.Lock()
		defer pt.mu.Unlock()
		if agent != previewAgent {
			return &chasm.Error{Code: protocol.ErrorUnknownAgent}
		}
		if !pt.listed[port] {
			return &chasm.Error{Code: protocol.ErrorUnknownPreview}
		}
		return nil
	}
	p.listen = func(port int) (net.Listener, error) {
		pt.mu.Lock()
		defer pt.mu.Unlock()
		pt.listens++
		if err := pt.refuse; err != nil {
			pt.refuse = nil
			return nil, err
		}
		ln, dial, err := pt.newListener()
		if err != nil {
			return nil, err
		}
		pt.public[port] = dial
		return tls.NewListener(ln, config), nil
	}
	pt.p = p
	pt.client = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(addr)
				var n int
				fmt.Sscan(port, &n)
				pt.mu.Lock()
				dial := pt.public[n]
				pt.mu.Unlock()
				return dial(ctx)
			},
		},
	}
	t.Cleanup(func() {
		pt.client.CloseIdleConnections()
		pt.shutdown()
	})
	return pt
}

func (pt *previewTest) shutdown() {
	pt.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	if err := pt.p.shutdown(ctx); err != nil {
		pt.Error(err)
	}
}

func (pt *previewTest) list(port int, listed bool) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	pt.listed[port] = listed
}

// countDials counts the connections of the proxy to dev servers, for the ports
// that open after it. A dev server cannot count them, because a Chasm on this
// Mac sends its own requests to each new port.
func (pt *previewTest) countDials() *atomic.Int64 {
	dials := &atomic.Int64{}
	dial := pt.p.dial
	pt.p.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return dial(ctx, network, addr)
	}
	return dials
}

// devServer is a server on the Mac.
type devServer struct {
	port int
}

func (d *devServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/redirect":
		w.Header().Set("Location", r.URL.Query().Get("to"))
		w.WriteHeader(http.StatusFound)
	case "/cookies":
		w.Header().Add("Set-Cookie", "session=1; Path=/")
		w.Header().Add("Set-Cookie", "rekku_preview=stolen; Path=/")
		w.Header().Add("Set-Cookie", "rekku_preview_theme=dark")
	case "/events":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	case "/ws":
		// Accept refuses an Origin that is not the Host.
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			typ, data, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			if string(data) == "flood" {
				for err == nil {
					err = ws.Write(context.Background(), websocket.MessageBinary, make([]byte, 1<<16))
				}
				return
			}
			_ = ws.Write(context.Background(), typ, data)
		}
	default:
		_ = json.NewEncoder(w).Encode(seenRequest{r.Host, r.RequestURI, r.Header})
	}
}

// seenRequest is what the dev server got.
type seenRequest struct {
	Host   string
	URI    string
	Header http.Header
}

// startDev starts a dev server that Chasm lists.
func (pt *previewTest) startDev() *devServer {
	d := &devServer{}
	srv := httptest.NewServer(d)
	pt.Cleanup(srv.Close)
	d.port = srv.Listener.Addr().(*net.TCPAddr).Port
	pt.list(d.port, true)
	return d
}

func (pt *previewTest) open(device string, port int) (address, token string) {
	pt.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	address, token, err := pt.p.open(ctx, device, previewAgent, port)
	if err != nil {
		pt.Fatal(err)
	}
	return address, token
}

func (pt *previewTest) request(address, token string, header ...string) *http.Request {
	pt.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	pt.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		pt.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Cookie", "rekku_preview="+token)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	return req
}

func (pt *previewTest) do(req *http.Request) (*http.Response, string) {
	pt.Helper()
	res, err := pt.client.Do(req)
	if err != nil {
		pt.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		pt.Fatal(err)
	}
	return res, string(body)
}

func (pt *previewTest) wantStatus(address, token string, want int) {
	pt.Helper()
	if res, _ := pt.do(pt.request(address, token)); res.StatusCode != want {
		pt.Errorf("status = %d, want %d", res.StatusCode, want)
	}
}

// events opens a stream, and returns it after its first event.
func (pt *previewTest) events(address, token string) *http.Response {
	pt.Helper()
	res, err := pt.client.Do(pt.request(address+"events", token).WithContext(context.Background()))
	if err != nil {
		pt.Fatal(err)
	}
	pt.Cleanup(func() { res.Body.Close() })
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if line != "data: first\n" {
		pt.Fatalf("event = %q, %v", line, err)
	}
	return res
}

func (pt *previewTest) dialWS(address, token, origin string) (*websocket.Conn, *http.Response, error) {
	return websocket.Dial(pt.request(address, "").Context(), address+"ws", &websocket.DialOptions{
		HTTPClient: pt.client,
		HTTPHeader: http.Header{"Cookie": {"rekku_preview=" + token}, "Origin": {origin}},
	})
}

func (pt *previewTest) webSocket(address, token string) *websocket.Conn {
	pt.Helper()
	ws, _, err := pt.dialWS(address, token, strings.TrimSuffix(address, "/"))
	if err != nil {
		pt.Fatal(err)
	}
	pt.Cleanup(func() { ws.CloseNow() })
	return ws
}

func echo(ws *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageText, []byte("hot reload")); err != nil {
		return err
	}
	_, data, err := ws.Read(ctx)
	if err == nil && string(data) != "hot reload" {
		err = fmt.Errorf("the echo is %q", data)
	}
	return err
}

// wantClosed fails unless the server closed the connection.
func wantClosed(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%s: the connection is open: %v", what, err)
	}
}

func TestPreviewRequest(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	if want := fmt.Sprintf("https://%s:%d/", previewHost, dev.port); address != want {
		t.Fatalf("address = %q, want %q", address, want)
	}
	if len(token) != 43 {
		t.Errorf("the token has %d characters, want 43", len(token))
	}
	host := fmt.Sprintf("localhost:%d", dev.port)
	own := strings.TrimSuffix(address, "/")
	for _, tt := range []struct{ origin, want string }{
		{own, "http://" + host},
		{"https://example.com", "https://example.com"},
		{"https://" + previewHost, "https://" + previewHost},
		{own + "0", own + "0"},
		{"null", "null"},
		{"", ""},
	} {
		// Go cannot parse this query.
		req := pt.request(address+"a%2Fb//c?x=1;y&z=%zz", "", "X-Forwarded-Host", "evil", "X-Forwarded-Port", "1", "Forwarded", "for=evil",
			"Cookie", "a=1; rekku_preview="+token+"; rekku_preview_theme=dark;b=\"2\"")
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		_, body := pt.do(req)
		var seen seenRequest
		if err := json.Unmarshal([]byte(body), &seen); err != nil {
			t.Fatal(err)
		}
		if seen.Host != host || seen.URI != "/a%2Fb//c?x=1;y&z=%zz" {
			t.Errorf("the dev server got Host %q and URI %q", seen.Host, seen.URI)
		}
		if got := seen.Header.Get("Origin"); got != tt.want {
			t.Errorf("Origin %q became %q, want %q", tt.origin, got, tt.want)
		}
		if got := seen.Header.Get("Cookie"); got != `a=1; rekku_preview_theme=dark; b="2"` {
			t.Errorf("Cookie = %q", got)
		}
		for name := range seen.Header {
			if strings.Contains(name, "Forwarded") {
				t.Errorf("the dev server got %s", name)
			}
		}
	}

	_, body := pt.do(pt.request(address, token))
	if strings.Contains(body, "Cookie") {
		t.Errorf("the dev server got a cookie: %s", body)
	}
}

func TestPreviewResponse(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	local, own := fmt.Sprintf("http://localhost:%d", dev.port), strings.TrimSuffix(address, "/")
	for location, want := range map[string]string{
		local:                      own,
		local + "/login?next=%2Fa": own + "/login?next=%2Fa",
		local + "0/":               local + "0/",
		"/login":                   "/login",
		"https://example.com/":     "https://example.com/",
		"http://localhost/":        "http://localhost/",
	} {
		res, _ := pt.do(pt.request(address+"redirect?to="+url.QueryEscape(location), token))
		if got := res.Header.Get("Location"); got != want {
			t.Errorf("Location %q became %q, want %q", location, got, want)
		}
	}
	res, _ := pt.do(pt.request(address+"cookies", token))
	if got := res.Header.Values("Set-Cookie"); !slices.Equal(got, []string{"session=1; Path=/", "rekku_preview_theme=dark"}) {
		t.Errorf("Set-Cookie = %q", got)
	}
}

func TestPreviewLocationOfPort80(t *testing.T) {
	for location, want := range map[string]string{
		"http://localhost/a":    "https://mac:80/a",
		"http://localhost:80/a": "https://mac:80/a",
	} {
		if got := publicLocation(location, "mac:80", 80); got != want {
			t.Errorf("Location %q became %q, want %q", location, got, want)
		}
	}
}

func TestPreviewNeedsItsToken(t *testing.T) {
	pt := newPreviewTest(t)
	dials := pt.countDials()
	dev, other := pt.startDev(), pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	_, tokenB := pt.open(pt.b, dev.port)
	_, otherToken := pt.open(pt.a, other.port)
	if token == tokenB || token == otherToken {
		t.Fatal("two devices or two ports have the same token")
	}
	if _, again := pt.open(pt.a, dev.port); again != token {
		t.Error("the device got a new token")
	}

	for name, wrong := range map[string]string{"no token": "", "wrong token": "wrong", "token of another port": otherToken} {
		t.Run(name, func(t *testing.T) {
			pt.wantStatus(address, wrong, http.StatusForbidden)
			ws, res, err := pt.dialWS(address, wrong, "")
			if err == nil {
				ws.CloseNow()
			}
			if res == nil || res.StatusCode != http.StatusForbidden {
				t.Errorf("WebSocket: %+v, %v", res, err)
			}
		})
	}
	if n := dials.Load(); n != 0 {
		t.Errorf("the proxy opened %d connections to the dev server", n)
	}
	pt.wantStatus(address, tokenB, http.StatusOK)
	if dials.Load() == 0 {
		t.Error("the test does not see the connections of the proxy")
	}
}

func TestPreviewNeedsTheOwner(t *testing.T) {
	pt := newPreviewTest(t)
	pt.p.guard = func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	dials := pt.countDials()
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	pt.wantStatus(address, token, http.StatusForbidden)
	if dials.Load() != 0 {
		t.Error("the dev server got the request")
	}
}

func TestPreviewStreams(t *testing.T) {
	pt := newPreviewTest(t)
	address, token := pt.open(pt.a, pt.startDev().port)
	if err := echo(pt.webSocket(address, token)); err != nil {
		t.Error(err)
	}
	pt.events(address, token)
}

func TestPreviewOfAServerOnIPv6Only(t *testing.T) {
	if addrs, err := net.LookupHost("localhost"); err != nil || !slices.Contains(addrs, "::1") {
		t.Skipf("localhost has no ::1 on this machine: %v, %v", addrs, err)
	}
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip(err)
	}
	pt := newPreviewTest(t)
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: &devServer{}}}
	srv.Start()
	defer srv.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	pt.list(port, true)
	address, token := pt.open(pt.a, port)
	pt.wantStatus(address, token, http.StatusOK)
}

func TestPreviewWithoutADevServer(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	var down atomic.Bool
	dial := pt.p.dial
	pt.p.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if down.Load() {
			return nil, errors.New("connection refused")
		}
		return dial(ctx, network, addr)
	}
	down.Store(true)
	address, token := pt.open(pt.a, dev.port)
	res, body := pt.do(pt.request(address, token))
	if res.StatusCode != http.StatusBadGateway || res.Header.Get("Rekku-Preview") != "down" ||
		res.Header.Get("Cache-Control") != "no-store" || !strings.Contains(body, "location.reload()") {
		t.Errorf("answer = %d %v %s", res.StatusCode, res.Header, body)
	}
	down.Store(false)
	res, _ = pt.do(pt.request(address, token))
	if res.StatusCode != http.StatusOK || res.Header.Get("Rekku-Preview") != "" {
		t.Errorf("answer = %d %v", res.StatusCode, res.Header)
	}
}

func TestPreviewLogsNoSecret(t *testing.T) {
	var out bytes.Buffer
	old, oldWriter, oldFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() {
		slog.SetDefault(old)
		// SetDefault also sends the log package to the new handler, and does
		// not undo that for the first default handler.
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	}()

	pt := newPreviewTest(t)
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	pt.wantStatus(address+"page?key=private", token, http.StatusOK)
	pt.wantStatus(address+"page?key=private", "private", http.StatusForbidden)
	pt.list(1, true)
	pt.p.dial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("connection refused") }
	down, downToken := pt.open(pt.a, 1)
	pt.wantStatus(down+"page?key=private", downToken, http.StatusBadGateway)
	pt.shutdown()

	log := out.String()
	if !strings.Contains(log, "path=/page") || strings.Contains(log, "private") || strings.Contains(log, token) || strings.Contains(log, downToken) {
		t.Errorf("log = %s", log)
	}
}

func TestPreviewOfARemovedDevice(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	_, tokenB := pt.open(pt.b, dev.port)
	ws, wsB := pt.webSocket(address, token), pt.webSocket(address, tokenB)
	stuck := pt.webSocket(address, token)
	if err := stuck.Write(context.Background(), websocket.MessageText, []byte("flood")); err != nil {
		t.Fatal(err)
	}
	events := pt.events(address, token)

	if err := pt.store.Remove(pt.a); err != nil {
		t.Fatal(err)
	}
	// The token stops before the server closes the connections.
	pt.wantStatus(address, token, http.StatusForbidden)
	pt.p.closeDevice(pt.a)

	// closeDevice does not wait for the connections to close.
	var err error
	pt.eventually("the end of the WebSocket", func() bool {
		err = echo(ws)
		return err != nil
	})
	wantClosed(t, "WebSocket", err)
	_, err = io.ReadAll(events.Body)
	wantClosed(t, "events", err)
	pt.wantStatus(address, token, http.StatusForbidden)
	if _, _, err := pt.p.open(context.Background(), pt.a, previewAgent, dev.port); err == nil {
		t.Error("the removed device opened the port")
	}
	if err := echo(wsB); err != nil {
		t.Errorf("the other device lost its WebSocket: %v", err)
	}
	pt.eventually("the end of the requests", func() bool { return pt.running(dev.port) == 1 })
}

func (pt *previewTest) running(port int) int {
	pt.p.mu.Lock()
	defer pt.p.mu.Unlock()
	return len(pt.p.ports[port].running)
}

func (pt *previewTest) eventually(what string, ok func() bool) {
	pt.Helper()
	for deadline := time.Now().Add(waitLimit); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			pt.Fatalf("not in time: %s", what)
		}
	}
}

func TestPreviewShutdown(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	address, token := pt.open(pt.a, dev.port)
	ws := pt.webSocket(address, token)
	stuck := pt.webSocket(address, token)
	if err := stuck.Write(context.Background(), websocket.MessageText, []byte("flood")); err != nil {
		t.Fatal(err)
	}
	events := pt.events(address, token)

	pt.shutdown()
	wantClosed(t, "WebSocket", echo(ws))
	_, err := io.ReadAll(events.Body)
	wantClosed(t, "events", err)
	if _, err := pt.client.Do(pt.request(address, token)); err == nil {
		t.Error("the port is open")
	}
	if _, _, err := pt.p.open(context.Background(), pt.a, previewAgent, dev.port); err == nil {
		t.Error("the port opened again")
	}
}

func TestPreviewShutdownWhileAPortOpens(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	listen := pt.p.listen
	started, goOn := make(chan struct{}), make(chan struct{})
	pt.p.listen = func(port int) (net.Listener, error) {
		close(started)
		<-goOn
		return listen(port)
	}
	result := make(chan error)
	go func() {
		_, _, err := pt.p.open(context.Background(), pt.a, previewAgent, dev.port)
		result <- err
	}()
	<-started
	pt.shutdown()
	close(goOn)
	if err := <-result; !errors.Is(err, errStopping) {
		t.Errorf("error = %v", err)
	}
	if _, err := pt.public[dev.port](context.Background()); err == nil {
		t.Error("the port is open")
	}
}

func TestPreviewOpen(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	pt.list(dev.port, false)
	wantCode := func(agent string, want protocol.ErrorCode) {
		t.Helper()
		_, _, err := pt.p.open(context.Background(), pt.a, agent, dev.port)
		var failure *chasm.Error
		if !errors.As(err, &failure) || failure.Code != want {
			t.Errorf("error = %v, want %s", err, want)
		}
	}
	wantCode(previewAgent, protocol.ErrorUnknownPreview)

	pt.list(dev.port, true)
	pt.refuse = errors.New("no certificate")
	if _, _, err := pt.p.open(context.Background(), pt.a, previewAgent, dev.port); err == nil {
		t.Error("the port opened")
	}
	pt.listens = 0

	tokens := make([]string, 20)
	var wg sync.WaitGroup
	for i := range tokens {
		wg.Go(func() {
			_, tokens[i], _ = pt.p.open(context.Background(), []string{pt.a, pt.b}[i%2], previewAgent, dev.port)
		})
	}
	wg.Wait()
	for i, token := range tokens {
		if token == "" || token != tokens[i%2] {
			t.Errorf("token %d = %q, want %q", i, token, tokens[i%2])
		}
	}
	if pt.listens != 1 {
		t.Errorf("%d listeners, want 1", pt.listens)
	}

	// The dev server restarts, so it is not in the list for a moment.
	pt.list(dev.port, false)
	if _, token := pt.open(pt.a, dev.port); token != tokens[0] {
		t.Error("the device got a new token")
	}
	wantCode("agent-gone", protocol.ErrorUnknownAgent)
}

// pipeListener lets synctest control the time, which it cannot do with
// sockets.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func (l *pipeListener) dial(ctx context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, errors.New("connection refused")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// newPipePreviewTest returns a test without sockets, and the port of its dev
// server.
func newPipePreviewTest(t *testing.T) (*previewTest, int) {
	pt := newPreviewTest(t)
	pt.newListener = func() (net.Listener, func(context.Context) (net.Conn, error), error) {
		ln := newPipeListener()
		return ln, ln.dial, nil
	}
	devLn := newPipeListener()
	dev := &http.Server{Handler: &devServer{}}
	go dev.Serve(devLn)
	t.Cleanup(func() { dev.Close() })
	pt.p.dial = func(ctx context.Context, _, _ string) (net.Conn, error) { return devLn.dial(ctx) }
	pt.list(5173, true)
	return pt, 5173
}

func (pt *previewTest) isOpen(port int) bool {
	synctest.Wait()
	pt.p.mu.Lock()
	defer pt.p.mu.Unlock()
	return pt.p.ports[port] != nil
}

func TestPreviewClosesWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pt, port := newPipePreviewTest(t)
		address, token := pt.open(pt.a, port)
		almost := previewIdle - time.Second
		time.Sleep(almost)
		pt.wantStatus(address, token, http.StatusOK)
		time.Sleep(almost)
		pt.open(pt.b, port)
		time.Sleep(almost)
		// A request without a token is not a use.
		pt.wantStatus(address, "wrong", http.StatusForbidden)
		if !pt.isOpen(port) {
			t.Fatal("the port closed too early")
		}
		time.Sleep(time.Second)
		if pt.isOpen(port) {
			t.Fatal("the port is open")
		}
		if _, err := pt.client.Do(pt.request(address, token)); err == nil {
			t.Error("the port answers")
		}

		_, again := pt.open(pt.a, port)
		if again == token {
			t.Error("the port kept its token")
		}
		pt.wantStatus(address, token, http.StatusForbidden)
		pt.wantStatus(address, again, http.StatusOK)
	})
}

func TestPreviewStaysOpenWhileUsed(t *testing.T) {
	for _, kind := range []string{"WebSocket", "events"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pt, port := newPipePreviewTest(t)
				address, token := pt.open(pt.a, port)
				var closeIt func()
				if kind == "WebSocket" {
					ws := pt.webSocket(address, token)
					closeIt = func() { ws.CloseNow() }
				} else {
					res := pt.events(address, token)
					closeIt = func() { res.Body.Close() }
				}
				// These uses must not start the idle time.
				pt.wantStatus(address, token, http.StatusOK)
				pt.open(pt.b, port)
				time.Sleep(3 * previewIdle)
				if !pt.isOpen(port) {
					t.Fatal("the port closed under an open connection")
				}
				closeIt()
				time.Sleep(previewIdle - time.Second)
				if !pt.isOpen(port) {
					t.Fatal("the port closed too early")
				}
				time.Sleep(2 * time.Second)
				if pt.isOpen(port) {
					t.Error("the port is open")
				}
			})
		})
	}
}

// The idle timer fires at the same moment as an openPreview.
func TestPreviewOpenAtTheIdleTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pt, port := newPipePreviewTest(t)
		pt.open(pt.a, port)
		for range 100 {
			time.Sleep(previewIdle)
			address, token := pt.open(pt.a, port)
			pt.wantStatus(address, token, http.StatusOK)
		}
	})
}

func TestOpenPreviewRequest(t *testing.T) {
	pt := newPreviewTest(t)
	dev := pt.startDev()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	c := &conn{ctx: ctx, device: pt.a, previews: pt.p, queue: newWriteQueue(8, 8)}
	next := func() protocol.ServerMessage {
		t.Helper()
		data, ok := c.queue.dequeue(ctx)
		if !ok {
			t.Fatal("no answer")
		}
		msg, err := protocol.DecodeServer(data)
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}

	c.openPreviewReq(protocol.OpenPreview{ID: 1, Agent: previewAgent, Port: dev.port})
	address, token := pt.open(pt.a, dev.port)
	if got, want := next(), (protocol.Preview{Re: 1, URL: address, Token: token}); got != want {
		t.Errorf("first answer = %+v", got)
	}
	if got := next(); got != (protocol.OK{Re: 1}) {
		t.Errorf("second answer = %+v", got)
	}

	c.openPreviewReq(protocol.OpenPreview{ID: 2, Agent: previewAgent, Port: 443})
	if got := next().(protocol.Error); got.Code != protocol.ErrorUnknownPreview || *got.Re != 2 {
		t.Errorf("answer = %+v", got)
	}
	other := pt.startDev()
	pt.refuse = errors.New("no certificate")
	c.openPreviewReq(protocol.OpenPreview{ID: 3, Agent: previewAgent, Port: other.port})
	if got := next().(protocol.Error); got.Code != protocol.ErrorServer || *got.Re != 3 {
		t.Errorf("answer = %+v", got)
	}
}
