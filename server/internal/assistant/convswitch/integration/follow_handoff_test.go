package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type handoffTestStore struct {
	*platformtest.MemStore
	mu       sync.Mutex
	convs    map[[2]string]*db.LogicalConversation
	switches []db.ConversationSwitch
}

func newHandoffTestStore() *handoffTestStore {
	return &handoffTestStore{
		MemStore: &platformtest.MemStore{},
		convs:    map[[2]string]*db.LogicalConversation{},
	}
}

func (s *handoffTestStore) putConv(c *db.LogicalConversation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *c
	cp.Segments = slices.Clone(c.Segments)
	if c.Switch != nil {
		sw := *c.Switch
		cp.Switch = &sw
	}
	s.convs[[2]string{c.MachineID, c.SessionID}] = &cp
}

func (s *handoffTestStore) startedSwitches() []db.ConversationSwitch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.switches)
}

func (s *handoffTestStore) clearSwitches(machine, sid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.switches = nil
	if c := s.convs[[2]string{machine, sid}]; c != nil {
		c.Switch = nil
	}
}

func (s *handoffTestStore) LogicalConversation(_ context.Context, machine, sid string) (*db.LogicalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.convs[[2]string{machine, sid}]
	if c == nil {
		return nil, nil
	}
	cp := *c
	cp.Segments = slices.Clone(c.Segments)
	if c.Switch != nil {
		sw := *c.Switch
		cp.Switch = &sw
	}
	return &cp, nil
}

func (s *handoffTestStore) LogicalConversations(context.Context) ([]db.LogicalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.LogicalConversation, 0, len(s.convs))
	for _, c := range s.convs {
		cp := *c
		cp.Segments = slices.Clone(c.Segments)
		if c.Switch != nil {
			sw := *c.Switch
			cp.Switch = &sw
		}
		out = append(out, cp)
	}
	return out, nil
}

func makeTestSegment(id string, ordinal int, machine, sid, engine, launcher, model, effort, history, state string) logwire.Segment {
	var s logwire.Segment
	s.ID, s.Ordinal, s.MachineID, s.SessionID = id, ordinal, machine, sid
	s.Engine, s.Launcher, s.Model, s.Effort = engine, launcher, model, effort
	s.SourceHistory, s.State = history, state
	return s
}

func (s *handoffTestStore) AdoptConversationAliases(_ context.Context, machine, sid, segID, engine, history string, _ []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.convs[[2]string{machine, sid}]; !exists {
		s.convs[[2]string{machine, sid}] = &db.LogicalConversation{
			MachineID: machine, SessionID: sid, Epoch: 1,
			Segments: []logwire.Segment{
				makeTestSegment(segID, 1, machine, sid, engine, "", "", "", history, "active"),
			},
		}
	}
	return nil
}

func (s *handoffTestStore) BeginConversationSwitch(_ context.Context, machine, sid string, sw db.ConversationSwitch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.convs[[2]string{machine, sid}]
	if c == nil {
		return db.ErrConversationEpoch
	}
	if c.Switch != nil {
		return db.ErrConversationSwitchBusy
	}
	if sw.ExpectedEpoch != c.Epoch {
		return db.ErrConversationEpoch
	}
	sw.Phase = "preparing"
	sw.CreatedAt = time.Now().UTC()
	cp := sw
	c.Switch = &cp
	s.switches = append(s.switches, sw)
	return nil
}

func (s *handoffTestStore) ConversationSwitch(_ context.Context, machine, sid, opID string) (*db.ConversationSwitch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.convs[[2]string{machine, sid}]; c != nil && c.Switch != nil && c.Switch.OperationID == opID {
		cp := *c.Switch
		return &cp, nil
	}
	return nil, nil
}

func (s *handoffTestStore) SetConversationPick(_ context.Context, machine, sid string, epoch int64, pick db.ConversationPick) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.convs[[2]string{machine, sid}]
	if c == nil || c.Epoch != epoch {
		return db.ErrConversationEpoch
	}
	for i := range c.Segments {
		if c.Segments[i].State == "active" {
			c.Segments[i].Launcher = pick.Launcher
			c.Segments[i].Model = pick.Model
			c.Segments[i].Effort = pick.Effort
		}
	}
	return nil
}

