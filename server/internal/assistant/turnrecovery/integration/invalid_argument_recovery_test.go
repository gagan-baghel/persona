package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const bare400Err = "INVALID_ARGUMENT (code 400): Request contains an invalid argument. (not run: run_command)"

type recoveryHub struct {
	mu          sync.Mutex
	sessions    map[string][]proto.Session
	agentModels map[string][]proto.AgentModel
	sends       []map[string]any
	sendNotify  chan struct{}
	cards       []proto.Interaction
}

func newRecoveryHub(modelList map[string][]proto.AgentModel) *recoveryHub {
	return &recoveryHub{
		sessions:    map[string][]proto.Session{},
		agentModels: modelList,
		sendNotify:  make(chan struct{}, 16),
	}
}

func (h *recoveryHub) setSessions(machine string, rows ...proto.Session) {
	h.mu.Lock()
	h.sessions[machine] = slices.Clone(rows)
	h.mu.Unlock()
}

func (h *recoveryHub) setModels(launcher string, rows []proto.AgentModel) {
	h.mu.Lock()
	if h.agentModels == nil {
		h.agentModels = map[string][]proto.AgentModel{}
	}
	h.agentModels[launcher] = slices.Clone(rows)
	h.mu.Unlock()
}

func (h *recoveryHub) takeSends() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := slices.Clone(h.sends)
	h.sends = nil
	return out
}

func (h *recoveryHub) cardCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.cards)
}

func (*recoveryHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Owner:     "owner",
		Locale:    "en",
		Assistant: assistant.Placement{MachineID: "box", Launcher: "agy"},
		Agents: assistantwire.AgentsConfig{
			Triage: assistantwire.TriageConfig{
				SettleSeconds:    1,
				RetryBaseSeconds: 1,
			},
		},
	}, nil
}

