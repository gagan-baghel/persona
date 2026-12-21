package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// BlockedHerdrSessionsKey is the persona_settings key for per-machine blocked named herdr sessions.
	BlockedHerdrSessionsKey = "agents.blocked_herdr_sessions"
	// HiddenAgentDirsKey is the persona_settings key for per-machine hidden/blocked Agent folder rules.
	HiddenAgentDirsKey = "agents.hidden_dirs"
)

// BlockedHerdrSessionsEntry returns the catalog descriptor for agents.blocked_herdr_sessions.
func BlockedHerdrSessionsEntry() assistantwire.Setting {
	return assistantwire.Setting{
		Key:     BlockedHerdrSessionsKey,
		Title:   i18n.T(i18n.Default, "assistant-herdr_sessions.title"),
		Actions: []string{"get", "add", "remove"},
		About: "per machine, named herdr sessions (`herdr --session <name>`) kept out of Persona: " +
			"their panes, workspaces, hooks, permission cards, live processes and remembered transcripts do not appear in Persona, " +
			"while herdr itself keeps running. The default server and persona-* sessions are never configurable here. " +
			"get lists each machine's blocked sessions and detected named sessions",
		Value: `add: {"machine": machine id, "session": named herdr session, e.g. "agent"}; remove: "<machine id>:<session>"`,
	}
}

// HiddenAgentDirsEntry returns the catalog descriptor for agents.hidden_dirs.
func HiddenAgentDirsEntry() assistantwire.Setting {
	return assistantwire.Setting{
		Key:     HiddenAgentDirsKey,
		Title:   i18n.T(i18n.Default, "assistant-hidden_dirs.title"),
		Actions: []string{"get", "add", "remove"},
		About: "per machine, folders whose Agent sessions (every runtime) Persona blocks or hides. block (the default for a new rule): " +
			"the computer collects nothing of them, so no app, list, count, notification, Inbox item or your view has them, and their " +
			"permission / question requests are left to the agent's own interface. hide: they stay collected but are left out of Agents and your view " +
			"(agents_list, snapshots, tasks, notifications); active supervised tasks stay visible. A rule switched off keeps its place and does nothing. " +
			"get lists each machine's rules, their action, and how many of its listed sessions each matches now (a blocking rule's are 0 " +
			"once that computer's node keeps them out; an older node's are only hidden)",
		Value: `add: {"machine": machine id, "pattern": a path or glob starting with / or ~/ (~ is that machine's home) or, on Windows, with a ` +
			`drive or share (C:\…, \\server\share\…), or a folder name glob ` +
			`starting with *, e.g. "~/.automation/workspaces/*", "action": "block" (default for a new rule) or "hide" (an existing rule keeps ` +
			`its action unless given), "enabled": true (default) or false to switch an existing rule off}; remove: "<machine id>:<pattern>"`,
	}
}

// FormatBlockedHerdrMachine formats one machine's blocked and detected named herdr sessions for get.
func FormatBlockedHerdrMachine(id, name string, st proto.HerdrSessionsState) string {
	var b strings.Builder
	blocked := strings.Join(st.Blocked, ", ")
	if blocked == "" {
		blocked = "none"
	}
	fmt.Fprintf(&b, "%s (%s): blocked %s\n", id, name, blocked)
	for _, hs := range st.Sessions {
		state := "listed"
		if hs.Blocked {
			state = "blocked"
		}
		run := "stopped"
		if hs.Running {
			run = "running"
		}
		fmt.Fprintf(&b, "  - %s (%s, %s)\n", hs.Name, run, state)
	}
	return b.String()
}

// ParseBlockedHerdrInput decodes an add/remove payload for agents.blocked_herdr_sessions.
func ParseBlockedHerdrInput(action string, v json.RawMessage) (machine, rawSession string, err error) {
	switch action {
	case "add":
		var a struct {
			Machine string `json:"machine"`
			Session string `json:"session"`
		}
		if err := json.Unmarshal(v, &a); err != nil {
			return "", "", errors.New(`value must be {"machine", "session"}`)
		}
		return a.Machine, a.Session, nil
	case "remove":
		var id string
		if err := json.Unmarshal(v, &id); err != nil {
			return "", "", errors.New(`remove takes "<machine id>:<session>"`)
		}
		var ok bool
		if machine, rawSession, ok = strings.Cut(id, ":"); !ok {
			return "", "", fmt.Errorf(`remove takes "<machine id>:<session>", got %q`, id)
		}
		return machine, rawSession, nil
	default:
		return "", "", fmt.Errorf("unsupported action %q", action)
	}
}

