package chasm

import (
	"context"
	"time"

	"rekku/internal/protocol"
)

// Chat is one open chat of one phone. Next gives its messages.
type Chat struct {
	client *Client
	agent  string
	count  int
	// ready has a value when Next can have a new message.
	ready chan struct{}
	done  chan struct{}

	// client.mu guards these.
	view       *chatView
	timelineID uint32
	liveID     uint32
	ended      error // why the chat has ended, or nil
}

// OpenChat follows the chat of an agent, from its newest count items on. The
// caller must close the chat.
func (c *Client) OpenChat(agent string, count int) (*Chat, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.readyLocked(agent); err != nil {
		return nil, err
	}
	chat := &Chat{
		client: c,
		agent:  agent,
		count:  count,
		ready:  make(chan struct{}, 1),
		done:   make(chan struct{}),
		view:   newChatView(agent, c.log, c.index),
	}
	c.chats[chat] = struct{}{}
	c.followLocked(chat)
	return chat, nil
}

// followLocked subscribes the topics of the chat in the current process.
func (c *Client) followLocked(chat *Chat) {
	follow := func(topic any, take func(variant)) uint32 {
		return c.subscribeLocked(topic, subscription{
			apply: func(msg variant) bool {
				take(msg)
				if chat.view.loadMore() {
					c.proc.send(LoadOlder(chat.timelineID))
				}
				chat.signal()
				return false
			},
			refused: func() { chat.endLocked(errRefused) },
		})
	}
	chat.timelineID = follow(TimelineTopic(chat.agent, chat.count), chat.view.timeline)
	chat.liveID = follow(LiveTopic(chat.agent), chat.view.live)
}

func (chat *Chat) signal() {
	select {
	case chat.ready <- struct{}{}:
	default:
	}
}

func (chat *Chat) Close() {
	c := chat.client
	c.mu.Lock()
	defer c.mu.Unlock()
	chat.endLocked(ErrChatClosed)
}

func (chat *Chat) endLocked(reason error) {
	if chat.ended != nil {
		return
	}
	c := chat.client
	chat.ended = reason
	close(chat.done)
	delete(c.chats, chat)
	c.unsubscribeLocked(chat.timelineID)
	c.unsubscribeLocked(chat.liveID)
}

// Next waits for the next message for the phone. Only one goroutine may call
// it. It fails when ctx ends or the chat is closed, and with an *Error for the
// phone when the bridge refuses the chat.
func (chat *Chat) Next(ctx context.Context) (protocol.ServerMessage, error) {
	c := chat.client
	for {
		c.mu.Lock()
		if err := chat.ended; err != nil {
			c.mu.Unlock()
			return nil, err
		}
		msg, wait := chat.view.next(time.Now())
		c.mu.Unlock()
		if msg != nil {
			return msg, nil
		}
		var later <-chan time.Time
		if wait > 0 {
			later = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-chat.done:
		case <-chat.ready:
		case <-later:
		}
	}
}

// LoadOlder makes Next give a chatOlder message, with one page of rows or, if
// it can, with all from the position until on.
func (chat *Chat) LoadOlder(until *int64) error {
	c := chat.client
	c.mu.Lock()
	defer c.mu.Unlock()
	if chat.ended != nil {
		return chat.ended
	}
	if err := c.readyLocked(chat.agent); err != nil {
		return err
	}
	if chat.view.requestOlder(until) {
		c.proc.send(LoadOlder(chat.timelineID))
	}
	chat.signal()
	return nil
}

// OpenItem returns the content of an item, and whether a part of it is left
// out.
func (chat *Chat) OpenItem(ctx context.Context, item string) ([]protocol.Section, bool, error) {
	c := chat.client
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	c.mu.Lock()
	found := chat.view.rows[item]
	if found == nil {
		c.mu.Unlock()
		return nil, false, &Error{Code: protocol.ErrorUnknownItem, Message: "This item is not in the chat any more."}
	}
	r := *found
	c.mu.Unlock()
	return r.detail(ctx, func(ctx context.Context, offset, limit int) (string, int, error) {
		return c.fetchContent(ctx, chat.agent, item, offset, limit)
	})
}
