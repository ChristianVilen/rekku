package chasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // for image.DecodeConfig
	_ "image/png"  // for image.DecodeConfig
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"rekku/internal/atomicfile"
	"rekku/internal/protocol"
)

// Chasm's own app makes an image smaller until it is within these limits.
const (
	MaxImageBytes = 3_750_000
	maxImageEdge  = 1568
)

// maxPromptImages is the limit of the protocol. Chasm takes 20 attachments.
const maxPromptImages = 10

// ErrImageTooLarge means that an image has too many bytes or pixels.
var ErrImageTooLarge = badMessage(fmt.Sprintf("The image is too large. It can have %d bytes, and %d pixels on its longer side.", MaxImageBytes, maxImageEdge))

var errUnknownImage = &Error{Code: protocol.ErrorUnknownImage, Message: "The Mac does not have this image any more."}

var (
	// imageTypes are the types of the protocol, which are those of Chasm.
	imageTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}
	// uploadTypes maps the types that the phone can upload to the names of
	// their formats in the package image.
	uploadTypes = map[string]string{"image/jpeg": "jpeg", "image/png": "png"}

	imageID     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	channelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
)

// attachment is a file of a prompt in Chasm's form.
type attachment struct {
	Image imageAttachment
}

type imageAttachment struct {
	Blob      string `json:"blob"`
	MediaType string `json:"media_type"`
	Width     int64  `json:"width"`
	Height    int64  `json:"height"`
	Bytes     int64  `json:"bytes"`
}

func validImage(img protocol.Image) bool {
	return imageID.MatchString(img.Image) && slices.Contains(imageTypes, img.Type) &&
		img.Width > 0 && img.Height > 0 && img.Bytes > 0
}

// newAttachments converts the images of a prompt. It does not look at the
// store, so that a retry gives the same attachments.
func newAttachments(images []protocol.Image) ([]attachment, error) {
	if len(images) > maxPromptImages {
		return nil, badMessage(fmt.Sprintf("The prompt has more than %d images.", maxPromptImages))
	}
	var list []attachment
	for _, img := range images {
		if !validImage(img) {
			return nil, badMessage("An image of the prompt is not valid.")
		}
		list = append(list, attachment{imageAttachment{
			Blob: img.Image, MediaType: img.Type, Width: img.Width, Height: img.Height, Bytes: img.Bytes,
		}})
	}
	return list, nil
}

// imageOf reads an attachment. It reports false for one that is not an image
// of the protocol.
func imageOf(a variant) (protocol.Image, bool) {
	if a.name != "Image" {
		return protocol.Image{}, false
	}
	var body imageAttachment
	_ = decode(a.body, &body)
	img := protocol.Image{Image: body.Blob, Type: body.MediaType, Width: body.Width, Height: body.Height, Bytes: body.Bytes}
	return img, validImage(img)
}

