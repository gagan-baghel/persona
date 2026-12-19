package recording

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/livealgo"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

// The final pass (docs/assistant/meeting-minutes.md "Gaps and the final pass"): once a hub-mode recording is complete,
// no audio socket is open (or it sent end) and no gap is left, or finalGapWait after the complete upload, the stored
// audio goes through the contribution's replay job at 4x, with the transcript of record as reference frames. From its
// start the recording takes no more audio (transcription_final). The final transcript is the pass's sentences in its
// windows, the live sentences in the windows it kept and wherever it did not get to; the echo rule marks Persona's echo
// among its sentences as among the live ones (kept, with the mark). A pass that fails is tried again after each of
// finalRetries from its first window not done, and a try that never reached the upstream (upstream_unavailable with
// nothing billed) after each of finalUnreachableRetries, counted apart (finalRetryAfter); then the state is final
// with the live sentences, or failed when the hub has none. A meeting bot's capture with no audio at all whose own
// text (the service's captions) holds speech is final with that text and no gaps (sourceTextOnly, #28501). The final transcript's timing is exact when its pass windows
// came from jobs that declared exact_times and the live sentences left in it were exact too (finalTiming). A recording
// that never completes is complete for the pass
// feedStale after its last upload. A meeting's pass asks the job for speaker labels where the contribution can give
// them (finalAsksSpeakers), and an exact final transcript stores them as its speaker timeline before the state says
// final (finalSpeakers). Once the pass stored its text the knowledge base makes the minutes (again, quietly) and
// deletes the audio when no minutes will come (writers.FinalTranscriptStored).

// finalPassState is one recording's final pass in this process: running (cancel ends the try, its recording deleted
// or trimmed), when it may be tried again, the windows it finished (kept across tries) and where they end, whether
// the try running billed anything, and the speaker timeline's engine: the contribution that labelled speakers (empty:
// none did).
type finalPassState struct {
	running bool
	cancel  context.CancelFunc
	nextAt  time.Time
	doneTo  float64
	windows []finalWindow
	billed  bool
	voiced  string
}

// finalWindow is one window of a replay: its span, whether the hub's text stays (kept), the pass's sentences in it,
// whether their times are the service's (exact: the job declared exact_times), and, when the job told speakers apart
// there (separated), each sentence's voice: the job's label prefixed with the try, so labels of two tries never meet
// (empty: none).
type finalWindow struct {
	from, to  float64
	kept      bool
	exact     bool
	sentences []kbwire.RecordingSegment
	separated bool
	voices    []recordingwire.SpeakerClusterID
}

// minTurn is the shortest labelled sentence that becomes a speaker turn, in seconds.
const minTurn = 0.05

// replayFrame is how much audio one binary frame of a replay carries (one second, under the 64 KiB a frame may be).
const replayFrame = recordingwire.AudioRate * 2

var (
	errNoReplay  = errors.New("the transcription contribution has no replay")
	errNoDone    = errors.New("the replay job did not finish")
	errFinalDone = errors.New("the final pass already ran")
)

