package chasm

// The JSON in this file is written by hand from Chasm's Rust types. Only
// TestRecordedHistory has data from Chasm.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rekku/internal/protocol"
)

const (
	testNative = "5f0c1b1e-6f0a-4c55-9b51-0d7f3f0c9a11"
	testChat   = "claude:" + testNative
	// firstMessage is a message ID as Chasm makes them. A float64 cannot hold it.
	firstMessage = 117760720896000003
)

func hit(fields string) string {
	return `{"harness":"Claude","native_id":"` + testNative + `","title":"","last_ms":9000,"path":"/t.jsonl","resume_command":"claude --resume x"` + fields + `}`
}

func searchBody(more string, hits ...string) string {
	return `{"Ok":{"SearchHistory":{"hits":[` + strings.Join(hits, ",") + `]` + more + `}}}`
}

func sessionBody(hit string) string {
	return `{"Ok":{"HistorySession":{"hit":` + hit + `}}}`
}

func messagesBody(more string, messages ...string) string {
	return `{"Ok":{"HistoryMessages":{"messages":[` + strings.Join(messages, ",") + `]` + more + `}}}`
}

// connectedHistory is a client with a connection and an answer for each kind of
// fetch.
func connectedHistory(t *testing.T, answers map[string]string, rows ...string) *clientTest {
	t.Helper()
	ct := newClientTest(t, func(c *Client) { c.answerTimeout = waitLimit })
	if len(rows) > 0 {
		ct.write("index", `{"rows":[`+strings.Join(rows, ",")+`]}`)
	}
	for kind, body := range answers {
		ct.write("fetch-"+kind, body)
	}
	ct.start()
	ct.connected()
	return ct
}

