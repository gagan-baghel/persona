package trackapi

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A track's rhythms (#13472, docs/assistant/health.md "Tracks and kinds"): when a track is created, each rhythm of its
// effective config (its kind's, or its own override's) becomes one scheduled task of the track: it runs in the track
// (Task.Space), on its cron, switched on or off as the rhythm says. From then on they are ordinary scheduled tasks the
// user changes or deletes as any other; a later change of the kind's rhythms reaches only tracks created after it.

// RhythmCreatedBy marks a scheduled task made from a track's rhythm (Task.CreatedBy).
const RhythmCreatedBy = "track"

// rhythmTask is the scheduled task rhythm r gives track slug: a cron task in the track, a new conversation each run
// for topic_policy new and one continued for continue.
func rhythmTask(slug string, r assistantwire.TrackRhythm, now time.Time) schedule.Task {
	t := schedule.Task{ID: "rt_" + randomHex(4), Title: r.Title, Repeat: schedule.RepeatCron, Cron: r.Cron, Enabled: r.Enabled, Space: slug,
		FreshEachRun: r.TopicPolicy == "new", CreatedBy: RhythmCreatedBy, CreatedAt: now.UTC()}
	t.SetLiteralPrompt(r.Prompt)
	return t
}

// createTrackRhythms makes track e's scheduled tasks from its rhythms, all in one save: none is made when one of them
// is not a valid task. A rhythm's own time zone is not kept yet: a scheduled task runs in the user's (logged when they
// differ).
func (c *Component) createTrackRhythms(ctx context.Context, e Track) error {
	if len(e.Config().Rhythms) == 0 {
		return nil
	}
	loc, now := c.host.Location(ctx), time.Now()
	made := make([]schedule.Task, 0, len(e.Config().Rhythms))
	for _, r := range e.Config().Rhythms {
		if r.TZ != "" && r.TZ != loc.String() {
			c.host.Logf("tracks: %q: rhythm %q asks for %s; it runs in the user's time zone (%s)", e.Slug(), r.Title, r.TZ, loc)
		}
		t := rhythmTask(e.Slug(), r, now)
		if err := schedule.CheckTask(&t, now); err != nil {
			return err
		}
		schedule.Rearm(schedule.Task{}, &t, now)
		made = append(made, t)
	}
	sc, err := c.host.Schedule().LockedSchedule(ctx)
	if err != nil {
		return err
	}
	tasks := append(slices.Clone(sc.Tasks), made...)
	err = c.host.Schedule().SaveLocked(sc, tasks)
	sc.Mu.Unlock()
	if err != nil {
		return err
	}
	c.host.Schedule().BroadcastSchedule()
	return nil
}
