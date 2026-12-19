package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TaskLinkRole describes why a task is associated with an external reference. Its zero value is invalid.
type TaskLinkRole struct{ name string }

// String returns the stored role name.
func (role TaskLinkRole) String() string { return role.name }

// TaskLinkDelivery is the only role that can participate in delivery acceptance.
func TaskLinkDelivery() TaskLinkRole { return TaskLinkRole{name: "delivery"} }

// TaskLinkReference points to related information.
func TaskLinkReference() TaskLinkRole { return TaskLinkRole{name: "reference"} }

// TaskLinkContext supplies background for a task.
func TaskLinkContext() TaskLinkRole { return TaskLinkRole{name: "context"} }

// Task link lifecycle states, provenance kinds, and confidence levels stored on task_links (RFC #23350).
const (
	TaskLinkStateSuggested = "suggested"
	TaskLinkStateConfirmed = "confirmed"
	TaskLinkStateRejected  = "rejected"

	TaskLinkSourceManual  = "manual"
	TaskLinkSourceURL     = "url"
	TaskLinkSourceJudge   = "judge"
	TaskLinkSourceForward = "forward"
	TaskLinkSourceHandoff = "handoff"
	TaskLinkSourcePlan    = "plan"
	TaskLinkSourceBinding = "binding"

	TaskLinkConfidenceNone   = ""
	TaskLinkConfidenceHigh   = "high"
	TaskLinkConfidenceMedium = "medium"
	TaskLinkConfidenceLow    = "low"
)

// ErrInvalidTaskLinkRole means a write or a role filter supplied an unknown role.
var (
	ErrInvalidTaskLinkRole       = errors.New("invalid task link role")
	ErrInvalidTaskLinkState      = errors.New("invalid task link state")
	ErrInvalidTaskLinkSourceKind = errors.New("invalid task link source kind")
	ErrInvalidTaskLinkConfidence = errors.New("invalid task link confidence")
	ErrRebindSameTask            = errors.New("cannot rebind an Inbox link to the same task")
	ErrTaskLinkTombstoned        = errors.New("inbox task link is tombstoned by a rejected record")
)

func (role TaskLinkRole) validate() error {
	switch role {
	case TaskLinkDelivery(), TaskLinkReference(), TaskLinkContext():
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidTaskLinkRole, role.name)
	}
}

func validateTaskLinkState(state string) error {
	switch state {
	case TaskLinkStateSuggested, TaskLinkStateConfirmed, TaskLinkStateRejected:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidTaskLinkState, state)
	}
}

func validateTaskLinkSourceKind(source string) error {
	switch source {
	case TaskLinkSourceManual, TaskLinkSourceURL, TaskLinkSourceJudge,
		TaskLinkSourceForward, TaskLinkSourceHandoff, TaskLinkSourcePlan, TaskLinkSourceBinding:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidTaskLinkSourceKind, source)
	}
}

func validateTaskLinkConfidence(confidence string) error {
	switch confidence {
	case TaskLinkConfidenceNone, TaskLinkConfidenceHigh, TaskLinkConfidenceMedium, TaskLinkConfidenceLow:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidTaskLinkConfidence, confidence)
	}
}

func normalizeTaskLinkRow(link *TaskLinkRow) error {
	if err := link.Role.validate(); err != nil {
		return err
	}
	if link.State == "" {
		link.State = TaskLinkStateConfirmed
	}
	if link.SourceKind == "" {
		link.SourceKind = TaskLinkSourceManual
	}
	if err := validateTaskLinkState(link.State); err != nil {
		return err
	}
	if err := validateTaskLinkSourceKind(link.SourceKind); err != nil {
		return err
	}
	if err := validateTaskLinkConfidence(link.Confidence); err != nil {
		return err
	}
	if (link.State == TaskLinkStateRejected) != (link.RejectedAt != nil) {
		return fmt.Errorf("%w: state %q requires matching rejected_at", ErrInvalidTaskLinkState, link.State)
	}
	return nil
}

// TaskLinkAttributes holds the mutable fields. A nil MetaJSON stores an empty JSON object.
type TaskLinkAttributes struct {
	SourceExtension string
	Role            TaskLinkRole
	DeliveryState   string // Set only for TaskLinkDelivery.
	Label           string
	URL             string
	MetaJSON        json.RawMessage
}

