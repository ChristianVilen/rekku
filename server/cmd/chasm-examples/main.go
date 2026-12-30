// Command chasm-examples records what "chasm ctl bridge" prints while fake
// agents work, for the tests of internal/chasm. Run it with
// scripts/chasm-examples, which starts a Chasm of its own for it.
//
// Each file holds one bridge process. A line that starts with "> " went to
// the bridge, and a line that starts with "< " came from it. Subscription 1
// is the index, 2 is the timeline, 3 is the live state of the session, 4 is
// the workspace, without the settings of the Chasm app in it, and 5 is the
// jobs, without the numbers that change with each sample.
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"rekku/internal/chasm"
	"rekku/internal/protocol"
)

const (
	stepTimeout = 60 * time.Second
	maxLine     = 32 << 20

	indexSub     = 1
	timelineSub  = 2
	liveSub      = 3
	workspaceSub = 4
	jobsSub      = 5
	fetchID      = 11
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "chasm-examples:", err)
		os.Exit(1)
	}
}

func run() error {
	bridge := flag.String("bridge", "", "the chasm `binary` to record")
	repo := flag.String("repo", "", "the git `repository` that the agents work in")
	out := flag.String("out", "", "the `directory` for the examples")
	home := flag.String("home", "", "the temporary `home` to replace in the examples")
	only := flag.String("only", "", "the `name` of the one example to record")
	flag.Parse()
	channel := os.Getenv("CHASM_CHANNEL")
	if !strings.HasPrefix(channel, "test-") {
		return fmt.Errorf("CHASM_CHANNEL is %q; examples come only from a test channel", channel)
	}
	if *bridge == "" || *repo == "" || *out == "" || *home == "" {
		return errors.New("-bridge, -repo, -out, and -home are required")
	}
	for _, s := range scenarios {
		if *only != "" && s.name != *only {
			continue
		}
		fmt.Println("recording", s.name)
		r, err := start(*bridge, *repo)
		if err != nil {
			return err
		}
		err = s.play(r)
		r.close()
		if err != nil {
			return fmt.Errorf("%s: %w; the last lines were:\n%s", s.name, err, r.tail(12))
		}
		data := normalize(r.log.String(), *home, channel)
		if err := os.WriteFile(filepath.Join(*out, s.name+".jsonl"), []byte(data), 0o644); err != nil {
			return err
		}
	}
	return nil
}

type scenario struct {
	name string
	play func(*recorder) error
}

