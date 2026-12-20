package materialalgo

import (
	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// AudioRate is the stored PCM16 little-endian mono audio's sample rate, copied
// verbatim from recordingwire.AudioRate (mirrored too as echo.SampleRate) so
// the pure sample-to-second rule has one home in the extension; the host keeps
// its own identical wire constant.
const AudioRate = 16000

// AudioChunk is one PCM16 chunk's sample range, aliased so callers name it
// materialalgo.AudioChunk.
type AudioChunk = matwire.AudioChunk

// AudioSpans are the sample ranges chunks hold, as a union: touching or
// overlapping chunks merge into one span. Chunks are expected sorted by From
// (the IO layer sorts and repairs overlap on load). Ported verbatim from the
// writers' audioRec.spansLocked.
func AudioSpans(chunks []AudioChunk) [][2]int64 {
	var out [][2]int64
	for _, c := range chunks {
		end := c.From + c.N
		if n := len(out); n > 0 && c.From <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], end)
			continue
		}
		out = append(out, [2]int64{c.From, end})
	}
	return out
}

// AudioHeld are the spans AudioSpans returns in seconds, dividing sample
// endpoints by AudioRate. Nil when there are no chunks. Ported verbatim from the
// writers' audioRec.heldLocked (which used recordingwire.SampleAt).
func AudioHeld(chunks []AudioChunk) [][2]float64 {
	spans := AudioSpans(chunks)
	if len(spans) == 0 {
		return nil
	}
	out := make([][2]float64, len(spans))
	for i, s := range spans {
		out[i] = [2]float64{float64(s[0]) / float64(AudioRate), float64(s[1]) / float64(AudioRate)}
	}
	return out
}

// AudioHeldTo is the end sample of the last chunk (not the last merged span),
// or 0 with no chunks. Ported verbatim from audioRec.heldToLocked.
func AudioHeldTo(chunks []AudioChunk) int64 {
	if n := len(chunks); n > 0 {
		c := chunks[n-1]
		return c.From + c.N
	}
	return 0
}

// AudioMissing are the parts of the sample interval [a, b) no chunk holds. The
// result is nil when nothing is missing (the writers rely on nil versus an
// empty slice). Ported verbatim from audioRec.missingLocked.
func AudioMissing(chunks []AudioChunk, a, b int64) [][2]int64 {
	var out [][2]int64
	at := a
	for _, c := range chunks {
		end := c.From + c.N
		if end <= at {
			continue
		}
		if c.From >= b {
			break
		}
		if c.From > at {
			out = append(out, [2]int64{at, c.From})
		}
		at = max(at, end)
		if at >= b {
			break
		}
	}
	if at < b {
		out = append(out, [2]int64{at, b})
	}
	return out
}
