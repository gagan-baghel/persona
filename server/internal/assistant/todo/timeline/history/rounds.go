// Package history decodes stored to-do history and projects timeline rounds,
// results and recaps into the shapes shared by all clients.
//
//persona:layer adapter
package history

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/timeline"
	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/timelinewire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Derive works out one to-do's timeline from its stores.
func Derive(in timelinewire.Input) timelinewire.Derived {
	r := &reader{in: &in, changes: map[string]change{}}
	r.read()
	slices.SortFunc(r.items, byTime)
	events := make([]timeline.Event, len(r.items))
	for i, it := range r.items {
		var day string
		if it.bg {
			day = it.e.At.In(r.zone()).Format("2006-01-02")
		}
		events[i] = timeline.ParseEvent(it.e.ID, it.action, day)
	}
	// Sub keeps full precision even for dates outside the UnixNano range.
	ids := timeline.Group(events, func(i, j int) int64 {
		return r.items[i].e.At.Sub(r.items[j].e.At).Nanoseconds()
	})
	return timelinewire.Derived{Rounds: r.rounds(events, ids), Results: r.results(), Recap: r.recap(events, ids)}
}

// byTime orders items by time, then id.
func byTime(a, b *item) int {
	return cmp.Or(a.e.At.Compare(b.e.At), strings.Compare(a.e.ID, b.e.ID))
}

// round is a round being put together: the wire round, and the items it holds (its header's included).
type round struct {
	out   assistantwire.TodoRound
	items []*item
}

// Project headers before assigning entries. A run link or decision
// can have been written before the instruction it belongs to.
func (r *reader) rounds(events []timeline.Event, ids []timeline.RoundID) []assistantwire.TodoRound {
	start := &round{out: assistantwire.TodoRound{ID: "start", Kind: assistantwire.TodoRoundKindStart, Header: r.request}}
	byID := map[string]*round{"start": start}
	var rounds []*round
	for i, it := range r.items {
		id := ids[i].Wire()
		switch {
		case events[i].OpensRound():
			byID[id] = &round{out: assistantwire.TodoRound{ID: id, Kind: assistantwire.TodoRoundKindOwner, At: it.e.At, Header: &it.e}}
		case it.bg && byID[id] == nil:
			byID[id] = &round{out: assistantwire.TodoRound{ID: id, Kind: assistantwire.TodoRoundKindBackground, At: it.e.At}}
		default:
			continue
		}
		rounds = append(rounds, byID[id])
	}
	for i, it := range r.items {
		rd := byID[ids[i].Wire()]
		rd.items = append(rd.items, it)
	}
	for _, rd := range rounds {
		rd.collapse()
	}
	slices.SortFunc(rounds, func(a, b *round) int {
		return cmp.Or(a.out.At.Compare(b.out.At), strings.Compare(a.out.ID, b.out.ID))
	})
	start.collapse()
	if start.out.Header != nil {
		start.out.At = start.out.Header.At
	} else if len(start.out.Entries) > 0 {
		start.out.At = start.out.Entries[0].At
	}
	if start.out.Header != nil || len(start.out.Entries) > 0 {
		rounds = append([]*round{start}, rounds...)
	}
	if latest := latestRound(rounds); latest != nil {
		r.live(latest)
	}
	out := make([]assistantwire.TodoRound, 0, len(rounds))
	for _, rd := range rounds {
		out = append(out, rd.out)
	}
	return out
}

func (r *reader) zone() *time.Location {
	if r.in.Loc != nil {
		return r.in.Loc
	}
	return time.UTC
}

// latestRound is the round a run line is live in: the latest round that is not a Background one.
func latestRound(rounds []*round) *round {
	for i := len(rounds) - 1; i >= 0; i-- {
		if rounds[i].out.Kind != assistantwire.TodoRoundKindBackground {
			return rounds[i]
		}
	}
	return nil
}

