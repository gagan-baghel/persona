package recapalgo

import (
	"cmp"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RecapLines extracts the day's lines as the model reads them from cleaned
// segments ordered by start then position, numbered by position, up to baseTo
// (coverage.to; without coverage the caller passes the recording duration and
// hasCoverage false so the last segment end extends it). It is a verbatim move
// of writers.recapLines apart from the writer/extension type mapping.
func RecapLines(segs []Segment, baseTo float64, hasCoverage bool) (lines []Line, to float64) {
	to = baseTo
	segs = append([]Segment(nil), segs...)
	sortSegments(segs)
	if !hasCoverage {
		for _, sg := range segs {
			to = max(to, sg.Start, sg.End)
		}
	}
	for i, sg := range segs {
		t := strings.Join(strings.Fields(sg.Text), " ")
		if t == "" || sg.Start > to {
			continue // lines past coverage.to wait for it
		}
		end := sg.End
		if end < sg.Start {
			end = sg.Start
		}
		lines = append(lines, Line{N: cmp.Or(sg.N, i+1), At: sg.Start, End: end, Text: clip(t, LineRunes)})
	}
	return lines, to
}

// sortSegments orders segments by start, then position, as
// recordingwire.SortDaySegments.
func sortSegments(segs []Segment) {
	sort.SliceStable(segs, func(i, j int) bool {
		if segs[i].Start != segs[j].Start {
			return segs[i].Start < segs[j].Start
		}
		return segs[i].N < segs[j].N
	})
}

// RenderDayLines renders a chunk's lines as the model reads them:
// "[N] HH:MM text", or "[N] HH:MM 〔S2〕 text" when the line has an aligned
// speaker ("?" when unsure). It is a verbatim move of writers.renderDayLines.
func RenderDayLines(lines []Line, start time.Time, zone *time.Location) string {
	var b strings.Builder
	for _, l := range lines {
		if tag := speakerTag(l.Speaker, l.Unsure); tag != "" {
			fmt.Fprintf(&b, "[%d] %s 〔%s〕 %s\n", l.N, clock(start, l.At, zone), tag, l.Text)
		} else {
			fmt.Fprintf(&b, "[%d] %s %s\n", l.N, clock(start, l.At, zone), l.Text)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// RecapClock formats a seconds offset from start in zone as "15:04".
func RecapClock(start time.Time, sec float64, zone *time.Location) string {
	return clock(start, sec, zone)
}

// FormatFloat is the 'g' formatting the chunk hash uses for seconds.
func formatSeconds(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
