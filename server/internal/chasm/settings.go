package chasm

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"rekku/internal/protocol"
)

// modelsTimeout is how long the server waits for the models of a new agent.
// chasmd can start the agent's program to get them. It gives that program 15
// seconds to answer and 2 to end. Keep this shorter than the time that the
// phone waits for loadModels.
const modelsTimeout = 20 * time.Second

const (
	claudeHarness = "Claude"
	agyHarness    = "Agy"
)

// modeActions gives the name of each mode in Chasm's actions and in its index.
var modeActions = map[protocol.AgentMode]string{
	protocol.ModeDefault:     "Default",
	protocol.ModeAcceptEdits: "AcceptEdits",
	protocol.ModePlan:        "Plan",
	protocol.ModeAuto:        "Auto",
	protocol.ModeBypass:      "Bypass",
}

// harnessModes gives the modes of each harness, in the order of Chasm's menu.
var harnessModes = map[string][]protocol.AgentMode{
	claudeHarness: {protocol.ModeDefault, protocol.ModeAcceptEdits, protocol.ModePlan, protocol.ModeAuto, protocol.ModeBypass},
	agyHarness:    {protocol.ModeDefault, protocol.ModeAcceptEdits, protocol.ModePlan, protocol.ModeBypass},
}

const (
	bypass      = string(protocol.ModeBypass)
	defaultMode = string(protocol.ModeDefault)
)

// reportedMode converts a mode from the agent's own words.
func reportedMode(mode string) string {
	if mode == "bypassPermissions" {
		return bypass
	}
	return mode
}

// choices is the part of an agent's index row that is about its settings.
type choices struct {
	Harness string `json:"harness"`
	// Model, Mode, and Effort are what the owner chose. Chasm takes a mode or
	// an effort away when the agent gets it.
	Model  string  `json:"model"`
	Mode   variant `json:"mode"`
	Effort string  `json:"effort"`
	// Approvals is Ask, or Skip, which is absent in JSON. Only agy has it. It
	// takes the value only at its start, and RunApprovals is the value of the
	// running one if it is different.
	Approvals    variant  `json:"approvals"`
	RunApprovals variant  `json:"run_approvals"`
	Defaults     defaults `json:"defaults"`
}

// defaults is what an agent starts with when the owner chooses nothing. After
// the first run it has only the effort.
type defaults struct {
	AutoDisabled bool    `json:"auto_disabled"`
	Model        variant `json:"model"`
	Mode         variant `json:"mode"`
	Effort       variant `json:"effort"`
}

func presetValue(preset variant) string {
	var body struct {
		Value string `json:"value"`
	}
	_ = decode(preset.body, &body)
	return body.Value
}

func (c choices) chosenMode() string {
	for mode, name := range modeActions {
		if name == c.Mode.name {
			return string(mode)
		}
	}
	return ""
}

// handed is a choice that Chasm gave to the agent and took out of the index.
// reported is what the agent reported at that time. The choice is still to
// come until the agent reports something else.
type handed struct {
	value, reported string
}

// handOver returns the next handed when the index named before and now names
// next.
func (h handed) handOver(before, next, reported string) handed {
	switch {
	case next != "":
		return handed{}
	case before == "":
		return h
	case before == reported:
		return handed{}
	}
	return handed{before, reported}
}

// after returns h, or nothing if the agent reports something new.
func (h handed) after(reported string) handed {
	if h.reported != reported {
		return handed{}
	}
	return h
}

// settingOf returns a setting from what the agent reported and what the owner
// chose. A choice before the first report is what the agent starts with.
func settingOf(reported, chosen string) protocol.Setting {
	s := protocol.Setting{Now: cmp.Or(reported, chosen)}
	if chosen != s.Now {
		s.Next = chosen
	}
	return s
}

// settings returns the settings of the agent. mode and effort are the choices
// that Chasm gave to it.
func (l *live) settings(agent string, c choices, mode, effort handed) protocol.Settings {
	options := l.models()
	st := protocol.Settings{
		Agent:  agent,
		Model:  l.modelSetting(c, options),
		Mode:   l.modeSetting(c, mode),
		Models: modelsOf(options, presetValue(c.Defaults.Model)),
	}
	st.Effort = settingOf(l.State.Effort, cmp.Or(c.Effort, effort.value))
	if st.Effort.Next != "" {
		st.Effort.When = protocol.WhenNextTurn
	}
	if st.Effort.Now == "" {
		st.Effort.Now = cmp.Or(presetValue(c.Defaults.Effort), defaultEffort(st.Models, st.Model.Now))
	}
	for _, m := range harnessModes[c.Harness] {
		option := protocol.ModeOption{Mode: m}
		if m == protocol.ModeAuto {
			option.Off = l.autoOff(c)
		}
		st.Modes = append(st.Modes, option)
	}
	return st
}

