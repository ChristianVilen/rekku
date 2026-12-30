package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

type spyNotifier struct {
	mu          sync.Mutex
	resetAgents []string
	resetRuns   []string
}

func (n *spyNotifier) SetDeviceActive(string, bool)               {}
func (n *spyNotifier) HandleAgents([]protocol.Agent)              {}
func (n *spyNotifier) HandleAutomations([]protocol.AutomationRun) {}
func (n *spyNotifier) DeviceDisconnected(string)                  {}
func (n *spyNotifier) ResetAgent(id string) {
	n.mu.Lock()
	n.resetAgents = append(n.resetAgents, id)
	n.mu.Unlock()
}
func (n *spyNotifier) ResetAutomationRun(id string) {
	n.mu.Lock()
	n.resetRuns = append(n.resetRuns, id)
	n.mu.Unlock()
}

type actionServer struct {
	*testing.T
	url      string
	token    string
	srv      *Server
	notifier *spyNotifier
}

func newActionServer(t *testing.T, act func(context.Context, protocol.ClientMessage) error) *actionServer {
	t.Helper()
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := store.NewCode()
	_, token, err := store.Redeem(code, "phone")
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(nil)
	hub.SetClient(chasm.New(chasm.Config{}))
	hub.act = act
	spy := &spyNotifier{}
	hub.notifier = spy
	s := &Server{store: store, hub: hub}
	ts := httptest.NewServer(s.logRequests(slog.LevelInfo, s.requireDevice(s.deviceRoutes())))
	t.Cleanup(ts.Close)
	return &actionServer{T: t, url: ts.URL + "/v1/action", token: token, srv: s, notifier: spy}
}

func (s *actionServer) post(contentType string, body []byte) (*http.Response, []byte) {
	s.Helper()
	req, err := http.NewRequest(http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		s.Fatal(err)
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		s.Fatal(err)
	}
	return res, data
}

