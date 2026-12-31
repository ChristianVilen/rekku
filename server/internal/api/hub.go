package api

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"rekku/internal/chasm"
	"rekku/internal/power"
	"rekku/internal/protocol"
	"rekku/internal/push"
)

// busyInterval is the shortest time between two agent lists, and between two
// automation lists, for the phones when only the counts of changes, the
// subagents, or the last activity of idle agents changed.
const busyInterval = time.Second

// busyList is a list for the phones that waits up to busyInterval if it has
// only busy changes.
type busyList struct {
	data []byte // the encoded message, nil before the first list
	put  func(*writeQueue, []byte)
	// sentAt is when the connections last got the list, and timer sends the
	// changes that wait, or is nil.
	sentAt time.Time
	timer  *time.Timer
}

func (l *busyList) stopTimer() {
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}

type pushNotifier interface {
	SetDeviceActive(deviceID string, active bool)
	DeviceClosed(deviceID string)
	ResetAgent(agentID, requestID string)
	ResetAutomationRun(runID string)
	HandleAgents(list []protocol.Agent)
	HandleAutomations(list []protocol.AutomationRun)
	DeviceDisconnected(deviceID string)
}

// Hub holds what the WebSocket connections share: the state of the connection
// to Chasm, the latest agent list, and the open connections. It sends each
// change to each connection. It is safe for concurrent use.
type Hub struct {
	power *power.Manager
	// chasm does the requests of the phones. SetClient sets it before the
	// server starts.
	chasm *chasm.Client
	// act overrides chasm.Act in tests.
	act func(context.Context, protocol.ClientMessage) (protocol.OK, error)

	mu          sync.Mutex
	notifier    pushNotifier
	panel       *push.PanelScheduler
	connected   bool   // to Chasm
	state       []byte // the encoded chasm message
	agents      busyList
	agentList   []protocol.Agent
	projects    []byte // the encoded projects message, nil before the first list
	setups      []byte // the encoded setups message, nil before the first list
	setupList   []protocol.Setup
	automations busyList
	runList     []protocol.AutomationRun
	// usage is nil before the first list. It is not encoded, because the
	// windows that ended are left out each time that it is sent.
	usage  []protocol.UsagePlan
	awake  []byte // the encoded awake message
	conns  map[*conn]struct{}
	closed bool
	// wg counts the connections in conns. Shutdown waits for it.
	wg sync.WaitGroup
}

// NewHub returns a hub without a connection to Chasm.
func NewHub(pm *power.Manager) *Hub {
	awake := protocol.Awake{}
	if pm != nil {
		awake = awakeMessage(pm.State())
	}
	return &Hub{
		power:       pm,
		state:       mustEncode(protocol.Chasm{State: protocol.ChasmConnecting}),
		agents:      busyList{put: (*writeQueue).setAgents},
		automations: busyList{put: (*writeQueue).setAutomations},
		awake:       mustEncode(awake),
		conns:       map[*conn]struct{}{},
	}
}

// SetClient registers the client that does the requests of the phones.
func (h *Hub) SetClient(c *chasm.Client) {
	h.chasm = c
}

// SetNotifier registers a push notifier that receives every agent and
// automation list and the appState of each device.
func (h *Hub) SetNotifier(n *push.Notifier) {
	h.mu.Lock()
	if n == nil {
		h.notifier = nil
	} else {
		h.notifier = n
	}
	h.mu.Unlock()
}

// SetPanel registers the Live Activity panel scheduler for agent, automation,
// and keep-awake updates.
func (h *Hub) SetPanel(p *push.PanelScheduler) {
	h.mu.Lock()
	h.panel = p
	h.mu.Unlock()
	if h.power != nil && p != nil {
		p.HandleAwake(awakeUntil(h.power.State()))
	}
}

func awakeUntil(st power.State) int64 {
	if st.Active && !st.ManualUntil.IsZero() {
		return st.ManualUntil.Unix()
	}
	return 0
}

func (h *Hub) liveActivityConfigChanged(deviceID string, panelShown *bool) {
	h.mu.Lock()
	panel := h.panel
	h.mu.Unlock()
	panel.LiveActivityConfigChanged(deviceID, panelShown)
}

func (h *Hub) setDeviceActive(deviceID string, active bool) {
	h.mu.Lock()
	notifier := h.notifier
	panel := h.panel
	h.mu.Unlock()
	if notifier != nil {
		notifier.SetDeviceActive(deviceID, active)
	}
	panel.SetDeviceActive(deviceID, active)
}

func (h *Hub) setDeviceClosed(deviceID string) {
	h.mu.Lock()
	notifier := h.notifier
	panel := h.panel
	h.mu.Unlock()
	if notifier != nil {
		notifier.DeviceClosed(deviceID)
	}
	panel.DeviceClosed(deviceID)
}

func (h *Hub) noteDeviceActivity(deviceID string) {
	h.mu.Lock()
	panel := h.panel
	h.mu.Unlock()
	panel.DeviceActivityChanged(deviceID)
}

