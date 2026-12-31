package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

func (r *recorder) index() error {
	if err := r.send(chasm.Subscribe(indexSub, chasm.IndexTopic())); err != nil {
		return err
	}
	_, err := r.wait("index", isSnapshot(indexSub, "Index"))
	return err
}

func (r *recorder) session(harness string, tail int) func() error {
	return func() error {
		if err := r.index(); err != nil {
			return err
		}
		action := object{"cwd": r.repo, "harness": harness}
		if harness == "Agy" {
			action["ask_approvals"] = true
		}
		return r.newSession(json.RawMessage(marshal(object{"NewSession": action})), tail)
	}
}

// newSession runs an action that makes a session, and follows its chat.
func (r *recorder) newSession(action json.RawMessage, tail int) error {
	result, err := r.run(newULID(), action)
	if err != nil {
		return err
	}
	id, ok := get(result, "Done", "created", "Session", "session").(string)
	if !ok {
		return fmt.Errorf("no session: %v", result)
	}
	r.sess = id
	if err := r.subscribeTimeline(tail); err != nil {
		return err
	}
	if err := r.send(chasm.Subscribe(liveSub, chasm.LiveTopic(id))); err != nil {
		return err
	}
	_, err = r.wait("live state", isSnapshot(liveSub, "Live"))
	return err
}

// pastChat is the chat of leavePastChat.
var pastChat = chasm.PastChat{Harness: "Claude", Native: "5f0c1b1e-6f0a-4c55-9b51-0d7f3f0c9a11"}

// leavePastChat writes the transcript of a chat that ran outside Chasm. The fake
// Claude writes none.
func (r *recorder) leavePastChat() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(r.repo, home+"/") {
		return fmt.Errorf("the repository is not in the temporary home %s", home)
	}
	dir := filepath.Join(home, ".claude", "projects", "past")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var file bytes.Buffer
	for i, line := range []object{
		{"type": "user", "message": object{"role": "user", "content": "Sort the pears by weight"}},
		{"type": "assistant", "message": object{"id": "m1", "role": "assistant", "content": []object{{"type": "text", "text": "I look at the scale first."}}}},
		{"type": "assistant", "message": object{"id": "m1", "role": "assistant", "content": []object{
			{"type": "tool_use", "id": "t1", "name": "Bash", "input": object{"command": "ls scale", "description": "List the scale"}},
		}}},
		{"type": "user", "message": object{"role": "user", "content": []object{{"type": "tool_result", "tool_use_id": "t1", "content": "one"}}}},
		{"type": "assistant", "message": object{"id": "m2", "role": "assistant", "content": []object{{"type": "text", "text": "The päron are sorted."}}}},
	} {
		line["uuid"] = fmt.Sprintf("00000000-0000-4000-8000-00000000000%d", i+1)
		line["parentUuid"] = nil
		if i > 0 {
			line["parentUuid"] = fmt.Sprintf("00000000-0000-4000-8000-00000000000%d", i)
		}
		line["sessionId"] = pastChat.Native
		line["cwd"] = r.repo
		line["timestamp"] = fmt.Sprintf("2026-01-01T00:00:0%dZ", i)
		file.WriteString(marshal(line) + "\n")
	}
	return os.WriteFile(filepath.Join(dir, pastChat.Native+".jsonl"), file.Bytes(), 0o644)
}

// search looks in the history until the first result passes ok, because Chasm
// reads changes a moment later.
func (r *recorder) search(query string, ok func(hit any) bool) func() error {
	return func() error {
		for range 20 {
			if err := r.settle(3 * time.Second); err != nil {
				return err
			}
			body, err := r.fetch(func(id uint32) json.RawMessage { return chasm.FetchSearch(id, query, 100) })
			if err != nil {
				return err
			}
			if hits, _ := get(body, "Ok", "SearchHistory", "hits").([]any); len(hits) > 0 && ok(hits[0]) {
				return nil
			}
		}
		return fmt.Errorf("no result for %q", query)
	}
}

func isPast(hit any) bool { return get(hit, "session") == nil && get(hit, "archived") == nil }

func (r *recorder) isOpen(hit any) bool { return get(hit, "session") == r.sess }

func (r *recorder) isArchived(hit any) bool { return get(hit, "archived") == r.sess }

