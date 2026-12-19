package uiplacementsadapt

// Property tests for the server-protected single-step grouped-adoption undo.
//
// The world is the same legal grouped adoption the named write fixture pins: a global header whose recommendation
// offers a newly adoptable entry. Each check varies the unknown members (which the preserving row must carry through
// adoption and restore) and the divergence scenario, then asserts:
//
//   - the adoption commits one marker bound to the exact pre-image bytes and the committed revision;
//   - the projection is gated on revision equality and never leaks the pre-image;
//   - the undo restores the pre-image semantically and byte-preserves unknown members, mints a fresh revision and
//     consumes the marker;
//   - any revision divergence, a missing marker or a replay is fail-closed revision_conflict + reread with no write;
//   - an ordinary edit from an old client that ignores the marker produces the same layout with or without a marker.
//
// No time-based coordination is involved, so the tests need no sleep.

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"pgregory.net/rapid"
)

// puTB is the subset of the testing surface both *testing.T and *rapid.T satisfy.
type puTB interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

const puOwnerJSON = `{"kind":"hub_public","hub_scope":"example-hub","manager_id":"layout-manager"}`

// puRecommendation is the canonical current recommendation used by the wire/write fixtures: the global header offers
// module/voice/open with a tools binding and pinned visibility.
const puRecommendationJSON = `{
  "digest":"current-recommendation",
  "baseline":[{
    "scope":"global","region_id":"core/conversation.header",
    "entries":[
      {"id":"core/conversation.tasks","binding":{"group":"work","hosts":["web","ios"]},"visibility":"more"},
      {"id":"core/conversation.find","binding":{"group":"tools","hosts":["web","ios"]},"visibility":"more"},
      {"id":"module/voice/open","binding":{"group":"tools","hosts":["web","ios"]},"visibility":"pinned"}
    ],
    "limit":3,"variant":"dense"
  }],
  "variant_choices":[{"scope":"global","region_id":"core/conversation.header","variants":["standard","padded"]}]
}`

