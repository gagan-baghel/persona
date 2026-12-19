//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func fetchNotificationItems(t *testing.T, s *Service) []map[string]any {
	t.Helper()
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
	return resp.Notifications
}

func assistantSendCalls(f *fakeHub, sessionID string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.calls {
		if c.Method != DeviceAssistantSend {
			continue
		}
		var p map[string]any
		if json.Unmarshal(c.Params, &p) != nil {
			continue
		}
		if sessionID == "" || p["session_id"] == sessionID {
			out = append(out, p)
		}
	}
	return out
}

func deliverPushFailedEvent(t *testing.T, s *Service, payload map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	bh := &BusHub{opts: BusOptions{Logf: t.Logf}, svc: s}
	if err := bh.event(context.Background(), busEvent{name: "push.delivery_failed", params: raw}); err != nil {
		t.Fatalf("BusHub.event(push.delivery_failed): %v", err)
	}
	s.waitPushDeliveryFailed()
}

// notify_user must continue returning immediately, and its text must describe dispatch rather than confirmed delivery.
func TestNotifyUserReturnsDispatchedCopyNotDelivered(t *testing.T) {
	cases := []struct {
		locale         string
		devices        *int
		mustContain    []string
		mustNotContain []string
	}{
		{
			locale:         "en",
			devices:        intPtr(1),
			mustContain:    []string{"dispatched", "1"},
			mustNotContain: []string{"Notification sent to", "Notification sent."},
		},
		{
			locale:         "en",
			devices:        intPtr(2),
			mustContain:    []string{"dispatched", "2"},
			mustNotContain: []string{"Notification sent to", "Notification sent."},
		},
		{
			locale:         "en",
			devices:        nil,
			mustContain:    []string{"dispatched"},
			mustNotContain: []string{"Notification sent."},
		},
		{
			locale:         "zh-Hans",
			devices:        intPtr(2),
			mustContain:    []string{"已派发", "2"},
			mustNotContain: []string{"已送到"},
		},
		{
			locale:         "zh-Hans",
			devices:        nil,
			mustContain:    []string{"已派发"},
			mustNotContain: []string{"已送到", "Notification sent."},
		},
		{
			locale:         "ja",
			devices:        intPtr(2),
			mustContain:    []string{"2", "未確認"},
			mustNotContain: []string{"通知を送りました"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.ownModels = true
			f.hello.Locale = tc.locale
			f.notifyResult = NotifyResult{OK: true, Devices: tc.devices}
			s := newTestService(t, f)

			out, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
				"title": "Build status",
				"body":  "Pipeline finished",
			})
			if err != nil {
				t.Fatalf("notify_user failed: %v", err)
			}
			for _, want := range tc.mustContain {
				if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
					t.Errorf("locale %s devices %v: answer = %q, want substring %q", tc.locale, tc.devices, out, want)
				}
			}
			for _, banned := range tc.mustNotContain {
				if strings.Contains(out, banned) {
					t.Errorf("locale %s devices %v: answer = %q must not claim delivery (%q)", tc.locale, tc.devices, out, banned)
				}
			}
		})
	}
}

// Zero acceptance must append a follow-up explanation and wake the originating conversation once, never twice.
func TestPushDeliveryFailedFollowsUpAndWakesOnce(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Locale = "en"
	f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
	f.sessions = map[string][]proto.Session{
		"server": {{MachineID: "server", SessionID: "chat-1", Title: "Deploy check", Assistant: true, Status: proto.StatusIdle}},
	}
	f.known["chat-1"] = true
	s := newTestService(t, f)

	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title":       "Deploy alert",
		"body":        "Canary rollout stalled.",
		"related_key": "deploy:canary",
	}); err != nil {
		t.Fatalf("notify_user: %v", err)
	}
	f.mu.Lock()
	pushedID := f.pushes[0].ID
	f.mu.Unlock()

	ev := map[string]any{
		"push_id":         "push_wake_1",
		"notification_id": pushedID,
		"related_key":     "deploy:canary",
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
		"refused_count":   1,
	}
	deliverPushFailedEvent(t, s, ev)

	sends := assistantSendCalls(f, "chat-1")
	if len(sends) != 1 {
		t.Fatalf("got %d follow-up wakes to chat-1, want 1", len(sends))
	}
	text, _ := sends[0]["text"].(string)
	if !strings.Contains(text, "Deploy alert") || !strings.Contains(text, "APNs 410 Unregistered") {
		t.Fatalf("follow-up text = %q, want notification title and sanitized reason", text)
	}

	// Duplicate failure event for the same notification must not wake again.
	deliverPushFailedEvent(t, s, ev)
	items := fetchNotificationItems(t, s)
	if len(items) != 1 {
		t.Fatalf("got %d notifications, want 1", len(items))
	}
	if items[0]["delivery_failed"] != true || items[0]["delivery_followup_sent"] != true {
		t.Fatalf("notification = %#v, want delivery_failed=true and delivery_followup_sent=true", items[0])
	}
	if got := len(assistantSendCalls(f, "chat-1")); got != 1 {
		t.Fatalf("duplicate push.delivery_failed woke conversation %d times, want 1", got)
	}
}

