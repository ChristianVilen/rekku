package push

import (
	"cmp"
	"strings"
	"time"

	"rekku/internal/protocol"
	"rekku/internal/redact"
)

type pushKind string

const (
	pushWaiting = pushKind(protocol.AgentWaiting)
	pushDone    = pushKind(protocol.AgentDone)
)

func pushKindOf(status protocol.AgentStatus) (pushKind, bool) {
	switch k := pushKind(status); k {
	case pushWaiting, pushDone:
		return k, true
	default:
		return "", false
	}
}

func (k pushKind) dwell() time.Duration {
	if k == pushDone {
		return doneDwell
	}
	return waitingDwell
}

func (k pushKind) cooldown() time.Duration {
	if k == pushDone {
		return doneCooldown
	}
	return waitingCooldown
}

func (k pushKind) silent() bool {
	return k == pushDone
}

type pushKey struct {
	agent string
	kind  pushKind
}

type pushTarget struct {
	id            string
	isAuto        bool
	run           string // the runKey of an automation run
	autoNotif     Notification
	agent         protocol.Agent
	request       string // the open request, or "" if it has none or it is not known
	detail        Detail
	detailFetched bool
}

func (t pushTarget) matchesAgent(agentID string) bool {
	return t.id == agentID || (t.isAuto && t.autoNotif.Agent == agentID)
}

// sameEvent reports whether a detail for t is also right for other.
func (t pushTarget) sameEvent(other pushTarget) bool {
	return t.agent.Status == other.agent.Status &&
		t.agent.Reason == other.agent.Reason &&
		t.agent.OpenRequestID == other.agent.OpenRequestID
}

// refresh replaces the content of t, but keeps a detail that is still right.
func (t *pushTarget) refresh(next pushTarget) {
	if t.sameEvent(next) {
		next.detail, next.detailFetched = t.detail, t.detailFetched
	}
	*t = next
}

func (t *pushTarget) applyDetail(f detailFetch) {
	if t.detailFetched || !t.sameEvent(f.target) || (f.detail.empty() && needsLiveFetch(t.agent)) {
		return
	}
	t.detail, t.detailFetched = f.detail, true
}

func runKey(run protocol.AutomationRun) string {
	return cmp.Or(run.Run, run.Automation)
}

// automationKey returns the target ID of run. The runs of an automation that
// fail in a row for one reason share it, because they are one event.
func automationKey(run protocol.AutomationRun) string {
	if run.Kind == protocol.AutomationFailed && run.FailureID != "" {
		return "auto:" + run.Automation + ":failure:" + run.FailureID
	}
	return "auto:" + runKey(run) + ":" + string(run.Kind)
}

func isPushableAutomation(k protocol.AutomationState) bool {
	return k == protocol.AutomationAsks ||
		k == protocol.AutomationFailed ||
		k == protocol.AutomationChanges ||
		k == protocol.AutomationFinding
}

func agentTarget(a protocol.Agent) pushTarget {
	return pushTarget{id: a.Agent, agent: a, request: a.OpenRequestID}
}

func automationTarget(key string, run protocol.AutomationRun) pushTarget {
	chatAgent := ""
	var chatReason protocol.AgentReason
	if run.Chat != nil {
		chatAgent = run.Chat.Agent
		chatReason = run.Chat.Reason
	}
	var subtitle string
	switch run.Kind {
	case protocol.AutomationAsks:
		if chatReason != "" {
			subtitle = waitingReasonLabel(chatReason)
		} else {
			subtitle = "Needs input"
		}
	case protocol.AutomationFailed:
		subtitle = "Automation failed"
	case protocol.AutomationChanges:
		subtitle = "Left changes"
	case protocol.AutomationFinding:
		subtitle = "Automation finding"
	}
	var category, request, openRequest string
	if run.Kind == protocol.AutomationAsks && run.Chat != nil {
		category, request = notificationAction(pushWaiting, *run.Chat)
		openRequest = run.Chat.OpenRequestID
	}
	var body string
	if run.Kind == protocol.AutomationAsks && run.Chat != nil {
		body = cleanOpenRequest(run.Summary, chatReason)
	} else {
		body = capRunes(redact.Sensitive(strings.TrimSpace(run.Summary)), maxPushTextRunes)
	}
	if body == "" {
		body = "Needs your attention"
	}
	return pushTarget{
		id:      key,
		isAuto:  true,
		run:     runKey(run),
		request: openRequest,
		autoNotif: Notification{
			Title:      formatTitle(run.Project, run.Name, ""),
			Subtitle:   subtitle,
			Body:       body,
			Agent:      chatAgent,
			CollapseID: "rekku-auto-" + runKey(run),
			ThreadID:   formatThreadID(run.Project),
			Category:   category,
			Request:    request,
		},
	}
}

func (t pushTarget) notification(kind pushKind, now time.Time) Notification {
	if t.isAuto {
		return t.autoNotif
	}
	return newNotification(kind, t.agent, t.detail, now)
}
