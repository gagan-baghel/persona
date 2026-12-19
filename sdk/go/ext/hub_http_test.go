package ext

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

func boolPtr(v bool) *bool       { return &v }
func stringPtr(v string) *string { return &v }

func TestNewHubHTTPClientAndConstructors(t *testing.T) {
	if _, err := NewHubHTTPClient("", "pext_fixture"); err == nil {
		t.Fatal("expected error for empty baseURL")
	}
	if _, err := NewHubHTTPClient("ftp://hub.example.com", "pext_fixture"); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
	if _, err := NewHubHTTPClient("http://", "pext_fixture"); err == nil {
		t.Fatal("expected error for empty host")
	}
	if _, err := NewHubHTTPClient("http://127.0.0.1:8080?x=1", "pext_fixture"); err == nil {
		t.Fatal("expected error for baseURL with query")
	}
	if _, err := NewHubHTTPClient("http://127.0.0.1:8080#frag", "pext_fixture"); err == nil {
		t.Fatal("expected error for baseURL with fragment")
	}
	if _, err := NewHubHTTPClient("http://127.0.0.1:8080", "   "); err == nil {
		t.Fatal("expected error for empty token")
	}

	custom := &http.Client{Timeout: 5 * time.Second}
	c, err := NewHubHTTPClient("https://hub.example.com/base///", " pext_fixture ", WithHTTPClient(custom), WithHTTPClient(nil))
	if err != nil {
		t.Fatalf("NewHubHTTPClient: %v", err)
	}
	if c.baseURL != "https://hub.example.com/base" {
		t.Fatalf("baseURL = %q, want trimmed URL", c.baseURL)
	}
	if c.token != "pext_fixture" {
		t.Fatalf("token = %q, want trimmed token", c.token)
	}
	if c.client != custom {
		t.Fatal("WithHTTPClient did not install custom client (or nil overwrote it)")
	}

	for _, name := range []string{"PERSONA_HUB_URL", "PERSONA_HUB_TOKEN", "JARVIS_HUB_URL", "JARVIS_HUB_TOKEN"} {
		t.Setenv(name, "")
	}
	if _, err := NewHubHTTPClientFromEnv(); err == nil {
		t.Fatal("expected error when env vars are empty")
	}

	t.Setenv("PERSONA_HUB_URL", "http://127.0.0.1:9000/")
	t.Setenv("PERSONA_HUB_TOKEN", "pext_env")
	fromEnv, err := NewHubHTTPClientFromEnv()
	if err != nil {
		t.Fatalf("NewHubHTTPClientFromEnv: %v", err)
	}
	if fromEnv.baseURL != "http://127.0.0.1:9000" || fromEnv.token != "pext_env" {
		t.Fatalf("fromEnv = (%q, %q)", fromEnv.baseURL, fromEnv.token)
	}

	var hub *Hub
	fromHub, err := hub.HTTPClient()
	if err != nil || fromHub.baseURL != "http://127.0.0.1:9000" || fromHub.token != "pext_env" {
		t.Fatalf("hub.HTTPClient = (%+v, %v)", fromHub, err)
	}

	// Init prefers initialize params over env and falls back to env when omitted.
	initWithCreds := &Init{InitializeParams: wire.InitializeParams{
		Hub: wire.HubInfo{URL: "http://hub.persona.internal/", Token: "pext_init"},
	}}
	fromInit, err := initWithCreds.HubHTTPClient()
	if err != nil || fromInit.baseURL != "http://hub.persona.internal" || fromInit.token != "pext_init" {
		t.Fatalf("init.HubHTTPClient = (%+v, %v)", fromInit, err)
	}

	initFallback := &Init{}
	fromFallback, err := initFallback.HubHTTPClient()
	if err != nil || fromFallback.baseURL != "http://127.0.0.1:9000" || fromFallback.token != "pext_env" {
		t.Fatalf("init fallback HubHTTPClient = (%+v, %v)", fromFallback, err)
	}

	// Nil receiver returns an error rather than panicking.
	var nilClient *HubHTTPClient
	if _, err := nilClient.ListLeaders(context.Background()); err == nil {
		t.Fatal("expected error on nil HubHTTPClient")
	}
}

