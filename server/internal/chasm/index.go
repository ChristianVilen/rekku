package chasm

import (
	"cmp"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"rekku/internal/protocol"
	"rekku/internal/redact"
)

const (
	keptToolImages = 1024
	// maxDraftPreview is the most characters of a draft in the agent list.
	maxDraftPreview = 120
)

// index holds the rows of Chasm's Index topic that make the lists for the phone.
type index struct {
	log         *onceLog
	sessions    map[string]session
	projects    map[string]project
	worktrees   map[worktreeKey]worktree
	profiles    map[string]profileRow
	automations map[string]automationRow
	// phase says whether chasmd takes actions. The Welcome of a connection
	// gives the first value, and the Daemon row each change.
	phase variant
	// loaded is true after the first snapshot.
	loaded bool
	// workspace gives the order of the agents. It is empty until its topic
	// arrives.
	workspace *workspace
	// jobs gives the previews of the agents. It is empty until its topic
	// arrives.
	jobs *jobs
	// ops are the operations on worktrees that run or stopped, by ID.
	ops map[string]worktreeOp
	// usage is how much of the owner's plans is used, from the Daemon row.
	usage []protocol.UsagePlan
	// phoneActions are the actions of the phone that can start an agent
	// (newAgent, continueChat, and handOver), and startedBy gives the action of
	// each agent that they started. Chasm does not mark such an agent, so both
	// stay when the rows go.
	phoneActions *recent[struct{}]
	startedBy    *recent[string]
	toolImages   *recent[toolImageRef]
	attachments  *keptAttachments
}

type profileRow struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
}

type automationRunRef struct {
	Automation string `json:"automation"`
	Run        string `json:"run"`
}

type chasmUsageLimit struct {
	ResetsAtMs int64 `json:"resets_at_ms"`
	Continues  bool  `json:"continues"`
}

type session struct {
	choices
	ID  string `json:"id"`
	Cwd string `json:"cwd"`
	// Parent is the ID of the agent that started this one.
	Parent         string            `json:"parent"`
	SideChatOf     *string           `json:"side_chat_of"`
	Role           variant           `json:"role"`
	RunOf          *automationRunRef `json:"run_of"`
	Project        string            `json:"project"`
	Profile        string            `json:"profile"`
	Worktree       *worktreeKey      `json:"worktree"`
	Title          string            `json:"title"`
	Status         variant           `json:"status"`
	Clock          variant           `json:"clock"`
	Attention      *attention        `json:"effective_attention"`
	OpenRequest    string            `json:"open_request"`
	OpenRequestIDs []requestID       `json:"open_request_ids"`
	UsageLimit     *chasmUsageLimit  `json:"usage_limit"`
	// Unseen means that the last turn has something that the owner has not
	// read.
	Unseen bool `json:"unseen"`
	// Disposition is Snoozed or Archived, or empty for an ordinary agent.
	Disposition    variant    `json:"disposition"`
	Subagents      []subagent `json:"subagents"`
	CreatedMs      int64      `json:"created_ms"`
	LastActivityMs int64      `json:"last_activity_ms"`
	// DraftPreview is the start of the draft.
	DraftPreview string `json:"draft_preview"`
	// Queued counts the prompts in the queue.
	Queued int `json:"queued"`
}

type subagent struct {
	Title         string `json:"title"`
	StartedMs     int64  `json:"started_ms"`
	NeedsApproval bool   `json:"needs_approval"`
}

type attention struct {
	Rank    variant `json:"rank"`
	Reason  variant `json:"reason"`
	CauseID string  `json:"cause_id"`
	CauseMs int64   `json:"cause_ms"`
}

type project struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Renamed string `json:"renamed"`
	Profile string `json:"profile"`
	// Root is the main checkout, or the folder of a project without git.
	Root         string `json:"root"`
	CommonGitDir string `json:"common_git_dir"`
	LastHarness  string `json:"last_harness"`
	Muted        bool   `json:"muted"`
	// Former are the worktrees that are gone.
	Former []struct {
		Path     string   `json:"path"`
		Sessions []string `json:"sessions"`
	} `json:"former"`
}

func (p project) displayName() string { return cmp.Or(p.Renamed, p.Name) }

func (p project) isRepository() bool { return p.CommonGitDir != "" }

type worktreeKey struct {
	Project string `json:"project"`
	Path    string `json:"path"`
}

type worktree struct {
	worktreeKey
	Branch string `json:"branch"`
	Main   bool   `json:"main"`
	Diff   struct {
		Added   int `json:"added"`
		Deleted int `json:"deleted"`
	} `json:"diff"`
	Uncommitted struct {
		Files int `json:"files"`
	} `json:"uncommitted"`
	Commits int `json:"commits"`
}

