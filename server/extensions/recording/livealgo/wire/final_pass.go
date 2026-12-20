package wire

// SpeakerID is the canonical speaker id ("s1", "s2", ...) on a transcript
// segment. Named because kbwire.RecordingSegment.Speaker is already the strong
// kbwire.SpeakerID and the merge must not degrade it to a bare string.
type SpeakerID string

// TranscriptTiming says how reliable a transcript segment's timestamps are.
// Closed, mirroring recordingwire.TranscriptTiming; the final-pass rule only
// distinguishes exact from spread.
type TranscriptTiming string

const (
	// TranscriptExact is the timing of segments whose times are the service's.
	TranscriptExact TranscriptTiming = "exact"
	// TranscriptSpread is the timing of segments whose times are spread out.
	TranscriptSpread TranscriptTiming = "spread"
)

// TranscriptSegment is one transcribed stretch the final-window merge carries,
// seconds from the recording's start. It mirrors the kbwire.RecordingSegment
// fields the merge sorts and returns; the host maps its transcript of record
// to and from this shape so Echo, speaker and all other fields survive the
// pure rule unchanged.
type TranscriptSegment struct {
	Start         float64
	End           float64
	Text          string
	N             int
	Source        string
	Echo          bool
	Speaker       SpeakerID
	SpeakerUnsure bool
}

// FinalWindow is one window of a final/replay pass the merge reads: its span
// in recording seconds, whether the hub's own text stays (kept), whether the
// pass's times are exact, and the pass's sentences in it. The host's replay
// window carries additional speaker-voice bookkeeping the merge does not read.
type FinalWindow struct {
	From      float64
	To        float64
	Kept      bool
	Exact     bool
	Sentences []TranscriptSegment
}
