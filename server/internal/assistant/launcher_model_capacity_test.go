//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAGY503CapacityQueuedStatusProjectionAndReadiness(t *testing.T) {
	const errText = "API error (attempt 1): transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high"
	ft := newUpstreamFleetTest(t)
	now := time.Now().UTC()
	row := proto.Session{
		SessionID:     "agy-cap-1",
		Title:         "agy-worker",
		Cwd:           "/work/app",
		Agent:         "agy",
		Launcher:      "agy",
		Model:         "gemini-4-neon-high",
		Status:        proto.StatusDone,
		UpdatedAt:     now,
		Rev:           1,
		TurnError:     errText,
		TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorCode: proto.TurnErrorCapacityUnavailable,
	}
	ft.sessions("mac", row)

	// Listed row preserves transient + capacity_unavailable and records per-model cooldown immediately.
	sess := listed(t, ft.s, "mac", "agy-cap-1")
	if sess.TurnErrorKind != proto.TurnErrorTransient || sess.TurnErrorCode != proto.TurnErrorCapacityUnavailable {
		t.Fatalf("listed capacity row: kind=%q code=%q", sess.TurnErrorKind, sess.TurnErrorCode)
	}
	if _, cooling := ft.s.models().ModelCapacityCooldown(context.Background(), "mac", "agy", "", "gemini-4-neon-high", now.Add(time.Second)); !cooling {
		t.Fatal("fleet ingestion did not record short per-model capacity cooldown")
	}

	// Triage + actOn schedules bounded backoff and projects a clean localized "Queued for model capacity" line with ETA.
	s, f := workService(t)
	f.setSessions("box", row)
	triage(t, s, "agy-cap-1")
	e := entryOf(t, s, "agy-cap-1")
	if e.WakeAt == nil || e.Work.On != proto.WaitTransient || e.Work.Phase != proto.WorkBlocked {
		t.Fatalf("expected WaitTransient with WakeAt, got %+v", e)
	}
	if !strings.Contains(e.Work.Line, "Queued for model capacity") && !strings.Contains(e.Work.Line, "容量排队等待中") {
		t.Fatalf("expected capacity-queued line, got %q", e.Work.Line)
	}
	if strings.Contains(e.Work.Line, "HTTP 503") {
		t.Fatalf("user-facing work line leaked raw 503 error: %q", e.Work.Line)
	}
	// Default capacity backoff uses AgyCapacityCooldownInitial (30s -> equal jitter [15s, 30s]).
	if wait := e.WakeAt.Sub(now); wait < 10*time.Second || wait > 35*time.Second {
		t.Fatalf("unexpected initial capacity retry backoff %s", wait)
	}

	// Readiness stays non-blocking and localized in en, zh-Hans, ja.
	if readiness.Blocks(readiness.ReadinessStep{State: readiness.StepProblem, Code: proto.TurnErrorCapacityUnavailable}) {
		t.Fatal("capacity_unavailable must not block readiness or lock composer")
	}
	rs := withKnowledge(&Service{})
	titles := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		st := rs.readiness().StepFor(lang, readiness.StepModel, readiness.StepProblem, proto.TurnErrorCapacityUnavailable, "mac", "agy", "test_assistant")
		if st.Title == "" || strings.Contains(st.Title, "capacity_unavailable") || st.Detail == "" || st.Action == nil || st.Action.ID != "test_assistant" {
			t.Fatalf("%s readiness step invalid: %+v", lang, st)
		}
		titles[st.Title] = true
	}
	if len(titles) != 3 {
		t.Fatalf("expected 3 distinct localized readiness titles, got %v", titles)
	}
}