// expectFetch runs a fetch that must succeed, or fail if want is the name of an
// error.
func (r *recorder) expectFetch(want string, command func(id uint32) json.RawMessage) error {
	body, err := r.fetch(command)
	if err == nil && get(body, "Ok", want) == nil && get(body, "Err", want) == nil {
		err = fmt.Errorf("the answer is %s, not %s", marshal(body), want)
	}
	return err
}

func (r *recorder) readPastChat() error {
	unknown := chasm.PastChat{Harness: "Claude", Native: "5f0c1b1e-6f0a-4c55-9b51-0d7f3f0c9a12"}
	err := errors.Join(
		r.expectFetch("HistorySession", func(id uint32) json.RawMessage { return chasm.FetchHistorySession(id, pastChat) }),
		r.expectFetch("NotFound", func(id uint32) json.RawMessage { return chasm.FetchHistorySession(id, unknown) }),
		r.expectFetch("HistoryMessages", func(id uint32) json.RawMessage {
			return chasm.FetchHistoryMessages(id, pastChat, nil, 50, nil)
		}),
	)
	if err != nil {
		return err
	}
	// From the line itself, because an object has only float64 numbers, and the
	// IDs are too large for them.
	var line struct {
		Fetched struct {
			Body struct {
				Ok struct {
					HistoryMessages struct {
						Messages []struct {
							ID int64 `json:"id"`
						} `json:"messages"`
					}
				}
			} `json:"body"`
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(r.tail(1), "< ")), &line); err != nil {
		return err
	}
	messages := line.Fetched.Body.Ok.HistoryMessages.Messages
	if len(messages) < 2 {
		return fmt.Errorf("the past chat has %d messages", len(messages))
	}
	r.message = messages[len(messages)-1].ID
	return r.expectFetch("HistoryMessages", func(id uint32) json.RawMessage {
		return chasm.FetchHistoryMessages(id, pastChat, &r.message, 1, &messages[0].ID)
	})
}

func (r *recorder) continuePast() error {
	return r.newSession(chasm.ResumeSession(pastChat, r.repo), 50)
}

// handOver hands the chat over to a new agent, and follows the chat of that one.
func (r *recorder) handOver(to protocol.AgentKind) func() error {
	return func() error {
		id := newULID()
		action, err := chasm.ActionOf(protocol.HandOver{Action: id, Agent: r.sess, To: to}, nil)
		if err != nil {
			return err
		}
		for _, sub := range []uint32{timelineSub, liveSub} {
			if err := r.send(chasm.Unsubscribe(sub)); err != nil {
				return err
			}
		}
		return r.newSession(action, 50)
	}
}

func (r *recorder) findPrompt() error {
	return errors.Join(
		r.expectFetch("SessionPrompts", func(id uint32) json.RawMessage {
			return chasm.FetchSessionPrompts(id, r.sess, math.MaxInt64)
		}),
		r.expectFetch("FindMessage", func(id uint32) json.RawMessage {
			return chasm.FetchFindMessage(id, r.sess, pastChat, r.message, []string{"The päron"})
		}),
		r.expectFetch("NotFound", func(id uint32) json.RawMessage {
			return chasm.FetchFindMessage(id, r.sess, pastChat, 1, nil)
		}),
	)
}

func (r *recorder) restore() error {
	id := newULID()
	return r.changeAgent(id, protocol.RestoreChat{Action: id, Agent: r.sess}, func(row any) bool {
		return get(row, "disposition") == nil
	})
}

func (r *recorder) workspace() error {
	if err := r.send(chasm.Subscribe(workspaceSub, chasm.WorkspaceTopic())); err != nil {
		return err
	}
	_, err := r.wait("workspace", isSnapshot(workspaceSub, "Workspace"))
	return err
}

func (r *recorder) jobs() error {
	if err := r.send(chasm.Subscribe(jobsSub, chasm.JobsTopic())); err != nil {
		return err
	}
	_, err := r.wait("jobs", isSnapshot(jobsSub, "Jobs"))
	return err
}

// webPage waits until a job has a port with a web page.
func (r *recorder) webPage() error {
	_, err := r.wait("web page", func(v object) bool {
		list, _ := get(v, "Topic", "msg", "Snapshot", "body", "Jobs", "snapshot", "jobs").([]any)
		for _, job := range list {
			ports, _ := get(job, "ports").([]any)
			for _, port := range ports {
				if get(port, "web") == true {
					return true
				}
			}
		}
		return false
	})
	return err
}

