package db

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFeedPageUpdatedCardsDoNotStarveProgress(t *testing.T) {
	// DELETE removes the fixture rows but retains index pages that can change a
	// later planner assertion after statistics refresh. Keep this bulk fixture
	// in its own migrated clone, including its table/index/catalog state.
	d, err := Open(context.Background(), migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx := context.Background()
	conversation := fmt.Sprintf("feed-page-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := d.pool.Exec(cleanup, `DELETE FROM assistant_feed WHERE conversation = $1`, conversation); err != nil {
			t.Error(err)
		}
	})
	oldAt := time.Now().UTC().Truncate(time.Microsecond).Add(-3 * time.Hour)
	since, until := oldAt.Add(time.Hour), oldAt.Add(2*time.Hour)
	updated := since.Add(time.Minute)
	// All 500 already-dismissed cards retain the same old at. Their newly
	// persisted updated_at makes them eligible for the incremental request.
	_, err = d.pool.Exec(ctx, `INSERT INTO assistant_feed (id,conversation,at,kind,ref,body,updated_at)
		SELECT $1 || '-' || lpad(n::text,3,'0'),$1,$2,'message','synthetic-item-' || n,
			jsonb_build_object('draft','Old progress','dismissed_at',$3::timestamptz,'dismissal_id','synthetic-decision'),$3
		FROM generate_series(0,499) n`, conversation, oldAt, updated)
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.pool.Exec(ctx, `INSERT INTO assistant_feed (id,conversation,at,kind,ref,body)
		VALUES ($1,$2,$3,'message','synthetic-new-item','{"draft":"New progress"}')`, conversation+"-new", conversation, since.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.FeedPage(ctx, conversation, since, until, time.Time{}, "", 500)
	if err != nil || len(first) != 500 {
		t.Fatalf("first page: %d %v", len(first), err)
	}
	if first[0].ID != conversation+"-000" || first[499].ID != conversation+"-499" {
		t.Fatalf("tie order: %s .. %s", first[0].ID, first[499].ID)
	}
	// A change newer than the frozen window belongs to the next incremental
	// traversal, not a later page of this one.
	_, err = d.pool.Exec(ctx, `UPDATE assistant_feed SET updated_at=$2 WHERE id=$1`, conversation+"-000", until.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	last := first[len(first)-1]
	second, err := d.FeedPage(ctx, conversation, since, until, last.At, last.ID, 500)
	if err != nil || len(second) != 1 || second[0].ID != conversation+"-new" {
		t.Fatalf("second page: %+v %v", second, err)
	}
	seen := map[string]bool{}
	for _, row := range append(first, second...) {
		if seen[row.ID] {
			t.Fatalf("duplicate row: %s", row.ID)
		}
		seen[row.ID] = true
	}
	if len(seen) != 501 {
		t.Fatalf("returned %d rows, want 501", len(seen))
	}
	next, err := d.FeedPage(ctx, conversation, until, until.Add(2*time.Minute), time.Time{}, "", 500)
	if err != nil || len(next) != 1 || next[0].ID != conversation+"-000" {
		t.Fatalf("next change window: %+v %v", next, err)
	}
	// Legacy pagination is deliberately unchanged, including its old-row
	// selection; only clients opting into FeedPage use the stable boundary.
	legacy, err := d.Feed(ctx, conversation, since, 500)
	if err != nil || len(legacy) != 500 || legacy[0].ID != conversation+"-000" {
		t.Fatalf("legacy feed changed: %+v %v", legacy, err)
	}
}

func TestFeedPageSentAndDismissedCardListedOnce(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	conversation := fmt.Sprintf("feed-page-sent-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := d.pool.Exec(cleanup, `DELETE FROM assistant_feed WHERE conversation=$1`, conversation); err != nil {
			t.Error(err)
		}
	})
	old := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
	since, until := old.Add(time.Minute), old.Add(10*time.Minute)
	_, err := d.pool.Exec(ctx, `INSERT INTO assistant_feed (id,conversation,at,kind,ref,body,sent_at,updated_at)
		VALUES ($1,$1,$2,'message','synthetic-item','{}',$3,$3)`, conversation, old, since.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := d.FeedPage(ctx, conversation, since, until, time.Time{}, "", 500)
	if err != nil || len(rows) != 1 {
		t.Fatalf("card counted twice: %+v %v", rows, err)
	}
}

