package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// newPairServer returns the store of a server, and a function that sends it a
// pair request.
func newPairServer(t *testing.T) (*pair.Store, func(contentType, body string) (*http.Response, []byte)) {
	t.Helper()
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	srv := httptest.NewServer(s.logRequests(slog.LevelInfo, http.HandlerFunc(s.handlePair)))
	t.Cleanup(srv.Close)
	return store, func(contentType, body string) (*http.Response, []byte) {
		t.Helper()
		res, err := http.Post(srv.URL, contentType, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		answer, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, answer
	}
}

func pairBody(code string) string {
	return `{"code":"` + code + `","deviceName":"phone"}`
}

func TestPairAnswers(t *testing.T) {
	store, post := newPairServer(t)
	code, _ := store.NewCode()
	for _, tt := range []struct {
		name, body string
		status     int
		code       protocol.ErrorCode
	}{
		{"wrong code", pairBody("WRONG234"), http.StatusForbidden, protocol.ErrorPairCodeInvalid},
		{"bad JSON", `{"code":`, http.StatusBadRequest, protocol.ErrorBadMessage},
		{"body over 4 KiB", pairBody(code) + strings.Repeat(" ", 4<<10), http.StatusBadRequest, protocol.ErrorBadMessage},
	} {
		res, body := post("application/json", tt.body)
		var got protocol.HTTPError
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("%s: status %d, body %q: %v", tt.name, res.StatusCode, body, err)
		}
		if res.StatusCode != tt.status || got.Code != tt.code || got.Message == "" {
			t.Errorf("%s: answer = %d %+v, want %d %s", tt.name, res.StatusCode, got, tt.status, tt.code)
		}
	}

	res, body := post("application/json", pairBody(code))
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("answer = %d %v %s, want 200 with no-store", res.StatusCode, res.Header, body)
	}
}

func TestPairRefusesOtherContentTypes(t *testing.T) {
	store, post := newPairServer(t)
	code, _ := store.NewCode()
	// Five wrong codes void the pending code.
	for range 5 {
		res, body := post("text/plain", pairBody("WRONG234"))
		var got protocol.HTTPError
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("status %d, body %q: %v", res.StatusCode, body, err)
		}
		if res.StatusCode != http.StatusUnsupportedMediaType || got.Code != protocol.ErrorBadMessage || got.Message == "" {
			t.Errorf("answer = %d %+v, want 415 bad_message", res.StatusCode, got)
		}
	}

	for _, contentType := range []string{"application/json", "application/json; charset=utf-8"} {
		res, body := post(contentType, pairBody(code))
		var got protocol.PairResponse
		if err := json.Unmarshal(body, &got); err != nil || res.StatusCode != http.StatusOK || got.Token == "" {
			t.Errorf("%s: answer = %d %s, want 200 with a token", contentType, res.StatusCode, body)
		}
		code, _ = store.NewCode()
	}
}
