// Package protocol holds the types and the encoding of the Rekku protocol,
// version 2.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Version is the protocol version that this package implements.
const Version = 2

// ErrUnknownType means a JSON message has a type that the decoder does not
// know. The protocol says a receiver ignores such a message.
var ErrUnknownType = errors.New("protocol: unknown message type")

// ErrNoType means a JSON message has no type field, or an empty one. Such a
// message is not valid.
var ErrNoType = errors.New("protocol: message has no type")

// Message is a JSON message of the WebSocket. Only this package can
// implement it.
type Message interface {
	messageType() string
}

// ClientMessage is a message from the phone to the server.
type ClientMessage interface {
	Message
	clientMessage()
}

// ServerMessage is a message from the server to the phone.
type ServerMessage interface {
	Message
	serverMessage()
}

// The string types below can hold values that are not listed here. A receiver
// must keep them.

// AgentStatus is the status of an agent.
type AgentStatus string

const (
	AgentWaiting AgentStatus = "waiting"
	AgentWorking AgentStatus = "working"
	AgentDone    AgentStatus = "done"
	AgentIdle    AgentStatus = "idle"
)

// AgentReason says why an agent is waiting.
type AgentReason string

const (
	ReasonApproval     AgentReason = "approval"
	ReasonQuestion     AgentReason = "question"
	ReasonTurnFailed   AgentReason = "turnFailed"
	ReasonRunLost      AgentReason = "runLost"
	ReasonRateLimited  AgentReason = "rateLimited"
	ReasonSignedOut    AgentReason = "signedOut"
	ReasonSetupStopped AgentReason = "setupStopped"
	ReasonOther        AgentReason = "other"
)

// AgentKind is the program that an agent runs.
type AgentKind string

const (
	KindClaude AgentKind = "claude"
	KindAgy    AgentKind = "agy"
)

// PromptMode says when a prompt reaches the agent.
type PromptMode string

const (
	ModeSteer PromptMode = "steer"
	ModeQueue PromptMode = "queue"
)

// AgentMode is a permission mode of an agent.
type AgentMode string

const (
	ModeDefault     AgentMode = "default"
	ModeAcceptEdits AgentMode = "acceptEdits"
	ModePlan        AgentMode = "plan"
	ModeAuto        AgentMode = "auto"
	ModeBypass      AgentMode = "bypass"
)

// SettingWhen says when an agent takes the next value of a setting.
type SettingWhen string

const (
	WhenNextTurn SettingWhen = "nextTurn"
	WhenSoon     SettingWhen = "soon"
	WhenTurnEnd  SettingWhen = "turnEnd"
)

// UsageSpan is how long a limit of a plan lasts.
type UsageSpan string

const (
	SpanFiveHours UsageSpan = "fiveHours"
	SpanSevenDays UsageSpan = "sevenDays"
)

// TaskKind is the kind of a running task of an agent.
type TaskKind string

const (
	TaskCommand  TaskKind = "command"
	TaskSubagent TaskKind = "subagent"
	TaskOther    TaskKind = "other"
)

// QueuedDo is what a queued message does with a prompt.
type QueuedDo string

const (
	DoSendNow QueuedDo = "sendNow"
	DoRemove  QueuedDo = "remove"
	DoResend  QueuedDo = "resend"
	DoDiscard QueuedDo = "discard"
)

// AgentPlace says where a new agent works.
type AgentPlace string

const (
	PlaceWorktree AgentPlace = "worktree"
	PlaceMain     AgentPlace = "main"
)

// ChangeScope is what loadChanges and loadDiff compare.
type ChangeScope string

const (
	ScopeBranch      ChangeScope = "branch"
	ScopeUncommitted ChangeScope = "uncommitted"
	ScopeTurn        ChangeScope = "turn"
)

// ChangeKind is how a file changed.
type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeModified ChangeKind = "modified"
	ChangeDeleted  ChangeKind = "deleted"
	ChangeRenamed  ChangeKind = "renamed"
	ChangeCopied   ChangeKind = "copied"
	ChangeType     ChangeKind = "type"
)

// DiffState says whether a diff has a text.
type DiffState string

const (
	DiffText      DiffState = "text"
	DiffBinary    DiffState = "binary"
	DiffTooLarge  DiffState = "tooLarge"
	DiffUnchanged DiffState = "unchanged"
)