func (h *recoveryHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch call.Method {
	case assistant.DeviceDevicesList:
		return json.Marshal(map[string]any{
			"devices":  []assistant.Device{{ID: "box", Name: "box", Online: true, Reachable: true, ModelConfiguration: true}},
			"complete": true,
		})
	case assistant.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	case assistant.DeviceSessionGet:
		var args struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &args)
		for _, sess := range h.sessions[call.Device] {
			if sess.SessionID == args.SessionID {
				return json.Marshal(map[string]any{"session": sess, "ok": true})
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case assistantwire.DeviceLaunchersList:
		return json.Marshal(map[string]any{
			"launchers": []proto.Launcher{
				{Name: "agy", Agent: "agy", Assistant: true},
				{Name: "solo", Agent: "agy", Assistant: true},
			},
		})
	case assistantwire.DeviceLaunchersModels:
		var args struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(call.Params, &args)
		return json.Marshal(proto.LauncherModels{Agent: "agy", Models: h.agentModels[args.Name]})
	case assistant.DeviceSessionSendOnce, assistant.DeviceSessionSend:
		var params map[string]any
		_ = json.Unmarshal(call.Params, &params)
		h.sends = append(h.sends, params)
		select {
		case h.sendNotify <- struct{}{}:
		default:
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (*recoveryHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*recoveryHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*recoveryHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*recoveryHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*recoveryHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *recoveryHub) Tell(event string, payload any) error {
	if event == assistantwire.EventFleetInteraction {
		if fi, ok := payload.(assistantwire.FleetInteraction); ok && fi.Interaction.ID != "" {
			h.mu.Lock()
			h.cards = append(h.cards, fi.Interaction)
			h.mu.Unlock()
		}
	}
	return nil
}
func (h *recoveryHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	h.mu.Lock()
	for _, ix := range snap.Interactions {
		if ix.ID != "" {
			h.cards = append(h.cards, ix)
		}
	}
	h.mu.Unlock()
	return assistant.SnapshotResult{}, nil
}

type recoveryStore struct {
	*platformtest.MemStore
	mu     sync.Mutex
	works  map[[2]string]db.SessionWork
	putCh  chan db.SessionWork
	events []db.WorkEvent
}

func newRecoveryStore() *recoveryStore {
	return &recoveryStore{
		MemStore: &platformtest.MemStore{},
		works:    map[[2]string]db.SessionWork{},
		putCh:    make(chan db.SessionWork, 64),
	}
}

func (s *recoveryStore) PutSessionWork(_ context.Context, w db.SessionWork) error {
	s.mu.Lock()
	cp := w
	if w.WakeAt != nil {
		t := *w.WakeAt
		cp.WakeAt = &t
	}
	s.works[[2]string{w.MachineID, w.SessionID}] = cp
	s.mu.Unlock()
	select {
	case s.putCh <- cp:
	default:
	}
	return nil
}

func (s *recoveryStore) SessionWorks(_ context.Context, _ time.Time) ([]db.SessionWork, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.SessionWork, 0, len(s.works))
	for _, w := range s.works {
		cp := w
		if w.WakeAt != nil {
			t := *w.WakeAt
			cp.WakeAt = &t
		}
		out = append(out, cp)
	}
	return out, nil
}

func (*recoveryStore) PruneSessionWork(context.Context, time.Time) error { return nil }
func (s *recoveryStore) AddWorkEvent(_ context.Context, e db.WorkEvent) error {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
	return nil
}
func (s *recoveryStore) WorkEvents(context.Context, time.Time) ([]db.WorkEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events), nil
}

func (s *recoveryStore) entry(machine, sid string) (db.SessionWork, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.works[[2]string{machine, sid}]
	return w, ok
}

func (s *recoveryStore) forceWakeDue(machine, sid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := [2]string{machine, sid}
	w, ok := s.works[k]
	if !ok || w.WakeAt == nil {
		return
	}
	due := time.Now().UTC().Add(-time.Second)
	w.WakeAt = &due
	w.Work.WakeAt = due
	s.works[k] = w
}

func (s *recoveryStore) drainPuts() {
	for {
		select {
		case <-s.putCh:
		default:
			return
		}
	}
}

func newService(t *testing.T, hub *recoveryHub, st *recoveryStore) *assistant.Service {
	t.Helper()
	var logMu sync.Mutex
	closed := false
	t.Cleanup(func() {
		logMu.Lock()
		closed = true
		logMu.Unlock()
	})
	return assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf: func(format string, args ...any) {
			logMu.Lock()
			defer logMu.Unlock()
			if !closed {
				t.Logf(format, args...)
			}
		},
	})
}

func seedConfig(t *testing.T, st *recoveryStore, policy string, transientRetry bool, extra map[string]any) {
	t.Helper()
	ctx := context.Background()
	cfg := map[string]any{
		"machine_id":           "box",
		"launcher":             "agy",
		"orchestration_policy": policy,
	}
	for k, v := range extra {
		cfg[k] = v
	}
	if err := st.PutSetting(ctx, "assistant", cfg); err != nil {
		t.Fatalf("seed assistant settings: %v", err)
	}
	if err := st.PutSetting(ctx, "agents.triage", map[string]any{
		"enabled":         true,
		"auto_continue":   true,
		"wake":            true,
		"decide":          true,
		"transient_retry": transientRetry,
	}); err != nil {
		t.Fatalf("seed triage settings: %v", err)
	}
}

func bareSession(sid string, turnOffset int, fix func(*proto.Session)) proto.Session {
	c := proto.Session{
		MachineID:     "box",
		SessionID:     sid,
		Title:         sid,
		Status:        proto.StatusDone,
		State:         proto.StateUnread,
		Launcher:      "agy",
		Agent:         "agy",
		Model:         "gemini-pro",
		TurnError:     bare400Err,
		TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorCode: proto.TurnErrorUpstreamInvalidArgument,
		UpdatedAt:     time.Now().UTC().Add(time.Duration(turnOffset-10) * time.Minute).Truncate(time.Second),
	}
	if fix != nil {
		fix(&c)
	}
	return c
}

