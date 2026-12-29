package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"reflect"
	"regexp"
	"sync"
	"time"

	"rekku/internal/protocol"
)

const (
	// answerTimeout is how long the server waits for Chasm before a request of
	// the phone fails. Keep it shorter than requestTimeout in
	// ServerSocket.swift.
	answerTimeout = 10 * time.Second
	// actionLife is longer than the 60 seconds in which the phone sends an
	// action again.
	actionLife = 70 * time.Second
	backoffMin = time.Second
	backoffMax = 30 * time.Second
	// keptActions is for how many actions the client keeps what a retry or
	// the agent list needs.
	keptActions = 256
)

const (
	messageOutdated = "Chasm was updated, run `just chasm-bridge`"
	messageMissing  = "The bridge to Chasm is not installed, run `just chasm-bridge`"
)

var ErrChatClosed = errors.New("chasm: the chat is closed")

var errRefused = unavailable("The bridge to Chasm cannot read this chat. Run `just chasm-bridge` on the Mac.")

// Config configures a Client.
type Config struct {
	// Bridge is the path of the chasm binary that has "ctl bridge".
	Bridge string
	// Channel is the Chasm channel, for example "stable".
	Channel string
	// DataDir is the folder with the data folder of each channel. If it is
	// empty, the client uses the one of Chasm.
	DataDir string
	// These get each change, one at a time and in order.
	OnState       func(protocol.Chasm)
	OnAgents      func([]protocol.Agent)
	OnProjects    func([]protocol.Project)
	OnSetups      func([]protocol.Setup)
	OnAutomations func([]protocol.AutomationRun)
	OnUsage       func([]protocol.UsagePlan)
}

// Client is the connection to Chasm. It runs one bridge process, and starts
// it again when it ends. It is safe for concurrent use.
type Client struct {
	cfg           Config
	log           *onceLog
	answerTimeout time.Duration
	modelsTimeout time.Duration
	actionLife    time.Duration
	backoffMin    time.Duration
	backoffMax    time.Duration
	stopTimeout   time.Duration

	// publishMu keeps the calls of the callbacks in order. Lock it before mu.
	publishMu sync.Mutex

	mu    sync.Mutex
	state protocol.Chasm
	index *index
	// agents, projects, setups, automations, and usage are what the callbacks
	// got last. listed is true after the first time.
	agents      []protocol.Agent
	projects    []protocol.Project
	setups      []protocol.Setup
	automations []protocol.AutomationRun
	usage       []protocol.UsagePlan
	listed      bool
	proc        *process // nil while no bridge runs
	// lastID is the last ID of a subscription or a fetch. The next process
	// goes on from it, so that no ID is used two times.
	lastID   uint32
	subs     map[uint32]*subscription
	fetches  map[uint32]chan variant
	acks     map[string]*ack
	chats    map[*Chat]struct{}
	payloads *recent[json.RawMessage]
}

type subscription struct {
	// apply takes a message of the topic, and reports whether it can have
	// changed the lists for the phone.
	apply func(msg variant) bool
	// refused, if set, runs when the bridge does not take the subscription. It
	// can change the lists for the phone.
	refused func()
	// answered is true after the first message of the topic.
	answered bool
}

// ack is an action that waits for its Ack. The result channels have room for
// one result.
type ack struct {
	waiters []chan variant
	expiry  *time.Timer
}

// New returns a client. Run connects it.
func New(cfg Config) *Client {
	log := newOnceLog()
	return &Client{
		cfg:           cfg,
		log:           log,
		answerTimeout: answerTimeout,
		modelsTimeout: modelsTimeout,
		actionLife:    actionLife,
		backoffMin:    backoffMin,
		backoffMax:    backoffMax,
		stopTimeout:   stopTimeout,
		state:         protocol.Chasm{State: protocol.ChasmConnecting},
		index:         newIndex(log),
		subs:          map[uint32]*subscription{},
		fetches:       map[uint32]chan variant{},
		acks:          map[string]*ack{},
		chats:         map[*Chat]struct{}{},
		payloads:      newRecent[json.RawMessage](keptActions),
	}
}

