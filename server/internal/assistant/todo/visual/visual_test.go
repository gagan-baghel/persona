package visual

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const validV14View = `{"model":{"progress":32},"display_mode":"inline","sections":[{"items":[{"type":"diagram","alt":"Verification progress","view_box":[0,0,120,40],"nodes":[{"kind":"rect","x":4,"y":4,"w":{"$expr":["get","progress"]},"h":12,"fill_color":"blue"},{"kind":"text","x":4,"y":32,"text":"Verified"}]}]}]}`

func TestValidateRequiresCheckedV14AndSummary(t *testing.T) {
	view, _, summary, err := validate(Input{View: assistantwire.UIV14ViewJSON(validV14View), Summary: "  Verified conclusion  "})
	if err != nil || summary != "Verified conclusion" || !wire.HasV14Features(&view) {
		t.Fatalf("valid v14 = %+v, %q, %v", view, summary, err)
	}
	for name, in := range map[string]Input{
		"summary":           {View: assistantwire.UIV14ViewJSON(validV14View)},
		"oversize":          {View: assistantwire.UIV14ViewJSON(`{"sections":[],"padding":"` + strings.Repeat("x", MaxViewBytes) + `"}`), Summary: "x"},
		"unsafe diagram":    {View: assistantwire.UIV14ViewJSON(strings.Replace(validV14View, `"h":12`, `"h":12,"d":"<script>alert(1)</script>"`, 1)), Summary: "x"},
		"unknown component": {View: assistantwire.UIV14ViewJSON(`{"sections":[{"items":[{"type":"not-real"}]}]}`), Summary: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := validate(in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestValidateRestrictsInertSingleCanvas(t *testing.T) {
	cases := map[string]struct{ raw, want string }{
		"raw html":     {`{"sections":[{"items":[{"type":"html","html":"<p>legacy</p>","height":200}]}]}`, "raw html"},
		"secret field": {`{"sections":[{"items":[{"type":"field","name":"password","label":"Password","kind":"secret"}]}]}`, "secrets"},
		"image ref":    {`{"sections":[{"items":[{"type":"image","src":{"ref":"ext-pic"},"alt":"Picture"}]}]}`, "not ref"},
		"row control":  {`{"sections":[{"items":[{"type":"row","key":"r","title":"Switch","control":{"kind":"switch","name":"enabled","action":{"id":"toggle"}}}]}]}`, "no controls"},
		"tile control": {`{"sections":[{"items":[{"type":"grid","tiles":[{"key":"t","title":"Switch","control":{"kind":"switch","name":"enabled","action":{"id":"toggle"}}}]}]}]}`, "no controls"},
		"pages":        {`{"sections":[],"pages":{"detail":{"sections":[]}}}`, "pages are not supported"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := wire.DecodeCheckedViewJSON([]byte(tc.raw)); err != nil {
				t.Fatalf("native fixture is invalid: %v", err)
			}
			_, _, _, err := validate(Input{View: assistantwire.UIV14ViewJSON(tc.raw), Summary: "fallback"})
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("canvas policy error = %v, want %q", err, tc.want)
			}
		})
	}
	localControls := `{"model":{"choice":1},"sections":[{"items":[{"type":"control_bar","kind":"pills","bind":"choice","label":"Choice","options":[{"label":"One","value":1},{"label":"Two","value":2}]}]}]}`
	if _, _, _, err := validate(Input{View: assistantwire.UIV14ViewJSON(localControls), Summary: "local controls"}); err != nil {
		t.Fatalf("client-local v14 control_bar should remain supported: %v", err)
	}
}

func TestProjectUsesLatestAvailableFreshness(t *testing.T) {
	source := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	view, _, _, err := validate(Input{View: assistantwire.UIV14ViewJSON(validV14View), Summary: "Verified"})
	if err != nil {
		t.Fatal(err)
	}
	row := db.TodoVisualRow{View: json.RawMessage(validV14View), Summary: "Verified", SourceRev: source, UpdatedAt: source}
	if got := project(row, &view, false, &source); got.Stale || got.Sensitivity != wire.ViewSensitivitySensitive {
		t.Fatalf("fresh projection = %+v", got)
	}
	later := source.Add(time.Minute)
	if got := project(row, &view, false, &source, &later); !got.Stale {
		t.Fatalf("stale projection = %+v", got)
	}
	row.SourceHash = testVisualHash("content")
	todo := assistantwire.TodoJourneyTodo{ID: "t", ContentHash: "content", UpdatedAt: source, PRStatus: &assistantwire.TodoJourneyPRStatus{CheckedAt: later}}
	got, err := Read(context.Background(), staticReadStore{row: row}, todo, true)
	if err != nil || got == nil || !got.Stale {
		t.Fatalf("latest PR freshness = %+v, %v", got, err)
	}
}

func TestProjectUsesObservedRevInsteadOfLegacyHighWater(t *testing.T) {
	observed := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	external := observed.Add(time.Hour)
	view, _, _, err := validate(Input{View: assistantwire.UIV14ViewJSON(validV14View), Summary: "Verified"})
	if err != nil {
		t.Fatal(err)
	}
	row := db.TodoVisualRow{View: json.RawMessage(validV14View), Summary: "Verified",
		SourceRev: external.Add(time.Hour), ObservedRev: observed, UpdatedAt: observed}
	if got := project(row, &view, false, &observed); got.Stale {
		t.Fatalf("rendered observation itself should be fresh: %+v", got)
	}
	if got := project(row, &view, false, &external); !got.Stale {
		t.Fatalf("legacy high-water masked newer external evidence: %+v", got)
	}
}

func TestReadComparesFullObservationHashBeyondMaximumTimestamp(t *testing.T) {
	base := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	prURL := "https://example.test/pr/observation-hash"
	todoRow := &db.TodoRow{ID: "t", CreatedAt: base, ExternalRun: &assistantwire.TodoExternalRun{
		Source: "workflow", RunID: "run-1", Status: "running", UpdatedAt: base.Add(12 * time.Hour),
	}}
	stage := func(state string, checkedAt time.Time) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"pr": prURL, "pr_status": map[string]any{
			"url": prURL, "state": state, "checked_at": checkedAt,
		}})
		return raw
	}
	snapshot := &db.TodoMaterialSnapshot{Todo: todoRow, Stage: stage("open", base.Add(10*time.Hour))}
	observation, err := snapshot.Observation()
	if err != nil {
		t.Fatal(err)
	}
	latest := base.Add(12 * time.Hour)
	row := db.TodoVisualRow{View: json.RawMessage(validV14View), Summary: "Verified", UpdatedAt: base,
		SourceRev: latest, ObservedRev: latest, SourceHash: snapshot.MaterialHash(),
		ObservationHash: db.TodoObservationHash(observation)}
	store := &snapshotReadStore{row: row, snapshot: snapshot}
	got, err := Read(context.Background(), store, assistantwire.TodoJourneyTodo{ID: "t"}, true)
	if err != nil || got == nil || got.Stale {
		t.Fatalf("initially matching observations should be fresh: %+v, %v", got, err)
	}

	// The PR merge's 11:00 timestamp is still older than the run's 12:00 high-water
	// mark, so only the full observation hash can detect this semantic change.
	store.snapshot = &db.TodoMaterialSnapshot{Todo: todoRow, Stage: stage("merged", base.Add(11*time.Hour))}
	got, err = Read(context.Background(), store, assistantwire.TodoJourneyTodo{ID: "t"}, true)
	if err != nil || got == nil || !got.Stale {
		t.Fatalf("PR state change hidden by a newer unrelated timestamp was not stale: %+v, %v", got, err)
	}
}

