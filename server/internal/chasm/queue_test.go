package chasm

import (
	"slices"
	"strings"
	"testing"
)

const (
	// oneWaits is a queue with one prompt, which waits since 5000.
	oneWaits = `"queued":[{"action":"` + testPrompt + `","text":"later","mode":"Queue","queued_ms":5000}]`
	// holdsFirst is an open edit that holds that prompt.
	holdsFirst   = `"edit":{"id":"` + testAction + `","prompt":"` + testPrompt + `","draft":{"rev":1,"text":"later"},"holds":true}`
	blocked      = `"resume_blocked":"the transcript changed outside Chasm"`
	agentStopped = `"run":{"Ended":{"run":1,"outcome":{"Stopped":{}},"at_ms":9000}}`
	oneApproval  = `"open_requests":[{"id":{"run":1,"provider":"a"},"req":{"Approval":{"tool":"Bash"}}}]`
	onlyTheMac   = `"open_requests":[{"id":{"run":1,"provider":"a"},"req":{"Unsupported":{"kind":"x"}}}]`
	turnRuns     = `"turn":{"Running":{"turn":{"run":1,"n":2},"since_ms":4000}}`
)

func TestQueueNote(t *testing.T) {
	const setupRuns = `"session":"` + testAgent + `"`
	tests := []struct {
		name, harness, state, live, setup string
		note                              string
		stuck                             bool
	}{
		{name: "empty queue", state: turnRuns, live: `"queued":[]`},
		{name: "only the outbox", state: turnRuns, live: `"outbox":[{"intent_id":"1","kind":"user","status":"Pending","text":"p","action":"o1"}]`},
		{name: "no reason", state: `"turn":{"Idle":{}}`, live: oneWaits},
		{name: "turn", state: turnRuns, live: oneWaits, note: "runs after this turn"},
		{name: "approval of Claude", state: turnRuns + `,` + oneApproval, live: oneWaits, note: "runs after this turn"},
		{name: "approval of Antigravity", harness: "Agy", state: turnRuns + `,` + oneApproval, live: oneWaits, note: "waits for your answer"},
		{name: "request for the Mac", state: turnRuns + `,` + onlyTheMac, live: oneWaits, note: "waits for your answer on the Mac"},
		{name: "stranded", state: agentStopped + `,` + turnRuns + `,` + onlyTheMac, live: oneWaits, note: "not sent: the agent stopped", stuck: true},
		{name: "blocked", state: agentStopped, live: oneWaits + `,` + blocked, note: "not sent: the transcript changed outside Chasm", stuck: true},
		{name: "blocked without words", state: agentStopped, live: oneWaits + `,"resume_blocked":" "`, note: "not sent: the agent stopped", stuck: true},
		{name: "edit", state: agentStopped + `,` + turnRuns, live: oneWaits + `,` + blocked + `,` + holdsFirst, note: "waits for your edit"},
		{name: "edit that does not hold", state: turnRuns, live: oneWaits + `,` + strings.Replace(holdsFirst, "true", "false", 1), note: "runs after this turn"},
		{name: "edit of another prompt", state: turnRuns, live: oneWaits + `,` + strings.Replace(holdsFirst, testPrompt, testSetup, 1), note: "runs after this turn"},
		{
			name: "setup", state: agentStopped + `,` + turnRuns + `,` + onlyTheMac, live: oneWaits + `,` + blocked + `,` + holdsFirst,
			setup: op(testSetup, testSetup, running, setupRuns), note: "sends when the branch is ready",
		},
		{
			name: "setup that failed", state: turnRuns, live: oneWaits,
			setup: op(testSetup, testSetup, hookFailure, setupRuns), note: "held: setup failed", stuck: true,
		},
		{
			name: "setup of another agent", state: turnRuns, live: oneWaits,
			setup: op(testSetup, testSetup, hookFailure, `"session":"`+testPrompt+`"`), note: "runs after this turn",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			harness := tt.harness
			if harness == "" {
				harness = "Claude"
			}
			rows := []string{sessionRow(`"harness":"` + harness + `"`)}
			if tt.setup != "" {
				rows = append(rows, tt.setup)
			}
			gate := indexOf(t, rows...).queueGate(testAgent)
			st := liveState(t, `{"state":{`+tt.state+`},`+tt.live+`}`).chatState(testAgent, harness, false, gate)
			if st.QueueNote != tt.note || st.QueueStuck != tt.stuck {
				t.Errorf("note = %q, stuck %v; want %q, stuck %v", st.QueueNote, st.QueueStuck, tt.note, tt.stuck)
			}
		})
	}
}

