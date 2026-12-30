package chasm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"rekku/internal/protocol"
)

// The tests run this test binary again as a fake bridge. This variable holds
// its directory, where it keeps what a real chasmd keeps.
const fakeBridgeEnv = "REKKU_FAKE_BRIDGE"

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeBridgeEnv); dir != "" && slices.Equal(os.Args[1:], []string{"ctl", "bridge"}) {
		fakeBridge(dir)
		return
	}
	os.Exit(m.Run())
}

// fakeBridge answers as "chasm ctl bridge" does. The file "mode" in its
// directory changes what it does at the start, and the text of a prompt what
// it does with the prompt.
func fakeBridge(dir string) {
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "CHASM_") && v != "CHASM_CHANNEL=test-fake" {
			fmt.Fprintln(os.Stderr, "unexpected variable", v)
			os.Exit(3)
		}
	}
	record(dir, "starts", "start")
	mode, _ := os.ReadFile(filepath.Join(dir, "mode"))
	if message, ok := strings.CutPrefix(string(mode), "die: "); ok {
		fmt.Fprintln(os.Stderr, message)
		os.Exit(1)
	}
	if string(mode) == "orphan" {
		child := exec.Command("/bin/sh", "-c", `while test -d "$0"; do sleep 0.1; done`, dir)
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(5)
		}
	}
	fmt.Println(welcome)
	fetches := map[string]int{}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		var say struct{ Say *string }
		if json.Unmarshal(sc.Bytes(), &say) == nil && say.Say != nil {
			fmt.Println(*say.Say)
			continue
		}
		record(dir, "commands", sc.Text())
		if refused := strings.TrimPrefix(string(mode), "refuse "); refused != string(mode) && strings.Contains(sc.Text(), refused) {
			fmt.Println(bridgeRefuses(sc.Text()))
			continue
		}
		var cmd struct {
			Subscribe *struct {
				ID    uint32
				Topic variant
			}
			Fetch *struct {
				ID   uint32
				What variant
			}
			Act *struct {
				ActionID string `json:"action_id"`
				Action   json.RawMessage
			}
		}
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			fmt.Println(`{"Error":{"message":"not a command"}}`)
			continue
		}
		switch {
		case cmd.Subscribe != nil:
			fakeSnapshot(dir, cmd.Subscribe.ID, cmd.Subscribe.Topic.name)
		case cmd.Fetch != nil:
			body, err := os.ReadFile(filepath.Join(dir, "fetch"))
			// Each line of the file for a kind of fetch is one answer, and
			// the last one is for all later fetches.
			kind := cmd.Fetch.What.name
			if answers, kindErr := os.ReadFile(filepath.Join(dir, "fetch-"+kind)); kindErr == nil {
				lines := bytes.Split(answers, []byte("\n"))
				body, err = lines[min(fetches[kind], len(lines)-1)], nil
				fetches[kind]++
			}
			switch {
			case err != nil:
				body = []byte(`{"Ok":{"ItemContent":{"text":"the whole output","offset":0,"total":16}}}`)
			case string(body) == "crash":
				os.Exit(1)
			case string(body) == "silent":
				continue
			}
			fmt.Printf(`{"Fetched":{"id":%d,"body":%s}}`+"\n", cmd.Fetch.ID, body)
		case cmd.Act != nil:
			fakeAct(dir, cmd.Act.ActionID, cmd.Act.Action)
		}
	}
	record(dir, "ends", "stdin closed")
	if string(mode) == "stuck" {
		time.Sleep(time.Hour)
	}
}

const welcome = `{"Welcome":{"protocol":127,"instance":"i","build_id":"b","build_seq":1,"projection_epoch":1,"phase":{"Ready":{}}}}`

// bridgeRefuses returns what the bridge prints for a command that it cannot
// read.
func bridgeRefuses(command string) string {
	var body map[string]struct {
		ID       *uint32 `json:"id,omitempty"`
		ActionID string  `json:"action_id,omitempty"`
	}
	_ = json.Unmarshal([]byte(command), &body)
	for _, ids := range body {
		data, _ := json.Marshal(ids)
		return `{"Error":{"message":"cannot read the line",` + strings.TrimPrefix(string(data), "{") + `}`
	}
	return ""
}