// TaskLinkRow is a manager's stored association between a task and an external reference.
type TaskLinkRow struct {
	ID          string
	TaskID      string
	Kind        string
	ExternalRef string
	TaskLinkAttributes
	State      string
	SourceKind string
	Confidence string
	RejectedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// GovernedLinkOutcome reports how a governed task_links write resolved against existing lifecycle state.
type GovernedLinkOutcome struct {
	Row                TaskLinkRow
	Applied            bool
	BlockedByTombstone bool
	PreservedConfirmed bool
}

// TaskLinkStore persists generic associations. The existing binding stores own external sources and thread routing.
type TaskLinkStore struct {
	queries interface {
		rowQuerier
		QueryRow(context.Context, string, ...any) pgx.Row
		Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	}
	tx     pgx.Tx
	withTx func(context.Context, func(context.Context, pgx.Tx) error) error
}

// TaskLinks uses the manager's existing pool.
func (d *DB) TaskLinks() TaskLinkStore {
	return TaskLinkStore{queries: d.pool, withTx: d.TransactionContext}
}

// TaskLinksTx uses the caller's transaction for all operations on the returned store.
func TaskLinksTx(tx pgx.Tx) TaskLinkStore { return TaskLinkStore{queries: tx, tx: tx} }

func (s TaskLinkStore) runTx(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	if s.tx != nil {
		return fn(ctx, s.tx)
	}
	if s.withTx == nil {
		return errors.New("task link store has no transaction runner")
	}
	return s.withTx(ctx, fn)
}

const (
	TaskLinkInboxItemKind       = "inbox_item"
	TaskLinkExternalBindingKind = "external_binding"
	TaskLinkInboxRefPrefix      = "inbox:"
	TaskLinkBindingRefPrefix    = "binding:"
)

const taskLinkColumns = `id, task_id, kind, external_ref, source_extension, role, delivery_state,
	label, url, meta_json, state, source_kind, confidence, rejected_at, created_at, updated_at`

// CreateLink inserts a link with an explicit role and returns the stored row.
func (s TaskLinkStore) CreateLink(ctx context.Context, link TaskLinkRow) (TaskLinkRow, error) {
	return s.insertLink(ctx, link, "")
}

// SaveInboxTaskLink keeps the same identity when a manual association is retried and promotes
// previously rejected or suggested rows back to confirmed.
func (s TaskLinkStore) SaveInboxTaskLink(ctx context.Context, link TaskLinkRow) (TaskLinkRow, error) {
	if link.State == "" {
		link.State = TaskLinkStateConfirmed
	}
	out, err := s.UpsertGovernedInboxTaskLink(ctx, link, true)
	return out.Row, err
}

// UpsertGovernedInboxTaskLink persists an Inbox-to-Task link under RFC #23350 lifecycle governance:
//   - Automatic writes (explicit=false) never resurrect a rejected tombstone and never downgrade or overwrite a confirmed link.
//   - Explicit writes (explicit=true) promote suggested or rejected rows to confirmed and clear rejected_at.
func (s TaskLinkStore) UpsertGovernedInboxTaskLink(ctx context.Context, link TaskLinkRow, explicit bool) (GovernedLinkOutcome, error) {
	if err := normalizeTaskLinkRow(&link); err != nil {
		return GovernedLinkOutcome{}, err
	}
	if link.State == TaskLinkStateRejected {
		return GovernedLinkOutcome{}, fmt.Errorf("%w: use RejectInboxTaskLink to write tombstones", ErrInvalidTaskLinkState)
	}
	inboxItemID := inboxItemIDFromTaskLink(link)
	var result GovernedLinkOutcome
	err := s.runTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockTaskLinkScope(ctx, tx, link.TaskID, link.ID, inboxItemID); err != nil {
			return err
		}
		st := TaskLinksTx(tx)
		existing, err := st.lockInboxTaskLinks(ctx, link.TaskID, link.ID, inboxItemID, link.Kind, link.ExternalRef)
		if err != nil {
			return err
		}
		var rejectedRow, confirmedRow TaskLinkRow
		var hasRejected, hasConfirmed bool
		for _, row := range existing {
			if row.State == TaskLinkStateRejected && !hasRejected {
				rejectedRow, hasRejected = row, true
			}
			if row.State == TaskLinkStateConfirmed && !hasConfirmed {
				confirmedRow, hasConfirmed = row, true
			}
		}
		if hasRejected && !explicit {
			result = GovernedLinkOutcome{Row: rejectedRow, Applied: false, BlockedByTombstone: true}
			return nil
		}
		if hasConfirmed && !explicit {
			result = GovernedLinkOutcome{Row: confirmedRow, Applied: false, PreservedConfirmed: true}
			return nil
		}
		if explicit {
			link.State = TaskLinkStateConfirmed
			link.RejectedAt = nil
		}
		var pruneIDs []string
		for _, row := range existing {
			if row.ID == link.ID {
				continue
			}
			if explicit || row.State == TaskLinkStateSuggested {
				pruneIDs = append(pruneIDs, row.ID)
			}
		}
		if len(pruneIDs) > 0 {
			// Clear non-canonical rows for this pair or (task_id, kind, external_ref) before upserting the canonical row.
			if _, err := tx.Exec(ctx, `DELETE FROM task_links WHERE task_id = $1 AND id = ANY($2)`, link.TaskID, pruneIDs); err != nil {
				return err
			}
		}
		conflict := `ON CONFLICT (id) DO UPDATE SET
			kind = EXCLUDED.kind, label = EXCLUDED.label, url = EXCLUDED.url, meta_json = EXCLUDED.meta_json,
			state = EXCLUDED.state, source_kind = EXCLUDED.source_kind, confidence = EXCLUDED.confidence,
			rejected_at = NULL,
			updated_at = CASE WHEN (task_links.kind, task_links.label, task_links.url, task_links.meta_json,
				task_links.state, task_links.source_kind, task_links.confidence, task_links.rejected_at)
				IS DISTINCT FROM (EXCLUDED.kind, EXCLUDED.label, EXCLUDED.url, EXCLUDED.meta_json,
				EXCLUDED.state, EXCLUDED.source_kind, EXCLUDED.confidence, EXCLUDED.rejected_at)
				THEN EXCLUDED.updated_at ELSE task_links.updated_at END`
		if !explicit {
			conflict += ` WHERE task_links.state <> 'rejected' AND task_links.state <> 'confirmed'`
		}
		row, err := st.insertLink(ctx, link, conflict)
		if errors.Is(err, pgx.ErrNoRows) && !explicit {
			cur, getErr := st.GetLink(ctx, link.ID)
			if getErr != nil {
				return getErr
			}
			result = GovernedLinkOutcome{
				Row:                cur,
				Applied:            false,
				BlockedByTombstone: cur.State == TaskLinkStateRejected,
				PreservedConfirmed: cur.State == TaskLinkStateConfirmed,
			}
			return nil
		}
		if err != nil {
			return err
		}
		result = GovernedLinkOutcome{Row: row, Applied: true}
		return nil
	})
	return result, err
}

