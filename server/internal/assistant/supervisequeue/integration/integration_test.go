package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/keptwatch"
	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const relaySettingKey = "assistant.relay"

// backlogStore is an in-memory assistant.Store + todoStore + supervisionStore,
// allowing realistic end-to-end assistant.Service tests without adding test lines to the root assistant package.
type backlogStore struct {
	mu          sync.Mutex
	settings    map[string][]byte
	revs        map[string]int64
	todos       []db.TodoRow
	supervision []db.TodoSupervisionRow

	useLaterStore bool
	nextLaterID   int64
	laterItems    map[int64]db.RelayLaterRow
	laterSends    map[string]db.RelayLaterSendRow
	settleCalls   int
}

func newBacklogStore(useLaterStore bool) *backlogStore {
	return &backlogStore{
		settings:      map[string][]byte{},
		revs:          map[string]int64{},
		useLaterStore: useLaterStore,
		laterItems:    map[int64]db.RelayLaterRow{},
		laterSends:    map[string]db.RelayLaterSendRow{},
	}
}

func (s *backlogStore) seedSetting(key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[key] = raw
	s.revs[key]++
}

func (s *backlogStore) rawSetting(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.settings[key])
}

func (s *backlogStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.settings[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (s *backlogStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[key] = raw
	s.revs[key]++
	return nil
}

func (s *backlogStore) SettingWithRevision(_ context.Context, key string, out any) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.settings[key]
	if !ok {
		return 0, false, nil
	}
	return s.revs[key], true, json.Unmarshal(raw, out)
}

func (s *backlogStore) CompareSettingRevision(_ context.Context, key string, expectedRev int64, v any) (int64, bool, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revs[key] != expectedRev {
		return 0, false, nil
	}
	s.revs[key]++
	s.settings[key] = raw
	return s.revs[key], true, nil
}

func (s *backlogStore) ListTodos(context.Context) ([]db.TodoRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.todos), nil
}