// Notifications emitted during the turn woken by a delivery-failure follow-up must record failure without waking again.
func TestPushDeliveryFailedInFollowupTurnRecordsWithoutWaking(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Locale = "en"
	f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
	f.sessions = map[string][]proto.Session{
		"server": {{MachineID: "server", SessionID: "chat-1", Title: "Ops", Assistant: true, Status: proto.StatusIdle}},
	}
	f.known["chat-1"] = true
	s := newTestService(t, f)

	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title": "First alert",
		"body":  "Service degraded.",
	}); err != nil {
		t.Fatalf("first notify_user: %v", err)
	}
	f.mu.Lock()
	firstID := f.pushes[0].ID
	f.mu.Unlock()

	deliverPushFailedEvent(t, s, map[string]any{
		"push_id":         "push_loop_1",
		"notification_id": firstID,
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
		"refused_count":   1,
	})
	if got := len(assistantSendCalls(f, "chat-1")); got != 1 {
		t.Fatalf("first follow-up wake sent %d times, want 1", got)
	}

	// While in the follow-up-woken turn, the conversation retries notify_user and it also fails.
	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title": "Second alert in woken turn",
		"body":  "Still degraded.",
	}); err != nil {
		t.Fatalf("second notify_user: %v", err)
	}
	f.mu.Lock()
	secondID := f.pushes[1].ID
	f.mu.Unlock()

	deliverPushFailedEvent(t, s, map[string]any{
		"push_id":         "push_loop_2",
		"notification_id": secondID,
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
		"refused_count":   1,
	})

	foundSecondFailed := false
	for _, it := range fetchNotificationItems(t, s) {
		if it["id"] == secondID {
			if it["delivery_failed"] != true || it["delivery_suppress_wake"] != true || it["delivery_followup_sent"] == true {
				t.Fatalf("second notification = %#v, want delivery_failed=true delivery_suppress_wake=true delivery_followup_sent!=true", it)
			}
			foundSecondFailed = true
			break
		}
	}
	if !foundSecondFailed {
		t.Fatalf("second notification %s not marked delivery_failed", secondID)
	}
	if got := len(assistantSendCalls(f, "chat-1")); got != 1 {
		t.Fatalf("retry notification in woken turn caused %d wakes, want 1 (no wake loop)", got)
	}

	// Once the follow-up turn ends, a fresh later turn's failed notification can wake again.
	s.TurnEnded(context.Background(), SessionRef{MachineID: "server", SessionID: "chat-1"})
	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title": "Third alert in later turn",
		"body":  "Fresh incident.",
	}); err != nil {
		t.Fatalf("third notify_user: %v", err)
	}
	f.mu.Lock()
	thirdID := f.pushes[2].ID
	f.mu.Unlock()
	deliverPushFailedEvent(t, s, map[string]any{
		"push_id":         "push_loop_3",
		"notification_id": thirdID,
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
		"refused_count":   1,
	})
	if got := len(assistantSendCalls(f, "chat-1")); got != 2 {
		t.Fatalf("later normal turn failed notification wakes = %d, want 2", got)
	}
	for _, it := range fetchNotificationItems(t, s) {
		if it["id"] == thirdID && (it["delivery_followup_sent"] != true || it["delivery_suppress_wake"] == true) {
			t.Fatalf("third notification = %#v, want delivery_followup_sent=true and delivery_suppress_wake!=true", it)
		}
	}
}