func search(t *testing.T, ct *clientTest, query string) protocol.SearchResults {
	t.Helper()
	got, err := ct.client.NewSearcher().Begin(context.Background(), protocol.Search{ID: 7, Query: query})()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSearch(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	message := int64(firstMessage)
	ct := connectedHistory(t, map[string]string{"SearchHistory": searchBody(`,"indexing":true`,
		hit(`,"title":"Add the report","title_matches":[[8,14]],"cwd":"/w/orchard","session":"`+testAgent+`","profile":"p2",`+
			`"snippet":{"user":true,"text":"Sort the päron","matches":[[9,15]],"message":117760720896000003,"find":["the päron"]}`),
		`{"harness":"Agy","native_id":"a-1","title":"Old","last_ms":8000,"cwd":"/w/orchard/docs","archived":"`+otherAgent+`",`+
			`"resume_command":"","snippet":{"text":"The end."}}`,
		`{"harness":"Claude","native_id":"past","title":"Past","last_ms":7000,"cwd":`+quote(folder)+`,"resume_command":""}`,
		`{"harness":"Claude","native_id":"gone","title":"Gone","last_ms":6000,"cwd":`+quote(home+"/not/a/folder")+`,"resume_command":""}`,
		`{"harness":"Claude","native_id":"nowhere","title":"Nowhere","last_ms":5000,"resume_command":""}`,
	)},
		sessionRow(`"harness":"Claude","status":{"Idle":{}}`),
		`{"Session":{"id":"`+otherAgent+`","harness":"Agy","cwd":"/w/orchard","status":{"Idle":{}},"disposition":{"Archived":{"at_ms":1}}}}`,
		`{"Project":{"id":"p","name":"orchard","common_git_dir":"/w/orchard/.git"}}`,
		`{"Worktree":{"project":"p","path":"/w/orchard","branch":"main","main":true}}`,
		`{"Daemon":{"phase":{"Ready":{}},"profiles":[{"id":"p1","label":"Home","color":"#111111"},{"id":"p2","label":"Work","color":"#222222"}]}}`,
	)
	want := protocol.SearchResults{Re: 7, Indexing: true, Results: []protocol.SearchResult{
		{
			Chat: testChat, Kind: "claude", Title: "Add the report", TitleMatches: [][2]int{{8, 14}}, At: 9, Place: "orchard › main",
			Profile: &protocol.Profile{Label: "Work", Color: "#222222"}, State: "open", Agent: testAgent,
			Snippet: &protocol.Snippet{Text: "Sort the päron", Matches: [][2]int{{9, 15}}, By: "prompt", Message: &message, Find: []string{"the päron"}},
		},
		{
			Chat: "agy:a-1", Kind: "agy", Title: "Old", At: 8, Place: "orchard › main · docs", State: "archived", Agent: otherAgent,
			Snippet: &protocol.Snippet{Text: "The end.", By: "reply"},
		},
		{Chat: "claude:past", Kind: "claude", Title: "Past", At: 7, Place: folder, State: "past", CanContinue: true},
		{Chat: "claude:gone", Kind: "claude", Title: "Gone", At: 6, Place: "~/not/a/folder", State: "past"},
		{Chat: "claude:nowhere", Kind: "claude", Title: "Nowhere", At: 5, State: "past"},
	}}
	if got := search(t, ct, "päron"); !reflect.DeepEqual(got, want) {
		t.Errorf("results = %+v\nwant %+v", got, want)
	}
	wantLines(t, "commands", fetched(t, ct), []string{`{"SearchHistory":{"query":"päron","limit":100}}`})
}

// recordedAnswers returns the answers to each kind of fetch in a file of
// testdata, one on each line.
func recordedAnswers(t *testing.T, name string) map[string]string {
	t.Helper()
	kinds := map[uint32]string{}
	answers := map[string][]string{}
	for line := range exampleLines(t, name) {
		msg := parse(t, line[2:])
		var fetch struct {
			ID   uint32
			What variant
			Body json.RawMessage
		}
		_ = decode(msg.body, &fetch)
		switch msg.name {
		case "Fetch":
			kinds[fetch.ID] = fetch.What.name
		case "Fetched":
			answers[kinds[fetch.ID]] = append(answers[kinds[fetch.ID]], string(fetch.Body))
		}
	}
	files := map[string]string{}
	for kind, bodies := range answers {
		files[kind] = strings.Join(bodies, "\n")
	}
	return files
}

// recordedHistorySession returns the first session ID present in the recorded
// SearchHistory answers, so the test stays independent of how many earlier
// examples ran before history.jsonl was recorded.
func recordedHistorySession(t *testing.T, searchLines string) string {
	t.Helper()
	for _, line := range strings.Split(searchLines, "\n") {
		var body struct {
			Ok struct {
				SearchHistory struct {
					Hits []struct {
						Session string
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(line), &body); err == nil {
			for _, hit := range body.Ok.SearchHistory.Hits {
				if hit.Session != "" {
					return hit.Session
				}
			}
		}
	}
	t.Fatal("no session in recorded SearchHistory")
	return ""
}

func TestRecordedHistory(t *testing.T) {
	const chat = "claude:00000000-0000-4000-8000-000000000001"
	answers := recordedAnswers(t, "history")
	agent := recordedHistorySession(t, answers["SearchHistory"])
	ct := connectedHistory(t, answers,
		`{"Session":{"id":"`+agent+`","harness":"Claude","cwd":"/Users/dev/proj","status":{"New":{}}}}`)
	ctx := context.Background()

	searcher := ct.client.NewSearcher()
	var found []string
	for range 5 {
		got, err := searcher.Begin(ctx, protocol.Search{})()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got.Results {
			found = append(found, fmt.Sprintf("%s %s %s: %s %v", r.Chat, r.State, r.Agent, r.Title, r.TitleMatches))
			found = append(found, fmt.Sprintf("%s: %s %v %q %d", r.Snippet.By, r.Snippet.Text, r.Snippet.Matches, r.Snippet.Find, *r.Snippet.Message))
		}
		if len(found) >= 6 {
			break
		}
	}
	// The agent is not archived in the index of this test.
	open := chat + " open " + agent + ": Sort the pears by weight []"
	reply := `reply: The päron are sorted. [[4 10]] ["päron"] 115816897183744000`
	wantLines(t, "results", found, []string{
		chat + " past : Sort the pears by weight [[9 14] [18 21]]",
		`prompt: Sort the pears by weight [[9 14] [18 21]] ["pears" "wei"] 115816896921600000`,
		open, reply, open, reply,
	})

	history, err := ct.client.History(ctx, protocol.LoadHistory{Chat: chat})
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for _, it := range history.Items {
		items = append(items, fmt.Sprintf("%s %s: %s", it.ID, it.Kind, it.Text))
	}
	wantLines(t, "history", items, []string{
		"115816896921600000 prompt: Sort the pears by weight",
		"115816896987136000 reply: I look at the scale first.",
		"115816897052672000 tool: Ran ls scale",
		"115816897183744000 reply: The päron are sorted.",
	})

	prompts, err := ct.client.Prompts(ctx, protocol.LoadPrompts{Agent: agent})
	if err != nil || len(prompts.Prompts) != 1 || prompts.Prompts[0].Text != "Sort the pears by weight" {
		t.Errorf("prompts = %+v, %v", prompts, err)
	}
	find := protocol.FindMessage{Agent: agent, Chat: chat, Message: 115816897183744000}
	if got, err := ct.client.FindMessage(ctx, find); err != nil || got.Pos != 3 || got.Item != "fork:msg:1:m2:0" {
		t.Errorf("found = %+v, %v", got, err)
	}
	_, err = ct.client.FindMessage(ctx, find)
	wantCode(t, err, protocol.ErrorUnknownItem)
}

func TestSearchLeavesOutWhatItCannotRead(t *testing.T) {
	log := captureLog(t)
	ct := connectedHistory(t, map[string]string{"SearchHistory": searchBody("",
		`5`, `{"harness":"Claude"}`,
		`{"harness":"Claude","native_id":"../../secret-path","title":"t","last_ms":1}`,
		`{"harness":"Codex","native_id":"c1","title":"t","last_ms":1}`,
		`{"harness":{"New":{}},"native_id":"c2","title":"t","last_ms":1}`,
		`{"harness":"Claude","native_id":"ok","title":7,"last_ms":3000,"title_matches":"x","cwd":["/a"],"snippet":"x"}`,
	)})
	want := []protocol.SearchResult{{Chat: "claude:ok", Kind: "claude", At: 3, State: "past"}}
	if got := search(t, ct, "private words").Results; !reflect.DeepEqual(got, want) {
		t.Errorf("results = %+v, want %+v", got, want)
	}
	ct.stop()
	if text := log.String(); strings.Contains(text, "secret") || strings.Contains(text, "private") {
		t.Errorf("the log has content: %s", text)
	}
}

// Chasm can name a session that the agent list does not have, for example a
// side chat.
func TestSearchResultOfAnotherSession(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SearchHistory": searchBody("",
		hit(`,"cwd":`+quote(t.TempDir())+`,"session":"`+otherAgent+`"`))})
	want := []protocol.SearchResult{{Chat: testChat, Kind: "claude", At: 9, State: "past"}}
	got := search(t, ct, "").Results
	if len(got) == 1 {
		got[0].Place = ""
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("results = %+v, want %+v", got, want)
	}
}

func TestMatches(t *testing.T) {
	const text = "aä€b" // The characters start at the bytes 0, 1, 3, and 6.
	for _, tt := range []struct {
		name  string
		pairs string
		want  [][2]int
	}{
		{"good", `[[0,1],[1,3],[3,7]]`, [][2]int{{0, 1}, {1, 3}, {3, 7}}},
		{"none", `[]`, nil},
		{"past the end", `[[6,8],[9,10]]`, nil},
		{"negative", `[[-1,1]]`, nil},
		{"end before start", `[[3,1]]`, nil},
		{"empty", `[[1,1]]`, nil},
		{"inside a character", `[[2,3],[1,2],[0,1],[4,6]]`, [][2]int{{0, 1}}},
		{"too large", `[[0,18446744073709551615],[0,1]]`, [][2]int{{0, 1}}},
		{"no pairs", `["x",[1],[0,1,2],[0,1]]`, [][2]int{{0, 1}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var pairs []json.RawMessage
			if err := json.Unmarshal([]byte(tt.pairs), &pairs); err != nil {
				t.Fatal(err)
			}
			if got := matchesOf(text, pairs); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("matches = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLongResultIsCut(t *testing.T) {
	long := strings.Repeat("é", maxSnippet+10)
	ct := connectedHistory(t, map[string]string{"SearchHistory": searchBody("",
		hit(`,"title":"`+long+`","title_matches":[[0,2],[2000,2002]],"snippet":{"text":"`+long+`","matches":[[0,2],[802,804]],"find":["`+long+`","","b"]}`))})
	got := search(t, ct, "é").Results[0]
	if n := len([]rune(got.Title)); n != maxTitle || !reflect.DeepEqual(got.TitleMatches, [][2]int{{0, 2}}) {
		t.Errorf("the title has %d characters, with the matches %v", n, got.TitleMatches)
	}
	if n := len([]rune(got.Snippet.Text)); n != maxSnippet || !reflect.DeepEqual(got.Snippet.Matches, [][2]int{{0, 2}}) {
		t.Errorf("the snippet has %d characters, with the matches %v", n, got.Snippet.Matches)
	}
	// The phone sends the texts back, so the server must take them.
	if err := checkFind(got.Snippet.Find); err != nil || len(got.Snippet.Find) != 2 {
		t.Errorf("%d texts to find, %v", len(got.Snippet.Find), err)
	}
}

func TestPlace(t *testing.T) {
	x := indexOf(t,
		`{"Project":{"id":"p","name":"orchard","renamed":"Orchard","common_git_dir":"/w/orchard/.git"}}`,
		`{"Project":{"id":"n","name":"notes"}}`,
		`{"Worktree":{"project":"p","path":"/w/orchard","branch":"main"}}`,
		`{"Worktree":{"project":"p","path":"/w/orchard/trees/pick","branch":"pick"}}`,
		`{"Worktree":{"project":"p","path":"/w/detached"}}`,
		`{"Worktree":{"project":"n","path":"/Users/dev/notes"}}`,
	)
	for cwd, want := range map[string]string{
		"/w/orchard":                  "Orchard › main",
		"/w/orchard/trees/pick/a/b":   "Orchard › pick · a/b",
		"/w/orchard-2":                "/w/orchard-2",
		"/w/detached":                 "Orchard › detached",
		"/Users/dev/notes":            "notes",
		"/Users/dev/notes/of/the/day": "~/notes/of/the/day",
		"/Users/dev":                  "~",
		"/Users/developer":            "/Users/developer",
		"":                            "",
	} {
		if got := x.place(cwd, "/Users/dev"); got != want {
			t.Errorf("place of %q = %q, want %q", cwd, got, want)
		}
	}
}

func TestBadHistoryMessages(t *testing.T) {
	ct := connectedHistory(t, nil)
	c, ctx := ct.client, context.Background()
	run := func(what string, call func() error) {
		t.Helper()
		if err := call(); err == nil {
			t.Errorf("%s: no error", what)
		} else {
			wantCode(t, err, protocol.ErrorBadMessage)
		}
	}
	run("long query", func() error {
		_, err := c.NewSearcher().Begin(ctx, protocol.Search{Query: strings.Repeat("a", maxQuery+1)})()
		return err
	})
	for _, chat := range []string{
		"", "claude", "claude:", ":" + testNative, "codex:" + testNative, "Claude:" + testNative, testNative,
		"claude:/etc/passwd", "claude:../x", "claude:a b", "claude:-rf", "claude:a\n", "claude:" + strings.Repeat("a", 200),
	} {
		run("history of "+chat, func() error {
			_, err := c.History(ctx, protocol.LoadHistory{Chat: chat})
			return err
		})
		run("message of "+chat, func() error {
			_, err := c.FindMessage(ctx, protocol.FindMessage{Agent: testAgent, Chat: chat, Message: 1})
			return err
		})
		run("continue "+chat, func() error { return ct.run(protocol.ContinueChat{Action: testAction, Chat: chat}) })
	}
	run("many texts to find", func() error {
		_, err := c.FindMessage(ctx, protocol.FindMessage{Agent: testAgent, Chat: testChat, Message: 1, Find: make([]string, maxFinds+1)})
		return err
	})
	run("long text to find", func() error {
		_, err := c.FindMessage(ctx, protocol.FindMessage{Agent: testAgent, Chat: testChat, Message: 1, Find: []string{strings.Repeat("a", maxFindText+1)}})
		return err
	})
	if got := fetched(t, ct); got != nil {
		t.Errorf("commands = %s", got)
	}
}

// waitForSearches waits until the bridge has n searches, and checks that it
// does not get more at once.
func waitForSearches(ct *clientTest, n int) {
	ct.t.Helper()
	ct.eventually(fmt.Sprintf("search %d", n), func() bool { return ct.count("SearchHistory") >= n })
	time.Sleep(20 * time.Millisecond)
	if got := ct.count("SearchHistory"); got != n {
		ct.t.Errorf("the bridge has %d searches, want %d", got, n)
	}
}

// answerSearch answers the last search that the bridge got.
func answerSearch(ct *clientTest, body string) {
	ct.t.Helper()
	last := ct.lines("commands")
	var cmd struct{ Fetch struct{ ID uint32 } }
	if err := json.Unmarshal([]byte(last[len(last)-1]), &cmd); err != nil || cmd.Fetch.ID == 0 {
		ct.t.Fatalf("the last command is no fetch: %v", last)
	}
	ct.say(fmt.Sprintf(`{"Fetched":{"id":%d,"body":%s}}`, cmd.Fetch.ID, body))
}

const superseded = `{"Err":{"Superseded":{}}}`

type searched struct {
	results protocol.SearchResults
	err     error
}

func begin(s *Searcher, query string) chan searched {
	run := s.Begin(context.Background(), protocol.Search{Query: query})
	done := make(chan searched, 1)
	go func() {
		results, err := run()
		done <- searched{results, err}
	}()
	return done
}

// chasmd answers only the latest search of a connection, and all phones share
// one. So the searches of two phones wait for each other.
func TestTwoPhonesSearch(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SearchHistory": "silent"})
	first, second := ct.client.NewSearcher(), ct.client.NewSearcher()

	a := begin(first, "a")
	waitForSearches(ct, 1)
	b := begin(second, "b")
	waitForSearches(ct, 1)
	// The Mac can drop a search all the same. The phone must not see that.
	answerSearch(ct, superseded)
	waitForSearches(ct, 2)
	answerSearch(ct, searchBody("", hit(`,"title":"of a"`)))
	if got := <-a; got.err != nil || got.results.Results[0].Title != "of a" {
		t.Errorf("first phone: %+v", got)
	}
	waitForSearches(ct, 3)
	answerSearch(ct, searchBody("", hit(`,"title":"of b"`)))
	if got := <-b; got.err != nil || got.results.Results[0].Title != "of b" {
		t.Errorf("second phone: %+v", got)
	}
}

func TestNewSearchReplacesTheLastOneOfThePhone(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SearchHistory": "silent"})
	phone, other := ct.client.NewSearcher(), ct.client.NewSearcher()

	running := begin(other, "other")
	waitForSearches(ct, 1)
	var replaced []chan searched
	for _, query := range []string{"h", "ha", "har"} {
		replaced = append(replaced, begin(phone, query))
	}
	newest := begin(phone, "harvest")
	for _, done := range replaced {
		wantCode(t, (<-done).err, protocol.ErrorOutdated)
	}
	answerSearch(ct, searchBody("", hit("")))
	if got := <-running; got.err != nil {
		t.Errorf("the search of the other phone: %v", got.err)
	}
	waitForSearches(ct, 2)

	// A search that runs makes room too.
	last := begin(phone, "harvests")
	wantCode(t, (<-newest).err, protocol.ErrorOutdated)
	waitForSearches(ct, 3)
	answerSearch(ct, searchBody("", hit("")))
	if got := <-last; got.err != nil {
		t.Errorf("the newest search: %v", got.err)
	}
	if n := ct.count(`"query":"harvests"`); n != 1 {
		t.Errorf("the newest search went out %d times", n)
	}
	if n := ct.count(`"query":"ha"`); n != 0 {
		t.Error("a replaced search went out")
	}
}

func TestSupersededAgainAndAgain(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SearchHistory": superseded})
	_, err := ct.client.NewSearcher().Begin(context.Background(), protocol.Search{})()
	wantCode(t, err, protocol.ErrorChasmUnavailable)
}

func TestHistoryFailures(t *testing.T) {
	log := captureLog(t)
	for _, tt := range []struct {
		name, body string
		code       protocol.ErrorCode
	}{
		{"unknown chat", `{"Err":{"NotFound":{}}}`, protocol.ErrorUnknownChat},
		{"internal", `{"Err":{"Internal":{"message":"near \"secret words\": syntax error"}}}`, protocol.ErrorServer},
		{"invalid input", `{"Err":{"InvalidInput":{"message":"secret words"}}}`, protocol.ErrorServer},
		{"another body", `{"Ok":{"Invented":{"text":"secret words"}}}`, protocol.ErrorServer},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := connectedHistory(t, map[string]string{"HistoryMessages": tt.body})
			_, err := ct.client.History(context.Background(), protocol.LoadHistory{Chat: testChat})
			wantCode(t, err, tt.code)
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error has content: %v", err)
			}
		})
	}
	if strings.Contains(log.String(), "secret") {
		t.Errorf("the log has content: %s", log)
	}
}

func TestHistory(t *testing.T) {
	long := strings.Repeat("a", maxItemText-2)
	ct := connectedHistory(t, map[string]string{"HistoryMessages": messagesBody(`,"earlier":true`,
		`{"id":117760720896000003,"user":true,"at_ms":5000,"text":"Fix it"}`,
		`{"id":117760720896000004,"at_ms":6000,"tool":{"tool":"Read","name":"Read","input":{"file_path":"/a/ws.go"}}}`,
		`{"id":117760720896000005,"at_ms":7000,"notice":{"Compacted":{"pre_tokens":9}}}`,
		`{"id":117760720896000006,"at_ms":7000,"notice":{"Invented":{}}}`,
		`"x"`, `{"at_ms":1,"text":"no ID"}`,
		`{"id":117760720896000007,"at_ms":8000,"text":"Done."}`,
		`{"id":117760720896000008,"at_ms":9000,"text":"`+long+`"}`,
	)})
	before, until := int64(firstMessage+9), int64(firstMessage)
	got, err := ct.client.History(context.Background(), protocol.LoadHistory{ID: 7, Chat: testChat, Before: &before, Until: &until})
	if err != nil {
		t.Fatal(err)
	}
	want := protocol.History{Re: 7, Older: true, Items: []protocol.Item{
		{ID: "117760720896000003", Pos: 117760720896000003, At: 5, Kind: "prompt", State: "complete", Text: "Fix it"},
		{ID: "117760720896000004", Pos: 117760720896000004, At: 6, Kind: "tool", State: "complete", Text: "Read ws.go"},
		{ID: "117760720896000005", Pos: 117760720896000005, At: 7, Kind: "notice", State: "complete", Text: "Context compacted"},
		{ID: "117760720896000007", Pos: 117760720896000007, At: 8, Kind: "reply", State: "complete", Text: "Done."},
		// Chasm cuts a text at 32 KiB and does not say so.
		{ID: "117760720896000008", Pos: 117760720896000008, At: 9, Kind: "reply", State: "complete", Text: long, Cut: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("history = %+v", got)
	}
	wantLines(t, "commands", fetched(t, ct), []string{
		`{"HistoryMessages":{"harness":"Claude","native_id":"` + testNative + `","before":117760720896000012,"limit":50,"until":117760720896000003}}`,
	})
}

func TestHistoryGoesPastWhatItCannotShow(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"HistoryMessages": strings.Join([]string{
		messagesBody(`,"earlier":true`, `{"id":50,"notice":{"Invented":{}}}`, `{"id":51}`),
		messagesBody("", `{"id":10,"user":true,"text":"Hi"}`),
	}, "\n")})
	got, err := ct.client.History(context.Background(), protocol.LoadHistory{Chat: testChat})
	if err != nil || got.Older || len(got.Items) != 1 || got.Items[0].Pos != 10 {
		t.Errorf("history = %+v, %v", got, err)
	}
	if n := ct.count(`"before":50`); n != 1 {
		t.Errorf("%d fetches before the page, want 1", n)
	}
}

// With until, one answer of Chasm can have megabytes.
func TestLongHistoryIsCut(t *testing.T) {
	const count = 2 * maxPageText / (30 << 10)
	var messages []string
	for i := range count {
		messages = append(messages, fmt.Sprintf(`{"id":%d,"at_ms":1,"text":"%s"}`, i+1, strings.Repeat("a", 30<<10)))
	}
	ct := connectedHistory(t, map[string]string{"HistoryMessages": messagesBody("", messages...)})
	until := int64(1)
	got, err := ct.client.History(context.Background(), protocol.LoadHistory{Chat: testChat, Until: &until})
	if err != nil {
		t.Fatal(err)
	}
	size := 0
	for _, it := range got.Items {
		size += len(it.Text)
	}
	if size > maxPageText || size < maxPageText/2 || !got.Older || got.Items[len(got.Items)-1].Pos != count {
		t.Errorf("%d items with %d bytes, older %v", len(got.Items), size, got.Older)
	}
}

func summary(pos int, text string) string {
	return fmt.Sprintf(`{"id":"user:%d","pos":%d,"text":%s,"at_ms":%d}`, pos, pos, quote(text), pos*1000)
}

func promptsBody(prompts ...string) string {
	return `{"Ok":{"SessionPrompts":{"prompts":[` + strings.Join(prompts, ",") + `]}}}`
}

func TestPrompts(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SessionPrompts": promptsBody(
		summary(1, "Fix it"),
		summary(2, "[Message from agent orchard/2, sent through chasm.]\n\nThe dates are ready."),
		summary(3, "[Message from agent orchard/2, sent through chasm. It started this session for the user to continue with you: your replies go to the user, not back to orchard/2.]\n\nHi"),
		summary(4, "[Agent scene finished its turn, sent through chasm.]\n\nDone"),
		summary(5, "[Agent scene's turn failed, sent through chasm.]\n\nNo"),
		summary(6, "[Agent scene (01REK) merged its worktree, sent through chasm.]\n\nOK"),
		`"x"`, `{"pos":7}`,
		summary(8, "[Agent notes]\nWhat does \"sent through chasm\" mean?"),
		`{"id":"user:9","pos":9,"text":"","at_ms":9000,"attachments":[`+testAttachment+`,{"Text":{"blob":"c","bytes":9,"lines":2}}]}`,
	)})
	got, err := ct.client.Prompts(context.Background(), protocol.LoadPrompts{ID: 7, Agent: testAgent})
	if err != nil {
		t.Fatal(err)
	}
	want := protocol.Prompts{Re: 7, Prompts: []protocol.SentPrompt{
		{Item: "user:1", Pos: 1, At: 1, Text: "Fix it"},
		{Item: "user:8", Pos: 8, At: 8, Text: "[Agent notes]\nWhat does \"sent through chasm\" mean?"},
		{Item: "user:9", Pos: 9, At: 9, Text: "[pasted text]", Images: []protocol.Image{testImage}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("prompts = %+v", got)
	}
	before := int64(8)
	if _, err := ct.client.Prompts(context.Background(), protocol.LoadPrompts{Agent: testAgent, Before: &before}); err != nil {
		t.Fatal(err)
	}
	wantLines(t, "commands", fetched(t, ct), []string{
		`{"SessionPrompts":{"session":"` + testAgent + `","before":9223372036854775807}}`,
		`{"SessionPrompts":{"session":"` + testAgent + `","before":8}}`,
	})

	_, err = ct.client.Prompts(context.Background(), protocol.LoadPrompts{Agent: otherAgent})
	wantCode(t, err, protocol.ErrorUnknownAgent)
	before = -1
	_, err = ct.client.Prompts(context.Background(), protocol.LoadPrompts{Agent: testAgent, Before: &before})
	wantCode(t, err, protocol.ErrorBadMessage)
}

func TestPromptsHaveTheNewestPageFirst(t *testing.T) {
	var all []string
	for i := range promptPage + 5 {
		all = append(all, summary(i+1, "p"))
	}
	ct := connectedHistory(t, map[string]string{"SessionPrompts": promptsBody(all...) + "\n" + promptsBody(all[:5]...)})
	got, err := ct.client.Prompts(context.Background(), protocol.LoadPrompts{Agent: testAgent})
	if err != nil || !got.Older || len(got.Prompts) != promptPage || got.Prompts[0].Pos != 6 {
		t.Fatalf("%d prompts, older %v, %v", len(got.Prompts), got.Older, err)
	}
	got, err = ct.client.Prompts(context.Background(), protocol.LoadPrompts{Agent: testAgent, Before: &got.Prompts[0].Pos})
	if err != nil || got.Older || len(got.Prompts) != 5 {
		t.Errorf("%d older prompts, older %v, %v", len(got.Prompts), got.Older, err)
	}
}

func TestFindMessage(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"FindMessage": `{"Ok":{"FindMessage":{"item":"user:3","pos":12}}}`})
	m := protocol.FindMessage{ID: 7, Agent: testAgent, Chat: testChat, Message: firstMessage, Find: []string{"the päron"}}
	got, err := ct.client.FindMessage(context.Background(), m)
	if want := (protocol.Found{Re: 7, Item: "user:3", Pos: 12}); err != nil || got != want {
		t.Errorf("found = %+v, %v; want %+v", got, err, want)
	}
	wantLines(t, "commands", fetched(t, ct), []string{
		`{"FindMessage":{"session":"` + testAgent + `","harness":"Claude","native_id":"` + testNative + `","message":117760720896000003,"find":["the päron"]}}`,
	})

	ct.write("fetch-FindMessage", `{"Err":{"NotFound":{}}}`)
	_, err = ct.client.FindMessage(context.Background(), m)
	wantCode(t, err, protocol.ErrorUnknownItem)
	m.Agent = otherAgent
	_, err = ct.client.FindMessage(context.Background(), m)
	wantCode(t, err, protocol.ErrorUnknownAgent)
}