func TestHubHTTPDecisionsRoutes(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	deadline := now.Add(24 * time.Hour)
	withdrawn := now.Add(time.Hour)
	answered := now.Add(30 * time.Minute)

	const token = "pext_decisions_fixture"
	var gotAuth, gotMethod, gotPath, gotContentType string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Persona-Client-Protocol") != "2" || r.Header.Get("X-Persona-Min-Hub-Protocol") != "1" {
			t.Error("missing SDK protocol declaration")
		}
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		gotPath = r.URL.EscapedPath()
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = nil
		if len(body) > 0 {
			_ = json.Unmarshal(body, &gotBody)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.EscapedPath() {
		case "POST /api/v1/decisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"inserted": true,
				"decision": map[string]any{
					"id":              "odc_1",
					"todo_id":         "todo_parent",
					"ask_todo_id":     "todo_od_1",
					"state":           "pending",
					"source":          map[string]any{"kind": "extension", "name": "scheduler"},
					"title":           "Ship release 2.1?",
					"background":      "All CI checks passed.",
					"why_owner":       "Public release requires owner sign-off.",
					"options":         []map[string]any{{"id": "ship", "label": "Ship now", "leads_to": "Tag and publish"}},
					"recommend":       "ship",
					"cost_of_waiting": "Delays release by one day",
					"reversible":      true,
					"default":         "taken",
					"deadline":        deadline.Format(time.RFC3339),
					"created_at":      now.Format(time.RFC3339),
				},
			})
		case "GET /api/v1/decisions/odc_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"decision": map[string]any{
					"id":              "odc_1",
					"ask_todo_id":     "todo_od_1",
					"state":           "answered",
					"source":          map[string]any{"kind": "extension", "name": "scheduler"},
					"title":           "Ship release 2.1?",
					"background":      "All CI checks passed.",
					"why_owner":       "Public release requires owner sign-off.",
					"options":         []map[string]any{{"id": "ship", "label": "Ship now", "leads_to": "Tag and publish"}},
					"recommend":       "Ship now",
					"cost_of_waiting": "Delays release by one day",
					"reversible":      true,
					"default":         "never",
					"created_at":      now.Format(time.RFC3339),
					"answer": map[string]any{
						"option":      "Ship now",
						"option_id":   "ship",
						"answered_by": "owner",
						"answered_at": answered.Format(time.RFC3339),
					},
				},
			})
		case "POST /api/v1/decisions/odc_1/withdraw":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"decision": map[string]any{
					"id":           "odc_1",
					"ask_todo_id":  "todo_od_1",
					"state":        "withdrawn",
					"source":       map[string]any{"kind": "extension", "name": "scheduler"},
					"title":        "Ship release 2.1?",
					"created_at":   now.Format(time.RFC3339),
					"withdrawn_at": withdrawn.Format(time.RFC3339),
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, token, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	raised, err := c.RaiseDecision(ctx, RaiseDecisionRequest{
		TodoID:        "todo_parent",
		Ref:           "release-2.1",
		Title:         "Ship release 2.1?",
		Background:    "All CI checks passed.",
		WhyOwner:      "Public release requires owner sign-off.",
		Options:       []OutsideDecisionOption{{ID: "ship", Label: "Ship now", LeadsTo: "Tag and publish"}},
		Recommend:     "ship",
		CostOfWaiting: "Delays release by one day",
		Reversible:    boolPtr(true),
		AllowDefault:  boolPtr(false),
	})
	if err != nil {
		t.Fatalf("RaiseDecision: %v", err)
	}
	if gotAuth != "Bearer "+token || gotMethod != "POST" || gotPath != "/api/v1/decisions" || gotContentType != "application/json" {
		t.Fatalf("RaiseDecision request = (%q %q auth=%q ct=%q)", gotMethod, gotPath, gotAuth, gotContentType)
	}
	if gotBody["todo_id"] != "todo_parent" || gotBody["ref"] != "release-2.1" || gotBody["reversible"] != true || gotBody["allow_default"] != false {
		t.Fatalf("RaiseDecision body = %#v", gotBody)
	}
	if !raised.Inserted || raised.Decision.ID != "odc_1" || raised.Decision.State != OutsideDecisionPending || !raised.Decision.State.Valid() {
		t.Fatalf("RaiseDecision result = %+v", raised)
	}
	if raised.Decision.Source.Kind != OutsideDecisionSourceExtension || !raised.Decision.Source.Kind.Valid() {
		t.Fatalf("RaiseDecision source = %+v", raised.Decision.Source)
	}
	if raised.Decision.Deadline == nil || !raised.Decision.Deadline.Equal(deadline) {
		t.Fatalf("RaiseDecision deadline = %v, want %v", raised.Decision.Deadline, deadline)
	}

	polled, err := c.GetDecision(ctx, "odc_1")
	if err != nil {
		t.Fatalf("GetDecision: %v", err)
	}
	if gotAuth != "Bearer "+token || gotMethod != "GET" || gotPath != "/api/v1/decisions/odc_1" {
		t.Fatalf("GetDecision request = (%q %q auth=%q)", gotMethod, gotPath, gotAuth)
	}
	if polled.State != OutsideDecisionAnswered || polled.Answer == nil || polled.Answer.OptionID != "ship" || polled.Answer.AnsweredBy != OutsideAnswerOwner || !polled.Answer.AnsweredAt.Equal(answered) {
		t.Fatalf("GetDecision result = %+v", polled)
	}

	wd, err := c.WithdrawDecision(ctx, "odc_1")
	if err != nil {
		t.Fatalf("WithdrawDecision: %v", err)
	}
	if gotAuth != "Bearer "+token || gotMethod != "POST" || gotPath != "/api/v1/decisions/odc_1/withdraw" || gotBody != nil {
		t.Fatalf("WithdrawDecision request = (%q %q auth=%q body=%v)", gotMethod, gotPath, gotAuth, gotBody)
	}
	if wd.State != OutsideDecisionWithdrawn || wd.WithdrawnAt == nil || !wd.WithdrawnAt.Equal(withdrawn) {
		t.Fatalf("WithdrawDecision result = %+v", wd)
	}
}

func TestHubHTTPNotifyRoute(t *testing.T) {
	const token = "pext_notify_fixture"
	var gotBody map[string]any
	var gotAuth, gotMethod, gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		gotPath = r.URL.EscapedPath()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		if gotBody["push_level"] == PushLevelP1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"sent": false, "held": true, "reason": "briefing"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sent": true})
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, token, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}

	res, err := c.SendNotify(context.Background(), NotifyRequest{
		Title:     "Build failed",
		Body:      "Integration tests failed on main",
		MachineID: "m1",
		SessionID: "s1",
		Level:     NotifyLevelTimeSensitive,
		ID:        "build-42",
		Silent:    false,
		PushLevel: PushLevelP0,
		UI:        "builds",
		State:     "run=42",
		Actions: []wire.NotifyAction{
			{ID: "retry", Title: "Retry", Role: "normal"},
			{ID: "reply", Title: "Note", Foreground: true, Input: &wire.NotifyActionInput{Placeholder: "Reason"}},
		},
	})
	if err != nil {
		t.Fatalf("SendNotify: %v", err)
	}
	if gotAuth != "Bearer "+token || gotMethod != "POST" || gotPath != "/api/v1/notify" {
		t.Fatalf("SendNotify request = (%q %q auth=%q)", gotMethod, gotPath, gotAuth)
	}
	if !res.Sent || res.Held || res.Reason != "" {
		t.Fatalf("SendNotify result = %+v", res)
	}
	if gotBody["level"] != NotifyLevelTimeSensitive || gotBody["push_level"] != PushLevelP0 || gotBody["ui"] != "builds" || gotBody["state"] != "run=42" {
		t.Fatalf("SendNotify body = %#v", gotBody)
	}
	actions, _ := gotBody["actions"].([]any)
	if len(actions) != 2 {
		t.Fatalf("SendNotify actions = %#v, want 2", gotBody["actions"])
	}

	held, err := c.SendNotify(context.Background(), NotifyRequest{
		Title:     "Digest ready",
		Body:      "Daily summary",
		PushLevel: PushLevelP1,
	})
	if err != nil {
		t.Fatalf("SendNotify held: %v", err)
	}
	if held.Sent || !held.Held || held.Reason != "briefing" {
		t.Fatalf("SendNotify held result = %+v", held)
	}
}

