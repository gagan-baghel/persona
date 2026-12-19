package utterance

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Arrival is one line of the owner's as it joins the queue: where it is, when it arrived, through which channel, what
// says it is theirs, and their words. It joins pending; a triage sorts it later. The zero Arrival is no line; only
// Build makes one, and Accept raises a defect on it.
type Arrival struct {
	place   Place
	at      instant.Instant
	channel Channel
	source  Source
	words   Words
}

// ArrivalAtStep is the builder's stage for when the line arrived. The zero ArrivalAtStep is a skipped stage, and Build
// refuses what it leaves out.
type ArrivalAtStep struct{ arrivalAtStep Arrival }

// ArrivalChannelStep is the builder's stage for the channel. The zero ArrivalChannelStep is a skipped stage, and Build
// refuses what it leaves out.
type ArrivalChannelStep struct{ arrivalChannelStep Arrival }

// ArrivalSourceStep is the builder's stage for the source. The zero ArrivalSourceStep is a skipped stage, and Build
// refuses what it leaves out.
type ArrivalSourceStep struct{ arrivalSourceStep Arrival }

// ArrivalWordsStep is the builder's stage for the words. The zero ArrivalWordsStep is a skipped stage, and Build
// refuses what it leaves out.
type ArrivalWordsStep struct{ arrivalWordsStep Arrival }

// ArrivalBuilder is the builder's last stage. The zero ArrivalBuilder is a skipped stage, and Build refuses what it
// leaves out.
type ArrivalBuilder struct{ arrivalBuilder Arrival }

// NewArrivalBuilder starts the line at place: then when it arrived, its channel, its source and its words.
func NewArrivalBuilder(place Place) ArrivalAtStep {
	return ArrivalAtStep{arrivalAtStep: Arrival{place: place}}
}

// At is when the line arrived.
func (stage ArrivalAtStep) At(at instant.Instant) ArrivalChannelStep {
	a := stage.arrivalAtStep
	a.at = at
	return ArrivalChannelStep{arrivalChannelStep: a}
}

// Channel is where the owner wrote it.
func (stage ArrivalChannelStep) Channel(channel Channel) ArrivalSourceStep {
	a := stage.arrivalChannelStep
	a.channel = channel
	return ArrivalSourceStep{arrivalSourceStep: a}
}

// Source is what says it is theirs.
func (stage ArrivalSourceStep) Source(source Source) ArrivalWordsStep {
	a := stage.arrivalSourceStep
	a.source = source
	return ArrivalWordsStep{arrivalWordsStep: a}
}

// Words are what they wrote.
func (stage ArrivalWordsStep) Words(words Words) ArrivalBuilder {
	a := stage.arrivalWordsStep
	a.words = words
	return ArrivalBuilder{arrivalBuilder: a}
}

// Build is the line, pending, or every part a skipped stage or a value that is none left out, in order.
func (b ArrivalBuilder) Build() (out outcome.Of[Arrival, Fail]) {
	a := b.arrivalBuilder
	if parts := a.wrongParts(); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(a)
}

// wrongParts is every part of a a rule refuses, in order.
func (a Arrival) wrongParts() []fail.Invalid {
	var noPlace Place
	var noChannel Channel
	var noSource Source
	var noWords Words
	var parts []fail.Invalid
	parts = wrong(parts, a.place != noPlace, "utterance.arrival.no_place", "place")
	parts = wrong(parts, a.at.Known(), "utterance.arrival.no_time", "at")
	parts = wrong(parts, a.channel != noChannel, "utterance.arrival.no_channel", "channel")
	parts = wrong(parts, a.source != noSource, "utterance.arrival.no_source", "source")
	return wrong(parts, a.words != noWords, "utterance.arrival.no_words", "words")
}

// ArrivalVisitor is told where the line is and when it arrived, then its channel, its source and its words.
type ArrivalVisitor interface {
	VisitArrival(place Place, at instant.Instant)
	VisitChannel(channel Channel)
	VisitSource(source Source)
	VisitWords(words Words)
}

// Accept tells v where the line is and when it arrived, then its channel, its source and its words; the zero Arrival
// is a defect.
func (a Arrival) Accept(v ArrivalVisitor) {
	if a.place == (Place{}) {
		defect.Raise("utterance.Arrival.Accept", "the zero Arrival")
	}
	v.VisitArrival(a.place, a.at)
	v.VisitChannel(a.channel)
	v.VisitSource(a.source)
	v.VisitWords(a.words)
}
