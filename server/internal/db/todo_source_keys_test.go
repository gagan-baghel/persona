package db

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSourceTodoConcurrentCreationAndScopeIsolation(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	var created atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make(chan string, 32)
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			row, inserted, err := d.CreateSourceTodo(ctx, "owner-A/extension-A", "connector-A", "message-42", TodoRow{ID: fmt.Sprintf("source_todo_%d", i), Title: "Follow up", CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Errorf("create: %v", err)
				return
			}
			if inserted {
				created.Add(1)
			}
			if row.Kind != "" || row.PlanID != "" || row.PartOf != "" || row.Origin != "" {
				t.Errorf("not an ordinary personal to-do: %+v", row)
			}
			ids <- row.ID
		}()
	}
	close(start)
	wg.Wait()
	close(ids)
	if created.Load() != 1 {
		t.Fatalf("created %d, want 1", created.Load())
	}
	var id string
	for got := range ids {
		if id == "" {
			id = got
		}
		if got != id {
			t.Fatalf("different ids: %s / %s", id, got)
		}
	}
	for i, scope := range []string{"owner-B/extension-A", "owner-A/extension-B"} {
		row, inserted, err := d.CreateSourceTodo(ctx, scope, "connector-A", "message-42", TodoRow{ID: fmt.Sprintf("scoped_%d", i), Title: "Other scope", CreatedAt: now, UpdatedAt: now})
		if err != nil || !inserted || row.ID == id {
			t.Fatalf("scope isolation: %+v %v %v", row, inserted, err)
		}
	}
	row, inserted, err := d.CreateSourceTodo(ctx, "owner-A/extension-A", "connector-B", "message-42", TodoRow{ID: "other_source", Title: "Other source", CreatedAt: now, UpdatedAt: now})
	if err != nil || !inserted || row.ID == id {
		t.Fatalf("source isolation: %+v %v %v", row, inserted, err)
	}
	var count int
	if err := d.pool.QueryRow(ctx, "SELECT count(*) FROM todos").Scan(&count); err != nil || count != 4 {
		t.Fatalf("rows=%d err=%v", count, err)
	}
}

func TestSourceTodoRollbackAndDeletedReplay(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	bad := TodoRow{ID: "bad", Title: "Invalid", ItemType: "invalid", CreatedAt: now, UpdatedAt: now}
	if _, _, err := d.CreateSourceTodo(ctx, "owner", "connector-A", "message-42", bad); err == nil {
		t.Fatal("invalid row accepted")
	}
	good := TodoRow{ID: "good", Title: "Original", CreatedAt: now, UpdatedAt: now}
	row, created, err := d.CreateSourceTodo(ctx, "owner", "connector-A", "message-42", good)
	if err != nil || !created {
		t.Fatalf("claim was not rolled back: %+v %v %v", row, created, err)
	}
	good.ID = "replacement"
	good.Title = "Changed"
	row, created, err = d.CreateSourceTodo(ctx, "owner", "connector-A", "message-42", good)
	if err != nil || created || row.ID != "good" || row.Title != "Original" {
		t.Fatalf("replay changed original: %+v %v %v", row, created, err)
	}
	if _, err := d.pool.Exec(ctx, "DELETE FROM todos WHERE id='good'"); err != nil {
		t.Fatal(err)
	}
	if _, created, err = d.CreateSourceTodo(ctx, "owner", "connector-A", "message-42", good); err != ErrTodoNotFound || created {
		t.Fatalf("deleted replay: created=%v err=%v", created, err)
	}
}
