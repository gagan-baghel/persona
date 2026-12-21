package recapalgo

import "strings"

// ChunkNotes is the model's notes of chunk c as they are kept: only items
// citing a line of c, clipped. It is a verbatim move of writers.chunkNotes.
func ChunkNotes(a Answer, c Chunk) ChunkNote {
	at := map[int]float64{}
	speaker := map[int]string{}
	for _, l := range c.Lines {
		at[l.N] = l.At
		speaker[l.N] = speakerTag(l.Speaker, l.Unsure)
	}
	note := ChunkNote{Hash: c.Hash, FromN: c.Lines[0].N, ToN: c.Lines[len(c.Lines)-1].N, Noted: true,
		Summary: clipRunes(a.Summary, NoteSummaryRunes)}
	for _, x := range a.Entries {
		en := NoteEntry{Kind: NormalizeEntryKind(x.Kind), Title: clipRunes(x.Title, TitleRunes)}
		first, last := 0, 0
		for _, p := range x.Points {
			t := clipRunes(p.Text, NoteRunes)
			sec, ok := at[p.Line]
			if t == "" || !ok {
				continue
			}
			en.Points = append(en.Points, NoteItem{Line: p.Line, Text: t, Who: oneLine(p.Who), Speaker: speaker[p.Line]})
			if first == 0 || sec < at[first] {
				first = p.Line
			}
			if last == 0 || sec > at[last] {
				last = p.Line
			}
		}
		if len(en.Points) == 0 {
			continue
		}
		en.Points = firstN(en.Points, NotePoints)
		en.FromLine, en.ToLine = first, last
		if _, ok := at[x.FromLine]; ok && at[x.FromLine] <= at[first] {
			en.FromLine = x.FromLine
		}
		if _, ok := at[x.ToLine]; ok && at[x.ToLine] >= at[last] {
			en.ToLine = x.ToLine
		}
		note.Entries = append(note.Entries, en)
	}
	note.Entries = firstN(note.Entries, NoteEntries)
	for _, x := range a.Actions {
		if t := clipRunes(x.What, NoteRunes); t != "" {
			if _, ok := at[x.Line]; ok {
				note.Actions = append(note.Actions, NoteItem{Line: x.Line, Text: t, Who: oneLine(x.Who),
					By: oneLine(x.By), DueDate: strings.TrimSpace(x.DueDate), Speaker: speaker[x.Line]})
			}
		}
	}
	note.Actions = firstN(note.Actions, NoteActions)
	return note
}

// NotesForDay projects one chunk's notes for the merging call: at most points
// points over its entries (an entry with none left out) and actions actions.
// It is a verbatim move of writers.notesForDay.
func NotesForDay(cn ChunkNote, points, actions int) NotePart {
	part := NotePart{Summary: cn.Summary}
	left := points
	for _, en := range cn.Entries {
		if left <= 0 {
			break
		}
		e := NoteEntry{FromLine: en.FromLine, ToLine: en.ToLine, Kind: en.Kind, Title: en.Title}
		for _, p := range firstN(en.Points, left) {
			e.Points = append(e.Points, NoteItem{Line: p.Line, Text: p.Text, Who: p.Who, Speaker: p.Speaker})
		}
		left -= len(e.Points)
		part.Entries = append(part.Entries, e)
	}
	for _, a := range firstN(cn.Actions, actions) {
		part.Actions = append(part.Actions, NoteItem{Line: a.Line, Text: a.Text, Who: a.Who, By: a.By,
			DueDate: a.DueDate, Speaker: a.Speaker})
	}
	return part
}
