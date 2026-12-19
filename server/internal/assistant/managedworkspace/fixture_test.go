package managedworkspace

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

const testTodoID = "todo_workspace"

type workspaceTestHost struct{ *platformtest.FakeBase }

func (h workspaceTestHost) ManagerIdentity() string { return "assistant" }
func (h workspaceTestHost) NamingSettings(context.Context) (workspacenaming.Rules, string, bool) {
	return workspacenaming.Rules{}, "UTC", true
}
func (h workspaceTestHost) TaskTitle(context.Context, string) (string, error) {
	return "Example task", nil
}
func (h workspaceTestHost) TaskRepositories(ctx context.Context, id string, _ bool) (repositorywire.TaskSet, error) {
	return h.Store().(*repositorystore.Store).TodoRepositories(ctx, id)
}
func (h workspaceTestHost) RepositoryCatalog(context.Context) (repositorywire.Catalog, error) {
	return repositorywire.Catalog{}, nil // all fixture repositories are already bound
}
func (h workspaceTestHost) PrepareWithMirrors(ctx context.Context, req taskworkspace.Request, _ bool, prepare func(context.Context, taskworkspace.Request) (taskworkspace.Record, error)) (taskworkspace.Record, error) {
	return prepare(ctx, req)
}
func (h workspaceTestHost) TaskStartOnWay(string) bool { return false }

func workspaceFixture(t *testing.T, call platformtest.CallFunc) (Component, *repositorystore.Store) {
	t.Helper()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	store := repositorystore.New(database)
	if err := store.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	base := platformtest.NewBase(t)
	base.SetStore(store)
	base.SetDevices(assistantwire.Device{ID: "box", Reachable: true})
	base.HandleCalls(func(ctx context.Context, machine, method string, params any) (any, error) {
		switch method {
		case "workspace.naming.resolve":
			return workspacenaming.Resolve(params.(workspacenaming.Source), workspacenaming.NodeContext{Home: "/home/example"}), nil
		case taskworkspace.MethodPrefix + "capabilities":
			return taskworkspace.Capabilities{Capability: taskworkspace.Capability, Start: true, EmptyRepositories: true, SafeReclaim: true}, nil
		default:
			return call(ctx, machine, method, params)
		}
	})
	const repoWebURL = "https://github.com/example/web"
	const repoAPIURL = "https://github.com/example/api"
	web, err := repositorywire.Parse(repoWebURL, "")
	if err != nil {
		t.Fatal(err)
	}
	api, err := repositorywire.Parse(repoAPIURL, "")
	if err != nil {
		t.Fatal(err)
	}
	catalog := repositorywire.Catalog{Revision: 1, Repositories: []repositorywire.CatalogEntry{
		{ID: "web", Identity: web}, {ID: "api", Identity: api},
	}}
	if err := store.PutSetting(ctx, repositorywire.CatalogKey, catalog); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.CreateTodoWithRepositories(ctx, db.TodoRow{ID: testTodoID, Title: "Example task", CreatedAt: now, UpdatedAt: now},
		repositorywire.CreateBindings{CatalogRevision: &catalog.Revision, Repositories: []repositorywire.TaskInput{{RepoID: "web"}, {RepoID: "api"}}}); err != nil {
		t.Fatal(err)
	}
	return New(workspaceTestHost{FakeBase: base}), store
}

func readyReceipt(req taskworkspace.Request) taskworkspace.Record {
	r := taskworkspace.Record{
		SchemaVersion: 1, WorkspaceID: req.WorkspaceID, OperationID: req.OperationID, NodeOperationID: req.OperationID,
		Plan: req.Plan, InputDigest: taskworkspace.InputKey(req.Plan), State: "ready",
	}
	for i, p := range req.Plan.Repositories {
		r.Repositories = append(r.Repositories, taskworkspace.Instance{
			RepoID: p.RepoID, Input: req.Plan.Source.Repositories.Repositories[i],
			Path: p.AbsolutePath, RelativePath: p.RelativePath, TaskBranch: p.TaskBranch,
			CommonDir: "/home/example/stores/" + p.RepoID + ".git", ResolvedCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", State: "ready",
		})
	}
	return r
}
