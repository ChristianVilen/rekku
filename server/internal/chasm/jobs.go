package chasm

import (
	"cmp"
	"encoding/json"
	"slices"

	"rekku/internal/protocol"
)

// maxCommand is the most code points of a dev server's command.
const maxCommand = 200

// jobs holds the web pages of Chasm's Jobs topic. The commands can have
// secrets, so nothing here goes to the log.
type jobs struct {
	log *onceLog
	// known is true when web is what Chasm has: after the first snapshot, or
	// when the bridge does not know the topic.
	known bool
	// web is sorted, so that a new sample with the same pages is equal.
	web []webPort
}

// webPort is a port that shows a web page.
type webPort struct {
	port int
	// agent is the agent that started the job, or empty.
	agent string
	// worktree is empty for a job outside each worktree.
	worktree worktreeKey
	command  string
}

func newJobs(log *onceLog) *jobs { return &jobs{log: log} }

// apply takes a message of the Jobs topic, and reports whether the web pages
// are new.
func (j *jobs) apply(msg variant) bool {
	var m topicMsg
	var body struct {
		Snapshot *struct {
			Jobs []json.RawMessage `json:"jobs"`
		} `json:"snapshot"`
	}
	if decode(msg.body, &m) != nil || msg.name != "Snapshot" || m.Body.name != "Jobs" ||
		decode(m.Body.body, &body) != nil || body.Snapshot == nil {
		return false
	}
	var web []webPort
	for _, row := range body.Snapshot.Jobs {
		web = append(web, j.webPorts(row)...)
	}
	slices.SortFunc(web, func(a, b webPort) int {
		return cmp.Or(
			cmp.Compare(a.port, b.port),
			cmp.Compare(a.agent, b.agent),
			cmp.Compare(a.worktree.Project, b.worktree.Project),
			cmp.Compare(a.worktree.Path, b.worktree.Path),
			cmp.Compare(a.command, b.command),
		)
	})
	changed := !slices.Equal(web, j.web)
	j.known, j.web = true, web
	return changed
}

func (j *jobs) webPorts(row json.RawMessage) []webPort {
	var job struct {
		Owner    variant     `json:"owner"`
		Worktree worktreeKey `json:"worktree"`
		Command  string      `json:"command"`
		Ports    []struct {
			Port int  `json:"port"`
			Web  bool `json:"web"`
		} `json:"ports"`
	}
	if decode(row, &job) != nil || job.Owner.name == "" {
		j.log.skip("job", "")
		return nil
	}
	var owner struct {
		Session string `json:"session"`
	}
	if job.Owner.name == "Agent" {
		_ = decode(job.Owner.body, &owner)
	}
	var web []webPort
	for _, p := range job.Ports {
		// The Rekku server itself uses 443 on the tailnet.
		if p.Web && p.Port > 0 && p.Port < 1<<16 && p.Port != 443 {
			web = append(web, webPort{p.Port, owner.Session, job.Worktree, cutRunes(job.Command, maxCommand)})
		}
	}
	return web
}

// previews returns the web pages of an agent: those of its own jobs, and of
// all jobs in its worktree.
func (j *jobs) previews(agent string, worktree worktreeKey) []protocol.AgentPreview {
	var list []protocol.AgentPreview
	lastIsOwn := false
	for _, p := range j.web {
		own := p.agent == agent
		if !own && (p.worktree.Path == "" || p.worktree != worktree) {
			continue
		}
		preview := protocol.AgentPreview{Port: p.port, Command: p.command}
		switch last := len(list) - 1; {
		case last < 0 || list[last].Port != p.port:
			list = append(list, preview)
			lastIsOwn = own
		case own && !lastIsOwn:
			list[last] = preview
			lastIsOwn = true
		}
	}
	return list
}

func (x *index) previewsOf(agent string) []protocol.AgentPreview {
	s, ok := x.sessions[agent]
	if !ok || !s.shownForChat() {
		return nil
	}
	c := x.cardFor(s, x.workspace.seats(), x.formerWorktrees())
	return x.jobs.previews(s.ID, c.key)
}

// CheckPreview returns an *Error for the phone unless the agent has a web page
// on the port.
func (c *Client) CheckPreview(agent string, port int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.readyLocked(agent); err != nil {
		return err
	}
	if !c.index.jobs.known {
		return unavailable("Chasm has not listed its dev servers yet.")
	}
	if !slices.ContainsFunc(c.index.previewsOf(agent), func(p protocol.AgentPreview) bool { return p.Port == port }) {
		return &Error{Code: protocol.ErrorUnknownPreview, Message: "This dev server does not run any more."}
	}
	return nil
}
