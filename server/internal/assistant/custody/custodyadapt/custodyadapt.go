package custodyadapt

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// The kinds a Record names: a parent is a conversation or an agent; a level of a chain is an agent, the session that
// dispatched it, the lead of that session's space, or main.
const (
	kindConversation = "conversation"
	kindAgent        = "agent"
	kindSession      = "session"
	kindLead         = "lead"
	kindMain         = "main"
)

// Record is one party as plain data: Kind "conversation" (Session is the conversation id, Machine empty) or "agent"
// (an agent session on Machine) for a parent, and "agent", "session", "lead" or "main" for a level of a chain.
type Record struct {
	Kind    string
	Machine string
	Session string
}

// Facts are what the manager knows of who answers for agents: the custody links it read (stored ones first, then
// those read from older sources, so the stored link wins) and the spaces of the conversations they name. A link or
// place that does not parse is left out. The zero Facts holds nothing.
type Facts struct {
	links []custody.Link
	rooms []custody.Room
}

// Link adds that parent started the agent child (an agent record); an agent that names itself, a record without a
// session, or a parent kind this version does not know is left out.
func (f *Facts) Link(child, parent Record) {
	c, cf := outcome.Unpack(agentref.ParseRef(child.Machine, child.Session))
	p, pf := outcome.Unpack(Party(parent))
	if cf != nil || pf != nil {
		return
	}
	if l, lf := outcome.Unpack(custody.NewLink(c, p)); lf == nil {
		f.links = append(f.links, l)
	}
}

// Place adds that conversation is in space, as its lead when lead is set; an empty id is left out.
func (f *Facts) Place(conversation, space string, lead bool) {
	c, cf := outcome.Unpack(custody.ParseConversationID(conversation))
	s, sf := outcome.Unpack(custody.ParseSpaceID(space))
	if cf != nil || sf != nil {
		return
	}
	seat := custody.SeatMember()
	if lead {
		seat = custody.SeatLead()
	}
	f.rooms = append(f.rooms, custody.NewRoom(c, s, seat))
}

// Resolve is the chain the agent child climbs under main, as f tells it; an agent no link names fails with custody's
// missing failure, so a caller can fall back to main.
func (f *Facts) Resolve(main string, child Record) outcome.Of[custody.Chain, fail.Fail] {
	return outcome.Then(custody.ParseConversationID(main), func(top custody.ConversationID) outcome.Of[custody.Chain, fail.Fail] {
		return outcome.Then(agentref.ParseRef(child.Machine, child.Session), func(c agentref.Ref) outcome.Of[custody.Chain, custody.Fail] {
			return custody.Resolve(custody.NewLedger(top, f.links, f.rooms), c)
		})
	})
}

// ResolveConversation is the chain above the conversation itself under main, as f's places tell it: the conversation,
// its space's lead and main (main's own: main alone). An empty main or conversation fails.
func (f *Facts) ResolveConversation(main, conversation string) outcome.Of[custody.Chain, fail.Fail] {
	return outcome.Then(custody.ParseConversationID(main), func(top custody.ConversationID) outcome.Of[custody.Chain, fail.Fail] {
		return outcome.Then(custody.ParseConversationID(conversation), func(c custody.ConversationID) outcome.Of[custody.Chain, custody.Fail] {
			return custody.ResolveConversation(custody.NewLedger(top, f.links, f.rooms), c)
		})
	})
}

// Authorize evaluates custody.Authorize for caller acting on target (in optional targetSpace) under main.
// Invalid inputs fail closed as AccessSpaceDefault for read/list or AccessConfirm for mutating actions.
func (f *Facts) Authorize(main string, caller, target Record, targetSpace string, action custody.Action) custody.Access {
	top, tf := outcome.Unpack(custody.ParseConversationID(main))
	p, pf := outcome.Unpack(Party(caller))
	c, cf := outcome.Unpack(agentref.ParseRef(target.Machine, target.Session))
	if tf != nil || pf != nil || cf != nil {
		if action == custody.ActionList() || action == custody.ActionRead() {
			return custody.AccessSpaceDefault()
		}
		return custody.AccessConfirm()
	}
	sp := opt.None[custody.SpaceID]()
	if targetSpace != "" {
		if parsed, sf := outcome.Unpack(custody.ParseSpaceID(targetSpace)); sf == nil {
			sp = opt.Some(parsed)
		}
	}
	return custody.Authorize(custody.NewLedger(top, f.links, f.rooms), p, custody.NewTarget(c, sp), action)
}

// Party is a conversation (kind conversation, named by its session alone) or an agent session (kind agent) as a
// custody party. Any other kind is read as an agent only when it names a machine, so an unknown kind from a newer
// manager never makes a conversation answer for an agent it did not start.
func Party(r Record) outcome.Of[custody.Party, fail.Fail] {
	if r.Kind == kindConversation {
		return outcome.Widen(outcome.Map(custody.ParseConversationID(r.Session), custody.PartyConversation))
	}
	return outcome.Widen(outcome.Map(agentref.ParseRef(r.Machine, r.Session), custody.PartyAgent))
}

// Levels is c as records, from the level nearest the agent to main.
func Levels(c custody.Chain) []Record {
	var w levelRecords
	c.Accept(&w)
	return w.records
}

// Log is c for a log line, and only for one.
func Log(c custody.Chain) string {
	out := ""
	for _, l := range Levels(c) {
		if out != "" {
			out += " > "
		}
		out += l.Kind + ":"
		if l.Machine != "" {
			out += l.Machine + "/"
		}
		out += l.Session
	}
	return out
}

// levelRecords writes each level it is told as a record.
type levelRecords struct{ records []Record }

func (w *levelRecords) VisitAgent(a agentref.Ref) {
	var r refParts
	a.Accept(&r)
	w.records = append(w.records, Record{Kind: kindAgent, Machine: r.machine, Session: r.session})
}

func (w *levelRecords) VisitSession(c custody.ConversationID) {
	w.records = append(w.records, Record{Kind: kindSession, Session: c.Wire()})
}

func (w *levelRecords) VisitLead(c custody.ConversationID) {
	w.records = append(w.records, Record{Kind: kindLead, Session: c.Wire()})
}

func (w *levelRecords) VisitMain(c custody.ConversationID) {
	w.records = append(w.records, Record{Kind: kindMain, Session: c.Wire()})
}

// refParts reads a Ref's machine and session.
type refParts struct{ machine, session string }

func (r *refParts) VisitRef(m agentref.MachineID, s agentref.SessionID) {
	r.machine, r.session = m.Wire(), s.Wire()
}
