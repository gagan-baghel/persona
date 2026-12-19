package knowledge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The recording enhancement RPCs are deliberately separate from kb.read and kb.write. The extension manager
// has already checked their same-named scopes; these handlers validate the values again and reach the recording
// module only through recordingwire.EnhancementProvider, so the knowledge base never opens a recording path itself.

const (
	// audioDefaultBytes is one PCM read (0.5 MiB, about 16 seconds at 16 kHz mono); audioMaxBytes keeps a reply well
	// inside the bus frame limit after base64 encoding.
	audioDefaultBytes = 1 << 19
	audioMaxBytes     = 4 << 20
	// maxSpeakerImportParams matches the internal HTTP route's body budget; the manager's envelope adds a little.
	maxSpeakerImportParams = 2 << 20
	maxSpeakerEnvelope     = maxSpeakerImportParams + 64<<10
)

// recordingID validates a recording id before any provider call. RecordingID accepts only the canonical UUID shape
// (after trimming and lower-casing), so traversal-shaped input never becomes a path segment.
func recordingID(method string, raw recordingwire.ID) (string, error) {
	id, ok := recordingwire.RecordingID(string(raw))
	if !ok {
		return "", kbInvalidParams(method, "id must be a recording UUID")
	}
	return id, nil
}

// enhancementProvider is the recording module's request side. Without the module there is no safe fallback that
// could write or read its audio directory, so the call fails with a named retryable-ish code instead of succeeding
// as a no-op.
func enhancementProvider(e *kb.Engine, method string) (recordingwire.EnhancementProvider, error) {
	p, ok := e.RecordingProvider().(recordingwire.EnhancementProvider)
	if !ok {
		return nil, &rpc.Error{Code: assistantwire.CodeKBRecordingUnavailable,
			Message: method + ": the recording module is off"}
	}
	return p, nil
}

// kbExtensionPutSpeakerTurnsRPC is kb.put_speaker_turns inside the manager's authenticated extension envelope.
func (c *Component) kbExtensionPutSpeakerTurnsRPC(ctx context.Context, env assistantwire.KBExtensionUpdate) (*assistantwire.KBPutSpeakerTurnsResult, error) {
	const method = assistantwire.MethodKBPutSpeakerTurns
	if strings.TrimSpace(env.Extension) == "" {
		return nil, kbInvalidParams(method, "extension is required")
	}
	var p assistantwire.KBPutSpeakerTurnsParams
	if err := DecodeParamsLimit(method, env.Params, &p, maxSpeakerImportParams); err != nil {
		return nil, err
	}
	id, err := recordingID(method, p.ID)
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(p.Run) > 128 || utf8.RuneCountInString(p.Engine) > 128 {
		return nil, kbInvalidParams(method, "run and engine may be at most 128 characters")
	}
	if len(p.Covered) > recordingwire.MaxSpeakerTurns {
		return nil, kbInvalidParams(method, "covered has too many spans")
	}
	if err := recordingwire.ValidateSpeakerRoleHints(p.Turns, p.Speakers); err != nil {
		return nil, kbInvalidParams(method, err.Error())
	}
	if c.ReadOnly(ctx) {
		return nil, kbError(kb.ErrReadOnly)
	}
	e, err := c.Get(ctx)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	provider, err := enhancementProvider(e, method)
	if err != nil {
		return nil, err
	}
	changed, err := provider.ImportSpeakerTurns(id, recordingwire.SpeakerTurnsImportRequest{
		Run:      recordingwire.SpeakerRunID(p.Run),
		Engine:   p.Engine,
		Covered:  p.Covered,
		Turns:    p.Turns,
		Speakers: p.Speakers,
		Source:   recordingwire.SpeakerSourceExtension,
	}, time.Now())
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	return &assistantwire.KBPutSpeakerTurnsResult{ID: recordingwire.ID(id), Changed: changed}, nil
}