// AgentRulePlan is one validated change to a machine's Agent rules (agents.blocked_herdr_sessions, whose list is
// []string, or agents.hidden_dirs, []proto.HiddenAgentDir): the card, the edit, and the reversible audit's metadata. A
// plan whose Noop is not "" changes nothing.
type AgentRulePlan[T any] struct {
	noop, summary, cardKey, applied string
	args                            i18n.Args
	before, after, restoreArgs      json.RawMessage
	edit, checkedEdit               func(T) (T, error)
}

func (p *AgentRulePlan[T]) Noop() string                 { return p.noop }
func (p *AgentRulePlan[T]) Summary() string              { return p.summary }
func (p *AgentRulePlan[T]) CardText(l i18n.Lang) string  { return i18n.T(l, p.cardKey, p.args) }
func (p *AgentRulePlan[T]) Applied() string              { return p.applied }
func (p *AgentRulePlan[T]) Before() json.RawMessage      { return p.before }
func (p *AgentRulePlan[T]) After() json.RawMessage       { return p.after }
func (p *AgentRulePlan[T]) RestoreArgs() json.RawMessage { return p.restoreArgs }

// Edit makes the change on the rules as they are now, keeping a change made meanwhile.
func (p *AgentRulePlan[T]) Edit(now T) (T, error) { return p.edit(now) }

// CheckedEdit makes the change only if the rules still read as they did when the plan was made, else ErrStale.
func (p *AgentRulePlan[T]) CheckedEdit(now T) (T, error) { return p.checkedEdit(now) }

// PlanBlockedHerdrChange builds the change plan for blocking or unblocking one named herdr session.
func PlanBlockedHerdrChange(action, machineID, machineName, session string, blocked []string) (*AgentRulePlan[[]string], error) {
	listed := slices.Contains(blocked, session)
	if machineName == "" || machineName == machineID {
		machineName = ShortApprovalID(machineID)
	}
	args := i18n.Args{"machine": machineName, "session": session}
	switch action {
	case "add":
		if listed {
			return &AgentRulePlan[[]string]{noop: session + " is already blocked on " + machineID + "."}, nil
		}
		restore, _ := json.Marshal(map[string]any{"action": "remove", "key": BlockedHerdrSessionsKey, "value": machineID + ":" + session})
		return &AgentRulePlan[[]string]{
			summary:     "Block named herdr session " + session + " on " + machineID,
			cardKey:     "assistant-herdr_sessions.block",
			args:        args,
			applied:     "Blocked named herdr session " + session + " on " + machineID + ". Use remove with \"" + machineID + ":" + session + "\" to undo.",
			before:      json.RawMessage("false"),
			after:       json.RawMessage("true"),
			restoreArgs: restore,
			edit: func(now []string) ([]string, error) {
				if slices.Contains(now, session) {
					return now, nil
				}
				return append(now, session), nil
			},
			checkedEdit: func(now []string) ([]string, error) {
				if slices.Contains(now, session) {
					return nil, fmt.Errorf("%w: agents.blocked_herdr_sessions changed concurrently", approvalops.ErrStale)
				}
				return append(now, session), nil
			},
		}, nil
	case "remove":
		if !listed {
			return nil, fmt.Errorf("%s is not blocked on %s (get lists the blocked sessions)", session, machineID)
		}
		restore, _ := json.Marshal(map[string]any{"action": "add", "key": BlockedHerdrSessionsKey, "value": map[string]any{"machine": machineID, "session": session}})
		return &AgentRulePlan[[]string]{
			summary:     "Unblock named herdr session " + session + " on " + machineID,
			cardKey:     "assistant-herdr_sessions.unblock",
			args:        args,
			applied:     "Unblocked named herdr session " + session + " on " + machineID + ".",
			before:      json.RawMessage("true"),
			after:       json.RawMessage("false"),
			restoreArgs: restore,
			edit: func(now []string) ([]string, error) {
				return slices.DeleteFunc(now, func(x string) bool { return x == session }), nil
			},
			checkedEdit: func(now []string) ([]string, error) {
				if !slices.Contains(now, session) {
					return nil, fmt.Errorf("%w: agents.blocked_herdr_sessions changed concurrently", approvalops.ErrStale)
				}
				return slices.DeleteFunc(now, func(x string) bool { return x == session }), nil
			},
		}, nil
	}
	return nil, nil
}

