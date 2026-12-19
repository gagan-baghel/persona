package inboxofferadapt

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxoffer"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Reply is an Inbox item's reply affordances as they are read from the manager's item: tell it what the item is, then
// ask for Offers. The zero Reply is an open item with no way back to a source, no suggestion and nothing guarding its
// drafts.
type Reply struct {
	connector, replies, thread, mail, done, handback, quarantined bool
	suggestion, route                                             string
}

// Connector: the item is a connector's thread, whose connector takes replies when replies (connector.can_reply).
func (r *Reply) Connector(replies bool) { r.connector, r.replies = true, replies }

// Thread: the item is a chat, a document or a post that the extension that took Lark over answers.
func (r *Reply) Thread() { r.thread = true }

// Mail: the item is a mail.
func (r *Reply) Mail() { r.mail = true }

// Done: the item was dealt with (done, ignored, filed).
func (r *Reply) Done() { r.done = true }

// Suggestion: kind (InboxSuggestion.Kind) is the current suggestion's, handed back to its conversation when handback.
func (r *Reply) Suggestion(kind string, handback bool) { r.suggestion, r.handback = kind, handback }

// Quarantined: the visibility boundary keeps the AI off the item.
func (r *Reply) Quarantined() { r.quarantined = true }

// Policy: route is the reply policy's route for exactly what the item holds now.
func (r *Reply) Policy(route string) { r.route = route }

// Offers is what the item offers: whether a reply can go out from here and whether Draft reply is offered. Both are
// always written, so a client tells this manager's answer from an older manager's silence.
func (r *Reply) Offers() assistantwire.InboxItemOffers {
	it := inboxoffer.NewItem(r.channel(), r.life(), r.card(), r.guard())
	return assistantwire.InboxItemOffers{CanReply: offered(it.CanReply()), CanDraft: offered(it.CanDraft())}
}

// channel is how a reply goes out, in the order the reply route tries them: a connector's thread through its connector
// (none when the connector takes no reply), then the extension that took Lark over, then the mail account.
func (r *Reply) channel() inboxoffer.Channel {
	switch {
	case r.connector && r.replies:
		return inboxoffer.ChannelConnector()
	case r.connector:
		return inboxoffer.ChannelClosed()
	case r.thread:
		return inboxoffer.ChannelChat()
	case r.mail:
		return inboxoffer.ChannelMail()
	}
	return inboxoffer.ChannelNone()
}

func (r *Reply) life() inboxoffer.Life {
	if r.done {
		return inboxoffer.LifeDone()
	}
	return inboxoffer.LifeOpen()
}

func (r *Reply) card() inboxoffer.Card {
	switch {
	case r.suggestion == "":
		return inboxoffer.CardNone()
	case r.suggestion == "reply" && !r.handback:
		return inboxoffer.CardReply()
	}
	return inboxoffer.CardOther()
}

func (r *Reply) guard() inboxoffer.Guard {
	switch {
	case r.quarantined:
		return inboxoffer.GuardQuarantined()
	case r.route != "" && r.route != assistantwire.ReplyRouteOwnerDraft:
		return inboxoffer.GuardPolicy()
	}
	return inboxoffer.GuardFree()
}

func offered(b bool) assistantwire.InboxOffered {
	if b {
		return assistantwire.InboxOfferedTrue
	}
	return assistantwire.InboxOfferedFalse
}

// Suggestion is the buttons of a suggestion card of kind (InboxSuggestion.Kind), handed back to its conversation when
// handback.
func Suggestion(kind string, handback bool) assistantwire.InboxSuggestionOffers {
	hand := inboxoffer.HandExecute()
	if handback {
		hand = inboxoffer.HandBack()
	}
	var w actionWriter
	inboxoffer.NewSuggestion(kindOf(kind), hand).Accept(&w)
	return assistantwire.InboxSuggestionOffers{Actions: w.actions}
}

