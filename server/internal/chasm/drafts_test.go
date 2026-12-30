package chasm

import (
	"context"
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

func TestRecordedDrafts(t *testing.T) {
	e := play(t, "drafts")
	wantLines(t, "results", e.results(), []string{
		"SetDraft", "SetDraft", "SetDraft draft_conflict", "SetDraft",
		"Send", "Send",
		"EditQueued", "SetQueuedEdit", "SaveQueuedEdit",
		"EditQueued", "CancelQueuedEdit",
		// Chasm keeps a text that comes after the end of its edit.
		"SetQueuedEdit", "SaveQueuedEdit outdated", "CancelQueuedEdit outdated",
		"Interrupt",
	})
	var got []string
	for _, c := range e.composes {
		line := fmt.Sprintf("%d %q, %d images", c.Draft.Rev, c.Draft.Text, len(c.Draft.Images))
		for _, f := range c.Draft.Files {
			line += ", " + f.Name
		}
		if c.Edit != nil {
			line += fmt.Sprintf(", edit %d %q, holds %v", c.Edit.Draft.Rev, c.Edit.Draft.Text, c.Edit.Holds)
		}
		got = append(got, line)
	}
	wantLines(t, "drafts and edits", got, []string{
		`0 "", 0 images`,
		`1 "Look at the", 1 images, File notes.pdf`,
		`2 "Look at the login form", 1 images`,
		`3 "", 0 images`,
		`3 "", 0 images, edit 1 "later", holds true`,
		`3 "", 0 images, edit 2 "later, but bet", holds true`,
		`3 "", 0 images`,
		`3 "", 0 images, edit 1 "later, but better", holds true`,
		`3 "", 0 images`,
	})
	wantLines(t, "drafts in the agent list", e.drafts, []string{"", "Look at the", "Look at the login form", ""})
	wantLines(t, "notes of the queue", e.notes(), []string{"", "runs after this turn", "waits for your edit", "runs after this turn", "waits for your edit", "runs after this turn", ""})
	if !slices.Contains(e.phone.chat(), "prompt complete: later, but better") {
		t.Errorf("chat = %q", e.phone.chat())
	}
}

// fileIDs returns the IDs of the files of a draft, as the phone sends them.
func fileIDs(d protocol.Draft) []string {
	var ids []string
	for _, f := range d.Files {
		ids = append(ids, f.File)
	}
	return ids
}

// What the phone does not know of an attachment comes back word for word, but
// the images go first.
func TestAttachmentsSurviveTheirWayOverThePhone(t *testing.T) {
	const editImage = `{"Image":{"blob":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","media_type":"image/jpeg","width":1176,"height":1568,"bytes":412803,"layout":"Row"}}`
	uploaded := testImage
	uploaded.Image = strings.Repeat("0", 64)
	uploadedRaw := strings.Replace(testAttachment, testImage.Image, uploaded.Image, 1)
	draft := draftWith(7, "x", pastedText, namedAttachment, `{"Invented":{"a":1.50}}`)
	state := `{"draft":` + draft + `,"queued":[{"action":"` + testPrompt + `","text":"y","attachments":[` + videoFile + `],"editable":true}],` +
		`"edit":{"id":"` + testEdit + `","prompt":"` + testPrompt + `","draft":` + draftWith(2, "y", otherFile, editImage) + `}}`
	c := liveState(t, state).compose(testAgent)
	inDraft := []string{namedAttachment, pastedText, `{"Invented":{"a":1.50}}`}
	inEdit := []string{editImage, otherFile}
	tests := []struct {
		name string
		msg  protocol.ClientMessage
		want []string
	}{
		{"draft", protocol.SaveDraft{Action: testAction, Agent: testAgent, Images: c.Draft.Images, Files: fileIDs(*c.Draft)}, inDraft},
		{"draft with another image", protocol.SaveDraft{Action: testAction, Agent: testAgent, Images: []protocol.Image{uploaded, testImage}}, []string{uploadedRaw, namedAttachment}},
		{"edit", protocol.SaveDraft{Action: testAction, Agent: testAgent, Edit: testEdit, Images: c.Edit.Draft.Images, Files: fileIDs(c.Edit.Draft)}, inEdit},
		{"end of the edit", protocol.FinishEdit{Action: testAction, Agent: testAgent, Edit: testEdit, Images: c.Edit.Draft.Images, Files: fileIDs(c.Edit.Draft)}, inEdit},
		{"prompt", protocol.Prompt{Action: testAction, Agent: testAgent, Mode: "steer", Images: c.Draft.Images, Files: fileIDs(*c.Draft)}, inDraft},
		{"file of the queue in the draft", protocol.SaveDraft{Action: testAction, Agent: testAgent, Files: []string{fileID(t, videoFile)}}, []string{videoFile}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := ActionOf(tt.msg, []byte(state))
			if err != nil {
				t.Fatal(err)
			}
			if want := `"attachments":[` + strings.Join(tt.want, ",") + `]`; !strings.Contains(string(payload), want) {
				t.Errorf("payload = %s\nwant %s", payload, want)
			}
		})
	}
}

