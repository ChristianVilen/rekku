package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"iter"
	"maps"
	"net/url"
	"regexp"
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
		case protocol.ReasonApproval:
			l, err := c.liveState(ctx, agent.Agent)
			if err != nil || l == nil {
				return PushDetail{}
			}
			if r, ok := pickOpenRequest(l.State.OpenRequests, agent.OpenRequestID, "Approval"); ok {
				return PushDetail{RequestDetail: formatApprovalDetail(r)}
			}
		case protocol.ReasonQuestion:
			l, err := c.liveState(ctx, agent.Agent)
			if err != nil || l == nil {
				return PushDetail{}
			}
			if r, ok := pickOpenRequest(l.State.OpenRequests, agent.OpenRequestID, "Question"); ok {
				return PushDetail{RequestDetail: formatQuestionDetail(r)}
			}
		}
	case protocol.AgentDone:
		return PushDetail{ReplyPreview: c.lastReplyPreview(ctx, agent.Agent)}
	}
	return PushDetail{}
}

// pickOpenRequest matches wantID and wantKind when wantID is set; otherwise it
// returns a request only when exactly one open request matches wantKind.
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
				msg = o.failureMessage()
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
			preview := latestReplyPreview(maps.Values(chat.view.rows))
			c.mu.Unlock()
			return preview
		}
	}
	c.mu.Unlock()

	rows, err := c.timelineTail(ctx, agentID, pushDetailTimelineTail)
	if err != nil {
		return ""
	}
	return latestReplyPreview(slices.Values(rows))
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

func latestReplyPreview(rows iter.Seq[*row]) string {
	var candidates []*row
	for r := range rows {
		if r.Item.Body.name == "AssistantText" && len(r.text) > 0 {
			candidates = append(candidates, r)
		}
	}
	slices.SortFunc(candidates, func(a, b *row) int {
		return cmp.Compare(b.Pos, a.Pos)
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
	text := oneLine(scrubSensitive(cmp.Or(q.Question, q.Header)))
	if text == "" || len(q.Options) == 0 {
		return text
	}
	var labels []string
	for _, opt := range q.Options {
		if label := strings.TrimSpace(opt.Label); label != "" {
			labels = append(labels, scrubSensitive(label))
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
					return oneLine(scrubSensitive(prefix + " — " + inner))
				}
				return oneLine(scrubSensitive(inner))
			}
		}
	}
	cleaned := collapseFirstLine(strings.ReplaceAll(msg, "`", ""))
	return oneLine(scrubSensitive(cleaned))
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

func cleanMarkdownPreview(s string) string {
	inFence := false
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" {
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
			return oneLine(scrubSensitive(line))
		}
	}
	return ""
}

var (
	urlPattern        = regexp.MustCompile("https?://[^\\s\"'`<>()\\[\\]]+")
	authHeaderPattern = regexp.MustCompile(`(?i)\b(authorization\s*:\s*)(?:"[^"]*"|'[^']*'|(?:(?:bearer|basic|token)\s+)?[^\s"',;)]+)`)
	bearerPattern     = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"',;)]+`)
	secretTokenRe     = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9_]{6,}|xox[a-zA-Z]-[A-Za-z0-9_-]{4,})`)
	envSecretPattern  = regexp.MustCompile(`(?i)\b((?:[A-Z0-9_]+_)?(?:KEY|TOKEN|SECRET|PASSWORD)\s*=\s*)(?:"[^"]*"|'[^']*'|[^\s"',;)]+)`)
)

func scrubSensitive(s string) string {
	if s == "" {
		return ""
	}
	s = urlPattern.ReplaceAllStringFunc(s, scrubURL)
	s = authHeaderPattern.ReplaceAllString(s, "${1}[redacted]")
	s = bearerPattern.ReplaceAllString(s, "${1}[redacted]")
	s = secretTokenRe.ReplaceAllString(s, "[redacted]")
	s = envSecretPattern.ReplaceAllString(s, "${1}[redacted]")
	return s
}

func scrubURL(raw string) string {
	trimmed := strings.TrimRight(raw, ".,;:!?")
	suffix := raw[len(trimmed):]
	u, err := url.Parse(trimmed)
	if err != nil {
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		if scheme, rest, ok := strings.Cut(trimmed, "://"); ok {
			if _, after, hasAt := strings.Cut(rest, "@"); hasAt {
				trimmed = scheme + "://" + after
			}
		}
		return trimmed + suffix
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String() + suffix
}
