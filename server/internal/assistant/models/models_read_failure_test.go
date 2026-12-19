package models

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const providerCreateBody = `{"name":"replacement","kind":"api","api":"responses","base_url":"https://new.example.com/v1","model":"new","api_key":"synthetic-new-key","assign":["agent.new"]}`

func TestProviderReadFailureRejectsMutationAndRecovers(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		failAt                   int
	}{
		{"create initial", "POST", "/api/v1/launchers", providerCreateBody, 1},
		{"create locked", "POST", "/api/v1/launchers", providerCreateBody, 2},
		{"edit initial", "PUT", "/api/v1/launchers/old_api", providerEditBody, 1},
		{"edit locked", "PUT", "/api/v1/launchers/old_api", providerEditBody, 2},
		{"delete managed", "DELETE", "/api/v1/launchers/old_api", "", 1},
		{"delete shell fallback", "DELETE", "/api/v1/launchers/shell_example", "", 1},
		{"import preview", "GET", "/api/v1/launchers/import?machine=server", "", 1},
		{"import initial", "POST", "/api/v1/launchers/import", providerImportBody, 1},
		{"import locked", "POST", "/api/v1/launchers/import", providerImportBody, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st := providerReadFixture(t)
			before, writes := providerSettings(st.MemStore)
			sealed := storedProviders(t, st.MemStore)
			pushes := providerPushes(f)
			st.failAt = tc.failAt
			r := request(s, tc.method, tc.path, tc.body)
			if r.Code != http.StatusInternalServerError {
				t.Errorf("failed read returned %d: %s", r.Code, r.Body)
			}
			if st.reads < tc.failAt {
				t.Fatalf("selected read %d was never reached (reads %d)", tc.failAt, st.reads)
			}
			after, afterWrites := providerSettings(st.MemStore)
			if !reflect.DeepEqual(before, after) || writes != afterWrites {
				t.Error("rejected read changed durable settings or attempted a write")
			}
			if !reflect.DeepEqual(sealed, storedProviders(t, st.MemStore)) {
				t.Error("complete sealed provider records changed")
			}
			if !reflect.DeepEqual(pushes, providerPushes(f)) {
				t.Error("rejected read published node configuration")
			}
			st.recover()
			r = request(s, tc.method, tc.path, tc.body)
			if r.Code != http.StatusOK {
				t.Fatalf("healthy retry: %d %s", r.Code, r.Body)
			}
			got := storedProviders(t, st.MemStore)
			if tc.method == "PUT" {
				want := sealed[0]
				want.Model = "edited"
				want.Updated = got[0].Updated
				if !reflect.DeepEqual(want, got[0]) || !reflect.DeepEqual(sealed[1], got[1]) {
					t.Error("edit retry failed to preserve sealed credentials and unrelated fields")
				}
			} else if tc.name == "delete managed" {
				if !reflect.DeepEqual(got, sealed[1:]) {
					t.Error("delete retry changed the surviving provider")
				}
			} else if tc.method == "POST" && tc.path == "/api/v1/launchers" {
				if len(got) != 3 || !reflect.DeepEqual(got[:2], sealed) {
					t.Error("create retry did not retain both original providers")
				}
				if !bytes.Contains(r.Body.Bytes(), []byte(`"reason":"incompatible"`)) {
					t.Error("Responses provider was not kept out of launcher assignments")
				}
			} else if tc.method == "POST" {
				if len(got) != 3 {
					t.Fatalf("import retained %d providers, want three", len(got))
				}
				want := sealed[1]
				want.Updated = got[1].Updated
				want.Models = []proto.ProviderModel{{ID: "glm-5"}, {ID: "glm-air"}}
				if !reflect.DeepEqual(got[0], sealed[0]) || !reflect.DeepEqual(got[1], want) {
					t.Error("import changed existing sealed records beyond merged models")
				}
			} else if !reflect.DeepEqual(got, sealed) {
				t.Error("preview or shell hide changed managed providers")
			}
		})
	}
}

