package chasm

import (
	"cmp"
	"reflect"
	"slices"
	"time"

	"rekku/internal/protocol"
)

const (
	// textInterval limits chatText to 10 messages in one second.
	textInterval = 100 * time.Millisecond
	// maxUpdateText limits one chatUpdate, so that a long list of changes
	// does not become one very large message.
	maxUpdateText = 256 << 10
	// maxOlderRows and maxPageText stop the pages of one chatOlder.
	maxOlderRows = 500
)

// chatView holds one open chat: what Chasm says, and what the phone has.
// next compares the two and gives the next message for the phone. So a slow
// phone skips the states in between and nothing piles up. A chatView is not
// safe for concurrent use.
type chatView struct {
	agent string
	log   *onceLog
	index *index

	rows map[string]*row
	// olderThan is the position where the loaded rows start, or 0 when
	// the chat has no older rows.
	olderThan uint64

	// phone holds the items as the phone has them.
	phone    map[string]protocol.Item
	needChat bool
	// started is true after the first chat message.
	started bool
	// changed holds the rows that are new, changed, or gone. growing holds
	// the rows that only got more text.
	changed  map[string]bool
	growing  map[string]bool
	lastText time.Time

	// olderAsked is true while the phone waits for a chatOlder, and olderReady
	// when it can go out with the rows of olderPage. olderUntil is the position
	// that these must reach, or nil for one page. olderMore means that the
	// bridge must load another page for that.
	olderAsked bool
	olderReady bool
	olderPage  map[string]bool
	olderUntil *uint64
	olderMore  bool

	state   *live
	unseen  bool
	gate    queueGate
	choices choices
	// handedMode and handedEffort are choices that the agent has, but did not
	// report yet.
	handedMode, handedEffort handed
	stateChanged             bool
	sentState                *protocol.ChatState
	sentCompose              *protocol.Compose
	sentSettings             *protocol.Settings
	sentCommands             *protocol.Commands
}

func newChatView(agent string, log *onceLog, x *index) *chatView {
	s := x.sessions[agent]
	return &chatView{
		agent:     agent,
		log:       log,
		index:     x,
		rows:      map[string]*row{},
		phone:     map[string]protocol.Item{},
		changed:   map[string]bool{},
		growing:   map[string]bool{},
		olderPage: map[string]bool{},
		unseen:    s.Unseen,
		gate:      x.queueGate(agent),
		choices:   s.choices,
	}
}

func (v *chatView) timeline(msg variant) {
	var m topicMsg
	if err := decode(msg.body, &m); err != nil {
		v.log.skip("timeline message", msg.name)
		return
	}
	switch msg.name {
	case "Snapshot":
		if m.Body.name != "Timeline" {
			return
		}
		var body topicMsg
		if err := decode(m.Body.body, &body); err != nil {
			v.log.skip("timeline message", "rows")
			return
		}
		clear(v.rows)
		clear(v.changed)
		clear(v.growing)
		clear(v.olderPage)
		v.setOlder(body.Older)
		for _, data := range body.Rows {
			if r, ok := newRow(data, v.log); ok {
				v.rows[r.Item.ID] = r
			}
		}
		v.needChat = true
		// Chasm drops a page that it did not send before the snapshot.
		v.olderReady = v.olderAsked
		v.olderUntil, v.olderMore = nil, false
	case "Delta":
		for _, op := range m.Ops {
			v.op(op)
		}
	case "PageAdded":
		before := v.olderThan
		v.setOlder(m.Older)
		for _, data := range m.Rows {
			if r, ok := newRow(data, v.log); ok && v.rows[r.Item.ID] == nil {
				v.rows[r.Item.ID] = r
				v.olderPage[r.Item.ID] = true
			}
		}
		// Without progress, the pages would never end.
		v.olderMore = v.olderThan < before && v.needsOlder()
		v.olderReady = !v.olderMore
	}
}

// needsOlder reports whether the loaded rows do not reach olderUntil, and the
// next chatOlder has room for more.
func (v *chatView) needsOlder() bool {
	if v.olderUntil == nil || v.olderThan <= *v.olderUntil || len(v.olderPage) >= maxOlderRows {
		return false
	}
	size := 0
	for id := range v.olderPage {
		size += min(len(v.rows[id].text), maxItemText)
	}
	return size < maxPageText
}

// loadMore reports one time that the bridge must load another page.
func (v *chatView) loadMore() bool {
	more := v.olderMore
	v.olderMore = false
	return more
}

func (v *chatView) setOlder(older *pageCursor) {
	v.olderThan = 0
	if older != nil {
		v.olderThan = older.Before
	}
}

