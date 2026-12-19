package knowledge

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modapi"
)

// TodaysRecordings reads the day recording summaries for the evening routine.
func (c *Component) TodaysRecordings(ctx context.Context, now time.Time, loc *time.Location) []modapi.BriefDayRecording {
	e, err := c.Get(ctx)
	if err != nil {
		return nil
	}
	recs := e.TodaysDayRecordings(now, loc)
	if len(recs) == 0 {
		return nil
	}
	out := make([]modapi.BriefDayRecording, len(recs))
	for i := range recs {
		rec := &recs[i]
		start, end := e.DaySpan(rec, now)
		row := modapi.BriefDayRecording{
			ID: string(rec.ID), Part: rec.Part, StartedAt: rec.StartedAt, Duration: rec.Duration,
			Chars: rec.Chars, RecapState: string(rec.RecapState), SpanStart: start, SpanEnd: end,
		}
		if rec.Coverage != nil {
			row.HasCoverage = true
			row.CoverageTo = rec.Coverage.To
			row.Gaps = make([]modapi.BriefDayCoverageGap, len(rec.Coverage.Gaps))
			for j, g := range rec.Coverage.Gaps {
				row.Gaps[j] = modapi.BriefDayCoverageGap{From: g.From, To: g.To, Reason: g.Reason}
			}
		}
		if rc, err := e.ReadDayRecap(string(rec.ID)); err == nil {
			dr := &modapi.BriefDayRecap{
				GeneratedAt: rc.GeneratedAt, CoversTo: rc.Covers.To,
				Final: rc.Final, Partial: rc.Partial, Summary: rc.Summary,
				Timeline: make([]modapi.BriefDayTimelineEntry, len(rc.Timeline)),
				Actions:  make([]modapi.BriefDayRecapAction, len(rc.Actions)),
			}
			for j, en := range rc.Timeline {
				dr.Timeline[j] = modapi.BriefDayTimelineEntry{
					From: en.From, To: en.To, Meeting: en.Kind == kb.RecapMeeting, Title: en.Title,
				}
			}
			for j, a := range rc.Actions {
				dr.Actions[j] = modapi.BriefDayRecapAction{
					At: a.At, Who: a.Who, What: a.What, TodoID: a.TodoID,
				}
			}
			row.Recap = dr
		}
		out[i] = row
	}
	return out
}
