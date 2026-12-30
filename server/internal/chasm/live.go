package chasm

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"rekku/internal/protocol"
)

// The limits of chatState, which goes out again with each change.
const (
	// maxSectionText is the most bytes of all sections of an open request.
	maxSectionText = 32 << 10
	// maxQueuedText is the most bytes of the text of a prompt that waits. The
	// phone only shows it. An edit of the prompt has the whole text.
	maxQueuedText = 4 << 10
)

const maxTaskTitle = 200

// live is the row of a Live topic.
type live struct {
	State struct {
		Run          variant       `json:"run"`
		Turn         variant       `json:"turn"`
		LastTurn     *turnID       `json:"last_turn"`
		OpenRequests []openRequest `json:"open_requests"`
		// Tasks are in the order in which they started.
		Tasks    []task        `json:"tasks"`
		Commands []command     `json:"commands"`
		Models   []modelOption `json:"models"`
		// Model, Mode, and Effort are what the agent reported last.
		Model  string `json:"model"`
		Mode   string `json:"mode"`
		Effort string `json:"effort"`
		// AutoUnavailable and AutoUnsupported, a list of models, say why
		// Claude cannot use the mode auto.
		AutoUnavailable *struct {
			Reason string `json:"reason"`
		} `json:"auto_unavailable"`
		AutoUnsupported []string `json:"auto_unsupported"`
	} `json:"state"`
	Draft  draft          `json:"draft"`
	Queued []queuedPrompt `json:"queued"`
	// Edit is the open edit of a queued prompt. With Holds, the prompt and
	// those behind it wait for its end.
	Edit *struct {
		ID     string `json:"id"`
		Prompt string `json:"prompt"`
		Draft  draft  `json:"draft"`
		Holds  bool   `json:"holds"`
	} `json:"edit"`
	// ResumeBlocked says why Chasm could not start the agent again.
	ResumeBlocked string `json:"resume_blocked"`
	Outbox        []struct {
		IntentID    string    `json:"intent_id"`
		Kind        string    `json:"kind"`
		Status      string    `json:"status"`
		Text        string    `json:"text"`
		Attachments []variant `json:"attachments"`
		// Action is the ID of the action that caused the write.
		Action string `json:"action"`
	} `json:"outbox"`
	Catalog struct {
		Commands []command     `json:"commands"`
		Models   []modelOption `json:"models"`
	} `json:"catalog"`
}

type queuedPrompt struct {
	Action      string    `json:"action"`
	Text        string    `json:"text"`
	Attachments []variant `json:"attachments"`
	Mode        string    `json:"mode"`
	QueuedMs    int64     `json:"queued_ms"`
	// Editable is false for a prompt of another agent or of Chasm.
	Editable bool `json:"editable"`
}

// canEdit reports whether the phone can edit the prompt, and get and send all
// of it for that.
func (q queuedPrompt) canEdit() bool {
	return q.Editable && draft{Text: q.Text, Attachments: q.Attachments, readable: true}.shareable()
}

// task is a background command or a subagent.
type task struct {
	ID          string  `json:"id"`
	Kind        variant `json:"kind"`
	Description string  `json:"description"`
	Status      variant `json:"status"`
	StartedMs   int64   `json:"started_ms"`
	// Parent is the subagent that started the task, or empty.
	Parent string `json:"parent"`
}

type openRequest struct {
	ID  requestID `json:"id"`
	Req variant   `json:"req"`
}

type command struct {
	Kind         variant `json:"kind"`
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	ArgumentHint string  `json:"argument_hint"`
}

