package chasm

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// stopTimeout is how long a bridge can take to end after its stdin closed.
const stopTimeout = 3 * time.Second

// process is one run of "chasm ctl bridge".
type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tailBuffer
	// lines gives the lines of stdout until it closes.
	lines       func(yield func([]byte) bool)
	ended       chan struct{}
	stopOnce    sync.Once
	stopTimeout time.Duration

	mu     sync.Mutex
	queue  [][]byte
	queued chan struct{}
}

func startProcess(bridge, channel string, stopTimeout time.Duration) (*process, error) {
	cmd := exec.Command(bridge, "ctl", "bridge")
	// Inside Chasm, its variables point at the channel of the terminal.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "CHASM_")
	}), "CHASM_CHANNEL="+channel)
	p := &process{
		cmd:         cmd,
		stderr:      &tailBuffer{},
		ended:       make(chan struct{}),
		stopTimeout: stopTimeout,
		queued:      make(chan struct{}, 1),
	}
	cmd.Stderr = p.stderr
	// A child that the bridge left behind must not hold up Wait.
	cmd.WaitDelay = stopTimeout
	var err error
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p.lines = func(yield func([]byte) bool) {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), maxLine)
		for sc.Scan() {
			if !yield(sc.Bytes()) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			fmt.Fprintln(p.stderr, "rekku: cannot read the bridge:", err)
		}
	}
	go p.write()
	return p, nil
}

// send queues one command. It never waits, so the caller can hold a lock that
// the reader of stdout needs. The bridge stops reading while nobody reads its
// stdout.
func (p *process) send(line []byte) {
	p.mu.Lock()
	p.queue = append(p.queue, append(line, '\n'))
	p.mu.Unlock()
	select {
	case p.queued <- struct{}{}:
	default:
	}
}

func (p *process) write() {
	for {
		select {
		case <-p.ended:
			return
		case <-p.queued:
		}
		p.mu.Lock()
		queue := p.queue
		p.queue = nil
		p.mu.Unlock()
		for _, line := range queue {
			if _, err := p.stdin.Write(line); err != nil {
				return
			}
		}
	}
}

// stop ends the bridge by closing its stdin, and kills it if that does not
// help. It does not wait for the end.
func (p *process) stop() {
	p.stopOnce.Do(func() {
		p.stdin.Close()
		go func() {
			select {
			case <-p.ended:
			case <-time.After(p.stopTimeout):
				_ = p.cmd.Process.Kill()
			}
		}()
	})
}

// wait waits for the end of the process, after lines has ended.
func (p *process) wait() error {
	p.stop()
	err := p.cmd.Wait()
	close(p.ended)
	return err
}

// tailBuffer keeps the end of what is written to it.
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

const tailSize = 4 << 10

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if extra := len(b.data) - tailSize; extra > 0 {
		b.data = slices.Clone(b.data[extra:])
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}
