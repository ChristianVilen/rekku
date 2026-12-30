package chasm

// The JSON in this file is written by hand from Chasm's Rust types, for
// layouts that the fake agents do not make.

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The projects and worktrees of the order tests. The projects "a" and "b"
// have the names Apple and bread.
var orderRows = []string{
	`{"Project":{"id":"b","name":"bread"}}`,
	`{"Project":{"id":"a","name":"Apple"}}`,
	`{"Worktree":{"project":"a","path":"/a","branch":"main","main":true}}`,
	`{"Worktree":{"project":"a","path":"/wt/3","branch":"Core"}}`,
	`{"Worktree":{"project":"a","path":"/wt/1","branch":"skin"}}`,
	`{"Worktree":{"project":"a","path":"/wt/2","branch":"pips"}}`,
	`{"Worktree":{"project":"b","path":"/b","branch":"main","main":true}}`,
}

// chat returns the row of a session in a worktree, created at the given
// time. extra holds more fields, each with a comma before it.
func chat(id, project, path string, created int, extra string) string {
	return fmt.Sprintf(`{"Session":{"id":%q,"harness":"Claude","cwd":%q,"project":%q,"worktree":{"project":%q,"path":%q},"status":{"Idle":{}},"created_ms":%d%s}}`,
		id, path, project, project, path, created, extra)
}

func layout(project, path string, windows ...string) string {
	return fmt.Sprintf(`{"WorktreeLayout":{"worktree":{"project":%q,"path":%q},"rev":1,"windows":[%s]}}`, project, path, strings.Join(windows, ","))
}

func window(root string) string { return `{"id":"w","root":` + root + `}` }

func split(first, second string) string {
	return `{"Split":{"divider":"d","axis":"LeftRight","ratio":500,"first":` + first + `,"second":` + second + `}}`
}

func pane(agent string) string {
	return `{"Leaf":{"pane":"p","binding":{"Agent":{"session":"` + agent + `"}}}}`
}

const terminalPane = `{"Leaf":{"pane":"p","binding":{"Terminal":{"terminal":"t"}}}}`

type sidebar struct {
	projects string // a JSON array
	uiState  string
	rows     []string
}

func (s sidebar) snapshot() string {
	ui := ""
	if s.uiState != "" {
		ui = `"ui_state":` + strconv.Quote(s.uiState) + `,`
	}
	return `{"Snapshot":{"body":{"Workspace":{` + ui + `"sidebar_projects":` + cmp.Or(s.projects, "[]") +
		`,"rows":[` + strings.Join(s.rows, ",") + `]}}}}`
}

func arranged(project string, paths ...string) string {
	for i, p := range paths {
		paths[i] = strconv.Quote(p)
	}
	return `{"v":3,"focus":{"folded":["a"],"worktree_order":{"` + project + `":[` + strings.Join(paths, ",") + `]}}}`
}

func order(x *index) string {
	var ids []string
	for _, a := range x.agents() {
		ids = append(ids, a.Agent)
	}
	return strings.Join(ids, " ")
}

