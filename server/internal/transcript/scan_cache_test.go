package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func resetScanCache(t *testing.T) {
	t.Helper()
	clear := func() {
		scanCache.mu.Lock()
		scanCache.entries = nil
		scanCache.mu.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

type scanResult struct {
	Starts                      []int64
	Notif                       []notifSeed
	Bash, Ultracode, Background []int
	Plan                        []int
	First                       []byte
	LastNL                      int64
}

func scanBoth(t *testing.T, p string) (cached, cold scanResult, read int64) {
	t.Helper()
	fh, err := openTranscript(p)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	st, err := statOpenedTranscript(fh)
	if err != nil {
		t.Fatal(err)
	}
	before := scanRead.Load()
	var r scanResult
	r.Starts, r.Notif, r.Bash, r.Ultracode, r.Background, r.Plan, r.First, r.LastNL, err = scanLinesCached(p, fh, st)
	if err != nil {
		t.Fatal(err)
	}
	read = scanRead.Load() - before
	var c scanResult
	c.Starts, c.Notif, c.Bash, c.Ultracode, c.Background, c.Plan, c.First, c.LastNL, err = scanLines(fh, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	return r, c, read
}

func sameScan(t *testing.T, step, p string) int64 {
	t.Helper()
	cached, cold, read := scanBoth(t, p)
	if !reflect.DeepEqual(cached, cold) {
		t.Fatalf("%s: the cached scan differs from a cold one (%d/%d lines, %d/%d notifications, last newline %d/%d)", step,
			len(cached.Starts), len(cold.Starts), len(cached.Notif), len(cold.Notif), cached.LastNL, cold.LastNL)
	}
	if len(cold.Notif) == 0 {
		t.Fatalf("%s: the transcript has no seeds to compare", step)
	}
	return read
}

func appendRaw(t *testing.T, p, s string) {
	t.Helper()
	fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	if _, err := fh.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// A page read of a big transcript from a File opened cold scanned the whole file every time; a scan of the same file
// now reads its last block and what was appended, and finds what a cold scan finds.
func TestScanCacheRescansOnlyTheEnd(t *testing.T) {
	resetScanCache(t)
	p := bigClaudeTranscript(t, 24)
	st, _ := os.Stat(p)
	if read := sameScan(t, "first", p); read < st.Size() {
		t.Fatalf("the first scan read %d of %d bytes", read, st.Size())
	}
	limit := int64(scanBlock + scanKeep + scanBlock)
	if read := sameScan(t, "unchanged", p); read > limit {
		t.Fatalf("an unchanged file was scanned again: %d bytes", read)
	}
	appendRaw(t, p, `{"type":"user","uuid":"n1","message":{"role":"user","content":"<task-notification>`+"\n"+`<task-id>late</task-id>"`)
	sameScan(t, "partial line", p)
	appendRaw(t, p, "}}\n")
	sameScan(t, "line completed", p)
	for i := range 3 {
		appendLine(t, p, i)
		if read := sameScan(t, fmt.Sprintf("append %d", i), p); read > limit {
			t.Fatalf("append %d: scanned %d bytes", i, read)
		}
	}
	big := make([]byte, 0, 6<<20)
	for len(big) < 6<<20 {
		big = fmt.Appendf(big, `{"type":"assistant","uuid":"g%d","message":{"role":"assistant","content":[{"type":"text","text":"%0500d"}]}}`+"\n", len(big), 0)
	}
	appendRaw(t, p, string(big))
	sameScan(t, "grown past a block", p)
}

// What changed the file other than an append is scanned from the start.
func TestScanCacheInvalidates(t *testing.T) {
	resetScanCache(t)
	p := bigClaudeTranscript(t, 12)
	sameScan(t, "first", p)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	full := int64(len(data)) - scanBlock

	if err := os.Truncate(p, int64(len(data))-4096); err != nil {
		t.Fatal(err)
	}
	if read := sameScan(t, "shrunk", p); read < full {
		t.Fatalf("a shrunk file was not scanned again (%d bytes)", read)
	}

	if err := os.WriteFile(p+".new", append(append([]byte(nil), data...), data[:1<<20]...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	if read := sameScan(t, "replaced", p); read < full {
		t.Fatalf("a replaced file was not scanned again (%d bytes)", read)
	}

	edited := append([]byte(nil), data...)
	copy(edited[scanBlock-100:], "<task-notification>")
	fh, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.Write(append(edited, data[:1<<20]...)); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	if read := sameScan(t, "rewritten in place", p); read < full {
		t.Fatalf("a file rewritten in place was not scanned again (%d bytes)", read)
	}

	st, _ := os.Stat(p)
	now, _ := os.ReadFile(p)
	copy(now[len(now)-scanBlock-200:], "<task-notification>")
	if err := os.WriteFile(p, now, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, time.Now(), st.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if read := sameScan(t, "edited at the same size", p); read < full {
		t.Fatalf("a file edited at the same size was not scanned again (%d bytes)", read)
	}
}

// Pages of a File opened cold are the same with the scan cached as without, and its scan reads only the end.
func TestColdPageWithScanCache(t *testing.T) {
	resetScanCache(t)
	p := bigClaudeTranscript(t, 40)
	page := func() ([]any, Span) {
		f := NewFile(p)
		if _, _, err := f.RefreshSpan(); err != nil {
			t.Fatal(err)
		}
		items, more, span := f.PageTurns(0, 2, 200)
		older, _, _ := f.Page(items[0].Seq, 50)
		meta, err := json.Marshal(f.Meta())
		if err != nil {
			t.Fatal(err)
		}
		return []any{items, more, older, string(meta)}, span
	}
	page()
	appendLine(t, p, 1)
	before := scanRead.Load()
	got, gotSpan := page()
	if read := scanRead.Load() - before; read > 3*scanBlock {
		t.Fatalf("a cold page scanned %d bytes", read)
	}
	scanCache.mu.Lock()
	scanCache.entries = nil
	scanCache.mu.Unlock()
	want, wantSpan := page()
	if !reflect.DeepEqual(got, want) || gotSpan != wantSpan {
		t.Fatalf("a page read with the scan cached differs from a cold one: span %+v, want %+v", gotSpan, wantSpan)
	}
}

// Cold opens of one file running together while it grows give each what a cold scan of what it saw gives.
func TestScanCacheConcurrent(t *testing.T) {
	resetScanCache(t)
	p := bigClaudeTranscript(t, 12)
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 4 {
				f := NewFile(p)
				if _, _, err := f.RefreshSpan(); err != nil {
					t.Error(err)
					return
				}
				if items, _, _ := f.PageTurns(0, 2, 200); len(items) == 0 {
					t.Error("no items")
				}
			}
		}()
		if g%2 == 0 {
			appendLine(t, p, g)
		}
	}
	wg.Wait()
	sameScan(t, "after", p)
}

func TestScanCacheBounded(t *testing.T) {
	resetScanCache(t)
	now := time.Now()
	for i := range scanCacheFiles + 3 {
		scanEntryFor(fmt.Sprintf("/f%d", i), now.Add(time.Duration(i)*time.Second))
	}
	if n := len(scanCache.entries); n != scanCacheFiles {
		t.Fatalf("%d entries kept, want %d", n, scanCacheFiles)
	}
	if scanCache.entries["/f0"] != nil {
		t.Fatal("the least recently used entry stayed")
	}
	scanEntryFor("/late", now.Add(scanCacheIdle+time.Hour))
	if n := len(scanCache.entries); n != 1 {
		t.Fatalf("%d entries after the others were idle, want 1", n)
	}
}

// Rotating across 16 large (>2*scanBlock) transcripts must not evict cached scan
// checkpoints or trigger a second full cold rescan.
func TestScanCacheHandles16LargeFilesWithoutColdRescan(t *testing.T) {
	resetScanCache(t)
	const fileCount = 16
	payload := bigClaudeTranscriptBytes(9)
	dir := t.TempDir()
	paths := make([]string, fileCount)
	for i := range fileCount {
		p := filepath.Join(dir, fmt.Sprintf("transcript-%02d.jsonl", i))
		if err := os.WriteFile(p, payload, 0o600); err != nil {
			t.Fatal(err)
		}
		paths[i] = p
	}

	scanOnce := func(p string) (int64, int64) {
		t.Helper()
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		st, err := statOpenedTranscript(fh)
		if err != nil {
			t.Fatal(err)
		}
		before := scanRead.Load()
		if _, _, _, _, _, _, _, _, err := scanLinesCached(p, fh, st); err != nil {
			t.Fatal(err)
		}
		return scanRead.Load() - before, st.Size()
	}

	// Pass 1: populate scanCache for all 16 files with one cold scan each.
	for i, p := range paths {
		read, size := scanOnce(p)
		if read < size {
			t.Fatalf("cold pass file %d read %d of %d bytes", i, read, size)
		}
	}
	scanCache.mu.Lock()
	cachedCount := len(scanCache.entries)
	scanCache.mu.Unlock()
	if cachedCount != fileCount {
		t.Fatalf("cached %d files after cold pass, want %d", cachedCount, fileCount)
	}

	// Pass 2: rotate across all 16 unchanged files; each must reuse its cached
	// checkpoint and read only the tail block.
	tailLimit := int64(scanBlock + scanKeep)
	for i, p := range paths {
		read, size := scanOnce(p)
		if read > tailLimit {
			t.Fatalf("second pass file %d triggered cold rescan: read %d bytes (size %d, limit %d)", i, read, size, tailLimit)
		}
	}

	// Pass 3: append a line to each file and rotate again; still no cold rescan,
	// and the cached scan matches a cold scan byte-for-byte.
	for i, p := range paths {
		appendLine(t, p, i)
		read, size := scanOnce(p)
		if read > tailLimit {
			t.Fatalf("appended pass file %d triggered cold rescan: read %d bytes (size %d, limit %d)", i, read, size, tailLimit)
		}
	}
	if read := sameScan(t, "post-rotation parity", paths[0]); read > tailLimit {
		t.Fatalf("parity scan triggered cold rescan: read %d bytes (limit %d)", read, tailLimit)
	}
}

func TestScanBlocksBoundaryTaskIDsAndShortReadAt(t *testing.T) {
	t.Run("task_id_and_handback_spanning_block_boundary", func(t *testing.T) {
		resetScanCache(t)
		p := filepath.Join(t.TempDir(), "boundary.jsonl")
		header := `{"type":"user","uuid":"u0","message":{"role":"user","content":"start"}}` + "\n"
		// Place "<task-notification>" 10 bytes before scanBlock so "</task-id>" lands past the old 19-byte scanKeep.
		notifPrefix := `{"type":"user","uuid":"n1","message":{"role":"user","content":"`
		padLen := scanBlock - 10 - len(header) - len(notifPrefix)
		if padLen < 1 {
			t.Fatalf("unexpected padLen %d", padLen)
		}
		var buf bytes.Buffer
		buf.Grow(2*scanBlock + 4096)
		buf.WriteString(header)
		// Pad with a single valid-looking line so the notification starts right at scanBlock - 10.
		padLine := `{"type":"assistant","uuid":"pad","text":"` + strings.Repeat("a", padLen-len(`{"type":"assistant","uuid":"pad","text":""}`+"\n")) + `"}` + "\n"
		buf.WriteString(padLine)
		if buf.Len()+len(notifPrefix) != scanBlock-10 {
			t.Fatalf("setup offset = %d, want %d", buf.Len()+len(notifPrefix), scanBlock-10)
		}
		buf.WriteString(notifPrefix)
		// Write only through scanBlock+30 first so an undersized scanKeep would prematurely freeze block 0.
		notifTail := `<task-notification>\n<task-id>boundary-task-42</task-id>\n<status>completed</status>` + `"}}` + "\n"
		firstChunk := (scanBlock + 30) - buf.Len()
		if err := os.WriteFile(p, append(append([]byte(nil), buf.Bytes()...), notifTail[:firstChunk]...), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		st, err := statOpenedTranscript(fh)
		if err != nil {
			fh.Close()
			t.Fatal(err)
		}
		if _, _, _, _, _, _, _, _, err := scanLinesCached(p, fh, st); err != nil {
			fh.Close()
			t.Fatal(err)
		}
		fh.Close()

		// Complete the notification line and add a handback marker spanning the 2*scanBlock boundary.
		buf.WriteString(notifTail)
		handbackPrefix := `{"type":"user","uuid":"h1","origin":{"kind":"peer",`
		pad2Len := 2*scanBlock - 10 - buf.Len() - len(handbackPrefix)
		pad2Line := `{"type":"assistant","uuid":"pad2","text":"` + strings.Repeat("b", pad2Len-len(`{"type":"assistant","uuid":"pad2","text":""}`+"\n")) + `"}` + "\n"
		buf.WriteString(pad2Line)
		if buf.Len()+len(handbackPrefix) != 2*scanBlock-10 {
			t.Fatalf("setup offset2 = %d, want %d", buf.Len()+len(handbackPrefix), 2*scanBlock-10)
		}
		buf.WriteString(handbackPrefix + `"senderTaskId":"boundary-handback-99","body":"done"}}` + "\n")
		// Append the rest onto the same inode so any prematurely cached block 0 would be reused.
		appendRaw(t, p, string(buf.Bytes()[scanBlock+30:]))

		cached, cold, _ := scanBoth(t, p)
		if !reflect.DeepEqual(cached, cold) {
			t.Fatalf("cached scan differs from cold scan:\ncached=%+v\ncold=%+v", cached.Notif, cold.Notif)
		}
		var sawNotif, sawHandback bool
		for _, n := range cached.Notif {
			if n.id == "boundary-task-42" {
				sawNotif = true
			}
			if n.id == "boundary-handback-99" {
				sawHandback = true
			}
		}
		if !sawNotif || !sawHandback {
			t.Fatalf("lost boundary task IDs (notif=%v handback=%v): %+v", sawNotif, sawHandback, cached.Notif)
		}
	})

	t.Run("short_readat_does_not_scan_stale_buffer_bytes", func(t *testing.T) {
		resetScanCache(t)
		p := filepath.Join(t.TempDir(), "truncated.jsonl")
		// Build >1 block of short lines so block 0 fills buf with many newlines and markers.
		var buf bytes.Buffer
		line := `{"type":"user","uuid":"u","message":{"role":"user","content":"<task-notification>\n<task-id>old</task-id>"}}` + "\n"
		for buf.Len() < scanBlock+(256<<10) {
			buf.WriteString(line)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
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

		// Simulate concurrent truncation after stat and before ReadAt.
		const actualSize = int64(scanBlock + 512)
		if err := os.Truncate(p, actualSize); err != nil {
			t.Fatal(err)
		}

		starts, _, _, _, _, _, _, lastNL, err := scanLines(fh, staleStat.Size())
		if err != nil {
			t.Fatalf("scanLines error: %v", err)
		}
		if lastNL > actualSize {
			t.Fatalf("scanLines read stale buffer past EOF: lastNL=%d > actualSize=%d", lastNL, actualSize)
		}
		for i, off := range starts {
			if off >= actualSize {
				t.Fatalf("scanLines recorded bogus line start[%d]=%d >= actualSize=%d", i, off, actualSize)
			}
		}

		startsC, _, _, _, _, _, _, lastNLC, err := scanLinesCached(p, fh, staleStat)
		if err != nil {
			t.Fatalf("scanLinesCached error: %v", err)
		}
		if lastNLC > actualSize {
			t.Fatalf("scanLinesCached read stale buffer past EOF: lastNL=%d > actualSize=%d", lastNLC, actualSize)
		}
		if len(startsC) != len(starts) {
			t.Fatalf("scanLinesCached line count=%d, want %d", len(startsC), len(starts))
		}
		scanCache.mu.Lock()
		entry := scanCache.entries[p]
		scanCache.mu.Unlock()
		if entry != nil && entry.idx != nil {
			t.Fatalf("scanLinesCached cached truncated scan under stale stat size %d", entry.idx.size)
		}
	})

	t.Run("checksumAt_rejects_short_read", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "short.jsonl")
		if err := os.WriteFile(p, []byte("short file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := openTranscript(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		if _, ok := checksumAt(fh, scanBlock); ok {
			t.Fatal("checksumAt succeeded despite short EOF read past end of file")
		}
	})
}
