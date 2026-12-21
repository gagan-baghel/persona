package knowledge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

const enhancementRecordingID = "55555555-5555-4555-8555-555555555555"

type fakeRecordingEnhancements struct {
	recordingwire.NoProvider
	held        [][2]float64
	heldErr     error
	staging     recordingwire.AudioStagingMeta
	stagingErr  error
	ackID       string
	clearOnRead bool
	audio       []byte
	readErr     error
	readFrom    float64

	importID      string
	importReq     recordingwire.SpeakerTurnsImportRequest
	importChanged bool
	importErr     error

	askID     string
	askErr    error
	askSilent bool
}

func (f *fakeRecordingEnhancements) ImportSpeakerTurns(id string, req recordingwire.SpeakerTurnsImportRequest, _ time.Time) (bool, error) {
	f.importID, f.importReq = id, req
	return f.importChanged, f.importErr
}

func (f *fakeRecordingEnhancements) AudioHeld(string) ([][2]float64, error) {
	return f.held, f.heldErr
}

func (f *fakeRecordingEnhancements) AudioStaging(string) (recordingwire.AudioStagingMeta, error) {
	return f.staging, f.stagingErr
}

func (f *fakeRecordingEnhancements) AudioRead(_ string, from float64, p []byte) (int, error) {
	f.readFrom = from
	if f.clearOnRead {
		f.held = nil
		return 0, io.EOF
	}
	if f.readErr != nil {
		return 0, f.readErr
	}
	return copy(p, f.audio), nil
}

func (f *fakeRecordingEnhancements) AskMinutes(id string) error {
	f.askID = id
	return f.askErr
}

func (f *fakeRecordingEnhancements) AskMinutesSilent(id string, silent bool) error {
	f.askID, f.askSilent = id, silent
	return f.askErr
}

func enhancementEnvelope(extension, params string) string {
	raw, _ := json.Marshal(assistantwire.KBExtensionUpdate{Extension: extension, Params: json.RawMessage(params)})
	return string(raw)
}

func enhancementErrorCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func callEnhancementRPC(t *testing.T, c *Component, method, raw string) (json.RawMessage, string) {
	t.Helper()
	out, ok, err := c.Request(context.Background(), method, json.RawMessage(raw))
	if !ok {
		t.Fatalf("%s was not handled", method)
	}
	if err != nil {
		return nil, enhancementErrorCode(err)
	}
	data, marshalErr := json.Marshal(out)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	return data, ""
}

func newEnhancementComponent(t *testing.T) (*Component, *fakeRecordingEnhancements) {
	t.Helper()
	c := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, c)
	f := &fakeRecordingEnhancements{}
	e.SetRecordingProvider(f)
	return c, f
}

func TestKBReadRecordingAudioRPCValidationAndErrors(t *testing.T) {
	c, f := newEnhancementComponent(t)
	audio := assistantwire.MethodKBReadRecordingAudio

	for _, id := range []string{"../../etc/passwd", "/tmp/recording.pcm", "not-a-uuid", enhancementRecordingID + "/../x"} {
		raw, _ := json.Marshal(map[string]any{"id": id})
		if _, code := callEnhancementRPC(t, c, audio, string(raw)); code != "invalid_params" {
			t.Fatalf("traversal-shaped id %q: code %q", id, code)
		}
	}
	for _, params := range []string{
		`{"id":"` + enhancementRecordingID + `","from_seconds":-1}`,
		`{"id":"` + enhancementRecordingID + `","from_seconds":86401}`,
		`{"id":"` + enhancementRecordingID + `","max_bytes":1}`,
		`{"id":"` + enhancementRecordingID + `","max_bytes":3}`,
		`{"id":"` + enhancementRecordingID + `","max_bytes":4194306}`,
		`{"id":"` + enhancementRecordingID + `","path":"audio/0.pcm"}`,
	} {
		if _, code := callEnhancementRPC(t, c, audio, params); code != "invalid_params" {
			t.Fatalf("invalid params %s: code %q", params, code)
		}
	}

	f.held = nil
	_, code := callEnhancementRPC(t, c, audio, `{"id":"`+enhancementRecordingID+`"}`)
	if code != assistantwire.CodeKBAudioNotFound {
		t.Fatalf("missing audio: %q", code)
	}
	f.held = [][2]float64{{0, 1}}
	f.heldErr = recordingwire.ErrRecordingDeleted
	_, code = callEnhancementRPC(t, c, audio, `{"id":"`+enhancementRecordingID+`"}`)
	if code != assistantwire.CodeKBDeleted {
		t.Fatalf("deleted recording: %q", code)
	}
	f.heldErr = nil
	e := kbEng(t, c)
	e.SetRecordingProvider(recordingwire.NoProvider{})
	_, code = callEnhancementRPC(t, c, audio, `{"id":"`+enhancementRecordingID+`"}`)
	if code != assistantwire.CodeKBRecordingUnavailable {
		t.Fatalf("module off: %q", code)
	}
}

