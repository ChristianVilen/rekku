package chasm

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"rekku/internal/protocol"
)

// workspace holds the part of Chasm's Workspace topic that gives the order of
// its sidebar. The topic also has the owner's settings, which must not get
// into a log.
type workspace struct {
	log *onceLog
	// projects are the IDs of the projects that the sidebar lists.
	projects []string
	// worktrees are the paths of the worktrees that the owner arranged, by
	// project ID.
	worktrees map[string][]string
	layouts   map[worktreeKey][]tab
}

// tab is one tab of a worktree.
type tab struct {
	// agents are the IDs of its agents, in the order of the panes.
	agents   []string
	terminal bool // It has a terminal pane.
}

func newWorkspace(log *onceLog) *workspace {
	return &workspace{log: log, layouts: map[worktreeKey][]tab{}}
}

// apply takes a message of the Workspace topic, and reports whether it can
// have changed the order.
func (w *workspace) apply(msg variant) bool {
	var m topicMsg
	if err := decode(msg.body, &m); err != nil {
		w.log.skip("workspace message", msg.name)
		return false
	}
	switch msg.name {
	case "Snapshot":
		if m.Body.name != "Workspace" {
			return false
		}
		var body struct {
			UIState  string    `json:"ui_state"`
			Projects []string  `json:"sidebar_projects"`
			Rows     []variant `json:"rows"`
		}
		if err := decode(m.Body.body, &body); err != nil {
			w.log.skip("workspace message", "content")
			return false
		}
		w.projects = body.Projects
		w.worktrees = w.arrangedWorktrees(body.UIState)
		w.layouts = map[worktreeKey][]tab{}
		for _, row := range body.Rows {
			w.upsert(row)
		}
		return true
	case "Delta":
		return m.applyOps(w.log, "workspace op", w.upsert, w.remove)
	}
	return false
}

// arrangedWorktrees reads the order of the worktrees from the JSON that the
// Chasm app stores.
func (w *workspace) arrangedWorktrees(uiState string) map[string][]string {
	var state struct {
		Focus struct {
			WorktreeOrder map[string][]string `json:"worktree_order"`
		} `json:"focus"`
	}
	if err := decode(json.RawMessage(uiState), &state); err != nil {
		w.log.skip("workspace message", "ui_state")
		return nil
	}
	return state.Focus.WorktreeOrder
}

func (w *workspace) upsert(row variant) bool {
	switch row.name {
	case "WorktreeLayout":
		var layout struct {
			Worktree worktreeKey `json:"worktree"`
			Windows  []struct {
				Root variant `json:"root"`
			} `json:"windows"`
		}
		if decode(row.body, &layout) != nil || layout.Worktree.Path == "" {
			w.log.skip("workspace row", row.name)
			return false
		}
		var tabs []tab
		for _, window := range layout.Windows {
			var t tab
			w.addPanes(&t, window.Root)
			if t.terminal || len(t.agents) > 0 {
				tabs = append(tabs, t)
			}
		}
		w.layouts[layout.Worktree] = tabs
		return true
	case "WorkspaceSelection":
		return false
	}
	w.log.skip("workspace row", row.name)
	return false
}

func (w *workspace) addPanes(t *tab, node variant) {
	switch node.name {
	case "Split":
		var split struct {
			First  variant `json:"first"`
			Second variant `json:"second"`
		}
		_ = decode(node.body, &split)
		w.addPanes(t, split.First)
		w.addPanes(t, split.Second)
		return
	case "Leaf":
		var leaf struct {
			Binding variant `json:"binding"`
		}
		_ = decode(node.body, &leaf)
		switch leaf.Binding.name {
		case "Agent":
			var agent target
			_ = decode(leaf.Binding.body, &agent)
			if agent.Session != "" {
				t.agents = append(t.agents, agent.Session)
				return
			}
		case "Terminal":
			t.terminal = true
			return
		}
	}
	w.log.skip("workspace row", "pane")
}

func (w *workspace) remove(key variant) bool {
	if key.name != "WorktreeLayout" {
		return false
	}
	var id struct {
		Worktree worktreeKey `json:"worktree"`
	}
	if decode(key.body, &id) != nil {
		w.log.skip("workspace key", key.name)
		return false
	}
	delete(w.layouts, id.Worktree)
	return true
}

// seat is the tab of an agent.
type seat struct {
	worktree worktreeKey
	pos      int // The place among all agents of the worktree's tabs.
}

