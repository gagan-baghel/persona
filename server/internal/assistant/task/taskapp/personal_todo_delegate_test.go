package taskapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/todohandoff"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

// No source row exists here. Only the reference lock can serialize these
// independent transactions, even when the candidates have different IDs.
func TestPersonalTodoDelegationFromSnapshot(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	const id = "Item-A"
	source := personalTodoSnapshot{ID: id, Title: "Read the report", OwnerRequested: true}
	revision, err := source.revision()
	if err != nil {
		t.Fatal(err)
	}
	scope := todohandoff.NewDelegationScope(db.PersonalTodoLinkKind, id, revision)
	type attempt struct {
		result  modapi.PersonalTodoDelegation
		created bool
		err     error
	}
	delegate := func(s personalTodoSnapshot, allowed todohandoff.DelegationScope, candidate string) (a attempt) {
		now := time.Now().UTC()
		task := db.TodoRow{ID: candidate, CreatedAt: now, UpdatedAt: now}
		a.err = database.Transaction(ctx, func(tx pgx.Tx) error {
			var err error
			a.result, a.created, err = s.delegate(ctx, tx, allowed, &task)
			return err
		})
		return a
	}
	start := make(chan struct{})
	results := make(chan attempt, 6)
	for i := range cap(results) {
		go func() {
			<-start
			results <- delegate(source, scope, fmt.Sprintf("task_%d", i))
		}()
	}
	close(start)
	created := 0
	var taskID string
	for range cap(results) {
		a := <-results
		if a.created {
			created++
		}
		if taskID == "" {
			taskID = a.result.TaskID.String()
		}
		if a.err != nil || taskID == "" || a.result.TaskID.String() != taskID {
			t.Errorf("inconsistent delegation: %+v, want %s", a, taskID)
		}
	}
	if created != 1 {
		t.Fatalf("created %d tasks", created)
	}
	readLink := func() db.TaskLinkRow {
		t.Helper()
		links, err := database.TaskLinks().ListForExternalRef(ctx, db.PersonalTodoLinkKind, id, nil)
		if err != nil || len(links) != 1 || links[0].TaskID != taskID {
			t.Fatalf("links = %+v, task = %q, err = %v", links, taskID, err)
		}
		return links[0]
	}
	before := readLink()
	current := source
	const url = "https://example.com/report"
	current.Receipts = []modapi.PersonalTodoMaterialReceipt{{URL: url, CanonicalRef: url, ReadRevision: "r2"}}
	next, err := current.revision()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		allowed todohandoff.DelegationScope
		want    error
	}{
		{"no permission", todohandoff.DelegationScope{}, todohandoff.ErrDelegationDenied},
		{"another source", todohandoff.NewDelegationScope("issue", id, ""), todohandoff.ErrDelegationDenied},
		{"another item", todohandoff.NewDelegationScope(db.PersonalTodoLinkKind, "item-a", ""), todohandoff.ErrDelegationDenied},
		{"stale selection", scope, modapi.ErrPersonalTodoConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := delegate(current, tc.allowed, "unused")
			if !errors.Is(a.err, tc.want) || a.created || a.result.TaskID != "" || len(a.result.MaterialReceipts) != 0 {
				t.Fatalf("delegation = %+v, want %v without disclosing the existing task", a, tc.want)
			}
		})
	}
	if !reflect.DeepEqual(readLink(), before) {
		t.Fatal("refused delegation changed the link")
	}
	scope = todohandoff.NewDelegationScope(db.PersonalTodoLinkKind, id, next)
	a := delegate(current, scope, "unused")
	after := readLink()
	var meta struct {
		Revision string `json:"source_revision"`
	}
	if err := json.Unmarshal(after.MetaJSON, &meta); err != nil || meta.Revision != next || after.ID != before.ID ||
		a.err != nil || a.created || a.result.TaskID.String() != taskID || !reflect.DeepEqual(a.result.MaterialReceipts, current.Receipts) {
		t.Fatalf("refresh = %+v, link = %s, err = %v", a, after.MetaJSON, err)
	}
	if stale := delegate(source, scope, "unused"); !errors.Is(stale.err, modapi.ErrPersonalTodoConflict) || !reflect.DeepEqual(readLink(), after) {
		t.Fatalf("stale snapshot regressed the link: %+v", stale)
	}
	if rows, err := database.ListTodos(ctx); err != nil || len(rows) != 1 || rows[0].ID != taskID || rows[0].Title != source.Title {
		t.Fatalf("stored tasks = %+v, %v", rows, err)
	}
}
