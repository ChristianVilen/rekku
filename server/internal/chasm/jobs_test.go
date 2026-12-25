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

const (
	otherAgent = "01REKKVTEST000000000000002"

	ownedByAgent    = `{"Agent":{"session":"` + testAgent + `"}}`
	ownedByOther    = `{"Agent":{"session":"` + otherAgent + `"}}`
	ownedByTerminal = `{"Terminal":{"terminal":"01REKKVTEST000000000000003"}}`
	ownedByNobody   = `{"Stray":{}}`

	inWorktree = `{"project":"p","path":"/w/fix-it"}`
	elsewhere  = `{"project":"p","path":"/w/other"}`
)

// job is a job as the Jobs topic has it. An empty worktree is absent.
func job(owner, worktree, command string, ports ...string) string {
	if worktree != "" {
		worktree = `"worktree":` + worktree + `,`
	}
	return fmt.Sprintf(`{"owner":%s,%s"role":{"Command":{}},"pid":7,"start_us":1,"pgid":7,"command":%s,`+
		`"procs":[{"pid":7,"name":"node","footprint":1}],"footprint":1,"ports":[%s]}`,
		owner, worktree, quote(command), strings.Join(ports, ","))
}

func webPage(port int) string { return fmt.Sprintf(`{"port":%d,"web":true}`, port) }

func jobsSnapshot(cpu float64, jobs ...string) string {
	return fmt.Sprintf(`{"Snapshot":{"sub":0,"seq":0,"body":{"Jobs":{"snapshot":{"sampled_at_ms":%d,"host":{"cpus":8,"memory":1,"used":%d},"jobs":[%s]}}}}}`,
		int64(cpu*1000), int64(cpu*77), strings.Join(jobs, ","))
}

func indexWithWorktree(t *testing.T) *index {
	return indexOf(t,
		`{"Project":{"id":"p","name":"proj"}}`,
		`{"Worktree":{"project":"p","path":"/w/fix-it","branch":"fix/it"}}`,
		sessionRow(`"harness":"Claude","project":"p","worktree":`+inWorktree+`,"status":{"Idle":{}}`))
}

func TestPreviewsOfAnAgent(t *testing.T) {
	long := strings.Repeat("å", 201)
	for _, tt := range []struct {
		name string
		jobs []string
		want []protocol.AgentPreview
	}{
		{"none", nil, nil},
		{"own job", []string{job(ownedByAgent, inWorktree, "npm run dev", webPage(5173))}, []protocol.AgentPreview{{Port: 5173, Command: "npm run dev"}}},
		{"own job outside each worktree", []string{job(ownedByAgent, "", "vite", webPage(5173))}, []protocol.AgentPreview{{Port: 5173, Command: "vite"}}},
		{"own job in another worktree", []string{job(ownedByAgent, elsewhere, "vite", webPage(5173))}, []protocol.AgentPreview{{Port: 5173, Command: "vite"}}},
		{
			"others in the worktree, sorted",
			[]string{
				job(ownedByNobody, inWorktree, "stray", webPage(9000)),
				job(ownedByTerminal, inWorktree, "terminal", webPage(3000), webPage(8000)),
				job(ownedByOther, inWorktree, "agent", webPage(4000)),
				job(`{"Invented":{"id":1}}`, inWorktree, "", webPage(5000)),
			},
			[]protocol.AgentPreview{{Port: 3000, Command: "terminal"}, {Port: 4000, Command: "agent"}, {Port: 5000}, {Port: 8000, Command: "terminal"}, {Port: 9000, Command: "stray"}},
		},
		{
			"others elsewhere",
			[]string{job(ownedByOther, elsewhere, "a", webPage(1)), job(ownedByTerminal, "", "b", webPage(2)), job(ownedByNobody, `{"project":"q","path":"/w/fix-it"}`, "c", webPage(3))},
			nil,
		},
		{"no web page", []string{job(ownedByAgent, inWorktree, "db", `{"port":5432,"web":false}`, `{"port":5433}`, `{"port":5434,"web":null}`)}, nil},
		{"ports that cannot be shown", []string{job(ownedByAgent, inWorktree, "x", webPage(0), webPage(443), webPage(444), webPage(65536), webPage(-1))}, []protocol.AgentPreview{{Port: 444, Command: "x"}}},
		{
			"one port in two jobs",
			[]string{job(ownedByNobody, inWorktree, "a stray", webPage(80)), job(ownedByAgent, inWorktree, "mine", webPage(80)), job(ownedByTerminal, inWorktree, "a terminal", webPage(80))},
			[]protocol.AgentPreview{{Port: 80, Command: "mine"}},
		},
		{"long command", []string{job(ownedByAgent, inWorktree, long, webPage(80))}, []protocol.AgentPreview{{Port: 80, Command: long[:400]}}},
		{
			"unreadable jobs",
			[]string{`17`, `{"owner":3,"ports":4}`, `{"owner":` + ownedByAgent + `,"worktree":"w","command":5,"ports":[7,{"port":"x","web":true},{"port":81,"web":true}]}`},
			[]protocol.AgentPreview{{Port: 81}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Chasm lists the jobs in no particular order.
			for range 2 {
				x := indexWithWorktree(t)
				if changed := x.jobs.apply(parse(t, jobsSnapshot(1, tt.jobs...))); changed != (len(x.jobs.web) > 0) {
					t.Errorf("changed = %v", changed)
				}
				if got := x.agents()[0].Previews; !reflect.DeepEqual(got, tt.want) {
					t.Errorf("previews = %+v, want %+v", got, tt.want)
				}
				slices.Reverse(tt.jobs)
			}
		})
	}
}

