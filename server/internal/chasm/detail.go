package chasm

import (
	"context"
	"errors"
	"maps"
	"slices"
	"unicode/utf8"

	"rekku/internal/protocol"
)

const (
	// maxDetail is the most bytes of content in one itemDetail.
	maxDetail = 256 << 10
	// fetchChunk is the most bytes that one ItemContent fetch asks for.
	fetchChunk = 256 << 10
	// chasmField is where chasmd cuts each text of an input and the prompt of
	// a subagent (ROW_FIELD_BYTES in Chasm's source). It does not say so.
	chasmField = 64 << 10
)

// errNoContent means that Chasm has no more content for an item than the
// timeline shows.
var errNoContent = errors.New("chasm has no content for this item")

// fetchText gets at most limit bytes of an item's content from offset on, and
// the length of the whole content.
type fetchText func(ctx context.Context, offset, limit int) (text string, total int, err error)

// detail returns the full content of the row, and whether it left out a part.
func (r *row) detail(ctx context.Context, fetch fetchText) ([]protocol.Section, bool, error) {
	d := &detailBuilder{ctx: ctx, fetch: fetch, left: maxDetail}
	b := &r.body
	switch r.Item.Body.name {
	case "ToolCall":
		call := newToolCall(b.Tool, b.Name, b.Input)
		var patch []hunk
		if b.Result != nil {
			patch = b.Result.Patch
		}
		for _, s := range call.sections(patch) {
			d.add(s.Title, s.Format, s.Text)
		}
		// The patch of an edit takes the place of the input.
		d.cut = d.cut || len(patch) == 0 && cutByChasm(call.input)
		// The output of a file edit only says that it worked.
		if b.Result != nil && !(len(patch) > 0 && b.Result.Outcome == "Success") {
			d.result("Output", protocol.FormatCode, b.Result)
		}
	case "Subagent":
		d.add("Prompt", protocol.FormatMarkdown, b.Prompt)
		d.cut = d.cut || cutByChasm(b.Prompt)
		if b.Result != nil {
			d.result("Result", protocol.FormatMarkdown, b.Result)
		}
	case "Notice":
		text, more, _ := noticeText(b.Notice, func(string) string { return "" })
		d.add("", protocol.FormatMarkdown, text)
		d.add("", protocol.FormatCode, more)
	case "AssistantText", "Reasoning":
		d.text("", protocol.FormatMarkdown, string(r.text), r.TextTotal != nil)
	case "UserMessage", "SubagentReport":
		d.text("", protocol.FormatMarkdown, b.Text, r.TextTotal != nil)
	case "Plan":
		d.text("", protocol.FormatMarkdown, b.Markdown, r.TextTotal != nil)
	case "AsyncQuestions":
		d.add("", protocol.FormatMarkdown, b.questionsText())
	case "TodoList":
		d.add("", protocol.FormatMarkdown, b.todosText())
	}
	return d.sections, d.cut, d.err
}

// cutByChasm reports whether a text in v is as long as chasmd leaves it. The
// end of a cut text can be some bytes before the limit, because chasmd cuts
// between two characters.
func cutByChasm(v any) bool {
	switch v := v.(type) {
	case string:
		return len(v) > chasmField-utf8.UTFMax
	case []any:
		return slices.ContainsFunc(v, cutByChasm)
	case map[string]any:
		return slices.ContainsFunc(slices.Collect(maps.Values(v)), cutByChasm)
	}
	return false
}

// detailBuilder collects sections until they reach the size limit.
type detailBuilder struct {
	ctx      context.Context
	fetch    fetchText
	sections []protocol.Section
	left     int
	cut      bool
	err      error
}

func (d *detailBuilder) add(title string, format protocol.SectionFormat, text string) {
	if text == "" || d.err != nil {
		return
	}
	text, cut := cutText(text, d.left)
	d.cut = d.cut || cut
	d.left -= len(text)
	if text != "" {
		d.sections = append(d.sections, protocol.Section{Title: title, Format: format, Text: text})
	}
}

func (d *detailBuilder) result(title string, format protocol.SectionFormat, r *toolResult) {
	if r.Outcome == "Error" {
		title, format = "Error", protocol.FormatCode
	}
	d.text(title, format, r.Preview, len(r.Full) > 0 && string(r.Full) != "null")
}

// text adds text, or the whole content of the item when text is only its
// start.
func (d *detailBuilder) text(title string, format protocol.SectionFormat, text string, partial bool) {
	if partial && d.err == nil {
		full, cut, err := d.all()
		switch {
		case errors.Is(err, errNoContent):
			d.cut = true
		case err != nil:
			d.err = err
			return
		default:
			text = full
			d.cut = d.cut || cut
		}
	}
	d.add(title, format, text)
}

// all fetches the content of the item, up to the bytes that are left.
func (d *detailBuilder) all() (string, bool, error) {
	var got []byte
	for len(got) < d.left {
		text, total, err := d.fetch(d.ctx, len(got), min(fetchChunk, d.left-len(got)))
		if err != nil {
			return "", false, err
		}
		got = append(got, text...)
		// Chasm gives no part of a character, so the last piece can be
		// empty when little space is left.
		if len(got) >= total || text == "" {
			return string(got), len(got) < total, nil
		}
	}
	return string(got), true, nil
}
