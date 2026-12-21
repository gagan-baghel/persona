package personaltodos

import (
	"cmp"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

// dueBoard is the checklist's active items (not done, not set aside for Someday) split by when they are due, the way
// the To-dos board's `due` splits the open to-dos (#19376, assistant/todo/duegroups) and in the same JSON shape, so a
// client reads both alike and the same item lands in the same bucket everywhere. The module cannot import that
// package (modules reach the core through modapi), so the rule is written again here; spec/fixtures/due-groups holds
// the cases both pass.
type dueBoard struct {
	Groups []dueGroup `json:"groups"`
	// NextBoundary is the first moment after now an item changes bucket, absent when none will.
	NextBoundary time.Time `json:"next_boundary,omitzero"`
	// Zone is the owner's time zone the buckets were made in, absent for the machine's own (the owner's unknown).
	Zone string `json:"zone,omitempty"`
}

type dueGroup struct {
	Key          string                  `json:"key"`
	TotalCount   int                     `json:"total_count"`
	VisibleCount int                     `json:"visible_count"`
	TodoIDs      []modapi.PersonalTodoID `json:"todo_ids"`
}

// dueMember is one active item as the buckets read it: where it stands in the list (its tie-break), when it falls
// due and the start of the owner's day that is.
type dueMember struct {
	index   int
	id      modapi.PersonalTodoID
	at, day time.Time
	allDay  bool
	dated   bool
}

// somedayNoDate matches db.SomedayNoDate: Someday with no wake-up date, which never returns to a bucket on its own.
var somedayNoDate = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// dueGroups splits items (in the list's order) at now, in loc. Each active item goes in exactly one bucket:
//
//   - overdue: now has reached the moment it falls due (its due_at, or the midnight that ends its due day); the most
//     recently due first.
//   - due_today: due later today, in loc; the all-day ones first, then by time.
//   - later: due on a later day, by day (all-day first, then by time), then the ones without a due date.
//
// Ties keep the list's order, and every bucket is listed, an empty one too.
func dueGroups(items []modapi.PersonalTodo, now time.Time, loc *time.Location) dueBoard {
	y, m, d := now.In(loc).Date()
	today := dueDayStart(y, m, d, loc)
	var overdue, dueToday, later []dueMember
	var next time.Time
	soonest := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for i, item := range items {
		if !item.DoneAt.IsZero() {
			continue
		}
		if !item.SomedayUntil.IsZero() {
			if until := item.SomedayUntil.Time(); until.After(now) {
				if until.Before(somedayNoDate) {
					soonest(until)
				}
				continue
			}
		}
		mb := dueMoments(item, loc)
		mb.index, mb.id = i, item.ID
		switch {
		case mb.dated && !now.Before(mb.at):
			overdue = append(overdue, mb)
		case mb.dated && mb.day.Equal(today):
			dueToday = append(dueToday, mb)
			soonest(mb.at)
		default:
			later = append(later, mb)
			if mb.dated {
				soonest(mb.day)
			}
		}
	}
	slices.SortStableFunc(overdue, func(a, b dueMember) int { return cmp.Or(b.at.Compare(a.at), a.index-b.index) })
	slices.SortStableFunc(dueToday, dueSoonestFirst)
	slices.SortStableFunc(later, dueSoonestFirst)
	out := dueBoard{Groups: []dueGroup{
		dueGroupOf("overdue", overdue),
		dueGroupOf("due_today", dueToday),
		dueGroupOf("later", later),
	}}
	if !next.IsZero() {
		out.NextBoundary = next.In(loc)
	}
	if name := loc.String(); name != "Local" {
		out.Zone = name
	}
	return out
}

// dueMoments is when item falls due (its due_at, or the midnight in loc that ends its due date) and the midnight in
// loc that starts that day; allDay says it is due on a day rather than at a moment. Undated (or an unreadable date)
// leaves dated false.
func dueMoments(item modapi.PersonalTodo, loc *time.Location) dueMember {
	if !item.DueAt.IsZero() {
		at := item.DueAt.Time()
		y, m, d := at.In(loc).Date()
		return dueMember{at: at, day: dueDayStart(y, m, d, loc), dated: true}
	}
	if item.DueDate == "" {
		return dueMember{}
	}
	date, err := time.Parse("2006-01-02", item.DueDate)
	if err != nil {
		return dueMember{}
	}
	y, m, d := date.Date()
	return dueMember{at: dueDayStart(y, m, d+1, loc), day: dueDayStart(y, m, d, loc), allDay: true, dated: true}
}

// dueDayStart is the first instant of calendar date year-month-day in loc. Where the clocks jump forward at midnight
// (America/Havana, America/Santiago), Go normalizes the nonexistent midnight back to 23:00 the evening before;
// ZoneBounds resolves the transition instant that begins the day.
func dueDayStart(year int, month time.Month, day int, loc *time.Location) time.Time {
	y, m, d := time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if t.Year() != y || t.Month() != m || t.Day() != d {
		_, end := t.ZoneBounds()
		if !end.IsZero() {
			return end.In(loc)
		}
	}
	return t
}

// dueSoonestFirst orders dated items by their day, all-day before timed on the same day, then by time; the undated
// last; ties by the list's order.
func dueSoonestFirst(a, b dueMember) int {
	switch {
	case a.dated != b.dated:
		if a.dated {
			return -1
		}
		return 1
	case !a.dated:
		return a.index - b.index
	}
	allDay := func(m dueMember) int {
		if m.allDay {
			return 0
		}
		return 1
	}
	return cmp.Or(a.day.Compare(b.day), allDay(a)-allDay(b), a.at.Compare(b.at), a.index-b.index)
}

func dueGroupOf(key string, members []dueMember) dueGroup {
	ids := make([]modapi.PersonalTodoID, len(members))
	for i, m := range members {
		ids[i] = m.id
	}
	return dueGroup{Key: key, TotalCount: len(ids), VisibleCount: len(ids), TodoIDs: ids}
}
