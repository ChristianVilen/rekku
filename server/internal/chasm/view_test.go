package chasm

// The JSON in this file is written by hand from Chasm's Rust types, for cases
// that the fake agents do not make.

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

const testAgent = "01REKKVTEST000000000000001"

func parse(t *testing.T, data string) variant {
	t.Helper()
	if !json.Valid([]byte(data)) {
		t.Fatalf("not JSON: %s", data)
	}
	var v variant
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func indexOf(t *testing.T, rows ...string) *index {
	t.Helper()
	x := newIndex(newOnceLog())
	x.apply(parse(t, `{"Snapshot":{"body":{"Index":{"rows":[`+strings.Join(rows, ",")+`]}}}}`))
	return x
}

func sessionRow(fields string) string {
	return `{"Session":{"id":"` + testAgent + `","cwd":"/Users/dev/proj/sub",` + fields + `}}`
}

func TestAgentStatus(t *testing.T) {
	needs := func(reason string) string {
		return `"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":` + reason + `,"cause_ms":5000}`
	}
	tests := []struct {
		name, fields string
		status       protocol.AgentStatus
		reason       protocol.AgentReason
		since        int64
	}{
		{"new", `"harness":"Claude","status":{"New":{}},"last_activity_ms":9000`, "idle", "", 0},
		{"idle", `"harness":"Claude","status":{"Idle":{}},"clock":{"Ended":{"worked_ms":3}},"last_activity_ms":9000`, "idle", "", 9},
		{"ended", `"harness":"Claude","status":{"Ended":{"outcome":{"Stopped":{}},"at_ms":1}},"last_activity_ms":9000`, "idle", "", 9},
		{"working", `"harness":"Agy","status":{"Working":{}},"clock":{"Working":{"since_ms":7000}}`, "working", "", 7},
		{"run lost", needs(`{"RunLost":{}}`), "waiting", "runLost", 5},
		{"did not start", needs(`{"SpawnFailed":{"message":"x"}}`), "waiting", "runLost", 5},
		{"rate limited", needs(`{"RateLimited":{"resets_at_ms":1}}`), "waiting", "rateLimited", 5},
		{"signed out", needs(`{"SignedOut":{}}`), "waiting", "signedOut", 5},
		{"setup stopped", needs(`{"SetupStopped":{"message":"x"}}`), "waiting", "setupStopped", 5},
		{"secret", needs(`{"Secret":{}}`), "waiting", "other", 5},
		{"unknown reason", needs(`{"Invented":{}}`), "waiting", "other", 5},
		{"snoozed request", `"harness":"Claude","status":{"Blocked":{}},"disposition":{"Snoozed":{}},"clock":{"Waiting":{"since_ms":3000}}`, "working", "", 3},
		{"run starts again", `"harness":"Claude","status":{"Ended":{"outcome":{"Stopped":{}},"at_ms":1,"starting":true}}`, "working", "", 0},
		{
			"finished before a background task", `"harness":"Claude","status":{"Working":{}},"clock":{"Working":{"since_ms":7000}},"effective_attention":{"rank":"FinishedUnread","reason":{"TurnCompleted":{}},"cause_ms":5000}`,
			"working", "", 7,
		},
		{
			"done", `"harness":"Claude","status":{"Idle":{}},"last_activity_ms":9000,"effective_attention":{"rank":"FinishedUnread","reason":{"TurnCompleted":{}},"cause_ms":5000}`,
			"done", "", 5,
		},
		{"unknown status", `"harness":"Claude","status":{"Invented":{}}`, "idle", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agents := indexOf(t, sessionRow(tt.fields)).agents()
			if len(agents) != 1 {
				t.Fatalf("agents = %+v", agents)
			}
			a := agents[0]
			var since int64
			if a.Since != nil {
				since = *a.Since
			}
			if a.Status != tt.status || a.Reason != tt.reason || since != tt.since {
				t.Errorf("status = %s %s since %d, want %s %s since %d", a.Status, a.Reason, since, tt.status, tt.reason, tt.since)
			}
			if a.Project != "sub" || a.ProjectID != "" || a.Worktree != "sub" {
				t.Errorf("project %q (%q), worktree %q", a.Project, a.ProjectID, a.Worktree)
			}
		})
	}
}

