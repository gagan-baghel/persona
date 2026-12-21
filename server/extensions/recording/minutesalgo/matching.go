package minutesalgo

import (
	"strings"
	"time"
	"unicode"
)

// MatchCalendar selects the calendar item a recording overlaps: one starting at
// most the ahead allowance before the start and before the end (the caller
// supplies the window bounds), the closest start winning, and the first kind
// slice that has any candidate winning over later kinds (an event before a
// video call). It returns the winning kind-slice index and the item index in
// that slice, or -1, -1 when none matches. A zero recording start matches
// nothing, mirroring recordingwire.MatchWindow's damaged-recording rule. It is a
// verbatim move of writers.matchCalendar's selection.
func MatchCalendar(w CalendarWindow, kinds ...[]CalendarItem) (kind, idx int) {
	kind, idx = -1, -1
	if w.Start.IsZero() {
		return -1, -1
	}
	for ki, items := range kinds {
		best := -1
		var gap time.Duration
		for ii, it := range items {
			if it.At.IsZero() || strings.TrimSpace(it.Title) == "" || !inCalendarWindow(w, it.At) {
				continue
			}
			g := it.At.Sub(w.Start)
			if g < 0 {
				g = -g
			}
			if best == -1 || g < gap {
				best, gap = ii, g
			}
		}
		if best != -1 {
			return ki, best
		}
	}
	return -1, -1
}

func inCalendarWindow(w CalendarWindow, at time.Time) bool {
	return !at.Before(w.From) && at.Before(w.To)
}

// MinutesPeople reports who attended: the people the meeting platform says
// joined when it named them, else the calendar attendees. joined is true only
// for the platform capture list. Verbatim move of writers.minutesPeople.
func MinutesPeople(in PeopleInput) (people []string, joined bool) {
	if len(in.CaptureParticipants) > 0 {
		return in.CaptureParticipants, true
	}
	if in.HasCalendar {
		return in.CalendarAttendees, false
	}
	return nil, false
}

// DueDate is s when it is a YYYY-MM-DD day from day (the meeting's,
// YYYY-MM-DD) to a year after it, else "". Days are compared as calendar dates
// (UTC midnights), so a time zone's missing midnight can't move one. Verbatim
// move of writers.dueDate.
func DueDate(s string, day string) string {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	from, err2 := time.Parse("2006-01-02", day)
	if err != nil || err2 != nil || d.Before(from) || d.After(from.AddDate(1, 0, 0)) {
		return ""
	}
	return d.Format("2006-01-02")
}

// Spoken reports whether name is said in text. A name in Latin letters must be
// a whole word written as given ("Ann" is not in "planning", "Will" is not
// "will"); any other (Chinese and the like, which have no word breaks) is found
// as it is. Verbatim move of writers.spoken.
func Spoken(text, name string) bool {
	latin := true
	for _, c := range name {
		if c > unicode.MaxASCII {
			latin = false
			break
		}
	}
	if !latin {
		return strings.Contains(strings.ToLower(text), strings.ToLower(name))
	}
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(name)
		if !WordByte(text, start-1) && !WordByte(text, end) {
			return true
		}
		i = start + 1
	}
}

// WordByte reports whether text[i] is an ASCII letter or digit (false outside
// text). Verbatim move of writers.wordByte.
func WordByte(text string, i int) bool {
	if i < 0 || i >= len(text) {
		return false
	}
	c := text[i]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// MinutesWhen renders "2006-01-02 15:04–16:10" in the user's zone (the end's
// date too when it is another day). Verbatim move of writers.minutesWhen.
func MinutesWhen(start, end time.Time, zone *time.Location) string {
	s := start.In(zone)
	e := end.In(zone)
	if s.Format("2006-01-02") == e.Format("2006-01-02") {
		return s.Format("2006-01-02 15:04") + "–" + e.Format("15:04")
	}
	return s.Format("2006-01-02 15:04") + "–" + e.Format("2006-01-02 15:04")
}

// TodoKey is the task key MinutesTaskKey uses: who NUL what.
func TodoKey(who, what string) string { return who + "\x00" + what }

// KeepTodos carries the to-dos made of the previous minutes' actions over to
// the same task for the same person in newActions, so minutes made again don't
// offer what the user already added. It mutates the TodoID field of newActions
// in place. Verbatim move of writers.keepTodos.
func KeepTodos(newActions, oldActions []TodoAction) {
	made := map[string]TodoID{}
	for _, a := range oldActions {
		if a.TodoID != "" {
			made[TodoKey(a.Who, a.What)] = a.TodoID
		}
	}
	for i := range newActions {
		if t, ok := made[TodoKey(newActions[i].Who, newActions[i].What)]; ok {
			newActions[i].TodoID = t
		}
	}
}
