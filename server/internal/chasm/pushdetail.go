package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"rekku/internal/protocol"
)

const (
	pushDetailTimeout       = 2 * time.Second
	pushDetailTimelineTail  = 10
	maxQuestionOptions      = 4
	maxQuestionOptionsRunes = 60
)

// PushDetail holds extra context for a push notification fetched from Chasm
// right before the notification is sent.
type PushDetail struct {
	RequestDetail string
	ErrorMessage  string
	ReplyPreview  string
}

// PushDetail gathers brief notification context for agent from cached index
// state, an open chat, or a short-lived topic subscription to Chasm.
func (c *Client) PushDetail(ctx context.Context, agent protocol.Agent) PushDetail {
	if c == nil || agent.Agent == "" {
		return PushDetail{}
	}
	ctx, cancel := context.WithTimeout(ctx, pushDetailTimeout)
	defer cancel()

	switch agent.Status {
	case protocol.AgentWaiting:
		switch agent.Reason {
		case protocol.ReasonTurnFailed:
			return PushDetail{ErrorMessage: c.turnFailedDetail(agent.Agent)}
		case protocol.ReasonSetupStopped:
			return PushDetail{ErrorMessage: c.setupStoppedDetail(agent.Agent)}
		case protocol.ReasonApproval:
			l, err := c.liveState(ctx, agent.Agent)
			if err != nil || l == nil {
				return PushDetail{}
			}
			for _, r := range l.State.OpenRequests {
				if r.Req.name == "Approval" {
					return PushDetail{RequestDetail: formatApprovalDetail(r)}
				}
			}
			if len(l.State.OpenRequests) > 0 {
				return PushDetail{RequestDetail: formatApprovalDetail(l.State.OpenRequests[0])}
			}
		case protocol.ReasonQuestion:
			l, err := c.liveState(ctx, agent.Agent)
			if err != nil || l == nil {
				return PushDetail{}
			}
			for _, r := range l.State.OpenRequests {
				if r.Req.name == "Question" {
					return PushDetail{RequestDetail: formatQuestionDetail(r)}
				}
			}
		}
	case protocol.AgentDone:
		return PushDetail{ReplyPreview: c.lastReplyPreview(ctx, agent.Agent)}
	}
	return PushDetail{}
}

func (c *Client) turnFailedDetail(agentID string) string {
	c.mu.Lock()
	s, ok := c.index.sessions[agentID]
	c.mu.Unlock()
	if !ok || s.Attention == nil {
		return ""
	}
	var body struct {
		Message string `json:"message"`
	}
	_ = decode(s.Attention.Reason.body, &body)
	return cleanErrorMessage(body.Message)
}

func (c *Client) setupStoppedDetail(agentID string) string {
	c.mu.Lock()
	var msg string
	if s, ok := c.index.sessions[agentID]; ok && s.Attention != nil {
		var body struct {
			Message string `json:"message"`
		}
		_ = decode(s.Attention.Reason.body, &body)
		msg = body.Message
	}
	if strings.TrimSpace(msg) == "" {
		for _, id := range slices.Sorted(maps.Keys(c.index.ops)) {
			o := c.index.ops[id]
			if o.Session == agentID && o.stopped() {
				msg, _ = o.failure()
			}
		}
	}
	c.mu.Unlock()
	return cleanErrorMessage(msg)
}

func (c *Client) lastReplyPreview(ctx context.Context, agentID string) string {
	c.mu.Lock()
	for chat := range c.chats {
		if chat.agent == agentID && len(chat.view.rows) > 0 {
			rows := make([]*row, 0, len(chat.view.rows))
			for _, r := range chat.view.rows {
				rows = append(rows, r)
			}
			preview := latestReplyPreview(rows)
			c.mu.Unlock()
			return preview
		}
	}
	c.mu.Unlock()

	rows, err := c.timelineTail(ctx, agentID, pushDetailTimelineTail)
	if err != nil {
		return ""
	}
	return latestReplyPreview(rows)
}

func (c *Client) timelineTail(ctx context.Context, agent string, tail int) ([]*row, error) {
	c.mu.Lock()
	if c.proc == nil {
		c.mu.Unlock()
		return nil, unavailable("The connection to Chasm was lost.")
	}
	proc := c.proc
	ch := make(chan []*row, 1)
	id := c.subscribeLocked(TimelineTopic(agent, tail), subscription{
		apply: func(msg variant) bool {
			if msg.name != "Snapshot" {
				return false
			}
			var m topicMsg
			if decode(msg.body, &m) != nil || m.Body.name != "Timeline" {
				return false
			}
			var body topicMsg
			if decode(m.Body.body, &body) != nil {
				return false
			}
			rows := make([]*row, 0, len(body.Rows))
			for _, data := range body.Rows {
				if r, ok := newRow(data, c.log); ok {
					rows = append(rows, r)
				}
			}
			select {
			case ch <- rows:
			default:
			}
			return false
		},
		refused: func() { close(ch) },
	})
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.proc == proc {
			c.unsubscribeLocked(id)
		}
	}()
	select {
	case rows, ok := <-ch:
		if !ok {
			return nil, errRefused
		}
		return rows, nil
	case <-proc.ended:
		return nil, unavailable("The connection to Chasm was lost.")
	case <-ctx.Done():
		return nil, unavailable("Chasm did not answer in time.")
	}
}

