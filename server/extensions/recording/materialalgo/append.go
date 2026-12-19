package materialalgo

import (
	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// MaxAppendSegments is how many segments one day append carries at most, copied
// verbatim from recordingwire so the pure rule has one home in the extension
// (the host keeps its own identical wire constant).
const MaxAppendSegments = 500

// Append is the neutral append-validation shape, aliased so callers name it
// materialalgo.Append.
type Append = matwire.Append

// CheckAppend refuses what is wrong with a day append whatever the recording
// (400): no base, a revision not above it, a missing or negative from, too many
// segments, a time that is not a number. The coverage is mended in place. The
// validation order, messages and MendCoverage call are byte-for-byte the
// writers' checkAppend rule. Ported verbatim (Wave B2-5d, Tracking #34719).
func CheckAppend(a *Append) error {
	switch {
	case a.Base <= 0:
		return badUpload("base is required")
	case a.Revision <= a.Base:
		return badUpload("revision must be above base")
	case a.From == nil || *a.From < 0:
		return badUpload("from must be 0 or more")
	case len(a.Segments) > MaxAppendSegments:
		return badUpload("at most %d segments a request", MaxAppendSegments)
	case a.Duration != nil && !finite(*a.Duration):
		return badUpload("duration must be a number")
	}
	for _, sg := range a.Segments {
		if !finite(sg.Start) || !finite(sg.End) {
			return badUpload("segment times must be numbers")
		}
	}
	if a.Bookmarks != nil {
		for _, b := range *a.Bookmarks {
			if !finite(b.At) {
				return badUpload("bookmark times must be numbers")
			}
		}
	}
	c, err := MendCoverage(a.Coverage)
	a.Coverage = c
	return err
}
