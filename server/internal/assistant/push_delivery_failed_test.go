//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPushDeliveryFailedLogsAndMarksNotificationRecord(t *testing.T) {
	hub := newFakeHub()
	devices := 1
	hub.notifyResult = NotifyResult{OK: true, Devices: &devices}
	hub.sessions = map[string][]proto.Session{
		"mac": {{MachineID: "mac", SessionID: "chat-1", Title: "Deploy check", Assistant: true}},
	}
	hub.known["chat-1"] = true

	s := newTestService(t, hub)

	ctx := context.Background()
	toolRes := s.Tool(ctx, ToolCall{
		Name:      "notify_user",
		Arguments: json.RawMessage(`{"title":"Deploy alert","body":"Canary failed","related_key":"deploy:canary"}`),
		MachineID: "mac",
		SessionID: "chat-1",
	})
	if toolRes.IsError {
		t.Fatalf("notify_user failed: %+v", toolRes)
	}
	wantNotice := i18n.T(s.lang(ctx), "assistant-notify.sent_notice", i18n.Args{"count": 1})
	if len(toolRes.Content) == 0 || toolRes.Content[0].Text != wantNotice {
		t.Fatalf("notify_user text = %+v, want unchanged %q", toolRes.Content, wantNotice)
	}

	hub.mu.Lock()
	if len(hub.pushes) != 1 {
		hub.mu.Unlock()
		t.Fatalf("recorded %d pushes, want 1", len(hub.pushes))
	}
	pushedID := hub.pushes[0].ID
	appCallsBefore := len(hub.appCalls)
	hub.mu.Unlock()

	// Deliver the hub's asynchronous zero-acceptance event through BusHub's event dispatcher.
	bh := &BusHub{opts: BusOptions{Logf: s.logf}, svc: s}
	payload, err := json.Marshal(map[string]any{
		"push_id":         "push_zero_1",
		"notification_id": pushedID,
		"related_key":     "deploy:canary",
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
		"refused_count":   1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bh.event(ctx, busEvent{name: "push.delivery_failed", params: payload}); err != nil {
		t.Fatalf("BusHub.event(push.delivery_failed): %v", err)
	}
	s.waitPushDeliveryFailed()

	// Verify zero chat-channel fallback was triggered.
	hub.mu.Lock()
	appCallsAfter := len(hub.appCalls)
	hub.mu.Unlock()
	if appCallsAfter != appCallsBefore {
		t.Fatalf("push.delivery_failed triggered %d extra app calls (chat fallback must not happen)", appCallsAfter-appCallsBefore)
	}

	// Clear in-memory notification cache and read back via HTTP to prove durable persistence.
	s.notifs.mu.Lock()
	s.notifyLog().UnloadLocked()
	s.notifs.mu.Unlock()

	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/notifications", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/notifications = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Notifications []map[string]any `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode notifications: %v", err)
	}
	if len(resp.Notifications) != 1 {
		t.Fatalf("got %d notifications, want 1: %+v", len(resp.Notifications), resp.Notifications)
	}
	item := resp.Notifications[0]
	if item["delivery_failed"] != true || item["delivery_outcome"] != "refused" || item["delivery_reason"] != "APNs 410 Unregistered" || item["push_id"] != "push_zero_1" {
		t.Fatalf("notification record = %#v, want delivery_failed=true delivery_outcome=refused delivery_reason=APNs 410 Unregistered push_id=push_zero_1", item)
	}
}

func TestPushDeliveryFailedBeforeRecordNotification(t *testing.T) {
	hub := newFakeHub()
	s := newTestService(t, hub)
	ctx := context.Background()

	bh := &BusHub{opts: BusOptions{Logf: t.Logf}, svc: s}
	payload, err := json.Marshal(map[string]any{
		"push_id":         "push_early_1",
		"notification_id": "ntf_early_race",
		"related_key":     "rk:early",
		"outcome":         "unknown",
		"reason":          "request timeout",
		"unknown_count":   2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bh.event(ctx, busEvent{name: "push.delivery_failed", params: payload}); err != nil {
		t.Fatalf("BusHub.event: %v", err)
	}
	s.waitPushDeliveryFailed()

	s.recordNotification(ctx, notificationEntry{
		id:        "ntf_early_race",
		kind:      assistantwire.NotificationKindNotifyUser,
		source:    cardNotifyUser,
		title:     "Early race test",
		body:      "Failure arrived before recordNotification.",
		machineID: "mac",
		sessionID: "chat-1",
	})
	s.waitPushDeliveryFailed()

	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/notifications", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET notifications = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Notifications []map[string]any `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode notifications: %v", err)
	}
	if len(resp.Notifications) != 1 {
		t.Fatalf("got %d notifications, want 1", len(resp.Notifications))
	}
	item := resp.Notifications[0]
	if item["delivery_failed"] != true || item["delivery_outcome"] != "unknown" || item["delivery_reason"] != "request timeout" || item["push_id"] != "push_early_1" {
		t.Fatalf("notification record after early failure = %#v, want delivery_failed=true unknown request timeout", item)
	}
}
