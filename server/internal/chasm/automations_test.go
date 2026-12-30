package chasm

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"rekku/internal/protocol"
)

func TestAutomations(t *testing.T) {
	const (
		autoAsks    = "01REKKVTEST000000000000301"
		autoFail    = "01REKKVTEST000000000000302"
		autoGone    = "01REKKVTEST000000000000303"
		autoBack    = "01REKKVTEST000000000000304"
		autoWork    = "01REKKVTEST000000000000305"
		autoChanges = "01REKKVTEST000000000000306"
		autoFinding = "01REKKVTEST000000000000307"
		autoCodex   = "01REKKVTEST000000000000308"

		runAsks     = "01REKKVTEST000000000000401"
		runFail     = "01REKKVTEST000000000000402"
		runWork     = "01REKKVTEST000000000000403"
		runChange1  = "01REKKVTEST000000000000404"
		runChange2  = "01REKKVTEST000000000000405"
		runFind1    = "01REKKVTEST000000000000406"
		runFindSeen = "01REKKVTEST000000000000407"
		runDoneChat = "01REKKVTEST000000000000408"

		sessAsks = "01REKKVTEST000000000000501"
		sessWork = "01REKKVTEST000000000000502"
		sessDone = "01REKKVTEST000000000000503"
	)

	x := indexOf(t,
		`{"Daemon":{"phase":{"Ready":{}},"profiles":[{"id":"work","label":"Work","color":"#3b82f6","default":true},{"id":"home","label":"Home","color":"#10b981"}]}}`,
		`{"Project":{"id":"p1","name":"rekku","profile":"work","root":"/p1","common_git_dir":"/p1/.git"}}`,
		`{"Worktree":{"project":"p1","path":"/p1","branch":"main","main":true}}`,

		`{"Session":{"id":"`+sessAsks+`","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"`+autoAsks+`","run":"`+runAsks+`"},"status":{"Blocked":{}},"open_request":"Allow git push","effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":1800000050000}}}`,
		`{"Automation":{"id":"`+autoAsks+`","name":"Nightly check","project":"p1","profile":"home","harness":"Claude","created_ms":1800000001000,"latest":{"id":"`+runAsks+`","n":1,"begun_ms":1800000040000,"session":"`+sessAsks+`"}}}`,

		`{"Automation":{"id":"`+autoFail+`","name":"Dep audit","project":"p1","harness":"Claude","created_ms":1800000002000,"failing":{"code":"spawn","since_ms":1800000010000,"times":3,"run":{"id":"`+runFail+`","n":3,"begun_ms":1800000020000,"ended_ms":1800000030000,"outcome":{"Failed":{"code":"spawn","message":"binary missing\ncheck PATH"}},"seen":false}}}}`,

		`{"Automation":{"id":"`+autoGone+`","name":"Cleanup","project":"p1","harness":"Agy","created_ms":1800000025000,"paused":{"FolderGone":{"path":"/missing/repo"}}}}`,

		`{"Automation":{"id":"`+autoBack+`","name":"Recovered","project":"p1","harness":"Claude","created_ms":1800000001000,"latest":{"id":"01REKKVTEST000000000000499","n":1,"begun_ms":1800000010000,"ended_ms":1800000015000,"outcome":{"Failed":{"code":"folder_gone","message":"gone"}}}}}`,

		`{"Session":{"id":"`+sessWork+`","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"`+autoWork+`","run":"`+runWork+`"},"status":{"Working":{}},"clock":{"Working":{"since_ms":1800000045000}}}}`,
		`{"Automation":{"id":"`+autoWork+`","name":"Indexer","project":"p1","harness":"Claude","created_ms":1800000001000,"latest":{"id":"`+runWork+`","n":1,"begun_ms":1800000045000,"session":"`+sessWork+`"}}}`,

		`{"Automation":{"id":"`+autoChanges+`","name":"Refactor bot","project":"p1","harness":"Claude","created_ms":1800000001000,`+
			`"latest":{"id":"`+runChange1+`","n":2,"begun_ms":1800000010000,"ended_ms":1800000035000,"outcome":{"Reported":{"kind":"Quiet","text":"done"}},"left":{"Changes":{"files":3,"commits":0}},"waits":true,"seen":true},`+
			`"waiting":[{"id":"`+runChange2+`","n":1,"begun_ms":1800000005000,"ended_ms":1800000020000,"outcome":{"Reported":{"kind":"Quiet","text":"old"}},"left":{"Unknown":{"reason":"git error"}},"waits":true,"seen":false}]}}`,

		`{"Session":{"id":"`+sessDone+`","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"`+autoFinding+`","run":"`+runDoneChat+`"},"status":{"Idle":{}},"effective_attention":{"rank":"FinishedUnread","reason":{"TurnCompleted":{}},"cause_ms":1800000018000}}}`,
		`{"Automation":{"id":"`+autoFinding+`","name":"Security scan","project":"p1","harness":"Claude","created_ms":1800000001000,`+
			`"latest":{"id":"`+runFindSeen+`","n":3,"begun_ms":1800000030000,"ended_ms":1800000032000,"outcome":{"Reported":{"kind":"Attention","text":"Already read"}},"seen":true},`+
			`"finding":{"id":"`+runFind1+`","n":2,"begun_ms":1800000015000,"ended_ms":1800000022000,"outcome":{"Reported":{"kind":"Attention","text":"Found 2 CVEs\nDetails here"}},"seen":false}}}`,

		`{"Automation":{"id":"`+autoCodex+`","name":"Codex job","project":"p1","harness":"Codex","created_ms":1800000001000,"latest":{"id":"01REKKVTEST000000000000498","n":1,"begun_ms":1800000010000,"ended_ms":1800000040000,"outcome":{"Reported":{"kind":"Attention","text":"skip me"}},"seen":false}}}`,
	)

	got := x.automationsList()
	if len(got) != 8 {
		t.Fatalf("got %d automations, want 8:\n%+v", len(got), got)
	}

	wantOrder := []struct {
		auto string
		run  string
		kind protocol.AutomationState
	}{
		{autoAsks, runAsks, protocol.AutomationAsks},
		{autoFail, runFail, protocol.AutomationFailed},
		{autoGone, "", protocol.AutomationFailed},
		{autoWork, runWork, protocol.AutomationWorking},
		{autoChanges, runChange1, protocol.AutomationChanges},
		{autoChanges, runChange2, protocol.AutomationChanges},
		{autoFinding, runFind1, protocol.AutomationFinding},
		{autoFinding, runDoneChat, protocol.AutomationFinding},
	}
	for i, w := range wantOrder {
		if got[i].Automation != w.auto || got[i].Run != w.run || got[i].Kind != w.kind {
			t.Errorf("[%d] = (%s, %s, %s), want (%s, %s, %s)", i, got[i].Automation, got[i].Run, got[i].Kind, w.auto, w.run, w.kind)
		}
	}

	if got[0].Summary != "Allow git push" || got[0].Chat == nil || got[0].Chat.Title != "Nightly check" || got[0].Chat.Agent != sessAsks {
		t.Errorf("asks = %+v", got[0])
	}
	if !reflect.DeepEqual(got[0].Profile, &protocol.Profile{Label: "Home", Color: "#10b981"}) {
		t.Errorf("asks profile = %+v", got[0].Profile)
	}
	if got[1].Summary != "Couldn't start 3 times: binary missing …" || got[1].Detail == "" || got[1].Chat != nil {
		t.Errorf("failed = %+v", got[1])
	}
	if !reflect.DeepEqual(got[1].Profile, &protocol.Profile{Label: "Work", Color: "#3b82f6"}) {
		t.Errorf("failed profile = %+v", got[1].Profile)
	}
	if got[2].Summary != "Folder is gone" || got[2].Detail != "/missing/repo" {
		t.Errorf("folder gone = %+v", got[2])
	}
	if got[3].Summary != "Working" || got[3].Chat == nil || got[3].Chat.Agent != sessWork {
		t.Errorf("working = %+v", got[3])
	}
	if got[4].Summary != "Left 3 changed files" || !got[4].Seen {
		t.Errorf("changes 1 = %+v", got[4])
	}
	if got[5].Summary != "Left changes to review" || got[5].Detail != "git error" || got[5].Seen {
		t.Errorf("changes 2 = %+v", got[5])
	}
	if got[6].Summary != "Found 2 CVEs …" || got[6].Detail != "Found 2 CVEs\nDetails here" {
		t.Errorf("finding 1 = %+v", got[6])
	}
	if got[7].Summary != "Finished" || got[7].Chat == nil || got[7].Chat.Agent != sessDone {
		t.Errorf("finding 2 = %+v", got[7])
	}

	if !x.apply(parse(t, `{"Delta":{"ops":[{"Remove":{"Automation":{"id":"`+autoGone+`"}}}]}}`)) {
		t.Error("removing an automation did not report changed")
	}
	if after := x.automationsList(); len(after) != 7 {
		t.Errorf("after remove: %d automations, want 7", len(after))
	}
}

