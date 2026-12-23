package chasm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rekku/internal/protocol"
)

const (
	testTurn = "01REKKVTEST000000000000103"

	noRepository = "This agent does not work in a git repository."
)

// changesTest runs a client with an agent in a linked worktree of a git
// repository. Its own directory is a different one.
func changesTest(t *testing.T, change func(*Client)) *clientTest {
	t.Helper()
	ct := newClientTest(t, change)
	ct.write("index", `{"rows":[`+
		`{"Project":{"id":"p","name":"proj","root":"/Users/dev/proj","common_git_dir":"/Users/dev/proj/.git"}},`+
		`{"Worktree":{"project":"p","path":"/Users/dev/pips","branch":"pips"}},`+
		`{"Session":{"id":"`+testAgent+`","harness":"Claude","project":"p","cwd":"/Users/dev/pips/sub","worktree":{"project":"p","path":"/Users/dev/pips"},"status":{"Idle":{}}}}`+
		`]}`)
	return ct
}

// connectedChanges is changesTest with a connection and a body for each fetch.
func connectedChanges(t *testing.T, fetch string) *clientTest {
	t.Helper()
	ct := changesTest(t, nil)
	ct.write("fetch", fetch)
	ct.start()
	ct.connected()
	return ct
}

func changesBody(changes string) string {
	return `{"Ok":{"Changes":{"changes":` + changes + `}}}`
}

func patchBody(patch string) string {
	return `{"Ok":{"ChangedFile":{"patch":` + patch + `}}}`
}

