// Package timeline pairs events in a to-do's history and assigns them to
// conversation rounds. The reader supplies events in time and ID order,
// elapsed nanoseconds and the owner's local days (spec/fixtures/todo-rounds).
//
//persona:layer core
package timeline

import "strings"

type source uint8

const (
	fromOther source = iota
	fromInstruction
	fromAnswered
	fromRelayAnswer
	fromManual
	fromCard
	fromLink
	fromThread
	fromResponse
)

// Action describes how an entry can pair with another. The zero Action is
// an ordinary entry that opens no round.
type Action struct {
	from         source
	decision     bool
	key, started string
}

// ParseInstruction associates an instruction with its feed ID and the run it started, if any.
func ParseInstruction(feed, started string) Action {
	return Action{from: fromInstruction, key: feed, started: started}
}

// ParseLink identifies the start of a run.
func ParseLink(run string) Action { return Action{from: fromLink, key: run} }

// ActionAnswered marks the owner's answer to a run's card.
func ActionAnswered() Action { return Action{from: fromAnswered} }

// ActionRelayAnswer marks the hub's relay of a choice.
func ActionRelayAnswer() Action { return Action{from: fromRelayAnswer} }

// ActionOwnerResponse is an answer recorded on a review alone.
func ActionOwnerResponse() Action { return Action{from: fromResponse} }

// ParseDecision ties a decision to its source message. Only a decision
// with a stored ID participates in instruction and relay matching.
func ParseDecision(origin, message string, recorded bool) Action {
	a := Action{key: message, decision: recorded}
	switch origin {
	case "manual":
		a.from = fromManual
	case "card":
		a.from = fromCard
	case "thread":
		a.from = fromThread
	}
	return a
}

func (a Action) IsLink() bool   { return a.from == fromLink }
func (a Action) IsManual() bool { return a.from == fromManual }
func (a Action) IsCard() bool   { return a.from == fromCard }
func (a Action) IsThread() bool { return a.from == fromThread }

// Event holds an entry's identity and pairing facts. The zero Event is an
// unnamed entry in the current round.
type Event struct {
	id     string
	action Action
	day    string
	join   string
}

// ParseEvent marks unsolicited supervision with its local day. Other events have no day.
func ParseEvent(id string, action Action, day string) Event {
	return Event{id: id, action: action, day: day}
}

// OpensRound reports whether this act still heads a round after pairing.
func (e Event) OpensRound() bool {
	switch e.action.from {
	case fromInstruction, fromAnswered, fromManual, fromCard, fromThread, fromResponse:
		return !e.Paired()
	}
	return false
}

// Paired excludes rows folded under an owner act from the recap.
func (e Event) Paired() bool { return e.join != "" }

// RoundID identifies a round across reads. The zero RoundID is no round.
type RoundID struct{ roundID string }

func (id RoundID) Wire() string { return id.roundID }

// Group pairs the reader's events in place and returns their round IDs in
// the same order. gap(i, j) is the signed difference between their times
// in nanoseconds. A paired row can precede its header (R1). Everything
// else follows the latest header (R2) or its own background day (R3).
func Group(events []Event, gap func(i, j int) int64) []RoundID {
	pair(events, gap)
	headers := map[string]RoundID{}
	for _, e := range events {
		if e.OpensRound() {
			headers[e.id] = RoundID{"r:" + e.id}
		}
	}
	rounds := make([]RoundID, len(events))
	current := RoundID{"start"}
	for i, e := range events {
		joined, hasHeader := headers[e.join]
		switch {
		case e.OpensRound():
			current = headers[e.id]
			rounds[i] = current
		case e.Paired() && hasHeader:
			rounds[i] = joined
		case e.day != "":
			rounds[i] = RoundID{"bg:" + e.day}
		default:
			rounds[i] = current
		}
	}
	return rounds
}

const (
	second      = 1_000_000_000   // nanoseconds
	pairWindow  = 10 * second     // two rows written in one go
	relayWindow = 5 * 60 * second // a resumed run can take five minutes to receive a decision
)

// pair folds decisions under their instruction or the first decision of
// their card, then folds that card under its nearest answer. A link goes
// with the instruction that started its run.
func pair(events []Event, gap func(i, j int) int64) {
	instructions := map[string]string{}
	byID := map[string]*Event{}
	for i := range events {
		e := &events[i]
		byID[e.id] = e
		if e.action.from == fromInstruction {
			instructions[e.action.key] = e.id
		}
	}
	cards := map[string]string{}
	for i := range events {
		e := &events[i]
		a := e.action
		if a.key == "" {
			continue
		}
		if id, ok := instructions[a.key]; a.decision && ok {
			e.join = id
		}
		if a.IsCard() && !e.Paired() {
			if first, ok := cards[a.key]; ok {
				e.join = first
			} else {
				cards[a.key] = e.id
			}
		}
	}
	for i := range events {
		e := &events[i]
		card := e.action.IsCard() && !e.Paired()
		relay := e.action.from == fromRelayAnswer
		if !card && !relay {
			continue
		}
		// A card matches the nearest answer. A relay matches the nearest
		// decision only if it was the owner's. Any other nearby decision
		// blocks the fallback to a choice relayed after a run resumed.
		var nearest, previous *Event
		best := int64(pairWindow)
		for j := range events {
			c := &events[j]
			d := gap(i, j)
			if relay && c.manualHeader() && d >= 0 && d <= relayWindow {
				previous = c
			}
			if card && c.action.from != fromAnswered || relay && !c.action.decision {
				continue
			}
			// Keep the first match on ties (earliest time, then least ID).
			if d < -pairWindow || d > pairWindow {
				continue
			}
			if d < 0 {
				d = -d
			}
			if nearest == nil || d < best {
				nearest, best = c, d
			}
		}
		if nearest == nil {
			nearest = previous
		}
		if nearest != nil && (card || nearest.manualHeader()) {
			e.join = nearest.id
		}
	}
	for _, in := range events {
		if in.action.started == "" {
			continue
		}
		for i := range events {
			e := &events[i]
			if e.action.IsLink() && e.action.key == in.action.started {
				e.join = in.id
			}
		}
	}
	for i := range events {
		e := &events[i]
		if to := byID[e.join]; to != nil && to.join != "" {
			e.join = to.join
		}
	}
}

func (e Event) manualHeader() bool { return e.action.IsManual() && !e.Paired() }

// PaperRounds is how many rounds the paper shows.
const PaperRounds = 2

// Selection marks the rounds shown on the paper. The zero Selection is empty.
type Selection struct{ selection []bool }

// ParseSelection favors the latest owner and start rounds, then fills any
// remaining places with the latest background rounds.
func ParseSelection(background []bool, n int) Selection {
	take := make([]bool, len(background))
	for _, bg := range []bool{false, true} {
		for i := len(background) - 1; i >= 0 && n > 0; i-- {
			if background[i] == bg {
				take[i], n = true, n-1
			}
		}
	}
	return Selection{take}
}

// Includes reports whether the round at i was selected.
func (s Selection) Includes(i int) bool { return s.selection[i] }

// PRURL compares change results independent of case, query, fragment and
// trailing slash. The zero PRURL is no change.
type PRURL struct{ prurl string }

// ParsePRURL builds the comparison key without changing the displayed URL.
func ParsePRURL(raw string) PRURL {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexAny(raw, "#?"); i >= 0 {
		raw = raw[:i]
	}
	return PRURL{strings.ToLower(strings.TrimRight(raw, "/"))}
}

func (u PRURL) Wire() string { return u.prurl }