var scenarios = []scenario{
	{"reply", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("stream 12 15", "steer"), r.idle(1), r.markSeen)
	}},
	{"tool", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("run echo hello from a tool", "steer"), r.idle(1),
			r.fetchTool,
			r.prompt("mcp", "steer"), r.idle(2))
	}},
	{"approval", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("approval", "steer"), r.request,
			r.approve(false), r.idle(1),
			// The request is closed now, so chasmd refuses this.
			r.deny(""),
			r.prompt("approval", "steer"), r.request,
			r.deny("Use another command."), r.idle(2),
			r.prompt("approval", "steer"), r.request,
			r.approve(true), r.idle(3))
	}},
	{"question", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("form", "steer"), r.request, r.answerForm, r.idle(1))
	}},
	{"queue", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("work", "steer"), r.working,
			r.prompt("done later", "queue"), r.queued,
			r.prompt("look at the tests too", "steer"), r.item("look at the tests too"),
			r.interrupt, r.item("done later"), r.idle(2))
	}},
	{"changes", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("work", "steer"), r.working,
			r.prompt("never sent", "queue"), r.queued, r.change("remove"),
			r.prompt("send this now", "queue"), r.change("sendNow"), r.item("send this now"),
			r.change("resend"), r.change("discard"),
			r.interrupt, r.idle(1))
	}},
	{"interrupt", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("work", "steer"), r.working, r.interrupt, r.idle(1))
	}},
	{"failed", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("fail", "steer"), r.attention)
	}},
	{"older", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("tasks 3", "steer"), r.idle(1),
			r.prompt("long", "steer"), r.idle(2),
			r.resubscribe(5), r.loadOlder)
	}},
	{"plan", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("plan", "steer"), r.request, r.approve(false), r.idle(1),
			r.prompt("subagent 1", "steer"), r.idle(2))
	}},
	{"agy", func(r *recorder) error {
		return r.steps(r.session("Agy", 50),
			r.prompt("Run the shell command `echo hello-chasm` and reply with only its output.", "steer"),
			r.request, r.approve(false), r.idle(1))
	}},
	{"aside", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("stream 1 1", "steer"), r.idle(1),
			r.snoozeUntil, r.snoozeUntilNeeded, r.wake, r.rename, r.archive, r.unarchive)
	}},
	{"image", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.storeImage,
			r.promptImage("stream 1 1", "steer"), r.idle(1),
			r.prompt("work", "steer"), r.working,
			r.promptImage("", "queue"), r.queued,
			r.interrupt, r.idle(3))
	}},
	{"preview", func(r *recorder) error {
		// The repository in the command lets the script find and stop the
		// web server at its end.
		return r.steps(r.session("Claude", 50), r.jobs,
			r.prompt("background exec python3 -m http.server 0 --bind 127.0.0.1 --directory "+r.repo, "steer"),
			r.idle(1), r.webPage)
	}},
	{"settings", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.startModels,
			// The agent does not run yet, so Chasm keeps these for its start.
			r.setModel("haiku", "Done"), r.setMode(protocol.ModePlan), r.settle1,
			r.prompt("stream 1 1", "steer"), r.idle(1),
			r.setModel("invented", "Rejected"), r.setModel("opus", "Done"),
			r.setEffort("invented", "Rejected"), r.setEffort("low", "Done"), r.settle1,
			r.prompt("work", "steer"), r.working,
			r.setMode(protocol.ModeAcceptEdits), r.settle1, r.interrupt, r.idle(2),
			r.prompt("agents 1000 Explore:sonnet:hold", "steer"), r.runningTask,
			r.stopTask("Done"), r.noTask, r.stopTask("Rejected"))
	}},
	// The examples from here on make worktrees, so they come last.
	{"sidebar", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.workspace, r.arrangeSidebar,
			r.prompt("subagent 3", "steer"), r.subagent, r.idle(1))
	}},
	{"worktree", func(r *recorder) error {
		return r.steps(r.index, r.workspace, r.hook("echo installing; sleep 1; echo installed"),
			r.newWorktree("Done"), r.finished)
	}},
	{"setup-failed", func(r *recorder) error {
		return r.steps(r.index, r.workspace, r.hook("echo no lock file; exit 3"),
			r.newWorktree("Rejected"), r.changeSetup(protocol.SetupRetry, "Rejected"),
			r.changeSetup(protocol.SetupSkip, "Done"), r.finished)
	}},
	// It works in a repository of its own, so that the files of the other
	// examples are not in its changes. The files change during the turn so
	// Chasm's end-of-turn snapshot includes them in the turn's changes.
	{"diffs", func(r *recorder) error {
		if err := r.newRepository("diffs"); err != nil {
			return err
		}
		return r.steps(r.session("Claude", 50), r.prompt("approval", "steer"), r.request,
			r.changeFiles, r.approve(false), r.idle(1), r.diffs)
	}},
}

type object = map[string]any

// recorder is one bridge process and all lines so far.
type recorder struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
	log   bytes.Buffer
	repo  string

	sess string
	seen []object
	// from is the index in seen where the current step starts to look.
	from int
	live object
	// lastPrompt is the action ID of the newest prompt.
	lastPrompt string
	// lastArchive is the action ID of the newest archive.
	lastArchive string
	// setup is the ID of the newest setup of a worktree, and attempt that of
	// its last attempt.
	setup, attempt string
	// image is what storeImage put into the store.
	image protocol.Image
	// task is the newest background task that ran, in the phone's form.
	task string
	// fetches counts the fetches, for their IDs.
	fetches uint32
}

