package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type visualHub struct {
	assistant.Hub
	sessions map[string][]proto.Session
}

func (visualHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Assistant: assistant.Placement{MachineID: "visual-machine", Machines: []string{"visual-machine"}}}, nil
}
func (h visualHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistantwire.DeviceSessionsList {
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	}
	return json.RawMessage(`{}`), nil
}
func (visualHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (visualHub) Broadcast(context.Context, assistant.Broadcast) {}
func (visualHub) Tell(string, any) error                         { return nil }
func (visualHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (visualHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (visualHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (visualHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func TestVisualHTTPAndJourneyRoundTrip(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	enabled := true
	if err := database.PutSetting(ctx, "assistant", assistant.Settings{Main: "visual-main", MachineID: "visual-machine", TodosV2: &enabled}); err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if err := database.CreateTodo(ctx, db.TodoRow{ID: "visual-target", Title: "Ship visual", CreatedAt: created, UpdatedAt: created}); err != nil {
		t.Fatal(err)
	}
	freshAt := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	reviewed := freshAt
	if err := database.CreateTodo(ctx, db.TodoRow{ID: "visual-review-fresh", Title: "Review freshness", CreatedAt: created, UpdatedAt: created, LastReviewedAt: &reviewed}); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateTodo(ctx, db.TodoRow{ID: "visual-run-fresh", Title: "Run freshness", CreatedAt: created, UpdatedAt: created,
		ExternalRun: &assistantwire.TodoExternalRun{Source: "workflow", RunID: "visual-fresh-run", Status: assistantwire.TodoExternalRunStatusRunning, UpdatedAt: freshAt}}); err != nil {
		t.Fatal(err)
	}
	store := repositorystore.New(database)
	service := assistant.New(assistant.Options{Hub: visualHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	if !slices.Contains(service.Routes(), assistantwire.RouteTodoVisual) || !slices.Contains(assistantwire.Routes, assistantwire.RouteTodoVisual) {
		t.Fatal("visual route is not registered")
	}
	request := func(method, path, role, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if role != "" {
			req.Header.Set(assistant.RoleHeader, role)
		}
		res := httptest.NewRecorder()
		service.ServeHTTP(res, req)
		return res
	}
	validBody := fmt.Sprintf(`{"view":%s,"summary":"Verified the implementation","source_conversation_id":"visual-origin","generated_by":"agent-test"}`,
		`{"model":{"progress":32},"sections":[{"items":[{"type":"diagram","alt":"Verification progress","view_box":[0,0,120,40],"nodes":[{"kind":"rect","x":4,"y":4,"w":{"$expr":["get","progress"]},"h":12,"fill_color":"blue"}]}]}]}`)
	futureBody := strings.Replace(validBody, `"summary":`, `"source_rev":"`+time.Now().UTC().Add(2*time.Hour).Format(time.RFC3339Nano)+`","summary":`, 1)
	for name, tc := range map[string]struct {
		method, path, role, body string
		status                   int
	}{
		"extension write": {http.MethodPut, "/api/v1/todos/visual-target/visual", "extension", validBody, http.StatusForbidden},
		"missing summary": {http.MethodPut, "/api/v1/todos/visual-target/visual", "", `{"view":{"sections":[]}}`, http.StatusBadRequest},
		"invalid view":    {http.MethodPut, "/api/v1/todos/visual-target/visual", "", `{"view":{"sections":[{"items":[{"type":"not-real"}]}]},"summary":"x"}`, http.StatusBadRequest},
		"raw html":        {http.MethodPut, "/api/v1/todos/visual-target/visual", "", `{"view":{"sections":[{"items":[{"type":"html","html":"<p>legacy</p>","height":200}]}]},"summary":"x"}`, http.StatusBadRequest},
		"secret field":    {http.MethodPut, "/api/v1/todos/visual-target/visual", "", `{"view":{"sections":[{"items":[{"type":"field","name":"password","label":"Password","kind":"secret"}]}]},"summary":"x"}`, http.StatusBadRequest},
		"future revision": {http.MethodPut, "/api/v1/todos/visual-target/visual", "", futureBody, http.StatusBadRequest},
		"missing todo":    {http.MethodPut, "/api/v1/todos/missing-visual/visual", "", validBody, http.StatusNotFound},
		"valid":           {http.MethodPut, "/api/v1/todos/visual-target/visual", "", validBody, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			if res := request(tc.method, tc.path, tc.role, tc.body); res.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.status, res.Body)
			}
		})
	}
	todo, err := database.GetTodo(ctx, "visual-target")
	if err != nil || !todo.UpdatedAt.Equal(created) {
		t.Fatalf("visual write changed todo revision: %+v, %v", todo, err)
	}
	_, changed, err := database.RecordTodoFreshnessSignal(ctx, db.TodoFreshnessSignal{TodoID: "visual-target",
		SourceKind: db.TodoFreshnessSourcePRStatus, SourceRef: "https://example.test/pr/visual", Fingerprint: "visual-pr",
		Summary: "Visual PR advanced", ObservedAt: created, Payload: json.RawMessage(`{"state":"open"}`)})
	if err != nil || !changed {
		t.Fatalf("record journey freshness = %v, %v", changed, err)
	}
	// The new signal changes the full observation hash, so an unchanged canvas is
	// stale until an automatic refresh certifies that observation snapshot.
	if res := request(http.MethodPut, "/api/v1/todos/visual-target/visual", "", validBody); res.Code != http.StatusOK {
		t.Fatalf("refresh after freshness signal = %d: %s", res.Code, res.Body.String())
	}
	res := request(http.MethodGet, "/api/v1/todos/visual-target/journey", "", "")
	if res.Code != http.StatusOK {
		t.Fatalf("journey = %d: %s", res.Code, res.Body)
	}
	var got assistantwire.TodoJourney
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AdaptiveVisual == nil || got.AdaptiveVisual.Stale || got.AdaptiveVisual.Summary != "Verified the implementation" ||
		got.AdaptiveVisual.Sensitivity != wire.ViewSensitivitySensitive || !wire.HasV14Features(&got.AdaptiveVisual.View) || len(got.FreshnessSignals) != 1 {
		t.Fatalf("adaptive journey = %+v", got.AdaptiveVisual)
	}
	stored, found, err := database.GetTodoVisual(ctx, "visual-target")
	if err != nil || !found || stored.SourceConversationID == nil || *stored.SourceConversationID != "visual-origin" || stored.GeneratedBy != "agent-test" {
		t.Fatalf("stored provenance = %+v, %v, %v", stored, found, err)
	}
	for _, tc := range []struct {
		id         string
		wantSource *time.Time
		wantAfter  time.Time
	}{
		{id: "visual-review-fresh", wantAfter: created},
		{id: "visual-run-fresh", wantSource: &freshAt},
	} {
		for attempt := 0; attempt < 2; attempt++ {
			res := request(http.MethodPut, "/api/v1/todos/"+tc.id+"/visual", "", validBody)
			var out struct {
				Visual *assistantwire.TodoAdaptiveVisual `json:"visual"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || res.Code != http.StatusOK || out.Visual == nil || out.Visual.Stale {
				t.Fatalf("derived freshness write %s attempt %d = %d: %+v, %v", tc.id, attempt, res.Code, out.Visual, err)
			}
		}
		row, found, err := database.GetTodoVisual(ctx, tc.id)
		if err != nil || !found {
			t.Fatalf("derived freshness revision %s = %+v, %v", tc.id, row, err)
		}
		if tc.wantSource != nil && !row.SourceRev.Equal(*tc.wantSource) {
			t.Fatalf("derived freshness revision %s = %v, want %v", tc.id, row.SourceRev, *tc.wantSource)
		}
		if tc.wantSource == nil && row.SourceRev.Before(tc.wantAfter) {
			t.Fatalf("review clock must not anchor source_rev: %s = %v, want after %v", tc.id, row.SourceRev, tc.wantAfter)
		}
	}
	nearLimitBody := fmt.Sprintf(`{"view":%s,"summary":"near limit"}`, nearLimitV14View(t))
	if res := request(http.MethodPut, "/api/v1/todos/visual-target/visual", "", nearLimitBody); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "todo_visual_invalid") {
		t.Fatalf("jsonb text expansion write = %d: %s", res.Code, res.Body)
	}
	staleBody := strings.Replace(validBody, `"summary":`, `"source_rev":"`+created.Add(-time.Minute).Format(time.RFC3339Nano)+`","summary":`, 1)
	if res := request(http.MethodPut, "/api/v1/todos/visual-target/visual", "", staleBody); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "todo_visual_stale") {
		t.Fatalf("late stale write = %d: %s", res.Code, res.Body)
	}
	current, _, _ := database.GetTodoVisual(ctx, "visual-target")
	if current.Summary != "Verified the implementation" || !current.SourceRev.Equal(stored.SourceRev) {
		t.Fatalf("late stale write replaced stored visual: %+v", current)
	}
	extension := request(http.MethodGet, "/api/v1/todos/visual-target/journey", "extension", "")
	var extensionJourney assistantwire.TodoJourney
	if err := json.Unmarshal(extension.Body.Bytes(), &extensionJourney); err != nil || extensionJourney.AdaptiveVisual != nil ||
		len(extensionJourney.FreshnessSignals) != 0 || strings.Contains(extension.Body.String(), "adaptive_visual") ||
		strings.Contains(extension.Body.String(), "freshness_signals") {
		t.Fatalf("extension visual leaked = %d: %s", extension.Code, extension.Body)
	}
	if res := request(http.MethodPatch, "/api/v1/todos/visual-target", "", `{"title":"Ship visual, now updated"}`); res.Code != http.StatusOK {
		t.Fatalf("todo edit = %d: %s", res.Code, res.Body)
	}
	res = request(http.MethodGet, "/api/v1/todos/visual-target/journey", "", "")
	got.AdaptiveVisual = nil
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got.AdaptiveVisual == nil || !got.AdaptiveVisual.Stale {
		t.Fatalf("stale journey = %d: %+v, %v", res.Code, got.AdaptiveVisual, err)
	}
	corrupt := stored
	corrupt.View = json.RawMessage(`{"sections":[{"items":[{"type":"html","html":"<p>legacy</p>","height":200}]}]}`)
	if err := database.UpsertTodoVisual(ctx, corrupt); err != nil {
		t.Fatal(err)
	}
	res = request(http.MethodGet, "/api/v1/todos/visual-target/journey", "", "")
	var facts assistantwire.TodoJourney
	if err := json.Unmarshal(res.Body.Bytes(), &facts); err != nil || res.Code != http.StatusOK || facts.AdaptiveVisual != nil ||
		facts.TodoID != "visual-target" || facts.Count == 0 || facts.Count != len(facts.Events) || len(facts.Graph.Nodes) == 0 || strings.Contains(res.Body.String(), "adaptive_visual") {
		t.Fatalf("facts did not survive invalid visual = %d: %+v, %v", res.Code, facts, err)
	}
}

func nearLimitV14View(t *testing.T) string {
	t.Helper()
	model := make(map[string]string, 127)
	for i := 0; i < 127; i++ {
		model[fmt.Sprintf("k%03d", i)] = strings.Repeat("x", 246)
	}
	raw, err := json.Marshal(map[string]any{"model": model, "sections": []any{}})
	if err != nil || len(raw) > 32768 {
		t.Fatalf("near-limit fixture = %d bytes, %v", len(raw), err)
	}
	view, err := wire.DecodeCheckedViewJSON(raw)
	if err != nil {
		t.Fatalf("near-limit native fixture: %v", err)
	}
	view.Fallback = "near limit"
	if err := wire.CheckAssistantView(&view); err != nil {
		t.Fatalf("near-limit assistant fixture: %v", err)
	}
	return string(raw)
}

func TestVisualStorelessWriteUnavailable(t *testing.T) {
	service := assistant.New(assistant.Options{Hub: visualHub{}, Modules: []modapi.Module{}})
	res := httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/api/v1/todos/t/visual", strings.NewReader(`{"view":{"sections":[]},"summary":"x"}`)))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("storeless write = %d: %s", res.Code, res.Body)
	}
}
