package recapalgo

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	minutesalgo "github.com/nwverse/persona/server/extensions/recording/minutesalgo"
)

// ErrUnusable is returned when the answer cites nothing and says no summary:
// the host maps it to its own unusable-answer sentinel and counts a failed try.
var ErrUnusable = errors.New("day recap answer cites no line and has no summary")

// TaskKey is what makes a recap's action the same task in any version: who and
// what, trimmed and case-folded, hashed (meta.json keeps it and is searched).
// Verbatim move of writers.recapTaskKey.
func TaskKey(who, what string) string {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	h := sha256.Sum256([]byte(norm(who) + "\x00" + norm(what)))
	return hex.EncodeToString(h[:12])
}

// KeepRecapTodos gives actions the to-dos made of the same task in any version
// of the recap: same who and what, said within TodoNearSeconds of it, the
// nearest first; each to-do goes to one action at most. True when it gave any.
// It mutates the actions' TodoID. Verbatim move of writers.keepRecapTodos.
func KeepRecapTodos(actions []Action, todos []Todo) bool {
	used, gave := map[TodoID]bool{}, false
	for i := range actions {
		if actions[i].TodoID != "" {
			used[actions[i].TodoID] = true
		}
	}
	for i := range actions {
		a := &actions[i]
		if a.TodoID != "" {
			continue
		}
		key, best, gap := TaskKey(a.Who, a.What), TodoID(""), math.Inf(1)
		for _, t := range todos {
			if d := math.Abs(t.At - a.At); t.Task == key && !used[t.Todo] && d <= TodoNearSeconds && d < gap {
				best, gap = t.Todo, d
			}
		}
		if best != "" {
			a.TodoID, used[best], gave = best, true, true
		}
	}
	return gave
}

// MeetingNear reports whether known meeting m is there when an entry
// from–to is: a meeting recording's span overlaps it, a calendar item starts in
// it or within MeetingNear of it. Verbatim move of writers.meetingNear.
func MeetingNear(m Meeting, from, to time.Time) bool {
	if !m.To.IsZero() {
		return !m.From.After(to) && !m.To.Before(from)
	}
	return !m.From.Before(from.Add(-MeetingNearWindow)) && !m.From.After(to.Add(MeetingNearWindow))
}

// WithdrawRepaired takes out of rc what an upload no longer says and gives it
// the upload's gaps; false when nothing changed. starts is the set of segment
// starts the upload still has text for; coverageGaps are its coverage gaps. It
// is the pure slice-filter part of writers.withdrawRepaired.
func WithdrawRepaired(rc *Recap, starts map[float64]bool, coverageGaps []Gap) bool {
	var erased, gaps []Gap
	if len(coverageGaps) > 0 {
		gaps = GapsWithin(coverageGaps, rc.Covers.From, rc.Covers.To)
		for _, g := range coverageGaps {
			if g.Reason == GapErased {
				erased = append(erased, g)
			}
		}
	}
	overlaps := func(from, to float64) bool {
		return slices.ContainsFunc(erased, func(g Gap) bool { return g.From <= to && g.To >= from })
	}
	// gone: at no longer starts a line with text, or (the phone's own log disagreeing) lies in an erased gap.
	gone := func(at float64) bool { return !starts[at] || overlaps(at, at) }
	changed := rc.Summary != ""
	rc.Summary = "" // it may quote anything the PUT took out
	timeline := rc.Timeline[:0]
	for _, en := range rc.Timeline {
		if overlaps(en.From, en.To) {
			changed = true
			continue
		}
		n := len(en.Points)
		en.Points = slices.DeleteFunc(en.Points, func(p Point) bool { return gone(p.At) })
		changed = changed || len(en.Points) != n
		if len(en.Points) > 0 {
			timeline = append(timeline, en)
		}
	}
	rc.Timeline = timeline
	n := len(rc.Actions)
	rc.Actions = slices.DeleteFunc(rc.Actions, func(a Action) bool { return gone(a.At) })
	changed = changed || len(rc.Actions) != n
	if !slices.Equal(rc.Gaps, gaps) {
		rc.Gaps, changed = gaps, true
	}
	return changed
}

