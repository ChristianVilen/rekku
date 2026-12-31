package api

import (
	"context"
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

const (
	actionTimeout = 10 * time.Second
	maxActionText = 4 << 10
	maxAnswers    = 20
)

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	release, ok := s.acquireActionSlot()
	if !ok {
		writeJSON(w, http.StatusTooManyRequests, protocol.HTTPError{
			Code:    protocol.ErrorChasmUnavailable,
			Message: "Too many actions at once.",
		})
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), actionTimeout)
	defer cancel()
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

	agent, kind, errMsg := s.hub.classifyLockScreenAction(msg)
	if errMsg != "" {
		writeJSON(w, http.StatusBadRequest, protocol.HTTPError{
			Code:    protocol.ErrorBadMessage,
			Message: errMsg,
		})
		return
	}

	d, _ := DeviceFrom(ctx)
	if err := s.store.RecordActivity(d.ID); err != nil {
		slog.Warn("action activity save failed", "device", d.ID, "err", err)
	}
	s.hub.noteDeviceActivity(d.ID)
	if _, err := s.hub.runAction(ctx, d.ID, "http", agent, kind, msg); err != nil {
		writeActionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) classifyLockScreenAction(msg protocol.ClientMessage) (agent, kind, errMsg string) {
	switch m := msg.(type) {
	case protocol.Approve:
		if m.Always {
			return "", "", "Always approve is not allowed from the lock screen."
		}
		return m.Agent, "approve", ""
	case protocol.Deny:
		if len(m.Reason) > maxActionText {
			return "", "", "The reason is longer than 4 KiB."
		}
		return m.Agent, "deny", ""
	case protocol.Answer:
		if len(m.Answers) == 0 || len(m.Answers) > maxAnswers {
			return "", "", "The number of answers is not allowed."
		}
		for _, a := range m.Answers {
			if len(a.Text) > maxActionText {
				return "", "", "An answer is longer than 4 KiB."
			}
			if len(a.Labels) > maxAnswers {
				return "", "", "The number of labels is not allowed."
			}
			for _, label := range a.Labels {
				if len(label) > maxActionText {
					return "", "", "A label is longer than 4 KiB."
				}
			}
		}
		return m.Agent, "answer", ""
	case protocol.Prompt:
		if len(m.Images) > 0 || len(m.Files) > 0 {
			return "", "", "Images and files are not allowed from the lock screen."
		}
		_, agent, kind, errMsg := h.classifyAction(msg)
		return agent, kind, errMsg
	default:
		return "", "", "This action is not allowed from the lock screen."
	}
}

func (h *Hub) classifyAction(msg protocol.ClientMessage) (id int64, agent, kind, errMsg string) {
	switch m := msg.(type) {
	case protocol.Prompt:
		if strings.TrimSpace(m.Text) == "" && len(m.Images) == 0 && len(m.Files) == 0 {
			return m.ID, "", "", "The prompt is empty."
		}
		if len(m.Text) > maxPrompt {
			return m.ID, "", "", "The prompt is longer than 256 KiB."
		}
		return m.ID, m.Agent, "prompt", ""
	case protocol.SaveDraft:
		if len(m.Text) > maxPrompt {
			return m.ID, "", "", "The draft is longer than 256 KiB."
		}
		return m.ID, m.Agent, "saveDraft", ""
	case protocol.FinishEdit:
		if len(m.Text) > maxPrompt {
			return m.ID, "", "", "The prompt is longer than 256 KiB."
		}
		return m.ID, m.Agent, "finishEdit", ""
	case protocol.CancelEdit:
		return m.ID, m.Agent, "cancelEdit", ""
	case protocol.QueuedChange:
		return m.ID, m.Agent, "queued", ""
	case protocol.Approve:
		return m.ID, m.Agent, "approve", ""
	case protocol.Deny:
		return m.ID, m.Agent, "deny", ""
	case protocol.Answer:
		return m.ID, m.Agent, "answer", ""
	case protocol.Interrupt:
		return m.ID, m.Agent, "interrupt", ""
	case protocol.MarkSeen:
		return m.ID, m.Agent, "markSeen", ""
	case protocol.MarkAutomationSeen:
		return m.ID, "", "markAutomationSeen", ""
	case protocol.Snooze:
		return m.ID, m.Agent, "snooze", ""
	case protocol.Wake:
		return m.ID, m.Agent, "wake", ""
	case protocol.Archive:
		return m.ID, m.Agent, "archive", ""
	case protocol.Unarchive:
		return m.ID, m.Agent, "unarchive", ""
	case protocol.RestoreChat:
		return m.ID, m.Agent, "restoreChat", ""
	case protocol.ContinueChat:
		return m.ID, "", "continueChat", ""
	case protocol.HandOver:
		return m.ID, m.Agent, "handOver", ""
	case protocol.Rename:
		return m.ID, m.Agent, "rename", ""
	case protocol.SetModel:
		return m.ID, m.Agent, "setModel", ""
	case protocol.SetEffort:
		return m.ID, m.Agent, "setEffort", ""
	case protocol.SetMode:
		return m.ID, m.Agent, "setMode", ""
	case protocol.StopTask:
		return m.ID, m.Agent, "stopTask", ""
	case protocol.NewAgent:
		if len(m.Text) > maxPrompt {
			return m.ID, "", "", "The prompt is longer than 256 KiB."
		}
		return m.ID, "", "newAgent", ""
	case protocol.SetupChange:
		return m.ID, h.setupAgent(m.Setup), "setup", ""
	default:
		return 0, "", "", "The message is not an action."
	}
}

