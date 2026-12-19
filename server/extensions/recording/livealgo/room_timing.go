package livealgo

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	roomwire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// Meeting room session id, end/running timing, middle truncation and range
// text rendering rules, ported verbatim from the recording module's
// meeting_room.go, meeting_followup.go and meeting_room_tools.go for Wave
// B2-5f (Tracking #34719).
const (
	// FeedEndWait is how long after the first upload carrying ended_at the
	// meeting is considered over for its room.
	FeedEndWait = 3 * time.Minute
	// FeedStale is how long without an upload a meeting with no end is treated
	// as over.
	FeedStale = 12 * time.Hour
	// MeetingLinesRunes is how much meeting_lines gives at most, the newest
	// kept.
	MeetingLinesRunes = 12000
)

// Strong contract aliases so callers name them livealgo.RoomState and friends.
type (
	RoomState           = roomwire.RoomState
	MeetingEndInput     = roomwire.MeetingEndInput
	MeetingRunningInput = roomwire.MeetingRunningInput
)

// Room state constants re-exported under the package's names.
const (
	RoomNone        = roomwire.RoomNone
	RoomStarting    = roomwire.RoomStarting
	RoomReady       = roomwire.RoomReady
	RoomUnavailable = roomwire.RoomUnavailable
	RoomEnded       = roomwire.RoomEnded
	RoomDeleted     = roomwire.RoomDeleted
)

// MeetingSessionID is the session id of recording's conversation part: a UUID
// derived from both, so a creation asked again after a restart asks for the
// same one. Ported verbatim from meetingSessionID: a SHA-256 of the labelled
// lowercase recording id with the UUIDv4 version/variant bit masks.
func MeetingSessionID(recording, part string) string {
	sum := sha256.Sum256([]byte("persona-meeting:" + part + ":" + strings.ToLower(recording)))
	sum[6], sum[8] = sum[6]&0x0f|0x40, sum[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// MeetingEnd is when a meeting is over for its room: a trimmed one is over
// now; the first upload carrying both ended_at and complete ends it at the
// live log's ended_at (or now); the first upload carrying ended_at ends it
// FeedEndWait after that; a meeting no upload ended is over FeedStale after
// its last update. Zero while none of these has come; due says it has. Ported
// verbatim from meetingEnd.
func MeetingEnd(in MeetingEndInput, now time.Time) (at time.Time, due bool) {
	switch {
	case in.Trimmed:
		return now, true
	case in.EndedAtSet && in.Complete:
		if in.LiveEndedAt.IsZero() {
			at = now
		} else {
			at = in.LiveEndedAt
		}
		return at, true
	case !in.LiveEndedAt.IsZero():
		at = in.LiveEndedAt.Add(FeedEndWait)
	default:
		at = latestTime(in.Updated, in.LiveEndedAt).Add(FeedStale)
	}
	return at, !now.Before(at)
}

// MeetingRunning reports whether a meeting is not over for a follow-up: no
// ended_at (counted as ended FeedStale after its last upload, and a trimmed
// one as ended), or a room still starting, ready or unavailable. Ported
// verbatim from meetingRunning.
func MeetingRunning(in MeetingRunningInput, now time.Time) bool {
	if in.Trimmed {
		return false
	}
	if !in.EndedAtSet && now.Sub(in.Updated) < FeedStale {
		return true
	}
	if !in.RoomPresent {
		return false
	}
	switch in.RoomState {
	case RoomStarting, RoomReady, RoomUnavailable:
		return true
	}
	return false
}

// latestTime is the later of a and b (the host's feedLatest).
func latestTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// CutMiddle is s within n runes: its start and its end with the middle left
// out; true when it was cut. Ported verbatim from cutMiddle.
func CutMiddle(s string, n int) (string, bool) {
	r := []rune(s)
	if len(r) <= n {
		return s, false
	}
	half := n / 2
	return string(r[:half]) + "\n…\n" + string(r[len(r)-half:]), true
}

// MeetingLinesText is the live lines between from and to (seconds; nil: open)
// rendered as "[m:ss · HH:MM] text": MeetingClock gives the offset from the
// start and clockAt gives the wall-clock time a batch gives the line in the
// host's zone, at most MeetingLinesRunes runes, the newest kept. Iteration is
// newest first so the cap keeps the newest lines; the result is reversed to
// oldest first. An empty selection returns the fixed nothing-said line.
// Ported verbatim from meetingLinesText.
func MeetingLinesText(segs []Segment, from, to *float64, clockAt func(sec float64) string) string {
	var lines []string
	runes := 0
	for i := len(segs) - 1; i >= 0; i-- {
		sg := segs[i]
		if sg.Text == "" || from != nil && sg.End < *from || to != nil && sg.Start > *to {
			continue
		}
		line := fmt.Sprintf("[%s · %s] %s", MeetingClock(sg.Start), clockAt(sg.Start), oneLine(sg.Text))
		n := utf8.RuneCountInString(line) + 1
		if runes+n > MeetingLinesRunes {
			break
		}
		runes += n
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "(nothing said in that time)"
	}
	slices.Reverse(lines)
	return strings.Join(lines, "\n")
}
