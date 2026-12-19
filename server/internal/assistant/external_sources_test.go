//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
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

type externalPolicyReadStore struct {
	memStore
	externalSourceStore
	calls [][]assistantwire.ExternalRef
	rows  []assistantwire.ExternalScopedPolicy
}

func (s *externalPolicyReadStore) ExternalSourcePolicies(_ context.Context, refs []assistantwire.ExternalRef, binding assistantwire.ExternalBindingID) ([]assistantwire.ExternalScopedPolicy, *assistantwire.ExternalBinding, error) {
	if binding != "" {
		panic("a policy batch must not select a binding")
	}
	s.calls = append(s.calls, slices.Clone(refs))
	return s.rows, nil, nil
}

func TestExternalSourcePolicyBatchReadsExactScopesOnce(t *testing.T) {
	group := assistantwire.ExternalRef{Provider: "lark", Container: assistantwire.ExternalRefNode{Kind: "chat", ID: "group"}}
	channel := assistantwire.ExternalRef{Provider: "lark"}
	missing := assistantwire.ExternalRef{Provider: "lark", Channel: "other"}
	store := &externalPolicyReadStore{rows: []assistantwire.ExternalScopedPolicy{
		{ExternalRef: channel, Policy: assistantwire.ExternalPolicy{Mode: new(assistantwire.ExternalForwardMode("digest"))}},
		{ExternalRef: group, Policy: assistantwire.ExternalPolicy{ActionRole: new(assistantwire.ExternalActionRole("owner"))}},
	}}
	s := New(Options{Store: func() Store { return store }})
	const path = assistantwire.ExternalPoliciesPath + "/batch"
	const body = `{"external_refs":[
		{"provider":"Feishu","container":{"kind":"CHAT","id":"group"}},
		{"provider":"lark","channel":"other"},
		{"provider":"lark","container":{"kind":"chat","id":"group"}},
		{"provider":"lark"}
	]}`
	var got assistantwire.ExternalPolicyBatchReadResponse
	w := placeDo(s, "", http.MethodPost, path, body)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("batch policy read: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("batch policy response can be cached")
	}
	if want := []assistantwire.ExternalRef{group, missing, channel}; len(store.calls) != 1 || !slices.Equal(store.calls[0], want) {
		t.Fatalf("store batch: %+v, want one call with %v", store.calls, want)
	}
	if want := []assistantwire.ExternalScopedPolicy{store.rows[1], {ExternalRef: missing}, store.rows[0]}; !reflect.DeepEqual(got.Policies, want) {
		t.Fatalf("batch policies: %+v, want %+v", got.Policies, want)
	}
}

func TestExternalSourcePolicyBatchRejectsInvalidAndRestrictedRequests(t *testing.T) {
	store := &externalPolicyReadStore{}
	s := New(Options{Store: func() Store { return store }})
	const path = assistantwire.ExternalPoliciesPath + "/batch"
	const body = `{"external_refs":[{"provider":"lark"}]}`
	for _, role := range []string{"extension", "read", "answer"} {
		if w := placeDo(s, role, http.MethodPost, path, body); w.Code != http.StatusForbidden {
			t.Errorf("%s credential reached policy batch: %d %s", role, w.Code, w.Body)
		}
	}
	for _, body := range []string{
		`null`, `{}`, `{"external_refs":[]}`, `{"external_refs":[null]}`,
		`{"external_refs":[{"provider":"lark"},{"provider":"lark","item":{}}]}`,
		`{"external_refs":[{"provider":"lark","unknown":1}]}`,
		`{"external_refs":[` + strings.Repeat(`{"provider":"lark"},`, 100) + `{"provider":"lark"}]}`,
	} {
		if w := placeDo(s, "", http.MethodPost, path, body); w.Code != http.StatusBadRequest {
			t.Errorf("invalid batch: %d %s", w.Code, w.Body)
		}
	}
	if w := placeDo(s, "", http.MethodPost, path, strings.Repeat(" ", 64<<10)+body); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize batch: %d %s", w.Code, w.Body)
	}
	if len(store.calls) != 0 {
		t.Fatalf("invalid requests read policies: %+v", store.calls)
	}
}