func TestKBReadRecordingAudioRPCPaging(t *testing.T) {
	c, f := newEnhancementComponent(t)
	f.held = [][2]float64{{0, 2}}
	f.audio = []byte{1, 2, 3, 4}
	until := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	sealed := until.Add(-time.Hour)
	f.staging = recordingwire.AudioStagingMeta{UploadComplete: true, SealedAt: sealed, Until: until}
	raw, code := callEnhancementRPC(t, c, assistantwire.MethodKBReadRecordingAudio,
		`{"id":"`+enhancementRecordingID+`","from_seconds":0.5,"max_bytes":4}`)
	if code != "" {
		t.Fatal(code)
	}
	var got assistantwire.KBReadRecordingAudioResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Bytes != 4 || got.Data != base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4}) ||
		got.Format != "pcm_s16le" || got.SampleRate != 16000 || got.Channels != 1 || got.NextFromSeconds == nil {
		t.Fatalf("audio result: %+v", got)
	}
	if got.AudioUploadComplete == nil || !*got.AudioUploadComplete || got.AudioSealedAt == "" || got.AudioUntil == "" {
		t.Fatalf("day staging result: %+v", got)
	}
	if f.readFrom != 0.5 {
		t.Fatalf("read from %v, want 0.5", f.readFrom)
	}

	// A gap returns no bytes and jumps to the next held span. Meeting/non-day staging has no day fields.
	f.held = [][2]float64{{1, 2}}
	f.readErr = io.EOF
	f.staging = recordingwire.AudioStagingMeta{}
	raw, code = callEnhancementRPC(t, c, assistantwire.MethodKBReadRecordingAudio,
		`{"id":"`+enhancementRecordingID+`","from_seconds":0}`)
	if code != "" {
		t.Fatal(code)
	}
	got = assistantwire.KBReadRecordingAudioResult{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Bytes != 0 || got.Data != "" || got.NextFromSeconds == nil || *got.NextFromSeconds != 1 {
		t.Fatalf("gap result: %+v", got)
	}
	if got.AudioUploadComplete != nil || got.AudioSealedAt != "" || got.AudioUntil != "" {
		t.Fatalf("non-day staging fields were not omitted: %+v", got)
	}
}

func TestKBPutSpeakerTurnsRPCAttributionAndValidation(t *testing.T) {
	c, f := newEnhancementComponent(t)
	params := `{"id":"` + enhancementRecordingID + `","run":"run-1","engine":"generic-diarizer","covered":[[0,2]],"turns":[[0,1,"c1"],[1,2,"c2"]],"speakers":{"c1":{"role":"owner","confidence":0.9},"c2":{"role":"other"}}}`

	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns, params); code != "invalid_params" {
		t.Fatalf("unattributed envelope body: %q", code)
	}
	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBPutSpeakerTurns, params); code != "invalid_params" {
		t.Fatalf("bare public write must be refused: %q", code)
	}
	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns,
		enhancementEnvelope("diarizer", `{"id":"`+enhancementRecordingID+`","run":"r","engine":"e","source":"hub","turns":[]}`)); code != "invalid_params" {
		t.Fatalf("extension-supplied source must be unknown: %q", code)
	}
	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns,
		enhancementEnvelope("diarizer", `{"id":"../x","run":"r","engine":"e","turns":[]}`)); code != "invalid_params" {
		t.Fatalf("bad id: %q", code)
	}

	f.importChanged = true
	raw, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns, enhancementEnvelope("diarizer", params))
	if code != "" {
		t.Fatal(code)
	}
	var got assistantwire.KBPutSpeakerTurnsResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Changed || got.ID != enhancementRecordingID {
		t.Fatalf("result: %+v", got)
	}
	if f.importID != enhancementRecordingID || f.importReq.Source != recordingwire.SpeakerSourceExtension ||
		f.importReq.Run != "run-1" || f.importReq.Engine != "generic-diarizer" || len(f.importReq.Turns) != 2 || len(f.importReq.Covered) != 1 ||
		f.importReq.Speakers["c1"].Role != recordingwire.SpeakerRoleOwner || f.importReq.Speakers["c1"].Confidence == nil ||
		*f.importReq.Speakers["c1"].Confidence != 0.9 || f.importReq.Speakers["c2"].Role != recordingwire.SpeakerRoleOther {
		t.Fatalf("provider request: %+v", f.importReq)
	}

	for _, speakers := range []string{
		`{"c1":{"role":"owner"},"c2":{"role":"owner"}}`,
		`{"c1":{"role":"guest"}}`,
		`{"unknown":{"role":"other"}}`,
		`{"c1":{"role":"other"}," c1 ":{"role":"owner"}}`,
		`{"c1":{"role":"owner","confidence":2}}`,
	} {
		bad := `{"id":"` + enhancementRecordingID + `","run":"bad-role","engine":"e","turns":[[0,1,"c1"],[1,2,"c2"]],"speakers":` + speakers + `}`
		if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns, enhancementEnvelope("diarizer", bad)); code != "invalid_params" {
			t.Fatalf("invalid speakers %s: code %q", speakers, code)
		}
	}

	f.importChanged = false
	if raw, code = callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns, enhancementEnvelope("diarizer", params)); code != "" {
		t.Fatal(code)
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Changed {
		t.Fatalf("idempotent retry: %+v %v", got, err)
	}

	for _, tc := range []struct {
		err  error
		code string
	}{
		{recordingwire.ErrOpIDReused, assistantwire.CodeKBRunReused},
		{recordingwire.ErrNotMeeting, assistantwire.CodeKBUnsupportedRecording},
		{recordingwire.ErrSpeakersCleared, assistantwire.CodeKBSpeakersCleared},
		{recordingwire.ErrTranscriptExpired, assistantwire.CodeKBTranscriptExpired},
	} {
		f.importErr = tc.err
		if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionPutSpeakerTurns, enhancementEnvelope("diarizer", params)); code != tc.code {
			t.Fatalf("%v: code %q, want %s", tc.err, code, tc.code)
		}
	}
}

