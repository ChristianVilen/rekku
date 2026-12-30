package push

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

func TestBuildPanelState(t *testing.T) {
	base := time.Unix(1_796_886_000, 0)
	at := func(secondsAgo int) int64 { return base.Unix() - int64(secondsAgo) }
	agent := func(id string, status protocol.AgentStatus, since int64) protocol.Agent {
		return protocol.Agent{Agent: id, Project: "rekku", Worktree: "wt-" + id[1:], Branch: "b-" + id[1:], Status: status, Since: &since}
	}
	row := func(id string, status protocol.AgentStatus, since int64) protocol.PanelRow {
		return protocol.PanelRow{Agent: id, Project: "rekku", Branch: "b-" + id[1:], Status: status, Since: since}
	}
	since := at(30)

	tests := []struct {
		name        string
		agents      []protocol.Agent
		automations []protocol.AutomationRun
		awakeUntil  int64
		want        protocol.PanelState
	}{
		{
			name: "no agents",
			want: protocol.PanelState{},
		},
		{
			name: "waiting first, then working, then done",
			agents: []protocol.Agent{
				agent("a1", "done", at(500)),
				agent("a2", "working", at(100)),
				agent("a3", "waiting", at(10)),
			},
			want: protocol.PanelState{
				Waiting: 1, Working: 1, Done: 1,
				Rows: []protocol.PanelRow{
					row("a3", "waiting", at(10)),
					row("a2", "working", at(100)),
					row("a1", "done", at(500)),
				},
			},
		},
		{
			name: "longest in a status first, at most 3 rows, the rest in more",
			agents: []protocol.Agent{
				agent("a1", "working", at(100)),
				agent("a2", "waiting", at(10)),
				agent("a3", "done", at(500)),
				agent("a4", "waiting", at(50)),
				agent("a5", "working", at(300)),
			},
			want: protocol.PanelState{
				Waiting: 2, Working: 2, Done: 1,
				Rows: []protocol.PanelRow{
					row("a4", "waiting", at(50)),
					row("a2", "waiting", at(10)),
					row("a5", "working", at(300)),
				},
				More: 2,
			},
		},
		{
			name: "unknown since comes after known since in the same status",
			agents: []protocol.Agent{
				{Agent: "a1", Project: "rekku", Branch: "b-1", Status: "working"},
				agent("a2", "working", at(5)),
			},
			want: protocol.PanelState{
				Working: 2,
				Rows: []protocol.PanelRow{
					row("a2", "working", at(5)),
					row("a1", "working", 0),
				},
			},
		},
		{
			name: "worktree when no branch, and no title or open request",
			agents: []protocol.Agent{
				{
					Agent: "a7", Project: "orchard", Worktree: "fix-export",
					Status: "waiting", Reason: protocol.ReasonApproval,
					Title: "Client secret plan", OpenRequest: "Bash: cat ~/.ssh/id_rsa",
					Added: 42, Deleted: 7,
					Subagents: []protocol.Subagent{{Title: "helper"}},
					Since:     &since,
				},
			},
			want: protocol.PanelState{
				Waiting: 1,
				Rows: []protocol.PanelRow{
					{
						Agent: "a7", Project: "orchard", Branch: "fix-export",
						Status: "waiting", Reason: protocol.ReasonApproval, Since: since,
					},
				},
			},
		},
		{
			name: "working row carries diff counts and subagents, done row does not",
			agents: []protocol.Agent{
				{
					Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking,
					Reason: protocol.ReasonApproval, Added: 120, Deleted: 18,
					Subagents: []protocol.Subagent{{Title: "s1"}, {Title: "s2"}},
					Since:     &since,
				},
				{
					Agent: "a2", Project: "rekku", Branch: "fix", Status: protocol.AgentDone,
					Added: 50, Deleted: 10,
					Subagents: []protocol.Subagent{{Title: "s3"}},
					Since:     &since,
				},
			},
			awakeUntil: base.Unix() + 3600,
			want: protocol.PanelState{
				Working: 1, Done: 1,
				AwakeUntil: base.Unix() + 3600,
				Rows: []protocol.PanelRow{
					{
						Agent: "a1", Project: "rekku", Branch: "feat", Status: protocol.AgentWorking,
						Since: since, Added: 120, Deleted: 18, Subagents: 2,
					},
					{
						Agent: "a2", Project: "rekku", Branch: "fix", Status: protocol.AgentDone,
						Since: since,
					},
				},
			},
		},
		{
			name: "other statuses are left out",
			agents: []protocol.Agent{
				agent("a1", "idle", at(5)),
				agent("a2", "", at(5)),
				agent("a3", "done", at(5)),
			},
			want: protocol.PanelState{
				Done: 1,
				Rows: []protocol.PanelRow{row("a3", "done", at(5))},
			},
		},
		{
			name: "asking and failed automations appear as waiting without leaking name",
			agents: []protocol.Agent{
				agent("a1", "working", at(100)),
			},
			automations: []protocol.AutomationRun{
				{
					Automation: "auto-1", Run: "run-1", Name: "Secret nightly check",
					Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Allow push",
					At:   new(at(40)),
					Chat: &protocol.Agent{Agent: "chat-1", Branch: "auto/nightly", Reason: protocol.ReasonApproval, Title: "Private title"},
				},
				{
					Automation: "auto-2", Run: "run-2", Name: "Private dep audit",
					Project: "orchard", Kind: protocol.AutomationFailed, Summary: "Failed",
					At: new(at(20)),
				},
				{
					Automation: "auto-6", Run: "run-6", Name: "Seen failure",
					Project: "orchard", Kind: protocol.AutomationFailed, Summary: "Old failure",
					At: new(at(60)), Seen: true,
				},
				{Automation: "auto-3", Run: "run-3", Name: "Changes", Project: "rekku", Kind: protocol.AutomationChanges, At: new(at(50))},
				{Automation: "auto-4", Run: "run-4", Name: "Finding", Project: "rekku", Kind: protocol.AutomationFinding, At: new(at(50))},
				{Automation: "auto-5", Run: "run-5", Name: "Working", Project: "rekku", Kind: protocol.AutomationWorking, At: new(at(50))},
			},
			want: protocol.PanelState{
				Waiting: 2, Working: 1,
				Rows: []protocol.PanelRow{
					{
						Agent: "chat-1", Project: "rekku", Branch: "auto/nightly",
						Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
						Automation: true, Since: at(40),
					},
					{
						Agent: "", Project: "orchard", Branch: "Automation",
						Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed,
						Automation: true, Since: at(20),
					},
					row("a1", "working", at(100)),
				},
			},
		},
		{
			name: "seen failed automation alone does not make panel active",
			automations: []protocol.AutomationRun{
				{
					Automation: "auto-1", Run: "run-1", Name: "Dep audit",
					Project: "orchard", Kind: protocol.AutomationFailed, Summary: "Failed",
					At: new(at(20)), Seen: true,
				},
			},
			want: protocol.PanelState{Rows: []protocol.PanelRow{}},
		},
		{
			name: "approval row carries request ID and capped summary; non-approval waiting does not",
			agents: []protocol.Agent{
				{
					Agent: "a1", Project: "rekku", Branch: "fix-tests", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
					OpenRequest: "  " + strings.Repeat("x", 100) + "  ",
					Since:       new(at(60)),
				},
				{
					Agent: "a2", Project: "rekku", Branch: "q", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonQuestion, OpenRequestID: "1:req-2",
					OpenRequest: "Which target?",
					Since:       new(at(40)),
				},
				{
					Agent: "a3", Project: "rekku", Branch: "fail", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonTurnFailed, OpenRequestID: "1:req-3",
					OpenRequest: "API error",
					Since:       new(at(20)),
				},
			},
			want: protocol.PanelState{
				Waiting: 3,
				Rows: []protocol.PanelRow{
					{
						Agent: "a1", Project: "rekku", Branch: "fix-tests", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Since: at(60),
						Request: "1:req-1", RequestSummary: strings.Repeat("x", 79) + "…",
					},
					{Agent: "a2", Project: "rekku", Branch: "q", Status: protocol.AgentWaiting, Reason: protocol.ReasonQuestion, Since: at(40)},
					{Agent: "a3", Project: "rekku", Branch: "fail", Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed, Since: at(20)},
				},
			},
		},
		{
			name: "asking automation with approval chat carries request ID and capped summary",
			automations: []protocol.AutomationRun{
				{
					Automation: "auto-1", Run: "run-1", Name: "Nightly",
					Project: "rekku", Kind: protocol.AutomationAsks, Summary: "Run cargo test",
					At: new(at(30)),
					Chat: &protocol.Agent{
						Agent: "chat-1", Branch: "auto/nightly",
						Reason: protocol.ReasonApproval, OpenRequestID: "2:req-9",
						OpenRequest: "  " + strings.Repeat("y", 90) + "  ",
					},
				},
			},
			want: protocol.PanelState{
				Waiting: 1,
				Rows: []protocol.PanelRow{
					{
						Agent: "chat-1", Project: "rekku", Branch: "auto/nightly", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Automation: true, Since: at(30),
						Request: "2:req-9", RequestSummary: strings.Repeat("y", 79) + "…",
					},
				},
			},
		},
		{
			name: "requestSummary only on first waiting row with a request and scrubbed",
			agents: []protocol.Agent{
				{
					Agent: "a1", Project: "rekku", Branch: "b1", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonQuestion, Since: new(at(80)),
				},
				{
					Agent: "a2", Project: "rekku", Branch: "b2", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1",
					OpenRequest: "approve Fetch https://u:p@host.test/p?token=secret",
					Since:       new(at(60)),
				},
				{
					Agent: "a3", Project: "rekku", Branch: "b3", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonApproval, OpenRequestID: "1:req-2",
					OpenRequest: "approve Bash: echo second",
					Since:       new(at(40)),
				},
			},
			want: protocol.PanelState{
				Waiting: 3,
				Rows: []protocol.PanelRow{
					{
						Agent: "a1", Project: "rekku", Branch: "b1", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonQuestion, Since: at(80),
					},
					{
						Agent: "a2", Project: "rekku", Branch: "b2", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Since: at(60),
						Request: "1:req-1", RequestSummary: "Fetch https://host.test/p",
					},
					{
						Agent: "a3", Project: "rekku", Branch: "b3", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Since: at(40),
						Request: "1:req-2",
					},
				},
			},
		},
		{
			name: "deduplicates automation run whose chat agent appears in agents",
			agents: []protocol.Agent{
				{
					Agent: "chat-1", Project: "rekku", Branch: "auto/nightly", Status: protocol.AgentWorking,
					Since: new(at(50)),
				},
				{
					Agent: "chat-2", Project: "rekku", Branch: "auto/audit", Status: protocol.AgentWaiting,
					Reason: protocol.ReasonApproval, OpenRequestID: "1:req-2", OpenRequest: "Bash: ls",
					Since: new(at(40)),
				},
			},
			automations: []protocol.AutomationRun{
				{
					Automation: "auto-1", Run: "run-1", Name: "Nightly",
					Project: "rekku", Kind: protocol.AutomationAsks, At: new(at(30)),
					Chat: &protocol.Agent{
						Agent: "chat-1", Branch: "auto/nightly",
						Reason: protocol.ReasonApproval, OpenRequestID: "1:req-1", OpenRequest: "Bash: pwd",
					},
				},
				{
					Automation: "auto-2", Run: "run-2", Name: "Audit",
					Project: "rekku", Kind: protocol.AutomationAsks, At: new(at(20)),
					Chat: &protocol.Agent{
						Agent: "chat-2", Branch: "auto/audit",
						Reason: protocol.ReasonApproval,
					},
				},
			},
			want: protocol.PanelState{
				Waiting: 2,
				Rows: []protocol.PanelRow{
					{
						Agent: "chat-2", Project: "rekku", Branch: "auto/audit", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Since: at(40),
						Request: "1:req-2", RequestSummary: "Bash: ls",
					},
					{
						Agent: "chat-1", Project: "rekku", Branch: "auto/nightly", Status: protocol.AgentWaiting,
						Reason: protocol.ReasonApproval, Automation: true, Since: at(30),
						Request: "1:req-1",
					},
				},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildPanelState(tc.agents, tc.automations, tc.awakeUntil)
			if got.Waiting != tc.want.Waiting || got.Working != tc.want.Working || got.Done != tc.want.Done ||
				got.More != tc.want.More || got.AwakeUntil != tc.want.AwakeUntil {
				t.Errorf("state header = %d waiting, %d working, %d done, %d more, awakeUntil=%d; want %d, %d, %d, %d, awakeUntil=%d",
					got.Waiting, got.Working, got.Done, got.More, got.AwakeUntil,
					tc.want.Waiting, tc.want.Working, tc.want.Done, tc.want.More, tc.want.AwakeUntil)
			}
			if !slices.Equal(got.Rows, tc.want.Rows) {
				t.Errorf("rows =\n%+v\nwant\n%+v", got.Rows, tc.want.Rows)
			}
		})
	}
}

