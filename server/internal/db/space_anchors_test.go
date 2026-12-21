package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func anchorRow(id string, active bool) SpaceAnchor {
	return SpaceAnchor{SpaceSlug: "qa-space", ID: id, Title: "Anchor " + id, Active: active, Goal: "Ship the goal",
		Payload: json.RawMessage(`{"projects":[],"relations":[],"boundaries":[],"open":[]}`), UpdatedBy: "test"}
}

func TestSpaceAnchorsCASLimitAndActiveSwitch(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	first, err := d.SaveSpaceAnchor(ctx, anchorRow("first", true), 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 || !first.Active {
		t.Fatalf("first = %+v", first)
	}
	second, err := d.SaveSpaceAnchor(ctx, anchorRow("second", true), 0)
	if err != nil {
		t.Fatal(err)
	}
	old, err := d.SpaceAnchor(ctx, "qa-space", "first")
	if err != nil {
		t.Fatal(err)
	}
	if old.Active || old.Revision != 2 {
		t.Fatalf("previous active card was not deactivated and revision-advanced: %+v", old)
	}
	if _, err := d.SaveSpaceAnchor(ctx, anchorRow("second", false), 0); !errors.Is(err, ErrSpaceAnchorConflict) {
		t.Fatalf("base 0 duplicate: got %v, want conflict", err)
	}
	stale := second
	stale.Title = "stale"
	if _, err := d.SaveSpaceAnchor(ctx, stale, 99); !errors.Is(err, ErrSpaceAnchorRevision) {
		t.Fatalf("stale CAS: got %v", err)
	}
	second.Title = "updated"
	updated, err := d.SaveSpaceAnchor(ctx, second, second.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || updated.Title != "updated" {
		t.Fatalf("updated = %+v", updated)
	}
	if _, err := d.SaveSpaceAnchor(ctx, second, second.Revision); !errors.Is(err, ErrSpaceAnchorRevision) {
		t.Fatalf("reused base revision: got %v", err)
	}
	if err := d.DeleteSpaceAnchor(ctx, "qa-space", "second", 1); !errors.Is(err, ErrSpaceAnchorRevision) {
		t.Fatalf("delete stale: got %v", err)
	}

	for i := 0; i < SpaceAnchorsMost-2; i++ {
		if _, err := d.SaveSpaceAnchor(ctx, anchorRow(fmt.Sprintf("extra-%d", i), false), 0); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	if _, err := d.SaveSpaceAnchor(ctx, anchorRow("second", false), 0); !errors.Is(err, ErrSpaceAnchorConflict) {
		t.Fatalf("base 0 duplicate at the eight-card limit: got %v, want conflict", err)
	}
	if _, err := d.SaveSpaceAnchor(ctx, anchorRow("over-limit", false), 0); !errors.Is(err, ErrSpaceAnchorLimit) {
		t.Fatalf("ninth card: got %v, want limit", err)
	}
	if err := d.DeleteSpaceAnchor(ctx, "qa-space", "second", updated.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SpaceAnchor(ctx, "qa-space", "second"); !errors.Is(err, ErrSpaceAnchorNotFound) {
		t.Fatalf("deleted row: %v", err)
	}
	if err := d.DeleteSpaceAnchor(ctx, "qa-space", "missing", 0); !errors.Is(err, ErrSpaceAnchorNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestSpaceAnchorsActivePartialUniqueIndex(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	var unique bool
	var predicate string
	err := d.pool.QueryRow(ctx, `SELECT i.indisunique, pg_get_expr(i.indpred, i.indrelid)
		FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = 'idx_assistant_space_anchors_one_active'`).Scan(&unique, &predicate)
	if err != nil {
		t.Fatal(err)
	}
	if !unique || predicate != "active" {
		t.Fatalf("one-active index unique=%v predicate=%q", unique, predicate)
	}
	if _, err := d.SaveSpaceAnchor(ctx, anchorRow("active", true), 0); err != nil {
		t.Fatal(err)
	}
	// A raw insert bypasses the component's switch and must still hit the database guarantee.
	_, err = d.pool.Exec(ctx, `INSERT INTO assistant_space_anchors
		(space_slug, id, title, active, goal, payload)
		VALUES ('qa-space', 'raw-active', 'Raw', TRUE, 'Goal', '{}'::jsonb)`)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "23505" {
		t.Fatalf("duplicate active raw insert: %v, want 23505", err)
	}
}
