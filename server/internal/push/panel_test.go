package push

import (
	"slices"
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
		name   string
		agents []protocol.Agent
		want   protocol.PanelState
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
			name: "worktree when no branch, and no title",
			agents: []protocol.Agent{
				{Agent: "a7", Project: "orchard", Worktree: "fix-export", Status: "waiting", Title: "Client secret plan", Since: &since},
			},
			want: protocol.PanelState{
				Waiting: 1,
				Rows: []protocol.PanelRow{
					{Agent: "a7", Project: "orchard", Branch: "fix-export", Status: "waiting", Since: since},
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
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildPanelState(tc.agents)
			if got.Waiting != tc.want.Waiting || got.Working != tc.want.Working || got.Done != tc.want.Done || got.More != tc.want.More {
				t.Errorf("counts = %d waiting, %d working, %d done, %d more; want %d, %d, %d, %d",
					got.Waiting, got.Working, got.Done, got.More,
					tc.want.Waiting, tc.want.Working, tc.want.Done, tc.want.More)
			}
			if !slices.Equal(got.Rows, tc.want.Rows) {
				t.Errorf("rows =\n%+v\nwant\n%+v", got.Rows, tc.want.Rows)
			}
		})
	}
}
