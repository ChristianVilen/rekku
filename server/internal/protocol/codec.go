package protocol

import (
	"encoding/json"
	"fmt"
)

// The protocol never sends null for empty slices.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (a Agents) MarshalJSON() ([]byte, error) {
	type plain Agents
	a.Agents = orEmpty(a.Agents)
	return json.Marshal(plain(a))
}

func (p Projects) MarshalJSON() ([]byte, error) {
	type plain Projects
	p.Projects = orEmpty(p.Projects)
	return json.Marshal(plain(p))
}

func (a Automations) MarshalJSON() ([]byte, error) {
	type plain Automations
	a.Automations = orEmpty(a.Automations)
	return json.Marshal(plain(a))
}

func (s Setups) MarshalJSON() ([]byte, error) {
	type plain Setups
	s.Setups = orEmpty(s.Setups)
	return json.Marshal(plain(s))
}

func (u Usage) MarshalJSON() ([]byte, error) {
	type plain Usage
	u.Plans = orEmpty(u.Plans)
	return json.Marshal(plain(u))
}

func (p UsagePlan) MarshalJSON() ([]byte, error) {
	type plain UsagePlan
	p.Windows = orEmpty(p.Windows)
	return json.Marshal(plain(p))
}

func (a Answer) MarshalJSON() ([]byte, error) {
	type plain Answer
	a.Answers = orEmpty(a.Answers)
	return json.Marshal(plain(a))
}

func (a QuestionAnswer) MarshalJSON() ([]byte, error) {
	type plain QuestionAnswer
	a.Labels = orEmpty(a.Labels)
	return json.Marshal(plain(a))
}

func (c Chat) MarshalJSON() ([]byte, error) {
	type plain Chat
	c.Items = orEmpty(c.Items)
	return json.Marshal(plain(c))
}

func (c ChatOlder) MarshalJSON() ([]byte, error) {
	type plain ChatOlder
	c.Items = orEmpty(c.Items)
	return json.Marshal(plain(c))
}

func (c ChatUpdate) MarshalJSON() ([]byte, error) {
	type plain ChatUpdate
	c.Items = orEmpty(c.Items)
	return json.Marshal(plain(c))
}

func (d ItemDetail) MarshalJSON() ([]byte, error) {
	type plain ItemDetail
	d.Sections = orEmpty(d.Sections)
	return json.Marshal(plain(d))
}

func (s ChatState) MarshalJSON() ([]byte, error) {
	type plain ChatState
	s.Requests = orEmpty(s.Requests)
	s.Queued = orEmpty(s.Queued)
	return json.Marshal(plain(s))
}

func (q Question) MarshalJSON() ([]byte, error) {
	type plain Question
	q.Options = orEmpty(q.Options)
	return json.Marshal(plain(q))
}

func (c Commands) MarshalJSON() ([]byte, error) {
	type plain Commands
	c.Commands = orEmpty(c.Commands)
	return json.Marshal(plain(c))
}

func (c Changes) MarshalJSON() ([]byte, error) {
	type plain Changes
	c.Files = orEmpty(c.Files)
	return json.Marshal(plain(c))
}

func (s Settings) MarshalJSON() ([]byte, error) {
	type plain Settings
	s.Models = orEmpty(s.Models)
	s.Modes = orEmpty(s.Modes)
	return json.Marshal(plain(s))
}

func (m Models) MarshalJSON() ([]byte, error) {
	type plain Models
	m.Models = orEmpty(m.Models)
	return json.Marshal(plain(m))
}

func (r SearchResults) MarshalJSON() ([]byte, error) {
	type plain SearchResults
	r.Results = orEmpty(r.Results)
	return json.Marshal(plain(r))
}

func (h History) MarshalJSON() ([]byte, error) {
	type plain History
	h.Items = orEmpty(h.Items)
	return json.Marshal(plain(h))
}

func (p Prompts) MarshalJSON() ([]byte, error) {
	type plain Prompts
	p.Prompts = orEmpty(p.Prompts)
	return json.Marshal(plain(p))
}

func (p PanelState) MarshalJSON() ([]byte, error) {
	type plain PanelState
	p.Rows = orEmpty(p.Rows)
	return json.Marshal(plain(p))
}

// Encode returns the JSON encoding of msg with its type discriminator.
func Encode(msg Message) ([]byte, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	typ, err := json.Marshal(msg.messageType())
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(body)+len(typ)+10)
	out = append(out, `{"type":`...)
	out = append(out, typ...)
	if len(body) > 2 {
		out = append(out, ',')
	}
	return append(out, body[1:]...), nil
}

func messageTypeOf(data []byte) (string, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return "", err
	}
	if head.Type == "" {
		return "", ErrNoType
	}
	return head.Type, nil
}

