// Package threadguard holds the pure validation, formatting, and outbound-policy rules for a to-do's bound chat
// thread (docs/assistant/health.md "Outbound", docs/assistant/todos.md "Chat thread", #12216).
//
//persona:layer library
package threadguard

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// FieldMax bounds a bound chat-thread's channel, chat_id, and thread_id lengths in runes.
	FieldMax = 256
	// TitleMax bounds a bound chat-thread's display title length in runes.
	TitleMax = 200
)

type suppressKey struct{}

// WithSuppress returns a context that suppresses posting a recorded decision to its to-do's bound chat thread while
// preserving database persistence and other side effects.
func WithSuppress(ctx context.Context) context.Context {
	return context.WithValue(ctx, suppressKey{}, true)
}

// Suppressed reports whether ctx carries WithSuppress.
func Suppressed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(suppressKey{}).(bool)
	return v
}

// CleanThread normalizes and validates a to-do chat-thread binding.
func CleanThread(th db.TodoThread) (db.TodoThread, error) {
	th.Channel = strings.ToLower(strings.TrimSpace(th.Channel))
	th.ChatID = strings.TrimSpace(th.ChatID)
	th.ThreadID = strings.TrimSpace(th.ThreadID)
	for _, f := range []struct{ name, v string }{{"channel", th.Channel}, {"chat_id", th.ChatID}, {"thread_id", th.ThreadID}} {
		if f.v == "" {
			return db.TodoThread{}, fmt.Errorf("%s cannot be empty", f.name)
		}
		if utf8.RuneCountInString(f.v) > FieldMax {
			return db.TodoThread{}, fmt.Errorf("%s is longer than %d characters", f.name, FieldMax)
		}
	}
	th.Title = textfmt.Clip(strings.TrimSpace(th.Title), TitleMax)
	return th, nil
}

// SameThread reports whether a and b identify the same chat thread (ignoring the display title).
func SameThread(a, b db.TodoThread) bool {
	return a.Channel == b.Channel && a.ChatID == b.ChatID && a.ThreadID == b.ThreadID
}

// Postable reports whether decision d may be posted into the chat thread its to-do is bound to. What the user said in
// the thread is already there, and words written in the private chat on a "Please verify" card stay in the private chat.
func Postable(d db.TodoDecisionRow) bool {
	if d.Source == db.DecisionManual && strings.HasPrefix(d.SourceMessage, "feishu-") {
		return false
	}
	return d.Source != db.DecisionThread
}

// AgentName formats an agent label for a bound chat-thread line: one short line, or "" for a bare directory mark.
func AgentName(s string) string {
	s = strings.TrimSpace(textfmt.Clip(textfmt.OneLine(s), 40))
	if s == "." || s == "/" {
		return ""
	}
	return s
}

// Agent describes one agent link's identity and recorded directory for bound-thread outbound policy checks.
type Agent struct {
	machine string
	session string
	cwd     string
}

// NewAgent builds an Agent link record for TodoBlocked.
func NewAgent(machine, session, cwd string) Agent {
	return Agent{machine: machine, session: session, cwd: cwd}
}

// Policy supplies the live lookups the bound-thread outbound guard needs from the assistant service.
type Policy interface {
	JustMe(machine, session string) bool
	IxPolicyBlocked(ix proto.Interaction) bool
	IxSensitive(ix proto.Interaction) bool
	SessionSpaceBlocked(hintMachine, session string) bool
	SpaceBlocked(space string) bool
	NotedSpaces(ids []string) (map[string]string, error)
	TextBlocked(text, session string) bool
	SessionMachine(session string) string
}

// InteractionBlocked reports whether interaction ix must not be posted into a to-do's bound chat thread under the
// health / sensitive-space Outbound rule.
func InteractionBlocked(ix proto.Interaction, p Policy) bool {
	if ix.Private {
		return true
	}
	if p == nil {
		return false
	}
	if ix.MachineID != "" && ix.SessionID != "" && p.JustMe(ix.MachineID, ix.SessionID) {
		return true
	}
	if p.IxPolicyBlocked(ix) {
		return true
	}
	if ix.SessionID != "" && p.SessionSpaceBlocked(ix.MachineID, ix.SessionID) {
		return true
	}
	return p.IxSensitive(ix)
}