func TestHubHTTPNotifyOccurrence(t *testing.T) {
	request := NotifyRequest{Title: "Meeting", ID: "current", OccurrenceKey: "time:2026-W53", Destination: &wire.NotifyDestination{Review: "2026-W53"}}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, incoming *http.Request) {
		var received NotifyRequest
		if err := json.NewDecoder(incoming.Body).Decode(&received); err != nil || received.ID != request.ID ||
			received.OccurrenceKey != request.OccurrenceKey || received.Destination == nil || *received.Destination != *request.Destination {
			t.Errorf("notification: %+v, %v", received, err)
		}
		_ = json.NewEncoder(response).Encode(wire.NotifyResult{Duplicate: true, Reason: "already_accepted"})
	}))
	defer server.Close()
	client, err := NewHubHTTPClient(server.URL, "pext_notify_fixture", WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.SendNotify(t.Context(), request)
	if err != nil || !result.Duplicate || result.Sent || result.Reason != "already_accepted" {
		t.Fatalf("duplicate: %+v, %v", result, err)
	}
}

func TestHubHTTPNotifyCategory(t *testing.T) {
	const token = "pext_notify_category_fixture"
	var bodies []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sent": true})
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, token, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendNotify(context.Background(), NotifyRequest{Title: "Reminder", Category: "reminders"}); err != nil {
		t.Fatalf("SendNotify with category: %v", err)
	}
	if _, err := c.SendNotify(context.Background(), NotifyRequest{Title: "Plain alert"}); err != nil {
		t.Fatalf("SendNotify without category: %v", err)
	}
	if got := bodies[0]["category"]; got != "reminders" {
		t.Fatalf("the category must marshal as \"category\", got body %#v", bodies[0])
	}
	if _, ok := bodies[1]["category"]; ok {
		t.Fatalf("an empty category must be omitted, got body %#v", bodies[1])
	}
}

