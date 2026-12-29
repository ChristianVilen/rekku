package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"rekku/internal/protocol"
)

const (
	maxChangedFiles = 1000
	maxTurns        = 50
	maxTurnTitle    = 200
	maxDiff         = 256 << 10
)

const (
	messageNoRepository = "This agent does not work in a git repository."
	messageTurnGone     = "This turn is not in the chat any more."
	messageNoChanges    = "Chasm could not read the changes."
)

var errNoRepository = &Error{Code: protocol.ErrorServer, Message: messageNoRepository}

func serverError(message string) *Error {
	return &Error{Code: protocol.ErrorServer, Message: message}
}

// Changes returns the files that changed in the worktree of an agent. An error
// for the phone is an *Error.
func (c *Client) Changes(ctx context.Context, m protocol.LoadChanges) (protocol.Changes, error) {
	result, err := c.fetchChanges(ctx, m.Agent, m.Scope, m.Turn, func(id uint32, what Comparison) json.RawMessage {
		return FetchChanges(id, what)
	})
	if errors.Is(err, errNoRepository) {
		return protocol.Changes{Re: m.ID, Message: messageNoRepository}, nil
	}
	if err != nil {
		return protocol.Changes{}, err
	}
	list, err := changesOf(result, c.log)
	list.Re = m.ID
	return list, err
}

// Diff returns the diff of one file of Changes. An error for the phone is an
// *Error.
func (c *Client) Diff(ctx context.Context, m protocol.LoadDiff) (protocol.Diff, error) {
	if m.Path == "" {
		return protocol.Diff{}, badMessage("The path of the file is missing.")
	}
	result, err := c.fetchChanges(ctx, m.Agent, m.Scope, m.Turn, func(id uint32, what Comparison) json.RawMessage {
		return FetchChangedFile(id, what, m.Path, m.OldPath)
	})
	if err != nil {
		return protocol.Diff{}, err
	}
	diff, err := diffOf(result, c.log)
	diff.Re = m.ID
	return diff, err
}

// fetchChanges checks the comparison of a request, and fetches what command
// asks for about it.
func (c *Client) fetchChanges(ctx context.Context, agent string, scope protocol.ChangeScope, turn string,
	command func(uint32, Comparison) json.RawMessage,
) (variant, error) {
	switch scope {
	case protocol.ScopeBranch, protocol.ScopeUncommitted:
		if turn != "" {
			return variant{}, badMessage("Only the scope turn has a turn.")
		}
	case protocol.ScopeTurn:
		if !ulid.MatchString(turn) {
			return variant{}, badMessage("The turn ID is not valid.")
		}
	default:
		return variant{}, badMessage("The scope is not branch, uncommitted, or turn.")
	}
	ctx, cancel := context.WithTimeout(ctx, c.answerTimeout)
	defer cancel()
	return c.fetch(ctx, func(id uint32) (json.RawMessage, error) {
		if err := c.readyLocked(agent); err != nil {
			return nil, err
		}
		at, ok := c.index.repositoryOf(agent)
		if !ok {
			return nil, errNoRepository
		}
		return command(id, Comparison{at.Project, at.Path, agent, scope, turn}), nil
	})
}

// repositoryOf returns the worktree of the agent if Chasm lists it and it is
// in a git repository.
func (x *index) repositoryOf(agent string) (worktreeKey, bool) {
	s, ok := x.sessions[agent]
	if !ok || !s.shownForChat() {
		return worktreeKey{}, false
	}
	c := x.cardFor(s, x.workspace.seats(), x.formerWorktrees())
	return c.key, c.listed && x.projects[c.key.Project].isRepository()
}

// fetchTexts is what the owner reads when a fetch fails.
type fetchTexts struct {
	failed string
	// gone is for something that Chasm does not have any more.
	gone string
	// refused is for a bridge that does not know the fetch.
	refused     string
	failedErr   *Error
	goneErr     *Error
	internalErr *Error
}

var changesTexts = fetchTexts{
	failed:  messageNoChanges,
	gone:    "This is not there any more. Load the changes again.",
	refused: "The bridge to Chasm cannot read the changes. Run `just chasm-bridge` on the Mac.",
}

// fetchedBody reads the body of a Fetched. It returns the content of the
// answer named want.
func fetchedBody(result variant, want string, texts fetchTexts, log *onceLog) (json.RawMessage, error) {
	failedErr := texts.failedErr
	if failedErr == nil {
		failedErr = serverError(texts.failed)
	}
	goneErr := texts.goneErr
	if goneErr == nil {
		goneErr = serverError(texts.gone)
	}
	switch result.name {
	case "Ok":
		var body variant
		_ = decode(result.body, &body)
		if body.name != want {
			log.skip("fetch", body.name)
			return nil, failedErr
		}
		return body.body, nil
	case "Err":
	default:
		return nil, unavailable("The connection to Chasm was lost.")
	}
	// The body is empty if the bridge could not read the command.
	if len(result.body) == 0 {
		return nil, unavailable(texts.refused)
	}
	var reason variant
	_ = decode(result.body, &reason)
	switch reason.name {
	case "NotFound":
		return nil, goneErr
	case "Superseded":
		// Chasm 0.1.8 does this only for its history.
		return nil, unavailable("Chasm took another request instead. Try again.")
	case "Internal":
		var internal struct {
			Message string `json:"message"`
		}
		_ = decode(reason.body, &internal)
		// The bridge's text for a fetch without a connection to chasmd.
		if internal.Message == "disconnected" {
			return nil, unavailable("The connection to Chasm was lost.")
		}
		if texts.internalErr != nil {
			return nil, texts.internalErr
		}
		return nil, serverError(cmp.Or(sentence(internal.Message), texts.failed))
	}
	log.skip("fetch error", reason.name)
	return nil, failedErr
}