func (s *backlogStore) ListAllTodoSpaces(context.Context) ([]db.TodoSpaceRow, error) { return nil, nil }
func (s *backlogStore) ListAllTodoAgents(context.Context) ([]db.TodoAgentRow, error) { return nil, nil }
func (s *backlogStore) ListTodoSupervision(context.Context) ([]db.TodoSupervisionRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.supervision), nil
}
func (s *backlogStore) ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error) {
	return nil, nil
}
func (s *backlogStore) PutTodoSupervision(context.Context, db.TodoSupervisionRow) error { return nil }
func (s *backlogStore) ReviewTodo(context.Context, string, string, bool, time.Time, *db.TodoSupervisionRow, *db.FeedRow, db.TodoReviewGuard, func() error) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *backlogStore) LinkTodoReviewer(context.Context, string, string, string, string, string, string, string, time.Time) error {
	return nil
}
func (s *backlogStore) CreateTodo(context.Context, db.TodoRow) error { return nil }
func (s *backlogStore) UpdateTodo(context.Context, string, *string, *string, *bool, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) EditTodo(context.Context, string, db.TodoEdit, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) SeeTodo(context.Context, string, *time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) AutoSeeTodo(context.Context, string, time.Time, *time.Time, time.Time) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *backlogStore) RestoreTodo(context.Context, string, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) SetTodoSomeday(context.Context, string, *time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) ClaimTodoReminder(context.Context, string, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (s *backlogStore) RetitleTodo(context.Context, string, string, string, time.Time) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *backlogStore) FailTodo(context.Context, string, string, time.Time, ...*db.TodoRun) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) AutoDoneTodo(context.Context, string, string, time.Time, time.Time, func() error, ...*db.TodoRun) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *backlogStore) RetryTodo(context.Context, string, time.Time, ...time.Time) (*db.TodoRow, *db.TodoRun, error) {
	return nil, nil, nil
}
func (s *backlogStore) DeleteTodo(context.Context, string) error { return nil }
func (s *backlogStore) LinkTodoSpace(context.Context, string, string, string, time.Time, db.KeptLinks) (string, error) {
	return "", nil
}
func (s *backlogStore) UnlinkTodoSpace(context.Context, string, string, string, db.KeptLinks) error {
	return nil
}
func (s *backlogStore) RenameTodoSpace(context.Context, string, string, string, db.KeptLinks) (bool, error) {
	return false, nil
}
func (s *backlogStore) LinkTodoAgentWithSource(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error) {
	return nil, nil
}
func (s *backlogStore) LinkTodoAgentOfDoneTask(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error) {
	return nil, nil
}
func (s *backlogStore) AutoLinkUnlinkedTodoAgent(context.Context, string, string, string, string, string, string, string, string, string, time.Time, *db.TodoRun) (bool, []string, error) {
	return false, nil, nil
}
func (s *backlogStore) UnlinkTodoAgent(context.Context, string, string, string) error { return nil }
func (s *backlogStore) UpdateTodoAgentSnapshot(context.Context, string, string, string, string) error {
	return nil
}
func (s *backlogStore) InsertTodoDecision(context.Context, db.TodoDecisionRow) (bool, error) {
	return false, nil
}
func (s *backlogStore) CommitTodoAnswer(context.Context, string, []db.TodoDecisionRow, map[string]any, time.Time) (*db.TodoRow, []db.TodoDecisionRow, error) {
	return nil, nil, nil
}
func (s *backlogStore) SetTodoDecisionSupersedes(context.Context, string, string, string, time.Time) (*db.TodoDecisionRow, error) {
	return nil, nil
}
func (s *backlogStore) ReportConcern(context.Context, db.TodoDecisionRow, string) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *backlogStore) ListTodoThreads(context.Context) (map[string]db.TodoThread, error) {
	return nil, nil
}
func (s *backlogStore) SetTodoThread(context.Context, string, db.TodoThread, time.Time) error {
	return nil
}
func (s *backlogStore) ClearTodoThread(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (s *backlogStore) SetTodoExternalRun(context.Context, string, assistantwire.TodoExternalRun, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) CompareAndSetTodoExternalRun(context.Context, string, db.TodoExternalRunReview, time.Time, *db.TodoExternalRunFollowUp) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) GetTodo(context.Context, string) (*db.TodoRow, error) { return nil, nil }
func (s *backlogStore) ClearTodoExternalRun(context.Context, string, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *backlogStore) ListTodoSources(context.Context) (map[string]db.TodoSource, error) {
	return nil, nil
}
func (s *backlogStore) SetTodoSource(context.Context, string, db.TodoSource) error { return nil }
func (s *backlogStore) StopTodoSourceReport(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (s *backlogStore) PlanTodoSourceReport(context.Context, string, string, time.Time, bool, *time.Time) (bool, error) {
	return false, nil
}
func (s *backlogStore) ClaimTodoSourceReport(context.Context, string, time.Time, int) (int, string, bool, bool, error) {
	return 0, "", false, false, nil
}
func (s *backlogStore) ReleaseTodoSourceReport(context.Context, string) error { return nil }
func (s *backlogStore) ClearTodoSourcePlan(context.Context, string) (bool, error) {
	return false, nil
}
func (s *backlogStore) PutPlacement(context.Context, db.PlacementRow) error       { return nil }
func (s *backlogStore) PutModelRouting(context.Context, db.ModelRoutingRow) error { return nil }
func (s *backlogStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error      { return nil }
func (s *backlogStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, db.ErrTaskPlanNotFound
}
func (s *backlogStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *backlogStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) { return nil, nil }
func (s *backlogStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, nil
}
func (s *backlogStore) AppendFeed(context.Context, db.FeedRow) error { return nil }
func (s *backlogStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *backlogStore) FeedItem(context.Context, string) (*db.FeedRow, error) { return nil, nil }
func (s *backlogStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *backlogStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, nil
}

// keptwatch.LaterStore methods (only active on backlogLaterStore wrapper so legacy fallback can also be tested).
type backlogLaterStore struct {
	*backlogStore
}

func (s *backlogLaterStore) LoadRelayLater(context.Context) ([]db.RelayLaterRow, []db.RelayLaterSendRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]db.RelayLaterRow, 0, len(s.laterItems))
	for _, r := range s.laterItems {
		r.Payload = slices.Clone(r.Payload)
		items = append(items, r)
	}
	slices.SortFunc(items, func(a, b db.RelayLaterRow) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	sends := make([]db.RelayLaterSendRow, 0, len(s.laterSends))
	for _, r := range s.laterSends {
		r.Payload = slices.Clone(r.Payload)
		sends = append(sends, r)
	}
	return items, sends, nil
}

func (s *backlogLaterStore) AppendRelayLater(_ context.Context, row db.RelayLaterRow, evictIDs []int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range evictIDs {
		delete(s.laterItems, id)
	}
	s.nextLaterID++
	row.ID = s.nextLaterID
	row.Payload = slices.Clone(row.Payload)
	s.laterItems[row.ID] = row
	return row.ID, nil
}

func (s *backlogLaterStore) PutRelayLaterSend(_ context.Context, row db.RelayLaterSendRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row.Payload = slices.Clone(row.Payload)
	s.laterSends[row.CarryKey] = row
	return nil
}

func (s *backlogLaterStore) SettleRelayLater(_ context.Context, _ string, deleteItemIDs []int64, dropCarryKey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settleCalls++
	for _, id := range deleteItemIDs {
		delete(s.laterItems, id)
	}
	if dropCarryKey != "" {
		delete(s.laterSends, dropCarryKey)
	}
	return nil
}

func (s *backlogLaterStore) UpdateRelayLaterItems(_ context.Context, updates []db.RelayLaterRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range updates {
		row.Payload = slices.Clone(row.Payload)
		s.laterItems[row.ID] = row
	}
	return nil
}

func (s *backlogLaterStore) DeleteRelayLaterItems(_ context.Context, deleteItemIDs []int64, dropCarryKeys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range deleteItemIDs {
		delete(s.laterItems, id)
	}
	for _, key := range dropCarryKeys {
		delete(s.laterSends, key)
	}
	return nil
}

func (s *backlogLaterStore) ImportLegacyRelayLater(_ context.Context, items []db.RelayLaterRow, sends []db.RelayLaterSendRow) ([]db.RelayLaterRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.RelayLaterRow, 0, len(items))
	for _, row := range items {
		s.nextLaterID++
		row.ID = s.nextLaterID
		row.Payload = slices.Clone(row.Payload)
		s.laterItems[row.ID] = row
		out = append(out, row)
	}
	for _, row := range sends {
		row.Payload = slices.Clone(row.Payload)
		s.laterSends[row.CarryKey] = row
	}
	return out, nil
}

