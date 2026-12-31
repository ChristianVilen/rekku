package protocol

type Welcome struct {
	Protocol int    `json:"protocol"`
	Server   string `json:"server"`
	Hostname string `json:"hostname"`
	// Features names the parts that a server of an older version does not have.
	Features []string `json:"features,omitempty"`
}

type Chasm struct {
	State   ChasmState `json:"state"`
	Message string     `json:"message,omitempty"`
}

type Profile struct {
	Label string `json:"label"`
	Color string `json:"color"`
}

type UsageLimit struct {
	ResetsAt  *int64 `json:"resetsAt,omitempty"`
	Continues bool   `json:"continues,omitempty"`
}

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
	// Since is Unix seconds when the agent entered this status, or its last
	// activity when idle.
	Since       *int64    `json:"since,omitempty"`
	Title       string    `json:"title,omitempty"`
	Kind        AgentKind `json:"kind"`
	Model       string    `json:"model,omitempty"`
	Uncommitted bool      `json:"uncommitted,omitempty"`
	Commits     int       `json:"commits,omitempty"`
	Main        bool      `json:"main,omitempty"`
	// Added and Deleted count changed lines relative to the worktree base.
	Added             int            `json:"added,omitempty"`
	Deleted           int            `json:"deleted,omitempty"`
	Subagents         []Subagent     `json:"subagents,omitempty"`
	Snoozed           bool           `json:"snoozed,omitempty"`
	SnoozedUntil      *int64         `json:"snoozedUntil,omitempty"`
	SnoozedUntilWoken bool           `json:"snoozedUntilWoken,omitempty"`
	Previews          []AgentPreview `json:"previews,omitempty"`
	// StartedBy is the action ID of the NewAgent, ContinueChat, or HandOver
	// message that started the agent.
	StartedBy  string      `json:"startedBy,omitempty"`
	UsageLimit *UsageLimit `json:"usageLimit,omitempty"`
	// Draft is the start of the unsent text of the chat.
	Draft string `json:"draft,omitempty"`
	// StuckPrompts counts the queued prompts that stand still until the owner acts.
	StuckPrompts int `json:"stuckPrompts,omitempty"`
	// Muted is for the server only and is not sent: the owner muted the project in Chasm.
	Muted bool `json:"-"`
}

type AgentPreview struct {
	Port    int    `json:"port"`
	Command string `json:"command,omitempty"`
}

type Subagent struct {
	Title    string `json:"title"`
	Since    *int64 `json:"since,omitempty"`
	Approval bool   `json:"approval,omitempty"`
}

type Agents struct {
	Agents []Agent `json:"agents"`
}

type Projects struct {
	Projects []Project `json:"projects"`
}

type Project struct {
	Project   string    `json:"project"`
	Name      string    `json:"name"`
	Profile   *Profile  `json:"profile,omitempty"`
	Kind      AgentKind `json:"kind,omitempty"`
	Worktrees bool      `json:"worktrees,omitempty"`
}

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
	// Muted is for the server only and is not sent: the owner muted the project in Chasm.
	Muted bool `json:"-"`
	// FailureID is for the server only and is not sent: the same for all runs that fail in a row for one reason.
	FailureID string `json:"-"`
}

type Automations struct {
	Automations []AutomationRun `json:"automations"`
}

type Setups struct {
	Setups []Setup `json:"setups"`
}

type Setup struct {
	Setup   string     `json:"setup"`
	Attempt string     `json:"attempt"`
	Project string     `json:"project"`
	Branch  string     `json:"branch,omitempty"`
	Agent   string     `json:"agent,omitempty"`
	State   SetupState `json:"state"`
	Step    string     `json:"step,omitempty"`
	Message string     `json:"message,omitempty"`
	Output  string     `json:"output,omitempty"`
	CanSkip bool       `json:"canSkip,omitempty"`
	Since   *int64     `json:"since,omitempty"`
}

type Usage struct {
	Plans []UsagePlan `json:"plans"`
}

