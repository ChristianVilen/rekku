package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

type spyNotifier struct {
	mu            sync.Mutex
	resetAgents   []string // "<agent> <answered request>"
	resetRuns     []string
	closedDevices []string
	activeCalls   []string
}

func (n *spyNotifier) SetDeviceActive(id string, active bool) {
	n.mu.Lock()
	n.activeCalls = append(n.activeCalls, fmt.Sprintf("%s=%v", id, active))
	n.mu.Unlock()
}
func (n *spyNotifier) HandleAgents([]protocol.Agent)              {}
func (n *spyNotifier) HandleAutomations([]protocol.AutomationRun) {}
func (n *spyNotifier) DeviceDisconnected(string)                  {}
func (n *spyNotifier) DeviceClosed(id string) {
	n.mu.Lock()
	n.closedDevices = append(n.closedDevices, id)
	n.mu.Unlock()
}
func (n *spyNotifier) ResetAgent(id, request string) {
	n.mu.Lock()
	n.resetAgents = append(n.resetAgents, id+" "+request)
	n.mu.Unlock()
}
func (n *spyNotifier) ResetAutomationRun(id string) {
	n.mu.Lock()
	n.resetRuns = append(n.resetRuns, id)
	n.mu.Unlock()
}

type actionServer struct {
	*deviceServer
	notifier *spyNotifier
}

func newActionServer(t *testing.T, act func(context.Context, protocol.ClientMessage) (protocol.OK, error)) *actionServer {
	t.Helper()
	hub := NewHub(nil)
	hub.SetClient(chasm.New(chasm.Config{}))
	hub.act = act
	spy := &spyNotifier{}
	hub.notifier = spy
	return &actionServer{newDeviceServer(t, hub), spy}
}

func (s *actionServer) post(contentType string, body []byte) (*http.Response, []byte) {
	s.Helper()
	return s.do("POST", "/v1/action", contentType, body)
}

func TestActionRequiresAuth(t *testing.T) {
	s := newActionServer(t, nil)
	body := []byte(`{"type":"approve","action":"01REKKVTEST000000000000101","agent":"a1","request":"1:r1"}`)

	s.token = ""
	if res, _ := s.post("application/json", body); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without token: status = %d, want 401", res.StatusCode)
	}

	s.token = "wrong"
	if res, _ := s.post("application/json", body); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: status = %d, want 401", res.StatusCode)
	}
}

