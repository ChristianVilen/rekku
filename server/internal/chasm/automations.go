package chasm

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"rekku/internal/protocol"
	"rekku/internal/redact"
)

const folderGoneCode = "folder_gone"

type automationRow struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Project   string             `json:"project"`
	Profile   string             `json:"profile"`
	Harness   string             `json:"harness"`
	CreatedMs int64              `json:"created_ms"`
	Paused    variant            `json:"paused"`
	Failing   *automationFailing `json:"failing"`
	Latest    *automationRunRow  `json:"latest"`
	Waiting   []automationRunRow `json:"waiting"`
	Finding   *automationRunRow  `json:"finding"`
}

type automationFailing struct {
	Code    string            `json:"code"`
	SinceMs int64             `json:"since_ms"`
	Run     *automationRunRow `json:"run"`
	Times   int               `json:"times"`
	// Seen means that the owner opened a run of this failure.
	Seen bool `json:"seen"`
}

type automationRunRow struct {
	ID      string  `json:"id"`
	BegunMs int64   `json:"begun_ms"`
	Session string  `json:"session"`
	Outcome variant `json:"outcome"`
	EndedMs int64   `json:"ended_ms"`
	Left    variant `json:"left"`
	Waits   bool    `json:"waits"`
	Seen    bool    `json:"seen"`
}

func (r automationRunRow) atMs() int64 {
	return cmp.Or(r.EndedMs, r.BegunMs)
}

func (r automationRunRow) reported() (kind, text string, ok bool) {
	if r.Outcome.name != "Reported" {
		return "", "", false
	}
	var body struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	_ = decode(r.Outcome.body, &body)
	return body.Kind, body.Text, true
}

func (r automationRunRow) failed() (code, message string, ok bool) {
	if r.Outcome.name != "Failed" {
		return "", "", false
	}
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = decode(r.Outcome.body, &body)
	return body.Code, body.Message, true
}

func (r automationRunRow) failureCode() string {
	if code, _, ok := r.failed(); ok {
		return code
	}
	if kind, _, ok := r.reported(); ok && kind == "Unable" {
		return "unable"
	}
	return ""
}

func (r automationRunRow) isFailed() bool {
	if r.Outcome.name == "Failed" {
		return true
	}
	kind, _, ok := r.reported()
	return ok && kind == "Unable"
}

func (r automationRunRow) isFinding() bool {
	kind, _, ok := r.reported()
	return ok && kind == "Attention"
}

func (r automationRunRow) hasLeft() bool {
	return r.Left.name == "Changes" || r.Left.name == "Unknown"
}

func (r automationRunRow) leftSummary() (summary, detail string) {
	switch r.Left.name {
	case "Changes":
		var c struct {
			Files   int `json:"files"`
			Commits int `json:"commits"`
		}
		_ = decode(r.Left.body, &c)
		switch {
		case c.Files > 0 && c.Commits > 0:
			return fmt.Sprintf("Left %s and %s", plural(c.Files, "changed file", "changed files"), plural(c.Commits, "commit", "commits")), ""
		case c.Files > 0:
			return fmt.Sprintf("Left %s", plural(c.Files, "changed file", "changed files")), ""
		case c.Commits > 0:
			return fmt.Sprintf("Left %s", plural(c.Commits, "commit", "commits")), ""
		default:
			return "Left changes to review", ""
		}
	case "Unknown":
		var u struct {
			Reason string `json:"reason"`
		}
		_ = decode(r.Left.body, &u)
		return "Left changes to review", strings.TrimSpace(u.Reason)
	}
	return "", ""
}