func newSession(folder string) string {
	return `"action":{"NewSession":{"cwd":` + quote(folder) + `,"harness":"Claude","resume":"` + testNative + `"}}`
}

const createdSession = `{"Done":{"created":{"Session":{"session":"` + otherAgent + `"}}}}`

func TestContinueChat(t *testing.T) {
	folder := t.TempDir()
	ct := connectedHistory(t, map[string]string{"HistorySession": sessionBody(hit(`,"cwd":` + quote(folder)))})
	ct.write("result", createdSession)
	m := protocol.ContinueChat{Action: testAction, Chat: testChat}
	got, err := ct.client.Act(context.Background(), m)
	if err != nil || got.Agent != otherAgent {
		t.Fatalf("ok = %+v, %v", got, err)
	}
	if n := ct.count(newSession(folder)); n != 1 {
		t.Errorf("%d actions with the folder of the history, want 1: %q", n, ct.lines("commands"))
	}

	// The history changed in the meantime. Chasm refuses another payload, so a
	// retry must have the first one.
	ct.write("fetch-HistorySession", sessionBody(hit(`,"cwd":"/somewhere/else"`)))
	got, err = ct.client.Act(context.Background(), m)
	if err != nil || got.Agent != otherAgent {
		t.Errorf("ok of the retry = %+v, %v", got, err)
	}
	if n := ct.count(newSession(folder)); n != 2 {
		t.Errorf("%d actions with the same payload, want 2", n)
	}
	if n := ct.count("HistorySession"); n != 1 {
		t.Errorf("%d looks into the history, want 1", n)
	}
}