func (w *workspace) seats() map[string]seat {
	seats := map[string]seat{}
	// Chasm shows an agent in one tab only. The fixed order of the worktrees
	// keeps the list steady if its data ever says otherwise.
	keys := slices.SortedFunc(maps.Keys(w.layouts), func(a, b worktreeKey) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Path, b.Path))
	})
	for _, key := range keys {
		pos := 0
		for _, t := range w.layouts[key] {
			for _, agent := range t.agents {
				if _, ok := seats[agent]; !ok {
					seats[agent] = seat{key, pos}
				}
				pos++
			}
		}
	}
	return seats
}

// card is a worktree in the sidebar, with its agents. The worktree may be
// gone, or be only the directory of an agent.
type card struct {
	key worktreeKey
	// project is the ID of the project, or the name that stands for it if
	// Chasm has no such project.
	project string
	known   bool // Chasm has the project.
	name    string
	listed  bool // Chasm lists the worktree.
	agents  []session
}

func (x *index) cardFor(s session, seats map[string]seat, former map[string]worktreeKey) card {
	c := card{key: worktreeKey{s.Project, s.Cwd}}
	if at, ok := seats[s.ID]; ok && x.projects[at.worktree.Project].ID != "" {
		c.key = at.worktree
	} else if s.Worktree != nil {
		c.key = *s.Worktree
	} else if key, ok := former[s.ID]; ok {
		c.key = key
	}
	_, c.listed = x.worktrees[c.key]
	if p, ok := x.projects[c.key.Project]; ok {
		c.project, c.known, c.name = p.ID, true, p.displayName()
	}
	if c.name == "" {
		c.name = baseName(s.Cwd)
	}
	if !c.known {
		c.project = c.name
	}
	return c
}

// agentOf builds a protocol.Agent for any session (including automation run
// chats that do not appear in ordinary cards()).
func (x *index) agentOf(s session, seats map[string]seat, former map[string]worktreeKey) protocol.Agent {
	c := x.cardFor(s, seats, former)
	return x.agent(s, &c)
}

// cards returns the worktrees with ordinary agents, in the order of Chasm's
// sidebar (crates/chasm-app/src/sidebar/focus.rs in Chasm's source, sorted
// manually). Two cases differ: Chasm puts the quiet worktrees of a project
// last, and it sorts the projects that the owner did not list by when their
// work began, not by name.
func (x *index) cards() []*card {
	seats := x.workspace.seats()
	former := x.formerWorktrees()
	type cardKey struct {
		known bool
		// name keeps apart the agents without a project.
		name string
		worktreeKey
	}
	byKey := map[cardKey]*card{}
	for _, s := range x.sessions {
		// Keep unsupported-harness sessions here so withWorkers matches Chasm's
		// sidebar; agents(), byActivity(), and listProjects() filter by shown().
		if s.SideChatOf != nil || (s.Role.name != "" && s.Role.name != "Ordinary") || s.Disposition.name == "Archived" {
			continue
		}
		c := x.cardFor(s, seats, former)
		key := cardKey{known: c.known, worktreeKey: c.key}
		if !c.known {
			key.name = c.name
		}
		if byKey[key] == nil {
			byKey[key] = &c
		}
		byKey[key].agents = append(byKey[key].agents, s)
	}

	cards := slices.SortedFunc(maps.Values(byKey), x.compareCards)
	for _, c := range cards {
		slices.SortFunc(c.agents, func(a, b session) int {
			return cmp.Or(
				cmp.Compare(tabPos(seats, a), tabPos(seats, b)),
				cmp.Compare(a.CreatedMs, b.CreatedMs),
				cmp.Compare(a.ID, b.ID),
			)
		})
	}
	return x.withWorkers(cards)
}

// formerWorktrees gives the worktree of each session whose worktree is gone.
func (x *index) formerWorktrees() map[string]worktreeKey {
	former := map[string]worktreeKey{}
	for _, p := range x.projects {
		for _, f := range p.Former {
			for _, id := range f.Sessions {
				former[id] = worktreeKey{p.ID, f.Path}
			}
		}
	}
	return former
}

func tabPos(seats map[string]seat, s session) int {
	if at, ok := seats[s.ID]; ok {
		return at.pos
	}
	return math.MaxInt
}

