package recording

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// finalState waits for recording id's state to be want.
func (h *hubFixture) finalState(id, want string) {
	h.t.Helper()
	waitFor(h.t, "state "+want, func() bool {
		h.s.finalRound(context.Background())
		return h.transcription(id)["state"] == want
	})
}

// The pass waits for the gap uploads; from its start the hub takes no more audio; its windows replace the live
// sentences where it did not keep them; the transcript of record is the hub's; the minutes are
// made from it and the audio goes once they are written.
func TestFinalPass(t *testing.T) {
	h := newHubFixture(t)
	h.meetingAudio(meetingRec)
	h.tr.set(func(f *fakeTranscriber) {
		f.replay = jobScript{windows: []fakeWindow{{0, 3, false, []fakeLine{{0.5, 1.5, "Replay one."}, {2.2, 2.8, "Replay in the gap."}}},
			{3, 6, true, nil}}, usage: 7}
	})
	h.s.finalRound(context.Background())
	if tr := h.transcription(meetingRec); tr["state"] != "finishing" || len(tr["gaps"].([]any)) != 1 {
		t.Fatalf("waiting for the gap: %v", tr)
	}
	if len(h.tr.jobsOf(extwire.TranscriptionReplay)) != 0 {
		t.Fatal("the pass started with a gap left")
	}
	path := h.srv.URL + "/api/v1/recordings/" + meetingRec + "/audio?at=2"
	req, _ := http.NewRequest("PUT", path, strings.NewReader(string(make([]byte, 2*2*recordingwire.AudioRate))))
	resp, err := h.srv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("gap upload: %v %v", err, resp)
	}
	resp.Body.Close()
	h.finalState(meetingRec, "final")
	jobs := h.tr.jobsOf(extwire.TranscriptionReplay)
	if len(jobs) != 1 || jobs[0].start.Speed != 4 || *jobs[0].start.At != 0 || jobs[0].start.Language != "en-US" {
		t.Fatalf("replay jobs: %+v", jobs)
	}
	frames, audio, _, _ := jobs[0].snapshot()
	var refs []string
	for _, f := range frames {
		if f.Type == extwire.TFReference {
			refs = append(refs, *f.Text)
		}
	}
	if !slices.Equal(refs, []string{"Live one.", "Phone in the gap.", "Live two."}) || audio != 6*recordingwire.AudioRate {
		t.Fatalf("references %q, %d samples", refs, audio)
	}
	if got := h.hubTexts(meetingRec); !slices.Equal(got, []string{"Replay one.", "Replay in the gap.", "Live two."}) {
		t.Fatalf("the final transcript %q", got)
	}
	m, _, _ := writersOf(h.engine()).MeetingRead(meetingRec)
	if tr := m.Transcription; tr.UsageSeconds < 7 || tr.FinalAt.IsZero() || len(tr.Gaps) != 0 {
		t.Fatalf("transcription %+v", tr)
	}
	put, _ := http.NewRequest("PUT", path, strings.NewReader("ab"))
	if resp, err := h.srv.Client().Do(put); err != nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("audio after the pass: %v %v", err, resp)
	}
	audioDir := filepath.Join(h.s.kbDir, recordingwire.KindRecording, meetingRec, "attachments", "audio")
	if _, err := os.Stat(audioDir); err != nil {
		t.Fatalf("the audio went before the minutes: %v", err)
	}
	h.minutesFor(meetingRec, `{"title":"Design review","decisions":[{"text":"Keep the cap","line":1}]}`)
	if _, err := os.Stat(audioDir); !os.IsNotExist(err) {
		t.Fatalf("the audio after the final minutes: %v", err)
	}
}