// runUntil runs a fresh Service instance (modeling a startup/tick pass) until done returns true.
func runUntil(t *testing.T, hub *recoveryHub, st *recoveryStore, done func() bool) {
	t.Helper()
	svc := newService(t, hub, st)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		svc.Run(ctx)
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for !done() {
		select {
		case <-st.putCh:
		case <-hub.sendNotify:
		case <-ticker.C:
		case <-deadline.C:
			cancel()
			<-stopped
			t.Fatal("timed out waiting for turnrecovery service pass")
		}
	}
	cancel()
	<-stopped
}

func triggerAndWaitTriage(t *testing.T, hub *recoveryHub, st *recoveryStore, c proto.Session) db.SessionWork {
	t.Helper()
	hub.setSessions("box", c)
	st.drainPuts()
	runUntil(t, hub, st, func() bool {
		e, ok := st.entry("box", c.SessionID)
		return ok && e.TurnAt.Equal(c.UpdatedAt)
	})
	e, _ := st.entry("box", c.SessionID)
	return e
}

func wakeAndWait(t *testing.T, hub *recoveryHub, st *recoveryStore, sid string, expectSend bool) (db.SessionWork, []map[string]any) {
	t.Helper()
	st.forceWakeDue("box", sid)
	st.drainPuts()
	_ = hub.takeSends()
	runUntil(t, hub, st, func() bool {
		e, ok := st.entry("box", sid)
		if !ok || e.WakeAt != nil {
			return false
		}
		if expectSend {
			hub.mu.Lock()
			n := len(hub.sends)
			hub.mu.Unlock()
			return n > 0
		}
		return true
	})
	e, _ := st.entry("box", sid)
	return e, hub.takeSends()
}

func doHTTP(t *testing.T, svc *assistant.Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set(assistantwire.ManagerHeader, "assistant")
	req.Header.Set(assistantwire.RoleHeader, "full")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

// Autonomous: 1 continue on the same model, then 1 continue on another healthy model of the same launcher for that
// send only (saved pick untouched, retry count persisted across restarts), then hard stop falling back to the
// Switch model / Retry card.
func TestAutonomousInvalidArgumentBounded1Plus1AndRestartPersistence(t *testing.T) {
	t.Parallel()
	hub := newRecoveryHub(map[string][]proto.AgentModel{
		"agy": {
			{ID: "gemini-pro"},
			{ID: "gemini-flash", Default: true},
			{ID: "typed-custom", Custom: true},
		},
	})
	st := newRecoveryStore()
	seedConfig(t, st, settings.OrchestrationAutonomous, true, nil)

	// 1st bare 400 -> scheduled as WaitTransient, continues once on the SAME model.
	c1 := bareSession("s1", 0, nil)
	e1 := triggerAndWaitTriage(t, hub, st, c1)
	if e1.WakeAt == nil || e1.Work.On != proto.WaitTransient ||
		e1.Work.Line != i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_retrying") {
		t.Fatalf("first triage = %+v, want scheduled WaitTransient retrying", e1)
	}
	e1Sent, sends1 := wakeAndWait(t, hub, st, "s1", true)
	if len(sends1) != 1 || sends1[0]["model"] != nil || e1Sent.Retries != 1 {
		t.Fatalf("first send = %v (entry %+v), want same-model continue with Retries=1", sends1, e1Sent)
	}
	if text, _ := sends1[0]["text"].(string); !strings.Contains(text, "run_command") || strings.Contains(text, "gemini-flash") {
		t.Fatalf("first continue text = %q, want tool name without alternate model", text)
	}
	src, _ := sends1[0]["message_source"].(map[string]any)
	if src["kind"] != "auto-continue" {
		t.Fatalf("first continue message_source = %v, want auto-continue", src)
	}

	// 2nd bare 400 after restart (fresh Service reads persisted Retries=1) -> continues once on gemini-flash.
	c2 := bareSession("s1", 1, nil)
	e2 := triggerAndWaitTriage(t, hub, st, c2)
	if e2.WakeAt == nil || e2.Work.On != proto.WaitTransient || e2.Retries != 1 {
		t.Fatalf("second triage after restart = %+v, want scheduled WaitTransient keeping Retries=1", e2)
	}
	e2Sent, sends2 := wakeAndWait(t, hub, st, "s1", true)
	if len(sends2) != 1 || sends2[0]["model"] != "gemini-flash" || e2Sent.Retries != 2 {
		t.Fatalf("second send = %v (entry %+v), want gemini-flash override with Retries=2", sends2, e2Sent)
	}
	if text, _ := sends2[0]["text"].(string); !strings.Contains(text, "gemini-flash") || !strings.Contains(text, "run_command") {
		t.Fatalf("second continue text = %q, want gemini-flash and run_command", text)
	}
	// Saved conversation model pick must remain untouched (per-send override only).
	var picks map[string]models.ModelPick
	if ok, _ := st.Setting(context.Background(), "assistant.model_picks", &picks); ok && picks["s1"].Model != "" {
		t.Fatalf("second continue mutated saved model pick: %+v", picks["s1"])
	}

	// 3rd bare 400 -> hard 1+1 cap reached: stop immediately, reset Retries, and fall back to Switch model / Retry card.
	c3 := bareSession("s1", 2, nil)
	e3 := triggerAndWaitTriage(t, hub, st, c3)
	wantAsk := i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_ask", i18n.Args{"error": bare400Err})
	if e3.WakeAt != nil || e3.Retries != 0 || e3.Work.On != proto.WaitUser ||
		len(e3.Work.Questions) != 1 || e3.Work.Questions[0].Question != wantAsk || e3.InteractionID == "" || e3.Work.InteractionID == "" {
		t.Fatalf("third triage = %+v, want stopped WaitUser card with upstream_invalid_argument_ask", e3)
	}
	if sends := hub.takeSends(); len(sends) != 0 {
		t.Fatalf("continued past 1+1 bound: %v", sends)
	}
}