// P0 zero-acceptance must fall back once to the owner's already-configured Feishu bot DM and persist the result.
func TestP0PushDeliveryFailedFallsBackToFeishuBotOnce(t *testing.T) {
	needsLarkLayer(t)
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Locale = "en"
	f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
	f.sessions = map[string][]proto.Session{
		"server": {{MachineID: "server", SessionID: "chat-1", Title: "Incident", Assistant: true, Status: proto.StatusIdle}},
	}
	f.known["chat-1"] = true
	// Paired Feishu bot configured for the owner, with routine push mirroring OFF (Pushes: false).
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{
			Ready:    true,
			Enabled:  true,
			Owner:    "ou_owner_test",
			PairedAt: time.Unix(100, 0),
			Features: FeishuFeatures{Main: true},
		}, nil
	})
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return map[string]any{"message_id": "om_p0_fallback_1"}, nil
	})
	s := newTestService(t, f)

	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title":      "Production outage",
		"body":       "Primary database unreachable.",
		"push_level": "P0",
	}); err != nil {
		t.Fatalf("notify_user P0: %v", err)
	}
	if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 0 {
		t.Fatalf("unexpected Feishu post before delivery failure: %v", posts)
	}
	f.mu.Lock()
	pushedID := f.pushes[0].ID
	f.mu.Unlock()

	ev := map[string]any{
		"push_id":         "push_p0_1",
		"notification_id": pushedID,
		"level":           "P0",
		"title":           "Production outage",
		"body":            "Primary database unreachable.",
		"outcome":         "unknown",
		"reason":          "request timeout",
		"unknown_count":   1,
	}
	deliverPushFailedEvent(t, s, ev)

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 1 {
		t.Fatalf("P0 Feishu fallback sent %d DMs, want 1", len(posts))
	}
	if _, hasChatID := posts[0]["chat_id"]; hasChatID {
		t.Fatalf("Feishu fallback targeted chat_id=%v, want owner private DM (empty chat_id)", posts[0]["chat_id"])
	}
	cardStr, _ := posts[0]["card"].(string)
	fallbackStr, _ := posts[0]["fallback"].(string)
	combined := cardStr + "\n" + fallbackStr
	if !strings.Contains(combined, "Production outage") || !strings.Contains(combined, "Primary database unreachable.") {
		t.Fatalf("Feishu fallback missing title/body summary: %q", combined)
	}
	if uuid, _ := posts[0]["uuid"].(string); uuid == "" {
		t.Fatalf("Feishu fallback missing idempotency uuid: %#v", posts[0])
	}

	// Duplicate event must not send a second Feishu DM.
	deliverPushFailedEvent(t, s, ev)
	items := fetchNotificationItems(t, s)
	if len(items) != 1 || items[0]["fallback_channel"] != "feishu" || items[0]["fallback_status"] != "sent" {
		t.Fatalf("notification fallback fields = %#v, want channel=feishu status=sent", items)
	}
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("duplicate P0 failure sent %d Feishu DMs, want 1", got)
	}
}

