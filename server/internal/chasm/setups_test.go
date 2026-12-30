package chasm

// The JSON in this file is written by hand from Chasm's Rust types, for cases
// that the fake agents do not make.

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

const (
	testSetup   = "01REKKVTEST000000000000201"
	testAttempt = "01REKKVTEST000000000000202"

	gitProject    = `{"Project":{"id":"p","name":"proj","root":"/Users/dev/proj","common_git_dir":"/Users/dev/proj/.git","last_harness":"Claude"}}`
	folderProject = `{"Project":{"id":"f","kind":"folder","name":"notes","root":"/Users/dev/notes"}}`

	hookFailure = `{"Failed":{"failure":{"stage":"Hook","message":"` + "`npm install`" + ` failed (exit status: 1)","exit_code":1,"output":"one\ntwo"}}}`
)

// op returns the row of a worktree operation. extra replaces the fields that
// it also has.
func op(id, attempt, state, extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return fmt.Sprintf(`{"WorktreeOp":{"id":%q,"kind":"Create","project":"p","path":"/w/fix-it","branch":"fix-it",`+
		`"steps":["Check out files","npm install"],"step":1,"state":%s,"attempt":%q,"started_ms":1800000005000%s}}`,
		id, state, attempt, extra)
}

const running = `{"Running":{}}`

func newWorktreeAgent(text string) protocol.NewAgent {
	return protocol.NewAgent{Action: testAction, Project: "p", Kind: protocol.KindClaude, Place: protocol.PlaceWorktree, Text: text}
}

func TestNewAgentPayloads(t *testing.T) {
	const create = `{"CreateWorktree":{"project":"p","name":"",`
	for _, tt := range []struct {
		name string
		msg  protocol.ClientMessage
		want string
	}{
		{"worktree", newWorktreeAgent("a <b>"), create + `"prompt":"a <b>","agent":true,"harness":"Claude"}}`},
		{
			"images alone", protocol.NewAgent{Action: testAction, Project: "p", Kind: "agy", Place: "worktree", Text: " \n", Images: []protocol.Image{testImage}},
			create + `"attachments":[` + testAttachment + `],"agent":true,"harness":"Agy"}}`,
		},
		{
			"model and effort", protocol.NewAgent{Action: testAction, Project: "p", Kind: "claude", Place: "worktree", Text: "x", Model: "opus", Effort: "high"},
			create + `"prompt":"x","agent":true,"harness":"Claude","model":"opus","effort":"high"}}`,
		},
		{"retry", protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testAttempt, Do: "retry"}, setupPayload("RetryWorktreeOp")},
		{"skip", protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testAttempt, Do: "skip"}, setupPayload("ContinueWorktreeOp")},
		{"stop", protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testAttempt, Do: "stop"}, setupPayload("StopWorktreeOp")},
		{"dismiss", protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testAttempt, Do: "dismiss"}, setupPayload("DismissWorktreeOp")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := ActionOf(tt.msg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if string(payload) != tt.want {
				t.Errorf("payload:\n%s\nwant:\n%s", payload, tt.want)
			}
		})
	}
}

func setupPayload(name string) string {
	return `{"` + name + `":{"op":"` + testSetup + `","attempt":"` + testAttempt + `"}}`
}