// project returns the ID of the project of the repository.
func (r *recorder) project() (string, error) {
	var project any
	for _, v := range r.seen {
		rows, _ := get(v, "Topic", "msg", "Snapshot", "body", "Index", "rows").([]any)
		for _, row := range rows {
			if id := get(row, "Project", "id"); id != nil {
				project = id
			}
		}
	}
	id, ok := project.(string)
	if !ok {
		return "", errors.New("no project in the index")
	}
	return id, nil
}

// hook makes Chasm run a command in each new worktree of the repository.
func (r *recorder) hook(command string) func() error {
	return func() error {
		config := "worktree:\n  hooks:\n    post_create:\n      - " + marshal(command) + "\n"
		return os.WriteFile(filepath.Join(r.repo, ".chasm.yaml"), []byte(config), 0o644)
	}
}

// newWorktree starts an agent in a new worktree, and waits until its setup
// ends with the result want.
func (r *recorder) newWorktree(want string) func() error {
	return func() error {
		project, err := r.project()
		if err != nil {
			return err
		}
		r.setup = newULID()
		r.attempt = r.setup
		return r.runSetup(r.setup, protocol.NewAgent{
			Action: r.setup, Project: project, Kind: protocol.KindClaude, Place: protocol.PlaceWorktree, Text: "stream 1 1",
		}, want)
	}
}

func (r *recorder) changeSetup(do protocol.SetupDo, want string) func() error {
	return func() error {
		id := newULID()
		change := protocol.SetupChange{Action: id, Setup: r.setup, Attempt: r.attempt, Do: do}
		r.attempt = id
		return r.runSetup(id, change, want)
	}
}

func (r *recorder) runSetup(id string, msg protocol.ClientMessage, want string) error {
	result, err := r.act(id, msg, nil)
	if err != nil {
		return err
	}
	if result[want] == nil {
		return fmt.Errorf("the result of %T is %s, not %s", msg, marshal(result), want)
	}
	r.sess, _ = get(result, "Done", "created", "Worktree", "session").(string)
	// The index can show a stopped setup a moment after the ack.
	return r.settle(500 * time.Millisecond)
}

// finished waits until the agent of the setup has ended its first turn.
func (r *recorder) finished() error {
	r.from = 0
	_, err := r.wait("finished turn in the index", func(v object) bool {
		for _, op := range ops(v) {
			row := get(op, "Upsert", "Session")
			if get(row, "id") == r.sess && get(row, "effective_attention", "reason", "TurnCompleted") != nil {
				return true
			}
		}
		return false
	})
	if err != nil {
		return err
	}
	return r.settle(500 * time.Millisecond)
}

