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
		untilWoken  bool
	}{
		{`null`, false, nil, false},
		{`{"Snoozed":{"until":{"Deadline":{"at_ms":1786003200000}},"since_ms":1}}`, true, &until, false},
		{`{"Snoozed":{"until":{"UntilNeeded":{}},"since_ms":1}}`, true, nil, false},
		{`{"Snoozed":{"until":{"UntilWoken":{}},"since_ms":1}}`, true, nil, true},
		{`{"Snoozed":{"until":{"Invented":{"at_ms":1786003200000}},"since_ms":1}}`, true, nil, false},
		{`{"Snoozed":{"until":7}}`, true, nil, false},
		{`{"Invented":{"until":{"Deadline":{"at_ms":1786003200000}}}}`, false, nil, false},
		{`{"Invented":{"until":{"UntilWoken":{}}}}`, false, nil, false},
	}
	for _, tt := range tests {
		a := indexOf(t, sessionRow(`"harness":"Claude","status":{"Idle":{}},"disposition":`+tt.disposition)).agents()[0]
		if a.Snoozed != tt.snoozed || !reflect.DeepEqual(a.SnoozedUntil, tt.until) || a.SnoozedUntilWoken != tt.untilWoken {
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

// openRequestOf is the open request in a Live row. req is JSON of Chasm's type.
func openRequestOf(t *testing.T, req string) openRequest {
	t.Helper()
	return liveState(t, `{"state":{"open_requests":[{"id":{"run":1,"provider":"p"},"req":`+req+`}]}}`).State.OpenRequests[0]
}

func approvalOf(t *testing.T, tool, input string) protocol.Request {
	t.Helper()
	return openRequestOf(t, `{"Approval":{"tool":"`+tool+`","input":`+input+`}}`).request("Claude")
}

func TestApprovalShowsEveryField(t *testing.T) {
	for _, tt := range []struct{ name, tool, input, want string }{
		{
			"options of a command", "Bash",
			`{"command":"ls","timeout":600000,"run_in_background":true,"dangerouslyDisableSandbox":true,"description":"List the files"}`,
			"dangerouslyDisableSandbox: true\ndescription: List the files\nrun_in_background: true\ntimeout: 600000",
		},
		{"fields that are not set", "Bash", `{"command":"ls","a":false,"b":null,"c":"","d":[],"e":{}}`, ""},
		{"zero and words", "Bash", `{"command":"ls","timeout":0,"sandbox":"false"}`, "sandbox: false\ntimeout: 0"},
		{"lists and objects", "Bash", `{"command":"ls","env":{"A":"<b>"},"dirs":["/a","/b"]}`, "dirs: [\"/a\",\"/b\"]\nenv: {\"A\":\"<b>\"}"},
		{"text that looks like another field", "Bash", `{"command":"ls","note":"a\nsandbox: true","\u202eeman":"x","list":["\u202eb"]}`, "list: \"[\\\"\\u202eb\\\"]\"\nnote: \"a\\nsandbox: true\"\n\"\\u202eeman\": x"},
		{"long value", "Bash", `{"command":"ls","note":"` + strings.Repeat("é", maxFieldValue+1) + `"}`, "note: " + strings.Repeat("é", maxFieldValue) + " …"},
		{"command that is no text", "Bash", `{"command":["rm","x"]}`, `command: ["rm","x"]`},
		{"edit", "Edit", `{"file_path":"/a","path":"/b","old_string":"a","new_string":"b","replace_all":true}`, "path: /b\nreplace_all: true"},
		{
			"list of edits", "MultiEdit", `{"file_path":"/a","new_string":"c","edits":[{"old_string":"a","new_string":"b"},{"old_string":"a","new_string":5,"replace_all":true},7]}`,
			"edits[1].new_string: 5\nedits[1].replace_all: true\nedits[2]: 7\nnew_string: c",
		},
		{"write", "Write", `{"file_path":"/a","content":"x","mode":"0755"}`, "mode: 0755"},
		{"plan", "ExitPlanMode", `{"plan":"Do it","allowedPrompts":[{"tool":"Bash"}]}`, `allowedPrompts: [{"tool":"Bash"}]`},
		{"tool that shows all its input", "Paint", `{"color":"red","wet":true}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sections := approvalOf(t, tt.tool, tt.input).Sections
			var want []protocol.Section
			if tt.want != "" {
				want = []protocol.Section{{Title: "Also set", Format: "code", Text: tt.want}}
			}
			if len(sections) == 0 || !slices.Equal(sections[1:], want) {
				t.Errorf("sections = %+v\nwant after the first %+v", sections, want)
			}
		})
	}
}

func TestLongApprovalKeepsEveryField(t *testing.T) {
	long := strings.Repeat("a", maxSectionText)
	var many []string
	for i := range 100 {
		many = append(many, fmt.Sprintf(`"f%d":%q`, i, long[:maxFieldValue]))
	}
	for _, tt := range []struct {
		name, tool, input string
		cut               bool // the second section
		want              string
	}{
		{"command", "Bash", `{"command":"` + long + `","timeout":5}`, false, "timeout: 5"},
		{"unknown tool", "Paint", `{"color":"` + long + `","wet":true}`, false, "color: " + long[:maxFieldValue] + " …\nwet: true"},
		{"many fields", "Bash", `{"command":"` + long + `",` + strings.Join(many, ",") + `}`, true, ""},
	} {
		sections := approvalOf(t, tt.tool, tt.input).Sections
		if len(sections) != 2 {
			t.Errorf("%s: %d sections, want 2", tt.name, len(sections))
			continue
		}
		first, extra := sections[0], sections[1]
		if total := len(first.Text) + len(extra.Text); total != maxSectionText || !first.Cut {
			t.Errorf("%s: %d bytes, cut %v", tt.name, total, first.Cut)
		}
		if extra.Title != "Also set" || extra.Cut != tt.cut || tt.want != "" && extra.Text != tt.want {
			t.Errorf("%s: second section = %+v", tt.name, extra)
		}
	}
}

// The row of a finished call shows only its main content.
func TestFinishedCallHasNoOtherFields(t *testing.T) {
	sections, _ := detailOf(t, `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"ls","timeout":5},"result":{"outcome":"Success","preview":""}}}`, noFetch)
	if want := []protocol.Section{{Title: "Command", Format: "code", Text: "ls"}}; !slices.Equal(sections, want) {
		t.Errorf("sections = %+v", sections)
	}
}

func TestAlwaysText(t *testing.T) {
	for _, tt := range []struct{ always, want string }{
		{`{"Option":{"option_id":"2","label":"All commands","warning":"This skips each check."}}`, "All commands\nThis skips each check."},
		{`{"Option":{"option_id":"2","label":"All commands","warning":null}}`, "All commands"},
		{`{"Option":{"option_id":"2","warning":"This skips each check."}}`, "This skips each check."},
	} {
		if got := openRequestOf(t, `{"Approval":{"tool":"Bash","always":`+tt.always+`}}`).request("Agy").Always; got != tt.want {
			t.Errorf("%s: always = %q, want %q", tt.always, got, tt.want)
		}
	}
}

func TestRequestsThatRekkuCannotShow(t *testing.T) {
	for _, tt := range []struct{ req, title string }{
		{`{"Question":{"questions":[]}}`, "A question that Rekku cannot show"},
		{`{"Invented":{"a":1}}`, "A request that needs the Mac"},
	} {
		want := protocol.Request{Request: "1:p", Kind: "unsupported", Title: tt.title}
		if got := openRequestOf(t, tt.req).request("Claude"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: request = %+v, want %+v", tt.req, got, want)
		}
	}
}

func TestLongWaitingPrompts(t *testing.T) {
	fits := strings.Repeat("a", maxQueuedText)
	long := strings.Repeat("a", maxQueuedText-1) + "éb"
	l := liveState(t, `{"queued":[{"action":"q1","text":"`+fits+`"},{"action":"q2","text":"`+long+`"}],
		"outbox":[{"intent_id":"1","kind":"user","status":"Failed","text":"`+long+`","action":"o1"}]}`)
	cut := long[:maxQueuedText-1] + " …"
	for i, want := range []string{cut, fits, cut} {
		if got := l.chatState(testAgent, "Claude", false).Queued[i].Text; got != want {
			t.Errorf("prompt %d has %d bytes, want %d", i, len(got), len(want))
		}
	}
}

func TestHiddenSessions(t *testing.T) {
	for _, tt := range []struct {
		fields       string
		forPhoneOnly bool
	}{
		{`"harness":"Codex","status":{"Idle":{}}`, false},
		{`"harness":"Claude","status":{"Idle":{}},"role":{"SideChat":{"of":"01REKKVTEST000000000000002"}}`, false},
		{`"harness":"Claude","status":{"Idle":{}},"disposition":{"Archived":{"since_ms":1}}`, true},
	} {
		x := indexOf(t, sessionRow(tt.fields))
		if agents := x.agents(); len(agents) != 0 || x.has(testAgent) {
			t.Errorf("%s is shown: %+v", tt.fields, agents)
		}
		if got := x.hasOrArchived(testAgent); got != tt.forPhoneOnly {
			t.Errorf("%s: hasOrArchived = %v, want %v", tt.fields, got, tt.forPhoneOnly)
		}
	}
}

func TestOrdinarySessionRoles(t *testing.T) {
	for _, fields := range []string{
		`"harness":"Claude","status":{"Idle":{}}`,
		`"harness":"Claude","status":{"Idle":{}},"role":{"Ordinary":{}}`,
	} {
		x := indexOf(t, sessionRow(fields))
		if agents := x.agents(); len(agents) != 1 || !x.has(testAgent) || !x.hasOrArchived(testAgent) {
			t.Errorf("%s is not shown: %+v", fields, agents)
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

// chasmd cuts each text of an input and the prompt of a subagent.
func TestItemDetailCutByChasm(t *testing.T) {
	const limit = 64 << 10
	whole, cut := strings.Repeat("a", limit-4), strings.Repeat("a", limit)
	patch := `,"result":{"outcome":"Success","preview":"","patch":[{"old_start":1,"new_start":1,"lines":["-x","+y"]}]}`
	for _, tt := range []struct {
		name, body string
		want       bool
	}{
		{"whole command", `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"` + whole + `"}}}`, false},
		{"command", `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"` + cut + `"}}}`, true},
		{"command cut before a character", `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"` + cut[:limit-3] + `"}}}`, true},
		{"nested text", `{"ToolCall":{"tool":"MultiEdit","name":"MultiEdit","input":{"edits":[{"old_string":"a","new_string":"` + cut + `"}]}}}`, true},
		{"edit with a patch", `{"ToolCall":{"tool":"Edit","name":"Edit","input":{"old_string":"` + cut + `"}` + patch + `}}`, false},
		{"whole prompt", `{"Subagent":{"description":"d","prompt":"` + whole + `"}}`, false},
		{"prompt", `{"Subagent":{"description":"d","prompt":"` + cut + `"}}`, true},
	} {
		if _, got := detailOf(t, tt.body, noFetch); got != tt.want {
			t.Errorf("%s: cut = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNoticeText(t *testing.T) {
	title := func(id string) string { return map[string]string{"s1": "Fix the parser"}[id] }
	for _, tt := range []struct{ notice, text, detail string }{
		{`{"ProviderRetry":{"retry":{"reason":"overloaded"}}}`, "The provider did not answer; the agent tries again: overloaded", ""},
		{`{"ProviderRetry":{}}`, "The provider did not answer; the agent tries again", ""},
		{`"Compacting"`, "Compacting the context", ""},
		{`{"Compacted":{"pre_tokens":9}}`, "Context compacted", ""},
		{`{"CompactFailed":{"message":"too long"}}`, "Couldn't compact the context: too long", ""},
		{`{"ContextReset":{}}`, "Context cleared", ""},
		{`{"Interrupted":{}}`, "Interrupted", ""},
		{`{"Vcs":{"kind":"push","branch":"main"}}`, "Pushed main", ""},
		{`{"Vcs":{"kind":"checkout"}}`, "Switched branch", ""},
		{`{"Vcs":{"kind":"stash","branch":"main"}}`, "Changed the repository (stash) on main", ""},
		{`{"Published":{"provider":"github","identifier":"7","action":"created"}}`, "Opened PR #7", ""},
		{`{"Published":{"provider":"gitlab","identifier":"7","action":"merged"}}`, "Merged MR !7", ""},
		{`{"Note":{"text":"Heads up","detail":"more"}}`, "Heads up", "more"},
		{`{"Goal":{"objective":"Ship it","status":"Active"}}`, "Goal: Ship it · active", ""},
		{`{"Goal":{}}`, "Goal", ""},
		{`{"ModelChanged":{"model":"opus"}}`, "Model changed to opus", ""},
		{`{"RunEnded":{"outcome":{"Interrupted":{"reason":"HostRestart"}}}}`, "Run lost when the machine restarted", ""},
		{`{"Restarted":{}}`, "Agent restarted", ""},
		{`{"Error":{"message":"No credit"}}`, "No credit", ""},
		{`{"Error":{}}`, "The turn failed", ""},
		{`{"SignedOut":{}}`, "The agent is signed out. Sign in on the Mac.", ""},
		{`{"Forked":{"from":"s1"}}`, "Forked from “Fix the parser”", ""},
		{`{"SideChat":{"from":"s2"}}`, "Context from another session", ""},
		{`{"HandedOver":{"from":"s1","title":"Old title"}}`, "Handed over from “Old title”", ""},
		{`{"Imported":{}}`, "Earlier, outside Chasm", ""},
		{`{"Rewound":{}}`, "The chat went back to an earlier prompt", ""},
		{`{"Moved":{"from":"s1","to":"fix","path":"/w/fix"}}`, "Moved from s1 to fix", ""},
		{`{"Moved":{"from":"main","to":"fix","path":"/w/fix","changes":1}}`, "Moved from main to fix with 1 uncommitted change", ""},
		{`{"Moved":{"from":"main","to":"fix","path":"/w/fix","changes":3}}`, "Moved from main to fix with 3 uncommitted changes", ""},
		{`{"Note":{"detail":"more"}}`, "", "more"},
		{`{"Invented":{"text":"x"}}`, "", ""},
	} {
		text, detail, ok := noticeText(parse(t, tt.notice), title)
		if text != tt.text || detail != tt.detail || ok != (tt.text != "") {
			t.Errorf("%s: %q, %q, %v; want %q, %q", tt.notice, text, detail, ok, tt.text, tt.detail)
		}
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

func TestSessionRoles(t *testing.T) {
	const (
		ordinary = "01REKKVTEST000000000000011"
		sideChat = "01REKKVTEST000000000000012"
		autoRun  = "01REKKVTEST000000000000013"
		archived = "01REKKVTEST000000000000014"
		legacySC = "01REKKVTEST000000000000015"
	)
	x := indexOf(t,
		`{"Project":{"id":"p","name":"proj","root":"/p","common_git_dir":"/p/.git"}}`,
		`{"Worktree":{"project":"p","path":"/p","branch":"main","main":true}}`,
		`{"Session":{"id":"`+ordinary+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"Ordinary":{}},"status":{"Idle":{}}}}`,
		`{"Session":{"id":"`+sideChat+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"SideChat":{"of":"`+ordinary+`"}},"status":{"Idle":{}}}}`,
		`{"Session":{"id":"`+autoRun+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"AutomationRun":{}},"run_of":{"automation":"a1","run":"r1"},"status":{"Idle":{}}}}`,
		`{"Session":{"id":"`+archived+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"AutomationRun":{}},"disposition":{"Archived":{"since_ms":1}},"status":{"Idle":{}}}}`,
		`{"Session":{"id":"`+legacySC+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"side_chat_of":"`+ordinary+`","status":{"Idle":{}}}}`,
	)

	agents := x.agents()
	if len(agents) != 1 || agents[0].Agent != ordinary {
		t.Fatalf("agents = %+v, want only %s", agents, ordinary)
	}
	if !x.has(ordinary) || !x.has(autoRun) {
		t.Errorf("has(ordinary)=%v, has(autoRun)=%v, want true/true", x.has(ordinary), x.has(autoRun))
	}
	if x.has(sideChat) || x.has(archived) || x.has(legacySC) {
		t.Errorf("has(sideChat)=%v, has(archived)=%v, has(legacySC)=%v, want all false", x.has(sideChat), x.has(archived), x.has(legacySC))
	}
	if !x.hasOrArchived(archived) || x.hasOrArchived(sideChat) || x.hasOrArchived(legacySC) {
		t.Errorf("hasOrArchived(archived)=%v, sideChat=%v, legacySC=%v", x.hasOrArchived(archived), x.hasOrArchived(sideChat), x.hasOrArchived(legacySC))
	}
	if at, ok := x.repositoryOf(autoRun); !ok || at.Project != "p" || at.Path != "/p" {
		t.Errorf("repositoryOf(autoRun) = %+v, %v", at, ok)
	}

	// An automation run alone must not put its project in the ordinary project list.
	xOnlyAuto := indexOf(t,
		`{"Project":{"id":"p","name":"proj","root":"/p","common_git_dir":"/p/.git"}}`,
		`{"Worktree":{"project":"p","path":"/p","branch":"main","main":true}}`,
		`{"Session":{"id":"`+autoRun+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"AutomationRun":{}},"status":{"Idle":{}}}}`,
	)
	if got := xOnlyAuto.listProjects(); len(got) != 0 {
		t.Errorf("listProjects = %+v, want empty when only an automation run exists", got)
	}
}

func TestProfiles(t *testing.T) {
	daemonWith := func(profiles string) string {
		return `{"Daemon":{"phase":{"Ready":{}},"profiles":[` + profiles + `]}}`
	}
	work := `{"id":"work","label":"Work","color":"#3b82f6","default":true}`
	personal := `{"id":"personal","label":"Personal","color":"#10b981"}`
	projWork := `{"Project":{"id":"p1","name":"alpha","profile":"work","common_git_dir":"/a/.git"}}`
	projNone := `{"Project":{"id":"p2","name":"beta","common_git_dir":"/b/.git"}}`
	sessOwn := `{"Session":{"id":"s1","harness":"Claude","cwd":"/a","project":"p1","profile":"personal","status":{"Idle":{}}}}`
	sessFallback := `{"Session":{"id":"s2","harness":"Claude","cwd":"/a","project":"p1","status":{"Idle":{}}}}`
	sessUnknown := `{"Session":{"id":"s3","harness":"Claude","cwd":"/b","project":"p2","profile":"ghost","status":{"Idle":{}}}}`

	// With <= 1 profile, profile metadata is omitted.
	for _, profiles := range []string{"", work} {
		x := indexOf(t, daemonWith(profiles), projWork, sessOwn)
		x.workspace.apply(parse(t, `{"Snapshot":{"body":{"Workspace":{"sidebar_projects":["p1"]}}}}`))
		if got := x.listProjects()[0].Profile; got != nil {
			t.Errorf("profiles=%q: project profile = %+v, want nil", profiles, got)
		}
		if got := x.agents()[0].Profile; got != nil {
			t.Errorf("profiles=%q: agent profile = %+v, want nil", profiles, got)
		}
	}

	// With 2+ profiles, project gets its profile and agent prefers session profile over project profile.
	x := indexOf(t, daemonWith(work+","+personal), projWork, projNone, sessOwn, sessFallback, sessUnknown)
	x.workspace.apply(parse(t, `{"Snapshot":{"body":{"Workspace":{"sidebar_projects":["p1","p2"]}}}}`))
	projects := x.listProjects()
	wantWork := &protocol.Profile{Label: "Work", Color: "#3b82f6"}
	wantPersonal := &protocol.Profile{Label: "Personal", Color: "#10b981"}
	if !reflect.DeepEqual(projects[0].Profile, wantWork) || projects[1].Profile != nil {
		t.Errorf("projects = %+v", projects)
	}
	byID := map[string]protocol.Agent{}
	for _, a := range x.agents() {
		byID[a.Agent] = a
	}
	if !reflect.DeepEqual(byID["s1"].Profile, wantPersonal) {
		t.Errorf("s1 profile = %+v, want %+v", byID["s1"].Profile, wantPersonal)
	}
	if !reflect.DeepEqual(byID["s2"].Profile, wantWork) {
		t.Errorf("s2 profile = %+v, want %+v", byID["s2"].Profile, wantWork)
	}
	if byID["s3"].Profile != nil {
		t.Errorf("s3 profile = %+v, want nil", byID["s3"].Profile)
	}

	// Daemon Delta reports changed only when profiles (or usage) actually change.
	delta := func(profiles string) bool {
		return x.apply(parse(t, `{"Delta":{"ops":[{"Upsert":{"Daemon":{"phase":{"Ready":{}},"profiles":[`+profiles+`]}}}]}}`))
	}
	if delta(work + "," + personal) {
		t.Error("unchanged daemon profiles reported changed")
	}
	if !delta(work) {
		t.Error("changed daemon profiles did not report changed")
	}
	if delta(work) {
		t.Error("repeated single daemon profile reported changed")
	}
}

func TestOpenRequestPreview(t *testing.T) {
	longReq := strings.Repeat("å", 205)
	tests := []struct {
		name, fields, want string
	}{
		{
			"approval",
			`"harness":"Claude","status":{"Blocked":{}},"open_request":"  Run go test ./...\nsecond line","effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":5000}`,
			"Run go test ./... …",
		},
		{
			"question",
			`"harness":"Claude","status":{"Blocked":{}},"open_request":"Which target?","effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":5000}`,
			"Which target?",
		},
		{
			"other request",
			`"harness":"Claude","status":{"Blocked":{}},"open_request":"Enter passphrase","effective_attention":{"rank":"NeedsYou","reason":{"Secret":{}},"cause_ms":5000}`,
			"Enter passphrase",
		},
		{
			"capped at 200 runes",
			`"harness":"Claude","status":{"Blocked":{}},"open_request":"` + longReq + `","effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":5000}`,
			strings.Repeat("å", 200) + " …",
		},
		{
			"password at the 200-rune limit",
			`"harness":"Claude","status":{"Blocked":{}},"open_request":"` + strings.Repeat("a", 180) + ` postgres://admin:hunter2@db/x","effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":5000}`,
			strings.Repeat("a", 180) + " postgres://db/x",
		},
		{
			"non-request waiting reason ignores open_request",
			`"harness":"Claude","status":{"Idle":{}},"open_request":"Stale","effective_attention":{"rank":"NeedsYou","reason":{"TurnFailed":{"message":"boom"}},"cause_ms":5000}`,
			"",
		},
		{
			"working ignores open_request",
			`"harness":"Claude","status":{"Working":{}},"open_request":"Stale"`,
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := indexOf(t, sessionRow(tt.fields)).agents()[0]
			if a.OpenRequest != tt.want {
				t.Errorf("openRequest = %q, want %q", a.OpenRequest, tt.want)
			}
		})
	}
}

func TestUsageLimit(t *testing.T) {
	resetAt := int64(1800003600)
	altResetAt := int64(1800007200)
	tests := []struct {
		name, fields string
		status       protocol.AgentStatus
		reason       protocol.AgentReason
		want         *protocol.UsageLimit
	}{
		{
			"rate limited attention with reset time",
			`"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":{"RateLimited":{"resets_at_ms":1800003600000}},"cause_ms":5000}`,
			protocol.AgentWaiting, protocol.ReasonRateLimited,
			&protocol.UsageLimit{ResetsAt: &resetAt},
		},
		{
			"rate limited attention without reset time",
			`"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":{"RateLimited":{}},"cause_ms":5000}`,
			protocol.AgentWaiting, protocol.ReasonRateLimited,
			nil,
		},
		{
			"rate limited attention ignores non-positive reset time",
			`"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":{"RateLimited":{"resets_at_ms":-5000}},"cause_ms":5000}`,
			protocol.AgentWaiting, protocol.ReasonRateLimited,
			nil,
		},
		{
			"rate limited attention falls back to usage_limit and preserves continues",
			`"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":{"RateLimited":{}},"cause_ms":5000},"usage_limit":{"resets_at_ms":1800003600000,"continues":true}`,
			protocol.AgentWaiting, protocol.ReasonRateLimited,
			&protocol.UsageLimit{ResetsAt: &resetAt, Continues: true},
		},
		{
			"rate limited attention keeps its reset time and preserves usage_limit continues",
			`"harness":"Claude","status":{"Idle":{}},"effective_attention":{"rank":"NeedsYou","reason":{"RateLimited":{"resets_at_ms":1800007200000}},"cause_ms":5000},"usage_limit":{"resets_at_ms":1800003600000,"continues":true}`,
			protocol.AgentWaiting, protocol.ReasonRateLimited,
			&protocol.UsageLimit{ResetsAt: &altResetAt, Continues: true},
		},
		{
			"waited usage limit on idle session",
			`"harness":"Claude","status":{"Idle":{}},"usage_limit":{"resets_at_ms":1800003600000,"continues":true}`,
			protocol.AgentIdle, "",
			&protocol.UsageLimit{ResetsAt: &resetAt, Continues: true},
		},
		{
			"waited usage limit ignores non-positive reset time",
			`"harness":"Claude","status":{"Idle":{}},"usage_limit":{"resets_at_ms":0,"continues":true}`,
			protocol.AgentIdle, "",
			nil,
		},
		{
			"waited usage limit suppressed when snoozed",
			`"harness":"Claude","status":{"Idle":{}},"disposition":{"Snoozed":{"since_ms":1}},"usage_limit":{"resets_at_ms":1800003600000,"continues":true}`,
			protocol.AgentIdle, "",
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := indexOf(t, sessionRow(tt.fields)).agents()[0]
			if a.Status != tt.status || a.Reason != tt.reason || !reflect.DeepEqual(a.UsageLimit, tt.want) {
				t.Errorf("agent = %s/%s usageLimit=%+v, want %s/%s %+v", a.Status, a.Reason, a.UsageLimit, tt.status, tt.reason, tt.want)
			}
		})
	}
}

func TestToolImagesInChat(t *testing.T) {
	x := indexOf(t)
	body := `{"ToolCall":{"tool":"Mcp","name":"mcp__browser__screenshot","input":{},"result":{"outcome":"Success","preview":"ok","images":[` +
		`{"from":{"Kept":{}},"size":[800,600]},` +
		`{"from":{"File":{"path":"/tmp/no-size.png"}}},` +
		`{"from":{"Kept":{}},"size":[0,100]},` +
		`{"from":{"Kept":{}},"size":[320,240],"of":{"session":"orig-sess","item":"orig-item"}}` +
		`]}}}`
	v := newViewTestWith(t, x, timelineRow(1, "Complete", body))
	it := v.phone.items["i1"]
	if len(it.Images) != 2 {
		t.Fatalf("images = %+v, want 2", it.Images)
	}
	want0 := toolImageID(toolImageRef{Session: testAgent, Item: "i1", Index: 0})
	want1 := toolImageID(toolImageRef{Session: testAgent, Item: "i1", Index: 3})
	want := []protocol.Image{
		{Image: want0, Width: 800, Height: 600},
		{Image: want1, Width: 320, Height: 240},
	}
	if !reflect.DeepEqual(it.Images, want) {
		t.Errorf("images = %+v, want %+v", it.Images, want)
	}
	if ref, ok := x.toolImages.get(want0); !ok || ref != (toolImageRef{Session: testAgent, Item: "i1", Index: 0}) {
		t.Errorf("cached ref 0 = %+v, %v", ref, ok)
	}
	if ref, ok := x.toolImages.get(want1); !ok || ref != (toolImageRef{Session: testAgent, Item: "i1", Index: 3}) {
		t.Errorf("cached ref 1 = %+v, %v", ref, ok)
	}
}
