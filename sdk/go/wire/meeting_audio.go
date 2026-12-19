package wire

// The meeting_audio extension point's stream wire, for a program that streams decoded meeting audio into Persona's
// recording capture port and, under protocol 2, receives paced uplink audio to speak back into the meeting
// (docs/extensions/extensions.md "Meeting audio"). Hand-written, not generated from schema/extension: the hub's own
// code (server/internal/extwire) refers to these names, and a program built outside personad uses them the same way.

// MeetingAudioProtocol is the baseline meeting_audio point's stream wire: GET /meeting-audio/{cid}/ws on the
// extension's own HTTP socket, dialed only by the manager.
const MeetingAudioProtocol = 1

// MeetingAudioProtocolV2 extends the meeting_audio stream wire with manager -> extension uplink audio
// (speak_start, binary PCM, speak_end, clear) and extension -> manager speaking lifecycle events
// (speaking_start, speaking_end). Managers negotiate it backward-compatibly by sending protocol: 1 with
// max_protocol: 2 on start and checking ready.protocol >= 2.
const MeetingAudioProtocolV2 = 2

// MeetingAudioFrameType identifies a JSON text frame on GET /meeting-audio/{cid}/ws.
// Manager → extension (v1): start, endpoint, stop.
// Manager → extension (v2): speak_start, speak_end, clear (plus binary uplink PCM16LE frames).
// Extension → manager (v1): ready, get_endpoint, seek, warning, error, done (plus binary 16 kHz downlink PCM16LE frames).
// Extension → manager (v2): speaking_start, speaking_end.
type MeetingAudioFrameType string

const (
	MAFStart         MeetingAudioFrameType = "start"
	MAFEndpoint      MeetingAudioFrameType = "endpoint"
	MAFStop          MeetingAudioFrameType = "stop"
	MAFReady         MeetingAudioFrameType = "ready"
	MAFGetEndpoint   MeetingAudioFrameType = "get_endpoint"
	MAFSeek          MeetingAudioFrameType = "seek"
	MAFWarning       MeetingAudioFrameType = "warning"
	MAFError         MeetingAudioFrameType = "error"
	MAFDone          MeetingAudioFrameType = "done"
	MAFSpeakStart    MeetingAudioFrameType = "speak_start"
	MAFSpeakEnd      MeetingAudioFrameType = "speak_end"
	MAFClear         MeetingAudioFrameType = "clear"
	MAFSpeakingStart MeetingAudioFrameType = "speaking_start"
	MAFSpeakingEnd   MeetingAudioFrameType = "speaking_end"
)

// MeetingAudioKind identifies a meeting capture source kind on the stream wire (for example "lark").
type MeetingAudioKind string

// Typed identifiers carried on MeetingAudioFrame.
type (
	MeetingAudioMeetingID   string
	MeetingAudioRecordingID string
	MeetingAudioRequestID   string
	MeetingAudioUtteranceID string
	MeetingAudioClearReason string
)

// Standard reasons sent on clear frames.
const (
	MAClearBargeIn      MeetingAudioClearReason = "barge_in"
	MAClearListener     MeetingAudioClearReason = "listener"
	MAClearRemainSilent MeetingAudioClearReason = "remain_silent"
	MAClearStop         MeetingAudioClearReason = "stop"
)

// MeetingAudioCode is a machine-readable failure or warning code on MeetingAudioFrame.
type MeetingAudioCode string

const (
	MACodeEndpointUnavailable MeetingAudioCode = "endpoint_unavailable"
	MACodeBadFrame            MeetingAudioCode = "bad_frame"
	MACodeStreamFailed        MeetingAudioCode = "stream_failed"
)

// MeetingAudioFrame is a JSON text frame exchanged on GET /meeting-audio/{cid}/ws.
// Endpoint URLs may carry live credentials and must never be logged by either side.
type MeetingAudioFrame struct {
	Type             MeetingAudioFrameType   `json:"type"`
	Protocol         int                     `json:"protocol,omitempty"`           // start, ready
	MaxProtocol      int                     `json:"max_protocol,omitempty"`       // start: highest protocol the manager supports (e.g. 2)
	Kind             MeetingAudioKind        `json:"kind,omitempty"`               // start: capture source kind (for example "lark")
	MeetingID        MeetingAudioMeetingID   `json:"meeting_id,omitempty"`         // start: provider's meeting identifier
	RecordingID      MeetingAudioRecordingID `json:"recording_id,omitempty"`       // start: Persona recording identifier
	SampleRate       int                     `json:"sample_rate,omitempty"`        // start (downlink 16000) or speak_start (uplink PCM Hz)
	UplinkSampleRate int                     `json:"uplink_sample_rate,omitempty"` // ready (v2): extension's native uplink PCM sample rate (e.g. 24000)
	UplinkFrameMs    int                     `json:"uplink_frame_ms,omitempty"`    // ready (v2): extension's uplink pacing frame duration in ms (e.g. 20)
	RequestID        MeetingAudioRequestID   `json:"request_id,omitempty"`         // get_endpoint, endpoint
	URL              string                  `json:"url,omitempty"`                // endpoint: pre-authenticated realtime endpoint (never log)
	At               *float64                `json:"at,omitempty"`                 // seek: timeline position in recording seconds
	UtteranceID      MeetingAudioUtteranceID `json:"utterance_id,omitempty"`       // speak_start, speak_end, clear, speaking_start, speaking_end
	Reason           MeetingAudioClearReason `json:"reason,omitempty"`             // clear: why playback was aborted
	Aborted          bool                    `json:"aborted,omitempty"`            // speaking_end: true when interrupted by clear or disconnect
	DurationMs       int                     `json:"duration_ms,omitempty"`        // speaking_end: total audio duration pushed to the meeting in ms
	Code             MeetingAudioCode        `json:"code,omitempty"`               // endpoint failure, warning, error
	Message          string                  `json:"message,omitempty"`            // endpoint failure, warning, error (never credentials or URLs)
	Fatal            bool                    `json:"fatal,omitempty"`              // error
}