// Fixed-model conversations (main chat, direction lead, background supervisor, user-picked model, pinned model)
// may continue once on their own model under autonomous, but NEVER switch to another model.
func TestAutonomousInvalidArgumentNeverSwitchesFixedModelConversations(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		assistant bool
		extraCfg  map[string]any
		setup     func(t *testing.T, hub *recoveryHub, st *recoveryStore)
		fixSess   func(*proto.Session)
		wantCard  bool
	}{
		{
			name:      "main_conversation",
			assistant: true,
			extraCfg:  map[string]any{"main": "s-fixed", "main_machine_id": "box"},
			wantCard:  false,
		},
		{
			name:      "direction_lead",
			assistant: true,
			extraCfg:  map[string]any{"main": "other-main", "leaders": []string{"s-fixed"}},
			wantCard:  false,
		},
		{
			name:      "background_supervisor",
			assistant: true,
			extraCfg:  map[string]any{"main": "other-main", "background_supervisor": "s-fixed"},
			wantCard:  false,
		},
		{
			name:     "session_model_pick",
			fixSess:  func(c *proto.Session) { c.ModelPick = &proto.ModelPick{Launcher: "agy", Model: "gemini-pro"} },
			wantCard: true,
		},
		{
			name:      "stored_user_pick_and_pin",
			assistant: true,
			setup: func(t *testing.T, hub *recoveryHub, st *recoveryStore) {
				hub.setSessions("box", bareSession("s-fixed", 0, func(c *proto.Session) { c.Assistant = true }))
				svc := newService(t, hub, st)
				rec := doHTTP(t, svc, http.MethodPut, "/api/v1/assistant/conversations/s-fixed/model",
					`{"machine_id":"box","launcher":"agy","model":"gemini-pro","pinned":true}`)
				if rec.Code != http.StatusOK {
					t.Fatalf("PUT session model pick/pin = %d %s", rec.Code, rec.Body.String())
				}
			},
			wantCard: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hub := newRecoveryHub(map[string][]proto.AgentModel{
				"agy": {{ID: "gemini-pro"}, {ID: "gemini-flash", Default: true}},
			})
			st := newRecoveryStore()
			seedConfig(t, st, settings.OrchestrationAutonomous, true, tc.extraCfg)
			if tc.setup != nil {
				tc.setup(t, hub, st)
			}
			apply := func(c *proto.Session) {
				c.Assistant = tc.assistant
				if tc.fixSess != nil {
					tc.fixSess(c)
				}
			}

			// 1st bare 400: allowed once on the same model (never switched to gemini-flash).
			c1 := bareSession("s-fixed", 0, apply)
			e1 := triggerAndWaitTriage(t, hub, st, c1)
			if e1.WakeAt == nil || e1.Work.On != proto.WaitTransient {
				t.Fatalf("first bare 400 not scheduled: %+v", e1)
			}
			_, sends1 := wakeAndWait(t, hub, st, "s-fixed", true)
			if len(sends1) != 1 || sends1[0]["model"] == "gemini-flash" {
				t.Fatalf("first continue switched model on fixed conversation: %v", sends1)
			}

			// 2nd bare 400: must stop immediately without switching model.
			c2 := bareSession("s-fixed", 1, apply)
			e2 := triggerAndWaitTriage(t, hub, st, c2)
			if e2.WakeAt != nil || e2.Retries != 0 {
				t.Fatalf("fixed conversation scheduled a 2nd continue: %+v", e2)
			}
			if sends := hub.takeSends(); len(sends) != 0 {
				t.Fatalf("fixed conversation sent 2nd continue: %v", sends)
			}
			if tc.wantCard {
				if e2.Work.On != proto.WaitUser || len(e2.Work.Questions) != 1 || e2.InteractionID == "" {
					t.Fatalf("expected fallback Switch model / Retry card for user-picked session, got %+v", e2)
				}
			} else if e2.InteractionID != "" {
				t.Fatalf("protected assistant conversation should not emit a Needs-You card: %+v", e2)
			}
		})
	}
}

