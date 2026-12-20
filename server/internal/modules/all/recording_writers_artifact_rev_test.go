//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestMinutesArtifactsRevisionBumpPersists is the real-store counterpart of the
// writers-side bumpArtifactsRev boundary test: when the minutes start citing a
// shared artifact, storeMinutes moves PartArtifacts' revision through the
// writers-owned read-modify-write and the increment lands in artifacts.json.
// Tracking #34719 PR-B2-5g.
func TestMinutesArtifactsRevisionBumpPersists(t *testing.T) {
	model := &captureModel{reply: `{"title":"t","points":[{"text":"shared spec","artifact":1},{"text":"第一句","line":1}]}`}
	e := goldenEngine(t, model)
	ctx := context.Background()
	start := time.Date(2026, 12, 19, 14, 0, 0, 0, goldenZone)
	photoMeeting(t, e, recID, start)

	if _, _, err := e.ArtifactUpsert(recID, recordingwire.ArtifactUpsert{
		ID: "share:sh1", Kind: recordingwire.ArtifactDoc, Source: recordingwire.ArtifactSourceMagicShare,
		Title: "Spec", URL: "https://docs.example.test/docx/spec", Sharer: "Alice",
	}); err != nil {
		t.Fatalf("seed artifact: %v", err)
	}
	if rev := e.ArtifactsRev(recID); rev != 1 {
		t.Fatalf("seed artifacts rev = %d, want 1", rev)
	}

	if n := e.WriteMinutes(ctx, 2); n != 1 {
		t.Fatalf("wrote %d minutes rounds, want 1", n)
	}
	if rev := e.ArtifactsRev(recID); rev != 2 {
		t.Fatalf("after cited minutes artifacts rev = %d, want 2", rev)
	}

	raw, err := os.ReadFile(e.Store.Path(recordingwire.KindRecording, recID, "artifacts.json"))
	if err != nil {
		t.Fatalf("read artifacts.json: %v", err)
	}
	var book recordingwire.ArtifactBook
	if err := json.Unmarshal(raw, &book); err != nil {
		t.Fatalf("decode artifacts.json: %v", err)
	}
	if book.Rev != 2 || len(book.Artifacts) != 1 {
		t.Fatalf("persisted artifacts book rev=%d artifacts=%d, want rev 2 / 1", book.Rev, len(book.Artifacts))
	}
}