// arrangeSidebar makes the worktrees "pips" and "skin" with an agent each,
// adds lines to "pips", and drags "skin" above it.
func (r *recorder) arrangeSidebar() error {
	id, err := r.project()
	if err != nil {
		return err
	}
	paths := map[string]string{}
	for _, name := range []string{"pips", "skin"} {
		result, err := r.setUp(object{"CreateWorktree": object{"project": id, "name": name, "harness": "Claude"}})
		if err != nil {
			return err
		}
		path, ok := get(result, "Done", "created", "Worktree", "path").(string)
		if !ok {
			return fmt.Errorf("no worktree: %v", result)
		}
		paths[name] = path
		result, err = r.setUp(object{"NewSession": object{"cwd": path, "harness": "Claude"}})
		if err != nil {
			return err
		}
		if get(result, "Done") == nil {
			return fmt.Errorf("no session: %v", result)
		}
	}
	if err := os.WriteFile(filepath.Join(paths["pips"], "pips.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		return err
	}
	_, err = r.wait("changed lines", func(v object) bool {
		for _, op := range ops(v) {
			if get(op, "Upsert", "Worktree", "diff", "added") == float64(3) {
				return true
			}
		}
		return false
	})
	if err != nil {
		return err
	}
	if _, err := r.setUp(object{"ListSidebarProject": object{"project": id}}); err != nil {
		return err
	}
	uiState := marshal(object{"v": 3, "focus": object{
		"worktree_order": object{id: []string{paths["skin"], paths["pips"]}},
	}})
	if _, err := r.setUp(object{"SetUiState": object{"ui_state": uiState}}); err != nil {
		return err
	}
	return r.settle(time.Second)
}

func (r *recorder) subagent() error {
	_, err := r.wait("subagent in the index", func(v object) bool {
		for _, op := range ops(v) {
			if length(get(op, "Upsert", "Session", "subagents")) > 0 {
				return true
			}
		}
		return false
	})
	return err
}

func (r *recorder) subscribeTimeline(tail int) error {
	if err := r.send(chasm.Subscribe(timelineSub, chasm.TimelineTopic(r.sess, tail))); err != nil {
		return err
	}
	from := r.from
	_, err := r.wait("timeline", isSnapshot(timelineSub, "Timeline"))
	r.from = from
	return err
}

func (r *recorder) resubscribe(tail int) func() error {
	return func() error {
		if err := r.send(chasm.Unsubscribe(timelineSub)); err != nil {
			return err
		}
		return r.subscribeTimeline(tail)
	}
}

func (r *recorder) loadOlder() error {
	if err := r.send(chasm.LoadOlder(timelineSub)); err != nil {
		return err
	}
	_, err := r.wait("older page", func(v object) bool {
		return isSub(v, timelineSub) && get(v, "Topic", "msg", "PageAdded") != nil
	})
	return err
}

func (r *recorder) prompt(text string, mode protocol.PromptMode) func() error {
	return func() error { return r.sendPrompt(protocol.Prompt{Text: text, Mode: mode}) }
}

// promptImage sends the image of storeImage with a text, which can be empty.
func (r *recorder) promptImage(text string, mode protocol.PromptMode) func() error {
	return func() error {
		return r.sendPrompt(protocol.Prompt{Text: text, Mode: mode, Images: []protocol.Image{r.image}})
	}
}

func (r *recorder) sendPrompt(m protocol.Prompt) error {
	m.Action, m.Agent = newULID(), r.sess
	r.lastPrompt = m.Action
	result, err := r.act(m.Action, m, nil)
	if err == nil && result["Done"] == nil {
		err = fmt.Errorf("chasmd refused the prompt: %v", result)
	}
	return err
}

// storeImage puts an image into the store of the test channel, as the server
// does for the phone.
func (r *recorder) storeImage() error {
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		return err
	}
	var err error
	client := chasm.New(chasm.Config{Channel: os.Getenv("CHASM_CHANNEL")})
	r.image, err = client.StoreImage(file.Bytes(), "image/png")
	return err
}

func (r *recorder) change(do protocol.QueuedDo) func() error {
	return func() error {
		id := newULID()
		// The fake agents take each prompt, so no outbox entry waits for a
		// resend. chasmd refuses this invented one.
		live := object{"outbox": []any{object{"kind": "user", "action": r.lastPrompt, "intent_id": "invented"}}}
		_, err := r.act(id, protocol.QueuedChange{Action: id, Agent: r.sess, Prompt: r.lastPrompt, Do: do}, live)
		return err
	}
}

// draftOnMac writes a draft as the Mac app does: its image has a name, which
// the phone does not know, and its file is no image.
func (r *recorder) draftOnMac() error {
	result, err := r.setUp(object{"SetDraft": object{
		"session": r.sess, "text": "Look at the", "base_rev": 0,
		"attachments": []object{
			{"Image": object{
				"blob": r.image.Image, "media_type": r.image.Type, "name": "login form.png",
				"width": r.image.Width, "height": r.image.Height, "bytes": r.image.Bytes,
			}},
			{"File": object{"path": filepath.Join(r.repo, "notes.pdf"), "bytes": 2048}},
		},
	}})
	if err != nil {
		return err
	}
	if result["Done"] == nil {
		return fmt.Errorf("chasmd refused the draft: %v", result)
	}
	return r.draftRev(1)
}

func (r *recorder) draftRev(rev int) error {
	return r.waitLive(fmt.Sprintf("draft %d", rev), func(live object) bool {
		return get(live, "draft", "rev") == float64(rev)
	})
}

// saveDraft saves the draft with the image, based on the revision rev.
func (r *recorder) saveDraft(text string, rev int, want string) func() error {
	return func() error {
		id := newULID()
		msg := protocol.SaveDraft{Action: id, Agent: r.sess, Rev: rev, Text: text, Images: []protocol.Image{r.image}}
		if err := r.expect(id, msg, want); err != nil || want != "Done" {
			return err
		}
		return r.draftRev(rev + 1)
	}
}