func TestReadIgnoresAgentActivityAndLifecycleClocks(t *testing.T) {
	source := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	row := db.TodoVisualRow{View: json.RawMessage(validV14View), Summary: "Verified", SourceRev: source, UpdatedAt: source,
		SourceHash: testVisualHash("content")}
	todo := assistantwire.TodoJourneyTodo{
		ID: "t", ContentHash: "content", UpdatedAt: source.Add(time.Hour),
		LastReviewedAt: source.Add(2 * time.Hour), ReviewCount: 3,
	}
	got, err := Read(context.Background(), staticReadStore{row: row}, todo, true)
	if err != nil || got == nil || got.Stale {
		t.Fatalf("relink/review marked the canvas stale: %+v, %v", got, err)
	}
	todo.ContentHash = "changed"
	got, err = Read(context.Background(), staticReadStore{row: row}, todo, true)
	if err != nil || got == nil || !got.Stale {
		t.Fatalf("material content edit did not mark the canvas stale: %+v, %v", got, err)
	}
	todo.ContentHash = ""
	got, err = Read(context.Background(), staticReadStore{row: row}, todo, true)
	if err != nil || got == nil || !got.Stale {
		t.Fatalf("missing content hash must fail closed: %+v, %v", got, err)
	}
}

func testVisualHash(todoHash string) string {
	return db.TodoVisualMaterialHash(todoHash, nil)
}

