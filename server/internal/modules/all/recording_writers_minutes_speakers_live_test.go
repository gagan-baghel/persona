//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestMinutesSpeakersLive runs the two synthetic numbered-transcript cases against a real model (PERSONA_LIVE_AI),
// PERSONA_LIVE_RUNS times each (default 5). Skips without PERSONA_LIVE_AI; never runs in CI.
func TestMinutesSpeakersLive(t *testing.T) {
	raw := os.Getenv("PERSONA_LIVE_AI")
	if raw == "" {
		t.Skip("PERSONA_LIVE_AI not set")
	}
	var cfg aiwire.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	runs := 5
	if s := strings.TrimSpace(os.Getenv("PERSONA_LIVE_RUNS")); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			t.Fatalf("PERSONA_LIVE_RUNS=%q: %v", s, err)
		}
		runs = n
	}
	baseModel := kb.NewModel(cfg)
	ctx := context.Background()
	start := time.Date(2026, 11, 20, 14, 0, 0, 0, goldenZone)
	now := start.Add(time.Hour)

	var rows, summary []string
	for _, sc := range writerstest.SpeakerLiveScenarios {
		passed, truncTotal := 0, 0
		for run := 1; run <= runs; run++ {
			tracker := &debatesLiveTracker{Model: baseModel}
			e, _ := hubEngine(t, tracker)
			e.Logf = func(f string, a ...any) { t.Logf("[%s #%d] "+f, append([]any{sc.Name, run}, a...)...) }
			setupHubFinalMeeting(t, e, recID, start, now, "en-US", sc.Segments,
				&recordingwire.RecordingCalendar{Title: sc.Title, Attendees: sc.Attendees})
			if _, err := e.ImportSpeakerTurns(recID, recordingwire.SpeakerTurnsImportRequest{
				Run:     "live-run-1",
				Engine:  "live-fixture 1.0",
				Source:  recordingwire.SpeakerSourceHub,
				Covered: []recordingwire.SpeakerSpan{{0, 145}},
				Turns:   sc.Turns,
			}, now); err != nil {
				t.Fatalf("import turns: %v", err)
			}
			wrote := e.WriteMinutes(ctx, 1)
			_, trunc := tracker.stats()
			truncTotal += trunc

			var miss string
			if trunc > 0 {
				miss = fmt.Sprintf("truncated (%d calls)", trunc)
			} else if wrote != 1 {
				miss = fmt.Sprintf("wrote %d minutes", wrote)
			} else if m, err := e.Store.ReadMinutes(recID); err != nil {
				miss = fmt.Sprintf("read minutes: %v", err)
			} else {
				miss = sc.Check(m)
			}
			mark := "ok  "
			if miss == "" {
				passed++
			} else {
				mark = "MISS"
			}
			rows = append(rows, fmt.Sprintf("%s %-26s run=%d/%d trunc=%d %s", mark, sc.Name, run, runs, trunc, miss))
		}
		need := requiredPasses(runs, sc.PassNum, sc.PassDen)
		status := "PASS"
		if passed < need || truncTotal > 0 {
			status = "FAIL"
			t.Errorf("%s: passed %d/%d (need %d/%d), truncated=%d", sc.Name, passed, runs, need, runs, truncTotal)
		}
		summary = append(summary, fmt.Sprintf("%-4s %-26s %d/%d (threshold %d/%d) trunc=%d",
			status, sc.Name, passed, runs, need, runs, truncTotal))
	}
	t.Logf("model %s\n%s\n\nSummary:\n%s", cfg.Model, strings.Join(rows, "\n"), strings.Join(summary, "\n"))
}
