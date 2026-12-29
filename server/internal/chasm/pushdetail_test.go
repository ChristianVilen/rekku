package chasm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"rekku/internal/protocol"
)

// playUntilWaiting replays a testdata file until the chat's agent is waiting
// with the given reason and returns the example at that point.
func playUntilWaiting(t *testing.T, name string, reason protocol.AgentReason) (*example, protocol.Agent) {
	t.Helper()
	c := New(Config{})
	c.proc = &process{queued: make(chan struct{}, 1)}
	c.subs[exampleIndex] = &subscription{apply: c.index.apply}
	c.subs[exampleWorkspace] = &subscription{apply: c.index.workspace.apply}
	c.subs[exampleJobs] = &subscription{apply: c.index.jobs.apply}
	e := &example{client: c, phone: newPhone(t)}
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
		for _, a := range c.agents {
			if a.Agent == e.chat.agent && a.Status == protocol.AgentWaiting && a.Reason == reason {
				return e, a
			}
		}
	}
	t.Fatalf("%s never reached waiting (%s)", name, reason)
	return nil, protocol.Agent{}
}

func TestPushDetailTurnFailed(t *testing.T) {
	e := play(t, "failed")
	a := e.agent(t)
	if a.Status != protocol.AgentWaiting || a.Reason != protocol.ReasonTurnFailed {
		t.Fatalf("agent status = %s/%s, want waiting/turnFailed", a.Status, a.Reason)
	}
	got := e.client.PushDetail(context.Background(), a)
	want := PushDetail{ErrorMessage: "API Error: 529 — Overloaded"}
	if got != want {
		t.Errorf("PushDetail(failed) = %+v, want %+v", got, want)
	}
}