func latestReplyPreview(rows []*row) string {
	var (
		bestPos uint64
		best    string
		found   bool
	)
	for _, r := range rows {
		if r.Item.Body.name != "AssistantText" {
			continue
		}
		preview := cleanMarkdownPreview(string(r.text))
		if preview == "" {
			continue
		}
		if !found || r.Pos >= bestPos {
			bestPos = r.Pos
			best = preview
			found = true
		}
	}
	return best
}

func formatApprovalDetail(r openRequest) string {
	var a struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	_ = decode(r.Req.body, &a)
	call := newToolCall("", a.Tool, a.Input)

	switch call.kind {
	case "Bash":
		if cmd := call.str("command"); cmd != "" {
			return "Bash: " + oneLine(cmd)
		}
		return "Run a command"
	case "Edit", "MultiEdit", "NotebookEdit":
		if files := call.files(); files != "" {
			return "Edit " + oneLine(files)
		}
		return "Edit a file"
	case "Write":
		if files := call.files(); files != "" {
			return "Write " + oneLine(files)
		}
		return "Write a file"
	case "Read":
		if files := call.files(); files != "" {
			return "Read " + oneLine(files)
		}
		return "Read a file"
	case "WebFetch":
		if u := call.str("url"); u != "" {
			return "Fetch " + oneLine(u)
		}
		return "Fetch a page"
	case "WebSearch":
		if q := call.str("query"); q != "" {
			return "Search: " + oneLine(q)
		}
		return "Search the web"
	case "ExitPlanMode":
		if first := cleanMarkdownPreview(call.str("plan")); first != "" {
			return oneLine("Plan: " + first)
		}
		return "Approve the plan"
	case "Mcp":
		name := mcpName(call.name)
		if in := call.mainInput(); in != "" {
			return name + ": " + oneLine(in)
		}
		return name
	default:
		name := call.name
		if name == "" {
			return "Use a tool"
		}
		if in := call.mainInput(); in != "" {
			return name + ": " + oneLine(in)
		}
		return name
	}
}

func formatQuestionDetail(r openRequest) string {
	questions := r.questions()
	if len(questions) == 0 {
		return ""
	}
	q := questions[0]
	text := oneLine(cmp.Or(q.Question, q.Header))
	if text == "" || len(q.Options) == 0 {
		return text
	}
	var labels []string
	for _, opt := range q.Options {
		if label := strings.TrimSpace(opt.Label); label != "" {
			labels = append(labels, label)
		}
	}
	if len(labels) > 0 && len(labels) <= maxQuestionOptions {
		joined := strings.Join(labels, " / ")
		if utf8.RuneCountInString(joined) <= maxQuestionOptionsRunes {
			text += " (" + joined + ")"
		}
	}
	return text
}

func cleanErrorMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	if i, j := strings.IndexByte(msg, '{'), strings.LastIndexByte(msg, '}'); i >= 0 && j > i {
		var payload struct {
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(msg[i:j+1]), &payload) == nil {
			var inner string
			if payload.Error != nil && strings.TrimSpace(payload.Error.Message) != "" {
				inner = payload.Error.Message
			} else if strings.TrimSpace(payload.Message) != "" {
				inner = payload.Message
			}
			if inner != "" {
				inner = collapseFirstLine(inner)
				prefix := collapseFirstLine(msg[:i])
				if prefix != "" {
					return oneLine(prefix + " — " + inner)
				}
				return oneLine(inner)
			}
		}
	}
	cleaned := collapseFirstLine(strings.ReplaceAll(msg, "`", ""))
	return oneLine(cleaned)
}

func collapseFirstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if joined := strings.Join(strings.Fields(line), " "); joined != "" {
			return joined
		}
	}
	return ""
}

var markdownInlineNoise = strings.NewReplacer("**", "", "__", "", "`", "")

func cleanMarkdownPreview(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			continue
		}
		for {
			prev := line
			line = strings.TrimLeft(line, "#>")
			line = strings.TrimSpace(line)
			for _, bullet := range []string{"- ", "* ", "+ "} {
				if rest, ok := strings.CutPrefix(line, bullet); ok {
					line = strings.TrimSpace(rest)
				}
			}
			if line == prev {
				break
			}
		}
		if strings.Trim(line, "-*_=") == "" {
			continue
		}
		line = markdownInlineNoise.Replace(line)
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			return oneLine(line)
		}
	}
	return ""
}