func TestBadNewAgents(t *testing.T) {
	change := func(f func(*protocol.NewAgent)) protocol.NewAgent {
		m := newWorktreeAgent("x")
		f(&m)
		return m
	}
	for name, msg := range map[string]protocol.ClientMessage{
		"action":         change(func(m *protocol.NewAgent) { m.Action = "x" }),
		"kind":           change(func(m *protocol.NewAgent) { m.Kind = "codex" }),
		"place":          change(func(m *protocol.NewAgent) { m.Place = "attic" }),
		"no prompt":      change(func(m *protocol.NewAgent) { m.Text = " \n" }),
		"image":          change(func(m *protocol.NewAgent) { m.Images = []protocol.Image{{Image: "../x"}} }),
		"main with text": change(func(m *protocol.NewAgent) { m.Place = protocol.PlaceMain }),
		"main with images": change(func(m *protocol.NewAgent) {
			m.Place, m.Text, m.Images = protocol.PlaceMain, "", []protocol.Image{testImage}
		}),
		"main with a model":   change(func(m *protocol.NewAgent) { m.Place, m.Text, m.Model = protocol.PlaceMain, "", "opus" }),
		"main with an effort": change(func(m *protocol.NewAgent) { m.Place, m.Text, m.Effort = protocol.PlaceMain, "", "high" }),
		"setup ID":            protocol.SetupChange{Action: testAction, Setup: "x", Attempt: testAttempt, Do: "retry"},
		"attempt ID":          protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: "", Do: "retry"},
		"change":              protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testAttempt, Do: "paint"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newPending(msg)
			wantCode(t, err, protocol.ErrorBadMessage)
		})
	}
}

