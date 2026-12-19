//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestCoreRepositoryTaskLinksPostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	enableCoreTaskReads(t, e.s)
	attachTaskMCPNode(t, e.s, e.f)
	ctx := t.Context()
	const repoID = "repo_project"
	const repo = "https://github.com/example/project"
	const pr = repo + "/pull/11"
	seedRepoWorkflowBinding(t, e.s, repoID, repo, "")
	td, other := e.create("Publish the draft"), e.create("Other task")
	core := "/api/v1/tasks/" + td.ID
	path, legacy := core+"/links", "/api/v1/todos/"+td.ID+"/repositories"
	beforeRevision := e.s.todoRevisionCurrent(ctx)

	// A generic link to this PR can predate registration or the compatibility release.
	now := time.Now().UTC()
	duplicate := db.TaskLinkRow{
		ID: "link_older_pr", TaskID: td.ID, Kind: "pull_request", ExternalRef: "example/project#11",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkReference(), URL: "https://GITHUB.com/Example/Project/pull/11?tab=files#review"},
		CreatedAt:          now, UpdatedAt: now,
	}
	if _, err := st.TaskLinks().CreateLink(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
	if w := e.do(http.MethodPost, path, fmt.Sprintf(`{"url":%q,"role":"context"}`, pr)); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "reference") {
		t.Fatalf("repository add with context role: %d %s", w.Code, w.Body)
	}
	// The Web form sends these fields, including the role and the pasted URL.
	add := fmt.Sprintf(`{"kind":"pull_request","external_ref":"example/project#11","role":"delivery","label":"Publish","url":%q}`, pr+"?tab=files#review")
	link := decodeTaskReply[assistantwire.TaskLinkReply](t, e.must(http.MethodPost, path, add)).Link
	if !strings.HasPrefix(string(link.ID), "repo_link:") || link.Kind != "github_pr" || link.Role != "delivery" || link.Label != "Publish" || link.URL != pr {
		t.Fatalf("Core add = %+v", link)
	}
	bound, err := st.TodoRepositories(ctx, td.ID)
	if err != nil || len(bound.Repositories) != 1 || bound.Repositories[0].RepoID != repoID ||
		bound.Repositories[0].BindingOrigin != repository.RepositoryBindingLink {
		t.Fatalf("persisted repository set: %+v (%v)", bound, err)
	}
	if e.s.todoRevisionCurrent(ctx) == beforeRevision {
		t.Fatal("repository write did not refresh the task revision")
	}
	for _, body := range []string{
		`{"kind":"document","external_ref":"release notes","url":"https://example.com/release-notes"}`,
		`{"kind":"pull_request","external_ref":"other/project#11","url":"https://github.com/other/project/pull/11"}`,
	} {
		got := decodeTaskReply[assistantwire.TaskLinkReply](t, e.must(http.MethodPost, path, body)).Link
		if strings.HasPrefix(string(got.ID), "repo_link:") {
			t.Fatalf("generic link was routed to the repository store: %+v", got)
		}
	}
	list := decodeTaskReply[assistantwire.TaskLinksReply](t, e.must(http.MethodGet, path, "")).Links
	if len(list) != 3 || !reflect.DeepEqual(list[0], link) {
		t.Fatalf("merged links = %+v", list)
	}
	mcpList := taskMCPReply[assistantwire.TaskLinksReply](t,
		callAssistantMCP(t, ctx, e.s, "server", "owner", "task_get", fmt.Sprintf(`{"id":%q}`, td.ID)))
	if !reflect.DeepEqual(mcpList.Links, list) {
		t.Fatalf("task_get links = %+v, want %+v", mcpList.Links, list)
	}
	rows, err := st.TaskLinks().ListForTask(ctx, td.ID, nil)
	if err != nil || len(rows) != 3 {
		t.Fatalf("generic rows after Core add: %+v (%v)", rows, err)
	}
	old := decodeTaskReply[repository.TaskSet](t, e.must(http.MethodGet, legacy, ""))
	if len(old.Repositories) != 1 || len(old.Repositories[0].Links) != 1 || old.Repositories[0].Links[0].Role != "delivery" {
		t.Fatalf("legacy route did not see the Core delivery: %+v", old)
	}
	prs, _, _, _, err := e.s.todoLinkedDeliveryRefs(ctx, td.ID, "")
	if err != nil || len(prs) != 1 || prs[0].CanonicalURL != pr {
		t.Fatalf("delivery gate input after Core add = %+v (%v)", prs, err)
	}
	if watched, err := e.s.todoDeliveryPRs(ctx, td); err != nil || !slices.Equal(watched, []string{pr}) {
		t.Fatalf("PR polling input after Core add = %v (%v)", watched, err)
	}

	edit := fmt.Sprintf(`{"id":%q,"role":"context"}`, link.ID)
	if w := e.do(http.MethodPatch, path, edit); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "reference") {
		t.Fatalf("repository context role: %d %s", w.Code, w.Body)
	}
	edit = fmt.Sprintf(`{"id":%q,"role":"reference","label":"Background"}`, link.ID)
	got := decodeTaskReply[assistantwire.TaskLinkReply](t, e.must(http.MethodPatch, path, edit)).Link
	old = decodeTaskReply[repository.TaskSet](t, e.must(http.MethodGet, legacy, ""))
	prs, _, references, _, err := e.s.todoLinkedDeliveryRefs(ctx, td.ID, "")
	if got.ID != link.ID || got.Role != "reference" || got.Label != "Background" || got.DeliveryState != "" ||
		old.Repositories[0].Links[0].Title != "Background" || old.Repositories[0].Links[0].Role != "reference" ||
		len(prs) != 0 || !references[pr] || err != nil {
		t.Fatalf("Core edit and legacy delivery inputs disagree: link %+v, legacy %+v, delivery %+v, reference %+v (%v)", got, old, prs, references, err)
	}
	if w := e.do(http.MethodDelete, "/api/v1/tasks/"+other.ID+"/links?id="+url.QueryEscape(string(link.ID)), ""); w.Code != http.StatusNotFound {
		t.Fatalf("repository link removed through another task: %d %s", w.Code, w.Body)
	}
	e.must(http.MethodDelete, path+"?id="+url.QueryEscape(string(link.ID)), "")
	old = decodeTaskReply[repository.TaskSet](t, e.must(http.MethodGet, legacy, ""))
	if len(old.Repositories) != 0 {
		t.Fatalf("link-created repository survived removal of its last link: %+v", old)
	}
	rows, err = st.TaskLinks().ListForTask(ctx, td.ID, nil)
	if err != nil || len(rows) != 3 {
		t.Fatalf("repository edit or delete affected generic rows: %+v (%v)", rows, err)
	}
	if watched, err := e.s.todoDeliveryPRs(ctx, td); err != nil || len(watched) != 0 {
		t.Fatalf("removed PR remains in the polling input: %v (%v)", watched, err)
	}

	managed := db.TaskLinkRow{
		ID: "link_delegation", TaskID: td.ID, Kind: personalTodoLinkKind, ExternalRef: "todo_personal",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext()}, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := st.TaskLinks().CreateLink(ctx, managed); err != nil {
		t.Fatal(err)
	}
	if w := e.do(http.MethodDelete, path+"?id="+managed.ID, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "task_link_managed") {
		t.Fatalf("managed link removal: %d %s", w.Code, w.Body)
	}
}

