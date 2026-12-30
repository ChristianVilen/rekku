package push

import (
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

func TestPushBody(t *testing.T) {
	tests := []struct {
		reason        protocol.AgentReason
		plainSubtitle string
		plainBody     string
		titledSub     string
		titledBody    string
	}{
		{"approval", "", "Needs your approval", "Needs approval", "Fix export"},
		{"question", "", "Has a question", "Question", "Fix export"},
		{"turnFailed", "", "The last turn failed", "Turn failed", "Fix export"},
		{"runLost", "", "Stopped unexpectedly", "Stopped unexpectedly", "Fix export"},
		{"rateLimited", "", "Rate limit reached", "Rate limit reached", "Fix export"},
		{"signedOut", "Needs sign-in", "Sign in again on the Mac", "Needs sign-in · Fix export", "Sign in again on the Mac"},
		{"setupStopped", "", "The setup stopped", "Setup stopped", "Fix export"},
		{"other", "", "Waiting for your input", "Needs input", "Fix export"},
		{"", "", "Waiting for your input", "Needs input", "Fix export"},
		{"somethingNew", "", "Waiting for your input", "Needs input", "Fix export"},
	}
	for _, tc := range tests {
		t.Run(string(tc.reason), func(t *testing.T) {
			a := protocol.Agent{Project: "rekku", Reason: tc.reason}
			got := newNotification(pushWaiting, a, Detail{}, testStart)
			if got.Subtitle != tc.plainSubtitle || got.Body != tc.plainBody {
				t.Errorf("plain = (%q, %q), want (%q, %q)", got.Subtitle, got.Body, tc.plainSubtitle, tc.plainBody)
			}
			a.Title = "Fix export"
			got = newNotification(pushWaiting, a, Detail{}, testStart)
			if got.Subtitle != tc.titledSub || got.Body != tc.titledBody {
				t.Errorf("with title = (%q, %q), want (%q, %q)", got.Subtitle, got.Body, tc.titledSub, tc.titledBody)
			}
		})
	}
}

func TestPushBodyCutsALongTitle(t *testing.T) {
	fits := strings.Repeat("ä", 200)
	for _, tc := range []struct{ title, want string }{
		{fits, fits},
		{fits + "ä", strings.Repeat("ä", 199) + "…"},
	} {
		got := newNotification(pushDone, protocol.Agent{Project: "rekku", Title: tc.title}, Detail{}, testStart)
		if got.Subtitle != "Done" || got.Body != tc.want {
			t.Errorf("done = (%q, %q), want (%q, %q)", got.Subtitle, got.Body, "Done", tc.want)
		}
	}
}

func TestPushTextOfAWorktree(t *testing.T) {
	tests := []struct {
		name                  string
		kind                  pushKind
		agent                 protocol.Agent
		title, subtitle, body string
	}{
		{
			"linked worktree", pushDone,
			protocol.Agent{Project: "rekku", Worktree: "fix-export", Branch: "feat/export", Title: "Fix the CSV export"},
			"rekku · fix-export", "Done", "Fix the CSV export",
		},
		{
			"main checkout", pushWaiting,
			protocol.Agent{Project: "rekku", Worktree: "rekku", Branch: "main", Title: "Fix the CSV export"},
			"rekku · main", "Needs input", "Fix the CSV export",
		},
		{
			"title is the worktree", pushDone,
			protocol.Agent{Project: "rekku", Worktree: "fix-export", Title: "fix-export"},
			"rekku · fix-export", "", "Finished",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := newNotification(tc.kind, tc.agent, Detail{}, testStart)
			if got.Title != tc.title || got.Subtitle != tc.subtitle || got.Body != tc.body {
				t.Errorf("text = %q / %q / %q, want %q / %q / %q", got.Title, got.Subtitle, got.Body, tc.title, tc.subtitle, tc.body)
			}
		})
	}
}

