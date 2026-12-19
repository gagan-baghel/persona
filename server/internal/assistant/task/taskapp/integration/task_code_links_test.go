package integration_test

import (
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestForwardedCodeLinksProjectOnce(t *testing.T) {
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
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, url, notificationURL string
		provider                   w.ExternalProvider
		withDelivery               bool
	}{
		{"github-pr", "https://github.com/example/project/pull/12", "https://www.github.com/Example/Project/pull/12/files#diff-1", "github", true},
		{"github-issue", "https://github.com/example/project/issues/12", "https://github.com/Example/Project/issues/12/?tab=activity#comment-1", "github", false},
		{"gitlab-mr", "https://gitlab.com/example/team/project/-/merge_requests/12", "https://gitlab.com/example/team/project/merge_requests/12/diffs#note-1", "gitlab", false},
		{"gitlab-issue", "https://gitlab.com/example/team/project/-/issues/12", "https://gitlab.com/example/team/project/issues/12#note-1", "gitlab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			taskID := "task_" + tc.name
			path := "/api/v1/tasks/" + taskID
			if err := store.CreateTodo(ctx, db.TodoRow{ID: taskID, Title: "Track the change", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			svc := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
			var delivery w.TaskLinkRecord
			if tc.withDelivery {
				if _, changed, err := store.ImportTodoRepositoryLinkDetails(ctx, taskID, []repository.LinkInput{
					{URL: tc.url, Title: "Publish the release", Role: repository.LinkRoleDelivery},
				}, "explicit"); err != nil || !changed {
					t.Fatalf("seed delivery link: changed=%t err=%v", changed, err)
				}
				stored := request[w.TaskLinksReply](t, svc, http.MethodGet, path+"/links", "full", nil, 200).Links
				if len(stored) != 1 {
					t.Fatalf("seeded delivery links = %+v, want one", stored)
				}
				delivery = stored[0]
			}
			forward := func(itemID, rawURL string) (bool, bool) {
				t.Helper()
				applied, blocked, _, err := taskapp.PersistGovernedInboxLink(ctx, store, taskID, itemID, string(tc.provider), "Review the change", rawURL, tc.provider,
					links.SourceKindForward(), links.AuthorityAutomatic(), links.ConfidenceNone(), now)
				if err != nil {
					t.Fatal(err)
				}
				return applied, blocked
			}
			for _, item := range []struct{ id, url string }{{"review", tc.notificationURL}, {"update", tc.url}} {
				if applied, blocked := forward(item.id, item.url); !applied || blocked {
					t.Fatalf("forward %s: applied=%t blocked=%t", item.id, applied, blocked)
				}
			}
			checkProjection := func(wantOrigins ...w.ExternalInboxItemID) {
				t.Helper()
				for _, route := range []string{path, path + "/links"} {
					projected := request[w.TaskLinksReply](t, svc, http.MethodGet, route, "full", nil, 200).Links
					if len(projected) != 1 || projected[0].URL != tc.url {
						t.Fatalf("GET %s projected %+v, want one code link for %s", route, projected, tc.url)
					}
					got := projected[0]
					if tc.withDelivery && (got.ID != delivery.ID || got.Role != w.TaskLinkRoleDelivery || got.Label != delivery.Label) {
						t.Fatalf("delivery link changed: got %+v, want %+v", got, delivery)
					}
					if !slices.Equal(got.InboxItemIDs, wantOrigins) {
						t.Fatalf("GET %s origins = %v, want %v", route, got.InboxItemIDs, wantOrigins)
					}
				}
			}
			checkProjection("review", "update")
			rows, err := store.TaskLinks().ListForTask(ctx, taskID, nil)
			if err != nil || len(rows) != 2 {
				t.Fatalf("Inbox association rows: %+v (%v)", rows, err)
			}
			for _, row := range rows {
				if row.Kind != db.TaskLinkInboxItemKind || row.URL != tc.url || row.Role != db.TaskLinkContext() {
					t.Fatalf("forward must store the Inbox association with its canonical code URL: %+v", row)
				}
			}
			for _, itemID := range []string{"review", "update"} {
				if !taskapp.InboxLinkAllowsAutomation(ctx, store, taskID, itemID, db.TaskLinkStateSuggested) {
					t.Fatalf("confirmed Inbox association %s did not allow automation", itemID)
				}
			}
			if _, err := store.TaskLinks().RejectInboxTaskLink(ctx, taskID, taskapp.InboxLinkID(w.TaskID(taskID), "review"), "review", now); err != nil {
				t.Fatal(err)
			}
			if applied, blocked := forward("review", tc.url); applied || !blocked {
				t.Fatalf("forward resurrected rejected association: applied=%t blocked=%t", applied, blocked)
			}
			if taskapp.InboxLinkAllowsAutomation(ctx, store, taskID, "review", db.TaskLinkStateConfirmed) ||
				!taskapp.InboxLinkAllowsAutomation(ctx, store, taskID, "update", db.TaskLinkStateSuggested) {
				t.Fatal("rejection did not isolate automation to the other Inbox association")
			}
			confirmed, err := taskapp.ConfirmedInboxItemsForTask(ctx, store, taskID, "review")
			if err != nil || !slices.Equal(confirmed, []string{"update"}) {
				t.Fatalf("confirmed Inbox items = %v (%v), want update only", confirmed, err)
			}
			if tc.withDelivery {
				checkProjection("update")
				if _, err := store.TaskLinks().CreateLink(ctx, db.TaskLinkRow{
					ID: "legacy-pr-notification", TaskID: taskID, Kind: "github_pr", ExternalRef: "inbox:legacy",
					TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), URL: tc.notificationURL},
					CreatedAt:          now, UpdatedAt: now,
				}); err != nil {
					t.Fatal(err)
				}
				applied, blocked, _, err := taskapp.PersistGovernedInboxLink(ctx, store, taskID, "suggested", "github", "Possible match", tc.url, tc.provider,
					links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now)
				if err != nil || !applied || blocked || taskapp.InboxLinkAllowsAutomation(ctx, store, taskID, "suggested", db.TaskLinkStateConfirmed) {
					t.Fatalf("suggested link should stay ineligible for automation: applied=%t blocked=%t err=%v", applied, blocked, err)
				}
				checkProjection("legacy", "suggested", "update")
			} else {
				checkProjection()
			}
		})
	}
}
