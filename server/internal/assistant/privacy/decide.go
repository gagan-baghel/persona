package privacy

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Source describes the space a text is leaving: whether that space is registered and whether its default categories
// already require outbound confirmation. The zero Source is invalid; NewSource never makes one, and Decide raises a
// defect on it.
type Source struct {
	track   Track
	confirm Confirm
}

// NewSource is the source space described by known and defaultConfirm. A zero argument is a defect.
func NewSource(known Track, defaultConfirm Confirm) Source {
	known.known("privacy.NewSource")
	defaultConfirm.known("privacy.NewSource")
	return Source{track: known, confirm: defaultConfirm}
}

// SourceVisitor is told the source space's registration state and default confirmation rule.
type SourceVisitor interface {
	VisitSource(Track, Confirm)
}

// Accept tells v the source space's registration state and default confirmation rule; the zero Source is a defect.
func (s Source) Accept(v SourceVisitor) {
	s.known("privacy.Source.Accept")
	v.VisitSource(s.track, s.confirm)
}

func (s Source) known(where string) {
	var zero Source
	if s == zero {
		defect.Raise(where, "the zero Source")
	}
}

// Text describes the outbound text itself: whether tagging completed or timed out, and whether its own tags require
// outbound confirmation. The zero Text is invalid; NewText never makes one, and Decide raises a defect on it.
type Text struct {
	tag     Tag
	confirm Confirm
}

// NewText is the outbound text described by state and tagConfirm. A zero argument is a defect.
func NewText(state Tag, tagConfirm Confirm) Text {
	state.known("privacy.NewText")
	tagConfirm.known("privacy.NewText")
	return Text{tag: state, confirm: tagConfirm}
}

// TextVisitor is told the text's tagging state and confirmation rule.
type TextVisitor interface {
	VisitText(Tag, Confirm)
}

// Accept tells v the text's tagging state and confirmation rule; the zero Text is a defect.
func (t Text) Accept(v TextVisitor) {
	t.known("privacy.Text.Accept")
	v.VisitText(t.tag, t.confirm)
}

func (t Text) known(where string) {
	var zero Text
	if t == zero {
		defect.Raise(where, "the zero Text")
	}
}

// Decide decides whether text leaving source across boundary needs owner confirmation:
//   - an unknown source space always requires owner confirmation;
//   - a source space whose default categories require confirmation (such as health) confirms every hand-off,
//     including to its own custody descendants;
//   - when text tagging timed out, every registered space relies solely on its default categories (never falling back
//     to accumulated conversation history);
//   - otherwise, confirmation is required only when the text's own tags require confirmation and the destination
//     crosses outside the caller's custody boundary.
func Decide(text Text, source Source, boundary Boundary) Verdict {
	text.known("privacy.Decide")
	source.known("privacy.Decide")
	boundary.known("privacy.Decide")
	if source.track == TrackUnknown() {
		return VerdictConfirmOwner()
	}
	if source.confirm == ConfirmRequired() {
		return VerdictConfirmOwner()
	}
	if text.tag == TagTimedOut() {
		return VerdictAllow()
	}
	if text.confirm == ConfirmRequired() && boundary == BoundaryOutside() {
		return VerdictConfirmOwner()
	}
	return VerdictAllow()
}