func (v *chatView) op(op variant) {
	switch op.name {
	case "Upsert":
		var body variant
		_ = decode(op.body, &body)
		if body.name != "Item" {
			v.log.skip("timeline row", body.name)
			return
		}
		r, ok := newRow(body.body, v.log)
		// A row from before the loaded rows comes with its page.
		if !ok || (v.rows[r.Item.ID] == nil && r.Pos < v.olderThan) {
			return
		}
		v.rows[r.Item.ID] = r
		v.note(v.changed, r.Item.ID)
	case "Append":
		var a struct {
			ID      string `json:"id"`
			BaseLen int    `json:"base_len"`
			Text    string `json:"text"`
		}
		_ = decode(op.body, &a)
		r := v.rows[a.ID]
		if r == nil {
			return
		}
		if a.BaseLen != len(r.text) {
			v.log.skip("timeline op", "Append at another offset")
			return
		}
		r.text = append(r.text, a.Text...)
		v.note(v.growing, a.ID)
	case "Remove":
		var key variant
		_ = decode(op.body, &key)
		var item struct {
			ID string `json:"id"`
		}
		_ = decode(key.body, &item)
		if v.rows[item.ID] != nil {
			delete(v.rows, item.ID)
			v.note(v.changed, item.ID)
			delete(v.olderPage, item.ID)
		}
	case "Len":
	default:
		v.log.skip("timeline op", op.name)
	}
}

// note adds a row to changed or to growing. A row of olderPage goes to the phone
// with the next chatOlder.
func (v *chatView) note(rows map[string]bool, id string) {
	if !v.olderPage[id] {
		rows[id] = true
	}
}

func (v *chatView) live(msg variant) {
	if l := liveOf(msg, v.log); l != nil {
		v.state = l
		v.index.attachments.keep(v.agent, l)
		v.handedMode = v.handedMode.after(reportedMode(l.State.Mode))
		v.handedEffort = v.handedEffort.after(l.State.Effort)
		v.stateChanged = true
	}
}

// setRow takes the agent's row in the index, and reports whether it can
// change what the phone has. The row is empty when Chasm has none. It also
// looks for a change of a worktree operation of the agent, which is another
// row.
func (v *chatView) setRow(s session) bool {
	next := s.choices
	if s.ID == "" {
		next = v.choices
	}
	gate := v.index.queueGate(v.agent)
	if v.unseen == s.Unseen && v.gate == gate && reflect.DeepEqual(v.choices, next) {
		return false
	}
	mode, effort := "", ""
	if v.state != nil {
		mode, effort = reportedMode(v.state.State.Mode), v.state.State.Effort
	}
	v.handedMode = v.handedMode.handOver(v.choices.chosenMode(), next.chosenMode(), mode)
	v.handedEffort = v.handedEffort.handOver(v.choices.Effort, next.Effort, effort)
	if v.choices.Harness != next.Harness {
		v.handedMode, v.handedEffort = handed{}, handed{}
	}
	v.unseen, v.gate, v.choices = s.Unseen, gate, next
	v.stateChanged = true
	return true
}

// requestOlder notes that the phone waits for a chatOlder, with one page or
// with all rows from the position until on. It reports whether the bridge must
// load a page for it.
func (v *chatView) requestOlder(until *int64) bool {
	if until != nil {
		pos := uint64(max(*until, 0))
		if v.olderUntil != nil {
			pos = min(pos, *v.olderUntil)
		}
		v.olderUntil = &pos
	}
	if v.olderAsked {
		return false
	}
	v.olderAsked = true
	if v.olderThan == 0 {
		v.olderReady = true
		return false
	}
	return true
}

// next returns the next message for the phone. If there is none yet, it
// returns nil, and how long to wait for text that must wait, or 0.
func (v *chatView) next(now time.Time) (protocol.ServerMessage, time.Duration) {
	if v.needChat {
		return v.nextChat(), 0
	}
	if !v.started {
		return nil, 0
	}
	if msg := v.nextState(); msg != nil {
		return msg, 0
	}
	if v.olderReady {
		return v.nextOlder(), 0
	}
	if msg := v.nextUpdate(); msg != nil {
		return msg, 0
	}
	return v.nextText(now)
}

func (v *chatView) nextChat() protocol.ServerMessage {
	v.needChat = false
	v.started = true
	clear(v.phone)
	clear(v.changed)
	clear(v.growing)
	return protocol.Chat{Agent: v.agent, Items: v.show(v.sorted(v.rows)), Older: v.olderThan > 0}
}

func (v *chatView) nextOlder() protocol.ServerMessage {
	v.olderAsked, v.olderReady, v.olderUntil = false, false, nil
	page := map[string]*row{}
	for id := range v.olderPage {
		page[id] = v.rows[id]
	}
	clear(v.olderPage)
	return protocol.ChatOlder{Agent: v.agent, Items: v.show(v.sorted(page)), Older: v.olderThan > 0}
}