func (s *actionServer) wantError(res *http.Response, body []byte, status int, code protocol.ErrorCode) {
	s.Helper()
	var got protocol.HTTPError
	if err := json.Unmarshal(body, &got); err != nil {
		s.Fatalf("status %d, body %q: %v", res.StatusCode, body, err)
	}
	if res.StatusCode != status || got.Code != code || got.Message == "" || res.Header.Get("Content-Type") != "application/json" {
		s.Errorf("answer = %d %+v (ct=%q), want %d %s", res.StatusCode, got, res.Header.Get("Content-Type"), status, code)
	}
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
	s := newActionServer(t, func(context.Context, protocol.ClientMessage) error {
		called = true
		return nil
	})

	tests := []struct {
		name        string
		contentType string
		body        []byte
		status      int
		code        protocol.ErrorCode
	}{
		{
			name:        "missing content type",
			contentType: "",
			body:        []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:r1"}`),
			status:      http.StatusUnsupportedMediaType,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "wrong content type",
			contentType: "text/plain",
			body:        []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:r1"}`),
			status:      http.StatusUnsupportedMediaType,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "invalid json",
			contentType: "application/json",
			body:        []byte(`{not json`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "missing type",
			contentType: "application/json",
			body:        []byte(`{"agent":"a1"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "unknown type",
			contentType: "application/json",
			body:        []byte(`{"type":"futureAction"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "non-action hello",
			contentType: "application/json",
			body:        []byte(`{"type":"hello","protocol":2,"app":"rekku"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "non-action openChat",
			contentType: "application/json",
			body:        []byte(`{"type":"openChat","id":1,"agent":"a1","count":50}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "non-action pushConfig",
			contentType: "application/json",
			body:        []byte(`{"type":"pushConfig","id":1,"notifyAlways":true,"notifyDone":false}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "non-action appState",
			contentType: "application/json",
			body:        []byte(`{"type":"appState","id":1,"active":true}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "disallowed approve always",
			contentType: "application/json",
			body:        []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:r1","always":true}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "disallowed setMode",
			contentType: "application/json",
			body:        []byte(`{"type":"setMode","action":"` + actionID + `","agent":"a1","mode":"bypass"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "disallowed newAgent",
			contentType: "application/json",
			body:        []byte(`{"type":"newAgent","action":"` + actionID + `","project":"p1","kind":"claude","place":"worktree","text":"hi"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "disallowed archive",
			contentType: "application/json",
			body:        []byte(`{"type":"archive","action":"` + actionID + `","agent":"a1"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "disallowed markAutomationSeen",
			contentType: "application/json",
			body:        []byte(`{"type":"markAutomationSeen","action":"` + actionID + `","run":"` + runID + `"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "empty prompt",
			contentType: "application/json",
			body:        []byte(`{"type":"prompt","action":"` + actionID + `","agent":"a1","text":"   ","mode":"steer"}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "oversized prompt",
			contentType: "application/json",
			body:        tooLongPrompt,
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "oversized deny reason",
			contentType: "application/json",
			body:        tooLongReason,
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "zero answers",
			contentType: "application/json",
			body:        []byte(`{"type":"answer","action":"` + actionID + `","agent":"a1","request":"1:r1","answers":[]}`),
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "too many answers",
			contentType: "application/json",
			body:        manyAnswers,
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "oversized answer text",
			contentType: "application/json",
			body:        tooLongAnswer,
			status:      http.StatusBadRequest,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "oversized body",
			contentType: "application/json",
			body:        bytes.Repeat([]byte("a"), readLimit+1),
			status:      http.StatusRequestEntityTooLarge,
			code:        protocol.ErrorBadMessage,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called = false
			res, body := s.post(tt.contentType, tt.body)
			s.wantError(res, body, tt.status, tt.code)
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

	messages := []protocol.ClientMessage{
		protocol.Approve{Action: actionID, Agent: "a1", Request: "1:req-1"},
		protocol.Deny{Action: actionID, Agent: "a1", Request: "1:req-1", Reason: "no"},
		protocol.Answer{Action: actionID, Agent: "a1", Request: "1:req-2", Answers: []protocol.QuestionAnswer{{Labels: []string{}, Text: "yes"}}},
		protocol.Prompt{Action: actionID, Agent: "a1", Text: "follow up", Mode: protocol.ModeSteer},
	}

	for _, want := range messages {
		body, err := protocol.Encode(want)
		if err != nil {
			t.Fatal(err)
		}
		var got protocol.ClientMessage
		s := newActionServer(t, func(_ context.Context, msg protocol.ClientMessage) error {
			got = msg
			return nil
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
		if len(s.notifier.resetAgents) != 1 || s.notifier.resetAgents[0] != "a1" {
			t.Errorf("resetAgents = %v, want [a1]", s.notifier.resetAgents)
		}
	}

	t.Run("chasm error does not reset agent", func(t *testing.T) {
		s := newActionServer(t, func(context.Context, protocol.ClientMessage) error {
			return &chasm.Error{Code: protocol.ErrorRejected, Message: "This question has multiple parts. Open Rekku to answer it."}
		})
		body := []byte(`{"type":"answer","action":"` + actionID + `","agent":"a1","request":"1:req-1","answers":[{"labels":[],"text":"x"}]}`)
		res, respBody := s.post("application/json", body)
		s.wantError(res, respBody, http.StatusUnprocessableEntity, protocol.ErrorRejected)
		if len(s.notifier.resetAgents) != 0 {
			t.Errorf("resetAgents = %v, want empty", s.notifier.resetAgents)
		}
	})

	t.Run("non-chasm error does not reset agent", func(t *testing.T) {
		s := newActionServer(t, func(context.Context, protocol.ClientMessage) error {
			return errors.New("pipe broken")
		})
		body := []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:req-1"}`)
		res, respBody := s.post("application/json", body)
		s.wantError(res, respBody, http.StatusServiceUnavailable, protocol.ErrorChasmUnavailable)
		if len(s.notifier.resetAgents) != 0 {
			t.Errorf("resetAgents = %v, want empty", s.notifier.resetAgents)
		}
	})

	t.Run("markAutomationSeen resets automation run", func(t *testing.T) {
		const runID = "01REKKVTEST000000000000102"
		hub := NewHub(nil)
		hub.act = func(context.Context, protocol.ClientMessage) error { return nil }
		spy := &spyNotifier{}
		hub.notifier = spy
		err := hub.runAction(context.Background(), "d1", "ws", "", "markAutomationSeen", protocol.MarkAutomationSeen{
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
	s := newActionServer(t, func(ctx context.Context, _ protocol.ClientMessage) error {
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	body := []byte(`{"type":"approve","action":"` + actionID + `","agent":"a1","request":"1:req-1"}`)

	errs := make(chan error, maxRequests)
	var wg sync.WaitGroup
	for range maxRequests {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.url, bytes.NewReader(body))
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
