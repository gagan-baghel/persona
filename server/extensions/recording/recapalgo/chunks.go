package recapalgo

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"
)

// DayChunks cuts lines (by start) of a day recording started at start into
// chunks, coverage reaching to, held gaps whose text is still to come. Each
// chunk stays within one clock hour and at most ChunkRunes; a full chunk is
// marked finished. It is a verbatim move of writers.dayChunks.
func DayChunks(lines []Line, start time.Time, zone *time.Location, to float64, held []Gap) []Chunk {
	var out []Chunk
	n := 0
	for _, l := range lines {
		h := HourStart(start.Add(seconds(l.At)), zone)
		w := lineWeight(l)
		last := len(out) - 1
		switch {
		case last < 0 || !h.Equal(out[last].Hour):
			out, n = append(out, Chunk{Hour: h}), 0
		case n > 0 && n+w > ChunkRunes:
			out[last].Finished = true // full
			out, n = append(out, Chunk{Hour: h}), 0
		}
		out[len(out)-1].Lines = append(out[len(out)-1].Lines, l)
		n += w
	}
	reached := start.Add(seconds(to))
	for i := range out {
		c := &out[i]
		end := c.Hour.Add(time.Hour)
		from, until := c.Hour.Sub(start).Seconds(), end.Sub(start).Seconds()
		c.Finished = (c.Finished || !reached.Before(end)) &&
			!slices.ContainsFunc(held, func(g Gap) bool { return g.From < until && g.To > from })
		c.End = min(to, until)
		if i+1 < len(out) && out[i+1].Hour.Equal(c.Hour) {
			c.End = out[i+1].Lines[0].At
		}
		h := sha256.New()
		for _, l := range c.Lines {
			fmt.Fprintf(h, "%d\x00%s\x00%s\n", l.N, formatSeconds(l.At), l.Text)
		}
		c.Hash = hex.EncodeToString(h.Sum(nil)[:16])
	}
	return out
}

// SelectChunks is the chunks a recap reads: all of them, or past MaxChunks the
// day's first KeepFirst and its newest, the middle left out (partial).
func SelectChunks(chunks []Chunk) ([]Chunk, bool) {
	if len(chunks) <= MaxChunks {
		return chunks, false
	}
	keep := append(slices.Clone(chunks[:KeepFirst]), chunks[len(chunks)-(MaxChunks-KeepFirst):]...)
	return keep, true
}

// FindChunk returns the chunk with hash, or the zero chunk when absent.
func FindChunk(chunks []Chunk, hash string) Chunk {
	for _, c := range chunks {
		if c.Hash == hash {
			return c
		}
	}
	return Chunk{}
}

// GapsWithin is the part of gaps inside from–to, each cut to it.
func GapsWithin(gaps []Gap, from, to float64) []Gap {
	var out []Gap
	for _, g := range gaps {
		if g.To <= from || g.From >= to {
			continue
		}
		g.From, g.To = max(g.From, from), min(g.To, to)
		out = append(out, g)
	}
	return out
}

// PendingGaps keeps the pending gaps of coverage gaps (the watch still holds
// the audio). The caller decides whether the day is past its cutoff; when the
// recap is not held at all it passes active=false and gets nil.
func PendingGaps(gaps []Gap, active bool) []Gap {
	if !active {
		return nil
	}
	var held []Gap
	for _, g := range gaps {
		if g.Reason == GapPending {
			held = append(held, g)
		}
	}
	return held
}