// finalPasses looks at the hub-mode recordings every finalEvery, and when kicked (a complete upload, a socket's end,
// the last gap uploaded), until ctx ends; restarted, it resumes the passes that were running.
func (s *Recordings) finalPasses(ctx context.Context) {
	t := time.NewTicker(s.tm().finalEvery)
	defer t.Stop()
	s.kickFinal() // makes the channel
	s.hubTr.mu.Lock()
	kick := s.hubTr.kick
	s.hubTr.mu.Unlock()
	for {
		s.finalRound(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

// finalRound is one look at every hub-mode recording still needing the manager (while the assistant is connected
// and not on standby: the knowledge base is its, kbLoop).
func (s *Recordings) finalRound(ctx context.Context) {
	if !s.h.KBConnected() || s.hello(ctx).Assistant.Standby {
		return
	}
	e, err := s.kbGet(ctx)
	if err != nil {
		return
	}
	store := transcriptionOf(e)
	if store.read.ReadOnly() || s.kbReadOnly(ctx) {
		return
	}
	s.HubSweep(store.read)
	ids, err := store.writers.HubRecordings()
	if err != nil {
		return
	}
	now := time.Now()
	for _, id := range ids {
		s.finalLook(ctx, store, id, now)
	}
	s.hubTr.mu.Lock()
	for id, st := range s.hubTr.passes { // a recording gone, or done: nothing left of its pass
		if !st.running && !slices.Contains(ids, id) {
			delete(s.hubTr.passes, id)
		}
	}
	s.hubTr.mu.Unlock()
}

// finalLook starts recording id's final pass when it is due.
func (s *Recordings) finalLook(ctx context.Context, store transcriptionStore, id string, now time.Time) {
	wr := store.writers
	_, rec, err := wr.MeetingRead(id)
	if err != nil || !rec.HubTranscribed() || rec.Trimmed() {
		return
	}
	t := rec.Conv.Transcription
	if t.State == recordingwire.TranscriptionFinal || t.State == recordingwire.TranscriptionFailed {
		return
	}
	s.hubTr.mu.Lock()
	if s.hubTr.passes == nil {
		s.hubTr.passes = map[string]*finalPassState{}
	}
	st := s.hubTr.passes[string(rec.ID)]
	if st == nil {
		st = &finalPassState{}
		s.hubTr.passes[string(rec.ID)] = st
	}
	busy := st.running || now.Before(st.nextAt)
	s.hubTr.mu.Unlock()
	if busy {
		return
	}
	complete := !t.CompleteAt.IsZero()
	stale := !complete && !rec.Updated.IsZero() && now.Sub(rec.Updated) >= feedStale // never completes: its end
	if !complete && !stale {
		return
	}
	if t.FinalFrom.IsZero() {
		if t.State == recordingwire.TranscriptionLive {
			if _, err := wr.TranscriptionUpdate(string(rec.ID), func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
				if t.State == recordingwire.TranscriptionLive {
					t.State = recordingwire.TranscriptionFinishing
				}
				return nil
			}); err != nil {
				s.logf("recording %s: transcription finishing: %v", rec.ID, err)
				return
			}
		}
		run := s.hubRunOf(string(rec.ID))
		open := run != nil && run.socketOpen()
		waited := complete && now.Sub(t.CompleteAt) >= s.tm().finalGapWait
		held, heldErr := wr.AudioHeld(string(rec.ID))
		noAudio := heldErr == nil && len(held) == 0
		waitForGaps := len(t.Gaps) > 0 && !noAudio && !isBotRecording(rec)
		if !stale && !waited && (open || waitForGaps) {
			return // waits for the socket's end and the gap uploads
		}
	}
	s.hubTr.mu.Lock()
	if st.running {
		s.hubTr.mu.Unlock()
		return
	}
	pctx, cancel := context.WithCancel(ctx)
	st.running, st.cancel = true, cancel
	s.hubTr.mu.Unlock()
	s.hubTr.wg.Add(1)
	go func() {
		defer s.hubTr.wg.Done()
		defer cancel()
		defer func() {
			s.hubTr.mu.Lock()
			st.running, st.cancel = false, nil
			s.hubTr.mu.Unlock()
		}()
		if err := s.finalPass(pctx, store, string(rec.ID), st); err != nil {
			s.logf("recording %s: final pass: %v", rec.ID, err)
		}
	}()
}

// finalCancel ends recording id's final pass running in this process, if any (the recording deleted or trimmed): its
// replay job is closed at once rather than transcribing what is gone; the try is not counted.
func (s *Recordings) finalCancel(id string) {
	id, ok := recordingwire.RecordingID(id)
	if !ok {
		return
	}
	s.hubTr.mu.Lock()
	var cancel context.CancelFunc
	if st := s.hubTr.passes[id]; st != nil {
		cancel = st.cancel
	}
	s.hubTr.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// finalPass is one try of recording id's final pass.
func (s *Recordings) finalPass(ctx context.Context, store transcriptionStore, id string, st *finalPassState) error {
	wr := store.writers
	now := time.Now()
	s.hubTr.mu.Lock()
	doneTo := st.doneTo
	s.hubTr.mu.Unlock()
	t, err := wr.TranscriptionUpdate(id, func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
		if t.State == recordingwire.TranscriptionFinal || t.State == recordingwire.TranscriptionFailed {
			return errFinalDone
		}
		t.State = recordingwire.TranscriptionFinishing
		if t.FinalFrom.IsZero() {
			t.FinalFrom = now.UTC() // transcription_final from here
		}
		t.FinalTries++
		t.FinalDone = doneTo // the apps' progress: what this process has done (none after a restart, which starts over)
		return nil
	})
	switch {
	case errors.Is(err, errFinalDone):
		return nil
	case err != nil:
		return err
	}
	s.hubTr.mu.Lock()
	st.billed = false
	s.hubTr.mu.Unlock()
	s.hubStop(id, codeTranscriptionFinal) // the live pass's last sentences are written first
	h, err := store.hubTranscript(id)
	if err != nil {
		return err
	}
	var tl recordingwire.Timeline // the complete upload's: its speaking spans mark Persona's echo in the final transcript
	if t.Timeline != nil {
		tl = *t.Timeline
	}
	live, liveTiming := h.Segments, h.EffectiveTiming()
	if h.Pass == recordingwire.HubPassFinal { // stored before a crash, before the state: as it was, its timing too
		st.windows = []finalWindow{{from: 0, to: math.Inf(1), exact: liveTiming == recordingwire.TimingExact, sentences: h.Segments}}
		return s.finalEnd(wr, id, st, nil, liveTiming, tl)
	}
	held, err := wr.AudioHeld(id)
	if err != nil {
		return err
	}
	if len(held) == 0 { // no audio at all
		if len(live) == 0 && s.sourceTextOnly(wr, id) {
			return s.finalEndFrom(wr, id, st, nil, liveTiming, tl, true)
		}
		return s.finalEnd(wr, id, st, live, liveTiming, tl)
	}
	err = s.replay(ctx, wr, id, held, tl, st)
	switch {
	case err == nil, errors.Is(err, errNoReplay):
		return s.finalEnd(wr, id, st, live, liveTiming, tl)
	case ctx.Err() != nil:
		return err // the manager stops (resumed after the restart), or the recording went (finalCancel)
	}
	s.logf("recording %s: final pass try %d failed: %v", id, t.FinalTries, err)
	s.hubTr.mu.Lock()
	billed := st.billed
	s.hubTr.mu.Unlock()
	var je *transcribejob.Error
	// A busy service (#13446) that billed nothing was never reached either, as when busy was upstream_unavailable.
	unreachable := errors.As(err, &je) && (je.Code == extwire.TEUpstreamUnavailable || je.Code == extwire.TEUpstreamBusy) && !billed
	if unreachable {
		u, uerr := wr.TranscriptionUpdate(id, func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
			t.FinalUnreachable++
			return nil
		})
		if uerr != nil {
			return uerr
		}
		t = u
	}
	if wait, ok := finalRetryAfter(s.tm(), t, unreachable); ok {
		s.hubTr.mu.Lock()
		st.nextAt = time.Now().Add(wait)
		s.hubTr.mu.Unlock()
		return nil
	}
	return s.finalEnd(wr, id, st, live, liveTiming, tl)
}

// finalRetryAfter is how long after a failed try of the final pass the next one starts, false when none is left. A try
// that never reached the upstream (unreachable: counted in FinalUnreachable) waits by finalUnreachableRetries; any
// other failed try by finalRetries, counted among the tries that were not unreachable (#9535).
func finalRetryAfter(tm timings, t recordingwire.MeetingTranscription, unreachable bool) (time.Duration, bool) {
	waits, n := tm.finalRetries, t.FinalTries-t.FinalUnreachable
	if unreachable {
		waits, n = tm.finalUnreachableRetries, t.FinalUnreachable
	}
	if n < 1 || n > len(waits) {
		return 0, false
	}
	return waits[n-1], true
}

// finalEnd stores recording id's final transcript (the windows done, the live sentences elsewhere, whose timing is
// liveTiming) with its timing, Persona's echo in it marked by timeline tl (the live sentences judged before a late
// timeline repaired a span too), and its state: final, or failed when the hub has no sentence of its own; then the
// minutes are told.
func (s *Recordings) finalEnd(wr *writers.Writers, id string, st *finalPassState, live []kbwire.RecordingSegment, liveTiming recordingwire.TranscriptTiming,
	tl recordingwire.Timeline) error {
	return s.finalEndFrom(wr, id, st, live, liveTiming, tl, false)
}

// finalEndFrom is finalEnd; sourceText says the recording's own text is its whole transcript (sourceTextOnly): then
// the state is final with no sentence of the hub's, and the gaps go, since that text covers the meeting.
func (s *Recordings) finalEndFrom(wr *writers.Writers, id string, st *finalPassState, live []kbwire.RecordingSegment, liveTiming recordingwire.TranscriptTiming,
	tl recordingwire.Timeline, sourceText bool) error {
	merged := mergeFinal(st.windows, live)
	timing := finalTiming(st.windows, live, liveTiming)
	for i, sg := range merged {
		if !sg.Echo {
			merged[i].Echo = writers.EchoOf(tl, sg.Start, sg.End, sg.Text)
		}
	}
	state := recordingwire.TranscriptionFinal
	if len(merged) == 0 && !sourceText {
		state = recordingwire.TranscriptionFailed
	}
	if len(merged) > 0 || len(live) > 0 {
		if _, err := wr.HubTranscriptPutWithTiming(id, recordingwire.HubPassFinal, timing, merged); err != nil {
			if errors.Is(err, kbwire.ErrNotFound) || errors.Is(err, recordingwire.ErrRecordingDeleted) {
				return nil
			}
			return err
		}
		s.finalSpeakers(wr, id, st, timing, tl)
	}
	now := time.Now().UTC()
	if _, err := wr.TranscriptionUpdate(id, func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
		t.State, t.FinalAt, t.Problem, t.Fallback = state, now, "", false
		if sourceText {
			t.Gaps = nil
		}
		return nil
	}); err != nil {
		return err
	}
	s.hubTr.mu.Lock()
	delete(s.hubTr.passes, id)
	s.hubTr.mu.Unlock()
	s.logf("recording %s: final pass %s: %d sentence(s), %d window(s), timing %s", id, state, len(merged), len(st.windows), timing)
	if err := wr.FinalTranscriptStored(id); err != nil {
		s.logf("recording %s: final transcript stored: %v", id, err)
	}
	s.kbWake() // the minutes, from the final transcript
	return nil
}