// While the pass runs the apps read how far it is (#13461): final_done, the end of the last window it finished, beside
// the recording's end, kept in meeting.json; neither once the transcript is final.
func TestFinalPassProgress(t *testing.T) {
	h := newHubFixture(t)
	h.meetingAudio(meetingRec)
	gate := make(chan struct{})
	h.tr.set(func(f *fakeTranscriber) {
		f.replay = jobScript{windows: []fakeWindow{{0, 3, false, []fakeLine{{0.5, 1.5, "Replay one."}}}, {3, 9, false, nil}},
			endGate: gate}
	})
	recTimings(h.s, map[string]time.Duration{"finalGapWait": 0}, nil)
	h.s.finalRound(context.Background())
	waitFor(t, "the first window's progress", func() bool {
		tr := h.transcription(meetingRec)
		return tr["state"] == "finishing" && tr["final_done"] == 3.0 && tr["end"] == 6.0
	})
	if m, _, _ := writersOf(h.engine()).MeetingRead(meetingRec); m.Transcription.FinalDone != 3 {
		t.Fatalf("meeting.json %+v", m.Transcription)
	}
	close(gate)
	h.finalState(meetingRec, "final")
	if tr := h.transcription(meetingRec); tr["final_done"] != nil || tr["end"] != nil {
		t.Fatalf("final %v", tr)
	}
}

// From the pass's start the phone's socket and gap uploads are refused transcription_final; a pass that waited
// finalGapWait starts with gaps left.
func TestFinalPassAfterTheWait(t *testing.T) {
	h := newHubFixture(t)
	h.meetingAudio(meetingRec)
	h.tr.set(func(f *fakeTranscriber) {
		f.replay = jobScript{windows: []fakeWindow{{0, 6, false, []fakeLine{{0.5, 1.5, "Replay one."}}}}}
	})
	e := h.engine()
	h.s.finalLook(context.Background(), transcriptionOf(e), meetingRec, time.Now().Add(2*h.s.tmNow().finalGapWait))
	waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
	tr := h.transcription(meetingRec)
	if gaps := tr["gaps"].([]any); len(gaps) != 1 {
		t.Fatalf("the gaps the pass had no audio for: %v", tr)
	}
	p := dialPhone(t, h.sockets, meetingRec)
	if f := p.wait("error", 1); f["code"] != codeTranscriptionFinal {
		t.Fatalf("socket after the pass: %v", f)
	}
}

// finalRetryAfter keeps the two budgets apart: unreachable tries use theirs whatever failed before, and a failed try
// counts only the tries that were not unreachable.
func TestFinalRetryAfter(t *testing.T) {
	for _, c := range []struct {
		tries, unreachable int
		now                bool
		wait               time.Duration
		ok                 bool
	}{
		{1, 0, false, time.Minute, true},
		{2, 0, false, 5 * time.Minute, true},
		{3, 0, false, 0, false},
		{1, 1, true, time.Minute, true},
		{5, 5, true, time.Hour, true},
		{6, 6, true, 0, false},
		{4, 2, true, 5 * time.Minute, true},  // two failed tries before: the unreachable budget is untouched
		{4, 2, false, 5 * time.Minute, true}, // the second failed try, after two unreachable ones
		{5, 2, false, 0, false},              // the third: unreachable tries do not lengthen the failed budget
		{7, 5, false, 5 * time.Minute, true}, // a failed try after a long outage: its second
		{0, 0, false, 0, false},
	} {
		wait, ok := finalRetryAfter(defaultTimings(), recordingwire.MeetingTranscription{FinalTries: c.tries, FinalUnreachable: c.unreachable}, c.now)
		if wait != c.wait || ok != c.ok {
			t.Errorf("tries %d, unreachable %d, this one unreachable %v: %v %v, want %v %v", c.tries, c.unreachable, c.now, wait, ok, c.wait, c.ok)
		}
	}
}

// A recording no complete upload ended is complete for the pass feedStale after its last upload.
func TestFinalPassNeverComplete(t *testing.T) {
	h := newHubFixture(t)
	h.tr.set(func(f *fakeTranscriber) {
		f.live = jobScript{lines: liveTwo[:1]}
		f.replay = jobScript{windows: []fakeWindow{{0, 2, false, []fakeLine{{0.5, 1.5, "Replay one."}}}}}
	})
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(2)
	p.wait("line", 1)
	_ = p.c.CloseNow()
	e := h.engine()
	h.s.finalLook(context.Background(), transcriptionOf(e), meetingRec, time.Now())
	if tr := h.transcription(meetingRec); tr["state"] != "live" {
		t.Fatalf("before its end: %v", tr)
	}
	h.s.finalLook(context.Background(), transcriptionOf(e), meetingRec, time.Now().Add(feedStale+time.Minute))
	waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
	if got := h.hubTexts(meetingRec); !slices.Equal(got, []string{"Replay one."}) {
		t.Fatalf("the final transcript %q", got)
	}
}