func puRecommendation(t puTB) assistantwire.UIPlacementRecommendation {
	t.Helper()
	var rec assistantwire.UIPlacementRecommendation
	if err := json.Unmarshal([]byte(puRecommendationJSON), &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func puAdoptionPatch(revision string) assistantwire.UIPlacementPatch {
	return assistantwire.UIPlacementPatch{
		Owner:    arOwnerRef,
		Revision: assistantwire.UIPlacementRevision(revision),
		Operations: []assistantwire.UIPlacementOp{{
			Op:                   assistantwire.UIPlacementOpAdoptRecommendation,
			Revision:             assistantwire.UIPlacementRevision(revision),
			RecommendationDigest: "current-recommendation",
			Confirmed: []assistantwire.UIPlacementConfirmation{{
				Target: assistantwire.UIPlacementTarget{Scope: "global", RegionID: "core/conversation.header", ID: "module/voice/open"},
				Leaf:   assistantwire.UIPlacementLeafBinding,
			}},
		}},
	}
}

func puUndoPatch(revision string) assistantwire.UIPlacementPatch {
	return assistantwire.UIPlacementPatch{
		Owner:      arOwnerRef,
		Revision:   assistantwire.UIPlacementRevision(revision),
		Operations: []assistantwire.UIPlacementOp{{Op: assistantwire.UIPlacementOpUndoGroupedAdoption, Revision: assistantwire.UIPlacementRevision(revision)}},
	}
}

// puSeedMap is the pre-adoption row with declared fields. Unknown members are injected by the caller so the property
// can vary them.
func puSeedMap(t puTB) map[string]any {
	t.Helper()
	raw := `{
      "owner":` + puOwnerJSON + `,
      "revision":"layout-a",
      "baseline":[{
        "scope":"global","region_id":"core/conversation.header",
        "entries":[
          {"id":"core/conversation.tasks","binding":{"group":"work","hosts":["web","ios"]},"visibility":"pinned"},
          {"id":"core/conversation.find","binding":{"group":"tools","hosts":["web","ios"]},"visibility":"more"}
        ],
        "limit":2,"variant":"standard"
      }],
      "overrides":[{"scope":"global","region_id":"core/conversation.header","variant":"padded"}]
    }`
	var row map[string]any
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	return row
}

// puWithUnknown injects randomized undeclared members at every JSON depth the preserving layer must carry.
func puWithUnknown(t *rapid.T, row map[string]any) map[string]any {
	t.Helper()
	row["future_top"] = rapid.StringMatching(`[a-z0-9-]{3,10}`).Draw(t, "futureTop")
	row["future_count"] = rapid.IntRange(1, 999).Draw(t, "futureCount")
	baseline := row["baseline"].([]any)
	bucket := baseline[0].(map[string]any)
	bucket["future_bucket"] = rapid.StringMatching(`[a-z-]{3,10}`).Draw(t, "futureBucket")
	entries := bucket["entries"].([]any)
	tasks := entries[0].(map[string]any)
	tasks["future_entry"] = rapid.StringMatching(`[a-z-]{3,10}`).Draw(t, "futureEntry")
	binding := tasks["binding"].(map[string]any)
	binding["future_binding"] = rapid.Bool().Draw(t, "futureBinding")
	return row
}

func puJSON(t puTB, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func puDecode(t puTB, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		t.Fatal(err)
	}
	row, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("row is not an object: %T", value)
	}
	return row
}

func puMarker(t puTB, stored []byte) map[string]any {
	t.Helper()
	row := puDecode(t, stored)
	marker, ok := row["protected_undo"].(map[string]any)
	if !ok {
		t.Fatalf("stored row has no protected_undo marker: %s", stored)
	}
	return marker
}

// puAssertUnknownSurvives checks every injected undeclared member still has its value after a transformation.
func puAssertUnknownSurvives(t puTB, row map[string]any, want map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(row["future_top"], want["future_top"]) ||
		!reflect.DeepEqual(row["future_count"], want["future_count"]) {
		t.Fatalf("top-level unknown members lost: got %v/%v want %v/%v",
			row["future_top"], row["future_count"], want["future_top"], want["future_count"])
	}
	bucket := row["baseline"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(bucket["future_bucket"], want["future_bucket"]) {
		t.Fatalf("bucket unknown member lost: got %v want %v", bucket["future_bucket"], want["future_bucket"])
	}
	entries := bucket["entries"].([]any)
	tasks := entries[0].(map[string]any)
	if !reflect.DeepEqual(tasks["future_entry"], want["future_entry"]) {
		t.Fatalf("entry unknown member lost: got %v want %v", tasks["future_entry"], want["future_entry"])
	}
	binding := tasks["binding"].(map[string]any)
	if !reflect.DeepEqual(binding["future_binding"], want["future_binding"]) {
		t.Fatalf("binding unknown member lost: got %v want %v", binding["future_binding"], want["future_binding"])
	}
}

// TestRapidProtectedUndoAdoptionBindsExactPreImage checks the marker binding and projection gate on random unknown rows.
func TestRapidProtectedUndoAdoptionBindsExactPreImage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rec := puRecommendation(t)
		seedMap := puWithUnknown(t, puSeedMap(t))
		seed := puJSON(t, seedMap)
		seedDecoded := puDecode(t, seed)
		wantUnknown := map[string]any{
			"future_top":     seedDecoded["future_top"],
			"future_count":   seedDecoded["future_count"],
			"future_bucket":  seedDecoded["baseline"].([]any)[0].(map[string]any)["future_bucket"],
			"future_entry":   seedDecoded["baseline"].([]any)[0].(map[string]any)["entries"].([]any)[0].(map[string]any)["future_entry"],
			"future_binding": seedDecoded["baseline"].([]any)[0].(map[string]any)["entries"].([]any)[0].(map[string]any)["binding"].(map[string]any)["future_binding"],
		}

		adopted, err := Patch(Record{Stored: seed}, rec, puAdoptionPatch("layout-a"), "layout-b")
		if err != nil {
			t.Fatal(err)
		}
		if adopted.Rejection != nil {
			t.Fatalf("legal adoption rejected: %+v", adopted.Rejection)
		}
		if adopted.Stored == nil || adopted.Receipt == nil {
			t.Fatal("adoption returned no stored row or receipt")
		}

		// The marker binds the exact prior bytes and the post-commit revision.
		marker := puMarker(t, adopted.Stored)
		if marker["committed_revision"] != "layout-b" {
			t.Fatalf("committed_revision = %v", marker["committed_revision"])
		}
		prev := puDecode(t, puJSON(t, marker["previous"]))
		if !reflect.DeepEqual(prev, seedDecoded) {
			t.Fatal("marker previous image is not the exact pre-adoption row")
		}
		if scopes, _ := marker["scopes"].([]any); len(scopes) != 1 || scopes[0] != "global" {
			t.Fatalf("marker scopes = %v, want [global]", marker["scopes"])
		}

		// The receipt projection is present at the matching revision and carries only summary fields.
		if adopted.Receipt.ProtectedUndo == nil {
			t.Fatal("receipt missing protected_undo while revision matches")
		}
		if adopted.Receipt.ProtectedUndo.Revision != "layout-b" || len(adopted.Receipt.ProtectedUndo.Scopes) != 1 {
			t.Fatalf("bad receipt projection: %+v", adopted.Receipt.ProtectedUndo)
		}
		projected := ProtectedUndoProjection(mustDecodeRow(t, adopted.Stored))
		if projected == nil || projected.Revision != "layout-b" {
			t.Fatalf("storage projection = %+v", projected)
		}

		// Unknown members survive the preserving adoption merge.
		puAssertUnknownSurvives(t, puDecode(t, adopted.Stored), wantUnknown)

		// The projection disappears once the revision moves on, even if a stale marker remains in the row.
		stale := puDecode(t, adopted.Stored)
		stale["revision"] = "layout-c"
		staleRow := mustDecodeRow(t, puJSON(t, stale))
		if ProtectedUndoProjection(staleRow) != nil {
			t.Fatal("projection must hide a marker whose committed revision no longer matches")
		}
	})
}