// sourceTextOnly: recording id is a meeting bot's capture (isBotRecording) whose own uploaded text, the meeting
// service's captions, holds speech: with no audio at all on the hub (its live audio refused, #28501, or never sent)
// that text is its final transcript, not a failed one with a gap over the whole meeting. A phone's recording is not:
// its text is the fallback for a hub that failed it.
func (s *Recordings) sourceTextOnly(wr *writers.Writers, id string) bool {
	_, rec, err := wr.MeetingRead(id)
	if err != nil || !isBotRecording(rec) {
		return false
	}
	segs, err := wr.RecordOf(id)
	if err != nil {
		return false
	}
	for _, sg := range segs {
		if !sg.Echo && strings.TrimSpace(sg.Text) != "" {
			return true
		}
	}
	return false
}

// finalSpeakers stores the speaker timeline of recording id's final pass (docs/assistant/meeting-minutes.md "Speakers
// (#17674)"), once its final transcript is stored with timing and before its state says final, so the minutes have it:
// one turn per labelled sentence of a window the pass did not keep (Persona's echo by timeline tl left out), covered
// where the pass told speakers apart, within the audio held. Only an exact transcript gets one: alignment labels no
// hub line of a spread one. A failure costs only the speakers (logged), never the transcript or the minutes.
func (s *Recordings) finalSpeakers(wr *writers.Writers, id string, st *finalPassState, timing recordingwire.TranscriptTiming, tl recordingwire.Timeline) {
	if timing != recordingwire.TimingExact || st.voiced == "" {
		return
	}
	var turns []recordingwire.RawSpeakerTurn
	var spans [][2]float64
	voices := map[recordingwire.SpeakerClusterID]bool{}
	for _, w := range st.windows {
		if w.kept || !w.separated {
			continue
		}
		spans = append(spans, [2]float64{w.from, w.to})
		for i, sg := range w.sentences {
			v := w.voices[i]
			if v == "" || sg.End-sg.Start < minTurn || sg.Echo || writers.EchoOf(tl, sg.Start, sg.End, sg.Text) {
				continue
			}
			turns = append(turns, recordingwire.RawSpeakerTurn{Start: sg.Start, End: sg.End, Cluster: v})
			voices[v] = true
		}
	}
	if len(turns) == 0 {
		return
	}
	held, err := wr.AudioHeld(id)
	if err != nil {
		s.logf("recording %s: speakers: %v", id, err)
		return
	}
	now := time.Now().UTC()
	req := recordingwire.SpeakerTurnsImportRequest{
		Run:     recordingwire.SpeakerRunID("final " + now.Format(time.RFC3339Nano)),
		Engine:  st.voiced,
		Covered: coveredHeld(spans, held),
		Turns:   turns,
		Source:  recordingwire.SpeakerSourceHub,
		Signals: map[string]recordingwire.SpeakerSignal{"voices": {Number: float64(len(voices))}},
	}
	if _, err := wr.ImportSpeakerTurns(id, req, now); err != nil {
		s.logf("recording %s: speakers: %v", id, err)
		return
	}
	s.logf("recording %s: speakers: %d turn(s), %d voice(s)", id, len(turns), len(voices))
}