type UsagePlan struct {
	Kind    AgentKind     `json:"kind"`
	At      int64         `json:"at"`
	Windows []UsageWindow `json:"windows"`
}

type UsageWindow struct {
	Span  UsageSpan `json:"span"`
	Used  int       `json:"used"`
	Ends  int64     `json:"ends"`
	Group string    `json:"group,omitempty"`
}

type Item struct {
	ID     string    `json:"id"`
	Pos    int64     `json:"pos"`
	At     int64     `json:"at"`
	Kind   ItemKind  `json:"kind"`
	State  ItemState `json:"state"`
	Text   string    `json:"text"`
	Cut    bool      `json:"cut,omitempty"`
	Detail bool      `json:"detail,omitempty"`
	From   string    `json:"from,omitempty"`
	Images []Image   `json:"images,omitempty"`
}

// Chat replaces all items the phone holds for Agent.
type Chat struct {
	Agent string `json:"agent"`
	Items []Item `json:"items"`
	Older bool   `json:"older"`
}

type ChatOlder struct {
	Agent string `json:"agent"`
	Items []Item `json:"items"`
	Older bool   `json:"older"`
}

type ChatUpdate struct {
	Agent   string   `json:"agent"`
	Items   []Item   `json:"items"`
	Removed []string `json:"removed,omitempty"`
}

// ChatText appends text starting at UTF-8 byte Offset in the item's text.
type ChatText struct {
	Agent  string `json:"agent"`
	Item   string `json:"item"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}

type Section struct {
	Title  string        `json:"title,omitempty"`
	Format SectionFormat `json:"format"`
	Text   string        `json:"text"`
	Cut    bool          `json:"cut,omitempty"`
}

type ItemDetail struct {
	Re       int64     `json:"re"`
	Item     string    `json:"item"`
	Sections []Section `json:"sections"`
	Cut      bool      `json:"cut,omitempty"`
}

type ChatState struct {
	Agent     string         `json:"agent"`
	Turn      string         `json:"turn,omitempty"`
	TurnSince *int64         `json:"turnSince,omitempty"`
	LastTurn  string         `json:"lastTurn,omitempty"`
	Unread    bool           `json:"unread,omitempty"`
	Requests  []Request      `json:"requests"`
	Queued    []QueuedPrompt `json:"queued"`
	Tasks     []Task         `json:"tasks,omitempty"`
	// QueueNote says why the queue waits, ready to show.
	QueueNote string `json:"queueNote,omitempty"`
	// QueueStuck means that the queue stands still until the owner acts.
	QueueStuck bool `json:"queueStuck,omitempty"`
}

// Compose is the unsent text of the open chat. It is sent after the chat opens
// and each time that Draft or Edit changes.
type Compose struct {
	Agent string      `json:"agent"`
	Draft *Draft      `json:"draft,omitempty"`
	Edit  *QueuedEdit `json:"edit,omitempty"`
}

type Draft struct {
	Rev    int         `json:"rev"`
	Text   string      `json:"text"`
	Images []Image     `json:"images,omitempty"`
	Files  []DraftFile `json:"files,omitempty"`
}

// DraftFile is an attachment that the phone cannot show. File is opaque and
// Name is ready to show.
type DraftFile struct {
	File string `json:"file"`
	Name string `json:"name"`
}

// QueuedEdit is the open edit of a queued prompt.
type QueuedEdit struct {
	Edit   string `json:"edit"`
	Prompt string `json:"prompt"`
	// Holds means that the prompt waits for the edit.
	Holds bool  `json:"holds,omitempty"`
	Draft Draft `json:"draft"`
}

type Task struct {
	Task    string   `json:"task"`
	Kind    TaskKind `json:"kind"`
	Title   string   `json:"title"`
	Since   *int64   `json:"since,omitempty"`
	CanStop bool     `json:"canStop,omitempty"`
}

type Request struct {
	Request     string      `json:"request"`
	Kind        RequestKind `json:"kind"`
	Title       string      `json:"title"`
	Sections    []Section   `json:"sections,omitempty"`
	Always      string      `json:"always,omitempty"`
	TakesReason bool        `json:"takesReason,omitempty"`
	Questions   []Question  `json:"questions,omitempty"`
}

type Question struct {
	Question  string           `json:"question"`
	Header    string           `json:"header,omitempty"`
	Options   []QuestionOption `json:"options"`
	Multiple  bool             `json:"multiple,omitempty"`
	OwnAnswer bool             `json:"ownAnswer,omitempty"`
}

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type QueuedPrompt struct {
	Prompt string      `json:"prompt"`
	Text   string      `json:"text"`
	Mode   PromptMode  `json:"mode"`
	State  QueuedState `json:"state"`
	Images []Image     `json:"images,omitempty"`
	// Editable means that the owner can begin to edit the prompt.
	Editable bool `json:"editable,omitempty"`
}

type Settings struct {
	Agent  string       `json:"agent"`
	Model  Setting      `json:"model"`
	Effort Setting      `json:"effort"`
	Mode   Setting      `json:"mode"`
	Models []Model      `json:"models"`
	Modes  []ModeOption `json:"modes"`
}

type Setting struct {
	Now  string      `json:"now,omitempty"`
	Next string      `json:"next,omitempty"`
	When SettingWhen `json:"when,omitempty"`
}

type ModeOption struct {
	Mode AgentMode `json:"mode"`
	Off  string    `json:"off,omitempty"`
}

type Models struct {
	Re     int64   `json:"re"`
	Models []Model `json:"models"`
}

type Model struct {
	Model         string   `json:"model"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	Default       bool     `json:"default,omitempty"`
}