var _ keptwatch.LaterStore = (*backlogLaterStore)(nil)

type recordedSend struct {
	SessionID string
	OnceID    string
	Text      string
	Source    string
}

type backlogHub struct {
	mu         sync.Mutex
	sessions   []proto.Session
	sends      []recordedSend
	transcript map[string][]proto.Item
}

func (h *backlogHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Locale:    "en",
		Assistant: assistant.Placement{MachineID: "server"},
	}, nil
}

func (h *backlogHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceSessionsList:
		h.mu.Lock()
		list := slices.Clone(h.sessions)
		h.mu.Unlock()
		return json.Marshal(map[string]any{"sessions": list})
	case assistant.DeviceSessionGet:
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, sess := range h.sessions {
			if sess.SessionID == in.SessionID {
				return json.Marshal(map[string]any{"session": sess, "ok": true})
			}
		}
		return json.Marshal(map[string]any{"ok": false})
	case assistant.DeviceSessionItems:
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		items := slices.Clone(h.transcript[in.SessionID])
		h.mu.Unlock()
		return json.Marshal(map[string]any{"items": items})
	case assistant.DeviceSessionSend, assistantwire.DeviceAssistantSend:
		var in struct {
			SessionID     string               `json:"session_id"`
			Text          string               `json:"text"`
			OnceID        string               `json:"once_id"`
			MessageSource *proto.MessageSource `json:"message_source"`
		}
		_ = json.Unmarshal(call.Params, &in)
		srcKind := ""
		if in.MessageSource != nil {
			srcKind = in.MessageSource.Kind
		}
		h.mu.Lock()
		if h.transcript == nil {
			h.transcript = map[string][]proto.Item{}
		}
		h.sends = append(h.sends, recordedSend{
			SessionID: in.SessionID,
			OnceID:    in.OnceID,
			Text:      in.Text,
			Source:    srcKind,
		})
		h.transcript[in.SessionID] = append(h.transcript[in.SessionID], proto.Item{
			Role: "user",
			Kind: proto.KindText,
			Text: in.Text,
			TS:   time.Now().UTC(),
		})
		h.mu.Unlock()
		return json.Marshal(map[string]any{"ok": true})
	}
	return json.RawMessage(`{}`), nil
}

func (*backlogHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*backlogHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*backlogHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*backlogHub) Broadcast(context.Context, assistant.Broadcast) {}
func (*backlogHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (*backlogHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*backlogHub) Tell(string, any) error                                   { return nil }

func (h *backlogHub) snapshotSends() []recordedSend {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sends)
}