func TestSetups(t *testing.T) {
	agent := func(fields string) string {
		return sessionRow(`"project":"p","worktree":{"project":"p","path":"/w/fix-it"},"status":{"New":{}},` + fields)
	}
	withAgent := `"session":"` + testAgent + `"`
	since := int64(1800000005)
	base := protocol.Setup{
		Setup: testSetup, Attempt: testAttempt, Project: "proj", Branch: "fix-it",
		State: protocol.SetupRunning, Step: "npm install", Since: &since,
	}
	with := func(change func(*protocol.Setup)) []protocol.Setup {
		s := base
		change(&s)
		return []protocol.Setup{s}
	}
	stopped := func(message, output string) []protocol.Setup {
		return with(func(s *protocol.Setup) { s.State, s.Message, s.Output = protocol.SetupStopped, message, output })
	}
	failed := func(failure string) string {
		return op(testSetup, testAttempt, `{"Failed":{"failure":{`+failure+`}}}`, "")
	}
	for _, tt := range []struct {
		name string
		rows []string
		want []protocol.Setup
	}{
		{"none", nil, []protocol.Setup{}},
		{"running, without its log", []string{op(testSetup, testAttempt, running, `"log":["a"],"progress":{"done":1,"total":2}`)}, []protocol.Setup{base}},
		{"stopping", []string{op(testSetup, testAttempt, `{"Stopping":{}}`, "")}, with(func(s *protocol.Setup) { s.State = protocol.SetupStopping })},
		{"unknown state", []string{op(testSetup, testAttempt, `{"Invented":{}}`, "")}, []protocol.Setup{base}},
		{
			"failed hook", []string{agent(`"harness":"Claude"`), op(testSetup, testAttempt, hookFailure, withAgent+`,"can_continue":true`)},
			with(func(s *protocol.Setup) {
				s.State, s.Agent, s.CanSkip = protocol.SetupStopped, testAgent, true
				s.Message, s.Output = "The command failed with the exit code 1.", "one\ntwo"
			}),
		},
		{"interrupted", []string{op(testSetup, testAttempt, `{"Interrupted":{}}`, `"log":["one","two"]`)}, stopped("Chasm stopped while the setup ran.", "one\ntwo")},
		{"stopped by the owner", []string{failed(`"stage":"Stopped","message":"x was stopped"`)}, stopped("The setup was stopped.", "")},
		{"timeout", []string{failed(`"stage":"Timeout","message":"x was stopped after 600s"`)}, stopped("The step took too long, so Chasm stopped it.", "")},
		{"other failure", []string{failed(`"stage":"Create","message":"cannot create /w: no space"`)}, stopped("Cannot create /w: no space.", "")},
		{"unreadable failure", []string{op(testSetup, testAttempt, `{"Failed":{}}`, "")}, stopped("The setup stopped.", "")},
		{"agent that is not in the index yet", []string{op(testSetup, testAttempt, running, withAgent)}, []protocol.Setup{base}},
		{"agent of another kind", []string{agent(`"harness":"Codex"`), op(testSetup, testAttempt, running, withAgent)}, []protocol.Setup{}},
		{"archived agent", []string{agent(`"harness":"Claude","disposition":{"Archived":{}}`), op(testSetup, testAttempt, running, withAgent)}, []protocol.Setup{}},
		{"other operations", []string{op(testSetup, testAttempt, running, `"kind":"Remove"`), op(testAction, testAction, running, `"kind":"Restore"`)}, []protocol.Setup{}},
		{"after the last step", []string{op(testSetup, testAttempt, running, `"step":2`)}, with(func(s *protocol.Setup) { s.Step = "" })},
		{"long step", []string{op(testSetup, testAttempt, running, `"step":0,"steps":["`+strings.Repeat("å", 201)+`"]`)}, with(func(s *protocol.Setup) { s.Step = strings.Repeat("å", 200) })},
		{"unreadable rows", []string{`{"WorktreeOp":{}}`, `{"WorktreeOp":7}`}, []protocol.Setup{}},
		{
			"the oldest first, also after a retry",
			[]string{op(testAttempt, testAttempt, running, ""), op(testSetup, testAttempt, running, `"started_ms":1900000000000`)},
			slices.Concat(
				with(func(s *protocol.Setup) { s.Since = new(int64(1900000000)) }),
				with(func(s *protocol.Setup) { s.Setup = testAttempt }),
			),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := indexOf(t, append([]string{gitProject}, tt.rows...)...).setups(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("setups = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestSentence(t *testing.T) {
	for in, want := range map[string]string{
		"": "", " no space left ": "No space left.", "élan": "Élan.", "Done.": "Done.", "why?": "Why?", "stop!": "Stop!",
		"git is missing …": "Git is missing …",
	} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLastLines(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"", ""},
		{"a\nb\n", "a\nb"},
		{"first\nab\ncd\n", "ab\ncd"},
		{"first\nabcd\nef", "abcd\nef"},
		{"0123456789", "3456789"},
		{"0ååååå", "ååå"},
	} {
		if got := lastLines(tt.text, 7); got != tt.want {
			t.Errorf("lastLines(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestProjects(t *testing.T) {
	x := indexOf(t,
		`{"Project":{"id":"a","name":"alpha","renamed":"Apple","common_git_dir":"/a/.git","last_harness":"Agy"}}`,
		`{"Project":{"id":"b","name":"bread","common_git_dir":"/b/.git","last_harness":"Codex"}}`,
		`{"Project":{"id":"quiet","name":"quiet","common_git_dir":"/q/.git"}}`,
		folderProject,
		chat("b1", "b", "/b", 1, ""),
		chat("a1", "a", "/a", 2, ""),
		chat("a2", "a", "/a", 3, ""),
		chat("gone", "removed", "/r", 4, ""),
		`{"Session":{"id":"x","harness":"Codex","cwd":"/q","project":"quiet","status":{"Idle":{}}}}`,
	)
	x.workspace.apply(parse(t, `{"Snapshot":{"body":{"Workspace":{"sidebar_projects":["f","removed","b","f"]}}}}`))
	want := []protocol.Project{
		{Project: "f", Name: "notes"},
		{Project: "b", Name: "bread", Worktrees: true},
		{Project: "a", Name: "Apple", Kind: protocol.KindAgy, Worktrees: true},
	}
	if got := x.listProjects(); !reflect.DeepEqual(got, want) {
		t.Errorf("projects = %+v\nwant %+v", got, want)
	}
}

func TestRejectionsOfANewAgent(t *testing.T) {
	for reason, want := range map[string]Error{
		`{"NotFound":{}}`: {Code: protocol.ErrorUnknownProject, Message: "This project does not exist any more."},
		`{"HarnessUnavailable":{"harness":"Agy","reason":"agy is not installed (agy: not found)"}}`: {
			Code: protocol.ErrorRejected, Message: "The Mac cannot start Antigravity: agy is not installed (agy: not found).", Raw: true,
		},
		`{"HarnessUnavailable":{}}`:                       {Code: protocol.ErrorRejected, Message: "The Mac cannot start this agent.", Raw: true},
		`{"ProfileRequired":{"path":"/Users/dev/notes"}}`: {Code: protocol.ErrorRejected, Message: "This project has no profile yet. Choose one in Chasm on the Mac."},
		`{"WorktreeFailed":{"stage":"Plan","message":"the project moved to another profile; try again"}}`: {
			Code: protocol.ErrorRejected, Message: "Chasm could not set up the worktree. The project moved to another profile; try again.", Raw: true,
		},
		`{"WorktreeFailed":{"stage":"Stopped","message":"naming the worktree was stopped"}}`: {
			Code: protocol.ErrorRejected, Message: "Chasm could not set up the worktree. The setup was stopped.", Raw: true,
		},
	} {
		p, err := newPending(newWorktreeAgent("x"))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.rejection(parse(t, reason)); *got != want {
			t.Errorf("%s gives %+v, want %+v", reason, *got, want)
		}
	}
}

func indexDelta(ops ...string) string {
	return `{"Topic":{"id":2,"msg":{"Delta":{"sub":0,"seq":1,"ops":[` + strings.Join(ops, ",") + `]}}}}`
}

func upsertRow(row string) string { return `{"Upsert":` + row + `}` }

func ackLine(action, result string) string {
	return `{"Ack":{"action_id":"` + action + `","result":` + result + `}}`
}

// startSetupTest runs a client whose Chasm has the two projects and the agent
// of the tests. An action with the text "never answered" gets its Ack only
// from the test.
func startSetupTest(t *testing.T, change func(*Client)) *clientTest {
	t.Helper()
	ct := newClientTest(t, func(c *Client) {
		c.answerTimeout = waitLimit
		if change != nil {
			change(c)
		}
	})
	ct.write("index", `{"rows":[`+gitProject+`,`+folderProject+`,`+sessionRow(`"harness":"Claude","status":{"Idle":{}}`)+`]}`)
	ct.start()
	ct.connected()
	ct.eventually("the first setups", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(ct.setups) > 0
	})
	return ct
}

// act runs an action, and returns its result after Chasm has it.
func (ct *clientTest) act(msg protocol.ClientMessage, action string) <-chan error {
	ct.t.Helper()
	before := ct.count(action)
	result := make(chan error, 1)
	go func() { result <- ct.client.Act(context.Background(), msg) }()
	ct.eventually("the action", func() bool { return ct.count(action) == before+1 })
	return result
}

func (ct *clientTest) startedBy() string {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	list := ct.lists[len(ct.lists)-1]
	return list[len(list)-1].StartedBy
}

func TestNewAgentIsOKWhenItsSetupStarts(t *testing.T) {
	ct := startSetupTest(t, nil)
	msg := newWorktreeAgent("never answered")
	result := ct.act(msg, "CreateWorktree")
	ct.client.mu.Lock()
	waiting := ct.client.acks[testAction]
	ct.client.mu.Unlock()
	ct.say(indexDelta(upsertRow(op(testAction, testAction, running, ""))))
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	// The end of the timer starts the bridge again, which would cut each open
	// chat.
	if waiting.expiry.Stop() {
		t.Error("the timer of the action still runs")
	}
	ct.client.mu.Lock()
	if len(ct.client.acks) != 0 {
		t.Error("the action still waits for its Ack")
	}
	ct.client.mu.Unlock()

	// The phone did not get the ok. Chasm would answer only at the end of
	// the setup.
	if err := ct.client.Act(context.Background(), msg); err != nil {
		t.Error(err)
	}
	ct.say(indexDelta(upsertRow(op(testAction, testAction, hookFailure, ""))),
		ackLine(testAction, `{"Rejected":{"reason":{"WorktreeFailed":{"stage":"Hook","message":"x"}}}}`))
	ct.eventually("the failure", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		last := ct.setups[len(ct.setups)-1]
		return len(last) == 1 && last[0].State == protocol.SetupStopped
	})
	if err := ct.client.Act(context.Background(), msg); err != nil {
		t.Errorf("the setup shows the failure, but the action gives %v", err)
	}
	// Another attempt does not change that this message started the setup.
	ct.say(indexDelta(upsertRow(op(testAction, testAttempt, running, ""))))
	ct.eventually("the second attempt", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		last := ct.setups[len(ct.setups)-1]
		return len(last) == 1 && last[0].Attempt == testAttempt
	})
	if err := ct.client.Act(context.Background(), msg); err != nil {
		t.Error(err)
	}
	if n := ct.count("CreateWorktree"); n != 1 {
		t.Errorf("Chasm got the action %d times", n)
	}
}

func TestNewAgentRetriesBeforeItsSetupStarts(t *testing.T) {
	ct := startSetupTest(t, func(c *Client) { c.answerTimeout = 50 * time.Millisecond })
	msg := newWorktreeAgent("never answered")
	wantCode(t, ct.client.Act(context.Background(), msg), protocol.ErrorChasmUnavailable)
	ct.say(indexDelta(upsertRow(op(testAction, testAction, running, ""))))
	ct.eventually("the retry", func() bool { return ct.client.Act(context.Background(), msg) == nil })
	if n := ct.count("CreateWorktree"); n != 1 {
		t.Errorf("the bridge got the action %d times", n)
	}
}

func TestNewAgentFromAFastAck(t *testing.T) {
	ct := startSetupTest(t, nil)
	result := ct.act(newWorktreeAgent("never answered"), "CreateWorktree")
	ct.say(ackLine(testAction, `{"Done":{"created":{"Worktree":{"path":"/w/fix-it","session":"`+testAgent+`"}}}}`))
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	ct.eventually("startedBy", func() bool { return ct.startedBy() == testAction })
}

func TestNewAgentRejectedWithoutASetup(t *testing.T) {
	ct := startSetupTest(t, nil)
	result := ct.act(newWorktreeAgent("never answered"), "CreateWorktree")
	ct.say(ackLine(testAction, `{"Rejected":{"reason":{"WorktreeFailed":{"stage":"Plan","message":"no base branch"}}}}`))
	wantCode(t, <-result, protocol.ErrorRejected)
}

func TestStartedByFromASetup(t *testing.T) {
	ct := startSetupTest(t, nil)
	withAgent := `"session":"` + testAgent + `"`
	// The owner started this one on the Mac.
	ct.say(indexDelta(upsertRow(op(testSetup, testSetup, running, withAgent))))
	ct.eventually("the setup", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(ct.setups[len(ct.setups)-1]) == 1
	})
	if by := ct.startedBy(); by != "" {
		t.Errorf("an agent of the Mac has startedBy %q", by)
	}

	result := ct.act(newWorktreeAgent("never answered"), "CreateWorktree")
	ct.say(indexDelta(upsertRow(op(testAction, testAction, running, ""))))
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	ct.say(indexDelta(upsertRow(op(testAction, testAction, running, withAgent))))
	ct.eventually("startedBy", func() bool { return ct.startedBy() == testAction })

	// The mark stays when the setup is done, and in a new snapshot.
	ct.say(indexDelta(`{"Remove":{"WorktreeOp":{"id":"`+testAction+`"}}}`),
		`{"Topic":{"id":2,"msg":{"Snapshot":{"body":{"Index":{"rows":[`+gitProject+`,`+sessionRow(`"harness":"Claude","title":"new","status":{"Idle":{}}`)+`]}}}}}}`)
	ct.eventually("the new list", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return ct.lists[len(ct.lists)-1][0].Title == "new"
	})
	if by := ct.startedBy(); by != testAction {
		t.Errorf("startedBy = %q", by)
	}
}

// After a restart of the server, the phone sends its action again, and the
// setup can have stopped in the meantime.
func TestStartedByOfASetupThatIsThereAlready(t *testing.T) {
	ct := startSetupTest(t, nil)
	ct.say(indexDelta(upsertRow(op(testAction, testAction, hookFailure, `"session":"`+testAgent+`"`))))
	ct.eventually("the retry", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(ct.setups[len(ct.setups)-1]) == 1
	})
	if err := ct.client.Act(context.Background(), newWorktreeAgent("x")); err != nil {
		t.Fatal(err)
	}
	if by := ct.startedBy(); by != testAction {
		t.Errorf("startedBy = %q", by)
	}
	if n := ct.count("CreateWorktree"); n != 0 {
		t.Errorf("Chasm got the action %d times", n)
	}
}

