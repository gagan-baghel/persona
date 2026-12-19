package meetingbot

import (
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestCaptionClockEpochAndRelativeTimestamps(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := newCaptionClock(joined)

	// Epoch ms (> 1e12) anchored on join time before first audio frame arrives.
	s, e := clk.CaptionSpan(joined.Add(5*time.Second).UnixMilli(), joined.Add(8500*time.Millisecond).UnixMilli(), joined.Add(9*time.Second))
	if s != 5.0 || e != 8.5 {
		t.Fatalf("epoch span = [%v, %v], want [5, 8.5]", s, e)
	}

	// Relative ms (<= 1e12).
	s, e = clk.CaptionSpan(1500, 4250, joined.Add(5*time.Second))
	if s != 1.5 || e != 4.25 {
		t.Fatalf("relative span = [%v, %v], want [1.5, 4.25]", s, e)
	}

	// Missing end_time_ms falls back to start.
	s, e = clk.CaptionSpan(2000, 0, joined.Add(3*time.Second))
	if s != 2.0 || e != 2.0 {
		t.Fatalf("missing end span = [%v, %v], want [2, 2]", s, e)
	}

	// Anchor on the first audio frame arriving 10 seconds after join; earlier captions clamp to 0.
	firstAudio := joined.Add(10 * time.Second)
	if !clk.SetAudioAnchor(firstAudio) {
		t.Fatal("first SetAudioAnchor should return true")
	}
	if clk.SetAudioAnchor(joined.Add(30 * time.Second)) {
		t.Fatal("second SetAudioAnchor should be ignored")
	}

	// Epoch timestamp 4 seconds before first audio frame clamps to 0.
	s, e = clk.CaptionSpan(joined.Add(6*time.Second).UnixMilli(), joined.Add(12*time.Second).UnixMilli(), joined.Add(13*time.Second))
	if s != 0 || e != 2.0 {
		t.Fatalf("pre-anchor epoch span = [%v, %v], want [0, 2]", s, e)
	}

	// Relative timestamp 3 seconds after join (7s before first audio) clamps to 0.
	s, e = clk.CaptionSpan(3000, 14000, joined.Add(15*time.Second))
	if s != 0 || e != 4.0 {
		t.Fatalf("pre-anchor relative span = [%v, %v], want [0, 4]", s, e)
	}

	// Missing both timestamps falls back to arrival time relative to anchor.
	s, e = clk.CaptionSpan(0, 0, firstAudio.Add(7500*time.Millisecond))
	if s != 7.5 || e != 7.5 {
		t.Fatalf("fallback arrival span = [%v, %v], want [7.5, 7.5]", s, e)
	}
}

func TestCaptionClockMedianOffsetCalibration(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := newCaptionClock(joined)
	clk.SetAudioAnchor(joined)

	// Captions are systematically 2.5 seconds earlier than Persona's hub lines.
	captions := []captionEntry{
		{sentenceID: "s1", text: "Let us review the deployment timeline today.", startTimeMs: joined.Add(10 * time.Second).UnixMilli(), endTimeMs: joined.Add(13 * time.Second).UnixMilli()},
		{sentenceID: "s2", text: "Alice will verify the staging rollout tomorrow.", startTimeMs: joined.Add(25 * time.Second).UnixMilli(), endTimeMs: joined.Add(29 * time.Second).UnixMilli()},
		{sentenceID: "s3", text: "We should keep the default feature flag off.", startTimeMs: joined.Add(40 * time.Second).UnixMilli(), endTimeMs: joined.Add(44 * time.Second).UnixMilli()},
		{sentenceID: "s4", text: "Unmatched side remark.", startTimeMs: joined.Add(55 * time.Second).UnixMilli(), endTimeMs: joined.Add(57 * time.Second).UnixMilli()},
	}
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 1, Start: 12.4, End: 15.4, Text: "Let us review the deployment timeline today"})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 2, Start: 27.5, End: 31.5, Text: "Alice will verify the staging rollout tomorrow."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 3, Start: 42.6, End: 46.6, Text: "We should keep the default feature flag off!"})

	// Before calibrateFirstAfter (5m), MaybeCalibrate does not run yet.
	if clk.MaybeCalibrate(joined.Add(2*time.Minute), captions) {
		t.Fatal("MaybeCalibrate ran before calibrateFirstAfter")
	}
	// At 5 minutes, median of [2.4, 2.5, 2.6] = 2.5s applies.
	if !clk.MaybeCalibrate(joined.Add(5*time.Minute), captions) {
		t.Fatal("expected MaybeCalibrate to apply offset at 5 minutes")
	}
	if math.Abs(clk.offsetSec-2.5) > 0.01 {
		t.Fatalf("offsetSec = %v, want ~2.5", clk.offsetSec)
	}
	s, e := clk.CaptionSpan(captions[0].startTimeMs, captions[0].endTimeMs, joined.Add(15*time.Second))
	if s != 12.5 || e != 15.5 {
		t.Fatalf("calibrated span = [%v, %v], want [12.5, 15.5]", s, e)
	}
}

