package chasm

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"rekku/internal/protocol"
)

// Error is a failure that the phone gets as an error message.
type Error struct {
	Code    protocol.ErrorCode
	Message string
	// Raw is true when Message embeds unvetted text from Chasm or a provider.
	Raw bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func badMessage(message string) *Error {
	return &Error{Code: protocol.ErrorBadMessage, Message: message}
}

func outdated(message string) *Error {
	return &Error{Code: protocol.ErrorOutdated, Message: message}
}

func unavailable(message string) *Error {
	return &Error{Code: protocol.ErrorChasmUnavailable, Message: message}
}

// ulid matches the only form that Chasm accepts. The first character is at
// most 7, because a ULID has 128 bits.
var ulid = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)

// pending is an action of the phone in Chasm's form.
//
// Chasm runs an action ID one time, and refuses the same ID with another
// payload. So the payload comes from the message alone, and a retry makes the
// same one. An answer, and the resend and discard of a queued prompt, need the
// live state, a text with attachments needs the kept ones, a new agent in the
// main checkout needs the path of the project, and the agent that continues a
// past chat needs the folder of the chat. They have fromLive, fromKept,
// fromProject, or past, and the client keeps their payload for a retry.
type pending struct {
	id          string
	on          actionTarget
	agent       string // for onAgent
	project     string // for onProject
	payload     json.RawMessage
	fromLive    func(*live) (json.RawMessage, error)
	fromKept    func(*keptAttachments) (json.RawMessage, error)
	fromProject func(project) json.RawMessage
	past        PastChat // for onHistory
	// needsGit means that the project must be a git repository.
	needsGit bool
	// archivedToo means that the action can be for an archived agent, which is
	// not in the agent list. An archive and a handover have it for their retry:
	// the agent can be archived by then, and Chasm still returns the result of
	// the first try.
	archivedToo bool
	// savesDraft means that the phone needs the new revision. ofEdit means
	// that the text is an edit of a queued prompt.
	savesDraft, ofEdit bool
	// namesAgent means that the phone needs the agent that the result names.
	namesAgent bool
	// unsupported, if set, is the text for Chasm's rejection Unsupported.
	unsupported string
}

// actionTarget is what an action changes.
type actionTarget int

const (
	onAgent actionTarget = iota
	onProject
	onSetup
	onAutomation
	onHistory
)

var (
	errUnknownProject = &Error{Code: protocol.ErrorUnknownProject, Message: "This project does not exist any more."}
	errEditID         = badMessage("The ID of the edit is not valid.")
)

// maxTitle is the most characters of a title. Chasm would cut a longer one.
const maxTitle = 200

type target struct {
	Session string `json:"session"`
}

type requestTarget struct {
	target
	Request requestID `json:"request"`
}

type answerPayload struct {
	Question string   `json:"question"`
	Labels   []string `json:"labels"`
	Text     string   `json:"text,omitempty"`
}