func fakeSnapshot(dir string, id uint32, topic string) {
	body := ""
	switch topic {
	case "Workspace":
		// Without the file, the topic never arrives.
		data, err := os.ReadFile(filepath.Join(dir, "workspace"))
		if err != nil {
			return
		}
		body = string(data)
	case "Jobs":
		return // A test says the snapshots itself.
	case "Index":
		body = `{"rows":[{"Session":{"id":"` + testAgent + `","harness":"Claude","cwd":"/p","status":{"Idle":{}}}}]}`
		if data, err := os.ReadFile(filepath.Join(dir, "index")); err == nil {
			body = string(data)
		}
	case "Timeline":
		text := "hello"
		if _, err := os.Stat(filepath.Join(dir, "large")); err == nil {
			text = strings.Repeat("x", 2<<20)
		}
		body = `{"rows":[` + reply(1, "Complete", text) + `,` +
			timelineRow(2, "Complete", `{"ToolCall":{"tool":"Bash","name":"Bash","input":{"command":"ls"},"result":{"outcome":"Success","preview":"the","full":{"at":1}}}}`) + `]}`
	case "Live":
		request := `{"id":{"run":1,"provider":"q"},"req":{"Question":{"questions":[{"question":"Which?","options":[{"label":"A"}]}]}}}`
		if _, err := os.Stat(filepath.Join(dir, "answered")); err == nil {
			request = ""
		}
		body = `{"live":{"state":{"turn":{"Idle":{}},"open_requests":[` + request + `]},"queued":[],"outbox":[]}}`
		if data, err := os.ReadFile(filepath.Join(dir, "live")); err == nil {
			body = `{"live":` + string(data) + `}`
		}
	}
	fmt.Printf(`{"Topic":{"id":%d,"msg":{"Snapshot":{"sub":0,"seq":0,"body":{%q:%s}}}}}`+"\n", id, topic, body)
}

func fakeAct(dir, id string, action json.RawMessage) {
	ack := func(result string) {
		fmt.Printf(`{"Ack":{"action_id":%q,"result":%s}}`+"\n", id, result)
	}
	result := `{"Done":{}}`
	if data, err := os.ReadFile(filepath.Join(dir, "result")); err == nil {
		result = string(data)
	}
	receipt := filepath.Join(dir, "receipt-"+id)
	stored, err := os.ReadFile(receipt)
	if err == nil {
		if string(stored) != string(action) {
			ack(`{"Rejected":{"reason":{"PayloadMismatch":{}}}}`)
			return
		}
		ack(result)
		return
	}
	if strings.Contains(string(action), "never answered") {
		return
	}
	if silent, err := os.ReadFile(filepath.Join(dir, "silent")); err == nil && strings.Contains(string(action), string(silent)) {
		return
	}
	if strings.Contains(string(action), "too late") {
		ack(`{"Rejected":{"reason":{"AlreadyResolved":{}}}}`)
		return
	}
	_ = os.WriteFile(receipt, action, 0o600)
	if strings.Contains(string(action), `"Answer"`) {
		_ = os.WriteFile(filepath.Join(dir, "answered"), nil, 0o600)
	}
	if strings.Contains(string(action), "crash first") {
		os.Exit(1)
	}
	ack(result)
}

func record(dir, file, text string) {
	f, err := os.OpenFile(filepath.Join(dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(4)
	}
	defer f.Close()
	fmt.Fprintln(f, text)
}

// clientTest runs a client with a fake bridge.
type clientTest struct {
	t      *testing.T
	dir    string
	client *Client
	stop   func()

	mu       sync.Mutex
	states   []protocol.Chasm
	lists    [][]protocol.Agent
	projects [][]protocol.Project
	setups   [][]protocol.Setup
	usage    [][]protocol.UsagePlan
}

func newClientTest(t *testing.T, change func(*Client)) *clientTest {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ct := &clientTest{t: t, dir: t.TempDir()}
	t.Setenv(fakeBridgeEnv, ct.dir)
	t.Setenv("CHASM_SESSION", "must not reach the bridge")
	// With -race, each fake bridge would sleep for a second before it ends.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	ct.client = New(Config{
		Bridge:  exe,
		Channel: "test-fake",
		OnState: func(st protocol.Chasm) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			ct.states = append(ct.states, st)
		},
		OnAgents: func(list []protocol.Agent) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			ct.lists = append(ct.lists, list)
		},
		OnProjects: func(list []protocol.Project) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			ct.projects = append(ct.projects, list)
		},
		OnSetups: func(list []protocol.Setup) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			ct.setups = append(ct.setups, list)
		},
		OnUsage: func(list []protocol.UsagePlan) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			ct.usage = append(ct.usage, list)
		},
	})
	ct.client.backoffMin = 5 * time.Millisecond
	ct.client.backoffMax = 20 * time.Millisecond
	if change != nil {
		change(ct.client)
	}
	return ct
}