// A recording deleted, or gone with the retention, ends its socket and job.
func TestHubRunStoppedByDeleteAndRetention(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(1)
	h.do("DELETE", "/api/v1/recordings/"+meetingRec, "", nil, http.StatusOK)
	if f := p.wait("error", 1); f["code"] != codeRecordingDeleted {
		t.Fatalf("deleted: %v", f)
	}
	if h.s.hubRunOf(meetingRec) != nil {
		t.Fatal("the run outlived the recording")
	}

	h.hubUpload(meetingOther, 1, nil)
	other, _ := h.open(meetingOther, 0, nil)
	other.audio(1)
	e := h.engine()
	e.expire(meetingOther)
	// The store can reopen read-only between retention and the sweep, with no provider installed.
	h.f.mu.Lock()
	h.f.hello.KB = &KBSettings{ReadOnly: true}
	h.f.mu.Unlock()
	h.s.HubSweep(h.s.recordingLookup())
	if f := other.wait("error", 1); f["code"] != codeRecordingDeleted {
		t.Fatalf("gone with the retention: %v", f)
	}
}

// The recording's delete ends its final pass at once: the replay job is closed, not left transcribing a meeting that
// is gone; the trim (through the sweep) does too.
func TestFinalPassEndsWithTheRecording(t *testing.T) {
	h := newHubFixture(t)
	h.meetingAudio(meetingRec)
	h.tr.set(func(f *fakeTranscriber) { f.replay = jobScript{noAck: true} })
	recTimings(h.s, map[string]time.Duration{"finalGapWait": 0, "replayAhead": time.Second, "jobDoneWait": time.Minute}, nil)
	h.s.finalRound(context.Background())
	waitFor(t, "the replay waiting for its acks", func() bool {
		jobs := h.tr.jobsOf(extwire.TranscriptionReplay)
		if len(jobs) != 1 {
			return false
		}
		_, audio, _, _ := jobs[0].snapshot()
		return audio > recordingwire.AudioRate
	})
	h.do("DELETE", "/api/v1/recordings/"+meetingRec, "", nil, http.StatusOK)
	waitFor(t, "the replay job closed", func() bool { return h.tr.jobsOf(extwire.TranscriptionReplay)[0].over() })

	h.meetingAudio(meetingOther)
	h.s.finalRound(context.Background())
	waitFor(t, "the replay waiting for its acks", func() bool { return len(h.tr.jobsOf(extwire.TranscriptionReplay)) == 2 })
	e := h.engine()
	e.expire(meetingOther)
	h.s.HubSweep(h.s.recordingLookup())
	waitFor(t, "the replay job closed", func() bool { return h.tr.jobsOf(extwire.TranscriptionReplay)[1].over() })
}

// The final pass waits for the live job's last sentences after the phone's end: a complete upload right after the
// end starts no pass before the socket got its last lines and was closed 1000.
func TestFinalPassWaitsForTheLastLines(t *testing.T) {
	h := newHubFixture(t)
	gate := make(chan struct{})
	h.tr.set(func(f *fakeTranscriber) {
		f.live = jobScript{lines: liveTwo[:1], held: true, endGate: gate}
		f.replay = jobScript{windows: []fakeWindow{{0, 2, false, []fakeLine{{0.5, 1.5, "Replay one."}}}}}
	})
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(2)
	p.send(map[string]any{"type": "end", "at": 2.0})
	waitFor(t, "the job told of the end", func() bool {
		jobs := h.tr.jobsOf(extwire.TranscriptionLive)
		if len(jobs) != 1 {
			return false
		}
		_, _, _, ended := jobs[0].snapshot()
		return ended
	})
	h.hubUpload(meetingRec, 2, map[string]any{"complete": true, "duration": 2.0})
	h.s.finalRound(context.Background())
	h.s.hubTr.mu.Lock()
	st := h.s.hubTr.passes[meetingRec]
	running := st != nil && st.running
	h.s.hubTr.mu.Unlock()
	m, _, _ := writersOf(h.engine()).MeetingRead(meetingRec)
	if running || !m.Transcription.FinalFrom.IsZero() {
		t.Fatal("the pass started before the last lines")
	}
	close(gate)
	if f := p.wait("line", 1); f["text"] != liveTwo[0].text {
		t.Fatalf("line %v", f)
	}
	if status := p.waitClosed(); status != websocket.StatusNormalClosure || len(p.of("error")) != 0 {
		t.Fatalf("closed %d, errors %v", status, p.of("error"))
	}
	h.finalState(meetingRec, "final")
}

