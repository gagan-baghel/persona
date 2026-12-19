package livealgo

import (
	"cmp"
	"math"
	"slices"

	finalwire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// AudioRate is the stored PCM16 little-endian mono audio's sample rate, copied
// verbatim from recordingwire.AudioRate (mirrored too by materialalgo.AudioRate
// and echo.SampleRate) so the sample-to-second ledger rules have one home in
// this extension; the host keeps its own identical wire constant.
const AudioRate = 16000

// Strong contract aliases so callers name them livealgo.TranscriptSegment and
// friends.
type (
	SpeakerID         = finalwire.SpeakerID
	TranscriptTiming  = finalwire.TranscriptTiming
	TranscriptSegment = finalwire.TranscriptSegment
	FinalWindow       = finalwire.FinalWindow
)

// Timing values re-exported under the package's names.
const (
	TranscriptExact  = finalwire.TranscriptExact
	TranscriptSpread = finalwire.TranscriptSpread
)

// CoveredHeld is the part of spans (in time order) within the audio held: the
// recording seconds a speaker timeline covers. Intersections that touch or
// overlap the last kept interval merge into it. Nil when nothing overlaps.
// Ported verbatim from coveredHeld.
func CoveredHeld(spans, held [][2]float64) [][2]float64 {
	var out [][2]float64
	for _, sp := range spans {
		for _, h := range held {
			from, to := max(sp[0], h[0]), min(sp[1], h[1])
			if to <= from {
				continue
			}
			if n := len(out); n > 0 && from <= out[n-1][1] {
				out[n-1][1] = max(out[n-1][1], to)
				continue
			}
			out = append(out, [2]float64{from, to})
		}
	}
	return out
}

// MergeFinal is the final transcript: the pass's sentences in the windows it
// did not keep, and the live sentences (whose middle is) elsewhere, in time
// order. The sort is stable on Start. Ported verbatim from mergeFinal.
func MergeFinal(windows []FinalWindow, live []TranscriptSegment) []TranscriptSegment {
	var out []TranscriptSegment
	for _, w := range windows {
		if !w.Kept {
			out = append(out, w.Sentences...)
		}
	}
	for _, sg := range live {
		if !PassedOver(windows, sg) {
			out = append(out, sg)
		}
	}
	slices.SortStableFunc(out, func(a, b TranscriptSegment) int { return cmp.Compare(a.Start, b.Start) })
	return out
}

// PassedOver reports whether live sentence sg gives way to the pass: its middle
// is in a window the pass did not keep ([from, to), half-open). Ported verbatim
// from passedOver.
func PassedOver(windows []FinalWindow, sg TranscriptSegment) bool {
	mid := (sg.Start + sg.End) / 2
	return slices.ContainsFunc(windows, func(w FinalWindow) bool { return !w.Kept && w.From <= mid && mid < w.To })
}

// FinalTiming is the timing of the final transcript MergeFinal makes: exact
// when each window the pass did not keep came from a job that declared
// exact_times, and each live sentence left in it was exact (liveTiming); else
// spread. Ported verbatim from finalTiming.
func FinalTiming(windows []FinalWindow, live []TranscriptSegment, liveTiming TranscriptTiming) TranscriptTiming {
	if slices.ContainsFunc(windows, func(w FinalWindow) bool { return !w.Kept && !w.Exact }) {
		return TranscriptSpread
	}
	if liveTiming != TranscriptExact && slices.ContainsFunc(live, func(sg TranscriptSegment) bool { return !PassedOver(windows, sg) }) {
		return TranscriptSpread
	}
	return TranscriptExact
}

// NextHeld is the first sample of the audio held after sample pos (-1: none).
// Ported verbatim from nextHeld.
func NextHeld(held [][2]float64, pos int64) int64 {
	for _, h := range held {
		if from := int64(math.Round(h[0] * AudioRate)); from > pos {
			return from
		}
	}
	return -1
}

// UnackedSamples returns how many samples of actual audio lie in [acked, sent),
// excluding empty holes that were skipped over with seek. Ported verbatim from
// unackedSamples.
func UnackedSamples(acked, sent int64, holes [][2]int64) int64 {
	if sent <= acked {
		return 0
	}
	n := sent - acked
	for _, h := range holes {
		lo := max(h[0], acked)
		hi := min(h[1], sent)
		if hi > lo {
			n -= hi - lo
		}
	}
	return n
}

// PruneHoles drops seeked-over holes that are already completely behind acked.
// Ported verbatim from pruneHoles; slices.DeleteFunc preserves the input when
// nothing is dropped (nil stays nil).
func PruneHoles(holes [][2]int64, acked int64) [][2]int64 {
	return slices.DeleteFunc(holes, func(h [2]int64) bool { return h[1] <= acked })
}