// When no healthy alternative model exists (single-model launcher, only custom rows, or the alternative vanishes
// before workWake fires), autonomous stops after the first continue and hands back the Switch model / Retry card.
func TestAutonomousInvalidArgumentStopsWhenNoHealthyAlternativeExists(t *testing.T) {
	t.Parallel()

	t.Run("no_alternative_at_triage", func(t *testing.T) {
		t.Parallel()
		hub := newRecoveryHub(map[string][]proto.AgentModel{
			"solo": {
				{ID: "gemini-pro", Default: true},
				{ID: "custom-unverified", Custom: true},
			},
		})
		st := newRecoveryStore()
		seedConfig(t, st, settings.OrchestrationAutonomous, true, nil)
		fix := func(c *proto.Session) { c.Launcher = "solo" }

		c1 := bareSession("s-solo", 0, fix)
		e1 := triggerAndWaitTriage(t, hub, st, c1)
		if e1.WakeAt == nil {
			t.Fatalf("first bare 400 not scheduled: %+v", e1)
		}
		_, sends1 := wakeAndWait(t, hub, st, "s-solo", true)
		if len(sends1) != 1 || sends1[0]["model"] != nil {
			t.Fatalf("first continue = %v, want same model", sends1)
		}

		c2 := bareSession("s-solo", 1, fix)
		e2 := triggerAndWaitTriage(t, hub, st, c2)
		wantAsk := i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_ask", i18n.Args{"error": bare400Err})
		if e2.WakeAt != nil || e2.Retries != 0 || e2.Work.On != proto.WaitUser ||
			len(e2.Work.Questions) != 1 || e2.Work.Questions[0].Question != wantAsk || e2.InteractionID == "" {
			t.Fatalf("without healthy alternative, got %+v; want stop and Switch model / Retry card", e2)
		}
	})

	t.Run("alternative_disappears_before_second_wake", func(t *testing.T) {
		t.Parallel()
		hub := newRecoveryHub(map[string][]proto.AgentModel{
			"agy": {{ID: "gemini-pro"}, {ID: "gemini-flash", Default: true}},
		})
		st := newRecoveryStore()
		seedConfig(t, st, settings.OrchestrationAutonomous, true, nil)

		c1 := bareSession("s-vanish", 0, nil)
		_ = triggerAndWaitTriage(t, hub, st, c1)
		_, _ = wakeAndWait(t, hub, st, "s-vanish", true)

		// Alternative is healthy during 2nd triage -> scheduled for 2nd continue.
		c2 := bareSession("s-vanish", 1, nil)
		e2 := triggerAndWaitTriage(t, hub, st, c2)
		if e2.WakeAt == nil || e2.Retries != 1 {
			t.Fatalf("expected 2nd continue scheduled, got %+v", e2)
		}

		// Alternative disappears before wake runs -> workWake stops cleanly and opens the fallback card without sending.
		hub.setModels("agy", []proto.AgentModel{{ID: "gemini-pro", Default: true}})
		eStop, sends := wakeAndWait(t, hub, st, "s-vanish", false)
		wantAsk := i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_ask", i18n.Args{"error": bare400Err})
		if len(sends) != 0 || eStop.WakeAt != nil || eStop.Retries != 0 || eStop.Work.On != proto.WaitUser ||
			len(eStop.Work.Questions) != 1 || eStop.Work.Questions[0].Question != wantAsk || eStop.InteractionID == "" {
			t.Fatalf("after alternative vanished: sends=%v entry=%+v; want no send and fallback card", sends, eStop)
		}
	})
}