func TestExternalSourceHTTPBindingsAndPolicies(t *testing.T) {
	s, _ := externalSourceHTTPFixture(t)
	const (
		bindings = "/api/v1/assistant/external-source-bindings"
		policies = "/api/v1/assistant/external-source-policies"
		channel  = `{"provider":"lark"}`
		group    = `{"provider":"lark","container":{"kind":"chat","id":"group"}}`
		topic    = `{"provider":"lark","container":{"kind":"chat","id":"group"},"item":{"kind":"thread","id":"topic"}}`
	)
	channelQuery := "?external_ref=" + url.QueryEscape(channel)
	groupQuery := "?external_ref=" + url.QueryEscape(group)
	topicQuery := "?external_ref=" + url.QueryEscape(topic)
	call := func(method, route, body string, status int, out any) {
		t.Helper()
		w := placeDo(s, "", method, route, body)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s, want %d", method, route, w.Code, w.Body, status)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatalf("%s %s: %v: %s", method, route, err, w.Body)
			}
		}
	}

	var effective assistantwire.ExternalEffectivePolicy
	call(http.MethodGet, policies+"/effective"+topicQuery, "", http.StatusOK, &effective)
	if *effective.Policy.Mode != "off" || *effective.Policy.NewItemPolicy != "ask_owner" || effective.Provenance.Mode.Source != "default" {
		t.Fatalf("defaults: %+v", effective)
	}
	call(http.MethodPut, policies+channelQuery, `{"mode":"digest","digest_interval_minutes":15}`, http.StatusOK, nil)
	call(http.MethodPut, policies+groupQuery, `{"action_role":"owner"}`, http.StatusOK, nil)
	call(http.MethodPut, policies+topicQuery, `{"new_item_policy":"auto_todo"}`, http.StatusOK, nil)
	var stored assistantwire.ExternalScopedPolicy
	call(http.MethodGet, policies+channelQuery, "", http.StatusOK, &stored)
	if stored.ExternalRef.Provider != "lark" || *stored.Policy.DigestIntervalMinutes != 15 || stored.Policy.ActionRole != nil {
		t.Fatalf("scope read returns sparse policy: %+v", stored)
	}
	var batch assistantwire.ExternalPolicyBatchReadResponse
	call(http.MethodPost, policies+"/batch", `{"external_refs":[`+topic+`,`+channel+`,{"provider":"github"}]}`, http.StatusOK, &batch)
	if len(batch.Policies) != 3 || batch.Policies[0].ExternalRef.Item.ID != "topic" || batch.Policies[0].Policy.Mode != nil ||
		batch.Policies[0].Policy.NewItemPolicy == nil || *batch.Policies[0].Policy.NewItemPolicy != "auto_todo" ||
		!reflect.DeepEqual(batch.Policies[1], stored) ||
		batch.Policies[2] != (assistantwire.ExternalScopedPolicy{ExternalRef: assistantwire.ExternalRef{Provider: "github"}}) {
		t.Fatalf("batch returned the wrong exact overrides: %+v", batch)
	}

	const createTodo = `{"external_ref":{"provider":"Feishu","container":{"kind":"CHAT","id":"group"}},"target_kind":"todo","target_id":"todo_source"}`
	const createDirection = `{"external_ref":` + topic + `,"target_kind":"direction","target_id":"dir_source","policy":{"digest_interval_minutes":45}}`
	var todo, direction assistantwire.ExternalBinding
	call(http.MethodPost, bindings, createTodo, http.StatusCreated, &todo)
	call(http.MethodPost, bindings, createDirection, http.StatusCreated, &direction)
	if todo.ID == "" || direction.ID == "" || todo.ExternalRef.Provider != "lark" || todo.ExternalRef.Container.Kind != "chat" {
		t.Fatalf("created bindings: %+v, %+v", todo, direction)
	}
	call(http.MethodPost, bindings, createTodo, http.StatusConflict, nil)
	call(http.MethodPost, bindings, strings.Replace(createTodo, "todo_source", "missing", 1), http.StatusNotFound, nil)
	call(http.MethodPost, bindings, strings.Replace(createDirection, "dir_source", "missing", 1), http.StatusNotFound, nil)

	var list assistantwire.ExternalBindingList
	call(http.MethodGet, bindings+groupQuery+"&provider=FEISHU&target_kind=todo&target_id=todo_source", "", http.StatusOK, &list)
	if len(list.Bindings) != 1 || list.Bindings[0].ID != todo.ID {
		t.Fatalf("filtered list: %+v", list)
	}
	var matches assistantwire.ExternalBindingLookup
	call(http.MethodGet, bindings+"/lookup"+topicQuery, "", http.StatusOK, &matches)
	if len(matches.Path) != 3 || len(matches.Matches) != 2 || matches.Matches[0].BindingID != direction.ID ||
		matches.Matches[1].BindingID != todo.ID || matches.Matches[0].Source != "explicit" {
		t.Fatalf("lookup: %+v", matches)
	}
	var summary assistantwire.ExternalSourceSummary
	call(http.MethodGet, bindings+"/summary?provider=feishu&channel=", "", http.StatusOK, &summary)
	if len(summary.Bindings) != 2 {
		t.Fatalf("settings data flow: %+v", summary)
	}

	effective = assistantwire.ExternalEffectivePolicy{}
	call(http.MethodGet, policies+"/effective"+topicQuery+"&binding_id="+string(direction.ID), "", http.StatusOK, &effective)
	if *effective.Policy.DigestIntervalMinutes != 45 || *effective.Policy.Mode != "digest" || *effective.Policy.ActionRole != "owner" ||
		*effective.Policy.NewItemPolicy != "auto_todo" || effective.Provenance.Mode.Source != "channel" ||
		effective.Provenance.ActionRole.Source != "container" || effective.Provenance.NewItemPolicy.Source != "item" ||
		effective.Provenance.DigestIntervalMinutes.BindingID != direction.ID {
		t.Fatalf("binding preview: %+v", effective)
	}
	call(http.MethodGet, policies+"/effective"+groupQuery+"&binding_id="+string(direction.ID), "", http.StatusNotFound, nil)
	call(http.MethodPut, bindings+"/"+string(todo.ID), strings.Replace(createTodo, "group", "another", 1), http.StatusOK, nil)
	call(http.MethodDelete, bindings+"/"+string(direction.ID), "", http.StatusNoContent, nil)
	call(http.MethodDelete, bindings+"/"+string(direction.ID), "", http.StatusNotFound, nil)
	call(http.MethodGet, bindings+"/lookup"+topicQuery, "", http.StatusOK, &matches)
	if len(matches.Matches) != 0 || matches.Matches == nil {
		t.Fatalf("stale bindings: %+v", matches)
	}
	call(http.MethodPut, policies+topicQuery, `{}`, http.StatusOK, nil)
	effective = assistantwire.ExternalEffectivePolicy{}
	call(http.MethodGet, policies+"/effective"+topicQuery, "", http.StatusOK, &effective)
	if *effective.Policy.NewItemPolicy != "ask_owner" || effective.Provenance.NewItemPolicy.Source != "default" {
		t.Fatalf("reset did not restore inheritance: %+v", effective)
	}

	for _, invalid := range []string{`null`, createTodo + `{}`, `{"external_ref":` + group + `,"target_kind":"todo","target_id":"todo_source","bad":1}`,
		`{"external_ref":` + group + `,"target_kind":"todo","target_id":"todo_source","target_id":"missing"}`} {
		call(http.MethodPost, bindings, invalid, http.StatusBadRequest, nil)
	}
	call(http.MethodPut, policies+channelQuery, `{"mode":"digest","digest_interval_minutes":-1}`, http.StatusBadRequest, nil)
	call(http.MethodPut, policies+"?external_ref="+url.QueryEscape(`{"provider":"lark","item":{}}`), `{}`, http.StatusBadRequest, nil)
	call(http.MethodPut, policies+"?external_ref="+url.QueryEscape(`{"provider":"lark","item":null}`), `{}`, http.StatusBadRequest, nil)
	call(http.MethodPut, policies+channelQuery+"&external_ref="+url.QueryEscape(group), `{}`, http.StatusBadRequest, nil)
	call(http.MethodPut, policies+channelQuery, strings.Repeat(" ", 65<<10)+`{}`, http.StatusRequestEntityTooLarge, nil)
	call(http.MethodGet, bindings+"/lookup", "", http.StatusBadRequest, nil)
	call(http.MethodGet, bindings+"/summary?channel=account", "", http.StatusBadRequest, nil)
	for _, route := range []string{bindings, bindings + "/summary", bindings + "/lookup" + topicQuery, policies + channelQuery, policies + "/effective" + topicQuery} {
		if w := placeDo(s, "extension", http.MethodGet, route, ""); w.Code != http.StatusForbidden {
			t.Fatalf("extension credential reached %s: %d %s", route, w.Code, w.Body)
		}
	}
	if w := placeDo(s, "read", http.MethodPut, policies+channelQuery, `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("read-only device changed the channel policy: %d %s", w.Code, w.Body)
	}
}

func TestExternalSourceHTTPLookupReturnsRepositoryRole(t *testing.T) {
	s, store := externalSourceHTTPFixture(t)
	input := []repository.LinkInput{{URL: "https://github.com/example/web/pull/17", Role: repository.LinkRoleReference}}
	set, _, err := store.ImportTodoRepositoryLinkDetails(t.Context(), "todo_source", input, "explicit")
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/v1/assistant/external-source-bindings/lookup?external_ref="
	ref := `{"provider":"github","container":{"kind":"repository","id":"Example/Web.git"},"item":{"kind":"pull_request","id":"17"}}`
	w := placeDo(s, "", http.MethodGet, endpoint+url.QueryEscape(ref), "")
	var out assistantwire.ExternalBindingLookup
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Matches) != 1 {
		t.Fatalf("lookup: %d %s", w.Code, w.Body)
	}
	match := out.Matches[0]
	if match.Source != "repository_link" || match.RepositoryRole != "reference" || match.BindingID != "" || match.TargetID != "todo_source" {
		t.Fatalf("repository projection: %+v", match)
	}
	after, err := store.TodoRepositories(t.Context(), "todo_source")
	if err != nil || after.Revision != set.Revision {
		t.Fatalf("lookup changed repository revision: %+v, %v", after, err)
	}
}

func TestExternalSourceHTTPSummaryIncludeDone(t *testing.T) {
	s, store := externalSourceHTTPFixture(t)
	ctx := t.Context()
	created := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, fixture := range []struct {
		todo db.TodoRow
		link string
	}{
		{db.TodoRow{ID: "open_recent", Title: "Prepare release", CreatedAt: created, UpdatedAt: created.Add(2 * time.Hour)}, "https://github.com/example/web/issues/17"},
		{db.TodoRow{ID: "open_older", Title: "Write notes", CreatedAt: created, UpdatedAt: created.Add(time.Hour)}, "https://github.com/example/web/issues/5"},
		{db.TodoRow{ID: "completed", Title: "Check the draft", CreatedAt: created, UpdatedAt: created.Add(3 * time.Hour), DoneAt: new(created.Add(3 * time.Hour))}, "https://github.com/example/web/issues/3"},
	} {
		if err := store.CreateTodo(ctx, fixture.todo); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.ImportTodoRepositoryLinks(ctx, fixture.todo.ID, []string{fixture.link}, "explicit"); err != nil {
			t.Fatal(err)
		}
	}

	type match struct {
		ID    string `json:"target_id"`
		Title string `json:"target_title"`
		Done  *bool  `json:"target_done"`
	}
	open := []match{{ID: "open_recent", Title: "Prepare release"}, {ID: "open_older", Title: "Write notes"}}
	all := append(append([]match(nil), open...), match{ID: "completed", Title: "Check the draft", Done: new(true)})
	const endpoint = assistantwire.ExternalBindingsPath + "/summary"
	for _, tc := range []struct {
		name, query string
		want        []match
		omitted     *int
	}{
		{"default", "", open, new(1)},
		{"false", "?include_done=false", open, new(1)},
		{"zero", "?include_done=0", open, new(1)},
		{"true", "?include_done=true", all, nil},
		{"one", "?include_done=1", all, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := placeDo(s, "", http.MethodGet, endpoint+tc.query, "")
			var got struct {
				Bindings         []match `json:"bindings"`
				OmittedDoneCount *int    `json:"omitted_done_count"`
				TotalCount       int     `json:"total_count"`
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
				t.Fatalf("summary: %d %s", w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), `"page":`) {
				t.Fatalf("legacy summary contains pagination metadata: %s", w.Body)
			}
			if !reflect.DeepEqual(got.Bindings, tc.want) || !reflect.DeepEqual(got.OmittedDoneCount, tc.omitted) || got.TotalCount != len(tc.want) {
				t.Fatalf("summary: %s, want bindings %+v and total %d", w.Body, tc.want, len(tc.want))
			}
		})
	}

	for _, tc := range []struct {
		name, value, code string
	}{
		{"invalid", "yes", "invalid_include_done"},
		{"empty", "", "invalid_include_done"},
		{"repeated", "true&include_done=false", "invalid_include_done"},
		{"malformed", "%zz", "invalid_external_query"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := placeDo(s, "", http.MethodGet, endpoint+"?include_done="+tc.value, "")
			var got struct {
				Code string `json:"code"`
			}
			if w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Code != tc.code {
				t.Fatalf("invalid include_done: %d %s, want 400 with %q", w.Code, w.Body, tc.code)
			}
		})
	}
}

func TestExternalSourceHTTPSummaryDoneOnly(t *testing.T) {
	s, store := externalSourceHTTPFixture(t)
	ctx := t.Context()
	at := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	seed := func(i int, id, doneBy string) {
		t.Helper()
		row := db.TodoRow{ID: id, Title: id, CreatedAt: at, UpdatedAt: at.Add(time.Duration(i) * time.Minute), DoneBy: doneBy}
		if doneBy != "" {
			row.DoneAt = &row.UpdatedAt
		}
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
		link := fmt.Sprintf("https://github.com/example/web/issues/%d", i)
		if _, _, err := store.ImportTodoRepositoryLinks(ctx, id, []string{link}, "explicit"); err != nil {
			t.Fatal(err)
		}
	}
	seed(1, "completed", "user")
	seed(2, "cancelled", db.DoneByCancelled)
	for i := 3; i <= 18; i++ {
		seed(i, fmt.Sprintf("open_%02d", i), "")
	}

	const endpoint = assistantwire.ExternalBindingsPath + "/summary"
	type match struct {
		ID     string `json:"target_id"`
		Done   *bool  `json:"target_done"`
		Status string `json:"target_status"`
	}
	read := func(query string) ([]match, int, int) {
		t.Helper()
		w := placeDo(s, "", http.MethodGet, endpoint+query, "")
		var summary struct {
			Bindings          []match `json:"bindings"`
			Total             int     `json:"total_count"`
			Omitted           int     `json:"omitted_done_count"`
			DoneOnlySupported bool    `json:"done_only_supported"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &summary) != nil ||
			!summary.DoneOnlySupported || summary.Bindings == nil {
			t.Fatalf("summary %s: %d %s", query, w.Code, w.Body)
		}
		return summary.Bindings, summary.Total, summary.Omitted
	}
	open, total, omitted := read("?done_only=0")
	if len(open) != 16 || total != len(open) || omitted != 2 || open[0].Status != "open" || open[0].Done != nil {
		t.Fatalf("open summary: %+v, total %d, omitted %d", open, total, omitted)
	}
	want := []match{{ID: "cancelled", Done: new(true), Status: "cancelled"}, {ID: "completed", Done: new(true), Status: "completed"}}
	for _, query := range []string{"?done_only=true", "?provider=github&channel=&done_only=1&include_done=false"} {
		got, total, omitted := read(query)
		if !reflect.DeepEqual(got, want) || total != len(want) || omitted != 0 {
			t.Fatalf("closed summary %s: %+v, total %d, omitted %d", query, got, total, omitted)
		}
	}
	if got, total, omitted := read("?provider=lark&done_only=true"); len(got) != 0 || total != 0 || omitted != 0 {
		t.Fatalf("empty provider: %+v, total %d, omitted %d", got, total, omitted)
	}
	for _, value := range []string{"", "yes", "1&done_only=0"} {
		w := placeDo(s, "", http.MethodGet, endpoint+"?done_only="+value, "")
		var got struct {
			Code string `json:"code"`
		}
		if w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Code != "invalid_done_only" {
			t.Fatalf("invalid done_only %q: %d %s", value, w.Code, w.Body)
		}
	}
}