func TestPutAutomaticSourceRevDoesNotUseWallClockOrClamp(t *testing.T) {
	contentRev := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	storedRev := contentRev.Add(2 * time.Hour)
	store := &memoryPutStore{
		todo:   db.TodoRow{ID: "t", Title: "Current", UpdatedAt: storedRev},
		visual: db.TodoVisualRow{TodoID: "t", SourceRev: storedRev, Revision: 3}, found: true,
	}
	out, err := Put(context.Background(), store, "t", Input{
		View: assistantwire.UIV14ViewJSON(validV14View), Summary: "Still current", GeneratedBy: "agent-test",
	}, contentRev.Add(time.Hour))
	if err != nil || out == nil || out.Stale {
		t.Fatalf("automatic Put = %+v, %v", out, err)
	}
	if store.saved.ExpectedRevision == nil || *store.saved.ExpectedRevision != 3 {
		t.Fatalf("write did not CAS the loaded visual revision: %+v", store.saved.ExpectedRevision)
	}
	if store.saved.SourceHash == "" {
		t.Fatal("automatic Put did not save its material hash")
	}
}

func TestLegacyExplicitWriteIsNotCertifiedAgainstNewHash(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	store := &memoryPutStore{todo: db.TodoRow{ID: "t", Title: "Current", UpdatedAt: now.Add(-time.Hour)}}
	_, err := Put(context.Background(), store, "t", Input{
		View: assistantwire.UIV14ViewJSON(validV14View), Summary: "Late rendering", SourceRev: now.Add(-2 * time.Hour),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if store.saved.SourceHash != "" {
		t.Fatalf("legacy explicit write was certified: %+v", store.saved)
	}
}

func TestExpectedHashMismatchRejectsAgentWrite(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	store := &memoryPutStore{todo: db.TodoRow{ID: "t", Title: "Current", UpdatedAt: now.Add(-time.Hour)}}
	_, err := Put(context.Background(), store, "t", Input{
		View: assistantwire.UIV14ViewJSON(validV14View), Summary: "Stale Agent rendering", ExpectedHash: "different-snapshot",
	}, now)
	if !errors.Is(err, db.ErrTodoVisualSourceRevStale) {
		t.Fatalf("expected-hash mismatch error = %v", err)
	}
}

func TestReadAuxiliaryOmitsReadOrValidationFailure(t *testing.T) {
	for name, store := range map[string]ReadStore{
		"read failure":        failingReadStore{},
		"invalid stored view": staticReadStore{row: db.TodoVisualRow{View: json.RawMessage(`{"sections":[{"items":[{"type":"not-real"}]}]}`), Summary: "invalid", SourceRev: time.Now(), UpdatedAt: time.Now()}},
	} {
		t.Run(name, func(t *testing.T) {
			got := ReadAuxiliary(context.Background(), store, assistantwire.TodoJourneyTodo{ID: "facts-survive"}, true,
				func(string, ...any) {})
			if got != nil {
				t.Fatalf("auxiliary read = %+v", got)
			}
		})
	}
}

type failingReadStore struct{}

func (failingReadStore) GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error) {
	return db.TodoVisualRow{}, false, errors.New("sidecar read failed")
}

type staticReadStore struct{ row db.TodoVisualRow }

func (s staticReadStore) GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error) {
	return s.row, true, nil
}

type snapshotReadStore struct {
	row      db.TodoVisualRow
	snapshot *db.TodoMaterialSnapshot
}

func (s *snapshotReadStore) GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error) {
	return s.row, true, nil
}

func (s *snapshotReadStore) TodoMaterialSnapshot(context.Context, string) (*db.TodoMaterialSnapshot, error) {
	return s.snapshot, nil
}

type memoryPutStore struct {
	todo   db.TodoRow
	visual db.TodoVisualRow
	found  bool
	saved  db.TodoVisualRow
}

func (s *memoryPutStore) GetTodo(context.Context, string) (*db.TodoRow, error) { return &s.todo, nil }

func (s *memoryPutStore) UpsertTodoVisual(_ context.Context, row db.TodoVisualRow) error {
	s.saved = row
	return nil
}

func (s *memoryPutStore) GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error) {
	return s.visual, s.found, nil
}
