package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"rekku/internal/pair"
	"rekku/internal/protocol"
)

const (
	maxPairBodySize = 4 << 10
	pairTimeout     = 10 * time.Second
)

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(pairTimeout)); err != nil {
		slog.Warn("a pair request has no time limit", "err", err)
	}
	// A browser sends a cross-site POST without a preflight request only for
	// other types, so this stops a web page that wants to use up the wrong
	// codes.
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The Content-Type of a pair request must be application/json.",
		})
		return
	}

	var req protocol.PairRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPairBodySize))
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The body is not a valid pair request.",
		})
		return
	}

	d, token, err := s.store.Redeem(req.Code, req.DeviceName)
	if errors.Is(err, pair.ErrCodeInvalid) {
		writeJSON(w, http.StatusForbidden, protocol.HTTPError{
			Code:    protocol.ErrorPairCodeInvalid,
			Message: "The pairing code is wrong, used, or too old. Click the Rekku icon in the menu bar of your Mac, then Pair New Device…",
		})
		return
	}
	if err != nil {
		slog.Error("pairing failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	infoFrom(r.Context()).device = d.ID
	slog.Info("device paired", "device", d.ID, "name", d.Name)
	// The body holds the token, which no cache may keep.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, protocol.PairResponse{DeviceID: d.ID, Token: token})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode reply", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(data, '\n'))
}