type Commands struct {
	Agent    string    `json:"agent"`
	Commands []Command `json:"commands"`
}

type Command struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Arguments   string `json:"arguments,omitempty"`
}

// Preview answers OpenPreview. Token is the rekku_preview cookie value.
type Preview struct {
	Re    int64  `json:"re"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type Changes struct {
	Re      int64         `json:"re"`
	Files   []ChangedFile `json:"files"`
	More    int           `json:"more,omitempty"`
	Message string        `json:"message,omitempty"`
	Turns   []ChangeTurn  `json:"turns,omitempty"`
}

type ChangedFile struct {
	Path    string     `json:"path"`
	OldPath string     `json:"oldPath,omitempty"`
	Change  ChangeKind `json:"change"`
	Added   int        `json:"added,omitempty"`
	Deleted int        `json:"deleted,omitempty"`
	Binary  bool       `json:"binary,omitempty"`
}

type ChangeTurn struct {
	Turn  string `json:"turn"`
	Title string `json:"title"`
	At    int64  `json:"at"`
}

type Diff struct {
	Re    int64     `json:"re"`
	State DiffState `json:"state"`
	Text  string    `json:"text,omitempty"`
	Cut   bool      `json:"cut,omitempty"`
}

type Awake struct {
	Active       bool   `json:"active"`
	ActiveAgents int    `json:"activeAgents"`
	ManualUntil  *int64 `json:"manualUntil,omitempty"`
}

type OK struct {
	Re int64 `json:"re"`
	// Rev is the new revision after saveDraft.
	Rev *int `json:"rev,omitempty"`
	// Agent is the agent of the chat after continueChat, or the new agent
	// after handOver.
	Agent string `json:"agent,omitempty"`
}

// SearchResults answers Search, best result first, or the latest first for an
// empty query. Indexing means that Chasm still reads old chats, so the same
// search can find more later.
type SearchResults struct {
	Re       int64          `json:"re"`
	Results  []SearchResult `json:"results"`
	Indexing bool           `json:"indexing,omitempty"`
}

type SearchResult struct {
	// Chat is opaque for the phone.
	Chat  string    `json:"chat"`
	Kind  AgentKind `json:"kind"`
	Title string    `json:"title"`
	// TitleMatches are the UTF-8 byte offsets [start, end) of the found text in Title.
	TitleMatches [][2]int      `json:"titleMatches,omitempty"`
	At           int64         `json:"at"`
	Place        string        `json:"place,omitempty"`
	Profile      *Profile      `json:"profile,omitempty"`
	State        PastChatState `json:"state"`
	// Agent is empty for PastChatPast.
	Agent       string   `json:"agent,omitempty"`
	CanContinue bool     `json:"canContinue,omitempty"`
	Snippet     *Snippet `json:"snippet,omitempty"`
}

type Snippet struct {
	Text string `json:"text"`
	// Matches are the UTF-8 byte offsets [start, end) of the found text in Text.
	Matches [][2]int      `json:"matches,omitempty"`
	By      SnippetAuthor `json:"by"`
	// Message is the Pos of the message in History.
	Message *int64 `json:"message,omitempty"`
	// Find goes back in FindMessage.
	Find []string `json:"find,omitempty"`
}

// History has messages of a past chat, oldest first. The ID of an item is its
// Pos as text.
type History struct {
	Re    int64  `json:"re"`
	Items []Item `json:"items"`
	Older bool   `json:"older"`
}

// Prompts has the owner's prompts of a chat, oldest first.
type Prompts struct {
	Re      int64        `json:"re"`
	Prompts []SentPrompt `json:"prompts"`
	Older   bool         `json:"older"`
}

// SentPrompt has the start of a prompt. Item and Pos are those of its chat item.
type SentPrompt struct {
	Item   string  `json:"item"`
	Pos    int64   `json:"pos"`
	At     int64   `json:"at"`
	Text   string  `json:"text"`
	Images []Image `json:"images,omitempty"`
}

type Found struct {
	Re   int64  `json:"re"`
	Item string `json:"item"`
	Pos  int64  `json:"pos"`
}

// Error carries a pointer Re because 0 is a valid request ID.
type Error struct {
	Re      *int64    `json:"re,omitempty"`
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// HTTP-only payloads have no type field. POST /v1/images responds with Image.

type PairRequest struct {
	Code       string `json:"code"`
	DeviceName string `json:"deviceName"`
}

type PairResponse struct {
	DeviceID string `json:"deviceId"`
	Token    string `json:"token"`
}

type HTTPError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

func (Changes) messageType() string     { return "changes" }
func (Diff) messageType() string        { return "diff" }
func (Settings) messageType() string    { return "settings" }
func (Models) messageType() string      { return "models" }
func (Welcome) messageType() string     { return "welcome" }
func (Chasm) messageType() string       { return "chasm" }
func (Agents) messageType() string      { return "agents" }
func (Projects) messageType() string    { return "projects" }
func (Automations) messageType() string { return "automations" }
func (Setups) messageType() string      { return "setups" }
func (Usage) messageType() string       { return "usage" }
func (Chat) messageType() string        { return "chat" }
func (ChatOlder) messageType() string   { return "chatOlder" }
func (ChatUpdate) messageType() string  { return "chatUpdate" }
func (ChatText) messageType() string    { return "chatText" }
func (ItemDetail) messageType() string  { return "itemDetail" }
func (ChatState) messageType() string   { return "chatState" }
func (Compose) messageType() string     { return "compose" }
func (Commands) messageType() string    { return "commands" }
func (Preview) messageType() string     { return "preview" }
func (Awake) messageType() string       { return "awake" }
func (OK) messageType() string          { return "ok" }
func (Error) messageType() string       { return "error" }

func (SearchResults) messageType() string { return "searchResults" }
func (History) messageType() string       { return "history" }
func (Prompts) messageType() string       { return "prompts" }
func (Found) messageType() string         { return "found" }

func (SearchResults) serverMessage() {}
func (History) serverMessage()       {}
func (Prompts) serverMessage()       {}
func (Found) serverMessage()         {}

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
func (Compose) serverMessage()     {}
func (Commands) serverMessage()    {}
func (Preview) serverMessage()     {}
func (Changes) serverMessage()     {}
func (Diff) serverMessage()        {}
func (Settings) serverMessage()    {}
func (Models) serverMessage()      {}
func (Awake) serverMessage()       {}
func (OK) serverMessage()          {}
func (Error) serverMessage()       {}
