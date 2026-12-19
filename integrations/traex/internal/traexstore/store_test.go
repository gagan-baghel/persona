package traexstore

import (
	"os"
	"path/filepath"
	"testing"
)

const sampleMeta = `{"timestamp":"2026-12-18T09:00:00Z","type":"session_meta","payload":{"id":"11111111-1111-4111-8111-111111111111","cwd":"/work/demo"}}` + "\n"

const sampleUser = `{"timestamp":"2026-12-18T09:00:05Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"write a plan"}]}}` + "\n"

const sampleAssistant = `{"timestamp":"2026-12-18T09:00:06Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Here is the plan"}]}}` + "\n"

func seedRollout(t *testing.T, home, id string) string {
	t.Helper()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(day, "rollout-2026-12-18T09-00-00-"+id+".jsonl")
	body := sampleMeta + sampleUser + sampleAssistant
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanAndReadItems(t *testing.T) {
	home := t.TempDir()
	id := "11111111-1111-4111-8111-111111111111"
	seedRollout(t, home, id)
	if err := os.WriteFile(filepath.Join(home, "history.jsonl"),
		[]byte(`{"session_id":"`+id+`","text":"write a plan","ts":1797500000}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := New(home)
	sessions, err := st.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	if sessions[0].CWD != "/work/demo" {
		t.Fatalf("cwd = %q", sessions[0].CWD)
	}
	if sessions[0].LastText != "Here is the plan" {
		t.Fatalf("lastText = %q", sessions[0].LastText)
	}
	items, toSeq, err := st.ReadItems(id, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if toSeq != int64(len(items)) || len(items) < 2 {
		t.Fatalf("items=%d toSeq=%d", len(items), toSeq)
	}
	var sawUser, sawAssistant bool
	for _, it := range items {
		if it.Role == "user" && it.Text == "write a plan" {
			sawUser = true
		}
		if it.Role == "assistant" && it.Text == "Here is the plan" {
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("missing projected messages: user=%v assistant=%v", sawUser, sawAssistant)
	}
}

func TestHalfLineCursorTail(t *testing.T) {
	home := t.TempDir()
	id := "22222222-2222-4222-8222-222222222222"
	path := seedRollout(t, home, id)
	st := New(home)

	items, _, err := st.ReadItems(id, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Append a half-written line (no trailing newline).
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	half := `{"timestamp":"2026-12-18T09:01:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"partial`
	if _, err := f.WriteString(half); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	info, _ := os.Stat(path)
	committed := info.Size() - int64(len(half))
	got, next, partial, err := st.Tail(id, committed, int64(len(items)))
	if err != nil {
		t.Fatal(err)
	}
	if !partial {
		t.Fatalf("expected partial line detection, got items=%d next=%d", len(got), next)
	}
	if next != committed {
		t.Fatalf("cursor advanced past half line: next=%d committed=%d", next, committed)
	}

	// Complete the line with its newline and the rest of the JSON.
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(` done"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, next, partial, err = st.Tail(id, committed, int64(len(items)))
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		t.Fatal("completed line still reported partial")
	}
	if len(got) != 1 || got[0].Text != "partial done" {
		t.Fatalf("tail items = %#v", got)
	}
	if next <= committed {
		t.Fatalf("cursor did not advance: next=%d", next)
	}
}
