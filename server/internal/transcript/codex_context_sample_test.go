package transcript

import (
	"fmt"
	"testing"
	"time"
)

func TestCodexContextSampleDatesOnlyMeasuredRequests(t *testing.T) {
	var m Meta
	ParseLine(1, []byte(`{"type":"session_meta","payload":{"id":"example","cwd":"/example"}}`), &m)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sample := func(total, input int, when time.Time) {
		t.Helper()
		line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"input_tokens":%d},"model_context_window":1000000}}}`, when.Format(time.RFC3339), total, input)
		ParseLine(2, []byte(line), &m)
	}
	sample(100000, 90000, at)
	if !m.ContextAt.Equal(at) || m.ContextTokens != 90000 {
		t.Fatalf("first request sample=%v tokens=%d", m.ContextAt, m.ContextTokens)
	}
	sample(100000, 90000, at.Add(time.Minute))
	if !m.ContextAt.Equal(at) {
		t.Fatal("repeated quota counts refreshed request time")
	}
	ParseLine(3, []byte(`{"timestamp":"2026-12-01T09:01:30Z","type":"event_msg","payload":{"type":"token_count","info":null}}`), &m)
	if !m.ContextAt.Equal(at) {
		t.Fatal("quota-only event refreshed request time")
	}
	sample(200000, 90000, at.Add(2*time.Minute))
	if !m.ContextAt.Equal(at.Add(2 * time.Minute)) {
		t.Fatal("equal-size new request did not refresh time")
	}
	sample(300000, -1, at.Add(3*time.Minute))
	if !m.ContextAt.Equal(at.Add(2 * time.Minute)) {
		t.Fatal("invalid context acquired a new sample time")
	}
	for _, line := range []string{
		`{"timestamp":"2026-12-01T09:04:00Z","type":"event_msg","payload":{"type":"context_compacted"}}`,
		`{"timestamp":"2026-12-01T09:04:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"ContextCompaction","id":"compact"}}}`,
	} {
		ParseLine(4, []byte(line), &m)
		if !m.ContextAt.IsZero() || m.ContextTokens != 0 {
			t.Fatal("compaction retained its old context sample")
		}
		sample(300000, 90000, at.Add(5*time.Minute))
		if !m.ContextAt.IsZero() || m.ContextTokens != 0 {
			t.Fatal("repeated pre-compaction counts revived context")
		}
	}
	sample(400000, 80000, at.Add(6*time.Minute))
	if !m.ContextAt.Equal(at.Add(6*time.Minute)) || m.ContextCompacted || m.ContextTokens != 80000 {
		t.Fatal("next measured request did not restore context")
	}
	var older Meta
	ParseLine(1, []byte(`{"timestamp":"2026-12-01T09:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":90000}}}}`), &older)
	if older.ContextTokens != 90000 || !older.ContextAt.IsZero() {
		t.Fatal("records without request identity lost legacy context or gained invented freshness")
	}
	ParseLine(2, []byte(`{"type":"event_msg","payload":{"type":"context_compacted"}}`), &older)
	ParseLine(3, []byte(`{"timestamp":"2026-12-01T09:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":80000}}}}`), &older)
	if older.ContextTokens != 80000 || !older.ContextAt.IsZero() {
		t.Fatal("legacy context after compaction changed compatibility behavior")
	}

}