func TestAutomationsEdgeCases(t *testing.T) {
	baseRows := []string{
		`{"Project":{"id":"p1","name":"rekku","root":"/p1","common_git_dir":"/p1/.git"}}`,
		`{"Worktree":{"project":"p1","path":"/p1","branch":"main","main":true}}`,
	}

	t.Run("dedup priority asks over failed and changes, waits over finding", func(t *testing.T) {
		x := indexOf(t, append(slices.Clone(baseRows),
			`{"Session":{"id":"s-asks","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"a1","run":"r1"},"status":{"Blocked":{}},"open_request":"Allow tool","effective_attention":{"rank":"NeedsYou","reason":{"Approval":{"tool":"Bash"}},"cause_ms":2000}}}`,
			`{"Automation":{"id":"a1","name":"Nightly","project":"p1","harness":"Claude","created_ms":1000,`+
				`"latest":{"id":"r1","begun_ms":1500,"ended_ms":1800,"session":"s-asks","outcome":{"Failed":{"code":"err","message":"it crashed"}},"left":{"Changes":{"files":2,"commits":1}},"waits":true,"seen":false}}}`,
			`{"Automation":{"id":"a2","name":"Waiter","project":"p1","harness":"Claude","created_ms":1000,`+
				`"latest":{"id":"r2","begun_ms":1500,"ended_ms":1800,"outcome":{"Reported":{"kind":"Attention","text":"Look here"}},"left":{"Changes":{"files":1,"commits":1}},"waits":true,"seen":false},`+
				`"finding":{"id":"r2","begun_ms":1500,"ended_ms":1800,"outcome":{"Reported":{"kind":"Attention","text":"Look here"}},"seen":false}}}`,
		)...)
		got := x.automationsList()
		if len(got) != 2 {
			t.Fatalf("got %d runs, want 2: %+v", len(got), got)
		}
		if got[0].Automation != "a1" || got[0].Run != "r1" || got[0].Kind != protocol.AutomationAsks {
			t.Errorf("got[0] = %+v, want asks for a1/r1", got[0])
		}
		if got[1].Automation != "a2" || got[1].Run != "r2" || got[1].Kind != protocol.AutomationChanges || got[1].Summary != "Left 1 changed file and 1 commit" {
			t.Errorf("got[1] = %+v, want changes for a2/r2", got[1])
		}
	})

	t.Run("snoozed run chat is excluded", func(t *testing.T) {
		x := indexOf(t, append(slices.Clone(baseRows),
			`{"Session":{"id":"s-snoozed","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"a1","run":"r1"},"status":{"Working":{}},"disposition":{"Snoozed":{"since_ms":1}}}}`,
			`{"Automation":{"id":"a1","name":"Nightly","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r1","begun_ms":1500,"session":"s-snoozed"}}}`,
		)...)
		if got := x.automationsList(); len(got) != 0 {
			t.Errorf("got %+v, want empty", got)
		}
	})

	t.Run("failure summaries and detail clearing with chat", func(t *testing.T) {
		x := indexOf(t, append(slices.Clone(baseRows),
			`{"Session":{"id":"s-fail","harness":"Claude","cwd":"/p1","project":"p1","worktree":{"project":"p1","path":"/p1"},"role":{"AutomationRun":{}},"run_of":{"automation":"a-sess","run":"r-sess"},"status":{"Idle":{}}}}`,
			`{"Automation":{"id":"a-unable","name":"Unable","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r-unable","begun_ms":15000,"ended_ms":19000,"outcome":{"Reported":{"kind":"Unable","text":"API offline"}}}}}`,
			`{"Automation":{"id":"a-sess","name":"WithChat","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r-sess","begun_ms":15000,"ended_ms":18000,"session":"s-fail","outcome":{"Failed":{"code":"run","message":"it timed out"}}}}}`,
			`{"Automation":{"id":"a-norun","name":"NoRun","project":"p1","harness":"Claude","created_ms":1000,"failing":{"code":"config_err","since_ms":17000,"times":2}}}`,
		)...)
		got := x.automationsList()
		if len(got) != 3 {
			t.Fatalf("got %d, want 3: %+v", len(got), got)
		}
		if got[0].Automation != "a-unable" || got[0].Summary != "Couldn't check: API offline" || got[0].Detail != "API offline" {
			t.Errorf("unable = %+v", got[0])
		}
		if got[1].Automation != "a-sess" || got[1].Summary != "Failed: timed out" || got[1].Detail != "" || got[1].Chat == nil {
			t.Errorf("failed with session = %+v", got[1])
		}
		if got[2].Automation != "a-norun" || got[2].Run != "" || got[2].Summary != "Failed 2 times: config_err" || got[2].Detail != "" {
			t.Errorf("failing without run = %+v", got[2])
		}
	})

	t.Run("password at the length limit of the summary", func(t *testing.T) {
		failed, found := strings.Repeat("a", 160), strings.Repeat("b", 180)
		x := indexOf(t, append(slices.Clone(baseRows),
			`{"Automation":{"id":"a-fail","name":"Failed","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r1","begun_ms":1500,"ended_ms":3000,"outcome":{"Failed":{"code":"run","message":"`+failed+` postgres://admin:hunter2@db/x"}}}}}`,
			`{"Automation":{"id":"a-find","name":"Finding","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r2","begun_ms":1500,"ended_ms":2000,"outcome":{"Reported":{"kind":"Attention","text":"`+found+` postgres://admin:hunter2@db/x"}}}}}`,
		)...)
		got := x.automationsList()
		if len(got) != 2 {
			t.Fatalf("got %d, want 2: %+v", len(got), got)
		}
		if want := "Couldn't start: " + failed + " postgres://db/x"; got[0].Summary != want {
			t.Errorf("failed summary = %q, want %q", got[0].Summary, want)
		}
		if want := found + " postgres://db/x"; got[1].Summary != want {
			t.Errorf("finding summary = %q, want %q", got[1].Summary, want)
		}
	})

	t.Run("leftSummary variants and long finding preserves ellipsis", func(t *testing.T) {
		longText := strings.Repeat("å", maxSummary+5)
		x := indexOf(t, append(slices.Clone(baseRows),
			`{"Automation":{"id":"a-fc","name":"FilesAndCommits","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r1","begun_ms":1500,"ended_ms":4000,"left":{"Changes":{"files":2,"commits":3}},"waits":true}}}`,
			`{"Automation":{"id":"a-c1","name":"OneCommit","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r2","begun_ms":1500,"ended_ms":3000,"left":{"Changes":{"files":0,"commits":1}},"waits":true}}}`,
			`{"Automation":{"id":"a-f1","name":"OneFile","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r3","begun_ms":1500,"ended_ms":2000,"left":{"Changes":{"files":1,"commits":0}},"waits":true}}}`,
			`{"Automation":{"id":"a-long","name":"LongFinding","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r4","begun_ms":1500,"ended_ms":1000,"outcome":{"Reported":{"kind":"Attention","text":"`+longText+`"}},"seen":false}}}`,
		)...)
		got := x.automationsList()
		if len(got) != 4 {
			t.Fatalf("got %d, want 4: %+v", len(got), got)
		}
		if got[0].Summary != "Left 2 changed files and 3 commits" {
			t.Errorf("files+commits = %q", got[0].Summary)
		}
		if got[1].Summary != "Left 1 commit" {
			t.Errorf("one commit = %q", got[1].Summary)
		}
		if got[2].Summary != "Left 1 changed file" {
			t.Errorf("one file = %q", got[2].Summary)
		}
		if want := strings.Repeat("å", maxSummary) + " …"; got[3].Summary != want {
			t.Errorf("long finding summary = %q, want %q", got[3].Summary, want)
		}
	})
}