func TestExternalSourceHTTPSummaryPagination(t *testing.T) {
	s, store := externalSourceHTTPFixture(t)
	ctx := t.Context()
	at := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"closed", "older", "newer"} {
		row := db.TodoRow{ID: id, Title: id, CreatedAt: at, UpdatedAt: at.Add(time.Duration(i) * time.Minute)}
		if i == 0 {
			row.DoneAt, row.DoneBy = &row.UpdatedAt, db.DoneByCancelled
		}
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
		link := fmt.Sprintf("https://github.com/example/web/issues/%d", i+1)
		if _, _, err := store.ImportTodoRepositoryLinks(ctx, id, []string{link}, "explicit"); err != nil {
			t.Fatal(err)
		}
	}
	for _, provider := range []assistantwire.ExternalProvider{"github", "lark"} {
		if _, err := store.CreateExternalBinding(ctx, assistantwire.ExternalBindingInput{
			ExternalRef: assistantwire.ExternalRef{Provider: provider}, TargetKind: assistantwire.ExternalTargetDirection, TargetID: "dir_source",
		}); err != nil {
			t.Fatal(err)
		}
	}
	const endpoint = assistantwire.ExternalBindingsPath + "/summary"
	for _, tc := range []struct {
		query          string
		ids            []assistantwire.ExternalTargetID
		total, omitted int
		limit, offset  int
		hasMore        bool
	}{
		{"provider=github&limit=2", []assistantwire.ExternalTargetID{"dir_source", "newer"}, 3, 1, 2, 0, true},
		{"provider=github&limit=2&offset=2", []assistantwire.ExternalTargetID{"older"}, 3, 1, 2, 2, false},
		{"provider=github&limit=2&offset=3", nil, 3, 1, 2, 3, false},
		{"provider=github&limit=2&offset=1000000", nil, 3, 1, 2, 1_000_000, false},
		{"provider=github&include_done=1&limit=100&offset=2", []assistantwire.ExternalTargetID{"older", "closed"}, 4, 0, 100, 2, false},
		{"provider=github&done_only=true&limit=1", []assistantwire.ExternalTargetID{"closed"}, 1, 0, 1, 0, false},
		{"provider=github&done_only=true&limit=1&offset=1", nil, 1, 0, 1, 1, false},
		{"provider=github&channel=&offset=1", []assistantwire.ExternalTargetID{"newer", "older"}, 3, 1, 50, 1, false},
		{"provider=github&channel=https://git.example.com&limit=2", nil, 0, 0, 2, 0, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			w := placeDo(s, "", http.MethodGet, endpoint+"?"+tc.query, "")
			var out assistantwire.ExternalSourceSummary
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Page == nil || out.Bindings == nil {
				t.Fatalf("page: %d %s", w.Code, w.Body)
			}
			if out.Page.Limit != tc.limit || out.Page.Offset != tc.offset || out.Page.Total != tc.total || out.Page.HasMore != tc.hasMore ||
				out.OmittedDoneCount != tc.omitted || out.TotalCount != len(tc.ids) || !out.DoneOnlySupported {
				t.Fatalf("unexpected page metadata: %s", w.Body)
			}
			var ids []assistantwire.ExternalTargetID
			for _, match := range out.Bindings {
				ids = append(ids, match.TargetID)
			}
			if !slices.Equal(ids, tc.ids) {
				t.Fatalf("page IDs %v, want %v", ids, tc.ids)
			}
		})
	}
	for _, query := range []string{
		"limit=0", "limit=101", "limit=-1", "limit=", "limit=1&limit=2", "limit=1.0", "limit=%2B2", "limit=4294967296",
		"offset=-1", "offset=1000001", "offset=", "offset=1&offset=2", "offset=%202", "offset=18446744073709551616",
	} {
		t.Run(query, func(t *testing.T) {
			w := placeDo(s, "", http.MethodGet, endpoint+"?"+query, "")
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"invalid_summary_pagination"`) {
				t.Fatalf("bad pagination: %d %s", w.Code, w.Body)
			}
		})
	}
}