// State returns the state of the connection.
func (c *Client) State() protocol.Chasm {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Run keeps the bridge running until ctx ends.
func (c *Client) Run(ctx context.Context) {
	delay := c.backoffMin
	for {
		welcomed, st := c.runBridge(ctx)
		if ctx.Err() != nil {
			return
		}
		c.setState(st)
		if welcomed {
			delay = c.backoffMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, c.backoffMax)
	}
}

// outdatedBridge matches what the bridge prints when it ends because chasmd
// speaks another protocol version, or does not serve a build this old.
var outdatedBridge = regexp.MustCompile(`chasmd .*speaks protocol|chasmd answered with protocol|OlderBuild`)

// runBridge runs one bridge process until it ends. It reports whether the
// bridge reached Chasm, and the state after its end.
func (c *Client) runBridge(ctx context.Context) (welcomed bool, st protocol.Chasm) {
	st = protocol.Chasm{State: protocol.ChasmConnecting}
	p, err := startProcess(c.cfg.Bridge, c.cfg.Channel, c.stopTimeout)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			st.Message = messageMissing
		} else {
			st.Message = "The bridge to Chasm does not start"
			slog.Warn("cannot start the Chasm bridge", "path", c.cfg.Bridge, "err", err)
		}
		return false, st
	}
	stop := context.AfterFunc(ctx, p.stop)
	defer stop()

	c.mu.Lock()
	c.proc = p
	// The workspace comes first, so that the first agent list usually has its
	// order already. The list does not wait for it.
	c.subscribeLocked(WorkspaceTopic(), subscription{apply: c.index.workspace.apply})
	c.subscribeLocked(IndexTopic(), subscription{apply: c.index.apply})
	c.subscribeLocked(JobsTopic(), subscription{
		apply:   c.index.jobs.apply,
		refused: func() { c.index.jobs.known, c.index.jobs.web = true, nil },
	})
	for chat := range c.chats {
		c.followLocked(chat)
	}
	c.mu.Unlock()

	for line := range p.lines {
		welcomed = c.handle(line) || welcomed
	}
	err = p.wait()

	c.mu.Lock()
	c.proc = nil
	clear(c.subs)
	for id, ch := range c.fetches {
		delete(c.fetches, id)
		close(ch)
	}
	for id, a := range c.acks {
		delete(c.acks, id)
		a.expiry.Stop()
		for _, ch := range a.waiters {
			close(ch)
		}
	}
	c.mu.Unlock()

	if ctx.Err() == nil {
		stderr := p.stderr.String()
		slog.Warn("the Chasm bridge ended", "err", err, "stderr", stderr)
		if outdatedBridge.MatchString(stderr) {
			st = protocol.Chasm{State: protocol.ChasmOutdated, Message: messageOutdated}
		}
	}
	return welcomed, st
}

func (c *Client) setState(st protocol.Chasm) {
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	c.publishState(st)
}

// publishState is setState for a caller that has publishMu.
func (c *Client) publishState(st protocol.Chasm) {
	c.mu.Lock()
	changed := c.state != st
	c.state = st
	c.mu.Unlock()
	if changed {
		slog.Info("Chasm connection", "state", st.State, "message", st.Message)
		if c.cfg.OnState != nil {
			c.cfg.OnState(st)
		}
	}
}

// handle takes one line of the bridge, and reports whether it is a Welcome.
// Only the goroutine of Run calls it.
func (c *Client) handle(line []byte) bool {
	var msg variant
	_ = json.Unmarshal(line, &msg)
	switch msg.name {
	case "Welcome":
		var body struct {
			Phase variant `json:"phase"`
		}
		_ = decode(msg.body, &body)
		c.mu.Lock()
		c.index.phase = body.Phase
		c.mu.Unlock()
		c.setState(phaseState(body.Phase))
		return true
	case "Disconnected":
		c.setState(protocol.Chasm{State: protocol.ChasmConnecting})
	case "Topic":
		var body struct {
			ID  uint32  `json:"id"`
			Msg variant `json:"msg"`
		}
		_ = decode(msg.body, &body)
		c.topic(body.ID, body.Msg)
	case "Fetched":
		var body struct {
			ID   uint32  `json:"id"`
			Body variant `json:"body"`
		}
		_ = decode(msg.body, &body)
		c.fetched(body.ID, body.Body)
	case "Ack":
		var body struct {
			ActionID string  `json:"action_id"`
			Result   variant `json:"result"`
		}
		_ = decode(msg.body, &body)
		c.acked(body.ActionID, body.Result)
	case "Error":
		c.bridgeError(msg.body)
	case "AttentionRaised", "AttentionCleared", "TerminalNotice", "WorktreeRemoved", "DaemonReady":
		// The rows of the Index topic have all that Rekku shows of these.
	default:
		c.log.skip("line", msg.name)
	}
	return false
}

