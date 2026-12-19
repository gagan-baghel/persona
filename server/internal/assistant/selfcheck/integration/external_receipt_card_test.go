package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/outboundreceipt"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type receiptTestStore struct {
	*integrationStore
	mu           sync.Mutex
	interactions []db.InteractionRecord
	sentAsUsers  []db.SentAsUser
}

var _ outboundreceipt.Store = (*receiptTestStore)(nil)

func (s *receiptTestStore) Interactions(_ context.Context, machine, session string, _ int) ([]db.InteractionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.InteractionRecord
	for _, rec := range s.interactions {
		if rec.Interaction.MachineID == machine && rec.Interaction.SessionID == session {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (s *receiptTestStore) SentAsUsersForInteractions(_ context.Context, _ []string, _ time.Time) ([]db.SentAsUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sentAsUsers), nil
}

type receiptTestHub struct {
	*stubHub
	mu        sync.Mutex
	notifies  []assistant.Notification
	notifyErr func(assistant.Notification) error
}

func (h *receiptTestHub) NotifyRequest(_ context.Context, req assistant.NotifyRequest) (assistant.NotifyResult, error) {
	h.mu.Lock()
	h.notifies = append(h.notifies, req.Notification)
	errFn := h.notifyErr
	h.mu.Unlock()
	if errFn != nil {
		if err := errFn(req.Notification); err != nil {
			return assistant.NotifyResult{}, err
		}
	}
	return assistant.NotifyResult{OK: true}, nil
}

type receiptTestDevices struct {
	assistant.Devices
	mu          sync.Mutex
	machineID   string
	sessions    []proto.Session
	connectedAt time.Time
}

func (d *receiptTestDevices) Has(id string) bool                                 { return id == d.machineID }
func (d *receiptTestDevices) Canonical(id string) string                         { return id }
func (d *receiptTestDevices) ConnectedAt(string) time.Time                       { return d.connectedAt }
func (d *receiptTestDevices) Watched(string, string) bool                        { return false }
func (d *receiptTestDevices) SetKeep(map[string][]string)                        {}
func (d *receiptTestDevices) Follow(context.Context, string, string, bool) error { return nil }
func (d *receiptTestDevices) CallNode(_ context.Context, _, method string, _ json.RawMessage) (json.RawMessage, error) {
	switch method {
	case assistantwire.DeviceSessionItems:
		return json.Marshal(map[string]any{"items": []proto.Item{}})
	case assistantwire.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": []proto.Session{}})
	default:
		return json.Marshal(map[string]any{})
	}
}
func (d *receiptTestDevices) List() []devices.Summary {
	return []devices.Summary{{ID: d.machineID, Name: d.machineID, Online: true, Reachable: true}}
}
func (d *receiptTestDevices) ConnectedNodeIDs() []string { return []string{d.machineID} }
func (d *receiptTestDevices) Summary(id string) (devices.Summary, bool) {
	if id != d.machineID {
		return devices.Summary{}, false
	}
	return devices.Summary{ID: d.machineID, Name: d.machineID, Online: true, Reachable: true}, true
}
func (d *receiptTestDevices) Shown(id string) (devices.Shown, bool) {
	_, ok := d.Summary(id)
	return devices.Shown{}, ok
}
func (d *receiptTestDevices) MachineResources(string) (*proto.Machine, *proto.MetricSample, *bool) {
	return nil, nil, nil
}
func (d *receiptTestDevices) Sessions(id string) ([]proto.Session, bool) {
	if id != d.machineID {
		return nil, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.sessions), true
}
func (d *receiptTestDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	if id != d.machineID {
		return dst, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return append(dst, d.sessions...), true
}
func (d *receiptTestDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	if id != d.machineID {
		return nil, false
	}
	d.mu.Lock()
	cur := slices.Clone(d.sessions)
	d.mu.Unlock()
	var out []proto.Session
	for _, s := range cur {
		cp := s
		if keep(&cp) {
			out = append(out, cp)
		}
	}
	return out, true
}
func (d *receiptTestDevices) Session(id, session string) (proto.Session, bool) {
	if id != d.machineID {
		return proto.Session{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.sessions {
		if s.SessionID == session {
			return s, true
		}
	}
	return proto.Session{}, false
}
func (d *receiptTestDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}

func (d *receiptTestDevices) setSessionStatus(svc *assistant.Service, sessionID, status string, updatedAt time.Time) {
	d.mu.Lock()
	d.sessions = []proto.Session{{
		MachineID: d.machineID,
		SessionID: sessionID,
		Title:     "Main",
		Assistant: true,
		Status:    status,
		UpdatedAt: updatedAt,
	}}
	d.mu.Unlock()
	svc.NodeEvent(d.machineID, "sessions.changed", nil)
}

func fetchSelfCheck(t *testing.T, svc *assistant.Service) assistantwire.SelfCheckReport {
	t.Helper()
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant/self-check?hours=24&lang=en", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/self-check status = %d: %s", w.Code, w.Body.String())
	}
	var rep assistantwire.SelfCheckReport
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode self-check: %v", err)
	}
	return rep
}

func fetchNotifications(t *testing.T, svc *assistant.Service) []assistantwire.NotificationRecord {
	t.Helper()
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant/notifications?limit=50", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/notifications status = %d: %s", w.Code, w.Body.String())
	}
	var resp assistantwire.NotificationsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode notifications: %v", err)
	}
	return resp.Notifications
}