func (r *recorder) clearDraft() error {
	id := newULID()
	rev, _ := get(r.live, "draft", "rev").(float64)
	if err := r.expect(id, protocol.SaveDraft{Action: id, Agent: r.sess, Rev: int(rev)}, "Done"); err != nil {
		return err
	}
	return r.draftRev(int(rev) + 1)
}

// editQueued opens the newest prompt, which is in the queue, for an edit.
func (r *recorder) editQueued() error {
	id := newULID()
	err := r.expect(id, protocol.QueuedChange{Action: id, Agent: r.sess, Prompt: r.lastPrompt, Do: protocol.DoEdit}, "Done")
	if err != nil {
		return err
	}
	err = r.waitLive("open edit", func(live object) bool { return get(live, "edit", "id") != nil })
	r.edit, _ = get(r.live, "edit", "id").(string)
	return err
}

func (r *recorder) editRev() int {
	rev, _ := get(r.live, "edit", "draft", "rev").(float64)
	return int(rev)
}

func (r *recorder) saveEdit(text, want string) func() error {
	return func() error {
		id := newULID()
		msg := protocol.SaveDraft{Action: id, Agent: r.sess, Edit: r.edit, Rev: r.editRev(), Text: text}
		if err := r.expect(id, msg, want); err != nil {
			return err
		}
		return r.settle(500 * time.Millisecond)
	}
}

func (r *recorder) finishEdit(text, want string) func() error {
	return func() error {
		id := newULID()
		msg := protocol.FinishEdit{Action: id, Agent: r.sess, Edit: r.edit, Rev: r.editRev(), Text: text}
		if err := r.expect(id, msg, want); err != nil {
			return err
		}
		return r.noEdit()
	}
}

func (r *recorder) cancelEdit(want string) func() error {
	return func() error {
		id := newULID()
		if err := r.expect(id, protocol.CancelEdit{Action: id, Agent: r.sess, Edit: r.edit}, want); err != nil {
			return err
		}
		return r.noEdit()
	}
}

func (r *recorder) noEdit() error {
	return r.waitLive("end of the edit", func(live object) bool { return live["edit"] == nil })
}

func (r *recorder) stranded() error {
	err := r.waitLive("stranded prompts", func(live object) bool {
		return get(live, "state", "run", "Ended") != nil && length(live["queued"]) > 0
	})
	return errors.Join(err, r.settle(time.Second))
}

func (r *recorder) resumeBlocked() error {
	err := r.waitLive("refused resume", func(live object) bool { return live["resume_blocked"] != nil })
	return errors.Join(err, r.settle(time.Second))
}

func (r *recorder) markSeen() error {
	id := newULID()
	_, err := r.act(id, protocol.MarkSeen{Action: id, Agent: r.sess, Turn: turnID(get(r.live, "state", "last_turn"))}, nil)
	if err != nil {
		return err
	}
	return r.settle(time.Second)
}

// changeAgent runs an action that chasmd must accept, and waits until the
// session's row in the index passes ok.
func (r *recorder) changeAgent(id string, msg protocol.ClientMessage, ok func(row any) bool) error {
	from := r.from
	result, err := r.act(id, msg, nil)
	if err != nil {
		return err
	}
	if result["Done"] == nil {
		return fmt.Errorf("chasmd refused %T: %v", msg, result)
	}
	// The row can come before the ack.
	r.from = from
	_, err = r.wait(fmt.Sprintf("row after %T", msg), func(v object) bool {
		for _, op := range ops(v) {
			row := get(op, "Upsert", "Session")
			if isSub(v, indexSub) && get(row, "id") == r.sess && ok(row) {
				return true
			}
		}
		return false
	})
	return err
}

func (r *recorder) snoozeUntil() error {
	id := newULID()
	until := time.Now().Add(3 * time.Hour).Unix()
	return r.changeAgent(id, protocol.Snooze{Action: id, Agent: r.sess, Until: &until}, func(row any) bool {
		return get(row, "disposition", "Snoozed", "until", "Deadline") != nil
	})
}

func (r *recorder) snoozeUntilNeeded() error {
	id := newULID()
	return r.changeAgent(id, protocol.Snooze{Action: id, Agent: r.sess}, func(row any) bool {
		return get(row, "disposition", "Snoozed", "until", "UntilNeeded") != nil
	})
}