func newIndex(log *onceLog) *index {
	x := &index{
		log: log, workspace: newWorkspace(log), jobs: newJobs(log),
		phoneActions: newRecent[struct{}](keptActions), startedBy: newRecent[string](keptActions),
		toolImages: newRecent[toolImageRef](keptToolImages), attachments: newKeptAttachments(),
	}
	x.clear()
	return x
}

func (x *index) clear() {
	x.sessions = map[string]session{}
	x.projects = map[string]project{}
	x.worktrees = map[worktreeKey]worktree{}
	x.profiles = map[string]profileRow{}
	x.automations = map[string]automationRow{}
	x.ops = map[string]worktreeOp{}
	x.usage = []protocol.UsagePlan{}
}

// apply takes a message of the Index topic, and reports whether it can have
// changed the lists for the phone.
func (x *index) apply(msg variant) bool {
	var m topicMsg
	if err := decode(msg.body, &m); err != nil {
		x.log.skip("index message", msg.name)
		return false
	}
	switch msg.name {
	case "Snapshot":
		if m.Body.name != "Index" {
			return false
		}
		var body struct {
			Rows []variant `json:"rows"`
		}
		if err := decode(m.Body.body, &body); err != nil {
			x.log.skip("index message", "rows")
			return false
		}
		x.clear()
		x.loaded = true
		for _, row := range body.Rows {
			x.upsert(row)
		}
		return true
	case "Delta":
		return m.applyOps(x.log, "index op", x.upsert, x.remove)
	}
	return false
}

// applyOps gives each row of a Delta to upsert and each key to remove, and
// reports whether one of them made a change.
func (m topicMsg) applyOps(log *onceLog, what string, upsert, remove func(variant) bool) bool {
	changed := false
	for _, op := range m.Ops {
		var v variant
		_ = decode(op.body, &v)
		switch op.name {
		case "Upsert":
			changed = upsert(v) || changed
		case "Remove":
			changed = remove(v) || changed
		default:
			log.skip(what, op.name)
		}
	}
	return changed
}

func (x *index) upsert(row variant) bool {
	switch row.name {
	case "Session":
		var s session
		if decode(row.body, &s) != nil || s.ID == "" {
			x.log.skip("index row", row.name)
			return false
		}
		x.sessions[s.ID] = s
	case "Project":
		var p project
		if decode(row.body, &p) != nil || p.ID == "" {
			x.log.skip("index row", row.name)
			return false
		}
		x.projects[p.ID] = p
	case "Worktree":
		var w worktree
		if decode(row.body, &w) != nil || w.Path == "" {
			x.log.skip("index row", row.name)
			return false
		}
		x.worktrees[w.worktreeKey] = w
	case "Daemon":
		var d struct {
			Phase    variant        `json:"phase"`
			Usage    []harnessUsage `json:"usage"`
			Profiles []profileRow   `json:"profiles"`
		}
		if decode(row.body, &d) != nil || d.Phase.name == "" {
			x.log.skip("index row", row.name)
			return false
		}
		// The phase is not in the lists, so it does not count as a change.
		x.phase = d.Phase
		usage := usagePlans(d.Usage, x.log)
		profiles := make(map[string]profileRow, len(d.Profiles))
		for _, p := range d.Profiles {
			if p.ID != "" {
				profiles[p.ID] = p
			}
		}
		changed := !reflect.DeepEqual(x.usage, usage) || !reflect.DeepEqual(x.profiles, profiles)
		x.usage = usage
		x.profiles = profiles
		return changed
	case "Automation":
		var a automationRow
		if decode(row.body, &a) != nil || a.ID == "" {
			x.log.skip("index row", row.name)
			return false
		}
		x.automations[a.ID] = a
	case "WorktreeOp":
		var o worktreeOp
		if decode(row.body, &o) != nil || o.ID == "" {
			x.log.skip("index row", row.name)
			return false
		}
		if !o.stopped() {
			o.Log = nil
		}
		changed := !reflect.DeepEqual(x.ops[o.ID], o)
		x.ops[o.ID] = o
		return changed
	case "Terminal", "WorktreeMerge":
		return false
	default:
		x.log.skip("index row", row.name)
		return false
	}
	return true
}

func (x *index) remove(key variant) bool {
	var id struct {
		ID string `json:"id"`
		worktreeKey
	}
	if decode(key.body, &id) != nil {
		x.log.skip("index key", key.name)
		return false
	}
	switch key.name {
	case "Session":
		delete(x.sessions, id.ID)
	case "Project":
		delete(x.projects, id.ID)
	case "Worktree":
		delete(x.worktrees, id.worktreeKey)
	case "Automation":
		delete(x.automations, id.ID)
	case "WorktreeOp":
		delete(x.ops, id.ID)
	default:
		return false
	}
	return true
}

