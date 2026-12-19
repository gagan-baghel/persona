package integration_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
)

func oldNoiseItem(id string, at time.Time) assistant.InboxItem {
	item := newItem(id, at)
	item.Kind, item.Tier = assistant.KindMail, assistant.TierNoise
	return item
}

func collectInbox(t *testing.T, s *assistant.Service, round w.InboxRound) {
	t.Helper()
	if err := s.InboxCollected(t.Context(), round); err != nil {
		t.Fatal(err)
	}
}

func ageOutItems(t *testing.T, s *assistant.Service, path string) []assistant.InboxItem {
	t.Helper()
	return request[struct {
		Items []assistant.InboxItem
	}](t, s, "GET", path, "", "", 200).Items
}

func checkAgedOut(t *testing.T, it assistant.InboxItem, updatedAt time.Time) {
	t.Helper()
	if it.DoneAt == nil || it.DoneBy != "aged_out" || it.Now != "done_aged_out" ||
		it.Status != "" || !it.UpdatedAt.Equal(updatedAt) ||
		!slices.ContainsFunc(it.Chain, func(e assistant.InboxChainEntry) bool {
			return e.Kind == assistant.ChainDone && e.By == "aged_out" && e.At.Equal(*it.DoneAt)
		}) {
		t.Fatalf("aged-out row: %+v", it)
	}
}

func TestInboxNoiseAgeOutPersistsAndCanBeUndone(t *testing.T) {
	st := openStore(t)
	old := time.Now().UTC().Add(-8 * 24 * time.Hour)
	ids := []string{"mail:noise-1", "mail:noise-2"}
	seedItems(t, st, oldNoiseItem(ids[0], old), oldNoiseItem(ids[1], old))
	var mu sync.Mutex
	var pushes []w.InboxChanged
	s := newServiceWithHub(st, testHub{onInboxChanged: func(change w.InboxChanged) {
		mu.Lock()
		defer mu.Unlock()
		pushes = append(pushes, change)
	}})
	before := ageOutItems(t, s, "/api/v1/inbox")
	if len(before) != len(ids) {
		t.Fatalf("open rows before sweep: %+v", before)
	}
	for _, it := range before {
		if it.DoneAt != nil || it.Status != assistant.StatusNoise || it.Now != assistant.NowFolded {
			t.Fatalf("row before sweep: %+v", it)
		}
	}

	round := w.InboxRound{Round: w.RoundPoll}
	collectInbox(t, s, round)
	mu.Lock()
	changes := slices.Clone(pushes)
	mu.Unlock()
	if len(changes) != 1 || len(changes[0].Items) != len(ids) {
		t.Fatalf("sweep should publish one change for both rows: %+v", changes)
	}
	pushedIDs := []string{changes[0].Items[0].ID, changes[0].Items[1].ID}
	slices.Sort(pushedIDs)
	if !slices.Equal(pushedIDs, ids) {
		t.Fatalf("sweep pushed IDs %v, want %v", pushedIDs, ids)
	}
	after := ageOutItems(t, s, "/api/v1/inbox")
	if len(after) != len(ids) {
		t.Fatalf("listed rows after sweep: %+v", after)
	}
	for _, it := range after {
		checkAgedOut(t, it, old)
	}
	if !after[0].DoneAt.Equal(*after[1].DoneAt) {
		t.Fatalf("sweep filed the rows at different times: %v, %v", after[0].DoneAt, after[1].DoneAt)
	}

	restarted := newService(st)
	history := ageOutItems(t, restarted, "/api/v1/inbox/done")
	if len(history) != len(ids) || history[0].ID != ids[1] || history[1].ID != ids[0] {
		t.Fatalf("done history after restart: %+v", history)
	}
	for _, it := range history {
		checkAgedOut(t, it, old)
	}
	reloaded := ageOutItems(t, restarted, "/api/v1/inbox")
	if len(reloaded) != len(ids) {
		t.Fatalf("listed rows after restart: %+v", reloaded)
	}
	for _, it := range reloaded {
		checkAgedOut(t, it, old)
		path := "/api/v1/inbox/" + it.ID + "/done"
		reopened := request[assistant.InboxItem](t, restarted, "POST", path, `{"done":false}`, "", 200)
		if reopened.DoneAt != nil || reopened.DoneBy != "" || reopened.Now != assistant.NowFolded {
			t.Fatalf("undo age-out: %+v", reopened)
		}
	}

	collectInbox(t, restarted, round)
	reopened := ageOutItems(t, restarted, "/api/v1/inbox")
	if len(reopened) != len(ids) {
		t.Fatalf("listed rows after undo and another sweep: %+v", reopened)
	}
	for _, it := range reopened {
		if it.DoneAt != nil || it.DoneBy != "" || it.Now != assistant.NowFolded || !it.UpdatedAt.Equal(old) {
			t.Fatalf("reopened row should stay folded and retain its activity time: %+v", it)
		}
	}
}

