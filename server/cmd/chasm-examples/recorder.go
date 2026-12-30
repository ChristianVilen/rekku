package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	// edit is the ID of the newest edit of a queued prompt.
	edit string
	// task is the newest background task that ran, in the phone's form.
	task string
	// message is the ID of the last message of the past chat.
	message int64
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

// take records a line of the bridge, without the owner's settings and the
// numbers that change with each sample. It fails if the bridge refused a
// command.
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
			obj, ok := job.(object)
			if !ok {
				continue
			}
			for _, key := range []string{"pid", "pgid", "start_us", "procs", "cpu", "cpu5", "footprint"} {
				delete(obj, key)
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

// setUp runs a Chasm action that is not made from a message of the phone.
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
