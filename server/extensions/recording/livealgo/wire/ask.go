package wire

import "time"

// AskSourceKind is the kind of knowledge-base entry an answer drew on. The
// model names a source as "recordings/<id>" or "projects/<slug>"; the rule
// strips the prefix and keeps the strong kind rather than a bare string.
// Closed, mirroring recordingwire.KindRecording / KindProject (the stored
// wire values are the plural "recordings" and "projects").
type AskSourceKind string

const (
	// AskSourceRecording is an earlier meeting (recordingwire.KindRecording).
	AskSourceRecording AskSourceKind = "recordings"
	// AskSourceProject is a project linked to an earlier meeting
	// (recordingwire.KindProject).
	AskSourceProject AskSourceKind = "projects"
)

// Valid reports whether k is one of the two source kinds an answer may name.
func (k AskSourceKind) Valid() bool {
	switch k {
	case AskSourceRecording, AskSourceProject:
		return true
	}
	return false
}

// AskSourceID is the id of an answer source: a recording id for
// AskSourceRecording or a project slug for AskSourceProject. Named because
// the wire field is ID and the merge must not degrade it to a bare string.
type AskSourceID string

// AskSource is one source an answered question cites: an earlier meeting
// (kind recordings, with its display name/when and span) or a project (kind
// projects, slug and name only). It mirrors recordingwire.AskSource without
// the host's open string kind.
type AskSource struct {
	Kind  AskSourceKind
	ID    AskSourceID
	Name  string
	When  string
	Start time.Time
	End   time.Time
}