// The agent dies, and Chasm cannot resume it for the next prompt.
func TestRecordedStrandedPrompts(t *testing.T) {
	e := play(t, "stranded")
	wantLines(t, "notes of the queue", e.notes(), []string{
		"",
		"runs after this turn",
		"not sent: the agent stopped (stuck)",
		"",
		"not sent: Chasm has no copy of Claude's transcript to check it against. If that can't be put right, start a new session (stuck)",
	})
	if want := []int{0, 1, 0, 2}; !slices.Equal(e.stuck, want) {
		t.Errorf("stuck prompts in the agent list = %v, want %v", e.stuck, want)
	}
}

func TestStrandedPrompts(t *testing.T) {
	ended := func(outcome string) string {
		return `"run":{"Ended":{"run":1,"outcome":` + outcome + `,"at_ms":9000}}`
	}
	tests := []struct {
		name, run, queued string
		starting, want    bool
	}{
		{"stopped", ended(`{"Stopped":{}}`), `{"queued_ms":5000},{"queued_ms":8999}`, false, true},
		{"exited", ended(`{"Exited":{"status":1}}`), `{"queued_ms":5000}`, false, true},
		{"starts again", ended(`{"Stopped":{}}`), `{"queued_ms":5000}`, true, false},
		{"one is newer than the end", ended(`{"Stopped":{}}`), `{"queued_ms":5000},{"queued_ms":9000}`, false, false},
		{"restarted", ended(`{"Restarted":{}}`), `{"queued_ms":5000}`, false, false},
		{"idle", ended(`{"IdleStopped":{}}`), `{"queued_ms":5000}`, false, false},
		{"rewound", ended(`{"Rewound":{"rewind":"x"}}`), `{"queued_ms":5000}`, false, false},
		{"runs", `"run":{"Running":{"run":1}}`, `{"queued_ms":5000}`, false, false},
		{"empty queue", ended(`{"Stopped":{}}`), ``, false, false},
	}
	for _, tt := range tests {
		l := liveState(t, `{"state":{`+tt.run+`},"queued":[`+tt.queued+`]}`)
		if got := l.stranded(tt.starting); got != tt.want {
			t.Errorf("%s: stranded = %v", tt.name, got)
		}
	}
}

func TestQueueNoteOfAWorktreeOperation(t *testing.T) {
	const (
		stays   = `"session":"` + testAgent + `"`
		leaves  = stays + `,"moves":{"from":{"project":"p","path":"/p"},"from_path":"/p","moved":false}`
		arrived = stays + `,"moves":{"from":{"project":"p","path":"/p"},"from_path":"/p","moved":true}`
		moves   = `,"kind":"Move"`
	)
	const waiting, interrupted, stopping = `{"Waiting":{}}`, `{"Interrupted":{}}`, `{"Stopping":{}}`
	tests := []struct {
		state, extra, note string
		stuck              bool
	}{
		{waiting, leaves + moves, "runs in fix-it after this turn", false},
		{waiting, leaves + moves + `,"branch":"","path":"/w/other"`, "runs in other after this turn", false},
		{hookFailure, leaves + moves, "held: the session didn't move", true},
		{hookFailure, leaves, "held: the worktree wasn't created", true},
		{hookFailure, stays + `,"placed":true`, "held: the branch didn't open", true},
		{hookFailure, arrived + moves, "held: setup failed", true},
		{interrupted, leaves, "held: the move was interrupted", true},
		{interrupted, arrived, "held: setup interrupted", true},
		{running, leaves + moves, "sends once the session has moved", false},
		{running, leaves, "sends when the branch is ready", false},
		{stopping, stays, "sends when the branch is ready", false},
		{`{"Invented":{}}`, stays, "sends when the branch is ready", false},
	}
	for _, tt := range tests {
		g := indexOf(t, op(testSetup, testSetup, tt.state, tt.extra)).queueGate(testAgent)
		if g.note != tt.note || g.stuck != tt.stuck {
			t.Errorf("%s with %s: note = %q, stuck %v; want %q, stuck %v", tt.state, tt.extra, g.note, g.stuck, tt.note, tt.stuck)
		}
	}
}