func (r *recorder) wake() error {
	id := newULID()
	return r.changeAgent(id, protocol.Wake{Action: id, Agent: r.sess}, func(row any) bool {
		return get(row, "disposition") == nil
	})
}

func (r *recorder) rename() error {
	id := newULID()
	const title = "Fix the login form"
	return r.changeAgent(id, protocol.Rename{Action: id, Agent: r.sess, Title: title}, func(row any) bool {
		return get(row, "title") == title
	})
}

// archive also waits until the agent has stopped, because chasmd refuses an
// undo before that.
func (r *recorder) archive() error {
	id := newULID()
	r.lastArchive = id
	return r.changeAgent(id, protocol.Archive{Action: id, Agent: r.sess}, func(row any) bool {
		return get(row, "disposition", "Archived") != nil && get(row, "stop") == nil
	})
}

func (r *recorder) unarchive() error {
	id := newULID()
	return r.changeAgent(id, protocol.Unarchive{Action: id, Agent: r.sess, Archive: r.lastArchive}, func(row any) bool {
		return get(row, "disposition") == nil
	})
}

func (r *recorder) waitLive(what string, ok func(live object) bool) error {
	if r.live != nil && ok(r.live) {
		return nil
	}
	_, err := r.wait(what, func(v object) bool {
		live := liveOf(v)
		return live != nil && ok(live)
	})
	return err
}

// idle waits until the given turn has ended and nothing is queued. Just after
// a prompt, the live state still shows the end of the turn before it.
func (r *recorder) idle(turn int) func() error {
	return func() error {
		err := r.waitLive(fmt.Sprintf("end of turn %d", turn), func(live object) bool {
			return get(live, "state", "turn", "Idle") != nil &&
				get(live, "state", "last_turn", "n") == float64(turn) &&
				length(live["queued"]) == 0 && length(live["outbox"]) == 0
		})
		if err != nil {
			return err
		}
		// The index and the timeline can come a moment after the live state.
		return r.settle(time.Second)
	}
}

func (r *recorder) settle(d time.Duration) error {
	end := time.After(d)
	for {
		select {
		case line, open := <-r.lines:
			if !open {
				return errors.New("the bridge ended")
			}
			if err := r.take(line); err != nil {
				return err
			}
		case <-end:
			return nil
		}
	}
}

func (r *recorder) working() error {
	return r.waitLive("running turn", func(live object) bool {
		return get(live, "state", "turn", "Running") != nil && length(live["outbox"]) == 0
	})
}

func (r *recorder) queued() error {
	return r.waitLive("queued prompt", func(live object) bool { return length(live["queued"]) > 0 })
}

func (r *recorder) request() error {
	return r.waitLive("open request", func(live object) bool {
		return length(get(live, "state", "open_requests")) > 0
	})
}

func (r *recorder) attention() error {
	_, err := r.wait("failed turn in the index", func(v object) bool {
		return strings.Contains(marshal(v), `"TurnFailed"`) && isSub(v, indexSub)
	})
	if err != nil {
		return err
	}
	return r.settle(500 * time.Millisecond)
}

// item waits until the timeline holds a prompt with this text.
func (r *recorder) item(text string) func() error {
	return func() error {
		want := marshal(text)
		_, err := r.wait("prompt "+want, func(v object) bool {
			return isSub(v, timelineSub) && strings.Contains(marshal(v), `"UserMessage":`) &&
				strings.Contains(marshal(v), want)
		})
		return err
	}
}

// turnID returns the phone's form of a turn ID.
func turnID(turn any) string {
	return fmt.Sprintf("%v:%v", get(turn, "run"), get(turn, "n"))
}

// requestID is the ID of the newest request that was open, in the phone's
// form.
func (r *recorder) requestID() string {
	for i := len(r.seen) - 1; i >= 0; i-- {
		if live := liveOf(r.seen[i]); live != nil {
			if reqs, _ := get(live, "state", "open_requests").([]any); len(reqs) > 0 {
				return fmt.Sprintf("%v:%v", get(reqs[0], "id", "run"), get(reqs[0], "id", "provider"))
			}
		}
	}
	return ""
}

func (r *recorder) approve(always bool) func() error {
	return func() error {
		id := newULID()
		_, err := r.act(id, protocol.Approve{Action: id, Agent: r.sess, Request: r.requestID(), Always: always}, nil)
		return err
	}
}

