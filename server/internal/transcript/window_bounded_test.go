package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A rollout with no task_started inside the backtrack floor used to report ok=false from openWindow, after which
// refresh read and parsed the entire file. The degraded tail window starts mid-turn instead.
func TestColdOpenWithoutTurnStartUsesBoundedTail(t *testing.T) {
	old := windowBytes
	windowBytes = 64 << 10
	t.Cleanup(func() { windowBytes = old })

	lines := []string{codexTestSession}
	for i := 0; i < 400; i++ {
		text := fmt.Sprintf("answer %d ", i) + strings.Repeat("p", 24<<10)
		item := fmt.Sprintf(`{"type":"AgentMessage","id":"m%d","phase":"final_answer","content":[{"type":"Text","text":%q}]}`, i, text)
		lines = append(lines, codexTestItem(item))
	}
	path := filepath.Join(t.TempDir(), "rollout-2026-01-01T08-00-00-01a1.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if f.win == nil || f.base < len(lines)/2 {
		t.Fatalf("cold open parsed from line %d of %d (window %v); it fell back to the whole file", f.base, len(lines), f.win != nil)
	}
	if !itemsContainText(f.items, "answer 399") {
		t.Fatalf("the latest answer is missing from the tail: %s", codexItemShapes(f.items))
	}

	// conversation_read asks for whole turns. With no user question in this rollout, PageTurns must still stop at
	// its byte budget instead of finding a turn start at line 1 and parsing the whole rollout.
	baseBefore := f.base
	endBefore := f.win.lineStart(baseBefore+1, f.win.end)
	f.PageTurns(0, 2, 2000)
	if f.base == 0 {
		t.Fatal("PageTurns parsed all the way to line 1 instead of stopping at its bounded older window")
	}
	parsed := endBefore - f.win.lineStart(f.base+1, f.win.end)
	if parsed <= 0 || parsed > pageBudget() {
		t.Fatalf("PageTurns parsed %d bytes, want 1..%d", parsed, pageBudget())
	}
	seen := map[string]bool{}
	for _, it := range f.items {
		if it.ID != "" && seen[it.ID] {
			t.Fatalf("PageTurns duplicated item %s across the degraded boundary", it.ID)
		}
		seen[it.ID] = true
	}
}

// The line holding the window edge can itself be enormous (a tool result). Its beginning may be far before the tail
// window, so the degraded open skips that truncated line rather than allocating and parsing all of it.
func TestColdOpenSkipsOversizedLineAtWindowEdge(t *testing.T) {
	old := windowBytes
	windowBytes = 4 << 10
	t.Cleanup(func() { windowBytes = old })

	huge := strings.Repeat("x", 9<<20)
	lines := []string{
		fmt.Sprintf(`{"type":"user","uuid":"q0","timestamp":"2026-01-01T10:00:00Z","message":{"role":"user","content":%q}}`, huge),
	}
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf(`{"type":"assistant","timestamp":"2026-01-01T10:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"tail answer %d"}]}}`, i))
	}
	path := filepath.Join(t.TempDir(), "large.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if f.base == 0 {
		t.Fatal("cold open parsed the oversized first line from byte zero instead of the bounded tail")
	}
	if !itemsContainText(f.items, "tail answer 20") {
		t.Fatalf("the latest answer is missing: %+v", f.items)
	}
}

// A final line larger than the whole tail is left unparsed by the cold open, but not lost: an explicit page reads
// it through loadOlder and Full returns its complete text.
func TestOversizedLastLineCanBePagedBack(t *testing.T) {
	old := windowBytes
	windowBytes = 64 << 10
	t.Cleanup(func() { windowBytes = old })

	huge := strings.Repeat("z", 9<<20)
	lines := []string{
		`{"type":"user","uuid":"q0","timestamp":"2026-01-01T09:00:00Z","message":{"role":"user","content":"first"}}`,
		fmt.Sprintf(`{"type":"user","uuid":"q1","timestamp":"2026-01-01T10:00:00Z","message":{"role":"user","content":%q}}`, huge),
	}
	path := filepath.Join(t.TempDir(), "large-last.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if f.base != 2 || len(f.items) != 0 {
		t.Fatalf("the skipped last line should remain unparsed at base 2, got base=%d items=%d", f.base, len(f.items))
	}
	items, _, _ := f.Page(0, 10)
	if len(items) != 1 {
		t.Fatalf("paging back did not parse the last line: %+v", items)
	}
	full, err := f.Full(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Text) < pageTextLen || !strings.HasPrefix(full.Text, "zzzz") {
		t.Fatalf("Full did not reread the giant line: %d bytes starting %.40q", len(full.Text), full.Text)
	}
}