// coveredHeld is the part of spans (in time order) within the audio held: the recording seconds a speaker timeline
// covers. The rule is livealgo.CoveredHeld; the named SpeakerSpan shape is mapped back for the import request.
func coveredHeld(spans, held [][2]float64) []recordingwire.SpeakerSpan {
	got := livealgo.CoveredHeld(spans, held)
	if got == nil {
		return nil
	}
	out := make([]recordingwire.SpeakerSpan, len(got))
	for i, s := range got {
		out[i] = recordingwire.SpeakerSpan(s)
	}
	return out
}

// finalAsksSpeakers says whether a try of the final pass asks the job for speaker labels: the contribution gives
// them with exact times (info), the recording is a meeting whose speakers the owner did not clear, and the try is
// not the last one left (t, counted as finalRetryAfter counts), which asks for the text alone.
func finalAsksSpeakers(info extwire.TranscriptionInfo, m recordingwire.Meeting, rec recordingwire.Recording, tm timings) bool {
	if !slices.Contains(info.Features, extwire.TranscriptionSpeakers) || !slices.Contains(info.Features, extwire.TranscriptionExactTimes) {
		return false
	}
	if !rec.IsMeeting() || m.Speakers != nil && m.Speakers.State == recordingwire.SpeakerStateCleared {
		return false
	}
	t := rec.Conv.Transcription
	return t.FinalTries-t.FinalUnreachable <= len(tm.finalRetries)
}

