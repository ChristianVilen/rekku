package api

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

const actionTimeout = 10 * time.Second

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(actionTimeout)); err != nil {
		slog.Warn("an action request has no time limit", "err", err)
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The Content-Type of an action request must be application/json.",
		})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, readLimit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The action body is too large.",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The body is not a valid action.",
		})
		return
	}

	msg, err := protocol.DecodeClient(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: "The body is not a valid action.",
		})
		return
	}

	agent, kind, errMsg := s.classifyAction(msg)
	if errMsg != "" {
		writeJSON(w, http.StatusBadRequest, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: errMsg,
		})
		return
	}

	d, _ := DeviceFrom(r.Context())
	// Never log prompt, answer, or reason text.
	attrs := []any{"device", d.ID, "agent", agent, "kind", kind, "transport", "http"}
	act := s.act
	if act == nil {
		act = s.hub.chasm.Act
	}
	if err := act(r.Context(), msg); err != nil {
		slog.Warn("action", append(attrs, "err", err)...)
		writeActionError(w, err)
		return
	}
	slog.Info("action", append(attrs, "result", "ok")...)
	if seen, ok := msg.(protocol.MarkAutomationSeen); ok {
		s.hub.noteAutomationInteraction(seen.Run)
	} else {
		s.hub.noteInteraction(agent)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) classifyAction(msg protocol.ClientMessage) (agent, kind, errMsg string) {
	switch m := msg.(type) {
	case protocol.Prompt:
		if strings.TrimSpace(m.Text) == "" && len(m.Images) == 0 {
			return "", "", "The prompt is empty."
		}
		if len(m.Text) > maxPrompt {
			return "", "", "The prompt is longer than 256 KiB."
		}
		return m.Agent, "prompt", ""
	case protocol.QueuedChange:
		return m.Agent, "queued", ""
	case protocol.Approve:
		return m.Agent, "approve", ""
	case protocol.Deny:
		return m.Agent, "deny", ""
	case protocol.Answer:
		return m.Agent, "answer", ""
	case protocol.Interrupt:
		return m.Agent, "interrupt", ""
	case protocol.MarkSeen:
		return m.Agent, "markSeen", ""
	case protocol.MarkAutomationSeen:
		return "", "markAutomationSeen", ""
	case protocol.Snooze:
		return m.Agent, "snooze", ""
	case protocol.Wake:
		return m.Agent, "wake", ""
	case protocol.Archive:
		return m.Agent, "archive", ""
	case protocol.Unarchive:
		return m.Agent, "unarchive", ""
	case protocol.Rename:
		return m.Agent, "rename", ""
	case protocol.SetModel:
		return m.Agent, "setModel", ""
	case protocol.SetEffort:
		return m.Agent, "setEffort", ""
	case protocol.SetMode:
		return m.Agent, "setMode", ""
	case protocol.StopTask:
		return m.Agent, "stopTask", ""
	case protocol.NewAgent:
		if len(m.Text) > maxPrompt {
			return "", "", "The prompt is longer than 256 KiB."
		}
		return "", "newAgent", ""
	case protocol.SetupChange:
		return s.hub.setupAgent(m.Setup), "setup", ""
	default:
		return "", "", "The message is not an action."
	}
}

func writeActionError(w http.ResponseWriter, err error) {
	var failure *chasm.Error
	if !errors.As(err, &failure) {
		writeJSON(w, http.StatusServiceUnavailable, protocol.HTTPError{
			Code:    protocol.ErrorChasmUnavailable,
			Message: "The server could not reach Chasm.",
		})
		return
	}
	status := http.StatusInternalServerError
	switch failure.Code {
	case protocol.ErrorBadMessage:
		status = http.StatusBadRequest
	case protocol.ErrorUnknownAgent, protocol.ErrorUnknownProject:
		status = http.StatusNotFound
	case protocol.ErrorOutdated:
		status = http.StatusConflict
	case protocol.ErrorRejected:
		status = http.StatusUnprocessableEntity
	case protocol.ErrorChasmUnavailable:
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, protocol.HTTPError{
		Code:    failure.Code,
		Message: failure.Message,
	})
}
