package push

import (
	"cmp"
	"strings"
	"time"

	"rekku/internal/protocol"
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

// silent reports whether every push of kind k suppresses sound.
func (k pushKind) silent() bool {
	return k == pushDone
}

func (k pushKind) status() protocol.AgentStatus {
	return protocol.AgentStatus(k)
}

type pushKey struct {
	agent string
	kind  pushKind
}

type pushTarget struct {
	id            string
	isAuto        bool
	title         string
	subtitle      string
	body          string
	agentID       string
	collapseID    string
	threadID      string
	category      string
	request       string
	agent         protocol.Agent
	detail        Detail
	detailFetched bool
}

func isAutoKey(id string) bool {
	return strings.HasPrefix(id, "auto:")
}

func autoRunKey(id string) string {
	rest, ok := strings.CutPrefix(id, "auto:")
	if !ok {
		return ""
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		return rest[:i]
	}
	return ""
}

func isPushableAutomation(k protocol.AutomationState) bool {
	return k == protocol.AutomationAsks ||
		k == protocol.AutomationFailed ||
		k == protocol.AutomationChanges ||
		k == protocol.AutomationFinding
}

func agentTarget(a protocol.Agent) pushTarget {
	return pushTarget{id: a.Agent, agent: a}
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
	var category, request string
	if run.Kind == protocol.AutomationAsks && run.Chat != nil {
		category, request = notificationAction(pushWaiting, *run.Chat)
	}
	body := capRunes(scrubSensitive(strings.TrimSpace(run.Summary)), maxPushTextRunes)
	if body == "" {
		body = "Needs your attention"
	}
	return pushTarget{
		id:         key,
		isAuto:     true,
		title:      formatTitle(run.Project, run.Name, ""),
		subtitle:   subtitle,
		body:       body,
		agentID:    chatAgent,
		collapseID: "rekku-auto-" + cmp.Or(run.Run, run.Automation),
		threadID:   formatThreadID(run.Project),
		category:   category,
		request:    request,
	}
}

func (t pushTarget) notification(kind pushKind, now time.Time) Notification {
	if t.isAuto {
		return Notification{
			Title:      t.title,
			Subtitle:   t.subtitle,
			Body:       t.body,
			Agent:      t.agentID,
			CollapseID: t.collapseID,
			ThreadID:   t.threadID,
			Category:   t.category,
			Request:    t.request,
		}
	}
	return newNotification(kind, t.agent, t.detail, now)
}
