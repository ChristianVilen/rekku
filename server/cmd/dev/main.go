// Command dev watches the Go module for source changes, rebuilds ./cmd/rekku
// into a temporary binary, and restarts `rekku serve` cleanly on each
// successful build.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	pollInterval  = 300 * time.Millisecond
	debounceDelay = 200 * time.Millisecond
	stopTimeout   = 5 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		logDev("error: %v", err)
		os.Exit(1)
	}
}

func run(serveArgs []string) error {
	root, err := findModuleRoot()
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "rekku-dev-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	lastBuilt, err := takeSnapshot(root)
	if err != nil {
		return fmt.Errorf("initial snapshot: %w", err)
	}

	var (
		proc     *child
		buildSeq int
	)

	rebuildAndSwap := func() (interrupted bool) {
		buildSeq++
		outPath := filepath.Join(tmpDir, fmt.Sprintf("rekku-%d", buildSeq))
		buildErr, aborted := buildServer(root, outPath, sigCh, &proc)
		if aborted {
			return true
		}
		if buildErr != nil {
			_ = os.Remove(outPath)
			if proc != nil {
				logDev("build failed (%v); keeping running server", buildErr)
			} else {
				logDev("build failed (%v); waiting for file changes", buildErr)
			}
			return false
		}

		if proc != nil {
			logDev("build succeeded; restarting server")
			aborted := stopChild(proc, stopTimeout, sigCh, false)
			_ = os.Remove(proc.bin)
			proc = nil
			if aborted {
				_ = os.Remove(outPath)
				return true
			}
		} else {
			logDev("build succeeded; starting server")
		}

		next, err := startChild(outPath, serveArgs)
		if err != nil {
			logDev("failed to start server: %v (waiting for file changes)", err)
			_ = os.Remove(outPath)
			return false
		}
		proc = next
		return false
	}

	logDev("watching %s", root)
	logDev("building ./cmd/rekku...")
	if rebuildAndSwap() {
		stopChild(proc, stopTimeout, sigCh, true)
		return nil
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var (
		pendingSnap   snapshot
		debounceTimer *time.Timer
		debounceCh    <-chan time.Time
	)
	resetDebounce := func() {
		if debounceTimer == nil {
			debounceTimer = time.NewTimer(debounceDelay)
		} else {
			if !debounceTimer.Stop() {
				select {
				case <-debounceTimer.C:
				default:
				}
			}
			debounceTimer.Reset(debounceDelay)
		}
		debounceCh = debounceTimer.C
	}
	defer func() {
		if debounceTimer != nil {
			debounceTimer.Stop()
		}
	}()

	for {
		var childDone <-chan error
		if proc != nil {
			childDone = proc.done
		}

		select {
		case <-sigCh:
			logDev("shutting down...")
			stopChild(proc, stopTimeout, sigCh, true)
			return nil

		case err := <-childDone:
			logChildExit(err)
			_ = os.Remove(proc.bin)
			proc = nil

		case <-ticker.C:
			snap, err := takeSnapshot(root)
			if err != nil {
				logDev("watch error: %v", err)
				continue
			}
			if pendingSnap == nil {
				if len(diffSnapshots(lastBuilt, snap)) > 0 {
					pendingSnap = snap
					resetDebounce()
				}
			} else if len(diffSnapshots(pendingSnap, snap)) > 0 {
				pendingSnap = snap
				resetDebounce()
			}

		case <-debounceCh:
			debounceCh = nil
			snap, err := takeSnapshot(root)
			if err != nil {
				logDev("watch error: %v", err)
				pendingSnap = nil
				continue
			}
			if len(diffSnapshots(pendingSnap, snap)) > 0 {
				pendingSnap = snap
				resetDebounce()
				continue
			}
			changed := diffSnapshots(lastBuilt, snap)
			pendingSnap = nil
			if len(changed) == 0 {
				continue
			}
			logDev("changed: %s; rebuilding...", formatChanged(changed))
			lastBuilt = snap
			if rebuildAndSwap() {
				stopChild(proc, stopTimeout, sigCh, true)
				return nil
			}
		}
	}
}

type child struct {
	cmd  *exec.Cmd
	bin  string
	done chan error
}

func startChild(bin string, serveArgs []string) (*child, error) {
	args := make([]string, 0, len(serveArgs)+1)
	args = append(args, "serve")
	args = append(args, serveArgs...)

	cmd := exec.Command(bin, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Run the child in its own process group so Ctrl-C only delivers SIGINT to
	// dev, letting dev send a single graceful os.Interrupt to the server.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{
		cmd:  cmd,
		bin:  bin,
		done: make(chan error, 1),
	}
	go func() {
		c.done <- cmd.Wait()
	}()
	return c, nil
}

func stopChild(c *child, timeout time.Duration, sigCh <-chan os.Signal, alreadyInterrupted bool) bool {
	if c == nil {
		return alreadyInterrupted
	}
	select {
	case <-c.done:
		return alreadyInterrupted
	default:
	}

	_ = c.cmd.Process.Signal(os.Interrupt)

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	interrupted := alreadyInterrupted
	for {
		select {
		case <-c.done:
			return interrupted
		case <-timer.C:
			logDev("server did not stop in %s; killing", timeout)
			_ = c.cmd.Process.Kill()
			<-c.done
			return interrupted
		case <-sigCh:
			if interrupted {
				logDev("received second signal; killing server")
				_ = c.cmd.Process.Kill()
				<-c.done
				return true
			}
			interrupted = true
			logDev("shutting down; waiting for server to stop...")
		}
	}
}

func buildServer(root, outPath string, sigCh <-chan os.Signal, proc **child) (buildErr error, interrupted bool) {
	cmd := exec.Command("go", "build", "-o", outPath, "./cmd/rekku")
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err, false
	}

	buildDone := make(chan error, 1)
	go func() {
		buildDone <- cmd.Wait()
	}()

	for {
		var childDone <-chan error
		if *proc != nil {
			childDone = (*proc).done
		}
		select {
		case err := <-buildDone:
			return err, false
		case err := <-childDone:
			logChildExit(err)
			_ = os.Remove((*proc).bin)
			*proc = nil
		case <-sigCh:
			_ = cmd.Process.Kill()
			<-buildDone
			_ = os.Remove(outPath)
			return nil, true
		}
	}
}

func findModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not find go.mod in current or parent directories")
		}
		dir = parent
	}
}

func formatChanged(changed []string) string {
	if len(changed) <= 3 {
		return strings.Join(changed, ", ")
	}
	return fmt.Sprintf("%s, %s, and %d more", changed[0], changed[1], len(changed)-2)
}

func logChildExit(err error) {
	if err != nil {
		logDev("server exited (%v); waiting for file changes", err)
		return
	}
	logDev("server exited cleanly; waiting for file changes")
}

func logDev(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[dev] "+format+"\n", args...)
}