// newPending converts an action message. It fails with bad_message.
func newPending(msg protocol.ClientMessage) (*pending, error) {
	var p *pending
	var err error
	switch m := msg.(type) {
	case protocol.Prompt:
		mode := map[protocol.PromptMode]string{protocol.ModeSteer: "Steer", protocol.ModeQueue: "Queue"}[m.Mode]
		if mode == "" {
			return nil, badMessage("The mode of the prompt is not steer or queue.")
		}
		p = &pending{id: m.Action, agent: m.Agent}
		err = p.attach(ofDraft, m.Images, m.Files, func(list []json.RawMessage) json.RawMessage {
			return action("Send", struct {
				target
				Text        string            `json:"text"`
				Attachments []json.RawMessage `json:"attachments,omitempty"`
				Mode        string            `json:"mode"`
			}{target{m.Agent}, m.Text, list, mode})
		})
	case protocol.SaveDraft:
		p, err = pendingSaveDraft(m)
	case protocol.FinishEdit:
		p, err = pendingFinishEdit(m)
	case protocol.CancelEdit:
		if !ulid.MatchString(m.Edit) {
			return nil, errEditID
		}
		p = &pending{id: m.Action, agent: m.Agent, ofEdit: true, payload: action("CancelQueuedEdit", struct {
			target
			Edit string `json:"edit"`
		}{target{m.Agent}, m.Edit})}
	case protocol.QueuedChange:
		p, err = pendingQueued(m)
	case protocol.Approve:
		name := "Approve"
		if m.Always {
			name = "ApproveAlways"
		}
		p = &pending{id: m.Action, agent: m.Agent}
		var req requestTarget
		req, err = newRequestTarget(m.Agent, m.Request)
		p.payload = action(name, req)
	case protocol.Deny:
		p = &pending{id: m.Action, agent: m.Agent}
		var req requestTarget
		req, err = newRequestTarget(m.Agent, m.Request)
		p.payload = action("Deny", struct {
			requestTarget
			Message string `json:"message,omitempty"`
		}{req, m.Reason})
	case protocol.Answer:
		p, err = pendingAnswer(m)
	case protocol.Interrupt:
		p, err = pendingTurn("Interrupt", m.Action, m.Agent, m.Turn)
	case protocol.MarkSeen:
		p, err = pendingTurn("MarkSeen", m.Action, m.Agent, m.Turn)
	case protocol.MarkAutomationSeen:
		if !ulid.MatchString(m.Run) {
			return nil, badMessage("The automation run ID is not valid.")
		}
		p = &pending{id: m.Action, on: onAutomation, payload: action("MarkAutomationRunSeen", struct {
			Run string `json:"run"`
		}{m.Run})}
	case protocol.Snooze:
		p, err = pendingSnooze(m)
	case protocol.Wake:
		p = &pending{id: m.Action, agent: m.Agent, payload: action("Wake", target{m.Agent})}
	case protocol.Archive:
		p = &pending{id: m.Action, agent: m.Agent, payload: action("Archive", target{m.Agent}), archivedToo: true}
	case protocol.Unarchive:
		if !ulid.MatchString(m.Archive) {
			return nil, badMessage("The ID of the archive action is not valid.")
		}
		p = &pending{id: m.Action, agent: m.Agent, archivedToo: true, payload: action("UndoArchive", struct {
			target
			Archive string `json:"archive"`
		}{target{m.Agent}, m.Archive})}
	case protocol.RestoreChat:
		p = &pending{id: m.Action, agent: m.Agent, payload: action("Restore", target{m.Agent}), archivedToo: true}
	case protocol.ContinueChat:
		p = &pending{id: m.Action, on: onHistory, namesAgent: true}
		p.past, err = parsePastChat(m.Chat)
	case protocol.HandOver:
		p, err = pendingHandOver(m)
	case protocol.Rename:
		if utf8.RuneCountInString(m.Title) > maxTitle {
			return nil, badMessage(fmt.Sprintf("The title is longer than %d characters.", maxTitle))
		}
		p = &pending{id: m.Action, agent: m.Agent, payload: action("RenameSession", struct {
			target
			Title string `json:"title"`
		}{target{m.Agent}, m.Title})}
	case protocol.SetModel:
		if strings.TrimSpace(m.Model) == "" {
			return nil, badMessage("The model is empty.")
		}
		p = &pending{id: m.Action, agent: m.Agent, unsupported: "The agent does not offer this model.", payload: action("SetModel", struct {
			target
			Model string `json:"model"`
		}{target{m.Agent}, m.Model})}
	case protocol.SetEffort:
		if strings.TrimSpace(m.Effort) == "" {
			return nil, badMessage("The effort is empty.")
		}
		p = &pending{id: m.Action, agent: m.Agent, unsupported: "The model of the agent does not offer this effort.", payload: action("SetEffort", struct {
			target
			Effort string `json:"effort"`
		}{target{m.Agent}, m.Effort})}
	case protocol.SetMode:
		mode := modeActions[m.Mode]
		if mode == "" {
			return nil, badMessage("The server does not know this mode.")
		}
		p = &pending{id: m.Action, agent: m.Agent, unsupported: "This agent does not have this mode.", payload: action("SetMode", struct {
			target
			Mode string `json:"mode"`
		}{target{m.Agent}, mode})}
	case protocol.StopTask:
		task, taskErr := parseTaskID(m.Task)
		if taskErr != nil {
			return nil, badMessage("The task ID is not valid.")
		}
		p = &pending{id: m.Action, agent: m.Agent, unsupported: "This agent cannot stop one task.", payload: action("StopTask", struct {
			target
			taskID
		}{target{m.Agent}, task})}
	case protocol.NewAgent:
		p, err = pendingNewAgent(m)
	case protocol.SetupChange:
		p, err = pendingSetup(m)
	default:
		return nil, badMessage("The message is not an action.")
	}
	if err != nil {
		return nil, err
	}
	if !ulid.MatchString(p.id) {
		return nil, badMessage("The action ID is not a ULID.")
	}
	return p, nil
}

