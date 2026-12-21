package minutesalgo

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// NotesForMerge is a chunk's notes for the merging call, keeping only items
// citing a line or a photo of that chunk, each without the model's marks (the
// merging call marks them again) and clipped to MergeNoteRunes. Every point
// and decision is kept, in a topic or not; one in a titled topic carries its
// title. Each section is put in the order of what its items cite, then cut to
// each spread over the whole part (SpreadN), so the merging call sees the part
// to its end. Its headline and conclusions are not read. It is a verbatim move
// of writers.notesForMerge.
func NotesForMerge(part int, a Answer, chunk []Line, start time.Time, zone *time.Location, each int) MergePart {
	lines, photos, artifacts := map[int]int{}, map[int]int{}, map[int]int{} // what the chunk has, by its place in it
	lineByN := map[int]Line{}
	for i, l := range chunk {
		switch {
		case l.Photo > 0:
			photos[l.Photo] = i
		case l.Artifact > 0:
			artifacts[l.Artifact] = i
		default:
			lines[l.N] = i
			lineByN[l.N] = l
		}
	}
	p := MergePart{Part: part, From: clockAt(start, chunk[0].At, zone), To: clockAt(start, chunk[len(chunk)-1].At, zone),
		Where: PlainLine(a.Where)}
	for _, n := range a.Attendees {
		p.Attendees = append(p.Attendees, PlainLine(n))
	}
	type placedNote struct {
		note MergeNote
		at   int // the place in chunk of what it cites
	}
	// topic: the title of the topic it came in ("" none).
	note := func(list *[]placedNote, topic, text string, line, photo, artifact int, extra ...string) {
		text = oneLine(StripMarks(text), MergeNoteRunes)
		n := MergeNote{Text: text, Topic: topic}
		var at int
		if text == "" {
			return
		}
		artAt, artOK := artifacts[artifact]
		if artOK && artifact > 0 {
			n.Artifact = artifact
		}
		if i, ok := photos[photo]; ok && photo > 0 {
			n.Photo, at = photo, i
		} else if i, ok := lines[line]; ok {
			n.Line, at = line, i
			if ml, has := lineByN[line]; has {
				if ml.Persona {
					n.Speaker = "Persona"
				} else {
					n.Speaker = FormatPromptSpeaker(ml.Speaker, ml.Unsure)
				}
			}
		} else if n.Artifact > 0 {
			at = artAt
		} else {
			return
		}
		if len(extra) > 0 {
			n.Who = PlainLine(extra[0])
		}
		if len(extra) > 2 {
			n.By, n.DueDate = PlainLine(extra[1]), strings.TrimSpace(StripMarks(extra[2]))
		}
		*list = append(*list, placedNote{n, at})
	}
	var points, decisions, actions, open []placedNote
	for _, t := range a.Topics {
		title := CardLine(t.Title, TopicRunes)
		for _, x := range t.Points {
			note(&points, title, x.Text, x.Line, x.Photo, x.Artifact, x.Who)
		}
		for _, x := range t.Decisions {
			note(&decisions, title, x.Text, x.Line, x.Photo, x.Artifact)
		}
	}
	for _, x := range a.Points {
		note(&points, "", x.Text, x.Line, x.Photo, x.Artifact, x.Who)
	}
	for _, x := range a.Decisions {
		note(&decisions, "", x.Text, x.Line, x.Photo, x.Artifact)
	}
	for _, x := range a.Actions {
		note(&actions, "", x.What, x.Line, x.Photo, x.Artifact, x.Who, x.By, x.DueDate)
	}
	for _, x := range a.Open {
		note(&open, "", x.Text, x.Line, x.Photo, x.Artifact)
	}
	section := func(list []placedNote) []MergeNote {
		slices.SortStableFunc(list, func(x, y placedNote) int { return cmp.Compare(x.at, y.at) })
		var out []MergeNote
		for _, n := range SpreadN(list, each) {
			out = append(out, n.note)
		}
		return out
	}
	p.Points, p.Decisions, p.Actions, p.Open = section(points), section(decisions), section(actions), section(open)
	p.Debates = DebateNotesForMerge(a, lines, lineByN, DebatesMax)
	return p
}