// ConfirmInboxTaskLink atomically confirms an existing link for (taskID, inboxItemID) or inserts
// fallback in the same transaction under the pair advisory lock when no row exists yet.
// When allowRevive is false, any existing rejected tombstone fails closed with ErrTaskLinkTombstoned
// without modifying any row. When no row exists and fallback is nil, it returns pgx.ErrNoRows.
func (s TaskLinkStore) ConfirmInboxTaskLink(ctx context.Context, taskID, linkID, inboxItemID string, fallback *TaskLinkRow, allowRevive bool, at time.Time) (TaskLinkRow, error) {
	if taskID == "" || (linkID == "" && inboxItemID == "") {
		return TaskLinkRow{}, pgx.ErrNoRows
	}
	at = at.UTC()
	var fb *TaskLinkRow
	if fallback != nil {
		cp := *fallback
		if cp.TaskID == "" {
			cp.TaskID = taskID
		}
		if cp.TaskID != taskID {
			return TaskLinkRow{}, fmt.Errorf("%w: fallback task_id %q does not match %q", ErrInvalidTaskLinkState, cp.TaskID, taskID)
		}
		if cp.ID == "" {
			cp.ID = linkID
		}
		cp.State = TaskLinkStateConfirmed
		cp.RejectedAt = nil
		if cp.SourceKind == "" {
			cp.SourceKind = TaskLinkSourceManual
		}
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = at
		}
		if cp.UpdatedAt.IsZero() {
			cp.UpdatedAt = at
		}
		if err := normalizeTaskLinkRow(&cp); err != nil {
			return TaskLinkRow{}, err
		}
		fb = &cp
	}
	var confirmed TaskLinkRow
	err := s.runTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockTaskLinkScope(ctx, tx, taskID, linkID, inboxItemID); err != nil {
			return err
		}
		st := TaskLinksTx(tx)
		kind, ref := "", ""
		if fb != nil {
			kind, ref = fb.Kind, fb.ExternalRef
		}
		existing, err := st.lockInboxTaskLinks(ctx, taskID, linkID, inboxItemID, kind, ref)
		if err != nil {
			return err
		}
		row, err := st.confirmLockedInboxTaskLinks(ctx, tx, existing, taskID, linkID, fb, allowRevive, at)
		if err != nil {
			return err
		}
		confirmed = row
		return nil
	})
	return confirmed, err
}