func (r *recorder) deny(reason string) func() error {
	return func() error {
		id := newULID()
		_, err := r.act(id, protocol.Deny{Action: id, Agent: r.sess, Request: r.requestID(), Reason: reason}, nil)
		return err
	}
}

func (r *recorder) answerForm() error {
	reqs, _ := get(r.live, "state", "open_requests").([]any)
	if len(reqs) == 0 {
		return errors.New("no open request to answer")
	}
	questions, _ := get(reqs[0], "req", "Question", "questions").([]any)
	var answers []protocol.QuestionAnswer
	for i, q := range questions {
		options, _ := get(q, "options").([]any)
		if i < len(questions)-1 && len(options) > 0 {
			label, _ := get(options[0], "label").(string)
			answers = append(answers, protocol.QuestionAnswer{Labels: []string{label}})
		} else {
			answers = append(answers, protocol.QuestionAnswer{Text: "Somewhere else"})
		}
	}
	id := newULID()
	_, err := r.act(id, protocol.Answer{Action: id, Agent: r.sess, Request: r.requestID(), Answers: answers}, r.live)
	return err
}

func (r *recorder) interrupt() error {
	id := newULID()
	turn := turnID(get(r.live, "state", "turn", "Running", "turn"))
	_, err := r.act(id, protocol.Interrupt{Action: id, Agent: r.sess, Turn: turn}, nil)
	return err
}

func (r *recorder) settle1() error { return r.settle(time.Second) }

// startModels fetches the models that a new agent can start with.
func (r *recorder) startModels() error {
	body, err := r.fetch(func(id uint32) json.RawMessage { return chasm.FetchStartModels(id, "Claude", r.repo) })
	if err == nil && get(body, "Ok", "StartModels") == nil {
		err = fmt.Errorf("no models: %s", marshal(body))
	}
	return err
}

// expect runs an action that must end with the result want.
func (r *recorder) expect(id string, msg protocol.ClientMessage, want string) error {
	result, err := r.act(id, msg, r.live)
	if err == nil && result[want] == nil {
		err = fmt.Errorf("the result of %T is %s, not %s", msg, marshal(result), want)
	}
	return err
}

func (r *recorder) setModel(model, want string) func() error {
	return func() error {
		id := newULID()
		return r.expect(id, protocol.SetModel{Action: id, Agent: r.sess, Model: model}, want)
	}
}

func (r *recorder) setEffort(effort, want string) func() error {
	return func() error {
		id := newULID()
		return r.expect(id, protocol.SetEffort{Action: id, Agent: r.sess, Effort: effort}, want)
	}
}

func (r *recorder) setMode(mode protocol.AgentMode) func() error {
	return func() error {
		id := newULID()
		return r.expect(id, protocol.SetMode{Action: id, Agent: r.sess, Mode: mode}, "Done")
	}
}

// runningTaskOf returns the ID of a running background task, in the phone's
// form.
func runningTaskOf(live object) string {
	tasks, _ := get(live, "state", "tasks").([]any)
	for _, task := range tasks {
		if get(task, "status") == "Running" || get(task, "status", "Running") != nil {
			return fmt.Sprintf("%v:%v", get(live, "state", "run", "Running", "run"), get(task, "id"))
		}
	}
	return ""
}

func (r *recorder) runningTask() error {
	err := r.waitLive("running task", func(live object) bool { return runningTaskOf(live) != "" })
	r.task = runningTaskOf(r.live)
	return errors.Join(err, r.settle(time.Second))
}

func (r *recorder) noTask() error {
	return r.waitLive("end of the task", func(live object) bool { return runningTaskOf(live) == "" })
}

func (r *recorder) stopTask(want string) func() error {
	return func() error {
		id := newULID()
		return r.expect(id, protocol.StopTask{Action: id, Agent: r.sess, Task: r.task}, want)
	}
}

func (r *recorder) fetchTool() error {
	item := ""
	for _, v := range r.seen {
		for _, op := range ops(v) {
			if get(op, "Upsert", "Item", "item", "body", "ToolCall") != nil {
				item, _ = get(op, "Upsert", "Item", "item", "id").(string)
			}
		}
	}
	if item == "" {
		return errors.New("no tool call to fetch")
	}
	if err := r.send(chasm.FetchItem(fetchID, r.sess, item, 0, 1024)); err != nil {
		return err
	}
	_, err := r.wait("content", func(v object) bool { return get(v, "Fetched", "id") == float64(fetchID) })
	return err
}