// noteInteraction cancels the pushes of an agent that are not out yet and
// ends its cooldowns, after the owner did something with it from Rekku. If the
// owner answered a request, the pushes for later events stay.
func (h *Hub) noteInteraction(agent, request string) {
	h.mu.Lock()
	notifier := h.notifier
	h.mu.Unlock()
	if notifier != nil {
		notifier.ResetAgent(agent, request)
	}
}

func (h *Hub) noteAutomationInteraction(runID string) {
	h.mu.Lock()
	notifier := h.notifier
	h.mu.Unlock()
	if notifier != nil {
		notifier.ResetAutomationRun(runID)
	}
}

// SetChasm takes a new state of the connection to Chasm and gives it to each
// connection and the panel.
func (h *Hub) SetChasm(st protocol.Chasm) {
	connected := st.State == protocol.ChasmConnected
	h.mu.Lock()
	panel := h.panel
	back := connected && !h.connected
	h.connected = connected
	h.state = mustEncode(st)
	for c := range h.conns {
		c.queue.setChasm(h.state)
		// A phone that connected in the meantime has no list yet, and a
		// list that did not change does not come again.
		if back {
			h.sendListsLocked(c)
		}
	}
	h.mu.Unlock()
	panel.SetConnected(connected)
}

// sendListsLocked gives c the lists that came from Chasm so far.
func (h *Hub) sendListsLocked(c *conn) {
	if h.agents.data != nil {
		c.queue.setAgents(h.agents.data)
	}
	if h.projects != nil {
		c.queue.setProjects(h.projects)
	}
	if h.setups != nil {
		c.queue.setSetups(h.setups)
	}
	if h.automations.data != nil {
		c.queue.setAutomations(h.automations.data)
	}
	if h.usage != nil {
		c.queue.setUsage(usageMessage(h.usage))
	}
}

func (h *Hub) SetProjects(list []protocol.Project) {
	data := mustEncode(protocol.Projects{Projects: list})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.projects = data
	for c := range h.conns {
		c.queue.setProjects(data)
	}
}

// SetSetups takes a new list of setups and gives it to each connection. The
// hub keeps list, so the caller must not change it.
func (h *Hub) SetSetups(list []protocol.Setup) {
	data := mustEncode(protocol.Setups{Setups: list})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.setups, h.setupList = data, list
	for c := range h.conns {
		c.queue.setSetups(data)
	}
}

// SetAutomations takes a new list of automation runs and gives it to each
// connection, the notifier, and the panel. A connection can get a list with
// only busy changes up to busyInterval later. The hub keeps list, so the
// caller must not change it.
func (h *Hub) SetAutomations(list []protocol.AutomationRun) {
	data := mustEncode(protocol.Automations{Automations: list})
	h.mu.Lock()
	busy := slices.EqualFunc(h.runList, list, onlyBusyRunChange)
	h.runList = list
	h.setBusyListLocked(&h.automations, data, busy)
	notifier := h.notifier
	panel := h.panel
	h.mu.Unlock()

	if notifier != nil {
		notifier.HandleAutomations(list)
	}
	panel.HandleAutomations(list)
}

// SetUsage takes the new usage of the owner's plans and gives it to each
// connection. The hub keeps plans, so the caller must not change it.
func (h *Hub) SetUsage(plans []protocol.UsagePlan) {
	if plans == nil {
		plans = []protocol.UsagePlan{}
	}
	data := usageMessage(plans)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.usage = plans
	for c := range h.conns {
		c.queue.setUsage(data)
	}
}

// usageMessage returns the encoded usage message, without the windows that
// ended.
func usageMessage(plans []protocol.UsagePlan) []byte {
	now := time.Now().Unix()
	current := slices.Clone(plans)
	for i := range current {
		current[i].Windows = slices.DeleteFunc(slices.Clone(current[i].Windows), func(w protocol.UsageWindow) bool {
			return w.Ends <= now
		})
	}
	return mustEncode(protocol.Usage{Plans: current})
}

func (h *Hub) setupAgent(setup string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.setupList {
		if s.Setup == setup {
			return s.Agent
		}
	}
	return ""
}

// SetAgents takes a new agent list and gives it to each connection, the
// notifier, the panel, and the keep-awake state. A connection can get a list
// with only busy changes up to busyInterval later. The hub keeps list, so the
// caller must not change it.
func (h *Hub) SetAgents(list []protocol.Agent) {
	data := mustEncode(protocol.Agents{Agents: list})
	h.mu.Lock()
	busy := slices.EqualFunc(h.agentList, list, onlyBusyChange)
	h.agentList = list
	h.setBusyListLocked(&h.agents, data, busy)
	notifier := h.notifier
	panel := h.panel
	h.mu.Unlock()

	if h.power != nil {
		h.power.SetActiveAgents(activeAgents(list))
	}
	if notifier != nil {
		notifier.HandleAgents(list)
	}
	panel.HandleAgents(list)
}

// setBusyListLocked gives data to each connection. If busy, it first waits
// until busyInterval after the last list, and a later list replaces data.
func (h *Hub) setBusyListLocked(l *busyList, data []byte, busy bool) {
	l.data = data
	wait := time.Until(l.sentAt.Add(busyInterval))
	switch {
	case !busy || wait <= 0:
		h.sendBusyListLocked(l)
	case l.timer == nil:
		l.timer = time.AfterFunc(wait, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if l.timer != nil {
				h.sendBusyListLocked(l)
			}
		})
	}
}

