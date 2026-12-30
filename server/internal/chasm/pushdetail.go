package chasm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"rekku/internal/protocol"
	"rekku/internal/redact"
)

const (
	pushDetailTimeout       = 2 * time.Second
	pushDetailTimelineTail  = 10
	maxQuestionOptions      = 4
	maxQuestionOptionsRunes = 60
)

type PushDetail struct {
	RequestDetail string
	ErrorMessage  string
	ReplyPreview  string
}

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
		case protocol.ReasonApproval, protocol.ReasonQuestion:
			l, err := c.liveState(ctx, agent.Agent)
			if err != nil || l == nil {
				return PushDetail{}
			}
			wantKind := "Approval"
			if agent.Reason == protocol.ReasonQuestion {
				wantKind = "Question"
			}
			if r, ok := pickOpenRequest(l.State.OpenRequests, agent.OpenRequestID, wantKind); ok {
				if agent.Reason == protocol.ReasonQuestion {
					return PushDetail{RequestDetail: formatQuestionDetail(r)}
				}
				return PushDetail{RequestDetail: formatApprovalDetail(r)}
			}
		}
	case protocol.AgentDone:
		return PushDetail{ReplyPreview: c.lastReplyPreview(ctx, agent.Agent)}
	}
	return PushDetail{}
}

func pickOpenRequest(reqs []openRequest, wantID, wantKind string) (openRequest, bool) {
	if wantID != "" {
		for _, r := range reqs {
			if r.ID.String() == wantID && r.Req.name == wantKind {
				return r, true
			}
		}
		return openRequest{}, false
	}
	var match openRequest
	found := false
	for _, r := range reqs {
		if r.Req.name != wantKind {
			continue
		}
		if found {
			return openRequest{}, false
		}
		match = r
		found = true
	}
	return match, found
}

func attentionMessage(s session) string {
	if s.Attention == nil {
		return ""
	}
	var body struct {
		Message string `json:"message"`
	}
	_ = decode(s.Attention.Reason.body, &body)
	return body.Message
}

func (c *Client) turnFailedDetail(agentID string) string {
	c.mu.Lock()
	s, ok := c.index.sessions[agentID]
	c.mu.Unlock()
	if !ok {
		return ""
	}
	return cleanErrorMessage(attentionMessage(s))
}

func (c *Client) setupStoppedDetail(agentID string) string {
	c.mu.Lock()
	var msg string
	if s, ok := c.index.sessions[agentID]; ok {
		msg = attentionMessage(s)
	}
	if strings.TrimSpace(msg) == "" {
		for _, id := range slices.Sorted(maps.Keys(c.index.ops)) {
			o := c.index.ops[id]
			if o.Session == agentID && o.stopped() {
				msg = o.failureMessage()
			}
		}
	}
	c.mu.Unlock()
	return cleanErrorMessage(msg)
}

type replyCandidate struct {
	pos  uint64
	text []byte
}

func collectReplyCandidates(rows iter.Seq[*row], clone bool) []replyCandidate {
	var candidates []replyCandidate
	for r := range rows {
		if r.Item.Body.name == "AssistantText" && len(r.text) > 0 {
			text := r.text
			if clone {
				text = bytes.Clone(text)
			}
			candidates = append(candidates, replyCandidate{pos: r.Pos, text: text})
		}
	}
	return candidates
}

func (c *Client) lastReplyPreview(ctx context.Context, agentID string) string {
	c.mu.Lock()
	var candidates []replyCandidate
	foundChat := false
	for chat := range c.chats {
		if chat.agent == agentID && len(chat.view.rows) > 0 {
			candidates = collectReplyCandidates(maps.Values(chat.view.rows), true)
			foundChat = true
			break
		}
	}
	c.mu.Unlock()
	if foundChat {
		return latestReplyPreview(candidates)
	}

	rows, err := c.timelineTail(ctx, agentID, pushDetailTimelineTail)
	if err != nil {
		return ""
	}
	return latestReplyPreview(collectReplyCandidates(slices.Values(rows), false))
}

func (c *Client) timelineTail(ctx context.Context, agent string, tail int) ([]*row, error) {
	return subscribeOnce(ctx, c, TimelineTopic(agent, tail), func(msg variant) ([]*row, bool) {
		if msg.name != "Snapshot" {
			return nil, false
		}
		var m topicMsg
		if decode(msg.body, &m) != nil || m.Body.name != "Timeline" {
			return nil, false
		}
		var body topicMsg
		if decode(m.Body.body, &body) != nil {
			return nil, false
		}
		rows := make([]*row, 0, len(body.Rows))
		for _, data := range body.Rows {
			if r, ok := newRow(data, c.log); ok {
				rows = append(rows, r)
			}
		}
		return rows, true
	})
}

func latestReplyPreview(candidates []replyCandidate) string {
	slices.SortFunc(candidates, func(a, b replyCandidate) int {
		return cmp.Compare(b.pos, a.pos)
	})
	for _, r := range candidates {
		if preview := cleanMarkdownPreview(string(r.text)); preview != "" {
			return preview
		}
	}
	return ""
}

func formatApprovalDetail(r openRequest) string {
	var a struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	_ = decode(r.Req.body, &a)
	return newToolCall("", a.Tool, a.Input).approvalDetail()
}

func formatQuestionDetail(r openRequest) string {
	questions := r.questions()
	if len(questions) == 0 {
		return ""
	}
	q := questions[0]
	text := oneLine(redact.Sensitive(cmp.Or(q.Question, q.Header)))
	if text == "" || len(q.Options) == 0 {
		return text
	}
	var labels []string
	for _, opt := range q.Options {
		if label := strings.TrimSpace(opt.Label); label != "" {
			labels = append(labels, redact.Sensitive(label))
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
					return oneLine(redact.Sensitive(prefix + " — " + inner))
				}
				return oneLine(redact.Sensitive(inner))
			}
		}
	}
	cleaned := collapseFirstLine(strings.ReplaceAll(msg, "`", ""))
	return oneLine(redact.Sensitive(cleaned))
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

func stripHeadingPrefix(line string) string {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n > 0 && n < len(line) && (line[n] == ' ' || line[n] == '\t') {
		return strings.TrimSpace(line[n+1:])
	}
	return line
}

func cleanMarkdownLine(s string) string {
	fence := ""
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if fence == "" {
			if strings.HasPrefix(line, "```") {
				fence = "```"
				continue
			}
			if strings.HasPrefix(line, "~~~") {
				fence = "~~~"
				continue
			}
		} else {
			if strings.HasPrefix(line, fence) {
				fence = ""
			}
			continue
		}
		if line == "" {
			continue
		}
		for {
			prev := line
			line = stripHeadingPrefix(line)
			if rest, ok := strings.CutPrefix(line, ">"); ok {
				line = strings.TrimSpace(rest)
			}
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
			return redact.Sensitive(line)
		}
	}
	return ""
}

func cleanMarkdownPreview(s string) string {
	line := cleanMarkdownLine(s)
	if line == "" {
		return ""
	}
	return oneLine(line)
}
