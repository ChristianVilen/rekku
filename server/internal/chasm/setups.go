package chasm

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"rekku/internal/protocol"
)

const (
	maxStep          = 200
	maxSetupMessage  = 1000
	maxSetupOutput   = 4 << 10
	setupInterrupted = "Chasm stopped while the setup ran."
)

// worktreeOp is one operation of Chasm on a worktree. The setup of a new
// worktree is an operation of the kind Create. Its ID is the ID of the action
// that started it, and Attempt is the ID of the action that started its
// current or last run.
//
// Chasm sends a row up to ten times in a second. So the type leaves out the
// numbers that change so often, and the row of a running operation has no log.
type worktreeOp struct {
	ID          string   `json:"id"`
	Kind        variant  `json:"kind"`
	Project     string   `json:"project"`
	Path        string   `json:"path"`
	Branch      string   `json:"branch"`
	Steps       []string `json:"steps"`
	Step        int      `json:"step"`
	State       variant  `json:"state"`
	Attempt     string   `json:"attempt"`
	Session     string   `json:"session"`
	CanContinue bool     `json:"can_continue"`
	Log         []string `json:"log"`
	StartedMs   int64    `json:"started_ms"`
	// Placed means that the worktree is listed, but has no files yet.
	Placed bool `json:"placed"`
	// Moves is set when the operation brings an agent to the worktree.
	Moves *struct {
		Moved bool `json:"moved"`
	} `json:"moves"`
}

func (o worktreeOp) creates() bool { return o.Kind.name == "Create" }

func (o worktreeOp) stopped() bool {
	return o.State.name == "Failed" || o.State.name == "Interrupted"
}

// opStarted reports whether Chasm shows an operation that the action started
// or ran again.
func (x *index) opStarted(action string) bool {
	if _, ok := x.ops[action]; ok {
		return true
	}
	for _, o := range x.ops {
		if o.Attempt == action {
			return true
		}
	}
	return false
}

// noteStarts remembers the agents of the setups that the phone started.
func (x *index) noteStarts() {
	for _, o := range x.ops {
		if o.creates() {
			x.noteStart(o.ID, o.Session)
		}
	}
}

// noteStart remembers that the action made the agent, if the action is a
// newAgent message of the phone.
func (x *index) noteStart(action, agent string) {
	if _, ok := x.phoneActions.get(action); ok && agent != "" {
		x.startedBy.put(agent, action)
	}
}

// setups returns the setups for the phone, the oldest first.
func (x *index) setups() []protocol.Setup {
	list := []protocol.Setup{}
	// An ID is a ULID, so its order is the order in time. The start of the
	// last attempt changes with each retry.
	for _, id := range slices.Sorted(maps.Keys(x.ops)) {
		o := x.ops[id]
		agent, made := x.sessions[o.Session]
		if !o.creates() || made && !agent.shown() {
			continue
		}
		s := protocol.Setup{
			Setup:   o.ID,
			Attempt: o.Attempt,
			Project: x.projects[o.Project].displayName(),
			Branch:  o.Branch,
			Agent:   agent.ID,
			State:   protocol.SetupRunning,
			Since:   optionalSeconds(o.StartedMs),
		}
		if o.Step >= 0 && o.Step < len(o.Steps) {
			s.Step = cutRunes(o.Steps[o.Step], maxStep)
		}
		switch {
		case o.State.name == "Stopping":
			s.State = protocol.SetupStopping
		case o.stopped():
			s.State = protocol.SetupStopped
			s.CanSkip = o.CanContinue
			s.Message, s.Output = o.failure()
		}
		list = append(list, s)
	}
	return list
}

// failureMessage says why a stopped operation stopped, without formatting its log.
func (o worktreeOp) failureMessage() string {
	if o.State.name != "Failed" {
		return cutRunes(setupInterrupted, maxSetupMessage)
	}
	var body struct {
		Failure worktreeFailure `json:"failure"`
	}
	_ = decode(o.State.body, &body)
	return cutRunes(body.Failure.text(), maxSetupMessage)
}

// failure says why a stopped operation stopped, and what its step wrote.
func (o worktreeOp) failure() (message, output string) {
	var body struct {
		Failure worktreeFailure `json:"failure"`
	}
	_ = decode(o.State.body, &body)
	message = setupInterrupted
	if o.State.name == "Failed" {
		message = body.Failure.text()
	}
	output = cmp.Or(body.Failure.Output, strings.Join(o.Log, "\n"))
	return cutRunes(message, maxSetupMessage), lastLines(output, maxSetupOutput)
}

type worktreeFailure struct {
	Stage    string `json:"stage"`
	Message  string `json:"message"`
	ExitCode *int   `json:"exit_code"`
	Output   string `json:"output"`
}

// text says in a sentence what failed.
func (f worktreeFailure) text() string {
	switch {
	case f.Stage == "Stopped":
		return "The setup was stopped."
	case f.Stage == "Timeout":
		return "The step took too long, so Chasm stopped it."
	case f.Stage == "Interrupted":
		return setupInterrupted
	case f.Stage == "Hook" && f.ExitCode != nil:
		return fmt.Sprintf("The command failed with the exit code %d.", *f.ExitCode)
	}
	return cmp.Or(sentence(f.Message), "The setup stopped.")
}

// sentence gives a message of Chasm a capital letter and a full stop.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(first)) + s[size:]
	if last, _ := utf8.DecodeLastRuneInString(s); !strings.ContainsRune(".!?…", last) {
		s += "."
	}
	return s
}

// lastLines returns the last lines of s, at most limit bytes. It cuts inside a
// line only if the last line alone is longer.
func lastLines(s string, limit int) string {
	s = strings.TrimRight(s, "\n")
	from := len(s) - limit
	if from <= 0 {
		return s
	}
	tail := s[from:]
	if s[from-1] == '\n' {
		return tail
	}
	if _, lines, ok := strings.Cut(tail, "\n"); ok {
		return lines
	}
	for !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return tail
}

// cutRunes returns the first limit code points of s.
func cutRunes(s string, limit int) string {
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit])
	}
	return s
}

// listProjects returns the projects of Chasm's sidebar, in its order, and then
// the other projects that have an agent in the agent list.
func (x *index) listProjects() []protocol.Project {
	ids := slices.Clone(x.workspace.projects)
	for _, c := range x.cards() {
		if slices.ContainsFunc(c.agents, session.shown) {
			ids = append(ids, c.key.Project)
		}
	}
	list := []protocol.Project{}
	seen := map[string]bool{}
	for _, id := range ids {
		p, ok := x.projects[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		list = append(list, protocol.Project{
			Project:   p.ID,
			Name:      p.displayName(),
			Profile:   x.profileOf(p.Profile),
			Kind:      harnessKinds[p.LastHarness],
			Worktrees: p.isRepository(),
		})
	}
	return list
}