func TestContinueChatThatIsNotPast(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rows := []string{
		sessionRow(`"harness":"Claude","status":{"Idle":{}}`),
		`{"Session":{"id":"` + otherAgent + `","harness":"Claude","cwd":"/p","status":{"Idle":{}},"disposition":{"Archived":{"at_ms":1}}}}`,
	}
	for _, tt := range []struct {
		name, body string
		agent      string
		code       protocol.ErrorCode
	}{
		{"open", sessionBody(hit(`,"cwd":"/w","session":"` + testAgent + `"`)), testAgent, ""},
		{"archived", sessionBody(hit(`,"cwd":"/w","archived":"` + otherAgent + `"`)), "", protocol.ErrorOutdated},
		{"restored a moment ago", sessionBody(hit(`,"cwd":"/w","archived":"` + testAgent + `"`)), testAgent, ""},
		{"folder that is gone", sessionBody(hit(`,"cwd":"/not/a/folder"`)), "", protocol.ErrorRejected},
		{"folder that is a file", sessionBody(hit(`,"cwd":` + quote(file))), "", protocol.ErrorRejected},
		{"folder that is no full path", sessionBody(hit(`,"cwd":"."`)), "", protocol.ErrorRejected},
		{"no folder", sessionBody(hit("")), "", protocol.ErrorRejected},
		{"session that Rekku does not show", sessionBody(hit(`,"cwd":"/","session":"01REKKVTEST000000000000009"`)), "", protocol.ErrorRejected},
		{"unknown", `{"Err":{"NotFound":{}}}`, "", protocol.ErrorUnknownChat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ct := connectedHistory(t, map[string]string{"HistorySession": tt.body}, rows...)
			got, err := ct.client.Act(context.Background(), protocol.ContinueChat{Action: testAction, Chat: testChat})
			if tt.code != "" {
				wantCode(t, err, tt.code)
			} else if err != nil || got.Agent != tt.agent {
				t.Errorf("ok = %+v, %v; want %s", got, err, tt.agent)
			}
			if n := ct.count(`"Act"`); n != 0 {
				t.Errorf("%d actions, want none", n)
			}
		})
	}
}

