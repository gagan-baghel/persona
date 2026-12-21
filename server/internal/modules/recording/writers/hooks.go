package writers

import "time"

// The host integration tests use these hooks for observations and limits that
// the recording provider does not offer. Keep them off the provider and Core.

// SetMinutesLimitsForTest forces the split and merge path on short transcripts.
func SetMinutesLimitsForTest(w *Writers, call, part int) {
	w.minutesCall, w.minutesPart = call, part
}

// MinutesAnswerForTest identifies the model response before the writer validates its citations.
type MinutesAnswerForTest = minutesAnswer

// RenderMinutesForTest renders a supplied speaker timeline without running a model.
func RenderMinutesForTest(w *Writers, m *Minutes, start time.Time, zone *time.Location, speakers *MeetingSpeakers) string {
	if speakers == nil {
		return renderMinutes(m, start, zone)
	}
	return w.engine().renderMinutes(m, start, zone, speakers)
}

// DayMeetingRefsForTest returns the sources selected for the recap prompt, including their stored IDs.
func DayMeetingRefsForTest(w *Writers, r *Recording, now time.Time) []MeetingRef {
	var refs []MeetingRef
	for _, m := range w.engine().dayMeetings(r, w.core.Zone(), now) {
		refs = append(refs, m.Ref)
	}
	return refs
}

// LiveAppendForTest prepares the writer once to measure the per-call cost of the port.
func LiveAppendForTest(w *Writers) func(string, int, []LiveSegment) (Live, Recording, error) {
	return w.engine().LiveAppend
}

// ShortAudioChunksForTest limits each chunk to 0.1 seconds for the rollover test.
// Restore the process-wide limit before the next test.
func ShortAudioChunksForTest() func() {
	old := audioChunkMost
	audioChunkMost = AudioRate / 10
	return func() { audioChunkMost = old }
}

// OpenChunkForTest reports which file the socket still holds, even after unlink.
func OpenChunkForTest(w *Writers, id string) string {
	rec := w.store().audioRec(id)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.f == nil {
		return ""
	}
	return rec.f.Name()
}