// CardContext returns WithSuppress(ctx) when a bound to-do's card answer comes from a health-space, sensitive, or
// private ("Just me") interaction, leaving ctx unchanged otherwise.
func CardContext(ctx context.Context, hasThread bool, ix proto.Interaction, p Policy) context.Context {
	if hasThread && InteractionBlocked(ix, p) {
		return WithSuppress(ctx)
	}
	return ctx
}

// AskEvent builds the bound-thread notice for an agent interaction card. Callers must already have checked
// InteractionBlocked so health-space, sensitive, or private cards never reach this path.
func AskEvent(ix proto.Interaction, askWanted, hasPrivate, hasTopic bool) larkhost.ThreadEvent {
	ev := larkhost.ThreadEvent{
		Kind:  larkhost.ThreadAgentNeeds,
		Agent: AgentName(textfmt.FirstNonEmpty(ix.SessionTitle, ix.TaskTitle)),
	}
	switch {
	case !askWanted:
		if ix.Kind != proto.IxPermission {
			ev.Text = textfmt.Clip(textfmt.OneLine(ix.Summary), 80)
		}
	case hasPrivate || !hasTopic:
		ev.DM = true
	}
	return ev
}

// TodoBlocked reports whether an outbound topic line for a to-do must be withheld under the health / sensitive-space
// Outbound rule. Store errors while reading noted conversation spaces fail closed.
func TodoBlocked(
	p Policy,
	todoPolicyBlocked bool,
	origin, supervisor string,
	agents []Agent,
	sourceMachine, sourceSession, sourceSpace, text string,
	candidateMachines ...string,
) bool {
	if todoPolicyBlocked {
		return true
	}
	if p == nil {
		return false
	}
	if sourceSpace != "" && p.SpaceBlocked(sourceSpace) {
		return true
	}
	checkJustMe := func(hint, sid string) bool {
		if sid == "" {
			return false
		}
		if hint != "" && p.JustMe(hint, sid) {
			return true
		}
		for _, m := range candidateMachines {
			if m != "" && p.JustMe(m, sid) {
				return true
			}
		}
		if m := p.SessionMachine(sid); m != "" && p.JustMe(m, sid) {
			return true
		}
		return false
	}
	if checkJustMe(sourceMachine, sourceSession) || checkJustMe("", origin) || checkJustMe("", supervisor) {
		return true
	}
	if sourceSession != "" && p.SessionSpaceBlocked(sourceMachine, sourceSession) {
		return true
	}
	var checkNoted []string
	seenNoted := map[string]bool{}
	addNoted := func(sid string) {
		if sid != "" && !seenNoted[sid] {
			seenNoted[sid] = true
			checkNoted = append(checkNoted, sid)
		}
	}
	addNoted(sourceSession)
	for _, ag := range agents {
		if ag.machine != "" && ag.session != "" && p.JustMe(ag.machine, ag.session) {
			return true
		}
		if ag.cwd != "" {
			if sp := identity.SpaceAt(ag.cwd); sp != "" && p.SpaceBlocked(sp) {
				return true
			}
		}
		if ag.session != "" {
			if p.SessionSpaceBlocked(ag.machine, ag.session) {
				return true
			}
			addNoted(ag.session)
		}
	}
	if len(checkNoted) > 0 {
		noted, err := p.NotedSpaces(checkNoted)
		if err != nil {
			return true
		}
		for _, sid := range checkNoted {
			if sp := noted[sid]; sp != "" && p.SpaceBlocked(sp) {
				return true
			}
		}
	}
	if strings.TrimSpace(text) != "" {
		sid := cmp.Or(sourceSession, origin, supervisor)
		if p.TextBlocked(text, sid) {
			return true
		}
	}
	return false
}