func (ct *clientTest) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ct.client.Run(ctx)
	}()
	ct.stop = sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			ct.t.Error("the client did not stop")
		}
	})
	ct.t.Cleanup(ct.stop)
}

// captureLog returns what the test logs. slog.SetDefault also changes the
// output and the flags of the package log.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	return &out
}

// write puts a file into the directory of the fake bridge.
func (ct *clientTest) write(file, content string) {
	ct.t.Helper()
	if err := os.WriteFile(filepath.Join(ct.dir, file), []byte(content), 0o600); err != nil {
		ct.t.Fatal(err)
	}
}

// say makes the running fake bridge print lines.
func (ct *clientTest) say(lines ...string) {
	ct.client.mu.Lock()
	defer ct.client.mu.Unlock()
	for _, l := range lines {
		ct.client.proc.send(encode(map[string]string{"Say": l}))
	}
}

func (ct *clientTest) state(want protocol.ChasmState) {
	ct.t.Helper()
	ct.eventually("the state "+string(want), func() bool { return ct.client.State().State == want })
}

// open opens the chat of the test agent and takes its first messages.
func (ct *clientTest) open() *Chat {
	ct.t.Helper()
	chat, err := ct.client.OpenChat(testAgent, 30)
	if err != nil {
		ct.t.Fatal(err)
	}
	for range 5 {
		receive(ct.t, chat)
	}
	return chat
}

// count returns how many commands for the bridge contain text.
func (ct *clientTest) count(text string) int {
	n := 0
	for _, l := range ct.lines("commands") {
		if strings.Contains(l, text) {
			n++
		}
	}
	return n
}

