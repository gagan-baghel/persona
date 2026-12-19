package utterance

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// The longest each text is kept, as the table's checks hold them: an item id in bytes, the rest in characters.
const (
	itemMaxBytes   = 512
	wordsMaxRunes  = 8000
	taskMaxRunes   = 200
	reasonMaxRunes = 1000
	modelMaxRunes  = 200
)

// ItemID is where a line is within its session: the transcript's item id, or the client message id of the app's send
// it came from. The zero ItemID is no item; ParseItemID never makes one.
type ItemID struct{ item string }

// ParseItemID is the item raw names; empty text, or one longer than 512 bytes, is invalid.
func ParseItemID(raw string) (out outcome.Of[ItemID, Fail]) {
	if parts := itemIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ItemID{item: raw})
}

// itemIDRule adds what is wrong with raw as an item to parts.
func itemIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "utterance.item.empty", "item")
	return wrong(parts, len(raw) <= itemMaxBytes, "utterance.item.too_long", "item")
}

// Wire is the item as the wire carries it. Adapters only.
func (i ItemID) Wire() string { return i.item }

// Words are what the owner wrote, as kept: likely secrets already masked, at most 8,000 characters. The zero Words is
// no words; ParseWords never makes one.
type Words struct{ words string }

// ParseWords is the words raw holds; nothing but spaces, or more than 8,000 characters, is invalid.
func ParseWords(raw string) (out outcome.Of[Words, Fail]) {
	if parts := wordsRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Words{words: raw})
}

// wordsRule adds what is wrong with raw as words to parts.
func wordsRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "utterance.words.empty", "words")
	return wrong(parts, utf8.RuneCountInString(raw) <= wordsMaxRunes, "utterance.words.too_long", "words")
}

// Wire is the words as the wire carries them. Adapters only.
func (w Words) Wire() string { return w.words }

// TaskRef names the task a triage put a line in, or the new task it opened for it (a Task Kernel task id).
// The zero TaskRef is no task; ParseTaskRef never makes one.
type TaskRef struct{ taskRef string }

// ParseTaskRef is the task raw names; empty text, or more than 200 characters, is invalid.
func ParseTaskRef(raw string) (out outcome.Of[TaskRef, Fail]) {
	if parts := taskRefRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(TaskRef{taskRef: raw})
}

// taskRefRule adds what is wrong with raw as a task to parts.
func taskRefRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "utterance.task.empty", "task")
	return wrong(parts, utf8.RuneCountInString(raw) <= taskMaxRunes, "utterance.task.too_long", "task")
}

// Wire is the task as the wire carries it. Adapters only.
func (t TaskRef) Wire() string { return t.taskRef }

// Reason is why a triage sorted a line as it did, in the model's words. The zero Reason is no reason; ParseReason
// never makes one.
type Reason struct{ reason string }

// ParseReason is the reason raw gives; nothing but spaces, or more than 1,000 characters, is invalid.
func ParseReason(raw string) (out outcome.Of[Reason, Fail]) {
	if parts := reasonRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Reason{reason: raw})
}

// reasonRule adds what is wrong with raw as a reason to parts.
func reasonRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "utterance.reason.empty", "reason")
	return wrong(parts, utf8.RuneCountInString(raw) <= reasonMaxRunes, "utterance.reason.too_long", "reason")
}

// Wire is the reason as the wire carries it. Adapters only.
func (r Reason) Wire() string { return r.reason }

// Model is the model a triage ran on. The zero Model is no model; ParseModel never makes one.
type Model struct{ model string }

// ParseModel is the model raw names; empty text, or more than 200 characters, is invalid.
func ParseModel(raw string) (out outcome.Of[Model, Fail]) {
	if parts := modelRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Model{model: raw})
}

// modelRule adds what is wrong with raw as a model to parts.
func modelRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "utterance.model.empty", "model")
	return wrong(parts, utf8.RuneCountInString(raw) <= modelMaxRunes, "utterance.model.too_long", "model")
}

// Wire is the model as the wire carries it. Adapters only.
func (m Model) Wire() string { return m.model }

// PromptVersion is the version of the triage's prompt that sorted a line. The zero PromptVersion is no version;
// ParsePromptVersion never makes one.
type PromptVersion struct{ promptVersion int }

// ParsePromptVersion is the version raw counts; zero or less is invalid.
func ParsePromptVersion(raw int) (out outcome.Of[PromptVersion, Fail]) {
	if parts := promptVersionRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(PromptVersion{promptVersion: raw})
}

// promptVersionRule adds what is wrong with raw as a prompt version to parts.
func promptVersionRule(parts []fail.Invalid, raw int) []fail.Invalid {
	return wrong(parts, raw > 0, "utterance.prompt.not_positive", "prompt")
}

// Wire is the version as the wire carries it. Adapters only.
func (p PromptVersion) Wire() int { return p.promptVersion }

// Limit is how many lines one page holds, 1 to 500. The zero Limit is no limit; ParseLimit never makes one.
type Limit struct{ limit int }

// ParseLimit is the page size raw counts; less than 1 or more than 500 is invalid.
func ParseLimit(raw int) (out outcome.Of[Limit, Fail]) {
	if parts := limitRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Limit{limit: raw})
}

// limitRule adds what is wrong with raw as a page size to parts.
func limitRule(parts []fail.Invalid, raw int) []fail.Invalid {
	return wrong(parts, raw > 0 && raw <= 500, "utterance.limit.out_of_range", "limit")
}

// Wire is the page size as the wire carries it. Adapters only.
func (l Limit) Wire() int { return l.limit }

// Place is where a line is: its session on its computer (a Persona conversation, or the Agent an app send went to) and
// its item there. It is comparable and keeps each line once. The zero Place is no place; NewPlace never makes one, and
// Accept raises a defect on it.
type Place struct {
	session agentref.Ref
	item    ItemID
}

// PlaceVisitor is told the session and the item of a place.
type PlaceVisitor interface {
	VisitPlace(session agentref.Ref, item ItemID)
}

// NewPlace is the place of item in session; a part that is no value is invalid.
func NewPlace(session agentref.Ref, item ItemID) (out outcome.Of[Place, Fail]) {
	var noRef agentref.Ref
	var noItemID ItemID
	var parts []fail.Invalid
	parts = wrong(parts, session != noRef, "utterance.place.no_session", "session")
	parts = wrong(parts, item != noItemID, "utterance.place.no_item", "item")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Place{session: session, item: item})
}

// Accept tells v the session and the item; the zero Place is a defect.
func (p Place) Accept(v PlaceVisitor) {
	if p == (Place{}) {
		defect.Raise("utterance.Place.Accept", "the zero Place")
	}
	v.VisitPlace(p.session, p.item)
}