func TestCleanErrorMessage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "anthropic overloaded json",
			in:   `API Error: 529 {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"},"request_id":"req_011CVfake"}`,
			want: "API Error: 529 — Overloaded",
		},
		{
			name: "json only without prefix",
			in:   `{"message":"Rate limit exceeded"}`,
			want: "Rate limit exceeded",
		},
		{
			name: "plain multiline error",
			in:   "\n  connection   reset by peer\nstack trace line 2",
			want: "connection reset by peer",
		},
		{
			name: "backticks around command",
			in:   "`echo no lock file; exit 3` failed (exit status: 3)",
			want: "echo no lock file; exit 3 failed (exit status: 3)",
		},
		{
			name: "empty",
			in:   "   \n  ",
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanErrorMessage(tc.in); got != tc.want {
				t.Errorf("cleanErrorMessage(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPushDetailSetupStopped(t *testing.T) {
	t.Run("from setup-failed recording", func(t *testing.T) {
		c := New(Config{})
		c.proc = &process{queued: make(chan struct{}, 1)}
		c.subs[exampleIndex] = &subscription{apply: c.index.apply}
		c.subs[exampleWorkspace] = &subscription{apply: c.index.workspace.apply}
		for line := range exampleLines(t, "setup-failed") {
			if strings.HasPrefix(line, "> ") {
				continue
			}
			c.handle([]byte(strings.TrimPrefix(line, "< ")))
			for _, a := range c.agents {
				if a.Status == protocol.AgentWaiting && a.Reason == protocol.ReasonSetupStopped {
					got := c.PushDetail(context.Background(), a)
					want := PushDetail{ErrorMessage: "echo no lock file; exit 3 failed (exit status: 3)"}
					if got != want {
						t.Errorf("PushDetail(setup-failed) = %+v, want %+v", got, want)
					}
					return
				}
			}
		}
		t.Fatal("setup-failed never reached waiting/setupStopped")
	})

	t.Run("falls back to stopped op failure when reason message is empty", func(t *testing.T) {
		c := New(Config{})
		c.index.sessions["a1"] = session{
			ID:        "a1",
			Attention: &attention{Reason: variant{name: "SetupStopped", body: json.RawMessage(`{}`)}},
		}
		c.index.ops["op1"] = worktreeOp{
			ID:      "op1",
			Kind:    variant{name: "Create"},
			Session: "a1",
			State:   variant{name: "Failed", body: json.RawMessage(`{"failure":{"stage":"Timeout"}}`)},
		}
		got := c.PushDetail(context.Background(), protocol.Agent{
			Agent:  "a1",
			Status: protocol.AgentWaiting,
			Reason: protocol.ReasonSetupStopped,
		})
		want := PushDetail{ErrorMessage: "The step took too long, so Chasm stopped it."}
		if got != want {
			t.Errorf("PushDetail(op fallback) = %+v, want %+v", got, want)
		}
	})
}

func TestPushDetailApprovalRecordings(t *testing.T) {
	t.Run("bash approval", func(t *testing.T) {
		e, a := playUntilWaiting(t, "approval", protocol.ReasonApproval)
		got := e.client.PushDetail(context.Background(), a)
		want := PushDetail{RequestDetail: "Bash: cargo test --workspace"}
		if got != want {
			t.Errorf("PushDetail(approval) = %+v, want %+v", got, want)
		}
	})

	t.Run("exit plan mode avoids raw json", func(t *testing.T) {
		e, a := playUntilWaiting(t, "plan", protocol.ReasonApproval)
		got := e.client.PushDetail(context.Background(), a)
		want := PushDetail{RequestDetail: "Plan: 1. Read the code"}
		if got != want {
			t.Errorf("PushDetail(plan) = %+v, want %+v", got, want)
		}
	})
}

func TestFormatApprovalDetail(t *testing.T) {
	makeReq := func(tool string, input string) openRequest {
		body, _ := json.Marshal(map[string]any{
			"tool":  tool,
			"input": json.RawMessage(input),
		})
		return openRequest{Req: variant{name: "Approval", body: body}}
	}

	tests := []struct {
		name  string
		tool  string
		input string
		want  string
	}{
		{"bash command", "Bash", `{"command":"go test ./...\necho done"}`, "Bash: go test ./... …"},
		{"bash empty", "Bash", `{}`, "Run a command"},
		{"edit file", "Edit", `{"file_path":"/repo/server/main.go"}`, "Edit main.go"},
		{"edit empty", "Edit", `{}`, "Edit a file"},
		{"write file", "Write", `{"file_path":"/repo/README.md"}`, "Write README.md"},
		{"read file", "Read", `{"file_path":"/repo/config.yaml"}`, "Read config.yaml"},
		{"web fetch", "WebFetch", `{"url":"https://example.com/docs"}`, "Fetch https://example.com/docs"},
		{"web search", "WebSearch", `{"query":"apple live activities budget"}`, "Search: apple live activities budget"},
		{"exit plan mode with heading", "ExitPlanMode", `{"plan":"# Refactor auth\n1. Split tokens"}`, "Plan: Refactor auth"},
		{"exit plan mode empty", "ExitPlanMode", `{"plan":"   "}`, "Approve the plan"},
		{"mcp with input", "mcp__claude_ai_github__get_issue", `{"url":"https://github.com/org/repo/issues/1"}`, "github · get_issue: https://github.com/org/repo/issues/1"},
		{"mcp without input", "mcp__github__list_prs", `{}`, "github · list_prs"},
		{"other tool", "CustomTool", `{"description":"Run migration"}`, "CustomTool: Run migration"},
		{"empty tool", "", `{}`, "Use a tool"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatApprovalDetail(makeReq(tc.tool, tc.input)); got != tc.want {
				t.Errorf("formatApprovalDetail(%s) = %q, want %q", tc.tool, got, tc.want)
			}
		})
	}
}

func TestPushDetailQuestion(t *testing.T) {
	t.Run("from question recording", func(t *testing.T) {
		e, a := playUntilWaiting(t, "question", protocol.ReasonQuestion)
		got := e.client.PushDetail(context.Background(), a)
		want := PushDetail{RequestDetail: "Which runner should the workflow use? (ubuntu-latest / self-hosted)"}
		if got != want {
			t.Errorf("PushDetail(question) = %+v, want %+v", got, want)
		}
	})

	t.Run("long options omitted cleanly", func(t *testing.T) {
		req := openRequest{
			Req: variant{
				name: "Question",
				body: json.RawMessage(`{"questions":[{"question":"Pick a deployment strategy?","options":[{"label":"Blue-green deployment with automated canary rollback"},{"label":"Rolling update across availability zones"}]}]}`),
			},
		}
		if got := formatQuestionDetail(req); got != "Pick a deployment strategy?" {
			t.Errorf("formatQuestionDetail(long options) = %q", got)
		}
	})

	t.Run("more than 4 options omitted cleanly", func(t *testing.T) {
		req := openRequest{
			Req: variant{
				name: "Question",
				body: json.RawMessage(`{"questions":[{"question":"Pick one?","options":[{"label":"A"},{"label":"B"},{"label":"C"},{"label":"D"},{"label":"E"}]}]}`),
			},
		}
		if got := formatQuestionDetail(req); got != "Pick one?" {
			t.Errorf("formatQuestionDetail(>4 options) = %q", got)
		}
	})
}

func TestPushDetailDoneReplyPreview(t *testing.T) {
	t.Run("from reply recording with open chat", func(t *testing.T) {
		e := play(t, "reply")
		a := e.agent(t)
		a.Status = protocol.AgentDone
		got := e.client.PushDetail(context.Background(), a)
		want := PushDetail{ReplyPreview: "Here is the plan, step by step. Each cfg[key]: value pair stays as it is."}
		if got != want {
			t.Errorf("PushDetail(reply) = %+v, want %+v", got, want)
		}
	})

	t.Run("markdown cleanup", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
			want string
		}{
			{"heading and bold", "\n\n## **Summary**\nDetails", "Summary"},
			{"code fence skipped", "```go\nfunc main() {}\n```", "func main() {}"},
			{"bullet and inline code", "- Updated `notifier.go` with __tests__", "Updated notifier.go with tests"},
			{"blockquote", "> Fixed the race condition\nMore text", "Fixed the race condition"},
			{"only fences and blanks", "```\n   \n```", ""},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := cleanMarkdownPreview(tc.in); got != tc.want {
					t.Errorf("cleanMarkdownPreview(%q) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})
}

func TestPushDetailOneShotSubscriptionsViaBridge(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.state(protocol.ChasmConnected)
	ct.eventually("the first agent list", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(ct.lists) > 0
	})

	t.Run("question via one-shot LiveTopic", func(t *testing.T) {
		got := ct.client.PushDetail(context.Background(), protocol.Agent{
			Agent:  testAgent,
			Status: protocol.AgentWaiting,
			Reason: protocol.ReasonQuestion,
		})
		want := PushDetail{RequestDetail: "Which? (A)"}
		if got != want {
			t.Errorf("PushDetail(question via bridge) = %+v, want %+v", got, want)
		}
	})

	t.Run("done reply via one-shot TimelineTopic", func(t *testing.T) {
		got := ct.client.PushDetail(context.Background(), protocol.Agent{
			Agent:  testAgent,
			Status: protocol.AgentDone,
		})
		want := PushDetail{ReplyPreview: "hello"}
		if got != want {
			t.Errorf("PushDetail(done via bridge) = %+v, want %+v", got, want)
		}
	})

	ct.eventually("two unsubscribes", func() bool { return ct.count(`"Unsubscribe"`) == 2 })
	ct.client.mu.Lock()
	remainingSubs := len(ct.client.subs)
	ct.client.mu.Unlock()
	// Only the 3 baseline subscriptions (Workspace, Index, Jobs) should remain.
	if remainingSubs != 3 {
		t.Errorf("remaining subscriptions = %d, want 3", remainingSubs)
	}
}
