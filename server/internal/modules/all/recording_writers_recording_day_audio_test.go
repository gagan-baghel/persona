//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const dayAudioTTL = 36 * time.Hour

func TestDayAudioStaging(t *testing.T) {
	now := dayClock.Add(time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, dayUpload(1, "First"), now)
	pcm := pcmAt(0, 2)
	for _, v := range []string{"", "0", "true"} {
		t.Setenv("PERSONA_DAY_AUDIO_STAGING", v)
		if _, err := e.PutDayAudio(dayID, 0, pcm); !errors.Is(err, recordingwire.ErrNotHub) {
			t.Fatal(err)
		}
	}
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	for _, tc := range []struct {
		at   int64
		body []byte
		want error
	}{
		{-1, pcm, recordingwire.ErrBadAudio}, {0, nil, recordingwire.ErrBadAudio}, {0, pcm[:1], recordingwire.ErrBadAudio},
		{86400*recordingwire.AudioRate - 1, pcm, recordingwire.ErrAudioFull}, {1<<63 - 1, pcm, recordingwire.ErrAudioFull},
	} {
		if _, err := e.PutDayAudio(dayID, tc.at, tc.body); !errors.Is(err, tc.want) {
			t.Fatalf("at %d: %v", tc.at, err)
		}
	}
	if _, err := os.Stat(audioDirOf(e, dayID)); !os.IsNotExist(err) {
		t.Fatalf("unexpected directory: %v", err)
	}
	if _, err := e.AudioOpen(dayID); !errors.Is(err, recordingwire.ErrNotHub) {
		t.Fatal(err)
	}
	last := int64(86400*recordingwire.AudioRate) - 2
	first := int64(13*3600*recordingwire.AudioRate) + 1
	stale, err := e.PutDayAudio(dayID, last, pcm)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutDayAudio(dayID, first, pcm); err != nil {
		t.Fatal(err)
	}
	held, err := e.PutDayAudio(dayID, first, make([]byte, 4))
	if err != nil || !slices.Equal(held, [][2]float64{{recordingwire.SampleAt(first), recordingwire.SampleAt(first + 2)}, {recordingwire.SampleAt(last), 86400}}) {
		t.Fatalf("held %v: %v", held, err)
	}
	if err := e.AckRecordingAudio(dayID, stale); !errors.Is(err, recordingwire.ErrAudioChanged) {
		t.Fatal(err)
	}
	if err := e.AudioDelete(dayID); !errors.Is(err, recordingwire.ErrNotHub) {
		t.Fatal(err)
	}
	mustPut(t, e, dayID, dayUpload(2, "First", "Second"), now)
	e.PruneRecordings(now)
	for _, from := range []int64{first, last} {
		buf := make([]byte, 8)
		if n, err := e.AudioRead(dayID, recordingwire.SampleAt(from), buf); err != nil || n != 4 || !bytes.Equal(buf[:n], pcm) {
			t.Fatalf("read at %d: %d %v", from, n, err)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 4)
			n, err := e.AudioRead(dayID, recordingwire.SampleAt(first), buf)
			if !(n == 4 && err == nil && bytes.Equal(buf, pcm) || n == 0 && errors.Is(err, io.EOF)) {
				t.Errorf("racing read: %d %v", n, err)
			}
		}()
	}
	if err := e.AckRecordingAudio(dayID, held); err != nil {
		t.Error(err)
	}
	wg.Wait()
	if err := e.AckRecordingAudio(dayID, held); err != nil {
		t.Fatal(err)
	}
	assertDayAudioClosed(t, e)
	st, err := kb.NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	again := newTestEngine(&kb.Engine{Store: st})
	again.SetClock(func() time.Time { return now })
	assertDayAudioClosed(t, again)
	if r := recordingNow(t, e, dayID); r.Revision != 2 || r.HubTranscribed() {
		t.Fatal("text recording changed")
	}
}

func assertDayAudioClosed(t *testing.T, e *testEngine) {
	t.Helper()
	if held, err := e.AudioHeld(dayID); err != nil || len(held) != 0 {
		t.Fatalf("held %v: %v", held, err)
	}
	if _, err := e.AudioRead(dayID, 0, make([]byte, 4)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if _, err := e.PutDayAudio(dayID, 0, pcmAt(0, 1)); !errors.Is(err, recordingwire.ErrTranscriptionFinal) {
		t.Fatal(err)
	}
	files, err := os.ReadDir(audioDirOf(e, dayID))
	if err != nil || len(files) != 1 || files[0].Name() != recordingwire.DayAudioDeadlineFile {
		t.Fatalf("remaining files: %v %v", files, err)
	}
}

func TestDayAudioExpiryWithoutModule(t *testing.T) {
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	now := dayClock.Add(time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, dayUpload(1, "Text"), now)
	if _, err := e.PutDayAudio(dayID, 0, pcmAt(0, 2)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(dayAudioTTL - time.Second)
	if _, err := e.PutDayAudio(dayID, 2, pcmAt(2, 2)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if held, err := e.AudioHeld(dayID); err != nil || len(held) > 0 {
		t.Fatalf("expired: %v %v", held, err)
	}
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "0")
	e.SetRecordingProvider(recordingwire.NoProvider{})
	e.PruneRecordings(now)
	e.SetRecordingProvider(e.Writers)
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	assertDayAudioClosed(t, e)
}

func TestDayAudioCannotConsumeMeeting(t *testing.T) {
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	e, _ := hubEngine(t, nil)
	hubMeeting(t, e, recID, dayClock)
	if _, err := e.AudioPut(recID, 0, pcmAt(0, 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutDayAudio(recID, 0, pcmAt(0, 2)); !errors.Is(err, recordingwire.ErrNotHub) {
		t.Fatal(err)
	}
	held, err := e.AudioHeld(recID)
	if err != nil || len(held) == 0 {
		t.Fatal(err)
	}
	if err := e.AckRecordingAudio(recID, held); !errors.Is(err, recordingwire.ErrNotDayAudio) {
		t.Fatal(err)
	}
	if n, err := e.AudioRead(recID, 0, make([]byte, 4)); n != 4 || err != nil {
		t.Fatalf("meeting: %d %v", n, err)
	}
}

func TestDayAudioLostDeadline(t *testing.T) {
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	now := dayClock.Add(time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, dayUpload(1, "Text"), now)
	if _, err := e.PutDayAudio(dayID, 0, pcmAt(0, 2)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(audioDirOf(e, dayID), recordingwire.DayAudioDeadlineFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutDayAudio(dayID, 2, pcmAt(2, 2)); !errors.Is(err, recordingwire.ErrTranscriptionFinal) {
		t.Fatal(err)
	}
	e.PruneRecordings(now)
	assertDayAudioClosed(t, e)
}