func (l *live) models() []modelOption {
	if len(l.State.Models) == 0 {
		return l.Catalog.Models
	}
	return l.State.Models
}

// modelSetting needs no handed, because Chasm keeps the chosen model in the
// index.
func (l *live) modelSetting(c choices, options []modelOption) protocol.Setting {
	id := func(name string) string {
		if o := findModel(options, name); o != nil {
			return o.ID
		}
		return name
	}
	s := settingOf(id(l.State.Model), id(c.Model))
	if s.Now == "" {
		s.Now = id(presetValue(c.Defaults.Model))
	}
	// The agent reports its model a moment before its models. Until then, the
	// chosen name can be another name of the same model.
	if len(options) == 0 {
		s.Next = ""
	}
	if s.Next != "" {
		s.When = protocol.WhenNextTurn
	}
	return s
}

// modeSetting works as Chasm's app does (mode_view and mode_state in its
// chat/settings.rs).
func (l *live) modeSetting(c choices, given handed) protocol.Setting {
	chosen := cmp.Or(c.chosenMode(), given.value)
	s := settingOf(reportedMode(l.State.Mode), chosen)
	if s.Now == "" {
		s.Now = cmp.Or(reportedMode(presetValue(c.Defaults.Mode)), defaultMode)
	}
	running := l.State.Turn.name == "Running"
	when := protocol.WhenNextTurn
	switch c.Harness {
	case claudeHarness:
		if running {
			when = protocol.WhenSoon
		}
	case agyHarness:
		var restarts bool
		s, restarts = l.agyMode(c, s, chosen)
		switch {
		case restarts && running:
			when = protocol.WhenTurnEnd
		case restarts:
			when = protocol.WhenSoon
		}
	}
	if s.Next == s.Now {
		s.Next = ""
	}
	if s.Next != "" {
		s.When = when
	}
	return s
}

// agyMode returns the mode of an agy agent, and whether agy restarts for the
// next one. To skip approvals is the mode bypass, whatever agy itself reports.
func (l *live) agyMode(c choices, own protocol.Setting, chosen string) (s protocol.Setting, restarts bool) {
	mode := func(approvals variant, names ...string) string {
		if approvals.name != "Ask" {
			return bypass
		}
		for _, name := range names {
			if name != "" && name != bypass {
				return name
			}
		}
		return defaultMode
	}
	if l.State.Run.name == "Running" && c.RunApprovals.name != "" {
		return protocol.Setting{Now: mode(c.RunApprovals, own.Now), Next: mode(c.Approvals, own.Next, chosen)}, true
	}
	s.Now = mode(c.Approvals, own.Now)
	if s.Now != bypass && own.Next != bypass {
		s.Next = own.Next
	}
	return s, false
}

// autoOff says why the owner cannot choose the mode auto, in the words of
// Chasm's app.
func (l *live) autoOff(c choices) string {
	model := cmp.Or(c.Model, l.State.Model, "default")
	switch {
	case c.Defaults.AutoDisabled:
		return "Disabled by Claude settings"
	case slices.Contains(l.State.AutoUnsupported, model):
		return "Unavailable for this model"
	case l.State.AutoUnavailable != nil:
		return cmp.Or(oneLine(l.State.AutoUnavailable.Reason), "Unavailable now")
	}
	return ""
}

// modelOption is a model that the agent listed.
type modelOption struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Efforts       []string `json:"efforts"`
	Default       bool     `json:"default"`
	DefaultEffort string   `json:"default_effort"`
	// Resolved is the full ID of a model whose ID is an alias. The agent
	// reports a model by it.
	Resolved string `json:"resolved"`
}

// readableModels leaves out the models that the server could not read.
func readableModels(options []modelOption, log *onceLog) []modelOption {
	return slices.DeleteFunc(options, func(o modelOption) bool {
		if o.ID == "" {
			log.skip("model", "content")
		}
		return o.ID == ""
	})
}

// modelsOf converts the models. preset is the model that the settings of the
// agent name, or empty. It wins over the default of the agent.
func modelsOf(options []modelOption, preset string) []protocol.Model {
	standard := findModel(options, preset)
	if preset == "" {
		if i := slices.IndexFunc(options, func(o modelOption) bool { return o.Default }); i >= 0 {
			standard = &options[i]
		}
	}
	var list []protocol.Model
	for i := range options {
		o := &options[i]
		list = append(list, protocol.Model{
			Model:         o.ID,
			Name:          cmp.Or(o.Name, o.ID),
			Description:   strings.Join(strings.Fields(o.Description), " "),
			Efforts:       o.Efforts,
			DefaultEffort: o.DefaultEffort,
			Default:       o == standard,
		})
	}
	return list
}

