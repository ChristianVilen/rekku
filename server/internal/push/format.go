package push

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	CategoryApproval       = "REKKU_APPROVAL"
	CategoryApprovalSimple = "REKKU_APPROVAL_SIMPLE"
	CategoryQuestion       = "REKKU_QUESTION"
	CategoryDone           = "REKKU_DONE"
)

type Detail struct {
	RequestDetail string
	ErrorMessage  string
	ReplyPreview  string
}

func (d Detail) empty() bool {
	return d.RequestDetail == "" && d.ErrorMessage == "" && d.ReplyPreview == ""
}

func needsLiveFetch(a protocol.Agent) bool {
	if a.Status == protocol.AgentDone {
		return true
	}
	return a.Status == protocol.AgentWaiting &&
		(a.Reason == protocol.ReasonApproval || a.Reason == protocol.ReasonQuestion)
}

func notificationAction(kind pushKind, a protocol.Agent) (category, request string) {
	switch {
	case kind == pushDone:
		return CategoryDone, ""
	case kind == pushWaiting && a.Reason == protocol.ReasonApproval && a.OpenRequestID != "":
		if a.Kind == protocol.KindClaude {
			return CategoryApproval, a.OpenRequestID
		}
		return CategoryApprovalSimple, a.OpenRequestID
	case kind == pushWaiting && a.Reason == protocol.ReasonQuestion && a.OpenRequestID != "":
		return CategoryQuestion, a.OpenRequestID
	default:
		return "", ""
	}
}

