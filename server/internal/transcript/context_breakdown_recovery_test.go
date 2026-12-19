package transcript

import (
	"strings"
	"testing"
)

func TestFailedOnlyWindowDoesNotFillSystemGap(t *testing.T) {
	stats := ContextStats{
		ConversationBytes: 4000,
		ToolOutputBytes:   200000, // a large file/result observed before or among the failures
		FailedTurns:       8,
	}
	const contextTokens = 120000
	got := BuildContextBreakdown(stats, contextTokens, 0, 0, true)
	if got == nil {
		t.Fatal("expected estimated breakdown")
	}
	if got.SystemAndRules != nil {
		t.Fatalf("failed-only window fabricated %d system tokens; categories: %+v", *got.SystemAndRules, got)
	}
	if got.Conversation == nil || got.ToolOutputs == nil {
		t.Fatalf("observed categories missing: %+v", got)
	}
	if got.ToolsAndMCP != nil {
		t.Fatalf("unobserved tools category should stay nil, got %d", *got.ToolsAndMCP)
	}
	if sum := *got.Conversation + *got.ToolOutputs; sum != 51000 {
		t.Fatalf("observed categories sum = %d, want the measured 51000 without scaling", sum)
	}
	if unattributed := contextTokens - *got.Conversation - *got.ToolOutputs; unattributed != 69000 {
		t.Fatalf("unattributed gap = %d, want 69000; missing categories must not be filled by inference", unattributed)
	}

	// Once a real reply or tool call shows progress, the complete-window prefix gap is meaningful again.
	stats.WorkTurns = 1
	worked := BuildContextBreakdown(stats, contextTokens, 0, 0, true)
	if worked == nil || worked.SystemAndRules == nil || *worked.SystemAndRules <= 0 {
		t.Fatalf("worked full window should retain the prefix gap: %+v", worked)
	}
	if sum := *worked.SystemAndRules + *worked.Conversation + *worked.ToolOutputs; sum != contextTokens {
		t.Fatalf("worked category sum = %d, want %d", sum, contextTokens)
	}
}

func TestCompactedErrorTailIsFailureEvidence(t *testing.T) {
	summary := strings.Repeat("condensed earlier conversation ", 100)
	rules := strings.Repeat("instruction rule text ", 40)
	var m Meta
	ParseLine(1, []byte(`{"type":"system","subtype":"compact_boundary","uuid":"c1","timestamp":"2026-01-01T12:00:00Z"}`), &m)
	ParseLine(2, []byte(claudeLine(t, map[string]any{
		"type": "user", "uuid": "summary1", "isCompactSummary": true,
		"message": map[string]any{"role": "user", "content": summary},
	})), &m)
	ParseLine(3, []byte(claudeLine(t, map[string]any{
		"type": "attachment", "uuid": "rules1",
		"attachment": map[string]any{"type": "instructions", "files": []any{
			map[string]any{"type": "file", "path": "CLAUDE.md", "content": rules},
		}},
	})), &m)
	ParseLine(4, []byte(`{"type":"system","subtype":"api_error","uuid":"e1","timestamp":"2026-01-01T12:00:01Z",`+
		`"retryAttempt":1,"maxRetries":8,"content":"upstream request failed"}`), &m)
	ParseLine(5, []byte(apiErrorLine(t, "e2", "API Error: Connection closed before the response finished", nil)), &m)
	if !m.ContextStats.CompactedInWindow || m.ContextStats.WorkTurns != 0 || m.ContextStats.FailedTurns < 2 {
		t.Fatalf("error tail evidence = %+v", m.ContextStats)
	}
	if !m.ContextStats.NoWorkErrorTail() {
		t.Fatal("expected a no-work error tail")
	}
	if m.ContextStats.SystemBytes >= estimateWeightedBytes(summary) {
		t.Fatalf("compaction summary inflated SystemBytes: %d", m.ContextStats.SystemBytes)
	}
	if m.ContextStats.ConversationBytes < estimateWeightedBytes(summary) {
		t.Fatalf("compaction summary was not counted as conversation: %+v", m.ContextStats)
	}
	got := BuildContextBreakdown(m.ContextStats, 120000, 0, 0, true)
	if got == nil {
		t.Fatal("expected breakdown")
	}
	if got.SystemAndRules == nil || *got.SystemAndRules != EstimateTokens(m.ContextStats.SystemBytes) || *got.SystemAndRules > 1000 {
		t.Fatalf("system should contain only observed attachment rules, got %+v", got.SystemAndRules)
	}
	reported := 0
	for _, n := range []*int{got.SystemAndRules, got.ToolsAndMCP, got.Conversation, got.ToolOutputs} {
		if n != nil {
			reported += *n
		}
	}
	if reported >= 120000 {
		t.Fatalf("failed-only breakdown amplified observed bytes to %d tokens", reported)
	}
}

func TestSystemAttachmentBytesCountAsSystem(t *testing.T) {
	rules := strings.Repeat("rule text ", 200)
	skills := strings.Repeat("skill description ", 100)
	var m Meta
	ParseLine(1, []byte(claudeLine(t, map[string]any{
		"type": "attachment", "uuid": "a1",
		"attachment": map[string]any{"type": "instructions", "files": []any{
			map[string]any{"type": "file", "path": "CLAUDE.md", "content": rules},
		}},
	})), &m)
	ParseLine(2, []byte(claudeLine(t, map[string]any{
		"type": "attachment", "uuid": "a2",
		"attachment": map[string]any{"type": "skill_listing", "content": skills},
	})), &m)
	want := estimateWeightedBytes(rules) + estimateWeightedBytes(skills)
	if m.ContextStats.SystemBytes < want {
		t.Fatalf("SystemBytes = %d, want >= %d", m.ContextStats.SystemBytes, want)
	}
	beforeQueued := m.ContextStats.SystemBytes
	ParseLine(3, []byte(claudeLine(t, map[string]any{
		"type": "attachment", "uuid": "a3",
		"attachment": map[string]any{"type": "queued_command", "commandMode": "prompt", "prompt": "user follow-up text"},
	})), &m)
	if m.ContextStats.SystemBytes != beforeQueued {
		t.Fatalf("queued user input counted as system: %d -> %d", beforeQueued, m.ContextStats.SystemBytes)
	}
}
