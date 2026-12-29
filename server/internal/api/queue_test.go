package api

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
)

func dequeueAll(t *testing.T, q *writeQueue, n int) []string {
	t.Helper()
	var got []string
	for range n {
		data, ok := q.dequeue(context.Background())
		if !ok {
			t.Fatal("dequeue returned false unexpectedly")
		}
		got = append(got, string(data))
	}
	return got
}

func TestWriteQueuePriorityAndOrder(t *testing.T) {
	ctx := context.Background()
	q := newWriteQueue(8, 8)

	for _, s := range []string{"chat-1", "chat-2", "chat-3"} {
		if !q.enqueueChat(ctx, []byte(s)) {
			t.Fatalf("enqueueChat %s failed", s)
		}
	}
	// State messages coalesce to the latest.
	q.setAwake([]byte("awake-old"))
	q.setAwake([]byte("awake-new"))
	q.setUsage([]byte("usage-old"))
	q.setUsage([]byte("usage-new"))
	q.setAutomations([]byte("automations-old"))
	q.setAutomations([]byte("automations-new"))
	q.setAgents([]byte("agents-old"))
	q.setSetups([]byte("setups-old"))
	q.setSetups([]byte("setups-new"))
	q.setProjects([]byte("projects-old"))
	q.setProjects([]byte("projects-new"))
	q.setAgents([]byte("agents-new"))
	q.setChasm([]byte("chasm-old"))
	q.setChasm([]byte("chasm-new"))
	for _, s := range []string{"ok-1", "error-1"} {
		if !q.enqueueControl(ctx, []byte(s)) {
			t.Fatalf("enqueueControl %s failed", s)
		}
	}

	got := dequeueAll(t, q, 12)
	want := []string{"ok-1", "error-1", "chasm-new", "agents-new", "projects-new", "setups-new", "automations-new", "usage-new", "awake-new", "chat-1", "chat-2", "chat-3"}
	if !slices.Equal(got, want) {
		t.Fatalf("dequeue order = %v, want %v", got, want)
	}
}

func TestWriteQueueBackpressureDoesNotBlockControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newWriteQueue(4, 2)
		for _, s := range []string{"chat-1", "chat-2"} {
			if !q.enqueueChat(t.Context(), []byte(s)) {
				t.Fatalf("enqueueChat %s failed", s)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan bool, 1)
		enqueue := func(s string) {
			go func() { result <- q.enqueueChat(ctx, []byte(s)) }()
			synctest.Wait()
		}
		wantBlocked := func() {
			t.Helper()
			select {
			case ok := <-result:
				t.Fatalf("the enqueue did not wait for space, and returned %v", ok)
			default:
			}
		}

		enqueue("chat-3")
		wantBlocked()
		if !q.enqueueControl(t.Context(), []byte("ok")) {
			t.Fatal("control enqueue failed while the chat lane was full")
		}
		got := dequeueAll(t, q, 1)
		synctest.Wait()
		wantBlocked()

		got = append(got, dequeueAll(t, q, 1)...)
		if !<-result {
			t.Fatal("the enqueue failed after space came free")
		}

		enqueue("chat-4")
		wantBlocked()
		cancel()
		if <-result {
			t.Fatal("the enqueue worked after its context ended")
		}

		got = append(got, dequeueAll(t, q, 2)...)
		if want := []string{"ok", "chat-1", "chat-2", "chat-3"}; !slices.Equal(got, want) {
			t.Fatalf("dequeue order = %v, want %v", got, want)
		}
	})
}

func TestWriteQueueDequeueWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newWriteQueue(4, 4)
		got := make(chan string, 1)
		go func() {
			data, _ := q.dequeue(t.Context())
			got <- string(data)
		}()
		synctest.Wait()
		q.enqueueChat(t.Context(), []byte("chat"))
		if data := <-got; data != "chat" {
			t.Fatalf("dequeue = %q, want chat", data)
		}
	})
}

func TestWriteQueueClearChatPreservesControl(t *testing.T) {
	ctx := context.Background()
	q := newWriteQueue(4, 4)
	q.enqueueChat(ctx, []byte("stale-1"))
	q.enqueueChat(ctx, []byte("stale-2"))
	q.enqueueControl(ctx, []byte("ok"))

	q.clearChat()
	q.enqueueChat(ctx, []byte("chat"))

	if got, want := dequeueAll(t, q, 2), []string{"ok", "chat"}; !slices.Equal(got, want) {
		t.Fatalf("dequeue order = %v, want %v", got, want)
	}
}

func TestWriteQueueDequeueCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	q := newWriteQueue(4, 4)
	q.enqueueControl(ctx, []byte("ok"))
	cancel()

	if _, ok := q.dequeue(ctx); ok {
		t.Fatal("dequeue returned true on canceled context")
	}
}