// BuildDayRecap checks the model's recap against the lines read: every point and
// action must cite a line a point or action of the notes cites (noted), a
// person must be named in what was read, a due date must be a real day from the
// recording's day on (within a year). An entry's span is its first and last
// lines' when the notes have them (noted or an entry's bounds), and always
// takes in its points; one in a meeting recording's span is that meeting, else
// the known meeting the model named by number when it is there at that time
// (MeetingNear), else a calendar item starting in it; a meeting named that is
// not keeps the kind the model judged, without it. The same action said again
// within TodoNearSeconds is one; said again later in the day it is another. An
// answer that cites nothing and says nothing is ErrUnusable. It is a verbatim
// move of writers.buildDayRecap.
func BuildDayRecap(in BuildInput) (*Recap, error) {
	a := in.Answer
	at := map[int]float64{}
	var saidB strings.Builder
	for _, l := range in.Read {
		at[l.N] = l.At
		saidB.WriteString(l.Text)
		saidB.WriteByte('\n')
	}
	raw := saidB.String()
	named := func(who string) string {
		if who = oneLine(who); who != "" && minutesalgo.Spoken(raw, who) {
			return who
		}
		return ""
	}
	cited := 0
	line := func(l int) (float64, bool) {
		sec, ok := at[l]
		if !ok || !in.Noted[l] {
			return 0, false
		}
		cited++
		return sec, true
	}
	rc := &Recap{Day: in.Day, Covers: Span{From: 0, To: in.CoverTo}, Summary: clipRunes(a.Summary, SummaryRunes)}
	rc.Gaps = GapsWithin(in.CoverageGaps, 0, in.CoverTo)
	for _, x := range a.Timeline {
		en := Entry{Kind: NormalizeEntryKind(x.Kind), Title: clipRunes(x.Title, TitleRunes)}
		seen := map[string]bool{}
		for _, p := range x.Points {
			t := clipText(p.Text)
			if t == "" || seen[t] {
				continue
			}
			if sec, ok := line(p.Line); ok {
				seen[t] = true
				en.Points = append(en.Points, Point{Text: t, At: sec, Who: named(p.Who)})
			}
		}
		if len(en.Points) == 0 {
			continue
		}
		sort.SliceStable(en.Points, func(i, j int) bool { return en.Points[i].At < en.Points[j].At })
		en.Points = firstN(en.Points, EntryPoints)
		en.From, en.To = en.Points[0].At, en.Points[len(en.Points)-1].At
		span := func(l int) (float64, bool) {
			sec, ok := at[l]
			return sec, ok && (in.Noted[l] || in.Bounds[l])
		}
		if sec, ok := span(x.FromLine); ok && sec < en.From {
			en.From = sec
		}
		if sec, ok := span(x.ToLine); ok && sec > en.To {
			en.To = sec
		}
		// Which known meeting it is: the meeting recording it lies in, else the one the model named, else a calendar
		// item starting in it.
		from, to := in.StartedAt.Add(seconds(en.From)), in.StartedAt.Add(seconds(en.To))
		mid := from.Add(to.Sub(from) / 2)
		inRecording := slices.IndexFunc(in.Meetings, func(m Meeting) bool {
			return m.Ref.Kind == RefRecording && !mid.Before(m.From) && !mid.After(m.To)
		})
		startsIn := slices.IndexFunc(in.Meetings, func(m Meeting) bool {
			return m.Ref.Kind != RefRecording && !m.From.Before(from) && !m.From.After(to)
		})
		switch i := x.Meeting; {
		case inRecording >= 0:
			ref := in.Meetings[inRecording].Ref
			en.Meeting, en.Kind = &ref, EntryMeeting
		case i >= 1 && i <= len(in.Meetings) && MeetingNear(in.Meetings[i-1], from, to):
			ref := in.Meetings[i-1].Ref
			en.Meeting, en.Kind = &ref, EntryMeeting
		case startsIn >= 0:
			ref := in.Meetings[startsIn].Ref
			en.Meeting, en.Kind = &ref, EntryMeeting
		}
		if en.Title == "" {
			en.Title = clipRunes(en.Points[0].Text, 40)
			if en.Meeting != nil && en.Meeting.Name != "" {
				en.Title = en.Meeting.Name
			}
		}
		rc.Timeline = append(rc.Timeline, en)
	}
	said := map[string][]float64{} // an action's task (TaskKey) → when each one kept was said
	for _, x := range a.Actions {
		t := clipText(x.What)
		if t == "" {
			continue
		}
		sec, ok := line(x.Line)
		if !ok {
			continue
		}
		// The same task for two people is two actions, and so is one said again hours later.
		who := named(x.Who)
		key := TaskKey(who, t)
		if slices.ContainsFunc(said[key], func(at float64) bool { return math.Abs(at-sec) <= TodoNearSeconds }) {
			continue
		}
		said[key] = append(said[key], sec)
		by := oneLine(x.By)
		due := ""
		if by != "" {
			due = minutesalgo.DueDate(x.DueDate, in.Day)
		}
		rc.Actions = append(rc.Actions, Action{Who: who, What: t, By: by, DueDate: due, At: sec})
	}
	if cited == 0 && rc.Summary == "" {
		return nil, ErrUnusable
	}
	sort.SliceStable(rc.Timeline, func(i, j int) bool {
		if rc.Timeline[i].From != rc.Timeline[j].From {
			return rc.Timeline[i].From < rc.Timeline[j].From
		}
		return rc.Timeline[i].To < rc.Timeline[j].To
	})
	rc.Timeline = firstN(rc.Timeline, MaxEntries)
	sort.SliceStable(rc.Actions, func(i, j int) bool { return rc.Actions[i].At < rc.Actions[j].At })
	rc.Actions = minutesalgo.SpreadN(rc.Actions, ActionMax)
	for i := range rc.Actions {
		rc.Actions[i].ID = ActionID("a" + strconv.Itoa(i+1))
	}
	return rc, nil
}
