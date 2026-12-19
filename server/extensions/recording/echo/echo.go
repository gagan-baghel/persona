// Package echo is the standalone, zero-dependency echo filter for the recording
// extension (Wave B2-3b, Tracking #34719). It judges whether a transcript line is
// Persona's own voice picked up by the meeting microphone (#5905).
//
// The rule is the single place the hub and the shared spec/fixtures/meeting-echo
// cases run; the phone copy is apple/Shared/Recording/MeetingEcho.swift. It is a
// pure algorithm: no server/internal import, no IO, only the standard library and
// golang.org/x/text/unicode/norm for the same NFKC normalization the hub used.
//
//persona:layer library
package echo

import (
	"math"
	"slices"
	"unicode"

	"golang.org/x/text/unicode/norm"

	echowire "github.com/nwverse/persona/server/extensions/recording/echo/wire"
)

// Margin widens a span by this many seconds on both sides: the recognizer's
// times are a little off. A starting value, to calibrate against labelled
// recordings.
const Margin = 0.5

// Containment is the share of a line's distinct character bigrams that must be
// among those of what Persona said. A starting value, to calibrate against
// labelled recordings.
const Containment = 0.6

// SampleRate is the stored audio's sample rate (PCM16 little-endian, mono), in
// samples per second; the timeline's times are rounded to a sample, so a closed
// span is matched with a one-sample slack. It mirrors recordingwire.AudioRate.
const SampleRate = 16000

// Span is a stretch Persona spoke in, seconds on the recording's clock, with
// what it said (the upload's spoken). Text is empty for a span saved before
// #5905: such a span keeps the old time-only rule. The shape lives in the pure
// wire contract package so the host module can map its own types to it.
type Span = echowire.Span

// Timeline is the speaking spans the phone reports on the audio socket and in an
// upload's timeline.
type Timeline = echowire.Timeline

// IsEcho reports whether the line start–end saying text is Persona's echo by one
// of spans.
func IsEcho(start, end float64, text string, spans []Span) bool {
	for _, sp := range spans {
		if SpanEchoes(sp, start, end, text) {
			return true
		}
	}
	return false
}

// SpanEchoes reports whether the line is Persona's echo by this span. A span
// without text keeps the time rule from before #5905 (Holds).
func SpanEchoes(sp Span, start, end float64, text string) bool {
	if sp.Text == "" {
		return Holds(sp, start, end)
	}
	return Overlaps(sp, start, end) && Matches(text, sp.Text)
}

// Overlaps reports whether the line overlaps the span widened by Margin on both
// sides; a line of no length, when it starts inside.
func Overlaps(sp Span, start, end float64) bool {
	from, to := sp.Start-Margin, sp.End+Margin
	if end <= start {
		return start >= from && start <= to
	}
	return end >= from && start <= to
}

// Holds is the time rule from before #5905: at least half of the line inside the
// span (no margin); a line of no length, when it starts inside.
func Holds(sp Span, start, end float64) bool {
	length := end - start
	if length <= 0 {
		return start >= sp.Start && start <= sp.End
	}
	inside := math.Min(end, sp.End) - math.Max(start, sp.Start)
	return inside/length >= 0.5
}

// Matches reports whether the words of line are what spoken said. Both are
// normalized (Normalize); then at least Containment of the line's distinct
// character bigrams are among the spoken text's. A line of one character is echo
// only when the spoken text holds it; a line with nothing left is never echo.
func Matches(line, spoken string) bool {
	l := Normalize(line)
	if len(l) == 0 {
		return false
	}
	s := Normalize(spoken)
	if len(l) < 2 {
		for _, r := range s {
			if r == l[0] {
				return true
			}
		}
		return false
	}
	said := map[[2]rune]bool{}
	for i := 1; i < len(s); i++ {
		said[[2]rune{s[i-1], s[i]}] = true
	}
	mine := map[[2]rune]bool{}
	found := 0
	for i := 1; i < len(l); i++ {
		b := [2]rune{l[i-1], l[i]}
		if mine[b] {
			continue
		}
		mine[b] = true
		if said[b] {
			found++
		}
	}
	return float64(found)/float64(len(mine)) >= Containment
}

// Normalize is text as the echo rule compares it: Unicode NFKC, lower case,
// letters (L*) and decimal digits (Nd) only; punctuation, spaces, symbols and
// marks go.
func Normalize(text string) []rune {
	var out []rune
	for _, r := range norm.NFKC.String(text) {
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, r)
		}
	}
	return out
}

// Of is the sentence start–end saying text judged against timeline's speaking
// spans, or extra (a span the hub assumes closed for the sentences it held,
// never written to the timeline).
func Of(t Timeline, start, end float64, text string, extra ...Span) bool {
	spans := t.Speaking
	if len(extra) > 0 {
		spans = append(slices.Clone(spans), extra...)
	}
	return IsEcho(start, end, text, spans)
}

// Held reports whether a sentence that ends at end, after an open speaking span
// began at openFrom (less Margin), waits for the span to close before Of judges
// it ("No echo goes out first"): until then the span's end is unknown.
func Held(end, openFrom float64) bool {
	return end > openFrom-Margin
}

// SpanClosed returns the end of the timeline's speaking span that closes a span
// open since openFrom: one that begins at or before it (to a sample) and ends
// after it (the speaking off a dropped socket lost, repaired by a socket's
// start.timeline or an upload's timeline; a span still open is never in them).
// False when the timeline has none.
func SpanClosed(t Timeline, openFrom float64) (to float64, ok bool) {
	slack := 1.0 / SampleRate // times are rounded to a sample
	for _, sp := range t.Speaking {
		if sp.Start <= openFrom+slack && sp.End > openFrom+slack {
			return sp.End, true
		}
	}
	return 0, false
}