func TestUnknownFileOfADraft(t *testing.T) {
	save := protocol.SaveDraft{Action: testAction, Agent: testAgent, Text: "x", Files: []string{fileID(t, videoFile)}}
	_, err := ActionOf(save, []byte(`{"draft":`+draftWith(1, "x", otherFile)+`}`))
	wantError(t, err, protocol.ErrorOutdated, "An attachment is not on the Mac any more. Take it out, or open the chat again.")
}

func TestAttachmentsInUseAreKept(t *testing.T) {
	kept := newKeptAttachments()
	state := func(draftFile, queued string) *live {
		return liveState(t, `{"draft":`+draftWith(1, "", draftFile)+`,"queued":[`+queued+`]}`)
	}
	file := func(i int) string { return fmt.Sprintf(`{"File":{"path":"/f/%d"}}`, i) }
	for i := range 2 * keptPerAgent {
		kept.keep(testAgent, state(videoFile, `{"action":"q","text":"x","editable":true,"attachments":[`+file(i)+`]}`))
	}
	if _, ok := kept.find(testAgent, ofDraft, fileID(t, videoFile)); !ok {
		t.Error("the file of the draft is lost")
	}
	if _, ok := kept.find(testAgent, ofDraft, fileID(t, file(0))); ok {
		t.Error("the memory of an agent has no limit")
	}

	other := func(i int) string { return fmt.Sprintf("other %d", i) }
	for i := range 2 * keptAgents {
		kept.keep(other(i), state(otherFile, ""))
		kept.keep(testAgent, state(videoFile, ""))
	}
	if !kept.knows(testAgent) || kept.knows(other(0)) || !kept.knows(other(2*keptAgents-1)) {
		t.Error("the memory did not forget the agent that it saw the longest time ago")
	}
}

func TestClientSavesADraftWithoutALiveState(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("result", `{"Done":{"draft_rev":8}}`)
	ct.start()
	ct.connected()
	save := protocol.SaveDraft{Action: testAction, Agent: testAgent, Rev: 7, Text: "x"}
	for range 2 {
		ok, err := ct.client.Act(context.Background(), save)
		if err != nil || ok.Rev == nil || *ok.Rev != 8 {
			t.Errorf("rev = %v, %v; want 8", ok.Rev, err)
		}
	}
	if n := ct.count(`"Live"`); n != 0 {
		t.Errorf("%d subscriptions of the live state, want none", n)
	}
	// Chasm answers other actions with the revision too.
	if err := ct.run(protocol.QueuedChange{Action: testPrompt, Agent: testAgent, Prompt: testPrompt, Do: protocol.DoRemove}); err != nil {
		t.Error(err)
	}
	ct.write("result", `{"Done":{}}`)
	save.Action = testEdit
	if err := ct.run(save); err != nil {
		t.Error(err)
	}
	ct.write("result", `{"Rejected":{"reason":{"DraftConflict":{"current":{"rev":9,"text":"secret"}}}}}`)
	save.Action = testSetup
	wantError(t, ct.run(save), protocol.ErrorDraftConflict, "The draft changed on the Mac.")
}

func TestClientKeepsAttachmentsOfADraft(t *testing.T) {
	log := captureLog(t)
	for _, open := range []bool{true, false} {
		t.Run(fmt.Sprintf("open chat %v", open), func(t *testing.T) {
			ct := newClientTest(t, nil)
			ct.write("live", `{"state":{},"draft":`+draftWith(7, "x", namedAttachment, pastedText)+`}`)
			ct.start()
			ct.connected()
			if open {
				ct.open()
			}
			save := protocol.SaveDraft{Action: testAction, Agent: testAgent, Rev: 7, Text: "xy", Images: []protocol.Image{testImage}, Files: []string{fileID(t, pastedText)}}
			if err := ct.run(save); err != nil {
				t.Fatal(err)
			}
			if n := ct.count(`"attachments":[` + namedAttachment + `,` + pastedText + `]`); n != 1 {
				t.Errorf("commands = %q", ct.lines("commands"))
			}

			// Chasm refuses the retry if its payload is another one.
			ct.client.mu.Lock()
			ct.client.index.attachments = newKeptAttachments()
			ct.client.mu.Unlock()
			if err := ct.run(save); err != nil {
				t.Errorf("the retry: %v", err)
			}
			if n := ct.count(`"Live"`); n != 1 {
				t.Errorf("%d subscriptions of the live state, want 1", n)
			}

			acts := ct.count(`"Act"`)
			save.Action, save.Files = testPrompt, []string{fileID(t, videoFile)}
			wantCode(t, ct.run(save), protocol.ErrorOutdated)
			if n := ct.count(`"Act"`); n != acts {
				t.Error("the draft went to Chasm without its file")
			}
		})
	}
	if text := log.String(); strings.Contains(text, "callouts") || strings.Contains(text, "a <b>") {
		t.Errorf("the log has the content of a draft: %s", text)
	}
}
