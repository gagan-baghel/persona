package recording

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// When the hub has no sentences, the phone's text fills the live log (docs/assistant/meeting-minutes.md "Audio from
// the phone"): the room, the topics, other devices and heard asks read the live log, and the phone keeps transcribing
// on the device in hub mode. The fallback starts when the audio socket has been down for fallbackAfter (counting from
// the first hub-mode upload while it never sent start), when the live job ended with a fatal error, when a problem
// other than no_interim has stood for fallbackAfter, or at once when a capture feed's source says the meeting's live
// audio was refused (recordingwire.SpeakRealtimeRefused: a meeting bot's captions then fill it, #28501). Then each hub-mode upload's segments join the live log (source
// device): those that end after the hub's last sentence and that the hub's sentences, taken together, cover no more
// than half of, while the role at their end is not off and they are not Persona's echo (marked by the phone, or by the
// echo rule against the timeline, writers.EchoOf). It ends once the hub's sentences come again (hubRun.acceptLocked).

// hubUploaded is told of a stored hub-mode upload of recording id with its segments: the run learns the meeting's role,
// its timeline and the phone's text; a socket that never started counts as down from the first one; in the fallback
// the segments join the live log. A complete upload has the final passes looked at.
func (s *Recordings) hubUploaded(store transcriptionStore, id string, segs []kbwire.RecordingSegment, complete bool) {
	defer func() {
		if complete {
			s.kickFinal()
		}
	}()
	r := s.hubRunFor(store, id)
	if r == nil {
		return
	}
	m, rec, err := store.writers.MeetingRead(id)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	r.role = rec.AttendanceRole()
	r.bot = r.bot || isBotRecording(rec)
	if t := m.Transcription; t != nil && t.Timeline != nil {
		r.timeline.Merge(*t.Timeline)
		// The upload's timeline repairs a speaking off a socket lost; while the socket that saw the span open is up,
		// its own speaking off will come, and nothing the upload says closes the span before it.
		if !r.openSeenLocked() {
			r.reconcileOpenLocked()
		}
	}
	r.device = slices.Clone(segs)
	var speechEnd float64
	var speechCount, speechChars int
	for _, sg := range segs {
		r.deviceTo = max(r.deviceTo, sg.End)
		if !sg.Echo && strings.TrimSpace(sg.Text) != "" {
			speechEnd = max(speechEnd, sg.End)
			speechCount++
			speechChars += len(sg.Text)
		}
	}
	if speechEnd > r.deviceSpeechTo || speechCount > r.deviceSpeechCount || speechChars > r.deviceSpeechChars {
		r.deviceSpeechTo = max(r.deviceSpeechTo, speechEnd)
		r.deviceSpeechCount = max(r.deviceSpeechCount, speechCount)
		r.deviceSpeechChars = max(r.deviceSpeechChars, speechChars)
		r.speechAt = time.Now()
		r.speechSeq++
	}
	if !r.started && r.downSince.IsZero() {
		r.downSince = time.Now() // never connected: down from the first hub-mode upload
	}
	if r.fallback {
		r.fillLocked()
	}
	r.notifyLocked()
}

// fallbackCheckLocked starts the fallback when it is due: also at once while the feed's source says the meeting's live
// audio was refused (#28501), since no audio will come to wait for.
func (r *hubRun) fallbackCheckLocked(now time.Time) {
	if r.fallback || r.stopped || r.ended {
		return
	}
	down := !r.phoneReady && !r.downSince.IsZero() && now.Sub(r.downSince) >= r.s.tm().fallbackAfter
	standing := r.upstream != "" && now.Sub(r.upstreamAt) >= r.s.tm().fallbackAfter
	refused := r.phone != nil && r.speakWhy == recordingwire.SpeakRealtimeRefused
	if !down && !r.fatal && !standing && !refused {
		return
	}
	r.setFallbackLocked(true)
	r.fillLocked()
}

// setFallbackLocked turns the fallback on or off, in meeting.json too (transcription.fallback).
func (r *hubRun) setFallbackLocked(on bool) {
	r.fallback = on
	if _, err := r.e.TranscriptionUpdate(r.id, func(t *recordingwire.MeetingTranscription, _ recordingwire.Recording) error {
		t.Fallback = on
		return nil
	}); err != nil && !errors.Is(err, kbwire.ErrNotFound) && !errors.Is(err, recordingwire.ErrRecordingDeleted) {
		r.s.logf("recording %s: transcription fallback: %v", r.id, err)
	}
	r.notifyLocked()
}

// fillLocked appends the phone's segments the fallback takes to the live log (source device).
func (r *hubRun) fillLocked() {
	hub := make([][2]float64, 0, len(r.hub))
	for _, sg := range r.hub {
		hub = append(hub, [2]float64{sg.Start, sg.End})
	}
	after := max(r.lastHubEnd, r.filledTo)
	var add []recordingwire.LiveSegment
	for _, sg := range r.device {
		switch {
		case sg.End <= after || sg.Text == "":
		case recordingwire.CoveredShare(sg.Start, sg.End, hub) > 0.5:
		case r.timeline.RoleAt(sg.End, r.role) == recordingwire.AttendanceOff:
		case sg.Echo || writers.EchoOf(r.timeline, sg.Start, sg.End, sg.Text): // Persona's echo
		default:
			add = append(add, recordingwire.LiveSegment{Start: sg.Start, End: sg.End, Text: sg.Text, Source: recordingwire.SourceDevice})
		}
	}
	if len(add) == 0 {
		return
	}
	slices.SortStableFunc(add, func(a, b recordingwire.LiveSegment) int {
		switch {
		case a.Start < b.Start:
			return -1
		case a.Start > b.Start:
			return 1
		}
		return 0
	})
	if _, err := r.e.LiveAppendHub(r.id, add); err != nil {
		if !errors.Is(err, recordingwire.ErrLiveFull) {
			r.s.logf("recording %s: live lines from the phone: %v", r.id, err)
		}
		return
	}
	for _, sg := range add {
		r.filled = append(r.filled, [2]float64{sg.Start, sg.End})
		r.filledTo = max(r.filledTo, sg.End)
	}
	r.notifyLocked()
}

// inFallback: the live log is filled from the phone now.
func (r *hubRun) inFallback() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fallback
}

// awaitDevice waits until an upload's segments reach recording second at (a heard ask in the fallback), or ctx ends.
func (r *hubRun) awaitDevice(ctx context.Context, at float64) {
	for {
		r.mu.Lock()
		if r.deviceTo >= at || r.stopped {
			r.mu.Unlock()
			return
		}
		wake := r.wake
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}