// A P0 nobody's device accepted, when its Feishu fallback DM cannot go: with no Feishu bot configured or the lark
// module off nothing is sent to Feishu and the record says not_configured; with the bot configured but its post
// failing the failure is recorded. Either way the originating conversation is woken once, so the owner is not left
// unnotified.
func TestP0PushDeliveryFailedWithoutAFeishuCopyRecordsAndFollowsUp(t *testing.T) {
	prep := func(f *fakeHub) {
		f.ownModels = true
		f.hello.Locale = "en"
		f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
		f.sessions = map[string][]proto.Session{
			"server": {{MachineID: "server", SessionID: "chat-1", Title: "Incident", Assistant: true, Status: proto.StatusIdle}},
		}
		f.known["chat-1"] = true
	}
	for _, tc := range []struct {
		name          string
		setup         func(t *testing.T) (*Service, *fakeHub)
		event         map[string]any
		posts         int
		status, chann string
		reason        string // in the follow-up text
	}{
		{"no Feishu bot", func(t *testing.T) (*Service, *fakeHub) {
			f := newFakeHub().withMachine()
			prep(f)
			f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
				return FeishuStatus{Ready: false, Enabled: false}, nil
			})
			f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
				return nil, errors.New("must not be called when Feishu bot is unconfigured")
			})
			return newTestService(t, f), f
		}, map[string]any{"outcome": "refused", "reason": "APNs 410 Unregistered", "refused_count": 1}, 0, "not_configured", "", ""},
		{"Feishu post fails", func(t *testing.T) (*Service, *fakeHub) {
			needsLarkLayer(t)
			f := newFakeHub().withMachine()
			prep(f)
			f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
				return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_owner_test", PairedAt: time.Unix(100, 0), Features: FeishuFeatures{Main: true}}, nil
			})
			f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
				return nil, errors.New("feishu api 503 unavailable")
			})
			return newTestService(t, f), f
		}, map[string]any{"outcome": "unknown", "reason": "request timeout"}, 1, "failed", "feishu", "feishu api 503 unavailable"},
		{"lark module off", func(t *testing.T) (*Service, *fakeHub) {
			s := serviceWithLarkOff(t)
			f := s.hub.(*fakeHub)
			f.withMachine()
			prep(f)
			return s, f
		}, map[string]any{"outcome": "refused", "reason": "APNs 410 Unregistered"}, 0, "not_configured", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := tc.setup(t)
			if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
				"title":      "Disk full",
				"body":       "Root volume at 99%.",
				"push_level": "P0",
			}); err != nil {
				t.Fatalf("notify_user P0: %v", err)
			}
			f.mu.Lock()
			pushedID := f.pushes[0].ID
			f.mu.Unlock()
			event := map[string]any{"push_id": "push_p0_nofeishu", "notification_id": pushedID, "level": "P0",
				"title": "Disk full", "body": "Root volume at 99%."}
			for k, v := range tc.event {
				event[k] = v
			}
			deliverPushFailedEvent(t, s, event)

			if got := len(f.appParams(AppFeishu, FeishuPost)); got != tc.posts {
				t.Fatalf("FeishuPost attempts = %d, want %d", got, tc.posts)
			}
			if got := len(f.appParams(AppFeishu, FeishuText)); tc.posts == 0 && got != 0 {
				t.Fatalf("FeishuText called %d times without a Feishu copy, want 0", got)
			}
			sends := assistantSendCalls(f, "chat-1")
			if len(sends) != 1 {
				t.Fatalf("conversation follow-up wakes = %d, want 1", len(sends))
			}
			if text, _ := sends[0]["text"].(string); !strings.Contains(text, tc.reason) {
				t.Fatalf("follow-up text = %q, want the Feishu fallback failure reason %q", text, tc.reason)
			}
			items := fetchNotificationItems(t, s)
			if len(items) != 1 || items[0]["fallback_status"] != tc.status || items[0]["delivery_followup_sent"] != true ||
				tc.chann != "" && items[0]["fallback_channel"] != tc.chann {
				t.Fatalf("notification record = %#v, want fallback_status=%s and delivery_followup_sent=true", items, tc.status)
			}
		})
	}
}