func TestProviderReadFailureAfterCommitPublishesConfirmedSnapshot(t *testing.T) {
	for _, tc := range []struct{ name, method, path, body string }{
		{"create", "POST", "/api/v1/launchers", providerCreateBody},
		{"edit", "PUT", "/api/v1/launchers/old_api", providerEditBody},
		{"delete", "DELETE", "/api/v1/launchers/old_api", ""},
		{"import", "POST", "/api/v1/launchers/import", providerImportBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st := providerReadFixture(t)
			count := len(providerPushes(f))
			st.afterWrite = true
			r := request(s, tc.method, tc.path, tc.body)
			if r.Code != http.StatusOK {
				t.Fatalf("commit: %d %s", r.Code, r.Body)
			}
			pushes := providerPushes(f)
			if len(pushes) != count+1 {
				t.Fatalf("got %d new pushes, want one", len(pushes)-count)
			}
			var payload struct {
				Launchers []proto.ManagedLauncher `json:"launchers"`
			}
			if err := json.Unmarshal(pushes[len(pushes)-1].Params, &payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Launchers) != 1 && tc.name != "import" {
				t.Fatalf("confirmed runnable provider was cleared: %+v", payload.Launchers)
			}
			var want []proto.ManagedLauncher
			for _, l := range storedProviders(t, st.MemStore) {
				if l.Kind == "api" && l.API == "responses" {
					continue
				}
				m := l.ManagedLauncher
				var err error
				if m.APIKey, err = s.OpenKey(l.KeySealed); err != nil {
					t.Fatal(err)
				}
				if m.Headers, err = s.OpenKey(l.HeadersSealed); err != nil {
					t.Fatal(err)
				}
				if m.Env, err = s.OpenKey(l.EnvSealed); err != nil {
					t.Fatal(err)
				}
				m.HasHeaders, m.HasEnv = m.Headers != "", m.Env != ""
				want = append(want, m)
			}
			if !reflect.DeepEqual(want, payload.Launchers) {
				t.Error("published providers differ from the complete committed snapshot")
			}
			// Profile notifications and trust changes must also retain the last good configuration.
			s.PushManaged(context.Background(), "")
			if len(providerPushes(f)) != len(pushes) {
				t.Error("failed post-commit read published a replacement")
			}
			st.recover()
			s.PushManaged(context.Background(), "")
			if len(providerPushes(f)) != len(pushes)+1 {
				t.Error("healthy publication retry did not recover")
			}
		})
	}
}

func TestProviderReadFailureMissingSettingAllowsFirstCreation(t *testing.T) {
	s, _, st := modelService(t)
	values, _ := providerSettings(st)
	if _, ok := values[LaunchersManagedKey]; ok {
		t.Fatal("fixture already has providers")
	}
	r := request(s, "POST", "/api/v1/launchers", providerCreateBody)
	if r.Code != http.StatusOK {
		t.Fatalf("first creation: %d %s", r.Code, r.Body)
	}
	got := storedProviders(t, st)
	if len(got) != 1 || got[0].Name != "replacement" || got[0].KeySealed == "" {
		t.Fatal("first creation did not seal its key")
	}
}

func TestProviderReadFailureInvalidJSONIsNotEmpty(t *testing.T) {
	s, f, st := providerReadFixture(t)
	st.SetRaw(LaunchersManagedKey, []byte(`[{"name":"partial"},`))
	before, writes := providerSettings(st.MemStore)
	pushes := providerPushes(f)
	for _, call := range []struct{ method, path, body string }{
		{"POST", "/api/v1/launchers", providerCreateBody}, {"PUT", "/api/v1/launchers/old_api", providerEditBody},
		{"DELETE", "/api/v1/launchers/shell_example", ""},
		{"GET", "/api/v1/launchers/import?machine=server", ""}, {"POST", "/api/v1/launchers/import", providerImportBody},
	} {
		if r := request(s, call.method, call.path, call.body); r.Code != http.StatusInternalServerError {
			t.Errorf("%s invalid JSON: %d", call.method, r.Code)
		}
	}
	s.PushManaged(context.Background(), "")
	after, afterWrites := providerSettings(st.MemStore)
	if writes != afterWrites || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(pushes, providerPushes(f)) {
		t.Error("invalid JSON mutated or published configuration")
	}
}

