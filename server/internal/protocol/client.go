package protocol

// Messages from the phone. Each one except Hello has an ID. On the WebSocket,
// the server repeats it in Re of its answer. POST /v1/action does not use it.
// Action is a ULID so retries are idempotent.

type Hello struct {
	Protocol int    `json:"protocol"`
	App      string `json:"app"`
}

type OpenChat struct {
	ID    int64  `json:"id"`
	Agent string `json:"agent"`
	Count int    `json:"count"`
}

type CloseChat struct {
	ID int64 `json:"id"`
}

type LoadOlder struct {
	ID int64 `json:"id"`
	// Until is the Pos that the loaded items must reach. The server can stop
	// before it, and the phone then asks again.
	Until *int64 `json:"until,omitempty"`
}

type OpenItem struct {
	ID   int64  `json:"id"`
	Item string `json:"item"`
}

type Prompt struct {
	ID     int64      `json:"id"`
	Action string     `json:"action"`
	Agent  string     `json:"agent"`
	Text   string     `json:"text"`
	Mode   PromptMode `json:"mode"`
	Images []Image    `json:"images,omitempty"`
	// Files are the DraftFile.File IDs of attachments that the phone cannot show.
	Files []string `json:"files,omitempty"`
}

// SaveDraft saves the draft of a chat, or the open edit of a queued prompt
// when Edit is set. Rev is the revision that it replaces.
type SaveDraft struct {
	ID     int64    `json:"id"`
	Action string   `json:"action"`
	Agent  string   `json:"agent"`
	Edit   string   `json:"edit,omitempty"`
	Rev    int      `json:"rev"`
	Text   string   `json:"text"`
	Images []Image  `json:"images,omitempty"`
	Files  []string `json:"files,omitempty"`
}

// FinishEdit puts the changed prompt into the queue and ends the edit. Rev is
// the revision that it replaces.
type FinishEdit struct {
	ID     int64    `json:"id"`
	Action string   `json:"action"`
	Agent  string   `json:"agent"`
	Edit   string   `json:"edit"`
	Rev    int      `json:"rev"`
	Text   string   `json:"text"`
	Images []Image  `json:"images,omitempty"`
	Files  []string `json:"files,omitempty"`
}

type CancelEdit struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Edit   string `json:"edit"`
}

