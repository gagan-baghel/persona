package extwire

// Recording enhancement RPCs (docs/extensions/extensions.md "Knowledge base RPC"). Each is a named-only scope:
// kb.read, kb.write, the legacy full-hub grant and the implicit every-scope grant deliberately do not include it.
// Raw audio and a speaker timeline are sensitive recording data, and regenerating a recap spends a model round.
const (
	// ScopeKBPutSpeakerTurns lets an extension import a generic speaker timeline into a recording. It opens no HTTP
	// route and never changes speaker names, the roster or biometric identity data.
	ScopeKBPutSpeakerTurns = "kb.put_speaker_turns"
	// ScopeKBAckRecordingAudio allows closing and deleting staged day audio.
	ScopeKBAckRecordingAudio = "kb.ack_recording_audio"
	// ScopeKBReadRecordingAudio lets an extension read bounded chunks of a recording's stored PCM audio and its held
	// spans. It opens no HTTP route and grants no access to other files or paths.
	ScopeKBReadRecordingAudio = "kb.read_recording_audio"
	// ScopeKBRegenerateRecap lets an extension ask for a recording's minutes or day recap to be generated again. It
	// opens no HTTP route and does not edit the recap directly.
	ScopeKBRegenerateRecap = "kb.regenerate_recap"
)