func plural(n int, singular, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (a automationRow) folderBack() bool {
	return a.Failing == nil && a.Latest != nil && a.Latest.failureCode() == folderGoneCode
}

func (a automationRow) waitingRuns() []automationRunRow {
	var out []automationRunRow
	if a.Latest != nil && a.Latest.Waits {
		out = append(out, *a.Latest)
	}
	out = append(out, a.Waiting...)
	return out
}

func automationKindPriority(k protocol.AutomationState) int {
	switch k {
	case protocol.AutomationAsks:
		return 0
	case protocol.AutomationFailed:
		return 1
	case protocol.AutomationWorking:
		return 2
	case protocol.AutomationChanges:
		return 3
	case protocol.AutomationFinding:
		return 4
	default:
		return 5
	}
}

var automationWaitingSummaries = map[protocol.AgentReason]string{
	protocol.ReasonApproval:     "Needs your approval",
	protocol.ReasonQuestion:     "Has a question",
	protocol.ReasonTurnFailed:   "The last turn failed",
	protocol.ReasonRunLost:      "Stopped unexpectedly",
	protocol.ReasonRateLimited:  "Rate limit reached",
	protocol.ReasonSignedOut:    "Needs a new sign-in",
	protocol.ReasonSetupStopped: "The setup stopped",
}

type automationRunKey struct {
	automation string
	run        string
}

type liveAutomationChat struct {
	runID   string
	agent   protocol.Agent
	sinceMs int64
}

type automationBuilder struct {
	x           *index
	seats       map[string]seat
	former      map[string]worktreeKey
	sessByRun   map[automationRunKey]session
	chatsByAuto map[string][]session
	entries     map[automationRunKey]protocol.AutomationRun
}

type autoRowCtx struct {
	b            *automationBuilder
	row          automationRow
	harnessKnown bool
	projName     string
	projID       string
	muted        bool
	profile      *protocol.Profile
}

func (x *index) automationsList() []protocol.AutomationRun {
	if len(x.automations) == 0 {
		return []protocol.AutomationRun{}
	}
	b := &automationBuilder{
		x:           x,
		seats:       x.workspace.seats(),
		former:      x.formerWorktrees(),
		sessByRun:   map[automationRunKey]session{},
		chatsByAuto: map[string][]session{},
		entries:     map[automationRunKey]protocol.AutomationRun{},
	}
	for _, s := range x.sessions {
		if !s.shownForChat() || s.RunOf == nil {
			continue
		}
		k := automationRunKey{s.RunOf.Automation, s.RunOf.Run}
		b.sessByRun[k] = s
		b.chatsByAuto[s.RunOf.Automation] = append(b.chatsByAuto[s.RunOf.Automation], s)
	}
	for _, row := range x.automations {
		b.addRow(row)
	}
	list := slices.Collect(maps.Values(b.entries))
	if list == nil {
		return []protocol.AutomationRun{}
	}
	slices.SortFunc(list, compareAutomationRuns)
	return list
}

func (b *automationBuilder) add(item protocol.AutomationRun) {
	k := automationRunKey{item.Automation, item.Run}
	if old, ok := b.entries[k]; ok && automationKindPriority(old.Kind) <= automationKindPriority(item.Kind) {
		return
	}
	b.entries[k] = item
}

func (b *automationBuilder) addRow(row automationRow) {
	_, harnessKnown := harnessKinds[row.Harness]
	proj, projKnown := b.x.projects[row.Project]
	projID := ""
	if projKnown {
		projID = proj.ID
	}
	rc := &autoRowCtx{
		b:            b,
		row:          row,
		harnessKnown: harnessKnown,
		projName:     proj.displayName(),
		projID:       projID,
		muted:        proj.Muted,
		profile:      b.x.profileOf(cmp.Or(row.Profile, proj.Profile)),
	}
	liveChats := rc.collectLiveChats()
	rc.addAsks(liveChats)
	rc.addFailed()
	rc.addWorking(liveChats)
	waitingIDs := rc.addChanges()
	rc.addFinding(row.Latest, waitingIDs)
	rc.addFinding(row.Finding, waitingIDs)
	rc.addDoneChats(liveChats)
}

func (rc *autoRowCtx) buildChat(s session) *protocol.Agent {
	a := rc.b.x.agentOf(s, rc.b.seats, rc.b.former)
	if a.Title == "" {
		a.Title = rc.row.Name
	}
	if a.Project == "" {
		a.Project = rc.projName
	}
	if a.ProjectID == "" {
		a.ProjectID = rc.projID
	}
	if a.Profile == nil {
		a.Profile = rc.profile
	}
	a.Muted = a.Muted || rc.muted
	return &a
}

func (rc *autoRowCtx) chatForRun(r *automationRunRow) *protocol.Agent {
	if r == nil {
		return nil
	}
	if r.Session != "" {
		if s, ok := rc.b.x.sessions[r.Session]; ok && s.shownForChat() {
			return rc.buildChat(s)
		}
	}
	if s, ok := rc.b.sessByRun[automationRunKey{rc.row.ID, r.ID}]; ok {
		return rc.buildChat(s)
	}
	return nil
}

func (rc *autoRowCtx) makeRun(runID string, kind protocol.AutomationState, summary, detail string, atMs int64, seen bool, chat *protocol.Agent) protocol.AutomationRun {
	pName := rc.projName
	if pName == "" && chat != nil {
		pName = chat.Project
	}
	return protocol.AutomationRun{
		Automation: rc.row.ID,
		Run:        runID,
		Name:       rc.row.Name,
		Project:    pName,
		ProjectID:  rc.projID,
		Profile:    rc.profile,
		Kind:       kind,
		Summary:    summary,
		Detail:     detail,
		At:         optionalSeconds(atMs),
		Seen:       seen,
		Chat:       chat,
		Muted:      rc.muted,
	}
}

func (rc *autoRowCtx) collectLiveChats() []liveAutomationChat {
	var liveChats []liveAutomationChat
	seenSess := map[string]bool{}
	appendChat := func(runID string, s session) {
		if s.Disposition.name == "Snoozed" {
			return
		}
		seenSess[s.ID] = true
		status, _, sinceMs := s.status()
		if status == protocol.AgentIdle {
			return
		}
		liveChats = append(liveChats, liveAutomationChat{
			runID:   runID,
			agent:   *rc.buildChat(s),
			sinceMs: sinceMs,
		})
	}
	for _, s := range rc.b.chatsByAuto[rc.row.ID] {
		appendChat(s.RunOf.Run, s)
	}
	if rc.row.Latest != nil && rc.row.Latest.Session != "" && !seenSess[rc.row.Latest.Session] {
		if s, ok := rc.b.x.sessions[rc.row.Latest.Session]; ok && s.shownForChat() {
			appendChat(rc.row.Latest.ID, s)
		}
	}
	return liveChats
}

func (rc *autoRowCtx) addAsks(liveChats []liveAutomationChat) {
	for _, lc := range liveChats {
		if lc.agent.Status != protocol.AgentWaiting {
			continue
		}
		summary := lc.agent.OpenRequest
		if summary == "" {
			summary = cmp.Or(automationWaitingSummaries[lc.agent.Reason], "Waiting for your input")
		}
		chat := lc.agent
		rc.b.add(rc.makeRun(lc.runID, protocol.AutomationAsks, summary, "", lc.sinceMs, false, &chat))
	}
}

func (rc *autoRowCtx) addFailed() {
	gone := rc.row.Paused.name == "FolderGone"
	var failedRun *automationRunRow
	if rc.row.Failing != nil && rc.row.Failing.Run != nil {
		failedRun = rc.row.Failing.Run
	} else if rc.row.Latest != nil && rc.row.Latest.isFailed() && !rc.row.folderBack() {
		failedRun = rc.row.Latest
	}
	if !gone && rc.row.Failing == nil && failedRun == nil {
		return
	}
	fr := failedRun
	if fr == nil {
		fr = rc.row.Latest
	}
	chat := rc.chatForRun(fr)
	if !rc.harnessKnown && chat == nil {
		return
	}
	runID, seen := "", false
	var atMs int64
	switch {
	case fr != nil:
		runID, seen, atMs = fr.ID, fr.Seen, fr.atMs()
	case rc.row.Failing != nil:
		atMs = cmp.Or(rc.row.Failing.SinceMs, rc.row.CreatedMs)
	default:
		atMs = rc.row.CreatedMs
	}
	// Chasm's since_ms is the end of the first failed run, so atMs gives the
	// same ID while there is only one.
	sinceMs := atMs
	if rc.row.Failing != nil {
		seen = seen || rc.row.Failing.Seen
		sinceMs = cmp.Or(rc.row.Failing.SinceMs, atMs)
	}
	summary, detail := failureSummary(rc.row, fr, gone)
	if chat != nil {
		detail = ""
	}
	run := rc.makeRun(runID, protocol.AutomationFailed, summary, detail, atMs, seen, chat)
	run.FailureID = fmt.Sprintf("%s:%d", rc.row.ID, sinceMs)
	rc.b.add(run)
}

func (rc *autoRowCtx) addWorking(liveChats []liveAutomationChat) {
	for _, lc := range liveChats {
		if lc.agent.Status != protocol.AgentWorking {
			continue
		}
		sinceMs := lc.sinceMs
		if sinceMs == 0 && rc.row.Latest != nil && rc.row.Latest.ID == lc.runID {
			sinceMs = rc.row.Latest.BegunMs
		}
		chat := lc.agent
		rc.b.add(rc.makeRun(lc.runID, protocol.AutomationWorking, "Working", "", sinceMs, false, &chat))
	}
}

func (rc *autoRowCtx) addChanges() map[string]bool {
	waitingRuns := rc.row.waitingRuns()
	waitingIDs := map[string]bool{}
	for i := range waitingRuns {
		r := &waitingRuns[i]
		if !r.hasLeft() {
			continue
		}
		waitingIDs[r.ID] = true
		chat := rc.chatForRun(r)
		if !rc.harnessKnown && chat == nil {
			continue
		}
		summary, detail := r.leftSummary()
		if chat != nil {
			detail = ""
		}
		rc.b.add(rc.makeRun(r.ID, protocol.AutomationChanges, summary, detail, r.atMs(), r.Seen, chat))
	}
	return waitingIDs
}

func (rc *autoRowCtx) addFinding(r *automationRunRow, waitingIDs map[string]bool) {
	if r == nil || r.Seen || waitingIDs[r.ID] {
		return
	}
	if !r.isFinding() && !r.hasLeft() {
		return
	}
	chat := rc.chatForRun(r)
	if !rc.harnessKnown && chat == nil {
		return
	}
	_, reportedText, _ := r.reported()
	leftSum, leftDetail := r.leftSummary()
	summary := oneLine(redact.Sensitive(cmp.Or(strings.TrimSpace(reportedText), leftSum, "Finished")))
	detail := ""
	if chat == nil {
		detail = cutRunes(cmp.Or(strings.TrimSpace(reportedText), leftDetail), maxSetupMessage)
	}
	rc.b.add(rc.makeRun(r.ID, protocol.AutomationFinding, summary, detail, r.atMs(), false, chat))
}

func (rc *autoRowCtx) addDoneChats(liveChats []liveAutomationChat) {
	for _, lc := range liveChats {
		if lc.agent.Status != protocol.AgentDone {
			continue
		}
		chat := lc.agent
		rc.b.add(rc.makeRun(lc.runID, protocol.AutomationFinding, "Finished", "", lc.sinceMs, false, &chat))
	}
}

func failureSummary(row automationRow, fr *automationRunRow, gone bool) (summary, detail string) {
	if gone {
		var fg struct {
			Path string `json:"path"`
		}
		_ = decode(row.Paused.body, &fg)
		return "Folder is gone", fg.Path
	}
	times := 0
	if row.Failing != nil {
		times = row.Failing.Times
	}
	if fr != nil {
		var how, why string
		if kind, text, ok := fr.reported(); ok && kind == "Unable" {
			how, why = "Couldn't check", strings.TrimSpace(text)
		} else if _, msg, ok := fr.failed(); ok {
			if fr.Session == "" {
				how, why = "Couldn't start", strings.TrimSpace(msg)
			} else {
				how, why = "Failed", strings.TrimSpace(strings.TrimPrefix(msg, "it "))
			}
		}
		if how != "" {
			prefix := how
			if times >= 2 {
				prefix = fmt.Sprintf("%s %d times", how, times)
			}
			if why != "" {
				// The push package redacts the summary again, but by then a
				// secret at the limit is cut.
				summary = cutRunes(prefix+": "+oneLine(redact.Sensitive(why)), maxSummary)
				detail = cutRunes(why, maxSetupMessage)
			} else {
				summary = prefix
			}
			return summary, detail
		}
	}
	prefix := "Failed"
	if times >= 2 {
		prefix = fmt.Sprintf("Failed %d times", times)
	}
	if row.Failing != nil && row.Failing.Code != "" {
		return cutRunes(prefix+": "+row.Failing.Code, maxSummary), ""
	}
	return prefix, ""
}

func compareAutomationRuns(a, b protocol.AutomationRun) int {
	atVal := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	return cmp.Or(
		cmp.Compare(automationKindPriority(a.Kind), automationKindPriority(b.Kind)),
		cmp.Compare(atVal(b.At), atVal(a.At)),
		cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		cmp.Compare(a.Name, b.Name),
		cmp.Compare(a.Automation, b.Automation),
		cmp.Compare(a.Run, b.Run),
	)
}