func start(bridge, repo string) (*recorder, error) {
	cmd := exec.Command(bridge, "ctl", "bridge")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	r := &recorder{cmd: cmd, stdin: stdin, lines: make(chan string, 1024), repo: repo}
	go func() {
		defer close(r.lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(nil, maxLine)
		for sc.Scan() {
			r.lines <- sc.Text()
		}
	}()
	return r, nil
}

func (r *recorder) close() {
	r.stdin.Close()
	for line := range r.lines {
		_ = r.take(line)
	}
	_ = r.cmd.Wait()
}

// take records a line of the bridge.
func (r *recorder) take(line string) error {
	var v object
	if err := json.Unmarshal([]byte(line), &v); err != nil {
		return err
	}
	if ws, ok := get(v, "Topic", "msg", "Snapshot", "body", "Workspace").(object); ok {
		delete(ws, "config")
		delete(ws, "display")
		line = marshal(v)
	}
	if snapshot, ok := get(v, "Topic", "msg", "Snapshot", "body", "Jobs", "snapshot").(object); ok {
		delete(snapshot, "host")
		delete(snapshot, "daemon_footprint")
		list, _ := snapshot["jobs"].([]any)
		for _, job := range list {
			for _, key := range []string{"pid", "pgid", "start_us", "procs", "cpu", "cpu5", "footprint"} {
				delete(job.(object), key)
			}
		}
		line = marshal(v)
	}
	r.log.WriteString("< " + line + "\n")
	if refused := v["Error"]; refused != nil {
		return fmt.Errorf("the bridge refused a command: %s", marshal(refused))
	}
	if live := liveOf(v); live != nil {
		r.live = live
	}
	r.seen = append(r.seen, v)
	return nil
}

func (r *recorder) tail(n int) string {
	lines := strings.Split(strings.TrimSpace(r.log.String()), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

func (r *recorder) steps(steps ...func() error) error {
	for i, step := range steps {
		if err := step(); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

func (r *recorder) send(cmd json.RawMessage) error {
	r.log.WriteString("> " + string(cmd) + "\n")
	_, err := r.stdin.Write(append(cmd, '\n'))
	return err
}

// wait returns the first line, from r.from on, that ok accepts.
func (r *recorder) wait(what string, ok func(object) bool) (object, error) {
	timeout := time.After(stepTimeout)
	for {
		for r.from < len(r.seen) {
			line := r.seen[r.from]
			r.from++
			if ok(line) {
				return line, nil
			}
		}
		select {
		case line, open := <-r.lines:
			if !open {
				return nil, fmt.Errorf("the bridge ended before %s", what)
			}
			if err := r.take(line); err != nil {
				return nil, err
			}
		case <-timeout:
			return nil, fmt.Errorf("no %s", what)
		}
	}
}

// act runs an action of the phone, in the form that the client sends. live is
// the live state for the actions that need it.
func (r *recorder) act(id string, msg protocol.ClientMessage, live object) (object, error) {
	action, err := chasm.ActionOf(msg, json.RawMessage(marshal(live)))
	if err != nil {
		return nil, err
	}
	return r.run(id, action)
}

// setUp runs an action that the phone does not have.
func (r *recorder) setUp(action object) (object, error) {
	return r.run(newULID(), json.RawMessage(marshal(action)))
}

func (r *recorder) run(id string, action json.RawMessage) (object, error) {
	if err := r.send(chasm.Act(id, action)); err != nil {
		return nil, err
	}
	line, err := r.wait("ack", func(v object) bool { return get(v, "Ack", "action_id") == id })
	if err != nil {
		return nil, err
	}
	result, _ := get(line, "Ack", "result").(object)
	return result, nil
}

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
		result, err := r.setUp(object{"NewSession": action})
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

// change changes the newest prompt.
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
	result, err := r.act(id, msg, nil)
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

// changeFiles changes, adds, deletes, and renames files.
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

// fetch sends a Fetch and returns the body of its answer.
func (r *recorder) fetch(command func(id uint32) json.RawMessage) (object, error) {
	id := fetchID + r.fetches
	r.fetches++
	if err := r.send(command(id)); err != nil {
		return nil, err
	}
	line, err := r.wait("answer of the fetch", func(v object) bool { return get(v, "Fetched", "id") == float64(id) })
	if err != nil {
		return nil, err
	}
	body, _ := get(line, "Fetched", "body").(object)
	return body, nil
}

func get(v any, path ...string) any {
	for _, key := range path {
		m, ok := v.(object)
		if !ok {
			return nil
		}
		v = m[key]
	}
	return v
}

func length(v any) int {
	list, _ := v.([]any)
	return len(list)
}

func marshal(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func isSub(v object, id int) bool {
	return get(v, "Topic", "id") == float64(id)
}

func isSnapshot(id int, body string) func(object) bool {
	return func(v object) bool {
		return isSub(v, id) && get(v, "Topic", "msg", "Snapshot", "body", body) != nil
	}
}

func ops(v object) []any {
	list, _ := get(v, "Topic", "msg", "Delta", "ops").([]any)
	return list
}

// liveOf returns the live state in a line of the live subscription, or nil.
func liveOf(v object) object {
	if !isSub(v, liveSub) {
		return nil
	}
	if live, ok := get(v, "Topic", "msg", "Snapshot", "body", "Live", "live").(object); ok {
		return live
	}
	var last object
	for _, op := range ops(v) {
		if live, ok := get(op, "Upsert", "Live").(object); ok {
			last = live
		}
	}
	return last
}

const ulidAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func newULID() string {
	var random [16]byte
	_, _ = rand.Read(random[:])
	id := make([]byte, 26)
	ms := time.Now().UnixMilli()
	for i := 9; i >= 0; i-- {
		id[i] = ulidAlphabet[ms&31]
		ms >>= 5
	}
	for i := range random {
		id[10+i] = ulidAlphabet[random[i]&31]
	}
	return string(id)
}

var (
	ulidPattern  = regexp.MustCompile(`\b[0-7][0-9A-HJKMNP-TV-Z]{25}\b`)
	uuidPattern  = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	hashPattern  = regexp.MustCompile(`\b[0-9a-f]{40}\b`)
	timePattern  = regexp.MustCompile(`(_ms":)(1[0-9]{12})\b`)
	buildInfo    = regexp.MustCompile(`("build_id":)"[^"]*"(,"build_seq":)[0-9]+`)
	epochPattern = regexp.MustCompile(`(epoch":)[0-9]+`)
	revPattern   = regexp.MustCompile(`"n":[0-9]{8,}`)
	portPattern  = regexp.MustCompile(`"port":[0-9]+`)
)

// normalize replaces what differs between machines and runs, so that a new
// recording of the same Chasm changes the examples as little as possible.
func normalize(log, home, channel string) string {
	// macOS reports a temporary directory under /private as well.
	for _, path := range []string{"/private" + home, home} {
		log = strings.ReplaceAll(log, path, "/Users/dev")
		// The fake Claude names the directory of a project after its path.
		log = strings.ReplaceAll(log, strings.NewReplacer("/", "-", ".", "-").Replace(path), "-Users-dev")
	}
	log = strings.ReplaceAll(log, channel, "test-examples")
	log = replaceEach(ulidPattern, log, func(n int) string { return fmt.Sprintf("01REKKVTEST%015d", n) })
	log = replaceEach(uuidPattern, log, func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) })
	log = replaceEach(hashPattern, log, func(n int) string { return fmt.Sprintf("%040d", n) })
	log = buildInfo.ReplaceAllString(log, `$1"test"${2}1`)
	log = epochPattern.ReplaceAllString(log, `${1}1`)
	log = replaceEach(revPattern, log, func(n int) string { return fmt.Sprintf(`"n":%d`, n) })
	log = replaceEach(portPattern, log, func(n int) string { return fmt.Sprintf(`"port":%d`, 8000+n) })

	seconds := map[string]string{}
	return timePattern.ReplaceAllStringFunc(log, func(m string) string {
		parts := timePattern.FindStringSubmatch(m)
		if seconds[parts[2]] == "" {
			seconds[parts[2]] = strconv.Itoa(1800000000000 + 1000*len(seconds))
		}
		return parts[1] + seconds[parts[2]]
	})
}

// replaceEach gives each different match its own number, in the order in
// which they appear.
func replaceEach(re *regexp.Regexp, s string, name func(n int) string) string {
	names := map[string]string{}
	return re.ReplaceAllStringFunc(s, func(m string) string {
		if names[m] == "" {
			names[m] = name(len(names) + 1)
		}
		return names[m]
	})
}