func decodeInto[T Message](data []byte) (T, error) {
	var msg T
	err := json.Unmarshal(data, &msg)
	return msg, err
}

func DecodeClient(data []byte) (ClientMessage, error) {
	typ, err := messageTypeOf(data)
	if err != nil {
		return nil, err
	}
	switch typ {
	case "hello":
		return decodeInto[Hello](data)
	case "openChat":
		return decodeInto[OpenChat](data)
	case "closeChat":
		return decodeInto[CloseChat](data)
	case "loadOlder":
		return decodeInto[LoadOlder](data)
	case "openItem":
		return decodeInto[OpenItem](data)
	case "prompt":
		return decodeInto[Prompt](data)
	case "queued":
		return decodeInto[QueuedChange](data)
	case "approve":
		return decodeInto[Approve](data)
	case "deny":
		return decodeInto[Deny](data)
	case "answer":
		return decodeInto[Answer](data)
	case "interrupt":
		return decodeInto[Interrupt](data)
	case "markSeen":
		return decodeInto[MarkSeen](data)
	case "markAutomationSeen":
		return decodeInto[MarkAutomationSeen](data)
	case "snooze":
		return decodeInto[Snooze](data)
	case "wake":
		return decodeInto[Wake](data)
	case "archive":
		return decodeInto[Archive](data)
	case "unarchive":
		return decodeInto[Unarchive](data)
	case "rename":
		return decodeInto[Rename](data)
	case "newAgent":
		return decodeInto[NewAgent](data)
	case "setup":
		return decodeInto[SetupChange](data)
	case "openPreview":
		return decodeInto[OpenPreview](data)
	case "loadChanges":
		return decodeInto[LoadChanges](data)
	case "loadDiff":
		return decodeInto[LoadDiff](data)
	case "setModel":
		return decodeInto[SetModel](data)
	case "setEffort":
		return decodeInto[SetEffort](data)
	case "setMode":
		return decodeInto[SetMode](data)
	case "stopTask":
		return decodeInto[StopTask](data)
	case "loadModels":
		return decodeInto[LoadModels](data)
	case "setAwake":
		return decodeInto[SetAwake](data)
	case "pushConfig":
		return decodeInto[PushConfig](data)
	case "appState":
		return decodeInto[AppState](data)
	case "liveActivityConfig":
		return decodeInto[LiveActivityConfig](data)
	case "saveDraft":
		return decodeInto[SaveDraft](data)
	case "finishEdit":
		return decodeInto[FinishEdit](data)
	case "cancelEdit":
		return decodeInto[CancelEdit](data)
	case "search":
		return decodeInto[Search](data)
	case "loadHistory":
		return decodeInto[LoadHistory](data)
	case "loadPrompts":
		return decodeInto[LoadPrompts](data)
	case "findMessage":
		return decodeInto[FindMessage](data)
	case "restoreChat":
		return decodeInto[RestoreChat](data)
	case "continueChat":
		return decodeInto[ContinueChat](data)
	case "handOver":
		return decodeInto[HandOver](data)
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
}

func DecodeServer(data []byte) (ServerMessage, error) {
	typ, err := messageTypeOf(data)
	if err != nil {
		return nil, err
	}
	switch typ {
	case "welcome":
		return decodeInto[Welcome](data)
	case "chasm":
		return decodeInto[Chasm](data)
	case "agents":
		return decodeInto[Agents](data)
	case "projects":
		return decodeInto[Projects](data)
	case "automations":
		return decodeInto[Automations](data)
	case "setups":
		return decodeInto[Setups](data)
	case "usage":
		return decodeInto[Usage](data)
	case "chat":
		return decodeInto[Chat](data)
	case "chatOlder":
		return decodeInto[ChatOlder](data)
	case "chatUpdate":
		return decodeInto[ChatUpdate](data)
	case "chatText":
		return decodeInto[ChatText](data)
	case "itemDetail":
		return decodeInto[ItemDetail](data)
	case "chatState":
		return decodeInto[ChatState](data)
	case "compose":
		return decodeInto[Compose](data)
	case "commands":
		return decodeInto[Commands](data)
	case "preview":
		return decodeInto[Preview](data)
	case "changes":
		return decodeInto[Changes](data)
	case "diff":
		return decodeInto[Diff](data)
	case "settings":
		return decodeInto[Settings](data)
	case "models":
		return decodeInto[Models](data)
	case "searchResults":
		return decodeInto[SearchResults](data)
	case "history":
		return decodeInto[History](data)
	case "prompts":
		return decodeInto[Prompts](data)
	case "found":
		return decodeInto[Found](data)
	case "awake":
		return decodeInto[Awake](data)
	case "ok":
		return decodeInto[OK](data)
	case "error":
		return decodeInto[Error](data)
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
}