// mergeFinal is the final transcript: the pass's sentences in the windows it did not keep, and the live sentences
// (whose middle is) elsewhere, in time order. The pure merge is livealgo.MergeFinal; every kbwire field maps
// through so Echo, speaker and the rest survive unchanged.
func mergeFinal(windows []finalWindow, live []kbwire.RecordingSegment) []kbwire.RecordingSegment {
	merged := livealgo.MergeFinal(toAlgoFinalWindows(windows), toAlgoSegments(live))
	if merged == nil {
		return nil
	}
	out := make([]kbwire.RecordingSegment, len(merged))
	for i, sg := range merged {
		out[i] = fromAlgoSegment(sg)
	}
	return out
}

// passedOver: live sentence sg gives way to the pass (its middle is in a window the pass did not keep). The rule is
// livealgo.PassedOver.
func passedOver(windows []finalWindow, sg kbwire.RecordingSegment) bool {
	return livealgo.PassedOver(toAlgoFinalWindows(windows), toAlgoSegment(sg))
}

// finalTiming is the timing of the final transcript mergeFinal makes: exact when each window the pass did not keep
// came from a job that declared exact_times, and each live sentence left in it was exact (liveTiming); else spread.
// The rule is livealgo.FinalTiming.
func finalTiming(windows []finalWindow, live []kbwire.RecordingSegment, liveTiming recordingwire.TranscriptTiming) recordingwire.TranscriptTiming {
	return recordingwire.TranscriptTiming(livealgo.FinalTiming(toAlgoFinalWindows(windows), toAlgoSegments(live), livealgo.TranscriptTiming(liveTiming)))
}

