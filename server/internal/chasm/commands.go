package chasm

import (
	"encoding/json"
	"errors"

	"rekku/internal/protocol"
)

// The functions in this file encode all commands for the bridge.
// cmd/chasm-examples also uses them, so that each `just chasm-sync` proves
// that Chasm reads what the client sends.

// IndexTopic is the topic of all agents.
func IndexTopic() any { return map[string]any{"Index": struct{}{}} }

// WorkspaceTopic is the topic of the sidebar's order.
func WorkspaceTopic() any { return map[string]any{"Workspace": struct{}{}} }

// JobsTopic is the topic of the processes and their ports.
func JobsTopic() any { return map[string]any{"Jobs": struct{}{}} }

// LiveTopic is the topic of what an agent does and waits for now.
func LiveTopic(agent string) any { return map[string]any{"Live": target{agent}} }

// TimelineTopic is the topic of an agent's chat, from its newest tail items
// on.
func TimelineTopic(agent string, tail int) any {
	return map[string]any{"Timeline": struct {
		target
		Scope any `json:"scope"`
		Tail  int `json:"tail"`
	}{target{agent}, map[string]any{"Main": struct{}{}}, tail}}
}

// Subscribe follows a topic.
func Subscribe(id uint32, topic any) json.RawMessage {
	return encode(map[string]any{"Subscribe": struct {
		ID    uint32 `json:"id"`
		Topic any    `json:"topic"`
	}{id, topic}})
}

// Unsubscribe ends a subscription.
func Unsubscribe(id uint32) json.RawMessage {
	return encode(map[string]any{"Unsubscribe": map[string]uint32{"id": id}})
}

// LoadOlder asks for the next older page of a timeline subscription.
func LoadOlder(id uint32) json.RawMessage {
	return encode(map[string]any{"LoadOlder": map[string]uint32{"id": id}})
}

// FetchItem asks for a part of the content of a timeline item.
func FetchItem(id uint32, agent, item string, offset, limit int) json.RawMessage {
	return fetchCommand(id, map[string]any{"ItemContent": struct {
		target
		Item   string `json:"item"`
		Offset int    `json:"offset"`
		Max    int    `json:"max"`
	}{target{agent}, item, offset, limit}})
}

// FetchToolImage asks for the file path of image index from a tool call.
func FetchToolImage(id uint32, session, item string, index int) json.RawMessage {
	return fetchCommand(id, map[string]any{"ToolImage": struct {
		target
		Item  string `json:"item"`
		Index int    `json:"index"`
	}{target{session}, item, index}})
}

// Comparison says which changes of a worktree to fetch.
type Comparison struct {
	// Project and Dir are the worktree.
	Project, Dir string
	// Agent is the agent whose turns Chasm lists, and whose turn Turn is.
	Agent string
	Scope protocol.ChangeScope
	Turn  string
}

func (c Comparison) scope() any {
	switch c.Scope {
	case protocol.ScopeUncommitted:
		return map[string]any{"Uncommitted": struct{}{}}
	case protocol.ScopeTurn:
		return map[string]any{"Turn": struct {
			target
			Prompt string `json:"prompt"`
		}{target{c.Agent}, c.Turn}}
	}
	return map[string]any{"Branch": struct{}{}}
}

// FetchChanges asks for the files that changed.
func FetchChanges(id uint32, c Comparison) json.RawMessage {
	return fetchCommand(id, map[string]any{"Changes": struct {
		Worktree worktreeKey `json:"worktree"`
		Scope    any         `json:"scope"`
		TurnsOf  string      `json:"turns_of"`
	}{worktreeKey{c.Project, c.Dir}, c.scope(), c.Agent}})
}

// FetchChangedFile asks for the diff of one of those files. oldPath is its
// path before a rename or a copy, or empty.
func FetchChangedFile(id uint32, c Comparison, path, oldPath string) json.RawMessage {
	return fetchCommand(id, map[string]any{"ChangedFile": struct {
		Worktree worktreeKey `json:"worktree"`
		Scope    any         `json:"scope"`
		Path     string      `json:"path"`
		OldPath  string      `json:"old_path,omitempty"`
	}{worktreeKey{c.Project, c.Dir}, c.scope(), path, oldPath}})
}

