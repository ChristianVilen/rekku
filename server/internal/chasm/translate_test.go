package chasm

import (
	"bufio"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

// The subscriptions in testdata, as cmd/chasm-examples makes them.
const (
	exampleIndex     = 1
	exampleTimeline  = 2
	exampleLive      = 3
	exampleWorkspace = 4
	exampleJobs      = 5
)

// example plays a file of testdata through a client without a bridge process.
type example struct {
	client *Client
	chat   *Chat
	phone  *phone
	// statuses and states hold each different value, in order.
	statuses []string
	states   []protocol.ChatState
	settings []protocol.Settings
	composes []protocol.Compose
	// drafts and stuck hold what the agent list shows of the agent of the
	// chat, each different value in order.
	drafts []string
	stuck  []int
	// lists holds how the agent list shows the agent of the chat, each
	// different value in order.
	lists          []string
	openRequestIDs []string
	// subagents are the newest ones of any agent.
	subagents []protocol.Subagent
	acts      []recordedAct
	fetches   []chan variant
	now       time.Time
}

type recordedAct struct {
	name   string
	result chan variant
}

// play feeds a file to the client, and gives the phone each message that is
// ready after each line.
func play(t *testing.T, name string) *example {
	t.Helper()
	return playUntil(t, name, nil)
}

func playUntil(t *testing.T, name string, stop func(*example) bool) *example {
	t.Helper()
	c := New(Config{})
	// This process only keeps the commands.
	c.proc = &process{queued: make(chan struct{}, 1)}
	c.subs[exampleIndex] = &subscription{apply: c.index.apply}
	c.subs[exampleWorkspace] = &subscription{apply: c.index.workspace.apply}
	c.subs[exampleJobs] = &subscription{apply: c.index.jobs.apply}
	e := &example{client: c, phone: newPhone(t), now: time.Unix(1800000000, 0)}
	for line := range exampleLines(t, name) {
		if cmd, ok := strings.CutPrefix(line, "> "); ok {
			e.command(t, parse(t, cmd))
			continue
		}
		c.handle([]byte(strings.TrimPrefix(line, "< ")))
		if e.chat == nil {
			e.follow()
			continue
		}
		if stop != nil && stop(e) {
			return e
		}
		listed := "not in the list"
		for _, a := range c.agents {
			if len(a.Subagents) > 0 {
				e.subagents = a.Subagents
			}
			if a.Agent == e.chat.agent {
				listed = listLine(a)
				if len(e.drafts) == 0 || e.drafts[len(e.drafts)-1] != a.Draft {
					e.drafts = append(e.drafts, a.Draft)
				}
				if len(e.stuck) == 0 || e.stuck[len(e.stuck)-1] != a.StuckPrompts {
					e.stuck = append(e.stuck, a.StuckPrompts)
				}
				if len(e.openRequestIDs) == 0 || e.openRequestIDs[len(e.openRequestIDs)-1] != a.OpenRequestID {
					e.openRequestIDs = append(e.openRequestIDs, a.OpenRequestID)
				}
			}
			status := strings.TrimSuffix(string(a.Status)+" "+string(a.Reason), " ")
			if a.Agent == e.chat.agent && (len(e.statuses) == 0 || e.statuses[len(e.statuses)-1] != status) {
				e.statuses = append(e.statuses, status)
			}
		}
		if len(e.lists) == 0 || e.lists[len(e.lists)-1] != listed {
			e.lists = append(e.lists, listed)
		}
		e.now = e.now.Add(30 * time.Millisecond)
		e.drain()
	}
	e.now = e.now.Add(time.Second)
	e.drain()
	return e
}

// exampleLines gives the lines of a file of testdata.
func exampleLines(t *testing.T, name string) iter.Seq[string] {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return func(yield func(string) bool) {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, maxLine)
		for sc.Scan() {
			if !yield(sc.Text()) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
	}
}

// listLine is the status, the title, and the snooze of an agent.
func listLine(a protocol.Agent) string {
	line := string(a.Status) + ": " + a.Title
	switch {
	case a.SnoozedUntil != nil:
		line += ", snoozed until a time"
	case a.Snoozed:
		line += ", snoozed"
	}
	return line
}

// command makes the client wait for the answer to a recorded command.
func (e *example) command(t *testing.T, cmd variant) {
	t.Helper()
	result := make(chan variant, 1)
	switch cmd.name {
	case "Act":
		var act struct {
			ActionID string `json:"action_id"`
			Action   variant
		}
		_ = decode(cmd.body, &act)
		e.client.acks[act.ActionID] = &ack{waiters: []chan variant{result}, expiry: time.NewTimer(time.Hour)}
		e.acts = append(e.acts, recordedAct{act.Action.name, result})
	case "Fetch":
		var fetch struct{ ID uint32 }
		_ = decode(cmd.body, &fetch)
		e.client.fetches[fetch.ID] = result
		e.fetches = append(e.fetches, result)
	case "LoadOlder":
		if !e.chat.view.requestOlder(nil) {
			t.Error("requestOlder found no older items")
		}
	}
}

// follow opens the chat of the session that the first action made, once its
// Ack is there.
func (e *example) follow() {
	if len(e.acts) == 0 || len(e.acts[0].result) == 0 {
		return
	}
	var done struct {
		Created struct{ Session target }
	}
	_ = decode((<-e.acts[0].result).body, &done)
	e.acts = e.acts[1:]
	c := e.client
	agent := done.Created.Session.Session
	e.chat = &Chat{client: c, agent: agent, ready: make(chan struct{}, 1), view: newChatView(agent, c.log, c.index)}
	c.chats[e.chat] = struct{}{}
	c.lastID = exampleTimeline - 1
	c.followLocked(e.chat)
}

// results lists the actions after the first, with the error code of each one
// that Chasm refused.
func (e *example) results() []string {
	var lines []string
	for _, act := range e.acts {
		if len(act.result) == 0 {
			lines = append(lines, act.name+" without an answer")
			continue
		}
		line := act.name
		var failure *Error
		p := &pending{ofEdit: strings.HasSuffix(act.name, "QueuedEdit")}
		if errors.As(p.actError(<-act.result), &failure) {
			line += " " + string(failure.Code)
		}
		lines = append(lines, line)
	}
	return lines
}

// notes lists why the queue waited, each different reason in order.
func (e *example) notes() []string {
	var notes []string
	for _, st := range e.states {
		note := st.QueueNote
		if st.QueueStuck {
			note += " (stuck)"
		}
		notes = append(notes, note)
	}
	return slices.Compact(notes)
}

// stateRequestIDs returns the unique request IDs seen in e.states, in order.
func (e *example) stateRequestIDs() []string {
	var ids []string
	for _, st := range e.states {
		for _, r := range st.Requests {
			if r.Request != "" && !slices.Contains(ids, r.Request) {
				ids = append(ids, r.Request)
			}
		}
	}
	return ids
}

func nonEmpty(list []string) []string {
	var out []string
	for _, s := range list {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// firstRequest returns the first chat state with a request, and the request.
func (e *example) firstRequest(t *testing.T) (protocol.ChatState, protocol.Request) {
	t.Helper()
	i := slices.IndexFunc(e.states, func(s protocol.ChatState) bool { return len(s.Requests) > 0 })
	if i < 0 {
		t.Fatal("no chatState with a request")
	}
	return e.states[i], e.states[i].Requests[0]
}

func (e *example) drain() {
	for {
		msg, _ := e.chat.view.next(e.now)
		if msg == nil {
			return
		}
		e.phone.receive(msg)
		switch m := msg.(type) {
		case protocol.ChatState:
			e.states = append(e.states, m)
		case protocol.Settings:
			e.settings = append(e.settings, m)
		case protocol.Compose:
			e.composes = append(e.composes, m)
		}
		e.now = e.now.Add(10 * time.Millisecond)
	}
}

func (e *example) agent(t *testing.T) protocol.Agent {
	t.Helper()
	i := slices.IndexFunc(e.client.agents, func(a protocol.Agent) bool { return a.Agent == e.chat.agent })
	if i < 0 {
		t.Fatalf("the agent %s is not in the list", e.chat.agent)
	}
	return e.client.agents[i]
}

// phone tracks chat state as the iOS app does.
type phone struct {
	t        *testing.T
	items    map[string]protocol.Item
	older    bool
	texts    []protocol.ChatText
	kinds    []string
	state    protocol.ChatState
	compose  protocol.Compose
	settings protocol.Settings
	commands protocol.Commands
	olders   []protocol.ChatOlder
}

func newPhone(t *testing.T) *phone {
	return &phone{t: t, items: map[string]protocol.Item{}}
}

func (p *phone) receive(msg protocol.ServerMessage) {
	p.t.Helper()
	kind := ""
	switch m := msg.(type) {
	case protocol.Chat:
		kind = "chat"
		p.items = map[string]protocol.Item{}
		p.older = m.Older
		p.put(m.Items)
	case protocol.ChatOlder:
		kind = "chatOlder"
		for _, item := range m.Items {
			if _, ok := p.items[item.ID]; ok {
				p.t.Errorf("chatOlder repeats item %s", item.ID)
			}
			for _, have := range p.items {
				if have.Pos <= item.Pos {
					p.t.Errorf("item %s of chatOlder is not older than %s", item.ID, have.ID)
				}
			}
		}
		p.older = m.Older
		p.put(m.Items)
		p.olders = append(p.olders, m)
	case protocol.ChatUpdate:
		kind = "chatUpdate"
		p.put(m.Items)
		for _, id := range m.Removed {
			delete(p.items, id)
		}
	case protocol.ChatText:
		kind = "chatText"
		item, ok := p.items[m.Item]
		if !ok {
			p.t.Fatalf("chatText for the unknown item %s", m.Item)
		}
		if m.Offset != len(item.Text) {
			p.t.Fatalf("chatText offset is %d, but the phone holds %d bytes", m.Offset, len(item.Text))
		}
		if item.Cut {
			p.t.Errorf("chatText for the cut item %s", m.Item)
		}
		item.Text += m.Text
		p.items[m.Item] = item
		p.texts = append(p.texts, m)
	case protocol.ChatState:
		kind = "chatState"
		p.state = m
	case protocol.Compose:
		kind = "compose"
		p.compose = m
	case protocol.Settings:
		kind = "settings"
		p.settings = m
	case protocol.Commands:
		kind = "commands"
		p.commands = m
	default:
		p.t.Fatalf("unexpected message %T", msg)
	}
	p.kinds = append(p.kinds, kind)
}

func (p *phone) put(items []protocol.Item) {
	for _, item := range items {
		p.items[item.ID] = item
	}
}

// chat lists the items as "kind state: text", oldest first.
func (p *phone) chat() []string {
	var items []protocol.Item
	for _, item := range p.items {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b protocol.Item) int { return int(a.Pos - b.Pos) })
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = string(item.Kind) + " " + string(item.State) + ": " + item.Text
	}
	return lines
}

func wantLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantChat compares the chat of the phone. A wanted line without a text
// accepts each text, because the fake agents can say something else after an
// update of Chasm.
func (e *example) wantChat(t *testing.T, want ...string) {
	t.Helper()
	got := e.phone.chat()
	for i := range min(len(got), len(want)) {
		if !strings.Contains(want[i], ": ") {
			got[i], _, _ = strings.Cut(got[i], ": ")
		}
	}
	wantLines(t, "chat", got, want)
}

// wantStatuses leaves out "working". Chasm joins changes that come close
// together, so a short one can be missing.
func (e *example) wantStatuses(t *testing.T, want ...string) {
	t.Helper()
	got := slices.DeleteFunc(slices.Clone(e.statuses), func(s string) bool { return s == "working" })
	wantLines(t, "statuses", got, want)
}

func TestReplyStreams(t *testing.T) {
	e := play(t, "reply")
	e.wantStatuses(t, "idle", "done", "idle")
	wantLines(t, "results", e.results(), []string{"Send", "MarkSeen"})
	wantLines(t, "first messages", e.phone.kinds[:5], []string{"chat", "chatState", "compose", "settings", "commands"})

	e.wantChat(t, "prompt complete: stream 12 15", "reply complete")
	if len(e.phone.texts) < 2 {
		t.Errorf("the phone got %d chatText messages, want several", len(e.phone.texts))
	}

	a := e.agent(t)
	if a.Kind != protocol.KindClaude || a.Project != "proj" || a.Worktree != "proj" || a.Branch != "main" || a.Title != "stream 12 15" {
		t.Errorf("agent = %+v", a)
	}
	if a.Since == nil || *a.Since < 1800000000 {
		t.Errorf("since = %v", a.Since)
	}
	st := e.phone.state
	if st.Turn != "" || st.LastTurn != "1:1" || st.Unread || len(st.Queued) != 0 {
		t.Errorf("last chatState = %+v", st)
	}
	if !slices.ContainsFunc(e.states, func(s protocol.ChatState) bool { return s.Unread }) {
		t.Error("the reply was never unread")
	}
	if slices.ContainsFunc(e.states, func(s protocol.ChatState) bool { return s.Unread && s.Turn != "" }) {
		t.Error("a running turn is unread")
	}
	names := []string{}
	for _, c := range e.phone.commands.Commands {
		names = append(names, c.Name)
	}
	if !slices.Contains(names, "compact") || !slices.Contains(names, "grill") {
		t.Errorf("commands = %q", names)
	}
}

func TestToolCalls(t *testing.T) {
	e := play(t, "tool")
	e.wantChat(t,
		"prompt complete: run echo hello from a tool",
		"tool complete: Ran echo hello from a tool",
		"reply complete",
		"prompt complete: mcp",
		"tool complete: Called browsermcp · browser goto https://example.com/admin/status …",
		"reply complete",
		"tool complete: Called github · create_issue Status page title is generic",
		"tool failed: Called deploy · get_status",
		"reply complete",
	)
	if len(e.fetches) != 1 || len(e.fetches[0]) != 1 {
		t.Fatal("no answer to the fetch")
	}
	if text, total, err := itemContent(<-e.fetches[0], newOnceLog()); err != nil || text != "hello from a tool" || total != len(text) {
		t.Errorf("content = %q of %d bytes, %v", text, total, err)
	}
	for _, item := range e.phone.items {
		if item.Kind == protocol.ItemTool && !item.Detail {
			t.Errorf("the tool call %q has no detail", item.Text)
		}
	}
}

func TestApprovals(t *testing.T) {
	e := play(t, "approval")
	e.wantStatuses(t, "idle", "waiting approval", "done", "waiting approval", "done", "waiting approval", "done")
	e.wantChat(t,
		"prompt complete: approval", "tool complete: Ran cargo test --workspace", "reply complete",
		"prompt complete: approval", "tool failed: Ran cargo test --workspace", "reply complete",
		"prompt complete: approval", "tool complete: Ran cargo test --workspace", "reply complete",
	)
	wantLines(t, "results", e.results(), []string{"Send", "Approve", "Deny outdated", "Send", "Deny", "Send", "ApproveAlways"})
	st, r := e.firstRequest(t)
	if r.Kind != protocol.RequestApproval || r.Title != "Run a command" || !r.TakesReason || r.Always != "cargo test *" {
		t.Errorf("request = %+v", r)
	}
	if len(r.Sections) != 1 || r.Sections[0].Text != "cargo test --workspace" || r.Sections[0].Format != protocol.FormatCode {
		t.Errorf("sections = %+v", r.Sections)
	}
	if st.Turn != "1:1" || st.TurnSince == nil {
		t.Errorf("chatState = %+v", st)
	}
	id, err := parseRequestID(r.Request)
	if err != nil || id.Run != 1 || id.Provider == "" || id.String() != r.Request {
		t.Errorf("request ID %q = %+v, %v", r.Request, id, err)
	}
	wantReqs := e.stateRequestIDs()
	if len(wantReqs) != 3 {
		t.Fatalf("state request IDs = %q, want 3", wantReqs)
	}
	wantLines(t, "openRequestIDs", e.openRequestIDs, []string{
		"", wantReqs[0], "", wantReqs[1], "", wantReqs[2], "",
	})
	if got := e.agent(t).OpenRequestID; got != "" {
		t.Errorf("final openRequestID = %q, want empty", got)
	}
}

func TestQuestions(t *testing.T) {
	e := play(t, "question")
	if !slices.Contains(e.statuses, "waiting question") {
		t.Errorf("statuses = %q", e.statuses)
	}
	_, r := e.firstRequest(t)
	if r.Kind != protocol.RequestQuestion || r.Always != "" || r.TakesReason || len(r.Questions) != 3 {
		t.Fatalf("request = %+v", r)
	}
	q := r.Questions[1]
	if q.Header != "Targets" || !q.Multiple || !q.OwnAnswer || len(q.Options) != 3 || q.Options[0].Label != "Linux" || q.Options[0].Description != "x86_64 and arm64" {
		t.Errorf("question = %+v", q)
	}
	if r.Questions[0].Multiple {
		t.Error("the first question takes one option only")
	}
	if !slices.Contains(e.phone.chat(), "notice complete: Answered: ubuntu-latest, Linux, Somewhere else") {
		t.Errorf("no notice for the answer: %q", e.phone.chat())
	}
	wantReqs := e.stateRequestIDs()
	if len(wantReqs) == 0 {
		t.Fatal("no request IDs in chat states")
	}
	wantLines(t, "openRequestIDs", nonEmpty(e.openRequestIDs), wantReqs)
}

func TestQueueAndSteer(t *testing.T) {
	e := play(t, "queue")
	var seen []string
	for _, st := range e.states {
		for _, q := range st.Queued {
			line := q.Text + " " + string(q.Mode) + " " + string(q.State)
			if !slices.Contains(seen, line) {
				seen = append(seen, line)
			}
			if len(q.Prompt) != 26 {
				t.Errorf("the prompt ID of %q is %q", q.Text, q.Prompt)
			}
		}
	}
	if !slices.Contains(seen, "done later queue queued") {
		t.Errorf("queued prompts = %q", seen)
	}
	e.wantChat(t,
		"prompt complete: work",
		"tool interrupted: Ran cargo build --release",
		"prompt complete: look at the tests too",
		"notice complete: Interrupted",
		"prompt complete: done later",
		"reply complete",
	)
	if st := e.phone.state; len(st.Queued) != 0 || st.LastTurn != "1:2" {
		t.Errorf("last chatState = %+v", st)
	}
}

func TestQueueChanges(t *testing.T) {
	e := play(t, "changes")
	wantLines(t, "results", e.results(), []string{
		"Send", "Send", "RemoveQueued", "Send", "SendQueuedNow", "Resend outdated", "Discard outdated", "Interrupt",
	})
	e.wantChat(t,
		"prompt complete: work",
		"tool interrupted: Ran cargo build --release",
		"prompt complete: send this now",
		"notice complete: Interrupted",
	)
}

func TestInterrupt(t *testing.T) {
	e := play(t, "interrupt")
	e.wantChat(t, "prompt complete: work", "tool interrupted: Ran cargo build --release", "notice complete: Interrupted")
	if e.phone.state.Turn != "" {
		t.Errorf("a turn still runs: %+v", e.phone.state)
	}
}

func TestFailedTurn(t *testing.T) {
	e := play(t, "failed")
	if last := e.statuses[len(e.statuses)-1]; last != "waiting turnFailed" {
		t.Errorf("statuses = %q", e.statuses)
	}
	e.wantChat(t, "prompt complete: fail", "notice failed")
	if !e.phone.state.Unread {
		t.Error("the failed turn is not unread")
	}
}

func TestOlderItems(t *testing.T) {
	e := play(t, "older")
	if len(e.phone.olders) != 1 {
		t.Fatalf("the phone got %d chatOlder messages", len(e.phone.olders))
	}
	if e.phone.older {
		t.Error("the phone must know that it has all items")
	}
	chat := e.phone.chat()
	if chat[0] != "prompt complete: tasks 3" {
		t.Errorf("the oldest item is %q", chat[0])
	}
	if !slices.Contains(chat, "tool complete: Edited module_1.rs") {
		t.Errorf("no edit in %q", chat)
	}
	i := slices.IndexFunc(chat, func(s string) bool { return strings.HasPrefix(s, "todos complete: ") })
	if i < 0 || !strings.Contains(chat[i], "\n- [ ] **") {
		t.Errorf("no task list in %q", chat)
	}
}

func TestPlanAndSubagent(t *testing.T) {
	e := play(t, "plan")
	e.wantChat(t,
		"prompt complete: plan", "plan complete", "reply complete",
		"prompt complete: subagent 1", "subagent complete: Survey the callers", "reply complete",
	)
	_, r := e.firstRequest(t)
	if r.Title != "Approve the plan" || len(r.Sections) != 1 || r.Sections[0].Format != protocol.FormatMarkdown || r.Always != "" {
		t.Errorf("request = %+v", r)
	}
}

func TestSetAside(t *testing.T) {
	e := play(t, "aside")
	wantLines(t, "results", e.results(), []string{"Send", "Snooze", "Snooze", "Wake", "RenameSession", "Archive", "UndoArchive"})
	from := slices.Index(e.lists, "done: stream 1 1")
	if from < 0 {
		t.Fatalf("the agent was never done: %q", e.lists)
	}
	wantLines(t, "agent list", e.lists[from:], []string{
		"done: stream 1 1",
		"idle: stream 1 1, snoozed until a time",
		"idle: stream 1 1, snoozed",
		"done: stream 1 1",
		"done: Fix the login form",
		"not in the list",
		"done: Fix the login form",
	})
}

// The recorder uses the same subscription IDs for both chats, so e.phone also
// gets the items of the new agent.
func TestHandedOverChat(t *testing.T) {
	e := play(t, "handover")

	i := slices.IndexFunc(e.acts, func(a recordedAct) bool { return a.name == "HandOver" })
	if i < 0 || len(e.acts[i].result) == 0 {
		t.Fatal("no answer to the handover")
	}
	answer := <-e.acts[i].result
	// results reads it again.
	e.acts[i].result <- answer
	wantLines(t, "results", e.results(), []string{"Send", "HandOver"})

	made := createdAgent(answer)
	if !slices.ContainsFunc(e.client.agents, func(a protocol.Agent) bool {
		return a.Agent == made && a.Kind == protocol.KindAgy && a.Agent != e.chat.agent
	}) {
		t.Errorf("the answer names %q, which is no new agy agent of the list", made)
	}

	e.wantChat(t,
		"prompt complete: stream 1 1",
		"reply complete",
		"notice complete: Handed over from “stream 1 1”",
	)
}

// The recorder stored the image with StoreImage, so this also shows that
// Chasm takes what the server writes.
func TestPromptWithImage(t *testing.T) {
	e := play(t, "image")
	wantLines(t, "results", e.results(), []string{"Send", "Send", "Send", "Interrupt"})
	var images []protocol.Image
	var texts []string
	for _, item := range e.phone.items {
		if len(item.Images) > 0 {
			images = append(images, item.Images...)
			texts = append(texts, item.Text)
		}
	}
	for _, st := range e.states {
		for _, q := range st.Queued {
			if q.Mode == protocol.ModeQueue {
				if q.Text != "" || len(q.Images) != 1 {
					t.Errorf("queued prompt = %+v", q)
				}
				images = append(images, q.Images...)
			}
		}
	}
	slices.Sort(texts)
	wantLines(t, "texts of the prompts with an image", texts, []string{"", "stream 1 1"})
	if len(images) < 3 {
		t.Fatalf("images = %+v, want two in the chat and one in the queue", images)
	}
	for _, img := range images {
		if !imageID.MatchString(img.Image) || img.Type != "image/png" || img.Width != 4 || img.Height != 3 || img.Bytes == 0 {
			t.Errorf("image = %+v", img)
		}
	}
}

func TestAgy(t *testing.T) {
	e := play(t, "agy")
	if a := e.agent(t); a.Kind != protocol.KindAgy || a.Status != protocol.AgentDone {
		t.Errorf("agent = %+v", a)
	}
	if chat := e.phone.chat(); !slices.Contains(chat, "tool complete: Ran echo hello-chasm") || !strings.HasPrefix(chat[len(chat)-1], "reply complete: ") {
		t.Errorf("chat = %q", chat)
	}
	if _, r := e.firstRequest(t); r.TakesReason {
		t.Errorf("an Antigravity agent takes no reason: %+v", r)
	}
	if !slices.Contains(e.openRequestIDs, "1:1") {
		t.Errorf("openRequestIDs = %q, want 1:1", e.openRequestIDs)
	}
}

func TestOpenRequestIDSelection(t *testing.T) {
	sessionRow := func(extra string) string {
		return chat("s1", "a", "/a", 1, extra)
	}
	tests := []struct {
		name  string
		extra string
		want  string
	}{
		{
			name: "cause_id selects matching open_request_id",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_id":"req:s1:2:req-b","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"},{"run":2,"provider":"req-b"}]`,
			want: "2:req-b",
		},
		{
			name: "empty when cause_id does not match and multiple requests are open",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_id":"req:s1:9:other","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"},{"run":2,"provider":"req-b"}]`,
			want: "",
		},
		{
			name: "empty when cause_id absent and multiple requests are open",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":""},{"run":2,"provider":"req-b"}]`,
			want: "",
		},
		{
			name: "falls back to single open_request_id when cause_id absent",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-only"}]`,
			want: "1:req-only",
		},
		{
			name: "selects matching open_request_id for ReasonOther",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"CustomWait":{}},"cause_id":"req:s1:2:req-b","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"},{"run":2,"provider":"req-b"}]`,
			want: "2:req-b",
		},
		{
			name: "empty when not waiting (TurnCompleted)",
			extra: `,"effective_attention":{"rank":"FinishedUnread","reason":{"TurnCompleted":{}},"cause_id":"req:s1:1:req-a","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"}]`,
			want: "",
		},
		{
			name: "empty when not waiting on request reason",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"TurnFailed":{}},"cause_id":"req:s1:1:req-a","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"}]`,
			want: "",
		},
		{
			name: "empty when cause_id names missing request on same session with single other open request",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_id":"req:s1:9:missing","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"}]`,
			want: "",
		},
		{
			name: "empty when single open request has empty provider",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":""}]`,
			want: "",
		},
		{
			name: "empty when cause_id is for another session and multiple requests are open",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_id":"req:s2:1:req-a","cause_ms":1000}` +
				`,"open_request_ids":[{"run":1,"provider":"req-a"},{"run":2,"provider":"req-b"}]`,
			want: "",
		},
		{
			name: "malformed open_request_ids does not drop session",
			extra: `,"effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":1000}` +
				`,"open_request_ids":"not-an-array"`,
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := indexOf(t, append(slices.Clone(orderRows), sessionRow(tt.extra))...)
			agents := x.agents()
			if len(agents) != 1 {
				t.Fatalf("got %d agents, want 1", len(agents))
			}
			if agents[0].OpenRequestID != tt.want {
				t.Errorf("OpenRequestID = %q, want %q", agents[0].OpenRequestID, tt.want)
			}
		})
	}
}
