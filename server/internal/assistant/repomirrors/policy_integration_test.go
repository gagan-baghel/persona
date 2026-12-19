package repomirrors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func openMirrorStore(t *testing.T) (*Component, *platformtest.FakeBase, *repositorystore.Store) {
	t.Helper()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := repositorystore.New(database)
	host := platformtest.NewBase(t)
	host.SetStore(st)
	host.SetDevices(assistantwire.Device{ID: "dev1", Online: true})
	return New(fakeHost{host}), host, st
}

func TestDefaultPolicyAPIAndLegacySettingsWrite(t *testing.T) {
	c, _, st := openMirrorStore(t)
	mux := mirrorMux(t, c)
	read := func(method, body string) repositorywire.RepoMirrorDefaultPolicy {
		t.Helper()
		w := mirrorRequest(mux, "", method, assistantwire.RepoMirrorDefaultsPath, body)
		var got struct {
			Manager string
			Policy  repositorywire.RepoMirrorDefaultPolicy
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Manager != "manager-test" {
			t.Fatalf("%s defaults: %d %s", method, w.Code, w.Body)
		}
		return got.Policy
	}
	if got := read(http.MethodGet, ""); got != repositorywire.DefaultRepoMirrorPolicy() {
		t.Fatalf("fresh settings = %+v", got)
	}
	for _, bad := range []string{`{}`, `{"mode":"manual"}`, `{"mode":"auto_sync","sync_interval_minutes":14}`, `{"mode":"off","sync_interval_minutes":1441}`} {
		if w := mirrorRequest(mux, "", http.MethodPut, assistantwire.RepoMirrorDefaultsPath, bad); w.Code != 400 {
			t.Fatalf("PUT %s: %d %s", bad, w.Code, w.Body)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if w := mirrorRequest(mux, "read", method, assistantwire.RepoMirrorDefaultsPath, ""); w.Code != 403 {
			t.Fatalf("read-only %s: %d %s", method, w.Code, w.Body)
		}
	}

	if err := st.PutSetting(t.Context(), "assistant", map[string]string{"timezone": "UTC"}); err != nil {
		t.Fatal(err)
	}
	want := read(http.MethodPut, `{"mode":"on_demand","sync_interval_minutes":1440}`)
	if want.Mode != repositorywire.RepoMirrorOnDemand || want.SyncIntervalMinutes != 1440 {
		t.Fatalf("saved policy = %+v", want)
	}
	// An older Manager knows only its entire settings document.
	legacy := map[string]string{"timezone": "Asia/Tokyo"}
	if err := st.PutSetting(t.Context(), "assistant", legacy); err != nil {
		t.Fatal(err)
	}
	if got := read(http.MethodGet, ""); got != want {
		t.Fatalf("legacy rewrite changed mirror defaults: %+v", got)
	}
	var saved map[string]string
	if ok, err := st.Setting(t.Context(), "assistant", &saved); err != nil || !ok || len(saved) != 1 || saved["timezone"] != legacy["timezone"] {
		t.Fatalf("assistant settings = %v, found = %v, err = %v", saved, ok, err)
	}
	rec, err := c.enroll(t.Context(), st, "dev1", "repo_use")
	if err != nil || rec == nil || !rec.Enabled || rec.AutoSync || rec.ManualOnly || !rec.NextSyncAt.IsZero() || rec.SyncIntervalMinutes != 1440 {
		t.Fatalf("on-demand enrollment = %+v, %v", rec, err)
	}
	read(http.MethodPut, `{"mode":"off"}`)
	if rec, err := c.enroll(t.Context(), st, "dev1", "repo_off"); err != nil || rec != nil {
		t.Fatalf("off enrollment = %+v, %v", rec, err)
	}
}

func TestRemoveMirrorAPIDistinguishesCacheDisableAndForget(t *testing.T) {
	c, host, st := openMirrorStore(t)
	mux := mirrorMux(t, c)
	const path = "/api/v1/assistant/repositories/repo_web/mirrors/dev1"
	var removals int
	host.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		switch method {
		case repositorywire.MethodRepoMirrorRemove:
			removals++
			return repositorywire.MirrorRemoveResponse{RepoID: "repo_web", Removed: true, FreedBytes: 4096}, nil
		case repositorywire.MethodRepoMirrorEnsure:
			return repositorywire.MirrorInfo{RepoID: "repo_web", Exists: true, DiskBytes: 4096, Fetched: true}, nil
		default:
			return nil, errors.New("unexpected RPC: " + method)
		}
	})
	deleteMirror := func(query string, outcome repositorywire.RepoMirrorRemovalOutcome, removed bool, freed int64) {
		t.Helper()
		w := mirrorRequest(mux, "", http.MethodDelete, path+query, "")
		var got struct {
			Outcome    repositorywire.RepoMirrorRemovalOutcome
			Removed    bool
			FreedBytes int64 `json:"freed_bytes"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Outcome != outcome || got.Removed != removed || got.FreedBytes != freed {
			t.Fatalf("DELETE %s: %d %s", query, w.Code, w.Body)
		}
	}
	enroll := func() *repositorywire.RepoMirrorRecord {
		t.Helper()
		rec, err := c.enroll(t.Context(), st, "dev1", "repo_web")
		if err != nil || rec == nil {
			t.Fatalf("enroll = %+v, %v", rec, err)
		}
		return rec
	}

	if !enroll().Enabled {
		t.Fatal("cold mirror was not enabled")
	}
	deleteMirror("", repositorywire.RepoMirrorCacheDeleted, true, 4096)
	if rec, err := st.RepoMirror(t.Context(), "dev1", "repo_web"); err != nil || rec != nil {
		t.Fatalf("cache delete left config: %+v, %v", rec, err)
	}
	if !enroll().Enabled {
		t.Fatal("cache delete prevented on-demand reconstruction")
	}
	if w := mirrorRequest(mux, "", http.MethodPost, path+"/sync", ""); w.Code != 200 {
		t.Fatalf("explicit sync: %d %s", w.Code, w.Body)
	}
	deleteMirror("?disable=1", repositorywire.RepoMirrorDisabled, true, 4096)
	rec := enroll()
	if rec.Enabled || rec.AutoSync || rec.DiskBytes != 0 || !rec.LastSyncedAt.IsZero() || !rec.NextSyncAt.IsZero() {
		t.Fatalf("disable did not retain a clean opt-out: %+v", rec)
	}
	host.SetDevices(assistantwire.Device{ID: "dev1"})
	if w := mirrorRequest(mux, "", http.MethodDelete, path+"?disable=1", ""); w.Code != 503 || !wBodyCode(w.Body.Bytes(), "repo_mirror_node_unavailable") {
		t.Fatalf("offline disable: %d %s", w.Code, w.Body)
	}
	if rec := enroll(); rec.Enabled || removals != 2 {
		t.Fatalf("offline removal changed state: %+v, calls = %d", rec, removals)
	}
	deleteMirror("?force=1", repositorywire.RepoMirrorForgotten, false, 0)
	if rec, err := st.RepoMirror(t.Context(), "dev1", "repo_web"); err != nil || rec != nil || removals != 2 {
		t.Fatalf("force should only forget the row: %+v, %v, calls = %d", rec, err, removals)
	}
}

func TestWorkspaceMirrorSelectionRespectsOverridesAndNodeSupport(t *testing.T) {
	c, host, st := openMirrorStore(t)
	mux := mirrorMux(t, c)
	put := func(path, body string) {
		t.Helper()
		if w := mirrorRequest(mux, "", http.MethodPut, path, body); w.Code != 200 {
			t.Fatalf("PUT %s: %d %s", path, w.Code, w.Body)
		}
	}
	const repo = "/api/v1/assistant/repositories/"
	put(assistantwire.RepoMirrorDefaultsPath, `{"mode":"off","sync_interval_minutes":60}`)
	put(repo+"manual/mirrors/dev1", `{"enabled":true,"manual_only":true}`)
	put(repo+"legacy/mirrors/dev1", `{"enabled":true,"auto_sync":false}`)
	put(repo+"disabled/mirrors/dev1", `{"enabled":false}`)

	host.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		t.Fatalf("unexpected RPC: %s", method)
		return nil, nil
	})
	req := workspaceRequest(registeredRepo("manual"), registeredRepo("legacy"), registeredRepo("disabled"), registeredRepo("new"))
	result, err := c.PrepareWorkspace(t.Context(), req, true, func(_ context.Context, sent taskworkspace.Request) (taskworkspace.Record, error) {
		if !slices.Equal(sent.MirrorRepos, []string{"legacy"}) || !slices.Equal(sent.MirrorCacheOnlyRepos, []string{"manual"}) {
			t.Fatalf("mirror selection = %v, cache-only selection = %v", sent.MirrorRepos, sent.MirrorCacheOnlyRepos)
		}
		// The DELETE cannot get in front of a refresh authorized in this prepare.
		if w := mirrorRequest(mux, "", http.MethodDelete, repo+"legacy/mirrors/dev1?disable=1", ""); w.Code != 409 {
			t.Fatalf("DELETE during prepare: %d %s", w.Code, w.Body)
		}
		return taskworkspace.Record{Error: taskworkspace.Failure(taskworkspace.MirrorSyncRequired, "source", "", "manual", "")}, nil
	})
	if err != nil || result.Error == nil || result.Error.Code != taskworkspace.MirrorSyncRequired || result.Error.Reason == "" {
		t.Fatalf("manual-only cache miss: %+v, %v", result.Error, err)
	}
	if rec, err := st.RepoMirror(t.Context(), "dev1", "new"); err != nil || rec != nil {
		t.Fatalf("the off policy admitted a new mirror: %+v, %v", rec, err)
	}
	_, err = c.PrepareWorkspace(t.Context(), req, false, func(context.Context, taskworkspace.Request) (taskworkspace.Record, error) {
		t.Fatal("prepare was sent to a Node incapable of enforcing manual-only")
		return taskworkspace.Record{}, nil
	})
	var problem *taskworkspace.Problem
	if !errors.As(err, &problem) || problem.Code != "unsupported" || problem.RepoID != "manual" {
		t.Fatalf("unsupported cache-only prepare returned %v", err)
	}

	// An older Node returns its observation through the separate ensure RPC.
	legacy := workspaceRequest(registeredRepo("legacy"))
	syncedAt := time.Now().UTC().Truncate(time.Microsecond)
	host.HandleCalls(func(_ context.Context, _ string, method string, raw any) (any, error) {
		if in, ok := raw.(repositorywire.MirrorEnsureRequest); !ok || method != repositorywire.MethodRepoMirrorEnsure || in.RepoID != "legacy" {
			t.Fatalf("unexpected legacy RPC: %s %+v", method, raw)
		}
		return repositorywire.MirrorInfo{RepoID: "legacy", Exists: true, LastSyncedAt: syncedAt, Fetched: true}, nil
	})
	_, err = c.PrepareWorkspace(t.Context(), legacy, false, func(_ context.Context, sent taskworkspace.Request) (taskworkspace.Record, error) {
		if sent.InlineMirrorRefresh || !slices.Equal(sent.MirrorRepos, []string{"legacy"}) || len(sent.MirrorCacheOnlyRepos) != 0 {
			t.Fatalf("legacy prepare got %+v", sent)
		}
		return taskworkspace.Record{State: "ready"}, nil
	})
	if rec, readErr := st.RepoMirror(t.Context(), "dev1", "legacy"); err != nil || readErr != nil || rec == nil || !rec.LastSyncedAt.Equal(syncedAt) {
		t.Fatalf("legacy prepare lost the ensure result: %+v, %v, %v", rec, readErr, err)
	}
}

func wBodyCode(raw []byte, code string) bool {
	var body struct{ Code string }
	return json.Unmarshal(raw, &body) == nil && body.Code == code
}