// question is a question of an open request. An answer must repeat its
// text.
type question struct {
	Question string `json:"question"`
	Header   string `json:"header"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
	MultiSelect bool `json:"multi_select"`
}

func (r openRequest) questions() []question {
	var body struct {
		Questions []question `json:"questions"`
	}
	if r.Req.name == "Question" {
		_ = decode(r.Req.body, &body)
	}
	return body.Questions
}

// liveOf returns the live state in a message of a Live topic, or nil.
func liveOf(msg variant, log *onceLog) *live {
	var m topicMsg
	if err := decode(msg.body, &m); err != nil {
		log.skip("live message", msg.name)
		return nil
	}
	var data json.RawMessage
	switch msg.name {
	case "Snapshot":
		var body struct {
			Live json.RawMessage `json:"live"`
		}
		if m.Body.name == "Live" {
			_ = decode(m.Body.body, &body)
			data = body.Live
		}
	case "Delta":
		for _, op := range m.Ops {
			var upserted variant
			if op.name == "Upsert" && decode(op.body, &upserted) == nil && upserted.name == "Live" {
				data = upserted.body
			}
		}
	}
	if len(data) == 0 {
		return nil
	}
	l := &live{}
	if decode(data, l) != nil {
		log.skip("live state", msg.name)
		return nil
	}
	l.State.Tasks = slices.DeleteFunc(l.State.Tasks, func(t task) bool {
		if t.ID == "" {
			log.skip("task", "content")
		}
		return t.ID == ""
	})
	l.State.Models = readableModels(l.State.Models, log)
	l.Catalog.Models = readableModels(l.Catalog.Models, log)
	return l
}

func (l *live) chatState(agent, harness string, unseen bool, gate queueGate) protocol.ChatState {
	st := protocol.ChatState{
		Agent:    agent,
		Requests: []protocol.Request{},
		Queued:   []protocol.QueuedPrompt{},
	}
	if l.State.Turn.name == "Running" {
		var running struct {
			Turn    turnID `json:"turn"`
			SinceMs int64  `json:"since_ms"`
		}
		_ = decode(l.State.Turn.body, &running)
		st.Turn = running.Turn.String()
		if running.SinceMs > 0 {
			since := seconds(running.SinceMs)
			st.TurnSince = &since
		}
		st.LastTurn = st.Turn
	}
	if l.State.LastTurn != nil {
		st.LastTurn = l.State.LastTurn.String()
	}
	// Chasm also says "unseen" of a turn that still runs. To mark that one
	// as read would hide its end from the owner.
	st.Unread = unseen && st.Turn == "" && st.LastTurn != ""
	for _, r := range l.State.OpenRequests {
		st.Requests = append(st.Requests, r.request(harness))
	}
	// The agent gets what is in the outbox before what is queued.
	for _, o := range l.Outbox {
		// The other kinds are writes that no prompt caused.
		if o.Kind != "user" || o.Action == "" {
			continue
		}
		state := protocol.QueuedSending
		switch o.Status {
		case "Uncertain":
			state = protocol.QueuedUnsure
		case "Failed", "Unsent":
			state = protocol.QueuedFailed
		}
		text, images := queuedContent(o.Text, o.Attachments)
		st.Queued = append(st.Queued, protocol.QueuedPrompt{Prompt: o.Action, Text: text, Images: images, Mode: protocol.ModeSteer, State: state})
	}
	for _, q := range l.Queued {
		mode := protocol.ModeSteer
		if q.Mode == "Queue" {
			mode = protocol.ModeQueue
		}
		text, images := queuedContent(q.Text, q.Attachments)
		st.Queued = append(st.Queued, protocol.QueuedPrompt{Prompt: q.Action, Text: text, Images: images, Mode: mode, State: protocol.QueuedWaiting, Editable: q.canEdit()})
	}
	st.QueueNote, st.QueueStuck = l.queueNote(harness, gate)
	st.Tasks = l.tasks(harness)
	return st
}

// queuedContent is promptContent for a prompt that waits.
func queuedContent(text string, attachments []variant) (string, []protocol.Image) {
	text, images := promptContent(text, attachments)
	text, cut := cutText(text, maxQueuedText)
	if cut {
		text += " …"
	}
	return text, images
}

// tasks returns the running tasks that Chasm shows above its compose box. It
// leaves out their progress, because chatState goes out again with each change.
func (l *live) tasks(harness string) []protocol.Task {
	var run struct {
		Run uint32 `json:"run"`
	}
	_ = decode(l.State.Run.body, &run)
	alive := l.State.Run.name == "Running"
	var list []protocol.Task
	for _, t := range l.State.Tasks {
		if t.Status.name != "Running" || t.Parent != "" {
			continue
		}
		kind, title := protocol.TaskOther, "Background task"
		switch t.Kind.name {
		case "Bash":
			kind, title = protocol.TaskCommand, "Background command"
		case "Subagent":
			// A subagent cannot go on without the agent.
			if !alive {
				continue
			}
			kind, title = protocol.TaskSubagent, "Subagent"
		}
		list = append(list, protocol.Task{
			Task:    taskID{Run: run.Run, Task: t.ID}.String(),
			Kind:    kind,
			Title:   cmp.Or(taskTitle(t.Description), title),
			Since:   optionalSeconds(t.StartedMs),
			CanStop: alive && harness == claudeHarness,
		})
	}
	return list
}

// taskTitle returns the first line of a description that is not a shell
// comment. The description of a command can be the command itself.
func taskTitle(description string) string {
	var lines []string
	for line := range strings.Lines(description) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	title := lines[max(0, slices.IndexFunc(lines, func(l string) bool { return !strings.HasPrefix(l, "#") }))]
	if len(lines) > 1 {
		title += " …"
	}
	return cutRunes(title, maxTaskTitle)
}

func (r openRequest) request(harness string) protocol.Request {
	req := protocol.Request{Request: r.ID.String(), Kind: protocol.RequestUnsupported}
	switch r.Req.name {
	case "Approval":
		var a struct {
			Tool   string          `json:"tool"`
			Input  json.RawMessage `json:"input"`
			Always variant         `json:"always"`
		}
		_ = decode(r.Req.body, &a)
		call := newToolCall("", a.Tool, a.Input)
		req.Kind = protocol.RequestApproval
		req.Title = call.requestTitle()
		req.Sections = call.requestSections()
		req.Always = alwaysText(a.Always)
		// Only Claude Code reads the message of a refusal.
		req.TakesReason = harness == claudeHarness
	case "Question":
		questions := r.questions()
		if len(questions) == 0 {
			req.Title = "A question that Rekku cannot show"
			break
		}
		req.Kind = protocol.RequestQuestion
		req.Title = oneLine(cmp.Or(questions[0].Header, questions[0].Question))
		for _, q := range questions {
			pq := protocol.Question{
				Question: q.Question,
				Header:   q.Header,
				Multiple: q.MultiSelect,
				// Claude Code and Antigravity always take an own answer.
				OwnAnswer: true,
				Options:   []protocol.QuestionOption{},
			}
			for _, o := range q.Options {
				pq.Options = append(pq.Options, protocol.QuestionOption{Label: o.Label, Description: o.Description})
			}
			req.Questions = append(req.Questions, pq)
		}
	default:
		req.Title = "A request that needs the Mac"
	}
	return req
}

// alwaysText says what "always" allows, or "" when Chasm offers no such
// choice.
func alwaysText(offer variant) string {
	var o struct {
		Rules []struct {
			Tool    string  `json:"tool"`
			Content *string `json:"content"`
		} `json:"rules"`
		Label   string `json:"label"`
		Warning string `json:"warning"`
	}
	_ = decode(offer.body, &o)
	if offer.name == "Option" {
		return strings.TrimSpace(o.Label + "\n" + o.Warning)
	}
	var rules []string
	for _, r := range o.Rules {
		switch {
		case r.Content == nil:
			rules = append(rules, r.Tool)
		case strings.HasSuffix(*r.Content, ":*"):
			rules = append(rules, strings.TrimSuffix(*r.Content, ":*")+" *")
		default:
			rules = append(rules, *r.Content)
		}
	}
	return strings.Join(rules, ", ")
}

func (l *live) commands(agent string) protocol.Commands {
	from := l.State.Commands
	if len(from) == 0 {
		from = l.Catalog.Commands
	}
	list := []protocol.Command{}
	for _, c := range from {
		// An agent has the prefix "@", not "/".
		if c.Name == "" || c.Kind.name == "Agent" {
			continue
		}
		list = append(list, protocol.Command{Name: c.Name, Description: c.Description, Arguments: c.ArgumentHint})
	}
	return protocol.Commands{Agent: agent, Commands: list}
}

// intent returns the outbox entry of a prompt.
func (l *live) intent(prompt string) (string, bool) {
	for _, o := range l.Outbox {
		if o.Kind == "user" && o.Action == prompt && o.IntentID != "" {
			return o.IntentID, true
		}
	}
	return "", false
}

func (l *live) openRequest(id requestID) (openRequest, bool) {
	for _, r := range l.State.OpenRequests {
		if r.ID == id {
			return r, true
		}
	}
	return openRequest{}, false
}
