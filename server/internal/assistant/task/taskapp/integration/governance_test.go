package integration_test

import (
	"encoding/json"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestTaskLinkLifecycleGovernanceRoutes(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	store := repositorystore.New(database)
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true, "leaders": []string{"dir_example"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, row := range []db.TodoRow{
		{ID: "task_alpha", Title: "Alpha rollout", InboxItem: "item_backlink", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_beta", Title: "Beta followup", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_deleted", Title: "Deleted source task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_legacy_null", Title: "Legacy NULL item_type task", CreatedAt: now, UpdatedAt: now},
		{ID: "task_personal", Title: "Personal reminder", ItemType: db.ItemTypePersonal, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	var isNull bool
	if err := database.QueryRow(ctx, `SELECT item_type IS NULL FROM todos WHERE id = $1`, "task_legacy_null").Scan(&isNull); err != nil || !isNull {
		t.Fatalf("expected task_legacy_null to store SQL NULL item_type: isNull=%t err=%v", isNull, err)
	}
	if err := database.DeleteTodo(ctx, "task_deleted"); err != nil {
		t.Fatal(err)
	}
	seedItem := func(it assistant.InboxItem) {
		t.Helper()
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutInboxItem(ctx, it.ID, raw, it.UpdatedAt, it.DoneAt); err != nil {
			t.Fatal(err)
		}
	}
	seedItem(assistant.InboxItem{
		ID: "item_judge", Source: "lark", Title: "Judge candidate", UpdatedAt: now, Last: "j:1",
		Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TaskMatchOf: "j:1", TaskMatchHigh: true},
	})
	seedItem(assistant.InboxItem{
		ID: "item_backlink", Source: "lark", Title: "Legacy backlink item", UpdatedAt: now, Last: "b:1",
		Agent:       &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "task_alpha"},
		TodoForward: &assistant.InboxTodoForward{TodoID: "task_alpha", ForwardedAt: now},
	})
	seedItem(assistant.InboxItem{
		ID: "item_rebind", Source: "github", Title: "Rebind candidate", UpdatedAt: now, Last: "r:1",
		Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "task_alpha"},
		Connector: &assistant.InboxConnector{
			URL: "https://github.com/example/project/pull/99",
		},
	})
	seedItem(assistant.InboxItem{
		ID: "item_orphan_rebind", Source: "lark", Title: "Deleted source task rebind", UpdatedAt: now, Last: "o:1",
		Agent:       &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "task_deleted", TaskMatchOf: "o:1", TaskMatchHigh: true},
		TodoForward: &assistant.InboxTodoForward{TodoID: "task_deleted", ForwardedAt: now},
	})
	seedItem(assistant.InboxItem{
		ID: "item_null_type_rebind", Source: "lark", Title: "Legacy NULL item_type source task rebind", UpdatedAt: now, Last: "n:1",
		Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "task_legacy_null"},
	})
	specialIDs := []string{"lark:70001:msg_1", "github:org/repo#1"}
	for _, sid := range specialIDs {
		seedItem(assistant.InboxItem{
			ID: sid, Source: "lark", Title: "Special ID " + sid, UpdatedAt: now, Last: "s:1",
			Agent: &assistant.InboxAgent{State: assistant.AgentSkipped},
		})
	}
	svc := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	type inboxDetail struct {
		assistant.InboxItem
		w.InboxItemProjection
	}
	type inboxPage struct {
		Cursor string        `json:"cursor"`
		Delta  bool          `json:"delta"`
		Items  []inboxDetail `json:"items"`
	}
	show := func(id string) inboxDetail {
		t.Helper()
		return request[inboxDetail](t, svc, "GET", "/api/v1/inbox/"+url.PathEscape(id), "full", nil, 200)
	}

	// 1. Suggested judge link: persists as suggested, blocks automation, stays visible in projection,
	//    must NOT be promoted by undo (empty archive_id), and promotes cleanly via POST .../confirm
	//    while clearing stale TaskMatchOf/TaskMatchHigh and resisting subsequent judge downgrade.
	applied, blocked, preserved, err := taskapp.PersistGovernedInboxLink(
		ctx, store, "task_alpha", "item_judge", "lark", "Judge candidate", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now,
	)
	if err != nil || !applied || blocked || preserved {
		t.Fatalf("seed suggested judge link: applied=%t blocked=%t preserved=%t err=%v", applied, blocked, preserved, err)
	}
	if taskapp.InboxLinkAllowsAutomation(ctx, store, "task_alpha", "item_judge", "") {
		t.Fatal("suggested link must not allow automation")
	}
	if got := show("item_judge").LinkedTasks; len(got) != 1 || got[0].ID != "task_alpha" {
		t.Fatalf("suggested link should still appear in projection: %+v", got)
	}
	// Undo with empty archive_id must skip non-rejected suggested links rather than silently promoting them.
	skipUndo := request[w.TaskInboxFiling](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/undo", "full",
		w.TaskInboxUndo{Items: []w.TaskInboxArchive{{TaskInboxSelection: w.TaskInboxSelection{ID: "item_judge"}}}}, 200)
	if len(skipUndo.Changed) != 0 || len(skipUndo.Skipped) != 1 || skipUndo.Skipped[0] != "item_judge" {
		t.Fatalf("undo unexpectedly promoted suggested link: %+v", skipUndo)
	}
	if taskapp.InboxLinkAllowsAutomation(ctx, store, "task_alpha", "item_judge", "") {
		t.Fatal("undo promoted suggested link to confirmed")
	}
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_judge/confirm", "read", nil, 403)
	confirmed := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_judge/confirm", "full", nil, 200).Link
	if string(confirmed.ID) != taskapp.InboxLinkID("task_alpha", "item_judge") {
		t.Fatalf("confirm reply: %+v", confirmed)
	}
	if !taskapp.InboxLinkAllowsAutomation(ctx, store, "task_alpha", "item_judge", "") {
		t.Fatal("confirmed link in DB must allow automation")
	}
	if got := show("item_judge"); got.Agent == nil || got.Agent.TodoID != "task_alpha" {
		t.Fatalf("confirm did not mirror TodoID: %+v", got.Agent)
	}
	// Verify stale TaskMatchOf / TaskMatchHigh were cleared in durable storage (P1-5).
	var rawJudge []byte
	if err := database.QueryRow(ctx, `SELECT data FROM inbox_items WHERE id = $1`, "item_judge").Scan(&rawJudge); err != nil {
		t.Fatal(err)
	}
	var storedJudge assistant.InboxItem
	if err := json.Unmarshal(rawJudge, &storedJudge); err != nil {
		t.Fatal(err)
	}
	if storedJudge.Agent == nil || storedJudge.Agent.TaskMatchOf != "" || storedJudge.Agent.TaskMatchHigh {
		t.Fatalf("confirm left stale judge match markers on stored item: %+v", storedJudge.Agent)
	}
	applied, blocked, preserved, err = taskapp.PersistGovernedInboxLink(
		ctx, store, "task_alpha", "item_judge", "lark", "Judge candidate", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceLow(), now.Add(time.Minute),
	)
	if err != nil || applied || blocked || !preserved {
		t.Fatalf("judge after confirm must preserve confirmed: applied=%t blocked=%t preserved=%t err=%v", applied, blocked, preserved, err)
	}
	row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_alpha", string(confirmed.ID), "item_judge")
	if err != nil || !found || row.State != db.TaskLinkStateConfirmed || row.RejectedAt != nil {
		t.Fatalf("confirmed state after judge: found=%t row=%+v err=%v", found, row, err)
	}

	// 2. ManagedLink guard on generic /links CRUD remains intact.
	request[struct{}](t, svc, "DELETE", "/api/v1/tasks/task_alpha/links?id="+string(confirmed.ID), "full", nil, 409)
	request[struct{}](t, svc, "PUT", "/api/v1/tasks/task_alpha/links", "full",
		w.TaskLinkInput{ID: confirmed.ID, Kind: "inbox_item", ExternalRef: "inbox:item_judge", Label: "Override"}, 409)

	// 3. DELETE writes rejected tombstone, clears Agent.TodoID & TodoForward, triggers list delta refresh,
	//    suppresses todos.inbox_item ghost backlink, blocks auto resurrection, and supports undo restoration.
	beforePage := request[inboxPage](t, svc, "GET", "/api/v1/inbox?chain=last&since=0", "full", nil, 200)
	if beforePage.Cursor == "" {
		t.Fatal("expected inbox list cursor")
	}
	request[struct{}](t, svc, "DELETE", "/api/v1/tasks/task_alpha/inbox-items/item_backlink", "full", nil, 204)
	rejRow, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_alpha", taskapp.InboxLinkID("task_alpha", "item_backlink"), "item_backlink")
	if err != nil || !found || rejRow.State != db.TaskLinkStateRejected || rejRow.RejectedAt == nil {
		t.Fatalf("delete must write rejected tombstone: found=%t row=%+v err=%v", found, rejRow, err)
	}
	if taskapp.InboxLinkAllowsAutomation(ctx, store, "task_alpha", "item_backlink", "") {
		t.Fatal("rejected tombstone must block automation")
	}
	detailBacklink := show("item_backlink")
	if len(detailBacklink.LinkedTasks) != 0 {
		t.Fatalf("rejected tombstone must suppress todos.inbox_item backlink, got: %+v", detailBacklink.LinkedTasks)
	}
	if detailBacklink.Agent == nil || detailBacklink.Agent.TodoID != "" || detailBacklink.TodoForward != nil {
		t.Fatalf("delete did not clear in-memory pointers: agent=%+v forward=%+v", detailBacklink.Agent, detailBacklink.TodoForward)
	}
	delta := request[inboxPage](t, svc, "GET", "/api/v1/inbox?chain=last&since="+beforePage.Cursor, "full", nil, 200)
	if !delta.Delta {
		t.Fatalf("expected delta response after unlink: %+v", delta)
	}
	sawBacklinkDelta := false
	for _, it := range delta.Items {
		if it.ID == "item_backlink" && len(it.LinkedTasks) == 0 {
			sawBacklinkDelta = true
		}
	}
	if !sawBacklinkDelta {
		t.Fatalf("list delta did not publish unlinked item_backlink: %+v", delta.Items)
	}
	for _, src := range []links.SourceKind{links.SourceKindJudge(), links.SourceKindURL(), links.SourceKindForward()} {
		applied, blocked, preserved, err = taskapp.PersistGovernedInboxLink(
			ctx, store, "task_alpha", "item_backlink", "lark", "Legacy backlink item", "", "",
			src, links.AuthorityAutomatic(), links.ConfidenceHigh(), now.Add(2*time.Minute),
		)
		if err != nil || applied || !blocked || preserved {
			t.Fatalf("auto write %v resurrected tombstone: applied=%t blocked=%t preserved=%t err=%v", src, applied, blocked, preserved, err)
		}
	}
	// Mixed undo targeting a missing task must fail 404 before mutating archived items.
	linkedArch := request[w.TaskInboxLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items", "full",
		w.TaskInboxLinkInput{Items: []w.TaskInboxSelection{{ID: "item_judge"}}, MarkDone: true}, 200)
	if linkedArch.Undo == nil || len(linkedArch.Undo.Items) != 1 {
		t.Fatalf("archive link setup failed: %+v", linkedArch)
	}
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_missing/inbox-items/undo", "full",
		w.TaskInboxUndo{Items: []w.TaskInboxArchive{
			linkedArch.Undo.Items[0],
			{TaskInboxSelection: w.TaskInboxSelection{ID: "item_backlink"}},
		}}, 404)
	if show("item_judge").DoneAt == nil {
		t.Fatal("mixed undo against missing task mutated archive state before failing 404")
	}
	// Undo unlink restores rejected -> confirmed and clears rejected_at.
	undone := request[w.TaskInboxFiling](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/undo", "full",
		w.TaskInboxUndo{Items: []w.TaskInboxArchive{{TaskInboxSelection: w.TaskInboxSelection{ID: "item_backlink"}}}}, 200)
	if len(undone.Changed) != 1 || undone.Changed[0] != "item_backlink" {
		t.Fatalf("undo unlink reply: %+v", undone)
	}
	restored, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_alpha", taskapp.InboxLinkID("task_alpha", "item_backlink"), "item_backlink")
	if err != nil || !found || restored.State != db.TaskLinkStateConfirmed || restored.RejectedAt != nil {
		t.Fatalf("undo unlink did not restore confirmed state: found=%t row=%+v err=%v", found, restored, err)
	}
	if got := show("item_backlink").LinkedTasks; len(got) != 1 || got[0].ID != "task_alpha" {
		t.Fatalf("restored link missing from projection: %+v", got)
	}

	// 4. Atomic rebind: reject old + confirm new; reject same task (400); roll back on invalid target (404);
	//    allow deleted source task while still rejecting personal source task (404).
	request[w.TaskInboxLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items", "full",
		w.TaskInboxLinkInput{Items: []w.TaskInboxSelection{{ID: "item_rebind"}}}, 200)
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_alpha"}, 400)
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_personal"}, 404)
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_missing"}, 404)
	request[struct{}](t, svc, "POST", "/api/v1/tasks/task_personal/inbox-items/item_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_beta"}, 404)
	stillAlpha, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_alpha", taskapp.InboxLinkID("task_alpha", "item_rebind"), "item_rebind")
	if err != nil || !found || stillAlpha.State != db.TaskLinkStateConfirmed {
		t.Fatalf("failed rebind corrupted source link: found=%t row=%+v err=%v", found, stillAlpha, err)
	}
	rebound := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/item_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_beta"}, 200).Link
	if string(rebound.ID) != taskapp.InboxLinkID("task_beta", "item_rebind") {
		t.Fatalf("rebind returned unexpected record: %+v", rebound)
	}
	oldState, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_alpha", taskapp.InboxLinkID("task_alpha", "item_rebind"), "item_rebind")
	if err != nil || !found || oldState.State != db.TaskLinkStateRejected || oldState.RejectedAt == nil {
		t.Fatalf("rebind did not tombstone old task: found=%t row=%+v err=%v", found, oldState, err)
	}
	newState, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_beta", taskapp.InboxLinkID("task_beta", "item_rebind"), "item_rebind")
	if err != nil || !found || newState.State != db.TaskLinkStateConfirmed || newState.RejectedAt != nil {
		t.Fatalf("rebind did not confirm new task: found=%t row=%+v err=%v", found, newState, err)
	}
	reboundDetail := show("item_rebind")
	if len(reboundDetail.LinkedTasks) != 1 || reboundDetail.LinkedTasks[0].ID != "task_beta" {
		t.Fatalf("rebound item projection should show only task_beta: %+v", reboundDetail.LinkedTasks)
	}
	if reboundDetail.Agent == nil || reboundDetail.Agent.TodoID != "task_beta" {
		t.Fatalf("rebind did not sync Agent.TodoID to task_beta: %+v", reboundDetail.Agent)
	}
	applied, blocked, _, err = taskapp.PersistGovernedInboxLink(
		ctx, store, "task_alpha", "item_rebind", "github", "Rebind candidate", "https://github.com/example/project/pull/99", "github",
		links.SourceKindURL(), links.AuthorityAutomatic(), links.ConfidenceNone(), now.Add(3*time.Minute),
	)
	if err != nil || applied || !blocked {
		t.Fatalf("auto URL match resurrected rebound old task: applied=%t blocked=%t err=%v", applied, blocked, err)
	}
	// Rebind from a deleted source task succeeds, clears stale pointers, and confirms task_beta.
	fromDeleted := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_deleted/inbox-items/item_orphan_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_beta"}, 200).Link
	if string(fromDeleted.ID) != taskapp.InboxLinkID("task_beta", "item_orphan_rebind") {
		t.Fatalf("rebind from deleted source task: %+v", fromDeleted)
	}
	orphanDetail := show("item_orphan_rebind")
	if orphanDetail.Agent == nil || orphanDetail.Agent.TodoID != "task_beta" || orphanDetail.TodoForward != nil {
		t.Fatalf("rebind from deleted source did not sync pointers: agent=%+v forward=%+v", orphanDetail.Agent, orphanDetail.TodoForward)
	}
	// Rebind from a legacy task whose todos.item_type IS NULL succeeds (no NULL scan 500) and tombstones the old task.
	fromNullType := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_legacy_null/inbox-items/item_null_type_rebind/rebind", "full",
		w.TaskInboxRebindInput{ToTaskID: "task_beta"}, 200).Link
	if string(fromNullType.ID) != taskapp.InboxLinkID("task_beta", "item_null_type_rebind") {
		t.Fatalf("rebind from NULL item_type task: %+v", fromNullType)
	}
	nullOld, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_legacy_null", taskapp.InboxLinkID("task_legacy_null", "item_null_type_rebind"), "item_null_type_rebind")
	if err != nil || !found || nullOld.State != db.TaskLinkStateRejected || nullOld.RejectedAt == nil {
		t.Fatalf("NULL item_type source task not tombstoned: found=%t row=%+v err=%v", found, nullOld, err)
	}

	// 5. Special-character inbox_id values containing ':' and percent-encoded '/' & '#' work across all routes.
	for _, sid := range specialIDs {
		escaped := url.PathEscape(sid)
		_, _, _, err := taskapp.PersistGovernedInboxLink(
			ctx, store, "task_alpha", sid, "lark", "Special ID "+sid, "", "",
			links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now,
		)
		if err != nil {
			t.Fatalf("seed special id %q: %v", sid, err)
		}
		conf := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/"+escaped+"/confirm", "full", nil, 200).Link
		if string(conf.ID) != taskapp.InboxLinkID("task_alpha", w.ExternalInboxItemID(sid)) {
			t.Fatalf("confirm special id %q: %+v", sid, conf)
		}
		reb := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_alpha/inbox-items/"+escaped+"/rebind", "full",
			w.TaskInboxRebindInput{ToTaskID: "task_beta"}, 200).Link
		if string(reb.ID) != taskapp.InboxLinkID("task_beta", w.ExternalInboxItemID(sid)) {
			t.Fatalf("rebind special id %q: %+v", sid, reb)
		}
		request[struct{}](t, svc, "DELETE", "/api/v1/tasks/task_beta/inbox-items/"+escaped, "full", nil, 204)
		stRow, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_beta", taskapp.InboxLinkID("task_beta", w.ExternalInboxItemID(sid)), sid)
		if err != nil || !found || stRow.State != db.TaskLinkStateRejected {
			t.Fatalf("delete special id %q: found=%t row=%+v err=%v", sid, found, stRow, err)
		}
		undoRes := request[w.TaskInboxFiling](t, svc, "POST", "/api/v1/tasks/task_beta/inbox-items/undo", "full",
			w.TaskInboxUndo{Items: []w.TaskInboxArchive{{TaskInboxSelection: w.TaskInboxSelection{ID: w.ExternalInboxItemID(sid)}}}}, 200)
		if len(undoRes.Changed) != 1 || string(undoRes.Changed[0]) != sid {
			t.Fatalf("undo special id %q: %+v", sid, undoRes)
		}
	}
}
