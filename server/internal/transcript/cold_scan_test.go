package transcript

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The cold prefix scan behind the user input index takes minutes on a transcript of a few GB, longer than a hub call
// waits (#28382). These tests stop a scan at a chosen line and check that the session's other reads do not wait for it,
// that a request cancelled meanwhile keeps the scan's progress, and that what it installs matches a read without
// interference: after an older page moved the parsed window during the scan, and after the file was replaced.

// coldScanWait bounds how long a read that must not wait for a held scan may take.
const coldScanWait = 3 * time.Second

// coldScanFixture writes a transcript with a branch in its oldest lines (u-gone answered, then u-keep sent from the
// same reply) and prompts turns after it, and returns its path. tag changes every prompt's text.
func coldScanFixture(t *testing.T, path, tag string, prompts int) string {
	t.Helper()
	pad := strings.Repeat("cold-scan-padding-", 8)
	var rows strings.Builder
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-root","message":{"role":"user","content":"Root `+tag+`"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-root","parentUuid":"u-root","message":{"role":"assistant","content":[{"type":"text","text":"Root reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-gone","parentUuid":"a-root","message":{"role":"user","content":"Old branch `+tag+`"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-gone","parentUuid":"u-gone","message":{"role":"assistant","content":[{"type":"text","text":"Old reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-keep","parentUuid":"a-root","message":{"role":"user","content":"New branch `+tag+`"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-keep","parentUuid":"u-keep","message":{"role":"assistant","content":[{"type":"text","text":"New reply."}]}}`)
	parent := "a-keep"
	for i := range prompts {
		u, a := fmt.Sprintf("u-%03d", i), fmt.Sprintf("a-%03d", i)
		fmt.Fprintf(&rows, `{"type":"user","uuid":%q,"parentUuid":%q,"message":{"role":"user","content":"Question %03d %s"}}`+"\n", u, parent, i, tag)
		fmt.Fprintf(&rows, `{"type":"assistant","uuid":%q,"parentUuid":%q,"message":{"role":"assistant","content":[{"type":"text","text":"Answer %03d %s"}]}}`+"\n", a, u, i, pad)
		parent = a
	}
	if err := os.WriteFile(path, []byte(rows.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// smallColdWindow makes the fixtures open cold: only their last lines parsed, the rest left to the cold scan.
func smallColdWindow(t *testing.T) {
	old := windowBytes
	windowBytes = 2048
	t.Cleanup(func() { windowBytes = old })
}

func openColdScanFixture(t *testing.T, path string) *File {
	t.Helper()
	// Each fixture expects its own cold scan to run; drop the on-disk projection an earlier File in this test saved.
	if store := diskStore(); store != nil {
		store.DeleteRecord("cold-projections", path)
	}
	f := NewFile(path)
	if _, err := f.Refresh(); err != nil || f.coldBase() <= 20 {
		t.Fatalf("cold fixture: base=%d err=%v", f.coldBase(), err)
	}
	return f
}

func (f *File) coldBase() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.base
}

// compactIndexOf is the compact index of path read by a File nobody else uses.
func compactIndexOf(t *testing.T, path string, highlights bool) proto.UserInputIndex {
	t.Helper()
	f := openColdScanFixture(t, path)
	var idx proto.UserInputIndex
	var err error
	if highlights {
		idx, err = f.CompactUserInputsWithHighlights(t.Context(), 0, nil, nil)
	} else {
		idx, err = f.CompactUserInputs(t.Context(), 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func sameIndex(t *testing.T, what string, got, want proto.UserInputIndex) {
	t.Helper()
	ids := func(idx proto.UserInputIndex) []string {
		var out []string
		for _, in := range idx.Inputs {
			out = append(out, fmt.Sprintf("%d:%s:%s", in.Seq, in.ID, in.Preview))
		}
		return out
	}
	if got.Total != want.Total || got.History != want.History || !slices.Equal(ids(got), ids(want)) {
		t.Fatalf("%s: got total=%d history=%q %v\nwant total=%d history=%q %v", what, got.Total, got.History, ids(got), want.Total, want.History, ids(want))
	}
}

// scanGate holds the first cold scan of a projection that reaches line at that line until release, and counts the visits of
// each line.
type scanGate struct {
	reached chan struct{}
	held    chan struct{}
	once    sync.Once
	free    sync.Once
	visits  sync.Map // seq -> *atomic.Int32
}

func holdColdScan(t *testing.T, highlights bool, line int) *scanGate {
	g := &scanGate{reached: make(chan struct{}), held: make(chan struct{})}
	hook := func(h bool, seq int) {
		if h != highlights {
			return
		}
		n, _ := g.visits.LoadOrStore(seq, new(atomic.Int32))
		n.(*atomic.Int32).Add(1)
		if seq != line {
			return
		}
		first := false
		g.once.Do(func() { first = true })
		if first {
			close(g.reached)
			<-g.held
		}
	}
	coldScanLineHook.Store(&hook)
	t.Cleanup(func() {
		g.release()
		coldScanLineHook.Store(nil)
	})
	return g
}

func (g *scanGate) release() { g.free.Do(func() { close(g.held) }) }

func (g *scanGate) waitReached(t *testing.T) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the cold scan never reached the held line")
	}
}

func (g *scanGate) visitsOf(seq int) int32 {
	n, ok := g.visits.Load(seq)
	if !ok {
		return 0
	}
	return n.(*atomic.Int32).Load()
}

// within fails the test when fn has not returned after d: it is waiting for the held scan.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s waited for the cold scan (still blocked after %v)", what, d)
	}
}

type indexResult struct {
	idx proto.UserInputIndex
	err error
}

func indexAsync(ctx context.Context, f *File, highlights bool) <-chan indexResult {
	out := make(chan indexResult, 1)
	go func() {
		var r indexResult
		if highlights {
			r.idx, r.err = f.CompactUserInputsWithHighlights(ctx, 0, nil, nil)
		} else {
			r.idx, r.err = f.CompactUserInputs(ctx, 0)
		}
		out <- r
	}()
	return out
}

func receive(t *testing.T, what string, ch <-chan indexResult) indexResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
		return indexResult{}
	}
}

func TestColdInputScanDoesNotHoldTheSessionsReads(t *testing.T) {
	smallColdWindow(t)
	path := coldScanFixture(t, filepath.Join(t.TempDir(), "held.jsonl"), "a", 60)
	want := compactIndexOf(t, path, false)

	f := openColdScanFixture(t, path)
	gate := holdColdScan(t, coldScanInputs, 3)
	index := indexAsync(context.Background(), f, false)
	gate.waitReached(t)

	// While the scan is held: the latest page, a catch-up, a refresh and the last seq answer at once.
	var latest []proto.Item
	within(t, coldScanWait, "the latest page", func() { latest, _, _ = f.PageTurns(0, 2, 2000) })
	if len(latest) == 0 {
		t.Fatal("the latest page is empty")
	}
	within(t, coldScanWait, "a catch-up read", func() { f.After(latest[0].Seq, 50) })
	var refreshErr error
	within(t, coldScanWait, "a refresh", func() { _, refreshErr = f.Refresh() })
	if refreshErr != nil {
		t.Fatalf("refresh: %v", refreshErr)
	}
	within(t, coldScanWait, "the last seq", func() { f.LastSeq() })

	gate.release()
	r := receive(t, "the index", index)
	if r.err != nil {
		t.Fatal(r.err)
	}
	sameIndex(t, "index after a held scan", r.idx, want)
}

func TestColdHighlightScanDoesNotHoldTheSessionsReads(t *testing.T) {
	smallColdWindow(t)
	path := coldScanFixture(t, filepath.Join(t.TempDir(), "held-highlights.jsonl"), "a", 60)
	want := compactIndexOf(t, path, true)

	f := openColdScanFixture(t, path)
	gate := holdColdScan(t, coldScanHighlights, 3)
	index := indexAsync(context.Background(), f, true)
	gate.waitReached(t)

	within(t, coldScanWait, "the latest page", func() { f.PageTurns(0, 2, 2000) })
	var refreshErr error
	within(t, coldScanWait, "a refresh", func() { _, refreshErr = f.Refresh() })
	if refreshErr != nil {
		t.Fatalf("refresh: %v", refreshErr)
	}

	gate.release()
	r := receive(t, "the highlights index", index)
	if r.err != nil {
		t.Fatal(r.err)
	}
	sameIndex(t, "highlights index after a held scan", r.idx, want)
	// The plain index then reuses the tree the highlights scan installed: the cold branch is listed once.
	if _, err := f.CompactUserInputs(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if bps := f.BranchPoints(); len(bps) != 1 || bps[0].RootUUID != "u-gone" {
		t.Fatalf("branch points: got %+v, want one rooted at u-gone", bps)
	}
}

func TestColdInputScanKeepsItsProgressWhenTheRequestIsCancelled(t *testing.T) {
	smallColdWindow(t)
	path := coldScanFixture(t, filepath.Join(t.TempDir(), "cancelled.jsonl"), "a", 60)
	want := compactIndexOf(t, path, false)

	f := openColdScanFixture(t, path)
	gate := holdColdScan(t, coldScanInputs, 3)
	ctx, cancel := context.WithCancel(context.Background())
	first := indexAsync(ctx, f, false)
	gate.waitReached(t)

	// The hub gives up on the request: it returns at once, without waiting for the scan.
	cancel()
	var r indexResult
	within(t, coldScanWait, "the cancelled index request", func() { r = <-first })
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled request: err=%v, want context.Canceled", r.err)
	}

	// The scan goes on from where it was: the next request gets the whole index, and no line was read twice.
	gate.release()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	r = receive(t, "the next index request", indexAsync(ctx2, f, false))
	if r.err != nil {
		t.Fatal(r.err)
	}
	sameIndex(t, "index after a cancelled request", r.idx, want)
	if n := gate.visitsOf(1); n != 1 {
		t.Fatalf("line 1 was read %d times, want once (the scan started over)", n)
	}
}

func TestColdInputScanInstallsRightAfterAnOlderPageMovedTheWindow(t *testing.T) {
	smallColdWindow(t)
	path := coldScanFixture(t, filepath.Join(t.TempDir(), "moved.jsonl"), "a", 60)
	want := compactIndexOf(t, path, false)
	ref := openColdScanFixture(t, path)
	wantAll, err := ref.UserInputs(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	f := openColdScanFixture(t, path)
	before := f.coldBase()
	gate := holdColdScan(t, coldScanInputs, 3)
	index := indexAsync(context.Background(), f, false)
	gate.waitReached(t)

	// Scrolling up while the scan is held parses older lines into the page cache: the window moves back.
	within(t, coldScanWait, "older pages", func() {
		page, _, _ := f.PageTurns(0, 2, 2000)
		for range 4 {
			if len(page) == 0 {
				break
			}
			page, _, _ = f.PageTurns(page[0].Seq, 2, 2000)
		}
	})
	if after := f.coldBase(); after >= before || after == 0 {
		t.Fatalf("older pages did not move the window: base %d -> %d", before, after)
	}

	gate.release()
	r := receive(t, "the index", index)
	if r.err != nil {
		t.Fatal(r.err)
	}
	sameIndex(t, "index after the window moved", r.idx, want)
	if bps := f.BranchPoints(); len(bps) != 1 || bps[0].RootUUID != "u-gone" {
		t.Fatalf("branch points: got %+v, want one rooted at u-gone (lines added to the tree twice?)", bps)
	}
	// Reading the rest of the file on top of the installed tree gives what a plain full read gives.
	all, err := f.UserInputs(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	sameIndex(t, "full index on top of the cold scan", all, wantAll)
}

func TestColdInputScanOfAReplacedFileIsNotInstalled(t *testing.T) {
	smallColdWindow(t)
	dir := t.TempDir()
	path := coldScanFixture(t, filepath.Join(dir, "replaced.jsonl"), "old", 60)

	f := openColdScanFixture(t, path)
	gate := holdColdScan(t, coldScanInputs, 3)
	index := indexAsync(context.Background(), f, false)
	gate.waitReached(t)

	// The transcript is replaced (a new file under the same name) while the scan of the old one is held. The old file is
	// moved aside first: Windows lets a file move while the held scan has it open (openTranscript shares delete), but
	// os.Rename (MoveFileEx) cannot replace a file anybody has open.
	next := coldScanFixture(t, filepath.Join(dir, "next.jsonl"), "new", 70)
	if err := os.Rename(path, filepath.Join(dir, "retired.jsonl")); err != nil {
		t.Fatalf("the held cold scan kept the transcript from moving: %v", err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	var refreshErr error
	within(t, coldScanWait, "the refresh that finds the file replaced", func() { _, refreshErr = f.Refresh() })
	if refreshErr != nil {
		t.Fatalf("refresh: %v", refreshErr)
	}
	want := compactIndexOf(t, path, false)

	gate.release()
	r := receive(t, "the index", index)
	if r.err != nil {
		t.Fatal(r.err)
	}
	// The File read the file again from the start, so its history names a later generation than a new File's.
	if gen := strings.Split(r.idx.History, "."); len(gen) < 3 || gen[2] != "1" {
		t.Fatalf("history %q: want the File's second generation", r.idx.History)
	}
	r.idx.History = want.History
	sameIndex(t, "index after the file was replaced", r.idx, want)
	if last := r.idx.Inputs[len(r.idx.Inputs)-1].ID; last != "u-069#0" {
		t.Fatalf("last input %q: want the new file's u-069#0", last)
	}
}
