package assistantwire

import (
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Generic recording enhancement RPCs for explicitly authorized extensions (docs/extensions/extensions.md
// "Knowledge base RPC"). Each public method has its own same-named scope in extwire; kb.read and kb.write never
// imply it. The two mutating calls reach the assistant only in a KBExtensionUpdate envelope made by the manager.
const (
	// MethodKBPutSpeakerTurns imports a generic raw speaker timeline. It is on the extension allowlist.
	MethodKBPutSpeakerTurns = "kb.put_speaker_turns"
	// MethodKBExtensionPutSpeakerTurns is the manager-attributed form. Not on the extension allowlist.
	MethodKBExtensionPutSpeakerTurns = "kb.extension_put_speaker_turns"
	// MethodKBReadRecordingAudio reads bounded held PCM audio and its spans. It is on the extension allowlist.
	MethodKBReadRecordingAudio         = "kb.read_recording_audio"
	MethodKBAckRecordingAudio          = "kb.ack_recording_audio"
	MethodKBExtensionAckRecordingAudio = "kb.extension_ack_recording_audio"
	// MethodKBRegenerateRecap asks for a recording's minutes or day recap again. It is on the extension allowlist.
	MethodKBRegenerateRecap = "kb.regenerate_recap"
	// MethodKBExtensionRegenerateRecap is the manager-attributed form. Not on the extension allowlist.
	MethodKBExtensionRegenerateRecap = "kb.extension_regenerate_recap"

	// CodeKBAudioNotFound: the recording exists but no stored audio is held (it was never uploaded, was removed, or
	// has expired). No host path is included.
	CodeKBAudioNotFound = "audio_not_found"
	// CodeKBRecordingUnavailable: the recording module, which owns the audio and speaker writers, is off.
	CodeKBRecordingUnavailable = "recording_unavailable"
	// CodeKBUnsupportedRecording: the generic speaker timeline does not accept this recording kind/transcript mode.
	CodeKBUnsupportedRecording = "unsupported_recording"
	// CodeKBRunReused: the same speaker-import run id was used with a different body.
	CodeKBRunReused = "run_reused"
	// CodeKBSpeakersCleared: the owner cleared this recording's speaker roster, so an import is refused.
	CodeKBSpeakersCleared = "speakers_cleared"
	// CodeKBTranscriptExpired: only the recording's minutes remain; its timeline can no longer be regenerated.
	CodeKBTranscriptExpired = "transcript_expired"
	// CodeKBRecordingIncomplete: the recording has no usable transcript yet.
	CodeKBRecordingIncomplete = "recording_incomplete"
	// CodeKBRecordingError: an unexpected storage/recording failure. The message is fixed; the raw error is logged
	// only on the hub because it may name a host path.
	CodeKBRecordingError = "recording_error"
)

// KBPutSpeakerTurnsParams is kb.put_speaker_turns' body. The extension cannot supply source, speaker names, embeddings
// or arbitrary profile fields: the hub sets the source and the existing timeline rules assign speaker ids.
type KBPutSpeakerTurnsParams struct {
	ID       recordingwire.ID                                                 `json:"id"`
	Run      string                                                           `json:"run"`
	Engine   string                                                           `json:"engine"`
	Covered  []recordingwire.SpeakerSpan                                      `json:"covered,omitempty"`
	Turns    []recordingwire.RawSpeakerTurn                                   `json:"turns"`
	Speakers map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint `json:"speakers,omitempty"`
}

// KBPutSpeakerTurnsResult says whether the import wrote a new timeline. An exact retry of the same run and body is
// unchanged.
type KBPutSpeakerTurnsResult struct {
	ID      recordingwire.ID `json:"id"`
	Changed bool             `json:"changed"`
}

// KBReadRecordingAudioParams selects held audio from from_seconds. max_bytes caps the returned PCM bytes; zero uses
// the default. Both the offset and the limit are validated before a file is opened.
type KBReadRecordingAudioParams struct {
	ID          recordingwire.ID `json:"id"`
	FromSeconds float64          `json:"from_seconds,omitempty"`
	MaxBytes    int              `json:"max_bytes,omitempty"`
}

// KBReadRecordingAudioResult is one bounded contiguous run of raw PCM16 little-endian mono audio. data is standard
// base64. held lists every held span in seconds; next_from_seconds is present when a later readable position exists.
type KBReadRecordingAudioResult struct {
	ID              recordingwire.ID `json:"id"`
	Format          string           `json:"format"`
	SampleRate      int              `json:"sample_rate"`
	Channels        int              `json:"channels"`
	FromSeconds     float64          `json:"from_seconds"`
	Data            string           `json:"data"`
	Bytes           int              `json:"bytes"`
	Held            [][2]float64     `json:"held"`
	NextFromSeconds *float64         `json:"next_from_seconds,omitempty"`
	// Day-audio staging only: present while a day recording's staging window is active, omitted for meetings.
	AudioUploadComplete *bool  `json:"audio_upload_complete,omitempty"`
	AudioSealedAt       string `json:"audio_sealed_at,omitempty"`
	AudioUntil          string `json:"audio_until,omitempty"`
}

// KBAckRecordingAudioParams echoes the complete held snapshot in seconds.
type KBAckRecordingAudioParams struct {
	ID   recordingwire.ID `json:"id"`
	Held [][]float64      `json:"held"`
}

type KBAckRecordingAudioResult struct {
	ID recordingwire.ID `json:"id"`
}

// KBRegenerateRecapParams names the recording whose minutes (a meeting) or day recap (an all-day recording) should be
// made again.
type KBRegenerateRecapParams struct {
	ID     recordingwire.ID `json:"id"`
	Silent bool             `json:"silent,omitempty"`
}

// KBRegenerateRecapResult acknowledges that the existing asynchronous round was asked to regenerate the recap.
type KBRegenerateRecapResult struct {
	ID    recordingwire.ID           `json:"id"`
	State recordingwire.MinutesState `json:"state"`
}

var (
	KBPutSpeakerTurnsMethod            = buswire.Method[KBPutSpeakerTurnsParams, KBPutSpeakerTurnsResult]{Name: MethodKBPutSpeakerTurns}
	KBExtensionPutSpeakerTurnsMethod   = buswire.Method[KBExtensionUpdate, KBPutSpeakerTurnsResult]{Name: MethodKBExtensionPutSpeakerTurns}
	KBReadRecordingAudioMethod         = buswire.Method[KBReadRecordingAudioParams, KBReadRecordingAudioResult]{Name: MethodKBReadRecordingAudio}
	KBAckRecordingAudioMethod          = buswire.Method[KBAckRecordingAudioParams, KBAckRecordingAudioResult]{Name: MethodKBAckRecordingAudio}
	KBExtensionAckRecordingAudioMethod = buswire.Method[KBExtensionUpdate, KBAckRecordingAudioResult]{Name: MethodKBExtensionAckRecordingAudio}
	KBRegenerateRecapMethod            = buswire.Method[KBRegenerateRecapParams, KBRegenerateRecapResult]{Name: MethodKBRegenerateRecap}
	KBExtensionRegenerateRecapMethod   = buswire.Method[KBExtensionUpdate, KBRegenerateRecapResult]{Name: MethodKBExtensionRegenerateRecap}
)
