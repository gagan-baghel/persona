package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Main(func() int { return dbtest.Main(m) })) }

type inboxHub struct{}

func (inboxHub) Hello(context.Context) (w.Hello, error) { return w.Hello{Locale: "en"}, nil }
func (inboxHub) DeviceCall(context.Context, w.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (inboxHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (inboxHub) AppCall(context.Context, w.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (inboxHub) NotifyRequest(context.Context, w.NotifyRequest) (w.NotifyResult, error) {
	return w.NotifyResult{}, nil
}
func (inboxHub) Snapshot(context.Context, w.Snapshot) (w.SnapshotResult, error) {
	return w.SnapshotResult{}, nil
}
func (inboxHub) Broadcast(context.Context, w.Broadcast)       {}
func (inboxHub) InboxChanged(context.Context, w.InboxChanged) {}
func (inboxHub) Tell(string, any) error                       { return nil }

func request[T any](t *testing.T, svc http.Handler, method, path, role string, input any, status int) T {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(string(body)))
	req.Header.Set(assistant.RoleHeader, role)
	reply := httptest.NewRecorder()
	svc.ServeHTTP(reply, req)
	if reply.Code != status {
		t.Fatalf("%s %s got %d, want %d: %s", method, path, reply.Code, status, reply.Body)
	}
	var result T
	if status >= 200 && status < 300 && status != 204 {
		if err := json.Unmarshal(reply.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode %s: %v", reply.Body, err)
		}
	}
	return result
}

func checkBindingLink(t *testing.T, link w.TaskLinkRecord, binding w.ExternalBinding, label, detail string) {
	t.Helper()
	var meta struct {
		BindingID   w.ExternalBindingID `json:"binding_id"`
		ExternalRef w.ExternalRef       `json:"external_ref"`
		Detail      *string             `json:"detail"`
	}
	if err := json.Unmarshal(link.Meta, &meta); err != nil {
		t.Fatalf("decode binding mirror metadata: %v", err)
	}
	if link.Kind != "external_binding" || link.Label != label || meta.BindingID != binding.ID || meta.ExternalRef != binding.ExternalRef {
		t.Fatalf("binding mirror = %+v (metadata %s), want label %q and binding %s", link, link.Meta, label, binding.ID)
	}
	if detail == "" && meta.Detail != nil || detail != "" && (meta.Detail == nil || *meta.Detail != detail) {
		t.Fatalf("binding mirror metadata = %s, want optional detail %q", link.Meta, detail)
	}
}

func TestInboxTaskRoutes(t *testing.T) {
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
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": false, "leaders": []string{"dir_example"}}); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	now := time.Now().UTC()
	past := now.Add(-72 * time.Hour)
	pr := w.ExternalRef{Provider: "github", Container: w.ExternalRefNode{Kind: "repository", ID: "example/project"},
		Item: w.ExternalRefNode{Kind: "pull_request", ID: "12"}}
	items := []assistant.InboxItem{
		{ID: "review-one", Source: "github", Title: "Check the release", Summary: "A review is ready", UpdatedAt: now, Last: "review:1",
			ExternalPath: []w.ExternalRef{pr}, Connector: &assistant.InboxConnector{URL: "https://github.com/example/project/pull/12#pullrequestreview-1"}},
		{ID: "review-two", Source: "github", Title: "Older review", Summary: "Previous discussion", UpdatedAt: past, Last: "review:2",
			DoneAt: &past, DoneBy: "user", Connector: &assistant.InboxConnector{URL: "https://github.com/example/project/pull/12#pullrequestreview-2"}},
		{ID: "local-note", Source: "assistant", Title: "Local note", Summary: "Retain the context", UpdatedAt: now, Last: "note:1"},
	}
	for _, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutInboxItem(ctx, item.ID, raw, item.UpdatedAt, item.DoneAt); err != nil {
			t.Fatal(err)
		}
	}
	for id, itemType := range map[string]string{"todo_parent": db.ItemTypeTask, "todo_personal": db.ItemTypePersonal} {
		if err := store.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Existing task", ItemType: itemType, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	const taskPath = "/api/v1/tasks/todo_parent"
	const linkPath = taskPath + "/inbox-items"
	selection := w.TaskInboxLinkInput{Items: []w.TaskInboxSelection{{ID: "review-one"}, {ID: "review-two"}, {ID: "local-note"}}, MarkDone: true, ForwardOnce: true}
	request[struct{}](t, svc, "POST", linkPath, "read", selection, 403)
	request[struct{}](t, svc, "POST", "/api/v1/tasks/todo_personal/inbox-items", "full", selection, 404)
	stale := w.TaskInboxLinkInput{Items: []w.TaskInboxSelection{{ID: "review-one"}, {ID: "review-two", Version: "stale"}}}
	request[struct{}](t, svc, "POST", linkPath, "full", stale, 409)
	linked := request[w.TaskInboxLinkReply](t, svc, "POST", linkPath, "full", selection, 200)
	if len(linked.Links) != 3 || linked.Undo == nil || len(linked.Undo.Items) != 2 || len(linked.ForwardScheduled) != 3 {
		t.Fatalf("link and archive result: %+v", linked)
	}
	for i, link := range linked.Links {
		var meta map[string]string
		if err := json.Unmarshal(link.Meta, &meta); err != nil {
			t.Fatal(err)
		}
		if meta["inbox_item_id"] != items[i].ID || meta["source"] != items[i].Source || meta["linked_by"] != "manual" || link.Role != w.TaskLinkRoleContext {
			t.Fatalf("invalid manual link: %+v (%v)", link, meta)
		}
		if i < 2 && (link.Kind != "pull_request" || link.URL != "https://github.com/example/project/pull/12") {
			t.Fatalf("code link was not canonical: %+v", link)
		}
	}
	if link := linked.Links[2]; link.Kind != "inbox_item" || link.ExternalRef != "inbox:local-note" {
		t.Fatalf("local note should have an Inbox reference: %+v", link)
	}
	type inboxDetail struct {
		assistant.InboxItem
		w.InboxItemProjection
	}
	show := func(id string) inboxDetail {
		return request[inboxDetail](t, svc, "GET", "/api/v1/inbox/"+id, "full", nil, 200)
	}
	item := show("review-one")
	e := item.Chain[len(item.Chain)-1]
	if item.DoneAt == nil || item.DoneBy != "task" || e.Link == nil || e.Link.ID != "todo_parent" {
		t.Fatalf("task archive did not record its source: %+v", item.Chain)
	}
	if tasks := item.LinkedTasks; len(tasks) != 1 || tasks[0].ID != "todo_parent" || tasks[0].Via != w.InboxTaskViaLink {
		t.Fatalf("Inbox detail did not show the manual link: %+v", tasks)
	}
	if entities := item.ExternalEntities; len(entities) != 1 || entities[0].Name != "Check the release" || entities[0].Detail != "example/project" {
		t.Fatalf("Inbox detail did not identify the binding: %+v", entities)
	}
	repeated := request[w.TaskInboxLinkReply](t, svc, "POST", linkPath, "full", selection, 200)
	if !reflect.DeepEqual(linked.Links, repeated.Links) || !reflect.DeepEqual(linked.Undo, repeated.Undo) {
		t.Fatalf("retry changed link identity or Undo: %+v", repeated)
	}
	pending, err := store.ReadyExternalInboxEvents(ctx, now.Add(time.Hour), 10)
	if err != nil || len(pending) != 3 || pending[0].ManualTask != "todo_parent" {
		t.Fatalf("one-shot delivery journal: %+v (%v)", pending, err)
	}
	request[struct{}](t, svc, "POST", "/api/v1/tasks/another-task/inbox-items/undo", "full", linked.Undo, 200)
	if show("review-one").DoneBy != "task" {
		t.Fatal("a different task consumed the archive credential")
	}
	undone := request[w.TaskInboxFiling](t, svc, "POST", linkPath+"/undo", "full", linked.Undo, 200)
	if len(undone.Changed) != 2 || show("review-one").DoneAt != nil || show("review-two").DoneBy != "user" {
		t.Fatalf("Undo did not reopen only this archive: %+v", undone)
	}
	request[struct{}](t, svc, "DELETE", linkPath+"/review-two", "full", nil, 204)
	request[struct{}](t, svc, "DELETE", linkPath+"/review-two", "full", nil, 204)
	left := request[w.TaskLinksReply](t, svc, "GET", taskPath+"/links", "full", nil, 200)
	if len(left.Links) != 2 {
		t.Fatalf("unlink removed more than its one association: %+v", left)
	}
	if tasks := show("review-two").LinkedTasks; len(tasks) != 0 {
		t.Fatalf("Inbox detail still shows the removed link: %+v", tasks)
	}

	make := w.TaskFromInboxInput{Items: []w.TaskInboxSelection{{ID: "local-note"}, {ID: "review-one"}},
		PartOf: "todo_parent", DirectionID: "dir_example", MarkDone: true, BindEntity: &pr}
	created := request[w.TaskFromInboxReply](t, svc, "POST", "/api/v1/tasks/from-inbox", "full", make, 201)
	row, err := store.GetTodo(ctx, string(created.Task.ID))
	if err != nil || row.ItemType != db.ItemTypeTask || row.Title != items[2].Title ||
		!strings.Contains(row.Notes, "> A review is ready") || !strings.Contains(row.Notes, "> Retain the context") ||
		row.PartOf != "todo_parent" || row.DirectionID != "dir_example" || len(created.Links) != 3 || created.Undo == nil {
		t.Fatalf("create from Inbox: %+v, %+v (%v)", created, row, err)
	}
	if created.Binding == nil {
		t.Fatal("create did not persist the selected binding")
	}
	checkBindingLink(t, created.Links[2], *created.Binding, "Check the release", "example/project")
	request[w.TaskInboxFiling](t, svc, "POST", linkPath+"/undo", "full", linked.Undo, 200)
	if show("review-one").DoneBy != "task" {
		t.Fatal("a previous Undo reopened a new archive")
	}
	url := "/api/v1/tasks/" + string(created.Task.ID)
	bind := w.TaskInboxBindingInput{ExternalRef: pr, Label: "  Release\r\nreview\x00title ", Detail: "  Project\x1F" + strings.Repeat("é", 260)}
	mirror := request[w.TaskInboxBindingReply](t, svc, "POST", url+"/inbox-entity-binding", "full", bind, 201)
	if mirror.Binding.ID != created.Binding.ID || mirror.Binding.ExternalRef != pr ||
		mirror.Binding.TargetKind != w.ExternalTargetTodo || *mirror.Binding.Policy.Mode != "realtime" || *mirror.Binding.Policy.ActionRole != "owner" {
		t.Fatalf("binding and mirror: %+v", mirror)
	}
	checkBindingLink(t, mirror.Link, mirror.Binding, "Release review title", "Project "+strings.Repeat("é", 231)+"…")
	left = request[w.TaskLinksReply](t, svc, "GET", url+"/links", "full", nil, 200)
	if !slices.ContainsFunc(left.Links, func(link w.TaskLinkRecord) bool {
		return reflect.DeepEqual(link, mirror.Link)
	}) {
		t.Fatalf("saved links did not include the binding mirror: %+v", left)
	}
	bindingPath := w.ExternalBindingsPath + "/" + string(mirror.Binding.ID)
	paused := mirror.Binding.ExternalBindingInput
	paused.Policy.Mode = new(w.ExternalForwardMode("off"))
	updated := request[w.ExternalBinding](t, svc, "PUT", bindingPath, "full", paused, 200)
	if *updated.Policy.Mode != "off" {
		t.Fatalf("pause did not change the authoritative policy: %+v", updated)
	}
	request[struct{}](t, svc, "DELETE", bindingPath, "full", nil, 204)
	left = request[w.TaskLinksReply](t, svc, "GET", url+"/links", "full", nil, 200)
	if len(left.Links) != 2 {
		t.Fatalf("deleting the binding left a stale mirror: %+v", left)
	}
	for _, tc := range []struct {
		ref   w.ExternalRef
		label string
	}{
		{pr, "example/project#12"},
		{w.ExternalRef{Provider: "gitlab", Container: w.ExternalRefNode{Kind: "repository", ID: "example/team/project"},
			Item: w.ExternalRefNode{Kind: "pull_request", ID: "8"}}, "example/team/project!8"},
		{w.ExternalRef{Provider: "lark", Container: w.ExternalRefNode{Kind: "chat", ID: "oc_example"}}, "lark · oc_example"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			bound := request[w.TaskInboxBindingReply](t, svc, "POST", taskPath+"/inbox-entity-binding", "full", w.TaskInboxBindingInput{ExternalRef: tc.ref}, 201)
			checkBindingLink(t, bound.Link, bound.Binding, tc.label, "")
		})
	}
}

func TestDirectExternalAgentKeepsHumanSourcesWithSupervision(t *testing.T) {
	for _, tc := range []struct {
		provider w.ExternalProvider
		kind     w.ExternalRefKind
		route    w.ExternalDeliveryRoute
		parked   bool
		want     bool
	}{
		{"github", "pull_request", w.ExternalDeliveryAuto, false, true},
		{"gitlab", "issue", w.ExternalDeliveryAgentIfLive, false, true},
		{"github", "issue", w.ExternalDeliverySupervisorFirst, false, false},
		{"github", "repository", w.ExternalDeliveryAuto, false, false},
		{"lark", "thread", w.ExternalDeliveryAgentIfLive, false, false},
		{"mail", "thread", w.ExternalDeliveryAuto, false, false},
		{"github", "pull_request", w.ExternalDeliveryAgentIfLive, true, false},
	} {
		ref := w.ExternalRef{Provider: tc.provider, Item: w.ExternalRefNode{Kind: tc.kind, ID: "1"}}
		if got := taskapp.DirectExternalAgent(ref, tc.route, tc.parked); got != tc.want {
			t.Errorf("%s %s %s: got %t, want %t", tc.provider, tc.kind, tc.route, got, tc.want)
		}
	}
}

func TestExternalFollowUpRequiresALiveAgent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		agent proto.Session
		want  bool
	}{
		{"working", proto.Session{SessionID: "worker", Status: proto.StatusWorking}, true},
		{"idle", proto.Session{SessionID: "worker", Status: proto.StatusIdle}, true},
		{"stopped", proto.Session{SessionID: "worker", Status: proto.StatusIdle, ReadOnlyReason: "stopped"}, false},
		{"offline", proto.Session{SessionID: "worker", Status: proto.StatusOffline}, false},
		{"interrupted", proto.Session{SessionID: "worker", Status: proto.StatusInterrupted}, false},
		{"agentless", proto.Session{}, false},
	} {
		if got := taskapp.LiveExternalAgent(tc.agent); got != tc.want {
			t.Errorf("%s: got %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestCodeActionSignalUsesProviderMetadata(t *testing.T) {
	pr := w.ExternalRef{Provider: "github", Item: w.ExternalRefNode{Kind: "pull_request", ID: "1"}}
	for _, tc := range []struct {
		kind string
		id   w.ExternalEventID
		want bool
	}{
		{"ci_failed", "run:20", true},
		{"merge_conflict", "state:20", true},
		{"comment", "review:20", true},
		{"comment", "review-comment:20", false},
		{"comment", "comment:20", false},
	} {
		if got := taskapp.CodeActionSignal(pr, tc.kind, tc.id); got != tc.want {
			t.Errorf("%s %s: got %t, want %t", tc.kind, tc.id, got, tc.want)
		}
	}
}