func TestAutomationFailureSeenAndID(t *testing.T) {
	automation := func(fields string) string {
		return `{"Automation":{"id":"a1","name":"Nightly","project":"p1","harness":"Claude","created_ms":1000,` + fields + `}}`
	}
	run := func(id string, ended int, seen bool) string {
		return fmt.Sprintf(`{"id":%q,"begun_ms":%d,"ended_ms":%d,"outcome":{"Failed":{"code":"spawn","message":"no binary"}},"seen":%v}`, id, ended-500, ended, seen)
	}
	failing := func(since int, seen bool, run string) string {
		return fmt.Sprintf(`"failing":{"code":"spawn","since_ms":%d,"times":2,"seen":%v,"run":%s}`, since, seen, run)
	}
	for _, tt := range []struct {
		name, fields string
		seen         bool
		id           string
	}{
		{"first run", failing(5000, false, run("r1", 5000, false)), false, "a1:5000"},
		{"next run with the same failure", failing(5000, false, run("r2", 9000, false)), false, "a1:5000"},
		{"owner opened an earlier run of the failure", failing(5000, true, run("r2", 9000, false)), true, "a1:5000"},
		{"owner opened this run", failing(5000, false, run("r2", 9000, true)), true, "a1:5000"},
		{"another failure", failing(12000, false, run("r3", 12000, false)), false, "a1:12000"},
		{"no failing, so the end of the run counts", `"latest":` + run("r1", 5000, false), false, "a1:5000"},
		{"folder is gone before a run", `"paused":{"FolderGone":{"path":"/p1"}}`, false, "a1:1000"},
	} {
		got := indexOf(t, automation(tt.fields)).automationsList()
		if len(got) != 1 || got[0].Kind != protocol.AutomationFailed || got[0].Seen != tt.seen || got[0].FailureID != tt.id {
			t.Errorf("%s: %+v, want seen %v and failure %s", tt.name, got, tt.seen, tt.id)
		}
	}

	finding := indexOf(t, automation(`"latest":{"id":"r1","begun_ms":1500,"ended_ms":2000,"outcome":{"Reported":{"kind":"Attention","text":"Look"}}}`)).automationsList()
	if len(finding) != 1 || finding[0].FailureID != "" {
		t.Errorf("finding = %+v, want no failure", finding)
	}
}