func (ct *clientTest) lines(file string) []string {
	data, _ := os.ReadFile(filepath.Join(ct.dir, file))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

// waitLimit is long, because a loaded machine can be slow.
const waitLimit = time.Minute

func (ct *clientTest) eventually(what string, ok func() bool) {
	ct.t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !ok() {
		if time.Now().After(deadline) {
			ct.t.Fatalf("not in time: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (ct *clientTest) connected() {
	ct.t.Helper()
	ct.eventually("a connection with an agent list", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return ct.client.State().State == protocol.ChasmConnected && len(ct.lists) > 0
	})
}

// run runs an action of the phone that gives no revision.
func (ct *clientTest) run(msg protocol.ClientMessage) error {
	ct.t.Helper()
	ok, err := ct.client.Act(context.Background(), msg)
	if ok.Rev != nil {
		ct.t.Errorf("%T gives the revision %d", msg, *ok.Rev)
	}
	return err
}

func prompt(action, text string) protocol.Prompt {
	return protocol.Prompt{Action: action, Agent: testAgent, Text: text, Mode: protocol.ModeSteer}
}

func receive(t *testing.T, chat *Chat) protocol.ServerMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	msg, err := chat.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestClientConnects(t *testing.T) {
	ct := newClientTest(t, nil)
	if st := ct.client.State(); st.State != protocol.ChasmConnecting {
		t.Errorf("first state = %+v", st)
	}
	ct.start()
	ct.connected()
	if list := ct.lists[0]; len(list) != 1 || list[0].Agent != testAgent {
		t.Errorf("agents = %+v", list)
	}
	ct.stop()
	if ends := ct.lines("ends"); len(ends) != 1 {
		t.Errorf("the bridge did not end by its stdin: %q", ends)
	}
}

func TestClientKeepsAgentsOverRestart(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	err := ct.run(prompt(testAction, "crash first"))
	wantCode(t, err, protocol.ErrorChasmUnavailable)
	ct.eventually("a second start", func() bool { return len(ct.lines("starts")) == 2 })
	ct.connected()

	// The retry has the same action, and Chasm has its result.
	ct.eventually("the retry", func() bool {
		return ct.run(prompt(testAction, "crash first")) == nil
	})
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if len(ct.lists) != 1 {
		t.Errorf("the lost connection changed the agent list: %+v", ct.lists)
	}
	var states []string
	for _, st := range ct.states {
		states = append(states, string(st.State))
	}
	wantLines(t, "states", states, []string{"connected", "connecting", "connected"})
}

func TestClientSubscriptionIDsAreNew(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	for range 2 {
		chat, err := ct.client.OpenChat(testAgent, 30)
		if err != nil {
			t.Fatal(err)
		}
		receive(t, chat)
		chat.Close()
	}
	_ = ct.run(prompt(testAction, "crash first"))
	ct.eventually("a new jobs subscription, which is the last one", func() bool { return ct.count(`"Jobs"`) == 2 })
	seen := map[uint32]bool{}
	for _, l := range ct.lines("commands") {
		var cmd struct{ Subscribe *struct{ ID uint32 } }
		if err := json.Unmarshal([]byte(l), &cmd); err != nil {
			t.Fatal(err)
		}
		if cmd.Subscribe != nil {
			if seen[cmd.Subscribe.ID] {
				t.Errorf("subscription ID %d is used two times", cmd.Subscribe.ID)
			}
			seen[cmd.Subscribe.ID] = true
		}
	}
	if len(seen) != 10 {
		t.Errorf("%d subscriptions, want 10", len(seen))
	}
}

func TestClientOrdersAgentsAsTheMac(t *testing.T) {
	ct := newClientTest(t, nil)
	rows := append([]string{chat("a1", "a", "/a", 1, ""), chat("b1", "b", "/b", 1, "")}, orderRows...)
	ct.write("index", `{"rows":[`+strings.Join(rows, ",")+`]}`)
	ct.write("workspace", `{"sidebar_projects":["b","a"]}`)
	ct.start()
	ct.eventually("the order of the sidebar", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		if len(ct.lists) == 0 {
			return false
		}
		list := ct.lists[len(ct.lists)-1]
		return len(list) == 2 && list[0].Agent == "b1" && list[1].Agent == "a1"
	})
	ct.mu.Lock()
	defer ct.mu.Unlock()
	for _, list := range ct.lists {
		if len(list) == 0 {
			t.Error("the phone got an empty list before the index arrived")
		}
	}
}

func TestClientOutdated(t *testing.T) {
	// What the three ways print that end the bridge for another version.
	for _, message := range []string{
		"Error: chasmd (build 9) speaks protocol 200..=210, this chasm speaks 127; restart it",
		"Error: chasmd answered with protocol 200, which this chasm doesn't speak",
		"Error: chasmd refused: OlderBuild { build_seq: 9 }",
	} {
		t.Run(message, func(t *testing.T) { testOutdated(t, message) })
	}
}

func testOutdated(t *testing.T, message string) {
	ct := newClientTest(t, nil)
	ct.write("mode", "die: "+message)
	ct.start()
	ct.eventually("three starts", func() bool { return len(ct.lines("starts")) >= 3 })
	want := protocol.Chasm{State: protocol.ChasmOutdated, Message: "Chasm was updated, run `just chasm-bridge`"}
	if st := ct.client.State(); st != want {
		t.Errorf("state = %+v", st)
	}
	wantCode(t, ct.run(prompt(testAction, "x")), protocol.ErrorChasmUnavailable)
	_, err := ct.client.OpenChat(testAgent, 30)
	wantCode(t, err, protocol.ErrorChasmUnavailable)
	ct.write("mode", "")
	ct.connected()
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if len(ct.states) != 2 {
		t.Errorf("the state changed too often: %+v", ct.states)
	}
}

func TestClientMissingBridge(t *testing.T) {
	ct := newClientTest(t, nil)
	exe := ct.client.cfg.Bridge
	bridge := filepath.Join(ct.dir, "chasm")
	ct.client.cfg.Bridge = bridge
	ct.start()
	ct.eventually("a message about the bridge", func() bool {
		st := ct.client.State()
		return st.State == protocol.ChasmConnecting && strings.Contains(st.Message, "just chasm-bridge")
	})
	if err := os.Symlink(exe, bridge); err != nil {
		t.Fatal(err)
	}
	ct.connected()
	if st := ct.client.State(); st.Message != "" {
		t.Errorf("state = %+v", st)
	}
}

func TestClientAckTimeout(t *testing.T) {
	ct := newClientTest(t, func(c *Client) {
		c.answerTimeout = 50 * time.Millisecond
		c.actionLife = 200 * time.Millisecond
	})
	ct.start()
	ct.connected()
	wantCode(t, ct.run(prompt(testAction, "never answered")), protocol.ErrorChasmUnavailable)
	// The bridge would send the action to a later chasmd, long after the
	// phone gave up on it.
	ct.eventually("a new bridge", func() bool { return len(ct.lines("starts")) == 2 })
	ct.connected()
	ct.client.answerTimeout, ct.client.actionLife = waitLimit, waitLimit
	if err := ct.run(prompt(testPrompt, "x")); err != nil {
		t.Fatal(err)
	}
	if n := ct.count(`"Act"`); n != 2 {
		t.Errorf("the bridges got %d actions, want the old one and the new one", n)
	}
}

func TestClientFollowsPhase(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	daemon := func(phase string) string {
		return `{"Topic":{"id":2,"msg":{"Delta":{"sub":0,"seq":1,"ops":[{"Upsert":{"Daemon":{"phase":` + phase + `}}}]}}}}`
	}
	ct.say(
		daemon(`{"Recovering":{"done":1,"total":3}}`), daemon(`{"Recovering":{"done":2,"total":3}}`),
		daemon(`{"Failed":{"errors":["disk"]}}`), `{"Topic":{"id":2,"msg":{"Delta":{"ops":[{"Upsert":{"Daemon":{}}}]}}}}`)
	ct.eventually("the failure", func() bool { return strings.Contains(ct.client.State().Message, "has a problem") })
	wantCode(t, ct.run(prompt(testAction, "x")), protocol.ErrorChasmUnavailable)

	ct.say(daemon(`{"ShuttingDown":{}}`), daemon(`{"Ready":{}}`), `{"DaemonReady":{}}`)
	ct.state(protocol.ChasmConnected)
	if err := ct.run(prompt(testAction, "x")); err != nil {
		t.Error(err)
	}
	ct.mu.Lock()
	defer ct.mu.Unlock()
	var states []string
	for _, st := range ct.states {
		states = append(states, strings.TrimSpace(string(st.State)+" "+st.Message))
	}
	wantLines(t, "states", states, []string{
		"connected", "connecting Chasm is starting", "connecting Chasm has a problem on the Mac", "connecting Chasm is stopping", "connected",
	})
}

func TestClientFollowsPhaseOfNewConnection(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	chat := ct.open()
	ct.say(`{"Disconnected":{}}`)
	ct.state(protocol.ChasmConnecting)
	wantCode(t, ct.run(prompt(testAction, "x")), protocol.ErrorChasmUnavailable)
	// The other topics can arrive before the Index has the new phase.
	ct.say(strings.Replace(welcome, `"Ready":{}`, `"Recovering":{"done":0,"total":1}`, 1),
		`{"Topic":{"id":4,"msg":{"Snapshot":{"body":{"Timeline":{"rows":[`+reply(9, "Complete", "after the restart")+`]}}}}}}`)
	if msg, ok := receive(t, chat).(protocol.Chat); !ok || len(msg.Items) != 1 || msg.Items[0].Text != "after the restart" {
		t.Errorf("message = %+v", msg)
	}
	if st := ct.client.State(); st.Message != "Chasm is starting" {
		t.Errorf("state = %+v", st)
	}
	ct.say(`{"Topic":{"id":2,"msg":{"Snapshot":{"body":{"Index":{"rows":[{"Daemon":{"phase":{"Ready":{}}}}]}}}}}}`)
	ct.state(protocol.ChasmConnected)
}

func TestClientRefusedChat(t *testing.T) {
	for _, topic := range []string{"Timeline", "Live"} {
		t.Run(topic, func(t *testing.T) {
			ct := newClientTest(t, nil)
			ct.write("mode", "refuse "+topic)
			ct.start()
			ct.connected()
			chat, err := ct.client.OpenChat(testAgent, 30)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
			defer cancel()
			for err == nil {
				_, err = chat.Next(ctx)
			}
			wantCode(t, err, protocol.ErrorChasmUnavailable)
			wantCode(t, chat.LoadOlder(nil), protocol.ErrorChasmUnavailable)
			chat.Close()
			// Only the subscription that the bridge took must end.
			ct.eventually("the end of the other subscription", func() bool { return ct.count(`"Unsubscribe"`) == 1 })
		})
	}
}

func TestClientRefusedCommands(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("mode", "refuse refused by the bridge")
	ct.start()
	ct.connected()
	wantCode(t, ct.run(prompt(testAction, "refused by the bridge")), protocol.ErrorRejected)

	// The chat goes on if the bridge refuses a later command for it.
	chat := ct.open()
	ct.say(bridgeRefuses(string(LoadOlder(4))),
		`{"Topic":{"id":4,"msg":{"Delta":{"ops":[`+upsert(reply(9, "Complete", "new"))+`]}}}}`)
	if msg, ok := receive(t, chat).(protocol.ChatUpdate); !ok || len(msg.Items) != 1 {
		t.Errorf("message = %+v", msg)
	}
}

func TestBridgeErrorHidesTheText(t *testing.T) {
	c := New(Config{})
	acked := make(chan variant, 1)
	c.acks[testAction] = &ack{expiry: time.NewTimer(time.Hour), waiters: []chan variant{acked}}
	c.bridgeError(json.RawMessage(`{"message":"cannot read the line: invalid type: string \"a \\\"private\\\" prompt\", expected struct Text at line 1","action_id":"` + testAction + `"}`))
	want := `cannot read the line: invalid type: string "…", expected struct Text at line 1`
	if got := string((<-acked).body); !strings.Contains(got, strings.ReplaceAll(want, `"`, `\"`)) || strings.Contains(got, "private") {
		t.Errorf("reason = %s, want %s", got, want)
	}
}

func TestClientRefusedLiveState(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("mode", "refuse Live")
	ct.client.answerTimeout = waitLimit
	ct.start()
	ct.connected()
	start := time.Now()
	wantCode(t, ct.run(firstAnswer), protocol.ErrorChasmUnavailable)
	if time.Since(start) >= waitLimit {
		t.Error("the answer waited for a live state that cannot come")
	}
}

func TestClientJoinsRepeatedAction(t *testing.T) {
	ct := newClientTest(t, func(c *Client) { c.answerTimeout = waitLimit })
	ct.start()
	ct.connected()
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- ct.run(prompt(testAction, "never answered")) }()
	}
	ct.eventually("two waiters", func() bool {
		ct.client.mu.Lock()
		defer ct.client.mu.Unlock()
		a := ct.client.acks[testAction]
		return a != nil && len(a.waiters) == 2
	})
	ct.say(`{"Ack":{"action_id":"` + testAction + `","result":{"Done":{}}}}`)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if n := ct.count(`"Act"`); n != 1 {
		t.Errorf("the bridge got the action %d times", n)
	}
}

