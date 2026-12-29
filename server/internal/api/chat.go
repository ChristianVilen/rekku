package api

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

const (
	// maxPrompt is the most bytes of prompt text.
	maxPrompt = 256 << 10
	// maxItemCount is the most items that openChat can ask for.
	maxItemCount = 200
	// maxRequests is how many requests to Chasm can run at once.
	maxRequests = 16
)

// openChat is the chat that the connection follows, with the goroutine that
// moves its messages to the writer.
type openChat struct {
	*chasm.Chat
	cancel context.CancelFunc
	done   chan struct{}
	// answering keeps the pump back while loadOlderReq queues its ok, which
	// must go out before chatOlder.
	answering sync.Mutex
}

func (c *conn) openChatReq(m protocol.OpenChat) {
	if m.Count < 1 || m.Count > maxItemCount {
		c.replyError(&m.ID, protocol.ErrorBadMessage, "The number of items must be between 1 and 200.")
		return
	}
	c.closeChat()
	chat, err := c.hub.chasm.OpenChat(m.Agent, m.Count)
	if err != nil {
		c.replyFailure(m.ID, err)
		return
	}
	// ok goes first, because the pump starts after it and the writer
	// prefers answers.
	c.replyOK(m.ID)
	ctx, cancel := context.WithCancel(c.ctx)
	open := &openChat{Chat: chat, cancel: cancel, done: make(chan struct{})}
	c.chat = open
	go func() {
		defer close(open.done)
		c.pump(ctx, open)
	}()
}

// pump moves the messages of the chat to the writer until the chat ends.
func (c *conn) pump(ctx context.Context, chat *openChat) {
	for {
		msg, err := chat.Next(ctx)
		if err != nil {
			var failure *chasm.Error
			if errors.As(err, &failure) {
				c.replyError(nil, failure.Code, failure.Message)
			}
			return
		}
		data := mustEncode(msg)
		// Not held during enqueueChat, which can wait for a slow phone.
		chat.answering.Lock()
		chat.answering.Unlock() //lint:ignore SA2001 waits for loadOlderReq
		if !c.queue.enqueueChat(ctx, data) {
			return
		}
	}
}

// closeChat closes the open chat, if there is one. After that, the phone gets
// no more messages of it.
func (c *conn) closeChat() {
	if c.chat == nil {
		return
	}
	c.chat.cancel()
	<-c.chat.done
	c.chat.Close()
	c.chat = nil
	c.queue.clearChat()
}

func (c *conn) closeChatReq(m protocol.CloseChat) {
	c.closeChat()
	c.replyOK(m.ID)
}

func (c *conn) loadOlderReq(m protocol.LoadOlder) {
	if c.chat == nil {
		c.replyError(&m.ID, protocol.ErrorNoOpenChat, "No chat is open.")
		return
	}
	c.chat.answering.Lock()
	defer c.chat.answering.Unlock()
	if err := c.chat.LoadOlder(); err != nil {
		c.replyFailure(m.ID, err)
		return
	}
	c.replyOK(m.ID)
}

func (c *conn) openItemReq(m protocol.OpenItem) {
	if c.chat == nil {
		c.replyError(&m.ID, protocol.ErrorNoOpenChat, "No chat is open.")
		return
	}
	chat := c.chat.Chat
	c.background(func() {
		sections, cut, err := chat.OpenItem(c.ctx, m.Item)
		if err != nil {
			c.replyFailure(m.ID, err)
			return
		}
		c.send(protocol.ItemDetail{Re: m.ID, Item: m.Item, Sections: sections, Cut: cut})
		c.replyOK(m.ID)
	})
}

func (c *conn) prompt(m protocol.Prompt) {
	if strings.TrimSpace(m.Text) == "" && len(m.Images) == 0 {
		c.replyError(&m.ID, protocol.ErrorBadMessage, "The prompt is empty.")
		return
	}
	if !c.promptFits(m.ID, m.Text) {
		return
	}
	// The phone keeps the prompts of an agent in order: it sends the next one
	// only after the answer to the one before.
	c.background(func() { c.act(m.ID, m.Agent, "prompt", m) })
}

// newAgent leaves the other checks of the message to the client.
func (c *conn) newAgent(m protocol.NewAgent) {
	if c.promptFits(m.ID, m.Text) {
		c.background(func() { c.act(m.ID, "", "newAgent", m) })
	}
}

// promptFits answers the request with an error if text is too long.
func (c *conn) promptFits(id int64, text string) bool {
	if len(text) > maxPrompt {
		c.replyError(&id, protocol.ErrorBadMessage, "The prompt is longer than 256 KiB.")
		return false
	}
	return true
}

// background runs f on a goroutine, because Chasm can take seconds to answer.
// It waits while maxRequests of them run.
func (c *conn) background(f func()) {
	select {
	case c.requests <- struct{}{}:
	case <-c.ctx.Done():
		return
	}
	c.wg.Go(func() {
		defer func() { <-c.requests }()
		f()
	})
}

// act runs an action and answers the phone. The log never has the text of a
// prompt or an answer.
func (c *conn) act(id int64, agent, kind string, m protocol.ClientMessage) {
	attrs := []any{"device", c.device, "agent", agent, "kind", kind}
	if err := c.hub.chasm.Act(c.ctx, m); err != nil {
		slog.Warn("action", append(attrs, "err", err)...)
		c.replyFailure(id, err)
		return
	}
	slog.Info("action", append(attrs, "result", "ok")...)
	if seen, ok := m.(protocol.MarkAutomationSeen); ok {
		c.hub.noteAutomationInteraction(seen.Run)
	} else {
		c.hub.noteInteraction(agent)
	}
	c.replyOK(id)
}

// replyFailure answers a request that Chasm did not do.
func (c *conn) replyFailure(id int64, err error) {
	var failure *chasm.Error
	if errors.As(err, &failure) {
		c.replyError(&id, failure.Code, failure.Message)
		return
	}
	c.replyError(&id, protocol.ErrorChasmUnavailable, "The server could not reach Chasm.")
}
