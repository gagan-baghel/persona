package materialalgo

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"time"

	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// The transcript input shapes are the wire contract types, aliased so callers
// name them as materialalgo.TranscriptInput and friends.
type (
	TranscriptSegment  = matwire.TranscriptSegment
	TranscriptBookmark = matwire.TranscriptBookmark
	TranscriptInput    = matwire.TranscriptInput
)

// RenderTranscript renders transcript.md: a line per segment (and bookmark) at
// its clock time in Zone; Persona's echo (#5905) keeps its line, marked. It is
// byte-identical to internal/kb.Store.renderTranscript (the Core keeps its own
// copy because Core cannot import this extension; Wave B2-5c, Tracking #34719).
func RenderTranscript(in TranscriptInput) string {
	zone := in.Zone
	if zone == nil {
		zone = time.UTC
	}
	at := func(sec float64) string {
		return in.StartedAt.Add(time.Duration(sec * float64(time.Second))).In(zone).Format("15:04:05")
	}
	type line struct {
		sec  float64
		text string
	}
	var lines []line
	for _, sg := range in.Segments {
		text := strings.Join(strings.Fields(sg.Text), " ")
		if sg.Echo {
			text = "[Persona 回声] " + text // i18n-ignore: knowledge-base data, like the bookmarks' mark
		}
		lines = append(lines, line{sg.Start, "- " + at(sg.Start) + " " + text})
	}
	for _, b := range in.Bookmarks {
		lines = append(lines, line{b.At, "- " + at(b.At) + " [书签] " + clipOneLine(strings.Join(strings.Fields(b.Label), " "), MaxOneLineRunes)})
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].sec < lines[j].sec })
	var b strings.Builder
	b.WriteString("# 录音 · ")
	if t := cmp.Or(in.Title, in.AITitle); t != "" {
		b.WriteString(t + " · ")
	}
	fmt.Fprintf(&b, "%s · %s\n\n", in.StartedAt.In(zone).Format("2006-01-02 15:04"), zone)
	for _, l := range lines {
		b.WriteString(strings.TrimRight(l.text, " "))
		b.WriteByte('\n')
	}
	return b.String()
}