func queueLenFor(st *backlogStore, conv string) int {
	raw := st.rawSetting(relaySettingKey)
	if len(raw) == 0 {
		return 0
	}
	var doc struct {
		Queue map[string][]json.RawMessage `json:"queue"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return -1
	}
	return len(doc.Queue[conv])
}

func waitQueueDrained(t *testing.T, svc *assistant.Service, st *backlogStore, hub *backlogHub, conv string, maxPasses int) {
	t.Helper()
	ctx := context.Background()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for range maxPasses {
		svc.SessionsChanged(ctx, assistant.DeviceSessions{MachineID: "server", Sessions: hub.sessions})
		deadline := time.Now().Add(2 * time.Second)
		prevLen := queueLenFor(st, conv)
		for time.Now().Before(deadline) {
			cur := queueLenFor(st, conv)
			if cur == 0 {
				<-tick.C
				<-tick.C
				return
			}
			if cur < prevLen {
				break
			}
			<-tick.C
		}
		if queueLenFor(st, conv) == 0 {
			return
		}
	}
	if rem := queueLenFor(st, conv); rem != 0 {
		t.Fatalf("queue for %s did not drain after %d passes; remaining=%d sends=%d", conv, maxPasses, rem, len(hub.snapshotSends()))
	}
}

func mustMarshalSignals(t *testing.T, sigs []map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(sigs)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func newBacklogService(st assistant.Store, sessions ...proto.Session) (*assistant.Service, *backlogHub) {
	hub := &backlogHub{sessions: sessions, transcript: map[string][]proto.Item{}}
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
	})
	return svc, hub
}

type acceptanceUnavailableStore struct{ *backlogStore }

func (s acceptanceUnavailableStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == "assistant.acceptance" {
		return false, errors.New("acceptance temporarily unavailable")
	}
	return s.backlogStore.Setting(ctx, key, out)
}

func TestStalledContextHoldsSupervisionUntilRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newBacklogStore(false)
		const id = "lead-conv"
		st.seedSetting("assistant.settings", map[string]any{"machine_id": "server", "main": id})
		st.seedSetting(relaySettingKey, map[string]any{
			"queue": map[string][]map[string]any{id: {{
				"from": "supervise", "tool": "supervise", "text": "Check progress", "at": time.Now().UTC(),
			}}},
		})
		svc, hub := newBacklogService(st, proto.Session{SessionID: id, MachineID: "server", Assistant: true,
			Status: proto.StatusIdle, TurnErrorCode: proto.TurnErrorContextStalled, TurnErrorKind: proto.TurnErrorUser})
		refresh := func() {
			svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "server", Sessions: hub.sessions})
			synctest.Wait()
		}
		refresh()
		if queueLenFor(st, id) != 1 || len(hub.snapshotSends()) != 0 {
			t.Fatal("the queued digest must wait for recovery")
		}
		hub.sessions[0].TurnErrorCode, hub.sessions[0].TurnErrorKind = "", ""
		refresh()
		if queueLenFor(st, id) != 0 || len(hub.snapshotSends()) != 1 {
			t.Fatal("the recovered conversation must receive the queued digest once")
		}
	})
}

func TestUsageLimitWithoutResetHoldsSupervisionAndRechecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newBacklogStore(false)
		const id = "lead-conv"
		st.seedSetting("assistant.settings", map[string]any{"machine_id": "server", "main": id})
		st.seedSetting(relaySettingKey, map[string]any{
			"queue": map[string][]map[string]any{id: {{
				"from": "supervise", "tool": "supervise", "text": "Check progress", "at": time.Now().UTC(),
			}}},
		})
		// Stopped on usage_limit with no parseable TurnErrorResetsAt (as set by fleet decoration).
		svc, hub := newBacklogService(st, proto.Session{
			SessionID:     id,
			MachineID:     "server",
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "⚠ Individual quota reached.",
			TurnErrorKind: proto.TurnErrorUsageLimit,
		})
		svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "server", Sessions: hub.sessions})
		synctest.Wait()
		if queueLenFor(st, id) != 1 || len(hub.snapshotSends()) != 0 {
			t.Fatalf("usage_limit without reset should hold supervision: queue=%d sends=%d",
				queueLenFor(st, id), len(hub.snapshotSends()))
		}

		// Recovery without a new SessionsChanged event must still deliver once the bounded re-check timer fires.
		hub.mu.Lock()
		hub.sessions[0].TurnError = ""
		hub.sessions[0].TurnErrorKind = ""
		hub.mu.Unlock()
		<-time.After(supervisequeue.UsageLimitUnknownRecheck - time.Second)
		synctest.Wait()
		if queueLenFor(st, id) != 1 || len(hub.snapshotSends()) != 0 {
			t.Fatalf("supervision drained before bounded re-check wait elapsed: queue=%d sends=%d",
				queueLenFor(st, id), len(hub.snapshotSends()))
		}
		<-time.After(time.Second)
		synctest.Wait()
		if queueLenFor(st, id) != 0 || len(hub.snapshotSends()) != 1 {
			t.Fatalf("supervision was not delivered after bounded re-check wait: queue=%d sends=%d",
				queueLenFor(st, id), len(hub.snapshotSends()))
		}
	})
}

func TestServiceBacklogRetryingSiblingDoesNotHoldValidHead(t *testing.T) {
	now := time.Now().UTC()
	st := newBacklogStore(false)
	st.seedSetting("assistant.settings", map[string]any{"machine_id": "server", "main": "main-conv", "auto_supervision_mode": "all"})
	st.todos = []db.TodoRow{
		{ID: "todo_ready", Title: "Ready for review", CreatedAt: now, UpdatedAt: now},
		{ID: "todo_retry", Title: "Needs revalidation", CreatedAt: now, UpdatedAt: now},
	}
	st.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_ready", Supervisor: "main-conv", State: "pending_review", UpdatedAt: now},
		{TodoID: "todo_retry", Supervisor: "main-conv", UpdatedAt: now},
	}
	queue := []map[string]any{
		{"tool": "supervise", "text": "valid head", "urgent": true, "at": now, "queued_at": now,
			"signals": mustMarshalSignals(t, []map[string]any{{"Todo": "todo_ready", "Kind": "review", "Key": "review", "At": now}})},
		{"tool": "conversation_send", "from": "peer-conv", "from_title": "Peer", "text": "queued peer message", "at": now, "queued_at": now},
		{"tool": "supervise", "text": "retrying sibling", "at": now, "queued_at": now,
			"signals": mustMarshalSignals(t, []map[string]any{{"Todo": "todo_retry", "Kind": "all_stopped", "Key": "all-stopped", "At": now}})},
	}
	st.seedSetting(relaySettingKey, map[string]any{"queue": map[string][]map[string]any{"main-conv": queue}})
	main := proto.Session{SessionID: "main-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(acceptanceUnavailableStore{st}, main)
	for _, want := range []int{2, 1} {
		svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "server", Sessions: []proto.Session{main}})
		deadline := time.NewTimer(2 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		for queueLenFor(st, "main-conv") > want {
			select {
			case <-tick.C:
			case <-deadline.C:
				tick.Stop()
				t.Fatalf("idle queue did not reach %d items, recorded %d sends", want, len(hub.snapshotSends()))
			}
		}
		tick.Stop()
		deadline.Stop()
	}
	sends := hub.snapshotSends()
	if len(sends) != 2 || sends[0].Source != proto.SourceSupervision || !strings.Contains(sends[0].Text, "Ready for review") ||
		sends[1].Source != proto.SourceConversation || !strings.Contains(sends[1].Text, "queued peer message") {
		t.Fatalf("expected the valid supervision head then the peer relay, got %+v", sends)
	}
	if queueLenFor(st, "main-conv") != 1 || !strings.Contains(string(st.rawSetting(relaySettingKey)), "retrying sibling") {
		t.Fatal("the unvalidated sibling must remain in the durable queue")
	}
}

func TestAgedSupervisionRecheckDoesNotStarvePeer(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-10 * time.Minute)
	st := newBacklogStore(false)
	st.seedSetting("assistant", map[string]any{"machine_id": "server", "main": "main-conv"})
	st.todos = []db.TodoRow{{ID: "todo_retry", Title: "Needs revalidation", CreatedAt: old, UpdatedAt: old}}
	st.supervision = []db.TodoSupervisionRow{{TodoID: "todo_retry", Supervisor: "main-conv", UpdatedAt: old}}
	st.seedSetting(relaySettingKey, map[string]any{"queue": map[string][]map[string]any{"main-conv": {
		{"tool": "supervise", "text": "retrying aged head", "at": old, "queued_at": old,
			"signals": mustMarshalSignals(t, []map[string]any{{"Todo": "todo_retry", "Kind": "all_stopped", "Key": "all-stopped", "At": old}})},
		{"tool": "conversation_send", "from": "peer-conv", "text": "peer behind aged head", "at": now, "queued_at": now},
	}}})
	main := proto.Session{SessionID: "main-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(acceptanceUnavailableStore{st}, main)
	svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "server", Sessions: []proto.Session{main}})
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for queueLenFor(st, "main-conv") != 1 {
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("aged recheck blocked an eligible peer relay")
		}
	}
	sends := hub.snapshotSends()
	if len(sends) != 1 || sends[0].Source != proto.SourceConversation || !strings.Contains(sends[0].Text, "peer behind aged head") {
		t.Fatalf("expected one peer delivery, got %+v", sends)
	}
	if !strings.Contains(string(st.rawSetting(relaySettingKey)), "retrying aged head") {
		t.Fatal("the unvalidated supervision digest was not preserved")
	}
}

func TestServiceBacklogHundredDuplicatesAndNonSupervisionPreserved(t *testing.T) {
	now := time.Now().UTC()
	doneAt := now.Add(-15 * time.Minute)

	st := newBacklogStore(false)
	st.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	st.todos = []db.TodoRow{
		{ID: "todo_open_stall", Title: "Open Stalled Task", CreatedAt: now.Add(-4 * time.Hour), UpdatedAt: now},
		{ID: "todo_now_review", Title: "Ready For Review Task", CreatedAt: now.Add(-4 * time.Hour), UpdatedAt: now},
		{ID: "todo_closed", Title: "Accepted Closed Task", DoneAt: &doneAt, DoneBy: db.DoneByReview, CreatedAt: now.Add(-4 * time.Hour), UpdatedAt: now},
		{ID: "todo_cancelled", Title: "Cancelled Obsolete Task", DoneAt: &doneAt, DoneBy: db.DoneByCancelled, CreatedAt: now.Add(-4 * time.Hour), UpdatedAt: now},
	}
	st.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_open_stall", Supervisor: "lead-conv", State: "", UpdatedAt: now},
		{TodoID: "todo_now_review", Supervisor: "lead-conv", State: "pending_review", UpdatedAt: now},
		{TodoID: "todo_closed", Supervisor: "lead-conv", State: "accepted", UpdatedAt: now},
		{TodoID: "todo_cancelled", Supervisor: "lead-conv", State: "", UpdatedAt: now},
	}

	// Build a 103-item backlog accumulated while lead-conv was blocked for hours:
	// - 100 untried supervision messages (repeated stalled/idle/closed/cancelled + final review)
	// - 3 interleaved non-supervision messages (ask_answer, notice, conversation_send) that MUST NEVER be merged or dropped.
	var queue []map[string]any
	for i := range 99 {
		ts := now.Add(-3*time.Hour + time.Duration(i)*time.Minute)
		sigs := []map[string]any{
			{
				"Todo":    "todo_open_stall",
				"Kind":    "stalled",
				"Key":     fmt.Sprintf("stall-%03d", i),
				"Detail":  fmt.Sprintf("stall-snapshot-%03d", i),
				"Minutes": 20 + i,
				"At":      ts,
			},
			{
				"Todo":   "todo_now_review",
				"Kind":   "idle",
				"Key":    fmt.Sprintf("idle-%03d", i),
				"Detail": fmt.Sprintf("stale-idle-%03d", i),
				"At":     ts,
			},
			{
				"Todo":   "todo_closed",
				"Kind":   "stalled",
				"Key":    fmt.Sprintf("closed-%03d", i),
				"Detail": "closed-task-noise",
				"At":     ts,
			},
			{
				"Todo":   "todo_cancelled",
				"Kind":   "stalled",
				"Key":    fmt.Sprintf("cancelled-%03d", i),
				"Detail": "cancelled-task-noise",
				"At":     ts,
			},
		}
		queue = append(queue, map[string]any{
			"from":       "supervise",
			"from_title": "Supervise",
			"tool":       "supervise",
			"text":       fmt.Sprintf("queued supervision #%d", i),
			"signals":    mustMarshalSignals(t, sigs),
			"at":         ts,
			"queued_at":  ts,
			"depth":      i + 1,
		})
		if i == 10 {
			queue = append(queue, map[string]any{
				"from":       "peer-conv",
				"from_title": "Peer Conversation",
				"tool":       "conversation_send",
				"text":       "PEER_MESSAGE_MUST_SURVIVE_INTACT",
				"at":         ts.Add(5 * time.Second),
				"queued_at":  ts.Add(5 * time.Second),
			})
		}
		if i == 40 {
			queue = append(queue, map[string]any{
				"from":       "owner-card",
				"from_title": "Owner Answer",
				"tool":       "ask_answer",
				"owner":      true,
				"text":       "OWNER_CARD_ANSWER_MUST_SURVIVE",
				"at":         ts.Add(5 * time.Second),
				"queued_at":  ts.Add(5 * time.Second),
			})
		}
		if i == 70 {
			queue = append(queue, map[string]any{
				"from":       "todo_open_stall",
				"from_title": "Task Notice",
				"tool":       "task_notice",
				"state":      "done",
				"text":       "TASK_NOTICE_MUST_SURVIVE",
				"at":         ts.Add(5 * time.Second),
				"queued_at":  ts.Add(5 * time.Second),
			})
		}
	}
	// 100th supervision message carries the newest stall snapshot + superseding review for todo_now_review.
	finalTS := now.Add(-2 * time.Minute)
	queue = append(queue, map[string]any{
		"from":       "supervise",
		"from_title": "Supervise",
		"tool":       "supervise",
		"text":       "final queued supervision",
		"signals": mustMarshalSignals(t, []map[string]any{
			{
				"Todo":    "todo_open_stall",
				"Kind":    "stalled",
				"Key":     "stall-final",
				"Detail":  "stall-snapshot-FINAL",
				"Minutes": 140,
				"At":      finalTS,
			},
			{
				"Todo":   "todo_now_review",
				"Kind":   "review",
				"Key":    "review-final",
				"Detail": "review-ready-FINAL",
				"At":     finalTS,
			},
		}),
		"at":        finalTS,
		"queued_at": finalTS,
		"depth":     103,
	})
	st.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{
			"lead-conv": queue,
		},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Supervisor"}
	main := proto.Session{SessionID: "main-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Main"}
	svc, hub := newBacklogService(st, main, lead)

	// Drain all queued messages (expected: 3 non-supervision + ONLY 1 compacted supervision = 4 total deliveries).
	waitQueueDrained(t, svc, st, hub, "lead-conv", 10)

	sends := hub.snapshotSends()
	var supSends []recordedSend
	sawPeer, sawOwnerAnswer, sawNotice := false, false, false
	for _, s := range sends {
		if s.SessionID != "lead-conv" {
			continue
		}
		if s.Source == proto.SourceSupervision {
			supSends = append(supSends, s)
		}
		if strings.Contains(s.Text, "PEER_MESSAGE_MUST_SURVIVE_INTACT") {
			sawPeer = true
		}
		if strings.Contains(s.Text, "OWNER_CARD_ANSWER_MUST_SURVIVE") {
			sawOwnerAnswer = true
		}
		if strings.Contains(s.Text, "TASK_NOTICE_MUST_SURVIVE") {
			sawNotice = true
		}
	}
	if len(supSends) != 1 {
		t.Fatalf("expected 100 queued supervision digests to collapse into exactly 1 wake, got %d wakes (total sends=%d)", len(supSends), len(sends))
	}
	body := supSends[0].Text
	if !strings.Contains(body, "stall-snapshot-FINAL") {
		t.Fatalf("compacted supervision wake missing latest stall snapshot:\n%s", body)
	}
	if strings.Contains(body, "stall-snapshot-000") || strings.Contains(body, "stall-snapshot-050") {
		t.Fatalf("compacted supervision wake leaked older duplicate stall snapshot:\n%s", body)
	}
	if !strings.Contains(body, "Ready For Review Task") || strings.Contains(body, "stale-idle-") {
		t.Fatalf("compacted supervision wake did not keep review and prune superseded idle:\n%s", body)
	}
	if strings.Contains(body, "Accepted Closed Task") || strings.Contains(body, "Cancelled Obsolete Task") {
		t.Fatalf("compacted supervision wake leaked closed/cancelled to-dos:\n%s", body)
	}
	if !sawPeer || !sawOwnerAnswer || !sawNotice {
		t.Fatalf("non-supervision messages must never be dropped: peer=%v ownerAnswer=%v notice=%v", sawPeer, sawOwnerAnswer, sawNotice)
	}
}

func TestServiceBacklogAllStalePrunedZeroWakes(t *testing.T) {
	now := time.Now().UTC()
	doneAt := now.Add(-10 * time.Minute)
	st := newBacklogStore(false)
	st.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	st.todos = []db.TodoRow{
		{ID: "todo_done", Title: "Done Task", DoneAt: &doneAt, DoneBy: db.DoneByReview, CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
	}
	st.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_done", Supervisor: "lead-conv", State: "accepted", UpdatedAt: now},
	}

	var queue []map[string]any
	for i := range 60 {
		ts := now.Add(-2*time.Hour + time.Duration(i)*time.Minute)
		queue = append(queue, map[string]any{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": fmt.Sprintf("stale #%d", i),
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_done", "Kind": "stalled", "Key": fmt.Sprintf("k-%d", i), "Detail": "stale", "At": ts},
			}),
			"at": ts, "queued_at": ts,
		})
	}
	queue = append(queue, map[string]any{
		"from": "peer-conv", "from_title": "Peer", "tool": "conversation_send",
		"text": "AFTER_STALE_PEER_MSG", "at": now.Add(-time.Minute), "queued_at": now.Add(-time.Minute),
	})
	st.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{"lead-conv": queue},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(st, lead)
	waitQueueDrained(t, svc, st, hub, "lead-conv", 5)

	sends := hub.snapshotSends()
	if len(sends) != 1 || sends[0].Source == proto.SourceSupervision || !strings.Contains(sends[0].Text, "AFTER_STALE_PEER_MSG") {
		t.Fatalf("expected 0 supervision wakes and 1 peer send, got %+v", sends)
	}
}

func TestServiceBacklogUnresolvedHeadUntouchedThenTrailingCompacts(t *testing.T) {
	now := time.Now().UTC()
	st := newBacklogStore(false)
	st.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	st.todos = []db.TodoRow{
		{ID: "todo_live", Title: "Live Task", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
	}
	st.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_live", Supervisor: "lead-conv", State: "", UpdatedAt: now},
	}

	headTried := now.Add(-20 * time.Minute)
	queue := []map[string]any{
		{
			"once_id":    "relay-head-in-doubt",
			"from":       "supervise",
			"from_title": "Supervise",
			"tool":       "supervise",
			"text":       "ORIGINAL_HEAD_IN_DOUBT",
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_live", "Kind": "stalled", "Key": "k-head", "Detail": "head-detail", "At": headTried},
			}),
			"at":         headTried,
			"queued_at":  headTried,
			"tried_at":   headTried,
			"doubted_at": headTried,
		},
	}
	for i := range 30 {
		ts := now.Add(-15*time.Minute + time.Duration(i)*20*time.Second)
		queue = append(queue, map[string]any{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": fmt.Sprintf("trailing #%d", i),
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_live", "Kind": "stalled", "Key": fmt.Sprintf("k-%02d", i), "Detail": fmt.Sprintf("trailing-detail-%02d", i), "At": ts},
			}),
			"at": ts, "queued_at": ts,
		})
	}
	st.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{"lead-conv": queue},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(st, lead)
	// Simulate that the in-doubt head had already landed in the transcript so lookForRelay confirms and retires it.
	hub.mu.Lock()
	hub.transcript["lead-conv"] = []proto.Item{
		{
			Role: "user",
			Kind: proto.KindText,
			Text: prompts.RelayMessageText("ORIGINAL_HEAD_IN_DOUBT", &proto.MessageSource{Kind: proto.SourceSupervision}, "relay-head-in-doubt"),
			TS:   headTried.Add(2 * time.Second),
		},
	}
	hub.mu.Unlock()

	waitQueueDrained(t, svc, st, hub, "lead-conv", 6)

	sends := hub.snapshotSends()
	if len(sends) != 1 {
		t.Fatalf("expected unresolved head to confirm silently and 30 trailing untried digests to compact into 1 wake, got %d sends", len(sends))
	}
	if !strings.Contains(sends[0].Text, "trailing-detail-29") || strings.Contains(sends[0].Text, "trailing-detail-00") {
		t.Fatalf("expected latest trailing snapshot 29 only, got:\n%s", sends[0].Text)
	}
}

func TestServiceBacklogCompatibleWithDedicatedLaterStore(t *testing.T) {
	now := time.Now().UTC()
	baseStore := newBacklogStore(true)
	ls := &backlogLaterStore{backlogStore: baseStore}
	baseStore.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	baseStore.todos = []db.TodoRow{
		{ID: "todo_live", Title: "Dedicated Store Task", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
	}
	baseStore.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_live", Supervisor: "lead-conv", State: "", UpdatedAt: now},
	}

	var queue []map[string]any
	for i := range 40 {
		ts := now.Add(-time.Hour + time.Duration(i)*time.Minute)
		queue = append(queue, map[string]any{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": fmt.Sprintf("sup #%d", i),
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_live", "Kind": "stalled", "Key": fmt.Sprintf("k-%02d", i), "Detail": fmt.Sprintf("detail-%02d", i), "At": ts},
			}),
			"at": ts, "queued_at": ts,
		})
	}
	baseStore.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{"lead-conv": queue},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Supervisor"}
	svc, hub := newBacklogService(ls, lead)

	// Enqueue a quiet note via the #22993 dedicated assistant_relay_later path.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/lead-conv/quiet-messages",
		strings.NewReader(`{"text":"QUIET_NOTE_IN_DEDICATED_TABLE","from_title":"CI","idempotency_key":"q-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post quiet-messages: status=%d body=%s", rec.Code, rec.Body.String())
	}

	waitQueueDrained(t, svc, baseStore, hub, "lead-conv", 6)

	sends := hub.snapshotSends()
	if len(sends) != 1 {
		t.Fatalf("expected 40 duplicate supervision entries to compact into 1 wake with dedicated LaterStore, got %d", len(sends))
	}
	if !strings.Contains(sends[0].Text, "detail-39") || !strings.Contains(sends[0].Text, "QUIET_NOTE_IN_DEDICATED_TABLE") {
		t.Fatalf("compacted wake missing latest supervision detail or quiet note:\n%s", sends[0].Text)
	}
	baseStore.mu.Lock()
	settleCalls, remLater := baseStore.settleCalls, len(baseStore.laterItems)
	baseStore.mu.Unlock()
	if settleCalls == 0 || remLater != 0 {
		t.Fatalf("dedicated LaterStore should have settled carried quiet note: settleCalls=%d remLater=%d", settleCalls, remLater)
	}
	var after map[string]any
	if err := json.Unmarshal(baseStore.rawSetting(relaySettingKey), &after); err != nil {
		t.Fatal(err)
	}
	if _, hasLater := after["later"]; hasLater {
		t.Fatal("settings['assistant.relay'] must not re-introduce legacy later key under dedicated LaterStore")
	}
	if _, hasLaterSends := after["later_sends"]; hasLaterSends {
		t.Fatal("settings['assistant.relay'] must not re-introduce legacy later_sends key under dedicated LaterStore")
	}
}