// SetupDo is what a setup message does with a setup.
type SetupDo string

const (
	SetupRetry   SetupDo = "retry"
	SetupSkip    SetupDo = "skip"
	SetupStop    SetupDo = "stop"
	SetupDismiss SetupDo = "dismiss"
)

// SetupState is the state of the setup of a new worktree.
type SetupState string

const (
	SetupRunning  SetupState = "running"
	SetupStopping SetupState = "stopping"
	SetupStopped  SetupState = "stopped"
)

// AutomationState is the state of an automation run.
type AutomationState string

const (
	AutomationAsks    AutomationState = "asks"
	AutomationFailed  AutomationState = "failed"
	AutomationChanges AutomationState = "changes"
	AutomationFinding AutomationState = "finding"
	AutomationWorking AutomationState = "working"
)

// QueuedState is the state of a prompt that the agent has not taken yet.
type QueuedState string

const (
	QueuedWaiting QueuedState = "queued"
	QueuedSending QueuedState = "sending"
	QueuedUnsure  QueuedState = "unsure"
	QueuedFailed  QueuedState = "failed"
)

// ChasmState is the state of the server's connection to Chasm.
type ChasmState string

const (
	ChasmConnected  ChasmState = "connected"
	ChasmConnecting ChasmState = "connecting"
	ChasmOutdated   ChasmState = "outdated"
)

// ItemKind is the kind of a chat item.
type ItemKind string

const (
	ItemPrompt    ItemKind = "prompt"
	ItemReply     ItemKind = "reply"
	ItemReasoning ItemKind = "reasoning"
	ItemTool      ItemKind = "tool"
	ItemSubagent  ItemKind = "subagent"
	ItemPlan      ItemKind = "plan"
	ItemTodos     ItemKind = "todos"
	ItemNotice    ItemKind = "notice"
)

// ItemState is the state of a chat item.
type ItemState string

const (
	StateRunning     ItemState = "running"
	StateComplete    ItemState = "complete"
	StateFailed      ItemState = "failed"
	StateInterrupted ItemState = "interrupted"
)

// SectionFormat says how to show the text of a section.
type SectionFormat string

const (
	FormatMarkdown SectionFormat = "markdown"
	FormatCode     SectionFormat = "code"
	FormatDiff     SectionFormat = "diff"
)

// RequestKind is the kind of an open request.
type RequestKind string

const (
	RequestApproval    RequestKind = "approval"
	RequestQuestion    RequestKind = "question"
	RequestUnsupported RequestKind = "unsupported"
)

// ErrorCode is the code in an error message.
type ErrorCode string

const (
	ErrorProtocolVersion  ErrorCode = "protocol_version"
	ErrorBadMessage       ErrorCode = "bad_message"
	ErrorPairCodeInvalid  ErrorCode = "pair_code_invalid"
	ErrorUnknownAgent     ErrorCode = "unknown_agent"
	ErrorUnknownProject   ErrorCode = "unknown_project"
	ErrorUnknownItem      ErrorCode = "unknown_item"
	ErrorUnknownImage     ErrorCode = "unknown_image"
	ErrorUnknownPreview   ErrorCode = "unknown_preview"
	ErrorNoOpenChat       ErrorCode = "no_open_chat"
	ErrorServer           ErrorCode = "server_error"
	ErrorChasmUnavailable ErrorCode = "chasm_unavailable"
	ErrorOutdated         ErrorCode = "outdated"
	ErrorRejected         ErrorCode = "rejected"
)

// Messages from the phone. Each one except Hello has an ID that the server
// repeats in Re of its OK or Error answer. Action is the ULID that Chasm runs
// only one time.

// Hello is the first message on a connection.
type Hello struct {
	Protocol int    `json:"protocol"`
	App      string `json:"app"`
}

// OpenChat follows the chat of one agent.
type OpenChat struct {
	ID    int64  `json:"id"`
	Agent string `json:"agent"`
	Count int    `json:"count"`
}

// CloseChat stops following the open chat.
type CloseChat struct {
	ID int64 `json:"id"`
}

// LoadOlder asks for the items before the oldest one that the phone has.
type LoadOlder struct {
	ID int64 `json:"id"`
}

// OpenItem asks for the full content of one item of the open chat.
type OpenItem struct {
	ID   int64  `json:"id"`
	Item string `json:"item"`
}

