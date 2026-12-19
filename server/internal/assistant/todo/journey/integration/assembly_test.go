package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type assemblyStore struct {
	*platformtest.MemStore
	freshnessSignals []db.TodoFreshnessSignal
	freshnessErr     error
	freshnessReads   int
}

func (s *assemblyStore) ListTodoFreshnessSignals(context.Context, string, int) ([]db.TodoFreshnessSignal, error) {
	s.freshnessReads++
	return append([]db.TodoFreshnessSignal(nil), s.freshnessSignals...), s.freshnessErr
}

func (*assemblyStore) FeedConversations(_ context.Context, refs, _ []string) (map[string][]string, error) {
	out := make(map[string][]string, len(refs))
	for _, ref := range refs {
		out[ref] = []string{}
	}
	return out, nil
}

type assemblyHub struct {
	assistant.Hub
	sessions map[string][]proto.Session
}

func (assemblyHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Assistant: assistant.Placement{MachineID: "journey-machine", Machines: []string{"journey-machine"}}}, nil
}
func (h assemblyHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistantwire.DeviceSessionsList {
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	}
	return json.RawMessage(`{}`), nil
}
func (assemblyHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (assemblyHub) Broadcast(context.Context, assistant.Broadcast) {}
func (assemblyHub) Tell(string, any) error                         { return nil }
func (assemblyHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (assemblyHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (assemblyHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (assemblyHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func TestTodoJourneyHTTPAssemblyStoreless(t *testing.T) {
	ctx := context.Background()
	settings := &assemblyStore{MemStore: &platformtest.MemStore{}}
	enabled := true
	mustAssembly(t, settings.PutSetting(ctx, "assistant", assistant.Settings{TodosV2: &enabled}))
	service := assistant.New(assistant.Options{Hub: assemblyHub{}, Store: func() assistant.Store { return settings }, Modules: []modapi.Module{}})
	created := httptest.NewRecorder()
	service.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(`{"title":"Storeless journey"}`)))
	if created.Code != http.StatusOK {
		t.Fatalf("POST todo = %d: %s", created.Code, created.Body)
	}
	var write struct {
		Todo struct {
			ID string `json:"id"`
		} `json:"todo"`
	}
	mustAssembly(t, json.Unmarshal(created.Body.Bytes(), &write))
	res := httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/todos/"+write.Todo.ID+"/journey", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET storeless journey = %d: %s", res.Code, res.Body)
	}
	var got assistantwire.TodoJourney
	mustAssembly(t, json.Unmarshal(res.Body.Bytes(), &got))
	if got.TodoID != assistantwire.TodoJourneyID(write.Todo.ID) || got.Count != 1 || got.Events[0].Code != assistantwire.TodoJourneyEventCreated ||
		got.NextAction.Action != assistantwire.TodoJourneyActionStartOrPlan || len(got.Graph.Nodes) != 1 {
		t.Fatalf("storeless journey = %+v", got)
	}
	if strings.Contains(res.Body.String(), `"summary"`) {
		t.Fatalf("journey summary field leaked: %s", res.Body)
	}
}

func TestTodoJourneyHTTPFreshnessRoleAndSidecarDegradation(t *testing.T) {
	ctx := context.Background()
	settings := &assemblyStore{MemStore: &platformtest.MemStore{}}
	enabled := true
	mustAssembly(t, settings.PutSetting(ctx, "assistant", assistant.Settings{TodosV2: &enabled}))
	service := assistant.New(assistant.Options{Hub: assemblyHub{}, Store: func() assistant.Store { return settings }, Modules: []modapi.Module{},
		Logf: func(string, ...any) {}})
	created := httptest.NewRecorder()
	service.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(`{"title":"Freshness boundary"}`)))
	if created.Code != http.StatusOK {
		t.Fatalf("POST todo = %d: %s", created.Code, created.Body)
	}
	var write struct {
		Todo struct {
			ID string `json:"id"`
		} `json:"todo"`
	}
	mustAssembly(t, json.Unmarshal(created.Body.Bytes(), &write))
	observed := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	request := func(role string) (*httptest.ResponseRecorder, assistantwire.TodoJourney) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/"+write.Todo.ID+"/journey", nil)
		req.Header.Set(assistant.RoleHeader, role)
		res := httptest.NewRecorder()
		service.ServeHTTP(res, req)
		var out assistantwire.TodoJourney
		mustAssembly(t, json.Unmarshal(res.Body.Bytes(), &out))
		return res, out
	}
	emptyRes, empty := request("full")
	if emptyRes.Code != http.StatusOK || empty.FreshnessSignals == nil || len(empty.FreshnessSignals) != 0 ||
		!strings.Contains(emptyRes.Body.String(), `"freshness_signals":[]`) || settings.freshnessReads != 1 {
		t.Fatalf("full no-source journey = %d %s, sidecar reads %d", emptyRes.Code, emptyRes.Body, settings.freshnessReads)
	}
	settings.freshnessSignals = []db.TodoFreshnessSignal{{TodoID: write.Todo.ID, SourceKind: db.TodoFreshnessSourcePRStatus,
		SourceRef: "https://example.test/pr/1", Summary: "PR advanced", ObservedAt: observed, MaterialChangedAt: observed}}
	fullRes, full := request("full")
	if fullRes.Code != http.StatusOK || len(full.FreshnessSignals) != 1 || settings.freshnessReads != 2 {
		t.Fatalf("full journey = %d %+v, sidecar reads %d", fullRes.Code, full, settings.freshnessReads)
	}
	scopedRes, scoped := request("scoped")
	if scopedRes.Code != http.StatusOK || scoped.TodoID != full.TodoID || scoped.Count != full.Count ||
		scoped.NextAction.Action != full.NextAction.Action || len(scoped.FreshnessSignals) != 0 ||
		strings.Contains(scopedRes.Body.String(), `"freshness_signals"`) || settings.freshnessReads != 2 {
		t.Fatalf("scoped journey leaked freshness or lost facts = %d %s, sidecar reads %d", scopedRes.Code, scopedRes.Body, settings.freshnessReads)
	}
	settings.freshnessErr = errors.New("freshness sidecar unavailable")
	degradedRes, degraded := request("full")
	if degradedRes.Code != http.StatusOK || degraded.TodoID != full.TodoID || degraded.Count != full.Count ||
		degraded.NextAction.Action != full.NextAction.Action || len(degraded.FreshnessSignals) != 0 ||
		strings.Contains(degradedRes.Body.String(), `"freshness_signals"`) || settings.freshnessReads != 3 {
		t.Fatalf("sidecar failure degraded facts instead of omitting freshness = %d %s, sidecar reads %d", degradedRes.Code, degradedRes.Body, settings.freshnessReads)
	}
}