func TestClientLoadsOlder(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	chat := ct.open()
	ct.say(`{"Topic":{"id":4,"msg":{"Snapshot":{"body":{"Timeline":{"rows":[` + reply(5, "Complete", "new") + `],"older":{"epoch":1,"before":5}}}}}}}`)
	if msg, ok := receive(t, chat).(protocol.Chat); !ok || !msg.Older {
		t.Fatalf("message = %+v", msg)
	}
	if err := chat.LoadOlder(nil); err != nil {
		t.Fatal(err)
	}
	ct.eventually("the command", func() bool { return ct.count(`{"LoadOlder":{"id":4}}`) == 1 })
	ct.say(`{"Topic":{"id":4,"msg":{"PageAdded":{"rows":[` + reply(4, "Complete", "old") + `]}}}}`)
	if msg, ok := receive(t, chat).(protocol.ChatOlder); !ok || msg.Older || len(msg.Items) != 1 {
		t.Errorf("message = %+v", msg)
	}
}

func TestClientFetchFailures(t *testing.T) {
	for _, tt := range []struct {
		name, fetch string
		cut         bool // The phone gets the start of the output.
	}{
		{"no content", `{"Err":{"NotFound":{}}}`, true},
		{"unknown content", `{"Ok":{"Invented":{}}}`, true},
		{"error", `{"Err":{"Internal":{"message":"disk"}}}`, false},
		{"no answer", "silent", false},
		{"lost bridge", "crash", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := newClientTest(t, func(c *Client) {
				if tt.fetch == "silent" {
					c.answerTimeout = 50 * time.Millisecond
				}
			})
			ct.write("fetch", tt.fetch)
			ct.start()
			ct.connected()
			sections, cut, err := ct.open().OpenItem(context.Background(), "i2")
			if !tt.cut {
				wantCode(t, err, protocol.ErrorChasmUnavailable)
			} else if err != nil || !cut || len(sections) != 2 || sections[1].Text != "the" {
				t.Errorf("item = %+v, %v, %v", sections, cut, err)
			}
		})
	}
}