func mustDecodeRow(t puTB, raw []byte) storedLayout {
	t.Helper()
	row, _, err := decodeRow(Record{Stored: raw})
	if err != nil {
		t.Fatal(err)
	}
	return row.Value()
}

// TestRapidProtectedUndoRoundTripRestoresPreImage runs adopt -> undo over randomized unknown rows and requires an
// exact semantic pre-image restore with a fresh revision and a consumed marker.
func TestRapidProtectedUndoRoundTripRestoresPreImage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rec := puRecommendation(t)
		seedMap := puWithUnknown(t, puSeedMap(t))
		seed := puJSON(t, seedMap)

		adopted, err := Patch(Record{Stored: seed}, rec, puAdoptionPatch("layout-a"), "layout-b")
		if err != nil || adopted.Rejection != nil {
			t.Fatalf("adoption failed: err=%v rejection=%+v", err, adopted.Rejection)
		}
		undone, err := Patch(adopted, rec, puUndoPatch("layout-b"), "layout-c")
		if err != nil {
			t.Fatal(err)
		}
		if undone.Rejection != nil {
			t.Fatalf("exact-match undo rejected: %+v", undone.Rejection)
		}
		if undone.Stored == nil || undone.Receipt == nil {
			t.Fatal("undo returned no row or receipt")
		}
		if undone.Receipt.ProtectedUndo != nil {
			t.Fatal("undo receipt must not advertise a consumed undo")
		}

		restored := puDecode(t, undone.Stored)
		if _, present := restored["protected_undo"]; present {
			t.Fatal("consumed marker still present after undo")
		}
		if restored["revision"] != "layout-c" {
			t.Fatalf("restored revision = %v, want layout-c", restored["revision"])
		}
		// Every pre-image member except the revision is restored exactly, including unknown members.
		want := puDecode(t, seed)
		want["revision"] = "layout-c"
		if !reflect.DeepEqual(restored, want) {
			t.Fatalf("undo did not restore the exact pre-image\nrestored=%s\nwant=%s", undone.Stored, puJSON(t, want))
		}
		if len(undone.Scopes) != 1 || undone.Scopes[0] != "global" {
			t.Fatalf("undo record scopes = %v, want [global]", undone.Scopes)
		}
	})
}