// Default tier (empty, guided, legacy model_led) and autonomous with transient_retry disabled must never auto-continue.
func TestDefaultTierAndDisabledTransientRetryNeverAutoContinue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		policy         string
		transientRetry bool
	}{
		{"empty_default", "", true},
		{"guided", settings.OrchestrationGuided, true},
		{"legacy_model_led", settings.LegacyOrchestrationModelLed, true},
		{"autonomous_transient_retry_off", settings.OrchestrationAutonomous, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hub := newRecoveryHub(map[string][]proto.AgentModel{
				"agy": {{ID: "gemini-pro"}, {ID: "gemini-flash", Default: true}},
			})
			st := newRecoveryStore()
			seedConfig(t, st, tc.policy, tc.transientRetry, nil)

			c := bareSession("s-def", 0, nil)
			e := triggerAndWaitTriage(t, hub, st, c)
			wantAsk := i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_ask", i18n.Args{"error": bare400Err})
			if e.WakeAt != nil || e.Work.On != proto.WaitUser ||
				len(e.Work.Questions) != 1 || e.Work.Questions[0].Question != wantAsk || e.InteractionID == "" {
				t.Fatalf("%s: entry = %+v, want immediate WaitUser card", tc.name, e)
			}
			if sends := hub.takeSends(); len(sends) != 0 {
				t.Fatalf("%s auto-continued: %v", tc.name, sends)
			}
		})
	}
}

// Earlier unrelated transient failures (e.g. HTTP 503) must not consume the bare 400's 1+1 recovery budget.
func TestAutonomousInvalidArgumentIgnoresPrior503Retries(t *testing.T) {
	t.Parallel()
	hub := newRecoveryHub(map[string][]proto.AgentModel{
		"agy": {{ID: "gemini-pro"}, {ID: "gemini-flash", Default: true}},
	})
	st := newRecoveryStore()
	seedConfig(t, st, settings.OrchestrationAutonomous, true, nil)

	// Seed a previous 503 WaitTransient entry that already spent 2 retries.
	prevAt := time.Now().UTC().Add(-15 * time.Minute).Truncate(time.Second)
	_ = st.PutSessionWork(context.Background(), db.SessionWork{
		MachineID: "box",
		SessionID: "s-after-503",
		TurnAt:    prevAt,
		Retries:   2,
		Work: proto.WorkState{
			Phase: proto.WorkBlocked,
			On:    proto.WaitTransient,
			Wait:  "API Error: 503 Service Unavailable",
		},
	})

	c := bareSession("s-after-503", 0, nil)
	e := triggerAndWaitTriage(t, hub, st, c)
	if e.WakeAt == nil || e.Retries != 0 || e.Work.On != proto.WaitTransient {
		t.Fatalf("prior 503 consumed bare 400 budget: %+v", e)
	}
	eSent, sends := wakeAndWait(t, hub, st, "s-after-503", true)
	if len(sends) != 1 || sends[0]["model"] != nil || eSent.Retries != 1 {
		t.Fatalf("first continue after prior 503 = %v (%+v), want same-model continue #1", sends, eSent)
	}
}