func TestTodoJourneyHTTPExtensionPrunesTopology(t *testing.T) {
	ctx := context.Background()
	settings := &assemblyStore{MemStore: &platformtest.MemStore{}}
	enabled := true
	mustAssembly(t, settings.PutSetting(ctx, "assistant", assistant.Settings{TodosV2: &enabled}))
	health := identity.HealthDir("/home/owner")
	hub := assemblyHub{sessions: map[string][]proto.Session{"journey-machine": {
		{SessionID: "private", Title: "Private clinic", Cwd: health, Space: "health", State: proto.StateIdle},
		{SessionID: "public", Title: "Public work", Cwd: "/work", State: proto.StateIdle},
	}}}
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return settings }, Modules: []modapi.Module{}})
	create := func(title string) string {
		t.Helper()
		res := httptest.NewRecorder()
		service.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(fmt.Sprintf(`{"title":%q}`, title))))
		if res.Code != http.StatusOK {
			t.Fatalf("create %s = %d: %s", title, res.Code, res.Body)
		}
		var out struct {
			Todo struct {
				ID string `json:"id"`
			} `json:"todo"`
		}
		mustAssembly(t, json.Unmarshal(res.Body.Bytes(), &out))
		return out.Todo.ID
	}
	parent, child := create("Private parent"), create("Public child")
	_, err := service.TodoLink(ctx, assistant.TodoLinkParams{TodoID: parent, MachineID: "journey-machine", SessionID: "private", Cwd: health})
	mustAssembly(t, err)
	_, err = service.TodoLink(ctx, assistant.TodoLinkParams{TodoID: child, MachineID: "journey-machine", SessionID: "public", Cwd: "/work"})
	mustAssembly(t, err)
	move := httptest.NewRecorder()
	service.ServeHTTP(move, httptest.NewRequest(http.MethodPost, "/api/v1/todos/reorganize",
		strings.NewReader(fmt.Sprintf(`{"ids":[%q],"part_of":%q}`, child, parent))))
	if move.Code != http.StatusOK {
		t.Fatalf("reorganize = %d: %s", move.Code, move.Body)
	}
	request := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/"+id+"/journey", nil)
		req.Header.Set(assistant.RoleHeader, "extension")
		res := httptest.NewRecorder()
		service.ServeHTTP(res, req)
		return res
	}
	if res := request(parent); res.Code != http.StatusNotFound {
		t.Fatalf("private parent journey = %d: %s", res.Code, res.Body)
	}
	res := request(child)
	if res.Code != http.StatusOK {
		t.Fatalf("public child journey = %d: %s", res.Code, res.Body)
	}
	if body := res.Body.String(); strings.Contains(body, parent) || strings.Contains(body, "Private parent") {
		t.Fatalf("invisible topology parent leaked: %s", body)
	}
}

