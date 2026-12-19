package visual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/visualanswers"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const MaxViewBytes = 32 * 1024

var (
	ErrInvalid          = errors.New("invalid todo visual")
	ErrStoreUnavailable = errors.New("todo visual storage unavailable")
)

// Input is the Agent-facing write helper's payload. Generate View with persona-views Skill v3.5;
// refresh after meaningful progress or verification, rather than on every turn. SourceRev defaults
// to the latest available to-do freshness. Summary is the required plain-text conclusion.
type Input = assistantwire.TodoVisualInput

type Store interface {
	GetTodo(context.Context, string) (*db.TodoRow, error)
	UpsertTodoVisual(context.Context, db.TodoVisualRow) error
}

type ReadStore interface {
	GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error)
}

func validate(in Input) (wire.View, json.RawMessage, string, error) {
	if len(in.View) == 0 || len(in.View) > MaxViewBytes {
		return wire.View{}, nil, "", fmt.Errorf("%w: view must be 1..%d bytes", ErrInvalid, MaxViewBytes)
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return wire.View{}, nil, "", fmt.Errorf("%w: summary is required", ErrInvalid)
	}
	view, err := wire.DecodeCheckedViewJSON(in.View)
	if err != nil {
		return wire.View{}, nil, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(view.Pages) > 0 {
		return wire.View{}, nil, "", fmt.Errorf("%w: pages are not supported in the single todo canvas", ErrInvalid)
	}
	for i, section := range view.Sections {
		for j, item := range section.Items {
			if item.Type == "html" {
				return wire.View{}, nil, "", fmt.Errorf("%w: sections[%d].items[%d]: raw html is not supported", ErrInvalid, i, j)
			}
		}
	}
	checked := view
	checked.Fallback = summary
	if err := wire.CheckAssistantView(&checked); err != nil {
		return wire.View{}, nil, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return view, json.RawMessage(in.View), summary, nil
}

// Put is the internal Agent helper behind PUT /todos/{id}/visual. It validates the native UI v14
// JSON, classifies sensitivity fail-closed, requires the text fallback, and upserts only todo_visuals.
func Put(ctx context.Context, store Store, todoID string, in Input, now time.Time, observed ...time.Time) (*assistantwire.TodoAdaptiveVisual, error) {
	view, raw, summary, err := validate(in)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, ErrStoreUnavailable
	}
	// Read the visual revision before the material snapshot. A competing write that lands
	// after this read makes the CAS fail instead of being overwritten by this older writer.
	var expectedRevision *int64
	if previous, ok := store.(interface {
		GetTodoVisual(context.Context, string) (db.TodoVisualRow, bool, error)
	}); ok {
		existing, found, readErr := previous.GetTodoVisual(ctx, strings.TrimSpace(todoID))
		if readErr != nil {
			return nil, readErr
		}
		rev := int64(-1)
		if found {
			rev = existing.Revision
		}
		expectedRevision = &rev
	}
	var todo *db.TodoRow
	var contentHash, observationHash string
	var observationTimes []time.Time
	snapshotLoaded := false
	if snapshots, ok := store.(interface {
		TodoMaterialSnapshot(context.Context, string) (*db.TodoMaterialSnapshot, error)
	}); ok {
		snapshot, snapshotErr := snapshots.TodoMaterialSnapshot(ctx, strings.TrimSpace(todoID))
		if snapshotErr != nil {
			return nil, snapshotErr
		}
		if snapshot == nil || snapshot.Todo == nil {
			return nil, db.ErrTodoNotFound
		}
		snapshotLoaded = true
		todo = snapshot.Todo
		contentHash = snapshot.MaterialHash()
		observation, observationErr := snapshot.Observation()
		if observationErr != nil {
			return nil, observationErr
		}
		observationHash = db.TodoObservationHash(observation)
		observationTimes = observation.FreshnessTimes()
	} else {
		todo, err = store.GetTodo(ctx, strings.TrimSpace(todoID))
		if err != nil {
			return nil, err
		}
		if todo == nil {
			return nil, db.ErrTodoNotFound
		}
		contentHash, err = currentContentHash(ctx, store, todo.ID, db.TodoMaterialHash(todo))
		if err != nil {
			return nil, err
		}
	}
	if in.ExpectedHash != "" && in.ExpectedHash != db.TodoVisualRevision(contentHash, observationHash) {
		return nil, fmt.Errorf("%w: todo material changed since the Agent read it (including external observations)", db.ErrTodoVisualSourceRevStale)
	}
	certifiedHash := contentHash
	certifiedObservationHash := observationHash
	if in.ExpectedHash == "" && !in.SourceRev.IsZero() {
		// A legacy explicit writer cannot prove which material snapshot it rendered.
		// Preserve its view but do not certify it against the newly read hash.
		certifiedHash = ""
		certifiedObservationHash = ""
	}
	now = now.UTC()
	freshness := []*time.Time{}
	if snapshotLoaded {
		for i := range observationTimes {
			freshness = append(freshness, &observationTimes[i])
		}
	} else {
		freshness = append(freshness, externalRunTime(todo))
		for i := range observed {
			freshness = append(freshness, &observed[i])
		}
	}
	sourceRev := in.SourceRev.UTC()
	if sourceRev.IsZero() {
		// Content changes are carried by source_hash. source_rev only orders external
		// observations; wall-clock "now" here could hide a later-observed older PR/run.
		sourceRev = latestFreshness(append(freshness, &todo.CreatedAt)...)
	} else if !now.IsZero() && sourceRev.After(now) {
		return nil, fmt.Errorf("%w: source_rev cannot be in the future", ErrInvalid)
	}
	generatedBy := strings.TrimSpace(in.GeneratedBy)
	if generatedBy == "" {
		generatedBy = "agent"
	}
	conversation := strings.TrimSpace(stringValue(in.SourceConversationID))
	row := db.TodoVisualRow{TodoID: todo.ID, View: raw, Summary: summary, SourceRev: sourceRev, ObservedRev: sourceRev,
		SourceHash: certifiedHash, ObservationHash: certifiedObservationHash, ExpectedRevision: expectedRevision,
		GeneratedBy: generatedBy, UpdatedAt: now}
	if conversation != "" {
		row.SourceConversationID = &conversation
	}
	if err := store.UpsertTodoVisual(ctx, row); err != nil {
		if errors.Is(err, db.ErrInvalidTodoVisual) {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return nil, err
	}
	return project(row, &view, certifiedHash == "", freshness...), nil
}

// ReadAuxiliary logs and omits an unavailable or invalid generated visual without failing deterministic journey facts.
func ReadAuxiliary(ctx context.Context, base any, todo assistantwire.TodoJourneyTodo, include bool, logf func(string, ...any)) *assistantwire.TodoAdaptiveVisual {
	out, err := Read(ctx, base, todo, include)
	if err == nil {
		return out
	}
	if logf != nil {
		logf("todo %s: adaptive visual omitted: %v", todo.ID, err)
	}
	return nil
}

// Read adds the optional full-credential journey projection. A false include always omits it.
func Read(ctx context.Context, base any, todo assistantwire.TodoJourneyTodo, include bool) (*assistantwire.TodoAdaptiveVisual, error) {
	store, _ := base.(ReadStore)
	if !include || store == nil {
		return nil, nil
	}
	row, found, err := store.GetTodoVisual(ctx, string(todo.ID))
	if err != nil || !found {
		return nil, err
	}
	view, _, _, err := validate(Input{View: assistantwire.UIV14ViewJSON(row.View), Summary: row.Summary})
	if err != nil {
		return nil, err
	}
	var freshness []time.Time
	var contentHash string
	contentStale := row.SourceHash == ""
	if snapshots, ok := store.(interface {
		TodoMaterialSnapshot(context.Context, string) (*db.TodoMaterialSnapshot, error)
	}); ok {
		snapshot, snapshotErr := snapshots.TodoMaterialSnapshot(ctx, string(todo.ID))
		if snapshotErr != nil {
			return nil, snapshotErr
		}
		if snapshot == nil || snapshot.Todo == nil {
			return nil, db.ErrTodoNotFound
		}
		contentHash = snapshot.MaterialHash()
		observation, observationErr := snapshot.Observation()
		if observationErr != nil {
			return nil, observationErr
		}
		observationHash := db.TodoObservationHash(observation)
		freshness = observation.FreshnessTimes()
		// Full observation comparison catches semantic changes whose timestamps are
		// older than another source's high-water mark.
		contentStale = contentStale || row.SourceHash != contentHash ||
			row.ObservationHash == "" || row.ObservationHash != observationHash
	} else {
		freshness, err = freshnessTimes(ctx, store, todo)
		if err != nil {
			return nil, err
		}
		contentHash, err = currentContentHash(ctx, store, string(todo.ID), todo.ContentHash)
		if err != nil {
			return nil, err
		}
		contentStale = contentStale || row.SourceHash != contentHash
	}
	freshnessPtrs := make([]*time.Time, 0, len(freshness))
	for i := range freshness {
		freshnessPtrs = append(freshnessPtrs, &freshness[i])
	}
	return project(row, &view, contentStale, freshnessPtrs...), nil
}

// latestFreshness returns the newest material-content or external-observation clock. Callers must
// not include link/execution activity or lifecycle review bookkeeping: those do not change the canvas.
func latestFreshness(freshness ...*time.Time) time.Time {
	latest := time.Time{}
	for _, at := range freshness {
		if at != nil && at.After(latest) {
			latest = at.UTC()
		}
	}
	return latest
}

func project(row db.TodoVisualRow, view *wire.View, contentStale bool, freshness ...*time.Time) *assistantwire.TodoAdaptiveVisual {
	latest := latestFreshness(freshness...)
	// SourceRev is also the legacy write floor and may stay above the actual rendered
	// observation after an old activity clock. ObservedRev drives external staleness;
	// zero in older unit fixtures/rows falls back to the original single clock.
	observedRev := row.ObservedRev
	if observedRev.IsZero() {
		observedRev = row.SourceRev
	}
	stale := contentStale || observedRev.Before(latest)
	return &assistantwire.TodoAdaptiveVisual{View: *view, Summary: row.Summary, Stale: stale,
		UpdatedAt: row.UpdatedAt.UTC(), Sensitivity: visualanswers.ClassifyViewSensitivityForView(view)}
}

// currentContentHash adds the current decision ledger to the journey's todo-field hash.
// Stores without decision access still get a stable empty-ledger hash for focused unit tests;
// the production repository store exposes ListTodoDecisions.
func currentContentHash(ctx context.Context, store any, todoID, todoHash string) (string, error) {
	decisions, err := listVisualDecisions(ctx, store, todoID)
	if err != nil {
		return "", err
	}
	blockers, err := listVisualBlockers(ctx, store, todoID)
	if err != nil {
		return "", err
	}
	return db.TodoVisualMaterialHashWithBlockers(todoHash, decisions, blockers), nil
}

func listVisualDecisions(ctx context.Context, store any, todoID string) ([]db.TodoDecisionRow, error) {
	lister, ok := store.(interface {
		ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
	})
	if !ok {
		return nil, nil
	}
	return lister.ListTodoDecisions(ctx, todoID, true)
}

func listVisualBlockers(ctx context.Context, store any, todoID string) ([]db.TodoBlockerRow, error) {
	lister, ok := store.(interface {
		ListTodoBlockersByTodo(context.Context, string) ([]db.TodoBlockerRow, error)
	})
	if !ok {
		return nil, nil
	}
	return lister.ListTodoBlockersByTodo(ctx, todoID)
}

func externalRunTime(todo *db.TodoRow) *time.Time {
	if todo == nil || todo.ExternalRun == nil {
		return nil
	}
	at := todo.ExternalRun.UpdatedAt.UTC()
	return &at
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