func TestCoreRepositoryTaskLinksMCPWrites(t *testing.T) {
	e, st := topologyPostgres(t)
	enableCoreTaskReads(t, e.s)
	attachTaskMCPNode(t, e.s, e.f)
	ctx := ownerConfirmed(t.Context())
	const repoID = "repo_project"
	const repo = "https://gitlab.com/example/project"
	seedRepoWorkflowBinding(t, e.s, repoID, repo, "")
	td := e.create("Review the release")
	path := "/api/v1/todos/" + td.ID + "/repositories"
	e.must(http.MethodPut, path, fmt.Sprintf(`{"expected_revision":0,"expected_catalog_revision":1,"repositories":[{"repo_id":%q,"links":[{"kind":"issue","number":"4","title":"Reported bug"}]}]}`, repoID))

	call := func(action, link string) string {
		t.Helper()
		args := fmt.Sprintf(`{"id":%q,"action":%q,"link":%s}`, td.ID, action, link)
		result := callAssistantMCP(t, ctx, e.s, "server", "owner", "task_links", args)
		if result.IsError {
			t.Fatalf("%s: %s", action, result.Content[0].Text)
		}
		return result.Content[0].Text
	}
	add := call("add", fmt.Sprintf(`{"external_ref":%q,"role":"delivery","label":"Release"}`, repo+"/-/merge_requests/4"))
	var reply assistantwire.TaskLinkReply
	if err := json.Unmarshal([]byte(add), &reply); err != nil || reply.Link.Kind != "gitlab_mr" {
		t.Fatalf("MCP add = %s (%v)", add, err)
	}
	edit := call("update", fmt.Sprintf(`{"id":%q,"label":"Second title"}`, reply.Link.ID))
	if err := json.Unmarshal([]byte(edit), &reply); err != nil || reply.Link.Role != "delivery" || reply.Link.Label != "Second title" {
		t.Fatalf("MCP update = %s (%v)", edit, err)
	}
	call("remove", fmt.Sprintf(`{"id":%q}`, reply.Link.ID))
	var list assistantwire.TaskLinksReply
	got := call("list", "{}")
	if err := json.Unmarshal([]byte(got), &list); err != nil || len(list.Links) != 1 ||
		list.Links[0].Kind != "gitlab_issue" || list.Links[0].Label != "Reported bug" {
		t.Fatalf("MCP list after removing an MR with the same number as a legacy issue = %s (%v)", got, err)
	}
	call("remove", fmt.Sprintf(`{"id":%q}`, list.Links[0].ID))
	set := decodeTaskReply[repository.TaskSet](t, e.must(http.MethodGet, path, ""))
	if len(set.Repositories) != 1 || len(set.Repositories[0].Links) != 0 {
		t.Fatalf("MCP remove changed the explicit repository binding: %+v", set)
	}
	if rows, err := st.TaskLinks().ListForTask(ctx, td.ID, nil); err != nil || len(rows) != 0 {
		t.Fatalf("repository MCP writes affected generic rows: %+v (%v)", rows, err)
	}
}