// nextState returns the chat state, the unsent text, the settings, or the
// commands if they changed, or nil.
func (v *chatView) nextState() protocol.ServerMessage {
	if !v.stateChanged || v.state == nil {
		return nil
	}
	st := v.state.chatState(v.agent, v.choices.Harness, v.unseen, v.gate)
	if v.sentState == nil || !reflect.DeepEqual(*v.sentState, st) {
		v.sentState = &st
		return st
	}
	// Always after the chatState of the same live state: when an edit ends,
	// the phone looks there whether the prompt left the queue.
	compose := v.state.compose(v.agent)
	if v.sentCompose == nil || !reflect.DeepEqual(*v.sentCompose, compose) {
		v.sentCompose = &compose
		return compose
	}
	settings := v.state.settings(v.agent, v.choices, v.handedMode, v.handedEffort)
	if v.sentSettings == nil || !reflect.DeepEqual(*v.sentSettings, settings) {
		v.sentSettings = &settings
		return settings
	}
	commands := v.state.commands(v.agent)
	if v.sentCommands == nil || !reflect.DeepEqual(*v.sentCommands, commands) {
		v.sentCommands = &commands
		return commands
	}
	v.stateChanged = false
	return nil
}

// nextUpdate returns the rows that changed, or nil. It sends whole items, so
// text that waited for its chatText goes with them.
func (v *chatView) nextUpdate() protocol.ServerMessage {
	msg := protocol.ChatUpdate{Agent: v.agent, Items: []protocol.Item{}}
	changed := map[string]*row{}
	for id := range v.changed {
		if r := v.rows[id]; r != nil {
			changed[id] = r
			continue
		}
		v.hide(id, &msg)
	}
	size := 0
	for _, r := range v.sorted(changed) {
		if size >= maxUpdateText {
			break
		}
		id := r.Item.ID
		delete(v.growing, id)
		it, ok := r.item(v.agent, v.log, v.index.title, v.index.toolImages.put)
		if !ok {
			v.hide(id, &msg)
			continue
		}
		delete(v.changed, id)
		if had, ok := v.phone[id]; ok && reflect.DeepEqual(had, it) {
			continue
		}
		v.phone[id] = it
		msg.Items = append(msg.Items, it)
		size += len(it.Text)
	}
	if len(msg.Items) == 0 && len(msg.Removed) == 0 {
		return nil
	}
	slices.Sort(msg.Removed)
	return msg
}

// hide takes an item from the phone if it has it.
func (v *chatView) hide(id string, msg *protocol.ChatUpdate) {
	delete(v.changed, id)
	delete(v.growing, id)
	if _, ok := v.phone[id]; ok {
		delete(v.phone, id)
		msg.Removed = append(msg.Removed, id)
	}
}

// nextText returns new text of one item, or the time until it can go out.
func (v *chatView) nextText(now time.Time) (protocol.ServerMessage, time.Duration) {
	for len(v.growing) > 0 {
		if wait := v.lastText.Add(textInterval).Sub(now); wait > 0 {
			return nil, wait
		}
		var id string
		for g := range v.growing {
			if id == "" || v.rows[g].Pos < v.rows[id].Pos {
				id = g
			}
		}
		delete(v.growing, id)
		it, ok := v.rows[id].item(v.agent, v.log, v.index.title, v.index.toolImages.put)
		had, known := v.phone[id]
		if !ok || (known && reflect.DeepEqual(had, it)) {
			continue
		}
		v.phone[id] = it
		v.lastText = now
		if !known || it.Cut {
			return protocol.ChatUpdate{Agent: v.agent, Items: []protocol.Item{it}}, 0
		}
		return protocol.ChatText{Agent: v.agent, Item: id, Offset: len(had.Text), Text: it.Text[len(had.Text):]}, 0
	}
	return nil, 0
}

func (v *chatView) sorted(rows map[string]*row) []*row {
	list := make([]*row, 0, len(rows))
	for _, r := range rows {
		list = append(list, r)
	}
	slices.SortFunc(list, func(a, b *row) int { return cmp.Compare(a.Pos, b.Pos) })
	return list
}

// show returns the items of rows, and notes that the phone has them.
func (v *chatView) show(rows []*row) []protocol.Item {
	items := []protocol.Item{}
	for _, r := range rows {
		if it, ok := r.item(v.agent, v.log, v.index.title, v.index.toolImages.put); ok {
			v.phone[it.ID] = it
			items = append(items, it)
		}
	}
	return items
}
