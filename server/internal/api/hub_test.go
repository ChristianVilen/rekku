package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// hubPhone is the queue of one connection to a hub.
type hubPhone struct {
	t *testing.T
	q *writeQueue
}

func newHubPhone(t *testing.T, h *Hub) *hubPhone {
	t.Helper()
	c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
	if !h.add(c) {
		t.Fatal("the hub refused the connection")
	}
	p := &hubPhone{t: t, q: c.queue}
	p.agents()
	return p
}

// agents returns the agent list that waits for the phone, or nil.
func (p *hubPhone) agents() []protocol.Agent {
	p.t.Helper()
	var list []protocol.Agent
	for {
		data, ok := p.q.takeState()
		if !ok {
			return list
		}
		var msg struct {
			Type string `json:"type"`
			protocol.Agents
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			p.t.Fatal(err)
		}
		if msg.Type == "agents" {
			list = msg.Agents.Agents
		}
	}
}

func (p *hubPhone) wantAdded(when string, added int) {
	p.t.Helper()
	if list := p.agents(); len(list) == 0 || list[0].Added != added {
		p.t.Errorf("%s: agents = %+v, want %d added lines", when, list, added)
	}
}

func (p *hubPhone) wantNothing(when string) {
	p.t.Helper()
	if list := p.agents(); list != nil {
		p.t.Errorf("%s: the phone got %+v", when, list)
	}
}

func connectedHub() *Hub {
	h := NewHub(nil)
	h.SetChasm(protocol.Chasm{State: protocol.ChasmConnected})
	return h
}

func TestHubSendsBusyChangesOncePerSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		p := newHubPhone(t, h)
		set := func(added int) {
			since := time.Now().Unix()
			h.SetAgents([]protocol.Agent{
				{
					Agent: "a", Status: protocol.AgentWorking, Added: added, Deleted: added, Commits: added,
					Uncommitted: added%2 == 0, Subagents: make([]protocol.Subagent, added%3),
				},
				{Agent: "b", Status: protocol.AgentIdle, Since: &since, Draft: strings.Repeat("a", added)},
			})
		}
		set(1)
		p.wantAdded("first list", 1)

		sent := 0
		for i := 2; i <= 100; i++ {
			time.Sleep(100 * time.Millisecond)
			set(i)
			if p.agents() != nil {
				sent++
			}
		}
		if sent < 8 || sent > 10 {
			t.Errorf("the phone got %d lists in 10 seconds", sent)
		}
		time.Sleep(time.Second)
		p.wantAdded("after the last change", 100)
		time.Sleep(time.Hour)
		p.wantNothing("without a change")
		set(101)
		p.wantAdded("a change after a quiet time", 101)
		time.Sleep(time.Minute)
	})
}

// automationCounter counts the automation lists that the notifier gets.
type automationCounter struct {
	spyNotifier
	lists int
}

func (n *automationCounter) HandleAutomations([]protocol.AutomationRun) { n.lists++ }

func TestHubLimitsBusyAutomationChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		notifier := &automationCounter{}
		h.notifier = notifier
		c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
		h.add(c)
		// received returns the last automation list that waits for the phone,
		// or nil.
		received := func() []protocol.AutomationRun {
			t.Helper()
			var list []protocol.AutomationRun
			for {
				data, ok := c.queue.takeState()
				if !ok {
					return list
				}
				var msg protocol.Automations
				if err := json.Unmarshal(data, &msg); err != nil {
					t.Fatal(err)
				}
				list = msg.Automations
			}
		}
		run := protocol.AutomationRun{Automation: "a", Run: "r", Kind: protocol.AutomationWorking}
		set := func(added int) {
			run.Chat = &protocol.Agent{Agent: "chat", Status: protocol.AgentWorking, Added: added}
			h.SetAutomations([]protocol.AutomationRun{run})
		}
		wantAdded := func(when string, added int) {
			t.Helper()
			if list := received(); len(list) != 1 || list[0].Chat.Added != added {
				t.Errorf("%s: automations = %+v, want %d added lines", when, list, added)
			}
		}

		received() // the messages of a new connection
		set(1)
		wantAdded("first list", 1)
		for added := 2; added <= 5; added++ {
			set(added)
		}
		if list := received(); list != nil {
			t.Errorf("busy changes at once: the phone got %+v", list)
		}
		if notifier.lists != 5 {
			t.Errorf("the notifier got %d lists, want 5", notifier.lists)
		}
		// At exactly busyInterval, the timer of the hub may not have run yet.
		time.Sleep(busyInterval + time.Millisecond)
		wantAdded("after the interval", 5)

		set(6)
		run.Kind = protocol.AutomationAsks
		set(7)
		wantAdded("a new state of the run", 7)
		time.Sleep(time.Minute)
		if list := received(); list != nil {
			t.Errorf("without a change: the phone got %+v", list)
		}

		run.Chat = nil
		h.SetAutomations([]protocol.AutomationRun{run})
		if list := received(); len(list) != 1 || list[0].Chat != nil {
			t.Errorf("run without a chat: automations = %+v", list)
		}
	})
}

func TestHubSendsStatusChangeAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		p := newHubPhone(t, h)
		agent := protocol.Agent{Agent: "a", Status: protocol.AgentWorking}
		set := func(added int) {
			agent.Added = added
			h.SetAgents([]protocol.Agent{agent})
		}
		set(1)
		p.wantAdded("first list", 1)
		set(2)
		p.wantNothing("a busy change at once")
		agent.Status = protocol.AgentWaiting
		set(3)
		p.wantAdded("a status change", 3)
		time.Sleep(time.Minute)
		p.wantNothing("the change that the status change replaced")
	})
}

// An iPad with two chats side by side has two connections.
func TestHubKeepsEachConnectionOfADevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		conns := []*conn{
			{device: "ipad", queue: newWriteQueue(8, 8)},
			{device: "ipad", queue: newWriteQueue(8, 8)},
		}
		for _, c := range conns {
			if !h.add(c) {
				t.Fatal("the hub refused a connection")
			}
		}
		synctest.Wait()
		h.SetAgents([]protocol.Agent{{Agent: "a", Added: 1}})
		for _, c := range conns {
			(&hubPhone{t: t, q: c.queue}).wantAdded("two connections", 1)
		}

		if h.remove(conns[0]) {
			t.Error("the device counts as gone while its second connection is open")
		}
		h.SetAgents([]protocol.Agent{{Agent: "a", Added: 2, Status: protocol.AgentWaiting}})
		(&hubPhone{t: t, q: conns[1].queue}).wantAdded("one connection left", 2)
		if !h.remove(conns[1]) {
			t.Error("the device does not count as gone after its last connection ended")
		}
	})
}

func TestHubSendsAgentsAgainWhenChasmIsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		h.SetAgents([]protocol.Agent{{Agent: "a", Added: 1}})
		h.SetChasm(protocol.Chasm{State: protocol.ChasmConnecting})
		c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
		h.add(c)
		p := &hubPhone{t: t, q: c.queue}
		p.wantNothing("a new connection while Chasm is away")
		h.SetChasm(protocol.Chasm{State: protocol.ChasmConnected})
		p.wantAdded("Chasm is back", 1)
	})
}

func TestHubFirstMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		types := func(q *writeQueue) []string {
			var list []string
			for {
				data, ok := q.takeState()
				if !ok {
					return list
				}
				var msg struct{ Type string }
				if err := json.Unmarshal(data, &msg); err != nil {
					t.Fatal(err)
				}
				list = append(list, msg.Type)
			}
		}
		want := func(when string, q *writeQueue, want ...string) {
			t.Helper()
			if got := types(q); !slices.Equal(got, want) {
				t.Errorf("%s: messages = %v, want %v", when, got, want)
			}
		}
		connect := func() *writeQueue {
			c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
			h.add(c)
			return c.queue
		}
		early := connect()
		want("before the first data", early, "chasm", "awake")
		h.SetAgents(nil)
		h.SetProjects(nil)
		h.SetSetups([]protocol.Setup{{Setup: "s", Agent: "a"}})
		h.SetAutomations(nil)
		h.SetUsage(nil)
		want("the first data", early, "agents", "projects", "setups", "automations", "usage")
		want("a later connection", connect(), "chasm", "agents", "projects", "setups", "automations", "usage", "awake")

		h.SetChasm(protocol.Chasm{State: protocol.ChasmConnecting})
		away := connect()
		want("Chasm is away", away, "chasm", "awake")
		h.SetChasm(protocol.Chasm{State: protocol.ChasmConnected})
		want("Chasm is back", away, "chasm", "agents", "projects", "setups", "automations", "usage")

		if got := h.setupAgent("s"); got != "a" {
			t.Errorf("agent of the setup = %q", got)
		}
		time.Sleep(time.Minute)
	})
}

func TestHubLeavesOutEndedLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		connect := func() *writeQueue {
			c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
			h.add(c)
			return c.queue
		}
		want := func(when string, q *writeQueue, want string) {
			t.Helper()
			got := ""
			for {
				data, ok := q.takeState()
				if !ok {
					break
				}
				if strings.HasPrefix(string(data), `{"type":"usage"`) {
					got = string(data)
				}
			}
			if got != want {
				t.Errorf("%s: usage = %s, want %s", when, got, want)
			}
		}
		now := time.Now().Unix()
		window := func(span protocol.UsageSpan, ends int64) protocol.UsageWindow {
			return protocol.UsageWindow{Span: span, Used: 1, Ends: ends}
		}
		early := connect()
		h.SetUsage([]protocol.UsagePlan{
			{Kind: protocol.KindClaude, At: 1, Windows: []protocol.UsageWindow{window("fiveHours", now+60), window("sevenDays", now+120)}},
			{Kind: protocol.KindAgy, At: 2, Windows: []protocol.UsageWindow{window("fiveHours", now)}},
		})
		want("a change", early, fmt.Sprintf(`{"type":"usage","plans":[{"kind":"claude","at":1,"windows":[`+
			`{"span":"fiveHours","used":1,"ends":%d},{"span":"sevenDays","used":1,"ends":%d}]},{"kind":"agy","at":2,"windows":[]}]}`, now+60, now+120))
		time.Sleep(time.Minute)
		want("the end of a limit", early, "")
		want("a later connection", connect(), fmt.Sprintf(`{"type":"usage","plans":[{"kind":"claude","at":1,"windows":[`+
			`{"span":"sevenDays","used":1,"ends":%d}]},{"kind":"agy","at":2,"windows":[]}]}`, now+120))
	})
}

// newPipePhone pairs a phone and opens its WebSocket without a network.
func newPipePhone(t *testing.T) (*Server, pair.Device, *websocket.Conn) {
	t.Helper()
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := store.NewCode()
	d, token, err := store.Redeem(code, "phone")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store, hub: NewHub(nil)}
	ln := newPipeListener()
	srv := &http.Server{Handler: s.requireDevice(http.HandlerFunc(s.handleWS))}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	ws, _, err := websocket.Dial(t.Context(), "http://rekku/", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return ln.dial(ctx) },
		}},
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	hello := fmt.Sprintf(`{"type":"hello","protocol":%d,"app":"test"}`, protocol.Version)
	if err := ws.Write(t.Context(), websocket.MessageText, []byte(hello)); err != nil {
		t.Fatal(err)
	}
	for range 3 { // welcome, chasm, awake
		if _, _, err := ws.Read(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return s, d, ws
}

func TestRemovedDeviceSendsNoMoreCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d, ws := newPipePhone(t)
		s.hub.mu.Lock()
		var c *conn
		for c = range s.hub.conns {
		}
		s.hub.mu.Unlock()
		answers := func() int {
			synctest.Wait()
			c.queue.mu.Lock()
			defer c.queue.mu.Unlock()
			return len(c.queue.control)
		}
		send := func() {
			t.Helper()
			if err := ws.Write(t.Context(), websocket.MessageText, []byte(`{"type":"appState","id":1,"active":true}`)); err != nil {
				t.Fatal(err)
			}
		}

		// The phone reads nothing, so this write holds the lock that the close
		// frame needs, and each answer stays in the queue.
		c.queue.enqueueChat(t.Context(), make([]byte, 1<<20))
		synctest.Wait()
		send()
		if n := answers(); n != 1 {
			t.Fatalf("%d answers before the removal, want 1", n)
		}
		if err := s.store.Remove(d.ID); err != nil {
			t.Fatal(err)
		}
		s.hub.CloseDevice(d.ID)
		send()
		if n := answers(); n != 1 {
			t.Errorf("the server answered a removed device")
		}
	})
}

func TestRemovedDeviceGetsTheReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d, ws := newPipePhone(t)
		if err := s.store.Remove(d.ID); err != nil {
			t.Fatal(err)
		}
		s.hub.CloseDevice(d.ID)
		_, _, err := ws.Read(t.Context())
		var end websocket.CloseError
		if !errors.As(err, &end) || end.Code != websocket.StatusPolicyViolation || end.Reason != "device removed" {
			t.Errorf("the connection ended with %v", err)
		}
	})
}

func TestHubGivesNewConnectionLatestAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := connectedHub()
		for added := 1; added <= 2; added++ {
			h.SetAgents([]protocol.Agent{{Agent: "a", Added: added}})
		}
		c := &conn{device: "phone", queue: newWriteQueue(8, 8)}
		h.add(c)
		(&hubPhone{t: t, q: c.queue}).wantAdded("new connection", 2)
		time.Sleep(time.Minute)
	})
}

func TestAppStateClosedAndActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d, ws := newPipePhone(t)
		spy := &spyNotifier{}
		s.hub.mu.Lock()
		s.hub.notifier = spy
		s.hub.mu.Unlock()

		send := func(msg string) {
			t.Helper()
			if err := ws.Write(t.Context(), websocket.MessageText, []byte(msg)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := ws.Read(t.Context()); err != nil {
				t.Fatal(err)
			}
		}

		send(`{"type":"appState","id":1,"active":false,"closed":true}`)
		if got := s.store.Devices()[0]; !got.AppClosed {
			t.Fatalf("after closed appState: AppClosed = false, want true")
		}
		spy.mu.Lock()
		closed := slices.Clone(spy.closedDevices)
		spy.mu.Unlock()
		if !slices.Equal(closed, []string{d.ID}) {
			t.Fatalf("DeviceClosed calls = %v, want [%s]", closed, d.ID)
		}

		// Background appState without closed does not clear AppClosed.
		send(`{"type":"appState","id":2,"active":false}`)
		if got := s.store.Devices()[0]; !got.AppClosed {
			t.Fatalf("after background appState: AppClosed = false, want true")
		}

		// Active appState clears AppClosed and notifies active.
		send(`{"type":"appState","id":3,"active":true}`)
		if got := s.store.Devices()[0]; got.AppClosed {
			t.Fatalf("after active appState: AppClosed = true, want false")
		}
		spy.mu.Lock()
		activeCalls := slices.Clone(spy.activeCalls)
		spy.mu.Unlock()
		if !slices.Equal(activeCalls, []string{d.ID + "=false", d.ID + "=true"}) {
			t.Fatalf("SetDeviceActive calls = %v, want [%s=false %s=true]", activeCalls, d.ID, d.ID)
		}
	})
}

func TestHubRemoveTouchesLastSeen(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	code, _ := store.NewCode()
	d, _, err := store.Redeem(code, "phone")
	if err != nil {
		t.Fatal(err)
	}
	h := connectedHub()
	c := &conn{device: d.ID, store: store, queue: newWriteQueue(8, 8)}
	h.add(c)

	now = now.Add(5 * time.Minute)
	if !h.remove(c) {
		t.Fatal("remove = false, want true")
	}
	if got := store.Devices()[0].LastSeen; !got.Equal(now) {
		t.Fatalf("LastSeen after remove = %v, want %v", got, now)
	}
}