func (s *handoffTestStore) AcquireConversationLease(context.Context, db.ConversationLeaseRequest) (*db.ConversationLease, *db.LogicalConversation, error) {
	return nil, nil, nil
}
func (s *handoffTestStore) RenewConversationLease(context.Context, *db.ConversationLease, time.Duration) (time.Time, error) {
	return time.Now().Add(time.Minute), nil
}
func (s *handoffTestStore) ReleaseConversationLease(context.Context, *db.ConversationLease) error {
	return nil
}
func (s *handoffTestStore) CheckConversationEpoch(ctx context.Context, m, id string, _ int64) (*db.LogicalConversation, error) {
	return s.LogicalConversation(ctx, m, id)
}
func (s *handoffTestStore) PrepareConversationSegment(context.Context, string, string, string, logwire.Segment, db.SegmentRoute, int) error {
	return nil
}
func (s *handoffTestStore) ActivateConversationSegment(context.Context, string, string, string, int64) error {
	return nil
}
func (s *handoffTestStore) ObserveConversationSource(context.Context, string, string, string) error {
	return nil
}
func (s *handoffTestStore) ObserveConversationRevision(context.Context, string, string, int64) error {
	return nil
}
func (s *handoffTestStore) ConversationSegmentClosed(context.Context, string) error { return nil }
func (s *handoffTestStore) EnqueueConversationInput(context.Context, string, string, string, int64, json.RawMessage) error {
	return nil
}
func (s *handoffTestStore) ConversationInputReceipt(context.Context, string, string, string, json.RawMessage) (string, error) {
	return "", nil
}
func (s *handoffTestStore) ClaimConversationInput(context.Context, string, string, int64) (*db.ConversationInput, error) {
	return nil, nil
}
func (s *handoffTestStore) ResolveConversationInput(context.Context, string, string, string, string) error {
	return nil
}
func (s *handoffTestStore) ResolveConversationDelivery(context.Context, string, string, string, int64, string, string) error {
	return nil
}
func (s *handoffTestStore) RequeueConversationInput(context.Context, string, string, string, int64, string) error {
	return nil
}
func (s *handoffTestStore) RecordConversationPreparedCandidate(context.Context, db.ConversationPreparedCandidate) error {
	return nil
}
func (s *handoffTestStore) ConversationPreparedCandidates(context.Context) ([]db.ConversationPreparedCandidate, error) {
	return nil, nil
}
func (s *handoffTestStore) ConversationPreparedCandidateDone(context.Context, string, string) error {
	return nil
}
func (s *handoffTestStore) PutConversationHandoff(context.Context, string, string, string, json.RawMessage) error {
	return nil
}
func (s *handoffTestStore) ConversationPreparation(context.Context, string, string, string) (json.RawMessage, bool, error) {
	return nil, false, nil
}
func (s *handoffTestStore) ConversationPendingHandoff(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, nil
}
func (s *handoffTestStore) ClearConversationPreparedSupervision(context.Context, string, string, string) error {
	return nil
}
func (s *handoffTestStore) ClaimConversationPreparation(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (s *handoffTestStore) ConversationPreparedSession(context.Context, string, string, string, string, int64) (string, error) {
	return "", nil
}
func (s *handoffTestStore) ResolveConversationPreparation(context.Context, string, string, string, string, string) error {
	return nil
}
func (s *handoffTestStore) ConversationUnresolvedInput(context.Context, string, string) (*db.ConversationInput, error) {
	return nil, nil
}
func (s *handoffTestStore) ConversationInputPending(context.Context, string, string) (bool, error) {
	return false, nil
}
func (s *handoffTestStore) ConversationsWithPendingInput(context.Context) (map[[2]string]bool, error) {
	return nil, nil
}
func (s *handoffTestStore) AcceptIdleConversationSwitch(context.Context, string, string, string, int64) (bool, error) {
	return false, nil
}
func (s *handoffTestStore) CancelConversationSwitch(context.Context, string, string, string, int64, string) (bool, error) {
	return false, nil
}
func (s *handoffTestStore) NoteConversationSwitchError(context.Context, string, string, string, string) error {
	return nil
}
func (s *handoffTestStore) ConversationClosures(context.Context) ([][2]string, error) {
	return nil, nil
}
func (s *handoffTestStore) ConversationClosureDone(context.Context, string, string) error {
	return nil
}

var _ ports.LogicalSwitchStore = (*handoffTestStore)(nil)

type handoffTestHub struct {
	mu        sync.Mutex
	sessions  map[[2]string]proto.Session
	launchers []proto.Launcher
	engines   map[string]string
}

func newHandoffTestHub() *handoffTestHub {
	return &handoffTestHub{
		sessions: map[[2]string]proto.Session{},
		launchers: []proto.Launcher{
			{Name: "claude", Source: "builtin", Agent: "claude", Assistant: true, SupervisionPolicy: true},
			{Name: "claude-work", Source: "builtin", Agent: "claude", Assistant: true, SupervisionPolicy: true},
			{Name: "codex", Source: "builtin", Agent: "codex", Assistant: true, SupervisionPolicy: true},
			{Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true, SupervisionPolicy: true},
		},
		engines: map[string]string{
			"claude":      "claude",
			"claude-work": "claude",
			"codex":       "codex",
			"agy":         "agy|runtime:agy",
		},
	}
}

func (h *handoffTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Owner:     "owner",
		Assistant: assistantwire.Placement{MachineID: "server", Launcher: "claude"},
	}, nil
}

