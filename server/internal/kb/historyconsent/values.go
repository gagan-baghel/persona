package historyconsent

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// The consent vocabulary of a knowledge-base history import. Every identity and measure is a value object: the zero
// of an identity is no identity and Parse never makes one; the zero of a measure is a real zero (nothing counted, no
// horizon). Timestamps are the kit's instant; the clock is read by the application and handed in.

// SourceID is the connector/source a plan belongs to (the connector's id, as configured). The zero SourceID is no
// source; ParseSourceID never makes one. The file name's safe form is the adapter's concern.
type SourceID struct{ source string }

// ParseSourceID is the source id raw names; an empty text is invalid.
func ParseSourceID(raw string) (out outcome.Of[SourceID, Fail]) {
	if parts := textRule(nil, raw, "historyconsent.source.empty", "source"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(SourceID{source: raw})
}

// Wire is the source id as the record carries it. Adapters only.
func (s SourceID) Wire() string { return s.source }

// ChatID is one chat within a source (the source's own chat id; it may contain characters the archive key sanitizes).
// The zero ChatID is no chat; ParseChatID never makes one.
type ChatID struct{ chat string }

// ParseChatID is the chat id raw names; an empty text is invalid.
func ParseChatID(raw string) (out outcome.Of[ChatID, Fail]) {
	if parts := textRule(nil, raw, "historyconsent.chat.empty", "chat"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ChatID{chat: raw})
}

// Wire is the chat id as the record carries it. Adapters only.
func (c ChatID) Wire() string { return c.chat }

// ChatName is a listed chat's display name. The zero ChatName is the empty name, a real value: a chat the source
// lists without a name keeps it and the driver shows a placeholder. ParseChatName never refuses.
type ChatName struct{ chatName string }

// ParseChatName is the name raw carries; any text, including empty, is a name.
func ParseChatName(raw string) (out outcome.Of[ChatName, Fail]) {
	return out.Ok(ChatName{chatName: raw})
}

// Wire is the name as the record carries it. Adapters only.
func (n ChatName) Wire() string { return n.chatName }

// ChatKind is the kind word the source reports for a chat (dm, group, bot, official, system, ...) or the synthetic
// "unlisted" kind for a chat search found outside the list. The zero ChatKind is the empty word; unknown words stay
// as they are and the selection's facts normalize them to the group kind at the host boundary.
type ChatKind struct{ chatKind string }

// ParseChatKind is the kind raw carries; any word, including empty, is a kind.
func ParseChatKind(raw string) (out outcome.Of[ChatKind, Fail]) {
	return out.Ok(ChatKind{chatKind: raw})
}

// Wire is the kind as the record carries it. Adapters only.
func (k ChatKind) Wire() string { return k.chatKind }

// Filing is the source a chat's knowledge-base chat is filed under when it is not the plan's own source (the list's
// Source field).
// The zero Filing is the empty filing, which means the plan source; ParseFiling accepts the empty text for it.
type Filing struct{ filing string }

// ParseFiling is the filing raw carries; empty means the plan's source.
func ParseFiling(raw string) (out outcome.Of[Filing, Fail]) {
	return out.Ok(Filing{filing: raw})
}

// Wire is the filing as the record carries it; empty is the plan source. Adapters only.
func (f Filing) Wire() string { return f.filing }

// Flag is an on/off fact (a chat's muted/collapsed/done/bot marks, a read-plan rule). The zero Flag is off, a real
// value; ParseFlag never fails.
type Flag struct{ flag bool }

// ParseFlag is the flag raw carries.
func ParseFlag(raw bool) (out outcome.Of[Flag, Fail]) { return out.Ok(Flag{flag: raw}) }

// FlagOn is the on flag.
func FlagOn() Flag { return Flag{flag: true} }

// FlagOff is the off flag (the zero).
func FlagOff() Flag { return Flag{} }

// Wire is the flag as the record carries it. Adapters only.
func (f Flag) Wire() bool { return f.flag }

// Count is a non-negative number of messages or chats. The zero Count is zero, a real value; ParseCount refuses a
// negative count.
type Count struct{ count int }

// ParseCount is the count raw carries; a negative count is invalid.
func ParseCount(raw int) (out outcome.Of[Count, Fail]) {
	if raw < 0 {
		return out.Err(invalidParts([]fail.Invalid{fail.NewInvalid(fail.NewCode("historyconsent.count.negative"),
			fail.NewPart("count"))}))
	}
	return out.Ok(Count{count: raw})
}

// Wire is the count as the record carries it. Adapters only.
func (c Count) Wire() int { return c.count }

// Days is a non-negative horizon in days.
// The zero Days is no explicit horizon (the selection's rules decide); ParseDays refuses a negative horizon.
type Days struct{ days int }

// ParseDays is the horizon raw carries; a negative value is invalid.
func ParseDays(raw int) (out outcome.Of[Days, Fail]) {
	if raw < 0 {
		return out.Err(invalidParts([]fail.Invalid{fail.NewInvalid(fail.NewCode("historyconsent.days.negative"),
			fail.NewPart("days"))}))
	}
	return out.Ok(Days{days: raw})
}

// Wire is the horizon as the record carries it. Adapters only.
func (d Days) Wire() int { return d.days }

// ReasonCode is the code of a stop, pause or event (stop_file, asked, plan_changed, ...). A code a newer version
// wrote is kept as itself. The zero ReasonCode is no code; RestoreReason refuses it.
type ReasonCode struct{ reasonCode string }

// ParseReasonCode is the code raw names; an empty code is invalid (the adapter normalizes a hand-made STOP to
// stop_file before restoring).
func ParseReasonCode(raw string) (out outcome.Of[ReasonCode, Fail]) {
	if parts := textRule(nil, raw, "historyconsent.reason_code.empty", "code"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ReasonCode{reasonCode: raw})
}

// Wire is the code as the record carries it. Adapters only.
func (c ReasonCode) Wire() string { return c.reasonCode }

// ReasonKey is one argument's name in a reason (a code, a number or a chat hash). The zero ReasonKey is no key.
type ReasonKey struct{ reasonKey string }

// ParseReasonKey is the argument name raw names; empty is invalid.
func ParseReasonKey(raw string) (out outcome.Of[ReasonKey, Fail]) {
	if parts := textRule(nil, raw, "historyconsent.reason_arg_key.empty", "key"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ReasonKey{reasonKey: raw})
}

// Wire is the key as the record carries it. Adapters only.
func (k ReasonKey) Wire() string { return k.reasonKey }

// ReasonValue is one argument's value: only codes, numbers, method names and chat hashes, never message text.
// The zero ReasonValue is the empty value, a real value.
type ReasonValue struct{ reasonValue string }

// ParseReasonValue is the argument value raw carries; any text is a value.
func ParseReasonValue(raw string) (out outcome.Of[ReasonValue, Fail]) {
	return out.Ok(ReasonValue{reasonValue: raw})
}

// Wire is the value as the record carries it. Adapters only.
func (v ReasonValue) Wire() string { return v.reasonValue }

// ReasonText is words that came from a person (a hand-written STOP or the owner's stop words) or from the source
// itself (a pace reason). The zero ReasonText is no words; they are shown as they are and never written to the hashed
// call log.
type ReasonText struct{ reasonText string }

// ParseReasonText is the text raw carries; any text, including empty, is words.
func ParseReasonText(raw string) (out outcome.Of[ReasonText, Fail]) {
	return out.Ok(ReasonText{reasonText: raw})
}

// Wire is the text as the record carries it. Adapters only.
func (t ReasonText) Wire() string { return t.reasonText }

// ReasonArg is one named argument of a Reason. The zero ReasonArg is no argument.
type ReasonArg struct {
	key   ReasonKey
	value ReasonValue
}

// NewReasonArg is the argument of its key and value.
func NewReasonArg(key ReasonKey, value ReasonValue) ReasonArg {
	return ReasonArg{key: key, value: value}
}

// ReasonArgVisitor is told one argument's parts.
type ReasonArgVisitor interface {
	VisitReasonArgKey(ReasonKey)
	VisitReasonArgValue(ReasonValue)
}

// Accept tells v the argument's parts.
func (a ReasonArg) Accept(v ReasonArgVisitor) {
	v.VisitReasonArgKey(a.key)
	v.VisitReasonArgValue(a.value)
}

// Reason is why a STOP was written: a code and its arguments, with optional person/source words. The zero Reason is
// no reason; RestoreReason refuses a zero code. It is the consent record's reason; the driver's call log keeps its
// own reason vocabulary without the words.
type Reason struct {
	code ReasonCode
	args []ReasonArg
	text ReasonText
}

// RestoreReason is the reason of its restored parts; the code must be a value.
func RestoreReason(code ReasonCode, args []ReasonArg, text ReasonText) (out outcome.Of[Reason, Fail]) {
	if code == (ReasonCode{}) {
		return out.Err(invalidParts([]fail.Invalid{fail.NewInvalid(fail.NewCode("historyconsent.reason.empty"),
			fail.NewPart("code"))}))
	}
	return out.Ok(Reason{code: code, args: args, text: text})
}

// ReasonVisitor is told the reason's code, each argument in order and its words.
type ReasonVisitor interface {
	VisitReasonCode(ReasonCode)
	VisitReasonArg(ReasonArg)
	VisitReasonText(ReasonText)
}

// Accept tells v the reason's parts; the zero Reason is a defect.
func (r Reason) Accept(v ReasonVisitor) {
	if r.code == (ReasonCode{}) {
		defect.Raise("historyconsent.Reason.Accept", "the zero Reason")
	}
	v.VisitReasonCode(r.code)
	for _, a := range r.args {
		v.VisitReasonArg(a)
	}
	v.VisitReasonText(r.text)
}

// StopBy says who wrote a STOP: the owner's tool ("tool"), the driver itself ("driver"), or nobody recorded (a STOP
// written by hand). The zero StopBy is the unrecorded hand-made stop.
type StopBy struct{ stopBy string }

// ParseStopBy is the writer word raw carries; any word, including empty, is accepted (a newer writer stays as itself).
func ParseStopBy(raw string) (out outcome.Of[StopBy, Fail]) {
	return out.Ok(StopBy{stopBy: raw})
}

// Wire is the writer as the record carries it. Adapters only.
func (b StopBy) Wire() string { return b.stopBy }

// Stop is the STOP record: the halt that withholds every read until the owner resumes or removes the file.
// The zero Stop is no recorded halt; the file's presence is the stopped fact, and a hand-made file reads as a
// stop_file reason.
type Stop struct {
	at     instant.Instant
	reason Reason
	by     StopBy
	source SourceID
}

// RestoreStop is the STOP record of its restored parts. A zero time is allowed: a hand-made STOP file has no
// timestamp.
func RestoreStop(at instant.Instant, reason Reason, by StopBy, source SourceID) (out outcome.Of[Stop, Fail]) {
	return out.Ok(Stop{at: at, reason: reason, by: by, source: source})
}

// StopVisitor is told the STOP record's parts, including the reason's code, arguments and words.
type StopVisitor interface {
	VisitStopAt(instant.Instant)
	VisitStopReasonCode(ReasonCode)
	VisitStopReasonArg(ReasonArg)
	VisitStopReasonText(ReasonText)
	VisitStopBy(StopBy)
	VisitStopSource(SourceID)
}

// Accept tells v the record's parts.
func (s Stop) Accept(v StopVisitor) {
	v.VisitStopAt(s.at)
	s.reason.Accept(stopReasonVisitor{v})
	v.VisitStopBy(s.by)
	v.VisitStopSource(s.source)
}

// stopReasonVisitor forwards a Reason's parts to a StopVisitor.
type stopReasonVisitor struct{ v StopVisitor }

func (r stopReasonVisitor) VisitReasonCode(c ReasonCode) { r.v.VisitStopReasonCode(c) }
func (r stopReasonVisitor) VisitReasonArg(a ReasonArg)   { r.v.VisitStopReasonArg(a) }
func (r stopReasonVisitor) VisitReasonText(t ReasonText) { r.v.VisitStopReasonText(t) }

// textRule adds the empty-text rule for raw to parts.
func textRule(parts []fail.Invalid, raw, code, part string) []fail.Invalid {
	if strings.TrimSpace(raw) == "" {
		return append(parts, fail.NewInvalid(fail.NewCode(code), fail.NewPart(part)))
	}
	return parts
}