func TestServiceBacklogConcurrentDrainRaceSafe(t *testing.T) {
	now := time.Now().UTC()
	baseStore := newBacklogStore(true)
	ls := &backlogLaterStore{backlogStore: baseStore}
	baseStore.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	baseStore.todos = []db.TodoRow{
		{ID: "todo_race", Title: "Concurrent Race Task", CreatedAt: now.Add(-time.Hour), UpdatedAt: now},
	}
	baseStore.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_race", Supervisor: "lead-conv", State: "", UpdatedAt: now},
	}
	var queue []map[string]any
	for i := range 25 {
		ts := now.Add(-30*time.Minute + time.Duration(i)*time.Minute)
		queue = append(queue, map[string]any{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": fmt.Sprintf("race #%d", i),
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_race", "Kind": "stalled", "Key": fmt.Sprintf("k-%02d", i), "Detail": fmt.Sprintf("race-detail-%02d", i), "At": ts},
			}),
			"at": ts, "queued_at": ts,
		})
	}
	baseStore.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{"lead-conv": queue},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(ls, lead)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.SessionsChanged(context.Background(), assistant.DeviceSessions{
				MachineID: "server",
				Sessions:  []proto.Session{lead},
			})
		}()
	}
	wg.Wait()
	waitQueueDrained(t, svc, baseStore, hub, "lead-conv", 6)

	sends := hub.snapshotSends()
	if len(sends) != 1 || !strings.Contains(sends[0].Text, "race-detail-24") {
		t.Fatalf("expected exactly 1 wake with latest race-detail-24 under concurrent drains, got %d sends", len(sends))
	}
}