func TestOrder(t *testing.T) {
	// Where a test is about the order of the projects in the sidebar, its
	// agents have one time, so that activity does not move a project.
	inEach := []string{
		chat("b1", "b", "/b", 1, ""),
		chat("skin", "a", "/wt/1", 1, ""),
		chat("pips", "a", "/wt/2", 1, ""),
		chat("core", "a", "/wt/3", 1, ""),
		chat("main", "a", "/a", 1, ""),
	}
	three := []string{chat("c1", "a", "/a", 1, ""), chat("c2", "a", "/a", 2, ""), chat("c3", "a", "/a", 3, "")}
	started := func(id, path string, created int, by string) string {
		return chat(id, "a", path, created, `,"parent":"`+by+`"`)
	}
	tests := []struct {
		name     string
		sessions []string
		sidebar  *sidebar
		want     string
	}{
		{"no workspace yet", inEach, nil, "main core pips skin b1"},
		{"projects in the order of the Mac", inEach, &sidebar{projects: `["b","a"]`}, "b1 main core pips skin"},
		{"a project that is not listed goes last", inEach, &sidebar{projects: `["b"]`}, "b1 main core pips skin"},
		{
			"dragged worktrees follow the main checkout, and new ones follow them", inEach,
			&sidebar{uiState: arranged("a", "/wt/1", "/a", "/gone", "/wt/3")}, "main skin core pips b1",
		},
		{"unreadable ui_state", inEach, &sidebar{projects: `["b","a"]`, uiState: "not JSON"}, "b1 main core pips skin"},
		{"ui_state without an order", inEach, &sidebar{uiState: `{"focus":{"worktree_order":[1]}}`}, "main core pips skin b1"},
		{"agents by age without a layout", []string{three[2], three[0], three[1]}, nil, "c1 c2 c3"},
		{
			"tabs, then panes, then agents in no tab", append([]string{chat("c4", "a", "/a", 0, "")}, three...),
			&sidebar{rows: []string{layout("a", "/a", window(split(pane("c3"), split(terminalPane, pane("c1")))), window(pane("c2")))}},
			"c3 c1 c2 c4",
		},
		{
			"an unreadable pane leaves the others", three,
			&sidebar{rows: []string{`{"Invented":{}}`, `17`, layout("a", "/a", window(split(`{"Invented":{}}`, pane("c3"))), `{"id":"w"}`, window(pane("c2")))}},
			"c3 c2 c1",
		},
		{
			"status and snooze move nothing", []string{
				chat("c1", "a", "/a", 1, ""),
				chat("c2", "a", "/a", 2, `,"disposition":{"Snoozed":{"since_ms":1}}`),
				chat("c3", "a", "/a", 3, `,"last_activity_ms":99,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":9}`),
			}, nil, "c1 c2 c3",
		},
		{
			"agents of removed worktrees stay together after the others", []string{
				chat("r1", "a", "/gone/y", 1, ""), chat("r2", "a", "/gone/x", 2, ""), chat("r3", "a", "/gone/y", 3, ""),
				chat("skin", "a", "/wt/1", 4, ""),
			}, nil, "skin r2 r1 r3",
		},
		{
			"agents outside the projects go last", []string{
				`{"Session":{"id":"o1","harness":"Claude","cwd":"/x/aaa","status":{"Idle":{}},"created_ms":1}}`,
				`{"Session":{"id":"o2","harness":"Claude","cwd":"/x/Aab","status":{"Idle":{}},"created_ms":1}}`,
				`{"Session":{"id":"o3","harness":"Claude","cwd":"/x/aaa","status":{"Idle":{}},"created_ms":1}}`,
				chat("b1", "b", "/b", 1, ""),
			}, nil, "b1 o1 o3 o2",
		},
		{
			"the worktree of a worker follows the worktree of its lead", []string{
				chat("pips", "a", "/wt/2", 1, ""), started("skin", "/wt/1", 2, "core"), chat("core", "a", "/wt/3", 3, ""),
				chat("main", "a", "/a", 4, ""),
			}, nil, "main core skin pips",
		},
		{
			"an agent of the main checkout leads no worker", []string{
				chat("pips", "a", "/wt/2", 1, ""), started("skin", "/wt/1", 2, "main"), chat("main", "a", "/a", 4, ""),
			}, nil, "main pips skin",
		},
		{
			"a worker of a worker keeps its place", []string{
				started("pips", "/wt/2", 1, "skin"), started("skin", "/wt/1", 2, "core"), chat("core", "a", "/wt/3", 3, ""),
				chat("main", "a", "/a", 4, ""),
			}, nil, "main core skin pips",
		},
		{
			"a lead in another project leads no worker", []string{
				chat("fix", "b", "/wt/4", 1, ""), started("skin", "/wt/1", 1, "fix"), chat("pips", "a", "/wt/2", 1, ""),
				`{"Worktree":{"project":"b","path":"/wt/4","branch":"fix"}}`,
			}, nil, "pips skin fix",
		},
		{
			"a worker beside a terminal tab keeps its place", []string{
				chat("pips", "a", "/wt/2", 1, ""), started("skin", "/wt/1", 2, "core"), chat("core", "a", "/wt/3", 3, ""),
			}, &sidebar{rows: []string{layout("a", "/wt/1", window(pane("skin")), window(terminalPane))}}, "core pips skin",
		},
		{
			"side chats and automation runs do not affect worker placement", []string{
				chat("pips", "a", "/wt/2", 1, ""),
				started("skin", "/wt/1", 2, "core"),
				chat("side", "a", "/wt/1", 2, `,"role":{"SideChat":{"of":"skin"}}`),
				chat("auto", "a", "/wt/1", 2, `,"role":{"AutomationRun":{}}`),
				chat("core", "a", "/wt/3", 3, `,"role":{"Ordinary":{}}`),
			}, nil, "core skin pips",
		},
		{
			"a worker sharing a worktree with an unsupported-harness session keeps its place", []string{
				chat("pips", "a", "/wt/2", 1, ""),
				started("skin", "/wt/1", 2, "core"),
				strings.Replace(chat("codex", "a", "/wt/1", 1, ""), "Claude", "Codex", 1),
				chat("core", "a", "/wt/3", 3, ""),
			}, nil, "core pips skin",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := indexOf(t, append(append([]string{}, orderRows...), tt.sessions...)...)
			if tt.sidebar != nil {
				x.workspace.apply(parse(t, tt.sidebar.snapshot()))
			}
			if got := order(x); got != tt.want {
				t.Errorf("order = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestCardsSessionRoles(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  int
	}{
		{"omitted role", "", 1},
		{"ordinary role", `,"role":{"Ordinary":{}}`, 1},
		{"side chat", `,"role":{"SideChat":{"of":"c0"}}`, 0},
		{"automation run", `,"role":{"AutomationRun":{}}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := indexOf(t, append(append([]string{}, orderRows...), chat("c1", "a", "/a", 1, tt.extra))...)
			if got := len(x.cards()); got != tt.want {
				t.Errorf("cards = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestProjectsWithOneNameStayApart(t *testing.T) {
	x := indexOf(t,
		`{"Project":{"id":"1","name":"app"}}`, `{"Project":{"id":"2","name":"App"}}`,
		chat("p1", "1", "/one", 1, ""), chat("q1", "2", "/two", 1, ""), chat("p2", "1", "/one", 1, ""), chat("q2", "2", "/two", 1, ""))
	if got := order(x); got != "p1 p2 q1 q2" {
		t.Errorf("order = %s", got)
	}
}

func TestProjectsByActivity(t *testing.T) {
	const (
		waiting  = `,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":9}`
		finished = `,"effective_attention":{"rank":"FinishedUnread","reason":{"TurnCompleted":{}},"cause_ms":9}`
		snoozed  = `,"disposition":{"Snoozed":{"since_ms":1}}`
	)
	working := func(row string) string { return strings.Replace(row, `{"Idle":{}}`, `{"Working":{}}`, 1) }
	lastActive := func(minutes int) string {
		return fmt.Sprintf(`,"last_activity_ms":%d`, time.Now().Add(-time.Duration(minutes)*time.Minute).UnixMilli())
	}
	quiet := chat("a1", "a", "/a", 5, "")
	tests := []struct {
		name     string
		sessions []string
		sidebar  *sidebar
		want     string
	}{
		{"a working agent raises its project", []string{quiet, working(chat("b1", "b", "/b", 1, ""))}, nil, "b1 a1"},
		{"a waiting agent raises its project", []string{quiet, chat("b1", "b", "/b", 1, waiting)}, nil, "b1 a1"},
		{"a finished agent raises its project", []string{quiet, chat("b1", "b", "/b", 1, finished)}, nil, "b1 a1"},
		{
			"active projects keep the sidebar order",
			[]string{working(chat("a1", "a", "/a", 1, "")), working(chat("b1", "b", "/b", 2, `,"last_activity_ms":99`))}, nil, "a1 b1",
		},
		{
			"a project keeps its place for 30 minutes after its last activity",
			[]string{chat("a1", "a", "/a", 1, lastActive(29)), working(chat("b1", "b", "/b", 1, lastActive(0)))}, nil, "a1 b1",
		},
		{
			"projects of the last 30 minutes keep the sidebar order",
			[]string{chat("a1", "a", "/a", 1, lastActive(29)), chat("b1", "b", "/b", 1, lastActive(1))}, nil, "a1 b1",
		},
		{
			"a project moves down after 30 minutes without activity",
			[]string{chat("a1", "a", "/a", 1, lastActive(31)), working(chat("b1", "b", "/b", 1, lastActive(0)))}, nil, "b1 a1",
		},
		{
			"quiet projects by latest activity",
			[]string{chat("a1", "a", "/a", 1, `,"last_activity_ms":10`), chat("b1", "b", "/b", 1, `,"last_activity_ms":20`)}, nil, "b1 a1",
		},
		{
			"the creation of an agent is activity",
			[]string{chat("a1", "a", "/a", 1, `,"last_activity_ms":10`), chat("b1", "b", "/b", 20, "")}, nil, "b1 a1",
		},
		{
			"a snoozed agent does not raise its project",
			[]string{quiet, chat("b1", "b", "/b", 1, ""), working(chat("b2", "b", "/b", 9, snoozed))}, nil, "a1 b1 b2",
		},
		{"an ordinary role raises its project", []string{quiet, working(chat("b1", "b", "/b", 1, `,"role":{"Ordinary":{}}`))}, nil, "b1 a1"},
		{
			"an agent that the phone does not show raises no project", []string{
				quiet, chat("b1", "b", "/b", 1, ""),
				working(strings.Replace(chat("b2", "b", "/b", 9, ""), "Claude", "Codex", 1)),
				working(chat("b3", "b", "/b", 9, `,"role":{"SideChat":{"of":"b1"}}`)),
				working(chat("b4", "b", "/b", 9, `,"role":{"AutomationRun":{}}`)),
				working(chat("b5", "b", "/b", 9, `,"disposition":{"Archived":{}}`)),
			}, nil, "a1 b1",
		},
		{
			"equal projects keep the sidebar order", []string{quiet, chat("b1", "b", "/b", 5, "")},
			&sidebar{projects: `["b","a"]`}, "b1 a1",
		},
		{
			"a project that Chasm does not know moves too", []string{
				quiet, working(`{"Session":{"id":"o1","harness":"Claude","cwd":"/x/out","status":{"Idle":{}},"created_ms":1}}`),
			}, nil, "o1 a1",
		},
		{
			"only whole projects move", []string{
				chat("b1", "b", "/b", 50, ""), chat("c1", "a", "/a", 1, ""), working(chat("c2", "a", "/a", 2, "")),
				chat("skin", "a", "/wt/1", 99, ""), chat("core", "a", "/wt/3", 3, waiting),
			}, &sidebar{projects: `["b","a"]`}, "c1 c2 core skin b1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := indexOf(t, append(append([]string{}, orderRows...), tt.sessions...)...)
			if tt.sidebar != nil {
				x.workspace.apply(parse(t, tt.sidebar.snapshot()))
			}
			if got := order(x); got != tt.want {
				t.Errorf("order = %s, want %s", got, tt.want)
			}
		})
	}
}

// The phone picks the project of a new agent from this list.
func TestActivityLeavesTheProjectList(t *testing.T) {
	x := indexOf(t, append([]string{chat("a1", "a", "/a", 1, ""), chat("b1", "b", "/b", 1, `,"effective_attention":{"rank":"NeedsYou","reason":{"Question":{}},"cause_ms":9}`)}, orderRows...)...)
	if got := order(x); got != "b1 a1" {
		t.Errorf("order = %s", got)
	}
	var names []string
	for _, p := range x.listProjects() {
		names = append(names, p.Name)
	}
	if want := []string{"Apple", "bread"}; !slices.Equal(names, want) {
		t.Errorf("projects = %v, want %v", names, want)
	}
}

// The tab of an agent decides its place in Chasm's sidebar, also when its
// directory is somewhere else.
func TestTabDecidesWorktree(t *testing.T) {
	x := indexOf(t, append([]string{chat("c1", "b", "/b", 1, "")}, orderRows...)...)
	x.workspace.apply(parse(t, sidebar{rows: []string{layout("a", "/wt/1", window(pane("c1")))}}.snapshot()))
	if a := x.agents()[0]; a.Project != "Apple" || a.ProjectID != "a" || a.Worktree != "1" || a.Branch != "skin" {
		t.Errorf("agent = %+v", a)
	}
}

func TestFormerCheckoutGivesProject(t *testing.T) {
	x := indexOf(t,
		`{"Project":{"id":"a","name":"Apple","former":[{"path":"/gone/fix","branch":"fix","sessions":["c1"]}]}}`,
		`{"Session":{"id":"c1","harness":"Claude","cwd":"/gone/fix/sub","status":{"Idle":{}}}}`)
	if a := x.agents()[0]; a.Project != "Apple" || a.ProjectID != "a" || a.Worktree != "fix" {
		t.Errorf("agent = %+v", a)
	}
}

func TestWorkspaceDeltas(t *testing.T) {
	x := indexOf(t, append([]string{chat("c1", "a", "/a", 1, ""), chat("c2", "a", "/a", 2, "")}, orderRows...)...)
	ws := x.workspace
	if ws.apply(parse(t, `{"Snapshot":{"body":{"Building":{}}}}`)) {
		t.Error("a snapshot without content is a change")
	}
	ws.apply(parse(t, sidebar{}.snapshot()))
	delta := func(op string) bool { return ws.apply(parse(t, `{"Delta":{"ops":[`+op+`]}}`)) }

	if !delta(`{"Upsert":`+layout("a", "/a", window(pane("c2")), window(pane("c1")))+`}`) || order(x) != "c2 c1" {
		t.Errorf("order after the upsert = %s", order(x))
	}
	if delta(`{"Upsert":{"WorkspaceSelection":{"rev":2}}}`) {
		t.Error("a new selection on the Mac is a change")
	}
	if !delta(`{"Remove":{"WorktreeLayout":{"worktree":{"project":"a","path":"/a"}}}}`) || order(x) != "c1 c2" {
		t.Errorf("order after the removal = %s", order(x))
	}
}

func TestRecordedSidebar(t *testing.T) {
	e := play(t, "sidebar")
	if len(e.subagents) != 1 || e.subagents[0].Title != "Survey the callers" || e.subagents[0].Since == nil {
		t.Errorf("subagents = %+v", e.subagents)
	}
	ws := e.client.index.workspace
	if len(ws.projects) == 0 {
		t.Error("the sidebar lists no project")
	}
	for _, name := range []string{"skin", "pips"} {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(ws.layouts)), func(k worktreeKey) bool { return baseName(k.Path) == name }) {
			t.Errorf("the worktree %s has no layout", name)
		}
	}
	// The main checkout also has the agents of the other examples.
	var worktrees []string
	for _, a := range e.client.agents {
		worktrees = append(worktrees, fmt.Sprintf("%s main=%t +%d", a.Worktree, a.Main, a.Added))
	}
	wantLines(t, "worktrees", slices.Compact(worktrees), []string{"proj main=true +0", "skin main=false +0", "pips main=false +3"})
}

func TestWorkspaceLogsNoContent(t *testing.T) {
	out := captureLog(t)
	newIndex(newOnceLog()).workspace.apply(parse(t,
		`{"Snapshot":{"body":{"Workspace":{"ui_state":"private {","display":"private","config":{"path":"private"},"sidebar_projects":["private"],"rows":[]}}}}`))
	if out.Len() == 0 || strings.Contains(out.String(), "private") {
		t.Errorf("log = %q", out.String())
	}
}