func (h *handoffTestHub) DeviceCall(_ context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch p.Method {
	case assistant.DeviceDevicesList:
		return json.Marshal(map[string]any{
			"devices": []assistantwire.Device{{ID: "server", Name: "Server", Online: true, Reachable: true}},
		})
	case assistant.DeviceSessionGet:
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Params, &req)
		if sess, ok := h.sessions[[2]string{p.Device, req.SessionID}]; ok {
			return json.Marshal(map[string]any{"ok": true, "session": sess})
		}
		return json.Marshal(map[string]any{"ok": false})
	case assistant.DeviceLaunchersList:
		return json.Marshal(map[string]any{"launchers": h.launchers})
	case "assistant.segment.check":
		var req struct {
			Launcher string `json:"launcher"`
		}
		_ = json.Unmarshal(p.Params, &req)
		eng := h.engines[req.Launcher]
		return json.Marshal(map[string]any{
			"registered": eng != "", "engine": eng, "supervision_policy": true, "prepare": eng != "",
		})
	case assistant.DeviceSessionItems:
		return json.Marshal(map[string]any{"history": "gen-1", "to_seq": 1, "items": []any{}})
	case assistant.DeviceSessionsList:
		list := make([]proto.Session, 0, len(h.sessions))
		for k, s := range h.sessions {
			if k[0] == p.Device {
				list = append(list, s)
			}
		}
		return json.Marshal(map[string]any{"sessions": list})
	default:
		return json.RawMessage(`{"ok":true}`), nil
	}
}