func TestSnoozedAgent(t *testing.T) {
	until := int64(1786003200)
	tests := []struct {
		disposition string
		snoozed     bool
		until       *int64
	}{
		{`null`, false, nil},
		{`{"Snoozed":{"until":{"Deadline":{"at_ms":1786003200000}},"since_ms":1}}`, true, &until},
		{`{"Snoozed":{"until":{"UntilNeeded":{}},"since_ms":1}}`, true, nil},
		{`{"Snoozed":{"until":{"Invented":{"at_ms":1786003200000}},"since_ms":1}}`, true, nil},
		{`{"Snoozed":{"until":7}}`, true, nil},
		{`{"Invented":{"until":{"Deadline":{"at_ms":1786003200000}}}}`, false, nil},
	}
	for _, tt := range tests {
		a := indexOf(t, sessionRow(`"harness":"Claude","status":{"Idle":{}},"disposition":`+tt.disposition)).agents()[0]
		if a.Snoozed != tt.snoozed || !reflect.DeepEqual(a.SnoozedUntil, tt.until) {
			t.Errorf("%s: agent = %+v", tt.disposition, a)
		}
	}
}

func TestWaitingPrompts(t *testing.T) {
	l := liveState(t, `{"state":{"turn":{"Idle":{}}},
		"queued":[
			{"action":"q1","text":"later","mode":"Queue"},
			{"action":"q2","text":"","mode":"Steer","attachments":[{"Image":{"blob":"b","name":"a.png"}}]},
			{"action":"q3","text":"","mode":"Steer","attachments":[`+testAttachment+`]}],
		"outbox":[
			{"intent_id":"1","kind":"user","status":"Pending","text":"p","action":"o1"},
			{"intent_id":"2","kind":"user","status":"Written","text":"w","action":"o2"},
			{"intent_id":"3","kind":"user","status":"Uncertain","text":"look","action":"o3","attachments":[{"Text":{"blob":"c","bytes":9,"lines":2}},`+testAttachment+`]},
			{"intent_id":"4","kind":"user","status":"Failed","text":"f","action":"o4"},
			{"intent_id":"5","kind":"user","status":"Unsent","text":"u","action":"o5"},
			{"intent_id":"6","kind":"interrupt","status":"Pending","action":"o6"},
			{"intent_id":"7","kind":"user","status":"Pending","text":"no action"}]}`)
	want := []protocol.QueuedPrompt{
		{Prompt: "o1", Text: "p", Mode: "steer", State: "sending"},
		{Prompt: "o2", Text: "w", Mode: "steer", State: "sending"},
		{Prompt: "o3", Text: "look\n\n[pasted text]", Mode: "steer", State: "unsure", Images: []protocol.Image{testImage}},
		{Prompt: "o4", Text: "f", Mode: "steer", State: "failed"},
		{Prompt: "o5", Text: "u", Mode: "steer", State: "failed"},
		{Prompt: "q1", Text: "later", Mode: "queue", State: "queued"},
		{Prompt: "q2", Text: "[image: a.png]", Mode: "steer", State: "queued"},
		{Prompt: "q3", Text: "", Mode: "steer", State: "queued", Images: []protocol.Image{testImage}},
	}
	if got := l.chatState(testAgent, "Claude", false).Queued; !reflect.DeepEqual(got, want) {
		t.Errorf("queued = %+v\nwant %+v", got, want)
	}
}