func TestServiceBacklogFrontLockedUrgentPromotionKeepsNewest(t *testing.T) {
	now := time.Now().UTC()
	st := newBacklogStore(false)
	st.seedSetting("assistant.settings", map[string]any{
		"machine_id":            "server",
		"main":                  "main-conv",
		"auto_supervision_mode": "all",
	})
	st.todos = []db.TodoRow{
		{ID: "todo_a", Title: "Priority Order Task", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
	}
	st.supervision = []db.TodoSupervisionRow{
		{TodoID: "todo_a", Supervisor: "lead-conv", State: "", UpdatedAt: now},
	}

	// Queue order: T1 (non-urgent, older) -> T2 (urgent, promoted to head by pickLocked/frontLocked) -> T3 (non-urgent, newest).
	// All timestamps within 2m so relayRankMaxWait does not override urgent promotion.
	t1 := now.Add(-2 * time.Minute)
	t2 := now.Add(-90 * time.Second)
	t3 := now.Add(-30 * time.Second)
	queue := []map[string]any{
		{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": "t1", "at": t1, "queued_at": t1, "depth": 1,
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_a", "Kind": "stalled", "Key": "k1", "Detail": "STALL_T1_OLD", "Minutes": 20, "At": t1},
			}),
		},
		{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": "t2-urgent", "urgent": true, "at": t2, "queued_at": t2, "decision_at": t2, "depth": 2,
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_a", "Kind": "stalled", "Key": "k2", "Detail": "STALL_T2_MID", "Minutes": 25, "At": t2},
				{"Todo": "todo_a", "Kind": "report", "Report": "blocked", "Key": "blk", "Detail": "BLOCKED_DECISION_T2", "At": t2},
			}),
		},
		{
			"from": "supervise", "from_title": "Supervise", "tool": "supervise",
			"text": "t3-newest", "at": t3, "queued_at": t3, "depth": 3,
			"signals": mustMarshalSignals(t, []map[string]any{
				{"Todo": "todo_a", "Kind": "stalled", "Key": "k3", "Detail": "STALL_T3_NEWEST", "Minutes": 35, "At": t3},
			}),
		},
	}
	st.seedSetting(relaySettingKey, map[string]any{
		"queue": map[string][]map[string]any{"lead-conv": queue},
	})

	lead := proto.Session{SessionID: "lead-conv", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	svc, hub := newBacklogService(st, lead)
	waitQueueDrained(t, svc, st, hub, "lead-conv", 5)

	sends := hub.snapshotSends()
	if len(sends) != 1 {
		t.Fatalf("expected 1 compacted supervision wake, got %d", len(sends))
	}
	body := sends[0].Text
	if !strings.Contains(body, "STALL_T3_NEWEST") || !strings.Contains(body, "BLOCKED_DECISION_T2") {
		t.Fatalf("expected newest T3 stall and T2 blocked decision to survive:\n%s", body)
	}
	if strings.Contains(body, "STALL_T1_OLD") || strings.Contains(body, "STALL_T2_MID") {
		t.Fatalf("older stall snapshot leaked after urgent frontLocked promotion:\n%s", body)
	}
}
