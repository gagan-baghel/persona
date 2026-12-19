package transcript

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestStreamCutoffBuildsConsecutiveUpstreamStreak(t *testing.T) {
	var m Meta
	for i, uuid := range []string{"e1", "e2"} {
		m.ClaudeTurnStarted(true) // a new wake clears the latest error and per-turn work, not the streak
		text := "API Error: Connection closed before the response finished"
		if i == 1 {
			text = "API Error: cut off mid-stream"
		}
		ParseLine(i+1, []byte(apiErrorLine(t, uuid, text, nil)), &m)
	}
	if m.UpstreamErrorStreak != 2 {
		t.Fatalf("UpstreamErrorStreak = %d, want 2", m.UpstreamErrorStreak)
	}
	if m.TurnErrorCode != proto.TurnErrorUpstreamUnavailable {
		t.Fatalf("TurnErrorCode = %q, want %q", m.TurnErrorCode, proto.TurnErrorUpstreamUnavailable)
	}
}

func TestThinkingOnlyLineDoesNotClearStreak(t *testing.T) {
	var m Meta
	m.ClaudeTurnStarted(true)
	ParseLine(1, []byte(apiErrorLine(t, "e1", "API Error: Connection closed", nil)), &m)
	m.ClaudeTurnStarted(true)
	ParseLine(2, []byte(thinkingLine), &m) // a cancelled stream may leave only thinking deltas
	ParseLine(3, []byte(apiErrorLine(t, "e2", "API Error: 502 upstream request failed", nil)), &m)
	if m.UpstreamErrorStreak != 2 || m.TurnErrorCode != proto.TurnErrorUpstreamUnavailable {
		t.Fatalf("thinking-only output reset the no-progress streak: streak=%d code=%q", m.UpstreamErrorStreak, m.TurnErrorCode)
	}
	if m.ContextStats.WorkTurns != 0 {
		t.Fatalf("thinking counted as model work: %+v", m.ContextStats)
	}
	if m.TurnErrorAfterWork {
		t.Fatal("thinking-only failure must not look like completed work to the hub streak")
	}
}

func TestAutomaticContinuationPreservesUpstreamStreak(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"source metadata", prompts.MessageSourceText("继续", &proto.MessageSource{Kind: proto.SourceAutoContinue})},
		{"legacy Chinese wording", "继续"},
		{"legacy English wording", "continue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m Meta
			parseStreakUser(t, &m, "u1", "start the task")
			ParseLine(2, []byte(apiErrorLine(t, "e1", "API Error: 503 Service Unavailable", nil)), &m)
			parseStreakUser(t, &m, "u2", tc.text)
			ParseLine(4, []byte(apiErrorLine(t, "e2", "API Error: Connection closed before the response finished", nil)), &m)
			if m.UpstreamErrorStreak != 2 || m.TurnErrorCode != proto.TurnErrorUpstreamUnavailable {
				t.Fatalf("automatic continuation reset the chain: streak=%d code=%q", m.UpstreamErrorStreak, m.TurnErrorCode)
			}
		})
	}
}

func TestUserMessageStartsAFreshUpstreamStreak(t *testing.T) {
	var m Meta
	for i, uuid := range []string{"e1", "e2"} {
		m.ClaudeTurnStarted(true)
		text := "API Error: Connection closed"
		if i == 1 {
			text = "API Error: 502 upstream request failed"
		}
		ParseLine(i+1, []byte(apiErrorLine(t, uuid, text, nil)), &m)
	}
	if m.UpstreamErrorStreak != 2 {
		t.Fatalf("setup streak = %d, want 2", m.UpstreamErrorStreak)
	}
	parseStreakUser(t, &m, "u3", "please investigate this new failure")
	if m.UpstreamErrorStreak != 0 || m.TurnErrorCode != "" {
		t.Fatalf("human turn inherited old streak: streak=%d code=%q", m.UpstreamErrorStreak, m.TurnErrorCode)
	}
	ParseLine(10, []byte(apiErrorLine(t, "e3", "API Error: 502 upstream request failed", nil)), &m)
	if m.UpstreamErrorStreak != 1 || m.TurnErrorCode == proto.TurnErrorUpstreamUnavailable {
		t.Fatalf("first failure of the new chain already looks repeated: streak=%d code=%q", m.UpstreamErrorStreak, m.TurnErrorCode)
	}
}