func phaseState(phase variant) protocol.Chasm {
	st := protocol.Chasm{State: protocol.ChasmConnecting}
	switch phase.name {
	case "Recovering":
		st.Message = "Chasm is starting"
	case "Failed":
		st.Message = "Chasm has a problem on the Mac"
	case "ShuttingDown":
		st.Message = "Chasm is stopping"
	default:
		st.State = protocol.ChasmConnected
	}
	return st
}

func (c *Client) topic(id uint32, msg variant) {
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	c.mu.Lock()
	sub := c.subs[id]
	if sub == nil {
		c.mu.Unlock()
		return
	}
	sub.answered = true
	var calls []func()
	if sub.apply(msg) {
		c.finishStartedLocked()
		calls = c.updateLocked()
	}
	phase := c.index.phase
	c.mu.Unlock()
	c.publishState(phaseState(phase))
	for _, call := range calls {
		call()
	}
}

// publish gives the lists that changed to the callbacks.
func (c *Client) publish() {
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	c.mu.Lock()
	calls := c.updateLocked()
	c.mu.Unlock()
	for _, call := range calls {
		call()
	}
}

// updateLocked makes the lists for the phone again, and returns the calls of
// the callbacks for those that are new. The caller must have publishMu until
// it has made the calls.
func (c *Client) updateLocked() []func() {
	if !c.index.loaded {
		return nil
	}
	for chat := range c.chats {
		if chat.view.setRow(c.index.sessions[chat.agent]) {
			chat.signal()
		}
	}
	c.index.noteStarts()
	first := !c.listed
	c.listed = true
	var calls []func()
	// Publish automations before agents so PanelScheduler has both snapshots
	// when HandleAgents seeds the initial Live Activity state.
	calls = appendNew(calls, first, &c.automations, c.index.automationsList(), c.cfg.OnAutomations)
	calls = appendNew(calls, first, &c.agents, c.index.agents(), c.cfg.OnAgents)
	calls = appendNew(calls, first, &c.projects, c.index.listProjects(), c.cfg.OnProjects)
	calls = appendNew(calls, first, &c.setups, c.index.setups(), c.cfg.OnSetups)
	return appendNew(calls, first, &c.usage, c.index.usage, c.cfg.OnUsage)
}

// appendNew adds a call of take with list to calls, unless list is what take
// got last.
func appendNew[T any](calls []func(), first bool, last *[]T, list []T, take func([]T)) []func() {
	if !first && reflect.DeepEqual(*last, list) {
		return calls
	}
	*last = list
	if take == nil {
		return calls
	}
	return append(calls, func() { take(list) })
}

func (c *Client) fetched(id uint32, body variant) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.fetches[id]; ch != nil {
		delete(c.fetches, id)
		ch <- body
	}
}

func (c *Client) acked(action string, result variant) {
	agent := createdAgent(result)
	c.mu.Lock()
	c.index.noteStart(action, agent)
	c.finishLocked(action, result)
	c.mu.Unlock()
	if agent != "" {
		c.publish()
	}
}

// createdAgent returns the agent that an action made, or an empty string.
func createdAgent(result variant) string {
	var done struct {
		Created struct {
			Session  target
			Worktree target
		} `json:"created"`
	}
	if result.name == "Done" {
		_ = decode(result.body, &done)
	}
	return cmp.Or(done.Created.Session.Session, done.Created.Worktree.Session)
}

// finishStartedLocked ends the wait of each action whose operation Chasm
// shows. Chasm sends the Ack of such an action only when the operation ends,
// which can take many minutes, and a restart of the bridge in the meantime
// would cut each open chat.
func (c *Client) finishStartedLocked() {
	for action := range c.acks {
		if c.index.opStarted(action) {
			c.finishLocked(action, variant{name: "Done"})
		}
	}
}

// finishLocked gives the result of an action to those who wait for it.
func (c *Client) finishLocked(action string, result variant) {
	a := c.acks[action]
	if a == nil {
		return
	}
	delete(c.acks, action)
	a.expiry.Stop()
	for _, ch := range a.waiters {
		ch <- result
	}
}

// quoted matches all from the first to the last quotation mark. The bridge
// quotes a value that it did not expect, which can be the text of a prompt, and
// the log must not have that.
var quoted = regexp.MustCompile(`(?s)".*"`)

