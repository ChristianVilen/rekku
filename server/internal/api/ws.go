package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	readLimit    = 1 << 20
	helloTimeout = 10 * time.Second
	// A chat message can have a megabyte, and the phone a slow network.
	writeTimeout = 30 * time.Second
	// The pinger finds a phone that went away without a close, for example
	// an app that iOS suspended, so that its device gets pushes again.
	pingInterval = 30 * time.Second
	pingTimeout  = 20 * time.Second
)

// conn is one WebSocket connection of a phone.
//
// Goroutines: the handler goroutine reads the messages and answers the
// requests; it alone opens and closes the chat. Each request that waits for
// Chasm has a goroutine of its own. The writer goroutine does every write
// after welcome. The pump goroutine of the open chat moves its messages to the
// writer. The pinger checks that the phone is still there. The close frame and
// the pings and pongs are control frames, which the WebSocket library writes on
// its own.
type conn struct {
	ws       *websocket.Conn
	hub      *Hub
	store    *pair.Store
	previews *previews
	device   string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	wg       sync.WaitGroup // all goroutines but the handler and the pump

	// queue holds outbound messages for the writer.
	queue *writeQueue
	// requests has a value for each request that waits for Chasm.
	requests chan struct{}

	// chat is the open chat, or nil. Only the handler goroutine uses it.
	chat *openChat

	// removed means that the device is not paired any more.
	removed atomic.Bool
	// writing is true while write runs.
	writing atomic.Bool
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	d, _ := DeviceFrom(r.Context())
	node := infoFrom(r.Context()).node
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Most messages are small, so compression would only cost CPU.
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		slog.Warn("websocket accept failed", "device", d.ID, "err", err)
		return
	}
	ws.SetReadLimit(readLimit)
	ctx, cancel := context.WithCancelCause(context.Background())
	c := &conn{
		ws:       ws,
		hub:      s.hub,
		store:    s.store,
		previews: s.previews,
		device:   d.ID,
		ctx:      ctx,
		cancel:   cancel,
		queue:    newWriteQueue(controlQueue, chatQueue),
		requests: make(chan struct{}, maxRequests),
	}
	start := time.Now()
	if !s.hub.add(c) {
		ws.Close(websocket.StatusGoingAway, "server stopping")
		cancel(nil)
		return
	}
	slog.Info("websocket open", "device", d.ID, "node", node)

	err = c.serve()
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	c.cancel(nil)
	c.closeChat()
	ws.CloseNow()
	c.wg.Wait()
	s.hub.remove(c)
	slog.Info("websocket closed", "device", d.ID, "node", node,
		"duration", time.Since(start).Round(time.Second), "reason", err)
}