// Image is identified by its 64-char lowercase hex SHA-256 ID (of the file
// for prompt attachments, or of (session, item, index) for tool call images).
type Image struct {
	Image  string `json:"image"`
	Type   string `json:"type,omitempty"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	Bytes  int64  `json:"bytes,omitempty"`
}

// QueuedChange updates a prompt not yet taken by the agent (wire type "queued").
// Prompt is the action ID of the original Prompt message.
type QueuedChange struct {
	ID     int64    `json:"id"`
	Action string   `json:"action"`
	Agent  string   `json:"agent"`
	Prompt string   `json:"prompt"`
	Do     QueuedDo `json:"do"`
}

type Approve struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Request string `json:"request"`
	Always  bool   `json:"always,omitempty"`
}

type Deny struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Request string `json:"request"`
	Reason  string `json:"reason,omitempty"`
}

type Answer struct {
	ID      int64            `json:"id"`
	Action  string           `json:"action"`
	Agent   string           `json:"agent"`
	Request string           `json:"request"`
	Answers []QuestionAnswer `json:"answers"`
}

type QuestionAnswer struct {
	Labels []string `json:"labels"`
	Text   string   `json:"text,omitempty"`
}

type Interrupt struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Turn   string `json:"turn"`
}

type MarkSeen struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Turn   string `json:"turn"`
}

type MarkAutomationSeen struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Run    string `json:"run"`
}

type Snooze struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	// Until is Unix seconds when the snooze ends, or nil for until needed.
	Until *int64 `json:"until,omitempty"`
}

type Wake struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
}

type Archive struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
}

// Unarchive undoes one Archive. Archive is the action ID of that message.
type Unarchive struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Archive string `json:"archive"`
}

// Rename sets an agent's title. A blank title restores the agent's own title.
type Rename struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Title  string `json:"title"`
}

type SetModel struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Model  string `json:"model"`
}

type SetEffort struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Effort string `json:"effort"`
}

type SetMode struct {
	ID     int64     `json:"id"`
	Action string    `json:"action"`
	Agent  string    `json:"agent"`
	Mode   AgentMode `json:"mode"`
}

type StopTask struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Task   string `json:"task"`
}

type LoadModels struct {
	ID      int64     `json:"id"`
	Project string    `json:"project"`
	Kind    AgentKind `json:"kind"`
}

// NewAgent starts an agent in a project. Text, Images, Model, and Effort apply
// only to PlaceWorktree.
type NewAgent struct {
	ID      int64      `json:"id"`
	Action  string     `json:"action"`
	Project string     `json:"project"`
	Kind    AgentKind  `json:"kind"`
	Place   AgentPlace `json:"place"`
	Text    string     `json:"text,omitempty"`
	Images  []Image    `json:"images,omitempty"`
	Model   string     `json:"model,omitempty"`
	Effort  string     `json:"effort,omitempty"`
}

// SetupChange changes a worktree setup (wire type "setup"). Attempt is the
// attempt the owner saw.
type SetupChange struct {
	ID      int64   `json:"id"`
	Action  string  `json:"action"`
	Setup   string  `json:"setup"`
	Attempt string  `json:"attempt"`
	Do      SetupDo `json:"do"`
}

type OpenPreview struct {
	ID    int64  `json:"id"`
	Agent string `json:"agent"`
	Port  int    `json:"port"`
}

// LoadChanges lists files changed in an agent's worktree. Turn applies only to
// ScopeTurn.
type LoadChanges struct {
	ID    int64       `json:"id"`
	Agent string      `json:"agent"`
	Scope ChangeScope `json:"scope"`
	Turn  string      `json:"turn,omitempty"`
}

type LoadDiff struct {
	ID      int64       `json:"id"`
	Agent   string      `json:"agent"`
	Scope   ChangeScope `json:"scope"`
	Turn    string      `json:"turn,omitempty"`
	Path    string      `json:"path"`
	OldPath string      `json:"oldPath,omitempty"`
}

type SetAwake struct {
	ID      int64 `json:"id"`
	Seconds int   `json:"seconds"`
}

type PushConfig struct {
	ID           int64  `json:"id"`
	Token        string `json:"token,omitempty"`
	Sandbox      bool   `json:"sandbox,omitempty"`
	NotifyAlways bool   `json:"notifyAlways"`
	NotifyDone   bool   `json:"notifyDone"`
}

type AppState struct {
	ID     int64 `json:"id"`
	Active bool  `json:"active"`
	Closed bool  `json:"closed,omitempty"`
}

type LiveActivityConfig struct {
	ID      int64  `json:"id"`
	Token   string `json:"token,omitempty"`
	Sandbox bool   `json:"sandbox,omitempty"`
	Enabled bool   `json:"enabled"`
	// PanelShown says whether the panel is on the phone now. Nil when the app
	// does not report it (an older app).
	PanelShown *bool `json:"panelShown,omitempty"`
}

// Search searches the past chats of all profiles. An empty Query gives the
// latest ones.
type Search struct {
	ID    int64  `json:"id"`
	Query string `json:"query"`
}

// LoadHistory reads the messages of a past chat before the Pos in Before, or
// its newest ones. Until is a Pos that the messages must reach. The server can
// stop before it, and the phone then asks again.
type LoadHistory struct {
	ID     int64  `json:"id"`
	Chat   string `json:"chat"`
	Before *int64 `json:"before,omitempty"`
	Until  *int64 `json:"until,omitempty"`
}

// LoadPrompts lists the owner's prompts before the Pos in Before, or the newest
// ones.
type LoadPrompts struct {
	ID     int64  `json:"id"`
	Agent  string `json:"agent"`
	Before *int64 `json:"before,omitempty"`
}

// FindMessage finds the chat item of a message of a past chat. Chat is the past
// chat, Message and Find are those of the Snippet.
type FindMessage struct {
	ID      int64    `json:"id"`
	Agent   string   `json:"agent"`
	Chat    string   `json:"chat"`
	Message int64    `json:"message"`
	Find    []string `json:"find,omitempty"`
}

// RestoreChat brings an archived agent back to the list.
type RestoreChat struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
}

// ContinueChat opens a past chat as a new agent, in the folder where it ran.
type ContinueChat struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Chat   string `json:"chat"`
}

// HandOver continues the conversation of an agent in a new agent of another
// kind, in the same worktree.
type HandOver struct {
	ID     int64     `json:"id"`
	Action string    `json:"action"`
	Agent  string    `json:"agent"`
	To     AgentKind `json:"to"`
}

func (Search) messageType() string       { return "search" }
func (LoadHistory) messageType() string  { return "loadHistory" }
func (LoadPrompts) messageType() string  { return "loadPrompts" }
func (FindMessage) messageType() string  { return "findMessage" }
func (RestoreChat) messageType() string  { return "restoreChat" }
func (ContinueChat) messageType() string { return "continueChat" }
func (HandOver) messageType() string     { return "handOver" }

func (Search) clientMessage()       {}
func (LoadHistory) clientMessage()  {}
func (LoadPrompts) clientMessage()  {}
func (FindMessage) clientMessage()  {}
func (RestoreChat) clientMessage()  {}
func (ContinueChat) clientMessage() {}
func (HandOver) clientMessage()     {}

func (Hello) messageType() string              { return "hello" }
func (OpenChat) messageType() string           { return "openChat" }
func (CloseChat) messageType() string          { return "closeChat" }
func (LoadOlder) messageType() string          { return "loadOlder" }
func (OpenItem) messageType() string           { return "openItem" }
func (Prompt) messageType() string             { return "prompt" }
func (QueuedChange) messageType() string       { return "queued" }
func (Approve) messageType() string            { return "approve" }
func (Deny) messageType() string               { return "deny" }
func (Answer) messageType() string             { return "answer" }
func (Interrupt) messageType() string          { return "interrupt" }
func (MarkSeen) messageType() string           { return "markSeen" }
func (MarkAutomationSeen) messageType() string { return "markAutomationSeen" }
func (Snooze) messageType() string             { return "snooze" }
func (Wake) messageType() string               { return "wake" }
func (Archive) messageType() string            { return "archive" }
func (Unarchive) messageType() string          { return "unarchive" }
func (Rename) messageType() string             { return "rename" }
func (NewAgent) messageType() string           { return "newAgent" }
func (SetupChange) messageType() string        { return "setup" }
func (OpenPreview) messageType() string        { return "openPreview" }
func (LoadChanges) messageType() string        { return "loadChanges" }
func (LoadDiff) messageType() string           { return "loadDiff" }
func (SetModel) messageType() string           { return "setModel" }
func (SetEffort) messageType() string          { return "setEffort" }
func (SetMode) messageType() string            { return "setMode" }
func (StopTask) messageType() string           { return "stopTask" }
func (LoadModels) messageType() string         { return "loadModels" }
func (SetAwake) messageType() string           { return "setAwake" }
func (PushConfig) messageType() string         { return "pushConfig" }
func (AppState) messageType() string           { return "appState" }
func (LiveActivityConfig) messageType() string { return "liveActivityConfig" }
func (SaveDraft) messageType() string          { return "saveDraft" }
func (FinishEdit) messageType() string         { return "finishEdit" }
func (CancelEdit) messageType() string         { return "cancelEdit" }

func (Hello) clientMessage()              {}
func (OpenChat) clientMessage()           {}
func (CloseChat) clientMessage()          {}
func (LoadOlder) clientMessage()          {}
func (OpenItem) clientMessage()           {}
func (Prompt) clientMessage()             {}
func (QueuedChange) clientMessage()       {}
func (Approve) clientMessage()            {}
func (Deny) clientMessage()               {}
func (Answer) clientMessage()             {}
func (Interrupt) clientMessage()          {}
func (MarkSeen) clientMessage()           {}
func (MarkAutomationSeen) clientMessage() {}
func (Snooze) clientMessage()             {}
func (Wake) clientMessage()               {}
func (Archive) clientMessage()            {}
func (Unarchive) clientMessage()          {}
func (Rename) clientMessage()             {}
func (NewAgent) clientMessage()           {}
func (SetupChange) clientMessage()        {}
func (OpenPreview) clientMessage()        {}
func (LoadChanges) clientMessage()        {}
func (LoadDiff) clientMessage()           {}
func (SetModel) clientMessage()           {}
func (SetEffort) clientMessage()          {}
func (SetMode) clientMessage()            {}
func (StopTask) clientMessage()           {}
func (LoadModels) clientMessage()         {}
func (SetAwake) clientMessage()           {}
func (PushConfig) clientMessage()         {}
func (AppState) clientMessage()           {}
func (LiveActivityConfig) clientMessage() {}
func (SaveDraft) clientMessage()          {}
func (FinishEdit) clientMessage()         {}
func (CancelEdit) clientMessage()         {}
