package history

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/integrations/codex-sdk-go/internal/jsonline"
)

func TestReadEntriesRealShape(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.jsonl")
	content := `{"session_id":"11111111-1111-4111-8111-111111111111","text":"first prompt","ts":1780043779}
{"session_id":"11111111-1111-4111-8111-111111111111","text":"second prompt","ts":1780043800}
{"session_id":"22222222-2222-4222-8222-222222222222","text":"other session","ts":1780043900}
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[0].Text != "first prompt" || entries[0].TS != 1780043779 || entries[0].Time.Unix() != 1780043779 {
		t.Fatalf("entry0 = %+v", entries[0])
	}
	groups := EntriesBySession(entries)
	if len(groups["11111111-1111-4111-8111-111111111111"]) != 2 {
		t.Fatalf("grouping = %+v", groups)
	}
}

func TestEntryAcceptsStringTimestamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.jsonl")
	if err := os.WriteFile(path, []byte(`{"session_id":"s","text":"x","ts":"2026-01-01T00:00:00Z"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	if entries[0].TS != 1767225600 {
		t.Fatalf("string ts -> %d", entries[0].TS)
	}
}

func TestThreadIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session_index.jsonl")
	content := `{"id":"019f3a90-7e5b-7dd0-8fcb-760078adc38f","thread_name":"Title A","updated_at":"2026-07-07T03:13:14.919176582Z"}
{"id":"019f3b34-9e9e-7eb0-a4a7-82cc76fb0a70","thread_name":"Title B","updated_at":"2026-07-07T06:12:57.558742971Z"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadThreadIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ThreadName != "Title A" || rows[0].UpdatedAt.Year() != 2026 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestIncrementalHistoryCursorAndPartial(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	r, err := NewReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	_, _ = f.WriteString(`{"session_id":"s","text":"a","ts":1}` + "\n")
	e, err := r.NextEntry()
	if err != nil || e.Text != "a" {
		t.Fatalf("e=%+v err=%v", e, err)
	}
	_, _ = f.WriteString(`{"session_id":"s","text":"par`)
	if _, err := r.NextEntry(); !errors.Is(err, jsonline.ErrPartialLine) {
		t.Fatalf("partial err = %v", err)
	}
	off := r.Offset()
	_, _ = f.WriteString(`tial","ts":2}` + "\n")
	e, err = r.NextEntry()
	if err != nil || e.Text != "partial" {
		t.Fatalf("completed e=%+v err=%v", e, err)
	}
	if off != int64(len(`{"session_id":"s","text":"a","ts":1}`)+1) {
		t.Fatalf("parked offset %d", off)
	}
	if _, err := r.NextEntry(); !errors.Is(err, io.EOF) {
		t.Fatalf("eof=%v", err)
	}
}
