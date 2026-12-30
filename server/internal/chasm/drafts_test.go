package chasm

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"rekku/internal/protocol"
)

const (
	testEdit = "01REKKVTEST000000000000103"

	// namedAttachment is testAttachment with what the phone does not know.
	namedAttachment = `{"Image":{"blob":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","media_type":"image/jpeg","width":1176,"height":1568,"bytes":412803,` +
		`"name":"a <b>.jpg","layout":"Pages","callouts":["1: too small"],"later":1.50}}`
	pastedText   = `{"Text":{"blob":"3e23e8160039594a33894f6564e1b1348bbd7a0088d42c4acb73eeaed59c009d","bytes":900,"lines":120}}`
	terminalText = `{"Text":{"blob":"2e7d2c03a9507ae265ecf5b5356885a53393a2029d241394997265a1a25aefc6","bytes":9,"lines":1,"terminal":{"name":"zsh","dir":"/Users/dev"}}}`
	videoFile    = `{"Video":{"path":"/Users/dev/Movies/demo.mov","bytes":5000,"duration_ms":4000}}`
	otherFile    = `{"File":{"path":"/Users/dev/notes.pdf","bytes":70}}`
)

// draftWith returns the JSON of a draft.
func draftWith(rev int, text string, attachments ...string) string {
	return fmt.Sprintf(`{"rev":%d,"text":%s,"attachments":[%s]}`, rev, quote(text), strings.Join(attachments, ","))
}

func fileID(t *testing.T, attachment string) string {
	t.Helper()
	return attachmentID(parse(t, attachment).raw())
}

func composeOf(t *testing.T, state string) protocol.Compose {
	t.Helper()
	return liveState(t, `{"state":{},`+state+`}`).compose(testAgent)
}

func TestDraftOfTheChat(t *testing.T) {
	d := composeOf(t, `"draft":`+draftWith(7, "look at <this>", videoFile, namedAttachment, pastedText, terminalText, otherFile)).Draft
	want := protocol.Draft{
		Rev: 7, Text: "look at <this>", Images: []protocol.Image{testImage},
		Files: []protocol.DraftFile{
			{File: fileID(t, videoFile), Name: "Video demo.mov"},
			{File: fileID(t, pastedText), Name: "Pasted text, 120 lines"},
			{File: fileID(t, terminalText), Name: "Terminal output, 1 line"},
			{File: fileID(t, otherFile), Name: "File notes.pdf"},
		},
	}
	if d == nil || !reflect.DeepEqual(*d, want) {
		t.Fatalf("draft = %+v\nwant %+v", d, want)
	}
	for _, f := range d.Files {
		if !imageID.MatchString(f.File) {
			t.Errorf("the file ID %q is not a hash", f.File)
		}
	}
}

func TestNamesOfFiles(t *testing.T) {
	for attachment, want := range map[string]string{
		`{"Text":{"blob":"x","lines":1}}`: "Pasted text, 1 line",
		`{"Text":{"blob":"x"}}`:           "Pasted text",
		`{"Video":{}}`:                    "Video",
		`{"File":{"path":"/a/` + strings.Repeat("é", 300) + `"}}`: "File " + strings.Repeat("é", maxFileName),
		`{"Image":{"blob":"b","name":"a.tiff"}}`:                  "Image a.tiff",
		`{"Image":{"blob":"b"}}`:                                  "Image",
		`{"Invented":{"path":"/a/b"}}`:                            "Attachment",
		`"Invented"`:                                              "Attachment",
	} {
		d := composeOf(t, `"draft":`+draftWith(1, "", attachment)).Draft
		if d == nil || len(d.Files) != 1 || d.Files[0].Name != want || len(d.Images) != 0 {
			t.Errorf("%s: draft = %+v, want the file %q", attachment, d, want)
		}
	}
}

// The phone knows an image only by its blob, so it could not tell these apart.
func TestSameImageWithOtherContent(t *testing.T) {
	d := composeOf(t, `"draft":`+draftWith(1, "", testAttachment, namedAttachment, testAttachment)).Draft
	want := protocol.Draft{
		Rev: 1, Images: []protocol.Image{testImage, testImage},
		Files: []protocol.DraftFile{{File: fileID(t, namedAttachment), Name: "Image a <b>.jpg"}},
	}
	if d == nil || !reflect.DeepEqual(*d, want) {
		t.Errorf("draft = %+v, want %+v", d, want)
	}
}