func TestMutedProject(t *testing.T) {
	var agents []protocol.Agent
	var runs []protocol.AutomationRun
	c := New(Config{
		OnAgents:      func(list []protocol.Agent) { agents = list },
		OnAutomations: func(list []protocol.AutomationRun) { runs = list },
	})
	c.subs[exampleIndex] = &subscription{apply: c.index.apply}
	index := func(msg string) {
		c.handle(fmt.Appendf(nil, `{"Topic":{"id":%d,"msg":%s}}`, exampleIndex, msg))
	}
	want := func(when string, muted bool) {
		t.Helper()
		if len(agents) != 1 || agents[0].Muted != muted {
			t.Errorf("%s: agents = %+v, want muted %v", when, agents, muted)
		}
		if len(runs) != 1 || runs[0].Muted != muted || runs[0].Chat == nil || runs[0].Chat.Muted != muted {
			t.Errorf("%s: automations = %+v, want muted %v", when, runs, muted)
		}
	}

	// The chat of the run has no project of its own.
	index(`{"Snapshot":{"body":{"Index":{"rows":[
		{"Project":{"id":"p1","name":"rekku","root":"/p1"}},
		{"Session":{"id":"s1","harness":"Claude","cwd":"/p1","project":"p1","status":{"Working":{}}}},
		{"Session":{"id":"s2","harness":"Claude","cwd":"/x","role":{"AutomationRun":{}},"run_of":{"automation":"a1","run":"r1"},"status":{"Working":{}}}},
		{"Automation":{"id":"a1","name":"Nightly","project":"p1","harness":"Claude","created_ms":1000,"latest":{"id":"r1","begun_ms":1500,"session":"s2"}}}
	]}}}}`)
	want("at first", false)
	index(`{"Delta":{"ops":[{"Upsert":{"Project":{"id":"p1","name":"rekku","root":"/p1","muted":true}}}]}}`)
	want("after the owner muted the project", true)
	index(`{"Delta":{"ops":[{"Upsert":{"Project":{"id":"p1","name":"rekku","root":"/p1"}}}]}}`)
	want("after the owner ended that", false)
}