func parseStreakUser(t *testing.T, m *Meta, uuid, text string) {
	t.Helper()
	line := claudeLine(t, map[string]any{
		"type": "user", "uuid": uuid,
		"message": map[string]any{"role": "user", "content": text},
	})
	ParseLine(1, []byte(line), m)
}

func TestSuccessfulWorkClearsStreamCutoffStreak(t *testing.T) {
	var m Meta
	m.ClaudeTurnStarted(true)
	ParseLine(1, []byte(apiErrorLine(t, "e1", "API Error: Connection closed", nil)), &m)
	if m.UpstreamErrorStreak != 1 {
		t.Fatalf("streak = %d, want 1", m.UpstreamErrorStreak)
	}
	ParseLine(2, []byte(replyLine), &m)
	if m.UpstreamErrorStreak != 0 || m.ContextStats.WorkTurns == 0 {
		t.Fatalf("successful reply did not clear the streak: %+v", m.ContextStats)
	}
}

func TestIncidentThinkingCutoffContinueThinkingCutoff(t *testing.T) {
	var m Meta
	lines := []string{
		prompt("u1", "start the task"),
		strings.Replace(thinkingLine, `"uuid":"k"`, `"uuid":"k1"`, 1),
		apiErrorLine(t, "e1", "API Error: Connection closed before the response finished", nil),
		prompt("u2", "继续"),
		strings.Replace(thinkingLine, `"uuid":"k"`, `"uuid":"k2"`, 1),
		apiErrorLine(t, "e2", "API Error: cut off mid-stream while waiting for the model", nil),
	}
	for i, line := range lines {
		ParseLine(i+1, []byte(line), &m)
	}
	if m.UpstreamErrorStreak != 2 {
		t.Fatalf("UpstreamErrorStreak = %d, want 2", m.UpstreamErrorStreak)
	}
	if m.TurnErrorCode != proto.TurnErrorUpstreamUnavailable {
		t.Fatalf("TurnErrorCode = %q, want %q", m.TurnErrorCode, proto.TurnErrorUpstreamUnavailable)
	}
	if m.TurnErrorAfterWork {
		t.Fatal("thinking-only stream cutoff must not count as completed work")
	}
}

func TestLargePromptAutoContinueRequiresLeadingProvenance(t *testing.T) {
	auto := prompts.MessageSourceText("继续", &proto.MessageSource{Kind: proto.SourceAutoContinue})
	pad := strings.Repeat("pasted text ", 800)
	for _, tc := range []struct {
		name, text string
		wantStreak int
	}{
		{"human mention far into the prompt", pad + " auto-continue", 0},
		{"pasted source after prose", pad + auto, 0},
		{"user-wrapped pasted source", prompts.ProtectUserMessage(auto + "\n" + pad), 0},
		{"real leading source", auto + "\n" + pad, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := []byte(claudeLine(t, map[string]any{"type": "user", "uuid": "u-large",
				"message": map[string]any{"role": "user", "content": tc.text}}))
			if len(line) <= 8<<10 {
				t.Fatalf("test line is %d bytes, want a large prompt over 8 KiB", len(line))
			}
			var m Meta
			m.UpstreamErrorStreak = 1
			m.ClaudeTurnStartedFromLine(false, line)
			if m.UpstreamErrorStreak != tc.wantStreak {
				t.Fatalf("streak = %d, want %d", m.UpstreamErrorStreak, tc.wantStreak)
			}
		})
	}
}