// newRepository makes a git repository next to the one of the other examples,
// with the files that changeFiles changes, and makes it the recorder's.
func (r *recorder) newRepository(name string) error {
	r.repo = filepath.Join(filepath.Dir(r.repo), name)
	if err := os.Mkdir(r.repo, 0o755); err != nil {
		return err
	}
	for file, content := range map[string]string{
		"changed.txt": numbered("apple", 8),
		"deleted.txt": numbered("pear", 3),
		"old.txt":     numbered("plum", 20),
		"moved.txt":   numbered("cherry", 10),
	} {
		if err := r.writeFile(file, content); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "files"}} {
		cmd := exec.Command("git", append([]string{"-C", r.repo, "-c", "user.name=dev", "-c", "user.email=dev@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", args[0], err, out)
		}
	}
	return nil
}

func numbered(word string, count int) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "%s %d\n", word, i+1)
	}
	return b.String()
}

func (r *recorder) writeFile(name, content string) error {
	return os.WriteFile(filepath.Join(r.repo, name), []byte(content), 0o644)
}

func (r *recorder) changeFiles() error {
	steps := []error{
		r.writeFile("changed.txt", strings.Replace(numbered("apple", 8), "apple 4\n", "a ripe apple\n", 1)),
		r.writeFile("new.txt", "a new file\n"),
		r.writeFile("image.bin", "\x89PNG\x00\x01\x02"),
		// More than Chasm shows of one file.
		r.writeFile("large.txt", strings.Repeat(strings.Repeat("x", 100)+"\n", 30000)),
		os.Remove(filepath.Join(r.repo, "deleted.txt")),
		os.Remove(filepath.Join(r.repo, "old.txt")),
		r.writeFile("renamed.txt", strings.Replace(numbered("plum", 20), "plum 7\n", "a ripe plum\n", 1)),
		os.Rename(filepath.Join(r.repo, "moved.txt"), filepath.Join(r.repo, "moved-here.txt")),
	}
	return errors.Join(steps...)
}

// diffs fetches the changed files in each scope, and the diffs of some.
func (r *recorder) diffs() error {
	project := ""
	r.from = 0
	_, err := r.wait("worktree in the index", func(v object) bool {
		rows, _ := get(v, "Topic", "msg", "Snapshot", "body", "Index", "rows").([]any)
		for _, op := range ops(v) {
			rows = append(rows, get(op, "Upsert"))
		}
		for _, row := range rows {
			if get(row, "Worktree", "path") == r.repo {
				project, _ = get(row, "Worktree", "project").(string)
			}
		}
		return project != ""
	})
	if err != nil {
		return err
	}
	c := chasm.Comparison{Project: project, Dir: r.repo, Agent: r.sess}
	list := func(scope protocol.ChangeScope, turn string) (object, error) {
		c.Scope, c.Turn = scope, turn
		return r.fetch(func(id uint32) json.RawMessage { return chasm.FetchChanges(id, c) })
	}
	patch := func(path, oldPath string) error {
		_, err := r.fetch(func(id uint32) json.RawMessage { return chasm.FetchChangedFile(id, c, path, oldPath) })
		return err
	}
	if _, err := list(protocol.ScopeBranch, ""); err != nil {
		return err
	}
	uncommitted, err := list(protocol.ScopeUncommitted, "")
	if err != nil {
		return err
	}
	for _, file := range [][2]string{
		{"changed.txt"}, {"new.txt"}, {"deleted.txt"}, {"renamed.txt", "old.txt"},
		{"moved-here.txt", "moved.txt"}, {"image.bin"}, {"large.txt"},
	} {
		if err := patch(file[0], file[1]); err != nil {
			return err
		}
	}
	turns, _ := get(uncommitted, "Ok", "Changes", "changes", "turns").([]any)
	if len(turns) == 0 {
		return fmt.Errorf("no turns: %s", marshal(uncommitted))
	}
	turn, _ := get(turns[0], "prompt").(string)
	if _, err := list(protocol.ScopeTurn, turn); err != nil {
		return err
	}
	if err := patch("changed.txt", ""); err != nil {
		return err
	}
	// A turn that the session does not have.
	if _, err := list(protocol.ScopeTurn, newULID()); err != nil {
		return err
	}
	return patch("changed.txt", "")
}
