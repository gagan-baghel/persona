//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
)

func TestRepositorySettingsIsolationAndVerificationGate(t *testing.T) {
	st := ruleStore{&memStore{}}
	s, calls := repositoryService(t, st)
	other, otherCalls := repositoryService(t, ruleStore{&memStore{}})
	other.id = "work"
	w := placeDo(s, "", "POST", repoBase, repoExample)
	var saved struct{ Repository RepositoryBinding }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Repository.ID == "" || saved.Repository.VerifiedAt.IsZero() {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	id := saved.Repository.ID
	if *calls != 1 {
		t.Fatal("creation checks once")
	}
	if w := placeDo(s, "", "POST", repoBase, strings.ReplaceAll(repoExample, "https://gitlab.example.com/example/subgroup/project.git", "git@gitlab.example.com:example/subgroup/project.git")); w.Code != 409 || *calls != 1 {
		t.Fatalf("duplicate is refused without recheck: %d %s, calls %d", w.Code, w.Body, *calls)
	}
	next, nextCalls := repositoryService(t, st)
	w = placeDo(next, "", "PUT", repoBase+"/"+id, strings.Replace(repoExample, `"Example"`, `"Renamed"`, 1))
	if w.Code != 200 || *nextCalls != 0 || !strings.Contains(w.Body.String(), "Renamed") || !strings.Contains(w.Body.String(), saved.Repository.VerifiedAt.Format("2006-01-02T15:04:05")) {
		t.Fatalf("descriptive edits persist without rechecking: %d %s", w.Code, w.Body)
	}
	if w := placeDo(other, "", "GET", repoBase+"/"+id, ""); w.Code != 404 {
		t.Fatalf("another assistant: %d", w.Code)
	}
	if w := placeDo(other, "", "POST", repoBase, repoExample); w.Code != 200 || *otherCalls != 1 {
		t.Fatalf("independent binding: %d %s", w.Code, w.Body)
	}
	next.repositoryCheck = func(context.Context, repository.Identity) error { return &repository.CheckError{Code: "unavailable"} }
	changed := strings.ReplaceAll(repoExample, "subgroup/project", "subgroup/changed")
	if w := placeDo(next, "", "PUT", repoBase+"/"+id, changed); w.Code != 422 {
		t.Fatalf("unverified change: %d %s", w.Code, w.Body)
	}
	if w := placeDo(next, "", "GET", repoBase+"/"+id, ""); !strings.Contains(w.Body.String(), "subgroup/project") {
		t.Fatal("failed check overwrote binding", w.Body)
	}
	if w := placeDo(next, "", "POST", repoBase, changed); w.Code != 422 {
		t.Fatalf("unverified creation: %d", w.Code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		path := repoBase
		if method != "POST" {
			path += "/" + id
		}
		if w := placeDo(s, "read", method, path, repoExample); w.Code != 403 {
			t.Errorf("%s read-only: %d", method, w.Code)
		}
	}
	for _, bad := range []string{
		`{"url":"https://token@code.example.com/example/project"}`,
		`{"url":"https://github.com/example/project","verified_at":"2026-01-01T00:00:00Z"}`,
		`{"url":"https://github.com/example/project","manager_id":"other"}`,
		repoExample + `{}`,
	} {
		if w := placeDo(s, "", "POST", repoBase, bad); w.Code != 400 {
			t.Errorf("invalid: %d %s", w.Code, w.Body)
		}
	}
}

func TestRepositoryReferenceCatalog(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		testRepositoryReferenceCatalog(t, ruleStore{&memStore{}})
	})
	t.Run("postgres", func(t *testing.T) {
		database := managerDB(t)
		testRepositoryReferenceCatalog(t, database)
	})
}

