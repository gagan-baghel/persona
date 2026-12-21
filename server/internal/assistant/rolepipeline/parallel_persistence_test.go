package rolepipeline

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Use the Manager's actual JSON and revision store. Only the task membership
// hooks and the worker identities are fixtures. No node or provider is needed.
type persistedReview struct {
	*deliveryFixture
	store *db.DB
	id    string
}

func (h *persistedReview) Load(ctx context.Context) (*assistantwire.RolePipeline, error) {
	row, err := h.store.TodoRolePipeline(ctx, h.id)
	if err != nil {
		return nil, err
	}
	var p assistantwire.RolePipeline
	if err := json.Unmarshal(row.Pipeline, &p); err != nil {
		return nil, err
	}
	p.Revision = row.Revision
	return &p, nil
}

func (h *persistedReview) Save(ctx context.Context, p *assistantwire.RolePipeline, expected int64, now time.Time) (*assistantwire.RolePipeline, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	row, err := h.store.PutTodoRolePipeline(ctx, h.id, raw, expected, now)
	if errors.Is(err, db.ErrTodoRolePipelineConflict) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, err
	}
	p.Revision = row.Revision
	return p, nil
}

func TestParallelReportAfterPostgresReload(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires PERSONA_TEST_DATABASE_URL")
	}
	ctx, now := t.Context(), time.Now()
	id := "parallel-" + rand.Text()
	open := func() *persistedReview {
		t.Helper()
		store, err := db.Open(ctx, url, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		return &persistedReview{deliveryFixture: &deliveryFixture{}, store: store, id: id}
	}
	original := parallelPipeline(t, 2, "@review", "@qa")
	original.TodoID = assistantwire.RolePipelineTodoID(id)
	if !SeatStarted(original, 1, "@review", "runner-a", "worker", now) ||
		!SeatStarted(original, 1, "@qa", "runner-a", "sibling", now) {
		t.Fatal("could not bind the two fixture reviewers")
	}
	first := open()
	_, err := first.Save(ctx, original, 0, now)
	first.store.Close()
	if err != nil {
		t.Fatal(err)
	}

	h := open()
	defer h.store.Close()
	defer h.store.DeleteTodoRolePipeline(ctx, id)
	p, err := h.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	head := LastProducedHead(p)
	if head == "" || len(p.Stages[1].VerifySeats) != 2 {
		t.Fatal("lost the persisted review round")
	}
	// A blocked report can come from a worker that never saw the checkout.
	// The owner path and the bound worker path must both preserve the lock.
	blocked := assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptBlocked, Head: strings.Repeat("b", 40), SeatRole: "@review"}
	for _, origin := range []*assistantwire.RolePipeline{nil, original} {
		req := assistantwire.RolePipelineReceiptRequest{Receipt: blocked, ExpectedRevision: p.Revision}
		if _, _, err := SubmitReceipt(ctx, h, req, origin, now); !errors.Is(err, ErrInvalid) {
			t.Fatalf("foreign commit: %v", err)
		}
	}
	// Keep the same role, session name and commit but move its binding to
	// another computer. A report authenticated before the move is now stale.
	p.Stages[1].VerifySeats[0].MachineID = "runner-b"
	assigned, err := h.Save(ctx, p, p.Revision, now)
	if err != nil {
		t.Fatal(err)
	}
	req := assistantwire.RolePipelineReceiptRequest{Receipt: seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass)}
	if _, _, err := SubmitReceipt(ctx, h, req, original, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("old reviewer reported on the replacement's behalf: %v", err)
	}
	stored, err := h.Load(ctx)
	if err != nil || stored.Revision != original.Revision+1 || len(stored.Attempts) != len(original.Attempts) || h.releases != 0 {
		t.Fatalf("refusal changed the persisted round or released a worker: %v", err)
	}
	for _, role := range []string{"@qa", "@review"} {
		req.Receipt = seatReceipt(1, role, head, assistantwire.RoleVerdictPass)
		if _, _, err := SubmitReceipt(ctx, h, req, assigned, now); err != nil {
			t.Fatalf("valid report from %s: %v", role, err)
		}
	}
	got, err := h.Load(ctx)
	if err != nil || got.State != assistantwire.RolePipelinePendingReview || h.releases != 2 {
		t.Fatalf("expected pending approval after both seats were released: %v", err)
	}
}