// The final pass marks Persona's echo among its sentences by the timeline's spans and their answers (writers/echo.go),
// keeping the marked sentence in the transcript and excluding it from the character count. The host
// checks the corresponding detail and transcript.md in TestRecordingFinalPassEchoInDetail.
func TestFinalPassMarksEcho(t *testing.T) {
	h := newHubFixture(t)
	h.meetingAudio(meetingRec)
	h.hubUpload(meetingRec, 3, map[string]any{"complete": true, "duration": 6.0, "ended_at": time.Now().UTC().Format(time.RFC3339),
		"segments": phoneSegs(fakeLine{0.4, 1.6, "Phone one."}, fakeLine{2.1, 2.9, "Phone in the gap."}),
		"timeline": map[string]any{"speaking": []map[string]any{{"start": 4.0, "end": 5.2, "text": "Bo owns the regression test."}}}})
	h.tr.set(func(f *fakeTranscriber) {
		f.replay = jobScript{windows: []fakeWindow{{0, 6, false, []fakeLine{{0.5, 1.5, "Replay one."}, {4.2, 5.0, "Bo owns the regression test."},
			{4.4, 4.9, "Wait, who owns the docs?"}}}}}
	})
	h.s.finalLook(context.Background(), transcriptionOf(h.engine()), meetingRec, time.Now().Add(2*h.s.tmNow().finalGapWait))
	waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
	if got, echo := h.hubTexts(meetingRec), h.hubEcho(meetingRec); len(got) != 3 || !slices.Equal(echo, []bool{false, true, false}) {
		t.Fatalf("the final transcript %q, echo %v", got, echo)
	}
	r, ok := h.engine().Recording(meetingRec)
	if want := len("Replay one.") + len("Wait, who owns the docs?") + len("Phone in the gap."); !ok || r.Chars != want {
		t.Fatalf("chars %d, want %d (Persona's echo left out)", r.Chars, want)
	}
}

// A hole larger than replayAhead must not deadlock the final pass waiting for acks over skipped silence:
// only actual unacknowledged audio counts toward replayAhead.
func TestFinalPassReplaySkipsHoleLargerThanReplayAhead(t *testing.T) {
	h := newHubFixture(t)
	h.tr.set(func(f *fakeTranscriber) {
		f.live = jobScript{lines: []fakeLine{{0.2, 0.8, "Live one."}}}
		f.replay = jobScript{windows: []fakeWindow{
			{0, 1, false, []fakeLine{{0.2, 0.8, "Before hole."}}},
			{10, 11, false, []fakeLine{{10.2, 10.8, "After hole."}}},
		}}
	})
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(1)
	p.send(map[string]any{"type": "seek", "at": 10.0})
	p.audio(1)
	p.send(map[string]any{"type": "end", "at": 11.0})
	p.waitClosed()
	h.hubUpload(meetingRec, 2, map[string]any{"complete": true, "duration": 11.0, "ended_at": time.Now().UTC().Format(time.RFC3339)})
	recTimings(h.s, map[string]time.Duration{
		"finalGapWait": 0,
		"replayAhead":  time.Second,
		"jobDoneWait":  300 * time.Millisecond,
	}, map[string][]time.Duration{
		"finalRetries":            {},
		"finalUnreachableRetries": {},
	})
	h.s.finalRound(context.Background())
	waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
	jobs := h.tr.jobsOf(extwire.TranscriptionReplay)
	if len(jobs) != 1 {
		t.Fatalf("replay jobs = %d, want 1", len(jobs))
	}
	_, audio, seeks, ended := jobs[0].snapshot()
	if audio != 2*recordingwire.AudioRate || !slices.Equal(seeks, []float64{10.0}) || !ended {
		t.Fatalf("replay after large hole: audio=%d seeks=%v ended=%v, want audio=%d seeks=[10] ended=true",
			audio, seeks, ended, 2*recordingwire.AudioRate)
	}
	if got := h.hubTexts(meetingRec); !slices.Equal(got, []string{"Before hole.", "After hole."}) {
		t.Fatalf("final transcript = %q, want [Before hole. After hole.]", got)
	}
}