func (s TaskLinkStore) confirmLockedInboxTaskLinks(
	ctx context.Context,
	tx pgx.Tx,
	existing []TaskLinkRow,
	taskID, linkID string,
	fallback *TaskLinkRow,
	allowRevive bool,
	at time.Time,
) (TaskLinkRow, error) {
	hasRejected := false
	for _, row := range existing {
		if row.State == TaskLinkStateRejected {
			hasRejected = true
			if !allowRevive {
				return TaskLinkRow{}, ErrTaskLinkTombstoned
			}
		}
	}
	if len(existing) == 0 {
		if fallback == nil {
			return TaskLinkRow{}, pgx.ErrNoRows
		}
		return s.insertLink(ctx, *fallback, "")
	}
	// Choose the governing surviving row:
	// - When any rejected tombstone exists (only reachable for owner allowRevive=true), revive the canonical
	//   row (or existing[0]) explicitly as manual/confirmed so stale non-canonical suggested rows do not win.
	// - Otherwise prefer confirmed over suggested, breaking ties in favor of canonical linkID.
	winnerIdx := 0
	pickByState := func(want string) int {
		first := -1
		for i, row := range existing {
			if row.State != want {
				continue
			}
			if row.ID == linkID {
				return i
			}
			if first < 0 {
				first = i
			}
		}
		return first
	}
	if !hasRejected {
		if idx := pickByState(TaskLinkStateConfirmed); idx >= 0 {
			winnerIdx = idx
		} else if idx := pickByState(TaskLinkStateSuggested); idx >= 0 {
			winnerIdx = idx
		}
	} else {
		for i, row := range existing {
			if row.ID == linkID {
				winnerIdx = i
				break
			}
		}
	}
	target := existing[winnerIdx]
	if len(existing) > 1 {
		pruneIDs := make([]string, 0, len(existing)-1)
		for i, row := range existing {
			if i == winnerIdx {
				continue
			}
			pruneIDs = append(pruneIDs, row.ID)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM task_links WHERE task_id = $1 AND id = ANY($2)`, taskID, pruneIDs); err != nil {
			return TaskLinkRow{}, err
		}
	}
	if hasRejected {
		return scanTaskLink(tx.QueryRow(ctx, `UPDATE task_links
			SET state = 'confirmed', source_kind = 'manual', confidence = '', rejected_at = NULL, updated_at = $2
			WHERE id = $1 RETURNING `+taskLinkColumns, target.ID, at))
	}
	switch target.State {
	case TaskLinkStateConfirmed:
		return target, nil
	case TaskLinkStateSuggested:
		return scanTaskLink(tx.QueryRow(ctx, `UPDATE task_links
			SET state = 'confirmed', rejected_at = NULL, updated_at = $2
			WHERE id = $1 RETURNING `+taskLinkColumns, target.ID, at))
	default:
		return scanTaskLink(tx.QueryRow(ctx, `UPDATE task_links
			SET state = 'confirmed', source_kind = 'manual', confidence = '', rejected_at = NULL, updated_at = $2
			WHERE id = $1 RETURNING `+taskLinkColumns, target.ID, at))
	}
}

// RestoreRejectedInboxTaskLink restores a previously rejected tombstone for (taskID, inboxItemID) back to confirmed.
// Non-rejected rows (including suggested links that were never unlinked) are untouched and return pgx.ErrNoRows.
func (s TaskLinkStore) RestoreRejectedInboxTaskLink(ctx context.Context, taskID, linkID, inboxItemID string, at time.Time) (TaskLinkRow, error) {
	if taskID == "" || (linkID == "" && inboxItemID == "") {
		return TaskLinkRow{}, pgx.ErrNoRows
	}
	at = at.UTC()
	var restored TaskLinkRow
	err := s.runTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockTaskLinkScope(ctx, tx, taskID, linkID, inboxItemID); err != nil {
			return err
		}
		st := TaskLinksTx(tx)
		existing, err := st.lockInboxTaskLinks(ctx, taskID, linkID, inboxItemID, "", "")
		if err != nil {
			return err
		}
		hasRejected := false
		for _, row := range existing {
			if row.State == TaskLinkStateRejected {
				hasRejected = true
				break
			}
		}
		if !hasRejected {
			return pgx.ErrNoRows
		}
		target := existing[0]
		if len(existing) > 1 {
			pruneIDs := make([]string, 0, len(existing)-1)
			for _, row := range existing[1:] {
				pruneIDs = append(pruneIDs, row.ID)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM task_links WHERE task_id = $1 AND id = ANY($2)`, taskID, pruneIDs); err != nil {
				return err
			}
		}
		row, err := scanTaskLink(tx.QueryRow(ctx, `UPDATE task_links
			SET state = 'confirmed', source_kind = 'manual', confidence = '', rejected_at = NULL, updated_at = $2
			WHERE id = $1 RETURNING `+taskLinkColumns, target.ID, at))
		if err != nil {
			return err
		}
		restored = row
		return nil
	})
	return restored, err
}

