package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"rekku/internal/protocol"
)

// The texts of a search and of a past chat are private. Nothing in this file
// may put them into a log or into an error.

const (
	// Chasm gives at most 100 results. It also counts those of agents that
	// Rekku does not show.
	searchLimit = 100
	maxResults  = 50
	maxSnippet  = 400
	// maxQuery, maxFinds, and maxFindText limit what the phone sends.
	maxQuery    = 1 << 10
	maxFinds    = 10
	maxFindText = 1 << 10

	historyPage = 50
	// maxHistoryItems and maxPageText limit one answer. With until, Chasm can
	// give more than 4 MB, which is the limit of the phone's socket.
	maxHistoryItems = 500
	maxPageText     = 512 << 10

	// promptPage is small enough for a message: Chasm gives at most 400
	// characters of each prompt.
	promptPage = 200
	// chasmPrompts is the most prompts that Chasm lists.
	chasmPrompts = 4000

	// historyTries is how many times a request goes out that Chasm dropped for
	// a later one.
	historyTries = 5
)

var (
	errUnknownChat    = &Error{Code: protocol.ErrorUnknownChat, Message: "Chasm does not have this past chat any more."}
	errUnknownMessage = &Error{Code: protocol.ErrorUnknownItem, Message: "The chat does not have this message any more."}
	errReplaced       = outdated("A newer search replaced this one.")
	errHistory        = serverError("Chasm could not read the past chats.")
	errChatID         = badMessage("The ID of the past chat is not valid.")
	errFolderGone     = &Error{Code: protocol.ErrorRejected, Message: "The folder of this chat is not on the Mac any more."}
)

// With internalErr, Chasm's own text, which can have the query, goes nowhere.
var historyTexts = fetchTexts{
	refused:     "The bridge to Chasm cannot read the past chats. Run `just chasm-bridge` on the Mac.",
	failedErr:   errHistory,
	goneErr:     errUnknownChat,
	internalErr: errHistory,
}

var findTexts = fetchTexts{
	refused:     historyTexts.refused,
	failedErr:   errHistory,
	goneErr:     errUnknownMessage,
	internalErr: errHistory,
}

var errPrompts = serverError("Chasm could not list the prompts.")

var promptTexts = fetchTexts{
	refused:     "The bridge to Chasm cannot list the prompts. Run `just chasm-bridge` on the Mac.",
	failedErr:   errPrompts,
	goneErr:     errPrompts,
	internalErr: errPrompts,
}

// PastChat names a session in Chasm's history. The phone gets it as
// "kind:native".
type PastChat struct {
	Harness string `json:"harness"`
	// Native is the ID that the agent's own program gave the session.
	Native string `json:"native_id"`
}

// nativeID has no slash and no dot, so that it can never be a path.
var nativeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (p PastChat) String() string {
	return string(harnessKinds[p.Harness]) + ":" + p.Native
}

func parsePastChat(s string) (PastChat, error) {
	kind, native, _ := strings.Cut(s, ":")
	harness, err := harnessOf(protocol.AgentKind(kind))
	if err != nil || !nativeID.MatchString(native) {
		return PastChat{}, errChatID
	}
	return PastChat{harness, native}, nil
}

// fetchHistory asks for something of Chasm's history. Chasm answers only the
// latest such request of a connection, and all phones share one connection. So
// only one request runs at a time.
func (c *Client) fetchHistory(ctx context.Context, want string, texts fetchTexts, command func(id uint32) (json.RawMessage, error)) (json.RawMessage, error) {
	select {
	case c.historyTurn <- struct{}{}:
		defer func() { <-c.historyTurn }()
	case <-ctx.Done():
		return nil, unavailable("Chasm did not answer in time.")
	}
	for range historyTries {
		result, err := c.fetch(ctx, command)
		if err != nil {
			return nil, err
		}
		if !isSuperseded(result) {
			return fetchedBody(result, want, texts, c.log)
		}
	}
	return nil, unavailable("Chasm is busy with other searches. Try again.")
}