func TestNewAgentInTheMainCheckout(t *testing.T) {
	ct := startSetupTest(t, nil)
	msg := protocol.NewAgent{Action: testAction, Project: "f", Kind: protocol.KindAgy, Place: protocol.PlaceMain}
	if err := ct.client.Act(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	const payload = `{"NewSession":{"cwd":"/Users/dev/notes","harness":"Agy"}}`
	if n := ct.count(payload); n != 1 {
		t.Errorf("commands = %q", ct.lines("commands"))
	}
	// The fake bridge refuses the same ID with another payload.
	ct.say(indexDelta(upsertRow(strings.Replace(folderProject, "/dev/notes", "/dev/moved", 1)), upsertRow(sessionRow(`"harness":"Claude","title":"moved","status":{"Idle":{}}`))))
	ct.eventually("the new root", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return ct.lists[len(ct.lists)-1][0].Title == "moved"
	})
	if err := ct.client.Act(context.Background(), msg); err != nil {
		t.Errorf("retry: %v", err)
	}
	ct.say(ackLine(testAction, `{"Done":{"created":{"Session":{"session":"`+testAgent+`"}}}}`))
	ct.eventually("startedBy", func() bool { return ct.startedBy() == testAction })
}

func TestNewAgentWithoutItsProject(t *testing.T) {
	ct := startSetupTest(t, nil)
	act := func(project string, place protocol.AgentPlace, text string) error {
		return ct.client.Act(context.Background(), protocol.NewAgent{Action: testAction, Project: project, Kind: protocol.KindClaude, Place: place, Text: text})
	}
	wantCode(t, act("gone", protocol.PlaceWorktree, "x"), protocol.ErrorUnknownProject)
	wantCode(t, act("", protocol.PlaceMain, ""), protocol.ErrorUnknownProject)
	wantCode(t, act("f", protocol.PlaceWorktree, "x"), protocol.ErrorBadMessage)
	if n := ct.count(`"Act"`); n != 0 {
		t.Errorf("Chasm got %d actions", n)
	}
	ct.say(`{"Disconnected":{}}`)
	ct.state(protocol.ChasmConnecting)
	wantCode(t, act("p", protocol.PlaceWorktree, "x"), protocol.ErrorChasmUnavailable)
}