// RejectInboxTaskLink transitions every matching row for (taskID, inboxItemID) to a rejected tombstone,
// or inserts a canonical manual tombstone row when the association previously existed only in legacy pointers or backlinks.
func (s TaskLinkStore) RejectInboxTaskLink(ctx context.Context, taskID, linkID, inboxItemID string, at time.Time) (TaskLinkRow, error) {
	return s.RejectInboxTaskLinkWithSource(ctx, taskID, linkID, inboxItemID, TaskLinkSourceManual, at)
}

// RejectInboxTaskLinkWithSource transitions every matching row for (taskID, inboxItemID) to a rejected tombstone,
// stamping sourceKind (defaulting to manual) when inserting a new canonical tombstone row.
func (s TaskLinkStore) RejectInboxTaskLinkWithSource(ctx context.Context, taskID, linkID, inboxItemID, sourceKind string, at time.Time) (TaskLinkRow, error) {
	if taskID == "" || linkID == "" || inboxItemID == "" {
		return TaskLinkRow{}, fmt.Errorf("%w: task_id, link_id and inbox_item_id are required", ErrInvalidTaskLinkState)
	}
	if sourceKind == "" {
		sourceKind = TaskLinkSourceManual
	}
	if err := validateTaskLinkSourceKind(sourceKind); err != nil {
		return TaskLinkRow{}, err
	}
	at = at.UTC()
	var rejected TaskLinkRow
	err := s.runTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockTaskLinkScope(ctx, tx, taskID, linkID, inboxItemID); err != nil {
			return err
		}
		st := TaskLinksTx(tx)
		existing, err := st.lockInboxTaskLinks(ctx, taskID, linkID, inboxItemID, TaskLinkInboxItemKind, TaskLinkInboxRefPrefix+inboxItemID)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			for i, row := range existing {
				updated, err := scanTaskLink(tx.QueryRow(ctx, `UPDATE task_links
					SET state = 'rejected',
					    rejected_at = COALESCE(rejected_at, $2),
					    updated_at = CASE WHEN state = 'rejected' THEN updated_at ELSE $2 END,
					    meta_json = jsonb_set(COALESCE(meta_json, '{}'::jsonb), '{inbox_item_id}', to_jsonb($3::text), true)
					WHERE id = $1 RETURNING `+taskLinkColumns, row.ID, at, inboxItemID))
				if err != nil {
					return err
				}
				if i == 0 {
					rejected = updated
				}
			}
			return nil
		}
		meta, err := json.Marshal(struct {
			InboxItemID string `json:"inbox_item_id"`
			LinkedBy    string `json:"linked_by"`
		}{inboxItemID, sourceKind})
		if err != nil {
			return err
		}
		row, err := st.insertLink(ctx, TaskLinkRow{
			ID: linkID, TaskID: taskID, Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + inboxItemID,
			TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
			State:              TaskLinkStateRejected, SourceKind: sourceKind, Confidence: TaskLinkConfidenceNone,
			RejectedAt: &at, CreatedAt: at, UpdatedAt: at,
		}, `ON CONFLICT (id) DO UPDATE SET
			state = 'rejected',
			rejected_at = COALESCE(task_links.rejected_at, EXCLUDED.rejected_at),
			updated_at = CASE WHEN task_links.state = 'rejected' THEN task_links.updated_at ELSE EXCLUDED.updated_at END,
			meta_json = jsonb_set(COALESCE(task_links.meta_json, '{}'::jsonb), '{inbox_item_id}', EXCLUDED.meta_json->'inbox_item_id', true)`)
		if err != nil {
			return err
		}
		rejected = row
		return nil
	})
	return rejected, err
}