func kindOf(kind string) inboxoffer.Kind {
	switch kind {
	case "reply":
		return inboxoffer.KindReply()
	case "agent":
		return inboxoffer.KindAgent()
	case "handoff":
		return inboxoffer.KindHandoff()
	case "conclusion":
		return inboxoffer.KindConclusion()
	case "todo":
		return inboxoffer.KindTodo()
	}
	return inboxoffer.KindOther()
}

// actionWriter writes a card's buttons as the wire names them.
type actionWriter struct {
	actions []assistantwire.InboxSuggestionAction
}

func (w *actionWriter) VisitConfirm() { w.add(assistantwire.InboxSuggestionActionConfirm) }
func (w *actionWriter) VisitEdit()    { w.add(assistantwire.InboxSuggestionActionEdit) }
func (w *actionWriter) VisitReject()  { w.add(assistantwire.InboxSuggestionActionReject) }
func (w *actionWriter) VisitInstruct() {
	w.add(assistantwire.InboxSuggestionActionInstruct)
}
func (w *actionWriter) VisitLater() { w.add(assistantwire.InboxSuggestionActionLater) }

func (w *actionWriter) add(a assistantwire.InboxSuggestionAction) { w.actions = append(w.actions, a) }

// Handoff is how an item can be handed off, as it is read from the computers' sessions: tell it each computer, then
// ask for Offers. The zero Handoff knows no computer.
type Handoff struct {
	records []target
	resume  bool
}

// AllowResumableConversations includes offline conversations already checked for wake-on-send.
// It never changes reachability for Agents or computers.
func (h *Handoff) AllowResumableConversations() { h.resume = true }

// target is one session as the apps get it, on a computer named machine that is online when online.
type target struct {
	session proto.Session
	machine string
	online  bool
}

// Computer adds a computer named name (its id when it has none), online now when online, and its sessions as the apps
// get them (the manager's decorated rows: assistant, state and archive applied).
func (h *Handoff) Computer(name string, online bool, sessions []proto.Session) {
	for i := range sessions {
		h.records = append(h.records, target{session: sessions[i], machine: name, online: online})
	}
}

// Offers is how the item can be handed off: the one-tap asks in lang, the Agents and the conversations that can take
// it. allConversations includes the conversations normally counted as overflow.
func (h *Handoff) Offers(lang string, allConversations bool) assistantwire.InboxHandoffOffers {
	p := presetWriter{lang: i18n.Lang(lang)}
	inboxoffer.NewMenu().Accept(&p)
	out := h.Targets(allConversations)
	out.Presets = p.presets
	return out
}

// Targets ranks the available Agents and conversations for any hand-off.
func (h *Handoff) Targets(allConversations bool) assistantwire.InboxHandoffOffers {
	records := slices.Clone(h.records)
	slices.SortStableFunc(records, func(a, b target) int {
		return cmp.Or(cmp.Compare(a.session.MachineID, b.session.MachineID), cmp.Compare(a.session.SessionID, b.session.SessionID))
	})
	list := make([]inboxoffer.Candidate, len(records))
	for i := range records {
		r := &records[i]
		list[i] = inboxoffer.NewCandidate(slot.NewSlot(i), r.reach(h.resume), r.standing(), activeOf(r.session.UpdatedAt))
	}
	candidates := inboxoffer.NewCandidates(list)
	t := targetWriter{records: records, targets: []assistantwire.InboxHandoffAgent{}}
	inboxoffer.Pick(candidates).Accept(&t)
	c := conversationWriter{records: records, all: allConversations}
	inboxoffer.PickConversations(candidates).Accept(&c)
	out := assistantwire.InboxHandoffOffers{Targets: t.targets, More: t.more, Conversations: c.conversations}
	if len(c.conversations) != 0 {
		more := c.more
		out.MoreConversations = &more
	}
	return out
}