func TestPanelStartAlert(t *testing.T) {
	tests := []struct {
		name string
		st   protocol.PanelState
		want apnsAlert
	}{
		{
			name: "single working agent",
			st: protocol.PanelState{
				Working: 1,
				Rows:    []protocol.PanelRow{{Project: "rekku", Branch: "feat", Status: protocol.AgentWorking}},
			},
			want: apnsAlert{Title: "rekku · feat", Body: "Working"},
		},
		{
			name: "single done agent",
			st: protocol.PanelState{
				Done: 1,
				Rows: []protocol.PanelRow{{Project: "rekku", Branch: "main", Status: protocol.AgentDone}},
			},
			want: apnsAlert{Title: "rekku · main", Body: "Done"},
		},
		{
			name: "single waiting agent approval",
			st: protocol.PanelState{
				Waiting: 1,
				Rows:    []protocol.PanelRow{{Project: "rekku", Branch: "feat", Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval}},
			},
			want: apnsAlert{Title: "rekku · feat", Body: "Needs your approval"},
		},
		{
			name: "single waiting automation without reason",
			st: protocol.PanelState{
				Waiting: 1,
				Rows:    []protocol.PanelRow{{Project: "rekku", Branch: "Automation", Status: protocol.AgentWaiting, Automation: true}},
			},
			want: apnsAlert{Title: "rekku · Automation", Body: "Automation needs you"},
		},
		{
			name: "single waiting automation failed",
			st: protocol.PanelState{
				Waiting: 1,
				Rows:    []protocol.PanelRow{{Project: "rekku", Branch: "Automation", Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed, Automation: true}},
			},
			want: apnsAlert{Title: "rekku · Automation", Body: "The last turn failed"},
		},
		{
			name: "multiple agents falls back to summary",
			st: protocol.PanelState{
				Waiting: 1, Working: 2,
				Rows: []protocol.PanelRow{
					{Project: "rekku", Branch: "a", Status: protocol.AgentWaiting},
					{Project: "rekku", Branch: "b", Status: protocol.AgentWorking},
				},
			},
			want: apnsAlert{Title: "Rekku", Body: "1 needs you · 2 working"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := panelStartAlert(tc.st); got != tc.want {
				t.Errorf("panelStartAlert = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestClientStartPanelPayload(t *testing.T) {
	var body []byte
	client := newTestAPNsClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})
	st := protocol.PanelState{
		Waiting: 1,
		Rows: []protocol.PanelRow{{
			Agent: "a1", Project: "rekku", Branch: "main",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			Request: "1:r1", RequestSummary: "Bash: go test",
		}},
	}
	if err := client.StartPanel(context.Background(), "tok", false, "ch-1", st, time.Unix(1_796_886_000, 0)); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		APS struct {
			Alert        apnsAlert           `json:"alert"`
			ContentState protocol.PanelState `json:"content-state"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.APS.Alert != (apnsAlert{Title: "rekku · main", Body: "Needs your approval"}) {
		t.Errorf("alert = %+v", decoded.APS.Alert)
	}
	if decoded.APS.ContentState.Rows[0].RequestSummary != "Bash: go test" {
		t.Errorf("content-state = %+v", decoded.APS.ContentState)
	}
}

func TestFitPanelPayload(t *testing.T) {
	t.Run("shrinks RequestSummary, Branch, then Project without mutating caller", func(t *testing.T) {
		hugeProject := strings.Repeat("p", 4500)
		hugeBranch := strings.Repeat("b", 1000)
		hugeReq := strings.Repeat("r", 1000)
		rows := []protocol.PanelRow{{
			Agent: "a1", Project: hugeProject, Branch: hugeBranch,
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			Request: "1:r1", RequestSummary: hugeReq,
		}}
		body, err := fitPanelPayload(liveActivityPayload{
			APS: liveActivityAPS{
				Timestamp:    1_796_886_000,
				Event:        "update",
				ContentState: protocol.PanelState{Waiting: 1, Rows: rows},
			},
		})
		if err != nil {
			t.Fatalf("fitPanelPayload: %v", err)
		}
		if len(body) > maxAPNsPayloadBytes {
			t.Fatalf("len(body) = %d, want <= %d", len(body), maxAPNsPayloadBytes)
		}
		var decoded liveActivityPayload
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		got := decoded.APS.ContentState.Rows[0]
		if got.RequestSummary != "" {
			t.Errorf("RequestSummary = %q, want empty", got.RequestSummary)
		}
		if len(got.Branch) >= len(hugeBranch) {
			t.Errorf("Branch len = %d, want shrunk from %d", len(got.Branch), len(hugeBranch))
		}
		if len(got.Project) >= len(hugeProject) {
			t.Errorf("Project len = %d, want shrunk from %d", len(got.Project), len(hugeProject))
		}
		if rows[0].RequestSummary != hugeReq || rows[0].Branch != hugeBranch || rows[0].Project != hugeProject {
			t.Error("caller Rows slice was mutated")
		}
	})

	t.Run("shrinks StartPanel alert without mutating caller Alert pointer", func(t *testing.T) {
		origTitle := strings.Repeat("t", 1500)
		origSub := strings.Repeat("s", 1500)
		origBody := strings.Repeat("b", 2000)
		alert := apnsAlert{Title: origTitle, Subtitle: origSub, Body: origBody}
		body, err := fitPanelPayload(liveActivityPayload{
			APS: liveActivityAPS{
				Timestamp: 1_796_886_000,
				Event:     "start",
				Alert:     &alert,
			},
		})
		if err != nil {
			t.Fatalf("fitPanelPayload: %v", err)
		}
		if len(body) > maxAPNsPayloadBytes {
			t.Fatalf("len(body) = %d, want <= %d", len(body), maxAPNsPayloadBytes)
		}
		var decoded liveActivityPayload
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if decoded.APS.Alert == nil || len(decoded.APS.Alert.Body) >= len(origBody) {
			t.Errorf("alert body not shrunk: %+v", decoded.APS.Alert)
		}
		if alert.Title != origTitle || alert.Subtitle != origSub || alert.Body != origBody {
			t.Error("caller Alert struct was mutated")
		}
	})

	t.Run("unshrinkable panel payload returns permanent error", func(t *testing.T) {
		_, err := fitPanelPayload(liveActivityPayload{
			APS: liveActivityAPS{
				Timestamp: 1_796_886_000,
				Event:     "update",
				ContentState: protocol.PanelState{
					Waiting: 1,
					Rows: []protocol.PanelRow{{
						Agent:  strings.Repeat("a", maxAPNsPayloadBytes+1),
						Status: protocol.AgentWaiting,
					}},
				},
			},
		})
		if err == nil {
			t.Fatal("expected error for oversized panel payload")
		}
		if isTemporary(err) || !errors.Is(err, errPermanent) {
			t.Errorf("err = %v, want permanent (!isTemporary)", err)
		}
	})
}

func TestMergePanelRowAndPanelApproval(t *testing.T) {
	t.Run("empty Request on waiting existing prefers auto and inherits Branch and Since", func(t *testing.T) {
		existing := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, Since: 100,
		}
		auto := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "Automation",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			Automation: true, Request: "1:req-1", RequestSummary: "Bash: ls",
		}
		got := mergePanelRow(existing, auto)
		want := auto
		want.Branch = "feat"
		want.Since = 100
		if got != want {
			t.Errorf("mergePanelRow = %+v, want %+v", got, want)
		}
	})

	t.Run("empty Reason on waiting existing inherits auto.Reason", func(t *testing.T) {
		existing := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWaiting, Since: 100,
		}
		auto := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "Automation",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed, Automation: true,
		}
		got := mergePanelRow(existing, auto)
		want := existing
		want.Reason = protocol.ReasonTurnFailed
		if got != want {
			t.Errorf("mergePanelRow = %+v, want %+v", got, want)
		}
	})

	t.Run("non-waiting existing replaced by auto inherits Branch and Since for defaults", func(t *testing.T) {
		existing := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "feat",
			Status: protocol.AgentWorking, Since: 200,
		}
		auto := protocol.PanelRow{
			Agent: "chat-1", Project: "rekku", Branch: "Automation",
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, Automation: true,
		}
		got := mergePanelRow(existing, auto)
		want := auto
		want.Branch = "feat"
		want.Since = 200
		if got != want {
			t.Errorf("mergePanelRow = %+v, want %+v", got, want)
		}
	})

	t.Run("panelApproval ignores empty Agent", func(t *testing.T) {
		req, summary := panelApproval(protocol.Agent{
			Reason:        protocol.ReasonApproval,
			OpenRequestID: "1:req-1",
			OpenRequest:   "Bash: ls",
		})
		if req != "" || summary != "" {
			t.Errorf("panelApproval = (%q, %q), want empty", req, summary)
		}
	})
}

func TestWaitingNeedsAttention(t *testing.T) {
	w1 := protocol.PanelRow{
		Agent: "a1", Project: "rekku", Branch: "b1",
		Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, Since: 100,
		Request: "1:r1", RequestSummary: "Bash: ls",
	}
	w2 := protocol.PanelRow{
		Agent: "a2", Project: "rekku", Branch: "b2",
		Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval, Since: 200,
		Request: "2:r2",
	}
	w3 := protocol.PanelRow{
		Agent: "a3", Project: "rekku", Branch: "b3",
		Status: protocol.AgentWaiting, Reason: protocol.ReasonQuestion, Since: 300,
	}
	working := protocol.PanelRow{
		Agent: "a4", Project: "rekku", Branch: "b4",
		Status: protocol.AgentWorking, Since: 400, Added: 10,
	}

	w1ReqChanged := w1
	w1ReqChanged.Request = "1:r2"
	w1SummaryChanged := w1
	w1SummaryChanged.RequestSummary = "Bash: pwd"
	w1ReasonChanged := w1
	w1ReasonChanged.Reason = protocol.ReasonQuestion
	w1AutoChanged := w1
	w1AutoChanged.Automation = true
	w1ProgressChanged := w1
	w1ProgressChanged.Added, w1ProgressChanged.Deleted, w1ProgressChanged.Subagents = 10, 2, 1
	w2Promoted := w2
	w2Promoted.RequestSummary = "Bash: pwd"
	workingMoreProgress := working
	workingMoreProgress.Added, workingMoreProgress.Deleted, workingMoreProgress.Subagents = 50, 12, 2

	cases := []struct {
		name string
		prev protocol.PanelState
		curr protocol.PanelState
		want bool
	}{
		{
			name: "waiting count increases",
			prev: protocol.PanelState{Working: 1, Rows: []protocol.PanelRow{working}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			want: true,
		},
		{
			name: "off-screen fourth waiting agent increases Waiting and More with identical visible rows",
			prev: protocol.PanelState{Waiting: 3, Rows: []protocol.PanelRow{w1, w2, w3}},
			curr: protocol.PanelState{Waiting: 4, More: 1, Rows: []protocol.PanelRow{w1, w2, w3}},
			want: true,
		},
		{
			name: "new waiting agent replacing another with same count",
			prev: protocol.PanelState{Waiting: 1, Working: 1, Rows: []protocol.PanelRow{w1, working}},
			curr: protocol.PanelState{Waiting: 1, Done: 1, Rows: []protocol.PanelRow{w2, {Agent: "a1", Status: protocol.AgentDone}}},
			want: true,
		},
		{
			name: "changed Request on waiting row",
			prev: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1ReqChanged}},
			want: true,
		},
		{
			name: "changed RequestSummary on waiting row",
			prev: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1SummaryChanged}},
			want: true,
		},
		{
			name: "promoted waiting row gaining RequestSummary",
			prev: protocol.PanelState{Waiting: 2, Rows: []protocol.PanelRow{w1, w2}},
			curr: protocol.PanelState{Waiting: 1, Done: 1, Rows: []protocol.PanelRow{w2Promoted, {Agent: "a1", Status: protocol.AgentDone}}},
			want: true,
		},
		{
			name: "changed Reason on waiting row",
			prev: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1ReasonChanged}},
			want: true,
		},
		{
			name: "changed Automation on waiting row",
			prev: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1AutoChanged}},
			want: true,
		},
		{
			name: "waiting count drop with unchanged remaining waiting row",
			prev: protocol.PanelState{Waiting: 2, Rows: []protocol.PanelRow{w1, w3}},
			curr: protocol.PanelState{Waiting: 1, Done: 1, Rows: []protocol.PanelRow{w1, {Agent: "a3", Status: protocol.AgentDone}}},
			want: false,
		},
		{
			name: "unchanged waiting row with working, done, awake, and progress changes",
			prev: protocol.PanelState{Waiting: 1, Working: 1, Rows: []protocol.PanelRow{w1, working}},
			curr: protocol.PanelState{Waiting: 1, Working: 1, Done: 1, AwakeUntil: 9999, Rows: []protocol.PanelRow{w1, workingMoreProgress}},
			want: false,
		},
		{
			name: "progress-only changes on a waiting row",
			prev: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1}},
			curr: protocol.PanelState{Waiting: 1, Rows: []protocol.PanelRow{w1ProgressChanged}},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := waitingNeedsAttention(tc.prev, tc.curr); got != tc.want {
				t.Errorf("waitingNeedsAttention = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSamePanelStructure(t *testing.T) {
	baseRow := protocol.PanelRow{
		Agent: "a1", Project: "rekku", Branch: "feat",
		Status: protocol.AgentWorking, Reason: protocol.ReasonApproval,
		Automation: false, Since: 100,
		Request: "1:r1", RequestSummary: "Bash: ls",
		Added: 10, Deleted: 2, Subagents: 1,
	}
	base := protocol.PanelState{
		Waiting: 1, Working: 1, Done: 1, More: 1, AwakeUntil: 500,
		Rows: []protocol.PanelRow{baseRow},
	}

	t.Run("progress fields are not structural", func(t *testing.T) {
		curr := base
		row := baseRow
		row.Added, row.Deleted, row.Subagents = 99, 44, 5
		curr.Rows = []protocol.PanelRow{row}
		if !samePanelStructure(base, curr) {
			t.Error("samePanelStructure = false for progress-only change, want true")
		}
		if samePanelState(base, curr) {
			t.Error("samePanelState = true for progress-only change, want false")
		}
	})

	rowMutations := []struct {
		name   string
		mutate func(*protocol.PanelRow)
	}{
		{"Agent", func(r *protocol.PanelRow) { r.Agent = "a2" }},
		{"Project", func(r *protocol.PanelRow) { r.Project = "other" }},
		{"Branch", func(r *protocol.PanelRow) { r.Branch = "main" }},
		{"Status", func(r *protocol.PanelRow) { r.Status = protocol.AgentDone }},
		{"Reason", func(r *protocol.PanelRow) { r.Reason = protocol.ReasonQuestion }},
		{"Automation", func(r *protocol.PanelRow) { r.Automation = true }},
		{"Since", func(r *protocol.PanelRow) { r.Since = 200 }},
		{"Request", func(r *protocol.PanelRow) { r.Request = "1:r2" }},
		{"RequestSummary", func(r *protocol.PanelRow) { r.RequestSummary = "Bash: pwd" }},
	}
	for _, tc := range rowMutations {
		t.Run("row "+tc.name+" is structural", func(t *testing.T) {
			curr := base
			row := baseRow
			tc.mutate(&row)
			curr.Rows = []protocol.PanelRow{row}
			if samePanelStructure(base, curr) {
				t.Errorf("samePanelStructure = true after mutating %s, want false", tc.name)
			}
		})
	}

	headerMutations := []struct {
		name   string
		mutate func(*protocol.PanelState)
	}{
		{"Waiting", func(s *protocol.PanelState) { s.Waiting++ }},
		{"Working", func(s *protocol.PanelState) { s.Working++ }},
		{"Done", func(s *protocol.PanelState) { s.Done++ }},
		{"More", func(s *protocol.PanelState) { s.More++ }},
		{"AwakeUntil", func(s *protocol.PanelState) { s.AwakeUntil = 0 }},
	}
	for _, tc := range headerMutations {
		t.Run("header "+tc.name+" is structural", func(t *testing.T) {
			curr := base
			tc.mutate(&curr)
			if samePanelStructure(base, curr) {
				t.Errorf("samePanelStructure = true after mutating %s, want false", tc.name)
			}
		})
	}
}
