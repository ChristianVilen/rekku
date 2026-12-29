package chasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

// storeTest is a client with an empty data folder of a test channel.
type storeTest struct {
	*testing.T
	client *Client
	// dir is the store, which does not exist at the start.
	dir string
}

func newStoreTest(t *testing.T) *storeTest {
	t.Helper()
	base := t.TempDir()
	data := filepath.Join(base, "test-images")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	return &storeTest{t, New(Config{Channel: "test-images", DataDir: base}), filepath.Join(data, "attachments")}
}

// put writes a file into the store as Chasm does, and returns its ID.
func (t *storeTest) put(data []byte) string {
	t.Helper()
	if err := os.MkdirAll(t.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := hashOf(data)
	if err := os.WriteFile(filepath.Join(t.dir, id), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return id
}

func (t *storeTest) wantFile(id string, want []byte) os.FileInfo {
	t.Helper()
	path := filepath.Join(t.dir, id)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the file has %d bytes, %v; want %d", len(got), err, len(want))
	}
	if files, _ := os.ReadDir(t.dir); len(files) != 1 {
		t.Errorf("the store has the files %v, want one", files)
	}
	return info
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pngOf(t testing.TB, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t testing.TB, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gifOf(t testing.TB) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := gif.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStoreImage(t *testing.T) {
	for _, tt := range []struct {
		mediaType     string
		data          []byte
		width, height int64
	}{
		{"image/png", pngOf(t, 3, 2), 3, 2},
		{"image/jpeg", jpegOf(t, 2, 1568), 2, 1568},
	} {
		t.Run(tt.mediaType, func(t *testing.T) {
			st := newStoreTest(t)
			got, err := st.client.StoreImage(tt.data, tt.mediaType)
			if err != nil {
				t.Fatal(err)
			}
			want := protocol.Image{Image: hashOf(tt.data), Type: tt.mediaType, Width: tt.width, Height: tt.height, Bytes: int64(len(tt.data))}
			if got != want {
				t.Errorf("image = %+v, want %+v", got, want)
			}
			st.wantFile(want.Image, tt.data)
			if info, err := os.Stat(st.dir); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("the store is %v, %v", info, err)
			}
		})
	}
}

func TestStoreImageAgain(t *testing.T) {
	st := newStoreTest(t)
	data := pngOf(t, 1, 1)
	first, err := st.client.StoreImage(data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(st.dir, first.Image), old, old); err != nil {
		t.Fatal(err)
	}
	before := st.wantFile(first.Image, data)

	second, err := st.client.StoreImage(data, "image/png")
	if err != nil || second != first {
		t.Fatalf("second image = %+v, %v; want %+v", second, err, first)
	}
	after := st.wantFile(first.Image, data)
	if !os.SameFile(before, after) {
		t.Error("the file was written again")
	}
	if time.Since(after.ModTime()) > time.Hour {
		t.Errorf("the file is from %v, and Chasm would delete it", after.ModTime())
	}
}

func TestStoreImageReplacesOtherContent(t *testing.T) {
	data := pngOf(t, 1, 1)
	sameSize := bytes.Clone(data)
	sameSize[len(sameSize)-1]++
	for name, other := range map[string][]byte{"same size": sameSize, "shorter": data[:10]} {
		t.Run(name, func(t *testing.T) {
			st := newStoreTest(t)
			if err := os.Rename(filepath.Join(st.dir, st.put(other)), filepath.Join(st.dir, hashOf(data))); err != nil {
				t.Fatal(err)
			}
			if _, err := st.client.StoreImage(data, "image/png"); err != nil {
				t.Fatal(err)
			}
			st.wantFile(hashOf(data), data)
		})
	}
}

func TestStoreImageDoesNotFollowLinks(t *testing.T) {
	st := newStoreTest(t)
	data := pngOf(t, 1, 1)
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, data, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(outside, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(st.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(st.dir, hashOf(data))); err != nil {
		t.Fatal(err)
	}

	_, _, err := st.client.OpenImage(context.Background(), hashOf(data))
	wantCode(t, err, protocol.ErrorUnknownImage)

	if _, err := st.client.StoreImage(data, "image/png"); err != nil {
		t.Fatal(err)
	}
	if info := st.wantFile(hashOf(data), data); !info.Mode().IsRegular() {
		t.Errorf("the link is still there: %v", info.Mode())
	}
	if info, err := os.Stat(outside); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the file outside the store changed: %v, %v", info, err)
	}
}

func TestStoreImageRefusals(t *testing.T) {
	large := append(pngOf(t, 1, 1), make([]byte, MaxImageBytes)...)
	for _, tt := range []struct {
		name, mediaType string
		data            []byte
		tooLarge        bool
	}{
		{"another type than the header says", "image/jpeg", pngOf(t, 1, 1), false},
		{"a type that Rekku does not take", "image/gif", gifOf(t), false},
		{"a GIF as a PNG", "image/png", gifOf(t), false},
		{"text", "image/png", []byte("hello"), false},
		{"nothing", "image/png", nil, false},
		{"too many bytes", "image/png", large, true},
		{"too wide", "image/png", pngOf(t, 1569, 1), true},
		{"too high", "image/jpeg", jpegOf(t, 1, 1569), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := newStoreTest(t)
			_, err := st.client.StoreImage(tt.data, tt.mediaType)
			wantCode(t, err, protocol.ErrorBadMessage)
			if got := errors.Is(err, ErrImageTooLarge); got != tt.tooLarge {
				t.Errorf("too large = %v, want %v", got, tt.tooLarge)
			}
			if _, err := os.Stat(st.dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the store is there: %v", err)
			}
		})
	}
}

func TestStoreImageWithoutChasm(t *testing.T) {
	base := t.TempDir()
	for _, channel := range []string{"test-gone", "", "..", "../other", "Test"} {
		c := New(Config{Channel: channel, DataDir: filepath.Join(base, "chasm")})
		_, err := c.StoreImage(pngOf(t, 1, 1), "image/png")
		wantCode(t, err, protocol.ErrorServer)
	}
	if files, _ := os.ReadDir(base); len(files) != 0 {
		t.Errorf("the server made %v", files)
	}
}

func TestOpenImage(t *testing.T) {
	st := newStoreTest(t)
	webp := []byte("RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00\x2f\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00")
	for want, data := range map[string][]byte{
		"image/png": pngOf(t, 1, 1), "image/jpeg": jpegOf(t, 1, 1), "image/gif": gifOf(t), "image/webp": webp,
	} {
		f, mediaType, err := st.client.OpenImage(context.Background(), st.put(data))
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil || mediaType != want || !bytes.Equal(got, data) {
			t.Errorf("image = %s with %d bytes, %v; want %s with %d", mediaType, len(got), err, want, len(data))
		}
	}
}

func TestOpenImageRefusals(t *testing.T) {
	st := newStoreTest(t)
	folder := strings.Repeat("d", 64)
	if err := os.MkdirAll(filepath.Join(st.dir, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{
		"not there":   strings.Repeat("a", 64),
		"pasted text": st.put([]byte("a long paste")),
		"empty":       st.put(nil),
		"SVG":         st.put([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)),
		"folder":      folder,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := st.client.OpenImage(context.Background(), id)
			wantCode(t, err, protocol.ErrorUnknownImage)
		})
	}
	id := st.put(pngOf(t, 1, 1))
	for _, id := range []string{"", ".", "../attachments/" + id, id[:63], id + "\n", strings.ToUpper(id), strings.Repeat("/", 64)} {
		_, _, err := st.client.OpenImage(context.Background(), id)
		wantCode(t, err, protocol.ErrorBadMessage)
	}
}

func TestOpenToolImage(t *testing.T) {
	base := t.TempDir()
	sessionsDir := filepath.Join(base, "test-fake", "sessions", testAgent, "kept")
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ct := newClientTest(t, func(c *Client) {
		c.cfg.DataDir = base
	})
	imgData := pngOf(t, 4, 3)
	imgPath := filepath.Join(sessionsDir, "tool-shot.png")
	if err := os.WriteFile(imgPath, imgData, 0o600); err != nil {
		t.Fatal(err)
	}
	ref := toolImageRef{Session: testAgent, Item: "i9", Index: 2}
	id := toolImageID(ref)
	ct.client.mu.Lock()
	ct.client.index.toolImages.put(id, ref)
	ct.client.mu.Unlock()

	// Disconnected client before start returns ErrorChasmUnavailable.
	_, _, err := ct.client.OpenImage(context.Background(), id)
	wantCode(t, err, protocol.ErrorChasmUnavailable)

	ct.write("fetch", `{"Ok":{"ToolImage":{"path":`+quote(imgPath)+`}}}`)
	ct.start()
	ct.connected()

	f, mediaType, err := ct.client.OpenImage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || mediaType != "image/png" || !bytes.Equal(got, imgData) {
		t.Errorf("tool image = %s (%d bytes), %v; want image/png (%d bytes)", mediaType, len(got), err, len(imgData))
	}
	wantCmd := `{"ToolImage":{"session":"` + testAgent + `","item":"i9","index":2}}`
	if ct.count(wantCmd) != 1 {
		t.Errorf("commands = %q, want %s", ct.lines("commands"), wantCmd)
	}

	outsidePath := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outsidePath, imgData, 0o600); err != nil {
		t.Fatal(err)
	}
	siblingDir := filepath.Join(base, "test-fake", "sessions-other")
	if err := os.MkdirAll(siblingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	siblingPath := filepath.Join(siblingDir, "shot.png")
	if err := os.WriteFile(siblingPath, imgData, 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkOutside := filepath.Join(sessionsDir, "link-out.png")
	if err := os.Symlink(outsidePath, symlinkOutside); err != nil {
		t.Fatal(err)
	}
	symlinkInside := filepath.Join(sessionsDir, "link-in.png")
	if err := os.Symlink(imgPath, symlinkInside); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(base, "test-fake", "sessions", "evil-dir")
	if err := os.Symlink(filepath.Dir(outsidePath), symlinkDir); err != nil {
		t.Fatal(err)
	}
	txtPath := filepath.Join(sessionsDir, "note.txt")
	if err := os.WriteFile(txtPath, []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name  string
		fetch string
		want  protocol.ErrorCode
	}{
		{"outside sessions dir", `{"Ok":{"ToolImage":{"path":` + quote(outsidePath) + `}}}`, protocol.ErrorUnknownImage},
		{"sibling prefix dir", `{"Ok":{"ToolImage":{"path":` + quote(siblingPath) + `}}}`, protocol.ErrorUnknownImage},
		{"relative path", `{"Ok":{"ToolImage":{"path":"sessions/tool-shot.png"}}}`, protocol.ErrorUnknownImage},
		{"parent traversal", `{"Ok":{"ToolImage":{"path":` + quote(filepath.Join(sessionsDir, "..", "..", "..", "sessions-other", "shot.png")) + `}}}`, protocol.ErrorUnknownImage},
		{"symlink to outside", `{"Ok":{"ToolImage":{"path":` + quote(symlinkOutside) + `}}}`, protocol.ErrorUnknownImage},
		{"symlink to inside", `{"Ok":{"ToolImage":{"path":` + quote(symlinkInside) + `}}}`, protocol.ErrorUnknownImage},
		{"symlinked parent dir", `{"Ok":{"ToolImage":{"path":` + quote(filepath.Join(symlinkDir, "outside.png")) + `}}}`, protocol.ErrorUnknownImage},
		{"non-image file", `{"Ok":{"ToolImage":{"path":` + quote(txtPath) + `}}}`, protocol.ErrorUnknownImage},
		{"empty path", `{"Ok":{"ToolImage":{"path":""}}}`, protocol.ErrorUnknownImage},
		{"wrong Ok variant", `{"Ok":{"ItemContent":{"text":"hi","offset":0,"total":2}}}`, protocol.ErrorUnknownImage},
		{"NotFound", `{"Err":{"NotFound":{}}}`, protocol.ErrorUnknownImage},
		{"Internal disconnected", `{"Err":{"Internal":{"message":"disconnected"}}}`, protocol.ErrorChasmUnavailable},
		{"Internal other error", `{"Err":{"Internal":{"message":"disk error"}}}`, protocol.ErrorChasmUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct.write("fetch", tt.fetch)
			_, _, err := ct.client.OpenImage(context.Background(), id)
			wantCode(t, err, tt.want)
		})
	}

	t.Run("old bridge refuses ToolImage", func(t *testing.T) {
		old := newClientTest(t, func(c *Client) {
			c.cfg.DataDir = base
		})
		old.write("mode", "refuse ToolImage")
		old.start()
		old.connected()
		old.client.mu.Lock()
		old.client.index.toolImages.put(id, ref)
		old.client.mu.Unlock()
		_, _, err := old.client.OpenImage(context.Background(), id)
		wantCode(t, err, protocol.ErrorChasmUnavailable)
	})

	t.Run("ctx cancellation", func(t *testing.T) {
		ct.write("fetch", "silent")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err := ct.client.OpenImage(ctx, id)
		wantCode(t, err, protocol.ErrorChasmUnavailable)
	})
}