// toAlgoFinalWindows maps the replay windows onto the pure contract, keeping
// only the span/keep/exact/sentence fields the merge and timing rules read.
func toAlgoFinalWindows(windows []finalWindow) []livealgo.FinalWindow {
	out := make([]livealgo.FinalWindow, len(windows))
	for i, w := range windows {
		out[i] = livealgo.FinalWindow{From: w.from, To: w.to, Kept: w.kept, Exact: w.exact, Sentences: toAlgoSegments(w.sentences)}
	}
	return out
}

// toAlgoSegments maps transcript-of-record segments onto the pure contract.
func toAlgoSegments(in []kbwire.RecordingSegment) []livealgo.TranscriptSegment {
	if in == nil {
		return nil
	}
	out := make([]livealgo.TranscriptSegment, len(in))
	for i, sg := range in {
		out[i] = toAlgoSegment(sg)
	}
	return out
}

func toAlgoSegment(sg kbwire.RecordingSegment) livealgo.TranscriptSegment {
	return livealgo.TranscriptSegment{
		Start: sg.Start, End: sg.End, Text: sg.Text, N: sg.N, Source: sg.Source,
		Echo: sg.Echo, Speaker: livealgo.SpeakerID(sg.Speaker), SpeakerUnsure: sg.SpeakerUnsure,
	}
}

func fromAlgoSegment(sg livealgo.TranscriptSegment) kbwire.RecordingSegment {
	return kbwire.RecordingSegment{
		Start: sg.Start, End: sg.End, Text: sg.Text, N: sg.N, Source: sg.Source,
		Echo: sg.Echo, Speaker: kbwire.SpeakerID(sg.Speaker), SpeakerUnsure: sg.SpeakerUnsure,
	}
}

