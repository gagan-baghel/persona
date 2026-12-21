package taskapp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/todohandoff"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// personalTodoSnapshot is the v1 fingerprint input. Its JSON field names and
// order are part of the persisted source_revision. Keep caller and task data out.
type personalTodoSnapshot struct {
	ID                    modapi.PersonalTodoID
	Title, Notes          string
	OwnerRequested        bool
	OwnerPriorityOverride bool
	AlreadyTask           bool
	Receipts              []modapi.PersonalTodoMaterialReceipt
}

func (source personalTodoSnapshot) revision() (string, error) {
	raw, err := json.Marshal(source)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("v1:%x", sha256.Sum256(raw)), nil
}

func (source personalTodoSnapshot) newTask(candidate db.TodoRow) db.TodoRow {
	return db.TodoRow{
		ID: candidate.ID, ItemType: db.ItemTypeTask, Title: source.Title, Notes: source.Notes,
		OwnerRequested: source.OwnerRequested, OwnerPriorityOverride: source.OwnerPriorityOverride,
		Origin: candidate.Origin, Quiet: candidate.Quiet, DirectionID: candidate.DirectionID, DirectionStored: candidate.DirectionStored,
		CreatedAt: candidate.CreatedAt, UpdatedAt: candidate.UpdatedAt,
	}
}

// All providers share this lock and reverse lookup. The database key includes
// task_id, so it cannot serialize competing candidates for the same reference.
func (source personalTodoSnapshot) delegate(ctx context.Context, tx pgx.Tx, scope todohandoff.DelegationScope, task *db.TodoRow) (modapi.PersonalTodoDelegation, bool, error) {
	var result modapi.PersonalTodoDelegation
	revision, err := source.revision()
	if err != nil {
		return result, false, err
	}
	ref, err := scope.PersonalTodoRef(source.ID, revision)
	if err != nil {
		return result, false, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, db.PersonalTodoLinkKind+":"+ref); err != nil {
		return result, false, err
	}
	links := db.TaskLinksTx(tx)
	role := db.TaskLinkReference()
	previous, err := links.ListForExternalRef(ctx, db.PersonalTodoLinkKind, ref, &role)
	if err != nil {
		return result, false, err
	}
	var link db.TaskLinkRow
	for _, existing := range previous {
		link = existing
		if existing.TaskID != ref {
			break
		}
	}
	result.TaskID = assistantwire.TaskID(ref)
	if source.AlreadyTask && link.ID == "" && len(source.Receipts) == 0 {
		return result, false, nil
	}
	changed, receipts, err := source.linkMaterials(&link, revision)
	if err != nil {
		return result, false, err
	}
	result.MaterialReceipts = receipts
	if link.ID != "" && (link.TaskID != ref || source.AlreadyTask) {
		result.TaskID = assistantwire.TaskID(link.TaskID)
		if changed {
			_, err = links.UpdateLink(ctx, link.TaskID, link.ID, link.TaskLinkAttributes, time.Now().UTC())
		}
		return result, false, err
	}
	if !source.AlreadyTask {
		if task.ID == "" {
			return result, false, modapi.ErrPersonalTodoConflict
		}
		*task = source.newTask(*task)
		if err := db.CreateTodoTx(ctx, tx, *task); err != nil {
			return result, false, err
		}
		if link.ID != "" {
			if err := links.DeleteLink(ctx, ref, link.ID); err != nil {
				return result, false, err
			}
		}
		result.TaskID = assistantwire.TaskID(task.ID)
	}
	now := time.Now().UTC()
	_, err = links.CreateLink(ctx, db.TaskLinkRow{
		ID: "link_" + randomTaskID(), TaskID: result.TaskID.String(), Kind: db.PersonalTodoLinkKind, ExternalRef: ref,
		TaskLinkAttributes: db.TaskLinkAttributes{Role: role, MetaJSON: link.MetaJSON}, CreatedAt: now, UpdatedAt: now,
	})
	return result, !source.AlreadyTask && err == nil, err
}