// HiddenAgentDirInput is the decoded payload for agents.hidden_dirs add/remove.
type HiddenAgentDirInput struct {
	machine    string
	pattern    string
	ruleAction string // "" leaves an existing rule's, a new one blocks
	enabled    bool
}

func (in HiddenAgentDirInput) Machine() string { return in.machine }
func (in HiddenAgentDirInput) Pattern() string { return in.pattern }

// ParseHiddenAgentDirInput decodes an add/remove payload for agents.hidden_dirs.
func ParseHiddenAgentDirInput(action string, v json.RawMessage) (HiddenAgentDirInput, error) {
	in := HiddenAgentDirInput{enabled: true}
	switch action {
	case "add":
		var a struct {
			Machine string `json:"machine"`
			Pattern string `json:"pattern"`
			Enabled *bool  `json:"enabled"`
			Action  string `json:"action"`
		}
		if err := json.Unmarshal(v, &a); err != nil {
			return HiddenAgentDirInput{}, errors.New(`value must be {"machine", "pattern", "action"?, "enabled"?}`)
		}
		in.machine, in.pattern, in.ruleAction = a.Machine, a.Pattern, strings.TrimSpace(a.Action)
		if in.ruleAction != "" && in.ruleAction != proto.AgentDirBlock && in.ruleAction != proto.AgentDirHide {
			return HiddenAgentDirInput{}, fmt.Errorf(`action must be %q or %q, not %q`, proto.AgentDirBlock, proto.AgentDirHide, a.Action)
		}
		if a.Enabled != nil {
			in.enabled = *a.Enabled
		}
	case "remove":
		var id string
		if err := json.Unmarshal(v, &id); err != nil {
			return HiddenAgentDirInput{}, errors.New(`remove takes "<machine id>:<pattern>"`)
		}
		var ok bool
		if in.machine, in.pattern, ok = strings.Cut(id, ":"); !ok {
			return HiddenAgentDirInput{}, fmt.Errorf(`remove takes "<machine id>:<pattern>", got %q`, id)
		}
	}
	return in, nil
}