func TestContinueChatWithoutItsFolder(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"HistorySession": sessionBody(hit(`,"cwd":` + quote(t.TempDir())))})
	ct.write("result", `{"Rejected":{"reason":{"NotFound":{}}}}`)
	wantCode(t, ct.run(protocol.ContinueChat{Action: testAction, Chat: testChat}), protocol.ErrorRejected)
}

func TestRestoreChat(t *testing.T) {
	ct := connectedHistory(t, nil,
		`{"Session":{"id":"`+testAgent+`","harness":"Claude","cwd":"/p","status":{"Idle":{}},"disposition":{"Archived":{"at_ms":1}}}}`)
	if err := ct.run(protocol.RestoreChat{Action: testAction, Agent: testAgent}); err != nil {
		t.Error(err)
	}
	if n := ct.count(`"action":{"Restore":{"session":"` + testAgent + `"}}`); n != 1 {
		t.Errorf("%d actions, want 1", n)
	}
	wantCode(t, ct.run(protocol.RestoreChat{Action: testPrompt, Agent: otherAgent}), protocol.ErrorUnknownAgent)
}

func page(more string, rows ...string) string {
	return `{"PageAdded":{"rows":[` + strings.Join(rows, ",") + `]` + more + `}}`
}

func olderCursor(before int) string {
	return fmt.Sprintf(`,"older":{"epoch":1,"before":%d}`, before)
}

