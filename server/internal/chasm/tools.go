package chasm

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"rekku/internal/protocol"
)

// maxSummary is the most characters in the one line of a tool call.
const maxSummary = 200

// maxFieldValue is the most characters of a value in "Also set".
const maxFieldValue = 500

// toolCall is what a tool call and an approval have in common.
type toolCall struct {
	// kind is Chasm's ToolKind, or "" for an approval, which has only the
	// name.
	kind  string
	name  string
	input map[string]any
}

func newToolCall(kind, name string, input json.RawMessage) toolCall {
	c := toolCall{kind: kind, name: name}
	_ = json.Unmarshal(input, &c.input)
	if c.kind == "" {
		c.kind = name
		if strings.HasPrefix(name, "mcp__") {
			c.kind = "Mcp"
		}
	}
	return c
}

func (c toolCall) str(keys ...string) string {
	for _, key := range keys {
		switch v := c.input[key].(type) {
		case string:
			if v != "" {
				return v
			}
		case []any:
			var parts []string
			for _, e := range v {
				if s, ok := e.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, ", ")
			}
		}
	}
	return ""
}

// files returns the names of the files that the call works on.
func (c toolCall) files() string {
	paths := strings.Split(c.str("file_path", "file_paths", "notebook_path", "path"), ", ")
	for i, p := range paths {
		paths[i] = baseName(p)
	}
	return strings.Join(paths, ", ")
}

// mainInput is the value that says most about a call of an unknown tool.
func (c toolCall) mainInput() string {
	return c.str("query", "url", "path", "file_path", "command", "commands", "title", "name", "description")
}

// summary is one line about the call, for example "Edited ws.go".
func (c toolCall) summary(state protocol.ItemState) string {
	running := state == protocol.StateRunning
	verb := func(present, past string) string {
		if running {
			return present
		}
		return past
	}
	switch c.kind {
	case "Bash":
		return line(verb("Running", "Ran"), cmp.Or(c.str("command"), "a command"))
	case "Read":
		return line(verb("Reading", "Read"), cmp.Or(c.files(), "a file"))
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		present, past, tried := "Editing", "Edited", "Tried to edit"
		if c.kind == "Write" {
			present, past, tried = "Writing", "Wrote", "Tried to write"
		}
		if state == protocol.StateFailed || state == protocol.StateInterrupted {
			past = tried
		}
		return line(verb(present, past), cmp.Or(c.files(), "a file"))
	case "Glob", "Grep":
		return line(verb("Searching for", "Searched for"), cmp.Or(c.str("pattern"), c.str("path"), "files"))
	case "WebFetch":
		return line(verb("Fetching", "Fetched"), cmp.Or(c.str("url"), "a page"))
	case "WebSearch":
		return line(verb("Searching the web for", "Searched the web for"), cmp.Or(c.str("query"), "something"))
	case "Skill":
		skill := cmp.Or(c.str("skill", "command", "name"), c.name)
		return line(verb("Using the skill", "Used the skill"), strings.TrimSpace(skill+" "+c.str("args")))
	case "Agents":
		return line(verb("Managing", "Managed"), cmp.Or(c.str("description"), "agents"))
	case "Mcp":
		return line(verb("Calling", "Called"), strings.TrimSpace(mcpName(c.name)+" "+c.mainInput()))
	}
	switch c.name {
	case "AskUserQuestion":
		return verb("Asking a question", "Asked a question")
	case "ExitPlanMode":
		return verb("Proposing a plan", "Proposed a plan")
	case "ToolSearch":
		return line(verb("Loading tools:", "Loaded tools:"), strings.TrimPrefix(c.str("query"), "select:"))
	case "":
		return verb("Using a tool", "Used a tool")
	}
	return line(verb("Using", "Used"), strings.TrimSpace(c.name+" "+c.mainInput()))
}

// mcpName turns mcp__server__tool into "server · tool".
func mcpName(name string) string {
	server, tool, ok := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
	if !ok {
		return name
	}
	return strings.TrimPrefix(server, "claude_ai_") + " · " + tool
}

