package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestNavigationColdHighlightsThenInputsPreservesUnansweredSiblingBranch(t *testing.T) {
	old := windowBytes
	windowBytes = 512
	t.Cleanup(func() { windowBytes = old })

	path := filepath.Join(t.TempDir(), "esc-retry.jsonl")
	var rows strings.Builder
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-root","message":{"role":"user","content":"Initial question"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-root","parentUuid":"u-root","message":{"role":"assistant","content":[{"type":"text","text":"Initial reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-cancelled","parentUuid":"a-root","message":{"role":"user","content":"Cancelled before reply"}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-retry","parentUuid":"a-root","message":{"role":"user","content":"Retried question"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-retry","parentUuid":"u-retry","message":{"role":"assistant","content":[{"type":"text","text":"Retried reply."}]}}`)
	for i := 0; i < 80; i++ {
		fmt.Fprintln(&rows, `{"type":"unknown","text":"`+strings.Repeat("filler ", 30)+`"}`)
	}
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-tail","parentUuid":"a-retry","message":{"role":"user","content":"Tail question"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-tail","parentUuid":"u-tail","message":{"role":"assistant","content":[{"type":"text","text":"Tail reply."}]}}`)
	if err := os.WriteFile(path, []byte(rows.String()), 0600); err != nil {
		t.Fatal(err)
	}

	openCold := func() *File {
		f := NewFile(path)
		if _, err := f.Refresh(); err != nil || f.base <= 5 {
			t.Fatalf("cold fixture: base=%d err=%v", f.base, err)
		}
		return f
	}

	ref := openCold()
	wantInputs, err := ref.UserInputs(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	f := openCold()
	hl, err := f.CompactUserInputsWithHighlights(t.Context(), 0, nil, nil)
	if err != nil {
		t.Fatalf("CompactUserInputsWithHighlights: %v", err)
	}
	if hl.History != wantInputs.History || hl.Total != 4 {
		t.Fatalf("highlights index: got total=%d history=%q, want total=4 history=%q", hl.Total, hl.History, wantInputs.History)
	}

	compact, err := f.CompactUserInputs(t.Context(), 0)
	if err != nil {
		t.Fatalf("CompactUserInputs after highlights: %v", err)
	}
	if compact.History != wantInputs.History || compact.Total != 4 {
		t.Fatalf("compact index after highlights: got total=%d history=%q, want total=4 history=%q", compact.Total, compact.History, wantInputs.History)
	}

	previews, err := f.InputPreviews(t.Context(), proto.InputPreviewRequest{
		Positions: []proto.UserInputRef{{ID: "u-retry#0", Seq: 4}, {ID: "u-tail#0", Seq: 86}},
	})
	if err != nil {
		t.Fatalf("InputPreviews: %v", err)
	}
	if len(previews.Inputs) != 2 || previews.History != wantInputs.History {
		t.Fatalf("previews after highlights: got %+v, want 2 inputs with history %q", previews, wantInputs.History)
	}

	win, err := f.ItemsWindow(t.Context(), proto.ItemsWindowRequest{FromSeq: 4, ThroughSeq: 5})
	if err != nil {
		t.Fatalf("ItemsWindow: %v", err)
	}
	if len(win.Items) != 2 || win.Items[0].ID != "u-retry#0" || win.Items[1].ID != "a-retry#0" {
		t.Fatalf("ItemsWindow after highlights: got %+v, want u-retry#0 and a-retry#0", win.Items)
	}

	page, _, span := f.Page(0, 10)
	if span.History != wantInputs.History {
		t.Fatalf("Page span history=%q, want %q", span.History, wantInputs.History)
	}
	if !slices.ContainsFunc(page, func(it proto.Item) bool { return it.ID == "u-tail#0" }) ||
		!slices.ContainsFunc(page, func(it proto.Item) bool { return it.ID == "a-tail#0" }) {
		t.Fatalf("Page lost active tail items after highlights + navigation: %+v", page)
	}
	if bps := f.BranchPoints(); len(bps) != 0 {
		t.Fatalf("BranchPoints after highlights + navigation: got %+v, want none", bps)
	}
}

func TestNavigationColdHighlightsThenInputsDoesNotDuplicateBranchPoints(t *testing.T) {
	old := windowBytes
	windowBytes = 512
	t.Cleanup(func() { windowBytes = old })

	path := filepath.Join(t.TempDir(), "branch-points.jsonl")
	var rows strings.Builder
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-root","message":{"role":"user","content":"Root"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-root","parentUuid":"u-root","message":{"role":"assistant","content":[{"type":"text","text":"Root reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-gone","parentUuid":"a-root","message":{"role":"user","content":"Old branch"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-gone","parentUuid":"u-gone","message":{"role":"assistant","content":[{"type":"text","text":"Old reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-keep","parentUuid":"a-root","message":{"role":"user","content":"New branch"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-keep","parentUuid":"u-keep","message":{"role":"assistant","content":[{"type":"text","text":"New reply."}]}}`)
	for i := 0; i < 80; i++ {
		fmt.Fprintln(&rows, `{"type":"unknown","text":"`+strings.Repeat("filler ", 30)+`"}`)
	}
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-tail","parentUuid":"a-keep","message":{"role":"user","content":"Tail"}}`)
	if err := os.WriteFile(path, []byte(rows.String()), 0600); err != nil {
		t.Fatal(err)
	}

	f := NewFile(path)
	if _, err := f.Refresh(); err != nil || f.base <= 6 {
		t.Fatalf("cold fixture: base=%d err=%v", f.base, err)
	}
	if _, err := f.CompactUserInputsWithHighlights(t.Context(), 0, nil, nil); err != nil {
		t.Fatalf("CompactUserInputsWithHighlights: %v", err)
	}
	if _, err := f.CompactUserInputs(t.Context(), 0); err != nil {
		t.Fatalf("CompactUserInputs: %v", err)
	}
	bps := f.BranchPoints()
	if len(bps) != 1 || bps[0].RootUUID != "u-gone" {
		t.Fatalf("BranchPoints duplicated or wrong: got %+v, want single root u-gone", bps)
	}
}

func TestNavigationColdInputStructurePreservesCompactBoundary(t *testing.T) {
	old := windowBytes
	windowBytes = 512
	t.Cleanup(func() { windowBytes = old })

	path := filepath.Join(t.TempDir(), "compact-boundary.jsonl")
	var rows strings.Builder
	fmt.Fprintln(&rows, `{"type":"system","subtype":"compact_boundary","uuid":"cb-1","parentUuid":"","timestamp":"2026-01-01T00:00:01Z","content":"Conversation compacted"}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-old","parentUuid":"cb-1","message":{"role":"user","content":"Post-compact old"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-old","parentUuid":"u-old","message":{"role":"assistant","content":[{"type":"text","text":"Old reply."}]}}`)
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-new","parentUuid":"cb-1","message":{"role":"user","content":"Post-compact new"}}`)
	fmt.Fprintln(&rows, `{"type":"assistant","uuid":"a-new","parentUuid":"u-new","message":{"role":"assistant","content":[{"type":"text","text":"New reply."}]}}`)
	for i := 0; i < 80; i++ {
		fmt.Fprintln(&rows, `{"type":"unknown","text":"`+strings.Repeat("filler ", 30)+`"}`)
	}
	fmt.Fprintln(&rows, `{"type":"user","uuid":"u-tail","parentUuid":"a-new","message":{"role":"user","content":"Tail"}}`)
	if err := os.WriteFile(path, []byte(rows.String()), 0600); err != nil {
		t.Fatal(err)
	}

	f := NewFile(path)
	if _, err := f.Refresh(); err != nil || f.base <= 5 {
		t.Fatalf("cold fixture: base=%d err=%v", f.base, err)
	}
	if _, err := f.CompactUserInputs(t.Context(), 0); err != nil {
		t.Fatalf("CompactUserInputs: %v", err)
	}
	bps := f.BranchPoints()
	if len(bps) != 1 || bps[0].RootUUID != "u-old" || bps[0].AnchorUUID != "cb-1" {
		t.Fatalf("BranchPoints after cold input scan: got %+v, want AnchorUUID=cb-1", bps)
	}
}