// PlanHiddenAgentDirChange computes the rule edit, card metadata, and reversible snapshot for agents.hidden_dirs.
func PlanHiddenAgentDirChange(action, machineID, machineName, pattern string, in HiddenAgentDirInput, rules []proto.HiddenAgentDir) (*AgentRulePlan[[]proto.HiddenAgentDir], error) {
	at := slices.IndexFunc(rules, func(r proto.HiddenAgentDir) bool { return r.Pattern == pattern })
	if machineName == "" || machineName == machineID {
		machineName = ShortApprovalID(machineID)
	}
	args := i18n.Args{"machine": machineName, "path": pattern}
	want := in.ruleAction
	switch {
	case want != "":
	case at >= 0:
		want = rules[at].Action
	default:
		want = proto.AgentDirBlock
	}
	var key string
	var edit func([]proto.HiddenAgentDir) ([]proto.HiddenAgentDir, error)
	switch {
	case action == "remove" && at < 0:
		return nil, fmt.Errorf("%s is not an Agent folder rule on %s (get lists the rules)", pattern, machineID)
	case action == "remove":
		key = "remove"
		edit = func(now []proto.HiddenAgentDir) ([]proto.HiddenAgentDir, error) {
			return slices.DeleteFunc(now, func(r proto.HiddenAgentDir) bool { return r.Pattern == pattern }), nil
		}
	case at >= 0 && rules[at].Enabled == in.enabled && rules[at].Action == want:
		return &AgentRulePlan[[]proto.HiddenAgentDir]{
			noop: fmt.Sprintf("%s is already an Agent folder rule on %s: %s, %s.", pattern, machineID, want, map[bool]string{true: "on", false: "off"}[in.enabled]),
		}, nil
	default:
		switch {
		case !in.enabled && at < 0:
			key = "add_off"
		case at < 0:
			key = want // "block" or "hide"
		case rules[at].Action != want:
			key = "to_" + want // the action switched, the rule on or off as asked
		default:
			key = map[bool]string{true: "switch_on", false: "switch_off"}[in.enabled]
		}
		edit = func(now []proto.HiddenAgentDir) ([]proto.HiddenAgentDir, error) {
			if i := slices.IndexFunc(now, func(r proto.HiddenAgentDir) bool { return r.Pattern == pattern }); i >= 0 {
				now[i].Enabled, now[i].Action = in.enabled, want
				return now, nil
			}
			return append(now, proto.HiddenAgentDir{Pattern: pattern, Enabled: in.enabled, Action: want}), nil
		}
	}
	var beforeRule *proto.HiddenAgentDir
	if at >= 0 {
		cp := rules[at]
		beforeRule = &cp
	}
	var afterRule *proto.HiddenAgentDir
	if action != "remove" {
		afterRule = &proto.HiddenAgentDir{Pattern: pattern, Enabled: in.enabled, Action: want}
	}
	var restoreArgs json.RawMessage
	if beforeRule == nil {
		restoreArgs, _ = json.Marshal(map[string]any{"action": "remove", "key": HiddenAgentDirsKey, "value": machineID + ":" + pattern})
	} else {
		restoreArgs, _ = json.Marshal(map[string]any{"action": "add", "key": HiddenAgentDirsKey, "value": map[string]any{
			"machine": machineID, "pattern": pattern, "action": beforeRule.Action, "enabled": beforeRule.Enabled,
		}})
	}
	beforeRaw, _ := json.Marshal(beforeRule)
	afterRaw, _ := json.Marshal(afterRule)
	return &AgentRulePlan[[]proto.HiddenAgentDir]{
		summary:     "Agent folder rule " + pattern + " on " + machineID + ": " + key,
		cardKey:     "assistant-hidden_dirs." + key,
		args:        args,
		applied:     "Done (" + key + " " + pattern + " on " + machineID + "). The same action with the opposite switch, or remove, undoes it.",
		before:      beforeRaw,
		after:       afterRaw,
		restoreArgs: restoreArgs,
		edit:        edit,
		checkedEdit: func(now []proto.HiddenAgentDir) ([]proto.HiddenAgentDir, error) {
			i := slices.IndexFunc(now, func(r proto.HiddenAgentDir) bool { return r.Pattern == pattern })
			if (beforeRule == nil && i >= 0) || (beforeRule != nil && (i < 0 || now[i] != *beforeRule)) {
				return nil, fmt.Errorf("%w: agents.hidden_dirs changed concurrently", approvalops.ErrStale)
			}
			return edit(now)
		},
	}, nil
}

// ApplyDirectionPromptEdit validates a whole replacement or one exact fragment replacement against before and runs clean.
func ApplyDirectionPromptEdit(before string, raw json.RawMessage, clean func(string) string) (string, error) {
	var whole *string
	if err := json.Unmarshal(raw, &whole); err == nil && whole != nil {
		return clean(*whole), nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 2 {
		return "", errors.New("value must be a whole-prompt string or an object containing only old and new strings")
	}
	var old, new *string
	oldRaw, oldOK := fields["old"]
	newRaw, newOK := fields["new"]
	if !oldOK || !newOK || json.Unmarshal(oldRaw, &old) != nil || json.Unmarshal(newRaw, &new) != nil || old == nil || new == nil {
		return "", errors.New("value must contain only old and new strings")
	}
	if *old == "" {
		return "", errors.New("old must not be empty")
	}
	first := strings.Index(before, *old)
	if first < 0 {
		return "", errors.New("old fragment was not found in the direction prompt")
	}
	if strings.Index(before[first+1:], *old) >= 0 {
		return "", errors.New("old fragment occurs more than once; include enough context to make it unique")
	}
	return clean(strings.Replace(before, *old, *new, 1)), nil
}

// FormatFallbackList formats a fallback order list for localized approval cards and confirmation messages.
func FormatFallbackList(l i18n.Lang, names []string) string {
	if len(names) == 0 {
		return i18n.T(l, "assistant-settings_tool.none")
	}
	return strings.Join(names, " → ")
}

// NonNilStrings returns s when non-nil, or an empty non-nil slice so JSON marshaling encodes [] instead of null.
func NonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
