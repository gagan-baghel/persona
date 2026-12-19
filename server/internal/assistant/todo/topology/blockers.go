package topology

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

var ErrBlockerNotFound = errors.New("blocker not found")

// Edges is the blocker write boundary used by relation commands and legacy input translation.
// A PostgreSQL writer holds the owning todo rows before entering it.
type Edges interface {
	Blockers(context.Context, string) ([]db.TodoBlockerRow, error)
	Bind(context.Context, db.TodoBlockerRow) (*db.TodoBlockerRow, error)
	Remove(context.Context, db.TodoBlockerRow, bool) (*db.TodoBlockerRow, error)
}

// Bind keeps an existing live binding and creates a new edge for a new wait.
// A cancelled edge is terminal. Its ID never names another wait.
func (w Write) Bind(ctx context.Context, r db.TodoBlockerRow) (*db.TodoBlockerRow, error) {
	switch r.Kind {
	case TodoDone:
		if err := w.checkDependency(ctx, r.TodoID, r.TargetRef); err != nil {
			return nil, err
		}
	case PRMerged, ManualWait:
	default:
		return nil, fmt.Errorf("unknown blocker kind %q", r.Kind)
	}
	return db.ScanTodoBlocker(w.tx.QueryRow(ctx, `INSERT INTO todo_blockers
		(id, todo_id, kind, target_ref, condition_json, legacy_after, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (todo_id,
			(CASE WHEN kind IN ('external_pr', 'pr_merged') THEN 'pr_merged' ELSE kind END),
			(CASE WHEN kind IN ('external_pr', 'pr_merged') THEN lower(rtrim(target_ref, '/')) ELSE target_ref END))
			WHERE state <> 'cancelled'
		DO UPDATE SET legacy_after = todo_blockers.legacy_after OR EXCLUDED.legacy_after
		RETURNING `+db.TodoBlockerColumns,
		r.ID, r.TodoID, r.Kind, r.TargetRef, r.ConditionJSON, r.LegacyAfter, w.at))
}

// BindPRs translates approved blocked_by_pr input into ordinary prerequisites.
func BindPRs(ctx context.Context, edges Edges, id string, refs []string, at time.Time, newID func() string) error {
	for _, ref := range refs {
		if _, err := edges.Bind(ctx, db.TodoBlockerRow{
			ID: newID(), TodoID: id, Kind: PRMerged, TargetRef: ref, ConditionJSON: "{}", CreatedAt: at,
		}); err != nil {
			return fmt.Errorf("bind PR prerequisite: %w", err)
		}
	}
	return nil
}