var changeKinds = map[string]protocol.ChangeKind{
	"A": protocol.ChangeAdded,
	"M": protocol.ChangeModified,
	"D": protocol.ChangeDeleted,
	"R": protocol.ChangeRenamed,
	"C": protocol.ChangeCopied,
	"T": protocol.ChangeType,
}

type chasmChanges struct {
	Files       []json.RawMessage `json:"files"`
	Omitted     int               `json:"omitted"`
	Unavailable string            `json:"unavailable"`
	TurnGone    bool              `json:"turn_gone"`
	Turns       []json.RawMessage `json:"turns"`
}

func changesOf(result variant, log *onceLog) (protocol.Changes, error) {
	data, err := fetchedBody(result, "Changes", changesTexts, log)
	if err != nil {
		return protocol.Changes{}, err
	}
	var body struct {
		Changes *chasmChanges `json:"changes"`
	}
	if decode(data, &body) != nil || body.Changes == nil {
		log.skip("fetch", "Changes")
		return protocol.Changes{}, serverError(messageNoChanges)
	}
	from := body.Changes
	list := protocol.Changes{Message: sentence(from.Unavailable)}
	if from.TurnGone {
		list.Message = messageTurnGone
	}
	for _, data := range from.Files {
		var f struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Status  string `json:"status"`
			// Lines is absent for a binary file.
			Lines *[2]int `json:"lines"`
		}
		if decode(data, &f) != nil || f.Path == "" {
			log.skip("changed file", "content")
			continue
		}
		file := protocol.ChangedFile{
			Path: f.Path, OldPath: f.OldPath,
			Change: cmp.Or(changeKinds[f.Status], protocol.ChangeModified),
			Binary: f.Lines == nil,
		}
		if f.Lines != nil {
			file.Added, file.Deleted = f.Lines[0], f.Lines[1]
		}
		list.Files = append(list.Files, file)
	}
	slices.SortFunc(list.Files, func(a, b protocol.ChangedFile) int { return cmp.Compare(a.Path, b.Path) })
	list.More = from.Omitted
	if over := len(list.Files) - maxChangedFiles; over > 0 {
		list.Files = list.Files[:maxChangedFiles]
		list.More += over
	}
	for _, data := range from.Turns {
		var t struct {
			Prompt string `json:"prompt"`
			Title  string `json:"title"`
			AtMs   int64  `json:"at_ms"`
		}
		if decode(data, &t) != nil || t.Prompt == "" {
			log.skip("turn", "content")
			continue
		}
		title := cutRunes(strings.Join(strings.Fields(t.Title), " "), maxTurnTitle)
		list.Turns = append(list.Turns, protocol.ChangeTurn{Turn: t.Prompt, Title: title, At: seconds(t.AtMs)})
		if len(list.Turns) == maxTurns {
			break
		}
	}
	return list, nil
}

func diffOf(result variant, log *onceLog) (protocol.Diff, error) {
	data, err := fetchedBody(result, "ChangedFile", changesTexts, log)
	if err != nil {
		return protocol.Diff{}, err
	}
	var body struct {
		Patch variant `json:"patch"`
	}
	_ = decode(data, &body)
	switch body.Patch.name {
	case "Hunks":
		var patch struct {
			Hunks     []hunk `json:"hunks"`
			Truncated bool   `json:"truncated"`
		}
		if decode(body.Patch.body, &patch) != nil {
			log.skip("fetch", "Hunks")
			return protocol.Diff{}, serverError(messageNoChanges)
		}
		text, cut := cutDiff(patchText(patch.Hunks))
		return protocol.Diff{State: protocol.DiffText, Text: text, Cut: cut || patch.Truncated}, nil
	case "Binary":
		return protocol.Diff{State: protocol.DiffBinary}, nil
	case "TooLarge":
		return protocol.Diff{State: protocol.DiffTooLarge}, nil
	case "Unchanged":
		return protocol.Diff{State: protocol.DiffUnchanged}, nil
	}
	log.skip("file patch", body.Patch.name)
	return protocol.Diff{State: protocol.DiffTooLarge}, nil
}

// cutDiff returns the start of a diff, at most maxDiff bytes. It cuts at the
// end of a line, but inside the first line of the file if that alone is too
// long, so that the phone does not get only a line "@@".
func cutDiff(text string) (string, bool) {
	start, cut := cutText(text, maxDiff)
	if !cut {
		return text, false
	}
	if end := strings.LastIndexByte(start, '\n'); end > strings.IndexByte(start, '\n') {
		return start[:end+1], true
	}
	return start, true
}