func TestCaptionClockArrivalTimeFinalCalibration(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	firstAudio := joined.Add(16 * time.Second)
	clk := newCaptionClock(joined)
	clk.SetAudioAnchor(firstAudio)

	// Captions arrive without start/end timestamps ~35 s after Persona's hub lines in a short (< 5 min) meeting.
	captions := []captionEntry{
		{sentenceID: "s1", text: "Let us review the deployment timeline today.", seenAt: firstAudio.Add(40 * time.Second)},
		{sentenceID: "s2", text: "Alice will verify the staging rollout tomorrow.", seenAt: firstAudio.Add(55 * time.Second)},
		{sentenceID: "s3", text: "We should keep the default feature flag off.", seenAt: firstAudio.Add(70 * time.Second)},
	}
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 1, Start: 5.0, End: 8.0, Text: "Let us review the deployment timeline today"})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 2, Start: 20.0, End: 24.0, Text: "Alice will verify the staging rollout tomorrow."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 3, Start: 35.0, End: 39.0, Text: "We should keep the default feature flag off!"})

	// MaybeCalibrate waits for calibrateFirstAfter (5m).
	if clk.MaybeCalibrate(joined.Add(3*time.Minute), captions) {
		t.Fatal("MaybeCalibrate should not run before calibrateFirstAfter")
	}
	// CalibrateFinal aligns arrival-time captions at wrap-up even in a 3-minute meeting.
	if !clk.CalibrateFinal(joined.Add(3*time.Minute), captions) {
		t.Fatal("expected CalibrateFinal to apply offset at wrap-up")
	}
	if clk.offsetSec != 0 {
		t.Fatalf("offsetSec = %v, want 0 (arrival-time lag must stay separate)", clk.offsetSec)
	}
	if math.Abs(clk.arrivalOffsetSec-(-35.0)) > 0.01 {
		t.Fatalf("arrivalOffsetSec = %v, want ~-35.0", clk.arrivalOffsetSec)
	}
	s, e := clk.CaptionSpan(0, 0, captions[0].seenAt)
	if math.Abs(s-5.0) > 0.01 || math.Abs(e-5.0) > 0.01 {
		t.Fatalf("calibrated arrival span = [%v, %v], want [5, 5]", s, e)
	}
}

func TestArrivalOffsetDoesNotShiftEpochTimestampedEvents(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	firstAudio := joined.Add(16 * time.Second)
	clk := newCaptionClock(joined)
	clk.SetAudioAnchor(firstAudio)

	captions := []captionEntry{
		{sentenceID: "s1", text: "Let us review the deployment timeline today.", seenAt: firstAudio.Add(40 * time.Second)},
		{sentenceID: "s2", text: "Alice will verify the staging rollout tomorrow.", seenAt: firstAudio.Add(55 * time.Second)},
		{sentenceID: "s3", text: "We should keep the default feature flag off.", seenAt: firstAudio.Add(70 * time.Second)},
	}
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 1, Start: 5.0, End: 8.0, Text: "Let us review the deployment timeline today"})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 2, Start: 20.0, End: 24.0, Text: "Alice will verify the staging rollout tomorrow."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 3, Start: 35.0, End: 39.0, Text: "We should keep the default feature flag off!"})

	shareEpochMs := firstAudio.Add(100 * time.Second).UnixMilli()
	before, _ := eventTimestamp(shareEpochMs, firstAudio.Add(101*time.Second), clk, joined)
	if !clk.CalibrateFinal(joined.Add(3*time.Minute), captions) {
		t.Fatal("expected CalibrateFinal to calibrate arrival-time offset")
	}
	after, _ := eventTimestamp(shareEpochMs, firstAudio.Add(101*time.Second), clk, joined)
	if after != before || after != 100.0 {
		t.Fatalf("epoch-ms share event moved from %v to %v (want 100.0)", before, after)
	}
}

