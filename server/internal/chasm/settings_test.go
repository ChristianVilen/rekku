package chasm

// The JSON in this file is written by hand from Chasm's Rust types, for cases
// that the fake agents do not make.

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

const (
	opusOption  = `{"id":"opus","name":"Opus 5.5","efforts":["low","high"],"default":true,"default_effort":"high","resolved":"claude-opus-5-5","description":"For complex work\nand everyday tasks","speeds":[]}`
	haikuOption = `{"id":"haiku","name":"Haiku 5.5","resolved":"claude-haiku-5-5"}`
	testModels  = `"models":[` + opusOption + `,` + haikuOption + `]`

	aliveRun     = `"run":{"Running":{"run":1}}`
	inTurn       = `"turn":{"Running":{"turn":{"run":1,"n":1},"since_ms":1}}`
	betweenTurns = `"turn":{"Idle":{}}`
)

// settingsOf returns the settings of an agent with these fields in its index
// row and in its live state.
func settingsOf(t *testing.T, row, state string) protocol.Settings {
	t.Helper()
	v := newViewTestWith(t, indexOf(t, sessionRow(row)))
	v.view.live(liveLine(t, state))
	v.drain()
	return v.phone.settings
}

func liveLine(t *testing.T, state string) variant {
	t.Helper()
	return parse(t, `{"Snapshot":{"body":{"Live":{"live":{"state":{`+state+`}}}}}}`)
}

