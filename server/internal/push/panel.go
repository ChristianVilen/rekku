package push

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const maxPanelRows = 3

var panelStatusOrder = map[protocol.AgentStatus]int{
	protocol.AgentWaiting: 0,
	protocol.AgentWorking: 1,
	protocol.AgentDone:    2,
}

// BuildPanelState makes the content of the Live Activity panel from the agent
// list. The panel counts and shows only agents that are waiting, working, or
// done.
func BuildPanelState(agents []protocol.Agent) protocol.PanelState {
	var st protocol.PanelState
	shown := make([]protocol.Agent, 0, len(agents))
	for _, a := range agents {
		switch a.Status {
		case protocol.AgentWaiting:
			st.Waiting++
		case protocol.AgentWorking:
			st.Working++
		case protocol.AgentDone:
			st.Done++
		default:
			continue
		}
		shown = append(shown, a)
	}
	slices.SortStableFunc(shown, func(a, b protocol.Agent) int {
		if c := cmp.Compare(panelStatusOrder[a.Status], panelStatusOrder[b.Status]); c != 0 {
			return c
		}
		// An agent with an unknown time goes after the agents with a known
		// time.
		aSince, bSince := sinceOf(a), sinceOf(b)
		if c := cmp.Compare(boolInt(aSince == 0), boolInt(bSince == 0)); c != 0 {
			return c
		}
		return cmp.Compare(aSince, bSince)
	})
	n := min(len(shown), maxPanelRows)
	st.Rows = make([]protocol.PanelRow, 0, n)
	for _, a := range shown[:n] {
		st.Rows = append(st.Rows, protocol.PanelRow{
			Agent:   a.Agent,
			Project: a.Project,
			Branch:  cmp.Or(a.Branch, a.Worktree),
			Status:  a.Status,
			Since:   sinceOf(a),
		})
	}
	st.More = len(shown) - n
	return st
}

// sinceOf returns a.Since, or 0 if it is not known.
func sinceOf(a protocol.Agent) int64 {
	if a.Since == nil {
		return 0
	}
	return *a.Since
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// panelSummary is the alert text of a start push, for example
// "2 need you · 3 working · 1 done".
func panelSummary(st protocol.PanelState) string {
	var parts []string
	switch {
	case st.Waiting == 1:
		parts = append(parts, "1 needs you")
	case st.Waiting > 1:
		parts = append(parts, fmt.Sprintf("%d need you", st.Waiting))
	}
	if st.Working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", st.Working))
	}
	if st.Done > 0 {
		parts = append(parts, fmt.Sprintf("%d done", st.Done))
	}
	if len(parts) == 0 {
		return "No agents running"
	}
	return strings.Join(parts, " · ")
}

// canShowPanel reports whether d has a push-to-start token and allows the
// panel.
func canShowPanel(d pair.Device) bool {
	return d.LiveActivity.Token != "" && d.LiveActivityEnabled
}

func panelTarget(d pair.Device) string {
	return fmt.Sprintf("%s (%s, %s)", d.Name, d.ID, environment(d.LiveActivity.Sandbox))
}

// isChannelLost reports whether APNs does not know the channel. The panels
// that listen to it then get no more pushes.
func isChannelLost(err error) bool {
	return apnsReason(err) == "ChannelNotRegistered"
}

func environment(sandbox bool) string {
	if sandbox {
		return "sandbox"
	}
	return "production"
}