// RebindInboxTaskLink atomically tombstones (oldTaskID, inboxItemID) when oldTaskID still exists in todos
// and confirms (newLink.TaskID, inboxItemID) in one transaction. When allowRevive is false, any existing
// rejected tombstone on newLink.TaskID is checked BEFORE mutating oldTaskID and fails closed with
// ErrTaskLinkTombstoned so the entire transaction rolls back with zero side effects.
func (s TaskLinkStore) RebindInboxTaskLink(ctx context.Context, oldTaskID, oldLinkID string, newLink TaskLinkRow, inboxItemID string, allowRevive bool, at time.Time) (TaskLinkRow, error) {
	if newLink.TaskID == "" || inboxItemID == "" {
		return TaskLinkRow{}, fmt.Errorf("%w: target task_id and inbox_item_id are required", ErrInvalidTaskLinkState)
	}
	if oldTaskID != "" && oldTaskID == newLink.TaskID {
		return TaskLinkRow{}, ErrRebindSameTask
	}
	at = at.UTC()
	newLink.State = TaskLinkStateConfirmed
	newLink.RejectedAt = nil
	if newLink.SourceKind == "" {
		newLink.SourceKind = TaskLinkSourceManual
	}
	if newLink.CreatedAt.IsZero() {
		newLink.CreatedAt = at
	}
	if newLink.UpdatedAt.IsZero() {
		newLink.UpdatedAt = at
	}
	if err := normalizeTaskLinkRow(&newLink); err != nil {
		return TaskLinkRow{}, err
	}
	var rebound TaskLinkRow
	err := s.runTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if oldTaskID != "" {
			firstTask, firstLink, secondTask, secondLink := oldTaskID, oldLinkID, newLink.TaskID, newLink.ID
			if firstTask > secondTask {
				firstTask, firstLink, secondTask, secondLink = secondTask, secondLink, firstTask, firstLink
			}
			if err := lockTaskLinkScope(ctx, tx, firstTask, firstLink, inboxItemID); err != nil {
				return err
			}
			if err := lockTaskLinkScope(ctx, tx, secondTask, secondLink, inboxItemID); err != nil {
				return err
			}
		} else {
			if err := lockTaskLinkScope(ctx, tx, newLink.TaskID, newLink.ID, inboxItemID); err != nil {
				return err
			}
		}
		st := TaskLinksTx(tx)
		// Inspect the target pair under its advisory and row locks BEFORE touching oldTaskID so a
		// non-owner rebind onto a tombstoned target fails closed without writing any tombstone to oldTaskID.
		targetExisting, err := st.lockInboxTaskLinks(ctx, newLink.TaskID, newLink.ID, inboxItemID, newLink.Kind, newLink.ExternalRef)
		if err != nil {
			return err
		}
		if !allowRevive {
			for _, row := range targetExisting {
				if row.State == TaskLinkStateRejected {
					return ErrTaskLinkTombstoned
				}
			}
		}
		if oldTaskID != "" {
			var exists bool
			err := tx.QueryRow(ctx, `SELECT true FROM todos WHERE id = $1 FOR SHARE`, oldTaskID).Scan(&exists)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if exists {
				if _, err := st.RejectInboxTaskLinkWithSource(ctx, oldTaskID, oldLinkID, inboxItemID, newLink.SourceKind, at); err != nil {
					return err
				}
			}
		}
		if allowRevive {
			out, err := st.UpsertGovernedInboxTaskLink(ctx, newLink, true)
			if err != nil {
				return err
			}
			rebound = out.Row
			return nil
		}
		row, err := st.confirmLockedInboxTaskLinks(ctx, tx, targetExisting, newLink.TaskID, newLink.ID, &newLink, false, at)
		if err != nil {
			return err
		}
		rebound = row
		return nil
	})
	return rebound, err
}