func (h *handoffTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *handoffTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *handoffTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{OK: true}, nil
}
func (h *handoffTestHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *handoffTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (h *handoffTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *handoffTestHub) Tell(string, any) error                                   { return nil }

func newHandoffFixture(t *testing.T, followAcross bool, defaultBinding assistantwire.ModelBinding) (*assistant.Service, *handoffTestHub, *handoffTestStore) {
	t.Helper()
	store := newHandoffTestStore()
	hub := newHandoffTestHub()
	ctx := t.Context()
	if err := store.PutSetting(ctx, settings.ProfileKey, map[string]any{
		"machine_id":                    "server",
		"main":                          "main-chat",
		"main_machine_id":               "server",
		"leaders":                       []string{"lead-multi", "lead-pinned"},
		"follow_defaults_across_agents": followAcross,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, "assistant.segments", map[string]bool{"enabled": true}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, models.ModelRecordKey("assistant"), models.ModelRecord{
		Revision: 1,
		Binding:  defaultBinding,
	}); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{
		Hub: hub, Store: func() assistant.Store { return store },
		Modules: []modapi.Module{}, Logf: t.Logf,
	})
	return svc, hub, store
}

func decodeSwitchReq(t *testing.T, sw db.ConversationSwitch) convswitch.LogicalSwitchRequest {
	t.Helper()
	var req convswitch.LogicalSwitchRequest
	if err := json.Unmarshal(sw.Request, &req); err != nil {
		t.Fatalf("unmarshal switch request: %v", err)
	}
	return req
}

func TestMultiStageSecondAutoFollowHandoffAndBidirectionalRuntime(t *testing.T) {
	ctx := t.Context()
	svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
		Provider: "launcher.agy", Model: "gemini-4-neon", Effort: "high",
	})

	// Multi-stage direction lead: root was agy (retired), active segment 2 is claude (no own model).
	hub.sessions[[2]string{"server", "lead-multi"}] = proto.Session{
		SessionID: "lead-multi", MachineID: "server", Assistant: true,
		Agent: "agy", Launcher: "agy", SourceKind: proto.SourceRuntime, SourceInstanceID: "agy",
	}
	hub.sessions[[2]string{"server", "phys-claude"}] = proto.Session{
		SessionID: "phys-claude", MachineID: "server", Assistant: true,
		Agent: "claude", Launcher: "claude",
	}
	store.putConv(&db.LogicalConversation{
		MachineID: "server", SessionID: "lead-multi", Epoch: 2,
		Segments: []logwire.Segment{
			makeTestSegment("seg-1", 1, "server", "lead-multi", "agy|runtime:agy", "agy", "", "", "", "retired"),
			makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "active"),
		},
	})

	// 1) Multi-stage claude -> agy automatic handoff (not swallowed by logicalSendModel).
	if _, err := svc.SendParams(ctx, assistant.SendParams{
		MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "plan next release"},
	}); err != nil {
		t.Fatalf("SendParams multi-stage claude -> agy: %v", err)
	}
	switches := store.startedSwitches()
	if len(switches) != 1 {
		t.Fatalf("expected 1 switch for multi-stage claude -> agy, got %d", len(switches))
	}
	req := decodeSwitchReq(t, switches[0])
	if req.ExpectedEpoch != 2 || req.Launcher != "agy" || req.Model != "gemini-4-neon" || req.Effort != "high" || !req.FollowsDefault {
		t.Fatalf("unexpected switch request: %+v", req)
	}

	// 2) Now active segment 3 is agy|runtime:agy, default moves to codex -> second automatic handoff agy -> codex.
	store.clearSwitches("server", "lead-multi")
	hub.sessions[[2]string{"server", "phys-agy"}] = proto.Session{
		SessionID: "phys-agy", MachineID: "server", Assistant: true,
		Agent: "agy", Launcher: "agy", SourceKind: proto.SourceRuntime, SourceInstanceID: "agy",
	}
	store.putConv(&db.LogicalConversation{
		MachineID: "server", SessionID: "lead-multi", Epoch: 3,
		Segments: []logwire.Segment{
			makeTestSegment("seg-1", 1, "server", "lead-multi", "agy|runtime:agy", "agy", "", "", "", "retired"),
			makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "retired"),
			makeTestSegment("seg-3", 3, "server", "phys-agy", "agy|runtime:agy", "agy", "", "", "", "active"),
		},
	})
	if err := store.PutSetting(ctx, models.ModelRecordKey("assistant"), models.ModelRecord{
		Revision: 2,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.codex", Model: "gpt-5"},
	}); err != nil {
		t.Fatal(err)
	}
	svc2 := assistant.New(assistant.Options{
		Hub: hub, Store: func() assistant.Store { return store },
		Modules: []modapi.Module{}, Logf: t.Logf,
	})
	if _, err := svc2.SendParams(ctx, assistant.SendParams{
		MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "continue on codex"},
	}); err != nil {
		t.Fatalf("SendParams multi-stage agy -> codex: %v", err)
	}
	switches = store.startedSwitches()
	if len(switches) != 1 {
		t.Fatalf("expected 1 switch for multi-stage agy -> codex, got %d", len(switches))
	}
	req = decodeSwitchReq(t, switches[0])
	if req.ExpectedEpoch != 3 || req.Launcher != "codex" || req.Model != "gpt-5" || !req.FollowsDefault {
		t.Fatalf("unexpected second handoff request: %+v", req)
	}

	// 3) Explicit cross-engine launcher on multi-stage conversation still returns explicit_switch_required.
	store.clearSwitches("server", "lead-multi")
	_, err := svc2.SendParams(ctx, assistant.SendParams{
		MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "hi", "launcher": "claude"},
	})
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || !strings.Contains(string(rpcErr.Data), `"delivered":"none"`) {
		t.Fatalf("expected explicit_switch_required refusal, got %v", err)
	}
	if len(store.startedSwitches()) != 0 {
		t.Fatal("explicit cross-engine launcher must not trigger automatic followHandoff")
	}
}

