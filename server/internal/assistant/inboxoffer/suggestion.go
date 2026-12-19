package inboxoffer

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Suggestion is a suggestion card as its buttons depend on it: what it proposes and who carries it out once confirmed.
// The zero Suggestion is no suggestion; only NewSuggestion makes one, and every method raises a defect on it.
type Suggestion struct {
	kind Kind
	hand Hand
}

// NewSuggestion is the card of a suggestion of kind, carried out by hand. A zero part is a defect.
func NewSuggestion(kind Kind, hand Hand) Suggestion {
	switch {
	case kind == Kind{}:
		defect.Raise("inboxoffer.NewSuggestion", "the zero Kind")
	case hand == Hand{}:
		defect.Raise("inboxoffer.NewSuggestion", "the zero Hand")
	}
	return Suggestion{kind: kind, hand: hand}
}

// ActionVisitor is told a card's buttons, one call each, in the order a client draws them, the main one first.
type ActionVisitor interface {
	// VisitConfirm: confirm it as shown (or as edited).
	VisitConfirm()
	// VisitEdit: open its words to change them before confirming.
	VisitEdit()
	// VisitReject: send it back to its conversation.
	VisitReject()
	// VisitInstruct: say a word back to its conversation for another suggestion.
	VisitInstruct()
	// VisitLater: put the card aside for now where a conversation shows it (#24104); nothing is sent.
	VisitLater()
}

// Accept tells v the card's buttons. Every card is confirmed, rejected, answered with a word and can be put aside for
// later. Its words can be edited first where they are what goes out: a reply's message, an Agent's instruction, a
// hand-off's message, and anything handed back to its conversation. A conclusion is only read; a to-do's title and due
// are fields of its card; a kind this manager does not know is not edited blind.
func (s Suggestion) Accept(v ActionVisitor) {
	if s == (Suggestion{}) {
		defect.Raise("inboxoffer.Suggestion.Accept", "the zero Suggestion")
	}
	v.VisitConfirm()
	if s.edits() {
		v.VisitEdit()
	}
	v.VisitReject()
	v.VisitInstruct()
	v.VisitLater()
}

// edits says whether the card's words can be changed before it is confirmed.
func (s Suggestion) edits() bool {
	if s.hand == HandBack() {
		return true
	}
	return s.kind == KindReply() || s.kind == KindAgent() || s.kind == KindHandoff()
}
