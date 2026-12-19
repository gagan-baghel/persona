package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
)

type ownerPriorityStore struct {
	*boardIntegrationStore
}

func (*ownerPriorityStore) FeedConversations(context.Context, []string, []string) (map[string][]string, error) {
	return map[string][]string{}, nil
}

func readPrioritizeOwnerRequestsHTTP(t *testing.T, svc *assistant.Service) bool {
	t.Helper()
	rec := assistantHTTPRequest(t, svc, http.MethodGet, "/api/v1/assistant", "assistant", "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant status=%d body=%s", rec.Code, rec.Body.String())
	}
	var view struct {
		PrioritizeOwnerRequests bool `json:"prioritize_owner_requests"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view.PrioritizeOwnerRequests
}

func TestPrioritizeOwnerRequestsCatalogAndLocalization(t *testing.T) {
	entry := settings.ManagerEntry(settings.PrioritizeOwnerRequestsKey, nil)
	if entry.Title == "" || entry.About == "" || entry.Value != "true or false" {
		t.Fatalf("catalog entry incomplete: %+v", entry)
	}
	if !strings.Contains(strings.ToLower(entry.About), "off by default") {
		t.Fatalf("catalog About must state default-off behavior: %q", entry.About)
	}
	if settings.InternalFleetAutoApproved(settings.PrioritizeOwnerRequestsKey) {
		t.Fatal("assistant.prioritize_owner_requests must not be auto-approved without owner confirmation")
	}
	summary := settings.PrioritizeOwnerRequestsAppliedSummary(settings.PrioritizeOwnerRequestsKey, true)
	if !strings.Contains(summary, settings.PrioritizeOwnerRequestsKey) || !strings.Contains(summary, "true") {
		t.Fatalf("unexpected applied summary: %q", summary)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.Ja, i18n.ZhHans} {
		for _, key := range []string{
			"assistant-settings_tool.title_prioritize_owner_requests",
			"assistant-settings_tool.change_prioritize_owner_requests",
			"assistant-profile.bad_prioritize_owner_requests",
		} {
			got := i18n.T(lang, key, i18n.Args{"before": "false", "after": "true"})
			if got == "" || got == key {
				t.Fatalf("missing i18n copy for lang=%q key=%q (got %q)", lang, key, got)
			}
		}
	}
}

func TestOwnerRequestedProvenanceOverrideAndViewRankingHTTP(t *testing.T) {
	hub := newBatchTestHub("en", true, assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true})
	store := &ownerPriorityStore{boardIntegrationStore: newBoardIntegrationStore()}
	svc := newBoardIntegrationService(t, hub, store)

	// 1. Default setting is OFF (100% backward compatible).
	if readPrioritizeOwnerRequestsHTTP(t, svc) {
		t.Fatal("prioritize_owner_requests default = true, want false")
	}
	// Null value rejected with 400.
	if rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full", `{"prioritize_owner_requests":null}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("null prioritize_owner_requests status=%d want 400", rec.Code)
	}

	type createdTodo struct {
		Todo struct {
			ID                    string `json:"id"`
			Priority              string `json:"priority"`
			OwnerRequested        bool   `json:"owner_requested"`
			OwnerPriorityOverride bool   `json:"owner_priority_override"`
		} `json:"todo"`
	}
	createTodo := func(role, body string) (int, createdTodo) {
		t.Helper()
		rec := assistantHTTPRequest(t, svc, http.MethodPost, "/api/v1/todos", "assistant", role, body)
		var out createdTodo
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("decode create todo: %v body=%s", err, rec.Body.String())
			}
		}
		return rec.Code, out
	}

	// 2. Anti-spoofing on POST /api/v1/todos: extension cannot spoof owner_requested or owner_priority_override.
	if code, _ := createTodo("extension", `{"title":"Spoofed owner task","owner_requested":true}`); code != http.StatusForbidden {
		t.Fatalf("extension spoof owner_requested status=%d want 403", code)
	}
	if code, _ := createTodo("extension", `{"title":"Spoofed override","owner_priority_override":false}`); code != http.StatusForbidden {
		t.Fatalf("extension spoof owner_priority_override status=%d want 403", code)
	}

	// Extension-created high-priority todo has owner_requested=false.
	code, autoHigh := createTodo("extension", `{"title":"Automated high priority","priority":"high"}`)
	if code != http.StatusOK || autoHigh.Todo.OwnerRequested || autoHigh.Todo.OwnerPriorityOverride {
		t.Fatalf("extension create = (%d, %+v), want 200 owner_requested=false", code, autoHigh.Todo)
	}

	// Authenticated owner creates normal-priority todo -> hub-verified owner_requested=true, override=false.
	code, ownerNormal := createTodo("full", `{"title":"Owner direct ask"}`)
	if code != http.StatusOK || !ownerNormal.Todo.OwnerRequested || ownerNormal.Todo.OwnerPriorityOverride {
		t.Fatalf("owner create = (%d, %+v), want 200 owner_requested=true override=false", code, ownerNormal.Todo)
	}

	// Authenticated owner creates explicit low-priority todo -> owner_requested=true, override=true.
	code, ownerLow := createTodo("full", `{"title":"Owner low ask","priority":"low"}`)
	if code != http.StatusOK || !ownerLow.Todo.OwnerRequested || !ownerLow.Todo.OwnerPriorityOverride {
		t.Fatalf("owner low create = (%d, %+v), want 200 owner_requested=true override=true", code, ownerLow.Todo)
	}

	// Authenticated owner creates a second direct ask and explicitly demotes it to normal via PATCH.
	code, ownerDemoted := createTodo("full", `{"title":"Owner ask later demoted"}`)
	if code != http.StatusOK || !ownerDemoted.Todo.OwnerRequested || ownerDemoted.Todo.OwnerPriorityOverride {
		t.Fatalf("owner demote setup = (%d, %+v)", code, ownerDemoted.Todo)
	}
	rec := assistantHTTPRequest(t, svc, http.MethodPatch, "/api/v1/todos/"+ownerDemoted.Todo.ID, "assistant", "full", `{"priority":"normal"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner demote PATCH status=%d body=%s", rec.Code, rec.Body.String())
	}
	var patched createdTodo
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if !patched.Todo.OwnerRequested || !patched.Todo.OwnerPriorityOverride {
		t.Fatalf("after owner demote PATCH: %+v, want owner_requested=true override=true", patched.Todo)
	}

	// Anti-spoofing on PATCH: extension cannot forge owner_requested or clear owner_priority_override.
	if rec := assistantHTTPRequest(t, svc, http.MethodPatch, "/api/v1/todos/"+autoHigh.Todo.ID, "assistant", "extension", `{"owner_requested":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("extension PATCH spoof owner_requested status=%d want 403", rec.Code)
	}
	if rec := assistantHTTPRequest(t, svc, http.MethodPatch, "/api/v1/todos/"+ownerDemoted.Todo.ID, "assistant", "extension", `{"owner_priority_override":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("extension PATCH clear override status=%d want 403", rec.Code)
	}
	if rec := assistantHTTPRequest(t, svc, http.MethodPatch, "/api/v1/todos/"+autoHigh.Todo.ID, "assistant", "full", `{"owner_requested":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("owner PATCH forge provenance on non-owner item status=%d want 403", rec.Code)
	}

	// Owner deferral via Someday sets owner_priority_override=true and persists after unsomeday.
	code, ownerDeferred := createTodo("full", `{"title":"Owner ask deferred"}`)
	if code != http.StatusOK || !ownerDeferred.Todo.OwnerRequested || ownerDeferred.Todo.OwnerPriorityOverride {
		t.Fatalf("owner defer setup = (%d, %+v)", code, ownerDeferred.Todo)
	}
	until := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	rec = assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/todos/"+ownerDeferred.Todo.ID+"/someday", "assistant", "full", `{"until":"`+until+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT someday status=%d body=%s", rec.Code, rec.Body.String())
	}
	var somedayOut createdTodo
	if err := json.Unmarshal(rec.Body.Bytes(), &somedayOut); err != nil {
		t.Fatal(err)
	}
	if !somedayOut.Todo.OwnerPriorityOverride {
		t.Fatalf("PUT someday did not record owner_priority_override=true: %+v", somedayOut.Todo)
	}
	// Take back out of Someday: override must remain true so system never re-elevates it.
	rec = assistantHTTPRequest(t, svc, http.MethodDelete, "/api/v1/todos/"+ownerDeferred.Todo.ID+"/someday", "assistant", "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE someday status=%d body=%s", rec.Code, rec.Body.String())
	}
	var unsomedayOut createdTodo
	if err := json.Unmarshal(rec.Body.Bytes(), &unsomedayOut); err != nil {
		t.Fatal(err)
	}
	if !unsomedayOut.Todo.OwnerPriorityOverride {
		t.Fatalf("DELETE someday lost owner_priority_override=true: %+v", unsomedayOut.Todo)
	}

	// Add a due-dated non-owner item to verify hard due-date constraints stay respected.
	dueAt := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	code, dueAuto := createTodo("extension", `{"title":"Automated due soon","due_at":"`+dueAt+`"}`)
	if code != http.StatusOK {
		t.Fatalf("dueAuto create status=%d", code)
	}

	ranks := func() map[string]int {
		t.Helper()
		rec := assistantHTTPRequest(t, svc, http.MethodGet, "/api/v1/todos", "assistant", "full", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/todos status=%d body=%s", rec.Code, rec.Body.String())
		}
		var list struct {
			Todos []struct {
				ID   string `json:"id"`
				View struct {
					Section string `json:"section"`
					Rank    int    `json:"rank"`
				} `json:"view"`
			} `json:"todos"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]int, len(list.Todos))
		for _, td := range list.Todos {
			out[td.ID] = td.View.Rank
		}
		return out
	}

	// 3. With prioritize_owner_requests OFF (default): dueAuto < autoHigh < ownerNormal.
	rOff := ranks()
	if !(rOff[dueAuto.Todo.ID] < rOff[autoHigh.Todo.ID] && rOff[autoHigh.Todo.ID] < rOff[ownerNormal.Todo.ID]) {
		t.Fatalf("switch OFF ranks unexpected: due=%d autoHigh=%d ownerNormal=%d",
			rOff[dueAuto.Todo.ID], rOff[autoHigh.Todo.ID], rOff[ownerNormal.Todo.ID])
	}

	// 4. Enable prioritize_owner_requests via owner PUT /api/v1/assistant.
	if rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full", `{"prioritize_owner_requests":true}`); rec.Code != http.StatusOK {
		t.Fatalf("enable prioritize_owner_requests status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !readPrioritizeOwnerRequestsHTTP(t, svc) {
		t.Fatal("prioritize_owner_requests = false after enable")
	}

	// With switch ON: dueAuto (due constraint) < ownerNormal (boosted) < autoHigh < ownerDemoted / ownerDeferred / ownerLow.
	rOn := ranks()
	if !(rOn[dueAuto.Todo.ID] < rOn[ownerNormal.Todo.ID] &&
		rOn[ownerNormal.Todo.ID] < rOn[autoHigh.Todo.ID] &&
		rOn[autoHigh.Todo.ID] < rOn[ownerDemoted.Todo.ID] &&
		rOn[autoHigh.Todo.ID] < rOn[ownerDeferred.Todo.ID] &&
		rOn[autoHigh.Todo.ID] < rOn[ownerLow.Todo.ID]) {
		t.Fatalf("switch ON ranks unexpected: due=%d ownerNormal=%d autoHigh=%d demoted=%d deferred=%d low=%d",
			rOn[dueAuto.Todo.ID], rOn[ownerNormal.Todo.ID], rOn[autoHigh.Todo.ID],
			rOn[ownerDemoted.Todo.ID], rOn[ownerDeferred.Todo.ID], rOn[ownerLow.Todo.ID])
	}
}