func TestCalibrateFinalAlwaysRecalibratesAfterPeriodicPass(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := newCaptionClock(joined)
	clk.SetAudioAnchor(joined)

	// Periodic pass at 5m learns -20 s from initial captions.
	captions := []captionEntry{
		{sentenceID: "s1", text: "First agenda topic for the team.", seenAt: joined.Add(25 * time.Second)},
		{sentenceID: "s2", text: "Second agenda topic about testing.", seenAt: joined.Add(40 * time.Second)},
		{sentenceID: "s3", text: "Third agenda topic about release.", seenAt: joined.Add(55 * time.Second)},
	}
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 1, Start: 5, End: 8, Text: "First agenda topic for the team."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 2, Start: 20, End: 24, Text: "Second agenda topic about testing."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 3, Start: 35, End: 39, Text: "Third agenda topic about release."})
	if !clk.MaybeCalibrate(joined.Add(5*time.Minute), captions) {
		t.Fatal("expected periodic calibration at 5m")
	}
	if math.Abs(clk.arrivalOffsetSec-(-20.0)) > 0.01 {
		t.Fatalf("periodic arrivalOffsetSec = %v, want -20", clk.arrivalOffsetSec)
	}

	// Additional captions arrive with 40 s lag only 2 minutes later (within calibrateEvery = 10m).
	captions = append(captions,
		captionEntry{sentenceID: "s4", text: "Fourth item covers monitoring alerts.", seenAt: joined.Add(140 * time.Second)},
		captionEntry{sentenceID: "s5", text: "Fifth item covers rollback drills.", seenAt: joined.Add(160 * time.Second)},
		captionEntry{sentenceID: "s6", text: "Sixth item covers support handoff.", seenAt: joined.Add(180 * time.Second)},
		captionEntry{sentenceID: "s7", text: "Seventh item covers next sprint goals.", seenAt: joined.Add(200 * time.Second)},
	)
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 4, Start: 100, End: 104, Text: "Fourth item covers monitoring alerts."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 5, Start: 120, End: 124, Text: "Fifth item covers rollback drills."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 6, Start: 140, End: 144, Text: "Sixth item covers support handoff."})
	clk.ObserveHubLine(recordingwire.CaptureLine{N: 7, Start: 160, End: 164, Text: "Seventh item covers next sprint goals."})

	if !clk.CalibrateFinal(joined.Add(7*time.Minute), captions) {
		t.Fatal("expected CalibrateFinal to recalibrate even within calibrateEvery")
	}
	if math.Abs(clk.arrivalOffsetSec-(-40.0)) > 0.01 {
		t.Fatalf("final arrivalOffsetSec = %v, want -40", clk.arrivalOffsetSec)
	}
}

func TestCalibratedArrivalCaptionWithBelowMedianLagStillDeduplicates(t *testing.T) {
	joined := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := newCaptionClock(joined)
	clk.SetAudioAnchor(joined)
	hubLines := []recordingwire.CaptureLine{
		{N: 1, Start: 5, End: 8, Text: "Let us review the deployment timeline today."},
		{N: 2, Start: 20, End: 24, Text: "Alice will verify the staging rollout tomorrow."},
		{N: 3, Start: 35, End: 39, Text: "We should keep the default feature flag off."},
		{N: 4, Start: 50, End: 54, Text: "Bob owns the customer announcement draft."},
	}
	for _, l := range hubLines {
		clk.ObserveHubLine(l)
	}
	// Arrival lags 40, 35, 35 and 10 s: median arrival offset is -35 s, so the 4th caption
	// lands at 25 s (25 s before its hub line at 50 s) in a hub gap.
	captions := []captionEntry{
		{sentenceID: "s1", text: hubLines[0].Text, seenAt: joined.Add(45 * time.Second)},
		{sentenceID: "s2", text: hubLines[1].Text, seenAt: joined.Add(55 * time.Second)},
		{sentenceID: "s3", text: hubLines[2].Text, seenAt: joined.Add(70 * time.Second)},
		{sentenceID: "s4", text: hubLines[3].Text, seenAt: joined.Add(60 * time.Second)},
	}
	clk.CalibrateFinal(joined.Add(3*time.Minute), captions)
	var device, hub []kbwire.RecordingSegment
	for _, c := range captions {
		s, e := clk.CaptionSpan(0, 0, c.seenAt)
		device = append(device, kbwire.RecordingSegment{Start: s, End: e, Text: c.text})
	}
	for _, l := range hubLines {
		hub = append(hub, kbwire.RecordingSegment{Start: l.Start, End: l.End, Text: l.Text})
	}
	got := recordingwire.TranscriptOfRecord(true, device, hub)
	for _, sg := range got {
		if sg.Source == recordingwire.SourceDevice {
			t.Errorf("lagged duplicate stayed after calibration: [%v] %q (arrival offset %v)", sg.Start, sg.Text, clk.arrivalOffsetSec)
		}
	}
}