func TestKBRegenerateRecapRPCWakesExistingRound(t *testing.T) {
	c, f := newEnhancementComponent(t)
	params := `{"id":"` + enhancementRecordingID + `","silent":true}`

	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBRegenerateRecap, params); code != "invalid_params" {
		t.Fatalf("bare public regeneration must be refused: %q", code)
	}
	raw, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionRegenerateRecap, enhancementEnvelope("diarizer", params))
	if code != "" {
		t.Fatal(code)
	}
	var got assistantwire.KBRegenerateRecapResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "pending" || f.askID != enhancementRecordingID || !f.askSilent {
		t.Fatalf("regenerate: %+v, asked %q silent=%v", got, f.askID, f.askSilent)
	}

	f.askErr = recordingwire.ErrRecordingIncomplete
	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBExtensionRegenerateRecap, enhancementEnvelope("diarizer", params)); code != assistantwire.CodeKBRecordingIncomplete {
		t.Fatalf("incomplete recording: %q", code)
	}
}

// The fixed errors never carry the knowledge-base directory or a chunk path.
func TestKBRecordingEnhancementErrorsDoNotLeakPaths(t *testing.T) {
	c, f := newEnhancementComponent(t)
	f.held = nil
	_, code := callEnhancementRPC(t, c, assistantwire.MethodKBReadRecordingAudio,
		`{"id":"`+enhancementRecordingID+`"}`)
	if code != assistantwire.CodeKBAudioNotFound {
		t.Fatal(code)
	}
	if strings.Contains(code, "/") {
		t.Fatalf("code looks like a path: %q", code)
	}

	// An unexpected filesystem error is logged server-side but answered with a fixed, path-free message.
	f.heldErr = errors.New("open /data/example-knowledge/recordings/audio/0.pcm: permission denied")
	_, err := c.kbReadRecordingAudioRPC(context.Background(), assistantwire.KBReadRecordingAudioParams{ID: enhancementRecordingID})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != assistantwire.CodeKBRecordingError {
		t.Fatalf("unexpected audio failure: %v", err)
	}
	if strings.Contains(err.Error(), "/data/") || strings.Contains(err.Error(), "0.pcm") {
		t.Fatalf("the raw filesystem error leaked to the extension: %v", err)
	}
}

func (f *fakeRecordingEnhancements) AckRecordingAudio(id string, held [][2]float64) error {
	f.ackID = id
	f.held = nil
	return nil
}

func TestDayAudioRPC(t *testing.T) {
	c, f := newEnhancementComponent(t)
	f.held = [][2]float64{{86399, 86400}}
	f.audio = []byte{1, 2}
	read := assistantwire.MethodKBReadRecordingAudio
	params := `{"id":"` + enhancementRecordingID + `","from_seconds":86399}`
	if _, code := callEnhancementRPC(t, c, read, params); code != "" || f.readFrom != 86399 {
		t.Fatalf("last hour: %q %v", code, f.readFrom)
	}
	ack := assistantwire.MethodKBExtensionAckRecordingAudio
	body := `{"id":"` + enhancementRecordingID + `","held":[[86399,86400]]}`
	if _, code := callEnhancementRPC(t, c, assistantwire.MethodKBAckRecordingAudio, body); code != "invalid_params" {
		t.Fatal(code)
	}
	env := `{"extension":"example","params":` + body + `}`
	for _, bad := range []string{body, strings.Replace(env, "86400", "86401", 1), strings.Replace(env, "86399,86400", "86399", 1), strings.Replace(env, "example", "", 1)} {
		if _, code := callEnhancementRPC(t, c, ack, bad); code != "invalid_params" || f.ackID != "" {
			t.Fatalf("bad acknowledgement: %s %q", bad, code)
		}
	}
	if _, code := callEnhancementRPC(t, c, ack, env); code != "" || f.ackID != enhancementRecordingID {
		t.Fatalf("ack: %s %s", code, f.ackID)
	}
	if _, code := callEnhancementRPC(t, c, read, params); code != assistantwire.CodeKBAudioNotFound {
		t.Fatal(code)
	}
	f.held = [][2]float64{{86399, 86400}}
	f.clearOnRead = true
	if _, code := callEnhancementRPC(t, c, read, params); code != assistantwire.CodeKBAudioNotFound {
		t.Fatal(code)
	}
}
