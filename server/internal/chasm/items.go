package chasm

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"rekku/internal/protocol"
)

// maxItemText is the most bytes of an item's text in a list of items.
const maxItemText = 32 << 10

// row is one item of a timeline.
type row struct {
	Pos  uint64 `json:"pos"`
	Item struct {
		ID     string  `json:"id"`
		Status string  `json:"status"`
		AtMs   int64   `json:"at_ms"`
		Body   variant `json:"body"`
	} `json:"item"`
	// TextTotal is the length of the whole text when Chasm cut it.
	TextTotal *int64 `json:"text_total"`

	body itemBody
	// text is the text of a reply or of reasoning. It is a byte slice
	// because each piece of new text extends it.
	text []byte
}

// itemBody has the fields of all kinds of items that the phone shows.
type itemBody struct {
	Text string `json:"text"`

	// UserMessage
	Attachments []variant `json:"attachments"`
	Source      variant   `json:"source"`

	// AsyncQuestions
	Context   string `json:"context"`
	Questions []struct {
		Title   string   `json:"title"`
		Options []string `json:"options"`
	} `json:"questions"`

	// ToolCall
	Tool   string          `json:"tool"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
	Result *toolResult     `json:"result"`
	// EndedMs is also set for a call that ended with no result, because its
	// turn or run ended first. Subagent has Result and EndedMs too.
	EndedMs *int64 `json:"ended_ms"`

	// Subagent and SubagentReport
	Description string  `json:"description"`
	Prompt      string  `json:"prompt"`
	Title       string  `json:"title"`
	Outcome     variant `json:"outcome"`

	// TodoList
	Todos []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"todos"`

	// Plan
	Markdown string `json:"markdown"`

	// Request
	Resolution variant `json:"resolution"`

	// Notice
	Notice variant `json:"notice"`
}

type toolImage struct {
	Size *[2]int64 `json:"size"`
}

type toolImageRef struct {
	Session string
	Item    string
	Index   int
}

func toolImageID(ref toolImageRef) string {
	sum := sha256.Sum256([]byte("tool:" + ref.Session + "\x00" + ref.Item + "\x00" + strconv.Itoa(ref.Index)))
	return hex.EncodeToString(sum[:])
}

type toolResult struct {
	Outcome string `json:"outcome"`
	Preview string `json:"preview"`
	// Full is present when Preview is only the start of the output.
	Full   json.RawMessage `json:"full"`
	Patch  []hunk          `json:"patch"`
	Images []toolImage     `json:"images"`
}

// newRow decodes a timeline row. It reports false for one that it cannot
// read.
func newRow(data json.RawMessage, log *onceLog) (*row, bool) {
	r := &row{}
	if decode(data, r) != nil || r.Item.ID == "" || r.Item.Body.name == "" {
		log.skip("item", r.Item.Body.name)
		return nil, false
	}
	if decode(r.Item.Body.body, &r.body) != nil {
		log.skip("item", r.Item.Body.name)
		return nil, false
	}
	r.text = []byte(r.body.Text)
	r.Item.Body.body = nil
	return r, true
}

