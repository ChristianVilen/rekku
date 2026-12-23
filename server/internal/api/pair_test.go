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

func TestPairRefusesOtherContentTypes(t *testing.T) {
	store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	srv := httptest.NewServer(s.logRequests(slog.LevelInfo, http.HandlerFunc(s.handlePair)))
	t.Cleanup(srv.Close)
	post := func(contentType, code string) (*http.Response, []byte) {
		t.Helper()
		res, err := http.Post(srv.URL, contentType, strings.NewReader(`{"code":"`+code+`","deviceName":"phone"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, body
	}

	code, _ := store.NewCode()
	// Five wrong codes void the pending code.
	for range 5 {
		res, body := post("text/plain", "WRONG234")
		var got protocol.HTTPError
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("status %d, body %q: %v", res.StatusCode, body, err)
		}
		if res.StatusCode != http.StatusUnsupportedMediaType || got.Code != protocol.ErrorBadMessage || got.Message == "" {
			t.Errorf("answer = %d %+v, want 415 bad_message", res.StatusCode, got)
		}
	}

	for _, contentType := range []string{"application/json", "application/json; charset=utf-8"} {
		res, body := post(contentType, code)
		var got protocol.PairResponse
		if err := json.Unmarshal(body, &got); err != nil || res.StatusCode != http.StatusOK || got.Token == "" {
			t.Errorf("%s: answer = %d %s, want 200 with a token", contentType, res.StatusCode, body)
		}
		code, _ = store.NewCode()
	}
}