func TestClientAutomationsAndMarkSeen(t *testing.T) {
	const (
		autoID   = "01REKKVTEST000000000000310"
		runID    = "01REKKVTEST000000000000410"
		autoSess = "01REKKVTEST000000000000510"
	)
	var got [][]protocol.AutomationRun
	var ct *clientTest
	ct = newClientTest(t, func(c *Client) {
		c.cfg.OnAutomations = func(list []protocol.AutomationRun) {
			ct.mu.Lock()
			defer ct.mu.Unlock()
			got = append(got, list)
		}
	})
	ct.write("index", `{"rows":[`+
		`{"Project":{"id":"p","name":"proj","root":"/p","common_git_dir":"/p/.git"}},`+
		`{"Worktree":{"project":"p","path":"/p","branch":"main","main":true}},`+
		`{"Session":{"id":"`+autoSess+`","harness":"Claude","cwd":"/p","project":"p","worktree":{"project":"p","path":"/p"},"role":{"AutomationRun":{}},"run_of":{"automation":"`+autoID+`","run":"`+runID+`"},"status":{"Idle":{}}}},`+
		`{"Automation":{"id":"`+autoID+`","name":"Watch","project":"p","harness":"Claude","created_ms":1000,"latest":{"id":"`+runID+`","n":1,"begun_ms":2000,"ended_ms":3000,"session":"`+autoSess+`","outcome":{"Reported":{"kind":"Attention","text":"Alert"}},"seen":false}}}`+
		`]}`)
	ct.start()
	ct.connected()

	ct.eventually("automations published", func() bool {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		return len(got) > 0 && len(got[len(got)-1]) == 1
	})

	if err := ct.client.Act(context.Background(), protocol.MarkAutomationSeen{Action: testAction, Run: runID}); err != nil {
		t.Fatalf("MarkAutomationSeen: %v", err)
	}
	if ct.count(`"MarkAutomationRunSeen":{"run":"`+runID+`"}`) != 1 {
		t.Errorf("commands = %q", ct.lines("commands"))
	}

	chat, err := ct.client.OpenChat(autoSess, 10)
	if err != nil {
		t.Fatalf("OpenChat(autoSess): %v", err)
	}
	chat.Close()
	if err := ct.client.Act(context.Background(), protocol.Prompt{Action: testPrompt, Agent: autoSess, Text: "follow up", Mode: protocol.ModeSteer}); err != nil {
		t.Fatalf("Act on autoSess: %v", err)
	}
	ct.say(jobsLine(jobsSub, 1, job(`{"Agent":{"session":"`+autoSess+`"}}`, "", "vite", webPage(5173))))
	ct.eventually("preview on autoSess", func() bool {
		return ct.client.CheckPreview(autoSess, 5173) == nil
	})
}