func (x *index) compareCards(a, b *card) int {
	if c := cmp.Or(
		falseFirst(!a.known, !b.known),
		cmp.Compare(position(x.workspace.projects, a.project), position(x.workspace.projects, b.project)),
		cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)),
		cmp.Compare(a.project, b.project),
		falseFirst(!a.listed, !b.listed),
	); c != 0 {
		return c
	}
	if !a.listed {
		return cmp.Or(cmp.Compare(a.key.Path, b.key.Path), cmp.Compare(a.key.Project, b.key.Project))
	}
	wa, wb := x.worktrees[a.key], x.worktrees[b.key]
	arranged := x.workspace.worktrees[a.key.Project]
	return cmp.Or(
		falseFirst(!wa.Main, !wb.Main),
		cmp.Compare(position(arranged, a.key.Path), position(arranged, b.key.Path)),
		cmp.Compare(wa.label(), wb.label()),
		cmp.Compare(a.key.Path, b.key.Path),
	)
}

// quietAfter is how long after its last activity a project moves down the list,
// so that projects do not change places each time an agent stops and starts.
const quietAfter = 30 * time.Minute

// byActivity moves the active projects first, in the order that they have, and
// then the others, latest activity first. A project is active while one of its
// agents is, and for quietAfter after that. The cards of a project stay
// together and keep their order. A snoozed agent does not count.
func byActivity(cards []*card, now time.Time) []*card {
	type projectKey struct {
		known   bool
		project string
	}
	type rank struct {
		active   bool
		latestMs int64
	}
	keyOf := func(c *card) projectKey { return projectKey{c.known, c.project} }
	quietMs := now.Add(-quietAfter).UnixMilli()
	ranks := map[projectKey]rank{}
	for _, c := range cards {
		r := ranks[keyOf(c)]
		for _, s := range c.agents {
			if snoozed, _, _ := s.snooze(); snoozed || !s.shown() {
				continue
			}
			status, _, _ := s.status()
			// A new agent has no activity yet.
			r.latestMs = max(r.latestMs, s.LastActivityMs, s.CreatedMs)
			r.active = r.active || status != protocol.AgentIdle || r.latestMs > quietMs
		}
		ranks[keyOf(c)] = r
	}
	slices.SortStableFunc(cards, func(a, b *card) int {
		ra, rb := ranks[keyOf(a)], ranks[keyOf(b)]
		if ra.active && rb.active {
			return 0
		}
		return cmp.Or(falseFirst(!ra.active, !rb.active), cmp.Compare(rb.latestMs, ra.latestMs))
	})
	return cards
}

// position returns the index of v in list. What is not in the list goes
// last.
func position(list []string, v string) int {
	if i := slices.Index(list, v); i >= 0 {
		return i
	}
	return math.MaxInt
}

func falseFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// label is the name of the worktree in the sidebar, for sorting.
func (w worktree) label() string {
	return strings.ToLower(cmp.Or(w.Branch, baseName(w.Path)))
}

// withWorkers moves each worker's worktree to directly after the worktree of
// its lead. Chasm shows a worker under the line of the agent that started
// it, when both are in linked worktrees of one project and the worker's
// worktree has no other line. A worker of a worker keeps its place.
func (x *index) withWorkers(cards []*card) []*card {
	linked := func(c *card) bool { return c.listed && !x.worktrees[c.key].Main }
	leads := map[string]*card{}
	for _, c := range cards {
		if linked(c) {
			for _, s := range c.awake() {
				leads[s.ID] = c
			}
		}
	}
	// leadOf returns the ID and the worktree of the agent that leads the
	// only line of c.
	leadOf := func(c *card) (string, *card) {
		awake := c.awake()
		if !linked(c) || len(awake) != 1 || awake[0].Parent == "" || slices.ContainsFunc(x.workspace.layouts[c.key], tab.onlyTerminals) {
			return "", nil
		}
		lead := leads[awake[0].Parent]
		if lead == nil || lead == c || lead.key.Project != c.key.Project {
			return "", nil
		}
		return awake[0].Parent, lead
	}
	workers := map[string][]*card{}
	var kept []*card
	for _, c := range cards {
		id, lead := leadOf(c)
		if lead != nil {
			if _, above := leadOf(lead); above == nil {
				workers[id] = append(workers[id], c)
				continue
			}
		}
		kept = append(kept, c)
	}
	ordered := make([]*card, 0, len(cards))
	for _, c := range kept {
		ordered = append(ordered, c)
		for _, s := range c.awake() {
			ordered = append(ordered, workers[s.ID]...)
		}
	}
	return ordered
}

// awake returns the agents that have a line in the worktree. Chasm shows the
// snoozed ones in a group of their own.
func (c *card) awake() []session {
	var awake []session
	for _, s := range c.agents {
		if s.Disposition.name == "" {
			awake = append(awake, s)
		}
	}
	return awake
}

func (t tab) onlyTerminals() bool { return len(t.agents) == 0 }