func isSuperseded(result variant) bool {
	var reason variant
	if result.name == "Err" {
		_ = decode(result.body, &reason)
	}
	return reason.name == "Superseded"
}

// Searcher runs the searches of one phone. A new search replaces the one
// before, also if that one still waits for the search of another phone.
type Searcher struct {
	client *Client

	mu     sync.Mutex
	cancel context.CancelCauseFunc // ends the last search
}

func (c *Client) NewSearcher() *Searcher {
	return &Searcher{client: c, cancel: func(error) {}}
}

// Begin ends the last search, and returns the function that runs the new one.
// The caller must run it. An error for the phone is an *Error.
func (s *Searcher) Begin(ctx context.Context, m protocol.Search) func() (protocol.SearchResults, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	s.mu.Lock()
	s.cancel(errReplaced)
	s.cancel = cancel
	s.mu.Unlock()
	return func() (protocol.SearchResults, error) {
		defer cancel(nil)
		results, err := s.client.search(ctx, m)
		if err != nil && context.Cause(ctx) == errReplaced {
			err = errReplaced
		}
		return results, err
	}
}

func (c *Client) search(ctx context.Context, m protocol.Search) (protocol.SearchResults, error) {
	if len(m.Query) > maxQuery {
		return protocol.SearchResults{}, badMessage("The search text is too long.")
	}
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	data, err := c.fetchHistory(ctx, "SearchHistory", historyTexts, func(id uint32) (json.RawMessage, error) {
		return FetchSearch(id, m.Query, searchLimit), c.connectedLocked()
	})
	if err != nil {
		return protocol.SearchResults{}, err
	}
	var body struct {
		Hits     []json.RawMessage `json:"hits"`
		Indexing bool              `json:"indexing"`
	}
	_ = decode(data, &body)
	home, _ := os.UserHomeDir()
	results := protocol.SearchResults{Re: m.ID, Results: []protocol.SearchResult{}, Indexing: body.Indexing}
	var folders []string
	c.mu.Lock()
	for _, data := range body.Hits {
		if h, ok := newHistoryHit(data, c.log); ok && len(results.Results) < maxResults {
			results.Results = append(results.Results, c.index.searchResult(h, home))
			folders = append(folders, h.Cwd)
		}
	}
	c.mu.Unlock()
	// Not under the lock, because a disk can be slow.
	for i := range results.Results {
		r := &results.Results[i]
		r.CanContinue = r.CanContinue && isFolder(folders[i])
	}
	return results, nil
}

// historyHit is one session of Chasm's history.
type historyHit struct {
	PastChat
	Title        string            `json:"title"`
	TitleMatches []json.RawMessage `json:"title_matches"`
	Cwd          string            `json:"cwd"`
	LastMs       int64             `json:"last_ms"`
	Profile      string            `json:"profile"`
	// Session is the agent that has the session now, and Archived the archived
	// one that had it.
	Session  string `json:"session"`
	Archived string `json:"archived"`
	Snippet  *struct {
		User    bool              `json:"user"`
		Text    string            `json:"text"`
		Matches []json.RawMessage `json:"matches"`
		Message *int64            `json:"message"`
		Find    []string          `json:"find"`
	} `json:"snippet"`
}

// newHistoryHit decodes a session of the history. It reports false for one that
// it cannot read, and for one of a program that Rekku does not show.
func newHistoryHit(data json.RawMessage, log *onceLog) (historyHit, bool) {
	var h historyHit
	if decode(data, &h) != nil || h.Harness == "" || !nativeID.MatchString(h.Native) {
		log.skip("past chat", h.Harness)
		return h, false
	}
	_, known := harnessKinds[h.Harness]
	return h, known
}