func TestOlderUntil(t *testing.T) {
	until := func(pos int64) *int64 { return &pos }
	v := newViewTest(t)
	add := func(more string, rows ...string) { v.view.timeline(parse(t, page(more, rows...))) }
	v.snapshot("50", reply(50, "Complete", "f"))
	v.drain()
	if !v.view.requestOlder(until(25)) {
		t.Fatal("no page asked")
	}
	add(olderCursor(40), reply(40, "Complete", "e"), reply(45, "Streaming", "e2"))
	if !v.view.loadMore() || v.view.loadMore() {
		t.Error("the view must ask for one more page")
	}
	// The phone does not have these rows yet.
	v.append("i45", 2, " and more")
	v.ops(upsert(reply(40, "Complete", "E")), `{"Remove":{"Item":{"id":"i40"}}}`, upsert(reply(50, "Complete", "F")))
	wantLines(t, "messages before the last page", v.drain(), []string{"chatUpdate"})
	wantLines(t, "chat before the last page", v.phone.chat(), []string{"reply complete: F"})

	add(olderCursor(30), reply(30, "Complete", "c"), reply(35, "Complete", "d"))
	if !v.view.loadMore() {
		t.Error("30 is not 25")
	}
	add(olderCursor(20), reply(20, "Complete", "a"), reply(25, "Complete", "b"))
	if v.view.loadMore() {
		t.Error("the page with 25 is the last one")
	}
	wantLines(t, "messages", v.drain(), []string{"chatOlder"})
	wantLines(t, "chat", v.phone.chat(), []string{
		"reply complete: a", "reply complete: b", "reply complete: c", "reply complete: d", "reply running: e2 and more", "reply complete: F",
	})
	if !v.phone.older {
		t.Error("the chat has older rows")
	}
}

