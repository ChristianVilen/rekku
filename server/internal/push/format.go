package push

import (
	"strings"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

func newNotification(kind pushKind, agent protocol.Agent) Notification {
	return Notification{
		Title:      formatTitle(agent.Project, agent.Worktree, agent.Branch),
		Body:       formatBody(kind, agent),
		Agent:      agent.Agent,
		CollapseID: "rekku-" + agent.Agent,
		ThreadID:   formatThreadID(agent.Project),
		Passive:    kind == pushDone,
	}
}

type tokenKey struct {
	token   string
	sandbox bool
}

// deduplicateDevices returns devices with non-empty APNs tokens, keeping only
// the most recently active record when multiple paired entries share the same
// APNs token and environment.
func deduplicateDevices(devices []pair.Device) []pair.Device {
	byToken := make(map[tokenKey]int, len(devices))
	out := make([]pair.Device, 0, len(devices))
	for _, d := range devices {
		if d.APNs.Token == "" {
			continue
		}
		k := tokenKey{token: d.APNs.Token, sandbox: d.APNs.Sandbox}
		if idx, exists := byToken[k]; exists {
			if newerDevice(d, out[idx]) {
				out[idx] = d
			}
			continue
		}
		byToken[k] = len(out)
		out = append(out, d)
	}
	return out
}

func newerDevice(a, b pair.Device) bool {
	if !a.LastSeen.Equal(b.LastSeen) {
		return a.LastSeen.After(b.LastSeen)
	}
	if !a.PairedAt.Equal(b.PairedAt) {
		return a.PairedAt.After(b.PairedAt)
	}
	return true
}

func formatThreadID(project string) string {
	project = strings.TrimSpace(project)
	if project != "" {
		return project
	}
	return "rekku"
}

func formatTitle(project, worktree, branch string) string {
	project = strings.TrimSpace(project)
	worktree = strings.TrimSpace(worktree)
	branch = strings.TrimSpace(branch)

	secondary := ""
	switch {
	case worktree != "" && !strings.EqualFold(worktree, project):
		secondary = worktree
	case branch != "" && !strings.EqualFold(branch, project):
		secondary = branch
	}

	switch {
	case project != "" && secondary != "":
		return project + " · " + secondary
	case project != "":
		return project
	case secondary != "":
		return secondary
	default:
		return "Rekku"
	}
}

func capRunes(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

func formatBody(kind pushKind, a protocol.Agent) string {
	if kind == pushWaiting {
		if req := strings.TrimSpace(a.OpenRequest); req != "" {
			return capRunes(req, maxTitleLength)
		}
	}
	title := strings.TrimSpace(a.Title)
	redundant := title == "" ||
		strings.EqualFold(title, strings.TrimSpace(a.Project)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Worktree)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Branch))
	title = capRunes(title, maxTitleLength)

	if kind != pushWaiting {
		if redundant {
			return "Finished"
		}
		return "Done: " + title
	}
	text, ok := waitingBodies[a.Reason]
	switch {
	case !ok && redundant:
		return "Waiting for your input"
	case !ok:
		return "Needs your input: " + title
	case redundant:
		return text
	default:
		return text + ": " + title
	}
}

var waitingBodies = map[protocol.AgentReason]string{
	protocol.ReasonApproval:     "Needs your approval",
	protocol.ReasonQuestion:     "Has a question",
	protocol.ReasonTurnFailed:   "The last turn failed",
	protocol.ReasonRunLost:      "Stopped unexpectedly",
	protocol.ReasonRateLimited:  "Rate limit reached",
	protocol.ReasonSignedOut:    "Needs a new sign-in",
	protocol.ReasonSetupStopped: "The setup stopped",
}