// Seeking a live job over a gap larger than liveAhead must not count the skipped gap as unacknowledged audio
// and falsely mark subsequent frames behind, while real unacked audio past liveAhead must still trip behind.
func TestLiveJobSeekOverLargeGapDoesNotMarkBehind(t *testing.T) {
	h := newHubFixture(t)
	recTimings(h.s, map[string]time.Duration{"liveAhead": time.Second}, nil)
	r := &hubRun{s: h.s.Recordings, id: meetingRec}
	j := &liveJob{
		run:    r,
		q:      make(chan jobOut, jobQueue),
		startS: 0,
		sentS:  recordingwire.AudioRate,
		ackedS: recordingwire.AudioRate,
		ready:  true,
	}
	frame := make([]byte, recordingwire.AudioRate/10*2) // 100 ms
	from := int64(5 * recordingwire.AudioRate)          // 4 s gap > 1 s liveAhead
	j.feedLocked(from, frame)
	j.feedLocked(from+int64(len(frame)/2), frame)
	if j.behind {
		t.Fatal("live job was falsely marked behind after seeking over a gap larger than liveAhead")
	}
	if got, want := j.sentS, from+int64(len(frame)); got != want {
		t.Fatalf("sentS = %d, want %d (second post-seek frame was dropped)", got, want)
	}
	if got := len(j.q); got != 3 {
		t.Fatalf("queued frames = %d, want 3 (1 seek + 2 audio)", got)
	}
	// Feeding real unacknowledged audio past liveAhead (1 s) must still trip behind.
	full := make([]byte, recordingwire.AudioRate*2) // 1 s of real audio
	j.feedLocked(j.sentS, full)                     // total actual unacked audio now 1.2 s > 1 s
	j.feedLocked(j.sentS, frame)                    // must now observe > liveAhead and trip behind
	if !j.behind {
		t.Fatal("live job failed to trip behind after actual unacknowledged audio exceeded liveAhead")
	}
}

