package protocol

// PanelState is the ActivityKit content-state for the Live Activity panel.
// It goes over APNs rather than the WebSocket, so it has no type field.
// Required fields are always encoded so ActivityKit's default JSONDecoder
// accepts the payload; optional fields omit zero, empty, or false values.
type PanelState struct {
	Waiting    int        `json:"waiting"`
	Working    int        `json:"working"`
	Done       int        `json:"done"`
	Rows       []PanelRow `json:"rows"`
	More       int        `json:"more"`
	AwakeUntil int64      `json:"awakeUntil,omitempty"`
}

// PanelRow omits the agent title because the lock screen is visible to others.
// RequestSummary is set only on the first waiting row with a request. The app
// marks it .privacySensitive(), so iOS can hide it.
type PanelRow struct {
	Agent          string      `json:"agent"`
	Project        string      `json:"project"`
	Branch         string      `json:"branch"`
	Status         AgentStatus `json:"status"`
	Reason         AgentReason `json:"reason,omitempty"`
	Automation     bool        `json:"automation,omitempty"`
	Since          int64       `json:"since,omitempty"`
	Added          int         `json:"added,omitempty"`
	Deleted        int         `json:"deleted,omitempty"`
	Subagents      int         `json:"subagents,omitempty"`
	Request        string      `json:"request,omitempty"`
	RequestSummary string      `json:"requestSummary,omitempty"`
}