func TestHubHTTPTodosRoutes(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const token = "pext_todos_fixture"
	var lastMethod, lastPath, lastQuery, lastAuth string
	var lastRawBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.EscapedPath()
		lastQuery = r.URL.RawQuery
		lastAuth = r.Header.Get("Authorization")
		lastRawBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v1/todos":
			if r.URL.Query().Has("limit") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"todos":       []map[string]any{{"id": "todo_1", "title": "First", "notes": "", "created_at": now, "updated_at": now}},
					"counts":      map[string]any{"open": 2, "needs_you": 1, "in_progress": 1, "sections": map[string]any{"working": 1}},
					"next_cursor": "cur_2",
					"has_more":    true,
					"oversized":   false,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"todos": []map[string]any{{
					"id":          "todo_1",
					"title":       "First",
					"notes":       "Details",
					"created_at":  now,
					"updated_at":  now,
					"project":     "core",
					"responsible": map[string]any{"kind": "session", "name": "ci-runner", "machine_id": "m1", "session_id": "s1"},
					"external_run": map[string]any{
						"source": "ci", "run_id": "run-1", "status": "running", "summary": "Testing", "url": "https://ci.example.com/1", "updated_at": now,
					},
				}},
				"counts":             map[string]any{"open": 1, "needs_you": 0, "in_progress": 1, "sections": map[string]any{"working": 1}},
				"partial":            true,
				"closed_next_cursor": "closed_2",
				"closed_has_more":    true,
			})
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v1/todos/todo_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"todo":         map[string]any{"id": "todo_1", "title": "First", "notes": "Details", "created_at": now, "updated_at": now},
				"rounds":       []map[string]any{{"id": "r1"}},
				"rounds_total": 3,
				"recap":        map[string]any{"summary": "One change"},
				"results":      []map[string]any{{"kind": "pr"}},
			})
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"todo": map[string]any{"id": "todo_new", "title": "Created", "notes": "Body", "project": "core", "priority": "high", "created_at": now, "updated_at": now},
			})
		case r.Method == http.MethodPatch && r.URL.EscapedPath() == "/api/v1/todos/todo_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"todo": map[string]any{"id": "todo_1", "title": "Renamed", "notes": "Updated", "created_at": now, "updated_at": now},
			})
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v1/todos/todo_1/decisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"inserted": true,
				"decision": map[string]any{
					"id":             "dec_1",
					"todo_id":        "todo_1",
					"question":       "CI suite passed?",
					"choice":         "Passed 42/42",
					"reason":         "All green",
					"source":         "outcome",
					"source_machine": "extension:ci",
					"source_message": "ext:ci:run-42",
					"created_at":     now,
				},
			})
		case r.Method == http.MethodPut && r.URL.EscapedPath() == "/api/v1/todos/todo_1/external-run":
			// Mirror server's strict DisallowUnknownFields decode (todo_external_run.go:411).
			var strict struct {
				Source    string    `json:"source"`
				RunID     string    `json:"run_id"`
				Status    string    `json:"status"`
				Summary   string    `json:"summary,omitempty"`
				URL       string    `json:"url,omitempty"`
				UpdatedAt time.Time `json:"updated_at"`
			}
			dec := json.NewDecoder(strings.NewReader(string(lastRawBody)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&strict); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"changed": true,
				"todo": map[string]any{
					"id": "todo_1", "title": "First", "notes": "", "created_at": now, "updated_at": now,
					"external_run": strict,
				},
			})
		case r.Method == http.MethodDelete && r.URL.EscapedPath() == "/api/v1/todos/todo_1/external-run":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"changed": true,
				"todo":    map[string]any{"id": "todo_1", "title": "First", "notes": "", "created_at": now, "updated_at": now},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, token, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 1. ListTodos unpaged
	list, err := c.ListTodos(ctx, ListTodosOptions{ClosedLimit: 25})
	if err != nil {
		t.Fatalf("ListTodos unpaged: %v", err)
	}
	if lastAuth != "Bearer "+token || lastMethod != "GET" || lastPath != "/api/v1/todos" || lastQuery != "closed_limit=25" {
		t.Fatalf("ListTodos request = (%q %q?%s auth=%q)", lastMethod, lastPath, lastQuery, lastAuth)
	}
	if !list.Partial || !list.ClosedHasMore || list.ClosedNextCursor != "closed_2" || len(list.Todos) != 1 {
		t.Fatalf("ListTodos result = %+v", list)
	}
	if list.Todos[0].ExternalRun == nil || list.Todos[0].ExternalRun.Status != wire.TodoEventExternalRunStatusRunning || !list.Todos[0].ExternalRun.Status.Valid() {
		t.Fatalf("ListTodos external_run = %+v", list.Todos[0].ExternalRun)
	}
	if list.Todos[0].Responsible == nil || list.Todos[0].Responsible.Name != "ci-runner" {
		t.Fatalf("ListTodos responsible = %+v", list.Todos[0].Responsible)
	}

	// 2. ListTodos paged
	paged, err := c.ListTodos(ctx, ListTodosOptions{Limit: 10, Cursor: "cur_1"})
	if err != nil {
		t.Fatalf("ListTodos paged: %v", err)
	}
	if lastQuery != "cursor=cur_1&limit=10" || !paged.HasMore || paged.NextCursor != "cur_2" {
		t.Fatalf("ListTodos paged = (query=%q res=%+v)", lastQuery, paged)
	}

	// Negative limits refused client-side.
	if _, err := c.ListTodos(ctx, ListTodosOptions{Limit: -1}); err == nil {
		t.Fatal("expected error for negative limit")
	}
	if _, err := c.ListTodos(ctx, ListTodosOptions{ClosedLimit: -1}); err == nil {
		t.Fatal("expected error for negative closed_limit")
	}

	// 3. GetTodo
	detail, err := c.GetTodo(ctx, "todo_1")
	if err != nil {
		t.Fatalf("GetTodo: %v", err)
	}
	if lastMethod != "GET" || lastPath != "/api/v1/todos/todo_1" || detail.Todo.ID != "todo_1" || detail.RoundsTotal == nil || *detail.RoundsTotal != 3 || len(detail.Rounds) == 0 || len(detail.Recap) == 0 || len(detail.Results) == 0 {
		t.Fatalf("GetTodo = (%q %q %+v)", lastMethod, lastPath, detail)
	}

	// 4. CreateTodo
	created, err := c.CreateTodo(ctx, CreateTodoRequest{
		Title:    "Created",
		Notes:    "Body",
		Project:  stringPtr("core"),
		DueDate:  "2026-12-10",
		Priority: "high",
		Audience: "autonomous",
		Responsible: &wire.TodoEventResponsible{
			Kind: "person", Name: "Release Lead",
		},
	})
	if err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}
	if lastMethod != "POST" || lastPath != "/api/v1/todos" || created.ID != "todo_new" {
		t.Fatalf("CreateTodo = (%q %q %+v)", lastMethod, lastPath, created)
	}
	var createPayload map[string]any
	_ = json.Unmarshal(lastRawBody, &createPayload)
	if createPayload["title"] != "Created" || createPayload["due_date"] != "2026-12-10" || createPayload["priority"] != "high" {
		t.Fatalf("CreateTodo payload = %#v", createPayload)
	}

	// 5. UpdateTodo with ClearResponsible -> "responsible": null and empty after -> []
	emptyAfter := []string{}
	updated, err := c.UpdateTodo(ctx, "todo_1", UpdateTodoRequest{
		Title:            stringPtr("Renamed"),
		Done:             boolPtr(false),
		PartOf:           stringPtr(""),
		After:            &emptyAfter,
		ClearResponsible: true,
	})
	if err != nil {
		t.Fatalf("UpdateTodo: %v", err)
	}
	if lastMethod != "PATCH" || lastPath != "/api/v1/todos/todo_1" || updated.Title != "Renamed" {
		t.Fatalf("UpdateTodo = (%q %q %+v)", lastMethod, lastPath, updated)
	}
	var patchPayload map[string]json.RawMessage
	if err := json.Unmarshal(lastRawBody, &patchPayload); err != nil {
		t.Fatalf("unmarshal patch payload: %v", err)
	}
	if string(patchPayload["responsible"]) != "null" {
		t.Fatalf("ClearResponsible payload = %s, want null", patchPayload["responsible"])
	}
	if string(patchPayload["after"]) != "[]" {
		t.Fatalf("empty After payload = %s, want []", patchPayload["after"])
	}
	if _, hasNotes := patchPayload["notes"]; hasNotes {
		t.Fatalf("omitted notes field should not be serialized: %s", lastRawBody)
	}
	if _, err := c.UpdateTodo(ctx, "todo_1", UpdateTodoRequest{
		Responsible:      &wire.TodoEventResponsible{Kind: "person", Name: "Alice"},
		ClearResponsible: true,
	}); err == nil {
		t.Fatal("expected error when both Responsible and ClearResponsible are set")
	}

	// 6. RecordTodoOutcome
	outcome, err := c.RecordTodoOutcome(ctx, "todo_1", TodoOutcomeRequest{
		Question: "CI suite passed?",
		Choice:   "Passed 42/42",
		Reason:   "All green",
		Ref:      "run-42",
	})
	if err != nil {
		t.Fatalf("RecordTodoOutcome: %v", err)
	}
	if lastMethod != "POST" || lastPath != "/api/v1/todos/todo_1/decisions" {
		t.Fatalf("RecordTodoOutcome route = %q %q", lastMethod, lastPath)
	}
	var outcomeBody map[string]any
	_ = json.Unmarshal(lastRawBody, &outcomeBody)
	if outcomeBody["source"] != "outcome" || outcomeBody["ref"] != "run-42" || outcomeBody["question"] != "CI suite passed?" {
		t.Fatalf("RecordTodoOutcome payload = %#v", outcomeBody)
	}
	if !outcome.Inserted || outcome.Decision.ID != "dec_1" || outcome.Decision.Source != "outcome" {
		t.Fatalf("RecordTodoOutcome result = %+v", outcome)
	}

	// 7. PutTodoExternalRun (validated with DisallowUnknownFields)
	extRun := wire.TodoEventExternalRun{
		Source:    "ci",
		RunID:     "run-42",
		Status:    wire.TodoEventExternalRunStatusDone,
		Summary:   "Build green",
		URL:       "https://ci.example.com/runs/42",
		UpdatedAt: now,
	}
	putRes, err := c.PutTodoExternalRun(ctx, "todo_1", extRun)
	if err != nil {
		t.Fatalf("PutTodoExternalRun: %v", err)
	}
	if lastMethod != "PUT" || lastPath != "/api/v1/todos/todo_1/external-run" || !putRes.Changed || putRes.Todo.ExternalRun == nil || *putRes.Todo.ExternalRun != extRun {
		t.Fatalf("PutTodoExternalRun = (%q %q %+v)", lastMethod, lastPath, putRes)
	}

	// 8. DeleteTodoExternalRun
	delRes, err := c.DeleteTodoExternalRun(ctx, "todo_1")
	if err != nil {
		t.Fatalf("DeleteTodoExternalRun: %v", err)
	}
	if lastMethod != "DELETE" || lastPath != "/api/v1/todos/todo_1/external-run" || len(lastRawBody) != 0 || !delRes.Changed || delRes.Todo.ExternalRun != nil {
		t.Fatalf("DeleteTodoExternalRun = (%q %q body=%q %+v)", lastMethod, lastPath, lastRawBody, delRes)
	}
}

