package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const fixtureDir = "../../../protocol/fixtures"

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func asAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
	return v
}

func assertSameJSON(t *testing.T, want, got []byte) {
	t.Helper()
	if !reflect.DeepEqual(asAny(t, want), asAny(t, got)) {
		t.Errorf("JSON differs\nwant: %s\n got: %s", want, got)
	}
}

// fixtureCases maps each fixture name to how it is decoded and encoded.
var fixtureCases = map[string]func(data []byte) ([]byte, error){
	"hello":                         roundTripClient,
	"open_chat":                     roundTripClient,
	"close_chat":                    roundTripClient,
	"load_older":                    roundTripClient,
	"open_item":                     roundTripClient,
	"prompt":                        roundTripClient,
	"prompt_queue":                  roundTripClient,
	"prompt_images":                 roundTripClient,
	"queued":                        roundTripClient,
	"queued_remove":                 roundTripClient,
	"queued_resend":                 roundTripClient,
	"queued_discard":                roundTripClient,
	"approve":                       roundTripClient,
	"approve_always":                roundTripClient,
	"deny":                          roundTripClient,
	"deny_reason":                   roundTripClient,
	"answer":                        roundTripClient,
	"interrupt":                     roundTripClient,
	"mark_seen":                     roundTripClient,
	"mark_automation_seen":          roundTripClient,
	"snooze":                        roundTripClient,
	"snooze_until_needed":           roundTripClient,
	"wake":                          roundTripClient,
	"archive":                       roundTripClient,
	"unarchive":                     roundTripClient,
	"rename":                        roundTripClient,
	"set_awake":                     roundTripClient,
	"push_config":                   roundTripClient,
	"push_config_no_token":          roundTripClient,
	"app_state":                     roundTripClient,
	"app_state_closed":              roundTripClient,
	"live_activity_config":          roundTripClient,
	"live_activity_config_no_token": roundTripClient,
	"open_preview":                  roundTripClient,
	"new_agent":                     roundTripClient,
	"new_agent_images":              roundTripClient,
	"new_agent_main":                roundTripClient,
	"setup":                         roundTripClient,
	"setup_skip":                    roundTripClient,
	"setup_stop":                    roundTripClient,
	"setup_dismiss":                 roundTripClient,
	"load_changes":                  roundTripClient,
	"load_changes_turn":             roundTripClient,
	"load_diff":                     roundTripClient,
	"load_diff_turn":                roundTripClient,
	"set_model":                     roundTripClient,
	"set_effort":                    roundTripClient,
	"set_mode":                      roundTripClient,
	"stop_task":                     roundTripClient,
	"load_models":                   roundTripClient,
	"new_agent_model":               roundTripClient,
	"prompt_files":                  roundTripClient,
	"queued_edit":                   roundTripClient,
	"save_draft":                    roundTripClient,
	"save_draft_edit":               roundTripClient,
	"finish_edit":                   roundTripClient,
	"cancel_edit":                   roundTripClient,

	"settings":         roundTripServer,
	"settings_agy":     roundTripServer,
	"models":           roundTripServer,
	"models_empty":     roundTripServer,
	"chat_state_tasks": roundTripServer,

	"changes":             roundTripServer,
	"changes_unavailable": roundTripServer,
	"diff":                roundTripServer,
	"diff_binary":         roundTripServer,

	"projects":                roundTripServer,
	"projects_empty":          roundTripServer,
	"automations":             roundTripServer,
	"automations_empty":       roundTripServer,
	"setups":                  roundTripServer,
	"setups_empty":            roundTripServer,
	"usage":                   roundTripServer,
	"usage_empty":             roundTripServer,
	"welcome":                 roundTripServer,
	"chasm":                   roundTripServer,
	"chasm_connecting":        roundTripServer,
	"chasm_outdated":          roundTripServer,
	"agents":                  roundTripServer,
	"agents_empty":            roundTripServer,
	"chat":                    roundTripServer,
	"chat_older":              roundTripServer,
	"chat_older_empty":        roundTripServer,
	"chat_update":             roundTripServer,
	"chat_update_images":      roundTripServer,
	"chat_tool_images":        roundTripServer,
	"chat_update_removed":     roundTripServer,
	"chat_text":               roundTripServer,
	"item_detail":             roundTripServer,
	"item_detail_cut":         roundTripServer,
	"chat_state":              roundTripServer,
	"chat_state_question":     roundTripServer,
	"chat_state_unsupported":  roundTripServer,
	"chat_state_idle":         roundTripServer,
	"commands":                roundTripServer,
	"commands_empty":          roundTripServer,
	"preview":                 roundTripServer,
	"awake":                   roundTripServer,
	"awake_off":               roundTripServer,
	"ok":                      roundTripServer,
	"error":                   roundTripServer,
	"error_chasm_unavailable": roundTripServer,
	"error_no_request":        roundTripServer,
	"error_draft_conflict":    roundTripServer,
	"ok_rev":                  roundTripServer,
	"chat_state_queue":        roundTripServer,
	"compose":                 roundTripServer,
	"compose_empty":           roundTripServer,

	"search":               roundTripClient,
	"search_latest":        roundTripClient,
	"load_history":         roundTripClient,
	"load_history_until":   roundTripClient,
	"load_prompts":         roundTripClient,
	"load_prompts_before":  roundTripClient,
	"find_message":         roundTripClient,
	"load_older_until":     roundTripClient,
	"restore_chat":         roundTripClient,
	"continue_chat":        roundTripClient,
	"hand_over":            roundTripClient,
	"welcome_features":     roundTripServer,
	"search_results":       roundTripServer,
	"search_results_empty": roundTripServer,
	"history":              roundTripServer,
	"prompts":              roundTripServer,
	"prompts_empty":        roundTripServer,
	"found":                roundTripServer,
	"ok_agent":             roundTripServer,
	"error_unknown_chat":   roundTripServer,
	"error_unknown_item":   roundTripServer,

	"pair_request":  roundTripPlain[PairRequest],
	"pair_response": roundTripPlain[PairResponse],
	"pair_error":    roundTripPlain[HTTPError],

	"image":       roundTripPlain[Image],
	"image_error": roundTripPlain[HTTPError],

	"panel_state": roundTripPlain[PanelState],
}