func TestSingleStageSourceRuntimeBidirectionalHandoffAndExternalRejection(t *testing.T) {
	ctx := t.Context()

	t.Run("unswitched agy runtime hands off to claude", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.claude", Model: "claude-opus", Effort: "high",
		})
		hub.sessions[[2]string{"server", "main-chat"}] = proto.Session{
			SessionID: "main-chat", MachineID: "server", Assistant: true,
			Agent: "agy", Launcher: "agy", SourceKind: proto.SourceRuntime, SourceInstanceID: "agy",
		}
		if _, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "main-chat", Params: map[string]any{"text": "hello"},
		}); err != nil {
			t.Fatalf("SendParams agy -> claude: %v", err)
		}
		switches := store.startedSwitches()
		if len(switches) != 1 {
			t.Fatalf("expected 1 switch for agy -> claude, got %d", len(switches))
		}
		req := decodeSwitchReq(t, switches[0])
		if req.Launcher != "claude" || req.Model != "claude-opus" || !req.FollowsDefault {
			t.Fatalf("unexpected switch request: %+v", req)
		}
	})

	t.Run("unswitched claude hands off to agy runtime", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon",
		})
		hub.sessions[[2]string{"server", "main-chat"}] = proto.Session{
			SessionID: "main-chat", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: "claude",
		}
		if _, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "main-chat", Params: map[string]any{"text": "hello"},
		}); err != nil {
			t.Fatalf("SendParams claude -> agy: %v", err)
		}
		switches := store.startedSwitches()
		if len(switches) != 1 {
			t.Fatalf("expected 1 switch for claude -> agy, got %d", len(switches))
		}
		req := decodeSwitchReq(t, switches[0])
		if req.Launcher != "agy" || !req.FollowsDefault {
			t.Fatalf("unexpected switch request: %+v", req)
		}
	})

	t.Run("external adapter stays rejected", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.agy",
		})
		hub.sessions[[2]string{"server", "lead-multi"}] = proto.Session{
			SessionID: "lead-multi", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: proto.ExternalLauncherName("adapter", "demo"),
		}
		_, _ = svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "hello"},
		})
		if len(store.startedSwitches()) != 0 {
			t.Fatal("external adapter must never trigger automatic followHandoff")
		}
	})
}

func TestMultiStageDirectionPinAppliesAndNeverHandsOff(t *testing.T) {
	ctx := t.Context()

	t.Run("same-engine direction pin applies on multi-stage lead", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon",
		})
		if err := store.PutSetting(ctx, models.DirectionPinsKey, map[string]assistantwire.ModelDirectionPin{
			"lead-pinned": {DirectionID: "lead-pinned", Provider: "launcher.claude", Model: "claude-pinned", Effort: "high"},
		}); err != nil {
			t.Fatal(err)
		}
		hub.sessions[[2]string{"server", "lead-pinned"}] = proto.Session{
			SessionID: "lead-pinned", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: "claude",
		}
		store.putConv(&db.LogicalConversation{
			MachineID: "server", SessionID: "lead-pinned", Epoch: 2,
			Segments: []logwire.Segment{
				makeTestSegment("seg-1", 1, "server", "lead-pinned", "codex", "codex", "", "", "", "retired"),
				makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "active"),
			},
		})
		params, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "lead-pinned", Params: map[string]any{"text": "check status"},
		})
		if err != nil {
			t.Fatalf("SendParams with same-engine direction pin: %v", err)
		}
		if params["launcher"] != "claude" || params["model"] != "claude-pinned" || params["effort"] != "high" {
			t.Fatalf("multi-stage direction pin was swallowed: %v", params)
		}
		if len(store.startedSwitches()) != 0 {
			t.Fatal("pinned direction lead must not hand off to global defaults")
		}
	})

	t.Run("cross-engine direction pin keeps active segment without handoff", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon",
		})
		if err := store.PutSetting(ctx, models.DirectionPinsKey, map[string]assistantwire.ModelDirectionPin{
			"lead-pinned": {DirectionID: "lead-pinned", Provider: "launcher.codex", Model: "gpt-5-pinned"},
		}); err != nil {
			t.Fatal(err)
		}
		hub.sessions[[2]string{"server", "lead-pinned"}] = proto.Session{
			SessionID: "lead-pinned", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: "claude",
		}
		store.putConv(&db.LogicalConversation{
			MachineID: "server", SessionID: "lead-pinned", Epoch: 2,
			Segments: []logwire.Segment{
				makeTestSegment("seg-1", 1, "server", "lead-pinned", "codex", "codex", "", "", "", "retired"),
				makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "active"),
			},
		})
		params, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "lead-pinned", Params: map[string]any{"text": "check status"},
		})
		if err != nil {
			t.Fatalf("SendParams with cross-engine direction pin: %v", err)
		}
		if params["launcher"] != "claude" {
			t.Fatalf("cross-engine direction pin should keep active segment claude, got %v", params)
		}
		if len(store.startedSwitches()) != 0 {
			t.Fatal("cross-engine direction pin must not trigger followHandoff")
		}
	})
}