func (h *Hub) sendBusyListLocked(l *busyList) {
	l.stopTimer()
	l.sentAt = time.Now()
	for c := range h.conns {
		l.put(c.queue, l.data)
	}
}

// onlyBusyChange reports whether a and b are the same but for the fields that
// change again and again while an agent works or the owner writes.
func onlyBusyChange(a, b protocol.Agent) bool {
	for _, agent := range []*protocol.Agent{&a, &b} {
		agent.Uncommitted, agent.Commits, agent.Added, agent.Deleted = false, 0, 0, 0
		agent.Subagents = nil
		agent.Draft = ""
		if agent.Status == protocol.AgentIdle {
			// This is the last activity, not the time of a new status.
			agent.Since = nil
		}
	}
	return reflect.DeepEqual(a, b)
}

// onlyBusyRunChange is onlyBusyChange for the chat of an automation run.
func onlyBusyRunChange(a, b protocol.AutomationRun) bool {
	if a.Chat != nil && b.Chat != nil {
		if !onlyBusyChange(*a.Chat, *b.Chat) {
			return false
		}
		a.Chat, b.Chat = nil, nil
	}
	return reflect.DeepEqual(a, b)
}

// activeAgents counts the agents for the keep-awake state.
func activeAgents(list []protocol.Agent) int {
	n := 0
	for _, a := range list {
		if a.Status == protocol.AgentWorking || a.Status == protocol.AgentWaiting {
			n++
		}
	}
	return n
}

func (h *Hub) SetAwake(st power.State) {
	data := mustEncode(awakeMessage(st))
	h.mu.Lock()
	if bytes.Equal(data, h.awake) {
		h.mu.Unlock()
		return
	}
	h.awake = data
	panel := h.panel
	for c := range h.conns {
		c.queue.setAwake(data)
	}
	h.mu.Unlock()
	panel.HandleAwake(awakeUntil(st))
}

func awakeMessage(st power.State) protocol.Awake {
	msg := protocol.Awake{
		Active:       st.Active,
		ActiveAgents: st.ActiveAgents,
	}
	if !st.ManualUntil.IsZero() {
		until := st.ManualUntil.Unix()
		msg.ManualUntil = &until
	}
	return msg
}

// CloseDevice closes each connection of the device, and refuses its messages
// at once. It does not wait until the connections end.
func (h *Hub) CloseDevice(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns {
		if c.device == id {
			c.removed.Store(true)
			go c.ws.Close(websocket.StatusPolicyViolation, "device removed")
		}
	}
}

// Shutdown closes each connection with the going-away status, and waits
// until the connections have ended or ctx ends. After Shutdown, the hub
// refuses new connections.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	h.agents.stopTimer()
	h.automations.stopTimer()
	for c := range h.conns {
		go c.ws.Close(websocket.StatusGoingAway, "server stopping")
	}
	h.mu.Unlock()

	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.New("some WebSocket connections did not close in time")
	}
}

// add registers c and gives it the current state. It reports false when the
// hub is shut down. A device can have more than one connection: an iPad opens
// a second one for a second chat, and after a network change the old one stays
// until its ping fails.
func (h *Hub) add(c *conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	h.wg.Add(1)
	c.queue.setChasm(h.state)
	if h.connected {
		h.sendListsLocked(c)
	}
	c.queue.setAwake(h.awake)
	return true
}

// remove unregisters c. When c was the last connection of its device, the
// notifier forgets the device's appState. If the app was still active on the
// screen, the connection died under it, so the notifier sends the pushes
// that it held back. It reports whether c was the last one.
func (h *Hub) remove(c *conn) bool {
	h.mu.Lock()
	if _, ok := h.conns[c]; !ok {
		h.mu.Unlock()
		return false
	}
	delete(h.conns, c)
	h.wg.Done()
	if h.hasDeviceLocked(c.device) {
		h.mu.Unlock()
		return false
	}
	closed := h.closed
	// While the server stops, each app reconnects to the next server, so no
	// push is due.
	if !closed && h.notifier != nil {
		// Under the lock, so that the appState of a new connection comes
		// after this.
		h.notifier.DeviceDisconnected(c.device)
	}
	h.mu.Unlock()
	if !closed {
		if c.store != nil {
			c.store.TouchLastSeen(c.device)
		}
		h.mu.Lock()
		if !h.closed && !h.hasDeviceLocked(c.device) {
			h.panel.DeviceDisconnected(c.device)
		}
		h.mu.Unlock()
	}
	return true
}

func (h *Hub) hasDeviceLocked(deviceID string) bool {
	for c := range h.conns {
		if c.device == deviceID {
			return true
		}
	}
	return false
}

// mustEncode encodes a server message. The protocol types always encode, so
// an error is a bug.
func mustEncode(msg protocol.ServerMessage) []byte {
	data, err := protocol.Encode(msg)
	if err != nil {
		panic(err)
	}
	return data
}