// TestRapidProtectedUndoConflictRejectsDivergence covers every fail-closed branch with reread.
func TestRapidProtectedUndoConflictRejectsDivergence(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rec := puRecommendation(t)
		seed := puJSON(t, puSeedMap(t))
		adopted, err := Patch(Record{Stored: seed}, rec, puAdoptionPatch("layout-a"), "layout-b")
		if err != nil || adopted.Rejection != nil {
			t.Fatalf("adoption failed: %v %+v", err, adopted.Rejection)
		}

		// Scenario 1: a concurrent ordinary edit advanced the revision and cleared the marker.
		edited, err := Patch(adopted, rec, puVisibilityPatch("layout-b", "pinned"), "layout-c")
		if err != nil || edited.Rejection != nil {
			t.Fatalf("ordinary edit failed: %v %+v", err, edited.Rejection)
		}
		conflict, err := Patch(edited, rec, puUndoPatch("layout-b"), "layout-d")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, conflict, "stale revision after ordinary edit")
		if conflict.Stored != nil || conflict.Receipt != nil {
			t.Fatal("conflict must return no write candidate")
		}

		// Scenario 2: the op revision matches current but the marker's committed revision drifted (e.g. an audit
		// restore rebound the row without touching the marker). The binding guard must still refuse.
		drifted := puDecode(t, adopted.Stored)
		drifted["revision"] = "layout-c"
		driftedRaw := puJSON(t, drifted)
		conflict2, err := Patch(Record{Stored: driftedRaw}, rec, puUndoPatch("layout-c"), "layout-d")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, conflict2, "committed revision drift")

		// Scenario 3: no marker at all (a row from a client that never adopted).
		noMarker := puDecode(t, adopted.Stored)
		delete(noMarker, "protected_undo")
		conflict3, err := Patch(Record{Stored: puJSON(t, noMarker)}, rec, puUndoPatch("layout-b"), "layout-c")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, conflict3, "missing marker")

		// Scenario 4: the op revision itself is stale even though the row and marker still match.
		conflict4, err := Patch(adopted, rec, puUndoPatch("layout-a"), "layout-c")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, conflict4, "stale op revision")
	})
}

func puAssertConflict(t puTB, result Record, what string) {
	t.Helper()
	if result.Rejection == nil {
		t.Fatalf("%s: expected conflict rejection", what)
	}
	if result.Rejection.Code != assistantwire.UIPlacementRejectCodeRevisionConflict || !result.Rejection.Reread {
		t.Fatalf("%s: rejection = %+v, want revision_conflict+reread", what, result.Rejection)
	}
}

// TestRapidProtectedUndoReplayAfterConsumeRejected ensures the single-use record cannot be replayed.
func TestRapidProtectedUndoReplayAfterConsumeRejected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rec := puRecommendation(t)
		seed := puJSON(t, puSeedMap(t))
		adopted, err := Patch(Record{Stored: seed}, rec, puAdoptionPatch("layout-a"), "layout-b")
		if err != nil || adopted.Rejection != nil {
			t.Fatalf("adoption failed: %v", err)
		}
		undone, err := Patch(adopted, rec, puUndoPatch("layout-b"), "layout-c")
		if err != nil || undone.Rejection != nil {
			t.Fatalf("undo failed: %v %+v", err, undone.Rejection)
		}
		// Replay the exact same op against the consumed row (current revision is now layout-c).
		replay, err := Patch(undone, rec, puUndoPatch("layout-b"), "layout-d")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, replay, "replayed undo")
		// A retry carrying the new current revision still fails because the marker is gone.
		retry, err := Patch(undone, rec, puUndoPatch("layout-c"), "layout-d")
		if err != nil {
			t.Fatal(err)
		}
		puAssertConflict(t, retry, "retry after consume")
	})
}