func TestMultiStageFollowDefaultsBoundaries(t *testing.T) {
	ctx := t.Context()

	t.Run("explicit segment model without FollowsDefaults mark stays pinned", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon",
		})
		hub.sessions[[2]string{"server", "lead-multi"}] = proto.Session{
			SessionID: "lead-multi", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "claude",
		}
		store.putConv(&db.LogicalConversation{
			MachineID: "server", SessionID: "lead-multi", Epoch: 2,
			Segments: []logwire.Segment{
				makeTestSegment("seg-1", 1, "server", "lead-multi", "codex", "codex", "", "", "", "retired"),
				makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "claude-explicit", "medium", "", "active"),
			},
		})
		params, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "continue"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if params["launcher"] != "claude" || params["model"] != "claude-explicit" {
			t.Fatalf("explicit segment model was not preserved: %v", params)
		}
		if len(store.startedSwitches()) != 0 {
			t.Fatal("explicit segment model without FollowsDefaults must not hand off")
		}
	})

	t.Run("side conversation follows across agents only when marked FollowsDefaults", func(t *testing.T) {
		for _, marked := range []bool{false, true} {
			svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
				Provider: "launcher.agy", Model: "gemini-4-neon",
			})
			hub.sessions[[2]string{"server", "side-multi"}] = proto.Session{
				SessionID: "side-multi", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "claude",
			}
			store.putConv(&db.LogicalConversation{
				MachineID: "server", SessionID: "side-multi", Epoch: 2,
				Segments: []logwire.Segment{
					makeTestSegment("seg-1", 1, "server", "side-multi", "codex", "codex", "", "", "", "retired"),
					makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "active"),
				},
			})
			if marked {
				if err := store.PutSetting(ctx, models.FollowDefaultsKey, map[string]map[string]any{
					"side-multi": {"machine_id": "server", "at": time.Now().UTC().Format(time.RFC3339)},
				}); err != nil {
					t.Fatal(err)
				}
			}
			params, err := svc.SendParams(ctx, assistant.SendParams{
				MachineID: "server", SessionID: "side-multi", Params: map[string]any{"text": "continue"},
			})
			if err != nil {
				t.Fatalf("marked=%v SendParams: %v", marked, err)
			}
			if params["launcher"] != "claude" {
				t.Fatalf("marked=%v fallback launcher = %v, want active segment claude", marked, params["launcher"])
			}
			if got := len(store.startedSwitches()) == 1; got != marked {
				t.Fatalf("marked=%v: handoff started=%v, want %v", marked, got, marked)
			}
		}
	})

	t.Run("follow_defaults_across_agents off keeps active segment without reviving retired engine", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, false, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon",
		})
		hub.sessions[[2]string{"server", "lead-multi"}] = proto.Session{
			SessionID: "lead-multi", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "claude",
		}
		store.putConv(&db.LogicalConversation{
			MachineID: "server", SessionID: "lead-multi", Epoch: 2,
			Segments: []logwire.Segment{
				makeTestSegment("seg-1", 1, "server", "lead-multi", "codex", "codex", "", "", "", "retired"),
				makeTestSegment("seg-2", 2, "server", "phys-claude", "claude", "claude", "", "", "", "active"),
			},
		})
		params, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "lead-multi", Params: map[string]any{"text": "continue"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if params["launcher"] != "claude" {
			t.Fatalf("active segment launcher = %v, want claude", params["launcher"])
		}
		if len(store.startedSwitches()) != 0 {
			t.Fatal("must not hand off when follow_defaults_across_agents is off")
		}
	})
}