// reach: a session the manager has no unified state for yet reads its node's status.
func (r *target) reach(resume bool) inboxoffer.Reach {
	s := &r.session
	switch {
	case !r.online:
		return inboxoffer.ReachAway()
	case resume && s.Assistant:
		return inboxoffer.ReachLive()
	case s.State == proto.StateOffline, s.State == "" && s.Status == proto.StatusOffline:
		return inboxoffer.ReachOffline()
	}
	return inboxoffer.ReachLive()
}

// standing: a session whose node says what it can do takes messages when it says send; one that says nothing does
// unless a runtime lists it (a node's own rows can do everything, as before capabilities).
func (r *target) standing() inboxoffer.Standing {
	s := &r.session
	switch {
	case s.Archived || s.IsDeleted():
		return inboxoffer.StandingArchived()
	case s.Capabilities != nil && !s.Capabilities.Send, s.Capabilities == nil && s.SourceKind != "":
		return inboxoffer.StandingReadOnly()
	case s.Assistant:
		return inboxoffer.StandingConversation()
	}
	return inboxoffer.StandingAgent()
}

func activeOf(t time.Time) instant.Instant {
	if t.IsZero() {
		var unknown instant.Instant
		return unknown
	}
	return instant.At(t)
}

// presetWriter writes the menu's asks in its language.
type presetWriter struct {
	lang    i18n.Lang
	presets []assistantwire.InboxHandoffPreset
}

func (w *presetWriter) VisitPreset(p inboxoffer.Preset) { p.Accept(w) }

func (w *presetWriter) VisitSummarize() {
	w.add(assistantwire.InboxHandoffPresetIDSummarize, "assistant-inbox_handoff.summarize_title", "assistant-inbox_handoff.summarize_ask")
}

func (w *presetWriter) VisitBackground() {
	w.add(assistantwire.InboxHandoffPresetIDBackground, "assistant-inbox_handoff.background_title", "assistant-inbox_handoff.background_ask")
}

func (w *presetWriter) VisitHandle() {
	w.add(assistantwire.InboxHandoffPresetIDHandle, "assistant-inbox_handoff.handle_title", "assistant-inbox_handoff.handle_ask")
}

func (w *presetWriter) add(id assistantwire.InboxHandoffPresetID, title, ask string) {
	w.presets = append(w.presets, assistantwire.InboxHandoffPreset{ID: id, Title: i18n.T(w.lang, title), Ask: i18n.T(w.lang, ask)})
}

// targetWriter writes the Agents Pick chose from records.
type targetWriter struct {
	records []target
	targets []assistantwire.InboxHandoffAgent
	more    int
}

func (w *targetWriter) VisitTarget(at slot.Slot) {
	r := &w.records[at.Wire()]
	s := &r.session
	title := strings.TrimSpace(s.Title)
	if dir := strings.TrimRight(s.Cwd, "/"); title == "" && dir != "" {
		title = path.Base(dir)
	}
	w.targets = append(w.targets, assistantwire.InboxHandoffAgent{
		MachineID: wireids.MachineID(s.MachineID), SessionID: wireids.SessionID(s.SessionID), Title: title,
		Machine: cmp.Or(strings.TrimSpace(r.machine), s.MachineID), ActiveAt: s.UpdatedAt.UTC(),
	})
}

func (w *targetWriter) VisitMore(slot.Slot) { w.more++ }

type conversationWriter struct {
	records       []target
	conversations []assistantwire.InboxHandoffConversation
	more          int
	all           bool
}

func (w *conversationWriter) VisitTarget(at slot.Slot) {
	s := &w.records[at.Wire()].session
	w.conversations = append(w.conversations, assistantwire.InboxHandoffConversation{
		MachineID: wireids.MachineID(s.MachineID), SessionID: wireids.SessionID(s.SessionID),
		Title: strings.TrimSpace(s.Title), ActiveAt: s.UpdatedAt.UTC(),
	})
}

func (w *conversationWriter) VisitMore(at slot.Slot) {
	if w.all {
		w.VisitTarget(at)
		return
	}
	w.more++
}
