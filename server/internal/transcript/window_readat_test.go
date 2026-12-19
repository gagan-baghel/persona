package transcript

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type shrinkingReaderAt struct {
	calls  int
	upper  []byte
	lower  []byte
	upper0 int64
}

func (s *shrinkingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	s.calls++
	if off >= s.upper0 {
		n := copy(p, s.upper)
		if n < len(p) {
			return n, io.EOF
		}
		return n, nil
	}
	n := copy(p, s.lower)
	return n, io.EOF
}

func TestWindowReadAtShortAndTruncation(t *testing.T) {
	t.Run("openWindow_slices_short_tail_and_sets_actual_offset", func(t *testing.T) {
		origWindow := windowBytes
		windowBytes = 256
		t.Cleanup(func() { windowBytes = origWindow })

		p := filepath.Join(t.TempDir(), "tail-shrink.jsonl")
		var b bytes.Buffer
		for i := range 12 {
			fmt.Fprintf(&b, `{"type":"user","uuid":"u%d","message":{"role":"user","content":"line-%d-padding-to-exceed-two-windows-cleanly"}}`+"\n", i, i)
		}
		lastNL := int64(b.Len())
		partialFull := `{"type":"assistant","uuid":"partial-line-still-being-written-with-extra-bytes-at-end"}`
		b.WriteString(partialFull)
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		staleStat, err := statOpenedTranscript(fh)
		if err != nil {
			t.Fatal(err)
		}

		// Shrink the trailing partial line after stat, leaving all complete lines intact.
		partialShort := partialFull[:20]
		actualSize := lastNL + int64(len(partialShort))
		if err := os.Truncate(p, actualSize); err != nil {
			t.Fatal(err)
		}

		f := &File{Path: p}
		f.mu.Lock()
		_, ok, err := f.openWindow(fh, staleStat, true)
		partial := append([]byte(nil), f.partial...)
		offset := f.offset
		f.mu.Unlock()
		if err != nil {
			t.Fatalf("openWindow error: %v", err)
		}
		if !ok {
			t.Fatal("openWindow returned ok=false, want true")
		}
		if string(partial) != partialShort {
			t.Fatalf("f.partial = %q (len=%d), want %q (len=%d)", partial, len(partial), partialShort, len(partialShort))
		}
		if offset != actualSize {
			t.Fatalf("f.offset = %d, want actual size %d", offset, actualSize)
		}
	})

	t.Run("loadOlder_aborts_on_in_place_truncation", func(t *testing.T) {
		origWindow := windowBytes
		windowBytes = 256
		t.Cleanup(func() { windowBytes = origWindow })

		p := filepath.Join(t.TempDir(), "truncate-older.jsonl")
		var b bytes.Buffer
		for i := range 14 {
			fmt.Fprintf(&b, `{"type":"user","uuid":"u%d","message":{"role":"user","content":"message-%d-long-enough-to-create-multiple-windows"}}`+"\n", i, i)
		}
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

		f := &File{Path: p}
		if _, err := f.Refresh(); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		baseBefore := f.base
		itemsBefore := len(f.items)
		f.mu.Unlock()
		if baseBefore == 0 {
			t.Fatal("expected cold windowed open with f.base > 0")
		}

		// Truncate the same inode below the older window start.
		if err := os.Truncate(p, 16); err != nil {
			t.Fatal(err)
		}

		f.mu.Lock()
		got := f.loadOlder()
		baseAfter := f.base
		itemsAfter := len(f.items)
		f.mu.Unlock()
		if got != 0 {
			t.Fatalf("loadOlder returned %d bytes on truncated file, want 0", got)
		}
		if baseAfter != baseBefore || itemsAfter != itemsBefore {
			t.Fatalf("loadOlder mutated state on truncated file: base %d->%d items %d->%d", baseBefore, baseAfter, itemsBefore, itemsAfter)
		}
	})

	t.Run("claudeLineUUID_slices_short_ReadAt", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "uuid.jsonl")
		line := `{"uuid":"abc-123"}`
		if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		// Stale starts claims a longer line than remains on disk, causing io.EOF short ReadAt.
		starts := []int64{0, int64(len(line) + 32)}
		if got := claudeLineUUID(fh, starts, 1); got != "abc-123" {
			t.Fatalf("claudeLineUUID = %q, want %q", got, "abc-123")
		}
	})

	t.Run("findTurn_handles_short_ReadAt_without_oob", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "codex-short.jsonl")
		line1 := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n"
		line2 := `{"type":"event_msg","payload":{"type":"agent_message","message":"` + strings.Repeat("a", 64) + `"}}` + "\n"
		line3 := `{"type":"event_msg","payload":{"type":"agent_message","message":"` + strings.Repeat("b", 64) + `"}}` + "\n"
		if err := os.WriteFile(p, []byte(line1+line2+line3), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		starts := []int64{0, int64(len(line1)), int64(len(line1) + len(line2))}
		end := int64(len(line1) + len(line2) + len(line3))
		// Truncate midway through line 2 so line 3 lies completely past EOF.
		if err := os.Truncate(p, int64(len(line1)+10)); err != nil {
			t.Fatal(err)
		}
		f := &File{Path: p}
		w := &window{starts: starts, codex: true}
		if got := f.findTurn(fh, w, 3, end, 0); got != 1 {
			t.Fatalf("findTurn = %d, want 1", got)
		}
	})

	t.Run("lastMentionWithin_guards_end_le_floor", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "empty.jsonl")
		if err := os.WriteFile(p, []byte("hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		if got := lastMentionWithin(fh, []int64{0}, 10, 20, [][]byte{[]byte("hello")}); got != 0 {
			t.Fatalf("lastMentionWithin(end<floor) = %d, want 0", got)
		}
	})

	t.Run("lastMentionWithin_does_not_match_stale_buffer_on_short_ReadAt", func(t *testing.T) {
		origBlock := lastMentionBlock
		lastMentionBlock = 32
		t.Cleanup(func() { lastMentionBlock = origBlock })

		// Upper block [32, 64) puts "TAIL" at buf[5:9] with no full needle.
		// Lower block [0, 40) shrinks to 5 bytes "HEAD_" + io.EOF: without slicing data[:nr],
		// buf[0:9] becomes "HEAD_TAIL" from the reused upper block and produces a phantom match.
		upper := make([]byte, 32)
		for i := range upper {
			upper[i] = '.'
		}
		copy(upper[5:], "TAIL")
		r := &shrinkingReaderAt{
			upper:  upper,
			lower:  []byte("HEAD_"),
			upper0: 32,
		}
		starts := []int64{0, 32}
		if got := lastMentionWithin(r, starts, 64, 0, [][]byte{[]byte("HEAD_TAIL")}); got != 0 {
			t.Fatalf("lastMentionWithin matched stale buffer bytes: got line %d, want 0", got)
		}
		if r.calls != 2 {
			t.Fatalf("expected 2 ReadAt calls across both blocks, got %d", r.calls)
		}
	})
}