func TestFeedPageIncludesDispatchedPlanAtItsOriginalPosition(t *testing.T) {
	d, err := Open(t.Context(), migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
	since, until := at.Add(time.Minute), at.Add(10*time.Minute)
	plan := TaskPlanRow{ID: "plan", Conversation: "conversation", State: "open", Tasks: []byte("[]"), CreatedAt: at, UpdatedAt: at}
	if err := d.CreateTaskPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	item := FeedRow{ID: "feed-plan", Conversation: plan.Conversation, At: at, Kind: "plan", Ref: plan.ID, Body: []byte("{}")}
	if err := d.AppendFeed(ctx, item); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.UpdateTaskPlan(ctx, plan.ID, "open", "started", plan.Tasks, since.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	handoff := FeedRow{ID: "feed-handoff", Conversation: plan.Conversation, At: at.Add(-time.Second), Kind: "machine_handoff", Body: []byte("{}")}
	if err := d.AppendFeed(ctx, handoff); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.UpdateMachineHandoff(ctx, handoff.ID, handoff.Body, []byte(`{"updated":true}`), since.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("update machine handoff: %v %v", ok, err)
	}
	check := func(rows []FeedRow, err error) {
		t.Helper()
		if err != nil || len(rows) != 2 || rows[0].ID != handoff.ID || !rows[0].At.Equal(handoff.At) ||
			rows[1].ID != item.ID || !rows[1].At.Equal(item.At) {
			t.Fatalf("expected both changed cards at their original positions: %+v %v", rows, err)
		}
	}
	check(d.FeedPage(ctx, plan.Conversation, since, until, time.Time{}, "", 5))
	check(d.Feed(ctx, plan.Conversation, since, 5))
}

// FeedOpen keeps, from before a bounded feed read's window, only the cards that still ask something of the owner:
// an open plan, an unfinished to-do's task and start_remedy cards, an unsent and undismissed message card (#23048).
func TestFeedOpenKeepsOnlyCardsThatStillAsk(t *testing.T) {
	d, err := Open(t.Context(), migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	since := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	old := since.Add(-time.Hour)
	for _, p := range []TaskPlanRow{{ID: "plan-open", State: "open"}, {ID: "plan-started", State: "started"}} {
		p.Conversation, p.Tasks, p.CreatedAt, p.UpdatedAt = "window-chat", []byte("[]"), old, old
		if err := d.CreateTaskPlan(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title, done_at) VALUES
		('todo-open', 'Synthetic open task', NULL), ('todo-done', 'Synthetic done task', $1)`, old); err != nil {
		t.Fatal(err)
	}
	sent, dismissed := `{"draft":"Synthetic reply","sent_at":"2026-01-01T00:00:00Z"}`, `{"draft":"Synthetic reply","dismissed_at":"2026-01-01T00:00:00Z"}`
	for _, c := range []FeedRow{
		{ID: "a-plan-open", Kind: "plan", Ref: "plan-open"}, {ID: "b-plan-started", Kind: "plan", Ref: "plan-started"},
		{ID: "c-task-open", Kind: "task", Ref: "todo-open"}, {ID: "d-task-done", Kind: "task", Ref: "todo-done"},
		{ID: "e-remedy-open", Kind: "start_remedy", Ref: "todo-open"}, {ID: "f-draft", Kind: "message", Ref: "synthetic-item"},
		{ID: "g-dismissed", Kind: "message", Ref: "synthetic-item", Body: []byte(dismissed)},
		{ID: "h-sent", Kind: "message", Ref: "synthetic-item", Body: []byte(sent)},
		{ID: "i-receipt", Kind: "receipt", Ref: "todo-open"},
		{ID: "j-recent", Kind: "message", Ref: "synthetic-item", At: since.Add(time.Minute)},
		{ID: "k-before-floor", Kind: "message", Ref: "synthetic-item", At: old.Add(-2 * time.Hour)},
		{ID: "l-other-chat", Conversation: "other-chat", Kind: "message", Ref: "synthetic-item"},
	} {
		c.Conversation, c.At = cmp.Or(c.Conversation, "window-chat"), cmp.Or(c.At, old)
		if err := d.AppendFeed(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(rows []FeedRow, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, row := range rows {
			out = append(out, row.ID)
		}
		return strings.Join(out, " ")
	}
	floor := old.Add(-time.Hour)
	if got := ids(d.FeedOpen(ctx, "window-chat", floor, since, 500)); got != "a-plan-open c-task-open e-remedy-open f-draft" {
		t.Fatalf("open cards: %q", got)
	}
	// A card exactly at the window's start is still before it; the limit keeps the newest, oldest first.
	if got := ids(d.FeedOpen(ctx, "window-chat", floor, old, 2)); got != "e-remedy-open f-draft" {
		t.Fatalf("limited open cards: %q", got)
	}
	if got := ids(d.FeedOpen(ctx, "window-chat", old, since, 500)); got != "" {
		t.Fatalf("cards at the clear floor are after it: %q", got)
	}
}