// bridgeError takes the bridge's answer to a command that it could not read.
func (c *Client) bridgeError(data json.RawMessage) {
	var body struct {
		Message  string  `json:"message"`
		ID       *uint32 `json:"id"`
		ActionID string  `json:"action_id"`
	}
	_ = decode(data, &body)
	body.Message = quoted.ReplaceAllLiteralString(body.Message, `"…"`)
	slog.Warn("the Chasm bridge refused a command", "message", body.Message)
	if body.ActionID != "" {
		c.acked(body.ActionID, variant{name: "Rejected", body: encode(map[string]any{
			"reason": map[string]any{"BridgeError": map[string]string{"message": body.Message}},
		})})
	}
	if body.ID != nil {
		c.fetched(*body.ID, variant{name: "Err"})
		c.subscriptionRefused(*body.ID)
	}
}

func (c *Client) subscriptionRefused(id uint32) {
	c.mu.Lock()
	sub := c.subs[id]
	// An answered subscription still works. The error is then about another
	// command with its ID, for example LoadOlder.
	if sub == nil || sub.answered {
		c.mu.Unlock()
		return
	}
	delete(c.subs, id)
	if sub.refused != nil {
		sub.refused()
	}
	c.mu.Unlock()
	c.publish()
}

// readyLocked returns an error for the phone unless Chasm is connected and
// has the agent.
func (c *Client) readyLocked(agent string) error {
	return c.readyIfLocked(c.index.has(agent))
}

// actionReadyLocked is readyLocked for the target of an action.
func (c *Client) actionReadyLocked(p *pending) error {
	switch {
	case p.on == onSetup, p.on == onAutomation:
		return c.connectedLocked()
	case p.on == onProject:
		if err := c.connectedLocked(); err != nil {
			return err
		}
		project, ok := c.index.projects[p.project]
		if !ok {
			return errUnknownProject
		}
		if p.needsGit && !project.isRepository() {
			return badMessage("This project has no git repository, so it has no worktrees.")
		}
		return nil
	case p.archivedToo:
		return c.readyIfLocked(c.index.hasOrArchived(p.agent))
	}
	return c.readyLocked(p.agent)
}

func (c *Client) readyIfLocked(known bool) error {
	if err := c.connectedLocked(); err != nil {
		return err
	}
	if !known {
		return &Error{Code: protocol.ErrorUnknownAgent, Message: "This agent does not exist any more."}
	}
	return nil
}

func (c *Client) connectedLocked() error {
	if c.proc == nil || c.state.State != protocol.ChasmConnected || !c.index.loaded {
		return unavailable(cmp.Or(c.state.Message, "The Mac has no connection to Chasm now") + ".")
	}
	return nil
}

func (c *Client) newIDLocked() uint32 {
	c.lastID++
	return c.lastID
}

func (c *Client) subscribeLocked(topic any, sub subscription) uint32 {
	id := c.newIDLocked()
	c.subs[id] = &sub
	c.proc.send(Subscribe(id, topic))
	return id
}

func (c *Client) unsubscribeLocked(id uint32) {
	if c.subs[id] == nil {
		return
	}
	delete(c.subs, id)
	c.proc.send(Unsubscribe(id))
}

