package briefingadapt

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

// The evening routine's facts about today's all-day recordings (#4741): those whose span overlaps the owner's today,
// as at the recap time, their parts merged by time. For the model only: never a row of the card, the brief item or a
// channel's message (BriefSnapshot keeps it apart in Day), so the routine's answer is where the user reads about the
// day besides the recap's own push.

const (
	DayRunes   = 4000 // what the section may take, all of it (BoundDay): entries from the middle of the day go first
	DayReasons = 6    // gap reasons given (those with the most time; the phone's own six fit); the rest are counted together
	DayRanges  = 5    // stretches of one gap reason given with their times (the longest); the rest are counted
	DayParts   = 5    // parts given (the first and the latest); those from the middle are counted
	DaySummary = 300
	DayTitle   = 60
	DayWhat    = 100

	recapStatePending = "pending"
	recapStateFailed  = "failed"
)

// Day is today's all-day recording as the evening routine's facts say it, at now in the owner's zone loc; nil without
// one today (or without the knowledge base).
func (r *Runner) Day(ctx context.Context, now time.Time, loc *time.Location) *modapi.BriefDay {
	if r.source == nil {
		return nil
	}
	day := r.source.day(ctx, now, cmp.Or(loc, time.UTC))
	if day != nil {
		r.BoundDay(day)
	}
	return day
}

// A calendar day can start after midnight or be shorter or longer than 24 hours.
type dayWindow struct{ start, end time.Time }

func localDay(now time.Time, loc *time.Location) dayWindow {
	y, m, d := now.In(loc).Date()
	return dayWindow{dateStart(y, m, d, loc), dateStart(y, m, d+1, loc)}
}

func (day dayWindow) contains(t time.Time) bool {
	return !t.Before(day.start) && t.Before(day.end)
}

func (day dayWindow) clock(t time.Time) string {
	t = t.In(day.start.Location())
	if day.contains(t) {
		return t.Format("15:04")
	}
	return t.Format("01-02 15:04")
}

type timed[T any] struct {
	at    time.Time
	value T
}

func chronological[T any](items []timed[T]) []T {
	slices.SortStableFunc(items, func(a, b timed[T]) int { return a.at.Compare(b.at) })
	var rows []T
	for _, item := range items {
		rows = append(rows, item.value)
	}
	return rows
}

func dayFrom(recs []modapi.BriefDayRecording, now time.Time, loc *time.Location) *modapi.BriefDay {
	if len(recs) == 0 {
		return nil
	}
	today := localDay(now, loc)
	clock := today.clock
	var gaps []dayGap
	var entries []timed[modapi.BriefDayEntry]
	var actions []timed[modapi.BriefDayAction]
	var first, last, text time.Time
	seen := map[dayGap]bool{}
	d := &modapi.BriefDay{Date: today.start.Format(time.DateOnly)}
	for i := range recs {
		rec := &recs[i]
		at := func(sec float64) time.Time { return rec.StartedAt.Add(time.Duration(sec * float64(time.Second))) }
		to := rec.Duration
		if rec.HasCoverage {
			to = rec.CoverageTo
			for _, g := range rec.Gaps {
				// A later part holds the day's coverage as the earlier one did (the parts share started_at).
				x := dayGap{at(g.From).UTC(), at(g.To).UTC(), cmp.Or(strings.TrimSpace(g.Reason), "?")}
				if !seen[x] {
					seen[x] = true
					gaps = append(gaps, x)
				}
			}
		}
		// Recorded is its span (until now while it is open); how far its text goes is said apart.
		start, end := rec.SpanStart, rec.SpanEnd
		if first.IsZero() || start.Before(first) {
			first = start
		}
		if end.After(last) {
			last = end
		}
		if t := at(to); t.After(text) {
			text = t
		}
		part := modapi.BriefDayPart{Part: max(rec.Part, 1)}
		switch {
		case rec.Recap != nil:
			rc := rec.Recap
			part.Made, part.Upto, part.Final, part.Partial = clock(rc.GeneratedAt), clock(at(rc.CoversTo)), rc.Final, rc.Partial
			part.Summary = clip(oneLine(rc.Summary), DaySummary)
			if rec.RecapState == recapStatePending || rec.RecapState == recapStateFailed { // a newer one, the one shown stays
				part.State = rec.RecapState
			}
			for _, en := range rc.Timeline {
				from := at(en.From)
				entries = append(entries, timed[modapi.BriefDayEntry]{from, modapi.BriefDayEntry{
					From:    clock(from),
					To:      clock(at(en.To)),
					Meeting: en.Meeting,
					Title:   clip(oneLine(en.Title), DayTitle),
				}})
			}
			for _, a := range rc.Actions {
				if a.TodoID == "" { // confirmed ones are to-dos the routine reads as such
					actions = append(actions, timed[modapi.BriefDayAction]{at(a.At), modapi.BriefDayAction{
						Who: oneLine(a.Who), What: clip(oneLine(a.What), DayWhat),
					}})
				}
			}
		case rec.Chars == 0:
			part.State, part.Recorded = "none", int(math.Round(rec.Duration/60))
		default:
			part.State = rec.RecapState
		}
		d.Parts = append(d.Parts, part)
	}
	d.From, d.To = clock(first), clock(last)
	if t := clock(text); text.Before(last) && t != d.To {
		d.Transcribed = t
	}
	d.Gaps = dayGaps(gaps, clock)
	d.Timeline = chronological(entries)
	d.Actions = chronological(actions)
	return d
}

