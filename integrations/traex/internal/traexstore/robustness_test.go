package traexstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRolloutFile(t *testing.T, home, id, body string, modTime time.Time) string {
	t.Helper()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(day, "rollout-2026-12-18T09-00-00-"+id+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// TestTolerantReadSkipsBadAndHalfLines covers P2-12: a single complete bad
// line and an unterminated tail must not discard the valid decoded prefix.
func TestTolerantReadSkipsBadAndHalfLines(t *testing.T) {
	home := t.TempDir()
	id := "33333333-3333-4333-8333-333333333333"
	body := sampleMeta + sampleUser + sampleAssistant
	path := writeRolloutFile(t, home, id, body, time.Time{})

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	// One complete but corrupt line, then a valid line, then a half line.
	if _, err := f.WriteString(`{this is not json` + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"timestamp":"2026-12-18T09:02:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"after bad line"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"timestamp":"2026-12-18T09:03:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"half tail fragment`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	st := New(home)
	items, toSeq, err := st.ReadItems(id, ReadOptions{})
	if err != nil {
		t.Fatalf("ReadItems must tolerate bad/half lines, got error: %v", err)
	}
	var texts []string
	for _, it := range items {
		texts = append(texts, it.Text)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "Here is the plan") {
		t.Fatalf("valid prefix lost: %v", texts)
	}
	if !strings.Contains(joined, "after bad line") {
		t.Fatalf("valid line after the bad one lost: %v", texts)
	}
	if strings.Contains(joined, "half tail fragment") {
		t.Fatalf("unterminated half line must not be projected: %v", texts)
	}
	if toSeq != int64(len(items)) {
		t.Fatalf("toSeq=%d len=%d", toSeq, len(items))
	}

	// ReadPage (the paging path) is equally tolerant.
	page, _, err := st.ReadPage(id, PageParams{})
	if err != nil {
		t.Fatalf("ReadPage tolerance: %v", err)
	}
	if len(page.Items) < 3 {
		t.Fatalf("ReadPage items = %d, want the valid prefix", len(page.Items))
	}
}

// TestCompressedZstExcluded covers P2-13: zero third-party deps means .zst
// rollouts are never advertised as readable sessions.
func TestCompressedZstExcluded(t *testing.T) {
	home := t.TempDir()
	zstID := "44444444-4444-4444-8444-444444444444"
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	zstPath := filepath.Join(day, "rollout-2026-12-18T09-00-00-"+zstID+".jsonl.zst")
	if err := os.WriteFile(zstPath, []byte("not really zstd"), 0o644); err != nil {
		t.Fatal(err)
	}
	plainID := "55555555-5555-4555-8555-555555555555"
	writeRolloutFile(t, home, plainID, sampleMeta+sampleUser, time.Time{})

	st := New(home)
	sessions, err := st.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.ID == zstID {
			t.Fatalf("compressed .jsonl.zst session must be excluded, got %+v", s)
		}
	}
	if _, _, err := st.ReadPage(zstID, PageParams{}); err != ErrSessionNotFound {
		t.Fatalf("ReadPage zst = %v, want ErrSessionNotFound", err)
	}
	if _, err := st.PathFor(zstID); err != ErrSessionNotFound {
		t.Fatalf("PathFor zst = %v, want ErrSessionNotFound", err)
	}
}

// TestScanOrdersNewestFirstAndTieIDAsc covers P2-6 ordering at the store layer.
func TestScanOrdersNewestFirstAndTieIDAsc(t *testing.T) {
	home := t.TempDir()
	older := "66666666-6666-4666-8666-666666666666"
	newer := "77777777-7777-4777-8777-777777777777"
	tieA := "88888888-8888-4888-8888-888888888888"
	tieB := "99999999-9999-4999-8999-999999999999"

	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	writeRolloutFile(t, home, older, sampleMeta, base)
	writeRolloutFile(t, home, newer, sampleMeta, base.Add(time.Hour))
	writeRolloutFile(t, home, tieA, sampleMeta, base.Add(2*time.Hour))
	writeRolloutFile(t, home, tieB, sampleMeta, base.Add(2*time.Hour))

	st := New(home)
	sessions, err := st.Scan()
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]string, len(sessions))
	for i, s := range sessions {
		gotIDs[i] = s.ID
	}
	want := []string{tieA, tieB, newer, older}
	// tieA/tieB share mtime: ascending id puts 888... before 999...
	if len(gotIDs) != len(want) {
		t.Fatalf("ids = %v, want %v", gotIDs, want)
	}
	for i := range want {
		if gotIDs[i] != want[i] {
			t.Fatalf("order = %v, want %v", gotIDs, want)
		}
	}
}

// TestRowsOwnershipHook covers P2-7: started_by_persona comes only from the
// injected ownership registry; native sessions stay false.
func TestRowsOwnershipHook(t *testing.T) {
	home := t.TempDir()
	owned := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	native := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	writeRolloutFile(t, home, owned, sampleMeta, time.Time{})
	writeRolloutFile(t, home, native, sampleMeta, time.Time{})

	st := New(home)
	st.SetOwnership(func(id string) bool { return id == owned })
	rows, err := st.Rows()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]bool{}
	for _, r := range rows {
		byID[r.SessionID] = r.StartedByPersona
	}
	if !byID[owned] {
		t.Fatal("owned session must report started_by_persona=true")
	}
	if byID[native] {
		t.Fatal("native session must report started_by_persona=false")
	}
}

// TestSummaryCacheKeyedBySizeMtime covers P3-15: unchanged files reuse the
// cached summary; a size/mtime change re-extracts.
func TestSummaryCacheKeyedBySizeMtime(t *testing.T) {
	home := t.TempDir()
	id := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	path := writeRolloutFile(t, home, id, sampleMeta+sampleAssistant, time.Time{})
	st := New(home)

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	first := st.summary(path, fi)
	if first.LastText != "Here is the plan" {
		t.Fatalf("first summary = %+v", first)
	}
	if len(st.cache) != 1 {
		t.Fatalf("cache entries = %d, want 1", len(st.cache))
	}
	// Same identity: cache hit, no new entry.
	second := st.summary(path, fi)
	if second != first {
		t.Fatal("unchanged file must return the cached summary")
	}
	if len(st.cache) != 1 {
		t.Fatalf("cache entries after hit = %d, want 1", len(st.cache))
	}

	// Append + force a new mtime: cache key changes and the new preview appears.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"timestamp":"2026-12-18T10:00:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"updated preview"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if f.Close(); err != nil {
		t.Fatal(err)
	}
	newMT := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(path, newMT, newMT); err != nil {
		t.Fatal(err)
	}
	fi2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	third := st.summary(path, fi2)
	if third.LastText != "updated preview" {
		t.Fatalf("refreshed summary = %q, want updated preview", third.LastText)
	}
}