func TestClientKillsStuckBridge(t *testing.T) {
	ct := newClientTest(t, func(c *Client) { c.stopTimeout = 50 * time.Millisecond })
	ct.write("mode", "stuck")
	ct.start()
	ct.connected()
	ct.stop()
}

// A process that the bridge left behind can keep the bridge's stdout open.
func TestClientLeavesOrphanBehind(t *testing.T) {
	ct := newClientTest(t, func(c *Client) { c.stopTimeout = 50 * time.Millisecond })
	ct.write("mode", "orphan")
	ct.start()
	ct.connected()
	wantCode(t, ct.run(prompt(testAction, "crash first")), protocol.ErrorChasmUnavailable)
	ct.eventually("a second start", func() bool { return len(ct.lines("starts")) == 2 })
	ct.connected()
	ct.stop()
}

func TestClientRejection(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	wantCode(t, ct.run(prompt(testAction, "too late")), protocol.ErrorOutdated)
	other := prompt(testAction, "x")
	other.Agent = testPrompt
	wantCode(t, ct.run(other), protocol.ErrorUnknownAgent)
}

func TestClientActsOnArchivedAgent(t *testing.T) {
	ct := newClientTest(t, nil)
	const codex = "01REKKVTEST000000000000009"
	ct.write("index", `{"rows":[`+sessionRow(`"harness":"Claude","status":{"Idle":{}},"disposition":{"Archived":{"since_ms":1}}`)+
		`,{"Session":{"id":"`+codex+`","harness":"Codex","status":{"Idle":{}}}}]}`)
	ct.start()
	ct.connected()
	act := func(msg protocol.ClientMessage) error { return ct.run(msg) }
	if err := act(protocol.Unarchive{Action: testAction, Agent: testAgent, Archive: testPrompt}); err != nil {
		t.Errorf("unarchive: %v", err)
	}
	// The phone sends an archive again when it did not get the answer. By
	// then the agent has left the list.
	if err := act(protocol.Archive{Action: testPrompt, Agent: testAgent}); err != nil {
		t.Errorf("archive again: %v", err)
	}
	wantCode(t, act(protocol.Wake{Action: testAction, Agent: testAgent}), protocol.ErrorUnknownAgent)
	wantCode(t, act(protocol.Archive{Action: testAction, Agent: codex}), protocol.ErrorUnknownAgent)

	ct.say(`{"Disconnected":{}}`)
	ct.state(protocol.ChasmConnecting)
	wantCode(t, act(protocol.Unarchive{Action: testAction, Agent: testAgent, Archive: testPrompt}), protocol.ErrorChasmUnavailable)
}