func TestApprovalContent(t *testing.T) {
	code := func(title, text string) []protocol.Section {
		return []protocol.Section{{Title: title, Format: "code", Text: text}}
	}
	diff := func(text string) []protocol.Section {
		return []protocol.Section{{Title: "/a/x.go", Format: "diff", Text: text}}
	}
	long := strings.Repeat("a", maxSectionText-1)
	tests := []struct {
		tool, input, always string
		title               string
		sections            []protocol.Section
		wantAlways          string
	}{
		{"Bash", `{"command":"git push"}`, `{"Rules":{"rules":[{"tool":"Bash","content":"git push:*"},{"tool":"Read","content":"/a/**"}]}}`, "Run a command", code("Command", "git push"), "git push *, /a/**"},
		{"Bash", `{"command":"` + long + `é"}`, `null`, "Run a command", []protocol.Section{{Title: "Command", Format: "code", Text: long, Cut: true}}, ""},
		// A rule without content allows each call of the tool.
		{"Read", `{"file_path":"/a/x.go"}`, `{"Rules":{"rules":[{"tool":"Read"}]}}`, "Read a file", code("Input", "{\n  \"file_path\": \"/a/x.go\"\n}"), "Read"},
		{"Write", `{"file_path":"/a/x.go","content":"new"}`, `{"Option":{"option_id":"2","label":"Allow all edits"}}`, "Write a file", code("/a/x.go", "new"), "Allow all edits"},
		{"Edit", `{"file_path":"/a/x.go","old_string":"a\nb","new_string":"c"}`, `null`, "Edit a file", diff("-a\n-b\n+c\n"), ""},
		{"MultiEdit", `{"file_path":"/a/x.go","edits":[{"old_string":"a","new_string":"b"},{"old_string":"c","new_string":""}]}`, `null`, "Edit a file", diff("-a\n+b\n-c\n"), ""},
		{"NotebookEdit", `{"new_source":"x"}`, `null`, "Edit a file", code("Input", "{\n  \"new_source\": \"x\"\n}"), ""},
		{"WebFetch", `{"url":"https://example.com/?a&b"}`, `null`, "Fetch a page", code("Input", "{\n  \"url\": \"https://example.com/?a&b\"\n}"), ""},
		{"WebSearch", `{}`, `null`, "Search the web", nil, ""},
		{"mcp__github__create_issue", `{"title":"Bug"}`, `null`, "github · create_issue", code("Input", "{\n  \"title\": \"Bug\"\n}"), ""},
		{"Paint", `{"color":"red"}`, `null`, "Paint", code("Input", "{\n  \"color\": \"red\"\n}"), ""},
		{"", `null`, `null`, "Use a tool", nil, ""},
	}
	for _, tt := range tests {
		l := liveState(t, `{"state":{"open_requests":[{"id":{"run":1,"provider":"p"},"req":{"Approval":{"tool":"`+tt.tool+`","input":`+tt.input+`,"always":`+tt.always+`}}}]}}`)
		got := l.State.OpenRequests[0].request("Claude")
		want := protocol.Request{Request: "1:p", Kind: "approval", Title: tt.title, Sections: tt.sections, Always: tt.wantAlways, TakesReason: true}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: request = %+v\nwant %+v", tt.tool, got, want)
		}
	}
}

func TestHiddenSessions(t *testing.T) {
	for _, fields := range []string{
		`"harness":"Codex","status":{"Idle":{}}`,
		`"harness":"Claude","status":{"Idle":{}},"side_chat_of":"01REKKVTEST000000000000002"`,
		`"harness":"Claude","status":{"Idle":{}},"disposition":{"Archived":{"since_ms":1}}`,
	} {
		x := indexOf(t, sessionRow(fields))
		if agents := x.agents(); len(agents) != 0 || x.has(testAgent) {
			t.Errorf("%s is shown: %+v", fields, agents)
		}
	}
}

func TestAgentWorktree(t *testing.T) {
	x := indexOf(t,
		`{"Project":{"id":"p","name":"proj","renamed":"Project X"}}`,
		`{"Invented":{"id":"z"}}`, `17`,
		`{"Worktree":{"project":"p","path":"/w/fix-it","branch":"fix/it","main":true,"diff":{"files":4,"added":114,"deleted":31},"uncommitted":{"files":2,"added":9,"deleted":8},"commits":3}}`,
		sessionRow(`"harness":"Claude","model":"opus","project":"p","worktree":{"project":"p","path":"/w/fix-it"},"status":{"Idle":{}},
			"subagents":[{"task":"a","title":"Check the reports","started_ms":5000,"needs_approval":true},{"task":"b","title":"Read the data"}]`))
	started := int64(5)
	want := []protocol.Agent{{
		Agent: testAgent, Project: "Project X", ProjectID: "p", Worktree: "fix-it", Branch: "fix/it", Status: "idle",
		Kind: "claude", Model: "opus", Uncommitted: true, Commits: 3,
		Main: true, Added: 114, Deleted: 31,
		Subagents: []protocol.Subagent{{Title: "Check the reports", Since: &started, Approval: true}, {Title: "Read the data"}},
	}}
	if got := x.agents(); !reflect.DeepEqual(got, want) {
		t.Errorf("agents = %+v, want %+v", got, want)
	}
	changed := x.apply(parse(t, `{"Delta":{"ops":[{"Invented":{}},{"Remove":{"Session":{"id":"`+testAgent+`"}}}]}}`))
	if !changed || len(x.agents()) != 0 {
		t.Error("the session is still there")
	}
}