// The hub transcript says whose times its sentences carry (docs/assistant/meeting-minutes.md "Speakers (#17674)"): the
// live sentences are exact while every live job declared exact_times; the final transcript is exact when the windows
// the pass did not keep came from a job that declared it and every live sentence left in it was exact.
func TestFinalPassTiming(t *testing.T) {
	exactFeatures := []string{extwire.TranscriptionLive, extwire.TranscriptionReplay, extwire.TranscriptionInterim, extwire.TranscriptionExactTimes}
	both := []fakeWindow{{0, 3, false, []fakeLine{{0.5, 1.5, "Replay one."}}}, {3, 6, false, []fakeLine{{4.2, 5.0, "Replay two."}}}}
	keptSecond := []fakeWindow{{0, 3, false, []fakeLine{{0.5, 1.5, "Replay one."}}}, {3, 6, true, nil}}
	for _, c := range []struct {
		name                   string
		liveExact, replayExact bool
		windows                []fakeWindow
		wantLive, wantFinal    recordingwire.TranscriptTiming
		wantTexts              []string
	}{
		{"both exact", true, true, both, recordingwire.TimingExact, recordingwire.TimingExact, []string{"Replay one.", "Replay two."}},
		{"live sentence left, exact", true, true, keptSecond, recordingwire.TimingExact, recordingwire.TimingExact, []string{"Replay one.", "Live two."}},
		{"live sentence left, spread", false, true, keptSecond, recordingwire.TimingSpread, recordingwire.TimingSpread, []string{"Replay one.", "Live two."}},
		{"no live sentence left", false, true, both, recordingwire.TimingSpread, recordingwire.TimingExact, []string{"Replay one.", "Replay two."}},
		{"pass not exact", true, false, both, recordingwire.TimingExact, recordingwire.TimingSpread, []string{"Replay one.", "Replay two."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHubFixture(t)
			live := jobScript{lines: liveTwo}
			if c.liveExact {
				live.features = exactFeatures
			}
			h.meetingAudioWith(meetingRec, live)
			if ht, err := h.engine().HubTranscript(meetingRec); err != nil || ht.Timing != c.wantLive {
				t.Fatalf("the live sentences' timing %q (%v), want %q", ht.Timing, err, c.wantLive)
			}
			h.tr.set(func(f *fakeTranscriber) {
				f.replay = jobScript{windows: c.windows}
				if c.replayExact {
					f.replay.features = exactFeatures
				}
			})
			h.s.finalLook(context.Background(), transcriptionOf(h.engine()), meetingRec, time.Now().Add(2*h.s.tmNow().finalGapWait))
			waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
			ht, err := h.engine().HubTranscript(meetingRec)
			if err != nil || ht.Timing != c.wantFinal || ht.Pass != recordingwire.HubPassFinal {
				t.Fatalf("the final transcript's timing %q, pass %q (%v), want %q", ht.Timing, ht.Pass, err, c.wantFinal)
			}
			if got := h.hubTexts(meetingRec); !slices.Equal(got, c.wantTexts) {
				t.Fatalf("the final transcript %q", got)
			}
		})
	}
}

// A final transcript stored before a crash (before the state said final) is taken as it is on the next try, its
// timing kept: no replay runs again.
func TestFinalPassAfterACrashKeepsItsTiming(t *testing.T) {
	for _, timing := range []recordingwire.TranscriptTiming{recordingwire.TimingExact, recordingwire.TimingSpread} {
		t.Run(string(timing), func(t *testing.T) {
			h := newHubFixture(t)
			h.meetingAudio(meetingRec)
			stored := []kbwire.RecordingSegment{{Start: 0.5, End: 1.5, Text: "Stored one.", Source: recordingwire.SourceHub}}
			if _, err := writersOf(h.engine()).HubTranscriptPutWithTiming(meetingRec, recordingwire.HubPassFinal, timing, stored); err != nil {
				t.Fatal(err)
			}
			h.s.finalLook(context.Background(), transcriptionOf(h.engine()), meetingRec, time.Now().Add(2*h.s.tmNow().finalGapWait))
			waitFor(t, "final", func() bool { return h.transcription(meetingRec)["state"] == "final" })
			h.stopRuns()
			h.s.finalRound(t.Context())
			h.stopRuns()
			m, _, err := writersOf(h.engine()).MeetingRead(meetingRec)
			if err != nil || m.Transcription.FinalTries != 1 {
				t.Fatalf("repeat final round: %+v, %v", m.Transcription, err)
			}
			ht, err := h.engine().HubTranscript(meetingRec)
			if err != nil || ht.Timing != timing || !slices.Equal(h.hubTexts(meetingRec), []string{"Stored one."}) {
				t.Fatalf("after the crash: %+v %v", ht, err)
			}
			if jobs := h.tr.jobsOf(extwire.TranscriptionReplay); len(jobs) != 0 {
				t.Fatalf("a replay ran again: %d", len(jobs))
			}
		})
	}
}

