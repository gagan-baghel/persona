package integration_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/proto"
)

type evidenceStore struct {
	*integrationStore
	mu              sync.Mutex
	supPuts         []db.TodoSupervisionRow
	committedImages map[string]db.DecisionImage
}

func (s *evidenceStore) PutTodoSupervision(_ context.Context, row db.TodoSupervisionRow) error {
	s.mu.Lock()
	s.supPuts = append(s.supPuts, row)
	s.supRows = append(s.supRows, row)
	s.mu.Unlock()
	return nil
}

// DecisionImageContent lets the HTTP image endpoint read committed bytes without a real Postgres.
func (s *evidenceStore) DecisionImageContent(_ context.Context, todoID, askKey string, position int) (db.DecisionImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, im := range s.committedImages {
		if im.TodoID == todoID && im.AskKey == askKey && im.Position == position {
			return im, nil
		}
	}
	return db.DecisionImage{}, db.ErrTodoImageNotFound
}

func (s *evidenceStore) puts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.supPuts)
}

type evidenceHub struct {
	*stubHub
	mu        sync.Mutex
	posts     int
	uploads   int
	node      func(method string, params json.RawMessage) (json.RawMessage, error)
	turnItems []proto.Item
}

func (h *evidenceHub) AppCall(_ context.Context, p assistant.AppCall) (json.RawMessage, error) {
	switch p.Method {
	case assistant.FeishuStatusGet:
		return json.Marshal(map[string]any{"ready": true, "enabled": true,
			"features": map[string]any{"reports": true, "cards": true}})
	case assistant.FeishuUploadImage:
		h.mu.Lock()
		h.uploads++
		h.mu.Unlock()
		return json.Marshal(map[string]any{"image_key": "img_v3_evidence_fixture_01"})
	case assistant.FeishuPost:
		h.mu.Lock()
		h.posts++
		h.mu.Unlock()
		return json.Marshal(map[string]any{"message_id": "om_evidence_new"})
	default:
		return json.Marshal(map[string]any{})
	}
}

func (h *evidenceHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == "file.chunk" && h.node != nil {
		return h.node(p.Method, p.Params)
	}
	switch p.Method {
	case assistantwire.DeviceSessionItems:
		items := h.turnItems
		if items == nil {
			items = []proto.Item{}
		}
		return json.Marshal(map[string]any{"items": items})
	case assistantwire.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": []proto.Session{}})
	default:
		return json.Marshal(map[string]any{})
	}
}

func (h *evidenceHub) counts() (posts, uploads int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.posts, h.uploads
}

type evidenceFixture struct {
	svc   *assistant.Service
	store *evidenceStore
	hub   *evidenceHub
	now   time.Time
}

func newEvidenceFixture(t *testing.T, agents []db.TodoAgentRow, scratch string) *evidenceFixture {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	mem := &platformtest.MemStore{}
	if err := mem.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: "conv1"}); err != nil {
		t.Fatal(err)
	}
	oldAsk, _ := json.Marshal(map[string]any{"todo_evidence": map[string]any{
		"message_id": "om_old_card", "messages": []string{"om_old_card"},
		"asked_at":   now.Add(-time.Minute).Format(time.RFC3339Nano),
		"conclusion": true, "outcome": "decide", "headline": "Old card", "reason": "Old card",
		"why_owner": "irreversible", "recommend": "Hold",
		"options": []map[string]any{{"label": "Hold", "leads_to": "Waits."}},
	}})
	mem.SetRaw("assistant.acceptance", oldAsk)
	st := &evidenceStore{integrationStore: &integrationStore{
		MemStore: mem,
		todoRows: []db.TodoRow{{ID: "todo_evidence", Title: "Inspect evidence", Origin: "conv1",
			CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute)}},
		agentRows: agents,
		supRows: []db.TodoSupervisionRow{{TodoID: "todo_evidence", Supervisor: "conv1", State: "needs_user",
			UpdatedAt: now.Add(-time.Minute), Reviews: json.RawMessage(`[{"at":"` +
				now.Add(-time.Minute).Format(time.RFC3339Nano) + `","verdict":"needs_user","headline":"Old card"}]`)}},
	}}
	hub := &evidenceHub{stubHub: &stubHub{hello: assistant.Hello{Locale: "en",
		Assistant: assistantwire.Placement{MachineID: "server", Machines: []string{"server"}}}}}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st },
		Logf: func(string, ...any) {}, DecisionScratchRoot: scratch, Modules: kernel.Builtin()})
	return &evidenceFixture{svc: svc, store: st, hub: hub, now: now}
}