type viewTest struct {
	t     *testing.T
	view  *chatView
	phone *phone
	now   time.Time
}

func newViewTest(t *testing.T, rows ...string) *viewTest {
	return newViewTestWith(t, indexOf(t), rows...)
}

func newViewTestWith(t *testing.T, x *index, rows ...string) *viewTest {
	v := &viewTest{t: t, view: newChatView(testAgent, newOnceLog(), x), phone: newPhone(t), now: time.Unix(1800000000, 0)}
	v.snapshot("", rows...)
	v.drain()
	return v
}

func (v *viewTest) snapshot(older string, rows ...string) {
	if older != "" {
		older = `,"older":{"epoch":1,"before":` + older + `}`
	}
	v.view.timeline(parse(v.t, `{"Snapshot":{"body":{"Timeline":{"rows":[`+strings.Join(rows, ",")+`]`+older+`}}}}`))
}

func (v *viewTest) ops(ops ...string) {
	v.view.timeline(parse(v.t, `{"Delta":{"ops":[`+strings.Join(ops, ",")+`]}}`))
}

func (v *viewTest) append(id string, base int, text string) {
	v.ops(fmt.Sprintf(`{"Append":{"id":%q,"base_len":%d,"text":%s}}`, id, base, quote(text)))
}

// drain gives the phone what is ready now, and returns the kinds.
func (v *viewTest) drain() []string {
	from := len(v.phone.kinds)
	for {
		msg, _ := v.view.next(v.now)
		if msg == nil {
			return v.phone.kinds[from:]
		}
		v.phone.receive(msg)
	}
}

func quote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

func timelineRow(pos int, status, body string) string {
	return fmt.Sprintf(`{"pos":%d,"item":{"id":"i%d","status":%q,"at_ms":9000,"body":%s}}`, pos, pos, status, body)
}

func upsert(row string) string {
	return `{"Upsert":{"Item":` + row + `}}`
}

func reply(pos int, status, text string) string {
	return timelineRow(pos, status, `{"AssistantText":{"text":`+quote(text)+`}}`)
}

func TestTextIsJoinedAndLimited(t *testing.T) {
	v := newViewTest(t, reply(1, "Streaming", "é"))
	v.append("i1", 2, "a")
	wantLines(t, "first text", v.drain(), []string{"chatText"})
	v.append("i1", 3, "ö")
	v.append("i1", 5, "b")
	if msg, wait := v.view.next(v.now); msg != nil || wait != textInterval {
		t.Fatalf("next = %v, %v; want to wait %v", msg, wait, textInterval)
	}
	v.now = v.now.Add(textInterval)
	wantLines(t, "second text", v.drain(), []string{"chatText"})
	if got := v.phone.texts[1]; got.Offset != 3 || got.Text != "öb" {
		t.Errorf("second chatText = %+v", got)
	}
}

func TestWholeItemTakesWaitingText(t *testing.T) {
	v := newViewTest(t, reply(1, "Streaming", ""))
	v.append("i1", 0, "one")
	v.drain()
	v.append("i1", 3, " two")
	v.ops(upsert(reply(1, "Complete", "one two")))
	wantLines(t, "messages", v.drain(), []string{"chatUpdate"})
	v.now = v.now.Add(time.Second)
	wantLines(t, "messages after that", v.drain(), nil)
	wantLines(t, "chat", v.phone.chat(), []string{"reply complete: one two"})
}