// requestTitle says what an approval allows.
func (c toolCall) requestTitle() string {
	switch c.kind {
	case "Bash":
		return "Run a command"
	case "Read":
		return "Read a file"
	case "Edit", "MultiEdit", "NotebookEdit":
		return "Edit a file"
	case "Write":
		return "Write a file"
	case "WebFetch":
		return "Fetch a page"
	case "WebSearch":
		return "Search the web"
	case "ExitPlanMode":
		return "Approve the plan"
	case "Mcp":
		return mcpName(c.name)
	}
	return cmp.Or(c.name, "Use a tool")
}

func (c toolCall) approvalDetail() string {
	switch c.kind {
	case "Bash":
		if cmd := c.str("command"); cmd != "" {
			return "Bash: " + oneLine(scrubSensitive(cmd))
		}
		return "Run a command"
	case "Edit", "MultiEdit", "NotebookEdit":
		if files := c.files(); files != "" {
			return "Edit " + oneLine(scrubSensitive(files))
		}
		return "Edit a file"
	case "Write":
		if files := c.files(); files != "" {
			return "Write " + oneLine(scrubSensitive(files))
		}
		return "Write a file"
	case "Read":
		if files := c.files(); files != "" {
			return "Read " + oneLine(scrubSensitive(files))
		}
		return "Read a file"
	case "WebFetch":
		if u := c.str("url"); u != "" {
			return "Fetch " + oneLine(scrubSensitive(u))
		}
		return "Fetch a page"
	case "WebSearch":
		if q := c.str("query"); q != "" {
			return "Search: " + oneLine(scrubSensitive(q))
		}
		return "Search the web"
	case "ExitPlanMode":
		if first := cleanMarkdownPreview(c.str("plan")); first != "" {
			return oneLine("Plan: " + first)
		}
		return "Approve the plan"
	case "Mcp":
		name := mcpName(c.name)
		if in := c.mainInput(); in != "" {
			return name + ": " + oneLine(scrubSensitive(in))
		}
		return name
	default:
		name := c.name
		if name == "" {
			return "Use a tool"
		}
		if in := c.mainInput(); in != "" {
			return name + ": " + oneLine(scrubSensitive(in))
		}
		return name
	}
}

// sections shows the input of the call. patch is the change that the tool
// reported, if it did.
func (c toolCall) sections(patch []hunk) []protocol.Section {
	if s, ok := c.mainSection(patch); ok {
		return []protocol.Section{s}
	}
	if len(c.input) == 0 {
		return nil
	}
	return []protocol.Section{{Title: "Input", Format: protocol.FormatCode, Text: indented(c.input)}}
}

// mainSection shows the part of the input that says most about a call of a
// known tool. Keep it in sync with otherFields.
func (c toolCall) mainSection(patch []hunk) (s protocol.Section, ok bool) {
	switch c.kind {
	case "Bash":
		s = protocol.Section{Title: "Command", Format: protocol.FormatCode, Text: c.str("command")}
	case "ExitPlanMode":
		s = protocol.Section{Title: "Plan", Format: protocol.FormatMarkdown, Text: c.str("plan")}
	case "Edit", "MultiEdit":
		s = protocol.Section{Title: cmp.Or(c.str("file_path", "path"), "Change"), Format: protocol.FormatDiff, Text: cmp.Or(patchText(patch), c.editText())}
	case "Write":
		s = protocol.Section{Title: cmp.Or(c.str("file_path", "path"), "Content"), Format: protocol.FormatDiff, Text: patchText(patch)}
		if s.Text == "" {
			s.Format, s.Text = protocol.FormatCode, c.str("content")
		}
	}
	return s, s.Text != ""
}

// requestSections shows the input of an approval. The owner allows all of it,
// so a second section has each field that the first one does not show. Only
// the first section makes room for the other one.
func (c toolCall) requestSections() []protocol.Section {
	sections := c.sections(nil)
	if len(sections) == 0 {
		return nil
	}
	first := &sections[0]
	var others []inputField
	if _, ok := c.mainSection(nil); ok {
		others = c.otherFields()
	} else if len(first.Text) > maxSectionText {
		others = c.fields()
	}
	extra := protocol.Section{Title: "Also set", Format: protocol.FormatCode}
	extra.Text, extra.Cut = cutText(fieldLines(others), maxSectionText/2)
	first.Text, first.Cut = cutText(first.Text, maxSectionText-len(extra.Text))
	if extra.Text != "" {
		sections = append(sections, extra)
	}
	return sections
}

