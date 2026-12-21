package wire

// Append is the validation input of CheckAppend for POST
// /api/v1/recordings/{id}/segments. It carries only the fields the pure rule
// reads and the coverage it mends; the host keeps the request's other fields
// (ended_at, title, complete, …) and applies them after validation. Segment and
// bookmark shapes reuse the upload contract so identifiers and times keep
// their strong types.
type Append struct {
	Base      int64
	Revision  int64
	From      *int
	Segments  []Segment
	Duration  *float64
	Bookmarks *[]TranscriptBookmark
	Coverage  *Coverage
}
