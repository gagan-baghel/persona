//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func recordingMetaFields(t *testing.T, e *testEngine, id string) map[string]any {
	t.Helper()
	d, err := e.Get(recordingwire.KindRecording, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(d.Meta, &meta); err != nil {
		t.Fatalf("meta %s: %v", d.Meta, err)
	}
	return meta
}

func TestDayAudioSealRestartProjectionAndAck(t *testing.T) {
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	now := dayClock.Add(time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, dayUpload(1, "First"), now)

	var metadataChanges int
	e.Changed = func(c kb.Change) {
		if c.Kind == recordingwire.KindRecording && c.ID == dayID && c.What == string(recordingwire.ChangeMetadata) {
			metadataChanges++
		}
	}
	e.ObserveChanges()

	if _, _, err := e.SealDayAudio(dayID); !errors.Is(err, recordingwire.ErrNoDayAudio) {
		t.Fatalf("seal without audio: %v", err)
	}
	if _, err := e.PutDayAudio(dayID, 0, pcmAt(0, 2)); err != nil {
		t.Fatal(err)
	}
	meta := recordingMetaFields(t, e, dayID)
	if meta["audio_upload_complete"] != false || meta["audio_sealed_at"] != nil || meta["audio_until"] == "" {
		t.Fatalf("unsealed detail.meta: %v", meta)
	}

	held, staging, err := e.SealDayAudio(dayID)
	if err != nil {
		t.Fatal(err)
	}
	wantUntil := now.Add(dayAudioTTL)
	if !staging.UploadComplete || !staging.SealedAt.Equal(now) || !staging.Until.Equal(wantUntil) {
		t.Fatalf("seal state: %+v, want until %v", staging, wantUntil)
	}
	if metadataChanges != 1 {
		t.Fatalf("metadata changes after first seal = %d, want 1", metadataChanges)
	}
	rawIndex, err := os.ReadFile(filepath.Join(audioDirOf(e, dayID), "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index struct {
		UploadComplete bool      `json:"upload_complete"`
		SealedAt       time.Time `json:"sealed_at"`
	}
	if err := json.Unmarshal(rawIndex, &index); err != nil || !index.UploadComplete || !index.SealedAt.Equal(now) {
		t.Fatalf("index.json: %s %v", rawIndex, err)
	}
	meta = recordingMetaFields(t, e, dayID)
	if meta["audio_upload_complete"] != true || meta["audio_sealed_at"] == "" || meta["audio_until"] == "" {
		t.Fatalf("sealed detail.meta: %v", meta)
	}

	_, again, err := e.SealDayAudio(dayID)
	if err != nil || !again.SealedAt.Equal(staging.SealedAt) {
		t.Fatalf("idempotent seal: %+v %v", again, err)
	}
	if metadataChanges != 1 {
		t.Fatalf("idempotent seal emitted another change: %d", metadataChanges)
	}

	// A fresh process restores the completion fields from index.json, while the PCM files remain the truth for held.
	st, err := kb.NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := newTestEngine(&kb.Engine{Store: st})
	restarted.SetClock(func() time.Time { return now })
	restored, err := restarted.AudioStaging(dayID)
	if err != nil || !restored.UploadComplete || !restored.SealedAt.Equal(staging.SealedAt) || !restored.Until.Equal(wantUntil) {
		t.Fatalf("restored staging: %+v %v", restored, err)
	}

	// A late missing sample reopens the snapshot; sealing again completes it and emits one more metadata change.
	if _, err := e.PutDayAudio(dayID, 2, pcmAt(2, 2)); err != nil {
		t.Fatal(err)
	}
	reopened, err := e.AudioStaging(dayID)
	if err != nil || reopened.UploadComplete || !reopened.SealedAt.IsZero() {
		t.Fatalf("late sample did not reopen: %+v %v", reopened, err)
	}
	if _, _, err := e.SealDayAudio(dayID); err != nil {
		t.Fatal(err)
	}
	if metadataChanges != 2 {
		t.Fatalf("metadata changes after reseal = %d, want 2", metadataChanges)
	}
	held, staging, err = e.SealDayAudio(dayID)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(dayAudioTTL)
	if active, err := e.AudioStaging(dayID); err != nil || !active.Until.IsZero() {
		t.Fatalf("staging survived expiry: %+v %v", active, err)
	}
	meta = recordingMetaFields(t, e, dayID)
	for _, key := range []string{"audio_upload_complete", "audio_sealed_at", "audio_until"} {
		if _, ok := meta[key]; ok {
			t.Fatalf("%s survived expiry: %v", key, meta)
		}
	}
	if err := e.AckRecordingAudio(dayID, held); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(audioDirOf(e, dayID), "index.json")); !os.IsNotExist(err) {
		t.Fatalf("index.json survived acknowledgement: %v", err)
	}
	meta = recordingMetaFields(t, e, dayID)
	for _, key := range []string{"audio_upload_complete", "audio_sealed_at", "audio_until"} {
		if _, ok := meta[key]; ok {
			t.Fatalf("%s survived acknowledgement: %v", key, meta)
		}
	}
	if _, _, err := e.SealDayAudio(dayID); !errors.Is(err, recordingwire.ErrTranscriptionFinal) {
		t.Fatalf("seal after acknowledgement: %v", err)
	}
}

func TestMeetingDetailOmitsDayAudioStagingFields(t *testing.T) {
	e, _ := hubEngine(t, nil)
	hubMeeting(t, e, recID, dayClock)
	if _, err := e.AudioPut(recID, 0, pcmAt(0, 2)); err != nil {
		t.Fatal(err)
	}
	meta := recordingMetaFields(t, e, recID)
	for _, key := range []string{"audio_upload_complete", "audio_sealed_at", "audio_until"} {
		if _, ok := meta[key]; ok {
			t.Fatalf("meeting meta has %s: %v", key, meta)
		}
	}
}