// Prompt sends a prompt to an agent.
type Prompt struct {
	ID     int64      `json:"id"`
	Action string     `json:"action"`
	Agent  string     `json:"agent"`
	Text   string     `json:"text"`
	Mode   PromptMode `json:"mode"`
	Images []Image    `json:"images,omitempty"`
}

// Image describes an image that the Mac has. Image is its 64-char lowercase
// hex ID: the SHA-256 of the file for prompt attachments, or the SHA-256 of
// (session, item, index) for tool call images.
type Image struct {
	Image string `json:"image"`
	// Type is the media type, for example image/jpeg.
	Type   string `json:"type,omitempty"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	Bytes  int64  `json:"bytes,omitempty"`
}

// QueuedChange changes a prompt that the agent has not taken yet. The
// protocol calls this message "queued". Prompt is the action of the prompt
// message that sent it.
type QueuedChange struct {
	ID     int64    `json:"id"`
	Action string   `json:"action"`
	Agent  string   `json:"agent"`
	Prompt string   `json:"prompt"`
	Do     QueuedDo `json:"do"`
}

// Approve allows the tool call that an agent waits on.
type Approve struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Request string `json:"request"`
	Always  bool   `json:"always,omitempty"`
}

// Deny refuses a request of any kind.
type Deny struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Request string `json:"request"`
	Reason  string `json:"reason,omitempty"`
}

// Answer answers the questions of a request, in their order.
type Answer struct {
	ID      int64            `json:"id"`
	Action  string           `json:"action"`
	Agent   string           `json:"agent"`
	Request string           `json:"request"`
	Answers []QuestionAnswer `json:"answers"`
}

// QuestionAnswer is the answer to one question.
type QuestionAnswer struct {
	Labels []string `json:"labels"`
	Text   string   `json:"text,omitempty"`
}

// Interrupt stops the running turn of an agent.
type Interrupt struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Turn   string `json:"turn"`
}

// MarkSeen tells Chasm that the owner has read the reply of a turn.
type MarkSeen struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Turn   string `json:"turn"`
}

// MarkAutomationSeen tells Chasm that the owner has read an automation run.
type MarkAutomationSeen struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Run    string `json:"run"`
}

// Snooze sets an agent aside for a time.
type Snooze struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	// Until is the Unix time in seconds when the snooze ends, or nil to
	// snooze the agent until it needs the owner.
	Until *int64 `json:"until,omitempty"`
}

// Wake ends the snooze of an agent.
type Wake struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
}

// Archive stops an agent and takes it out of the agent list.
type Archive struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
}

// Unarchive undoes one Archive. Archive is the action of that message.
type Unarchive struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	Agent   string `json:"agent"`
	Archive string `json:"archive"`
}

// Rename gives an agent's chat a title. A blank title brings the agent's own
// title back.
type Rename struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Title  string `json:"title"`
}

// SetModel chooses the model of an agent, from its next turn on.
type SetModel struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Model  string `json:"model"`
}

// SetEffort chooses the reasoning effort of an agent, from its next turn on.
type SetEffort struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Effort string `json:"effort"`
}

// SetMode chooses the permission mode of an agent.
type SetMode struct {
	ID     int64     `json:"id"`
	Action string    `json:"action"`
	Agent  string    `json:"agent"`
	Mode   AgentMode `json:"mode"`
}

// StopTask stops one background command or one subagent. Task is the ID in
// ChatState.
type StopTask struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Task   string `json:"task"`
}

// LoadModels asks for the models that a new agent can start with.
type LoadModels struct {
	ID      int64     `json:"id"`
	Project string    `json:"project"`
	Kind    AgentKind `json:"kind"`
}

// NewAgent starts a new agent in a project. Text and Images are the first
// prompt. They, Model, and Effort are only for PlaceWorktree.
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

// SetupChange changes the setup of a new worktree. The protocol calls this
// message "setup".
type SetupChange struct {
	ID     int64  `json:"id"`
	Action string `json:"action"`
	Setup  string `json:"setup"`
	// Attempt is the attempt that the owner saw.
	Attempt string  `json:"attempt"`
	Do      SetupDo `json:"do"`
}

// OpenPreview opens a dev server of an agent for a web view.
type OpenPreview struct {
	ID    int64  `json:"id"`
	Agent string `json:"agent"`
	Port  int    `json:"port"`
}

// LoadChanges asks for the files that changed in the worktree of an agent.
// Turn is only for ScopeTurn.
type LoadChanges struct {
	ID    int64       `json:"id"`
	Agent string      `json:"agent"`
	Scope ChangeScope `json:"scope"`
	Turn  string      `json:"turn,omitempty"`
}

// LoadDiff asks for the diff of one file of LoadChanges.
type LoadDiff struct {
	ID      int64       `json:"id"`
	Agent   string      `json:"agent"`
	Scope   ChangeScope `json:"scope"`
	Turn    string      `json:"turn,omitempty"`
	Path    string      `json:"path"`
	OldPath string      `json:"oldPath,omitempty"`
}

// SetAwake sets or cancels the server's manual keep-awake timer.
type SetAwake struct {
	ID      int64 `json:"id"`
	Seconds int   `json:"seconds"`
}

// PushConfig registers the device's APNs token and notification preferences.
type PushConfig struct {
	ID           int64  `json:"id"`
	Token        string `json:"token,omitempty"`
	Sandbox      bool   `json:"sandbox,omitempty"`
	NotifyAlways bool   `json:"notifyAlways"`
	NotifyDone   bool   `json:"notifyDone"`
}

// AppState tells the server if the app is active on the device's screen.
type AppState struct {
	ID     int64 `json:"id"`
	Active bool  `json:"active"`
}

// LiveActivityConfig registers the device's push-to-start token for the Live
// Activity panel.
type LiveActivityConfig struct {
	ID      int64  `json:"id"`
	Token   string `json:"token,omitempty"`
	Sandbox bool   `json:"sandbox,omitempty"`
	Enabled bool   `json:"enabled"`
}

// Welcome answers Hello.
type Welcome struct {
	Protocol int    `json:"protocol"`
	Server   string `json:"server"`
	Hostname string `json:"hostname"`
}

// Chasm is the server's connection to Chasm.
type Chasm struct {
	State   ChasmState `json:"state"`
	Message string     `json:"message,omitempty"`
}

// Profile is a label and hex color that group projects and agents.
type Profile struct {
	Label string `json:"label"`
	Color string `json:"color"`
}

// UsageLimit describes when a rate-limited agent resets and whether it
// continues on its own.
type UsageLimit struct {
	ResetsAt  *int64 `json:"resetsAt,omitempty"`
	Continues bool   `json:"continues,omitempty"`
}

// Agent is one agent of Chasm. Optional fields that are empty are absent in
// JSON.
type Agent struct {
	Agent   string `json:"agent"`
	Project string `json:"project"`
	// ProjectID is empty when Chasm has no project for the agent.
	ProjectID     string      `json:"projectId,omitempty"`
	Profile       *Profile    `json:"profile,omitempty"`
	Worktree      string      `json:"worktree"`
	Branch        string      `json:"branch,omitempty"`
	Status        AgentStatus `json:"status"`
	Reason        AgentReason `json:"reason,omitempty"`
	OpenRequest   string      `json:"openRequest,omitempty"`
	OpenRequestID string      `json:"openRequestId,omitempty"`
	// Since is the Unix time in seconds when the agent got this status, or of
	// the last activity of an idle agent.
	Since       *int64    `json:"since,omitempty"`
	Title       string    `json:"title,omitempty"`
	Kind        AgentKind `json:"kind"`
	Model       string    `json:"model,omitempty"`
	Uncommitted bool      `json:"uncommitted,omitempty"`
	Commits     int       `json:"commits,omitempty"`
	// Main means that the worktree is the project's main checkout.
	Main bool `json:"main,omitempty"`
	// Added and Deleted count the lines of the worktree's changes, compared
	// with its base.
	Added   int `json:"added,omitempty"`
	Deleted int `json:"deleted,omitempty"`
	// Subagents are the subagents that work now, in the order in which they
	// started.
	Subagents []Subagent `json:"subagents,omitempty"`
	Snoozed   bool       `json:"snoozed,omitempty"`
	// SnoozedUntil is the Unix time in seconds when the snooze ends, or nil
	// for a snooze that has no end time.
	SnoozedUntil *int64 `json:"snoozedUntil,omitempty"`
	// SnoozedUntilWoken means that the snooze ends only when the owner wakes
	// the agent.
	SnoozedUntilWoken bool `json:"snoozedUntilWoken,omitempty"`
	// Previews are the dev servers that show a web page, sorted by port.
	Previews []AgentPreview `json:"previews,omitempty"`
	// StartedBy is the action of the NewAgent message that started the agent.
	StartedBy  string      `json:"startedBy,omitempty"`
	UsageLimit *UsageLimit `json:"usageLimit,omitempty"`
}

// AgentPreview is a dev server of an agent, or of its worktree.
type AgentPreview struct {
	Port    int    `json:"port"`
	Command string `json:"command,omitempty"`
}

// Subagent is a subagent that works now.
type Subagent struct {
	Title string `json:"title"`
	// Since is the Unix time in seconds when the subagent started.
	Since *int64 `json:"since,omitempty"`
	// Approval means that a tool call of the subagent waits for approval.
	Approval bool `json:"approval,omitempty"`
}

// Agents is the full list of agents.
type Agents struct {
	Agents []Agent `json:"agents"`
}

// Projects is the projects in which the owner can start an agent.
type Projects struct {
	Projects []Project `json:"projects"`
}

// Project is one project of Chasm.
type Project struct {
	Project string   `json:"project"`
	Name    string   `json:"name"`
	Profile *Profile `json:"profile,omitempty"`
	// Kind is the kind of the last agent that the owner started in the
	// project, or empty.
	Kind AgentKind `json:"kind,omitempty"`
	// Worktrees means that the project is a git repository.
	Worktrees bool `json:"worktrees,omitempty"`
}

// AutomationRun is one automation run of Chasm.
type AutomationRun struct {
	Automation string          `json:"automation"`
	Run        string          `json:"run,omitempty"`
	Name       string          `json:"name"`
	Project    string          `json:"project"`
	ProjectID  string          `json:"projectId,omitempty"`
	Profile    *Profile        `json:"profile,omitempty"`
	Kind       AutomationState `json:"kind"`
	Summary    string          `json:"summary"`
	Detail     string          `json:"detail,omitempty"`
	At         *int64          `json:"at,omitempty"`
	Seen       bool            `json:"seen,omitempty"`
	Chat       *Agent          `json:"chat,omitempty"`
}

// Automations is the full list of automation runs.
type Automations struct {
	Automations []AutomationRun `json:"automations"`
}

// Setups is the setups of new worktrees that run or stopped.
type Setups struct {
	Setups []Setup `json:"setups"`
}

// Setup is the setup of one new worktree.
type Setup struct {
	Setup   string     `json:"setup"`
	Attempt string     `json:"attempt"`
	Project string     `json:"project"`
	Branch  string     `json:"branch,omitempty"`
	Agent   string     `json:"agent,omitempty"`
	State   SetupState `json:"state"`
	Step    string     `json:"step,omitempty"`
	// Message and Output say why the setup stopped.
	Message string `json:"message,omitempty"`
	Output  string `json:"output,omitempty"`
	CanSkip bool   `json:"canSkip,omitempty"`
	// Since is the Unix time in seconds when the current or last attempt
	// started.
	Since *int64 `json:"since,omitempty"`
}

// Usage is how much of the owner's plans is used.
type Usage struct {
	Plans []UsagePlan `json:"plans"`
}

// UsagePlan is the usage that one kind of agent reported last, at the Unix
// time At in seconds.
type UsagePlan struct {
	Kind    AgentKind     `json:"kind"`
	At      int64         `json:"at"`
	Windows []UsageWindow `json:"windows"`
}

// UsageWindow is one limit of a plan.
type UsageWindow struct {
	Span UsageSpan `json:"span"`
	// Used is in percent, and can be more than 100.
	Used int `json:"used"`
	// Ends is the Unix time in seconds when the limit starts again from 0.
	Ends int64 `json:"ends"`
	// Group names the models that the limit is for, or is empty for all.
	Group string `json:"group,omitempty"`
}

// Item is one item of a chat.
type Item struct {
	ID    string    `json:"id"`
	Pos   int64     `json:"pos"`
	At    int64     `json:"at"`
	Kind  ItemKind  `json:"kind"`
	State ItemState `json:"state"`
	Text  string    `json:"text"`
	// Cut means that Text is only the start of a longer text.
	Cut    bool   `json:"cut,omitempty"`
	Detail bool   `json:"detail,omitempty"`
	From   string `json:"from,omitempty"`
	// Images are the images of a prompt or tool call result. Text does not name them.
	Images []Image `json:"images,omitempty"`
}

// Chat is the newest items of the open chat. The phone replaces all items
// that it has for the agent.
type Chat struct {
	Agent string `json:"agent"`
	Items []Item `json:"items"`
	Older bool   `json:"older"`
}

// ChatOlder answers LoadOlder.
type ChatOlder struct {
	Agent string `json:"agent"`
	Items []Item `json:"items"`
	Older bool   `json:"older"`
}

// ChatUpdate holds items that are new, changed, or gone.
type ChatUpdate struct {
	Agent   string   `json:"agent"`
	Items   []Item   `json:"items"`
	Removed []string `json:"removed,omitempty"`
}

// ChatText is more text for one item. Offset is the length of the item's text
// before this text, in UTF-8 bytes.
type ChatText struct {
	Agent  string `json:"agent"`
	Item   string `json:"item"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}

