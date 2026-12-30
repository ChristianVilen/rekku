// Package chasm connects the server to Chasm through "chasm ctl bridge" and
// translates between Chasm's messages and the Rekku protocol. It is the only
// package that knows Chasm's JSON.
//
// Chasm changes its messages often. So the package ignores what it does not
// know, and leaves out a row or an item that it cannot read.
package chasm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
)

// maxLine is the longest line from the bridge. Chasm limits its messages to
// 16 MiB, and the bridge adds a little around each one.
const maxLine = 20 << 20

// variant is a value of a Rust enum: "Name" or {"Name": body}.
type variant struct {
	name string
	body json.RawMessage
}

// UnmarshalJSON never fails, because an error here would make the decoder
// give up on the whole message. An unreadable value has an empty name.
func (v *variant) UnmarshalJSON(data []byte) error {
	*v = variant{}
	if json.Unmarshal(data, &v.name) == nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') || !dec.More() {
		return nil
	}
	tok, err := dec.Token()
	if err != nil {
		return nil
	}
	var body json.RawMessage
	if dec.Decode(&body) == nil {
		v.name, _ = tok.(string)
		v.body = body
	}
	return nil
}

// raw returns the JSON of v as Chasm sent it, but without spaces.
func (v variant) raw() json.RawMessage {
	if v.body == nil {
		return encode(v.name)
	}
	return encode(map[string]json.RawMessage{v.name: v.body})
}

// decode reads data into v. A field of an unexpected type stays empty and is
// no error, because encoding/json still reads the other fields.
func decode(data json.RawMessage, v any) error {
	if len(data) == 0 {
		return nil
	}
	err := json.Unmarshal(data, v)
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return nil
	}
	return err
}

// onceLog logs each kind of unreadable data one time.
type onceLog struct {
	mu   sync.Mutex
	seen map[string]bool
}

func newOnceLog() *onceLog {
	return &onceLog{seen: map[string]bool{}}
}

func (l *onceLog) skip(what, kind string) {
	l.mu.Lock()
	seen := l.seen[what+"\x00"+kind]
	l.seen[what+"\x00"+kind] = true
	l.mu.Unlock()
	if !seen {
		slog.Warn("cannot read a part of Chasm's data; the server leaves it out", "what", what, "kind", kind)
	}
}

// topicMsg is the content of a Snapshot, Delta, or PageAdded.
type topicMsg struct {
	Body  variant           `json:"body"`
	Ops   []variant         `json:"ops"`
	Rows  []json.RawMessage `json:"rows"`
	Older *pageCursor       `json:"older"`
}

type pageCursor struct {
	Before uint64 `json:"before"`
}

// turnID names a turn of an agent. The phone gets it as "run:n".
type turnID struct {
	Run uint32 `json:"run"`
	N   uint32 `json:"n"`
}

func (t turnID) String() string {
	return fmt.Sprintf("%d:%d", t.Run, t.N)
}

func parseTurnID(s string) (turnID, error) {
	run, n, ok := strings.Cut(s, ":")
	r, err1 := strconv.ParseUint(run, 10, 32)
	m, err2 := strconv.ParseUint(n, 10, 32)
	if !ok || err1 != nil || err2 != nil {
		return turnID{}, fmt.Errorf("%q is not a turn ID", s)
	}
	return turnID{Run: uint32(r), N: uint32(m)}, nil
}

// requestID names a request of an agent. The phone gets it as
// "run:provider".
type requestID struct {
	Run      uint32 `json:"run"`
	Provider string `json:"provider"`
}

func (r requestID) String() string {
	return fmt.Sprintf("%d:%s", r.Run, r.Provider)
}

func parseRequestID(s string) (requestID, error) {
	run, provider, ok := strings.Cut(s, ":")
	r, err := strconv.ParseUint(run, 10, 32)
	if !ok || err != nil || provider == "" {
		return requestID{}, fmt.Errorf("%q is not a request ID", s)
	}
	return requestID{Run: uint32(r), Provider: provider}, nil
}

// taskID names a task of an agent. The phone gets it as "run:task", because a
// stop needs both, and Chasm's own ID does not hold the run.
type taskID struct {
	Run  uint32 `json:"run"`
	Task string `json:"task"`
}

func (t taskID) String() string {
	return fmt.Sprintf("%d:%s", t.Run, t.Task)
}

func parseTaskID(s string) (taskID, error) {
	run, task, ok := strings.Cut(s, ":")
	r, err := strconv.ParseUint(run, 10, 32)
	if !ok || err != nil || task == "" {
		return taskID{}, fmt.Errorf("%q is not a task ID", s)
	}
	return taskID{Run: uint32(r), Task: task}, nil
}

// seconds converts Chasm's milliseconds.
func seconds(ms int64) int64 {
	return ms / 1000
}