// serve runs the connection until it ends, and returns why it ended.
func (c *conn) serve() error {
	// CloseDevice misses a device that was removed after the token check
	// and before add.
	if !isPaired(c.store, c.device) {
		c.ws.Close(websocket.StatusPolicyViolation, "device removed")
		return errors.New("device removed")
	}

	hello, err := c.readHello()
	if err != nil {
		return err
	}
	if hello.Protocol != protocol.Version {
		c.writeNow(protocol.Error{
			Code:    protocol.ErrorProtocolVersion,
			Message: fmt.Sprintf("The app uses protocol version %d, and this server supports version %d.", hello.Protocol, protocol.Version),
		})
		c.ws.Close(websocket.StatusPolicyViolation, "unsupported protocol version")
		return fmt.Errorf("unsupported protocol version %d", hello.Protocol)
	}
	err = c.writeNow(protocol.Welcome{Protocol: protocol.Version, Server: Version, Hostname: macName(c.ctx)})
	if err != nil {
		return err
	}

	c.wg.Add(2)
	go c.writeLoop()
	go c.pingLoop()
	for {
		typ, data, err := c.ws.Read(c.ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText {
			c.handle(data)
		}
	}
}

// readHello reads the first message, which must be hello.
func (c *conn) readHello() (protocol.Hello, error) {
	// When ctx ends, the library closes the connection.
	ctx, cancel := context.WithTimeout(c.ctx, helloTimeout)
	defer cancel()
	typ, data, err := c.ws.Read(ctx)
	if err != nil {
		return protocol.Hello{}, fmt.Errorf("no hello: %w", err)
	}
	if typ == websocket.MessageText {
		if msg, err := protocol.DecodeClient(data); err == nil {
			if hello, ok := msg.(protocol.Hello); ok {
				return hello, nil
			}
		}
	}
	c.writeNow(protocol.Error{Code: protocol.ErrorBadMessage, Message: "The first message must be hello."})
	c.ws.Close(websocket.StatusPolicyViolation, "no hello")
	return protocol.Hello{}, errors.New("the first message is not hello")
}

// handle answers one text message.
func (c *conn) handle(data []byte) {
	// The close can take seconds, because its frame waits for a running write.
	if c.removed.Load() {
		return
	}
	msg, err := protocol.DecodeClient(data)
	if errors.Is(err, protocol.ErrUnknownType) {
		return
	}
	if err != nil {
		c.replyError(requestID(data), protocol.ErrorBadMessage, "The server could not decode the message.")
		return
	}
	switch m := msg.(type) {
	case protocol.Hello:
		c.replyError(nil, protocol.ErrorBadMessage, "The connection already has a hello.")
	case protocol.OpenChat:
		c.openChatReq(m)
	case protocol.CloseChat:
		c.closeChatReq(m)
	case protocol.LoadOlder:
		c.loadOlderReq(m)
	case protocol.OpenItem:
		c.openItemReq(m)
	case protocol.Prompt:
		c.prompt(m)
	case protocol.QueuedChange:
		c.background(func() { c.act(m.ID, m.Agent, "queued", m) })
	case protocol.Approve:
		c.background(func() { c.act(m.ID, m.Agent, "approve", m) })
	case protocol.Deny:
		c.background(func() { c.act(m.ID, m.Agent, "deny", m) })
	case protocol.Answer:
		c.background(func() { c.act(m.ID, m.Agent, "answer", m) })
	case protocol.Interrupt:
		c.background(func() { c.act(m.ID, m.Agent, "interrupt", m) })
	case protocol.MarkSeen:
		c.background(func() { c.act(m.ID, m.Agent, "markSeen", m) })
	case protocol.MarkAutomationSeen:
		c.background(func() { c.act(m.ID, "", "markAutomationSeen", m) })
	case protocol.Snooze:
		c.background(func() { c.act(m.ID, m.Agent, "snooze", m) })
	case protocol.Wake:
		c.background(func() { c.act(m.ID, m.Agent, "wake", m) })
	case protocol.Archive:
		c.background(func() { c.act(m.ID, m.Agent, "archive", m) })
	case protocol.Unarchive:
		c.background(func() { c.act(m.ID, m.Agent, "unarchive", m) })
	case protocol.Rename:
		c.background(func() { c.act(m.ID, m.Agent, "rename", m) })
	case protocol.SetModel:
		c.background(func() { c.act(m.ID, m.Agent, "setModel", m) })
	case protocol.SetEffort:
		c.background(func() { c.act(m.ID, m.Agent, "setEffort", m) })
	case protocol.SetMode:
		c.background(func() { c.act(m.ID, m.Agent, "setMode", m) })
	case protocol.StopTask:
		c.background(func() { c.act(m.ID, m.Agent, "stopTask", m) })
	case protocol.LoadModels:
		c.background(func() {
			models, err := c.hub.chasm.Models(c.ctx, m)
			c.answer(m.ID, models, err)
		})
	case protocol.NewAgent:
		c.newAgent(m)
	case protocol.SetupChange:
		c.background(func() { c.act(m.ID, c.hub.setupAgent(m.Setup), "setup", m) })
	case protocol.OpenPreview:
		c.background(func() { c.openPreviewReq(m) })
	case protocol.LoadChanges:
		c.background(func() {
			changes, err := c.hub.chasm.Changes(c.ctx, m)
			c.answer(m.ID, changes, err)
		})
	case protocol.LoadDiff:
		c.background(func() {
			diff, err := c.hub.chasm.Diff(c.ctx, m)
			c.answer(m.ID, diff, err)
		})
	case protocol.SetAwake:
		c.setAwakeReq(m)
	case protocol.PushConfig:
		c.pushConfigReq(m)
	case protocol.AppState:
		c.appStateReq(m)
	case protocol.LiveActivityConfig:
		c.liveActivityConfigReq(m)
	}
}

func (c *conn) openPreviewReq(m protocol.OpenPreview) {
	ctx, cancel := context.WithTimeout(c.ctx, previewTimeout)
	defer cancel()
	address, token, err := c.previews.open(ctx, c.device, m.Agent, m.Port)
	var failure *chasm.Error
	switch {
	case errors.As(err, &failure):
		c.replyFailure(m.ID, err)
	case err != nil:
		slog.Warn("cannot open a preview port", "device", c.device, "port", m.Port, "err", err)
		c.replyError(&m.ID, protocol.ErrorServer, "The server could not open the port.")
	default:
		c.send(protocol.Preview{Re: m.ID, URL: address, Token: token})
		c.replyOK(m.ID)
	}
}

// answer sends msg and then ok, or the error of the request.
func (c *conn) answer(id int64, msg protocol.ServerMessage, err error) {
	if err != nil {
		c.replyFailure(id, err)
		return
	}
	c.send(msg)
	c.replyOK(id)
}

// requestID reads the id of a message that does not decode, for the re of
// the error.
func requestID(data []byte) *int64 {
	var head struct {
		ID *int64 `json:"id"`
	}
	if json.Unmarshal(data, &head) != nil {
		return nil
	}
	return head.ID
}

func (c *conn) replyOK(id int64) {
	c.send(protocol.OK{Re: id})
}

func (c *conn) replyError(re *int64, code protocol.ErrorCode, message string) {
	c.send(protocol.Error{Re: re, Code: code, Message: message})
}

// send queues an answer for the writer. It waits while the control queue is
// full.
func (c *conn) send(msg protocol.ServerMessage) {
	c.queue.enqueueControl(c.ctx, mustEncode(msg))
}

// writeLoop does every write after welcome, until the connection ends. The
// state goes first, so that chasm, the lists, and awake follow welcome.
func (c *conn) writeLoop() {
	defer c.wg.Done()
	for {
		data, ok := c.queue.takeState()
		if !ok {
			break
		}
		if err := c.write(data); err != nil {
			c.cancel(err)
			return
		}
	}
	for {
		data, ok := c.queue.dequeue(c.ctx)
		if !ok {
			return
		}
		if err := c.write(data); err != nil {
			c.cancel(err)
			return
		}
	}
}

// writeNow writes a message at once. Only the handler goroutine calls it,
// before the writer starts.
func (c *conn) writeNow(msg protocol.ServerMessage) error {
	return c.write(mustEncode(msg))
}

// write writes one message. If the phone does not take it in time, the
// library closes the connection.
func (c *conn) write(data []byte) error {
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()
	c.writing.Store(true)
	defer c.writing.Store(false)
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

func (c *conn) pingLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
		// A write that hangs ends the connection after writeTimeout.
		if c.writing.Load() {
			continue
		}
		ctx, cancel := context.WithTimeout(c.ctx, pingTimeout)
		err := c.ws.Ping(ctx)
		// The library gives a ping only 5 seconds to go out. When it stops
		// before pingTimeout, a write that started in the meantime was in the
		// way, and the phone never got the ping. A missing pong takes until
		// pingTimeout.
		unsent := errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
		cancel()
		if unsent {
			continue
		}
		if err != nil {
			c.cancel(fmt.Errorf("ping: %w", err))
			return
		}
	}
}

// macName returns the name of the Mac for the welcome message.
func macName(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "scutil", "--get", "ComputerName").Output(); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(name, ".local")
}
