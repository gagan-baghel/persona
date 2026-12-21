package timeline_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/timeline"
)

// Replay the original reader's two searches with time.Time. The later
// instruction makes a relay that missed its decision observable even when
// both rows would otherwise land in the same round.
func TestRelayPairingMatchesOriginalReader(t *testing.T) {
	base := time.Date(2400, 1, 2, 0, 0, 0, 123456789, time.UTC)
	for _, delay := range []time.Duration{10 * time.Second, 10*time.Second + 1, time.Minute, 5 * time.Minute, 5*time.Minute + 1} {
		relay := base.Add(delay)
		for _, offset := range []time.Duration{-10 * time.Second, -1, 0, 1, 10 * time.Second, 10*time.Second + 1} {
			other := relay.Add(offset)
			// An automatic decision nearer than the manual one prevents
			// a match. At equal distance the earlier decision wins.
			manualGap, otherGap := relay.Sub(base).Abs(), relay.Sub(other).Abs()
			want := manualGap <= 10*time.Second && manualGap <= otherGap
			if manualGap > 10*time.Second && otherGap > 10*time.Second {
				want = relay.Sub(base) <= 5*time.Minute
			}

			events := []timeline.Event{
				timeline.ParseEvent("dec:a", timeline.ParseDecision("manual", "", true), ""),
				timeline.ParseEvent("feed:next", timeline.ParseInstruction("next", ""), ""),
				timeline.ParseEvent("dec:b", timeline.ParseDecision("agent", "", true), ""),
				timeline.ParseEvent("feed:relay", timeline.ActionRelayAnswer(), ""),
			}
			times := []time.Time{base, base, other, relay}
			index := 3
			if other.Equal(base) {
				events[1], events[2] = events[2], events[1]
			}
			if other.After(relay) {
				events[2], events[3] = events[3], events[2]
				times[2], times[3] = times[3], times[2]
				index = 2
			}
			ids := timeline.Group(events, func(i, j int) int64 { return times[i].Sub(times[j]).Nanoseconds() })
			if events[index].Paired() != want || (ids[index] == ids[0]) != want {
				t.Errorf("delay %v, other %v: paired %v, want %v", delay, offset, events[index].Paired(), want)
			}
		}
	}
}
