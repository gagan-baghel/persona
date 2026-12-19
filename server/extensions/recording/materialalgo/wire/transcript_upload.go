package wire

import "time"

// The transcript and upload/coverage shapes of the B2-5c pure algorithms
// (Tracking #34719). They are the neutral data contracts the recording writers
// map recordingwire and kbwire models to and from; the algorithms themselves
// live in the parent materialalgo package and alias these types. As with the
// rest of this package, identifier and kind fields use named string types so
// the wire-types ratchet sees strong shapes rather than bare ids/enums.

// TranscriptSegment is one transcript line RenderTranscript writes: its seconds
// from the recording's start, its whitespace-folded text and whether it is
// Persona's echo (#5905).
type TranscriptSegment struct {
	Start float64
	Text  string
	Echo  bool
}

// TranscriptBookmark is a mark the user set while recording: seconds from the
// start and its label.
type TranscriptBookmark struct {
	At    float64
	Label string
}

// TranscriptInput is the pure input of RenderTranscript. Zone is the zone the
// clock times are rendered in; nil falls back to UTC (the host normally resolves
// it with recordingwire.RecordingZone).
type TranscriptInput struct {
	Title     string
	AITitle   string
	StartedAt time.Time
	Zone      *time.Location
	Segments  []TranscriptSegment
	Bookmarks []TranscriptBookmark
}

// Coverage is the phone's view of a day recording, sent whole every time: To is
// the seconds since started_at up to which everything it holds is transcribed
// and appended, Gaps the time with no text and why.
type Coverage struct {
	To   float64
	Gaps []Gap
}

// Gap is a stretch of the day with no text: seconds since started_at, and why.
type Gap struct {
	From   float64
	To     float64
	Reason string
}

// Segment is one upload segment. The host resets the hub-owned source/speaker
// fields itself; the algorithm keeps the fields that survive cleaning.
type Segment struct {
	Start float64
	End   float64
	Text  string
	N     int
	Echo  bool
}

// SpokenSpan is a stretch where Persona spoke in the meeting and what it said
// (#5905); it marks echo segments beside the phone's own marks.
type SpokenSpan struct {
	Start float64
	End   float64
	Text  string
}

// Calendar is the phone's own calendar hint for a recording.
type Calendar struct {
	Title     string
	Attendees []string
	Location  string
}

// UploadKind is the closed set of upload kinds (note, meeting, day).
type UploadKind string

// CaptureKind is the only accepted capture kind ("lark").
type CaptureKind string

// CaptureMeetingID is the external platform's meeting identifier.
type CaptureMeetingID string

// CaptureBotID is the bot identity participating in a server-captured meeting.
type CaptureBotID string

// CaptureCardID is a live card message identity.
type CaptureCardID string

// CaptureChatID is a live card chat identity.
type CaptureChatID string

// CaptureOwnerID is whom a server-captured meeting was recorded for.
type CaptureOwnerID string

// Capture is server-internal capture metadata persisted in meeting.json.
type Capture struct {
	Participants  []string
	Kind          CaptureKind
	MeetingID     CaptureMeetingID
	MeetingNo     string
	BotOpenID     CaptureBotID
	PageToken     string
	CardMessageID CaptureCardID
	CardChatID    CaptureChatID
	Owner         CaptureOwnerID
	JoinedAt      time.Time
	OwnerAskedAt  time.Time
}

// Upload is the neutral shape CleanUpload checks and normalizes. It mirrors the
// fields of recordingwire.RecordingUpload the cleaning touches; Next and DayFull
// are the algorithm's read-outs.
type Upload struct {
	Revision  int64
	StartedAt time.Time
	Device    string
	Kind      UploadKind
	Segments  []Segment
	Bookmarks []TranscriptBookmark
	Spoken    []SpokenSpan
	Title     string
	Language  string
	Calendar  *Calendar
	Capture   *Capture

	// All-day recording fields.
	Day      string
	TZ       string
	Part     int
	Coverage *Coverage

	// Read-outs.
	Next    int
	DayFull bool
}