// TestRapidProtectedUndoOldClientEditEquivalence proves an old client's ordinary edit is unaffected by the marker:
// the same edit on a marked row and on the identical row without a marker yields the same layout, and both clear the
// marker. It also checks an old typed reader ignores the unknown projection field.
func TestRapidProtectedUndoOldClientEditEquivalence(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rec := puRecommendation(t)
		seed := puJSON(t, puSeedMap(t))
		adopted, err := Patch(Record{Stored: seed}, rec, puAdoptionPatch("layout-a"), "layout-b")
		if err != nil || adopted.Rejection != nil {
			t.Fatalf("adoption failed: %v", err)
		}
		unmarkedMap := puDecode(t, adopted.Stored)
		delete(unmarkedMap, "protected_undo")
		unmarked := Record{Stored: puJSON(t, unmarkedMap)}

		op := puVisibilityPatch("layout-b", rapid.SampledFrom([]assistantwire.UIPlacementVisibility{
			assistantwire.UIPlacementVisibilityPinned, assistantwire.UIPlacementVisibilityMore, assistantwire.UIPlacementVisibilityHidden,
		}).Draw(t, "visibility"))
		fromMarked, err := Patch(adopted, rec, op, "layout-c")
		if err != nil || fromMarked.Rejection != nil {
			t.Fatalf("edit on marked row failed: %v %+v", err, fromMarked.Rejection)
		}
		fromClean, err := Patch(unmarked, rec, op, "layout-c")
		if err != nil || fromClean.Rejection != nil {
			t.Fatalf("edit on clean row failed: %v %+v", err, fromClean.Rejection)
		}
		if !reflect.DeepEqual(fromMarked.Receipt.Layout, fromClean.Receipt.Layout) {
			t.Fatalf("marker changed ordinary-edit layout:\nmarked=%+v\nclean =%+v",
				fromMarked.Receipt.Layout, fromClean.Receipt.Layout)
		}
		if _, ok := puDecode(t, fromMarked.Stored)["protected_undo"]; ok {
			t.Fatal("ordinary edit did not clear the marker")
		}

		// An old reader whose state struct lacks ProtectedUndo decodes the new projection JSON without error.
		state, err := Read(adopted, rec)
		if err != nil {
			t.Fatal(err)
		}
		stateJSON := puJSON(t, state)
		var oldReader struct {
			Layout assistantwire.UIPlacementLayout `json:"layout"`
		}
		if err := json.Unmarshal(stateJSON, &oldReader); err != nil {
			t.Fatalf("old reader could not ignore protected_undo: %v", err)
		}
		if oldReader.Layout.Revision != "layout-b" {
			t.Fatalf("old reader layout revision = %q", oldReader.Layout.Revision)
		}
	})
}

func puVisibilityPatch(revision string, visibility assistantwire.UIPlacementVisibility) assistantwire.UIPlacementPatch {
	return assistantwire.UIPlacementPatch{
		Owner:      arOwnerRef,
		Revision:   assistantwire.UIPlacementRevision(revision),
		Operations: []assistantwire.UIPlacementOp{{Op: assistantwire.UIPlacementOpSetVisibility, Visibility: visibility, Target: &assistantwire.UIPlacementTarget{Scope: "global", RegionID: "core/conversation.header", ID: "core/conversation.find"}}},
	}
}