// item returns what the phone shows for the row, and false for a row that it
// does not show. title gives the title of an agent.
func (r *row) item(agent string, log *onceLog, title func(agent string) string, registerToolImage func(string, toolImageRef)) (protocol.Item, bool) {
	it := protocol.Item{
		ID:    r.Item.ID,
		Pos:   int64(r.Pos),
		At:    seconds(r.Item.AtMs),
		State: r.state(),
	}
	b := &r.body
	switch r.Item.Body.name {
	case "UserMessage":
		it.Kind = protocol.ItemPrompt
		it.Text, it.Images = promptContent(b.Text, b.Attachments)
		it.From = sender(b.Source, title)
	case "AssistantText":
		it.Kind = protocol.ItemReply
		it.Text = string(r.text[:min(len(r.text), maxItemText+utf8.UTFMax)])
	case "AsyncQuestions":
		it.Kind = protocol.ItemReply
		it.Text = b.questionsText()
	case "Reasoning":
		it.Kind = protocol.ItemReasoning
		it.Text = string(r.text[:min(len(r.text), maxItemText+utf8.UTFMax)])
	case "ToolCall":
		it.Kind = protocol.ItemTool
		it.State = b.callState(it.State)
		it.Text = newToolCall(b.Tool, b.Name, b.Input).summary(it.State)
		it.Detail = true
		if b.Result != nil && len(b.Result.Images) > 0 {
			it.Images = toolImages(agent, r.Item.ID, b.Result.Images, registerToolImage)
		}
	case "Subagent":
		it.Kind = protocol.ItemSubagent
		it.State = b.callState(it.State)
		it.Text = cmp.Or(b.Description, "Subagent")
		it.Detail = b.Prompt != "" || b.Result != nil
	case "SubagentReport":
		it.Kind = protocol.ItemSubagent
		it.Text, it.State = b.reportText()
		it.Detail = b.Text != ""
	case "TodoList":
		it.Kind = protocol.ItemTodos
		it.Text = b.todosText()
	case "Plan":
		it.Kind = protocol.ItemPlan
		it.Text = b.Markdown
	case "Request":
		answer, ok := b.answerText()
		if !ok {
			return it, false
		}
		it.Kind = protocol.ItemNotice
		it.Text = answer
	case "Notice":
		it.Kind = protocol.ItemNotice
		text, detail, ok := noticeText(b.Notice, title)
		if !ok {
			log.skip("notice", b.Notice.name)
			return it, false
		}
		it.Text, it.Detail = text, detail != ""
		if b.Notice.name == "Error" || b.Notice.name == "CompactFailed" {
			it.State = protocol.StateFailed
		}
	case "TurnDiff", "Raw", "SkillInstructions":
		return it, false
	default:
		log.skip("item", r.Item.Body.name)
		return it, false
	}
	it.Text, it.Cut = cutText(it.Text, maxItemText)
	it.Cut = it.Cut || r.TextTotal != nil
	return it, true
}

func (r *row) state() protocol.ItemState {
	switch r.Item.Status {
	case "Streaming":
		return protocol.StateRunning
	case "Interrupted":
		return protocol.StateInterrupted
	}
	return protocol.StateComplete
}

// callState is the state of a call, from the state of its item. Chasm calls
// the item complete as soon as the call's input is.
func (b *itemBody) callState(state protocol.ItemState) protocol.ItemState {
	if b.Result == nil {
		if state == protocol.StateInterrupted || b.EndedMs != nil {
			return protocol.StateInterrupted
		}
		return protocol.StateRunning
	}
	switch b.Result.Outcome {
	case "Error":
		return protocol.StateFailed
	case "Interrupted":
		return protocol.StateInterrupted
	}
	return protocol.StateComplete
}

// cutText returns at most limit bytes of s, without a part of a character.
func cutText(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}