func TestSetupChanges(t *testing.T) {
	ct := startSetupTest(t, nil)
	change := protocol.SetupChange{Action: testAction, Setup: testSetup, Attempt: testSetup, Do: protocol.SetupStop}
	// The fake bridge answers this at once.
	if err := ct.client.Act(context.Background(), change); err != nil {
		t.Fatal(err)
	}

	ct.write("silent", "RetryWorktreeOp")
	change.Action, change.Do = testAttempt, protocol.SetupRetry
	result := ct.act(change, "RetryWorktreeOp")
	ct.say(indexDelta(upsertRow(op(testSetup, testAttempt, running, ""))))
	if err := <-result; err != nil {
		t.Error(err)
	}
}

func TestClientPublishesOnlyNewSetups(t *testing.T) {
	ct := startSetupTest(t, nil)
	counts := func() [3]int {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return [3]int{len(ct.lists), len(ct.projects), len(ct.setups)}
	}
	ct.eventually("the first lists", func() bool { return counts() == [3]int{1, 1, 1} })
	for i := range 5 {
		ct.say(indexDelta(upsertRow(op(testSetup, testSetup, running, fmt.Sprintf(`"log":["line %d"],"progress":{"done":%d,"total":9},"log_truncated":true`, i, i)))))
	}
	ct.say(indexDelta(upsertRow(op(testSetup, testSetup, running, `"branch":"last"`))))
	ct.eventually("the last change", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		last := ct.setups[len(ct.setups)-1]
		return len(last) == 1 && last[0].Branch == "last"
	})
	if got := counts(); got != [3]int{1, 1, 3} {
		t.Errorf("the phone got %v lists of agents, projects, and setups", got)
	}
}

