package proto

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestContextSampleWireAndCopy(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var row Session
	row.SetContextSampleTime(at)
	copy := row
	copy.SetContextSampleTime(at.Add(time.Minute))
	if !row.ContextSampleTime().Equal(at) {
		t.Fatal("copy mutated original sample")
	}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.ContextSampleTime().Equal(at) {
		t.Fatalf("wire lost sample: %s", raw)
	}
	copy.SetContextSampleTime(time.Time{})
	if !copy.ContextSampleTime().IsZero() {
		t.Fatal("sample not cleared")
	}
}

// Older peers omit the field or send null; both must remain unmeasured.
func TestContextSampleOptionalCompatibility(t *testing.T) {
	for _, raw := range []string{`{}`, `{"context_sample_at":null}`} {
		var row Session
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(err)
		}
		if !row.ContextSampleTime().IsZero() {
			t.Fatal("missing sample acquired evidence")
		}
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(encoded, []byte("context_sample_at")) {
			t.Fatalf("zero sample escaped: %s", encoded)
		}
		checkWire(t, "old peer without sampling evidence", row)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 123456789, time.FixedZone("offset", 3600))
	var row Session
	row.SetContextSampleTime(at)
	checkWire(t, "request sample with fractional seconds", row)
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var legacy struct {
		ContextSampleAt *time.Time `json:"context_sample_at"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.ContextSampleAt == nil || !legacy.ContextSampleAt.Equal(at) {
		t.Fatalf("legacy pointer decoder lost sample: %s", raw)
	}
	row.SetContextSampleTime(time.Time{})
	if row.Hierarchy != nil {
		t.Fatal("cleared sample retained empty hierarchy")
	}
	checkWire(t, "cleared request sample", row)
}
