package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Data-only grants on dashboard pages (Dashboards phase 2, #13020): lets a bound routine (or later a to-do agent)
// write readings and patch declared items on a kept page without owning the page. Cascade-deleted with the page.

const (
	AssistantPageGrantRoutine   = "routine"
	AssistantPageGrantTodoAgent = "todo_agent"
	AssistantPageRightData      = "data"
)

// AssistantPageGrantRow is one data-only grant on a dashboard page.
type AssistantPageGrantRow struct {
	Slots       json.RawMessage
	PageID      string
	GranteeKind string
	GranteeRef  string
	Rights      string
	GrantedBy   string
	CreatedAt   time.Time
}

const assistantPageGrantColumns = `page_id, grantee_kind, grantee_ref, rights, granted_by, created_at, slots`

func scanAssistantPageGrant(row pgx.Row) (*AssistantPageGrantRow, error) {
	var g AssistantPageGrantRow
	err := row.Scan(&g.PageID, &g.GranteeKind, &g.GranteeRef, &g.Rights, &g.GrantedBy, &g.CreatedAt, &g.Slots)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// GrantAssistantPageData grants data-only rights on a kept page to (GranteeKind, GranteeRef). Re-granting updates
// GrantedBy and CreatedAt idempotently. Refuses draft (ErrAssistantPageNotKept), removed (ErrAssistantPageRemoved) and
// missing (ErrAssistantPageNotFound) pages.
func (d *DB) GrantAssistantPageData(ctx context.Context, g AssistantPageGrantRow) (*AssistantPageGrantRow, error) {
	return d.grantAssistantPageData(ctx, g, 0)
}

func grantInitialPageRoutine(ctx context.Context, tx pgx.Tx, page *AssistantPageRow, by string, slots json.RawMessage, at time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO assistant_page_grants
		(page_id, grantee_kind, grantee_ref, rights, granted_by, created_at, slots)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (page_id, grantee_kind, grantee_ref) DO NOTHING`,
		page.ID, AssistantPageGrantRoutine, page.RoutineID, AssistantPageRightData, by, at, slots)
	return err
}

func (d *DB) GrantAssistantPageSlots(ctx context.Context, g AssistantPageGrantRow, version int64) (*AssistantPageGrantRow, error) {
	if version < 1 || len(g.Slots) == 0 || g.GranteeKind != AssistantPageGrantRoutine {
		return nil, ErrPageSlotDenied
	}
	return d.grantAssistantPageData(ctx, g, version)
}

func (d *DB) grantAssistantPageData(ctx context.Context, g AssistantPageGrantRow, version int64) (*AssistantPageGrantRow, error) {
	if g.PageID == "" || g.GranteeRef == "" || g.CreatedAt.IsZero() {
		return nil, errors.New("a page data grant needs a page id, a grantee ref and a time")
	}
	if g.GranteeKind != AssistantPageGrantRoutine && g.GranteeKind != AssistantPageGrantTodoAgent {
		return nil, fmt.Errorf("unknown assistant page grantee kind %q", g.GranteeKind)
	}
	if g.Rights == "" {
		g.Rights = AssistantPageRightData
	}
	if g.Rights != AssistantPageRightData {
		return nil, fmt.Errorf("unknown assistant page grant rights %q", g.Rights)
	}
	g.CreatedAt = g.CreatedAt.UTC().Truncate(time.Microsecond)
	var out *AssistantPageGrantRow
	err := d.pagesTx(ctx, false, func(tx pgx.Tx) error {
		p, err := lockAssistantPage(ctx, tx, g.PageID)
		if err != nil {
			return err
		}
		if err := p.kept(); err != nil {
			return err
		}
		if version != 0 && (p.Version != version || p.Paused || p.RoutineID != g.GranteeRef || !matchesPageSlot(ctx, p)) {
			return ErrPageSlotDenied
		}
		out, err = scanAssistantPageGrant(tx.QueryRow(ctx, `INSERT INTO assistant_page_grants
			(page_id, grantee_kind, grantee_ref, rights, granted_by, created_at,slots)
			VALUES ($1, $2, $3, $4, $5, $6,$7)
			ON CONFLICT (page_id, grantee_kind, grantee_ref) DO UPDATE
				SET granted_by = EXCLUDED.granted_by, created_at = EXCLUDED.created_at,
				slots = COALESCE(EXCLUDED.slots,assistant_page_grants.slots)
			RETURNING `+assistantPageGrantColumns,
			g.PageID, g.GranteeKind, g.GranteeRef, g.Rights, g.GrantedBy, g.CreatedAt, g.Slots))
		return err
	})
	return out, err
}

type pageSlotCommitKey struct{}

type pageSlotCheckKey struct{}

func WithPageSlotCheck(ctx context.Context, matches func(*AssistantPageRow) bool) context.Context {
	return context.WithValue(ctx, pageSlotCheckKey{}, matches)
}

func matchesPageSlot(ctx context.Context, page *AssistantPageRow) bool {
	matches, ok := ctx.Value(pageSlotCheckKey{}).(func(*AssistantPageRow) bool)
	return !ok || matches(page)
}

func OnPageSlotCommit(ctx context.Context, committed func()) context.Context {
	return context.WithValue(ctx, pageSlotCommitKey{}, committed)
}

func pageSlotCommitted(ctx context.Context, err error) {
	if committed, ok := ctx.Value(pageSlotCommitKey{}).(func()); ok && err == nil && ctx.Value(pageSlotTxKey{}) == nil {
		committed()
	}
}

// RevokeAssistantPageData removes a data grant from pageID. Returns true if a grant row was deleted.
func (d *DB) RevokeAssistantPageData(ctx context.Context, pageID, granteeKind, granteeRef string) (bool, error) {
	if pageID == "" || granteeKind == "" || granteeRef == "" {
		return false, nil
	}
	var revoked bool
	err := d.pagesTx(ctx, false, func(tx pgx.Tx) error {
		page, err := lockAssistantPage(ctx, tx, pageID)
		if errors.Is(err, ErrAssistantPageNotFound) {
			if granteeKind == AssistantPageGrantRoutine {
				return ErrPageSlotDenied
			}
			return nil
		}
		if err != nil {
			return err
		}
		if granteeKind == AssistantPageGrantRoutine && (page.RoutineID != granteeRef || page.Status != AssistantPageActive) {
			return ErrPageSlotDenied
		}
		if !matchesPageSlot(ctx, page) {
			return ErrPageSlotDenied
		}
		tag, err := tx.Exec(ctx, `DELETE FROM assistant_page_grants WHERE page_id = $1 AND grantee_kind = $2 AND grantee_ref = $3`,
			pageID, granteeKind, granteeRef)
		if err != nil {
			return err
		}
		revoked = tag.RowsAffected() > 0
		if granteeKind == AssistantPageGrantRoutine && (page.RefreshAskedAt != nil || page.RefreshDevice != "" || page.RefreshID != "") {
			_, err = tx.Exec(ctx, `UPDATE assistant_pages SET refresh_asked_at = NULL, refresh_device = '', refresh_id = NULL WHERE id = $1`, pageID)
		}
		return err
	})
	pageSlotCommitted(ctx, err)
	return revoked && err == nil, err
}

// HasAssistantPageDataGrant reports whether (granteeKind, granteeRef) holds a data grant on pageID.
func (d *DB) HasAssistantPageDataGrant(ctx context.Context, pageID, granteeKind, granteeRef string) (bool, error) {
	if pageID == "" || granteeKind == "" || granteeRef == "" {
		return false, nil
	}
	var exists bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_page_grants
		WHERE page_id = $1 AND grantee_kind = $2 AND grantee_ref = $3 AND rights = $4)`,
		pageID, granteeKind, granteeRef, AssistantPageRightData).Scan(&exists)
	return exists, err
}

// AssistantPageGrants returns all grants currently held on pageID, oldest first.
func (d *DB) AssistantPageGrants(ctx context.Context, pageID string) ([]AssistantPageGrantRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+assistantPageGrantColumns+` FROM assistant_page_grants
		WHERE page_id = $1 ORDER BY created_at, grantee_kind, grantee_ref`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssistantPageGrantRow{}
	for rows.Next() {
		g, err := scanAssistantPageGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}
