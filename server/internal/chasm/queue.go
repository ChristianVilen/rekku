package chasm

import (
	"cmp"
	"slices"
	"strings"
)

// queueGate is what the index says about why the queue of an agent waits.
type queueGate struct {
	// starting means that Chasm starts the agent now.
	starting bool
	// note and stuck are for a worktree operation that holds the queue. The
	// note is empty without one.
	note  string
	stuck bool
}

func (x *index) queueGate(agent string) queueGate {
	g := queueGate{starting: x.sessions[agent].starting()}
	var holds worktreeOp
	for _, o := range x.ops {
		if o.Session == agent && o.ID > holds.ID {
			holds = o
		}
	}
	if holds.ID != "" {
		g.note, g.stuck = holds.queueNote()
	}
	return g
}

// queueNote says why the prompts of the operation's agent wait, and whether
// they wait until the owner acts. The texts are those of Chasm's own app
// (queue_waits in dock.rs).
func (o worktreeOp) queueNote() (note string, stuck bool) {
	toMove := o.Moves != nil && !o.Moves.Moved
	onlyMoves := o.Kind.name == "Move"
	switch o.State.name {
	case "Waiting":
		return "runs in " + cmp.Or(o.Branch, baseName(o.Path), "the worktree") + " after this turn", false
	case "Failed":
		switch {
		case toMove && onlyMoves:
			return "held: the session didn't move", true
		case toMove:
			return "held: the worktree wasn't created", true
		case o.Placed:
			return "held: the branch didn't open", true
		}
		return "held: setup failed", true
	case "Interrupted":
		if toMove {
			return "held: the move was interrupted", true
		}
		return "held: setup interrupted", true
	}
	if toMove && onlyMoves {
		return "sends once the session has moved", false
	}
	return "sends when the branch is ready", false
}

// queueNote says why the prompts in the queue wait, and whether they wait until
// the owner acts. It is empty when they do not wait for anything.
func (l *live) queueNote(harness string, gate queueGate) (note string, stuck bool) {
	if len(l.Queued) == 0 {
		return "", false
	}
	if gate.note != "" {
		return gate.note, gate.stuck
	}
	blocked := cutRunes(strings.TrimSpace(l.ResumeBlocked), maxSetupMessage)
	switch {
	case l.Edit != nil && l.Edit.Holds && l.Edit.Prompt == l.Queued[0].Action:
		return "waits for your edit", false
	case blocked != "":
		return "not sent: " + blocked, true
	case l.stranded(gate.starting):
		return "not sent: the agent stopped", true
	// Claude Code takes a prompt while it asks, and Antigravity does not.
	case harness == agyHarness && len(l.State.OpenRequests) > 0:
		return "waits for your answer", false
	case slices.ContainsFunc(l.State.OpenRequests, func(r openRequest) bool { return r.Req.name == "Unsupported" }):
		return "waits for your answer on the Mac", false
	case l.State.Turn.name == "Running":
		return "runs after this turn", false
	}
	return "", false
}

// stranded reports whether the agent stopped with prompts in its queue that no
// new run of it will take. A prompt from after the end starts the agent again.
func (l *live) stranded(starting bool) bool {
	if starting || len(l.Queued) == 0 || l.State.Run.name != "Ended" {
		return false
	}
	var end struct {
		Outcome variant `json:"outcome"`
		AtMs    int64   `json:"at_ms"`
	}
	_ = decode(l.State.Run.body, &end)
	if goesOn(end.Outcome) {
		return false
	}
	for _, q := range l.Queued {
		if q.QueuedMs >= end.AtMs {
			return false
		}
	}
	return true
}

// goesOn reports whether Chasm itself ended a run, and starts the agent again
// for its next prompt.
func goesOn(outcome variant) bool {
	switch outcome.name {
	case "Restarted", "IdleStopped", "Rewound":
		return true
	}
	return false
}

// stuckPrompts counts the queued prompts of an agent that stopped and that
// Chasm does not start again by itself.
func (s session) stuckPrompts() int {
	if s.Queued <= 0 || s.Status.name != "Ended" || s.starting() {
		return 0
	}
	var ended struct {
		Outcome variant `json:"outcome"`
	}
	_ = decode(s.Status.body, &ended)
	lost := s.Attention != nil && s.Attention.Reason.name == "RunLost"
	if goesOn(ended.Outcome) && !lost {
		return 0
	}
	return s.Queued
}
