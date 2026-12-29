package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/pair"
	"rekku/internal/protocol"
)

// imageServer serves the routes of a device over plain HTTP.
type imageServer struct {
	*testing.T
	url   string
	token string
	// data is the data folder of the Chasm channel.
	data string
}

func newImageServer(t *testing.T) *imageServer {
	t.Helper()
	base := t.TempDir()
	data := filepath.Join(base, "test-images")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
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
	hub.SetClient(chasm.New(chasm.Config{Channel: "test-images", DataDir: base}))
	s := &Server{store: store, hub: hub}
	// logRequests wraps the writer, as on the real server.
	srv := httptest.NewServer(s.logRequests(slog.LevelInfo, s.requireDevice(s.deviceRoutes())))
	t.Cleanup(srv.Close)
	return &imageServer{t, srv.URL + "/v1/images", token, data}
}

func (s *imageServer) do(method, path, contentType string, body []byte) (*http.Response, []byte) {
	s.Helper()
	req, err := http.NewRequest(method, s.url+path, bytes.NewReader(body))
	if err != nil {
		s.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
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

func (s *imageServer) wantError(res *http.Response, body []byte, status int, code protocol.ErrorCode) {
	s.Helper()
	var got protocol.HTTPError
	if err := json.Unmarshal(body, &got); err != nil {
		s.Fatalf("status %d, body %q: %v", res.StatusCode, body, err)
	}
	if res.StatusCode != status || got.Code != code || got.Message == "" || res.Header.Get("Content-Type") != "application/json" {
		s.Errorf("answer = %d %+v, want %d %s", res.StatusCode, got, status, code)
	}
}

func pngOf(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImageUploadAndDownload(t *testing.T) {
	s := newImageServer(t)
	data := pngOf(t, 3, 2)
	var img protocol.Image
	for range 2 {
		res, body := s.do("POST", "", "image/png", data)
		if err := json.Unmarshal(body, &img); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("answer = %d %s", res.StatusCode, body)
		}
		sum := sha256.Sum256(data)
		want := protocol.Image{Image: hex.EncodeToString(sum[:]), Type: "image/png", Width: 3, Height: 2, Bytes: int64(len(data))}
		if img != want {
			t.Errorf("image = %+v, want %+v", img, want)
		}
	}

	res, body := s.do("GET", "/"+img.Image, "", nil)
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, data) {
		t.Errorf("answer = %d with %d bytes, want %d bytes", res.StatusCode, len(body), len(data))
	}
	for name, want := range map[string]string{
		"Content-Type":           "image/png",
		"Cache-Control":          "private, max-age=31536000, immutable",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestImageUploadRefusals(t *testing.T) {
	small := pngOf(t, 1, 1)
	for _, tt := range []struct {
		name, contentType string
		body              []byte
		status            int
	}{
		{"no type", "", small, http.StatusBadRequest},
		{"wrong type", "image/jpeg", small, http.StatusBadRequest},
		{"type that is not allowed", "image/gif", []byte("GIF89a"), http.StatusBadRequest},
		{"text", "image/png", []byte("hello"), http.StatusBadRequest},
		{"empty", "image/png", nil, http.StatusBadRequest},
		{"too many bytes", "image/png", append(small, make([]byte, chasm.MaxImageBytes)...), http.StatusRequestEntityTooLarge},
		{"too many pixels", "image/png", pngOf(t, 1, 1569), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newImageServer(t)
			res, body := s.do("POST", "", tt.contentType, tt.body)
			s.wantError(res, body, tt.status, protocol.ErrorBadMessage)
			if files, _ := os.ReadDir(s.data); len(files) != 0 {
				t.Errorf("the server made %v", files)
			}
		})
	}
}

func TestImageUploadWithoutChasm(t *testing.T) {
	s := newImageServer(t)
	if err := os.Remove(s.data); err != nil {
		t.Fatal(err)
	}
	res, body := s.do("POST", "", "image/png", pngOf(t, 1, 1))
	s.wantError(res, body, http.StatusInternalServerError, protocol.ErrorServer)
}

func TestImageDownloadRefusals(t *testing.T) {
	s := newImageServer(t)
	dir := filepath.Join(s.data, "attachments")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(s.data, "outside.png")
	paste, link := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for path, data := range map[string][]byte{outside: pngOf(t, 1, 1), filepath.Join(dir, paste): []byte("a long paste")} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, id string
		status   int
		code     protocol.ErrorCode
	}{
		{"path", url.PathEscape("../outside.png"), http.StatusBadRequest, protocol.ErrorBadMessage},
		{"uppercase", strings.Repeat("A", 64), http.StatusBadRequest, protocol.ErrorBadMessage},
		{"not there", strings.Repeat("c", 64), http.StatusNotFound, protocol.ErrorUnknownImage},
		{"pasted text", paste, http.StatusNotFound, protocol.ErrorUnknownImage},
		{"symbolic link", link, http.StatusNotFound, protocol.ErrorUnknownImage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &imageServer{t, s.url, s.token, s.data}
			res, body := s.do("GET", "/"+tt.id, "", nil)
			s.wantError(res, body, tt.status, tt.code)
		})
	}
}

func TestImagesNeedAToken(t *testing.T) {
	s := newImageServer(t)
	s.token = "wrong"
	if res, _ := s.do("POST", "", "image/png", pngOf(t, 1, 1)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("upload = %d", res.StatusCode)
	}
	if res, _ := s.do("GET", "/"+strings.Repeat("a", 64), "", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("download = %d", res.StatusCode)
	}
}

func TestImageErrorChasmUnavailableReturns503(t *testing.T) {
	rec := httptest.NewRecorder()
	writeImageError(rec, &chasm.Error{Code: protocol.ErrorChasmUnavailable, Message: "The connection to Chasm was lost."})
	res := rec.Result()
	defer res.Body.Close()
	var got protocol.HTTPError
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if res.StatusCode != http.StatusServiceUnavailable || got.Code != protocol.ErrorChasmUnavailable || got.Message == "" {
		t.Errorf("answer = %d %+v, want 503 %s", res.StatusCode, got, protocol.ErrorChasmUnavailable)
	}
}