func loadChanges(t *testing.T, ct *clientTest) protocol.Changes {
	t.Helper()
	got, err := ct.client.Changes(context.Background(), protocol.LoadChanges{ID: 7, Agent: testAgent, Scope: protocol.ScopeBranch})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func loadDiff(t *testing.T, ct *clientTest) protocol.Diff {
	t.Helper()
	got, err := ct.client.Diff(context.Background(), protocol.LoadDiff{ID: 8, Agent: testAgent, Scope: protocol.ScopeBranch, Path: "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// fetched returns the "what" of each Fetch command.
func fetched(t *testing.T, ct *clientTest) []string {
	t.Helper()
	var list []string
	for _, line := range ct.lines("commands") {
		var cmd struct {
			Fetch *struct{ What json.RawMessage }
		}
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			t.Fatal(err)
		}
		if cmd.Fetch != nil {
			list = append(list, string(cmd.Fetch.What))
		}
	}
	return list
}

func TestChangesCommands(t *testing.T) {
	const where = `"worktree":{"project":"p","path":"/Users/dev/pips"}`
	for _, tt := range []struct {
		name        string
		scope       protocol.ChangeScope
		turn, chasm string
	}{
		{"branch", protocol.ScopeBranch, "", `{"Branch":{}}`},
		{"uncommitted", protocol.ScopeUncommitted, "", `{"Uncommitted":{}}`},
		{"turn", protocol.ScopeTurn, testTurn, `{"Turn":{"session":"` + testAgent + `","prompt":"` + testTurn + `"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := connectedChanges(t, changesBody(`{}`))
			got, err := ct.client.Changes(context.Background(), protocol.LoadChanges{ID: 7, Agent: testAgent, Scope: tt.scope, Turn: tt.turn})
			if err != nil || got.Re != 7 {
				t.Fatalf("changes = %+v, %v", got, err)
			}
			ct.write("fetch", patchBody(`{"Unchanged":{}}`))
			diff, err := ct.client.Diff(context.Background(), protocol.LoadDiff{ID: 8, Agent: testAgent, Scope: tt.scope, Turn: tt.turn, Path: "new.txt", OldPath: "old.txt"})
			if err != nil || diff.Re != 8 {
				t.Fatalf("diff = %+v, %v", diff, err)
			}
			want := []string{
				`{"Changes":{` + where + `,"scope":` + tt.chasm + `,"turns_of":"` + testAgent + `"}}`,
				`{"ChangedFile":{` + where + `,"scope":` + tt.chasm + `,"path":"new.txt","old_path":"old.txt"}}`,
			}
			ct.eventually("the commands", func() bool { return len(fetched(t, ct)) == 2 })
			if got := fetched(t, ct); !slices.Equal(got, want) {
				t.Errorf("commands = %s", got)
			}
		})
	}
}

func TestChangesRefusesBadMessages(t *testing.T) {
	ct := connectedChanges(t, changesBody(`{}`))
	for _, tt := range []struct {
		name  string
		scope protocol.ChangeScope
		turn  string
		path  string
	}{
		{"unknown scope", "week", "", "a"},
		{"no scope", "", "", "a"},
		{"turn without ID", protocol.ScopeTurn, "", "a"},
		{"turn with a bad ID", protocol.ScopeTurn, "3:1", "a"},
		{"branch with a turn", protocol.ScopeBranch, testTurn, "a"},
		{"uncommitted with a turn", protocol.ScopeUncommitted, testTurn, "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ct.client.Changes(context.Background(), protocol.LoadChanges{Agent: testAgent, Scope: tt.scope, Turn: tt.turn})
			wantCode(t, err, protocol.ErrorBadMessage)
			_, err = ct.client.Diff(context.Background(), protocol.LoadDiff{Agent: testAgent, Scope: tt.scope, Turn: tt.turn, Path: tt.path})
			wantCode(t, err, protocol.ErrorBadMessage)
		})
	}
	_, err := ct.client.Diff(context.Background(), protocol.LoadDiff{Agent: testAgent, Scope: protocol.ScopeBranch})
	wantCode(t, err, protocol.ErrorBadMessage)
	if got := fetched(t, ct); got != nil {
		t.Errorf("commands = %s", got)
	}
}

func TestChangesFiles(t *testing.T) {
	ct := connectedChanges(t, changesBody(`{"files":[`+
		`{"path":"z","status":"M","lines":[3,1],"later":true},`+
		`{"path":"a","status":"A","lines":[2,0]},`+
		`{"path":"b","status":"D","lines":[0,4]},`+
		`{"path":"c","old_path":"old","status":"R","lines":[0,0]},`+
		`{"path":"d","old_path":"a","status":"C","lines":[1,1]},`+
		`{"path":"e","status":"T","lines":[1,1]},`+
		`{"path":"f","status":"X","lines":[1,1]},`+
		`{"path":"g","status":"M","lines":null},`+
		`{"path":"h","status":"A"},`+
		`{"status":"M"},"nonsense"`+
		`],"live":true,"from":"abc"}`))
	got := loadChanges(t, ct)
	want := []protocol.ChangedFile{
		{Path: "a", Change: protocol.ChangeAdded, Added: 2},
		{Path: "b", Change: protocol.ChangeDeleted, Deleted: 4},
		{Path: "c", OldPath: "old", Change: protocol.ChangeRenamed},
		{Path: "d", OldPath: "a", Change: protocol.ChangeCopied, Added: 1, Deleted: 1},
		{Path: "e", Change: protocol.ChangeType, Added: 1, Deleted: 1},
		{Path: "f", Change: protocol.ChangeModified, Added: 1, Deleted: 1},
		{Path: "g", Change: protocol.ChangeModified, Binary: true},
		{Path: "h", Change: protocol.ChangeAdded, Binary: true},
		{Path: "z", Change: protocol.ChangeModified, Added: 3, Deleted: 1},
	}
	if !slices.Equal(got.Files, want) || got.More != 0 || got.Message != "" || got.Turns != nil {
		t.Errorf("changes = %+v", got)
	}
}

func TestChangesLimits(t *testing.T) {
	var files, turns []string
	for i := 1000; i >= 0; i-- {
		files = append(files, fmt.Sprintf(`{"path":"f%04d","status":"M","lines":[1,0]}`, i))
	}
	long := strings.Repeat("é", 250)
	for i := range 51 {
		title := fmt.Sprintf("turn %d", i)
		if i == 0 {
			title = "  two\\nlines " + long
		}
		turns = append(turns, fmt.Sprintf(`{"prompt":"01REKKVTEST%015d","title":"%s","at_ms":%d}`, 100-i, title, 1800000000999-int64(i)*1000))
	}
	ct := connectedChanges(t, changesBody(`{"files":[`+strings.Join(files, ",")+`],"omitted":2,"turns":[`+strings.Join(turns, ",")+`]}`))
	got := loadChanges(t, ct)
	if len(got.Files) != 1000 || got.Files[0].Path != "f0000" || got.Files[999].Path != "f0999" || got.More != 3 {
		t.Errorf("%d files, more = %d", len(got.Files), got.More)
	}
	if len(got.Turns) != 50 {
		t.Fatalf("%d turns", len(got.Turns))
	}
	first := protocol.ChangeTurn{Turn: "01REKKVTEST000000000000100", Title: "two lines " + strings.Repeat("é", 190), At: 1800000000}
	if got.Turns[0] != first || got.Turns[49].Title != "turn 49" {
		t.Errorf("turns = %+v ... %+v", got.Turns[0], got.Turns[49])
	}
}

func TestChangesWithNothingToCompare(t *testing.T) {
	const turns = `,"turns":[{"prompt":"` + testTurn + `","title":"Add","at_ms":1000}]`
	for _, tt := range []struct{ name, changes, message string }{
		{"unavailable", `{"files":[],"unavailable":"there is no checkpoint before this turn: it was deleted"` + turns + `}`, "There is no checkpoint before this turn: it was deleted."},
		{"turn gone", `{"files":[],"turn_gone":true` + turns + `}`, "This turn is not in the chat any more."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := loadChanges(t, connectedChanges(t, changesBody(tt.changes)))
			if got.Message != tt.message || len(got.Files) != 0 || len(got.Turns) != 1 {
				t.Errorf("changes = %+v", got)
			}
		})
	}
}

func TestChangesWithoutRepository(t *testing.T) {
	const session = `{"Session":{"id":"` + testAgent + `","harness":"Claude","project":"p","cwd":"/Users/dev/notes","status":{"Idle":{}}}}`
	for name, rows := range map[string]string{
		"a folder":            `{"Project":{"id":"p","name":"notes","root":"/Users/dev/notes"}},{"Worktree":{"project":"p","path":"/Users/dev/notes"}}`,
		"an unknown worktree": `{"Project":{"id":"p","name":"notes","common_git_dir":"/Users/dev/notes/.git"}}`,
		"an unknown project":  `{"Worktree":{"project":"p","path":"/Users/dev/notes"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			ct := newClientTest(t, nil)
			ct.write("index", `{"rows":[`+rows+`,`+session+`]}`)
			ct.start()
			ct.connected()
			got := loadChanges(t, ct)
			if got.Re != 7 || got.Message != noRepository || len(got.Files) != 0 {
				t.Errorf("changes = %+v", got)
			}
			_, err := ct.client.Diff(context.Background(), protocol.LoadDiff{Agent: testAgent, Scope: protocol.ScopeBranch, Path: "a"})
			wantError(t, err, protocol.ErrorServer, noRepository)
			if got := fetched(t, ct); got != nil {
				t.Errorf("commands = %s", got)
			}
		})
	}
}

func TestDiffPatches(t *testing.T) {
	const hunks = `"hunks":[{"old_start":3,"new_start":3,"lines":[" a","-b","+c"]},{"old_start":9,"new_start":9,"lines":["+d"],"later":1}]`
	const text = "@@ -3,2 +3,2 @@\n a\n-b\n+c\n@@ -9,0 +9,1 @@\n+d\n"
	for _, tt := range []struct {
		name, patch string
		want        protocol.Diff
	}{
		{"hunks", `{"Hunks":{` + hunks + `}}`, protocol.Diff{Re: 8, State: protocol.DiffText, Text: text}},
		{"truncated", `{"Hunks":{` + hunks + `,"truncated":true}}`, protocol.Diff{Re: 8, State: protocol.DiffText, Text: text, Cut: true}},
		{"no hunks", `{"Hunks":{}}`, protocol.Diff{Re: 8, State: protocol.DiffText}},
		{"binary", `{"Binary":{}}`, protocol.Diff{Re: 8, State: protocol.DiffBinary}},
		{"too large", `{"TooLarge":{}}`, protocol.Diff{Re: 8, State: protocol.DiffTooLarge}},
		{"unchanged", `{"Unchanged":{}}`, protocol.Diff{Re: 8, State: protocol.DiffUnchanged}},
		{"unknown", `{"Invented":{}}`, protocol.Diff{Re: 8, State: protocol.DiffTooLarge}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadDiff(t, connectedChanges(t, patchBody(tt.patch))); got != tt.want {
				t.Errorf("diff = %+v", got)
			}
		})
	}
}

func TestDiffCut(t *testing.T) {
	line := "+" + strings.Repeat("é", 500)
	lines := slices.Repeat([]string{line}, 400)
	t.Run("many lines", func(t *testing.T) {
		patch, _ := json.Marshal(map[string]any{"Hunks": map[string]any{"hunks": []hunk{{OldStart: 0, NewStart: 1, Lines: lines}}}})
		got := loadDiff(t, connectedChanges(t, patchBody(string(patch))))
		if !got.Cut || len(got.Text) > 256<<10 || len(got.Text) < 255<<10 || !utf8.ValidString(got.Text) ||
			!strings.HasSuffix(got.Text, line+"\n") {
			t.Errorf("cut = %t, %d bytes", got.Cut, len(got.Text))
		}
	})
	t.Run("one long line", func(t *testing.T) {
		patch, _ := json.Marshal(map[string]any{"Hunks": map[string]any{"hunks": []hunk{{OldStart: 0, NewStart: 1, Lines: []string{"+" + strings.Repeat("é", 200<<10)}}}}})
		got := loadDiff(t, connectedChanges(t, patchBody(string(patch))))
		if !got.Cut || len(got.Text) > 256<<10 || len(got.Text) < 255<<10 || !utf8.ValidString(got.Text) ||
			!strings.HasPrefix(got.Text, "@@ -0,0 +1,1 @@\n+é") {
			t.Errorf("cut = %t, %d bytes", got.Cut, len(got.Text))
		}
	})
}

func TestExampleDiffs(t *testing.T) {
	e := play(t, "diffs")
	at, ok := e.client.index.repositoryOf(e.chat.agent)
	if !ok {
		t.Fatal("the agent is in no repository")
	}
	var first string
	for line := range exampleLines(t, "diffs") {
		if strings.HasPrefix(line, `> {"Fetch":`) && first == "" {
			first = strings.TrimPrefix(line, "> ")
		}
	}
	what := Comparison{Project: at.Project, Dir: at.Path, Agent: e.chat.agent, Scope: protocol.ScopeBranch}
	if want := string(FetchChanges(11, what)); first != want {
		t.Errorf("first fetch = %s, want %s", first, want)
	}

	if len(e.fetches) != 13 {
		t.Fatalf("%d fetches", len(e.fetches))
	}
	answer := func(i int) variant {
		t.Helper()
		if len(e.fetches[i]) == 0 {
			t.Fatalf("fetch %d has no answer", i)
		}
		return <-e.fetches[i]
	}
	list := func(i int) protocol.Changes {
		t.Helper()
		got, err := changesOf(answer(i), e.client.log)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	diff := func(i int) protocol.Diff {
		t.Helper()
		got, err := diffOf(answer(i), e.client.log)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	files := []protocol.ChangedFile{
		{Path: "changed.txt", Change: protocol.ChangeModified, Added: 1, Deleted: 1},
		{Path: "deleted.txt", Change: protocol.ChangeDeleted, Deleted: 3},
		{Path: "image.bin", Change: protocol.ChangeAdded, Binary: true},
		{Path: "large.txt", Change: protocol.ChangeAdded, Added: 30000},
		{Path: "moved-here.txt", OldPath: "moved.txt", Change: protocol.ChangeRenamed},
		{Path: "new.txt", Change: protocol.ChangeAdded, Added: 1},
		{Path: "renamed.txt", OldPath: "old.txt", Change: protocol.ChangeRenamed, Added: 1, Deleted: 1},
	}
	var turns []protocol.ChangeTurn
	for _, i := range []int{0, 1, 9} { // Branch, uncommitted, and the turn.
		got := list(i)
		if !slices.Equal(got.Files, files) || got.Message != "" || len(got.Turns) != 1 || got.Turns[0].Title != "stream 1 1" {
			t.Errorf("changes %d = %+v", i, got)
		}
		turns = got.Turns
	}

	const changed = "@@ -1,7 +1,7 @@\n apple 1\n apple 2\n apple 3\n-apple 4\n+a ripe apple\n apple 5\n apple 6\n apple 7\n"
	for i, want := range map[int]protocol.Diff{
		2:  {State: protocol.DiffText, Text: changed},
		3:  {State: protocol.DiffText, Text: "@@ -0,0 +1,1 @@\n+a new file\n"},
		4:  {State: protocol.DiffText, Text: "@@ -1,3 +0,0 @@\n-pear 1\n-pear 2\n-pear 3\n"},
		6:  {State: protocol.DiffUnchanged},
		7:  {State: protocol.DiffBinary},
		8:  {State: protocol.DiffTooLarge},
		10: {State: protocol.DiffText, Text: changed},
	} {
		if got := diff(i); got != want {
			t.Errorf("diff %d = %+v", i, got)
		}
	}
	if got := diff(5); got.State != protocol.DiffText || !strings.Contains(got.Text, "-plum 7\n+a ripe plum\n") {
		t.Errorf("diff of the renamed file = %+v", got)
	}

	gone := list(11)
	if gone.Message != messageTurnGone || len(gone.Files) != 0 || !slices.Equal(gone.Turns, turns) {
		t.Errorf("turn gone = %+v", gone)
	}
	_, err := diffOf(answer(12), e.client.log)
	wantCode(t, err, protocol.ErrorServer)
}

func wantError(t *testing.T, err error, code protocol.ErrorCode, message string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code || e.Message != message {
		t.Errorf("error = %v, want %s: %s", err, code, message)
	}
}

func TestChangesErrors(t *testing.T) {
	const gone = "This is not there any more. Load the changes again."
	const lost = "The connection to Chasm was lost."
	for _, tt := range []struct {
		name, fetch string
		code        protocol.ErrorCode
		message     string
	}{
		{"not found", `{"Err":{"NotFound":{}}}`, protocol.ErrorServer, gone},
		{"internal", `{"Err":{"Internal":{"message":"git took too long"}}}`, protocol.ErrorServer, "Git took too long."},
		{"internal without text", `{"Err":{"Internal":{}}}`, protocol.ErrorServer, "Chasm could not read the changes."},
		{"disconnected", `{"Err":{"Internal":{"message":"disconnected"}}}`, protocol.ErrorChasmUnavailable, lost},
		{"superseded", `{"Err":{"Superseded":{}}}`, protocol.ErrorChasmUnavailable, "Chasm took another request instead. Try again."},
		{"unknown error", `{"Err":{"Invented":{}}}`, protocol.ErrorServer, "Chasm could not read the changes."},
		{"unknown body", `{"Ok":{"Invented":{}}}`, protocol.ErrorServer, "Chasm could not read the changes."},
		{"lost bridge", "crash", protocol.ErrorChasmUnavailable, lost},
		{"no answer", "silent", protocol.ErrorChasmUnavailable, "Chasm did not answer in time."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, request := range []func(*Client) error{
				func(c *Client) error {
					_, err := c.Changes(context.Background(), protocol.LoadChanges{Agent: testAgent, Scope: protocol.ScopeBranch})
					return err
				},
				func(c *Client) error {
					_, err := c.Diff(context.Background(), protocol.LoadDiff{Agent: testAgent, Scope: protocol.ScopeBranch, Path: "a"})
					return err
				},
			} {
				ct := changesTest(t, func(c *Client) {
					if tt.fetch == "silent" {
						c.answerTimeout = 50 * time.Millisecond
					}
				})
				ct.write("fetch", tt.fetch)
				ct.start()
				ct.connected()
				wantError(t, request(ct.client), tt.code, tt.message)
			}
		})
	}
}

func TestChangesRefusedByBridge(t *testing.T) {
	ct := changesTest(t, nil)
	ct.write("mode", "refuse Fetch")
	ct.start()
	ct.connected()
	_, err := ct.client.Changes(context.Background(), protocol.LoadChanges{Agent: testAgent, Scope: protocol.ScopeBranch})
	wantError(t, err, protocol.ErrorChasmUnavailable, "The bridge to Chasm cannot read the changes. Run `just chasm-bridge` on the Mac.")
}

func TestChangesNeedAnAgent(t *testing.T) {
	ct := connectedChanges(t, changesBody(`{}`))
	_, err := ct.client.Changes(context.Background(), protocol.LoadChanges{Agent: "gone", Scope: protocol.ScopeBranch})
	wantCode(t, err, protocol.ErrorUnknownAgent)
	_, err = ct.client.Diff(context.Background(), protocol.LoadDiff{Agent: "gone", Scope: protocol.ScopeBranch, Path: "a"})
	wantCode(t, err, protocol.ErrorUnknownAgent)

	_, err = New(Config{}).Changes(context.Background(), protocol.LoadChanges{Agent: testAgent, Scope: protocol.ScopeBranch})
	wantCode(t, err, protocol.ErrorChasmUnavailable)
}
