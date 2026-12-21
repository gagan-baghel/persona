//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// debatesLiveTracker wraps a kb.Model to track merging calls and whether any call hit aiwire.ErrTruncated.
type debatesLiveTracker struct {
	kb.Model
	mu        sync.Mutex
	merges    int
	truncated int
}

func (m *debatesLiveTracker) JSONMax(ctx context.Context, system, user string, maxTokens int, out any) error {
	err := m.Model.JSONMax(ctx, system, user, maxTokens, out)
	m.mu.Lock()
	defer m.mu.Unlock()
	if errors.Is(err, aiwire.ErrTruncated) {
		m.truncated++
	}
	if _, ok := out.(*writers.MinutesAnswerForTest); ok && err == nil {
		if strings.Contains(system, "已经分段整理过") { // i18n-ignore: the merging prompt's words
			m.merges++
		}
	}
	return err
}

func (m *debatesLiveTracker) stats() (merges, truncated int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.merges, m.truncated
}

func requiredPasses(runs, num, den int) int {
	return (num*runs + den - 1) / den
}

// TestMinutesDebatesLive runs the five synthetic disagreement cases against a real model (PERSONA_LIVE_AI),
// PERSONA_LIVE_RUNS times each (default 5), prints one row per case and run plus a summary table with the model name,
// and fails if any case misses its pass threshold, if ordinary exceeds one debate on any run, or if any call truncates.
func TestMinutesDebatesLive(t *testing.T) {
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
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)

	var rows, summary []string
	for _, sc := range writerstest.DebateScenarios {
		passed, truncTotal, maxDebates := 0, 0, 0
		for run := 1; run <= runs; run++ {
			tracker := &debatesLiveTracker{Model: baseModel}
			e := goldenEngine(t, tracker)
			if sc.PartRunes > 0 {
				writers.SetMinutesLimitsForTest(e.Writers, sc.PartRunes, sc.PartRunes)
			}
			e.Logf = func(f string, a ...any) { t.Logf("[%s #%d] "+f, append([]any{sc.Name, run}, a...)...) }
			u := meetingUpload(1, start, sc.Lines...)
			u.Language = "en-US"
			u.Calendar = &recordingwire.RecordingCalendar{Title: sc.Title, Attendees: sc.Attendees}
			putRecording(t, e, recID, u, start.Add(time.Hour))
			wrote := e.WriteMinutes(ctx, 1)
			merges, trunc := tracker.stats()
			truncTotal += trunc

			var miss string
			var m *recordingwire.Minutes
			if trunc > 0 {
				miss = fmt.Sprintf("truncated (%d calls)", trunc)
			} else if wrote != 1 {
				miss = fmt.Sprintf("wrote %d minutes", wrote)
			} else {
				var err error
				m, err = e.Store.ReadMinutes(recID)
				if err != nil {
					miss = fmt.Sprintf("read minutes: %v", err)
				} else {
					if len(m.Debates) > maxDebates {
						maxDebates = len(m.Debates)
					}
					miss = sc.Check(m, merges)
				}
			}
			mark := "ok  "
			if miss == "" {
				passed++
			} else {
				mark = "MISS"
			}
			nDebates := 0
			detail := ""
			if m != nil {
				nDebates = len(m.Debates)
				if nDebates > 0 {
					var parts []string
					for _, d := range m.Debates {
						var ats []string
						for _, p := range d.Positions {
							ats = append(ats, fmt.Sprintf("%.0f", p.At))
						}
						outStr := ""
						if d.Outcome != nil {
							if d.Outcome.Decision != nil {
								outStr = fmt.Sprintf(" -> %.0f(d%d)", d.Outcome.At, *d.Outcome.Decision)
							} else {
								outStr = fmt.Sprintf(" -> %.0f(unlinked)", d.Outcome.At)
							}
						}
						parts = append(parts, fmt.Sprintf("%s[%s]%s", d.Status, strings.Join(ats, ","), outStr))
					}
					detail = strings.Join(parts, "; ")
				}
			}
			rows = append(rows, fmt.Sprintf("%s %-8s run=%d/%d debates=%d merges=%d trunc=%d  %-28s %s",
				mark, sc.Name, run, runs, nDebates, merges, trunc, detail, miss))
		}
		need := requiredPasses(runs, sc.PassNum, sc.PassDen)
		okCase := passed >= need && truncTotal == 0 && (sc.MaxDebatesAny == 0 || maxDebates <= sc.MaxDebatesAny)
		status := "PASS"
		if !okCase {
			status = "FAIL"
			t.Errorf("%s: passed %d/%d (need %d/%d), truncated=%d, maxDebates=%d",
				sc.Name, passed, runs, need, runs, truncTotal, maxDebates)
		}
		summary = append(summary, fmt.Sprintf("%-4s %-8s %d/%d (threshold %d/%d)  truncated=%d  max_debates=%d",
			status, sc.Name, passed, runs, need, runs, truncTotal, maxDebates))
	}
	t.Logf("model %s\n%s\n\nSummary:\n%s", cfg.Model, strings.Join(rows, "\n"), strings.Join(summary, "\n"))
}