// A file with no newline yet has zero complete lines; skipping its still-written prefix must not count it as a
// parsed line, or the next appended line gets the wrong sequence number.
func TestGiantIncompleteLineKeepsCompleteLineCountAtZero(t *testing.T) {
	old := windowBytes
	windowBytes = 4 << 10
	t.Cleanup(func() { windowBytes = old })

	path := filepath.Join(t.TempDir(), "incomplete.jsonl")
	data := []byte(strings.Repeat("q", 9<<20))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if f.lines != 0 || f.base != 0 || f.offset != int64(len(data)) {
		t.Fatalf("incomplete line: lines=%d base=%d offset=%d, want 0, 0, %d", f.lines, f.base, f.offset, len(data))
	}
}

// A Codex last line larger than the whole paging budget stays unparsed. The empty page must still tell the caller
// which exclusive before_seq skips that line; the next request reaches the older turn instead of retrying forever.
func TestCodexOversizedLastLineEmptyPageHasContinueCursor(t *testing.T) {
	old := windowBytes
	windowBytes = 64 << 10
	t.Cleanup(func() { windowBytes = old })

	huge := strings.Repeat("z", 9<<20)
	lines := []string{
		codexTestSession,
		codexTestItem(codexTestUser("u1", "first question")),
		fmt.Sprintf(`{"type":"AgentMessage","id":"huge","phase":"final_answer","content":[{"type":"Text","text":%q}]}`, huge),
	}
	lines[2] = codexTestItem(lines[2])
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	if f.base != 3 || len(f.items) != 0 {
		t.Fatalf("the huge last line should be unparsed: base=%d items=%d", f.base, len(f.items))
	}
	page, more, span := f.PageTurns(0, 1, 2000)
	if len(page) != 0 || !more || span.NextBefore != 3 {
		t.Fatalf("empty page = %d items, more=%v next_before=%d; want 0, true, 3", len(page), more, span.NextBefore)
	}
	wire := map[string]any{}
	span.WritePosition(wire, false)
	if wire["next_before_seq"] != 3 {
		t.Fatalf("wire cursor = %v, want 3", wire["next_before_seq"])
	}
	older, more, _ := f.PageTurns(span.NextBefore, 1, 2000)
	if len(older) == 0 || more || !itemsContainText(older, "first question") {
		t.Fatalf("continuation reached %s, more=%v; want the older question and no more", codexItemShapes(older), more)
	}
	if f.base != 3 || len(f.items) != 0 {
		t.Fatalf("detached continuation mutated the contiguous tail: base=%d items=%d", f.base, len(f.items))
	}
	paged, _, _ := f.Page(0, 10)
	if !itemsHaveID(paged, "huge") {
		t.Fatalf("explicit Page lost the skipped huge line: %s", codexItemShapes(paged))
	}
	full, err := f.Full("huge")
	if err != nil || full.Seq != 3 || !strings.HasPrefix(full.Text, "zzzz") || len(full.Text) < pageTextLen {
		t.Fatalf("Full(huge) did not recover the skipped line: err=%v seq=%d text bytes=%d", err, full.Seq, len(full.Text))
	}
}

func itemsHaveID(items []proto.Item, id string) bool {
	for _, it := range items {
		if it.ID == id || strings.HasPrefix(it.ID, id+"#") {
			return true
		}
	}
	return false
}

func codexHugeMessage(id string, size int) string {
	return codexTestItem(fmt.Sprintf(`{"type":"AgentMessage","id":%q,"phase":"final_answer","content":[{"type":"Text","text":%q}]}`,
		id, strings.Repeat("z", size)))
}

func newCodexWindowFile(t *testing.T, lines []string) *File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	return f
}