func TestMainConversationFollowsRuntimeDefaultWithoutModelList(t *testing.T) {
	ctx := t.Context()

	t.Run("automatic follow handoff moves native claude main chat to same-kind runtime default without explicit model", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, true, assistantwire.ModelBinding{
			Provider: "launcher.runtime",
		})
		// Shared fixture shape (#31512): built-in claude is no longer among assistant launchers; runtime has agent=claude, source=runtime, placeholder model.
		hub.launchers = []proto.Launcher{
			{Name: "runtime", Source: "runtime", Agent: "claude", Assistant: true, SupervisionPolicy: true, Model: "默认"},
			{Name: "codex-gw", Source: "persona", Agent: "codex", Assistant: true, SupervisionPolicy: true, Model: "gpt-5.5"},
			{Name: "team-api", Source: "persona", Agent: "claude", Assistant: true, SupervisionPolicy: true, Model: "claude-sonnet-4-5"},
		}
		hub.engines["runtime"] = "claude|runtime:runtime"
		hub.sessions[[2]string{"server", "main-chat"}] = proto.Session{
			SessionID: "main-chat", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: "claude", Model: "opus", Effort: "high",
		}
		if _, err := svc.SendParams(ctx, assistant.SendParams{
			MachineID: "server", SessionID: "main-chat", Params: map[string]any{"text": "follow runtime default"},
		}); err != nil {
			t.Fatalf("SendParams native claude -> runtime default: %v", err)
		}
		switches := store.startedSwitches()
		if len(switches) != 1 {
			t.Fatalf("expected 1 switch for native claude -> runtime default, got %d", len(switches))
		}
		req := decodeSwitchReq(t, switches[0])
		if req.ExpectedEpoch != 1 || req.Launcher != "runtime" || req.Model != "" || !req.FollowsDefault {
			t.Fatalf("unexpected switch request: %+v", req)
		}
	})

	t.Run("explicit POST /switch accepts model-less runtime default launcher for native claude main chat", func(t *testing.T) {
		svc, hub, store := newHandoffFixture(t, false, assistantwire.ModelBinding{
			Provider: "launcher.runtime",
		})
		hub.launchers = []proto.Launcher{
			{Name: "runtime", Source: "runtime", Agent: "claude", Assistant: true, SupervisionPolicy: true, Model: "默认"},
			{Name: "team-api", Source: "persona", Agent: "claude", Assistant: true, SupervisionPolicy: true, Model: "claude-sonnet-4-5"},
		}
		hub.engines["runtime"] = "claude|runtime:runtime"
		hub.sessions[[2]string{"server", "main-chat"}] = proto.Session{
			SessionID: "main-chat", MachineID: "server", Assistant: true,
			Agent: "claude", Launcher: "claude", Model: "opus", Effort: "high",
		}
		body := bytes.NewBufferString(`{"operation_id":"op-runtime-default","expected_epoch":1,"source_machine_id":"server","machine_id":"server","launcher":"runtime"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/main-chat/switch", body)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /switch status = %d, body = %s", rec.Code, rec.Body.String())
		}
		switches := store.startedSwitches()
		if len(switches) != 1 {
			t.Fatalf("expected 1 switch, got %d", len(switches))
		}
		swReq := decodeSwitchReq(t, switches[0])
		if swReq.Launcher != "runtime" || swReq.Model != "" || swReq.Effort != "" {
			t.Fatalf("unexpected explicit switch request: %+v", swReq)
		}
	})
}