// searchResult converts a hit. CanContinue is true if only a look at the folder
// is missing.
func (x *index) searchResult(h historyHit, home string) protocol.SearchResult {
	r := protocol.SearchResult{
		Chat: h.String(), Kind: harnessKinds[h.Harness], Title: cutRunes(h.Title, maxTitle),
		At: seconds(h.LastMs), Place: x.place(h.Cwd, home), Profile: x.profileOf(h.Profile),
	}
	r.TitleMatches = matchesOf(r.Title, h.TitleMatches)
	r.State, r.Agent = x.pastChatState(h)
	// A past chat with an agent is one that Rekku does not show.
	r.CanContinue = r.State == protocol.PastChatPast && !h.hasAgent()
	if h.Snippet == nil || h.Snippet.Text == "" {
		return r
	}
	s := protocol.Snippet{Text: cutRunes(h.Snippet.Text, maxSnippet), By: protocol.ByReply, Message: h.Snippet.Message}
	if h.Snippet.User {
		s.By = protocol.ByPrompt
	}
	s.Matches = matchesOf(s.Text, h.Snippet.Matches)
	for _, text := range h.Snippet.Find {
		if text, _ = cutText(text, maxFindText); text != "" && len(s.Find) < maxFinds {
			s.Find = append(s.Find, text)
		}
	}
	r.Snippet = &s
	return r
}

func (h historyHit) hasAgent() bool { return h.Session != "" || h.Archived != "" }

// pastChatState compares a hit with the agents of now, which can be newer than
// the history.
func (x *index) pastChatState(h historyHit) (protocol.PastChatState, string) {
	agent := cmp.Or(h.Session, h.Archived)
	switch {
	case x.has(agent):
		return protocol.PastChatOpen, agent
	case x.hasOrArchived(agent):
		return protocol.PastChatArchived, agent
	}
	return protocol.PastChatPast, ""
}

// place says where a chat ran, as the search of the Mac app does.
func (x *index) place(cwd, home string) string {
	if cwd == "" {
		return ""
	}
	var at *worktree
	for _, w := range x.worktrees {
		inside := x.projects[w.Project].isRepository() && strings.HasPrefix(cwd, w.Path+"/")
		if (cwd == w.Path || inside) && (at == nil || len(w.Path) > len(at.Path)) {
			at = &w
		}
	}
	if at != nil {
		project := x.projects[at.Project]
		place := cmp.Or(project.displayName(), baseName(at.Path))
		if project.isRepository() {
			place += " › " + cmp.Or(at.Branch, baseName(at.Path))
		}
		if rest := strings.TrimPrefix(cwd[len(at.Path):], "/"); rest != "" {
			place += " · " + rest
		}
		return place
	}
	if rest, ok := strings.CutPrefix(cwd, home); ok && home != "" && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return cwd
}

// matchesOf reads byte ranges of text. It leaves out one that the phone could
// not use.
func matchesOf(text string, pairs []json.RawMessage) [][2]int {
	boundary := func(i int) bool { return i == len(text) || utf8.RuneStart(text[i]) }
	var matches [][2]int
	for _, data := range pairs {
		var pair []int
		if json.Unmarshal(data, &pair) != nil || len(pair) != 2 {
			continue
		}
		start, end := pair[0], pair[1]
		if start >= 0 && start < end && end <= len(text) && boundary(start) && boundary(end) {
			matches = append(matches, [2]int{start, end})
		}
	}
	return matches
}

