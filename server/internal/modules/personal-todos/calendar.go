package personaltodos

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

const dayLayout = "2006-01-02"

type calendarEntry struct {
	ID        modapi.PersonalTodoID   `json:"id"`
	Title     string                  `json:"title"`
	Day       string                  `json:"day"`
	DueAt     modapi.PersonalTodoTime `json:"due_at,omitzero"`
	AllDay    bool                    `json:"all_day"`
	Done      bool                    `json:"done"`
	Reminding bool                    `json:"reminding"`
}

func (s service) calendar(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	from, to := query.Get("from"), query.Get("to")
	if _, err := time.Parse(dayLayout, from); err != nil {
		s.fail(w, modapi.ErrPersonalTodoInvalid)
		return
	}
	if _, err := time.Parse(dayLayout, to); err != nil || to <= from {
		s.fail(w, modapi.ErrPersonalTodoInvalid)
		return
	}
	showDone := false
	if raw := query.Get("show_done"); raw != "" {
		var err error
		if showDone, err = strconv.ParseBool(raw); err != nil {
			s.fail(w, modapi.ErrPersonalTodoInvalid)
			return
		}
	}
	ctx := r.Context()
	items, err := s.port.List(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	loc := s.port.Location(ctx)
	writeJSON(w, http.StatusOK, struct {
		TimeZone string          `json:"time_zone"`
		Entries  []calendarEntry `json:"entries"`
	}{loc.String(), calendarEntries(items, loc, from, to, showDone)})
}

// Calendar days are civil dates. A date-only due belongs to that date in every zone, while a timed due belongs
// to the day containing that instant in the owner's zone. An undated item has no calendar entry, and neither has a
// task with a schedule (schedule_only): the calendar holds the personal to-dos the list holds, so a task's
// supervision deadline is not moved from here.
func calendarEntries(items []modapi.PersonalTodo, loc *time.Location, from, to string, showDone bool) []calendarEntry {
	out := []calendarEntry{}
	for _, item := range items {
		done := !item.DoneAt.IsZero()
		if item.ScheduleOnly || done && !showDone {
			continue
		}
		day := item.DueDate
		allDay := item.DueAt.IsZero()
		if !allDay {
			day = item.DueAt.Time().In(loc).Format(dayLayout)
		}
		if day < from || day >= to {
			continue
		}
		out = append(out, calendarEntry{ID: item.ID, Title: item.Title, Day: day, DueAt: item.DueAt,
			AllDay: allDay, Done: done, Reminding: !done && !item.RemindAt.IsZero() && item.RemindedAt.IsZero()})
	}
	slices.SortFunc(out, func(a, b calendarEntry) int {
		if byDay := cmp.Compare(a.Day, b.Day); byDay != 0 {
			return byDay
		}
		if a.AllDay != b.AllDay {
			if a.AllDay {
				return -1
			}
			return 1
		}
		if !a.AllDay {
			if byTime := a.DueAt.Time().Compare(b.DueAt.Time()); byTime != 0 {
				return byTime
			}
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}