// Act runs an action of the phone and waits for its result. An error for the
// phone is an *Error.
func (c *Client) Act(ctx context.Context, msg protocol.ClientMessage) error {
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	p, err := newPending(msg)
	if err != nil {
		return err
	}
	c.mu.Lock()
	err = c.actionReadyLocked(p)
	if err == nil && p.payload == nil {
		p.payload, _ = c.payloads.get(p.id)
		if p.payload == nil && p.fromProject != nil {
			p.payload = p.fromProject(c.index.projects[p.project])
			c.payloads.put(p.id, p.payload)
		}
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if p.payload == nil {
		l, err := c.liveState(ctx, p.agent)
		if err != nil {
			return err
		}
		if p.payload, err = p.fromLive(l); err != nil {
			return err
		}
		c.mu.Lock()
		c.payloads.put(p.id, p.payload)
		p.payload, _ = c.payloads.get(p.id)
		c.mu.Unlock()
	}
	result, err := c.sendAction(ctx, p)
	if err != nil {
		return err
	}
	return p.actError(result)
}

// actError returns the error for the phone in the result of an Ack, or nil.
func (p *pending) actError(result variant) error {
	if result.name == "Done" {
		return nil
	}
	var rejected struct {
		Reason variant `json:"reason"`
	}
	_ = decode(result.body, &rejected)
	return p.rejection(rejected.Reason)
}

// sendAction sends the action and waits for its Ack, or until Chasm shows the
// worktree operation that it started. If there is neither in time, the phone
// can send the action again, because Chasm runs its ID only one time.
func (c *Client) sendAction(ctx context.Context, p *pending) (variant, error) {
	c.mu.Lock()
	if err := c.actionReadyLocked(p); err != nil {
		c.mu.Unlock()
		return variant{}, err
	}
	if p.on == onProject {
		c.index.phoneActions.put(p.id, struct{}{})
	}
	if c.index.opStarted(p.id) {
		c.mu.Unlock()
		// The action can be new for a server that started again.
		c.publish()
		return variant{name: "Done"}, nil
	}
	a := c.acks[p.id]
	if a == nil {
		proc := c.proc
		// The bridge keeps an action until Chasm answers, also over a
		// lost connection. Without a new bridge, a prompt could run
		// long after the phone gave up on it.
		a = &ack{expiry: time.AfterFunc(c.actionLife, func() {
			slog.Warn("Chasm did not answer an action; starting the bridge again")
			proc.stop()
		})}
		c.acks[p.id] = a
		c.proc.send(Act(p.id, p.payload))
	}
	ch := make(chan variant, 1)
	a.waiters = append(a.waiters, ch)
	c.mu.Unlock()

	select {
	case result, ok := <-ch:
		if ok {
			return result, nil
		}
		return variant{}, unavailable("The connection to Chasm was lost.")
	case <-ctx.Done():
		return variant{}, unavailable("Chasm did not answer in time.")
	}
}

// subscribeOnce subscribes to topic, returns the first value extract yields,
// and unsubscribes before returning.
func subscribeOnce[T any](ctx context.Context, c *Client, topic any, extract func(variant) (T, bool)) (T, error) {
	var zero T
	c.mu.Lock()
	if c.proc == nil {
		c.mu.Unlock()
		return zero, unavailable("The connection to Chasm was lost.")
	}
	proc := c.proc
	ch := make(chan T, 1)
	id := c.subscribeLocked(topic, subscription{
		apply: func(msg variant) bool {
			if val, ok := extract(msg); ok {
				select {
				case ch <- val:
				default:
				}
			}
			return false
		},
		refused: func() { close(ch) },
	})
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.proc == proc {
			c.unsubscribeLocked(id)
		}
	}()
	select {
	case val, ok := <-ch:
		if !ok {
			return zero, errRefused
		}
		return val, nil
	case <-proc.ended:
		return zero, unavailable("The connection to Chasm was lost.")
	case <-ctx.Done():
		return zero, unavailable("Chasm did not answer in time.")
	}
}

// liveState returns the live state of an agent, from an open chat or from
// Chasm.
func (c *Client) liveState(ctx context.Context, agent string) (*live, error) {
	c.mu.Lock()
	for chat := range c.chats {
		if chat.agent == agent && chat.view.state != nil {
			defer c.mu.Unlock()
			return chat.view.state, nil
		}
	}
	c.mu.Unlock()
	return subscribeOnce(ctx, c, LiveTopic(agent), func(msg variant) (*live, bool) {
		l := liveOf(msg, c.log)
		return l, l != nil
	})
}

// fetchContent gets a part of the content of an item.
func (c *Client) fetchContent(ctx context.Context, agent, item string, offset, limit int) (string, int, error) {
	result, err := c.fetch(ctx, func(id uint32) (json.RawMessage, error) {
		return FetchItem(id, agent, item, offset, limit), c.readyLocked(agent)
	})
	if err != nil {
		return "", 0, err
	}
	return itemContent(result, c.log)
}

// fetch sends a Fetch and waits for the body of its answer. command makes it
// under c.mu, and nothing is sent if it fails. The body is empty if the bridge
// ends first.
func (c *Client) fetch(ctx context.Context, command func(id uint32) (json.RawMessage, error)) (variant, error) {
	c.mu.Lock()
	id := c.newIDLocked()
	line, err := command(id)
	if err != nil {
		c.mu.Unlock()
		return variant{}, err
	}
	ch := make(chan variant, 1)
	c.fetches[id] = ch
	c.proc.send(line)
	c.mu.Unlock()

	select {
	case result := <-ch:
		return result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.fetches, id)
		c.mu.Unlock()
		return variant{}, unavailable("Chasm did not answer in time.")
	}
}