func TestOlderUntilTheStart(t *testing.T) {
	v := newViewTest(t)
	v.snapshot("50", reply(50, "Complete", "b"))
	v.drain()
	pos := int64(1)
	v.view.requestOlder(&pos)
	v.view.timeline(parse(t, page("", reply(40, "Complete", "a"))))
	if v.view.loadMore() {
		t.Error("there are no more pages")
	}
	wantLines(t, "messages", v.drain(), []string{"chatOlder"})
}

func TestOlderUntilHasACap(t *testing.T) {
	for _, tt := range []struct {
		name  string
		text  string
		count int // the rows of a page
	}{
		{"rows", "a", 200},
		{"text", strings.Repeat("a", maxItemText), 10},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := newViewTest(t)
			pos := 1 << 20
			v.snapshot(fmt.Sprint(pos), reply(pos, "Complete", "newest"))
			v.drain()
			target := int64(1)
			v.view.requestOlder(&target)
			for loading := true; loading; loading = v.view.loadMore() {
				var rows []string
				for range tt.count {
					pos--
					rows = append(rows, reply(pos, "Complete", tt.text))
				}
				slices.Reverse(rows)
				v.view.timeline(parse(t, page(olderCursor(pos), rows...)))
			}
			wantLines(t, "messages", v.drain(), []string{"chatOlder"})
			got := v.phone.olders[0]
			if n := len(got.Items); n > maxOlderRows+tt.count || n*len(tt.text) > maxPageText+tt.count*len(tt.text) || !got.Older {
				t.Errorf("%d items, older %v", n, got.Older)
			}
			// The phone asks again, and the server goes on from there.
			if !v.view.requestOlder(&target) {
				t.Error("the next request loads no page")
			}
		})
	}
}

