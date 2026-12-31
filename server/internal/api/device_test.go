package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// deviceServer serves the routes of a device over plain HTTP, with one paired
// device.
type deviceServer struct {
	*testing.T
	url   string
	token string
	store *pair.Store
}

func newDeviceServer(t *testing.T, hub *Hub) *deviceServer {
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
	s := &Server{store: store, hub: hub}
	// logRequests wraps the writer, as on the real server.
	srv := httptest.NewServer(s.logRequests(slog.LevelInfo, s.requireDevice(s.deviceRoutes())))
	t.Cleanup(srv.Close)
	return &deviceServer{T: t, url: srv.URL, token: token, store: store}
}

func (s *deviceServer) do(method, path, contentType string, body []byte) (*http.Response, []byte) {
	s.Helper()
	req, err := http.NewRequest(method, s.url+path, bytes.NewReader(body))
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

func (s *deviceServer) wantError(res *http.Response, body []byte, status int, code protocol.ErrorCode) {
	s.Helper()
	var got protocol.HTTPError
	if err := json.Unmarshal(body, &got); err != nil {
		s.Fatalf("status %d, body %q: %v", res.StatusCode, body, err)
	}
	if res.StatusCode != status || got.Code != code || got.Message == "" || res.Header.Get("Content-Type") != "application/json" {
		s.Errorf("answer = %d %+v (ct=%q), want %d %s", res.StatusCode, got, res.Header.Get("Content-Type"), status, code)
	}
}