func TestJobsWithoutAContent(t *testing.T) {
	x := indexWithWorktree(t)
	x.jobs.apply(parse(t, jobsSnapshot(1, job(ownedByAgent, "", "vite", webPage(80)))))
	for _, msg := range []string{`{"Snapshot":{"body":{"Building":{}}}}`, `{"Snapshot":{"body":{"Jobs":{}}}}`, `{"Snapshot":{}}`, `{"Delta":{"ops":[]}}`, `{"Invented":{}}`} {
		if x.jobs.apply(parse(t, msg)) {
			t.Errorf("%s changed the jobs", msg)
		}
	}
	if got := x.agents()[0].Previews; len(got) != 1 {
		t.Errorf("previews = %+v", got)
	}
}

// TestRecordedPreview has a real web server that a fake agent started.
func TestRecordedPreview(t *testing.T) {
	e := play(t, "preview")
	previews := e.agent(t).Previews
	if len(previews) != 1 || !strings.Contains(previews[0].Command, "http.server") {
		t.Fatalf("previews = %+v", previews)
	}
	if !slices.ContainsFunc(e.client.index.jobs.web, func(p webPort) bool {
		return p.port == previews[0].Port && p.agent == e.chat.agent
	}) {
		t.Errorf("the job is not the agent's own: %+v", e.client.index.jobs.web)
	}
}

func jobsLine(id int, cpu float64, jobs ...string) string {
	return fmt.Sprintf(`{"Topic":{"id":%d,"msg":%s}}`, id, jobsSnapshot(cpu, jobs...))
}

func (ct *clientTest) previews() (lists int, previews []protocol.AgentPreview) {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return len(ct.lists), ct.lists[len(ct.lists)-1][0].Previews
}

// jobsSub is the ID of the first Jobs subscription.
const jobsSub = 3

func TestClientPublishesOnlyNewPreviews(t *testing.T) {
	out := captureLog(t)
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	wantCode(t, ct.client.CheckPreview(testAgent, 5173), protocol.ErrorChasmUnavailable)

	server := job(ownedByAgent, "", "TOKEN=secret vite", webPage(5173))
	quiet := job(ownedByAgent, "", "TOKEN=secret db", `{"port":5432}`)
	ct.say(jobsLine(jobsSub, 1, server, quiet))
	ct.eventually("the preview", func() bool { _, p := ct.previews(); return len(p) == 1 })
	before, _ := ct.previews()
	ct.mu.Lock()
	states := len(ct.states)
	ct.mu.Unlock()

	// The numbers of each sample differ, and so can the order.
	for i := range 5 {
		ct.say(jobsLine(jobsSub, float64(i+2), quiet, server))
	}
	ct.say(jobsLine(jobsSub, 9, server, job(ownedByAgent, "", "storybook", webPage(6006))))
	ct.eventually("the second preview", func() bool { _, p := ct.previews(); return len(p) == 2 })
	if after, _ := ct.previews(); after != before+1 {
		t.Errorf("%d new lists, want 1", after-before)
	}
	ct.mu.Lock()
	if len(ct.states) != states {
		t.Errorf("states = %+v", ct.states)
	}
	ct.mu.Unlock()

	if err := ct.client.CheckPreview(testAgent, 5173); err != nil {
		t.Error(err)
	}
	wantCode(t, ct.client.CheckPreview(testAgent, 5432), protocol.ErrorUnknownPreview)
	wantCode(t, ct.client.CheckPreview(otherAgent, 5173), protocol.ErrorUnknownAgent)
	ct.stop()
	wantCode(t, ct.client.CheckPreview(testAgent, 5173), protocol.ErrorChasmUnavailable)
	if strings.Contains(out.String(), "secret") {
		t.Errorf("the log has a command: %s", out.String())
	}
}

func TestClientKeepsPreviewsOverRestart(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	ct.say(jobsLine(jobsSub, 1, job(ownedByAgent, "", "vite", webPage(5173))))
	ct.eventually("the preview", func() bool { _, p := ct.previews(); return len(p) == 1 })
	before, _ := ct.previews()
	_ = ct.client.Act(context.Background(), prompt(testAction, "crash first"))
	ct.eventually("a new subscription", func() bool { return ct.count(`"Jobs"`) == 2 })
	ct.eventually("the connection", func() bool { return ct.client.CheckPreview(testAgent, 5173) == nil })
	if after, p := ct.previews(); after != before || len(p) != 1 {
		t.Errorf("lists = %d, previews = %+v", after-before, p)
	}
}

func TestClientDropsPreviewsWithoutJobs(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	ct.say(jobsLine(jobsSub, 1, job(ownedByAgent, "", "vite", webPage(5173))))
	ct.eventually("the preview", func() bool { _, p := ct.previews(); return len(p) == 1 })
	// An older bridge can take the place of the one that knew the topic.
	ct.write("mode", "refuse Jobs")
	_ = ct.client.Act(context.Background(), prompt(testAction, "crash first"))
	ct.eventually("a list without the preview", func() bool { _, p := ct.previews(); return len(p) == 0 })
}

func TestClientWithoutJobs(t *testing.T) {
	ct := newClientTest(t, nil)
	ct.write("mode", "refuse Jobs")
	ct.start()
	ct.connected()
	ct.eventually("the refusal", func() bool {
		var failure *Error
		failure, _ = ct.client.CheckPreview(testAgent, 5173).(*Error)
		return failure != nil && failure.Code == protocol.ErrorUnknownPreview
	})
	ct.open().Close()
	if err := ct.client.Act(context.Background(), prompt(testAction, "hello")); err != nil {
		t.Error(err)
	}
	if len(ct.lines("starts")) != 1 {
		t.Error("the refusal ended the bridge")
	}
}