// runAction returns the answer for the phone, without its Re.
func (h *Hub) runAction(ctx context.Context, device, transport, agent, kind string, msg protocol.ClientMessage) (protocol.OK, error) {
	act := h.act
	if act == nil {
		act = h.chasm.Act
	}
	// Never log prompt, answer, reason text, or raw provider error strings.
	attrs := []any{"device", device, "agent", agent, "kind", kind, "transport", transport}
	ok, err := act(ctx, msg)
	if err != nil {
		code, _ := unwrapActionError(err)
		slog.Warn("action", append(attrs, "code", code)...)
		return protocol.OK{}, err
	}
	attrs = append(attrs, "result", "ok")
	switch m := msg.(type) {
	case protocol.SaveDraft:
		// The phone does this by itself after each pause in typing, and when
		// the owner leaves the chat. So it must not cancel a push of the agent.
		slog.Debug("action", attrs...)
		return ok, nil
	case protocol.MarkAutomationSeen:
		h.noteAutomationInteraction(m.Run)
	default:
		h.noteInteraction(agent, answeredRequest(msg))
	}
	slog.Info("action", attrs...)
	return ok, nil
}

// answeredRequest returns the request that msg answers, or "".
func answeredRequest(msg protocol.ClientMessage) string {
	switch m := msg.(type) {
	case protocol.Approve:
		return m.Request
	case protocol.Deny:
		return m.Request
	case protocol.Answer:
		return m.Request
	default:
		return ""
	}
}

func unwrapActionError(err error) (protocol.ErrorCode, string) {
	var failure *chasm.Error
	if errors.As(err, &failure) {
		return failure.Code, failure.Message
	}
	return protocol.ErrorChasmUnavailable, "The server could not reach Chasm."
}

func safeActionErrorMessage(failure *chasm.Error) string {
	if failure == nil {
		return "The server could not reach Chasm."
	}
	switch failure.Code {
	case protocol.ErrorBadMessage,
		protocol.ErrorUnknownAgent,
		protocol.ErrorUnknownProject,
		protocol.ErrorOutdated,
		protocol.ErrorDraftConflict,
		protocol.ErrorChasmUnavailable:
		return failure.Message
	case protocol.ErrorRejected:
		if !failure.Raw && strings.TrimSpace(failure.Message) != "" {
			return failure.Message
		}
		return "Chasm rejected this action."
	default:
		return "The server could not complete this action."
	}
}

func writeActionError(w http.ResponseWriter, err error) {
	var failure *chasm.Error
	code := protocol.ErrorChasmUnavailable
	if errors.As(err, &failure) {
		code = failure.Code
	} else {
		failure = nil
	}
	status := http.StatusInternalServerError
	switch code {
	case protocol.ErrorBadMessage:
		status = http.StatusBadRequest
	case protocol.ErrorUnknownAgent, protocol.ErrorUnknownProject:
		status = http.StatusNotFound
	case protocol.ErrorOutdated, protocol.ErrorDraftConflict:
		status = http.StatusConflict
	case protocol.ErrorRejected:
		status = http.StatusUnprocessableEntity
	case protocol.ErrorChasmUnavailable:
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, protocol.HTTPError{
		Code:    code,
		Message: safeActionErrorMessage(failure),
	})
}