func joinParagraphs(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

func toolImages(agent, itemID string, images []toolImage, register func(string, toolImageRef)) []protocol.Image {
	var list []protocol.Image
	for i, img := range images {
		if img.Size == nil || img.Size[0] <= 0 || img.Size[1] <= 0 {
			continue
		}
		ref := toolImageRef{Session: agent, Item: itemID, Index: i}
		id := toolImageID(ref)
		if register != nil {
			register(id, ref)
		}
		list = append(list, protocol.Image{Image: id, Width: img.Size[0], Height: img.Size[1]})
	}
	return list
}

// promptContent returns the images of a prompt, and its text with a line for
// each other attachment. A prompt can have attachments only.
func promptContent(text string, attachments []variant) (string, []protocol.Image) {
	var lines []string
	var images []protocol.Image
	for _, a := range attachments {
		if img, ok := imageOf(a); ok {
			images = append(images, img)
			continue
		}
		var file struct {
			Name string `json:"name"`
			Path string `json:"path"`
		}
		_ = decode(a.body, &file)
		kind := strings.ToLower(a.name)
		if a.name == "Text" {
			kind = "pasted text"
		}
		lines = append(lines, strings.TrimSuffix("["+kind+": "+cmp.Or(file.Name, baseName(file.Path)), ": ")+"]")
	}
	return joinParagraphs(text, strings.Join(lines, "\n")), images
}

// sender names who sent a prompt that the owner did not write.
func sender(source variant, title func(string) string) string {
	var from struct {
		Session string  `json:"session"`
		Reason  variant `json:"reason"`
	}
	_ = decode(source.body, &from)
	switch source.name {
	case "":
		return ""
	case "Agent":
		return cmp.Or(title(from.Session), "Another agent")
	}
	var reason struct {
		Session string `json:"session"`
		Name    string `json:"name"`
	}
	_ = decode(from.Reason.body, &reason)
	switch from.Reason.name {
	case "Report":
		return "Report from " + cmp.Or(title(reason.Session), "another agent")
	case "Heartbeat":
		return cmp.Or(reason.Name, "Heartbeat")
	case "Ci":
		return "CI"
	case "Watch":
		return "Watch"
	}
	return "Chasm"
}

func (b *itemBody) questionsText() string {
	parts := []string{b.Context}
	for _, q := range b.Questions {
		parts = append(parts, "**"+q.Title+"**")
		var options []string
		for _, o := range q.Options {
			options = append(options, "- "+o)
		}
		parts = append(parts, strings.Join(options, "\n"))
	}
	return joinParagraphs(parts...)
}

func (b *itemBody) reportText() (string, protocol.ItemState) {
	title := cmp.Or(b.Title, "Subagent")
	switch b.Outcome.name {
	case "Failed":
		return title + " failed", protocol.StateFailed
	case "Stopped":
		return title + " was stopped", protocol.StateInterrupted
	}
	return title + " finished", protocol.StateComplete
}

func (b *itemBody) todosText() string {
	lines := make([]string, len(b.Todos))
	for i, todo := range b.Todos {
		switch todo.Status {
		case "Completed":
			lines[i] = "- [x] " + todo.Content
		case "InProgress":
			lines[i] = "- [ ] **" + todo.Content + "**"
		default:
			lines[i] = "- [ ] " + todo.Content
		}
	}
	return strings.Join(lines, "\n")
}

// answerText returns the owner's answer to a question request.
func (b *itemBody) answerText() (string, bool) {
	var answered struct {
		Answers []string `json:"answers"`
	}
	if b.Resolution.name != "Answered" || decode(b.Resolution.body, &answered) != nil || len(answered.Answers) == 0 {
		return "", false
	}
	return line("Answered:", strings.Join(answered.Answers, ", ")), true
}

// noticeText returns the text of a notice, and more text for its detail. It
// reports false for a notice that it does not know.
func noticeText(notice variant, title func(string) string) (text, detail string, ok bool) {
	var n struct {
		Message    string  `json:"message"`
		Text       string  `json:"text"`
		Detail     string  `json:"detail"`
		Cause      string  `json:"cause"`
		Kind       string  `json:"kind"`
		Branch     string  `json:"branch"`
		Provider   string  `json:"provider"`
		Identifier string  `json:"identifier"`
		Action     string  `json:"action"`
		Objective  string  `json:"objective"`
		Status     string  `json:"status"`
		Model      string  `json:"model"`
		From       string  `json:"from"`
		Title      string  `json:"title"`
		Harness    string  `json:"harness"`
		To         string  `json:"to"`
		Changes    int     `json:"changes"`
		Outcome    variant `json:"outcome"`
		Retry      struct {
			Reason string `json:"reason"`
		} `json:"retry"`
	}
	_ = decode(notice.body, &n)
	from := func(prefix string) string {
		if t := cmp.Or(n.Title, title(n.From)); t != "" {
			return prefix + " “" + t + "”"
		}
		return prefix + " another session"
	}
	with := func(text, joint, more string) string {
		if more == "" {
			return text
		}
		return text + joint + more
	}
	switch notice.name {
	case "ProviderRetry":
		text = with("The provider did not answer; the agent tries again", ": ", n.Retry.Reason)
	case "Compacting":
		text = "Compacting the context"
	case "Compacted":
		text = "Context compacted"
	case "CompactFailed":
		text = with("Couldn't compact the context", ": ", n.Message)
	case "ContextReset":
		text = "Context cleared"
	case "Interrupted":
		text = "Interrupted"
	case "Vcs":
		text = vcsText(n.Kind, n.Branch)
	case "Published":
		text = publishedText(n.Provider, n.Identifier, n.Action)
	case "Note":
		text, detail = n.Text, n.Detail
	case "Goal":
		text = with(with("Goal", ": ", n.Objective), " · ", strings.ToLower(n.Status))
	case "ModelChanged":
		text = "Model changed to " + n.Model
	case "RunEnded":
		text = runEndedText(n.Outcome)
	case "Restarted":
		text = "Agent restarted"
	case "Error":
		text = cmp.Or(n.Message, "The turn failed")
	case "SignedOut":
		text = "The agent is signed out. Sign in on the Mac."
	case "Forked":
		text = from("Forked from")
	case "SideChat":
		text = from("Context from")
	case "HandedOver":
		text = from("Handed over from")
	case "Imported":
		text = "Earlier, outside Chasm"
	case "Rewound":
		text = "The chat went back to an earlier prompt"
	case "Moved":
		// Here From is a branch name, not a session ID.
		text = "Moved from " + n.From + " to " + n.To
		switch {
		case n.Changes == 1:
			text += " with 1 uncommitted change"
		case n.Changes > 1:
			text += fmt.Sprintf(" with %d uncommitted changes", n.Changes)
		}
	default:
		return "", "", false
	}
	return text, detail, text != ""
}

func vcsText(kind, branch string) string {
	words := map[string][2]string{
		"commit":   {"Committed", " on "},
		"push":     {"Pushed", " "},
		"checkout": {"Switched branch", " to "},
		"pull":     {"Pulled", " into "},
		"merge":    {"Merged", " into "},
		"rebase":   {"Rebased", " "},
	}
	w, ok := words[kind]
	if !ok {
		w = [2]string{fmt.Sprintf("Changed the repository (%s)", kind), " on "}
	}
	if branch == "" {
		return w[0]
	}
	return w[0] + w[1] + branch
}

func publishedText(provider, identifier, action string) string {
	change := "PR #" + identifier
	switch provider {
	case "gitlab":
		change = "MR !" + identifier
	case "gerrit":
		change = "change " + identifier
	}
	switch action {
	case "created":
		return "Opened " + change
	case "edited", "merged", "closed", "reopened":
		return strings.ToUpper(action[:1]) + action[1:] + " " + change
	case "commented":
		return "Commented on " + change
	case "ready":
		return "Marked " + change + " ready for review"
	case "draft":
		return "Marked " + change + " as a draft"
	case "pushed":
		return "Pushed to " + change
	case "checked-out":
		return "Checked out " + change
	}
	return "Worked on " + change
}

func runEndedText(outcome variant) string {
	var o struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	_ = decode(outcome.body, &o)
	switch outcome.name {
	case "Exited":
		return "Agent exited"
	case "Stopped":
		return "Agent stopped"
	case "IdleStopped":
		return "Agent stopped while idle"
	case "Restarted":
		return "Agent stopped to restart"
	case "Interrupted":
		if o.Reason == "HostRestart" {
			return "Run lost when the machine restarted"
		}
		return "Run lost"
	case "SpawnFailed":
		return "The agent didn't start: " + o.Message
	}
	return "Agent ended"
}