var harnessKinds = map[string]protocol.AgentKind{
	claudeHarness: protocol.KindClaude,
	agyHarness:    protocol.KindAgy,
}

func (s session) isOrdinary() bool {
	_, known := harnessKinds[s.Harness]
	return known && s.SideChatOf == nil && (s.Role.name == "" || s.Role.name == "Ordinary")
}

// forChat includes automation run chats in addition to ordinary sessions,
// excluding side chats.
func (s session) forChat() bool {
	_, known := harnessKinds[s.Harness]
	return known && s.SideChatOf == nil && s.Role.name != "SideChat"
}

func (s session) shown() bool {
	return s.isOrdinary() && s.Disposition.name != "Archived"
}

func (s session) shownForChat() bool {
	return s.forChat() && s.Disposition.name != "Archived"
}

func (x *index) profileOf(id string) *protocol.Profile {
	if len(x.profiles) <= 1 || id == "" {
		return nil
	}
	p, ok := x.profiles[id]
	if !ok {
		return nil
	}
	return &protocol.Profile{Label: p.Label, Color: p.Color}
}

// snooze reports whether the owner snoozed s, and until when. The time is nil
// for a snooze that has no end time. untilWoken means that only the owner ends
// it. Without both, it ends when the agent needs the owner.
func (s session) snooze() (snoozed bool, until *int64, untilWoken bool) {
	if s.Disposition.name != "Snoozed" {
		return false, nil, false
	}
	var disposition struct {
		Until variant `json:"until"`
	}
	_ = decode(s.Disposition.body, &disposition)
	switch disposition.Until.name {
	case "UntilWoken":
		return true, nil, true
	case "Deadline":
		var deadline struct {
			AtMs int64 `json:"at_ms"`
		}
		_ = decode(disposition.Until.body, &deadline)
		return true, optionalSeconds(deadline.AtMs), false
	}
	return true, nil, false
}

// hasOrArchived is has, but also for an archived agent.
func (x *index) hasOrArchived(agent string) bool {
	return x.sessions[agent].forChat()
}

func (x *index) has(agent string) bool {
	s, ok := x.sessions[agent]
	return ok && s.shownForChat()
}

// agents returns the agent list. byActivity orders the projects, and in each
// project the agents are in the order of Chasm's sidebar.
func (x *index) agents() []protocol.Agent {
	list := []protocol.Agent{}
	for _, c := range byActivity(x.cards(), time.Now()) {
		for _, s := range c.agents {
			if s.shown() {
				list = append(list, x.agent(s, c))
			}
		}
	}
	return list
}

func (x *index) agent(s session, c *card) protocol.Agent {
	w := x.worktrees[c.key]
	a := protocol.Agent{
		Agent:       s.ID,
		Project:     c.name,
		Profile:     x.profileOf(cmp.Or(s.Profile, x.projects[c.key.Project].Profile)),
		Worktree:    baseName(c.key.Path),
		Branch:      w.Branch,
		Title:       s.Title,
		Kind:        harnessKinds[s.Harness],
		Model:       s.Model,
		Uncommitted: w.Uncommitted.Files > 0,
		Commits:     w.Commits,
		Main:        w.Main,
		Added:       w.Diff.Added,
		Deleted:     w.Diff.Deleted,
		Muted:       x.projects[c.key.Project].Muted,
	}
	if c.known {
		a.ProjectID = c.project
	}
	for _, sub := range s.Subagents {
		a.Subagents = append(a.Subagents, protocol.Subagent{
			Title: sub.Title, Since: optionalSeconds(sub.StartedMs), Approval: sub.NeedsApproval,
		})
	}
	var sinceMs int64
	a.Status, a.Reason, sinceMs = s.status()
	a.Since = optionalSeconds(sinceMs)
	a.Snoozed, a.SnoozedUntil, a.SnoozedUntilWoken = s.snooze()
	if a.Status == protocol.AgentWaiting && isRequestReason(a.Reason) {
		if strings.TrimSpace(s.OpenRequest) != "" {
			a.OpenRequest = oneLine(redact.Sensitive(s.OpenRequest))
		}
		a.OpenRequestID = s.openRequestID()
	}
	if a.Status == protocol.AgentWaiting && a.Reason == protocol.ReasonRateLimited && s.Attention != nil {
		var rl struct {
			ResetsAtMs *int64 `json:"resets_at_ms"`
		}
		_ = decode(s.Attention.Reason.body, &rl)
		var resetsAtMs int64
		if rl.ResetsAtMs != nil && *rl.ResetsAtMs > 0 {
			resetsAtMs = *rl.ResetsAtMs
		}
		var continues bool
		if s.UsageLimit != nil && !a.Snoozed {
			if resetsAtMs <= 0 && s.UsageLimit.ResetsAtMs > 0 {
				resetsAtMs = s.UsageLimit.ResetsAtMs
			}
			continues = s.UsageLimit.Continues
		}
		if resetsAtMs > 0 {
			a.UsageLimit = &protocol.UsageLimit{
				ResetsAt:  optionalSeconds(resetsAtMs),
				Continues: continues,
			}
		}
	} else if s.UsageLimit != nil && s.UsageLimit.ResetsAtMs > 0 && !a.Snoozed {
		a.UsageLimit = &protocol.UsageLimit{
			ResetsAt:  optionalSeconds(s.UsageLimit.ResetsAtMs),
			Continues: s.UsageLimit.Continues,
		}
	}
	a.Previews = x.jobs.previews(s.ID, c.key)
	a.StartedBy, _ = x.startedBy.get(s.ID)
	a.Draft = cutRunes(strings.Join(strings.Fields(s.DraftPreview), " "), maxDraftPreview)
	a.StuckPrompts = s.stuckPrompts()
	return a
}