// GetInboxTaskLinkState reads the governing task_links row for (taskID, inboxItemID), preferring any rejected
// tombstone fail-closed when legacy non-canonical rows coexist.
func (s TaskLinkStore) GetInboxTaskLinkState(ctx context.Context, taskID, linkID, inboxItemID string) (TaskLinkRow, bool, error) {
	inboxItemID = strings.TrimSpace(inboxItemID)
	row, err := scanTaskLink(s.queries.QueryRow(ctx, `SELECT `+taskLinkColumns+` FROM task_links
		WHERE task_id = $1 AND (
			id = $2
			OR ($3 <> '' AND (
				(jsonb_typeof(meta_json->'inbox_item_id') = 'string' AND btrim(meta_json->>'inbox_item_id') = $3)
				OR (external_ref LIKE 'inbox:%' AND btrim(substr(external_ref, 7)) = $3)
			))
		)
		ORDER BY (state = 'rejected') DESC, (id = $2) DESC, id
		LIMIT 1`, taskID, linkID, inboxItemID))
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskLinkRow{}, false, nil
	}
	if err != nil {
		return TaskLinkRow{}, false, err
	}
	return row, true, nil
}

func lockTaskLinkScope(ctx context.Context, tx pgx.Tx, taskID, linkID, inboxItemID string) error {
	key := inboxItemID
	if key == "" {
		key = linkID
	}
	if taskID == "" || key == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("task_link:%d:%s:%s", len(taskID), taskID, key))
	return err
}

func (s TaskLinkStore) lockInboxTaskLinks(ctx context.Context, taskID, linkID, inboxItemID, kind, externalRef string) ([]TaskLinkRow, error) {
	inboxRef := ""
	if inboxItemID != "" {
		inboxRef = TaskLinkInboxRefPrefix + inboxItemID
	}
	rows, err := s.queries.Query(ctx, `SELECT `+taskLinkColumns+` FROM task_links
		WHERE task_id = $1 AND (
			id = $2
			OR ($3 <> '' AND (
				(jsonb_typeof(meta_json->'inbox_item_id') = 'string' AND meta_json->>'inbox_item_id' = $3)
				OR external_ref = $4
			))
			OR ($5 <> '' AND $6 <> '' AND kind = $5 AND external_ref = $6)
		)
		ORDER BY (id = $2) DESC, (state = 'confirmed') DESC, (state = 'suggested') DESC, id
		FOR UPDATE`, taskID, linkID, inboxItemID, inboxRef, kind, externalRef)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TaskLinkRow, error) { return scanTaskLink(row) })
}

func inboxItemIDFromTaskLink(link TaskLinkRow) string {
	if len(link.MetaJSON) > 0 {
		var meta struct {
			InboxItemID any `json:"inbox_item_id"`
		}
		if err := json.Unmarshal(link.MetaJSON, &meta); err == nil {
			if id, ok := meta.InboxItemID.(string); ok && id != "" {
				return id
			}
		}
	}
	if id, ok := strings.CutPrefix(link.ExternalRef, TaskLinkInboxRefPrefix); ok && id != "" {
		return id
	}
	return ""
}

