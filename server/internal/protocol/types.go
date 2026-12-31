// Package protocol holds the types and JSON encoding of the Rekku protocol.
package protocol

import "errors"

const Version = 2

// ErrUnknownType means a JSON message has a type that the decoder does not
// know. Receivers ignore such messages.
var ErrUnknownType = errors.New("protocol: unknown message type")

// ErrNoType means a JSON message has no type field, or an empty one.
var ErrNoType = errors.New("protocol: message has no type")

type Message interface {
	messageType() string
}

type ClientMessage interface {
	Message
	clientMessage()
}

type ServerMessage interface {
	Message
	serverMessage()
}

// The string types below can hold values not listed here. Receivers must keep them.

type AgentStatus string

const (
	AgentWaiting AgentStatus = "waiting"
	AgentWorking AgentStatus = "working"
	AgentDone    AgentStatus = "done"
	AgentIdle    AgentStatus = "idle"
)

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

type AgentKind string

const (
	KindClaude AgentKind = "claude"
	KindAgy    AgentKind = "agy"
)

type PromptMode string

const (
	ModeSteer PromptMode = "steer"
	ModeQueue PromptMode = "queue"
)

type AgentMode string

const (
	ModeDefault     AgentMode = "default"
	ModeAcceptEdits AgentMode = "acceptEdits"
	ModePlan        AgentMode = "plan"
	ModeAuto        AgentMode = "auto"
	ModeBypass      AgentMode = "bypass"
)

type SettingWhen string

const (
	WhenNextTurn SettingWhen = "nextTurn"
	WhenSoon     SettingWhen = "soon"
	WhenTurnEnd  SettingWhen = "turnEnd"
)

type UsageSpan string

const (
	SpanFiveHours UsageSpan = "fiveHours"
	SpanSevenDays UsageSpan = "sevenDays"
)

type TaskKind string

const (
	TaskCommand  TaskKind = "command"
	TaskSubagent TaskKind = "subagent"
	TaskOther    TaskKind = "other"
)

type QueuedDo string

const (
	DoSendNow QueuedDo = "sendNow"
	DoRemove  QueuedDo = "remove"
	DoResend  QueuedDo = "resend"
	DoDiscard QueuedDo = "discard"
	DoEdit    QueuedDo = "edit"
)

type AgentPlace string

const (
	PlaceWorktree AgentPlace = "worktree"
	PlaceMain     AgentPlace = "main"
)

type ChangeScope string

const (
	ScopeBranch      ChangeScope = "branch"
	ScopeUncommitted ChangeScope = "uncommitted"
	ScopeTurn        ChangeScope = "turn"
)

type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeModified ChangeKind = "modified"
	ChangeDeleted  ChangeKind = "deleted"
	ChangeRenamed  ChangeKind = "renamed"
	ChangeCopied   ChangeKind = "copied"
	ChangeType     ChangeKind = "type"
)

type DiffState string

const (
	DiffText      DiffState = "text"
	DiffBinary    DiffState = "binary"
	DiffTooLarge  DiffState = "tooLarge"
	DiffUnchanged DiffState = "unchanged"
)

type SetupDo string

const (
	SetupRetry   SetupDo = "retry"
	SetupSkip    SetupDo = "skip"
	SetupStop    SetupDo = "stop"
	SetupDismiss SetupDo = "dismiss"
)

type SetupState string

const (
	SetupRunning  SetupState = "running"
	SetupStopping SetupState = "stopping"
	SetupStopped  SetupState = "stopped"
)

type AutomationState string

const (
	AutomationAsks    AutomationState = "asks"
	AutomationFailed  AutomationState = "failed"
	AutomationChanges AutomationState = "changes"
	AutomationFinding AutomationState = "finding"
	AutomationWorking AutomationState = "working"
)

type QueuedState string

const (
	QueuedWaiting QueuedState = "queued"
	QueuedSending QueuedState = "sending"
	QueuedUnsure  QueuedState = "unsure"
	QueuedFailed  QueuedState = "failed"
)

type ChasmState string

const (
	ChasmConnected  ChasmState = "connected"
	ChasmConnecting ChasmState = "connecting"
	ChasmOutdated   ChasmState = "outdated"
)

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

type ItemState string

const (
	StateRunning     ItemState = "running"
	StateComplete    ItemState = "complete"
	StateFailed      ItemState = "failed"
	StateInterrupted ItemState = "interrupted"
)

type SectionFormat string

const (
	FormatMarkdown SectionFormat = "markdown"
	FormatCode     SectionFormat = "code"
	FormatDiff     SectionFormat = "diff"
)

type RequestKind string

const (
	RequestApproval    RequestKind = "approval"
	RequestQuestion    RequestKind = "question"
	RequestUnsupported RequestKind = "unsupported"
)

// FeatureSearch means that the server can search past chats and find the
// prompts and messages of an open chat.
const FeatureSearch = "search"

// FeatureHandOver means that the server takes handOver.
const FeatureHandOver = "handOver"

type PastChatState string

const (
	// PastChatOpen means that the chat is in the agent list.
	PastChatOpen     PastChatState = "open"
	PastChatArchived PastChatState = "archived"
	// PastChatPast means that the chat is only in the history of its program.
	PastChatPast PastChatState = "past"
)

type SnippetAuthor string

const (
	ByPrompt SnippetAuthor = "prompt"
	ByReply  SnippetAuthor = "reply"
)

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
	// ErrorDraftConflict means that the draft or the edit changed elsewhere
	// since the revision that the phone gave.
	ErrorDraftConflict ErrorCode = "draft_conflict"
	// ErrorUnknownChat means that Chasm's history does not have the past chat.
	ErrorUnknownChat ErrorCode = "unknown_chat"
)
