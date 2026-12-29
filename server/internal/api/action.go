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
	if err := s.hub.runAction(ctx, s.act, d.ID, "http", agent, kind, msg); err != nil {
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
		}
		return m.Agent, "answer", ""
	case protocol.Prompt:
		return h.classifyAction(msg)
	default:
		return "", "", "This action is not allowed from the lock screen."
	}
}

func (h *Hub) classifyAction(msg protocol.ClientMessage) (agent, kind, errMsg string) {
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
		return h.setupAgent(m.Setup), "setup", ""
	default:
		return "", "", "The message is not an action."
	}
}

func (h *Hub) runAction(ctx context.Context, act func(context.Context, protocol.ClientMessage) error, device, transport, agent, kind string, msg protocol.ClientMessage) error {
	if act == nil {
		act = h.chasm.Act
	}
	// Never log prompt, answer, reason text, or raw provider error strings.
	attrs := []any{"device", device, "agent", agent, "kind", kind, "transport", transport}
	if err := act(ctx, msg); err != nil {
		code, _ := unwrapActionError(err)
		slog.Warn("action", append(attrs, "code", code)...)
		return err
	}
	slog.Info("action", append(attrs, "result", "ok")...)
	if seen, ok := msg.(protocol.MarkAutomationSeen); ok {
		h.noteAutomationInteraction(seen.Run)
	} else {
		h.noteInteraction(agent)
	}
	return nil
}

func unwrapActionError(err error) (protocol.ErrorCode, string) {
	var failure *chasm.Error
	if errors.As(err, &failure) {
		return failure.Code, failure.Message
	}
	return protocol.ErrorChasmUnavailable, "The server could not reach Chasm."
}

var safeRejectedMessages = map[string]bool{
	"This question has multiple parts. Open Rekku to answer it.":                        true,
	"The agent cannot take this now. Try again.":                                        true,
	"The agent waits on a request that only the Mac can answer.":                        true,
	"This agent cannot do this.":                                                        true,
	"Chasm already has another action with this ID. Try again.":                         true,
	"Chasm works on this worktree now. Try again later.":                                true,
	"This project has no profile yet. Choose one in Chasm on the Mac.":                  true,
	"The agent is busy with a turn, a request, or a prompt. Try again when it is idle.": true,
	"The agent does not offer this model.":                                              true,
	"The model of the agent does not offer this effort.":                                true,
	"This agent does not have this mode.":                                               true,
	"This agent cannot stop one task.":                                                  true,
	"This setup cannot do this.":                                                        true,
}

func safeActionErrorMessage(code protocol.ErrorCode, msg string) string {
	switch code {
	case protocol.ErrorBadMessage,
		protocol.ErrorUnknownAgent,
		protocol.ErrorUnknownProject,
		protocol.ErrorOutdated,
		protocol.ErrorChasmUnavailable:
		return msg
	case protocol.ErrorRejected:
		if safeRejectedMessages[msg] {
			return msg
		}
		return "Chasm rejected this action."
	default:
		return "The server could not complete this action."
	}
}

func writeActionError(w http.ResponseWriter, err error) {
	code, msg := unwrapActionError(err)
	status := http.StatusInternalServerError
	switch code {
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
		Code:    code,
		Message: safeActionErrorMessage(code, msg),
	})
}