// A completed hub-mode recording with no stored audio (such as a bot session whose audio stream never
// delivered PCM) does not wait finalGapWait (30 minutes): finalRound finishes it immediately so
// minutes can start promptly from captions, while a phone recording with partial audio and a gap still waits.
// The bot's captions are its transcript: final with no gaps (#28501), not failed with one over the whole meeting.
func TestFinalPassNoAudioStartsMinutesPromptlyWithoutGapWait(t *testing.T) {
	h := newHubFixture(t)
	recTimings(h.s, map[string]time.Duration{"finalGapWait": 30 * time.Minute}, nil)

	// 1. Bot recording with 0 bytes of hub audio and Lark captions: completes -> immediately final from its captions -> minutes start at once.
	capPort := h.s.Capture()
	ctx := t.Context()
	started := time.Now().UTC().Add(-15 * time.Minute)
	ended := time.Now().UTC()
	botRec := meetingRec
	u := recordingwire.RecordingUpload{
		Revision:      1,
		StartedAt:     started,
		EndedAt:       &ended,
		Duration:      900,
		Device:        recordingwire.DeviceLark,
		Title:         "No-Audio Bot Sync",
		Kind:          recordingwire.RecordingMeeting,
		Complete:      true,
		Segments:      []kbwire.RecordingSegment{{Start: 1, End: 5, Text: "We agreed to ship the fix today."}},
		Transcription: recordingwire.TranscriptionHub,
		Capture: &recordingwire.MeetingCapture{
			Kind:      recordingwire.CaptureKindLark,
			MeetingID: "7000999",
			MeetingNo: "999000111",
			BotOpenID: "ou_bot",
			JoinedAt:  started,
		},
	}
	u.SetRoom(recordingwire.AttendanceListener)
	if _, err := capPort.Put(ctx, botRec, u); err != nil {
		t.Fatalf("Capture.Put: %v", err)
	}
	// Verify gap [0, 900] was recorded in meeting.json, yet finalRound does NOT hold 30 minutes.
	m, _, err := writersOf(h.engine()).MeetingRead(botRec)
	if err != nil || len(m.Transcription.Gaps) == 0 {
		t.Fatalf("expected initial no-audio gap in meeting.json, got %+v %v", m.Transcription, err)
	}
	h.finalState(botRec, "final")
	if tr := h.transcription(botRec); len(tr["gaps"].([]any)) != 0 {
		t.Fatalf("a bot recording transcribed from its captions keeps gaps: %v", tr)
	}
	if segs, err := writersOf(h.engine()).RecordOf(botRec); err != nil || len(segs) != 1 || segs[0].Text != "We agreed to ship the fix today." {
		t.Fatalf("transcript of record = %+v %v", segs, err)
	}
	h.minutesFor(botRec, `{"title":"No-Audio Bot Sync","decisions":[{"text":"Ship the fix today","line":1}]}`)
	if rec := h.stored(botRec); rec.MinutesState != recordingwire.MinutesReady {
		t.Fatalf("MinutesState = %q, want ready", rec.MinutesState)
	}

	// 2. Phone recording with partial stored audio and a gap still waits finalGapWait (30 minutes).
	h.meetingAudio(meetingOther)
	h.s.finalRound(context.Background())
	if tr := h.transcription(meetingOther); tr["state"] != "finishing" || len(tr["gaps"].([]any)) != 1 {
		t.Fatalf("phone recording with partial audio did not wait for gap upload: %v", tr)
	}
}

// A phone's hub-mode recording with no audio at all still ends failed with its gap (#28501 changes only a meeting
// bot's): the phone's text is the fallback for a hub that failed it.
func TestFinalPassNoAudioPhoneStaysFailed(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, map[string]any{"complete": true, "duration": 6.0, "ended_at": time.Now().UTC().Format(time.RFC3339),
		"segments": phoneSegs(fakeLine{0, 2, "Phone text."})})
	h.finalState(meetingRec, "failed")
	if tr := h.transcription(meetingRec); len(tr["gaps"].([]any)) == 0 {
		t.Fatalf("a phone recording with no audio lost its gap: %v", tr)
	}
}

// A queued job and timer can run just after deletion. Neither may reopen
// the recording or dial a transcription contribution.
func TestRecordingDeletedBeforeLiveJobStarts(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)
	run := h.s.hubRunOf(meetingRec)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := &liveJob{run: run, ctx: ctx, cancel: cancel}
	h.do("DELETE", "/api/v1/recordings/"+meetingRec, "", nil, http.StatusOK)
	run.tick(time.Now())
	run.runJob(job)
	if ctx.Err() == nil || len(h.tr.dialed()) != 0 || h.s.hubRunOf(meetingRec) != nil {
		t.Fatal("a late job survived deletion or restarted transcription")
	}
}