func roundTripClient(data []byte) ([]byte, error) {
	msg, err := DecodeClient(data)
	if err != nil {
		return nil, err
	}
	return Encode(msg)
}

func roundTripServer(data []byte) ([]byte, error) {
	msg, err := DecodeServer(data)
	if err != nil {
		return nil, err
	}
	return Encode(msg)
}

func roundTripPlain[T any](data []byte) ([]byte, error) {
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func TestFixturesRoundTrip(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(fixtureDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no fixtures found")
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		fn, known := fixtureCases[name]
		if !known {
			t.Errorf("fixture %s has no test case", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			want := readFixture(t, name)
			got, err := fn(want)
			if err != nil {
				t.Fatal(err)
			}
			assertSameJSON(t, want, got)
		})
	}
	for name := range fixtureCases {
		if _, err := os.Stat(filepath.Join(fixtureDir, name+".json")); err != nil {
			t.Errorf("test case %s has no fixture file", name)
		}
	}
}

func TestDecodeTypes(t *testing.T) {
	msg, err := DecodeClient(readFixture(t, "open_chat"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (OpenChat{ID: 1, Agent: "agent-orchard-1", Count: 50}); msg != want {
		t.Errorf("got %+v, want %+v", msg, want)
	}

	msg, err = DecodeClient(readFixture(t, "answer"))
	if err != nil {
		t.Fatal(err)
	}
	wantAnswers := []QuestionAnswer{
		{Labels: []string{"SQLite"}},
		{Labels: []string{}, Text: "Only the two newest files."},
	}
	if got := msg.(Answer).Answers; !reflect.DeepEqual(got, wantAnswers) {
		t.Errorf("answers = %+v", got)
	}

	// A round trip cannot see two swapped tags of the same type, so compare
	// each field of the types that have many.
	msg, err = DecodeClient(readFixture(t, "unarchive"))
	if err != nil {
		t.Fatal(err)
	}
	wantUnarchive := Unarchive{ID: 34, Action: "01JZ8QFN2P4Q6R8S0T1V3W5X84", Agent: "agent-orchard-1", Archive: "01JZ8QFN2P4Q6R8S0T1V3W5X83"}
	if msg != wantUnarchive {
		t.Errorf("got %+v, want %+v", msg, wantUnarchive)
	}

	msg, err = DecodeClient(readFixture(t, "hand_over"))
	if err != nil {
		t.Fatal(err)
	}
	wantHandOver := HandOver{ID: 70, Action: "01KD5F2C6Q9T4XY1SZD8KWN5EG", Agent: "agent-orchard-1", To: KindAgy}
	if msg != wantHandOver {
		t.Errorf("got %+v, want %+v", msg, wantHandOver)
	}

	since, subagentSince := int64(1796886808), int64(1796886750)
	workProfile := &Profile{Label: "Work", Color: "#4f8ef7"}
	wantAgent := Agent{
		Agent: "agent-orchard-1", Project: "orchard", ProjectID: "project-orchard", Profile: workProfile,
		Worktree: "orchard", Branch: "main",
		Status: AgentWaiting, Reason: ReasonApproval, OpenRequest: "Run npm test",
		OpenRequestID: "1:req-1", Since: &since,
		Title: "Add the harvest report", Kind: KindClaude, Model: "example-model",
		Uncommitted: true, Commits: 3, Main: true, Added: 114, Deleted: 31,
		Subagents: []Subagent{
			{Title: "Check the old reports", Since: &subagentSince, Approval: true},
			{Title: "Read the harvest data"},
		},
		Previews: []AgentPreview{{Port: 5173, Command: "npm run dev"}, {Port: 6006}},
	}
	agents := decodeServer[Agents](t, "agents").Agents
	if got := agents[0]; !reflect.DeepEqual(got, wantAgent) {
		t.Errorf("agent = %+v, want %+v", got, wantAgent)
	}
	resetsAt := int64(1796904000)
	wantLimit := &UsageLimit{ResetsAt: &resetsAt, Continues: true}
	if got := agents[5].UsageLimit; !reflect.DeepEqual(got, wantLimit) {
		t.Errorf("usageLimit = %+v, want %+v", got, wantLimit)
	}
	msg, err = DecodeClient(readFixture(t, "open_preview"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (OpenPreview{ID: 31, Agent: "agent-orchard-1", Port: 5173}); msg != want {
		t.Errorf("got %+v, want %+v", msg, want)
	}
	wantPreview := Preview{Re: 31, URL: "https://rekku.example.ts.net:5173/", Token: "example-preview-token"}
	if got := decodeServer[Preview](t, "preview"); got != wantPreview {
		t.Errorf("got %+v, want %+v", got, wantPreview)
	}

	msg, err = DecodeClient(readFixture(t, "new_agent"))
	if err != nil {
		t.Fatal(err)
	}
	wantNewAgent := NewAgent{
		ID: 30, Action: "01KD5B0Z8QH3M7V2T9XW4RCEJN", Project: "project-orchard", Kind: KindClaude, Place: PlaceWorktree,
		Text: "Show how ripe each apple is.\nUse the harvest data.",
	}
	if !reflect.DeepEqual(msg, wantNewAgent) {
		t.Errorf("got %+v, want %+v", msg, wantNewAgent)
	}
	msg, err = DecodeClient(readFixture(t, "setup"))
	if err != nil {
		t.Fatal(err)
	}
	wantChange := SetupChange{
		ID: 33, Action: "01KD5B7D9M2K6XB4TH0ZQVY8GC", Setup: "01KD5B0Z8QH3M7V2T9XW4RCEJN",
		Attempt: "01KD5B3F6T0A8YJ5N1PSGQ7KDW", Do: SetupRetry,
	}
	if msg != wantChange {
		t.Errorf("got %+v, want %+v", msg, wantChange)
	}
	setupSince := int64(1796886800)
	wantSetup := Setup{
		Setup: "01KD5B0Z8QH3M7V2T9XW4RCEJN", Attempt: "01KD5B3F6T0A8YJ5N1PSGQ7KDW", Project: "orchard",
		Branch: "ripeness", Agent: "agent-orchard-5", State: SetupStopped, Step: "npm install",
		Message: "The command failed with the exit code 1.",
		Output:  "npm error code ENOTFOUND\nnpm error network request failed",
		CanSkip: true, Since: &setupSince,
	}
	if got := decodeServer[Setups](t, "setups").Setups[0]; !reflect.DeepEqual(got, wantSetup) {
		t.Errorf("setup = %+v, want %+v", got, wantSetup)
	}
	wantProject := Project{Project: "project-orchard", Name: "orchard", Profile: workProfile, Kind: KindClaude, Worktrees: true}
	if got := decodeServer[Projects](t, "projects").Projects[0]; !reflect.DeepEqual(got, wantProject) {
		t.Errorf("project = %+v, want %+v", got, wantProject)
	}

	msg, err = DecodeClient(readFixture(t, "mark_automation_seen"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (MarkAutomationSeen{ID: 49, Action: "01KD5E0A4N7R2VW9QXB6HTM3CE", Run: "run-nightly-1"}); msg != want {
		t.Errorf("got %+v, want %+v", msg, want)
	}

	autoAt := int64(1796886800)
	wantAuto := AutomationRun{
		Automation: "auto-nightly-review", Run: "run-nightly-1", Name: "Nightly review",
		Project: "orchard", ProjectID: "project-orchard", Profile: workProfile,
		Kind: AutomationAsks, Summary: "Waiting to run tests", At: &autoAt,
		Chat: &Agent{
			Agent: "agent-auto-1", Project: "orchard", ProjectID: "project-orchard", Profile: workProfile,
			Worktree: "auto-nightly", Branch: "auto/nightly-review",
			Status: AgentWaiting, Reason: ReasonApproval, OpenRequest: "Run npm test",
			Since: &autoAt, Kind: KindClaude,
		},
	}
	autos := decodeServer[Automations](t, "automations").Automations
	if !reflect.DeepEqual(autos[0], wantAuto) {
		t.Errorf("automation = %+v, want %+v", autos[0], wantAuto)
	}
	if autos[1].Kind != AutomationFailed || autos[1].Detail == "" || autos[1].Chat != nil {
		t.Errorf("failed automation = %+v", autos[1])
	}
	if autos[2].Kind != AutomationChanges || !autos[2].Seen {
		t.Errorf("changes automation = %+v", autos[2])
	}
	if autos[3].Kind != AutomationFinding || autos[4].Kind != AutomationWorking || autos[4].Run != "" {
		t.Errorf("finding/working automations = %+v", autos[3:])
	}

	toolImages := decodeServer[ChatUpdate](t, "chat_tool_images").Items[0].Images
	wantToolImage := Image{
		Image: "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb",
		Width: 1176, Height: 1568,
	}
	if len(toolImages) != 1 || toolImages[0] != wantToolImage {
		t.Errorf("tool images = %+v, want [%+v]", toolImages, wantToolImage)
	}
	wantPlan := UsagePlan{Kind: KindAgy, At: 1796886000, Windows: []UsageWindow{
		{Span: SpanFiveHours, Used: 0, Ends: 1796904000, Group: "Gemini Models"},
	}}
	plans := decodeServer[Usage](t, "usage").Plans
	if !reflect.DeepEqual(plans[1], wantPlan) || plans[0].Windows[1].Span != SpanSevenDays {
		t.Errorf("plans = %+v", plans)
	}

	msg, err = DecodeClient(readFixture(t, "load_diff_turn"))
	if err != nil {
		t.Fatal(err)
	}
	wantDiff := LoadDiff{
		ID: 43, Agent: "agent-orchard-1", Scope: ScopeTurn, Turn: "01KD5C1M4T8Q2ZV7NB6XHRJ0WY",
		Path: "docs/picking.md", OldPath: "docs/pick.md",
	}
	if msg != wantDiff {
		t.Errorf("got %+v, want %+v", msg, wantDiff)
	}
	changes := decodeServer[Changes](t, "changes")
	wantFile := ChangedFile{Path: "docs/picking.md", OldPath: "docs/pick.md", Change: ChangeRenamed, Added: 2, Deleted: 1}
	if changes.Files[0] != wantFile || !changes.Files[1].Binary || changes.More != 3 {
		t.Errorf("changes = %+v", changes)
	}
	wantTurn := ChangeTurn{Turn: "01KD5C1M4T8Q2ZV7NB6XHRJ0WY", Title: "Add the harvest report", At: 1796886700}
	if changes.Turns[0] != wantTurn {
		t.Errorf("turn = %+v, want %+v", changes.Turns[0], wantTurn)
	}

	items := decodeServer[Chat](t, "chat").Items
	wantItems := []Item{
		{ID: "item-101", Pos: 110, At: 1796886001, Kind: ItemPrompt, State: StateComplete, Text: "The dates are ready.", From: "Pick dates"},
		{ID: "item-102", Pos: 120, At: 1796886002, Kind: ItemReasoning, State: StateComplete, Text: "The report needs one row for each tree.", Cut: true, Detail: true},
	}
	if got := items[1:3]; !reflect.DeepEqual(got, wantItems) {
		t.Errorf("items = %+v, want %+v", got, wantItems)
	}

	image := Image{
		Image: "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb",
		Type:  "image/jpeg", Width: 1176, Height: 1568, Bytes: 412803,
	}
	msg, err = DecodeClient(readFixture(t, "prompt_images"))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.(Prompt).Images; len(got) != 2 || got[0] != image {
		t.Errorf("images of the prompt = %+v", got)
	}
	queued := decodeServer[ChatState](t, "chat_state").Queued
	if got := queued[len(queued)-1].Images; len(got) != 1 || got[0] != image {
		t.Errorf("images of the queued prompt = %+v", got)
	}

	var panel PanelState
	if err := json.Unmarshal(readFixture(t, "panel_state"), &panel); err != nil {
		t.Fatal(err)
	}
	wantPanel := PanelState{
		Waiting: 2, Working: 2, Done: 1, More: 2, AwakeUntil: 1796894000,
		Rows: []PanelRow{
			{
				Agent: "agent-orchard-1", Project: "orchard", Branch: "main",
				Status: AgentWaiting, Reason: ReasonApproval, Since: 1796886808,
				Request: "1:req-1", RequestSummary: "Run npm test",
			},
			{
				Agent: "agent-orchard-2", Project: "orchard", Branch: "auto/nightly",
				Status: AgentWaiting, Reason: ReasonTurnFailed, Automation: true, Since: 1796886750,
			},
			{
				Agent: "agent-lighthouse-4", Project: "lighthouse", Branch: "feat/stairs",
				Status: AgentWorking, Since: 1796886700, Added: 42, Deleted: 12, Subagents: 2,
			},
		},
	}
	if !reflect.DeepEqual(panel, wantPanel) {
		t.Errorf("panel = %+v, want %+v", panel, wantPanel)
	}
}

func TestDecodeSettings(t *testing.T) {
	for fixture, want := range map[string]ClientMessage{
		"set_model":   SetModel{ID: 44, Action: "01KD5D0A4N7R2VW9QXB6HTM3CE", Agent: "agent-orchard-1", Model: "sonnet"},
		"set_effort":  SetEffort{ID: 45, Action: "01KD5D1B5P8S3WX0RYC7JVN4DF", Agent: "agent-orchard-1", Effort: "xhigh"},
		"set_mode":    SetMode{ID: 46, Action: "01KD5D2C6Q9T4XY1SZD8KWP5EG", Agent: "agent-orchard-1", Mode: ModePlan},
		"stop_task":   StopTask{ID: 47, Action: "01KD5D3D7R0V5YZ2T0E9MXQ6FH", Agent: "agent-orchard-1", Task: "task-1"},
		"load_models": LoadModels{ID: 48, Project: "project-orchard", Kind: KindClaude},
		"new_agent_model": NewAgent{
			ID: 33, Action: "01KD5D4E8S1W6Z03V1FAKNYR7G", Project: "project-orchard", Kind: KindClaude, Place: PlaceWorktree,
			Text: "Fix the harvest chart.", Model: "opus", Effort: "high",
		},
	} {
		msg, err := DecodeClient(readFixture(t, fixture))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(msg, want) {
			t.Errorf("%s = %+v, want %+v", fixture, msg, want)
		}
	}

	settings := decodeServer[Settings](t, "settings")
	if want := (Setting{Now: "opus", Next: "sonnet", When: WhenNextTurn}); settings.Model != want {
		t.Errorf("model = %+v, want %+v", settings.Model, want)
	}
	if want := (Setting{Now: "medium", Next: "xhigh", When: WhenNextTurn}); settings.Effort != want {
		t.Errorf("effort = %+v, want %+v", settings.Effort, want)
	}
	if want := (Setting{Now: "default", Next: "plan", When: WhenSoon}); settings.Mode != want {
		t.Errorf("mode = %+v, want %+v", settings.Mode, want)
	}
	wantModel := Model{
		Model: "opus", Name: "Opus 5.6", Description: "For complex work and everyday tasks",
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "medium", Default: true,
	}
	if !reflect.DeepEqual(settings.Models[0], wantModel) {
		t.Errorf("model = %+v, want %+v", settings.Models[0], wantModel)
	}
	if got, want := settings.Modes[3], (ModeOption{Mode: ModeAuto, Off: "Unavailable for this model"}); got != want {
		t.Errorf("mode = %+v, want %+v", got, want)
	}
	if got := decodeServer[Settings](t, "settings_agy").Mode.When; got != WhenTurnEnd {
		t.Errorf("when = %q, want %q", got, WhenTurnEnd)
	}

	since := int64(1796886000)
	wantTask := Task{Task: "task-1", Kind: TaskCommand, Title: "npm run dev", Since: &since, CanStop: true}
	tasks := decodeServer[ChatState](t, "chat_state_tasks").Tasks
	if !reflect.DeepEqual(tasks[0], wantTask) || tasks[1].Kind != TaskSubagent || tasks[2].Kind != TaskOther {
		t.Errorf("tasks = %+v", tasks)
	}
}

// The round trip compares numbers as floats, which cannot see an error in the
// last digits of a message ID.
func TestDecodeSearch(t *testing.T) {
	const pastChat = "claude:9a4e2c70-3b1d-4e8f-a6c5-7d2f1e0b8c44"
	before, until, untilPos, beforePos := int64(117748531200000004), int64(117748531200000001), int64(100), int64(100)
	for fixture, want := range map[string]ClientMessage{
		"search":              Search{ID: 60, Query: "harvest"},
		"load_history_until":  LoadHistory{ID: 63, Chat: pastChat, Before: &before, Until: &until},
		"load_prompts_before": LoadPrompts{ID: 65, Agent: "agent-orchard-1", Before: &beforePos},
		"find_message": FindMessage{
			ID: 66, Agent: "agent-orchard-1", Chat: "claude:5f0c1b1e-6f0a-4c55-9b51-0d7f3f0c9a11",
			Message: 117760720896000003, Find: []string{"Sort the päron by harvest week"},
		},
		"load_older_until": LoadOlder{ID: 67, Until: &untilPos},
		"restore_chat":     RestoreChat{ID: 68, Action: "01KD5F0A4N7R2VW9QXB6HTM3CE", Agent: "agent-orchard-9"},
		"continue_chat":    ContinueChat{ID: 69, Action: "01KD5F1B5P8S3WX0RYC7JVN4DF", Chat: pastChat},
	} {
		msg, err := DecodeClient(readFixture(t, fixture))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(msg, want) {
			t.Errorf("%s = %+v, want %+v", fixture, msg, want)
		}
	}

	results := decodeServer[SearchResults](t, "search_results")
	message := int64(117760720896000003)
	wantOpen := SearchResult{
		Chat: "claude:5f0c1b1e-6f0a-4c55-9b51-0d7f3f0c9a11", Kind: KindClaude, Title: "Add the harvest report",
		TitleMatches: [][2]int{{8, 15}}, At: 1796886808, Place: "orchard › main",
		Profile: &Profile{Label: "Work", Color: "#4f8ef7"}, State: PastChatOpen, Agent: "agent-orchard-1",
		Snippet: &Snippet{
			Text: "Sort the päron by harvest week", Matches: [][2]int{{19, 26}}, By: ByPrompt,
			Message: &message, Find: []string{"Sort the päron by harvest week"},
		},
	}
	if !results.Indexing || !reflect.DeepEqual(results.Results[0], wantOpen) {
		t.Errorf("results = %+v, want %+v first", results, wantOpen)
	}
	if got := results.Results[1]; got.State != PastChatArchived || got.Snippet.By != ByReply {
		t.Errorf("archived = %+v", got)
	}
	if got := results.Results[2]; got.State != PastChatPast || !got.CanContinue {
		t.Errorf("past = %+v", got)
	}

	items := decodeServer[History](t, "history").Items
	if got := items[2].Pos; got != 117748531200000003 {
		t.Errorf("pos = %d", got)
	}
	prompts := decodeServer[Prompts](t, "prompts")
	if want := (SentPrompt{Item: "item-100", Pos: 100, At: 1796886000, Text: "Add a harvest report."}); !prompts.Older || !reflect.DeepEqual(prompts.Prompts[0], want) {
		t.Errorf("prompts = %+v, want %+v first", prompts, want)
	}
	if got, want := decodeServer[Found](t, "found"), (Found{Re: 66, Item: "item-100", Pos: 100}); got != want {
		t.Errorf("found = %+v, want %+v", got, want)
	}
	if got := decodeServer[Welcome](t, "welcome_features").Features; !reflect.DeepEqual(got, []string{FeatureSearch, FeatureHandOver}) {
		t.Errorf("features = %q", got)
	}
}

func TestCodeOfAnUnknownImage(t *testing.T) {
	var body HTTPError
	if err := json.Unmarshal(readFixture(t, "image_error"), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != ErrorUnknownImage {
		t.Errorf("code = %q, want %q", body.Code, ErrorUnknownImage)
	}
}

func decodeServer[T ServerMessage](t *testing.T, fixture string) T {
	t.Helper()
	msg, err := DecodeServer(readFixture(t, fixture))
	if err != nil {
		t.Fatal(err)
	}
	return msg.(T)
}

func TestVersionOfTheFixtures(t *testing.T) {
	msg, err := DecodeClient(readFixture(t, "hello"))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.(Hello).Protocol; got != Version {
		t.Errorf("hello has version %d, want %d", got, Version)
	}
	if got := decodeServer[Welcome](t, "welcome").Protocol; got != Version {
		t.Errorf("welcome has version %d, want %d", got, Version)
	}
}

// The phone reacts to these codes. The Swift tests compare the same fixtures
// with the constants of the app.
func TestErrorCodesOfTheFixtures(t *testing.T) {
	for fixture, want := range map[string]ErrorCode{
		"error":                   ErrorOutdated,
		"error_chasm_unavailable": ErrorChasmUnavailable,
		"error_draft_conflict":    ErrorDraftConflict,
		"error_unknown_chat":      ErrorUnknownChat,
		"error_unknown_item":      ErrorUnknownItem,
	} {
		if got := decodeServer[Error](t, fixture).Code; got != want {
			t.Errorf("%s: code = %q, want %q", fixture, got, want)
		}
	}
}

func TestUnknownType(t *testing.T) {
	data := []byte(`{"type":"somethingNew","id":1}`)
	if _, err := DecodeClient(data); !errors.Is(err, ErrUnknownType) {
		t.Errorf("DecodeClient: got %v, want ErrUnknownType", err)
	}
	// A server type is unknown to the client decoder.
	if _, err := DecodeClient(readFixture(t, "ok")); !errors.Is(err, ErrUnknownType) {
		t.Errorf("DecodeClient(ok): got %v, want ErrUnknownType", err)
	}
}

func TestMissingType(t *testing.T) {
	for _, data := range []string{`{"id":1}`, `{"type":"","id":1}`, `null`} {
		if _, err := DecodeClient([]byte(data)); !errors.Is(err, ErrNoType) || errors.Is(err, ErrUnknownType) {
			t.Errorf("DecodeClient(%s): got %v, want ErrNoType", data, err)
		}
	}
}

func TestInvalidJSON(t *testing.T) {
	_, err := DecodeClient([]byte(`{"type":`))
	if err == nil || errors.Is(err, ErrUnknownType) || errors.Is(err, ErrNoType) {
		t.Errorf("got %v, want a decode error that is not ErrUnknownType or ErrNoType", err)
	}
}

func TestUnknownFieldsIgnored(t *testing.T) {
	msg, err := DecodeClient([]byte(`{"type":"loadOlder","id":3,"future":{"a":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := (LoadOlder{ID: 3}); msg != want {
		t.Errorf("got %+v, want %+v", msg, want)
	}
}

func TestOptionalFieldsAbsent(t *testing.T) {
	zero := int64(0)
	cases := map[string]struct {
		msg  Message
		want string
	}{
		"error":   {Error{Code: ErrorBadMessage, Message: "m"}, `{"type":"error","code":"bad_message","message":"m"}`},
		"error 0": {Error{Re: &zero, Code: ErrorBadMessage, Message: "m"}, `{"type":"error","re":0,"code":"bad_message","message":"m"}`},
		"agent": {
			Agents{Agents: []Agent{{Agent: "a", Project: "p", Worktree: "w", Status: AgentIdle, Kind: KindClaude}}},
			`{"type":"agents","agents":[{"agent":"a","project":"p","worktree":"w","status":"idle","kind":"claude"}]}`,
		},
		"item": {
			ChatUpdate{Agent: "a", Items: []Item{{ID: "i", Kind: ItemReply, State: StateRunning}}},
			`{"type":"chatUpdate","agent":"a","items":[{"id":"i","pos":0,"at":0,"kind":"reply","state":"running","text":""}]}`,
		},
		"chat state": {
			ChatState{Agent: "a"},
			`{"type":"chatState","agent":"a","requests":[],"queued":[]}`,
		},
		"approve": {
			Approve{ID: 1, Action: "x", Agent: "a", Request: "r"},
			`{"type":"approve","id":1,"action":"x","agent":"a","request":"r"}`,
		},
		"deny": {
			Deny{ID: 1, Action: "x", Agent: "a", Request: "r"},
			`{"type":"deny","id":1,"action":"x","agent":"a","request":"r"}`,
		},
		"chasm": {Chasm{State: ChasmConnected}, `{"type":"chasm","state":"connected"}`},
		"awake": {Awake{}, `{"type":"awake","active":false,"activeAgents":0}`},
		"awake 0": {
			Awake{ManualUntil: &zero},
			`{"type":"awake","active":false,"activeAgents":0,"manualUntil":0}`,
		},
		"push config": {
			PushConfig{ID: 11, NotifyAlways: true},
			`{"type":"pushConfig","id":11,"notifyAlways":true,"notifyDone":false}`,
		},
		"live activity config": {
			LiveActivityConfig{ID: 14},
			`{"type":"liveActivityConfig","id":14,"enabled":false}`,
		},
		"live activity config panel not shown": {
			LiveActivityConfig{ID: 14, PanelShown: new(bool)},
			`{"type":"liveActivityConfig","id":14,"enabled":false,"panelShown":false}`,
		},
		"automation": {
			Automations{Automations: []AutomationRun{{Automation: "a", Name: "n", Project: "p", Kind: AutomationWorking, Summary: "s"}}},
			`{"type":"automations","automations":[{"automation":"a","name":"n","project":"p","kind":"working","summary":"s"}]}`,
		},
		"usage limit": {
			Agents{Agents: []Agent{{Agent: "a", Project: "p", Worktree: "w", Status: AgentWaiting, Kind: KindClaude, UsageLimit: &UsageLimit{}}}},
			`{"type":"agents","agents":[{"agent":"a","project":"p","worktree":"w","status":"waiting","kind":"claude","usageLimit":{}}]}`,
		},
		"welcome": {
			Welcome{Protocol: 2, Server: "s", Hostname: "h"},
			`{"type":"welcome","protocol":2,"server":"s","hostname":"h"}`,
		},
		"load older": {LoadOlder{ID: 1}, `{"type":"loadOlder","id":1}`},
		"load history": {
			LoadHistory{ID: 1, Chat: "c"},
			`{"type":"loadHistory","id":1,"chat":"c"}`,
		},
		"load prompts": {
			LoadPrompts{ID: 1, Agent: "a"},
			`{"type":"loadPrompts","id":1,"agent":"a"}`,
		},
		"find message": {
			FindMessage{ID: 1, Agent: "a", Chat: "c", Message: 2},
			`{"type":"findMessage","id":1,"agent":"a","chat":"c","message":2}`,
		},
		"search result": {
			SearchResults{Re: 1, Results: []SearchResult{{Chat: "c", Kind: KindClaude, State: PastChatPast, Snippet: &Snippet{Text: "s", By: ByReply}}}},
			`{"type":"searchResults","re":1,"results":[{"chat":"c","kind":"claude","title":"","at":0,"state":"past","snippet":{"text":"s","by":"reply"}}]}`,
		},
		"sent prompt": {
			Prompts{Re: 1, Prompts: []SentPrompt{{Item: "i"}}},
			`{"type":"prompts","re":1,"prompts":[{"item":"i","pos":0,"at":0,"text":""}],"older":false}`,
		},
		"tool image": {
			ChatUpdate{Agent: "a", Items: []Item{{ID: "i", Kind: ItemTool, State: StateComplete, Images: []Image{{Image: "abc", Width: 10, Height: 20}}}}},
			`{"type":"chatUpdate","agent":"a","items":[{"id":"i","pos":0,"at":0,"kind":"tool","state":"complete","text":"","images":[{"image":"abc","width":10,"height":20}]}]}`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Encode(c.msg)
			if err != nil {
				t.Fatal(err)
			}
			assertSameJSON(t, []byte(c.want), got)
		})
	}
}

func TestEmptyArraysEncodeAsArrays(t *testing.T) {
	cases := map[string]Message{
		"agents":      Agents{},
		"projects":    Projects{},
		"automations": Automations{},
		"setups":      Setups{},
		"plans":       Usage{},
		"windows":     Usage{Plans: []UsagePlan{{}}},
		"items":       Chat{},
		"sections":    ItemDetail{},
		"requests":    ChatState{},
		"queued":      ChatState{},
		"commands":    Commands{},
		"files":       Changes{},
		"models":      Models{},
		"modes":       Settings{},
		"answers":     Answer{},
		"labels":      Answer{Answers: []QuestionAnswer{{}}},
		"options":     ChatState{Requests: []Request{{Questions: []Question{{}}}}},
		"results":     SearchResults{},
		"prompts":     Prompts{},
	}
	for key, msg := range cases {
		out, err := Encode(msg)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte(`"`+key+`":[]`)) || bytes.Contains(out, []byte("null")) {
			t.Errorf("%s: got %s", key, out)
		}
	}
	for _, msg := range []Message{ChatOlder{}, ChatUpdate{}, History{}} {
		out, err := Encode(msg)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte(`"items":[]`)) || bytes.Contains(out, []byte("null")) {
			t.Errorf("items: got %s", out)
		}
	}
}

func TestPanelStateKeepsRequiredFields(t *testing.T) {
	out, err := json.Marshal(PanelState{})
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, []byte(`{"waiting":0,"working":0,"done":0,"rows":[],"more":0}`), out)

	out, err = json.Marshal(PanelRow{Agent: "a", Project: "p", Branch: "b", Status: AgentWorking})
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, []byte(`{"agent":"a","project":"p","branch":"b","status":"working"}`), out)
}