func TestFormatThreeTierNotifications(t *testing.T) {
	sameDay := time.Date(2026, 6, 15, 14, 0, 0, 0, time.Local)
	sameDayReset := time.Date(2026, 6, 15, 16, 30, 0, 0, time.Local).Unix()
	nextDayReset := time.Date(2026, 6, 16, 9, 5, 0, 0, time.Local).Unix()

	tests := []struct {
		name     string
		kind     pushKind
		agent    protocol.Agent
		detail   Detail
		title    string
		subtitle string
		body     string
	}{
		{
			name: "approval with rich detail and title",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Title: "Fix bug",
				Reason: protocol.ReasonApproval, OpenRequest: "approve Bash: old",
			},
			detail:   Detail{RequestDetail: "Bash: go test ./..."},
			title:    "rekku · feat",
			subtitle: "Needs approval · Fix bug",
			body:     "Bash: go test ./...",
		},
		{
			name: "approval falls back to cleaned openRequest",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Title: "Fix bug",
				Reason: protocol.ReasonApproval, OpenRequest: "  approve Bash: go test ./...  ",
			},
			title:    "rekku · feat",
			subtitle: "Needs approval · Fix bug",
			body:     "Bash: go test ./...",
		},
		{
			name: "approval openRequest ExitPlanMode raw json becomes Approve the plan",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat",
				Reason:      protocol.ReasonApproval,
				OpenRequest: `approve ExitPlanMode: {"plan":"1. Do thing"}`,
			},
			title:    "rekku · feat",
			subtitle: "Needs approval",
			body:     "Approve the plan",
		},
		{
			name: "question with options detail",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "ci", Title: "Workflow",
				Reason: protocol.ReasonQuestion,
			},
			detail:   Detail{RequestDetail: "Which runner? (ubuntu-latest / self-hosted)"},
			title:    "rekku · ci",
			subtitle: "Question · Workflow",
			body:     "Which runner? (ubuntu-latest / self-hosted)",
		},
		{
			name: "turn failed with clean error",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "main", Title: "Refactor",
				Reason: protocol.ReasonTurnFailed,
			},
			detail:   Detail{ErrorMessage: "API Error: 529 — Overloaded"},
			title:    "rekku · main",
			subtitle: "Turn failed · Refactor",
			body:     "API Error: 529 — Overloaded",
		},
		{
			name: "setup stopped with error",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Worktree: "new-wt",
				Reason: protocol.ReasonSetupStopped,
			},
			detail:   Detail{ErrorMessage: "npm ci failed (exit status: 1)"},
			title:    "rekku · new-wt",
			subtitle: "Setup stopped",
			body:     "npm ci failed (exit status: 1)",
		},
		{
			name: "rate limited same day continues",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "main", Title: "Big refactor",
				Reason:     protocol.ReasonRateLimited,
				UsageLimit: &protocol.UsageLimit{ResetsAt: &sameDayReset, Continues: true},
			},
			title:    "rekku · main",
			subtitle: "Rate limit reached · Big refactor",
			body:     "Resets in 2h 30m, then continues",
		},
		{
			name: "rate limited next day without continues",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "main",
				Reason:     protocol.ReasonRateLimited,
				UsageLimit: &protocol.UsageLimit{ResetsAt: &nextDayReset},
			},
			title:    "rekku · main",
			subtitle: "Rate limit reached",
			body:     "Resets at " + time.Unix(nextDayReset, 0).Local().Format("Jan 2, 15:04 MST"),
		},
		{
			name: "done with diff and reply preview",
			kind: pushDone,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Title: "Rich pushes",
				Added: 42, Deleted: 7,
			},
			detail:   Detail{ReplyPreview: "Added 3-tier APNs alerts and tests."},
			title:    "rekku · feat",
			subtitle: "Done · Rich pushes",
			body:     "+42 -7 · Added 3-tier APNs alerts and tests.",
		},
		{
			name: "done with added diff only",
			kind: pushDone,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Added: 15,
			},
			title:    "rekku · feat",
			subtitle: "Done",
			body:     "+15",
		},
		{
			name: "done with deleted diff only",
			kind: pushDone,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Deleted: 9,
			},
			title:    "rekku · feat",
			subtitle: "Done",
			body:     "-9",
		},
		{
			name: "done with reply preview only",
			kind: pushDone,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat",
			},
			detail:   Detail{ReplyPreview: "All tests pass."},
			title:    "rekku · feat",
			subtitle: "Done",
			body:     "All tests pass.",
		},
		{
			name: "long openRequest is capped",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat",
				Reason:      protocol.ReasonApproval,
				OpenRequest: strings.Repeat("å", maxPushTextRunes+10),
			},
			title:    "rekku · feat",
			subtitle: "Needs approval",
			body:     strings.Repeat("å", maxPushTextRunes-1) + "…",
		},
		{
			name: "secrets scrubbed from detail",
			kind: pushWaiting,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Reason: protocol.ReasonApproval,
			},
			detail:   Detail{RequestDetail: "Bash: curl -H \"Authorization: Bearer sk-1234567890\" https://u:p@api.example/x?token=secret"},
			title:    "rekku · feat",
			subtitle: "Needs approval",
			body:     `Bash: curl -H "Authorization: [redacted]" https://api.example/x`,
		},
		{
			name: "done caps once after joining diff and long preview",
			kind: pushDone,
			agent: protocol.Agent{
				Project: "rekku", Branch: "feat", Added: 10, Deleted: 2,
			},
			detail:   Detail{ReplyPreview: strings.Repeat("a", maxPushTextRunes+10)},
			title:    "rekku · feat",
			subtitle: "Done",
			body:     "+10 -2 · " + strings.Repeat("a", maxPushTextRunes-1-len([]rune("+10 -2 · "))) + "…",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := newNotification(tc.kind, tc.agent, tc.detail, sameDay)
			if got.Title != tc.title || got.Subtitle != tc.subtitle || got.Body != tc.body {
				t.Errorf("got = (%q, %q, %q), want (%q, %q, %q)",
					got.Title, got.Subtitle, got.Body, tc.title, tc.subtitle, tc.body)
			}
		})
	}
}