// setupExample is what the phone sees while an example of cmd/chasm-examples
// plays that starts an agent with newAgent.
type setupExample struct {
	setups  []string
	agents  []string
	results []string
	output  string
}

func playSetup(t *testing.T, name string) setupExample {
	t.Helper()
	var e setupExample
	add := func(lines *[]string, line string) {
		if len(*lines) == 0 || (*lines)[len(*lines)-1] != line {
			*lines = append(*lines, line)
		}
	}
	started := ""
	c := New(Config{
		OnSetups: func(list []protocol.Setup) {
			for _, s := range list {
				if s.Setup != started {
					continue
				}
				if s.Project != "proj" || s.Since == nil || !strings.HasPrefix(s.Branch, "add-greeting") {
					t.Errorf("setup = %+v", s)
				}
				line := string(s.State) + " " + s.Step
				if s.State == protocol.SetupStopped {
					line = fmt.Sprintf("%s: %s skip %v", line, s.Message, s.CanSkip)
					e.output = s.Output
				}
				add(&e.setups, line)
				return
			}
			if len(e.setups) > 0 {
				add(&e.setups, "gone")
			}
		},
		OnAgents: func(list []protocol.Agent) {
			for _, a := range list {
				if a.StartedBy != "" && a.StartedBy == started {
					add(&e.agents, strings.TrimSpace(string(a.Status)+" "+string(a.Reason)))
				}
			}
		},
	})
	c.subs[exampleIndex] = &subscription{apply: c.index.apply}
	c.subs[exampleWorkspace] = &subscription{apply: c.index.workspace.apply}
	names := map[string]string{}
	for line := range exampleLines(t, name) {
		cmd, sent := strings.CutPrefix(line, "> ")
		if !sent {
			line = strings.TrimPrefix(line, "< ")
			var act struct {
				ActionID string `json:"action_id"`
				Result   variant
			}
			if ack := parse(t, line); ack.name == "Ack" {
				_ = decode(ack.body, &act)
				result := names[act.ActionID] + " " + act.Result.name
				e.results = append(e.results, result)
			}
			c.handle([]byte(line))
			continue
		}
		var act struct {
			ActionID string `json:"action_id"`
			Action   variant
		}
		if v := parse(t, cmd); v.name == "Act" {
			_ = decode(v.body, &act)
			names[act.ActionID] = act.Action.name
			if act.Action.name == "CreateWorktree" {
				started = act.ActionID
				c.index.phoneActions.put(started, struct{}{})
			}
		}
	}
	return e
}