// Section is one part of the content of an item or a request.
type Section struct {
	Title  string        `json:"title,omitempty"`
	Format SectionFormat `json:"format"`
	Text   string        `json:"text"`
	// Cut means that Text is only the start of a longer text. Only a section
	// of a request has it.
	Cut bool `json:"cut,omitempty"`
}

// ItemDetail answers OpenItem. Cut means that the server left out a part.
type ItemDetail struct {
	Re       int64     `json:"re"`
	Item     string    `json:"item"`
	Sections []Section `json:"sections"`
	Cut      bool      `json:"cut,omitempty"`
}

// ChatState is what the open chat waits for.
type ChatState struct {
	Agent     string         `json:"agent"`
	Turn      string         `json:"turn,omitempty"`
	TurnSince *int64         `json:"turnSince,omitempty"`
	LastTurn  string         `json:"lastTurn,omitempty"`
	Unread    bool           `json:"unread,omitempty"`
	Requests  []Request      `json:"requests"`
	Queued    []QueuedPrompt `json:"queued"`
	Tasks     []Task         `json:"tasks,omitempty"`
}

// Task is a background command or a subagent that runs now.
type Task struct {
	Task  string   `json:"task"`
	Kind  TaskKind `json:"kind"`
	Title string   `json:"title"`
	// Since is the Unix time in seconds when the task started.
	Since *int64 `json:"since,omitempty"`
	// CanStop means that StopTask works for this task.
	CanStop bool `json:"canStop,omitempty"`
}