func TestCapRunesNonPositiveLimit(t *testing.T) {
	if got := capRunes("hello", 0); got != "" {
		t.Errorf("capRunes(0) = %q, want empty", got)
	}
	if got := capRunes("hello", -3); got != "" {
		t.Errorf("capRunes(-3) = %q, want empty", got)
	}
}

func TestChatTitleScrubsSecrets(t *testing.T) {
	a := protocol.Agent{
		Project: "rekku",
		Branch:  "feat",
		Title:   "Debug https://user:pass@api.example/path?token=secret with sk-1234567890",
	}
	want := "Debug https://api.example/path with [redacted]"
	if got := chatTitle(a); got != want {
		t.Errorf("chatTitle = %q, want %q", got, want)
	}
	n := newNotification(pushDone, a, Detail{}, testStart)
	if n.Subtitle != "Done" || n.Body != want {
		t.Errorf("done notif = (%q, %q), want (%q, %q)", n.Subtitle, n.Body, "Done", want)
	}
}

func TestFormatRateLimitDetail(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*3600)
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, zone)
	unixPtr := func(ts int64) *int64 { return &ts }

	tests := []struct {
		name string
		ul   *protocol.UsageLimit
		want string
	}{
		{
			name: "nil usage limit",
			ul:   nil,
			want: "",
		},
		{
			name: "nil ResetsAt",
			ul:   &protocol.UsageLimit{},
			want: "",
		},
		{
			name: "zero ResetsAt",
			ul:   &protocol.UsageLimit{ResetsAt: unixPtr(0)},
			want: "",
		},
		{
			name: "negative ResetsAt",
			ul:   &protocol.UsageLimit{ResetsAt: unixPtr(-5)},
			want: "",
		},
		{
			name: "exact hours",
			ul:   &protocol.UsageLimit{ResetsAt: unixPtr(now.Add(2 * time.Hour).Unix())},
			want: "Resets in 2h",
		},
		{
			name: "sub-minute rounds up to 1m",
			ul:   &protocol.UsageLimit{ResetsAt: unixPtr(now.Add(15 * time.Second).Unix())},
			want: "Resets in 1m",
		},
		{
			name: "same day at least 3 hours away uses now location",
			ul:   &protocol.UsageLimit{ResetsAt: unixPtr(now.Add(4*time.Hour + 5*time.Minute).Unix())},
			want: "Resets at 14:05 UTC+2",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatRateLimitDetail(tc.ul, now); got != tc.want {
				t.Errorf("formatRateLimitDetail = %q, want %q", got, tc.want)
			}
		})
	}
}