func newRequestTarget(agent, request string) (requestTarget, error) {
	id, err := parseRequestID(request)
	if err != nil {
		return requestTarget{}, badMessage("The request ID is not valid.")
	}
	return requestTarget{target{agent}, id}, nil
}

func pendingTurn(name, id, agent, turn string) (*pending, error) {
	t, err := parseTurnID(turn)
	if err != nil {
		return nil, badMessage("The turn ID is not valid.")
	}
	return &pending{id: id, agent: agent, payload: action(name, struct {
		target
		Turn turnID `json:"turn"`
	}{target{agent}, t})}, nil
}

func pendingSnooze(m protocol.Snooze) (*pending, error) {
	until := map[string]any{"UntilNeeded": struct{}{}}
	if m.Until != nil {
		if *m.Until <= 0 {
			return nil, badMessage("The end of the snooze is not a valid time.")
		}
		until = map[string]any{"Deadline": map[string]int64{"at_ms": *m.Until * 1000}}
	}
	return &pending{id: m.Action, agent: m.Agent, payload: action("Snooze", struct {
		target
		Until any `json:"until"`
	}{target{m.Agent}, until})}, nil
}

func pendingQueued(m protocol.QueuedChange) (*pending, error) {
	if !ulid.MatchString(m.Prompt) {
		return nil, badMessage("The prompt ID is not valid.")
	}
	p := &pending{id: m.Action, agent: m.Agent}
	byPrompt := func(name string) json.RawMessage {
		return action(name, struct {
			target
			Prompt string `json:"prompt"`
		}{target{m.Agent}, m.Prompt})
	}
	// Chasm finds an undelivered prompt by the intent ID of its outbox entry,
	// not by its action ID.
	byIntent := func(name string) func(*live) (json.RawMessage, error) {
		return func(l *live) (json.RawMessage, error) {
			intent, ok := l.intent(m.Prompt)
			if !ok {
				return nil, outdated("This prompt does not wait any more.")
			}
			return action(name, struct {
				target
				IntentID string `json:"intent_id"`
			}{target{m.Agent}, intent}), nil
		}
	}
	switch m.Do {
	case protocol.DoSendNow:
		p.payload = byPrompt("SendQueuedNow")
	case protocol.DoRemove:
		p.payload = byPrompt("RemoveQueued")
	case protocol.DoEdit:
		p.payload = byPrompt("EditQueued")
		p.unsupported = "The Mac cannot edit this prompt."
	case protocol.DoResend:
		p.fromLive = byIntent("Resend")
	case protocol.DoDiscard:
		p.fromLive = byIntent("Discard")
	default:
		return nil, badMessage("The server does not know this change of a prompt.")
	}
	return p, nil
}

func pendingAnswer(m protocol.Answer) (*pending, error) {
	req, err := newRequestTarget(m.Agent, m.Request)
	if err != nil {
		return nil, err
	}
	build := func(l *live) (json.RawMessage, error) {
		open, ok := l.openRequest(req.Request)
		if !ok {
			return nil, outdated("This question is not open any more.")
		}
		questions := open.questions()
		if len(questions) != len(m.Answers) {
			if len(questions) > 1 && len(m.Answers) == 1 {
				return nil, &Error{Code: protocol.ErrorRejected, Message: "This question has multiple parts. Open Rekku to answer it."}
			}
			return nil, badMessage("The number of answers is not the number of questions.")
		}
		answers := make([]answerPayload, len(questions))
		for i, q := range questions {
			labels := m.Answers[i].Labels
			if labels == nil {
				labels = []string{}
			}
			answers[i] = answerPayload{Question: q.Question, Labels: labels, Text: m.Answers[i].Text}
		}
		return action("Answer", struct {
			requestTarget
			Answers []answerPayload `json:"answers"`
		}{req, answers}), nil
	}
	return &pending{id: m.Action, agent: m.Agent, fromLive: build}, nil
}