// A huge middle line is excluded by before_seq=3. The loader must clamp to line 2 even when the cached tail has
// items, and repeated empty pages must not return the same cursor forever.
func TestCodexOversizedMiddleLineDoesNotRepeatCursor(t *testing.T) {
	old := windowBytes
	windowBytes = 64 << 10
	t.Cleanup(func() { windowBytes = old })

	f := newCodexWindowFile(t, []string{
		codexTestSession,
		codexTestItem(codexTestUser("u1", "first question")),
		codexHugeMessage("huge-middle", 9<<20),
		codexTestItem(codexTestUser("u2", "second question")),
	})
	if f.base != 3 {
		t.Fatalf("cold open base=%d, want 3", f.base)
	}
	before := 0
	seen := map[int]bool{}
	reached := false
	for step := 0; step < 6; step++ {
		items, more, span := f.PageTurns(before, 1, 2000)
		if itemsContainText(items, "first question") {
			reached = true
			break
		}
		if !more {
			break
		}
		if len(items) > 0 {
			before = items[0].Seq
			continue
		}
		if span.NextBefore <= 0 || seen[span.NextBefore] {
			t.Fatalf("empty page repeated or lost its cursor: before=%d next=%d", before, span.NextBefore)
		}
		seen[span.NextBefore] = true
		before = span.NextBefore
	}
	if !reached {
		t.Fatal("paging did not reach line 2 before the cursor loop ended")
	}
	if f.base != 3 {
		t.Fatalf("detached continuation changed base to %d; want 3", f.base)
	}
}

// Two consecutive oversized lines must produce strictly decreasing real line cursors rather than a zero cursor or
// a zero-byte read bounded by f.base instead of the requested upper line.
func TestCodexConsecutiveOversizedLinesGiveMonotonicCursors(t *testing.T) {
	old := windowBytes
	windowBytes = 64 << 10
	t.Cleanup(func() { windowBytes = old })

	f := newCodexWindowFile(t, []string{
		codexTestSession,
		codexTestItem(codexTestUser("u1", "first question")),
		codexHugeMessage("huge-a", 9<<20),
		codexHugeMessage("huge-b", 9<<20),
		codexTestItem(codexTestUser("u2", "second question")),
	})
	if f.base != 4 {
		t.Fatalf("cold open base=%d, want 4", f.base)
	}
	before := 0
	var cursors []int
	reached := false
	for step := 0; step < 8; step++ {
		items, more, span := f.PageTurns(before, 1, 2000)
		if itemsContainText(items, "first question") {
			reached = true
			break
		}
		if !more {
			break
		}
		if len(items) > 0 {
			before = items[0].Seq
			continue
		}
		if span.NextBefore == 0 {
			t.Fatalf("empty page at before=%d has no next_before_seq", before)
		}
		if len(cursors) > 0 && span.NextBefore >= cursors[len(cursors)-1] && before == cursors[len(cursors)-1] {
			t.Fatalf("cursor did not decrease: %v then %d", cursors, span.NextBefore)
		}
		cursors = append(cursors, span.NextBefore)
		before = span.NextBefore
	}
	if !reached || len(cursors) < 2 || cursors[0] <= cursors[1] {
		t.Fatalf("reached=%v cursors=%v; want decreasing cursors and the first question", reached, cursors)
	}
	if f.base != 4 {
		t.Fatalf("detached continuation changed base to %d; want 4", f.base)
	}
}

// A budget spent on ordinary metadata lines (not one giant line) also leaves an empty page. turnContinueBefore must
// give a positive cursor and repeating it advances f.base until the older question is reached.
func TestCodexBudgetStopEmptyPageHasContinueCursor(t *testing.T) {
	old := windowBytes
	windowBytes = 16 << 10
	t.Cleanup(func() { windowBytes = old })

	lines := []string{codexTestSession, codexTestItem(codexTestUser("u1", "first question"))}
	pad := strings.Repeat("p", 8<<10)
	for i := 0; i < 30; i++ {
		lines = append(lines, codexTestEvent(fmt.Sprintf(`{"type":"token_count","pad":%q}`, pad)))
	}
	f := newCodexWindowFile(t, lines)
	before := 0
	emptyPages := 0
	reached := false
	for step := 0; step < 40; step++ {
		baseBefore := f.base
		items, more, span := f.PageTurns(before, 1, 2000)
		if itemsContainText(items, "first question") {
			reached = true
			break
		}
		if !more {
			break
		}
		if len(items) > 0 {
			before = items[0].Seq
			continue
		}
		if span.NextBefore == 0 || (f.base >= baseBefore && (before == 0 || span.NextBefore >= before)) {
			t.Fatalf("budget-stopped empty page made no progress: before=%d next=%d base %d -> %d", before, span.NextBefore, baseBefore, f.base)
		}
		emptyPages++
		before = span.NextBefore
	}
	if !reached || emptyPages == 0 {
		t.Fatalf("reached=%v empty pages=%d; want a budget cursor path to the first question", reached, emptyPages)
	}
}

func itemsContainText(items []proto.Item, text string) bool {
	for _, it := range items {
		if strings.Contains(it.Text, text) {
			return true
		}
	}
	return false
}
