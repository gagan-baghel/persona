package writers

import (
	"encoding/json"

	"github.com/nwverse/persona/server/extensions/recording/echo"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Persona's echo rule moved to the standalone recording extension's echo package
// (Wave B2-3b, Tracking #34719); this file keeps the writers' names and wire types
// as thin mapping delegates. The rule's single home is now echo/echo.go; the
// shared spec/fixtures/meeting-echo cases run there and here.

// echoMargin widens a span by this many seconds on both sides.
const echoMargin = echo.Margin

// echoContainment is the share of a line's distinct character bigrams that must
// be among those of what Persona said.
const echoContainment = echo.Containment

// Limits of an upload's spoken: more spans than maxSpokenSpans ignores the list, a text over maxSpokenText bytes is cut
// at a character boundary.
const (
	maxSpokenSpans = recordingwire.MaxSpokenSpans
	maxSpokenText  = recordingwire.MaxSpokenText
)

// SpokenSpan is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type SpokenSpan = recordingwire.SpokenSpan

// readSpoken is the upload's spoken, read leniently (recordingwire.ReadSpoken).
func readSpoken(raw json.RawMessage) []SpokenSpan { return recordingwire.ReadSpoken(raw) }

func toEchoSpans(spans []SpokenSpan) []echo.Span {
	if spans == nil {
		return nil
	}
	out := make([]echo.Span, len(spans))
	for i, sp := range spans {
		out[i] = echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}
	}
	return out
}

func toEchoTimeline(t Timeline) echo.Timeline {
	return echo.Timeline{Speaking: toEchoSpans(t.Speaking)}
}

// markEcho marks the segments that are Persona's echo by spans; a segment the phone marked stays marked.
func markEcho(segs []RecordingSegment, spans []SpokenSpan) {
	if len(spans) == 0 {
		return
	}
	es := toEchoSpans(spans)
	for i := range segs {
		if !segs[i].Echo {
			segs[i].Echo = echo.IsEcho(segs[i].Start, segs[i].End, segs[i].Text, es)
		}
	}
}

// isEcho: the line start–end saying text is Persona's echo by one of spans.
func isEcho(start, end float64, text string, spans []SpokenSpan) bool {
	return echo.IsEcho(start, end, text, toEchoSpans(spans))
}

// spanEchoes: the line is Persona's echo by this span.
func spanEchoes(sp SpokenSpan, start, end float64, text string) bool {
	return echo.SpanEchoes(echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}, start, end, text)
}

// spanOverlaps: the line overlaps the span widened by echoMargin on both sides.
func spanOverlaps(sp SpokenSpan, start, end float64) bool {
	return echo.Overlaps(echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}, start, end)
}

// spanHolds is the time rule from before #5905.
func spanHolds(sp SpokenSpan, start, end float64) bool {
	return echo.Holds(echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}, start, end)
}

// echoMatches: the bigram-containment wording rule.
func echoMatches(line, spoken string) bool { return echo.Matches(line, spoken) }

// echoNormal is the normalization the echo rule compares.
func echoNormal(text string) []rune { return echo.Normalize(text) }

// EchoOf: the sentence start–end saying text is Persona's echo by timeline t's
// speaking spans, or by extra.
func EchoOf(t Timeline, start, end float64, text string, extra ...SpokenSpan) bool {
	et := toEchoTimeline(t)
	if len(extra) > 0 {
		ee := make([]echo.Span, len(extra))
		for i, sp := range extra {
			ee[i] = echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}
		}
		return echo.Of(et, start, end, text, ee...)
	}
	return echo.Of(et, start, end, text)
}

// EchoHeld waits for an open speaking span to close before judging.
func EchoHeld(end, openFrom float64) bool { return echo.Held(end, openFrom) }

// EchoSpanClosed returns the end of the timeline's span closing an open one.
func EchoSpanClosed(t Timeline, openFrom float64) (to float64, ok bool) {
	return echo.SpanClosed(toEchoTimeline(t), openFrom)
}

// SpokenText is a speaking span's text as the hub keeps it (recordingwire.SpokenText).
func SpokenText(text string) string { return recordingwire.SpokenText(text) }