func TestModelSetting(t *testing.T) {
	const next = protocol.WhenNextTurn
	for _, tt := range []struct {
		name, row, state string
		want             protocol.Setting
	}{
		{"nothing known", ``, testModels, protocol.Setting{}},
		{"settings of the agent", `,"defaults":{"model":{"Set":{"value":"claude-haiku-5-5"}}}`, testModels, protocol.Setting{Now: "haiku"}},
		{"built-in default", `,"defaults":{"model":{"Fallback":{"value":"opus"}}}`, testModels, protocol.Setting{Now: "opus"}},
		{"chosen before the first run", `,"model":"opus","defaults":{"model":{"Set":{"value":"haiku"}}}`, testModels, protocol.Setting{Now: "opus"}},
		{"reported", ``, testModels + `,"model":"claude-opus-5-5"`, protocol.Setting{Now: "opus"}},
		{"chosen and taken", `,"model":"opus"`, testModels + `,"model":"claude-opus-5-5[1m]"`, protocol.Setting{Now: "opus"}},
		{"chosen", `,"model":"haiku"`, testModels + `,"model":"claude-opus-5-5"`, protocol.Setting{Now: "opus", Next: "haiku", When: next}},
		{"not in the list", `,"model":"haiku"`, testModels + `,"model":"claude-old-1"`, protocol.Setting{Now: "claude-old-1", Next: "haiku", When: next}},
		{"no list", `,"model":"haiku"`, `"model":"claude-opus-5-5"`, protocol.Setting{Now: "claude-opus-5-5"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsOf(t, `"harness":"Claude"`+tt.row, tt.state).Model; got != tt.want {
				t.Errorf("model = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFindModel(t *testing.T) {
	options := []modelOption{
		{ID: "opus", Name: "Opus", Resolved: "claude-opus-5-5"},
		{ID: "sonnet", Name: "Sonnet", Resolved: "claude-sonnet-5-5"},
		{ID: "sonnet[1m]", Name: "Sonnet 1M", Resolved: "claude-sonnet-5-5[1m]"},
		{ID: "openai/gpt-6", Name: "GPT"},
		{ID: "a/twin", Name: "Twin"},
		{ID: "b/twin", Name: "Twin"},
		{ID: "gemini-4-neon", Name: "Gemini 4 Neon"},
	}
	for id, want := range map[string]string{
		"opus":                                  "opus",
		"claude-opus-5-5":                       "opus",
		"claude-opus-5-5[1m]":                   "opus",
		"claude-sonnet-5-5[1m]":                 "sonnet[1m]",
		"claude-sonnet-5-5":                     "sonnet",
		"claude-opus-5-5@20260101":              "opus",
		"anthropic/claude-opus-5-5":             "opus",
		"us.anthropic.claude-opus-5-5-v1:0":     "opus",
		"eu.anthropic.claude-opus-5-5-v1:0[1m]": "opus",
		"mars.anthropic.claude-opus-5-5-v1:0":   "",
		"us.anthropic.claude-opus-5-5-vnext:0":  "",
		"gpt-6":                                 "openai/gpt-6",
		"twin":                                  "",
		"Twin":                                  "",
		"Gemini 4 Neon":                         "gemini-4-neon",
		"":                                      "",
		"claude-old-1":                          "",
	} {
		got := ""
		if o := findModel(options, id); o != nil {
			got = o.ID
		}
		if got != want {
			t.Errorf("%q is the model %q, want %q", id, got, want)
		}
	}
}

func TestEffortSetting(t *testing.T) {
	for _, tt := range []struct {
		name, row, state string
		want             protocol.Setting
	}{
		{"nothing known", ``, ``, protocol.Setting{}},
		{"default of the model", ``, testModels + `,"model":"claude-opus-5-5"`, protocol.Setting{Now: "high"}},
		{"default of the default model", ``, testModels, protocol.Setting{Now: "high"}},
		{"model without efforts", ``, testModels + `,"model":"claude-haiku-5-5"`, protocol.Setting{}},
		{"settings of the agent", `,"defaults":{"effort":{"Set":{"value":"low"}}}`, testModels, protocol.Setting{Now: "low"}},
		{"built-in default", `,"defaults":{"effort":{"Fallback":{"value":"medium"}}}`, testModels, protocol.Setting{Now: "medium"}},
		{"chosen before the first run", `,"effort":"low","defaults":{"effort":{"Set":{"value":"high"}}}`, testModels, protocol.Setting{Now: "low"}},
		{"reported", `,"defaults":{"effort":{"Set":{"value":"high"}}}`, `"effort":"low"`, protocol.Setting{Now: "low"}},
		{"chosen again", `,"effort":"low"`, `"effort":"low"`, protocol.Setting{Now: "low"}},
		{"chosen", `,"effort":"high"`, `"effort":"low",` + inTurn, protocol.Setting{Now: "low", Next: "high", When: protocol.WhenNextTurn}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsOf(t, `"harness":"Claude"`+tt.row, tt.state).Effort; got != tt.want {
				t.Errorf("effort = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestModeSetting(t *testing.T) {
	const claude, agy = `"harness":"Claude"`, `"harness":"Agy"`
	const plan = `,"mode":"Plan"`
	const ask, bypass = `,"mode":"Default","approvals":"Ask"`, `,"mode":"Bypass"`
	for _, tt := range []struct {
		name, row, state string
		want             protocol.Setting
	}{
		{"nothing known", claude, ``, protocol.Setting{Now: "default"}},
		{"settings of the agent", claude + `,"defaults":{"mode":{"Set":{"value":"bypassPermissions"}}}`, ``, protocol.Setting{Now: "bypass"}},
		{"chosen before the first run", claude + plan + `,"defaults":{"mode":{"Set":{"value":"acceptEdits"}}}`, ``, protocol.Setting{Now: "plan"}},
		{"reported", claude, `"mode":"bypassPermissions"`, protocol.Setting{Now: "bypass"}},
		{"own name", claude, `"mode":"dontAsk"`, protocol.Setting{Now: "dontAsk"}},
		{"chosen during a turn", claude + plan, `"mode":"default",` + aliveRun + `,` + inTurn, protocol.Setting{Now: "default", Next: "plan", When: "soon"}},
		{"chosen between turns", claude + plan, `"mode":"default",` + aliveRun + `,` + betweenTurns, protocol.Setting{Now: "default", Next: "plan", When: "nextTurn"}},
		{"unknown choice", claude + `,"mode":"Invented"`, `"mode":"plan"`, protocol.Setting{Now: "plan"}},

		{"agy skips approvals", agy, `"mode":"default"`, protocol.Setting{Now: "bypass"}},
		{"agy asks", agy + `,"approvals":"Ask"`, ``, protocol.Setting{Now: "default"}},
		{"agy in its own mode", agy + `,"approvals":"Ask"`, `"mode":"plan",` + aliveRun, protocol.Setting{Now: "plan"}},
		{"agy takes a mode", agy + plan + `,"approvals":"Ask"`, `"mode":"default",` + aliveRun + `,` + inTurn, protocol.Setting{Now: "default", Next: "plan", When: "nextTurn"}},
		{
			"agy stops the bypass after the turn", agy + ask + `,"run_approvals":"Skip"`, `"mode":"default",` + aliveRun + `,` + inTurn,
			protocol.Setting{Now: "bypass", Next: "default", When: "turnEnd"},
		},
		{
			"agy goes to plan from the bypass", agy + plan + `,"approvals":"Ask","run_approvals":"Skip"`, `"mode":"default",` + aliveRun,
			protocol.Setting{Now: "bypass", Next: "plan", When: "soon"},
		},
		{
			"agy restarts for the bypass", agy + bypass + `,"run_approvals":"Ask"`, `"mode":"plan",` + aliveRun + `,` + betweenTurns,
			protocol.Setting{Now: "plan", Next: "bypass", When: "soon"},
		},
		{"agy does not run", agy + bypass + `,"run_approvals":"Ask"`, `"mode":"plan"`, protocol.Setting{Now: "bypass"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsOf(t, tt.row, tt.state).Mode; got != tt.want {
				t.Errorf("mode = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestModes(t *testing.T) {
	for _, tt := range []struct {
		name, row, state, off string
	}{
		{"offered", ``, `"auto_unsupported":["haiku"],"model":"claude-opus-5-5"`, ""},
		{"settings", `,"defaults":{"auto_disabled":true}`, `"auto_unavailable":{"reason":"x"}`, "Disabled by Claude settings"},
		{"chosen model", `,"model":"haiku"`, `"auto_unsupported":["haiku"],"model":"claude-opus-5-5"`, "Unavailable for this model"},
		{"reported model", ``, `"auto_unsupported":["claude-opus-5-5"],"model":"claude-opus-5-5"`, "Unavailable for this model"},
		{"default model", ``, `"auto_unsupported":["default"]`, "Unavailable for this model"},
		{"reason of the agent", ``, `"auto_unavailable":{"reason":"Not in this plan","code":null}`, "Not in this plan"},
		{"no reason", ``, `"auto_unavailable":{}`, "Unavailable now"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := []protocol.ModeOption{{Mode: "default"}, {Mode: "acceptEdits"}, {Mode: "plan"}, {Mode: "auto", Off: tt.off}, {Mode: "bypass"}}
			if got := settingsOf(t, `"harness":"Claude"`+tt.row, tt.state).Modes; !slices.Equal(got, want) {
				t.Errorf("modes = %+v, want %+v", got, want)
			}
		})
	}
	want := []protocol.ModeOption{{Mode: "default"}, {Mode: "acceptEdits"}, {Mode: "plan"}, {Mode: "bypass"}}
	if got := settingsOf(t, `"harness":"Agy"`, ``).Modes; !slices.Equal(got, want) {
		t.Errorf("modes of agy = %+v, want %+v", got, want)
	}
}

func TestModelsOfTheSettings(t *testing.T) {
	opus := protocol.Model{
		Model: "opus", Name: "Opus 5.5", Description: "For complex work and everyday tasks",
		Efforts: []string{"low", "high"}, DefaultEffort: "high", Default: true,
	}
	haiku := protocol.Model{Model: "haiku", Name: "Haiku 5.5"}
	unreadable := `"models":[7,{"name":"no ID"},` + opusOption + `,{"id":"haiku","name":"Haiku 5.5","efforts":null,"future":{"a":1}}]`
	if got, want := settingsOf(t, `"harness":"Claude"`, unreadable).Models, []protocol.Model{opus, haiku}; !reflect.DeepEqual(got, want) {
		t.Errorf("models = %+v\nwant %+v", got, want)
	}

	// The settings of the agent name another default.
	opus.Default, haiku.Default = false, true
	row := `"harness":"Claude","defaults":{"model":{"Set":{"value":"claude-haiku-5-5"}}}`
	if got, want := settingsOf(t, row, testModels).Models, []protocol.Model{opus, haiku}; !reflect.DeepEqual(got, want) {
		t.Errorf("models = %+v\nwant %+v", got, want)
	}

	v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
	v.view.live(parse(t, `{"Snapshot":{"body":{"Live":{"live":{"state":{},"catalog":{`+testModels+`}}}}}}`))
	v.drain()
	if got := v.phone.settings.Models; len(got) != 2 {
		t.Errorf("models of the catalog = %+v", got)
	}
}

// change gives the view a new index row of the agent.
func (v *viewTest) change(fields string) {
	v.t.Helper()
	v.view.index.apply(parse(v.t, `{"Delta":{"ops":[{"Upsert":`+sessionRow(`"harness":"Claude"`+fields)+`}]}}`))
	v.view.setRow(v.view.index.sessions[testAgent])
}

func TestSettingsAreSentWhenTheyChange(t *testing.T) {
	v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
	v.view.live(liveLine(t, `"mode":"default","effort":"low"`))
	wantLines(t, "first messages", v.drain(), []string{"chatState", "compose", "settings", "commands"})
	v.view.live(liveLine(t, `"mode":"default","effort":"low","usage":{"a":1}`))
	v.change(`,"last_activity_ms":9000`)
	wantLines(t, "messages without a change", v.drain(), nil)
	v.change(`,"mode":"Plan"`)
	wantLines(t, "messages after a choice", v.drain(), []string{"settings"})
	if got, want := v.phone.settings.Mode, (protocol.Setting{Now: "default", Next: "plan", When: "nextTurn"}); got != want {
		t.Errorf("mode = %+v, want %+v", got, want)
	}
}

// Chasm takes a choice out of the index when the agent gets it, and the agent
// reports it only some time later.
func TestChoiceStaysUntilTheAgentReportsIt(t *testing.T) {
	const before = `"mode":"default","effort":"low",` + aliveRun
	chosenMode := protocol.Setting{Now: "default", Next: "plan", When: "nextTurn"}
	chosenEffort := protocol.Setting{Now: "low", Next: "high", When: "nextTurn"}
	start := func(t *testing.T) *viewTest {
		v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
		v.view.live(liveLine(t, before))
		v.change(`,"mode":"Plan","effort":"high"`)
		v.drain()
		return v
	}
	want := func(v *viewTest, mode, effort protocol.Setting) {
		v.t.Helper()
		v.drain()
		if got := v.phone.settings; got.Mode != mode || got.Effort != effort {
			v.t.Errorf("mode = %+v, effort = %+v\nwant %+v, %+v", got.Mode, got.Effort, mode, effort)
		}
	}

	t.Run("reported later", func(t *testing.T) {
		v := start(t)
		v.change(``)
		wantLines(t, "messages when the agent gets the choice", v.drain(), nil)
		want(v, chosenMode, chosenEffort)
		v.view.live(liveLine(t, `"mode":"plan","effort":"low",`+aliveRun))
		want(v, protocol.Setting{Now: "plan"}, chosenEffort)
		v.view.live(liveLine(t, `"mode":"plan","effort":"high",`+aliveRun))
		want(v, protocol.Setting{Now: "plan"}, protocol.Setting{Now: "high"})
		// The agent leaves the mode on its own, so the choice is over.
		v.view.live(liveLine(t, `"mode":"default","effort":"high",`+aliveRun))
		want(v, protocol.Setting{Now: "default"}, protocol.Setting{Now: "high"})
	})
	t.Run("reported first", func(t *testing.T) {
		v := start(t)
		v.view.live(liveLine(t, `"mode":"plan","effort":"high",`+aliveRun))
		v.change(``)
		v.view.live(liveLine(t, before))
		want(v, protocol.Setting{Now: "default"}, protocol.Setting{Now: "low"})
	})
	t.Run("chosen again", func(t *testing.T) {
		v := start(t)
		v.change(``)
		v.change(`,"mode":"AcceptEdits"`)
		want(v, protocol.Setting{Now: "default", Next: "acceptEdits", When: "nextTurn"}, chosenEffort)
	})
	t.Run("no row", func(t *testing.T) {
		v := start(t)
		v.view.setRow(session{})
		want(v, chosenMode, chosenEffort)
	})
}

func TestTasks(t *testing.T) {
	const run = `"run":{"Running":{"run":3}}`
	since := int64(9)
	task := func(id, kind, status, more string) string {
		return `{"id":"` + id + `","kind":"` + kind + `","status":"` + status + `"` + more + `}`
	}
	tasksOf := func(harness, state string) []protocol.Task {
		return liveState(t, `{"state":{`+state+`}}`).chatState(testAgent, harness, false, queueGate{}).Tasks
	}
	state := `"tasks":[` + strings.Join([]string{
		task("b1", "Bash", "Running", `,"description":"# start it\nnpm run  dev\n","started_ms":9000,"backgrounded":true,"progress":{"steps":4}`),
		task("b2", "Bash", "Completed", `,"description":"done"`),
		`7`,
		`{"kind":"Bash","status":"Running","description":"no ID"}`,
		task("child:c1", "Subagent", "Running", `,"description":"Survey the callers"`),
		task("s2", "Subagent", "Running", `,"description":"of a subagent","parent":"child:c1"`),
		task("b3", "Bash", "Running", `,"description":"of a subagent","parent":"child:c1"`),
		task("o1", "Other", "Running", `,"description":" "`),
		task("n1", "Invented", "Running", `,"description":"`+strings.Repeat("é", 300)+`"`),
		task("b4", "Bash", "Running", ``),
	}, ",") + `]`

	want := []protocol.Task{
		{Task: "3:b1", Kind: "command", Title: "npm run dev …", Since: &since, CanStop: true},
		{Task: "3:child:c1", Kind: "subagent", Title: "Survey the callers", CanStop: true},
		{Task: "3:o1", Kind: "other", Title: "Background task", CanStop: true},
		{Task: "3:n1", Kind: "other", Title: strings.Repeat("é", 200), CanStop: true},
		{Task: "3:b4", Kind: "command", Title: "Background command", CanStop: true},
	}
	if got := tasksOf("Claude", run+`,`+state); !reflect.DeepEqual(got, want) {
		t.Errorf("tasks = %+v\nwant %+v", got, want)
	}
	for i := range want {
		want[i].CanStop = false
	}
	if got := tasksOf("Agy", run+`,`+state); !reflect.DeepEqual(got, want) {
		t.Errorf("tasks of agy = %+v\nwant %+v", got, want)
	}
	// The subagents end with the run.
	ended := `"run":{"Ended":{"run":3,"outcome":{"Stopped":{}}}},` + state
	if got := tasksOf("Claude", ended); !reflect.DeepEqual(got, slices.Delete(want, 1, 2)) {
		t.Errorf("tasks after the run = %+v", got)
	}
	if got := tasksOf("Claude", run+`,"tasks":[`+task("b2", "Bash", "Stopped", ``)+`]`); got != nil {
		t.Errorf("tasks = %+v, want none", got)
	}
}

// A chatState goes out again with each change of it, and a task reports its
// progress all the time.
func TestProgressOfATaskIsNotSent(t *testing.T) {
	v := newViewTestWith(t, indexOf(t, sessionRow(`"harness":"Claude"`)))
	state := func(steps string) variant {
		return liveLine(t, aliveRun+`,"tasks":[{"id":"b1","kind":"Subagent","status":"Running","description":"x","progress":{"steps":`+steps+`}}]`)
	}
	v.view.live(state("1"))
	v.drain()
	v.view.live(state("2"))
	wantLines(t, "messages", v.drain(), nil)
}

// settingLine writes a setting as "now", or as "now, next when".
func settingLine(s protocol.Setting) string {
	if s.Next == "" {
		return s.Now
	}
	return s.Now + ", " + s.Next + " " + string(s.When)
}

func TestRecordedSettings(t *testing.T) {
	e := play(t, "settings")
	var lines []string
	for _, s := range e.settings {
		line := settingLine(s.Model) + " | " + settingLine(s.Effort) + " | " + settingLine(s.Mode)
		if len(lines) == 0 || lines[len(lines)-1] != line {
			lines = append(lines, line)
		}
	}
	// Chasm joins changes that come close together, so only the values between
	// the actions are sure.
	at := 0
	for _, want := range []string{
		"haiku | medium | plan",
		"haiku, opus nextTurn | medium, low nextTurn | plan",
		"opus | low | plan",
		"opus | low | acceptEdits",
	} {
		i := slices.Index(lines[at:], want)
		if i < 0 {
			t.Fatalf("settings:\n%s\nwant %q after line %d", strings.Join(lines, "\n"), want, at)
		}
		at += i + 1
	}
	for _, line := range lines {
		if strings.Contains(line, "claude-haiku-5-5, ") {
			t.Errorf("the phone got the same model as the next one: %s", line)
		}
	}
	wantLines(t, "results", e.results(), []string{
		"SetModel", "SetMode", "Send", "SetModel rejected", "SetModel", "SetEffort rejected", "SetEffort",
		"Send", "SetMode", "Interrupt", "Send", "StopTask", "StopTask outdated",
	})

	var running []protocol.Task
	for _, st := range e.states {
		running = append(running, st.Tasks...)
	}
	if len(running) == 0 || running[0].Kind != protocol.TaskSubagent || running[0].Title == "" || !running[0].CanStop {
		t.Errorf("tasks = %+v, want a subagent that can stop", running)
	}
	if left := e.phone.state.Tasks; len(left) != 0 {
		t.Errorf("tasks after the stop = %+v", left)
	}

	last := e.phone.settings
	if len(last.Models) != 4 || !last.Models[0].Default || last.Models[0].Model != "opus" {
		t.Errorf("models = %+v", last.Models)
	}
	models, err := fetchedBody(<-e.fetches[0], "StartModels", modelsTexts, e.client.log)
	if err != nil || !strings.Contains(string(models), `"id":"opus"`) {
		t.Errorf("start models = %s, %v", models, err)
	}
}

func TestSettingsOfAntigravity(t *testing.T) {
	s := play(t, "agy").phone.settings
	if s.Model.Now == "" || s.Effort.Now != "high" || len(s.Models) == 0 {
		t.Errorf("settings = %+v", s)
	}
	if slices.ContainsFunc(s.Modes, func(m protocol.ModeOption) bool { return m.Mode == protocol.ModeAuto }) {
		t.Errorf("modes = %+v, want no auto", s.Modes)
	}
}

func TestRecordedCommandTask(t *testing.T) {
	e := play(t, "preview")
	if tasks := e.phone.state.Tasks; len(tasks) != 1 || tasks[0].Kind != protocol.TaskCommand || !tasks[0].CanStop || tasks[0].Since == nil {
		t.Errorf("tasks = %+v, want one command", tasks)
	}
}

func modelsTest(t *testing.T, fetch string, change func(*Client)) *clientTest {
	t.Helper()
	ct := newClientTest(t, change)
	ct.write("index", `{"rows":[`+gitProject+`,`+folderProject+`]}`)
	ct.write("fetch", fetch)
	ct.start()
	ct.connected()
	return ct
}

func TestLoadModels(t *testing.T) {
	const listed = `{"Ok":{"StartModels":{` + testModels
	defaultOf := func(list protocol.Models) []string {
		var ids []string
		for _, m := range list.Models {
			if m.Default {
				ids = append(ids, m.Model)
			}
		}
		return ids
	}
	for _, tt := range []struct {
		name, fetch string
		models      int
		defaults    []string
	}{
		{"default of the agent", listed + `}}}`, 2, []string{"opus"}},
		{"default of the settings", listed + `,"default":"claude-haiku-5-5"}}}`, 2, []string{"haiku"}},
		{"default that is not in the list", listed + `,"default":"claude-old-1"}}}`, 2, nil},
		{"two defaults", `{"Ok":{"StartModels":{"models":[` + opusOption + `,{"id":"b","name":"B","default":true}]}}}`, 2, []string{"opus"}},
		{"none", `{"Ok":{"StartModels":{"models":[]}}}`, 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := modelsTest(t, tt.fetch, nil)
			got, err := ct.client.Models(context.Background(), protocol.LoadModels{ID: 48, Project: "p", Kind: protocol.KindAgy})
			if err != nil {
				t.Fatal(err)
			}
			if got.Re != 48 || len(got.Models) != tt.models || !slices.Equal(defaultOf(got), tt.defaults) {
				t.Errorf("models = %+v, want %d with the default %q", got, tt.models, tt.defaults)
			}
			wantLines(t, "fetches", fetched(t, ct), []string{`{"StartModels":{"harness":"Agy","cwd":"/Users/dev/proj"}}`})
		})
	}
}

func TestLoadModelsErrors(t *testing.T) {
	claude := protocol.LoadModels{Project: "p", Kind: protocol.KindClaude}
	for _, tt := range []struct {
		name, fetch string
		msg         protocol.LoadModels
		code        protocol.ErrorCode
		message     string
	}{
		{"kind", ``, protocol.LoadModels{Project: "p", Kind: "codex"}, protocol.ErrorBadMessage, "The server cannot start an agent of this kind."},
		{"project", ``, protocol.LoadModels{Project: "gone", Kind: protocol.KindClaude}, protocol.ErrorUnknownProject, "This project does not exist any more."},
		{"not installed", `{"Err":{"Internal":{"message":"claude is not installed"}}}`, claude, protocol.ErrorServer, "Claude is not installed."},
		{"no reason", `{"Err":{"Internal":{}}}`, claude, protocol.ErrorServer, "Chasm could not get the models."},
		{"unknown body", `{"Ok":{"Invented":{}}}`, claude, protocol.ErrorServer, "Chasm could not get the models."},
		{"lost bridge", "crash", claude, protocol.ErrorChasmUnavailable, "The connection to Chasm was lost."},
		{"no answer", "silent", claude, protocol.ErrorChasmUnavailable, "Chasm did not answer in time."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := modelsTest(t, tt.fetch, func(c *Client) {
				if tt.fetch == "silent" {
					c.modelsTimeout = 50 * time.Millisecond
				}
			})
			_, err := ct.client.Models(context.Background(), tt.msg)
			wantError(t, err, tt.code, tt.message)
		})
	}

	_, err := New(Config{}).Models(context.Background(), claude)
	wantCode(t, err, protocol.ErrorChasmUnavailable)
}

func TestLoadModelsRefusedByBridge(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("mode", "refuse Fetch")
	ct.write("index", `{"rows":[`+gitProject+`]}`)
	ct.start()
	ct.connected()
	_, err := ct.client.Models(context.Background(), protocol.LoadModels{Project: "p", Kind: protocol.KindClaude})
	wantError(t, err, protocol.ErrorChasmUnavailable, "The bridge to Chasm cannot read the models. Run `just chasm-bridge` on the Mac.")
}