// defaultEffort returns the effort that a model uses when the owner chooses
// none. An empty model means the default one.
func defaultEffort(models []protocol.Model, model string) string {
	for _, m := range models {
		if m.Model == model || model == "" && m.Default {
			return m.DefaultEffort
		}
	}
	return ""
}

// findModel returns the model that name stands for, or nil. It looks for the
// same things in the same order as ModelOption::find in Chasm.
func findModel(options []modelOption, name string) *modelOption {
	if name == "" {
		return nil
	}
	first := func(ok func(modelOption) bool) *modelOption {
		if i := slices.IndexFunc(options, ok); i >= 0 {
			return &options[i]
		}
		return nil
	}
	only := func(ok func(modelOption) bool) *modelOption {
		i := slices.IndexFunc(options, ok)
		if i < 0 || slices.ContainsFunc(options[i+1:], ok) {
			return nil
		}
		return &options[i]
	}
	full := canonicalModel(name)
	// "[1m]" after an ID is a larger context window of the same model.
	base, _, _ := strings.Cut(full, "[")
	return cmp.Or(
		first(func(o modelOption) bool { return o.ID == name }),
		first(func(o modelOption) bool { return o.Resolved == name || o.Resolved == full }),
		first(func(o modelOption) bool { return base != "" && o.Resolved == base }),
		only(func(o modelOption) bool { return strings.HasSuffix(o.ID, "/"+name) }),
		only(func(o modelOption) bool { return o.Name == name }),
	)
}

var cloudRegions = []string{"us", "eu", "apac", "au", "jp", "ca", "global"}

// canonicalModel returns the ID that Anthropic uses for a Claude model of a
// cloud provider, for example claude-opus-5-5 for
// us.anthropic.claude-opus-5-5-v1:0 and for claude-opus-5-5@20260101. It
// returns each other ID as it is.
func canonicalModel(id string) string {
	base, window := id, ""
	if i := strings.IndexByte(id, '['); i >= 0 {
		base, window = id[:i], id[i:]
	}
	rest := base
	if region, after, ok := strings.Cut(rest, "."); ok && slices.Contains(cloudRegions, region) && strings.HasPrefix(after, "anthropic.") {
		rest = after
	}
	if after, ok := strings.CutPrefix(rest, "anthropic."); ok {
		rest = after
	} else {
		rest = strings.TrimPrefix(rest, "anthropic/")
	}
	if model, date, ok := strings.Cut(rest, "@"); ok && isNumber(date) {
		rest = model
	}
	if i := strings.LastIndex(rest, "-v"); i >= 0 {
		if major, minor, ok := strings.Cut(rest[i+2:], ":"); ok && isNumber(major) && isNumber(minor) {
			rest = rest[:i]
		}
	}
	if !strings.HasPrefix(rest, "claude-") {
		return id
	}
	return rest + window
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// Models returns the models that a new agent can start with. An error for the
// phone is an *Error.
func (c *Client) Models(ctx context.Context, m protocol.LoadModels) (protocol.Models, error) {
	harness, err := harnessOf(m.Kind)
	if err != nil {
		return protocol.Models{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.modelsTimeout)
	defer cancel()
	result, err := c.fetch(ctx, func(id uint32) (json.RawMessage, error) {
		if err := c.connectedLocked(); err != nil {
			return nil, err
		}
		project, ok := c.index.projects[m.Project]
		if !ok {
			return nil, errUnknownProject
		}
		return FetchStartModels(id, harness, project.Root), nil
	})
	if err != nil {
		return protocol.Models{}, err
	}
	data, err := fetchedBody(result, "StartModels", modelsTexts, c.log)
	if err != nil {
		return protocol.Models{}, err
	}
	var body struct {
		Models  []modelOption `json:"models"`
		Default string        `json:"default"`
	}
	_ = decode(data, &body)
	return protocol.Models{Re: m.ID, Models: modelsOf(readableModels(body.Models, c.log), body.Default)}, nil
}

var modelsTexts = fetchTexts{
	failed:  "Chasm could not get the models.",
	gone:    "Chasm could not get the models.",
	refused: "The bridge to Chasm cannot read the models. Run `just chasm-bridge` on the Mac.",
}