func testRepositoryReferenceCatalog(t *testing.T, store Store) {
	t.Helper()
	const referenceView = "?include_references=true"
	const canonical = "https://code.example.test/team/project"
	const evidence = "https://checks.example.test/runs/7?view=summary#result"
	const reference = `{"save_mode":"reference","url":"https://CODE.EXAMPLE.TEST:443/team/project.git/","agent_check_url":"` + evidence + `"}`
	const checked = `{"provider":"gitlab","url":"` + canonical + `","name":"Project note"}`
	s, calls := repositoryService(t, store)
	var checkErr error
	s.repositoryCheck = func(context.Context, repository.Identity) error {
		*calls++
		return checkErr
	}
	type view struct {
		ID                 string
		Name               string
		Provider           string
		CanonicalURL       string     `json:"canonical_url"`
		AgentCheckURL      string     `json:"agent_check_url"`
		VerifiedAt         *time.Time `json:"verified_at"`
		VerificationStatus string     `json:"verification_status"`
	}
	type reply struct {
		SupportsReferences bool  `json:"supports_repository_references"`
		Revision           int64 `json:"catalog_revision"`
		Repositories       []view
		Repository         view
		Identity           repository.Identity
		Name               string
		AgentCheckURL      string `json:"agent_check_url"`
	}
	request := func(method, path, body string) reply {
		t.Helper()
		w := placeDo(s, "", method, path, body)
		var got reply
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return got
	}
	preview := request("POST", repoBase+"/preview", reference)
	if preview.Identity.CanonicalURL != canonical || preview.Name != "project" || preview.AgentCheckURL != evidence || *calls != 0 {
		t.Fatalf("offline preview: %+v, checks %d", preview, *calls)
	}
	if exists, err := s.store().Setting(t.Context(), repositoriesKey, &repositoryDocument{}); err != nil || exists {
		t.Fatalf("preview populated the catalog setting: exists %v, err %v", exists, err)
	}
	doc := request("GET", repoBase+referenceView, "")
	if !doc.SupportsReferences || doc.Revision != 0 || len(doc.Repositories) != 0 {
		t.Fatalf("preview changed the catalog: %+v", doc)
	}
	saved := request("POST", repoBase, reference).Repository
	if saved.ID == "" || saved.Provider != "reference" || saved.CanonicalURL != canonical || saved.Name != preview.Name || saved.AgentCheckURL != evidence ||
		saved.VerifiedAt != nil || saved.VerificationStatus != "unverified" || *calls != 0 {
		t.Fatalf("offline save: %+v, checks %d", saved, *calls)
	}
	path := repoBase + "/" + saved.ID
	if legacy := request("GET", repoBase, ""); !legacy.SupportsReferences || legacy.Revision != 1 || len(legacy.Repositories) != 0 {
		t.Fatalf("legacy catalog: %+v", legacy)
	}
	if w := placeDo(s, "", "GET", path, ""); w.Code != 404 {
		t.Fatalf("legacy detail exposed a reference: %d %s", w.Code, w.Body)
	}
	if detail := request("GET", path+referenceView, "").Repository; detail != saved {
		t.Fatalf("reference detail: %+v", detail)
	}
	for _, duplicate := range []string{
		`{"save_mode":"reference","url":"ssh://git@code.example.test:2222/team/project.git"}`,
		checked,
	} {
		if w := placeDo(s, "", "POST", repoBase, duplicate); w.Code != 409 || *calls != 0 {
			t.Fatalf("duplicate root: %d %s, checks %d", w.Code, w.Body, *calls)
		}
	}
	for _, invalid := range []string{
		`{"save_mode":"reference","url":"https://code.example.test/team/project?token=secret"}`,
		`{"save_mode":"reference","url":"` + canonical + `","clone_url":"https://code.example.test/team/other"}`,
		`{"save_mode":"reference","url":"` + canonical + `","agent_check_url":"https://checks.example.test/?%74oken=secret"}`,
		`{"save_mode":"unknown","url":"https://github.com/team/project"}`,
	} {
		if w := placeDo(s, "", "POST", repoBase, invalid); w.Code != 400 || *calls != 0 {
			t.Fatalf("invalid save: %d %s, checks %d", w.Code, w.Body, *calls)
		}
	}
	verified := request("POST", repoBase, repoExample).Repository
	legacy := request("GET", repoBase, "")
	if len(legacy.Repositories) != 1 || legacy.Repositories[0].ID != verified.ID || verified.VerifiedAt == nil ||
		verified.VerificationStatus != "verified" || *calls != 1 {
		t.Fatalf("legacy catalog after checked save: %+v, checks %d", legacy, *calls)
	}
	if w := placeDo(s, "", "PUT", repoBase, `{"repositories":[]}`); w.Code != 405 {
		t.Fatalf("collection replacement: %d %s", w.Code, w.Body)
	}
	request("PUT", repoBase+"/"+verified.ID, strings.Replace(repoExample, "Example", "Renamed", 1))
	full := request("GET", repoBase+referenceView, "")
	if len(full.Repositories) != 2 || full.Repositories[0] != saved || full.Repositories[1].Name != "Renamed" || *calls != 1 {
		t.Fatalf("legacy edit changed the hidden row: %+v, checks %d", full, *calls)
	}

	edited := request("PUT", path, `{"save_mode":"reference","url":"`+canonical+`","name":"Edited offline"}`).Repository
	if edited.ID != saved.ID || edited.Name != "Edited offline" || edited.AgentCheckURL != evidence || edited.VerifiedAt != nil ||
		edited.VerificationStatus != "unverified" || *calls != 1 {
		t.Fatalf("offline edit: %+v, checks %d", edited, *calls)
	}
	before := placeDo(s, "", "GET", repoBase+referenceView, "").Body.String()
	checkErr = &repository.CheckError{Code: "unavailable"}
	if w := placeDo(s, "", "PUT", path, checked); w.Code != 422 || *calls != 2 {
		t.Fatalf("failed verification: %d %s, checks %d", w.Code, w.Body, *calls)
	}
	if after := placeDo(s, "", "GET", repoBase+referenceView, "").Body.String(); before != after {
		t.Fatalf("failed verification changed the catalog: %s -> %s", before, after)
	}
	checkErr = nil
	upgraded := request("PUT", path, checked).Repository
	if upgraded.ID != saved.ID || upgraded.Provider != "gitlab" || upgraded.CanonicalURL != canonical || upgraded.AgentCheckURL != evidence ||
		upgraded.VerifiedAt == nil || upgraded.VerifiedAt.IsZero() || upgraded.VerificationStatus != "verified" || *calls != 3 {
		t.Fatalf("verification did not update the existing ID: %+v, checks %d", upgraded, *calls)
	}
	if legacy := request("GET", repoBase, ""); legacy.Revision != full.Revision+2 || len(legacy.Repositories) != 2 {
		t.Fatalf("verified reference still hidden or wrong revision: %+v", legacy)
	}
	const nextEvidence = "http://checks.example.test/runs/8"
	withEvidence := strings.TrimSuffix(checked, "}") + `,"agent_check_url":"` + nextEvidence + `"}`
	updated := request("PUT", path, withEvidence).Repository
	if updated.AgentCheckURL != nextEvidence || updated.VerifiedAt == nil || !updated.VerifiedAt.Equal(*upgraded.VerifiedAt) || *calls != 3 {
		t.Fatalf("editing evidence changed provider verification: %+v, checks %d", updated, *calls)
	}
	replaced := request("PUT", path, strings.Replace(withEvidence, canonical, "https://code.example.test/team/replaced", 1)).Repository
	if replaced.AgentCheckURL != "" || replaced.VerifiedAt == nil || *calls != 4 {
		t.Fatalf("evidence carried to a new address: %+v, checks %d", replaced, *calls)
	}
}

