package livealgo

import (
	"time"
	"unicode/utf8"
)

// Lean-room compaction and list-boundary rules, ported verbatim from the
// recording module's meeting_room_lean.go for Wave B2-5e (Tracking #34719).
// The constants are the single home of the limits; the host keeps same-named
// aliases so its existing tests and call sites read unchanged.
const (
	// RoomListsEvery is how old the last batch that showed the topics and
	// highlights may be before the next lean-room batch shows them again.
	RoomListsEvery = 30 * time.Minute
	// RoomCompactSpan is the meeting span the batches since the last
	// compaction must cover before the room is compacted.
	RoomCompactSpan = 45 * time.Minute
	// RoomCompactRunes is the rune count of their lines that must be covered.
	RoomCompactRunes = 10000
)

// RoomSpan is what the batches given to a lean room since feed position at
// cover: the earliest start and the latest end among the live log's lines from
// at to its feed position fed, and their rune count. Read off the live log, it
// is what the batches gave but for two things, both bounded: lines a batch
// left out (over FeedBatchRunes) count, and lines a batch with the meeting so
// far gives again count once, and only after at. Empty-text positions are
// never fed and are skipped. Ported verbatim from roomSpan.
func RoomSpan(segs []Segment, fed, at int) (from, to float64, runes int) {
	end := min(fed, len(segs))
	seen := false
	for _, sg := range segs[min(max(at, 0), end):end] {
		if sg.Text == "" {
			continue // never fed
		}
		if !seen {
			from, to, seen = sg.Start, sg.End, true
		}
		from, to, runes = min(from, sg.Start), max(to, sg.End), runes+utf8.RuneCountInString(sg.Text)
	}
	return from, to, runes
}

// RoomCompactDue reports whether the batches since the room started or was
// last compacted cover RoomCompactSpan of the meeting (the earliest line's
// start to the latest line's end among them) and RoomCompactRunes characters
// of lines. Both thresholds must hold. Ported verbatim from roomCompactDue.
func RoomCompactDue(segs []Segment, fed, spanAt int) bool {
	from, to, runes := RoomSpan(segs, fed, spanAt)
	return runes >= RoomCompactRunes && to-from >= RoomCompactSpan.Seconds()
}

// RoomListsDue reports whether a lean room's next batch shows the topics and
// highlights so far: none showed them yet (ListsAt zero), its conversation was
// compacted since (ListsDue), or the last that did is RoomListsEvery old.
// Ported verbatim from roomListsDue.
func RoomListsDue(listsDue bool, listsAt, now time.Time) bool {
	return listsDue || listsAt.IsZero() || now.Sub(listsAt) >= RoomListsEvery
}
