package taskapp

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestPersonalTodoClassification(test *testing.T) {
	when := time.Now()
	for _, example := range []struct {
		name                string
		row                 db.TodoRow
		captured, execution bool
		personal, task      bool
	}{
		{"legacy checklist", db.TodoRow{}, false, false, true, false},
		{"personal materials are not execution", db.TodoRow{ItemType: db.ItemTypePersonal, Notes: "https://github.com/example/app/issues/1"}, true, false, true, false},
		{"explicit task", db.TodoRow{ItemType: " task "}, false, false, false, true},
		{"legacy task kind", db.TodoRow{Kind: db.ItemTypeTask}, false, false, false, true},
		{"task with only a date", db.TodoRow{ItemType: db.ItemTypeTask, DueDate: &when}, false, false, true, true},
		{"task with only a priority", db.TodoRow{ItemType: db.ItemTypeTask, Priority: db.PriorityHigh}, false, false, true, true},
		{"legacy origin", db.TodoRow{Origin: "conversation"}, false, false, false, true},
		{"task evidence alone", db.TodoRow{}, false, true, false, true},
		{"captured then promoted", db.TodoRow{ItemType: db.ItemTypeTask}, true, false, true, true},
		{"personal with a plan", db.TodoRow{ItemType: db.ItemTypePersonal, PlanID: "plan"}, false, false, true, true},
		{"schedule and execution", db.TodoRow{RemindAt: &when}, false, true, true, true},
		{"scheduled dependency", db.TodoRow{DueDate: &when, After: []string{"parent"}}, false, false, true, true},
		{"external run", db.TodoRow{DueAt: &when, ExternalRun: &assistantwire.TodoExternalRun{}}, false, false, true, true},
		{"waiting with priority", db.TodoRow{Priority: db.PriorityHigh, WaitingKind: "vendor"}, false, false, true, true},
		{"concern", db.TodoRow{Kind: db.KindConcern, DueAt: &when}, true, true, false, false},
		{"question", db.TodoRow{ID: "todo_ask_example", ItemType: db.ItemTypePersonal}, true, true, false, false},
		{"legacy question", db.TodoRow{ID: "ask:example", RemindAt: &when}, false, false, false, false},
	} {
		test.Run(example.name, func(test *testing.T) {
			class := ClassifyTodo(example.row, example.captured, example.execution)
			if class.HasPersonal() != example.personal || class.HasTask() != example.task {
				test.Fatalf("got %+v; want personal=%t task=%t", class, example.personal, example.task)
			}
		})
	}
}

func TestPersonalTodoLinkKeepsEvidenceOnPartialRefresh(test *testing.T) {
	const first = "https://github.com/example/app/issues/4"
	const second = "https://github.com/example/app/issues/5"
	const third = "https://github.com/example/app/issues/6"
	link := db.TaskLinkRow{TaskLinkAttributes: db.TaskLinkAttributes{MetaJSON: json.RawMessage(`{"other":{"keep":true},"material_receipts":[
		{"url":"` + first + `","canonical_ref":"` + first + `","read_revision":"r10","digest_id":"current"},
		{"url":"` + second + `","read_revision":"r1","digest_id":"saved"}]}`)}}
	snapshot := personalTodoSnapshot{ID: "source", Receipts: []modapi.PersonalTodoMaterialReceipt{
		{URL: first + "?from=chat", CanonicalRef: first, ReadRevision: "r2", DigestID: "stale"},
		{URL: third, CanonicalRef: third, ReadRevision: "r1", DigestID: "new"},
	}}
	revision, err := snapshot.revision()
	if err != nil {
		test.Fatal(err)
	}
	changed, receipts, err := snapshot.linkMaterials(&link, revision)
	if err != nil || !changed || len(receipts) != 3 || receipts[0].DigestID != "current" || receipts[1].DigestID != "saved" || receipts[2].DigestID != "new" {
		test.Fatalf("merged receipts = %+v, changed=%t, err=%v", receipts, changed, err)
	}
	var meta struct{ Other struct{ Keep bool } }
	if err := json.Unmarshal(link.MetaJSON, &meta); err != nil || !meta.Other.Keep {
		test.Fatalf("lost unrelated metadata: %s, %v", link.MetaJSON, err)
	}
	if changed, replay, err := snapshot.linkMaterials(&link, revision); err != nil || changed || !slices.Equal(replay, receipts) {
		test.Fatalf("replaying a partial refresh changed the link: %+v, %v", replay, err)
	}
}