// kbReadRecordingAudioRPC is kb.read_recording_audio. It returns only bytes the recording module itself selected by
// chunk name; the caller supplies no path, file name or chunk id.
func (c *Component) kbReadRecordingAudioRPC(ctx context.Context, p assistantwire.KBReadRecordingAudioParams) (*assistantwire.KBReadRecordingAudioResult, error) {
	const method = assistantwire.MethodKBReadRecordingAudio
	id, err := recordingID(method, p.ID)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(p.FromSeconds) || math.IsInf(p.FromSeconds, 0) || p.FromSeconds < 0 ||
		p.FromSeconds > float64(recordingwire.MaxAudioSeconds) {
		return nil, kbInvalidParams(method, "from_seconds must be between 0 and the recording audio limit")
	}
	maxBytes := p.MaxBytes
	if maxBytes == 0 {
		maxBytes = audioDefaultBytes
	}
	if maxBytes < 2 || maxBytes > audioMaxBytes || maxBytes%2 != 0 {
		return nil, kbInvalidParams(method, "max_bytes must be an even number between 2 and 4194304")
	}
	fromSample := int64(math.Round(p.FromSeconds * recordingwire.AudioRate))
	from := float64(fromSample) / recordingwire.AudioRate

	e, err := c.Get(ctx)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	provider, err := enhancementProvider(e, method)
	if err != nil {
		return nil, err
	}
	held, err := provider.AudioHeld(id)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	if len(held) == 0 {
		return nil, &rpc.Error{Code: assistantwire.CodeKBAudioNotFound,
			Message: method + ": no audio is stored for this recording"}
	}
	staging, err := provider.AudioStaging(id)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	var audioComplete *bool
	var audioSealedAt, audioUntil string
	if !staging.Until.IsZero() {
		complete := staging.UploadComplete
		audioComplete = &complete
		audioUntil = staging.Until.UTC().Format(time.RFC3339Nano)
		if staging.UploadComplete && !staging.SealedAt.IsZero() {
			audioSealedAt = staging.SealedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	buf := make([]byte, maxBytes)
	n, readErr := provider.AudioRead(id, from, buf)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, c.kbRecordingEnhancementError(method, readErr)
	}
	// An acknowledgement or expiry may have completed between listing and reading.
	if n == 0 && errors.Is(readErr, io.EOF) {
		held, err = provider.AudioHeld(id)
		if err != nil {
			return nil, c.kbRecordingEnhancementError(method, err)
		}
		if len(held) == 0 {
			return nil, &rpc.Error{Code: assistantwire.CodeKBAudioNotFound, Message: method + ": no audio is stored for this recording"}
		}
	}
	if n < 0 || n > len(buf) || n%2 != 0 {
		return nil, &rpc.Error{Code: assistantwire.CodeKBAudioNotFound,
			Message: method + ": the stored audio could not be read as whole samples"}
	}
	cursor := float64(fromSample+int64(n/2)) / recordingwire.AudioRate
	return &assistantwire.KBReadRecordingAudioResult{
		ID:                  recordingwire.ID(id),
		Format:              "pcm_s16le",
		SampleRate:          recordingwire.AudioRate,
		Channels:            1,
		FromSeconds:         from,
		Data:                base64.StdEncoding.EncodeToString(buf[:n]),
		Bytes:               n,
		Held:                held,
		NextFromSeconds:     nextHeldAudioPosition(held, cursor),
		AudioUploadComplete: audioComplete,
		AudioSealedAt:       audioSealedAt,
		AudioUntil:          audioUntil,
	}, nil
}

// nextHeldAudioPosition is where a caller should read next: cursor while it is inside a held span (a full read), the
// next span's start after a gap, or nil when no held audio remains at or after cursor.
func nextHeldAudioPosition(held [][2]float64, cursor float64) *float64 {
	for _, span := range held {
		start, end := span[0], span[1]
		if end <= cursor {
			continue
		}
		next := cursor
		if start > cursor {
			next = start
		}
		return &next
	}
	return nil
}

// kbExtensionAckRecordingAudioRPC closes only the day audio snapshot the consumer acknowledged.
func (c *Component) kbExtensionAckRecordingAudioRPC(ctx context.Context, env assistantwire.KBExtensionUpdate) (*assistantwire.KBAckRecordingAudioResult, error) {
	const method = assistantwire.MethodKBAckRecordingAudio
	if strings.TrimSpace(env.Extension) == "" {
		return nil, kbInvalidParams(method, "extension is required")
	}
	var p assistantwire.KBAckRecordingAudioParams
	if err := DecodeParams(method, env.Params, &p); err != nil {
		return nil, err
	}
	id, err := recordingID(method, p.ID)
	if err != nil {
		return nil, err
	}
	if len(p.Held) == 0 {
		return nil, kbInvalidParams(method, "held is required")
	}
	held := make([][2]float64, len(p.Held))
	for i, sp := range p.Held {
		if len(sp) != 2 || sp[0] < 0 || sp[1] <= sp[0] || sp[1] > recordingwire.MaxAudioSeconds || i > 0 && sp[0] <= held[i-1][1] {
			return nil, kbInvalidParams(method, "held must match the complete list of stored spans")
		}
		held[i] = [2]float64{sp[0], sp[1]}
	}
	if c.ReadOnly(ctx) {
		return nil, kbError(kb.ErrReadOnly)
	}
	e, err := c.Get(ctx)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	provider, err := enhancementProvider(e, method)
	if err != nil {
		return nil, err
	}
	if err := provider.AckRecordingAudio(id, held); err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	return &assistantwire.KBAckRecordingAudioResult{ID: recordingwire.ID(id)}, nil
}

func (c *Component) kbBareAckRecordingAudio(context.Context, json.RawMessage) (*assistantwire.KBAckRecordingAudioResult, error) {
	return nil, kbInvalidParams(assistantwire.MethodKBAckRecordingAudio, "only an extension manager may acknowledge audio")
}

// kbExtensionRegenerateRecapRPC is kb.regenerate_recap inside the manager's authenticated envelope. AskMinutes takes
// the recording locks itself and returns before Wake, so no lock is held while signaling the knowledge-base round.
func (c *Component) kbExtensionRegenerateRecapRPC(ctx context.Context, env assistantwire.KBExtensionUpdate) (*assistantwire.KBRegenerateRecapResult, error) {
	const method = assistantwire.MethodKBRegenerateRecap
	if strings.TrimSpace(env.Extension) == "" {
		return nil, kbInvalidParams(method, "extension is required")
	}
	var p assistantwire.KBRegenerateRecapParams
	if err := DecodeParams(method, env.Params, &p); err != nil {
		return nil, err
	}
	id, err := recordingID(method, p.ID)
	if err != nil {
		return nil, err
	}
	if c.ReadOnly(ctx) {
		return nil, kbError(kb.ErrReadOnly)
	}
	e, err := c.Get(ctx)
	if err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	provider, err := enhancementProvider(e, method)
	if err != nil {
		return nil, err
	}
	if err := provider.AskMinutesSilent(id, p.Silent); err != nil {
		return nil, c.kbRecordingEnhancementError(method, err)
	}
	c.Wake()
	return &assistantwire.KBRegenerateRecapResult{ID: recordingwire.ID(id), State: recordingwire.MinutesPending}, nil
}

// kbBarePutSpeakerTurns refuses the unattributed public method on the assistant bus. The manager always sends the
// enveloped internal method after checking the extension's grant, so another caller cannot skip attribution.
func (c *Component) kbBarePutSpeakerTurns(context.Context, json.RawMessage) (*assistantwire.KBPutSpeakerTurnsResult, error) {
	return nil, kbInvalidParams(assistantwire.MethodKBPutSpeakerTurns, "only an extension manager may import speaker turns")
}

// kbBareRegenerateRecap refuses an unattributed regeneration for the same reason as kbBarePutSpeakerTurns.
func (c *Component) kbBareRegenerateRecap(context.Context, json.RawMessage) (*assistantwire.KBRegenerateRecapResult, error) {
	return nil, kbInvalidParams(assistantwire.MethodKBRegenerateRecap, "only an extension manager may regenerate a recap")
}

// kbRecordingEnhancementError maps the recording writers' sentinels to stable extension error codes. Messages name no
// filesystem path: known errors are fixed recording rules, and an unexpected raw error is logged on the hub but
// answered with a fixed message because an *os.PathError may contain the knowledge base's absolute path.
func (c *Component) kbRecordingEnhancementError(method string, err error) error {
	var code string
	switch {
	case errors.Is(err, recordingwire.ErrRecordingDeleted):
		code = assistantwire.CodeKBDeleted
	case errors.Is(err, recordingwire.ErrNoDayAudio):
		code = assistantwire.CodeKBAudioNotFound
	case errors.Is(err, recordingwire.ErrAudioChanged):
		return kbInvalidParams(method, err.Error())
	case errors.Is(err, recordingwire.ErrNotMeeting), errors.Is(err, recordingwire.ErrNotDayAudio):
		code = assistantwire.CodeKBUnsupportedRecording
	case errors.Is(err, recordingwire.ErrOpIDReused):
		code = assistantwire.CodeKBRunReused
	case errors.Is(err, recordingwire.ErrSpeakersCleared):
		code = assistantwire.CodeKBSpeakersCleared
	case errors.Is(err, recordingwire.ErrTranscriptExpired):
		code = assistantwire.CodeKBTranscriptExpired
	case errors.Is(err, recordingwire.ErrRecordingIncomplete):
		code = assistantwire.CodeKBRecordingIncomplete
	case errors.Is(err, recordingwire.ErrBadSpeakers), errors.Is(err, recordingwire.ErrSpeakersTooLarge),
		errors.Is(err, recordingwire.ErrBadAudio):
		return kbInvalidParams(method, err.Error())
	default:
		var re *rpc.Error
		if mapped := kbRPCError(err); errors.As(mapped, &re) {
			return mapped
		}
		c.host.Logf("recording enhancement %s: %v", method, err)
		return &rpc.Error{Code: assistantwire.CodeKBRecordingError,
			Message: method + ": the recording could not be read or changed"}
	}
	return &rpc.Error{Code: code, Message: method + ": " + err.Error()}
}