// What holds a queue is also in the index, whose rows change without a new
// live state.
func TestQueueNoteFollowsTheIndex(t *testing.T) {
	v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
	v.view.live(parse(t, `{"Snapshot":{"body":{"Live":{"live":{"state":{`+agentStopped+`},`+oneWaits+`}}}}}`))
	v.drain()
	want := func(what, note string, stuck bool, kinds ...string) {
		t.Helper()
		wantLines(t, "messages after "+what, v.drain(), kinds)
		if st := v.phone.state; st.QueueNote != note || st.QueueStuck != stuck {
			t.Errorf("after %s: note = %q, stuck %v; want %q, stuck %v", what, st.QueueNote, st.QueueStuck, note, stuck)
		}
	}
	row := func(op string) {
		t.Helper()
		v.view.index.apply(parse(t, `{"Delta":{"ops":[`+op+`]}}`))
		v.view.setRow(v.view.index.sessions[testAgent])
	}
	want("the live state", "not sent: the agent stopped", true)
	v.change(`,"status":{"Ended":{"outcome":{"Stopped":{}},"at_ms":9000,"starting":true}}`)
	want("the start of the agent", "", false, "chatState")
	row(upsertRow(op(testSetup, testSetup, running, `"session":"`+testAgent+`"`)))
	want("the start of a setup", "sends when the branch is ready", false, "chatState")
	row(upsertRow(op(testSetup, testSetup, running, `"session":"`+testAgent+`","step":0`)))
	want("the next step", "sends when the branch is ready", false)
	row(upsertRow(op(testSetup, testSetup, hookFailure, `"session":"`+testAgent+`"`)))
	want("the failure of the setup", "held: setup failed", true, "chatState")
	row(`{"Remove":{"WorktreeOp":{"id":"` + testSetup + `"}}}`)
	want("the end of the setup", "", false, "chatState")
}

func TestPromptsInTheAgentList(t *testing.T) {
	ended := func(outcome, extra string) string {
		return `"status":{"Ended":{"outcome":` + outcome + `,"at_ms":1` + extra + `}}`
	}
	const lost = `,"effective_attention":{"rank":"NeedsYou","reason":{"RunLost":{}},"cause_ms":5000}`
	tests := []struct {
		name, fields string
		want         int
	}{
		{"stopped", ended(`{"Stopped":{}}`, "") + `,"queued":2`, 2},
		{"nothing waits", ended(`{"Stopped":{}}`, ""), 0},
		{"starts", ended(`{"Stopped":{}}`, `,"starting":true`) + `,"queued":2`, 0},
		{"works", `"status":{"Working":{}},"queued":2`, 0},
		{"idle stop", ended(`{"IdleStopped":{}}`, "") + `,"queued":2`, 0},
		{"restart", ended(`{"Restarted":{}}`, "") + `,"queued":2`, 0},
		{"rewound", ended(`{"Rewound":{}}`, "") + `,"queued":2`, 0},
		{"idle stop, then the run was lost", ended(`{"IdleStopped":{}}`, "") + `,"queued":2` + lost, 2},
		{"odd count", ended(`{"Stopped":{}}`, "") + `,"queued":"two"`, 0},
	}
	for _, tt := range tests {
		a := indexOf(t, sessionRow(`"harness":"Claude",`+tt.fields)).agents()[0]
		if a.StuckPrompts != tt.want {
			t.Errorf("%s: stuck prompts = %d, want %d", tt.name, a.StuckPrompts, tt.want)
		}
	}
}

func TestDraftInTheAgentList(t *testing.T) {
	for preview, want := range map[string]string{
		`"fix the test"`:                     "fix the test",
		`" two\n\n lines\t here "`:           "two lines here",
		`"` + strings.Repeat("é", 121) + `"`: strings.Repeat("é", 120),
		`null`:                               "",
		`7`:                                  "",
	} {
		if got := indexOf(t, sessionRow(`"harness":"Claude","draft_preview":`+preview)).agents()[0].Draft; got != want {
			t.Errorf("%s: draft = %q, want %q", preview, got, want)
		}
	}
}
