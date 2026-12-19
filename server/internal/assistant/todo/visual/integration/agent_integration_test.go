package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentTodoVisualToolEndToEnd(t *testing.T) {
	if os.Getenv(dbtest.Env) == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	enabled := true
	if err := database.PutSetting(ctx, "assistant", assistant.Settings{Main: "owner-conversation", MachineID: "visual-machine", TodosV2: &enabled}); err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	for _, id := range []string{"agent-visual-a", "agent-visual-b"} {
		if err := database.CreateTodo(ctx, db.TodoRow{ID: id, Title: id, Origin: "owner-conversation", ConversationID: "current-conversation",
			CreatedAt: created, UpdatedAt: created}); err != nil {
			t.Fatal(err)
		}
	}
	store := repositorystore.New(database)
	if _, err := database.LinkTodoAgent(ctx, "agent-visual-a", "visual-machine", "worker", "Worker", "/work", "code", "", created); err != nil {
		t.Fatal(err)
	}
	if _, err := database.LinkTodoAgent(ctx, "agent-visual-b", "visual-machine", "other-worker", "Other", "/work", "code", "", created); err != nil {
		t.Fatal(err)
	}
	hub := visualHub{sessions: map[string][]proto.Session{"visual-machine": {
		{SessionID: "worker", Title: "Worker", Cwd: "/work", State: proto.StateIdle},
		{SessionID: "other-worker", Title: "Other", Cwd: "/work", State: proto.StateIdle},
		{SessionID: "free", Title: "Free", Cwd: "/work", State: proto.StateIdle},
		{SessionID: "owner-conversation", Title: "Owner", Assistant: true, State: proto.StateIdle},
	}}}
	service := assistant.New(assistant.Options{Hub: hub, Devices: visualDevices{sessions: hub.sessions}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	if !toolInList(service.AgentTools(), "todo_visual") || toolInList(service.Tools(ctx), "todo_visual") {
		t.Fatal("todo_visual must be Agent-only and present in the actual Agent catalog")
	}
	listed, handled, err := service.NodeRequest(ctx, "visual-machine", "mcp.tools", json.RawMessage(`{"session_id":"worker","assistant":false,"guest":false}`))
	if err != nil || !handled {
		t.Fatalf("Agent mcp.tools = %v, %v", handled, err)
	}
	listRaw, _ := json.Marshal(listed)
	var catalog struct {
		Tools []proto.Tool `json:"tools"`
	}
	if err := json.Unmarshal(listRaw, &catalog); err != nil || !toolInList(catalog.Tools, "todo_visual") {
		t.Fatalf("Agent discovery omitted todo_visual: %s, %v", listRaw, err)
	}
	if got := agentMCPCall(t, service, "worker", "todo_decisions", map[string]any{}); got.IsError || !strings.Contains(got.Content[0].Text, "no decisions") {
		t.Fatalf("legacy assigned-todo decision read changed: %+v", got)
	}
	freshAt := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Microsecond)
	if _, _, err := database.RecordTodoFreshnessSignal(ctx, db.TodoFreshnessSignal{TodoID: "agent-visual-a", SourceKind: db.TodoFreshnessSourceExternalRun,
		SourceRef: "workflow/run-a", Summary: "Run advanced", Fingerprint: "f1", ObservedAt: freshAt, Payload: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	view := json.RawMessage(`{"model":{"progress":1},"sections":[{"items":[{"type":"diagram","alt":"Verified","view_box":[0,0,100,30],"nodes":[{"kind":"rect","x":2,"y":2,"w":{"$expr":["get","progress"]},"h":10,"fill_color":"green"}]}]}]}`)
	read := agentMCPCall(t, service, "worker", "todo_decisions", map[string]any{})
	if read.IsError {
		t.Fatalf("todo_decisions before visual failed: %+v", read)
	}
	var decisionSnapshot struct {
		MaterialRevision string `json:"material_revision"`
	}
	if err := json.Unmarshal([]byte(read.Content[0].Text), &decisionSnapshot); err != nil {
		t.Fatalf("todo_decisions returned invalid JSON: %v", err)
	}
	materialHash := decisionSnapshot.MaterialRevision
	if materialHash == "" {
		t.Fatalf("todo_decisions did not expose material_revision: %s", read.Content[0].Text)
	}
	args := map[string]any{"todo_id": "agent-visual-a", "view": view, "summary": "Implemented and verified", "expected_hash": materialHash}
	for attempt := 0; attempt < 2; attempt++ {
		got := agentMCPCall(t, service, "worker", "todo_visual", args)
		if got.IsError {
			t.Fatalf("Agent visual write %d: %+v", attempt, got)
		}
		var response struct {
			TodoID string `json:"todo_id"`
			Stale  bool   `json:"stale"`
		}
		if err := json.Unmarshal([]byte(got.Content[0].Text), &response); err != nil || response.TodoID != "agent-visual-a" || response.Stale {
			t.Fatalf("Agent visual response = %+v, %v", response, err)
		}
	}
	stored, found, err := database.GetTodoVisual(ctx, "agent-visual-a")
	if err != nil || !found || stored.Summary != "Implemented and verified" || !stored.SourceRev.Equal(freshAt) ||
		!stored.ObservedRev.Equal(freshAt) || stored.SourceConversationID == nil || *stored.SourceConversationID != "current-conversation" || stored.GeneratedBy != "agent:visual-machine/worker" {
		t.Fatalf("Agent visual provenance/freshness = %+v, %v, %v", stored, found, err)
	}
	todo, err := database.GetTodo(ctx, "agent-visual-a")
	if err != nil || !todo.UpdatedAt.Equal(created) {
		t.Fatalf("Agent visual revised todo: %+v, %v", todo, err)
	}
	res := httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/todos/agent-visual-a/journey", nil))
	var journey assistantwire.TodoJourney
	if err := json.Unmarshal(res.Body.Bytes(), &journey); err != nil || res.Code != http.StatusOK || journey.AdaptiveVisual == nil || journey.AdaptiveVisual.Stale {
		t.Fatalf("Agent tool visual did not reach journey = %d: %+v, %v", res.Code, journey.AdaptiveVisual, err)
	}
	cross := agentMCPCall(t, service, "worker", "todo_visual", map[string]any{"todo_id": "agent-visual-b", "view": view, "summary": "cross"})
	if !cross.IsError || !strings.Contains(cross.Content[0].Text, "currently assigned") {
		t.Fatalf("cross-todo write was not denied: %+v", cross)
	}
	if _, found, err := database.GetTodoVisual(ctx, "agent-visual-b"); err != nil || found {
		t.Fatalf("cross-todo write reached storage: found=%v, err=%v", found, err)
	}
	if got := agentMCPCall(t, service, "free", "todo_visual", args); !got.IsError || !strings.Contains(got.Content[0].Text, "not working on an open todo") {
		t.Fatalf("unassigned Agent was not denied: %+v", got)
	}
	bad := agentMCPCall(t, service, "worker", "todo_visual", map[string]any{"view": json.RawMessage(`{"sections":[{"items":[{"type":"html","html":"<p>bad</p>","height":200}]}]}`),
		"summary": "bad", "expected_hash": materialHash})
	if !bad.IsError {
		t.Fatalf("invalid Agent visual was accepted: %+v", bad)
	}
	after, _, _ := database.GetTodoVisual(ctx, "agent-visual-a")
	if after.Summary != "Implemented and verified" {
		t.Fatalf("invalid Agent visual replaced stored row: %+v", after)
	}

	// A later Agent membership link advances updated_at but must not make the unchanged canvas stale.
	relinkedAt := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	if _, err := database.LinkTodoAgent(ctx, "agent-visual-a", "visual-machine", "worker", "Worker", "/work", "code", "", relinkedAt); err != nil {
		t.Fatal(err)
	}
	res = httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/todos/agent-visual-a/journey", nil))
	journey = assistantwire.TodoJourney{}
	if err := json.Unmarshal(res.Body.Bytes(), &journey); err != nil || res.Code != http.StatusOK || journey.AdaptiveVisual == nil || journey.AdaptiveVisual.Stale {
		t.Fatalf("Agent relink falsely staled the canvas = %d: %+v, %v", res.Code, journey.AdaptiveVisual, err)
	}

	editedAt := relinkedAt.Add(time.Hour)
	title := "Agent visual regression: materially edited"
	notes := "Fresh snapshot must include the edited notes"
	if _, err := database.UpdateTodo(ctx, "agent-visual-a", &title, &notes, nil, editedAt); err != nil {
		t.Fatal(err)
	}
	if rejected := agentMCPCall(t, service, "worker", "todo_visual", args); !rejected.IsError || !strings.Contains(rejected.Content[0].Text, "material changed") {
		t.Fatalf("visual write based on pre-edit material was not rejected: %+v", rejected)
	}
	res = httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/todos/agent-visual-a/journey", nil))
	journey = assistantwire.TodoJourney{}
	if err := json.Unmarshal(res.Body.Bytes(), &journey); err != nil || res.Code != http.StatusOK || journey.AdaptiveVisual == nil || !journey.AdaptiveVisual.Stale {
		t.Fatalf("material title edit did not stale the canvas = %d: %+v, %v", res.Code, journey.AdaptiveVisual, err)
	}

	// The token also binds persisted external observations. Read an open PR with the
	// same snapshot, then merge it before submitting the canvas: the old rendering and
	// token must not be certified against the new PR state.
	prURL := "https://example.test/pr/visual-material-token"
	checkedAt := time.Now().UTC().Truncate(time.Microsecond)
	stageWithPR := func(state string, at time.Time) map[string]any {
		return map[string]any{"agent-visual-a": map[string]any{
			"pr": prURL,
			"pr_status": map[string]any{"url": prURL, "title": "Visual token", "state": state,
				"checks": "pending", "review": "none", "checked_at": at},
		}}
	}
	if err := database.PutSetting(ctx, db.TodoStagesKey, stageWithPR("open", checkedAt)); err != nil {
		t.Fatal(err)
	}
	freshRead := agentMCPCall(t, service, "worker", "todo_decisions", map[string]any{})
	var freshSnapshot struct {
		MaterialRevision string                     `json:"material_revision"`
		Observations     db.TodoMaterialObservation `json:"observations"`
		Todo             struct {
			Title  string     `json:"title"`
			Notes  string     `json:"notes"`
			DoneAt *time.Time `json:"done_at"`
			After  []string   `json:"after"`
		} `json:"todo"`
		Blockers []json.RawMessage `json:"blockers"`
	}
	if err := json.Unmarshal([]byte(freshRead.Content[0].Text), &freshSnapshot); err != nil ||
		freshSnapshot.MaterialRevision == "" || freshSnapshot.Observations.PRStatus == nil ||
		freshSnapshot.Observations.PRStatus.State != "open" {
		t.Fatalf("fresh decision snapshot did not return its PR observation: %s, %v", freshRead.Content[0].Text, err)
	}
	if strings.Contains(freshRead.Content[0].Text, `"fingerprint"`) {
		t.Fatalf("Agent snapshot leaked the internal freshness fingerprint: %s", freshRead.Content[0].Text)
	}
	if freshSnapshot.Todo.Title != title || freshSnapshot.Todo.Notes != notes || freshSnapshot.Blockers == nil {
		t.Fatalf("Agent snapshot omitted material todo details/blockers: %+v", freshSnapshot.Todo)
	}
	var rawMaterial struct {
		Todo map[string]json.RawMessage `json:"todo"`
	}
	if err := json.Unmarshal([]byte(freshRead.Content[0].Text), &rawMaterial); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"updated_at", "seen_at", "auto_seen_undone", "restored_at", "reminded_at",
		"quiet", "review_at", "last_reviewed_at", "lifecycle_state"} {
		if _, leaked := rawMaterial.Todo[field]; leaked {
			t.Fatalf("Agent material DTO exposed non-material field %q: %s", field, freshRead.Content[0].Text)
		}
	}
	if err := database.PutSetting(ctx, db.TodoStagesKey, stageWithPR("merged", checkedAt.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	args["expected_hash"] = freshSnapshot.MaterialRevision
	if rejected := agentMCPCall(t, service, "worker", "todo_visual", args); !rejected.IsError ||
		!strings.Contains(rejected.Content[0].Text, "material changed") {
		t.Fatalf("visual write based on pre-merge observations was not rejected: %+v", rejected)
	}

	// Complete only the database row, leaving the manager's cached todo open. The
	// decision response must use the snapshot DoneAt, not that stale cache, when it
	// classifies the current outcome as historical or current.
	doneAt := time.Now().UTC().Truncate(time.Microsecond)
	done := true
	if _, err := database.UpdateTodo(ctx, "agent-visual-a", nil, nil, &done, doneAt); err != nil {
		t.Fatal(err)
	}
	if _, err := database.InsertTodoDecision(ctx, db.TodoDecisionRow{ID: "decision-current-outcome", TodoID: "agent-visual-a",
		Source: db.DecisionOutcome, SourceMessage: "outcome:agent-visual-a:" + doneAt.Format(time.RFC3339Nano) + "#o",
		CreatedAt: doneAt}); err != nil {
		t.Fatal(err)
	}
	outcomeRead := agentMCPCall(t, service, "worker", "todo_decisions", map[string]any{})
	var outcomeSnapshot struct {
		Decisions []struct {
			Historical       bool       `json:"historical"`
			PhaseCompletedAt *time.Time `json:"phase_completed_at"`
		} `json:"decisions"`
	}
	if err := json.Unmarshal([]byte(outcomeRead.Content[0].Text), &outcomeSnapshot); err != nil ||
		len(outcomeSnapshot.Decisions) != 1 || outcomeSnapshot.Decisions[0].Historical ||
		outcomeSnapshot.Decisions[0].PhaseCompletedAt == nil || !outcomeSnapshot.Decisions[0].PhaseCompletedAt.Equal(doneAt) {
		t.Fatalf("snapshot completion was not used for current outcome metadata: %s, %v", outcomeRead.Content[0].Text, err)
	}
}

type visualDevices struct {
	assistant.Devices
	sessions map[string][]proto.Session
}

func (d visualDevices) Has(id string) bool         { _, ok := d.sessions[id]; return ok }
func (d visualDevices) Canonical(id string) string { return id }
func (d visualDevices) Summary(id string) (devices.Summary, bool) {
	if !d.Has(id) {
		return devices.Summary{}, false
	}
	return devices.Summary{ID: id, Name: id, Online: true, Reachable: true}, true
}
func (d visualDevices) List() []devices.Summary {
	out := make([]devices.Summary, 0, len(d.sessions))
	for id := range d.sessions {
		out = append(out, devices.Summary{ID: id, Name: id, Online: true, Reachable: true})
	}
	return out
}
func (d visualDevices) ConnectedNodeIDs() []string {
	out := make([]string, 0, len(d.sessions))
	for id := range d.sessions {
		out = append(out, id)
	}
	return out
}
func (d visualDevices) Sessions(id string) ([]proto.Session, bool) {
	sessions, ok := d.sessions[id]
	return sessions, ok
}
func (d visualDevices) Session(id, session string) (proto.Session, bool) {
	for _, candidate := range d.sessions[id] {
		if candidate.SessionID == session {
			return candidate, true
		}
	}
	return proto.Session{}, false
}

func (visualDevices) Hello(json.RawMessage) {}
func (visualDevices) BusUp()                {}
func (visualDevices) Request(context.Context, string, json.RawMessage) (any, bool, error) {
	return nil, false, nil
}
func (visualDevices) Event(string, json.RawMessage) bool     { return false }
func (visualDevices) Handler(next http.Handler) http.Handler { return next }
func (visualDevices) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (visualDevices) SetKeep(map[string][]string)        {}
func (visualDevices) Shown(string) (devices.Shown, bool) { return devices.Shown{Listed: true}, true }
func (visualDevices) MachineResources(string) (*proto.Machine, *proto.MetricSample, *bool) {
	return nil, nil, nil
}
func (d visualDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	sessions, ok := d.sessions[id]
	return append(dst, sessions...), ok
}
func (d visualDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	sessions, ok := d.sessions[id]
	if !ok {
		return nil, false
	}
	out := make([]proto.Session, 0, len(sessions))
	for i := range sessions {
		if keep(&sessions[i]) {
			out = append(out, sessions[i])
		}
	}
	return out, true
}
func (visualDevices) Watched(string, string) bool       { return false }
func (visualDevices) ConnectedAt(string) time.Time      { return time.Now() }
func (visualDevices) Usage() assistantwire.UsageSummary { return assistantwire.UsageSummary{} }
func (visualDevices) CapacitySnapshot(context.Context) proto.CapacitySnapshot {
	return proto.CapacitySnapshot{}
}
func (visualDevices) UsageAccounts(context.Context) []proto.UsageAccount   { return nil }
func (visualDevices) UsageGatewayAccounts() proto.GatewayAccounts          { return proto.GatewayAccounts{} }
func (visualDevices) UsageGatewaySourceForURL(string) (string, bool)       { return "", false }
func (visualDevices) GatewayRetryAt(string, string, time.Time) time.Time   { return time.Time{} }
func (visualDevices) Follow(context.Context, string, string, bool) error   { return nil }
func (visualDevices) SetAttention(link.Attention)                          {}
func (visualDevices) LinkRang(context.Context, string, time.Duration) bool { return false }
func (visualDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}
func (visualDevices) HeldRetry(context.Context, string, string) (bool, error)  { return false, nil }
func (visualDevices) HeldDelete(context.Context, string, string) (bool, error) { return false, nil }
func (visualDevices) AgentTransfer(context.Context, devices.AgentTransfer) (devices.AgentTransferResult, error) {
	return devices.AgentTransferResult{}, nil
}

func toolInList(tools []proto.Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func agentMCPCall(t *testing.T, service *assistant.Service, session, name string, args map[string]any) proto.ToolResult {
	t.Helper()
	params, err := json.Marshal(map[string]any{"session_id": session, "assistant": false, "guest": false, "name": name, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	out, handled, err := service.NodeRequest(context.Background(), "visual-machine", "mcp.call", params)
	if err != nil || !handled {
		t.Fatalf("Agent mcp.call: handled=%v, err=%v", handled, err)
	}
	return out.(proto.ToolResult)
}
