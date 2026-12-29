package api

import (
	"context"
	"sync"
)

const (
	// controlQueue holds the answers to requests separately from chat
	// messages, so an answer never waits behind them.
	controlQueue = 64
	// chatQueue is small, so that a slow phone soon stops the pump. The
	// chat then joins its changes, and the phone gets only the latest.
	chatQueue = 8
)

// writeQueue holds outbound messages for one connection and dequeues them in
// strict priority order: answers to requests, then latest-wins state (chasm,
// agents, projects, setups, automations, usage, awake), then chat messages.
// Answers and chat messages keep their own order. The two lanes are not
// channels, because one lock over all of them guarantees that an answer goes
// out before a chat message that was queued after it.
type writeQueue struct {
	mu           sync.Mutex
	control      [][]byte
	controlCap   int
	chasm        []byte
	agents       []byte
	projects     []byte
	setups       []byte
	automations  []byte
	usage        []byte
	awake        []byte
	chat         [][]byte
	chatCap      int
	notify       chan struct{}
	controlSpace chan struct{}
	chatSpace    chan struct{}
}

func newWriteQueue(controlCap, chatCap int) *writeQueue {
	return &writeQueue{
		control:      make([][]byte, 0, controlCap),
		controlCap:   controlCap,
		chat:         make([][]byte, 0, chatCap),
		chatCap:      chatCap,
		notify:       make(chan struct{}, 1),
		controlSpace: make(chan struct{}, 1),
		chatSpace:    make(chan struct{}, 1),
	}
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func popFront(s [][]byte) ([]byte, [][]byte) {
	m := s[0]
	copy(s, s[1:])
	s[len(s)-1] = nil
	return m, s[:len(s)-1]
}

// enqueueControl queues an answer for the writer. It waits while the control
// lane is full, and reports false if ctx ends first.
func (q *writeQueue) enqueueControl(ctx context.Context, data []byte) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		q.mu.Lock()
		if len(q.control) < q.controlCap {
			q.control = append(q.control, data)
			hasMoreSpace := len(q.control) < q.controlCap
			q.mu.Unlock()
			signal(q.notify)
			if hasMoreSpace {
				signal(q.controlSpace)
			}
			return true
		}
		q.mu.Unlock()

		select {
		case <-ctx.Done():
			return false
		case <-q.controlSpace:
		}
	}
}

// enqueueChat queues a chat message for the writer. It waits while the chat
// lane is full, and reports false if ctx ends first.
func (q *writeQueue) enqueueChat(ctx context.Context, data []byte) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		q.mu.Lock()
		if len(q.chat) < q.chatCap {
			q.chat = append(q.chat, data)
			q.mu.Unlock()
			signal(q.notify)
			return true
		}
		q.mu.Unlock()

		select {
		case <-ctx.Done():
			return false
		case <-q.chatSpace:
		}
	}
}

// clearChat drops the chat messages that wait. The caller must first stop
// what queues them.
func (q *writeQueue) clearChat() {
	q.mu.Lock()
	clear(q.chat)
	q.chat = q.chat[:0]
	q.mu.Unlock()
	signal(q.chatSpace)
}

func (q *writeQueue) setChasm(data []byte)       { q.set(&q.chasm, data) }
func (q *writeQueue) setAgents(data []byte)      { q.set(&q.agents, data) }
func (q *writeQueue) setProjects(data []byte)    { q.set(&q.projects, data) }
func (q *writeQueue) setSetups(data []byte)      { q.set(&q.setups, data) }
func (q *writeQueue) setAutomations(data []byte) { q.set(&q.automations, data) }
func (q *writeQueue) setUsage(data []byte)       { q.set(&q.usage, data) }
func (q *writeQueue) setAwake(data []byte)       { q.set(&q.awake, data) }

func (q *writeQueue) set(slot *[]byte, data []byte) {
	q.mu.Lock()
	*slot = data
	q.mu.Unlock()
	signal(q.notify)
}

// takeState returns the next state message, or false when none is waiting.
func (q *writeQueue) takeState() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.takeStateLocked()
}

func (q *writeQueue) takeStateLocked() ([]byte, bool) {
	for _, slot := range []*[]byte{&q.chasm, &q.agents, &q.projects, &q.setups, &q.automations, &q.usage, &q.awake} {
		if data := *slot; data != nil {
			*slot = nil
			return data, true
		}
	}
	return nil, false
}

// dequeue returns the next message to write, or false when ctx ends.
func (q *writeQueue) dequeue(ctx context.Context) ([]byte, bool) {
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		q.mu.Lock()
		if len(q.control) > 0 {
			var data []byte
			data, q.control = popFront(q.control)
			q.mu.Unlock()
			signal(q.controlSpace)
			return data, true
		}
		if data, ok := q.takeStateLocked(); ok {
			q.mu.Unlock()
			return data, true
		}
		if len(q.chat) > 0 {
			var data []byte
			data, q.chat = popFront(q.chat)
			q.mu.Unlock()
			signal(q.chatSpace)
			return data, true
		}
		q.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, false
		case <-q.notify:
		}
	}
}
