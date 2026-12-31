// Command chasm-examples records what "chasm ctl bridge" prints while fake
// agents work, for the tests of internal/chasm. Run it with
// scripts/chasm-examples, which starts a Chasm of its own for it.
//
// Each file holds one bridge process. A line that starts with "> " went to
// the bridge, and a line that starts with "< " came from it. Subscription 1
// is the index, 2 is the timeline, 3 is the live state of the session, 4 is
// the workspace, without the settings of the Chasm app in it, and 5 is the
// jobs, without the numbers that change with each sample.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rekku/internal/protocol"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "chasm-examples:", err)
		os.Exit(1)
	}
}

func run() error {
	bridge := flag.String("bridge", "", "the chasm `binary` to record")
	repo := flag.String("repo", "", "the git `repository` that the agents work in")
	out := flag.String("out", "", "the `directory` for the examples")
	home := flag.String("home", "", "the temporary `home` to replace in the examples")
	only := flag.String("only", "", "the `name` of the one example to record")
	flag.Parse()
	channel := os.Getenv("CHASM_CHANNEL")
	if !strings.HasPrefix(channel, "test-") {
		return fmt.Errorf("CHASM_CHANNEL is %q; examples come only from a test channel", channel)
	}
	if *bridge == "" || *repo == "" || *out == "" || *home == "" {
		return errors.New("-bridge, -repo, -out, and -home are required")
	}
	for _, s := range scenarios {
		if *only != "" && s.name != *only {
			continue
		}
		fmt.Println("recording", s.name)
		r, err := start(*bridge, *repo)
		if err != nil {
			return err
		}
		err = s.play(r)
		r.close()
		if err != nil {
			return fmt.Errorf("%s: %w; the last lines were:\n%s", s.name, err, r.tail(12))
		}
		data := normalize(r.log.String(), *home, channel)
		if err := os.WriteFile(filepath.Join(*out, s.name+".jsonl"), []byte(data), 0o644); err != nil {
			return err
		}
	}
	return nil
}

type scenario struct {
	name string
	play func(*recorder) error
}

