package meetingsession

import (
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// The exact retention windows the hot marks have always used. They are named here once so the pure rules cannot drift
// from the resident book; the values are unchanged from the previous books.
const (
	turnStartWithinMinutes = 10
	turnKeepMinutes        = 24 * 60
	turnRunMaxMinutes      = 3 * 60
	justMeMaxMinutes       = 3 * 60
	justMeAfterMinutes     = 2
	justMeSweepMinutes     = justMeMaxMinutes + justMeAfterMinutes
)

func turnStartWithinSpan() instant.Span { return instant.ParseMinutes(turnStartWithinMinutes) }
func turnKeepSpan() instant.Span        { return instant.ParseMinutes(turnKeepMinutes) }
func turnRunMaxSpan() instant.Span      { return instant.ParseMinutes(turnRunMaxMinutes) }
func justMeMaxSpan() instant.Span       { return instant.ParseMinutes(justMeMaxMinutes) }
func justMeAfterSpan() instant.Span     { return instant.ParseMinutes(justMeAfterMinutes) }
func justMeSweepSpan() instant.Span     { return instant.ParseMinutes(justMeSweepMinutes) }

// exceeds reports whether the stretch from since to now is strictly longer than span, matching the old `now.Sub(at) >
// window`. An unknown since is treated as ancient: a mark missing its timestamp has long outlived every window.
func exceeds(since instant.Instant, span instant.Span, now instant.Instant) bool {
	if !since.Known() {
		return true
	}
	return since.After(span).Before(now)
}

// within reports whether the stretch from since to now is at most span, matching the inclusive `<=` visibility window.
func within(since instant.Instant, span instant.Span, now instant.Instant) bool {
	if !since.Known() {
		return false
	}
	return !since.After(span).Before(now)
}

// endedBeyond reports whether an ended mark's end is older than span; false while it is still open.
func endedBeyond(ended opt.Option[instant.Instant], span instant.Span, now instant.Instant) bool {
	return opt.Fold(ended, func(at instant.Instant) bool { return exceeds(at, span, now) }, func() bool { return false })
}

// TurnSweep classifies one meeting-turn mark at now with the exact precedence of the book sweep: a never-started mark
// past the start window, or an ended mark past its keep window, is dropped; an open mark past the run maximum is closed
// at now; otherwise kept.
func TurnSweep(t Turn, now instant.Instant) SweepAction {
	t.known("meetingsession.TurnSweep")
	if !t.HasStarted() && exceeds(t.sentAt, turnStartWithinSpan(), now) {
		return SweepActionDrop()
	}
	if endedBeyond(t.endedAt, turnKeepSpan(), now) {
		return SweepActionDrop()
	}
	if t.IsOpen() && exceeds(t.sentAt, turnRunMaxSpan(), now) {
		return SweepActionCloseRunMax()
	}
	return SweepActionKeep()
}

// JustMeSweep classifies one Just me mark at now: every mark older than the maximum plus the post-end grace is dropped,
// and a released (not held) ended mark is dropped once its short grace passes. A held mark survives the short grace for
// the background work's report.
func JustMeSweep(j JustMe, now instant.Instant) SweepAction {
	j.known("meetingsession.JustMeSweep")
	if exceeds(j.sentAt, justMeSweepSpan(), now) {
		return SweepActionDrop()
	}
	if endedBeyond(j.endedAt, justMeAfterSpan(), now) && !j.IsHeld() {
		return SweepActionDrop()
	}
	return SweepActionKeep()
}

// WithinMax reports the visibility window of this Just me mark at now: the message went at most justMeMax ago. It is
// inclusive, matching the old `now.Sub(sentAt) <= justMeMax`.
func (j JustMe) WithinMax(now instant.Instant) bool {
	j.known("meetingsession.JustMe.WithinMax")
	return within(j.sentAt, justMeMaxSpan(), now)
}
