package push

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	maxPanelRows           = 3
	maxPanelRequestSummary = 80
)

var panelStatusOrder = map[protocol.AgentStatus]int{
	protocol.AgentWaiting: 0,
	protocol.AgentWorking: 1,
	protocol.AgentDone:    2,
}

// BuildPanelState makes the content of the Live Activity panel from the agent
// list, automation runs, and keep-awake deadline. The panel counts and shows
// agents that are waiting, working, or done, plus asking and unseen failed
// automation runs (as waiting).
func BuildPanelState(agents []protocol.Agent, automations []protocol.AutomationRun, awakeUntil int64) protocol.PanelState {
	var st protocol.PanelState
	if awakeUntil > 0 {
		st.AwakeUntil = awakeUntil
	}
	shown := make([]protocol.PanelRow, 0, len(agents)+len(automations))
	byAgent := make(map[string]int, len(agents))
	for _, a := range agents {
		switch a.Status {
		case protocol.AgentWaiting, protocol.AgentWorking, protocol.AgentDone:
		default:
			continue
		}
		row := protocol.PanelRow{
			Agent:   a.Agent,
			Project: a.Project,
			Branch:  cmp.Or(a.Branch, a.Worktree),
			Status:  a.Status,
			Since:   optionalInt64(a.Since),
		}
		switch a.Status {
		case protocol.AgentWaiting:
			row.Reason = a.Reason
			row.Request, row.RequestSummary = panelApproval(a)
		case protocol.AgentWorking:
			row.Added = a.Added
			row.Deleted = a.Deleted
			row.Subagents = len(a.Subagents)
		}
		if row.Agent != "" {
			byAgent[row.Agent] = len(shown)
		}
		shown = append(shown, row)
	}
	for _, run := range automations {
		if run.Kind != protocol.AutomationAsks && run.Kind != protocol.AutomationFailed {
			continue
		}
		if run.Kind == protocol.AutomationFailed && run.Seen {
			continue
		}
		agentID, branch, request, summary := "", "", "", ""
		var chatReason protocol.AgentReason
		if run.Chat != nil {
			agentID = run.Chat.Agent
			branch = run.Chat.Branch
			chatReason = run.Chat.Reason
			if run.Kind == protocol.AutomationAsks {
				request, summary = panelApproval(*run.Chat)
			}
		}
		reason := chatReason
		if run.Kind == protocol.AutomationFailed {
			reason = cmp.Or(chatReason, protocol.ReasonTurnFailed)
		}
		row := protocol.PanelRow{
			Agent:          agentID,
			Project:        run.Project,
			Branch:         cmp.Or(branch, "Automation"),
			Status:         protocol.AgentWaiting,
			Reason:         reason,
			Automation:     true,
			Since:          optionalInt64(run.At),
			Request:        request,
			RequestSummary: summary,
		}
		if agentID != "" {
			if idx, exists := byAgent[agentID]; exists {
				shown[idx] = mergePanelRow(shown[idx], row)
				continue
			}
			byAgent[agentID] = len(shown)
		}
		shown = append(shown, row)
	}
	for _, row := range shown {
		switch row.Status {
		case protocol.AgentWaiting:
			st.Waiting++
		case protocol.AgentWorking:
			st.Working++
		case protocol.AgentDone:
			st.Done++
		}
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
	hasSummary := false
	for i := range st.Rows {
		if !hasSummary && st.Rows[i].Status == protocol.AgentWaiting && st.Rows[i].Request != "" {
			hasSummary = true
			continue
		}
		st.Rows[i].RequestSummary = ""
	}
	st.More = len(shown) - n
	return st
}

// mergePanelRow joins the rows of an automation run and of its chat agent. The
// row of the run wins if the agent does not wait, or if only the run has a
// request.
func mergePanelRow(existing, auto protocol.PanelRow) protocol.PanelRow {
	if existing.Status != protocol.AgentWaiting || (existing.Request == "" && auto.Request != "") {
		if auto.Branch == "Automation" && existing.Branch != "" {
			auto.Branch = existing.Branch
		}
		if auto.Since == 0 {
			auto.Since = existing.Since
		}
		return auto
	}
	if existing.Reason == "" {
		existing.Reason = auto.Reason
	}
	return existing
}

func panelApproval(a protocol.Agent) (request, summary string) {
	if a.Agent == "" {
		return "", ""
	}
	if a.Reason == protocol.ReasonApproval && a.OpenRequestID != "" {
		return a.OpenRequestID, capRunes(cleanOpenRequest(a.OpenRequest, protocol.ReasonApproval), maxPanelRequestSummary)
	}
	return "", ""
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

func panelStartAlert(st protocol.PanelState) apnsAlert {
	if st.Waiting+st.Working+st.Done == 1 && len(st.Rows) == 1 {
		row := st.Rows[0]
		title := formatTitle(row.Project, "", row.Branch)
		var body string
		switch row.Status {
		case protocol.AgentWorking:
			body = "Working"
		case protocol.AgentDone:
			body = "Done"
		case protocol.AgentWaiting:
			if row.Automation && row.Reason == "" {
				body = "Automation needs you"
			} else {
				body = waitingFallbackBody(row.Reason)
			}
		default:
			body = panelSummary(st)
		}
		return apnsAlert{Title: title, Body: body}
	}
	return apnsAlert{Title: "Rekku", Body: panelSummary(st)}
}

// panelSummary formats the multi-agent count summary (for example "2 need you · 3 working · 1 done").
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

func samePanelState(a, b protocol.PanelState) bool {
	return a.Waiting == b.Waiting && a.Working == b.Working && a.Done == b.Done &&
		a.More == b.More && a.AwakeUntil == b.AwakeUntil && slices.Equal(a.Rows, b.Rows)
}

func samePanelStructure(a, b protocol.PanelState) bool {
	return a.Waiting == b.Waiting && a.Working == b.Working && a.Done == b.Done &&
		a.More == b.More && a.AwakeUntil == b.AwakeUntil &&
		slices.EqualFunc(a.Rows, b.Rows, samePanelRowStructure)
}

func samePanelRowStructure(a, b protocol.PanelRow) bool {
	return a.Agent == b.Agent && a.Project == b.Project && a.Branch == b.Branch &&
		a.Status == b.Status && a.Reason == b.Reason && a.Automation == b.Automation &&
		a.Since == b.Since && a.Request == b.Request && a.RequestSummary == b.RequestSummary
}

func waitingNeedsAttention(prev, curr protocol.PanelState) bool {
	if curr.Waiting > prev.Waiting {
		return true
	}
	for _, row := range curr.Rows {
		if row.Status != protocol.AgentWaiting {
			continue
		}
		if !slices.ContainsFunc(prev.Rows, func(old protocol.PanelRow) bool {
			return samePanelRowStructure(old, row)
		}) {
			return true
		}
	}
	return false
}