// FetchStartModels asks for the models that a new agent in the directory cwd
// can start with.
func FetchStartModels(id uint32, harness, cwd string) json.RawMessage {
	return fetchCommand(id, map[string]any{"StartModels": struct {
		Harness string `json:"harness"`
		Cwd     string `json:"cwd"`
	}{harness, cwd}})
}

// FetchSearch asks for the sessions of the history that match query, or for the
// latest ones if it is empty.
func FetchSearch(id uint32, query string, limit int) json.RawMessage {
	return fetchCommand(id, map[string]any{"SearchHistory": struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}{query, limit}})
}

// FetchHistorySession asks for one session of the history.
func FetchHistorySession(id uint32, past PastChat) json.RawMessage {
	return fetchCommand(id, map[string]any{"HistorySession": past})
}

// FetchHistoryMessages asks for the newest messages of a past chat, or for the
// ones before a message. With until, the page goes back to that message.
func FetchHistoryMessages(id uint32, past PastChat, before *int64, limit int, until *int64) json.RawMessage {
	return fetchCommand(id, map[string]any{"HistoryMessages": struct {
		PastChat
		Before *int64 `json:"before,omitempty"`
		Limit  int    `json:"limit"`
		Until  *int64 `json:"until,omitempty"`
	}{past, before, limit, until}})
}

// FetchFindMessage asks for the item of an agent's chat that is a message of a
// past chat. find has texts to look for in the chat.
func FetchFindMessage(id uint32, agent string, past PastChat, message int64, find []string) json.RawMessage {
	return fetchCommand(id, map[string]any{"FindMessage": struct {
		target
		PastChat
		Message int64    `json:"message"`
		Find    []string `json:"find,omitempty"`
	}{target{agent}, past, message, find}})
}

// FetchSessionPrompts asks for the prompts of an agent's chat before a position.
func FetchSessionPrompts(id uint32, agent string, before int64) json.RawMessage {
	return fetchCommand(id, map[string]any{"SessionPrompts": struct {
		target
		Before int64 `json:"before"`
	}{target{agent}, before}})
}

func fetchCommand(id uint32, what any) json.RawMessage {
	return encode(map[string]any{"Fetch": struct {
		ID   uint32 `json:"id"`
		What any    `json:"what"`
	}{id, what}})
}

// Act runs one of Chasm's actions.
func Act(id string, action json.RawMessage) json.RawMessage {
	return encode(map[string]any{"Act": struct {
		ActionID string          `json:"action_id"`
		Action   json.RawMessage `json:"action"`
	}{id, action}})
}

// ResumeSession is the action that starts an agent in the directory cwd, which
// goes on with a past chat.
func ResumeSession(past PastChat, cwd string) json.RawMessage {
	return action("NewSession", struct {
		Cwd     string `json:"cwd"`
		Harness string `json:"harness"`
		Resume  string `json:"resume"`
	}{cwd, past.Harness, past.Native})
}

// ActionOf converts an action message of the phone. liveState is the JSON of
// the agent's live state, which only an answer, a resend or discard, and a text
// with attachments need.
func ActionOf(msg protocol.ClientMessage, liveState json.RawMessage) (json.RawMessage, error) {
	p, err := newPending(msg)
	if err != nil {
		return nil, err
	}
	if p.fromProject != nil {
		return nil, errors.New("this action needs the path of its project")
	}
	if p.on == onHistory {
		return nil, errors.New("this action needs the history")
	}
	if p.payload != nil {
		return p.payload, nil
	}
	l := &live{}
	if err := decode(liveState, l); err != nil {
		return nil, err
	}
	if p.fromKept != nil {
		kept := newKeptAttachments()
		kept.keep(p.agent, l)
		return p.fromKept(kept)
	}
	return p.fromLive(l)
}
