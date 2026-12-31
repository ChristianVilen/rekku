package chasm

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"rekku/internal/protocol"
)

const (
	testAction = "01REKKVTEST000000000000101"
	testPrompt = "01REKKVTEST000000000000102"

	// testAttachment is testImage in Chasm's form.
	testAttachment = `{"Image":{"blob":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","media_type":"image/jpeg","width":1176,"height":1568,"bytes":412803}}`
)

var testImage = protocol.Image{
	Image: "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb",
	Type:  "image/jpeg", Width: 1176, Height: 1568, Bytes: 412803,
}

func liveState(t *testing.T, data string) *live {
	t.Helper()
	l := liveOf(parse(t, `{"Snapshot":{"body":{"Live":{"live":`+data+`}}}}`), newOnceLog())
	if l == nil {
		t.Fatal("no live state")
	}
	return l
}

func TestActionPayloads(t *testing.T) {
	const session = `"session":"` + testAgent + `"`
	until := int64(1786003200)
	state := liveState(t, `{
		"state":{"open_requests":[{"id":{"run":2,"provider":"req:1"},"req":{"Question":{"questions":[
			{"question":"Which?","options":[{"label":"A"}]},{"question":"Where?","options":[]}]}}}]},
		"outbox":[{"intent_id":"dispatch:x:2:`+testPrompt+`","kind":"user","status":"Uncertain","text":"hi","action":"`+testPrompt+`"}]}`)
	tests := []struct {
		name string
		msg  protocol.ClientMessage
		want string
	}{
		{"steer", protocol.Prompt{Action: testAction, Agent: testAgent, Text: "a <b>", Mode: "steer"}, `{"Send":{` + session + `,"text":"a <b>","mode":"Steer"}}`},
		{"queue", protocol.Prompt{Action: testAction, Agent: testAgent, Text: "x", Mode: "queue"}, `{"Send":{` + session + `,"text":"x","mode":"Queue"}}`},
		{
			"images", protocol.Prompt{Action: testAction, Agent: testAgent, Mode: "steer", Images: []protocol.Image{testImage, {Image: strings.Repeat("0", 64), Type: "image/png", Width: 1, Height: 1, Bytes: 70}}},
			`{"Send":{` + session + `,"text":"","attachments":[` + testAttachment + `,{"Image":{"blob":"` + strings.Repeat("0", 64) + `","media_type":"image/png","width":1,"height":1,"bytes":70}}],"mode":"Steer"}}`,
		},
		{"no images", protocol.Prompt{Action: testAction, Agent: testAgent, Text: "x", Mode: "steer", Images: []protocol.Image{}}, `{"Send":{` + session + `,"text":"x","mode":"Steer"}}`},
		{"approve", protocol.Approve{Action: testAction, Agent: testAgent, Request: "2:req:1"}, `{"Approve":{` + session + `,"request":{"run":2,"provider":"req:1"}}}`},
		{"always", protocol.Approve{Action: testAction, Agent: testAgent, Request: "2:a", Always: true}, `{"ApproveAlways":{` + session + `,"request":{"run":2,"provider":"a"}}}`},
		{"deny", protocol.Deny{Action: testAction, Agent: testAgent, Request: "2:a"}, `{"Deny":{` + session + `,"request":{"run":2,"provider":"a"}}}`},
		{"deny with a reason", protocol.Deny{Action: testAction, Agent: testAgent, Request: "2:a", Reason: "no"}, `{"Deny":{` + session + `,"request":{"run":2,"provider":"a"},"message":"no"}}`},
		{"interrupt", protocol.Interrupt{Action: testAction, Agent: testAgent, Turn: "2:7"}, `{"Interrupt":{` + session + `,"turn":{"run":2,"n":7}}}`},
		{"mark seen", protocol.MarkSeen{Action: testAction, Agent: testAgent, Turn: "2:7"}, `{"MarkSeen":{` + session + `,"turn":{"run":2,"n":7}}}`},
		{"snooze", protocol.Snooze{Action: testAction, Agent: testAgent, Until: &until}, `{"Snooze":{` + session + `,"until":{"Deadline":{"at_ms":1786003200000}}}}`},
		{"snooze until needed", protocol.Snooze{Action: testAction, Agent: testAgent}, `{"Snooze":{` + session + `,"until":{"UntilNeeded":{}}}}`},
		{"wake", protocol.Wake{Action: testAction, Agent: testAgent}, `{"Wake":{` + session + `}}`},
		{"archive", protocol.Archive{Action: testAction, Agent: testAgent}, `{"Archive":{` + session + `}}`},
		{"hand over to Antigravity", protocol.HandOver{Action: testAction, Agent: testAgent, To: "agy"}, `{"HandOver":{` + session + `,"to":"Agy"}}`},
		{"hand over to Claude Code", protocol.HandOver{Action: testAction, Agent: testAgent, To: "claude"}, `{"HandOver":{` + session + `,"to":"Claude"}}`},
		{"unarchive", protocol.Unarchive{Action: testAction, Agent: testAgent, Archive: testPrompt}, `{"UndoArchive":{` + session + `,"archive":"` + testPrompt + `"}}`},
		{"rename", protocol.Rename{Action: testAction, Agent: testAgent, Title: strings.Repeat("é", 200)}, `{"RenameSession":{` + session + `,"title":"` + strings.Repeat("é", 200) + `"}}`},
		{"rename to nothing", protocol.Rename{Action: testAction, Agent: testAgent, Title: " "}, `{"RenameSession":{` + session + `,"title":" "}}`},
		{"model", protocol.SetModel{Action: testAction, Agent: testAgent, Model: "sonnet"}, `{"SetModel":{` + session + `,"model":"sonnet"}}`},
		{"effort", protocol.SetEffort{Action: testAction, Agent: testAgent, Effort: "xhigh"}, `{"SetEffort":{` + session + `,"effort":"xhigh"}}`},
		{"default mode", protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "default"}, `{"SetMode":{` + session + `,"mode":"Default"}}`},
		{"accept edits", protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "acceptEdits"}, `{"SetMode":{` + session + `,"mode":"AcceptEdits"}}`},
		{"plan mode", protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "plan"}, `{"SetMode":{` + session + `,"mode":"Plan"}}`},
		{"auto mode", protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "auto"}, `{"SetMode":{` + session + `,"mode":"Auto"}}`},
		{"bypass", protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "bypass"}, `{"SetMode":{` + session + `,"mode":"Bypass"}}`},
		{"stop a task", protocol.StopTask{Action: testAction, Agent: testAgent, Task: "2:child:toolu_1"}, `{"StopTask":{` + session + `,"run":2,"task":"child:toolu_1"}}`},
		{"mark automation seen", protocol.MarkAutomationSeen{Action: testAction, Run: testPrompt}, `{"MarkAutomationRunSeen":{"run":"` + testPrompt + `"}}`},
		{"send now", protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "sendNow"}, `{"SendQueuedNow":{` + session + `,"prompt":"` + testPrompt + `"}}`},
		{"remove", protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "remove"}, `{"RemoveQueued":{` + session + `,"prompt":"` + testPrompt + `"}}`},
		{"edit", protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "edit"}, `{"EditQueued":{` + session + `,"prompt":"` + testPrompt + `"}}`},
		{"save the draft", protocol.SaveDraft{Action: testAction, Agent: testAgent, Rev: 4, Text: "a <b>"}, `{"SetDraft":{` + session + `,"text":"a <b>","base_rev":4}}`},
		{"clear the draft", protocol.SaveDraft{Action: testAction, Agent: testAgent}, `{"SetDraft":{` + session + `,"text":"","base_rev":0}}`},
		{
			"save a draft with a new image", protocol.SaveDraft{Action: testAction, Agent: testAgent, Rev: 4, Images: []protocol.Image{testImage}},
			`{"SetDraft":{` + session + `,"text":"","attachments":[` + testAttachment + `],"base_rev":4}}`,
		},
		{"save an edit", protocol.SaveDraft{Action: testAction, Agent: testAgent, Edit: testEdit, Rev: 1, Text: "x"}, `{"SetQueuedEdit":{` + session + `,"edit":"` + testEdit + `","text":"x","base_rev":1}}`},
		{"finish an edit", protocol.FinishEdit{Action: testAction, Agent: testAgent, Edit: testEdit, Rev: 2, Text: "x"}, `{"SaveQueuedEdit":{` + session + `,"edit":"` + testEdit + `","text":"x","base_rev":2}}`},
		{"cancel an edit", protocol.CancelEdit{Action: testAction, Agent: testAgent, Edit: testEdit}, `{"CancelQueuedEdit":{` + session + `,"edit":"` + testEdit + `"}}`},
		{"resend", protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "resend"}, `{"Resend":{` + session + `,"intent_id":"dispatch:x:2:` + testPrompt + `"}}`},
		{"discard", protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "discard"}, `{"Discard":{` + session + `,"intent_id":"dispatch:x:2:` + testPrompt + `"}}`},
		{
			"answer", protocol.Answer{Action: testAction, Agent: testAgent, Request: "2:req:1", Answers: []protocol.QuestionAnswer{{Labels: []string{"A"}}, {Text: "here"}}},
			`{"Answer":{` + session + `,"request":{"run":2,"provider":"req:1"},"answers":[{"question":"Which?","labels":["A"]},{"question":"Where?","labels":[],"text":"here"}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := newPending(tt.msg)
			if err != nil {
				t.Fatal(err)
			}
			if p.on == onAgent && p.agent != testAgent {
				t.Errorf("agent %q, want %q", p.agent, testAgent)
			}
			if p.id != testAction {
				t.Errorf("action %q, want %q", p.id, testAction)
			}
			if p.fromLive != nil {
				if p.payload, err = p.fromLive(state); err != nil {
					t.Fatal(err)
				}
			}
			if p.fromKept != nil {
				if p.payload, err = p.fromKept(newKeptAttachments()); err != nil {
					t.Fatal(err)
				}
			}
			if string(p.payload) != tt.want {
				t.Errorf("payload:\n%s\nwant:\n%s", p.payload, tt.want)
			}
		})
	}
}

func TestOutdatedAnswers(t *testing.T) {
	state := liveState(t, `{"state":{"open_requests":[]},"outbox":[]}`)
	for _, msg := range []protocol.ClientMessage{
		protocol.Answer{Action: testAction, Agent: testAgent, Request: "2:a", Answers: []protocol.QuestionAnswer{{}}},
		protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "resend"},
	} {
		p, err := newPending(msg)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.fromLive(state)
		wantCode(t, err, protocol.ErrorOutdated)
	}
}

func TestWrongNumberOfAnswers(t *testing.T) {
	state := liveState(t, `{"state":{"open_requests":[{"id":{"run":2,"provider":"a"},"req":{"Question":{"questions":[{"question":"Which?"},{"question":"Where?"}]}}}]}}`)
	tests := []struct {
		name     string
		answers  []protocol.QuestionAnswer
		wantCode protocol.ErrorCode
		wantMsg  string
	}{
		{
			name:     "single answer to multi-question request",
			answers:  []protocol.QuestionAnswer{{Text: "x"}},
			wantCode: protocol.ErrorRejected,
			wantMsg:  "This question has multiple parts. Open Rekku to answer it.",
		},
		{
			name:     "zero answers",
			answers:  nil,
			wantCode: protocol.ErrorBadMessage,
			wantMsg:  "The number of answers is not the number of questions.",
		},
		{
			name:     "three answers for two questions",
			answers:  []protocol.QuestionAnswer{{Text: "a"}, {Text: "b"}, {Text: "c"}},
			wantCode: protocol.ErrorBadMessage,
			wantMsg:  "The number of answers is not the number of questions.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := newPending(protocol.Answer{Action: testAction, Agent: testAgent, Request: "2:a", Answers: tt.answers})
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.fromLive(state)
			wantError(t, err, tt.wantCode, tt.wantMsg)
		})
	}
}

func TestBadActions(t *testing.T) {
	zero := int64(0)
	for _, msg := range []protocol.ClientMessage{
		protocol.Prompt{Action: "x", Agent: testAgent, Text: "x", Mode: "steer"},
		protocol.Prompt{Action: "01rekkvtest000000000000101", Agent: testAgent, Text: "x", Mode: "steer"},
		protocol.Prompt{Action: testAction, Agent: testAgent, Text: "x", Mode: "later"},
		protocol.Approve{Action: testAction, Agent: testAgent, Request: "a"},
		protocol.Interrupt{Action: testAction, Agent: testAgent, Turn: "1"},
		protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: testPrompt, Do: "paint"},
		protocol.QueuedChange{Action: testAction, Agent: testAgent, Prompt: "x", Do: "remove"},
		protocol.Snooze{Action: testAction, Agent: testAgent, Until: &zero},
		protocol.Archive{Action: "x", Agent: testAgent},
		protocol.Unarchive{Action: testAction, Agent: testAgent, Archive: "x"},
		protocol.Rename{Action: testAction, Agent: testAgent, Title: strings.Repeat("é", 201)},
		protocol.SetModel{Action: testAction, Agent: testAgent},
		protocol.SetEffort{Action: testAction, Agent: testAgent, Effort: " "},
		protocol.SetMode{Action: testAction, Agent: testAgent},
		protocol.SetMode{Action: testAction, Agent: testAgent, Mode: "bypassPermissions"},
		protocol.StopTask{Action: testAction, Agent: testAgent, Task: "b12000003"},
		protocol.StopTask{Action: testAction, Agent: testAgent, Task: "1:"},
		protocol.StopTask{Action: testAction, Agent: testAgent, Task: "x:b12000003"},
		protocol.MarkAutomationSeen{Action: testAction, Run: "not-a-ulid"},
		protocol.SaveDraft{Action: "x", Agent: testAgent, Text: "x"},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Text: "x", Rev: -1},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Text: "x", Edit: "x"},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Images: slices.Repeat([]protocol.Image{testImage}, 11)},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Files: slices.Repeat([]string{testImage.Image}, 21)},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Images: slices.Repeat([]protocol.Image{testImage}, 10), Files: slices.Repeat([]string{testImage.Image}, 11)},
		protocol.SaveDraft{Action: testAction, Agent: testAgent, Files: []string{"/etc/passwd"}},
		protocol.Prompt{Action: testAction, Agent: testAgent, Mode: "steer", Files: []string{"x"}},
		protocol.FinishEdit{Action: testAction, Agent: testAgent, Text: "x"},
		protocol.FinishEdit{Action: testAction, Agent: testAgent, Edit: testEdit, Text: "x", Rev: -1},
		protocol.FinishEdit{Action: testAction, Agent: testAgent, Edit: testEdit, Text: " \n"},
		protocol.CancelEdit{Action: testAction, Agent: testAgent, Edit: "x"},
		protocol.HandOver{Action: testAction, Agent: testAgent, To: "codex"},
		protocol.OpenChat{},
	} {
		_, err := newPending(msg)
		wantCode(t, err, protocol.ErrorBadMessage)
	}
}

func TestBadImagesOfAPrompt(t *testing.T) {
	with := func(change func(*protocol.Image)) []protocol.Image {
		image := testImage
		change(&image)
		return []protocol.Image{testImage, image}
	}
	eleven := make([]protocol.Image, 11)
	for i := range eleven {
		eleven[i] = testImage
	}
	send := func(images []protocol.Image) error {
		_, err := newPending(protocol.Prompt{Action: testAction, Agent: testAgent, Text: "x", Mode: "steer", Images: images})
		return err
	}
	for name, images := range map[string][]protocol.Image{
		"too many": eleven,
		"path":     with(func(i *protocol.Image) { i.Image = "../" + i.Image[3:] }),
		"no ID":    with(func(i *protocol.Image) { i.Image = "" }),
		"type":     with(func(i *protocol.Image) { i.Type = "image/tiff" }),
		"width":    with(func(i *protocol.Image) { i.Width = 0 }),
		"height":   with(func(i *protocol.Image) { i.Height = -1 }),
		"bytes":    with(func(i *protocol.Image) { i.Bytes = 0 }),
	} {
		t.Run(name, func(t *testing.T) { wantCode(t, send(images), protocol.ErrorBadMessage) })
	}
	if err := send(eleven[:10]); err != nil {
		t.Errorf("10 images: %v", err)
	}
}

func TestRejections(t *testing.T) {
	tests := map[string]struct {
		code protocol.ErrorCode
		raw  bool
	}{
		`{"NotReady":{}}`:                           {protocol.ErrorChasmUnavailable, false},
		`{"DaemonFailed":{}}`:                       {protocol.ErrorChasmUnavailable, false},
		`{"InProgress":{}}`:                         {protocol.ErrorChasmUnavailable, false},
		`{"StopPending":{}}`:                        {protocol.ErrorChasmUnavailable, false},
		`{"NotFound":{}}`:                           {protocol.ErrorOutdated, false},
		`{"AlreadyResolved":{}}`:                    {protocol.ErrorOutdated, false},
		`{"Expired":{}}`:                            {protocol.ErrorOutdated, false},
		`{"NotCurrentTurn":{}}`:                     {protocol.ErrorOutdated, false},
		`{"Archived":{}}`:                           {protocol.ErrorUnknownAgent, false},
		`{"PayloadMismatch":{}}`:                    {protocol.ErrorRejected, false},
		`{"RunUnavailable":{}}`:                     {protocol.ErrorRejected, false},
		`{"BadAttachment":{"reason":"too big"}}`:    {protocol.ErrorRejected, true},
		`{"Busy":{"reason":{"Turn":{}}}}`:           {protocol.ErrorRejected, false},
		`{"Busy":{"reason":{"Prompt":{}}}}`:         {protocol.ErrorRejected, false},
		`{"CannotHandOver":{"reason":"x"}}`:         {protocol.ErrorRejected, true},
		`{"Internal":{"message":"disk full"}}`:      {protocol.ErrorRejected, true},
		`{"Invented":{"reason":{"a":1},"other":2}}`: {protocol.ErrorRejected, true},
		`{"WorktreeFailed":{"stage":"Plan"}}`:       {protocol.ErrorRejected, true},
		`{"HarnessUnavailable":{}}`:                 {protocol.ErrorRejected, true},
	}
	for data, want := range tests {
		err := rejection(parse(t, data))
		if err.Code != want.code || err.Message == "" || err.Raw != want.raw {
			t.Errorf("%s gives %+v, want code=%s raw=%v", data, err, want.code, want.raw)
		}
	}
	const busy = "The agent is busy with a turn, a request, or a prompt. Try again when it is idle."
	for data, want := range map[string]string{
		`{"BadAttachment":{"reason":"too big"}}`:                               "Chasm refused this: too big",
		`{"Busy":{}}`:                                                          busy,
		`{"Busy":{"reason":{"Turn":{}}}}`:                                      busy,
		`{"Busy":{"reason":{"Request":{}}}}`:                                   busy,
		`{"Busy":{"reason":{"Prompt":{}}}}`:                                    "The agent has a prompt that it did not take yet. Send it or remove it, then try again.",
		`{"CannotHandOver":{"reason":"this session has no conversation yet"}}`: "The agent cannot be handed over: this session has no conversation yet.",
		`{"CannotHandOver":{}}`:                                                "The agent cannot be handed over.",
	} {
		if got := rejection(parse(t, data)).Message; got != want {
			t.Errorf("%s gives %q, want %q", data, got, want)
		}
	}
}

func TestRejectionsOfASetting(t *testing.T) {
	const unsupported, stopped = `{"Unsupported":{}}`, `{"TaskNotRunning":{}}`
	for _, tt := range []struct {
		msg    protocol.ClientMessage
		reason string
		want   Error
	}{
		{protocol.SetModel{Action: testAction, Model: "m"}, unsupported, Error{Code: protocol.ErrorRejected, Message: "The agent does not offer this model."}},
		{protocol.SetEffort{Action: testAction, Effort: "e"}, unsupported, Error{Code: protocol.ErrorRejected, Message: "The model of the agent does not offer this effort."}},
		{protocol.SetMode{Action: testAction, Mode: "auto"}, unsupported, Error{Code: protocol.ErrorRejected, Message: "This agent does not have this mode."}},
		{protocol.StopTask{Action: testAction, Task: "1:a"}, unsupported, Error{Code: protocol.ErrorRejected, Message: "This agent cannot stop one task."}},
		{protocol.StopTask{Action: testAction, Task: "1:a"}, stopped, Error{Code: protocol.ErrorOutdated, Message: "This task does not run any more."}},
		{protocol.Wake{Action: testAction}, unsupported, Error{Code: protocol.ErrorRejected, Message: "This agent cannot do this."}},
	} {
		p, err := newPending(tt.msg)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.rejection(parse(t, tt.reason)); *got != tt.want {
			t.Errorf("%T: %s gives %+v, want %+v", tt.msg, tt.reason, *got, tt.want)
		}
	}
}

func TestRejectionsOfADraft(t *testing.T) {
	const conflict = `{"DraftConflict":{"current":{"rev":3}}}`
	for _, tt := range []struct {
		msg    protocol.ClientMessage
		reason string
		want   Error
	}{
		{protocol.SaveDraft{Action: testAction}, conflict, Error{Code: protocol.ErrorDraftConflict, Message: "The draft changed on the Mac."}},
		{protocol.SaveDraft{Action: testAction, Edit: testEdit}, conflict, Error{Code: protocol.ErrorDraftConflict, Message: "This edit changed on the Mac."}},
		{protocol.FinishEdit{Action: testAction, Edit: testEdit, Text: "x"}, conflict, Error{Code: protocol.ErrorDraftConflict, Message: "This edit changed on the Mac."}},
		{protocol.FinishEdit{Action: testAction, Edit: testEdit, Text: "x"}, `{"NotFound":{}}`, Error{Code: protocol.ErrorOutdated, Message: "This is not there any more."}},
		{protocol.CancelEdit{Action: testAction, Edit: testEdit}, `{"NotFound":{}}`, Error{Code: protocol.ErrorOutdated, Message: "This is not there any more."}},
		{protocol.QueuedChange{Action: testAction, Prompt: testPrompt, Do: "edit"}, `{"Unsupported":{}}`, Error{Code: protocol.ErrorRejected, Message: "The Mac cannot edit this prompt."}},
	} {
		p, err := newPending(tt.msg)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.rejection(parse(t, tt.reason)); *got != tt.want {
			t.Errorf("%+v: %s gives %+v, want %+v", tt.msg, tt.reason, *got, tt.want)
		}
	}
}

func TestHandOver(t *testing.T) {
	idle := sessionRow(`"harness":"Claude","status":{"Idle":{}}`)
	archived := sessionRow(`"harness":"Claude","status":{"Idle":{}},"disposition":{"Archived":{"at_ms":1}}`)
	for _, tt := range []struct {
		name, row, result, want string
	}{
		{"answer with the new agent", idle, createdSession, otherAgent},
		{"answer without an agent", idle, `{"Done":{}}`, ""},
		// A retry can come after the owner archived the old agent.
		{"archived agent", archived, createdSession, otherAgent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := connectedHistory(t, nil, tt.row)
			ct.write("result", tt.result)
			got, err := ct.client.Act(context.Background(), protocol.HandOver{Action: testAction, Agent: testAgent, To: protocol.KindAgy})
			if err != nil || got.Agent != tt.want {
				t.Errorf("ok = %+v, %v; want the agent %q", got, err, tt.want)
			}
		})
	}
}

func TestStartedByAfterAHandOver(t *testing.T) {
	ct := connectedHistory(t, nil, sessionRow(`"harness":"Claude","status":{"Idle":{}}`))
	ct.write("result", createdSession)
	ct.say(indexDelta(upsertRow(`{"Session":{"id":"` + otherAgent + `","harness":"Agy","cwd":"/Users/dev/proj","status":{"Idle":{}}}}`)))
	ct.eventually("the new agent", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(ct.lists[len(ct.lists)-1]) == 2
	})
	if _, err := ct.client.Act(context.Background(), protocol.HandOver{Action: testAction, Agent: testAgent, To: protocol.KindAgy}); err != nil {
		t.Fatal(err)
	}
	// The client answers the action before it publishes the list.
	ct.eventually("startedBy of only the new agent", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		for _, a := range ct.lists[len(ct.lists)-1] {
			want := ""
			if a.Agent == otherAgent {
				want = testAction
			}
			if a.StartedBy != want {
				return false
			}
		}
		return true
	})
}

func TestRenewedKeyStays(t *testing.T) {
	s := newRecent[int](2)
	s.renew("a", 1)
	s.renew("b", 2)
	s.renew("a", 3)
	s.renew("c", 4)
	if v, ok := s.get("a"); !ok || v != 3 {
		t.Errorf("a = %d, %v; want its last value", v, ok)
	}
	if _, ok := s.get("b"); ok {
		t.Error("the oldest key is still there")
	}
}

func TestRecentIsBounded(t *testing.T) {
	s := newRecent[json.RawMessage](2)
	s.put("a", json.RawMessage(`1`))
	s.put("b", json.RawMessage(`2`))
	s.put("a", json.RawMessage(`9`))
	if p, ok := s.get("a"); !ok || string(p) != "1" {
		t.Errorf("payload a = %s, want the first one", p)
	}
	s.put("c", json.RawMessage(`3`))
	if _, ok := s.get("a"); ok {
		t.Error("the oldest payload is still there")
	}
	if p, ok := s.get("b"); !ok || string(p) != "2" {
		t.Errorf("payload b = %s", p)
	}
}

func wantCode(t *testing.T, err error, code protocol.ErrorCode) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code || e.Message == "" {
		t.Errorf("error = %v, want %s", err, code)
	}
}