func TestRepositoryReferenceSkipsUnavailableProvider(t *testing.T) {
	s, provider, checks := acmeService(t, ruleStore{&memStore{}})
	provider.set(true, repository.ProviderOff)
	const body = `{"save_mode":"reference","url":"https://code.acme.test/Team/App"}`
	for _, path := range []string{repoBase + "/preview", repoBase} {
		if w := placeDo(s, "", "POST", path, body); w.Code != 200 {
			t.Fatalf("offline POST %s: %d %s", path, w.Code, w.Body)
		}
	}
	if calls, lookups := provider.asked(), provider.looked(); len(calls) != 0 || lookups != 0 || *checks != 0 {
		t.Fatalf("offline reference touched a provider: %v, lookups %d, builtin checks %d", calls, lookups, *checks)
	}
}

func TestRepositoryUnbindAndReceiptScopedUndo(t *testing.T) {
	s, calls := repositoryService(t, ruleStore{&memStore{}})
	w := placeDo(s, "", "POST", repoBase, repoExample)
	var saved struct{ Repository RepositoryBinding }
	_ = json.Unmarshal(w.Body.Bytes(), &saved)
	path := repoBase + "/" + saved.Repository.ID
	w = placeDo(s, "", "DELETE", path, "")
	var removed struct{ Receipt string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &removed) != nil || removed.Receipt == "" {
		t.Fatalf("unbind: %d %s", w.Code, w.Body)
	}
	other, _ := repositoryService(t, ruleStore{&memStore{}})
	other.id = "work"
	if w := placeDo(other, "", "POST", path+"/restore", `{"receipt":"`+removed.Receipt+`"}`); w.Code != 409 {
		t.Fatalf("another manager restored a foreign receipt: %d %s", w.Code, w.Body)
	}
	if w := placeDo(s, "", "GET", path, ""); w.Code != 404 {
		t.Fatal("unbound appears in reads")
	}
	if w := placeDo(s, "", "POST", path+"/restore", `{"receipt":"stale"}`); w.Code != 409 {
		t.Fatal("stale undo accepted")
	}
	w = placeDo(s, "", "POST", path+"/restore", `{"receipt":"`+removed.Receipt+`"}`)
	if w.Code != 200 || *calls != 1 || !strings.Contains(w.Body.String(), saved.Repository.ID) {
		t.Fatalf("undo without re-probe: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "POST", path+"/restore", `{"receipt":"`+removed.Receipt+`"}`)
	if w.Code != 409 {
		t.Fatal("receipt replay accepted")
	}
}

func TestRepositoryStorageFailuresStayFailures(t *testing.T) {
	s, calls := repositoryService(t, nil)
	if w := placeDo(s, "", "POST", repoBase, repoExample); w.Code != 503 || *calls != 0 {
		t.Fatalf("no store: %d calls %d", w.Code, *calls)
	}
	s, _ = repositoryService(t, &storeOver{Store: ruleStore{&memStore{}}, setting: func(context.Context, string, any) (bool, error) {
		return false, errors.New("synthetic private store detail")
	}})
	if w := placeDo(s, "", "POST", repoBase, repoExample); w.Code != 503 {
		t.Fatalf("read failure: %d %s", w.Code, w.Body)
	}
}

func TestRepositoryPostgresPersistenceAndIsolation(t *testing.T) {
	dsn := newMigratedDatabase(t, db.ManagerSet)
	database, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	s, calls := repositoryService(t, database)
	w := placeDo(s, "", "POST", repoBase, repoExample)
	var saved struct{ Repository RepositoryBinding }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	database.Close()
	database, err = db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	s, _ = repositoryService(t, database)
	if w := placeDo(s, "", "GET", repoBase+"/"+saved.Repository.ID, ""); w.Code != 200 || !strings.Contains(w.Body.String(), saved.Repository.ID) || *calls != 1 {
		t.Fatalf("reopen: %d %s", w.Code, w.Body)
	}
	otherDB, err := db.Open(t.Context(), newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(otherDB.Close)
	other, _ := repositoryService(t, otherDB)
	if w := placeDo(other, "", "GET", repoBase+"/"+saved.Repository.ID, ""); w.Code != 404 {
		t.Fatalf("cross-manager database: %d", w.Code)
	}
}

type repositoryCASStore struct {
	Store
	saved bool
	err   error
}

func (s repositoryCASStore) CompareSetting(context.Context, string, int64, any) (bool, error) {
	return s.saved, s.err
}

func TestRepositoryPreviewAndWriteFailures(t *testing.T) {
	for _, tc := range []struct {
		saved  bool
		err    error
		status int
	}{
		{false, nil, 409}, {false, errors.New("synthetic private write detail"), 503},
	} {
		for _, body := range []string{repoExample, `{"save_mode":"reference","url":"https://code.example.test/team/project"}`} {
			s, calls := repositoryService(t, repositoryCASStore{ruleStore{&memStore{}}, tc.saved, tc.err})
			if w := placeDo(s, "", "POST", repoBase+"/preview", body); w.Code != 200 || *calls != 0 {
				t.Fatalf("preview: %d %s", w.Code, w.Body)
			}
			w := placeDo(s, "", "POST", repoBase, body)
			if w.Code != tc.status || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("failed write: %d %s", w.Code, w.Body)
			}
			if w := placeDo(s, "", "GET", repoBase+"?include_references=true", ""); strings.Contains(w.Body.String(), "repo_") {
				t.Fatal("failed write became visible", w.Body)
			}
		}
	}
}

func TestRepositoryPreviewCheckAndStorageUseSameIdentity(t *testing.T) {
	for _, remote := range []string{
		"https://github.com/example/project/pull/5581?diff=split#review",
		"git@" + "github.com:example/project.git",
		"ssh://git@" + "ssh.github.com:443/example/project.git",
		"https://gitlab.com/group/sub/project/-/merge_requests/1#note",
		"http://code.example.com:8080/group/sub/project/-/tree/main",
	} {
		t.Run(remote, func(t *testing.T) {
			provider := ""
			if strings.Contains(remote, "code.example.com") {
				provider = "gitlab"
			}
			body, _ := json.Marshal(repositoryInput{URL: remote, Provider: provider})
			st := ruleStore{&memStore{}}
			s, calls := repositoryService(t, st)
			w := placeDo(s, "", "POST", repoBase+"/preview", string(body))
			var preview struct{ Identity repository.Identity }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preview) != nil || *calls != 0 {
				t.Fatalf("static preview: %d %s", w.Code, w.Body)
			}
			s.repositoryCheck = func(_ context.Context, id repository.Identity) error {
				*calls++
				if id != preview.Identity {
					t.Fatalf("check identity differs from preview: %+v", id)
				}
				return nil
			}
			w = placeDo(s, "", "POST", repoBase, string(body))
			var saved struct{ Repository RepositoryBinding }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Repository.Identity != preview.Identity || *calls != 1 {
				t.Fatalf("save: %d %s", w.Code, w.Body)
			}
			doc, err := s.repositoryDocument(context.Background())
			if err != nil || len(doc.Repositories) != 1 || doc.Repositories[0].Identity != preview.Identity {
				t.Fatalf("stored identity: %+v %v", doc, err)
			}
		})
	}
}

func TestRepositoryFailedChecksNeverPersist(t *testing.T) {
	for _, code := range []string{"timeout", "canceled", "network", "rate_limited", "unsafe_target"} {
		t.Run(code, func(t *testing.T) {
			s, _ := repositoryService(t, ruleStore{&memStore{}})
			s.repositoryCheck = func(context.Context, repository.Identity) error { return &repository.CheckError{Code: code} }
			if w := placeDo(s, "", "POST", repoBase, repoExample); w.Code != 422 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			doc, err := s.repositoryDocument(context.Background())
			if err != nil || len(doc.Repositories) != 0 || doc.Revision != 0 {
				t.Fatalf("failed check changed storage: %+v %v", doc, err)
			}
		})
	}
}

func TestRepositoryTaskWorkflowPersistenceValidationAndTools(t *testing.T) {
	s, calls := repositoryService(t, ruleStore{&memStore{}})
	// Default (unset): omitted on wire and in repository_get / repositories_list.
	w := placeDo(s, "", "POST", repoBase, repoExample)
	var saved struct{ Repository RepositoryBinding }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Repository.TaskWorkflow != "" {
		t.Fatalf("default save: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), `"task_workflow"`) {
		t.Fatalf("unset task_workflow should be omitted from JSON: %s", w.Body)
	}
	id := saved.Repository.ID
	if *calls != 1 {
		t.Fatalf("expected 1 check, got %d", *calls)
	}

	// Update to shared_branch without re-probing remote.
	sharedBody := strings.TrimSuffix(repoExample, "}") + `,"task_workflow":"shared_branch"}`
	w = placeDo(s, "", "PUT", repoBase+"/"+id, sharedBody)
	if w.Code != 200 || *calls != 1 {
		t.Fatalf("shared_branch update: %d %s (calls=%d)", w.Code, w.Body, *calls)
	}
	if !strings.Contains(w.Body.String(), `"task_workflow":"shared_branch"`) {
		t.Fatalf("expected task_workflow in PUT response: %s", w.Body)
	}

	// Surfaced in repository_get and repositories_list.
	out, err := s.toolRepositories(context.Background(), "repository_get", json.RawMessage(`{"id":"`+id+`"}`))
	if err != nil || !strings.Contains(out, `"task_workflow":"shared_branch"`) {
		t.Fatalf("repository_get: %s %v", out, err)
	}
	out, err = s.toolRepositories(context.Background(), "repositories_list", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(out, `"task_workflow":"shared_branch"`) {
		t.Fatalf("repositories_list: %s %v", out, err)
	}

	// Unbind + restore preserves task_workflow.
	w = placeDo(s, "", "DELETE", repoBase+"/"+id, "")
	var removed struct{ Receipt string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &removed) != nil {
		t.Fatalf("unbind: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "POST", repoBase+"/"+id+"/restore", `{"receipt":"`+removed.Receipt+`"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"task_workflow":"shared_branch"`) {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}

	// Explicit isolated round-trips; omitting clears back to unset.
	isolatedBody := strings.TrimSuffix(repoExample, "}") + `,"task_workflow":"isolated"}`
	w = placeDo(s, "", "PUT", repoBase+"/"+id, isolatedBody)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"task_workflow":"isolated"`) {
		t.Fatalf("isolated update: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "PUT", repoBase+"/"+id, repoExample)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"task_workflow"`) {
		t.Fatalf("clear to default: %d %s", w.Code, w.Body)
	}

	// Invalid value is rejected with 400 without mutating stored record.
	invalidBody := strings.TrimSuffix(repoExample, "}") + `,"task_workflow":"always_merge"}`
	if w := placeDo(s, "", "PUT", repoBase+"/"+id, invalidBody); w.Code != 400 {
		t.Fatalf("invalid task_workflow: %d %s", w.Code, w.Body)
	}
	if w := placeDo(s, "", "POST", repoBase, `{"url":"https://github.com/example/other","task_workflow":"bogus"}`); w.Code != 400 {
		t.Fatalf("invalid create task_workflow: %d %s", w.Code, w.Body)
	}
}