func pendingNewAgent(m protocol.NewAgent) (*pending, error) {
	harness, err := harnessOf(m.Kind)
	if err != nil {
		return nil, err
	}
	p := &pending{id: m.Action, on: onProject, project: m.Project}
	blank := strings.TrimSpace(m.Text) == ""
	switch m.Place {
	case protocol.PlaceMain:
		if m.Text != "" || len(m.Images) > 0 {
			return nil, badMessage("Only an agent in a new worktree takes its first prompt with this message.")
		}
		if m.Model != "" || m.Effort != "" {
			return nil, badMessage("Only an agent in a new worktree takes its model and its effort with this message.")
		}
		p.fromProject = func(to project) json.RawMessage {
			return action("NewSession", struct {
				Cwd     string `json:"cwd"`
				Harness string `json:"harness"`
			}{to.Root, harness})
		}
	case protocol.PlaceWorktree:
		if blank && len(m.Images) == 0 {
			return nil, badMessage("The prompt is empty.")
		}
		files, err := newAttachments(m.Images)
		if err != nil {
			return nil, err
		}
		text := m.Text
		if blank {
			text = ""
		}
		p.needsGit = true
		// Chasm names the branch, because the name is empty.
		p.payload = action("CreateWorktree", struct {
			Project     string       `json:"project"`
			Name        string       `json:"name"`
			Prompt      string       `json:"prompt,omitempty"`
			Attachments []attachment `json:"attachments,omitempty"`
			Agent       bool         `json:"agent"`
			Harness     string       `json:"harness"`
			Model       string       `json:"model,omitempty"`
			Effort      string       `json:"effort,omitempty"`
		}{m.Project, "", text, files, true, harness, m.Model, m.Effort})
	default:
		return nil, badMessage("The place of the new agent is not worktree or main.")
	}
	return p, nil
}

func pendingHandOver(m protocol.HandOver) (*pending, error) {
	harness, err := harnessOf(m.To)
	if err != nil {
		return nil, err
	}
	return &pending{id: m.Action, agent: m.Agent, archivedToo: true, namesAgent: true, payload: action("HandOver", struct {
		target
		To string `json:"to"`
	}{target{m.Agent}, harness})}, nil
}

// harnessOf returns Chasm's name for a kind of agent.
func harnessOf(kind protocol.AgentKind) (string, error) {
	for name, k := range harnessKinds {
		if k == kind {
			return name, nil
		}
	}
	return "", badMessage("The server cannot start an agent of this kind.")
}

func pendingSetup(m protocol.SetupChange) (*pending, error) {
	name := map[protocol.SetupDo]string{
		protocol.SetupRetry:   "RetryWorktreeOp",
		protocol.SetupSkip:    "ContinueWorktreeOp",
		protocol.SetupStop:    "StopWorktreeOp",
		protocol.SetupDismiss: "DismissWorktreeOp",
	}[m.Do]
	if name == "" {
		return nil, badMessage("The server does not know this change of a setup.")
	}
	if !ulid.MatchString(m.Setup) || !ulid.MatchString(m.Attempt) {
		return nil, badMessage("The ID of the setup or of its attempt is not valid.")
	}
	return &pending{id: m.Action, on: onSetup, payload: action(name, struct {
		Op      string `json:"op"`
		Attempt string `json:"attempt"`
	}{m.Setup, m.Attempt})}, nil
}

func action(name string, body any) json.RawMessage {
	return encode(map[string]any{name: body})
}

// encode never fails: it gets only types of this package and values decoded
// from JSON.
func encode(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimSpace(b.Bytes())
}

// rejection returns the error for a refusal by Chasm. Some reasons have another
// text for this action.
func (p *pending) rejection(reason variant) *Error {
	switch {
	case p.on == onProject && reason.name == "NotFound":
		return errUnknownProject
	case p.on == onHistory && reason.name == "NotFound":
		return errFolderGone
	case p.on == onSetup && reason.name == "Unsupported":
		return &Error{Code: protocol.ErrorRejected, Message: "This setup cannot do this."}
	case p.unsupported != "" && reason.name == "Unsupported":
		return &Error{Code: protocol.ErrorRejected, Message: p.unsupported}
	case p.ofEdit && reason.name == "DraftConflict":
		return &Error{Code: protocol.ErrorDraftConflict, Message: "This edit changed on the Mac."}
	}
	return rejection(reason)
}

