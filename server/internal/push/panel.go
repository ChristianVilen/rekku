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
// list and automation runs. The panel counts and shows agents that are waiting,
// working, or done, plus asking and unseen failed automation runs (as waiting).
func BuildPanelState(agents []protocol.Agent, automations []protocol.AutomationRun) protocol.PanelState {
	var st protocol.PanelState
	shown := make([]protocol.PanelRow, 0, len(agents)+len(automations))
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
		shown = append(shown, protocol.PanelRow{
			Agent:   a.Agent,
			Project: a.Project,
			Branch:  cmp.Or(a.Branch, a.Worktree),
			Status:  a.Status,
			Since:   optionalInt64(a.Since),
		})
	}
	for _, run := range automations {
		if run.Kind != protocol.AutomationAsks && run.Kind != protocol.AutomationFailed {
			continue
		}
		if run.Kind == protocol.AutomationFailed && run.Seen {
			continue
		}
		st.Waiting++
		agentID, branch := "", ""
		if run.Chat != nil {
			agentID = run.Chat.Agent
			branch = run.Chat.Branch
		}
		shown = append(shown, protocol.PanelRow{
			Agent:   agentID,
			Project: run.Project,
			Branch:  cmp.Or(branch, "Automation"),
			Status:  protocol.AgentWaiting,
			Since:   optionalInt64(run.At),
		})
	}
	slices.SortStableFunc(shown, func(a, b protocol.PanelRow) int {
		if c := cmp.Compare(panelStatusOrder[a.Status], panelStatusOrder[b.Status]); c != 0 {
			return c
		}
		// An entry with an unknown time goes after entries with a known time.
		if c := cmp.Compare(boolInt(a.Since == 0), boolInt(b.Since == 0)); c != 0 {
			return c
		}
		return cmp.Compare(a.Since, b.Since)
	})
	n := min(len(shown), maxPanelRows)
	st.Rows = make([]protocol.PanelRow, n)
	copy(st.Rows, shown[:n])
	st.More = len(shown) - n
	return st
}

func optionalInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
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