func isRequestReason(r protocol.AgentReason) bool {
	return r == protocol.ReasonApproval || r == protocol.ReasonQuestion || r == protocol.ReasonOther
}

func (s session) openRequestID() string {
	if len(s.OpenRequestIDs) == 0 {
		return ""
	}
	if s.Attention != nil {
		if rest, ok := strings.CutPrefix(s.Attention.CauseID, "req:"+s.ID+":"); ok && rest != "" {
			for _, id := range s.OpenRequestIDs {
				if id.Provider != "" && id.String() == rest {
					return rest
				}
			}
			return ""
		}
	}
	if len(s.OpenRequestIDs) == 1 && s.OpenRequestIDs[0].Provider != "" {
		return s.OpenRequestIDs[0].String()
	}
	return ""
}

// optionalSeconds converts Chasm's milliseconds, and returns nil for 0.
func optionalSeconds(ms int64) *int64 {
	if ms <= 0 {
		return nil
	}
	s := seconds(ms)
	return &s
}

func baseName(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

// status returns the highest-priority status that fits s, and its time in
// milliseconds, or 0.
func (s session) status() (protocol.AgentStatus, protocol.AgentReason, int64) {
	var clock struct {
		SinceMs int64 `json:"since_ms"`
	}
	_ = decode(s.Clock.body, &clock)

	finished := s.Attention != nil &&
		(s.Attention.Rank.name == "FinishedUnread" || s.Attention.Reason.name == "TurnCompleted")
	if s.Attention != nil && !finished {
		return protocol.AgentWaiting, reasonOf(s.Attention.Reason.name), cmp.Or(s.Attention.CauseMs, clock.SinceMs)
	}
	if s.working() {
		return protocol.AgentWorking, "", clock.SinceMs
	}
	if finished {
		return protocol.AgentDone, "", s.Attention.CauseMs
	}
	if s.Status.name == "New" {
		// The agent did nothing yet, and Chasm shows no time.
		return protocol.AgentIdle, "", 0
	}
	return protocol.AgentIdle, "", s.LastActivityMs
}

func (s session) working() bool {
	switch s.Status.name {
	case "Working":
		return true
	case "Blocked":
		// A turn waits on a request, and no attention means that the owner
		// snoozed the agent.
		return true
	}
	return s.starting()
}

// starting reports whether Chasm starts an agent that ended.
func (s session) starting() bool {
	if s.Status.name != "Ended" {
		return false
	}
	var ended struct {
		Starting bool `json:"starting"`
	}
	_ = decode(s.Status.body, &ended)
	return ended.Starting
}

func reasonOf(reason string) protocol.AgentReason {
	switch reason {
	case "Approval":
		return protocol.ReasonApproval
	case "Question":
		return protocol.ReasonQuestion
	case "TurnFailed":
		return protocol.ReasonTurnFailed
	case "RunLost", "SpawnFailed":
		return protocol.ReasonRunLost
	case "RateLimited":
		return protocol.ReasonRateLimited
	case "SignedOut":
		return protocol.ReasonSignedOut
	case "SetupStopped":
		return protocol.ReasonSetupStopped
	}
	return protocol.ReasonOther
}

func (x *index) title(id string) string {
	return x.sessions[id].Title
}