func (s TaskLinkStore) insertLink(ctx context.Context, link TaskLinkRow, conflict string) (TaskLinkRow, error) {
	if err := normalizeTaskLinkRow(&link); err != nil {
		return TaskLinkRow{}, err
	}
	return scanTaskLink(s.queries.QueryRow(ctx, `INSERT INTO task_links (`+taskLinkColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, COALESCE($10, '{}'::jsonb), $11, $12, $13, $14, $15, $16) `+conflict+`
		RETURNING `+taskLinkColumns, link.ID, link.TaskID, link.Kind, link.ExternalRef, link.SourceExtension,
		link.Role.name, link.DeliveryState, link.Label, link.URL, link.MetaJSON,
		link.State, link.SourceKind, link.Confidence, link.RejectedAt, link.CreatedAt, link.UpdatedAt))
}

// GetLink reads a link by ID, including rejected tombstones. A missing link returns pgx.ErrNoRows.
func (s TaskLinkStore) GetLink(ctx context.Context, id string) (TaskLinkRow, error) {
	return scanTaskLink(s.queries.QueryRow(ctx, `SELECT `+taskLinkColumns+` FROM task_links WHERE id = $1`, id))
}

// UpdateLink replaces a link's attributes and update time within its owning task.
// A missing link returns pgx.ErrNoRows.
func (s TaskLinkStore) UpdateLink(ctx context.Context, taskID, id string, attributes TaskLinkAttributes, at time.Time) (TaskLinkRow, error) {
	if err := attributes.Role.validate(); err != nil {
		return TaskLinkRow{}, err
	}
	return scanTaskLink(s.queries.QueryRow(ctx, `UPDATE task_links SET source_extension = $2, role = $3,
		delivery_state = $4, label = $5, url = $6, meta_json = COALESCE($7, '{}'::jsonb), updated_at = $8
		WHERE id = $1 AND task_id = $9 RETURNING `+taskLinkColumns, id, attributes.SourceExtension, attributes.Role.name,
		attributes.DeliveryState, attributes.Label, attributes.URL, attributes.MetaJSON, at, taskID))
}

// DeleteLink removes a link within its owning task. A missing link returns pgx.ErrNoRows.
func (s TaskLinkStore) DeleteLink(ctx context.Context, taskID, id string) error {
	return s.queries.QueryRow(ctx, `DELETE FROM task_links WHERE task_id = $1 AND id = $2 RETURNING id`, taskID, id).Scan(&id)
}

// ListForTask reads a task's active (non-rejected) links by ID order. A nil role includes every role.
func (s TaskLinkStore) ListForTask(ctx context.Context, taskID string, role *TaskLinkRole) ([]TaskLinkRow, error) {
	return s.listTaskLinks(ctx, role, `task_id = $2 AND state <> 'rejected'`, taskID)
}

// ListForExternalRef reads active (non-rejected) links to the exact kind and external reference by ID order. A nil role includes every role.
func (s TaskLinkStore) ListForExternalRef(ctx context.Context, kind, externalRef string, role *TaskLinkRole) ([]TaskLinkRow, error) {
	return s.listTaskLinks(ctx, role, `kind = $2 AND external_ref = $3 AND state <> 'rejected'`, kind, externalRef)
}

// ListConfirmedInboxItemIDsForTask returns deduplicated Inbox item IDs that have an authoritative confirmed
// association to taskID in task_links, strictly excluding suggested links and failing closed against any
// coexisting rejected tombstone row for the same (task_id, inbox_item_id) pair.
func (s TaskLinkStore) ListConfirmedInboxItemIDsForTask(ctx context.Context, taskID string) ([]string, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, nil
	}
	const outerItemExpr = `COALESCE(
		NULLIF(CASE WHEN jsonb_typeof(tl.meta_json->'inbox_item_id') = 'string' THEN btrim(tl.meta_json->>'inbox_item_id') ELSE '' END, ''),
		CASE WHEN tl.external_ref LIKE 'inbox:%' THEN btrim(substr(tl.external_ref, 7)) ELSE '' END
	)`
	rows, err := s.queries.Query(ctx, `SELECT `+outerItemExpr+`
		FROM task_links tl
		WHERE tl.task_id = $1
			AND tl.state = 'confirmed'
			AND `+outerItemExpr+` <> ''
			AND NOT EXISTS (
				SELECT 1 FROM task_links rej
				WHERE rej.task_id = tl.task_id
					AND rej.state = 'rejected'
					AND (
						(jsonb_typeof(rej.meta_json->'inbox_item_id') = 'string' AND btrim(rej.meta_json->>'inbox_item_id') = `+outerItemExpr+`)
						OR (rej.external_ref LIKE 'inbox:%' AND btrim(substr(rej.external_ref, 7)) = `+outerItemExpr+`)
					)
			)
		ORDER BY tl.id`, taskID)
	if err != nil {
		return nil, err
	}
	raw, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var id string
		return id, row.Scan(&id)
	})
	if err != nil {
		return nil, err
	}
	var out []string
	seen := make(map[string]bool, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func (s TaskLinkStore) listTaskLinks(ctx context.Context, role *TaskLinkRole, predicate string, keys ...any) ([]TaskLinkRow, error) {
	var roleName *string
	if role != nil {
		if err := role.validate(); err != nil {
			return nil, err
		}
		roleName = &role.name
	}
	rows, err := s.queries.Query(ctx, `SELECT `+taskLinkColumns+` FROM task_links
		WHERE `+predicate+` AND ($1::text IS NULL OR role = $1) ORDER BY id`, append([]any{roleName}, keys...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TaskLinkRow, error) { return scanTaskLink(row) })
}

func scanTaskLink(row pgx.Row) (TaskLinkRow, error) {
	var link TaskLinkRow
	err := row.Scan(&link.ID, &link.TaskID, &link.Kind, &link.ExternalRef, &link.SourceExtension,
		&link.Role.name, &link.DeliveryState, &link.Label, &link.URL, &link.MetaJSON,
		&link.State, &link.SourceKind, &link.Confidence, &link.RejectedAt, &link.CreatedAt, &link.UpdatedAt)
	return link, err
}