func TestLongTextIsCut(t *testing.T) {
	v := newViewTest(t, reply(1, "Streaming", strings.Repeat("a", maxItemText-1)))
	if v.phone.items["i1"].Cut {
		t.Fatal("the item is cut too early")
	}
	v.append("i1", maxItemText-1, "éb")
	wantLines(t, "messages", v.drain(), []string{"chatUpdate"})
	item := v.phone.items["i1"]
	if !item.Cut || len(item.Text) != maxItemText-1 {
		t.Errorf("cut = %v with %d bytes", item.Cut, len(item.Text))
	}
	v.append("i1", maxItemText+2, "more")
	v.now = v.now.Add(time.Second)
	wantLines(t, "messages for a cut item", v.drain(), nil)
	v.ops(upsert(reply(1, "Complete", strings.Repeat("a", maxItemText+9))))
	v.drain()
	if got := v.phone.items["i1"]; got.State != protocol.StateComplete || !got.Cut {
		t.Errorf("item = %s, cut %v", got.State, got.Cut)
	}
}

func TestLargeUpdateIsSplit(t *testing.T) {
	v := newViewTest(t)
	const count = 2*maxUpdateText/maxItemText + 1
	var ops, want []string
	for i := range count {
		text := strings.Repeat("a", maxItemText)
		ops = append(ops, upsert(reply(i+1, "Complete", text)))
		want = append(want, "reply complete: "+text)
	}
	v.ops(ops...)
	wantLines(t, "messages", v.drain(), []string{"chatUpdate", "chatUpdate", "chatUpdate"})
	if !slices.Equal(v.phone.chat(), want) {
		t.Errorf("the phone has %d items, want %d", len(v.phone.items), count)
	}
}

func TestTextAtWrongOffset(t *testing.T) {
	v := newViewTest(t, reply(1, "Streaming", "one"))
	v.append("i1", 9, "three")
	v.append("i1", 2, "two")
	wantLines(t, "messages", v.drain(), nil)
	v.ops(upsert(reply(1, "Streaming", "one two")))
	v.append("i1", 7, " three")
	v.now = v.now.Add(time.Second)
	v.drain()
	wantLines(t, "chat", v.phone.chat(), []string{"reply running: one two three"})
}

func TestSnapshotReplacesChat(t *testing.T) {
	v := newViewTest(t, reply(1, "Complete", "old"), reply(2, "Streaming", "x"))
	v.append("i2", 1, "y")
	v.snapshot("", reply(3, "Complete", "new"))
	wantLines(t, "messages", v.drain(), []string{"chat"})
	wantLines(t, "chat", v.phone.chat(), []string{"reply complete: new"})
}

func TestUnreadableRowsAreLeftOut(t *testing.T) {
	v := newViewTest(t, `{"pos":1}`, `5`, timelineRow(2, "Complete", `{"Invented":{"x":1}}`), reply(3, "Complete", "ok"))
	v.ops(`{"Invented":{}}`, `{"Append":{"id":"i9","base_len":0,"text":"x"}}`, upsert(reply(4, "Complete", "still ok")))
	v.drain()
	wantLines(t, "chat", v.phone.chat(), []string{"reply complete: ok", "reply complete: still ok"})
}

func TestRemovedItems(t *testing.T) {
	v := newViewTest(t, reply(1, "Complete", "a"), reply(2, "Complete", "b"))
	v.ops(`{"Remove":{"Item":{"id":"i2"}}}`, `{"Remove":{"Item":{"id":"i7"}}}`)
	wantLines(t, "messages", v.drain(), []string{"chatUpdate"})
	wantLines(t, "chat", v.phone.chat(), []string{"reply complete: a"})
}

func TestOlderEndsWithSnapshot(t *testing.T) {
	v := newViewTest(t)
	v.snapshot("5", reply(5, "Complete", "a"))
	v.drain()
	if !v.view.requestOlder() || v.view.requestOlder() {
		t.Fatal("requestOlder must ask the bridge one time")
	}
	// The row is on a page that is not loaded.
	v.ops(upsert(reply(2, "Complete", "old")))
	wantLines(t, "messages for an older row", v.drain(), nil)
	v.snapshot("5", reply(5, "Complete", "a"))
	wantLines(t, "messages", v.drain(), []string{"chat", "chatOlder"})
	if !v.phone.older || len(v.phone.olders[0].Items) != 0 {
		t.Errorf("chatOlder = %+v", v.phone.olders[0])
	}
}