// replay runs a replay job over recording id's audio held from the first window not done: the transcript of record
// as reference frames first, then the audio, at most replayAhead ahead of the job's ack, with seek over holes. The
// windows it finishes join st (also when it fails later).
func (s *Recordings) replay(ctx context.Context, wr *writers.Writers, id string, held [][2]float64, tl recordingwire.Timeline, st *finalPassState) error {
	ref, _, err := s.transcriptionTarget(ctx)
	if err != nil {
		return err
	}
	ictx, cancel := context.WithTimeout(ctx, s.tm().jobReadyWait)
	info, err := s.h.TranscriptionInfo(ictx, ref)
	cancel()
	if err != nil {
		return err
	}
	if !slices.Contains(info.Features, extwire.TranscriptionReplay) {
		return errNoReplay // the live sentences are final
	}
	s.hubTr.mu.Lock()
	doneTo := st.doneTo
	s.hubTr.mu.Unlock()
	pos := int64(-1)
	for _, h := range held {
		if h[1] > doneTo {
			pos = int64(math.Round(max(h[0], doneTo) * recordingwire.AudioRate))
			break
		}
	}
	if pos < 0 {
		return nil // every window done
	}
	record, err := wr.RecordOf(id)
	if err != nil {
		return err
	}
	m, rec, err := wr.MeetingRead(id)
	if err != nil {
		return err
	}
	ask := finalAsksSpeakers(info, m, rec, s.tm())
	jctx, jcancel := context.WithCancel(ctx)
	defer jcancel()
	rctx, rcancel := context.WithTimeout(jctx, s.tm().jobReadyWait)
	defer rcancel()
	jc, err := s.dialJob(rctx, ref)
	if err != nil {
		return err
	}
	speed := float64(time.Second) / float64(s.tm().replaySecond) // four times real time, the replaySecond timing's default
	start := extwire.TranscriptionFrame{Type: extwire.TFStart, Mode: extwire.TranscriptionReplay, Speed: speed,
		Language: recordingLanguage(rec), Glossary: s.transcriptionGlossary(ctx, rec), At: extwire.F(float64(pos) / recordingwire.AudioRate),
		Speakers: ask}
	if err := jc.Send(rctx, start); err != nil {
		jc.Close()
		return err
	}
	ready, err := jc.AwaitReady(rctx)
	if err != nil {
		jc.Close()
		return err
	}
	rcancel()
	exact := slices.Contains(ready.Features, extwire.TranscriptionExactTimes)
	// labelling: the job tells speakers apart from here, until a window with sentences carries no label (the job gave
	// them up; it never takes them up again).
	labelling := ask && exact && slices.Contains(ready.Features, extwire.TranscriptionSpeakers)
	if labelling {
		s.hubTr.mu.Lock()
		st.voiced = cmp.Or(ref, "built-in") + " transcription, final pass"
		s.hubTr.mu.Unlock()
	}
	try := rec.Conv.Transcription.FinalTries
	// window is the window from..to of the sentences read since the last one, with their voices while labelling.
	window := func(from, to float64, kept bool, cur []kbwire.RecordingSegment, voices []recordingwire.SpeakerClusterID) finalWindow {
		w := finalWindow{from: from, to: to, kept: kept, exact: exact}
		if kept {
			return w
		}
		w.sentences = cur
		if labelling && len(cur) > 0 && !slices.ContainsFunc(voices, func(v recordingwire.SpeakerClusterID) bool { return v != "" }) {
			labelling = false
		}
		if labelling {
			w.separated, w.voices = true, voices
		}
		return w
	}
	for _, sg := range record { // the transcript of record, before the first audio
		if sg.End <= doneTo || sg.Text == "" {
			continue
		}
		if err := jc.Send(jctx, extwire.TranscriptionFrame{Type: extwire.TFReference, From: extwire.F(sg.Start), To: extwire.F(sg.End),
			Text: extwire.F(sg.Text)}); err != nil {
			jc.Close()
			return err
		}
	}

	var mu sync.Mutex
	acked := pos
	// heard is when the job last sent anything: one that keeps its socket open but stops answering (its upstream
	// stalled) is given up after jobDoneWait without a frame, and the pass is tried again.
	var heard atomic.Int64
	heard.Store(time.Now().UnixNano())
	wake := make(chan struct{}, 1)
	result := make(chan error, 1)
	exited := make(chan struct{})
	defer func() {
		jc.Close()
		<-exited
	}()
	// sendFailed is the try's error once a send to the job failed: the job's own (its fatal error, read before the
	// socket it closed after it), when the reader has it within a second, else the send's. Which one it is decides the
	// retry schedule (finalRetryAfter).
	sendFailed := func(err error) error {
		t := time.NewTimer(time.Second)
		defer t.Stop()
		select {
		case r := <-result:
			return cmp.Or(r, err)
		case <-t.C:
			return err
		}
	}
	go func() {
		defer close(exited)
		var cur []kbwire.RecordingSegment
		var voices []recordingwire.SpeakerClusterID // cur's
		var usage float64
		for {
			f, err := jc.Read(jctx)
			if err != nil {
				result <- err
				return
			}
			heard.Store(time.Now().UnixNano())
			switch f.Type {
			case extwire.TFSentence:
				if f.Start != nil && f.End != nil && f.Text != nil {
					sg := kbwire.RecordingSegment{Start: *f.Start, End: max(*f.End, *f.Start), Text: *f.Text, Source: recordingwire.SourceHub}
					if sg.Text != "" { // Persona's echo kept, marked (writers/echo.go)
						sg.Echo = writers.EchoOf(tl, sg.Start, sg.End, sg.Text)
						cur = append(cur, sg)
						var v recordingwire.SpeakerClusterID
						if f.Speaker != "" {
							v = recordingwire.SpeakerClusterID(fmt.Sprintf("%d-%s", try, f.Speaker))
						}
						voices = append(voices, v)
					}
				}
			case extwire.TFWindow:
				if f.From != nil && f.To != nil {
					w := window(*f.From, *f.To, f.Kept, cur, voices)
					cur, voices = nil, nil
					s.hubTr.mu.Lock()
					st.windows = append(st.windows, w)
					st.doneTo = max(st.doneTo, w.to)
					doneTo := st.doneTo
					s.hubTr.mu.Unlock()
					s.finalProgress(wr, id, doneTo)
				}
			case extwire.TFAck:
				if f.At != nil {
					mu.Lock()
					acked = max(acked, int64(*f.At*recordingwire.AudioRate))
					mu.Unlock()
					select {
					case wake <- struct{}{}:
					default:
					}
				}
			case extwire.TFUsage:
				if add := f.Seconds - usage; add > 0 {
					usage = f.Seconds
					s.hubTr.mu.Lock()
					st.billed = true // a failure from here is not "unreachable"
					s.hubTr.mu.Unlock()
					s.logf("recording %s: transcription usage %.1f s billed (replay job: %.1f s, %d session(s))", id, add, f.Seconds, f.Sessions)
					s.addUsage(wr, id, add)
				}
			case extwire.TFWarning:
				s.logf("recording %s: transcription warning %s", id, f.Code)
			case extwire.TFError:
				if f.Fatal {
					result <- &transcribejob.Error{Code: f.Code}
					return
				}
				s.logf("recording %s: transcription error %s", id, f.Code)
			case extwire.TFDone:
				if len(cur) > 0 { // sentences after the last window: a window of their own
					s.hubTr.mu.Lock()
					from := st.doneTo
					to := from
					for _, sg := range cur {
						to = max(to, sg.End)
					}
					st.windows = append(st.windows, window(from, math.Nextafter(to, math.Inf(1)), false, cur, voices))
					st.doneTo = max(st.doneTo, to)
					s.hubTr.mu.Unlock()
				}
				result <- nil
				return
			}
		}
	}()

	buf := make([]byte, replayFrame)
	ahead := int64(s.tm().replayAhead.Seconds() * recordingwire.AudioRate)
	var holes [][2]int64
	for {
		for {
			mu.Lock()
			ack := acked
			mu.Unlock()
			holes = pruneHoles(holes, ack)
			if unackedSamples(ack, pos, holes) <= ahead {
				break
			}
			left := s.tm().jobDoneWait - time.Since(time.Unix(0, heard.Load()))
			if left <= 0 {
				return errNoDone // the job stopped answering: tried again
			}
			t := time.NewTimer(left)
			select {
			case <-wake:
			case <-t.C:
			case err := <-result:
				t.Stop()
				return cmp.Or(err, errNoDone)
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			}
			t.Stop()
		}
		n, err := wr.AudioRead(id, float64(pos)/recordingwire.AudioRate, buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if n == 0 { // a hole: on to the next audio held
			next := nextHeld(held, pos)
			if next <= pos {
				break
			}
			holes = append(holes, [2]int64{pos, next})
			pos = next
			if err := jc.Send(jctx, extwire.TranscriptionFrame{Type: extwire.TFSeek, At: extwire.F(float64(pos) / recordingwire.AudioRate)}); err != nil {
				return sendFailed(err)
			}
			continue
		}
		if err := jc.SendAudio(jctx, buf[:n]); err != nil {
			return sendFailed(err)
		}
		pos += int64(n / 2)
	}
	if err := jc.Send(jctx, extwire.TranscriptionFrame{Type: extwire.TFEnd}); err != nil {
		return sendFailed(err)
	}
	done := time.NewTimer(s.tm().jobDoneWait)
	defer done.Stop()
	select {
	case err := <-result:
		return err
	case <-done.C:
		return errNoDone
	case <-ctx.Done():
		return ctx.Err()
	}
}

// finalProgress tells the apps how far recording id's final pass is (#13461): the end of the last window it finished,
// once per window. A failure to write it costs only the progress shown.
func (s *Recordings) finalProgress(wr *writers.Writers, id string, doneTo float64) {
	if _, err := wr.TranscriptionUpdate(id, func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
		if t.State == recordingwire.TranscriptionFinishing {
			t.FinalDone = max(t.FinalDone, doneTo)
		}
		return nil
	}); err != nil && !errors.Is(err, kbwire.ErrNotFound) && !errors.Is(err, recordingwire.ErrRecordingDeleted) {
		s.logf("recording %s: final pass progress: %v", id, err)
	}
}

// nextHeld is the first sample of the audio held after sample pos (-1: none). The rule is livealgo.NextHeld.
func nextHeld(held [][2]float64, pos int64) int64 {
	return livealgo.NextHeld(held, pos)
}

// unackedSamples returns how many samples of actual audio lie in [acked, sent), excluding empty holes that
// were skipped over with seek. The rule is livealgo.UnackedSamples.
func unackedSamples(acked, sent int64, holes [][2]int64) int64 {
	return livealgo.UnackedSamples(acked, sent, holes)
}

// pruneHoles drops seeked-over holes that are already completely behind acked. The rule is livealgo.PruneHoles.
func pruneHoles(holes [][2]int64, acked int64) [][2]int64 {
	return livealgo.PruneHoles(holes, acked)
}