// ItemDetail projects the timeline onto the to-do the manager lists.
func ItemDetail(d timelinewire.Derived) assistantwire.TodoItemDetail {
	total, rounds := len(d.Rounds), Latest(d.Rounds, timeline.PaperRounds)
	if rounds == nil {
		rounds = []assistantwire.TodoRound{} // a to-do with no rounds yet: [], told apart from an older manager's none
	}
	return assistantwire.TodoItemDetail{Rounds: rounds, RoundsTotal: &total, Recap: d.Recap, Results: d.Results}
}

// Latest are the n rounds the paper shows of a timeline's rounds (oldest first): the latest n that are not Background
// ones, where the work and the owner's asks are; with fewer, the latest Background ones make up the rest. Oldest
// first, as in the timeline. A Background round of today can begin after the round that holds the open ask, which the
// paper must not lose.
func Latest(rounds []assistantwire.TodoRound, n int) []assistantwire.TodoRound {
	background := make([]bool, len(rounds))
	for i, rd := range rounds {
		background[i] = rd.Kind == assistantwire.TodoRoundKindBackground
	}
	take := timeline.ParseSelection(background, n)
	var out []assistantwire.TodoRound
	for i, rd := range rounds {
		if take.Includes(i) {
			out = append(out, rd)
		}
	}
	return out
}

// runLineID is the id of run key's line in round (R4); an unnamed run's key is "?".
func runLineID(key, round string) string { return "run:" + cmp.Or(key, "?") + "@" + round }

// collapse writes the round's entries (R4): its items but the header, oldest first, each run's turns as one line at
// its latest turn: that turn's summary, or interrupted when it was cut off, and how many turns there were.
func (rd *round) collapse() {
	out := make([]assistantwire.TodoTimelineEntry, 0, len(rd.items))
	lines := map[string]int{}
	for _, it := range rd.items {
		switch {
		case rd.out.Header == &it.e:
			continue
		case it.turn == nil:
			out = append(out, it.e)
			continue
		}
		e := it.e
		e.ID, e.Turns = runLineID(it.turn.key, rd.out.ID), 1
		if it.turn.interrupted {
			e.Line = line(lineInterrupted, "run", title(it.turn.run))
		}
		if i, ok := lines[it.turn.key]; ok {
			e.Turns += out[i].Turns
			out[i] = e
			continue
		}
		lines[it.turn.key] = len(out)
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b assistantwire.TodoTimelineEntry) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID))
	})
	rd.out.Entries = out
}

// live marks, in round rd, the line of every run that works now (its session's state is working): live, saying what
// it does now when its session says (its activity, else the first line of its latest text), and no longer interrupted.
// A run that has had no turn in the round yet gets a line of its own, from when it has worked (not before the round
// began).
func (r *reader) live(rd *round) {
	for _, a := range r.in.Todo.Agents {
		if a.ReleasedAt != nil || a.StartError != "" {
			continue
		}
		s := r.session(a.MachineID, a.SessionID)
		if s == nil || s.State != proto.StateWorking {
			continue
		}
		key, run := runKey(a.MachineID, a.SessionID), r.ref(a.MachineID, a.SessionID)
		text := s.Activity
		if text == "" {
			text = firstLine(s.LastText)
		}
		id := runLineID(key, rd.out.ID)
		if i := slices.IndexFunc(rd.out.Entries, func(e assistantwire.TodoTimelineEntry) bool { return e.ID == id }); i >= 0 {
			e := &rd.out.Entries[i]
			e.Type, e.Line, e.Live, e.Text = assistantwire.TodoEntryTypeRun, nil, true, cmp.Or(text, e.Text)
			continue
		}
		since := s.StateSince
		if since.IsZero() {
			since = s.UpdatedAt
		}
		if since.Before(rd.out.At) {
			since = rd.out.At
		}
		rd.out.Entries = append(rd.out.Entries, assistantwire.TodoTimelineEntry{ID: id, Type: assistantwire.TodoEntryTypeRun,
			At: since.UTC(), Actor: assistantwire.TodoActor{Kind: assistantwire.TodoActorKindRun, Run: run}, Run: run,
			Text: text, Live: true})
	}
	slices.SortFunc(rd.out.Entries, func(a, b assistantwire.TodoTimelineEntry) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID))
	})
}

// firstLine is the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