func isFolder(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// History returns messages of a past chat. An error for the phone is an *Error.
func (c *Client) History(ctx context.Context, m protocol.LoadHistory) (protocol.History, error) {
	past, err := parsePastChat(m.Chat)
	if err != nil {
		return protocol.History{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	before := m.Before
	for {
		data, err := c.fetchHistory(ctx, "HistoryMessages", historyTexts, func(id uint32) (json.RawMessage, error) {
			return FetchHistoryMessages(id, past, before, historyPage, m.Until), c.connectedLocked()
		})
		if err != nil {
			return protocol.History{}, err
		}
		var body struct {
			Messages []json.RawMessage `json:"messages"`
			Earlier  bool              `json:"earlier"`
		}
		_ = decode(data, &body)
		items, first := c.historyItems(body.Messages)
		if len(items) > 0 || !body.Earlier || first == nil || before != nil && *first >= *before {
			items, cut := newestItems(items)
			return protocol.History{Re: m.ID, Items: items, Older: body.Earlier || cut}, nil
		}
		// The page has only messages that Rekku does not show.
		before = first
	}
}

// historyItems converts messages of a past chat, and returns the ID of the
// first one, also if it is not in the items.
func (c *Client) historyItems(messages []json.RawMessage) (items []protocol.Item, first *int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items = []protocol.Item{}
	for _, data := range messages {
		var msg struct {
			ID   *int64 `json:"id"`
			User bool   `json:"user"`
			AtMs int64  `json:"at_ms"`
			Text string `json:"text"`
			Tool *struct {
				Tool  string          `json:"tool"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"tool"`
			Notice variant `json:"notice"`
		}
		if decode(data, &msg) != nil || msg.ID == nil {
			c.log.skip("past message", "content")
			continue
		}
		if first == nil {
			first = msg.ID
		}
		it := protocol.Item{
			ID: strconv.FormatInt(*msg.ID, 10), Pos: *msg.ID, At: seconds(msg.AtMs), State: protocol.StateComplete,
		}
		switch {
		case msg.Tool != nil:
			it.Kind = protocol.ItemTool
			it.Text = newToolCall(msg.Tool.Tool, msg.Tool.Name, msg.Tool.Input).summary(it.State)
		case msg.Notice.name != "":
			text, _, ok := noticeText(msg.Notice, c.index.title)
			if !ok {
				c.log.skip("notice", msg.Notice.name)
				continue
			}
			it.Kind, it.Text = protocol.ItemNotice, text
		case msg.Text == "":
			continue
		default:
			it.Kind = protocol.ItemReply
			if msg.User {
				it.Kind = protocol.ItemPrompt
			}
			it.Text, it.Cut = cutText(msg.Text, maxItemText)
			// Chasm cuts a text at 32 KiB and at the end of a character, and
			// does not say so.
			it.Cut = it.Cut || len(msg.Text) > maxItemText-utf8.UTFMax
		}
		items = append(items, it)
	}
	return items, first
}

// newestItems returns the end of items that fits into one message, and whether
// something is left out.
func newestItems(items []protocol.Item) ([]protocol.Item, bool) {
	size := 0
	for i, it := range slices.Backward(items) {
		size += len(it.Text)
		if size > maxPageText || len(items)-i > maxHistoryItems {
			return items[i+1:], true
		}
	}
	return items, false
}

// Prompts lists the owner's prompts in a chat. An error for the phone is an
// *Error.
func (c *Client) Prompts(ctx context.Context, m protocol.LoadPrompts) (protocol.Prompts, error) {
	before := int64(math.MaxInt64)
	if m.Before != nil {
		before = *m.Before
	}
	if before < 0 {
		return protocol.Prompts{}, badMessage("The position is not valid.")
	}
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	result, err := c.fetch(ctx, func(id uint32) (json.RawMessage, error) {
		return FetchSessionPrompts(id, m.Agent, before), c.readyLocked(m.Agent)
	})
	if err != nil {
		return protocol.Prompts{}, err
	}
	data, err := fetchedBody(result, "SessionPrompts", promptTexts, c.log)
	if err != nil {
		return protocol.Prompts{}, err
	}
	var body struct {
		Prompts []json.RawMessage `json:"prompts"`
	}
	_ = decode(data, &body)
	list := protocol.Prompts{Re: m.ID, Prompts: []protocol.SentPrompt{}}
	for _, data := range body.Prompts {
		var p struct {
			ID          string    `json:"id"`
			Pos         int64     `json:"pos"`
			Text        string    `json:"text"`
			AtMs        int64     `json:"at_ms"`
			Attachments []variant `json:"attachments"`
		}
		if decode(data, &p) != nil || p.ID == "" {
			c.log.skip("prompt", "content")
			continue
		}
		if sentThroughChasm(p.Text) {
			continue
		}
		sent := protocol.SentPrompt{Item: p.ID, Pos: p.Pos, At: seconds(p.AtMs)}
		sent.Text, sent.Images = promptContent(p.Text, p.Attachments)
		list.Prompts = append(list.Prompts, sent)
	}
	list.Older = len(body.Prompts) >= chasmPrompts && len(list.Prompts) > 0
	if over := len(list.Prompts) - promptPage; over > 0 {
		list.Prompts, list.Older = list.Prompts[over:], true
	}
	return list, nil
}

// sentThroughChasm reports whether another agent sent the prompt, or Chasm sent
// it as a report on one. Chasm's list of prompts does not say who sent them, but
// these prompts begin with a line that tells it to the agent.
func sentThroughChasm(prompt string) bool {
	header, _, _ := strings.Cut(prompt, "\n")
	return (strings.HasPrefix(header, "[Message from agent ") || strings.HasPrefix(header, "[Agent ")) &&
		strings.Contains(header, ", sent through chasm.")
}

func checkFind(find []string) error {
	if len(find) > maxFinds || slices.ContainsFunc(find, func(s string) bool { return len(s) > maxFindText }) {
		return badMessage("The text to find is too long.")
	}
	return nil
}

// FindMessage returns the chat item of a message of a search result. An error
// for the phone is an *Error.
func (c *Client) FindMessage(ctx context.Context, m protocol.FindMessage) (protocol.Found, error) {
	past, err := parsePastChat(m.Chat)
	if err == nil {
		err = checkFind(m.Find)
	}
	if err != nil {
		return protocol.Found{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	data, err := c.fetchHistory(ctx, "FindMessage", findTexts, func(id uint32) (json.RawMessage, error) {
		return FetchFindMessage(id, m.Agent, past, m.Message, m.Find), c.readyLocked(m.Agent)
	})
	if err != nil {
		return protocol.Found{}, err
	}
	var at struct {
		Item string `json:"item"`
		Pos  int64  `json:"pos"`
	}
	if decode(data, &at) != nil || at.Item == "" {
		c.log.skip("fetch", "FindMessage")
		return protocol.Found{}, errHistory
	}
	return protocol.Found{Re: m.ID, Item: at.Item, Pos: at.Pos}, nil
}

// continuePast looks a past chat up in the history. It returns the agent that
// already has the chat, or the action that starts one.
func (c *Client) continuePast(ctx context.Context, past PastChat) (agent string, payload json.RawMessage, err error) {
	data, err := c.fetchHistory(ctx, "HistorySession", historyTexts, func(id uint32) (json.RawMessage, error) {
		return FetchHistorySession(id, past), c.connectedLocked()
	})
	if err != nil {
		return "", nil, err
	}
	var body struct {
		Hit json.RawMessage `json:"hit"`
	}
	_ = decode(data, &body)
	h, ok := newHistoryHit(body.Hit, c.log)
	if !ok || h.PastChat != past {
		return "", nil, errHistory
	}
	c.mu.Lock()
	state, agent := c.index.pastChatState(h)
	c.mu.Unlock()
	switch {
	case state == protocol.PastChatOpen:
		return agent, nil, nil
	case state == protocol.PastChatArchived:
		return "", nil, outdated("This chat is archived. Restore it instead.")
	case h.hasAgent():
		return "", nil, &Error{Code: protocol.ErrorRejected, Message: "This chat is open on the Mac, where Rekku cannot show it."}
	case h.Cwd == "":
		return "", nil, &Error{Code: protocol.ErrorRejected, Message: "Chasm does not know the folder of this chat."}
	case !isFolder(h.Cwd):
		return "", nil, errFolderGone
	}
	return "", ResumeSession(past, h.Cwd), nil
}