// unavailableText says why Chasm cannot start an agent.
func unavailableText(body json.RawMessage) string {
	var harness struct {
		Harness string `json:"harness"`
		Reason  string `json:"reason"`
	}
	_ = decode(body, &harness)
	name := map[string]string{claudeHarness: "Claude Code", agyHarness: "Antigravity"}[harness.Harness]
	text := "The Mac cannot start " + cmp.Or(name, "this agent")
	if harness.Reason != "" {
		text += ": " + harness.Reason
	}
	return sentence(text)
}

func rejection(reason variant) *Error {
	switch reason.name {
	case "NotReady", "InProgress":
		return unavailable("Chasm is busy. Try again in a moment.")
	case "DaemonFailed":
		return unavailable("Chasm has a problem on the Mac and takes no actions.")
	case "StopPending":
		return unavailable("Chasm is stopping this agent. Try again in a moment.")
	case "NotFound":
		return outdated("This is not there any more.")
	case "AlreadyResolved":
		return outdated("This is already done, or it changed in the meantime.")
	case "Expired":
		return outdated("It is too late for this.")
	case "NotCurrentTurn", "StaleRun":
		return outdated("This turn does not run any more.")
	case "TaskNotRunning":
		return outdated("This task does not run any more.")
	case "Archived":
		return &Error{Code: protocol.ErrorUnknownAgent, Message: "This agent is archived."}
	case "DraftConflict":
		return &Error{Code: protocol.ErrorDraftConflict, Message: "The draft changed on the Mac."}
	}
	message := ""
	raw := false
	switch reason.name {
	case "RunUnavailable":
		message = "The agent cannot take this now. Try again."
	case "UnsupportedRequest":
		message = "The agent waits on a request that only the Mac can answer."
	case "Unsupported":
		message = "This agent cannot do this."
	case "PayloadMismatch":
		message = "Chasm already has another action with this ID. Try again."
	case "WorktreeBusy":
		message = "Chasm works on this worktree now. Try again later."
	case "WorktreeFailed":
		var failure worktreeFailure
		_ = decode(reason.body, &failure)
		message = "Chasm could not set up the worktree. " + failure.text()
		raw = true
	case "HarnessUnavailable":
		message = unavailableText(reason.body)
		raw = true
	case "ProfileRequired":
		message = "This project has no profile yet. Choose one in Chasm on the Mac."
	case "Busy":
		var busy struct {
			Reason variant `json:"reason"`
		}
		_ = decode(reason.body, &busy)
		message = "The agent is busy with a turn, a request, or a prompt. Try again when it is idle."
		// A prompt can stay in the queue of an idle agent.
		if busy.Reason.name == "Prompt" {
			message = "The agent has a prompt that it did not take yet. Send it or remove it, then try again."
		}
	case "CannotHandOver":
		var refusal struct {
			Reason string `json:"reason"`
		}
		_ = decode(reason.body, &refusal)
		text := "The agent cannot be handed over"
		if refusal.Reason != "" {
			text += ": " + refusal.Reason
		}
		message = sentence(text)
		raw = true
	default:
		// Many reasons have a text of their own.
		var body struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		_ = decode(reason.body, &body)
		if text := cmp.Or(body.Reason, body.Message); text != "" {
			message = "Chasm refused this: " + text
		} else {
			message = fmt.Sprintf("Chasm refused this (%s).", cmp.Or(reason.name, "no reason given"))
		}
		raw = true
	}
	return &Error{Code: protocol.ErrorRejected, Message: message, Raw: raw}
}

// recent is a map that forgets its oldest key when it is full.
type recent[V any] struct {
	limit  int
	values map[string]V
	order  []string
}

func newRecent[V any](limit int) *recent[V] {
	return &recent[V]{limit: limit, values: map[string]V{}}
}

func (r *recent[V]) get(key string) (V, bool) {
	v, ok := r.values[key]
	return v, ok
}

// put keeps the first value of a key.
func (r *recent[V]) put(key string, value V) {
	if _, ok := r.values[key]; ok {
		return
	}
	r.values[key] = value
	r.order = append(r.order, key)
	if len(r.order) > r.limit {
		delete(r.values, r.order[0])
		r.order = r.order[1:]
	}
}

// renew sets the value of a key, and makes the key the newest one.
func (r *recent[V]) renew(key string, value V) {
	if i := slices.Index(r.order, key); i >= 0 {
		r.order = slices.Delete(r.order, i, i+1)
		delete(r.values, key)
	}
	r.put(key, value)
}