func waitForCondition(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestExternalReceiptCardSourceAndSelfCheckZeroCardBugs(t *testing.T) {
	ctx := context.Background()
	st := &receiptTestStore{
		integrationStore: &integrationStore{MemStore: &platformtest.MemStore{}},
	}
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"machine_id": "m1",
		"main":       "conv-main",
	}); err != nil {
		t.Fatal(err)
	}
	hub := &receiptTestHub{
		stubHub: &stubHub{
			hello: assistant.Hello{
				Owner:     "owner",
				Locale:    "en",
				Assistant: assistantwire.Placement{MachineID: "m1"},
				Notify:    assistantwire.NotifyTimings{DoneDelayMS: 1, LongTurnMS: 60_000},
			},
		},
	}
	devs := &receiptTestDevices{machineID: "m1", connectedAt: time.Now().Add(-time.Minute)}
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Logf:    func(string, ...any) {},
	})

	// Seed one approved+sent and one declined outward-write interaction resolved after svc birth.
	resolvedAt := time.Now().UTC().Add(time.Millisecond)
	allowTrue, allowFalse := true, false
	st.mu.Lock()
	st.interactions = []db.InteractionRecord{
		{
			Interaction: proto.Interaction{
				ID: "ix_ext_sent", MachineID: "m1", SessionID: "conv-main",
				Kind: proto.IxPermission, ToolName: "message_send", OutwardWrite: true,
			},
			Resolution: &proto.Resolution{Allow: &allowTrue},
			ResolvedAt: &resolvedAt,
		},
		{
			Interaction: proto.Interaction{
				ID: "ix_ext_declined", MachineID: "m1", SessionID: "conv-main",
				Kind: proto.IxPermission, ToolName: "message_send", OutwardWrite: true,
			},
			Resolution: &proto.Resolution{Allow: &allowFalse},
			ResolvedAt: &resolvedAt,
		},
	}
	st.sentAsUsers = []db.SentAsUser{
		{
			At:         resolvedAt,
			Connector:  "larkcli",
			Action:     "message_send",
			LetThrough: json.RawMessage(`{"interaction_id":"ix_ext_sent","outcome":"sent"}`),
		},
	}
	st.mu.Unlock()

	// Trigger turn completion (working -> done) so maybeExternalReceipt -> sendExternalReceipt runs.
	now := time.Now().UTC()
	devs.setSessionStatus(svc, "conv-main", proto.StatusWorking, now)
	devs.setSessionStatus(svc, "conv-main", proto.StatusDone, now.Add(time.Millisecond))

	// Wait until both external receipt records are persisted in the notification log.
	waitForCondition(t, "both external receipt notifications recorded", func() bool {
		return len(fetchNotifications(t, svc)) >= 2
	})

	hub.mu.Lock()
	pushed := slices.Clone(hub.notifies)
	hub.mu.Unlock()
	receiptPushes := 0
	for _, n := range pushed {
		if n.Kind == assistantwire.NotifyDone {
			continue
		}
		receiptPushes++
		if n.GateClass != assistantwire.PushGateSubscribed {
			t.Errorf("receipt push %q GateClass = %q, want %q", n.ID, n.GateClass, assistantwire.PushGateSubscribed)
		}
		if n.Asked {
			t.Errorf("receipt push %q set Asked=true, want false", n.ID)
		}
	}
	if receiptPushes != 2 {
		t.Fatalf("external receipt pushes = %d, want 2 (all pushes=%+v)", receiptPushes, pushed)
	}

	recs := fetchNotifications(t, svc)
	if len(recs) != 2 {
		t.Fatalf("notification records = %d, want 2: %+v", len(recs), recs)
	}
	for _, rec := range recs {
		if rec.Source != "external_receipt" {
			t.Errorf("receipt record %q Source = %q, want external_receipt", rec.ID, rec.Source)
		}
		if rec.Kind != assistantwire.NotificationKindNotifyUser {
			t.Errorf("receipt record %q Kind = %q, want %q", rec.ID, rec.Kind, assistantwire.NotificationKindNotifyUser)
		}
		if !rec.DeliverySuppressWake || rec.DeliveryFailed {
			t.Errorf("receipt record %q flags = (suppressWake=%v failed=%v), want (true, false)", rec.ID, rec.DeliverySuppressWake, rec.DeliveryFailed)
		}
	}

	// Self-check and card ledger must report 0 card bugs for external receipts (classified under category 7).
	rep := fetchSelfCheck(t, svc)
	if rep.Interventions.CardsUnknown {
		t.Fatalf("self-check reported CardsUnknown=true")
	}
	if rep.Interventions.CardsPushed < 2 || rep.Interventions.CardBugs != 0 || rep.Interventions.TopCardBug != "" || rep.Interventions.TopCardBugN != 0 {
		t.Fatalf("self-check interventions after external receipts = %+v, want CardsPushed>=2 CardBugs=0 TopCardBug=\"\"", rep.Interventions)
	}

	var ledger map[string][]struct {
		Source   string `json:"source"`
		Category int    `json:"category"`
		N        int    `json:"n"`
	}
	if found, err := st.Setting(ctx, "assistant.card_ledger", &ledger); err != nil || !found {
		t.Fatalf("card ledger setting found=%v err=%v", found, err)
	}
	extCount := 0
	for _, rows := range ledger {
		for _, row := range rows {
			if row.Source == "notify_user" {
				t.Fatalf("external receipt polluted card_ledger with notify_user: %+v", rows)
			}
			if row.Source == "external_receipt" {
				if row.Category != 7 {
					t.Fatalf("external_receipt category = %d, want 7 (cardCatSubscribed)", row.Category)
				}
				extCount += row.N
			}
		}
	}
	if extCount != 2 {
		t.Fatalf("card_ledger external_receipt count = %d, want 2", extCount)
	}

	// Verify the push-failure branch in sendExternalReceipt also records source=external_receipt with 0 card bugs.
	hub.mu.Lock()
	hub.notifyErr = func(n assistant.Notification) error {
		return errors.New("hub unavailable")
	}
	hub.mu.Unlock()
	failedAt := time.Now().UTC().Add(2 * time.Millisecond)
	st.mu.Lock()
	st.interactions = append(st.interactions, db.InteractionRecord{
		Interaction: proto.Interaction{
			ID: "ix_ext_failed_push", MachineID: "m1", SessionID: "conv-main",
			Kind: proto.IxPermission, ToolName: "message_send", OutwardWrite: true,
		},
		Resolution: &proto.Resolution{Allow: &allowFalse},
		ResolvedAt: &failedAt,
	})
	st.mu.Unlock()
	devs.setSessionStatus(svc, "conv-main", proto.StatusWorking, failedAt)
	devs.setSessionStatus(svc, "conv-main", proto.StatusDone, failedAt.Add(time.Millisecond))

	waitForCondition(t, "failed external receipt recorded", func() bool {
		return len(fetchNotifications(t, svc)) >= 3
	})
	foundFailed := false
	for _, rec := range fetchNotifications(t, svc) {
		if rec.DeliveryFailed {
			foundFailed = true
			if rec.Source != "external_receipt" {
				t.Errorf("failed receipt record %q Source = %q, want external_receipt", rec.ID, rec.Source)
			}
		}
	}
	if !foundFailed {
		t.Fatal("expected a delivery_failed external_receipt notification record")
	}
	if rep := fetchSelfCheck(t, svc); rep.Interventions.CardBugs != 0 {
		t.Fatalf("self-check CardBugs after failed external receipt = %d, want 0", rep.Interventions.CardBugs)
	}

	// Genuine unauthorized notify_user tool call must still be recorded under cardNotifyUser -> category 0 (card_bugs > 0).
	hub.mu.Lock()
	hub.notifyErr = nil
	hub.mu.Unlock()
	res := svc.Tool(ctx, assistant.ToolCall{
		Name:      "notify_user",
		MachineID: "m1",
		SessionID: "conv-main",
		Arguments: json.RawMessage(`{"title":"Unsolicited status","body":"Just an unrequested update","push_level":"P1"}`),
	})
	if res.IsError {
		t.Fatalf("notify_user tool failed: %+v", res)
	}

	rep = fetchSelfCheck(t, svc)
	if rep.Interventions.CardBugs != 1 || rep.Interventions.TopCardBug != "notify_user" || rep.Interventions.TopCardBugN != 1 {
		t.Fatalf("self-check interventions after unauthorized notify_user = %+v, want CardBugs=1 TopCardBug=notify_user TopCardBugN=1", rep.Interventions)
	}
	foundNotifyUser := false
	for _, rec := range fetchNotifications(t, svc) {
		if rec.Title == "Unsolicited status" {
			foundNotifyUser = true
			if rec.Source != "notify_user" {
				t.Errorf("unauthorized notify_user record Source = %q, want notify_user", rec.Source)
			}
		}
	}
	if !foundNotifyUser {
		t.Fatal("missing notification record for unauthorized notify_user tool call")
	}
}