func TestInboxNoiseAgeOutKeepsIneligibleItems(t *testing.T) {
	st := openStore(t)
	now := time.Now().UTC()
	old := now.Add(-30 * 24 * time.Hour)
	tests := []struct {
		id   string
		edit func(*assistant.InboxItem)
	}{
		// #25965: the noise review window is 24h, so a recent row is hours old, not days.
		{"recent", func(it *assistant.InboxItem) { it.UpdatedAt = now.Add(-6 * time.Hour) }},
		{"action", func(it *assistant.InboxItem) { it.Tier = assistant.TierAction }},
		{"fyi", func(it *assistant.InboxItem) { it.Tier = assistant.TierFYI }},
		{"untriaged", func(it *assistant.InboxItem) { it.Tier = "" }},
		{"user-folder", func(it *assistant.InboxItem) { it.Folder, it.FolderBy = "Projects", assistant.FolderByUser }},
		{"merged-member", func(it *assistant.InboxItem) { it.MergedInto = "action" }},
		{"handoff", func(it *assistant.InboxItem) { it.Handoffs = []assistant.InboxHandoff{{SessionID: "session"}} }},
		{"follow-up", func(it *assistant.InboxItem) { it.Follow = &assistant.InboxFollow{CheckAt: &now} }},
		{"handling", func(it *assistant.InboxItem) {
			it.Handling = &assistant.InboxHandling{State: assistant.HandlingWaiting}
		}},
		{"deferred", func(it *assistant.InboxItem) { it.Agent = &assistant.InboxAgent{DeferredAt: &now} }},
		{"task-agent", func(it *assistant.InboxItem) { it.Agent = &assistant.InboxAgent{TodoID: "task"} }},
		{"task-forward", func(it *assistant.InboxItem) { it.TodoForward = &assistant.InboxTodoForward{TodoID: "task"} }},
		{"task-parent", func(it *assistant.InboxItem) {
			it.Parent = &assistant.InboxParent{Kind: assistant.ParentTodo, ID: "task"}
		}},
		{"todo-backlink", nil},
		{"task-link", nil},
	}
	var items []assistant.InboxItem
	for _, tc := range tests {
		it := oldNoiseItem(tc.id, old)
		if tc.edit != nil {
			tc.edit(&it)
		}
		items = append(items, it)
	}
	model := oldNoiseItem("model-folder", old)
	model.Folder, model.FolderBy = "Projects", assistant.FolderByModel
	seedItems(t, st, append(items, model)...)
	ctx := t.Context()
	for _, todo := range []db.TodoRow{
		{ID: "backlink", InboxItem: "todo-backlink", ItemType: db.ItemTypeTask, Title: "Backlink", CreatedAt: now, UpdatedAt: now},
		{ID: "task", ItemType: db.ItemTypeTask, Title: "Linked task", CreatedAt: now, UpdatedAt: now},
	} {
		if err := st.CreateTodo(ctx, todo); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.TaskLinks().CreateLink(ctx, db.TaskLinkRow{
		ID: "reference", TaskID: "task", Kind: "inbox_item", ExternalRef: "task-link",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkReference(), MetaJSON: []byte(`{"inbox_item_id":"task-link"}`)},
		CreatedAt:          now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	s := newService(st)
	collectInbox(t, s, w.InboxRound{Round: w.RoundPoll})
	if st.linkReads != 1 {
		t.Fatalf("sweep read task links %d times, want one batch", st.linkReads)
	}
	history := ageOutItems(t, s, "/api/v1/inbox/done")
	if len(history) != 1 || history[0].ID != model.ID {
		t.Fatalf("only the model-filed row should age out: %+v", history)
	}
	checkAgedOut(t, history[0], old)
	listed := ageOutItems(t, s, "/api/v1/inbox")
	byID := make(map[string]assistant.InboxItem, len(listed))
	for _, it := range listed {
		byID[it.ID] = it
	}
	for _, it := range items {
		if it.MergedInto != "" {
			continue // the member is hidden from the list and was checked through done history
		}
		if got, ok := byID[it.ID]; !ok || got.DoneAt != nil || got.DoneBy != "" {
			t.Errorf("ineligible row %s was not kept open: %+v", it.ID, got)
		}
	}
}

func TestInboxNoiseAgeOutAllowsNewThreadActivity(t *testing.T) {
	st := openStore(t)
	now := time.Now().UTC()
	previous := connector.InboxThing{Thread: "example-thread", Last: "old", Title: "Example thread",
		Kind: "notice", At: now.Add(-8 * 24 * time.Hour), Tier: connector.TierNoise}
	item := oldNoiseItem("example:old", previous.At)
	item.Source, item.Account, item.AccountName = "example", "example", "Example"
	item.Kind, item.Title, item.Last, item.TriagedAt = previous.Kind, previous.Title, previous.Last, previous.Last
	item.Connector = &assistant.InboxConnector{Thread: previous.Thread}
	seedItems(t, st, item)
	s := newService(st)

	collectInbox(t, s, w.InboxRound{Round: w.RoundPoll})
	const list = "/api/v1/inbox?sources=all"
	rows := ageOutItems(t, s, list)
	if len(rows) != 1 || rows[0].ID != item.ID {
		t.Fatalf("rows after normal collection: %+v", rows)
	}
	checkAgedOut(t, rows[0], previous.At)

	latest := previous
	latest.At, latest.Last = now, "new"
	src := w.InboxSource{ID: item.Source, Name: item.AccountName, Things: []connector.InboxThing{previous, latest}}
	collectInbox(t, s, w.InboxRound{Round: w.RoundPoll, Sources: []w.InboxSource{src}})
	rows = ageOutItems(t, s, list)
	// Allow for PostgreSQL's microsecond timestamp precision.
	if len(rows) != 2 || rows[0].ID == item.ID || rows[1].ID != item.ID ||
		rows[0].UpdatedAt.Before(latest.At.Truncate(time.Microsecond)) ||
		rows[0].DoneAt != nil || rows[0].Now != assistant.NowFolded {
		t.Fatalf("new activity should start a fresh folded row: %+v", rows)
	}
	checkAgedOut(t, rows[1], previous.At)
}

func TestInboxNoiseAgeOutIgnoresRejectedTombstonesAndSuggestedLinks(t *testing.T) {
	st := openStore(t)
	ctx := t.Context()
	now := time.Now().UTC()
	old := now.Add(-30 * 24 * time.Hour)
	seedItems(t, st,
		oldNoiseItem("rejected-only", old),
		oldNoiseItem("rejected-backlink", old),
		oldNoiseItem("rejected-plus-active", old),
		oldNoiseItem("suggested-only", old),
		oldNoiseItem("confirmed-keep", old),
	)
	for _, todo := range []db.TodoRow{
		{ID: "task-rej", InboxItem: "rejected-backlink", ItemType: db.ItemTypeTask, Title: "Rejected task", CreatedAt: now, UpdatedAt: now},
		{ID: "task-active", InboxItem: "rejected-plus-active", ItemType: db.ItemTypeTask, Title: "Active task", CreatedAt: now, UpdatedAt: now},
	} {
		if err := st.CreateTodo(ctx, todo); err != nil {
			t.Fatal(err)
		}
	}
	rejectedAt := now
	for _, row := range []db.TaskLinkRow{
		{ID: "l-rej-only", TaskID: "task-rej", Kind: "inbox_item", ExternalRef: "inbox:rejected-only",
			TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: []byte(`{"inbox_item_id":"rejected-only"}`)},
			State:              db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &rejectedAt, CreatedAt: now, UpdatedAt: now},
		{ID: "l-rej-backlink", TaskID: "task-rej", Kind: "inbox_item", ExternalRef: "inbox:rejected-backlink",
			TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: []byte(`{"inbox_item_id":"rejected-backlink"}`)},
			State:              db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &rejectedAt, CreatedAt: now, UpdatedAt: now},
		{ID: "l-rej-plus", TaskID: "task-rej", Kind: "inbox_item", ExternalRef: "inbox:rejected-plus-active",
			TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: []byte(`{"inbox_item_id":"rejected-plus-active"}`)},
			State:              db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &rejectedAt, CreatedAt: now, UpdatedAt: now},
		{ID: "l-sugg", TaskID: "task-active", Kind: "inbox_item", ExternalRef: "inbox:suggested-only",
			TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: []byte(`{"inbox_item_id":"suggested-only"}`)},
			State:              db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh, CreatedAt: now, UpdatedAt: now},
		{ID: "l-conf", TaskID: "task-active", Kind: "inbox_item", ExternalRef: "inbox:confirmed-keep",
			TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: []byte(`{"inbox_item_id":"confirmed-keep"}`)},
			State:              db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual, CreatedAt: now, UpdatedAt: now},
	} {
		if _, err := st.TaskLinks().CreateLink(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(st)
	collectInbox(t, s, w.InboxRound{Round: w.RoundPoll})
	done := ageOutItems(t, s, "/api/v1/inbox/done")
	gotAged := make([]string, 0, len(done))
	for _, it := range done {
		checkAgedOut(t, it, old)
		gotAged = append(gotAged, it.ID)
	}
	slices.Sort(gotAged)
	wantAged := []string{"rejected-backlink", "rejected-only", "suggested-only"}
	if !slices.Equal(gotAged, wantAged) {
		t.Fatalf("aged out IDs = %v, want %v", gotAged, wantAged)
	}
	listed := ageOutItems(t, s, "/api/v1/inbox")
	byID := make(map[string]assistant.InboxItem, len(listed))
	for _, it := range listed {
		byID[it.ID] = it
	}
	for _, id := range []string{"rejected-plus-active", "confirmed-keep"} {
		if it, ok := byID[id]; !ok || it.DoneAt != nil {
			t.Fatalf("actively linked noise item %s was wrongly aged out: %+v", id, it)
		}
	}
}