// When a bare 400 lists enough planned tools to exceed Work.Wait's 200-rune clip (storing a trailing "…"), autonomous
// must still carry its retry count across turns: 1 continue on the same model, 1 on another healthy model, then a hard
// stop back to the Switch model / Retry card rather than retrying indefinitely.
func TestAutonomousInvalidArgumentClippedWaitStillHonors1Plus1Bound(t *testing.T) {
	t.Parallel()
	const longBare400 = "INVALID_ARGUMENT (code 400): Request contains an invalid argument. (not run: mcp_github_search_repositories, mcp_github_get_pull_request_files, mcp_github_list_pull_request_reviews, mcp_persona_read_workspace_file, run_command)"
	if len([]rune(longBare400)) <= 200 {
		t.Fatalf("longBare400 fixture length = %d, want > 200 runes", len([]rune(longBare400)))
	}
	hub := newRecoveryHub(map[string][]proto.AgentModel{
		"agy": {
			{ID: "gemini-pro"},
			{ID: "gemini-flash", Default: true},
		},
	})
	st := newRecoveryStore()
	seedConfig(t, st, settings.OrchestrationAutonomous, true, nil)
	withLongErr := func(c *proto.Session) { c.TurnError = longBare400 }

	// 1st long bare 400 -> stored Work.Wait is clipped with "…", continues once on the same model.
	c1 := bareSession("s-long", 0, withLongErr)
	e1 := triggerAndWaitTriage(t, hub, st, c1)
	if e1.WakeAt == nil || e1.Work.On != proto.WaitTransient || !strings.HasSuffix(e1.Work.Wait, "…") {
		t.Fatalf("first long bare 400 triage = %+v, want WaitTransient with clipped Wait ending in ellipsis", e1)
	}
	e1Sent, sends1 := wakeAndWait(t, hub, st, "s-long", true)
	if len(sends1) != 1 || sends1[0]["model"] != nil || e1Sent.Retries != 1 {
		t.Fatalf("first long bare 400 send = %v (entry %+v), want same-model continue with Retries=1", sends1, e1Sent)
	}
	if text, _ := sends1[0]["text"].(string); !strings.Contains(text, "run_command") || strings.Contains(text, "gemini-flash") {
		t.Fatalf("first continue text = %q, want unclipped tool names without alternate model", text)
	}

	// 2nd long bare 400 -> carries Retries=1 despite clipped prev.Wait, continues once on gemini-flash.
	c2 := bareSession("s-long", 1, withLongErr)
	e2 := triggerAndWaitTriage(t, hub, st, c2)
	if e2.WakeAt == nil || e2.Work.On != proto.WaitTransient || e2.Retries != 1 {
		t.Fatalf("second long bare 400 triage = %+v, want WaitTransient carrying Retries=1", e2)
	}
	e2Sent, sends2 := wakeAndWait(t, hub, st, "s-long", true)
	if len(sends2) != 1 || sends2[0]["model"] != "gemini-flash" || e2Sent.Retries != 2 {
		t.Fatalf("second long bare 400 send = %v (entry %+v), want gemini-flash override with Retries=2", sends2, e2Sent)
	}

	// 3rd long bare 400 -> carries Retries=2, hits the hard 1+1 cap, and falls back to Switch model / Retry card.
	c3 := bareSession("s-long", 2, withLongErr)
	e3 := triggerAndWaitTriage(t, hub, st, c3)
	wantAsk := i18n.T(i18n.En, "assistant-agents_work.upstream_invalid_argument_ask",
		i18n.Args{"error": textfmt.Clip(textfmt.OneLine(longBare400), 200)})
	if e3.WakeAt != nil || e3.Retries != 0 || e3.Work.On != proto.WaitUser ||
		len(e3.Work.Questions) != 1 || e3.Work.Questions[0].Question != wantAsk || e3.InteractionID == "" || e3.Work.InteractionID == "" {
		t.Fatalf("third long bare 400 triage = %+v, want stopped WaitUser card with upstream_invalid_argument_ask", e3)
	}
	if sends := hub.takeSends(); len(sends) != 0 {
		t.Fatalf("long bare 400 continued past 1+1 bound: %v", sends)
	}
}