func TestOlderWithNoMoreItems(t *testing.T) {
	v := newViewTest(t, reply(1, "Complete", "a"))
	if v.view.requestOlder() {
		t.Error("there is no page to load")
	}
	wantLines(t, "messages", v.drain(), []string{"chatOlder"})
}

func TestItemTexts(t *testing.T) {
	agentRow := sessionRow(`"harness":"Claude","title":"Fix the parser","status":{"Idle":{}}`)
	tests := []struct{ name, status, body, want, from string }{
		{"prompt of an agent", "Complete", `{"UserMessage":{"text":"hi","source":{"Agent":{"session":"` + testAgent + `"}}}}`, "prompt complete: hi", "Fix the parser"},
		{"heartbeat", "Complete", `{"UserMessage":{"text":"hi","source":{"Chasm":{"reason":{"Heartbeat":{"id":"h","once":true,"run":1}}}}}}`, "prompt complete: hi", "Heartbeat"},
		{"image", "Complete", `{"UserMessage":{"text":"look","attachments":[{"Image":{"blob":"b","name":"a.png"}},{"Text":{"blob":"c","bytes":9,"lines":2}}]}}`, "prompt complete: look\n\n[image: a.png]\n[pasted text]", ""},
		{"async questions", "Complete", `{"AsyncQuestions":{"context":"Two ways.","questions":[{"id":"1","title":"Which?","options":["A","B"]}]}}`, "reply complete: Two ways.\n\n**Which?**\n\n- A\n- B", ""},
		{"report", "Complete", `{"SubagentReport":{"task":"t","title":"Survey","outcome":"Failed"}}`, "subagent failed: Survey failed", ""},
		{"running tool", "Complete", `{"ToolCall":{"tool":"Read","name":"Read","input":{"file_path":"/a/b/hub.go"}}}`, "tool running: Reading hub.go", ""},
		{"subagent that ended with no result", "Complete", `{"Subagent":{"description":"Survey","prompt":"p","ended_ms":5}}`, "subagent interrupted: Survey", ""},
		{"failed edit", "Complete", `{"ToolCall":{"tool":"Edit","name":"Edit","input":{"file_path":"/a/ws.go"},"result":{"outcome":"Error","preview":""}}}`, "tool failed: Tried to edit ws.go", ""},
		{"search", "Complete", `{"ToolCall":{"tool":"Grep","name":"Grep","input":{"pattern":"foo"},"result":{"outcome":"Success","preview":""}}}`, "tool complete: Searched for foo", ""},
		{"long command", "Complete", `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"make\nmake test"},"result":{"outcome":"Success","preview":""}}}`, "tool complete: Ran make …", ""},
		{"unknown tool", "Complete", `{"ToolCall":{"tool":"Invented","name":"Paint","input":{"title":"a cat"},"result":{"outcome":"Success","preview":""}}}`, "tool complete: Used Paint a cat", ""},
		{"compacted", "Complete", `{"Notice":{"notice":{"Compacted":{"pre_tokens":9}}}}`, "notice complete: Context compacted", ""},
		{"commit", "Complete", `{"Notice":{"notice":{"Vcs":{"kind":"commit","branch":"main"}}}}`, "notice complete: Committed on main", ""},
		{"note", "Complete", `{"Notice":{"notice":{"Note":{"text":"Heads up","detail":"more"}}}}`, "notice complete: Heads up", ""},
		{"end of a run", "Complete", `{"Notice":{"notice":{"RunEnded":{"outcome":{"Interrupted":{"reason":"HostRestart"}}}}}}`, "notice complete: Run lost when the machine restarted", ""},
		{"interrupted reply", "Interrupted", `{"AssistantText":{"text":"I will"}}`, "reply interrupted: I will", ""},
		{"reasoning", "Streaming", `{"Reasoning":{"text":"Hmm"}}`, "reasoning running: Hmm", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newViewTestWith(t, indexOf(t, agentRow), timelineRow(1, tt.status, tt.body))
			wantLines(t, "chat", v.phone.chat(), []string{tt.want})
			if from := v.phone.items["i1"].From; from != tt.from {
				t.Errorf("from = %q, want %q", from, tt.from)
			}
		})
	}
}