// itemContent reads the body of a Fetched.
func itemContent(result variant, log *onceLog) (text string, total int, err error) {
	if result.name != "Ok" {
		var reason variant
		_ = decode(result.body, &reason)
		if reason.name == "NotFound" {
			return "", 0, errNoContent
		}
		return "", 0, unavailable("Chasm did not give the content.")
	}
	var body variant
	_ = decode(result.body, &body)
	var content struct {
		Text  string `json:"text"`
		Total int    `json:"total"`
	}
	if body.name != "ItemContent" || decode(body.body, &content) != nil {
		log.skip("fetch", body.name)
		return "", 0, errNoContent
	}
	return content.Text, content.Total, nil
}

// Chat is one open chat of one phone. Next gives its messages.
type Chat struct {
	client *Client
	agent  string
	count  int
	// ready has a value when Next can have a new message.
	ready chan struct{}
	done  chan struct{}

	// client.mu guards these.
	view       *chatView
	timelineID uint32
	liveID     uint32
	ended      error // why the chat has ended, or nil
}

// OpenChat follows the chat of an agent, from its newest count items on. The
// caller must close the chat.
func (c *Client) OpenChat(agent string, count int) (*Chat, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.readyLocked(agent); err != nil {
		return nil, err
	}
	chat := &Chat{
		client: c,
		agent:  agent,
		count:  count,
		ready:  make(chan struct{}, 1),
		done:   make(chan struct{}),
		view:   newChatView(agent, c.log, c.index),
	}
	c.chats[chat] = struct{}{}
	c.followLocked(chat)
	return chat, nil
}

// followLocked subscribes the topics of the chat in the current process.
func (c *Client) followLocked(chat *Chat) {
	follow := func(topic any, take func(variant)) uint32 {
		return c.subscribeLocked(topic, subscription{
			apply: func(msg variant) bool {
				take(msg)
				chat.signal()
				return false
			},
			refused: func() { chat.endLocked(errRefused) },
		})
	}
	chat.timelineID = follow(TimelineTopic(chat.agent, chat.count), chat.view.timeline)
	chat.liveID = follow(LiveTopic(chat.agent), chat.view.live)
}

func (chat *Chat) signal() {
	select {
	case chat.ready <- struct{}{}:
	default:
	}
}

// Close stops following the chat.
func (chat *Chat) Close() {
	c := chat.client
	c.mu.Lock()
	defer c.mu.Unlock()
	chat.endLocked(ErrChatClosed)
}

func (chat *Chat) endLocked(reason error) {
	if chat.ended != nil {
		return
	}
	c := chat.client
	chat.ended = reason
	close(chat.done)
	delete(c.chats, chat)
	c.unsubscribeLocked(chat.timelineID)
	c.unsubscribeLocked(chat.liveID)
}

// Next waits for the next message for the phone. Only one goroutine may call
// it. It fails when ctx ends or the chat is closed, and with an *Error for the
// phone when the bridge refuses the chat.
func (chat *Chat) Next(ctx context.Context) (protocol.ServerMessage, error) {
	c := chat.client
	for {
		c.mu.Lock()
		if err := chat.ended; err != nil {
			c.mu.Unlock()
			return nil, err
		}
		msg, wait := chat.view.next(time.Now())
		c.mu.Unlock()
		if msg != nil {
			return msg, nil
		}
		var later <-chan time.Time
		if wait > 0 {
			later = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-chat.done:
		case <-chat.ready:
		case <-later:
		}
	}
}

// LoadOlder makes Next give a chatOlder message.
func (chat *Chat) LoadOlder() error {
	c := chat.client
	c.mu.Lock()
	defer c.mu.Unlock()
	if chat.ended != nil {
		return chat.ended
	}
	if err := c.readyLocked(chat.agent); err != nil {
		return err
	}
	if chat.view.requestOlder() {
		c.proc.send(LoadOlder(chat.timelineID))
	}
	chat.signal()
	return nil
}

// OpenItem returns the content of an item, and whether a part of it is left
// out.
func (chat *Chat) OpenItem(ctx context.Context, item string) ([]protocol.Section, bool, error) {
	c := chat.client
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	c.mu.Lock()
	found := chat.view.rows[item]
	if found == nil {
		c.mu.Unlock()
		return nil, false, &Error{Code: protocol.ErrorUnknownItem, Message: "This item is not in the chat any more."}
	}
	r := *found
	c.mu.Unlock()
	return r.detail(ctx, func(ctx context.Context, offset, limit int) (string, int, error) {
		return c.fetchContent(ctx, chat.agent, item, offset, limit)
	})
}
