package overviewdigest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestKindForID(t *testing.T) {
	tests := []struct {
		id     string
		hasAsk bool
		want   assistantwire.OverviewDigestKind
	}{
		{"todo_ask_ix_1", false, assistantwire.OverviewDigestKindAsk},
		{"todo_ask_ix_1", true, assistantwire.OverviewDigestKindAsk},
		{"todo_od_abcd1234", false, assistantwire.OverviewDigestKindDecision},
		{"todo_od_abcd1234", true, assistantwire.OverviewDigestKindDecision},
		{"todo_manual_1", true, assistantwire.OverviewDigestKindAsk},
		{"todo_manual_1", false, assistantwire.OverviewDigestKindTodo},
		{"", false, assistantwire.OverviewDigestKindTodo},
	}
	for _, tc := range tests {
		if got := overviewdigest.KindForID(tc.id, tc.hasAsk); got != tc.want {
			t.Errorf("KindForID(%q, %v) = %q, want %q", tc.id, tc.hasAsk, got, tc.want)
		}
	}
}

type fakeLifecycleReader struct {
	rows []db.TodoLifecycleColumns
	err  error
}

func (f fakeLifecycleReader) ListOpenTodoLifecycle(context.Context) ([]db.TodoLifecycleColumns, error) {
	return f.rows, f.err
}

func TestLifecycleRows(t *testing.T) {
	review := time.Now().UTC()
	last := review.Add(-time.Hour)
	expiry := review.Add(24 * time.Hour)
	rows := []db.TodoLifecycleColumns{
		{ID: "a", LifecycleState: db.ItemLifecycleExpired, ReviewAt: &review, ExpiresAt: &expiry, LastReviewedAt: &last},
		{ID: "b", LifecycleState: db.ItemLifecycleActive},
	}
	got := overviewdigest.LifecycleRows(context.Background(), fakeLifecycleReader{rows: rows})
	if len(got) != 2 || got["a"].State() != db.ItemLifecycleExpired || got["b"].State() != db.ItemLifecycleActive {
		t.Fatalf("rows = %+v", got)
	}
	if got["a"].ReviewAt() == nil || !got["a"].ReviewAt().Equal(review) {
		t.Fatalf("review clock not mapped: %+v", got["a"])
	}
	if got["a"].ExpiresAt() == nil || !got["a"].ExpiresAt().Equal(expiry) {
		t.Fatalf("expiry clock not mapped: %+v", got["a"])
	}
	if got["a"].LastReviewedAt() == nil || !got["a"].LastReviewedAt().Equal(last) {
		t.Fatalf("last reviewed clock not mapped: %+v", got["a"])
	}
	if got := overviewdigest.LifecycleRows(context.Background(), fakeLifecycleReader{err: errors.New("db down")}); len(got) != 0 {
		t.Fatalf("error reader should yield empty map, got %+v", got)
	}
	if got := overviewdigest.LifecycleRows(context.Background(), nil); len(got) != 0 {
		t.Fatalf("nil reader should yield empty map, got %+v", got)
	}
}

func TestApplyLifecycleRows(t *testing.T) {
	review := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	expiry := review.Add(7 * 24 * time.Hour)
	last := review.Add(-time.Hour)
	reader := fakeLifecycleReader{rows: []db.TodoLifecycleColumns{{
		ID: "todo_ask_one", LifecycleState: db.ItemLifecycleNeedsRecheck,
		ReviewAt: &review, ExpiresAt: &expiry, LastReviewedAt: &last,
	}}}
	stamped := &assistantwire.TodoLifecycle{}
	missing := &assistantwire.TodoLifecycle{}
	overviewdigest.ApplyLifecycleRows(context.Background(), reader, map[string]overviewdigest.LifecycleSink{
		"todo_ask_one": stamped,
		"todo_missing": missing,
	})
	if stamped.LifecycleState != db.ItemLifecycleNeedsRecheck ||
		stamped.ReviewAt.IsZero() || !stamped.ReviewAt.Equal(review) ||
		stamped.ExpiresAt.IsZero() || !stamped.ExpiresAt.Equal(expiry) ||
		stamped.LastReviewedAt.IsZero() || !stamped.LastReviewedAt.Equal(last) {
		t.Fatalf("sink not stamped from LifecycleRows: %+v", stamped)
	}
	if missing.LifecycleState != "" || !missing.ReviewAt.IsZero() || !missing.ExpiresAt.IsZero() || !missing.LastReviewedAt.IsZero() {
		t.Fatalf("sink without a row must stay zero: %+v", missing)
	}
}

func TestTimeValue(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if got := overviewdigest.TimeValue(&at); !got.Equal(at) {
		t.Fatalf("TimeValue(ptr) = %v", got)
	}
	if got := overviewdigest.TimeValue(nil); !got.IsZero() {
		t.Fatalf("TimeValue(nil) = %v, want zero", got)
	}
}
