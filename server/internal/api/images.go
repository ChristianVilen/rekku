package api

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

// uploadTimeout lets a phone send the largest image at 32 KB/s.
const uploadTimeout = 2 * time.Minute

func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTimeout)); err != nil {
		slog.Warn("an image upload has no time limit", "err", err)
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chasm.MaxImageBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeImageError(w, chasm.ErrImageTooLarge)
		return
	}
	if err != nil {
		writeImageError(w, &chasm.Error{Code: protocol.ErrorBadMessage, Message: "The server did not get the whole image."})
		return
	}
	// A header that cannot be parsed gives an empty type, which StoreImage
	// refuses.
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	img, err := s.hub.chasm.StoreImage(data, mediaType)
	if err != nil {
		writeImageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, img)
}

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	f, mediaType, err := s.hub.chasm.OpenImage(r.Context(), r.PathValue("image"))
	if err != nil {
		writeImageError(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", mediaType)
	h.Set("X-Content-Type-Options", "nosniff")
	// Prompt attachments are content-addressed and Chasm's tool image copies are write-once.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func writeImageError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	body := protocol.HTTPError{Code: protocol.ErrorServer, Message: "The server could not read or save the image."}
	var failure *chasm.Error
	if errors.As(err, &failure) {
		body = protocol.HTTPError{Code: failure.Code, Message: failure.Message}
		switch {
		case errors.Is(err, chasm.ErrImageTooLarge):
			status = http.StatusRequestEntityTooLarge
		case failure.Code == protocol.ErrorBadMessage:
			status = http.StatusBadRequest
		case failure.Code == protocol.ErrorUnknownImage:
			status = http.StatusNotFound
		case failure.Code == protocol.ErrorChasmUnavailable:
			status = http.StatusServiceUnavailable
		}
	}
	if status == http.StatusInternalServerError {
		slog.Error("image request failed", "err", err)
	}
	writeJSON(w, status, body)
}