// When notify_user already delivered a Feishu copy (Features.Pushes on), P0 zero-acceptance must not send a second
// duplicate Feishu DM.
func TestP0PushDeliveryFailedDoesNotDuplicateAlreadyCopiedFeishuDM(t *testing.T) {
	needsLarkLayer(t)
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Locale = "en"
	f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
	f.sessions = map[string][]proto.Session{
		"server": {{MachineID: "server", SessionID: "chat-1", Title: "Incident", Assistant: true, Status: proto.StatusIdle}},
	}
	f.known["chat-1"] = true
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_owner_test", PairedAt: time.Unix(100, 0), Features: FeishuFeatures{Main: true, Pushes: true}}, nil
	})
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return map[string]any{"message_id": "om_initial_copy_1"}, nil
	})
	s := newTestService(t, f)

	if _, err := runToolOn(s, "server", "chat-1", "notify_user", map[string]any{
		"title":      "Payment error",
		"body":       "Webhook failures spiking.",
		"push_level": "P0",
	}); err != nil {
		t.Fatalf("notify_user P0: %v", err)
	}
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("initial Feishu copies = %d, want 1", got)
	}
	f.mu.Lock()
	pushedID := f.pushes[0].ID
	f.mu.Unlock()

	deliverPushFailedEvent(t, s, map[string]any{
		"push_id":         "push_p0_dedup",
		"notification_id": pushedID,
		"level":           "P0",
		"title":           "Payment error",
		"body":            "Webhook failures spiking.",
		"outcome":         "refused",
		"reason":          "APNs 410 Unregistered",
	})
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("Feishu posts after P0 zero acceptance = %d, want 1 (no duplicate)", got)
	}
	items := fetchNotificationItems(t, s)
	if len(items) != 1 || items[0]["fallback_channel"] != "feishu" || items[0]["fallback_status"] != "sent" {
		t.Fatalf("notification = %#v, want fallback_channel=feishu fallback_status=sent", items)
	}
}

// The follow-up note sent into the originating conversation is localized in the owner's language (en, zh-Hans, ja).
func TestPushDeliveryFailedPromptInOwnersLanguage(t *testing.T) {
	for _, tc := range []struct{ locale, golden string }{
		{"", "push_delivery_failed"},
		{"en", "push_delivery_failed.en"},
		{"ja", "push_delivery_failed.ja"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.ownModels = true
			f.hello.Locale = tc.locale
			f.notifyResult = NotifyResult{OK: true, Devices: intPtr(1)}
			f.sessions = map[string][]proto.Session{
				"server": {{MachineID: "server", SessionID: "chat-1", Title: "Deploy check", Assistant: true, Status: proto.StatusIdle}},
			}
			f.known["chat-1"] = true
			s := newTestService(t, f)
			s.recordNotification(context.Background(), notificationEntry{
				id:        "ntf_golden_1",
				kind:      "notify_user",
				source:    cardNotifyUser,
				title:     "Deploy alert",
				body:      "Canary rollout stalled.",
				machineID: "server",
				sessionID: "chat-1",
			})
			deliverPushFailedEvent(t, s, map[string]any{
				"push_id":         "push_golden_1",
				"notification_id": "ntf_golden_1",
				"outcome":         "refused",
				"reason":          "APNs 410 Unregistered",
				"refused_count":   1,
			})
			sends := assistantSendCalls(f, "chat-1")
			if len(sends) != 1 {
				t.Fatalf("sent %d follow-ups, want 1", len(sends))
			}
			text, _ := sends[0]["text"].(string)
			golden(t, tc.golden, text)
		})
	}
}

// A non-notify_user P0 push (for example an urgent approval or reply reminder without a pre-recorded notification_id)
// still falls back once to the owner's configured Feishu bot DM and persists a notification record with the fallback outcome.
func TestP0PushDeliveryFailedWithoutNotificationIDFallsBackToFeishuBotOnce(t *testing.T) {
	needsLarkLayer(t)
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Locale = "en"
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_owner_test", PairedAt: time.Unix(100, 0)}, nil
	})
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return map[string]any{"message_id": "om_p0_non_notify_1"}, nil
	})
	s := newTestService(t, f)

	ev := map[string]any{
		"push_id":       "push_p0_ix_1",
		"level":         "P0",
		"title":         "Approval needed",
		"body":          "Agent is waiting for confirmation.",
		"outcome":       "unknown",
		"reason":        "request timeout",
		"unknown_count": 1,
	}
	deliverPushFailedEvent(t, s, ev)
	deliverPushFailedEvent(t, s, ev)

	posts := f.appParams(AppFeishu, FeishuPost)
	if len(posts) != 1 {
		t.Fatalf("hub-originated P0 Feishu fallback posts = %d, want 1", len(posts))
	}
	items := fetchNotificationItems(t, s)
	if len(items) != 1 || items[0]["id"] != "ntf_push_push_p0_ix_1" || items[0]["fallback_channel"] != "feishu" || items[0]["fallback_status"] != "sent" {
		t.Fatalf("synthesized P0 notification = %#v, want id=ntf_push_push_p0_ix_1 fallback_status=sent", items)
	}
}