// StoreImage puts a JPEG or PNG file into Chasm's attachment store, where a
// prompt can name it. mediaType is the type that the phone gave. An error for
// the phone is an *Error.
func (c *Client) StoreImage(data []byte, mediaType string) (protocol.Image, error) {
	if len(data) > MaxImageBytes {
		return protocol.Image{}, ErrImageTooLarge
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != uploadTypes[mediaType] || config.Width < 1 || config.Height < 1 {
		return protocol.Image{}, badMessage("The file is not a JPEG or PNG image of the type in Content-Type.")
	}
	if max(config.Width, config.Height) > maxImageEdge {
		return protocol.Image{}, ErrImageTooLarge
	}
	id, err := c.storeFile(data)
	if err != nil {
		return protocol.Image{}, err
	}
	return protocol.Image{
		Image: id, Type: mediaType, Width: int64(config.Width), Height: int64(config.Height), Bytes: int64(len(data)),
	}, nil
}

// OpenImage opens an image of the store or a tool call image and returns its
// media type. The caller must close the file. An error for the phone is an
// *Error.
func (c *Client) OpenImage(ctx context.Context, id string) (*os.File, string, error) {
	if !imageID.MatchString(id) {
		return nil, "", badMessage("The image ID is not valid.")
	}
	c.mu.Lock()
	ref, isTool := c.index.toolImages.get(id)
	c.mu.Unlock()
	if isTool {
		return c.openToolImage(ctx, ref)
	}
	dir, err := c.dataDir()
	if err != nil {
		return nil, "", err
	}
	return openImageFile(filepath.Join(storeDir(dir), id))
}

var toolImageTexts = fetchTexts{
	refused:     "The bridge to Chasm cannot read this image. Run `just chasm-bridge` on the Mac.",
	failedErr:   errUnknownImage,
	goneErr:     errUnknownImage,
	internalErr: unavailable("Chasm could not read this image."),
}

func (c *Client) openToolImage(ctx context.Context, ref toolImageRef) (*os.File, string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	result, err := c.fetch(ctx, func(id uint32) (json.RawMessage, error) {
		if err := c.connectedLocked(); err != nil {
			return nil, err
		}
		return FetchToolImage(id, ref.Session, ref.Item, ref.Index), nil
	})
	if err != nil {
		return nil, "", err
	}
	data, err := fetchedBody(result, "ToolImage", toolImageTexts, c.log)
	if err != nil {
		return nil, "", err
	}
	var img struct {
		Path string `json:"path"`
	}
	if decode(data, &img) != nil || img.Path == "" {
		c.log.skip("fetch", "ToolImage")
		return nil, "", errUnknownImage
	}
	dir, err := c.dataDir()
	if err != nil {
		return nil, "", err
	}
	safePath, ok := inSessionsDir(dir, img.Path)
	if !ok {
		return nil, "", errUnknownImage
	}
	return openImageFile(safePath)
}

// inSessionsDir verifies path is absolute and its parent directory stays inside
// <dataDir>/sessions after symlink resolution (handles macOS /var -> /private/var).
// The final path component is left unresolved so openRegular's O_NOFOLLOW rejects symlinks.
func inSessionsDir(dataDir, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	sessionsRoot, err := filepath.EvalSymlinks(filepath.Join(dataDir, "sessions"))
	if err != nil {
		return "", false
	}
	clean := filepath.Clean(path)
	dir, base := filepath.Dir(clean), filepath.Base(clean)
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return "", false
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(sessionsRoot, resolvedDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(resolvedDir, base), true
}

func openImageFile(path string) (*os.File, string, error) {
	f, _, err := openRegular(path, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotRegular) {
		return nil, "", errUnknownImage
	}
	if err != nil {
		return nil, "", err
	}
	mediaType, err := typeOf(f)
	if err != nil {
		f.Close()
		return nil, "", err
	}
	// Chasm keeps pasted text in the same store, and a tool path may not be an image.
	if !slices.Contains(imageTypes, mediaType) {
		f.Close()
		return nil, "", errUnknownImage
	}
	return f, mediaType, nil
}

// typeOf detects the media type of a file and goes back to its start.
func typeOf(f *os.File) (string, error) {
	head := make([]byte, 512) // as much as DetectContentType looks at
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return http.DetectContentType(head[:n]), nil
}

// The rest of this file follows attachments.rs and channel.rs of the crate
// chasm-core. Chasm names each file by the SHA-256 of its content and never
// changes it. chasmd deletes a file that no prompt or draft names when its
// modification time is too old.

// dataDir returns the data folder of the client's channel. On macOS, only HOME
// moves it.
func (c *Client) dataDir() (string, error) {
	// The name becomes a part of a path.
	if !channelName.MatchString(c.cfg.Channel) {
		return "", &Error{Code: protocol.ErrorServer, Message: "The name of the Chasm channel is not valid."}
	}
	base := c.cfg.DataDir
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, "Library", "Application Support", "chasm")
	}
	return filepath.Join(base, c.cfg.Channel), nil
}

func storeDir(dataDir string) string {
	return filepath.Join(dataDir, "attachments")
}

// storeFile puts data into the store and returns its ID.
func (c *Client) storeFile(data []byte) (string, error) {
	dataDir, err := c.dataDir()
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(dataDir); err != nil || !info.IsDir() {
		return "", &Error{Code: protocol.ErrorServer, Message: "The data folder of Chasm is not on this Mac."}
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	dir := storeDir(dataDir)
	path := filepath.Join(dir, id)
	if kept, err := refresh(path, data); err == nil && kept {
		return id, nil
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return id, atomicfile.Write(path, data)
}

// refresh gives the file at path the current modification time. It reports
// false if the file does not hold data, or is not there any more.
func refresh(path string, data []byte) (bool, error) {
	// Writable, as Chasm opens it. A file that cannot be opened so is replaced.
	f, info, err := openRegular(path, os.O_RDWR)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if info.Size() != int64(len(data)) {
		return false, nil
	}
	have, err := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	if err != nil || !bytes.Equal(have, data) {
		return false, err
	}
	// os.Chtimes takes a path, which can name another file by now.
	now := syscall.NsecToTimeval(time.Now().UnixNano())
	if err := syscall.Futimes(int(f.Fd()), []syscall.Timeval{now, now}); err != nil {
		return false, err
	}
	// chasmd moves an old file aside before it deletes it. If it did that
	// since openRegular, the caller must write the file again.
	at, err := os.Lstat(path)
	return err == nil && os.SameFile(info, at), err
}

var errNotRegular = errors.New("not a regular file")

// openRegular opens a file, but not a symbolic link or a folder.
func openRegular(path string, flag int) (*os.File, fs.FileInfo, error) {
	// Without O_NONBLOCK, a named pipe would block here.
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, nil, errNotRegular
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}