func TestClientReplaysAnswer(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	answer := firstAnswer
	for i := range 2 {
		// The second time, the question is not open any more.
		if err := ct.run(answer); err != nil {
			t.Fatalf("answer %d: %v", i+1, err)
		}
	}
	answer.Action = testPrompt
	wantCode(t, ct.run(answer), protocol.ErrorOutdated)
	ct.eventually("the end of both live states", func() bool { return ct.count(`"Unsubscribe"`) == 2 })
}

// firstAnswer answers the question of the fake bridge.
var firstAnswer = protocol.Answer{
	Action: testAction, Agent: testAgent, Request: "1:q",
	Answers: []protocol.QuestionAnswer{{Labels: []string{"A"}}},
}

func TestClientAnswersFromOpenChat(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	ct.open()
	if err := ct.run(firstAnswer); err != nil {
		t.Fatal(err)
	}
	if n := ct.count(`"Live"`); n != 1 {
		t.Errorf("%d subscriptions of the live state, want only the one of the chat", n)
	}
}

func TestClientChat(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	_, err := ct.client.OpenChat(testPrompt, 30)
	wantCode(t, err, protocol.ErrorUnknownAgent)

	chat, err := ct.client.OpenChat(testAgent, 30)
	if err != nil {
		t.Fatal(err)
	}
	if msg, ok := receive(t, chat).(protocol.Chat); !ok || len(msg.Items) != 2 {
		t.Errorf("first message = %+v", msg)
	}
	if msg, ok := receive(t, chat).(protocol.ChatState); !ok || len(msg.Requests) != 1 {
		t.Errorf("second message = %+v", msg)
	}
	if msg, ok := receive(t, chat).(protocol.Compose); !ok {
		t.Errorf("third message = %+v", msg)
	}
	if msg, ok := receive(t, chat).(protocol.Settings); !ok {
		t.Errorf("fourth message = %+v", msg)
	}
	if msg, ok := receive(t, chat).(protocol.Commands); !ok {
		t.Errorf("fifth message = %+v", msg)
	}

	sections, cut, err := chat.OpenItem(context.Background(), "i2")
	if err != nil || cut || len(sections) != 2 || sections[1].Text != "the whole output" {
		t.Errorf("item = %+v, %v, %v", sections, cut, err)
	}
	_, _, err = chat.OpenItem(context.Background(), "i7")
	wantCode(t, err, protocol.ErrorUnknownItem)

	// A new bridge gives the open chat again.
	_ = ct.run(prompt(testAction, "crash first"))
	if msg, ok := receive(t, chat).(protocol.Chat); !ok || len(msg.Items) != 2 {
		t.Errorf("message after the restart = %+v", msg)
	}

	chat.Close()
	if _, err := chat.Next(context.Background()); !errors.Is(err, ErrChatClosed) {
		t.Errorf("a closed chat gives %v", err)
	}

	want := []string{
		`{"Subscribe":{"id":1,"topic":{"Workspace":{}}}}`,
		`{"Subscribe":{"id":2,"topic":{"Index":{}}}}`,
		`{"Subscribe":{"id":3,"topic":{"Jobs":{}}}}`,
		`{"Subscribe":{"id":4,"topic":{"Timeline":{"session":"` + testAgent + `","scope":{"Main":{}},"tail":30}}}}`,
		`{"Subscribe":{"id":5,"topic":{"Live":{"session":"` + testAgent + `"}}}}`,
		`{"Fetch":{"id":6,"what":{"ItemContent":{"session":"` + testAgent + `","item":"i2","offset":0,"max":262142}}}}`,
		`{"Act":{"action_id":"` + testAction + `","action":{"Send":{"session":"` + testAgent + `","text":"crash first","mode":"Steer"}}}}`,
		`{"Subscribe":{"id":7,"topic":{"Workspace":{}}}}`,
		`{"Subscribe":{"id":8,"topic":{"Index":{}}}}`,
		`{"Subscribe":{"id":9,"topic":{"Jobs":{}}}}`,
		`{"Subscribe":{"id":10,"topic":{"Timeline":{"session":"` + testAgent + `","scope":{"Main":{}},"tail":30}}}}`,
		`{"Subscribe":{"id":11,"topic":{"Live":{"session":"` + testAgent + `"}}}}`,
		`{"Unsubscribe":{"id":10}}`,
		`{"Unsubscribe":{"id":11}}`,
	}
	ct.eventually("the last command", func() bool { return len(ct.lines("commands")) >= len(want) })
	wantLines(t, "commands", ct.lines("commands"), want)
}

func TestClientLargeLine(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("large", "")
	ct.start()
	ct.connected()
	chat, err := ct.client.OpenChat(testAgent, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer chat.Close()
	msg, ok := receive(t, chat).(protocol.Chat)
	if !ok || len(msg.Items) != 2 || !msg.Items[0].Cut || len(msg.Items[0].Text) != maxItemText {
		t.Errorf("chat = %d items", len(msg.Items))
	}
	if len(ct.lines("starts")) != 1 {
		t.Error("the bridge started again")
	}
}