func TestRecordedWorktree(t *testing.T) {
	e := playSetup(t, "worktree")
	wantLines(t, "results", e.results, []string{"CreateWorktree Done"})
	if last := e.agents[len(e.agents)-1]; last != "done" || slices.Contains(e.agents, "waiting setupStopped") {
		t.Errorf("agent = %q", e.agents)
	}
	if n := len(e.setups); n < 2 || e.setups[n-1] != "gone" || !slices.ContainsFunc(e.setups, func(s string) bool { return strings.HasPrefix(s, "running echo installing") }) {
		t.Errorf("setups = %q", e.setups)
	}
}

func TestRecordedFailedSetup(t *testing.T) {
	e := playSetup(t, "setup-failed")
	wantLines(t, "results", e.results, []string{"CreateWorktree Rejected", "RetryWorktreeOp Rejected", "ContinueWorktreeOp Done"})
	if !slices.Contains(e.agents, "waiting setupStopped") || e.agents[len(e.agents)-1] != "done" {
		t.Errorf("agent = %q", e.agents)
	}
	stops := 0
	for _, s := range e.setups {
		if strings.HasPrefix(s, "stopped echo ") && strings.HasSuffix(s, ": The command failed with the exit code 3. skip true") {
			stops++
		}
	}
	if stops != 2 || e.setups[len(e.setups)-1] != "gone" {
		t.Errorf("setups = %q", e.setups)
	}
	if !strings.HasSuffix(e.output, "no lock file") {
		t.Errorf("output = %q", e.output)
	}
}