// A draft that the phone could not send back would lose something.
func TestDraftsThatThePhoneDoesNotGet(t *testing.T) {
	many := func(n int, attachment string) []string { return slices.Repeat([]string{attachment}, n) }
	tests := []struct {
		name, draft string
		shared      bool
	}{
		{"empty", `{"rev":0,"text":""}`, true},
		{"longest text", draftWith(1, strings.Repeat("a", MaxPromptText)), true},
		{"longer text", draftWith(1, strings.Repeat("a", MaxPromptText+1)), false},
		{"10 images", draftWith(1, "x", many(10, testAttachment)...), true},
		{"11 images", draftWith(1, "x", many(11, testAttachment)...), false},
		{"20 files", draftWith(1, "x", many(20, otherFile)...), true},
		{"21 files", draftWith(1, "x", many(21, otherFile)...), false},
		{"unreadable attachment", draftWith(1, "x", `7`), false},
		{"attachments of another type", `{"rev":1,"text":"x","attachments":"none"}`, false},
		{"text of another type", `{"rev":1,"text":["x"]}`, false},
		{"revision of another type", `{"rev":"one","text":"x"}`, false},
		{"not a draft", `7`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := composeOf(t, `"draft":`+tt.draft+`,"edit":{"id":"`+testEdit+`","prompt":"`+testPrompt+`","draft":`+tt.draft+`}`)
			if (c.Draft != nil) != tt.shared || (c.Edit != nil) != tt.shared {
				t.Errorf("draft %v, edit %v; want %v", c.Draft != nil, c.Edit != nil, tt.shared)
			}
			c = composeOf(t, `"draft":{"rev":3,"text":"fits"},"edit":{"id":"`+testEdit+`","prompt":"`+testPrompt+`","draft":`+tt.draft+`}`)
			if c.Draft == nil {
				t.Error("the edit also hides the draft")
			}
		})
	}
	if c := composeOf(t, `"queued":[]`); c.Draft != nil || c.Edit != nil {
		t.Errorf("compose without a draft = %+v", c)
	}
}

func TestEditOfAQueuedPrompt(t *testing.T) {
	c := composeOf(t, `"draft":{"rev":3,"text":"mine"},"edit":{"id":"`+testEdit+`","prompt":"`+testPrompt+`","draft":`+draftWith(2, "later", testAttachment)+`,"holds":true}`)
	want := protocol.Compose{
		Agent: testAgent, Draft: &protocol.Draft{Rev: 3, Text: "mine"},
		Edit: &protocol.QueuedEdit{
			Edit: testEdit, Prompt: testPrompt, Holds: true,
			Draft: protocol.Draft{Rev: 2, Text: "later", Images: []protocol.Image{testImage}},
		},
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("compose = %+v, want %+v", c, want)
	}
}

func TestEditablePrompts(t *testing.T) {
	images := strings.TrimSuffix(strings.Repeat(testAttachment+",", 11), ",")
	for _, tt := range []struct {
		name, queued string
		want         bool
	}{
		{"own prompt", `"text":"x","editable":true`, true},
		{"prompt of an agent", `"text":"x"`, false},
		{"text that chatState cuts", `"text":"` + strings.Repeat("a", maxQueuedText+1) + `","editable":true`, true},
		{"longer text", `"text":"` + strings.Repeat("a", MaxPromptText+1) + `","editable":true`, false},
		{"11 images", `"text":"x","editable":true,"attachments":[` + images + `]`, false},
		{"file", `"text":"x","editable":true,"attachments":[` + otherFile + `]`, true},
	} {
		st := liveState(t, `{"queued":[{"action":"q1",`+tt.queued+`}]}`).chatState(testAgent, "Claude", false, queueGate{})
		if got := st.Queued[0].Editable; got != tt.want {
			t.Errorf("%s: editable = %v", tt.name, got)
		}
	}
}

// The phone sees from the chatState before it whether an edit ended because
// its prompt left the queue.
func TestComposeFollowsChatState(t *testing.T) {
	v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
	set := func(state string) {
		t.Helper()
		v.view.live(parse(t, `{"Snapshot":{"body":{"Live":{"live":{"state":{},`+state+`}}}}}`))
	}
	const draft = `"draft":{"rev":1,"text":"a"}`
	const edited = draft + `,` + oneWaits + `,"edit":{"id":"` + testEdit + `","prompt":"` + testPrompt + `","draft":{"rev":1,"text":"later"},"holds":true}`

	set(edited)
	wantLines(t, "first messages", v.drain(), []string{"chatState", "compose", "settings", "commands"})
	set(edited + `,"usage":{"a":1}`)
	v.change(`,"last_activity_ms":9000`)
	wantLines(t, "messages without a change", v.drain(), nil)
	set(strings.Replace(edited, `"rev":1,"text":"a"`, `"rev":2,"text":"ab"`, 1))
	wantLines(t, "messages after a change of the draft", v.drain(), []string{"compose"})
	if d := v.phone.compose.Draft; d == nil || d.Rev != 2 || d.Text != "ab" || v.phone.compose.Edit == nil {
		t.Errorf("compose = %+v", v.phone.compose)
	}
	set(draft)
	wantLines(t, "messages after the end of the edit", v.drain(), []string{"chatState", "compose"})
	if v.phone.compose.Edit != nil || len(v.phone.state.Queued) != 0 {
		t.Errorf("compose = %+v with the state %+v", v.phone.compose, v.phone.state)
	}
}