func TestActionRefusals(t *testing.T) {
	const actionID = "01REKKVTEST000000000000101"
	const runID = "01REKKVTEST000000000000102"
	tooLongPrompt, err := protocol.Encode(protocol.Prompt{
		Action: actionID, Agent: "a1", Mode: protocol.ModeSteer, Text: strings.Repeat("a", maxPrompt+1),
	})
	if err != nil {
		t.Fatal(err)
	}
	tooLongReason, err := protocol.Encode(protocol.Deny{
		Action: actionID, Agent: "a1", Request: "1:r1", Reason: strings.Repeat("r", maxActionText+1),
	})
	if err != nil {
		t.Fatal(err)
	}
	tooLongAnswer, err := protocol.Encode(protocol.Answer{
		Action: actionID, Agent: "a1", Request: "1:r1", Answers: []protocol.QuestionAnswer{{Text: strings.Repeat("x", maxActionText+1)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	manyAnswers, err := protocol.Encode(protocol.Answer{
		Action: actionID, Agent: "a1", Request: "1:r1", Answers: make([]protocol.QuestionAnswer, maxAnswers+1),
	})
	if err != nil {
		t.Fatal(err)
	}

	called := false
	s := newActionServer(t, func(context.Context, protocol.ClientMessage) (protocol.OK, error) {
		called = true
		return protocol.OK{}, nil
	})

	const noContentType = "none"
	approve := []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:r1"}`)
	tests := []struct {
		name        string
		body        []byte
		contentType string // by default application/json
		status      int    // by default 400
	}{
		{name: "missing content type", body: approve, contentType: noContentType, status: http.StatusUnsupportedMediaType},
		{name: "wrong content type", body: approve, contentType: "text/plain", status: http.StatusUnsupportedMediaType},
		{name: "invalid json", body: []byte(`{not json`)},
		{name: "missing type", body: []byte(`{"agent":"a1"}`)},
		{name: "unknown type", body: []byte(`{"type":"futureAction"}`)},
		{name: "non-action hello", body: []byte(`{"type":"hello","protocol":2,"app":"rekku"}`)},
		{name: "non-action openChat", body: []byte(`{"type":"openChat","id":1,"agent":"a1","count":50}`)},
		{name: "non-action pushConfig", body: []byte(`{"type":"pushConfig","id":1,"notifyAlways":true,"notifyDone":false}`)},
		{name: "non-action appState", body: []byte(`{"type":"appState","id":1,"active":true}`)},
		{name: "disallowed approve always", body: []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:r1","always":true}`)},
		{name: "disallowed setMode", body: []byte(`{"type":"setMode","action":"` + actionID + `","agent":"a1","mode":"bypass"}`)},
		{name: "disallowed newAgent", body: []byte(`{"type":"newAgent","action":"` + actionID + `","project":"p1","kind":"claude","place":"worktree","text":"hi"}`)},
		{name: "disallowed archive", body: []byte(`{"type":"archive","action":"` + actionID + `","agent":"a1"}`)},
		{name: "disallowed restoreChat", body: []byte(`{"type":"restoreChat","action":"` + actionID + `","agent":"a1"}`)},
		{name: "disallowed continueChat", body: []byte(`{"type":"continueChat","action":"` + actionID + `","chat":"claude:x"}`)},
		{name: "disallowed handOver", body: []byte(`{"type":"handOver","action":"` + actionID + `","agent":"a1","to":"agy"}`)},
		{name: "non-action search", body: []byte(`{"type":"search","id":1,"query":"x"}`)},
		{name: "disallowed markAutomationSeen", body: []byte(`{"type":"markAutomationSeen","action":"` + actionID + `","run":"` + runID + `"}`)},
		{name: "disallowed saveDraft", body: []byte(`{"type":"saveDraft","action":"` + actionID + `","agent":"a1","rev":1,"text":"x"}`)},
		{name: "disallowed finishEdit", body: []byte(`{"type":"finishEdit","action":"` + actionID + `","agent":"a1","edit":"` + runID + `","rev":1,"text":"x"}`)},
		{name: "disallowed cancelEdit", body: []byte(`{"type":"cancelEdit","action":"` + actionID + `","agent":"a1","edit":"` + runID + `"}`)},
		{name: "disallowed edit of a queued prompt", body: []byte(`{"type":"queued","action":"` + actionID + `","agent":"a1","prompt":"` + runID + `","do":"edit"}`)},
		{name: "disallowed prompt with a file", body: []byte(`{"type":"prompt","action":"` + actionID + `","agent":"a1","text":"x","mode":"steer","files":["` + strings.Repeat("0", 64) + `"]}`)},
		{name: "empty prompt", body: []byte(`{"type":"prompt","action":"` + actionID + `","agent":"a1","text":"   ","mode":"steer"}`)},
		{name: "oversized prompt", body: tooLongPrompt},
		{name: "oversized deny reason", body: tooLongReason},
		{name: "zero answers", body: []byte(`{"type":"answer","action":"` + actionID + `","agent":"a1","request":"1:r1","answers":[]}`)},
		{name: "too many answers", body: manyAnswers},
		{name: "oversized answer text", body: tooLongAnswer},
		{name: "oversized body", body: bytes.Repeat([]byte("a"), readLimit+1), status: http.StatusRequestEntityTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called = false
			contentType := cmp.Or(tt.contentType, "application/json")
			if contentType == noContentType {
				contentType = ""
			}
			res, body := s.post(contentType, tt.body)
			s.wantError(res, body, cmp.Or(tt.status, http.StatusBadRequest), protocol.ErrorBadMessage)
			if called {
				t.Error("act was called for a refused request")
			}
		})
	}
}

func TestActionUnavailableChasm(t *testing.T) {
	s := newActionServer(t, nil)
	body := []byte(`{"type":"approve","action":"01REKKVTEST000000000000101","agent":"a1","request":"1:req-1"}`)
	res, respBody := s.post("application/json; charset=utf-8", body)
	s.wantError(res, respBody, http.StatusServiceUnavailable, protocol.ErrorChasmUnavailable)
}

func TestActionSuccessAndErrorsResetAgent(t *testing.T) {
	const actionID = "01REKKVTEST000000000000101"

	messages := []struct {
		msg   protocol.ClientMessage
		reset string // the call of ResetAgent
	}{
		{protocol.Approve{Action: actionID, Agent: "a1", Request: "1:req-1"}, "a1 1:req-1"},
		{protocol.Deny{Action: actionID, Agent: "a1", Request: "1:req-1", Reason: "no"}, "a1 1:req-1"},
		{protocol.Answer{Action: actionID, Agent: "a1", Request: "1:req-2", Answers: []protocol.QuestionAnswer{{Labels: []string{}, Text: "yes"}}}, "a1 1:req-2"},
		{protocol.Prompt{Action: actionID, Agent: "a1", Text: "follow up", Mode: protocol.ModeSteer}, "a1 "},
	}

	for _, tt := range messages {
		body, err := protocol.Encode(tt.msg)
		if err != nil {
			t.Fatal(err)
		}
		var got protocol.ClientMessage
		s := newActionServer(t, func(_ context.Context, msg protocol.ClientMessage) (protocol.OK, error) {
			got = msg
			return protocol.OK{}, nil
		})
		res, respBody := s.post("application/json", body)
		if res.StatusCode != http.StatusNoContent || len(respBody) != 0 {
			t.Fatalf("status = %d, body = %q; want 204 empty", res.StatusCode, respBody)
		}
		gotJSON, err := protocol.Encode(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotJSON, body) {
			t.Errorf("act received %s, want %s", gotJSON, body)
		}
		if len(s.notifier.resetAgents) != 1 || s.notifier.resetAgents[0] != tt.reset {
			t.Errorf("resetAgents = %q, want [%q]", s.notifier.resetAgents, tt.reset)
		}
	}

	t.Run("chasm error does not reset agent", func(t *testing.T) {
		s := newActionServer(t, func(context.Context, protocol.ClientMessage) (protocol.OK, error) {
			return protocol.OK{}, &chasm.Error{Code: protocol.ErrorRejected, Message: "This question has multiple parts. Open Rekku to answer it."}
		})
		body := []byte(`{"type":"answer","action":"` + actionID + `","agent":"a1","request":"1:req-1","answers":[{"labels":[],"text":"x"}]}`)
		res, respBody := s.post("application/json", body)
		s.wantError(res, respBody, http.StatusUnprocessableEntity, protocol.ErrorRejected)
		if len(s.notifier.resetAgents) != 0 {
			t.Errorf("resetAgents = %v, want empty", s.notifier.resetAgents)
		}
	})

	t.Run("non-chasm error does not reset agent", func(t *testing.T) {
		s := newActionServer(t, func(context.Context, protocol.ClientMessage) (protocol.OK, error) {
			return protocol.OK{}, errors.New("pipe broken")
		})
		body := []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:req-1"}`)
		res, respBody := s.post("application/json", body)
		s.wantError(res, respBody, http.StatusServiceUnavailable, protocol.ErrorChasmUnavailable)
		if len(s.notifier.resetAgents) != 0 {
			t.Errorf("resetAgents = %v, want empty", s.notifier.resetAgents)
		}
	})

	// The phone saves a draft by itself, also when the owner leaves the chat.
	t.Run("only the end of an edit resets agent", func(t *testing.T) {
		hub := NewHub(nil)
		rev := 8
		hub.act = func(context.Context, protocol.ClientMessage) (protocol.OK, error) { return protocol.OK{Rev: &rev}, nil }
		spy := &spyNotifier{}
		hub.notifier = spy
		for _, msg := range []protocol.ClientMessage{
			protocol.SaveDraft{Action: actionID, Agent: "a1"},
			protocol.SaveDraft{Action: actionID, Agent: "a1", Edit: actionID},
			protocol.FinishEdit{Action: actionID, Agent: "a2", Edit: actionID},
			protocol.CancelEdit{Action: actionID, Agent: "a3", Edit: actionID},
		} {
			_, agent, kind, _ := hub.classifyAction(msg)
			if got, err := hub.runAction(context.Background(), "d1", "ws", agent, kind, msg); err != nil || got.Rev != &rev {
				t.Errorf("%T: rev = %v, %v", msg, got, err)
			}
		}
		if want := []string{"a2 ", "a3 "}; !slices.Equal(spy.resetAgents, want) {
			t.Errorf("resetAgents = %q, want %q", spy.resetAgents, want)
		}
	})

	t.Run("markAutomationSeen resets automation run", func(t *testing.T) {
		const runID = "01REKKVTEST000000000000102"
		hub := NewHub(nil)
		hub.act = func(context.Context, protocol.ClientMessage) (protocol.OK, error) { return protocol.OK{}, nil }
		spy := &spyNotifier{}
		hub.notifier = spy
		_, err := hub.runAction(context.Background(), "d1", "ws", "", "markAutomationSeen", protocol.MarkAutomationSeen{
			Action: actionID, Run: runID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(spy.resetRuns) != 1 || spy.resetRuns[0] != runID {
			t.Errorf("resetRuns = %v, want [%s]", spy.resetRuns, runID)
		}
		if len(spy.resetAgents) != 0 {
			t.Errorf("resetAgents = %v, want empty", spy.resetAgents)
		}
	})
}

func TestActionConcurrencyLimit(t *testing.T) {
	const actionID = "01REKKVTEST000000000000101"
	started := make(chan struct{}, maxRequests)
	release := make(chan struct{})
	s := newActionServer(t, func(ctx context.Context, _ protocol.ClientMessage) (protocol.OK, error) {
		started <- struct{}{}
		select {
		case <-release:
			return protocol.OK{}, nil
		case <-ctx.Done():
			return protocol.OK{}, ctx.Err()
		}
	})
	body := []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:req-1"}`)

	errs := make(chan error, maxRequests)
	var wg sync.WaitGroup
	for range maxRequests {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.url+"/v1/action", bytes.NewReader(body))
			if err != nil {
				errs <- err
				return
			}
			req.Header.Set("Authorization", "Bearer "+s.token)
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				errs <- err
				return
			}
			_, _ = io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != http.StatusNoContent {
				errs <- fmt.Errorf("in-flight status = %d, want 204", res.StatusCode)
			}
		})
	}
	for range maxRequests {
		select {
		case <-started:
		case err := <-errs:
			close(release)
			wg.Wait()
			t.Fatal(err)
		case <-t.Context().Done():
			close(release)
			wg.Wait()
			t.Fatal(t.Context().Err())
		}
	}

	res, respBody := s.post("application/json", body)
	s.wantError(res, respBody, http.StatusTooManyRequests, protocol.ErrorChasmUnavailable)

	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestClassifyAction(t *testing.T) {
	hub := NewHub(nil)
	hub.SetSetups([]protocol.Setup{{Setup: "s1", Agent: "a-setup"}})

	tests := []struct {
		name      string
		msg       protocol.ClientMessage
		wantID    int64
		wantAgent string
		wantKind  string
		wantErr   bool
	}{
		{
			name:    "newAgent over maxPrompt",
			msg:     protocol.NewAgent{ID: 7, Text: strings.Repeat("a", maxPrompt+1)},
			wantID:  7,
			wantErr: true,
		},
		{
			name: "prompt with images and empty text",
			msg: protocol.Prompt{
				ID:     0,
				Agent:  "a1",
				Images: []protocol.Image{{Image: strings.Repeat("0", 64)}},
			},
			wantID:    0,
			wantAgent: "a1",
			wantKind:  "prompt",
		},
		{
			name:      "prompt with files and empty text",
			msg:       protocol.Prompt{ID: 3, Agent: "a1", Files: []string{strings.Repeat("0", 64)}},
			wantID:    3,
			wantAgent: "a1",
			wantKind:  "prompt",
		},
		{name: "empty draft", msg: protocol.SaveDraft{ID: 4, Agent: "a1"}, wantID: 4, wantAgent: "a1", wantKind: "saveDraft"},
		{name: "longest draft", msg: protocol.SaveDraft{ID: 4, Agent: "a1", Text: strings.Repeat("a", maxPrompt)}, wantID: 4, wantAgent: "a1", wantKind: "saveDraft"},
		{name: "draft over maxPrompt", msg: protocol.SaveDraft{ID: 4, Agent: "a1", Text: strings.Repeat("a", maxPrompt+1)}, wantID: 4, wantErr: true},
		{name: "finishEdit", msg: protocol.FinishEdit{ID: 5, Agent: "a1", Text: "x"}, wantID: 5, wantAgent: "a1", wantKind: "finishEdit"},
		{name: "finishEdit over maxPrompt", msg: protocol.FinishEdit{ID: 5, Agent: "a1", Text: strings.Repeat("a", maxPrompt+1)}, wantID: 5, wantErr: true},
		{name: "cancelEdit", msg: protocol.CancelEdit{ID: 6, Agent: "a1"}, wantID: 6, wantAgent: "a1", wantKind: "cancelEdit"},
		{name: "handOver", msg: protocol.HandOver{ID: 8, Agent: "a1", To: protocol.KindAgy}, wantID: 8, wantAgent: "a1", wantKind: "handOver"},
		{
			name:      "setupChange resolves setup agent",
			msg:       protocol.SetupChange{ID: 42, Setup: "s1", Do: protocol.SetupRetry},
			wantID:    42,
			wantAgent: "a-setup",
			wantKind:  "setup",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, agent, kind, errMsg := hub.classifyAction(tt.msg)
			if id != tt.wantID || agent != tt.wantAgent || kind != tt.wantKind || (errMsg != "") != tt.wantErr {
				t.Errorf("classifyAction = (%d, %q, %q, %q), want (%d, %q, %q, err=%v)",
					id, agent, kind, errMsg, tt.wantID, tt.wantAgent, tt.wantKind, tt.wantErr)
			}
		})
	}
}

func TestClassifyLockScreenAction(t *testing.T) {
	hub := NewHub(nil)
	tests := []struct {
		name    string
		msg     protocol.ClientMessage
		wantErr bool
	}{
		{
			name: "too many labels",
			msg: protocol.Answer{
				Agent:   "a1",
				Answers: []protocol.QuestionAnswer{{Labels: make([]string, maxAnswers+1)}},
			},
			wantErr: true,
		},
		{
			name: "oversized label",
			msg: protocol.Answer{
				Agent:   "a1",
				Answers: []protocol.QuestionAnswer{{Labels: []string{strings.Repeat("x", maxActionText+1)}}},
			},
			wantErr: true,
		},
		{
			name: "prompt with images rejected",
			msg: protocol.Prompt{
				Agent:  "a1",
				Text:   "see image",
				Images: []protocol.Image{{Image: strings.Repeat("0", 64)}},
			},
			wantErr: true,
		},
		{
			name: "valid answer with labels",
			msg: protocol.Answer{
				Agent:   "a1",
				Answers: []protocol.QuestionAnswer{{Labels: []string{"Yes"}}},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, errMsg := hub.classifyLockScreenAction(tt.msg)
			if (errMsg != "") != tt.wantErr {
				t.Errorf("classifyLockScreenAction errMsg = %q, wantErr = %v", errMsg, tt.wantErr)
			}
		})
	}
}

func TestWriteActionError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantErr  protocol.ErrorCode
		wantMsg  string
	}{
		{
			name:     "bad_message",
			err:      &chasm.Error{Code: protocol.ErrorBadMessage, Message: "bad"},
			wantCode: http.StatusBadRequest,
			wantErr:  protocol.ErrorBadMessage,
			wantMsg:  "bad",
		},
		{
			name:     "unknown_agent",
			err:      &chasm.Error{Code: protocol.ErrorUnknownAgent, Message: "gone"},
			wantCode: http.StatusNotFound,
			wantErr:  protocol.ErrorUnknownAgent,
			wantMsg:  "gone",
		},
		{
			name:     "unknown_project",
			err:      &chasm.Error{Code: protocol.ErrorUnknownProject, Message: "gone"},
			wantCode: http.StatusNotFound,
			wantErr:  protocol.ErrorUnknownProject,
			wantMsg:  "gone",
		},
		{
			name:     "outdated",
			err:      &chasm.Error{Code: protocol.ErrorOutdated, Message: "old"},
			wantCode: http.StatusConflict,
			wantErr:  protocol.ErrorOutdated,
			wantMsg:  "old",
		},
		{
			name:     "draft_conflict",
			err:      &chasm.Error{Code: protocol.ErrorDraftConflict, Message: "changed"},
			wantCode: http.StatusConflict,
			wantErr:  protocol.ErrorDraftConflict,
			wantMsg:  "changed",
		},
		{
			name:     "rejected non-raw message passes through",
			err:      &chasm.Error{Code: protocol.ErrorRejected, Message: "This question has multiple parts. Open Rekku to answer it.", Raw: false},
			wantCode: http.StatusUnprocessableEntity,
			wantErr:  protocol.ErrorRejected,
			wantMsg:  "This question has multiple parts. Open Rekku to answer it.",
		},
		{
			name:     "rejected blank non-raw message falls back",
			err:      &chasm.Error{Code: protocol.ErrorRejected, Message: "   ", Raw: false},
			wantCode: http.StatusUnprocessableEntity,
			wantErr:  protocol.ErrorRejected,
			wantMsg:  "Chasm rejected this action.",
		},
		{
			name:     "rejected raw provider text is sanitized",
			err:      &chasm.Error{Code: protocol.ErrorRejected, Message: "Chasm refused this: secret provider dump", Raw: true},
			wantCode: http.StatusUnprocessableEntity,
			wantErr:  protocol.ErrorRejected,
			wantMsg:  "Chasm rejected this action.",
		},
		{
			name:     "chasm_unavailable",
			err:      &chasm.Error{Code: protocol.ErrorChasmUnavailable, Message: "down"},
			wantCode: http.StatusServiceUnavailable,
			wantErr:  protocol.ErrorChasmUnavailable,
			wantMsg:  "down",
		},
		{
			name:     "other chasm error is sanitized",
			err:      &chasm.Error{Code: protocol.ErrorServer, Message: "raw internal stacktrace"},
			wantCode: http.StatusInternalServerError,
			wantErr:  protocol.ErrorServer,
			wantMsg:  "The server could not complete this action.",
		},
		{
			name:     "non-chasm error",
			err:      errors.New("pipe broken"),
			wantCode: http.StatusServiceUnavailable,
			wantErr:  protocol.ErrorChasmUnavailable,
			wantMsg:  "The server could not reach Chasm.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeActionError(rec, tt.err)
			res := rec.Result()
			defer res.Body.Close()
			var got protocol.HTTPError
			if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
				t.Fatalf("decode error: %v", err)
			}
			if res.StatusCode != tt.wantCode || got.Code != tt.wantErr || got.Message != tt.wantMsg {
				t.Errorf("answer = %d %+v, want %d %s %q", res.StatusCode, got, tt.wantCode, tt.wantErr, tt.wantMsg)
			}
		})
	}
}

func TestActionRecordsDeviceActivity(t *testing.T) {
	s := newActionServer(t, func(context.Context, protocol.ClientMessage) (protocol.OK, error) {
		return protocol.OK{}, nil
	})
	d := s.store.Devices()[0]
	if err := s.store.SetAppClosed(d.ID, true); err != nil {
		t.Fatal(err)
	}

	body := []byte(`{"type":"approve","action":"01REKKVTEST000000000000101","agent":"a1","request":"1:req-1"}`)
	res, respBody := s.post("application/json", body)
	if res.StatusCode != http.StatusNoContent || len(respBody) != 0 {
		t.Fatalf("status = %d, body = %q; want 204 empty", res.StatusCode, respBody)
	}

	got := s.store.Devices()[0]
	if got.AppClosed {
		t.Errorf("AppClosed = true after POST /v1/action, want false")
	}
	if got.LastSeen.IsZero() {
		t.Errorf("LastSeen is zero after POST /v1/action")
	}
}
