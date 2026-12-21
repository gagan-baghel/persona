package minutesalgo

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// FirstN returns s capped to n elements (the same backing slice when not
// capped), a verbatim move of writers.firstN.
func FirstN[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ChunkLines cuts lines into chunks of about size runes at line boundaries: one
// chunk when all of them fit in one, at most max chunks (partial: lines were
// left out). It is a verbatim move of writers.chunkLines.
func ChunkLines(lines []Line, one, size, max int) (chunks [][]Line, partial bool) {
	total := 0
	for _, l := range lines {
		total += LineWeight(l)
	}
	if total <= one {
		if len(lines) == 0 {
			return nil, false
		}
		return [][]Line{lines}, false
	}
	var cur []Line
	n := 0
	for i, l := range lines {
		w := LineWeight(l)
		if n > 0 && n+w > size {
			chunks = append(chunks, cur)
			cur, n = nil, 0
			if len(chunks) == max {
				return chunks, i < len(lines)
			}
		}
		cur = append(cur, l)
		n += w
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks, false
}

// clockAt formats a seconds offset from start in zone as HH:MM:SS, exactly
// recordingwire.ClockAt.
func clockAt(start time.Time, sec float64, zone *time.Location) string {
	return start.Add(time.Duration(sec * float64(time.Second))).In(zone).Format("15:04:05")
}

// photoLine renders a photo's transcript line as recordingwire.PhotoLine.
func photoLine(n int, clock, words string) string {
	return strings.TrimRight("[P"+strconv.Itoa(n)+"] "+clock+" photo: "+words, " ")
}

// artifactLine renders a shared-material line as recordingwire.ArtifactLine.
func artifactLine(n int, clock, words string) string {
	return strings.TrimRight("[M"+strconv.Itoa(n)+"] "+clock+" "+words, " ")
}

// RenderMinutesLines is the transcript as the model reads it: "[N] HH:MM:SS text"
// per line (or "[N] HH:MM:SS 〔S2〕 text" when a speaker label is present) in the
// user's zone, a photo's line as photos.md has it (photoLine). It is a verbatim
// move of writers.renderMinutesLines.
func RenderMinutesLines(lines []Line, start time.Time, zone *time.Location) string {
	var b strings.Builder
	for _, l := range lines {
		if l.Photo > 0 {
			b.WriteString(photoLine(l.Photo, clockAt(start, l.At, zone), l.Text) + "\n")
			continue
		}
		if l.Artifact > 0 {
			b.WriteString(artifactLine(l.Artifact, clockAt(start, l.At, zone), l.Text) + "\n")
			continue
		}
		if l.Persona {
			fmt.Fprintf(&b, "[%d] %s 〔Persona〕 %s\n", l.N, clockAt(start, l.At, zone), l.Text)
		} else if tag := FormatPromptSpeaker(l.Speaker, l.Unsure); tag != "" {
			fmt.Fprintf(&b, "[%d] %s 〔%s〕 %s\n", l.N, clockAt(start, l.At, zone), tag, l.Text)
		} else {
			fmt.Fprintf(&b, "[%d] %s %s\n", l.N, clockAt(start, l.At, zone), l.Text)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// NotedLines is the lines, photos and artifacts of read the parts' notes cite.
// It is a verbatim move of writers.notedLines.
func NotedLines(read []Line, parts []NotedPart) []Line {
	cited, photos, artifacts := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, p := range parts {
		for _, list := range [][]NotedCitation{p.Points, p.Decisions, p.Actions, p.Open} {
			for _, n := range list {
				if n.Artifact > 0 {
					artifacts[n.Artifact] = true
				}
				if n.Photo > 0 {
					photos[n.Photo] = true
				} else if n.Line > 0 {
					cited[n.Line] = true
				}
			}
		}
		for _, d := range p.Debates {
			for _, pos := range d.Positions {
				if pos.Line > 0 {
					cited[pos.Line] = true
				}
				for _, al := range pos.Also {
					if al.Line > 0 {
						cited[al.Line] = true
					}
				}
			}
			if d.OutcomeLine > 0 {
				cited[d.OutcomeLine] = true
			}
		}
	}
	var out []Line
	for _, l := range read {
		if l.Photo > 0 && photos[l.Photo] || l.Artifact > 0 && artifacts[l.Artifact] || l.Photo == 0 && l.Artifact == 0 && cited[l.N] {
			out = append(out, l)
		}
	}
	return out
}