func TestHubHTTPLeadersAndDirectionsRoutes(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	const token = "pext_leaders_fixture"
	var lastMethod, lastPath, lastAuth string
	var lastBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.EscapedPath()
		lastAuth = r.Header.Get("Authorization")
		lastBody = nil
		if body, _ := io.ReadAll(r.Body); len(body) > 0 {
			_ = json.Unmarshal(body, &lastBody)
		}
		w.Header().Set("Content-Type", "application/json")

		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /api/v1/assistant/leaders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"leaders": []map[string]any{{
					"id":         "dir_1",
					"title":      "Release 2.1",
					"name":       "Release 2.1",
					"project":    "core",
					"external":   true,
					"machine_id": "m1",
					"session_id": "s1",
					"by":         "user",
					"at":         now,
					"notes":      "Focus on stability",
					"notes_at":   now,
					"progress": map[string]any{
						"reached":   "RC1 tagged",
						"doing":     "Running smoke tests",
						"needs_you": "Approve release notes",
						"links":     []string{"https://example.com/pr/1"},
						"at":        now,
					},
				}},
			})
		case "POST /api/v1/assistant/directions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"leader": map[string]any{
					"id": "dir_new", "title": "SDK", "name": "SDK", "project": "core",
					"external": true, "machine_id": "m1", "session_id": "s2", "by": "user", "at": now,
				},
			})
		case "POST /api/v1/assistant/directions/dir_new/progress":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"leader": map[string]any{
					"id": "dir_new", "title": "SDK", "name": "SDK", "project": "core",
					"external": true, "by": "user", "at": now,
					"progress": map[string]any{
						"reached": "Client built", "doing": "Writing tests", "links": []string{"https://example.com/ci/9"}, "at": now,
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, token, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	leaders, err := c.ListLeaders(ctx)
	if err != nil {
		t.Fatalf("ListLeaders: %v", err)
	}
	if lastAuth != "Bearer "+token || lastMethod != "GET" || lastPath != "/api/v1/assistant/leaders" {
		t.Fatalf("ListLeaders request = (%q %q auth=%q)", lastMethod, lastPath, lastAuth)
	}
	if len(leaders) != 1 || leaders[0].ID != "dir_1" || !leaders[0].External || leaders[0].Progress == nil || leaders[0].Progress.Reached != "RC1 tagged" {
		t.Fatalf("ListLeaders = %+v", leaders)
	}

	created, err := c.CreateDirection(ctx, CreateDirectionRequest{
		Name: "SDK", Project: "core", MachineID: "m1", SessionID: "s2",
	})
	if err != nil {
		t.Fatalf("CreateDirection: %v", err)
	}
	if lastMethod != "POST" || lastPath != "/api/v1/assistant/directions" || created.ID != "dir_new" || lastBody["project"] != "core" {
		t.Fatalf("CreateDirection = (%q %q body=%v res=%+v)", lastMethod, lastPath, lastBody, created)
	}

	reported, err := c.ReportDirectionProgress(ctx, "dir_new", DirectionProgressRequest{
		Reached: "Client built",
		Doing:   "Writing tests",
		Links:   []string{"https://example.com/ci/9"},
	})
	if err != nil {
		t.Fatalf("ReportDirectionProgress: %v", err)
	}
	if lastMethod != "POST" || lastPath != "/api/v1/assistant/directions/dir_new/progress" || reported.Progress == nil || reported.Progress.Doing != "Writing tests" {
		t.Fatalf("ReportDirectionProgress = (%q %q res=%+v)", lastMethod, lastPath, reported)
	}
}

func TestHubHTTPErrorPassthroughNoRetryAndContextCancel(t *testing.T) {
	var hits atomic.Int32
	cases := []struct {
		name       string
		status     int
		header     http.Header
		body       string
		wantCode   string
		wantMsg    string
		wantRetryH string
	}{
		{
			name:     "403_permission_denied",
			status:   http.StatusForbidden,
			body:     `{"code":"permission_denied","error":"missing scope","scope":"todos.write"}`,
			wantCode: "permission_denied",
			wantMsg:  "missing scope",
		},
		{
			name:     "409_external_run_stale",
			status:   http.StatusConflict,
			body:     `{"code":"external_run_stale","error":"a newer external-run update is already stored"}`,
			wantCode: "external_run_stale",
			wantMsg:  "a newer external-run update is already stored",
		},
		{
			name:       "503_todo_not_told_yet",
			status:     http.StatusServiceUnavailable,
			header:     http.Header{"Retry-After": []string{"5"}},
			body:       `{"code":"todo_not_told_yet","error":"try again shortly"}`,
			wantCode:   "todo_not_told_yet",
			wantMsg:    "try again shortly",
			wantRetryH: "5",
		},
		{
			name:     "502_plain_text",
			status:   http.StatusBadGateway,
			body:     "upstream gateway timeout",
			wantCode: "",
			wantMsg:  "",
		},
	}

	var mu sync.Mutex
	var current struct {
		status int
		header http.Header
		body   string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		st, hdr, body := current.status, current.header, current.body
		mu.Unlock()
		for k, vals := range hdr {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(st)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, "pext_err", WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			current.status, current.header, current.body = tc.status, tc.header, tc.body
			mu.Unlock()
			before := hits.Load()

			_, err := c.GetTodo(context.Background(), "todo_x")
			if hits.Load() != before+1 {
				t.Fatalf("hits = %d, want 1 (no implicit retry)", hits.Load()-before)
			}
			var httpErr *HubHTTPError
			if !errors.As(err, &httpErr) {
				t.Fatalf("err = %T (%v), want *HubHTTPError", err, err)
			}
			if httpErr.StatusCode != tc.status || httpErr.Code != tc.wantCode || httpErr.Message != tc.wantMsg || string(httpErr.Body) != tc.body {
				t.Fatalf("HubHTTPError = %+v, want status=%d code=%q msg=%q body=%q", httpErr, tc.status, tc.wantCode, tc.wantMsg, tc.body)
			}
			if httpErr.Method != http.MethodGet || httpErr.Path != "/api/v1/todos/todo_x" {
				t.Fatalf("HubHTTPError route = %q %q", httpErr.Method, httpErr.Path)
			}
			if tc.wantRetryH != "" && httpErr.Header.Get("Retry-After") != tc.wantRetryH {
				t.Fatalf("Retry-After = %q, want %q", httpErr.Header.Get("Retry-After"), tc.wantRetryH)
			}
			if httpErr.Error() == "" {
				t.Fatal("HubHTTPError.Error() returned empty string")
			}
		})
	}

	// Empty 200 body and missing envelope fields return errors rather than silent zero values.
	mu.Lock()
	current.status, current.header, current.body = http.StatusOK, nil, ""
	mu.Unlock()
	if _, err := c.GetTodo(context.Background(), "todo_x"); err == nil {
		t.Fatal("expected error for empty 200 body")
	}

	mu.Lock()
	current.status, current.header, current.body = http.StatusOK, nil, `{}`
	mu.Unlock()
	if _, err := c.GetTodo(context.Background(), "todo_x"); err == nil {
		t.Fatal("expected error when todo envelope field is missing")
	}
	if _, err := c.GetDecision(context.Background(), "odc_1"); err == nil {
		t.Fatal("expected error when decision envelope field is missing")
	}
	if _, err := c.CreateDirection(context.Background(), CreateDirectionRequest{Name: "a", Project: "b"}); err == nil {
		t.Fatal("expected error when leader envelope field is missing")
	}

	// Already-canceled context must not perform any HTTP request.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	beforeCancel := hits.Load()
	if _, err := c.ListTodos(canceled, ListTodosOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ListTodos = %v, want context.Canceled", err)
	}
	if hits.Load() != beforeCancel {
		t.Fatalf("canceled request still hit server (%d hits)", hits.Load()-beforeCancel)
	}

	// In-flight request honors context cancellation.
	blockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer blockSrv.Close()
	blockClient, err := NewHubHTTPClient(blockSrv.URL, "pext_block", WithHTTPClient(blockSrv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	inFlightCtx, inFlightCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer inFlightCancel()
	if _, err := blockClient.ListLeaders(inFlightCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("in-flight timeout = %v, want context.DeadlineExceeded", err)
	}
}

func TestHubHTTPPathEscapingAndTraversalRejection(t *testing.T) {
	var hits atomic.Int32
	var lastEscapedPath, lastRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastEscapedPath = r.URL.EscapedPath()
		lastRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.EscapedPath(), "/api/v1/decisions/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"decision": map[string]any{"id": "x"}})
		case strings.HasSuffix(r.URL.EscapedPath(), "/decisions"):
			_ = json.NewEncoder(w).Encode(map[string]any{"decision": map[string]any{"id": "d1"}, "inserted": true})
		case strings.HasPrefix(r.URL.EscapedPath(), "/api/v1/todos/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"todo": map[string]any{"id": "x"}, "changed": true})
		case strings.HasPrefix(r.URL.EscapedPath(), "/api/v1/assistant/directions/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"leader": map[string]any{"id": "x"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewHubHTTPClient(srv.URL, "pext_escape", WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Empty, whitespace, "." and ".." IDs are rejected before any HTTP call.
	for _, bad := range []string{"", "   ", ".", ".."} {
		before := hits.Load()
		if _, err := c.GetDecision(ctx, bad); err == nil {
			t.Errorf("GetDecision(%q) succeeded, want error", bad)
		}
		if _, err := c.WithdrawDecision(ctx, bad); err == nil {
			t.Errorf("WithdrawDecision(%q) succeeded, want error", bad)
		}
		if _, err := c.GetTodo(ctx, bad); err == nil {
			t.Errorf("GetTodo(%q) succeeded, want error", bad)
		}
		if _, err := c.UpdateTodo(ctx, bad, UpdateTodoRequest{}); err == nil {
			t.Errorf("UpdateTodo(%q) succeeded, want error", bad)
		}
		if _, err := c.RecordTodoOutcome(ctx, bad, TodoOutcomeRequest{Question: "q", Choice: "c"}); err == nil {
			t.Errorf("RecordTodoOutcome(%q) succeeded, want error", bad)
		}
		if _, err := c.PutTodoExternalRun(ctx, bad, wire.TodoEventExternalRun{Source: "ci", RunID: "r", Status: wire.TodoEventExternalRunStatusRunning, UpdatedAt: time.Now().UTC()}); err == nil {
			t.Errorf("PutTodoExternalRun(%q) succeeded, want error", bad)
		}
		if _, err := c.DeleteTodoExternalRun(ctx, bad); err == nil {
			t.Errorf("DeleteTodoExternalRun(%q) succeeded, want error", bad)
		}
		if _, err := c.ReportDirectionProgress(ctx, bad, DirectionProgressRequest{Doing: "x"}); err == nil {
			t.Errorf("ReportDirectionProgress(%q) succeeded, want error", bad)
		}
		if hits.Load() != before {
			t.Fatalf("bad id %q still reached server (%d hits)", bad, hits.Load()-before)
		}
	}

	// Tricky IDs containing path separators, traversal sequences, query/fragment characters must stay escaped in one segment.
	tricky := "../admin/secret?foo=bar#frag"
	wantEscaped := "..%2Fadmin%2Fsecret%3Ffoo=bar%23frag"

	checks := []struct {
		name     string
		call     func() error
		wantPath string
	}{
		{"GetDecision", func() error { _, err := c.GetDecision(ctx, tricky); return err }, "/api/v1/decisions/" + wantEscaped},
		{"WithdrawDecision", func() error { _, err := c.WithdrawDecision(ctx, tricky); return err }, "/api/v1/decisions/" + wantEscaped + "/withdraw"},
		{"GetTodo", func() error { _, err := c.GetTodo(ctx, tricky); return err }, "/api/v1/todos/" + wantEscaped},
		{"UpdateTodo", func() error { _, err := c.UpdateTodo(ctx, tricky, UpdateTodoRequest{}); return err }, "/api/v1/todos/" + wantEscaped},
		{"RecordTodoOutcome", func() error {
			_, err := c.RecordTodoOutcome(ctx, tricky, TodoOutcomeRequest{Question: "q", Choice: "c"})
			return err
		}, "/api/v1/todos/" + wantEscaped + "/decisions"},
		{"PutTodoExternalRun", func() error {
			_, err := c.PutTodoExternalRun(ctx, tricky, wire.TodoEventExternalRun{Source: "ci", RunID: "r", Status: wire.TodoEventExternalRunStatusRunning, UpdatedAt: time.Now().UTC()})
			return err
		}, "/api/v1/todos/" + wantEscaped + "/external-run"},
		{"DeleteTodoExternalRun", func() error { _, err := c.DeleteTodoExternalRun(ctx, tricky); return err }, "/api/v1/todos/" + wantEscaped + "/external-run"},
		{"ReportDirectionProgress", func() error {
			_, err := c.ReportDirectionProgress(ctx, tricky, DirectionProgressRequest{Doing: "x"})
			return err
		}, "/api/v1/assistant/directions/" + wantEscaped + "/progress"},
	}
	for _, tc := range checks {
		if err := tc.call(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if lastEscapedPath != tc.wantPath || lastRawQuery != "" {
			t.Fatalf("%s escaped path = (%q, query=%q), want (%q, \"\")", tc.name, lastEscapedPath, lastRawQuery, tc.wantPath)
		}
	}
}

func TestHubHTTPRoutesMatchServerExtWireScopes(t *testing.T) {
	scopesSrc, err := os.ReadFile("../../../server/internal/extwire/scopes.go")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("standalone SDK checkout without server sources")
	}
	if err != nil {
		t.Fatal(err)
	}
	extRunSrc, err := os.ReadFile("../../../server/internal/extwire/todo_external_run_scopes.go")
	if err != nil {
		t.Fatal(err)
	}
	combined := string(scopesSrc) + "\n" + string(extRunSrc)

	wantRoutes := []string{
		`"POST /api/v1/decisions"`,
		`"GET /api/v1/decisions/{id}"`,
		`"POST /api/v1/decisions/{id}/withdraw"`,
		`"POST /api/v1/notify"`,
		`"GET /api/v1/todos"`,
		`"GET /api/v1/todos/{id}"`,
		`"POST /api/v1/todos"`,
		`"PATCH /api/v1/todos/{id}"`,
		`"POST /api/v1/todos/{id}/decisions"`,
		`"PUT /api/v1/todos/{id}/external-run"`,
		`"DELETE /api/v1/todos/{id}/external-run"`,
		`"GET /api/v1/assistant/leaders"`,
		`"POST /api/v1/assistant/directions"`,
		`"POST /api/v1/assistant/directions/{id}/progress"`,
	}
	for _, route := range wantRoutes {
		if !strings.Contains(combined, route) {
			t.Errorf("route %s not found in server/internal/extwire scope registrations", route)
		}
	}
}

func TestHubAPIBroadcast(t *testing.T) {
	raw, hub := startWithHub(t, Program{ID: "example-api", Version: "1.0.0"})
	ctx := context.Background()

	// Map payload: writes api.broadcast frame with top-level "type" and does not mutate caller's map.
	orig := map[string]any{"type": "ignored", "n": 42, "status": "ok"}
	if err := hub.APIBroadcast(ctx, "examplefeed", orig); err != nil {
		t.Fatalf("APIBroadcast(map): %v", err)
	}
	if orig["type"] != "ignored" {
		t.Fatalf("APIBroadcast mutated caller map: %#v", orig)
	}
	f := raw.next()
	if f.Event != "api.broadcast" || f.ID != "" || f.Method != "" {
		t.Fatalf("unexpected frame: %+v", f)
	}
	var got map[string]any
	if err := json.Unmarshal(f.Params, &got); err != nil {
		t.Fatalf("unmarshal params: %v", err)
	}
	want := map[string]any{"type": "examplefeed", "n": float64(42), "status": "ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("map params = %#v, want %#v", got, want)
	}

	// Nil payload emits {"type": event}.
	if err := hub.APIBroadcast(ctx, "examplefeed.ping", nil); err != nil {
		t.Fatalf("APIBroadcast(nil): %v", err)
	}
	f = raw.next()
	got = nil
	_ = json.Unmarshal(f.Params, &got)
	if !reflect.DeepEqual(got, map[string]any{"type": "examplefeed.ping"}) {
		t.Fatalf("nil payload params = %#v", got)
	}

	// Struct payload marshals into a JSON object with "type" injected.
	type feedUpdate struct {
		ItemID string `json:"item_id"`
		Count  int    `json:"count"`
	}
	if err := hub.APIBroadcast(ctx, "examplefeed.updated", feedUpdate{ItemID: "i1", Count: 3}); err != nil {
		t.Fatalf("APIBroadcast(struct): %v", err)
	}
	f = raw.next()
	got = nil
	_ = json.Unmarshal(f.Params, &got)
	if !reflect.DeepEqual(got, map[string]any{"type": "examplefeed.updated", "item_id": "i1", "count": float64(3)}) {
		t.Fatalf("struct payload params = %#v", got)
	}

	// Validation errors and canceled context write no frame.
	if err := hub.APIBroadcast(ctx, "   ", nil); err == nil {
		t.Fatal("expected error for blank event type")
	}
	if err := hub.APIBroadcast(ctx, "examplefeed", []string{"not", "an", "object"}); err == nil {
		t.Fatal("expected error for non-object payload")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := hub.APIBroadcast(canceled, "examplefeed", map[string]any{"n": 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled APIBroadcast = %v, want context.Canceled", err)
	}

	// Send one sentinel event to confirm none of the rejected calls wrote a frame ahead of it.
	if err := hub.APIBroadcast(ctx, "sentinel", nil); err != nil {
		t.Fatalf("sentinel APIBroadcast: %v", err)
	}
	f = raw.next()
	got = nil
	_ = json.Unmarshal(f.Params, &got)
	if got["type"] != "sentinel" {
		t.Fatalf("unexpected frame before sentinel: %#v", got)
	}

	// Concurrent broadcasts are race-free.
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- hub.APIBroadcast(ctx, "concurrent", map[string]any{"i": i})
		}(i)
	}
	seen := 0
	for seen < workers {
		cf := raw.next()
		if cf.Event != "api.broadcast" {
			t.Fatalf("unexpected concurrent frame: %+v", cf)
		}
		seen++
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent APIBroadcast: %v", err)
		}
	}

	// Closed hub returns ErrClosed.
	_ = raw.in.Close()
	<-raw.done
	if err := hub.APIBroadcast(ctx, "after_close", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed hub APIBroadcast = %v, want ErrClosed", err)
	}
}

func TestHubHTTPEnumValidation(t *testing.T) {
	for _, s := range []OutsideDecisionState{OutsideDecisionPending, OutsideDecisionAnswered, OutsideDecisionWithdrawn} {
		if !s.Valid() {
			t.Errorf("%q should be valid", s)
		}
	}
	if OutsideDecisionState("unknown").Valid() {
		t.Error("unknown OutsideDecisionState should not be valid")
	}

	for _, k := range []OutsideDecisionSourceKind{OutsideDecisionSourceApp, OutsideDecisionSourceExtension, OutsideDecisionSourceScript} {
		if !k.Valid() {
			t.Errorf("%q should be valid", k)
		}
	}
	if OutsideDecisionSourceKind("unknown").Valid() {
		t.Error("unknown OutsideDecisionSourceKind should not be valid")
	}

	for _, s := range []wire.TodoEventExternalRunStatus{
		wire.TodoEventExternalRunStatusRunning, wire.TodoEventExternalRunStatusWaiting, wire.TodoEventExternalRunStatusDone,
		wire.TodoEventExternalRunStatusFailed, wire.TodoEventExternalRunStatusCancelled,
	} {
		if !s.Valid() {
			t.Errorf("%q should be valid", s)
		}
	}
	if wire.TodoEventExternalRunStatus("unknown").Valid() {
		t.Error("unknown wire.TodoEventExternalRunStatus should not be valid")
	}
}