// SetAfter replaces the set managed by the legacy After field. Other explicit waits stay attached.
func SetAfter(ctx context.Context, edges Edges, id string, after []string, newID func() string) error {
	rows, err := edges.Blockers(ctx, id)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.LegacyAfter && r.State != db.TodoBlockerStateCancelled && !slices.Contains(after, r.TargetRef) {
			if _, err := edges.Remove(ctx, r, true); err != nil {
				return err
			}
		}
	}
	for _, target := range after {
		if slices.ContainsFunc(rows, func(r db.TodoBlockerRow) bool {
			return r.LegacyAfter && r.TargetRef == target && r.State != db.TodoBlockerStateCancelled
		}) {
			continue
		}
		if _, err := edges.Bind(ctx, db.TodoBlockerRow{
			ID: newID(), TodoID: id, Kind: TodoDone, TargetRef: target, ConditionJSON: "{}", LegacyAfter: true,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (w Write) checkDependency(ctx context.Context, owner, target string) error {
	var cycle bool
	err := w.tx.QueryRow(ctx, `WITH RECURSIVE prerequisites(id) AS (
		SELECT $2::text
		UNION
		SELECT b.target_ref FROM todo_blockers b JOIN prerequisites p ON b.todo_id = p.id
		WHERE b.kind = 'todo_done' AND b.state <> 'cancelled'
	)
	SELECT EXISTS(SELECT 1 FROM prerequisites WHERE id = $1)`, owner, target).Scan(&cycle)
	if err == nil && cycle {
		err = NewConflict(fmt.Errorf("dependency from %q to %q would create a cycle", owner, target))
	}
	return err
}

// Remove cancels an active binding. An explicitly detached, previously satisfied binding leaves the graph.
func (w Write) Remove(ctx context.Context, edge db.TodoBlockerRow, wake bool) (*db.TodoBlockerRow, error) {
	if edge.State == db.TodoBlockerStateSatisfied {
		_, err := w.tx.Exec(ctx, `DELETE FROM todo_blockers WHERE id = $1 AND state IN ('satisfied', 'resolved') AND edge_epoch = $2`,
			edge.ID, edge.EdgeEpoch)
		return nil, err
	}
	return w.finish(ctx, edge, BlockerStateCancelled(), time.Time{}, wake)
}

// Observe settles an active edge using the timestamp at which its fact was observed.
// For a todo fact the caller passes the observed completion basis. The same upstream row lock
// serializes completion observations and reopening.
func (w Write) Observe(ctx context.Context, edge db.TodoBlockerRow, observed time.Time, basis *db.TodoRow) (*db.TodoBlockerRow, error) {
	if edge.Kind == TodoDone && (basis == nil || basis.ID != edge.TargetRef) {
		return nil, errors.New("todo prerequisite needs an observation of its upstream todo")
	}
	if edge.Kind == TodoDone && !edge.LegacyAfter && basis.DoneAt == nil {
		return nil, nil
	}
	ids := []string{edge.TodoID}
	if basis != nil {
		ids = append(ids, basis.ID)
	}
	rows, err := w.Lock(ctx, ids)
	if errors.Is(err, db.ErrTodoNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if basis != nil {
		if !SameCompletion(*rows[basis.ID], *basis) {
			return nil, nil
		}
		available, err := db.TodoPrerequisiteAvailableTx(ctx, w.tx, basis.ID)
		if err != nil || !available {
			return nil, err
		}
	}
	return w.finish(ctx, edge, BlockerStateSatisfied(), observed, true)
}

func (w Write) finish(ctx context.Context, edge db.TodoBlockerRow, next BlockerState, observed time.Time, wake bool) (*db.TodoBlockerRow, error) {
	from := BlockerState{edge.State}
	if !from.transition(next) {
		return nil, nil
	}
	return optional(db.ScanTodoBlocker(w.tx.QueryRow(ctx, `UPDATE todo_blockers
		SET state = $2, updated_at = $3, resolved_at = $3,
		    observed_at = CASE WHEN $2 = 'satisfied' THEN $4::timestamptz END, wake_pending = $5
		WHERE id = $1 AND state = $6 AND edge_epoch = $7
		  AND ($2 <> 'satisfied' OR ($4 >= created_at AND (edge_epoch = 1 OR $4 >= updated_at)))
		RETURNING `+db.TodoBlockerColumns, edge.ID, next.name, w.at, observed, wake, from.name, edge.EdgeEpoch)))
}

// ResolvedTodoIDs returns every todo with a newly satisfied row, sorted and deduplicated by the map keys.
func ResolvedTodoIDs(latest map[string]db.TodoBlockerRow) []string {
	return slices.Sorted(maps.Keys(latest))
}

// ResolutionKey identifies one satisfied blocker observation and its graph epoch.
func ResolutionKey(row db.TodoBlockerRow) string {
	if row.ResolvedAt == nil {
		return ""
	}
	key := row.ID + "@" + row.ResolvedAt.UTC().Format(time.RFC3339Nano)
	if row.EdgeEpoch > 1 {
		key += fmt.Sprintf("/%d", row.EdgeEpoch)
	}
	return key
}

// ProjectAfter refreshes the v1 field when a relation command changes a bound legacy dependency.
func (w Write) ProjectAfter(ctx context.Context, id string) (*db.TodoRow, error) {
	_, err := w.tx.Exec(ctx, `UPDATE todos AS t SET after_ids = ARRAY(
		SELECT b.target_ref FROM todo_blockers b WHERE b.todo_id = t.id AND b.legacy_after AND b.state <> 'cancelled'
		ORDER BY array_position(t.after_ids, b.target_ref) NULLS LAST, b.created_at, b.id
	) WHERE t.id = $1`, id)
	if err != nil {
		return nil, err
	}
	return db.LockTodoTx(ctx, w.tx, id)
}

// SameTarget compares canonical bindings, including case-insensitive PR refs.
func SameTarget(kind, a, b string) bool {
	if kind == PRMerged {
		return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
	}
	return a == b
}