func newNotification(kind pushKind, agent protocol.Agent, detail Detail, now time.Time) Notification {
	subtitle, body := formatSubtitleAndBody(kind, agent, detail, now)
	category, request := notificationAction(kind, agent)
	return Notification{
		Title:      formatTitle(agent.Project, agent.Worktree, agent.Branch),
		Subtitle:   subtitle,
		Body:       body,
		Agent:      agent.Agent,
		CollapseID: "rekku-" + agent.Agent,
		ThreadID:   formatThreadID(agent.Project),
		Category:   category,
		Request:    request,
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
	if limit <= 0 {
		return ""
	}
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

func trimPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

func chatTitle(a protocol.Agent) string {
	title := strings.TrimSpace(a.Title)
	if title == "" ||
		strings.EqualFold(title, strings.TrimSpace(a.Project)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Worktree)) ||
		strings.EqualFold(title, strings.TrimSpace(a.Branch)) {
		return ""
	}
	return capRunes(title, maxPushTextRunes)
}

func cleanOpenRequest(req string, reason protocol.AgentReason) string {
	req = strings.TrimSpace(req)
	if req == "" {
		return ""
	}
	if reason == protocol.ReasonApproval {
		if rest, ok := trimPrefixFold(req, "approve "); ok {
			req = strings.TrimSpace(rest)
		}
		if strings.HasPrefix(req, "ExitPlanMode:") && strings.Contains(req, "{") {
			return "Approve the plan"
		}
	}
	return capRunes(scrubSensitive(req), maxPushTextRunes)
}

func formatDiff(added, deleted int) string {
	switch {
	case added > 0 && deleted > 0:
		return fmt.Sprintf("+%d -%d", added, deleted)
	case added > 0:
		return fmt.Sprintf("+%d", added)
	case deleted > 0:
		return fmt.Sprintf("-%d", deleted)
	default:
		return ""
	}
}

func formatRateLimitDetail(ul *protocol.UsageLimit, now time.Time) string {
	if ul == nil || ul.ResetsAt == nil || *ul.ResetsAt <= 0 {
		return ""
	}
	reset := time.Unix(*ul.ResetsAt, 0).Local()
	nowLocal := now.Local()
	diff := reset.Sub(nowLocal)
	var when string
	switch {
	case diff > 0 && diff < 3*time.Hour:
		mins := int((diff + time.Minute - 1) / time.Minute)
		if mins >= 60 {
			h, m := mins/60, mins%60
			if m == 0 {
				when = fmt.Sprintf("in %dh", h)
			} else {
				when = fmt.Sprintf("in %dh %dm", h, m)
			}
		} else {
			when = fmt.Sprintf("in %dm", mins)
		}
	case reset.Year() == nowLocal.Year() && reset.YearDay() == nowLocal.YearDay():
		when = "at " + reset.Format("15:04 MST")
	default:
		when = "at " + reset.Format("Jan 2, 15:04 MST")
	}
	if ul.Continues {
		return "Resets " + when + ", then continues"
	}
	return "Resets " + when
}

func waitingReasonLabel(reason protocol.AgentReason) string {
	if label, ok := waitingLabels[reason]; ok {
		return label
	}
	return "Needs input"
}

func waitingFallbackBody(reason protocol.AgentReason) string {
	if text, ok := waitingBodies[reason]; ok {
		return text
	}
	return "Waiting for your input"
}

func joinSubtitle(label, ct string) string {
	if ct == "" {
		return capRunes(label, maxPushTextRunes)
	}
	return capRunes(label+" · "+ct, maxPushTextRunes)
}

func formatSubtitleAndBody(kind pushKind, agent protocol.Agent, detail Detail, now time.Time) (subtitle, body string) {
	ct := chatTitle(agent)
	if kind == pushDone {
		diff := formatDiff(agent.Added, agent.Deleted)
		preview := capRunes(scrubSensitive(strings.TrimSpace(detail.ReplyPreview)), maxPushTextRunes)
		var bodyDetail string
		switch {
		case diff != "" && preview != "":
			bodyDetail = capRunes(diff+" · "+preview, maxPushTextRunes)
		case diff != "":
			bodyDetail = diff
		case preview != "":
			bodyDetail = preview
		}
		if bodyDetail != "" {
			return joinSubtitle("Done", ct), bodyDetail
		}
		if ct != "" {
			return "Done", ct
		}
		return "", "Finished"
	}

	reasonLabel := waitingReasonLabel(agent.Reason)
	var bodyDetail string
	switch agent.Reason {
	case protocol.ReasonApproval, protocol.ReasonQuestion:
		bodyDetail = cmp.Or(scrubSensitive(strings.TrimSpace(detail.RequestDetail)), cleanOpenRequest(agent.OpenRequest, agent.Reason))
	case protocol.ReasonTurnFailed, protocol.ReasonSetupStopped:
		bodyDetail = scrubSensitive(strings.TrimSpace(detail.ErrorMessage))
	case protocol.ReasonRateLimited:
		bodyDetail = formatRateLimitDetail(agent.UsageLimit, now)
	case protocol.ReasonSignedOut:
		bodyDetail = "Sign in again on the Mac"
	case protocol.ReasonRunLost:
	default:
		bodyDetail = cmp.Or(scrubSensitive(strings.TrimSpace(detail.RequestDetail)), cleanOpenRequest(agent.OpenRequest, agent.Reason))
	}
	bodyDetail = capRunes(bodyDetail, maxPushTextRunes)
	if bodyDetail != "" {
		return joinSubtitle(reasonLabel, ct), bodyDetail
	}
	if ct != "" {
		return capRunes(reasonLabel, maxPushTextRunes), ct
	}
	return "", waitingFallbackBody(agent.Reason)
}

var (
	urlPattern        = regexp.MustCompile("https?://[^\\s\"'`<>()\\[\\]]+")
	authHeaderPattern = regexp.MustCompile(`(?i)\b(authorization\s*:\s*)(?:"[^"]*"|'[^']*'|(?:(?:bearer|basic|token)\s+)?[^\s"',;)]+)`)
	bearerPattern     = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"',;)]+`)
	secretTokenRe     = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9_]{6,}|xox[a-zA-Z]-[A-Za-z0-9_-]{4,})`)
	envSecretPattern  = regexp.MustCompile(`(?i)\b((?:[A-Z0-9_]+_)?(?:KEY|TOKEN|SECRET|PASSWORD)\s*=\s*)(?:"[^"]*"|'[^']*'|[^\s"',;)]+)`)
)

func scrubSensitive(s string) string {
	if s == "" {
		return ""
	}
	s = urlPattern.ReplaceAllStringFunc(s, scrubURL)
	s = authHeaderPattern.ReplaceAllString(s, "${1}[redacted]")
	s = bearerPattern.ReplaceAllString(s, "${1}[redacted]")
	s = secretTokenRe.ReplaceAllString(s, "[redacted]")
	s = envSecretPattern.ReplaceAllString(s, "${1}[redacted]")
	return s
}

func scrubURL(raw string) string {
	trimmed := strings.TrimRight(raw, ".,;:!?")
	suffix := raw[len(trimmed):]
	u, err := url.Parse(trimmed)
	if err != nil {
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		if scheme, rest, ok := strings.Cut(trimmed, "://"); ok {
			if _, after, hasAt := strings.Cut(rest, "@"); hasAt {
				trimmed = scheme + "://" + after
			}
		}
		return trimmed + suffix
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String() + suffix
}

var waitingLabels = map[protocol.AgentReason]string{
	protocol.ReasonApproval:     "Needs approval",
	protocol.ReasonQuestion:     "Question",
	protocol.ReasonTurnFailed:   "Turn failed",
	protocol.ReasonRunLost:      "Stopped unexpectedly",
	protocol.ReasonRateLimited:  "Rate limit reached",
	protocol.ReasonSignedOut:    "Needs sign-in",
	protocol.ReasonSetupStopped: "Setup stopped",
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