var scenarios = []scenario{
	{"reply", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("stream 12 15", "steer"), r.idle(1), r.markSeen)
	}},
	{"tool", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("run echo hello from a tool", "steer"), r.idle(1),
			r.fetchTool,
			r.prompt("mcp", "steer"), r.idle(2))
	}},
	{"approval", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("approval", "steer"), r.request,
			r.approve(false), r.idle(1),
			// The request is closed now, so chasmd refuses this.
			r.deny(""),
			r.prompt("approval", "steer"), r.request,
			r.deny("Use another command."), r.idle(2),
			r.prompt("approval", "steer"), r.request,
			r.approve(true), r.idle(3))
	}},
	{"question", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("form", "steer"), r.request, r.answerForm, r.idle(1))
	}},
	{"queue", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("work", "steer"), r.working,
			r.prompt("done later", "queue"), r.queued,
			r.prompt("look at the tests too", "steer"), r.item("look at the tests too"),
			r.interrupt, r.item("done later"), r.idle(2))
	}},
	{"changes", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("work", "steer"), r.working,
			r.prompt("never sent", "queue"), r.queued, r.change("remove"),
			r.prompt("send this now", "queue"), r.change("sendNow"), r.item("send this now"),
			r.change("resend"), r.change("discard"),
			r.interrupt, r.idle(1))
	}},
	{"interrupt", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("work", "steer"), r.working, r.interrupt, r.idle(1))
	}},
	{"failed", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.prompt("fail", "steer"), r.attention)
	}},
	{"older", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("tasks 3", "steer"), r.idle(1),
			r.prompt("long", "steer"), r.idle(2),
			r.resubscribe(5), r.loadOlder)
	}},
	{"plan", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("plan", "steer"), r.request, r.approve(false), r.idle(1),
			r.prompt("subagent 1", "steer"), r.idle(2))
	}},
	{"agy", func(r *recorder) error {
		return r.steps(r.session("Agy", 50),
			r.prompt("Run the shell command `echo hello-chasm` and reply with only its output.", "steer"),
			r.request, r.approve(false), r.idle(1))
	}},
	{"aside", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("stream 1 1", "steer"), r.idle(1),
			r.snoozeUntil, r.snoozeUntilNeeded, r.wake, r.rename, r.archive, r.unarchive)
	}},
	{"image", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.storeImage,
			r.promptImage("stream 1 1", "steer"), r.idle(1),
			r.prompt("work", "steer"), r.working,
			r.promptImage("", "queue"), r.queued,
			r.interrupt, r.idle(3))
	}},
	{"preview", func(r *recorder) error {
		// The repository in the command lets the script find and stop the
		// web server at its end.
		return r.steps(r.session("Claude", 50), r.jobs,
			r.prompt("background exec python3 -m http.server 0 --bind 127.0.0.1 --directory "+r.repo, "steer"),
			r.idle(1), r.webPage)
	}},
	{"settings", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.startModels,
			// The agent does not run yet, so Chasm keeps these for its start.
			r.setModel("haiku", "Done"), r.setMode(protocol.ModePlan), r.settle1,
			r.prompt("stream 1 1", "steer"), r.idle(1),
			r.setModel("invented", "Rejected"), r.setModel("opus", "Done"),
			r.setEffort("invented", "Rejected"), r.setEffort("low", "Done"), r.settle1,
			r.prompt("work", "steer"), r.working,
			r.setMode(protocol.ModeAcceptEdits), r.settle1, r.interrupt, r.idle(2),
			r.prompt("agents 1000 Explore:sonnet:hold", "steer"), r.runningTask,
			r.stopTask("Done"), r.noTask, r.stopTask("Rejected"))
	}},
	{"drafts", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.storeImage, r.draftOnMac,
			// The phone takes the file out and keeps the image.
			r.saveDraft("Look at the login form", 1, "Done"),
			r.saveDraft("Written before the last change", 1, "Rejected"), r.clearDraft,
			r.prompt("work", "steer"), r.working,
			r.prompt("later", "queue"), r.queued,
			r.editQueued, r.saveEdit("later, but bet", "Done"), r.finishEdit("later, but better", "Done"),
			r.editQueued, r.cancelEdit("Done"),
			r.saveEdit("too late", "Done"), r.finishEdit("too late", "Rejected"), r.cancelEdit("Rejected"),
			r.interrupt, r.item("later, but better"), r.idle(2))
	}},
	{"history", func(r *recorder) error {
		return r.steps(r.leavePastChat, r.index,
			r.search("pears wei", isPast), r.readPastChat,
			r.continuePast, r.settle1, r.search("päron", r.isOpen), r.findPrompt,
			r.archive, r.search("päron", r.isArchived), r.restore)
	}},
	// The shell of the first prompt stops the fake agent that started it. That
	// agent wrote no transcript, so Chasm refuses to resume it for the last
	// prompt.
	{"stranded", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("run sleep 3; kill -9 $PPID", "steer"), r.working,
			r.prompt("later", "queue"), r.queued, r.stranded,
			r.prompt("go on", "queue"), r.resumeBlocked)
	}},
	{"handover", func(r *recorder) error {
		return r.steps(r.session("Claude", 50),
			r.prompt("stream 1 1", "steer"), r.idle(1),
			r.handOver(protocol.KindAgy), r.settle1)
	}},
	// The examples from here on make worktrees or repositories, so they come
	// last.
	{"sidebar", func(r *recorder) error {
		return r.steps(r.session("Claude", 50), r.workspace, r.arrangeSidebar,
			r.prompt("subagent 3", "steer"), r.subagent, r.idle(1))
	}},
	{"worktree", func(r *recorder) error {
		return r.steps(r.index, r.workspace, r.hook("echo installing; sleep 1; echo installed"),
			r.newWorktree("Done"), r.finished)
	}},
	{"setup-failed", func(r *recorder) error {
		return r.steps(r.index, r.workspace, r.hook("echo no lock file; exit 3"),
			r.newWorktree("Rejected"), r.changeSetup(protocol.SetupRetry, "Rejected"),
			r.changeSetup(protocol.SetupSkip, "Done"), r.finished)
	}},
	// It works in a repository of its own, so that the files of the other
	// examples are not in its changes. The files change during the turn so
	// Chasm's end-of-turn snapshot includes them in the turn's changes.
	{"diffs", func(r *recorder) error {
		if err := r.newRepository("diffs"); err != nil {
			return err
		}
		return r.steps(r.session("Claude", 50), r.prompt("approval", "steer"), r.request,
			r.changeFiles, r.approve(false), r.idle(1), r.diffs)
	}},
}
