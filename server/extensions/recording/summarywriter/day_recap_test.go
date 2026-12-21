package summarywriter_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	sw "github.com/nwverse/persona/server/extensions/recording/summarywriter"
)

func seedEnglishDay(t *testing.T, st *fakeStore, id string, textRev int, segments []map[string]any) {
	t.Helper()
	start := time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)
	meta := map[string]any{
		"id": id, "name": "All-day recording 2026-11-11", "revision": float64(1),
		"started_at": start.Format(time.RFC3339Nano), "duration": 3600.0,
		"language": "en-US", "device": "phone", "complete": true,
		"segments": len(segments), "chars": 200, "kind": "day", "day": "2026-11-11",
		"tz": "UTC", "part": 1, "next": len(segments) + 1, "base": 1, "text_rev": textRev,
		"updated": fixedNow.Format(time.RFC3339Nano),
	}
	rawMeta, _ := json.MarshalIndent(meta, "", "  ")
	rawSegs, _ := json.MarshalIndent(segments, "", "  ")
	if _, err := st.Commit(context.Background(), kbdoc.Commit{
		DomainID:     kbdoc.DomainID(id),
		BaseRevision: 0,
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocMeta, Content: append(rawMeta, '\n')},
			{Kind: kbdoc.DocSegments, Content: append(rawSegs, '\n')},
		},
	}); err != nil {
		t.Fatalf("seed day: %v", err)
	}
}

func TestWriteDayRecapsAdvancesRecapNotedTextAndSkipsUnchangedRound(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	model := newFakeModel()

	const chunkNote = `{
  "summary": "Reviewed export limit",
  "entries": [{"from_line":1,"to_line":2,"kind":"meeting","title":"Export review",
    "points":[{"text":"Keep the 4 MB export limit for now","line":1,"who":"Ada"}]}],
  "actions": [{"who":"Bo","what":"Add regression test","by":"Friday","due_date":"2026-11-13","line":2}]
}`
	const mergeAnswer = `{
  "summary": "Reviewed the export limit and assigned regression tests.",
  "timeline": [{"from_line":1,"to_line":2,"kind":"meeting","title":"Export review","meeting":0,
    "points":[{"text":"Keep the 4 MB export limit for now","line":1,"who":"Ada"}]}],
  "actions": [{"who":"Bo","what":"Add regression test","by":"Friday","due_date":"2026-11-13","line":2}]
}`

	model.setResponse(sw.PurposeCompress, chunkNote)
	model.setResponse(sw.PurposeCompress, mergeAnswer)
	svc := newTestService(t, st, model, nil)

	const id = "00000000-0000-4000-8000-000000000021"
	segs := []map[string]any{
		{"start": 0, "end": 60, "text": "Ada suggested keeping the 4 MB export limit for now", "n": 1},
		{"start": 60, "end": 120, "text": "Bo will add regression tests before Friday", "n": 2},
	}
	seedEnglishDay(t, st, id, 1, segs)

	n, err := svc.WriteDayRecaps(ctx, 5)
	if err != nil {
		t.Fatalf("first WriteDayRecaps: %v", err)
	}
	if n != 1 {
		t.Fatalf("first WriteDayRecaps wrote %d, want 1", n)
	}
	meta := st.meta(kbdoc.DomainID(id))
	if got, _ := meta["recap_text"].(float64); got != 1 {
		t.Fatalf("recap_text = %v, want 1", meta["recap_text"])
	}
	if got, _ := meta["recap_noted_text"].(float64); got != 1 {
		t.Fatalf("recap_noted_text = %v, want 1", meta["recap_noted_text"])
	}
	callsAfterFirst := len(model.Calls())

	// A second round with no new transcript text must be a no-op and must not
	// invoke the model again or bump recap_version.
	model.setResponse(sw.PurposeCompress, chunkNote)
	model.setResponse(sw.PurposeCompress, mergeAnswer)
	n, err = svc.WriteDayRecaps(ctx, 5)
	if err != nil {
		t.Fatalf("second WriteDayRecaps: %v", err)
	}
	if n != 0 {
		t.Fatalf("second WriteDayRecaps wrote %d on unchanged text_rev, want 0", n)
	}
	if got := len(model.Calls()); got != callsAfterFirst {
		t.Fatalf("model calls after unchanged round = %d, want %d", got, callsAfterFirst)
	}
	meta = st.meta(kbdoc.DomainID(id))
	if got, _ := meta["recap_version"].(float64); got != 1 {
		t.Fatalf("recap_version after unchanged round = %v, want 1", meta["recap_version"])
	}

	// Advancing text_rev must schedule one fresh recap and advance recap_noted_text.
	meta["text_rev"] = float64(2)
	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := st.ReadSnapshot(ctx, kbdoc.DomainID(id))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if _, err := st.Commit(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(id),
		BaseRevision: snap.Revision,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeta, Content: append(rawMeta, '\n')}},
	}); err != nil {
		t.Fatalf("bump text_rev: %v", err)
	}

	n, err = svc.WriteDayRecaps(ctx, 5)
	if err != nil {
		t.Fatalf("third WriteDayRecaps: %v", err)
	}
	if n != 1 {
		t.Fatalf("third WriteDayRecaps wrote %d after text_rev bump, want 1", n)
	}
	meta = st.meta(kbdoc.DomainID(id))
	if got, _ := meta["recap_noted_text"].(float64); got != 2 {
		t.Fatalf("recap_noted_text after text_rev bump = %v, want 2", meta["recap_noted_text"])
	}
	if got, _ := meta["recap_version"].(float64); got != 2 {
		t.Fatalf("recap_version after text_rev bump = %v, want 2", meta["recap_version"])
	}
}