// Request is an open request of an agent.
type Request struct {
	Request  string      `json:"request"`
	Kind     RequestKind `json:"kind"`
	Title    string      `json:"title"`
	Sections []Section   `json:"sections,omitempty"`
	// Always says what the owner allows with "always". It is empty when
	// Chasm offers no such choice.
	Always      string     `json:"always,omitempty"`
	TakesReason bool       `json:"takesReason,omitempty"`
	Questions   []Question `json:"questions,omitempty"`
}

// Question is one question of a request.
type Question struct {
	Question  string           `json:"question"`
	Header    string           `json:"header,omitempty"`
	Options   []QuestionOption `json:"options"`
	Multiple  bool             `json:"multiple,omitempty"`
	OwnAnswer bool             `json:"ownAnswer,omitempty"`
}

// QuestionOption is one option of a question.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QueuedPrompt is a prompt that the agent has not taken yet. Prompt is the
// action of the prompt message that sent it.
type QueuedPrompt struct {
	Prompt string      `json:"prompt"`
	Text   string      `json:"text"`
	Mode   PromptMode  `json:"mode"`
	State  QueuedState `json:"state"`
	Images []Image     `json:"images,omitempty"`
}

// Settings is the model, the effort, and the mode of the open chat's agent,
// and what the owner can choose.
type Settings struct {
	Agent  string       `json:"agent"`
	Model  Setting      `json:"model"`
	Effort Setting      `json:"effort"`
	Mode   Setting      `json:"mode"`
	Models []Model      `json:"models"`
	Modes  []ModeOption `json:"modes"`
}

