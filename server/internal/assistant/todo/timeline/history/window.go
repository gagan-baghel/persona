package history

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/timelinewire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Window is the timeline of a to-do whose feed items were cut at the manager's feed cap: the rounds that began at or
// after the oldest item kept, worked out only from what is no older than that item (its decisions, brief log and
// ledger reviews are cut at the same time as its feed), so that every round served is whole and a round read again
// after newer items is the same round. Earlier rounds are not served, so rounds_total and more count from there, and
// a recap that began in a round left out starts at the first one served.
func Window(in timelinewire.Input) timelinewire.Derived {
	cut := in.Feed[0].At
	for _, f := range in.Feed {
		if f.At.Before(cut) {
			cut = f.At
		}
	}
	in.Decisions = slices.DeleteFunc(in.Decisions, func(d timelinewire.Decision) bool { return d.CreatedAt.Before(cut) })
	if b := in.Todo.Brief; b != nil {
		b.Log = slices.DeleteFunc(b.Log, func(e timelinewire.BriefEvent) bool { return e.At.Before(cut) })
	}
	if v := in.Todo.Supervision; v != nil {
		v.Reviews = slices.DeleteFunc(v.Reviews, func(r timelinewire.Review) bool { return r.At.Before(cut) })
	}
	d := Derive(in)
	d.Rounds = slices.DeleteFunc(d.Rounds, func(r assistantwire.TodoRound) bool { return r.At.Before(cut) })
	if d.Recap != nil && !slices.ContainsFunc(d.Rounds, func(r assistantwire.TodoRound) bool { return r.ID == d.Recap.Round }) {
		if len(d.Rounds) == 0 {
			d.Recap = nil
		} else {
			d.Recap.Round = d.Rounds[0].ID
		}
	}
	return d
}