func TestImagesOfAPrompt(t *testing.T) {
	with := func(old, new string) string { return strings.Replace(testAttachment, old, new, 1) }
	webp := testImage
	webp.Type = "image/webp"
	tests := []struct {
		name, attachments, text string
		images                  []protocol.Image
	}{
		{"none", ``, "look", nil},
		{"one", testAttachment, "look", []protocol.Image{testImage}},
		{"with a name", with(`"bytes"`, `"name":"a.png","bytes"`), "look", []protocol.Image{testImage}},
		{
			"between other files", `{"Text":{"blob":"c","bytes":9,"lines":2}},` + testAttachment + `,{"Video":{"path":"/a/b.mov","bytes":9}},` + with("jpeg", "webp"),
			"look\n\n[pasted text]\n[video: b.mov]", []protocol.Image{testImage, webp},
		},
		{"type that is not in the protocol", with("jpeg", "avif"), "look\n\n[image]", nil},
		{"no size", with(`"width":1176,`, ``), "look\n\n[image]", nil},
		{"size of another kind", with(`1176`, `"wide"`), "look\n\n[image]", nil},
		{"ID that is a path", with(`"ca9`, `"../`), "look\n\n[image]", nil},
		{"unknown shape", `{"Image":[1]}`, "look\n\n[image]", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newViewTest(t, timelineRow(1, "Complete", `{"UserMessage":{"text":"look","attachments":[`+tt.attachments+`]}}`))
			it := v.phone.items["i1"]
			if it.Text != tt.text || !reflect.DeepEqual(it.Images, tt.images) {
				t.Errorf("item = %+v, want the text %q and the images %+v", it, tt.text, tt.images)
			}
		})
	}
}

func TestChangedImagesReachThePhone(t *testing.T) {
	row := func(attachments string) string {
		return timelineRow(1, "Complete", `{"UserMessage":{"text":"look","attachments":[`+attachments+`]}}`)
	}
	v := newViewTest(t, row(testAttachment))
	v.ops(upsert(row(testAttachment)))
	wantLines(t, "messages for the same item", v.drain(), nil)
	v.ops(upsert(row(testAttachment + "," + testAttachment)))
	wantLines(t, "messages for one more image", v.drain(), []string{"chatUpdate"})
}

func TestSkippedItems(t *testing.T) {
	v := newViewTest(t,
		timelineRow(1, "Complete", `{"Notice":{"notice":{"Invented":{"text":"x"}}}}`),
		timelineRow(2, "Complete", `{"Request":{"id":{"run":1,"provider":"a"},"req":{"Approval":{}},"resolution":{"Approved":{}}}}`))
	wantLines(t, "chat", v.phone.chat(), []string{})
}

func detailOf(t *testing.T, body string, fetch fetchText) ([]protocol.Section, bool) {
	t.Helper()
	r, ok := newRow(json.RawMessage(timelineRow(1, "Complete", body)), newOnceLog())
	if !ok {
		t.Fatal("the row cannot be read")
	}
	sections, cut, err := r.detail(context.Background(), fetch)
	if err != nil {
		t.Fatal(err)
	}
	return sections, cut
}

func noFetch(context.Context, int, int) (string, int, error) {
	return "", 0, &Error{Code: protocol.ErrorChasmUnavailable, Message: "no fetch expected"}
}

