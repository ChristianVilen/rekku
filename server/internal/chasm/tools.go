package chasm

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"rekku/internal/protocol"
)

// maxSummary is the most characters in the one line of a tool call.
const maxSummary = 200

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

// sections shows the input of the call. patch is the change that the tool
// reported, if it did.
func (c toolCall) sections(patch []hunk) []protocol.Section {
	switch c.kind {
	case "Bash":
		if command := c.str("command"); command != "" {
			return []protocol.Section{{Title: "Command", Format: protocol.FormatCode, Text: command}}
		}
	case "ExitPlanMode":
		if plan := c.str("plan"); plan != "" {
			return []protocol.Section{{Title: "Plan", Format: protocol.FormatMarkdown, Text: plan}}
		}
	case "Edit", "MultiEdit":
		if diff := cmp.Or(patchText(patch), c.editText()); diff != "" {
			return []protocol.Section{{Title: cmp.Or(c.str("file_path", "path"), "Change"), Format: protocol.FormatDiff, Text: diff}}
		}
	case "Write":
		title := cmp.Or(c.str("file_path", "path"), "Content")
		if diff := patchText(patch); diff != "" {
			return []protocol.Section{{Title: title, Format: protocol.FormatDiff, Text: diff}}
		}
		if content := c.str("content"); content != "" {
			return []protocol.Section{{Title: title, Format: protocol.FormatCode, Text: content}}
		}
	}
	if len(c.input) == 0 {
		return nil
	}
	return []protocol.Section{{Title: "Input", Format: protocol.FormatCode, Text: indented(c.input)}}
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
