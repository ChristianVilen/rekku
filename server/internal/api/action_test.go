package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

type actionServer struct {
	*testing.T
	url   string
	token string
	srv   *Server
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
	s := &Server{store: store, hub: hub, act: act}
	ts := httptest.NewServer(s.logRequests(slog.LevelInfo, s.requireDevice(s.deviceRoutes())))
	t.Cleanup(ts.Close)
	return &actionServer{T: t, url: ts.URL + "/v1/action", token: token, srv: s}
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
	tooLongPrompt, err := protocol.Encode(protocol.Prompt{
		Action: actionID, Agent: "a1", Mode: protocol.ModeSteer, Text: strings.Repeat("a", maxPrompt+1),
	})
	if err != nil {
		t.Fatal(err)
	}
	tooLongNewAgent, err := protocol.Encode(protocol.NewAgent{
		Action: actionID, Project: "p1", Kind: protocol.KindClaude, Place: protocol.PlaceWorktree, Text: strings.Repeat("a", maxPrompt+1),
	})
	if err != nil {
		t.Fatal(err)
	}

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
			body:        []byte(`{"type":"wake","action":"` + actionID + `","agent":"a1"}`),
			status:      http.StatusUnsupportedMediaType,
			code:        protocol.ErrorBadMessage,
		},
		{
			name:        "wrong content type",
			contentType: "text/plain",
			body:        []byte(`{"type":"wake","action":"` + actionID + `","agent":"a1"}`),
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
			name:        "oversized newAgent prompt",
			contentType: "application/json",
			body:        tooLongNewAgent,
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
			called := false
			s := newActionServer(t, func(context.Context, protocol.ClientMessage) error {
				called = true
				return nil
			})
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

func TestActionSuccess(t *testing.T) {
	const actionID = "01REKKVTEST000000000000101"
	const runID = "01REKKVTEST000000000000102"

	messages := []protocol.ClientMessage{
		protocol.Approve{Action: actionID, Agent: "a1", Request: "1:req-1", Always: true},
		protocol.Deny{Action: actionID, Agent: "a1", Request: "1:req-1", Reason: "no"},
		protocol.Answer{Action: actionID, Agent: "a1", Request: "1:req-2", Answers: []protocol.QuestionAnswer{{Labels: []string{}, Text: "yes"}}},
		protocol.Prompt{Action: actionID, Agent: "a1", Text: "follow up", Mode: protocol.ModeSteer},
		protocol.MarkAutomationSeen{Action: actionID, Run: runID},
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
	}
}

func TestWriteActionError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantErr  protocol.ErrorCode
	}{
		{
			name:     "bad_message",
			err:      &chasm.Error{Code: protocol.ErrorBadMessage, Message: "bad"},
			wantCode: http.StatusBadRequest,
			wantErr:  protocol.ErrorBadMessage,
		},
		{
			name:     "unknown_agent",
			err:      &chasm.Error{Code: protocol.ErrorUnknownAgent, Message: "gone"},
			wantCode: http.StatusNotFound,
			wantErr:  protocol.ErrorUnknownAgent,
		},
		{
			name:     "unknown_project",
			err:      &chasm.Error{Code: protocol.ErrorUnknownProject, Message: "gone"},
			wantCode: http.StatusNotFound,
			wantErr:  protocol.ErrorUnknownProject,
		},
		{
			name:     "outdated",
			err:      &chasm.Error{Code: protocol.ErrorOutdated, Message: "old"},
			wantCode: http.StatusConflict,
			wantErr:  protocol.ErrorOutdated,
		},
		{
			name:     "rejected",
			err:      &chasm.Error{Code: protocol.ErrorRejected, Message: "no"},
			wantCode: http.StatusUnprocessableEntity,
			wantErr:  protocol.ErrorRejected,
		},
		{
			name:     "chasm_unavailable",
			err:      &chasm.Error{Code: protocol.ErrorChasmUnavailable, Message: "down"},
			wantCode: http.StatusServiceUnavailable,
			wantErr:  protocol.ErrorChasmUnavailable,
		},
		{
			name:     "other chasm error",
			err:      &chasm.Error{Code: protocol.ErrorServer, Message: "oops"},
			wantCode: http.StatusInternalServerError,
			wantErr:  protocol.ErrorServer,
		},
		{
			name:     "non-chasm error",
			err:      errors.New("pipe broken"),
			wantCode: http.StatusServiceUnavailable,
			wantErr:  protocol.ErrorChasmUnavailable,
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
			if res.StatusCode != tt.wantCode || got.Code != tt.wantErr || got.Message == "" {
				t.Errorf("answer = %d %+v, want %d %s", res.StatusCode, got, tt.wantCode, tt.wantErr)
			}
		})
	}
}