func TestItemDetail(t *testing.T) {
	sections, cut := detailOf(t, `{"ToolCall":{"tool":"Edit","name":"Edit","input":{"file_path":"a.go","old_string":"x","new_string":"y"},
		"result":{"outcome":"Success","preview":"The file was updated.","patch":[{"old_start":3,"new_start":3,"lines":[" a","-x","+y"]}]}}}`, noFetch)
	want := []protocol.Section{{Title: "a.go", Format: "diff", Text: "@@ -3,2 +3,2 @@\n a\n-x\n+y\n"}}
	if !slices.Equal(sections, want) || cut {
		t.Errorf("edit = %+v, cut %v", sections, cut)
	}

	sections, _ = detailOf(t, `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"ls"},"result":{"outcome":"Error","preview":"no"}}}`, noFetch)
	want = []protocol.Section{{Title: "Command", Format: "code", Text: "ls"}, {Title: "Error", Format: "code", Text: "no"}}
	if !slices.Equal(sections, want) {
		t.Errorf("command = %+v", sections)
	}

	sections, _ = detailOf(t, `{"Subagent":{"description":"d","prompt":"Look.","result":{"outcome":"Success","preview":"Found."}}}`, noFetch)
	want = []protocol.Section{{Title: "Prompt", Format: "markdown", Text: "Look."}, {Title: "Result", Format: "markdown", Text: "Found."}}
	if !slices.Equal(sections, want) {
		t.Errorf("subagent = %+v", sections)
	}
}

func TestItemDetailText(t *testing.T) {
	whole := func(_ context.Context, offset, _ int) (string, int, error) { return "whole text"[offset:], 10, nil }
	for _, tt := range []struct {
		name, body, partial string
		want                protocol.Section
	}{
		{"reply", `{"AssistantText":{"text":"whole"}}`, `,"text_total":10`, protocol.Section{Format: "markdown", Text: "whole text"}},
		{"short reply", `{"AssistantText":{"text":"short"}}`, "", protocol.Section{Format: "markdown", Text: "short"}},
		{"reasoning", `{"Reasoning":{"text":"whole"}}`, `,"text_total":10`, protocol.Section{Format: "markdown", Text: "whole text"}},
		{"prompt", `{"UserMessage":{"text":"whole"}}`, `,"text_total":10`, protocol.Section{Format: "markdown", Text: "whole text"}},
		{"report", `{"SubagentReport":{"title":"Survey","text":"whole"}}`, `,"text_total":10`, protocol.Section{Format: "markdown", Text: "whole text"}},
		{"plan", `{"Plan":{"markdown":"whole"}}`, `,"text_total":10`, protocol.Section{Format: "markdown", Text: "whole text"}},
		{"todos", `{"TodoList":{"todos":[{"content":"a","status":"Completed"},{"content":"b","status":"Pending"}]}}`, "", protocol.Section{Format: "markdown", Text: "- [x] a\n- [ ] b"}},
		{"questions", `{"AsyncQuestions":{"context":"c","questions":[]}}`, "", protocol.Section{Format: "markdown", Text: "c"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := newRow(json.RawMessage(`{"pos":1,"item":{"id":"i1","status":"Complete","body":`+tt.body+`}`+tt.partial+`}`), newOnceLog())
			sections, cut, err := r.detail(context.Background(), whole)
			if err != nil || cut || !slices.Equal(sections, []protocol.Section{tt.want}) {
				t.Errorf("detail = %+v, cut %v, %v", sections, cut, err)
			}
		})
	}

	sections, _ := detailOf(t, `{"Notice":{"notice":{"Note":{"text":"Heads up","detail":"more"}}}}`, noFetch)
	want := []protocol.Section{{Format: "markdown", Text: "Heads up"}, {Format: "code", Text: "more"}}
	if !slices.Equal(sections, want) {
		t.Errorf("note = %+v", sections)
	}
}

func TestItemDetailFetchesFullOutput(t *testing.T) {
	// No two parts are equal, so a part from a wrong offset shows.
	var b strings.Builder
	for i := 0; b.Len() < 600<<10; i++ {
		fmt.Fprintln(&b, "line", i)
	}
	full := b.String()
	fetch := func(_ context.Context, offset, limit int) (string, int, error) {
		return full[offset:min(len(full), offset+min(limit, 100<<10))], len(full), nil
	}
	sections, cut := detailOf(t, `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"ls"},"result":{"outcome":"Success","preview":"0123","full":{"at":1}}}}`, fetch)
	if len(sections) != 2 || !cut {
		t.Fatalf("%d sections, cut %v", len(sections), cut)
	}
	total := len(sections[0].Text) + len(sections[1].Text)
	if total != maxDetail || !strings.HasPrefix(full, sections[1].Text) {
		t.Errorf("the detail has %d bytes, want the first %d", total, maxDetail)
	}
}