// Setting is one setting of an agent. Next is the value that the agent does
// not use yet, and When says when it takes it.
type Setting struct {
	Now  string      `json:"now,omitempty"`
	Next string      `json:"next,omitempty"`
	When SettingWhen `json:"when,omitempty"`
}

// ModeOption is a permission mode that the owner can choose. Off says why the
// owner cannot choose it now.
type ModeOption struct {
	Mode AgentMode `json:"mode"`
	Off  string    `json:"off,omitempty"`
}

// Models answers LoadModels.
type Models struct {
	Re     int64   `json:"re"`
	Models []Model `json:"models"`
}

// Model is a model that the owner can choose.
type Model struct {
	Model         string   `json:"model"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	// Default means that a new agent uses this model when the owner chooses
	// none.
	Default bool `json:"default,omitempty"`
}

// Commands is the slash commands and skills of the open chat's agent.
type Commands struct {
	Agent    string    `json:"agent"`
	Commands []Command `json:"commands"`
}

// Command is one slash command or skill.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Arguments   string `json:"arguments,omitempty"`
}

// Preview answers OpenPreview. Token is the value of the cookie
// rekku_preview.
type Preview struct {
	Re    int64  `json:"re"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

// Changes answers LoadChanges. Message says why there is nothing to compare.
type Changes struct {
	Re      int64         `json:"re"`
	Files   []ChangedFile `json:"files"`
	More    int           `json:"more,omitempty"`
	Message string        `json:"message,omitempty"`
	Turns   []ChangeTurn  `json:"turns,omitempty"`
}

// ChangedFile is one file of Changes.
type ChangedFile struct {
	Path    string     `json:"path"`
	OldPath string     `json:"oldPath,omitempty"`
	Change  ChangeKind `json:"change"`
	Added   int        `json:"added,omitempty"`
	Deleted int        `json:"deleted,omitempty"`
	Binary  bool       `json:"binary,omitempty"`
}

// ChangeTurn is one turn that LoadChanges can show.
type ChangeTurn struct {
	Turn  string `json:"turn"`
	Title string `json:"title"`
	At    int64  `json:"at"`
}

// Diff answers LoadDiff. Cut means that Text is only the start of the diff.
type Diff struct {
	Re    int64     `json:"re"`
	State DiffState `json:"state"`
	Text  string    `json:"text,omitempty"`
	Cut   bool      `json:"cut,omitempty"`
}

// Awake is the keep-awake state of the Mac.
type Awake struct {
	Active       bool   `json:"active"`
	ActiveAgents int    `json:"activeAgents"`
	ManualUntil  *int64 `json:"manualUntil,omitempty"`
}

// OK answers a request that worked. Re is the ID of the request.
type OK struct {
	Re int64 `json:"re"`
}

// Error answers a request that failed, or reports a problem with the
// connection. Re is nil when the error belongs to no request; a pointer is
// needed because 0 is a valid request ID.
type Error struct {
	Re      *int64    `json:"re,omitempty"`
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// HTTP bodies. They have no type field. POST /v1/images answers with an Image.

// PairRequest is the body of POST /v1/pair.
type PairRequest struct {
	Code       string `json:"code"`
	DeviceName string `json:"deviceName"`
}

// PairResponse is the 200 answer of POST /v1/pair.
type PairResponse struct {
	DeviceID string `json:"deviceId"`
	Token    string `json:"token"`
}

// HTTPError is the body of an HTTP answer to a request that failed.
type HTTPError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// PanelState is the content of the Live Activity panel. It goes to APNs as
// the content-state of an ActivityKit push, not through the WebSocket, so it
// has no type field. Required fields are always present so ActivityKit's
// default JSONDecoder can decode the payload; optional fields (AwakeUntil on
// PanelState; Reason, Automation, Since, Added, Deleted, Subagents, Request,
// and RequestSummary on PanelRow) are absent when zero, empty, or false.
type PanelState struct {
	Waiting int        `json:"waiting"`
	Working int        `json:"working"`
	Done    int        `json:"done"`
	Rows    []PanelRow `json:"rows"`
	// More is the number of agents that have no row.
	More int `json:"more"`
	// AwakeUntil is the Unix time in seconds when keep-awake ends, or 0 if
	// not set.
	AwakeUntil int64 `json:"awakeUntil,omitempty"`
}

// PanelRow is one agent in the panel. It has no agent title, because the
// lock screen is visible to other persons. RequestSummary is shown only when
// the device is unlocked (.privacySensitive()).
type PanelRow struct {
	Agent   string `json:"agent"`
	Project string `json:"project"`
	// Branch is the git branch, or the worktree name if the agent has no
	// branch.
	Branch     string      `json:"branch"`
	Status     AgentStatus `json:"status"`
	Reason     AgentReason `json:"reason,omitempty"`
	Automation bool        `json:"automation,omitempty"`
	// Since is the Unix time in seconds when the agent got this status, or
	// 0 if it is not known.
	Since          int64  `json:"since,omitempty"`
	Added          int    `json:"added,omitempty"`
	Deleted        int    `json:"deleted,omitempty"`
	Subagents      int    `json:"subagents,omitempty"`
	Request        string `json:"request,omitempty"`
	RequestSummary string `json:"requestSummary,omitempty"`
}

// A nil slice would encode as null, and the protocol never uses null.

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

func (p PanelState) MarshalJSON() ([]byte, error) {
	type plain PanelState
	p.Rows = orEmpty(p.Rows)
	return json.Marshal(plain(p))
}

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
func (Changes) messageType() string            { return "changes" }
func (Diff) messageType() string               { return "diff" }
func (SetModel) messageType() string           { return "setModel" }
func (SetEffort) messageType() string          { return "setEffort" }
func (SetMode) messageType() string            { return "setMode" }
func (StopTask) messageType() string           { return "stopTask" }
func (LoadModels) messageType() string         { return "loadModels" }
func (Settings) messageType() string           { return "settings" }
func (Models) messageType() string             { return "models" }
func (SetAwake) messageType() string           { return "setAwake" }
func (PushConfig) messageType() string         { return "pushConfig" }
func (AppState) messageType() string           { return "appState" }
func (LiveActivityConfig) messageType() string { return "liveActivityConfig" }
func (Welcome) messageType() string            { return "welcome" }
func (Chasm) messageType() string              { return "chasm" }
func (Agents) messageType() string             { return "agents" }
func (Projects) messageType() string           { return "projects" }
func (Automations) messageType() string        { return "automations" }
func (Setups) messageType() string             { return "setups" }
func (Usage) messageType() string              { return "usage" }
func (Chat) messageType() string               { return "chat" }
func (ChatOlder) messageType() string          { return "chatOlder" }
func (ChatUpdate) messageType() string         { return "chatUpdate" }
func (ChatText) messageType() string           { return "chatText" }
func (ItemDetail) messageType() string         { return "itemDetail" }
func (ChatState) messageType() string          { return "chatState" }
func (Commands) messageType() string           { return "commands" }
func (Preview) messageType() string            { return "preview" }
func (Awake) messageType() string              { return "awake" }
func (OK) messageType() string                 { return "ok" }
func (Error) messageType() string              { return "error" }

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

func (Welcome) serverMessage()     {}
func (Chasm) serverMessage()       {}
func (Agents) serverMessage()      {}
func (Projects) serverMessage()    {}
func (Automations) serverMessage() {}
func (Setups) serverMessage()      {}
func (Usage) serverMessage()       {}
func (Chat) serverMessage()        {}
func (ChatOlder) serverMessage()   {}
func (ChatUpdate) serverMessage()  {}
func (ChatText) serverMessage()    {}
func (ItemDetail) serverMessage()  {}
func (ChatState) serverMessage()   {}
func (Commands) serverMessage()    {}
func (Preview) serverMessage()     {}
func (Changes) serverMessage()     {}
func (Diff) serverMessage()        {}
func (Settings) serverMessage()    {}
func (Models) serverMessage()      {}
func (Awake) serverMessage()       {}
func (OK) serverMessage()          {}
func (Error) serverMessage()       {}

// Encode returns the JSON of msg with its type field.
func Encode(msg Message) ([]byte, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	typ, err := json.Marshal(msg.messageType())
	if err != nil {
		return nil, err
	}
	// body is a JSON object: replace its opening brace with one that is
	// followed by the type field.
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

// DecodeClient decodes a message from the phone. It returns an error that
// wraps ErrUnknownType for a type that it does not know, and ErrNoType for a
// message without a type.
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
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
}

// DecodeServer decodes a message from the server. It returns an error that
// wraps ErrUnknownType for a type that it does not know, and ErrNoType for a
// message without a type.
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
	case "awake":
		return decodeInto[Awake](data)
	case "ok":
		return decodeInto[OK](data)
	case "error":
		return decodeInto[Error](data)
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
}