func TestProviderReadFailureConcurrentCreatesPreserveProviders(t *testing.T) {
	s, _, st := providerReadFixture(t)
	before := storedProviders(t, st.MemStore)
	names := []string{"parallel_a", "parallel_b"}
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, err := json.Marshal(map[string]any{"name": name, "kind": "api", "api": "responses", "base_url": "https://parallel.example.com", "model": "synthetic"})
			if err != nil {
				t.Error(err)
				return
			}
			if r := request(s, "POST", "/api/v1/launchers", string(body)); r.Code != http.StatusOK {
				t.Errorf("parallel create: %d %s", r.Code, r.Body)
			}
		}()
	}
	wg.Wait()
	got := storedProviders(t, st.MemStore)
	if len(got) != 4 || !reflect.DeepEqual(before, got[:2]) {
		t.Fatal("concurrent creation lost an existing provider")
	}
	for _, name := range names {
		if !slices.ContainsFunc(got, func(l StoredLauncher) bool { return l.Name == name }) {
			t.Errorf("missing %s", name)
		}
	}
}

// The old edit path did a third managed read immediately before overwriting the list.
func TestProviderReadFailureEditUsesConfirmedSnapshot(t *testing.T) {
	s, _, st := providerReadFixture(t)
	before := storedProviders(t, st.MemStore)
	st.failAt = 3
	r := request(s, "PUT", "/api/v1/launchers/old_api", providerEditBody)
	if r.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", r.Code, r.Body)
	}
	got := storedProviders(t, st.MemStore)
	if st.reads != 2 || len(got) != 2 {
		t.Fatalf("edit reread or lost its confirmed snapshot: reads=%d providers=%d", st.reads, len(got))
	}
	want := before[0]
	want.Model = "edited"
	want.Updated = got[0].Updated
	if !reflect.DeepEqual(want, got[0]) || !reflect.DeepEqual(before[1], got[1]) {
		t.Error("edit changed sealed records beyond the requested model")
	}
}

func TestProviderReadFailureAssignmentIsCheckedAndRecovers(t *testing.T) {
	s, _, st := providerReadFixture(t)
	before, writes := providerSettings(st.MemStore)
	st.failAt = 1
	assigned, kept := s.AssignIfDefault(context.Background(), "launcher.old_launcher", []string{"agent.new"})
	if len(assigned) != 0 || !reflect.DeepEqual(kept, []KeptPurpose{{Purpose: "agent.new", Reason: KeptFailed}}) {
		t.Fatalf("failed assignment: assigned=%v kept=%v", assigned, kept)
	}
	after, afterWrites := providerSettings(st.MemStore)
	if writes != afterWrites || !reflect.DeepEqual(before, after) {
		t.Fatal("failed assignment wrote configuration")
	}
	st.recover()
	assigned, kept = s.AssignIfDefault(context.Background(), "launcher.old_launcher", []string{"agent.new"})
	if !reflect.DeepEqual(assigned, []string{"agent.new"}) || len(kept) != 0 {
		t.Fatalf("healthy assignment did not recover: assigned=%v kept=%v", assigned, kept)
	}
}

func TestProviderReadFailureDeleteRetainsExplicitUse(t *testing.T) {
	s, f, st := providerReadFixture(t)
	// Explicit choices keep these API purposes on the first managed API provider.
	for _, id := range []string{"kb", "inbox.triage"} {
		binding := ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.old_api"}}
		if err := st.MemStore.PutSetting(context.Background(), ModelRecordKey(id), binding); err != nil {
			t.Fatal(err)
		}
	}
	before, writes := providerSettings(st.MemStore)
	pushes := providerPushes(f)
	st.failAt = 2
	r := request(s, "DELETE", "/api/v1/launchers/old_api", "")
	if r.Code != http.StatusConflict {
		t.Fatalf("in-use fallback lost its checked snapshot: %d %s", r.Code, r.Body)
	}
	if st.reads != 1 {
		t.Fatalf("in-use resolution reread the managed providers %d times", st.reads)
	}
	after, afterWrites := providerSettings(st.MemStore)
	if writes != afterWrites || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(pushes, providerPushes(f)) {
		t.Error("in-use provider was changed or republished")
	}
}