func TestTodoJourneyHTTPAssembly(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	mustAssembly(t, err)
	t.Cleanup(database.Close)
	mustAssembly(t, database.TruncateForTest(ctx))
	enabled := true
	mustAssembly(t, database.PutSetting(ctx, "assistant", assistant.Settings{Main: "journey-main", MachineID: "journey-machine", TodosV2: &enabled}))
	store := repositorystore.New(database)
	hub := assemblyHub{sessions: map[string][]proto.Session{"journey-machine": {
		{SessionID: "journey-session", State: proto.StateWorking, Status: proto.StatusWorking},
	}}}
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	if !slices.Contains(service.Routes(), assistantwire.RouteTodoJourney) || !slices.Contains(assistantwire.Routes, assistantwire.RouteTodoJourney) {
		t.Fatal("journey route is not registered through assistant.New and assistantwire.Routes")
	}

	// The service reads the real clock: created is a day ago, so the lifecycle set below (expiring at created+96h) is
	// still live when the journey is read. A fixed date expired on 2026-12-09 and turned the next action into "expired".
	created := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
	mustAssembly(t, database.CreateTodo(ctx, db.TodoRow{ID: "journey-parent", Title: "Parent", CreatedAt: created, UpdatedAt: created}))
	mustAssembly(t, database.CreateTodo(ctx, db.TodoRow{ID: "journey-target", Title: "Assemble journey", CreatedAt: created, UpdatedAt: created,
		Origin: "journey-origin", PartOf: "journey-parent", After: []string{}}))
	_, err = database.LinkTodoAgent(ctx, "journey-target", "journey-machine", "journey-session", "Worker", "/work", "code", "", created.Add(time.Minute))
	mustAssembly(t, err)
	mustAssembly(t, database.RecordTodoActiveCheckpoint(ctx, db.TodoRecoveryState{TodoID: "journey-target", MachineID: "journey-machine",
		SessionID: "journey-session", LastActiveBootEpoch: "boot-1", UpdatedAt: created.Add(2 * time.Minute)}))
	_, err = database.InsertTodoDecision(ctx, db.TodoDecisionRow{ID: "journey-decision", TodoID: "journey-target", Question: "Scope?", Choice: "all", Source: db.DecisionManual, CreatedAt: created.Add(3 * time.Minute)})
	mustAssembly(t, err)

	// Move the durable observation clocks through the real lifecycle claim/CAS path, then verify every column crosses the wire.
	claims, err := database.ClaimDueLifecycleTodos(ctx, created.Add(48*time.Hour), 20)
	mustAssembly(t, err)
	claimIndex := slices.IndexFunc(claims, func(claim db.TodoLifecycleClaim) bool { return claim.ID == "journey-target" })
	if claimIndex < 0 {
		t.Fatalf("target lifecycle claim missing: %+v", claims)
	}
	claim := claims[claimIndex]
	reviewed, nextReview, expires := created.Add(49*time.Hour), created.Add(72*time.Hour), created.Add(96*time.Hour)
	updated, err := database.UpdateTodoLifecycle(ctx, claim.ID, *claim.ReviewAt, db.TodoLifecycleUpdate{ReviewAt: nextReview,
		ExpiresAt: &expires, ReviewIntervalSec: 1800, LifecycleState: db.ItemLifecycleActive, LastReviewedAt: reviewed})
	mustAssembly(t, err)
	if !updated {
		t.Fatal("lifecycle CAS did not update target")
	}

	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/journey-target/journey", nil)
	service.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET journey = %d: %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), `"summary"`) {
		t.Fatalf("journey contains legacy summaries: %s", res.Body)
	}
	var got assistantwire.TodoJourney
	mustAssembly(t, json.Unmarshal(res.Body.Bytes(), &got))
	if got.TodoID != "journey-target" || got.Count != len(got.Events) || got.Events == nil || got.Graph.Nodes == nil || got.Graph.Edges == nil {
		t.Fatalf("bad journey envelope: %+v", got)
	}
	if got.Lifecycle.State != db.ItemLifecycleActive || got.Lifecycle.ReviewCount != 1 || got.Lifecycle.ReviewIntervalSec != 1800 ||
		!got.Lifecycle.LastReviewedAt.Equal(reviewed) || !got.Lifecycle.ReviewAt.Equal(nextReview) || !got.Lifecycle.ExpiresAt.Equal(expires) {
		t.Fatalf("db lifecycle columns did not reach the contract: %+v", got.Lifecycle)
	}
	if got.Progress.Runs.Total != 1 || got.Progress.Runs.Active != 1 || got.Progress.Runs.Unreleased != 1 || got.NextAction.Action != assistantwire.TodoJourneyActionMonitorRunning {
		t.Fatalf("run projection/action = %+v / %+v", got.Progress.Runs, got.NextAction)
	}
	codes := map[assistantwire.TodoJourneyEventCode]bool{}
	for _, event := range got.Events {
		codes[event.Code] = true
	}
	for _, code := range []assistantwire.TodoJourneyEventCode{assistantwire.TodoJourneyEventCreated, assistantwire.TodoJourneyEventRunStarted,
		assistantwire.TodoJourneyEventLifecycleObserved, assistantwire.TodoJourneyEventRecoveryCheckpoint, assistantwire.TodoJourneyEventDecisionRecorded} {
		if !codes[code] {
			t.Errorf("event code %s missing from %+v", code, got.Events)
		}
	}
	nodeIDs := map[assistantwire.TodoJourneyNodeID]bool{}
	for _, node := range got.Graph.Nodes {
		nodeIDs[node.ID] = true
	}
	for _, id := range []string{"todo:journey-target", "todo:journey-parent", "conversation:journey-origin", "session:journey-machine/journey-session"} {
		if !nodeIDs[assistantwire.TodoJourneyNodeID(id)] {
			t.Errorf("graph node %s missing from %+v", id, got.Graph.Nodes)
		}
	}

	// The same adapter still serves the legacy trace with its old summary shape.
	traceRes := httptest.NewRecorder()
	service.ServeHTTP(traceRes, httptest.NewRequest(http.MethodGet, "/api/v1/todos/journey-target/trace", nil))
	if traceRes.Code != http.StatusOK || !strings.Contains(traceRes.Body.String(), `"summary":"To-do created"`) {
		t.Fatalf("legacy trace compatibility = %d: %s", traceRes.Code, traceRes.Body)
	}
	missing := httptest.NewRecorder()
	service.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/todos/missing/journey", nil))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "todo_not_found") {
		t.Fatalf("missing journey = %d: %s", missing.Code, missing.Body)
	}
}

func mustAssembly(t *testing.T, err error) {
	t.Helper()
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