type inputField struct {
	name  string
	value any
}

func (c toolCall) fields() []inputField {
	var list []inputField
	for name, value := range c.input {
		list = append(list, inputField{name, value})
	}
	return list
}

// otherFields returns the fields of the input that mainSection does not show.
func (c toolCall) otherFields() []inputField {
	list := c.fields()
	// mainSection shows a value of another type badly or not at all.
	shown := func(name string) {
		list = slices.DeleteFunc(list, func(f inputField) bool {
			_, isText := f.value.(string)
			return f.name == name && isText
		})
	}
	switch c.kind {
	case "Bash":
		shown("command")
	case "ExitPlanMode":
		shown("plan")
	case "Edit", "MultiEdit", "Write":
		if c.str("file_path") != "" {
			shown("file_path")
		} else {
			shown("path")
		}
		edits, ok := c.input["edits"].([]any)
		switch {
		case c.kind == "Write":
			shown("content")
		case !ok:
			shown("old_string")
			shown("new_string")
		default:
			list = slices.DeleteFunc(list, func(f inputField) bool { return f.name == "edits" })
			list = append(list, otherEditFields(edits)...)
		}
	}
	return list
}

// otherEditFields returns what editText does not show of a list of edits.
func otherEditFields(edits []any) []inputField {
	var list []inputField
	for i, e := range edits {
		prefix := fmt.Sprintf("edits[%d]", i)
		edit, ok := e.(map[string]any)
		if !ok {
			list = append(list, inputField{prefix, e})
			continue
		}
		for name, value := range edit {
			if _, isText := value.(string); isText && (name == "old_string" || name == "new_string") {
				continue
			}
			list = append(list, inputField{prefix + "." + name, value})
		}
	}
	return list
}

// fieldLines gives each field that is set a line, sorted by name.
func fieldLines(list []inputField) string {
	slices.SortFunc(list, func(a, b inputField) int { return cmp.Compare(a.name, b.name) })
	var lines []string
	for _, f := range list {
		value, isText := f.value.(string)
		if !isText {
			value = string(encode(f.value))
		}
		if value == "" || !isText && slices.Contains([]string{"null", "false", "[]", "{}"}, value) {
			continue
		}
		lines = append(lines, fieldText(f.name)+": "+fieldText(value))
	}
	return strings.Join(lines, "\n")
}

// fieldText returns s for a line of fieldLines. A line break or an invisible
// character in s could make it look like another field, so s is then quoted.
func fieldText(s string) string {
	text := cutRunes(s, maxFieldValue)
	cut := len(text) < len(s)
	if strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) {
		text = strconv.Quote(text)
	}
	if cut {
		text += " …"
	}
	return text
}

// editText shows the old and the new text of an edit that has no patch yet.
func (c toolCall) editText() string {
	edits := []any{c.input}
	if list, ok := c.input["edits"].([]any); ok {
		edits = list
	}
	var b strings.Builder
	for _, e := range edits {
		edit, _ := e.(map[string]any)
		before, _ := edit["old_string"].(string)
		after, _ := edit["new_string"].(string)
		prefixLines(&b, "-", before)
		prefixLines(&b, "+", after)
	}
	return b.String()
}

func prefixLines(b *strings.Builder, prefix, text string) {
	if text == "" {
		return
	}
	for l := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		b.WriteString(prefix + l + "\n")
	}
}

type hunk struct {
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	Lines    []string `json:"lines"`
}

func patchText(patch []hunk) string {
	var b strings.Builder
	for _, h := range patch {
		before, after := 0, 0
		for _, l := range h.Lines {
			if !strings.HasPrefix(l, "+") {
				before++
			}
			if !strings.HasPrefix(l, "-") {
				after++
			}
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, before, h.NewStart, after)
		for _, l := range h.Lines {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func indented(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func line(verb, object string) string {
	return verb + " " + oneLine(object)
}

// oneLine returns the first line of s, at most maxSummary characters of it.
func oneLine(s string) string {
	first, _, more := strings.Cut(strings.TrimSpace(s), "\n")
	first = strings.TrimSpace(first)
	if utf8.RuneCountInString(first) > maxSummary {
		first, more = string([]rune(first)[:maxSummary]), true
	}
	if more {
		first += " …"
	}
	return first
}