// dayGap is a stretch of the day with no text and why (coverage gap at its clock times).
type dayGap struct {
	from, to time.Time
	reason   string
}

// Rank only indices so a large day needs no sorted copy of the rows.
// When lengths tie, the earlier row wins the last available place.
func longest[T any, D cmp.Ordered](rows []T, limit int, length func(T) D) []int {
	var top factRows[int]
	for i := range rows {
		top.rank(i, limit, func(a, b int) int {
			return cmp.Or(cmp.Compare(length(rows[b]), length(rows[a])), cmp.Compare(a, b))
		})
	}
	return top.rows
}

// dayGaps are gaps by reason (in the order the reasons first come in the day): how many, how long in all, and the
// longest DayRanges of them, by time.
func dayGaps(gaps []dayGap, clock func(time.Time) string) []modapi.BriefDayGap {
	slices.SortStableFunc(gaps, func(a, b dayGap) int { return a.from.Compare(b.from) })
	var order []string
	by := map[string][]dayGap{}
	for _, g := range gaps {
		if _, ok := by[g.reason]; !ok {
			order = append(order, g.reason)
		}
		by[g.reason] = append(by[g.reason], g)
	}
	length := func(g dayGap) time.Duration { return max(0, g.to.Sub(g.from)) }
	var out []modapi.BriefDayGap
	for _, reason := range order {
		list := by[reason]
		var total time.Duration
		for _, g := range list {
			total += length(g)
		}
		shown := longest(list, DayRanges, length)
		// Display chronologically, keeping the longer range first for identical starts.
		slices.SortStableFunc(shown, func(a, b int) int { return list[a].from.Compare(list[b].from) })
		g := modapi.BriefDayGap{
			Reason:  reason,
			Count:   len(list),
			Minutes: max(1, int(math.Round(total.Minutes()))),
			More:    len(list) > len(shown),
		}
		for _, i := range shown {
			x := list[i]
			g.Ranges = append(g.Ranges, clock(x.from)+"–"+clock(x.to))
		}
		out = append(out, g)
	}
	return out
}

// BoundDay keeps d within DayRunes in all. At most DayParts parts are listed (those from the middle go, counted) and
// DayReasons gap reasons (those with the least time go, counted together): with the reasons, the summaries and the
// titles clipped, that is well within it. Then while it is longer the timeline's entries from the middle of the day go
// (its start and its latest hours say the most), then the last suggested to-dos, then the summaries are cut short.
func (r *Runner) BoundDay(d *modapi.BriefDay) {
	runes := func(day *modapi.BriefDay) int {
		if r.prompts == nil {
			return 0
		}
		return r.prompts.BriefDayRunes(day)
	}
	BoundDayWith(d, runes)
}

// BoundDayWith bounds d using runes to measure rendered prompt length.
func BoundDayWith(d *modapi.BriefDay, runes func(*modapi.BriefDay) int) {
	if extra := len(d.Parts) - DayParts; extra > 0 {
		const front = (DayParts + 1) / 2
		d.Parts = slices.Delete(d.Parts, front, front+extra)
		d.PartsLeft += extra
	}
	if len(d.Gaps) > DayReasons {
		keep := longest(d.Gaps, DayReasons, func(g modapi.BriefDayGap) int { return g.Minutes })
		shown := make([]modapi.BriefDayGap, 0, DayReasons)
		for i, g := range d.Gaps {
			if slices.Contains(keep, i) {
				shown = append(shown, g)
				continue
			}
			d.GapReasonsLeft++
			d.GapsLeft += g.Count
			d.GapMinutesLeft += g.Minutes
		}
		d.Gaps = shown
	}
	over := func() bool { return runes(d) > DayRunes }
	for over() && len(d.Timeline) > 0 {
		mid := len(d.Timeline) / 2
		d.Timeline = slices.Delete(d.Timeline, mid, mid+1)
		d.Left++
	}
	for over() && len(d.Actions) > 0 {
		d.Actions = d.Actions[:len(d.Actions)-1]
		d.ActionsLeft++
	}
	for i := range d.Parts {
		if !over() {
			return
		}
		d.Parts[i].Summary = clip(d.Parts[i].Summary, DaySummary/3)
	}
}