func TestSnapshotEndsOlderUntil(t *testing.T) {
	v := newViewTest(t)
	v.snapshot("50", reply(50, "Complete", "b"))
	v.drain()
	pos := int64(1)
	v.view.requestOlder(&pos)
	v.view.timeline(parse(t, page(olderCursor(40), reply(40, "Complete", "a"))))
	v.snapshot("50", reply(50, "Complete", "b"))
	if v.view.loadMore() {
		t.Error("the snapshot has another chat")
	}
	wantLines(t, "messages", v.drain(), []string{"chat", "chatOlder"})
}

func TestClientLoadsOlderUntil(t *testing.T) {
	ct := connectedHistory(t, nil)
	chat := ct.open()
	topic := func(msg string) string { return `{"Topic":{"id":4,"msg":` + msg + `}}` }
	ct.say(topic(`{"Snapshot":{"body":{"Timeline":{"rows":[` + reply(9, "Complete", "new") + `],"older":{"epoch":1,"before":9}}}}}`))
	receive(t, chat)
	until := int64(3)
	if err := chat.LoadOlder(&until); err != nil {
		t.Fatal(err)
	}
	for i, pos := range []int{6, 3} {
		ct.eventually("the command", func() bool { return ct.count(`{"LoadOlder":{"id":4}}`) == i+1 })
		ct.say(topic(page(olderCursor(pos), reply(pos, "Complete", "old"))))
	}
	if msg, ok := receive(t, chat).(protocol.ChatOlder); !ok || !msg.Older || len(msg.Items) != 2 {
		t.Errorf("message = %+v", msg)
	}
	if n := ct.count(`{"LoadOlder":{"id":4}}`); n != 2 {
		t.Errorf("%d pages asked, want 2", n)
	}
}

func TestSearchEndsWithItsPhone(t *testing.T) {
	ct := connectedHistory(t, map[string]string{"SearchHistory": "silent"})
	ctx, cancel := context.WithCancel(context.Background())
	run := ct.client.NewSearcher().Begin(ctx, protocol.Search{})
	cancel()
	_, err := run()
	var failure *Error
	if !errors.As(err, &failure) {
		t.Errorf("err = %v", err)
	}
}
