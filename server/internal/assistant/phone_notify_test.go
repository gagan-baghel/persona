package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/northstar"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type phoneNotifyTestStore struct {
	workMemStore
}

func (m *phoneNotifyTestStore) NorthStarCards(context.Context, time.Time, time.Time) ([]db.NorthStarCard, error) {
	return nil, nil
}

func (m *phoneNotifyTestStore) WorkEventsBetween(_ context.Context, since, until time.Time, kinds []string) ([]db.WorkEvent, error) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	var out []db.WorkEvent
	for _, e := range m.events {
		if e.At.Before(since) || e.At.After(until) {
			continue
		}
		if len(kinds) > 0 && !slices.Contains(kinds, e.Kind) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func getTestNotifications(t *testing.T, s *Service) []assistantwire.NotificationRecord {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/notifications", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/notifications status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp assistantwire.NotificationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode notifications: %v", err)
	}
	return resp.Notifications
}

func TestPhoneNotifyRecordsDeliveredAssistantAndAgentCalls(t *testing.T) {
	ctx := context.Background()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	f.hello.Locale = "en"
	f.sessions["server"] = []proto.Session{
		{MachineID: "server", SessionID: "main-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Persona"},
		{MachineID: "server", SessionID: "dot-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Release monitor"},
		{MachineID: "server", SessionID: "agent-1", Cwd: "/home/me/work/repo", Assistant: false, Title: "Build runner"},
		{MachineID: "server", SessionID: "sleep-chat", Cwd: "/home/me/.persona/health", Assistant: true, Space: SpaceHealth, Title: "Sleep check"},
	}
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
		return proto.TextResult(`{"scheduled":true,"delay_seconds":0}`, false), nil
	})
	st := &phoneNotifyTestStore{}
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-chat"
		v.Leaders = []string{"dot-chat"}
	})
	before := time.Now().UTC().Add(-time.Second)

	// 1. Assistant conversation calling phone_notify with an allowed trigger (P0) succeeds -> recorded in both north-star and notification log.
	res := s.mcpCall(ctx, "server", "dot-chat", "phone_notify", json.RawMessage(`{"title":"Build green","body":"All checks passed","delay_seconds":30,"push_level":"P0"}`), true)
	if res.IsError {
		t.Fatalf("assistant phone_notify failed: %+v", res)
	}
	s.waitWorkEvents()

	calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall)
	if len(calls) != 1 {
		t.Fatalf("phone calls = %d, want 1", len(calls))
	}
	gotArgs, _ := calls[0]["args"].(map[string]any)
	if gotArgs["delay_seconds"] != float64(30) {
		t.Fatalf("delay_seconds not forwarded unchanged: %+v", gotArgs)
	}

	ns, err := s.northStar().ReadWindow(ctx, before, time.Now().UTC().Add(time.Second), time.Time{}, time.UTC, time.Time{})
	if err != nil {
		t.Fatalf("ReadWindow: %v", err)
	}
	if got := ns.Interruptions.Categories[northstar.CategoryNotifyUser]; got.Count != 1 || got.BySource[northstar.FromDot] != 1 {
		t.Fatalf("after assistant phone_notify, north star notify_user = %+v, want count=1 by_source[dot]=1", got)
	}
	items := getTestNotifications(t, s)
	if len(items) != 1 {
		t.Fatalf("notifications = %d, want 1: %+v", len(items), items)
	}
	if items[0].Kind != assistantwire.NotificationKindNotifyUser || items[0].Source != "phone_notify" ||
		items[0].Title != "Build green" || items[0].Body != "All checks passed" ||
		string(items[0].MachineID) != "server" || string(items[0].SessionID) != "dot-chat" ||
		items[0].ConversationTitle != "Release monitor" || items[0].Held || items[0].HeldReason != "" ||
		items[0].Ack.State != assistantwire.NotificationAckUnhandled {
		t.Fatalf("unexpected assistant notification record: %+v", items[0])
	}

	// 2. Ordinary coding Agent (assistant == false) calling phone_notify with an allowed trigger (P0) succeeds -> also recorded in both.
	res = s.mcpCall(ctx, "server", "agent-1", "phone_notify", json.RawMessage(`{"title":"Tests done","body":"Suite finished","push_level":"P0"}`), false)
	if res.IsError {
		t.Fatalf("agent phone_notify failed: %+v", res)
	}
	s.waitWorkEvents()

	ns, err = s.northStar().ReadWindow(ctx, before, time.Now().UTC().Add(time.Second), time.Time{}, time.UTC, time.Time{})
	if err != nil {
		t.Fatalf("ReadWindow after agent call: %v", err)
	}
	if got := ns.Interruptions.Categories[northstar.CategoryNotifyUser]; got.Count != 2 || got.BySource[northstar.FromDot] != 1 || got.BySource[northstar.FromOtherSession] != 1 {
		t.Fatalf("after agent phone_notify, north star notify_user = %+v, want count=2 dot=1 session=1", got)
	}
	items = getTestNotifications(t, s)
	if len(items) != 2 {
		t.Fatalf("notifications after agent call = %d, want 2: %+v", len(items), items)
	}
	var agentRec *assistantwire.NotificationRecord
	for i := range items {
		if string(items[i].SessionID) == "agent-1" {
			agentRec = &items[i]
			break
		}
	}
	if agentRec == nil {
		t.Fatalf("missing notification record for ordinary Agent session: %+v", items)
	}
	if agentRec.Kind != assistantwire.NotificationKindNotifyUser || agentRec.Source != "phone_notify" ||
		agentRec.Title != "Tests done" || agentRec.Body != "Suite finished" ||
		string(agentRec.MachineID) != "server" || agentRec.ConversationTitle != "Build runner" {
		t.Fatalf("unexpected agent notification record: %+v", *agentRec)
	}

	// 3. Redacted health conversation records the redacted notice text and space, never raw health text.
	res = s.mcpCall(ctx, "server", "sleep-chat", "phone_notify", json.RawMessage(`{"title":"Blood pressure","body":"150/95 today","push_level":"P0"}`), true)
	if res.IsError {
		t.Fatalf("health phone_notify failed: %+v", res)
	}
	s.waitWorkEvents()

	wantTitle, wantBody := spaceNotice(i18n.Lang("en"))
	items = getTestNotifications(t, s)
	var healthRec *assistantwire.NotificationRecord
	for i := range items {
		if string(items[i].SessionID) == "sleep-chat" {
			healthRec = &items[i]
			break
		}
	}
	if healthRec == nil {
		t.Fatalf("missing notification record for health conversation: %+v", items)
	}
	if healthRec.Title != wantTitle || healthRec.Body != wantBody || healthRec.Space != SpaceHealth || healthRec.Source != "phone_notify" {
		t.Fatalf("health notification record = %+v, want redacted title=%q body=%q space=%q", *healthRec, wantTitle, wantBody, SpaceHealth)
	}

	// 4. Other phone tools (not phone_notify) never record a notification or notify_user interruption.
	res = s.mcpCall(ctx, "server", "dot-chat", "phone_device_info", json.RawMessage(`{}`), true)
	if res.IsError {
		t.Fatalf("phone_device_info failed: %+v", res)
	}
	s.waitWorkEvents()
	if got := len(getTestNotifications(t, s)); got != 3 {
		t.Fatalf("phone_device_info added a notification record: got %d, want 3", got)
	}
	ns, err = s.northStar().ReadWindow(ctx, before, time.Now().UTC().Add(time.Second), time.Time{}, time.UTC, time.Time{})
	if err != nil {
		t.Fatalf("ReadWindow after phone_device_info: %v", err)
	}
	if got := ns.Interruptions.Categories[northstar.CategoryNotifyUser].Count; got != 3 {
		t.Fatalf("phone_device_info incremented notify_user count: got %d, want 3", got)
	}
}

func TestPhoneNotifyDoesNotRecordFailures(t *testing.T) {
	cases := []struct {
		name      string
		assistant bool
		answer    func(json.RawMessage) (any, error)
	}{
		{
			name:      "phone denied notification permission",
			assistant: true,
			answer: func(json.RawMessage) (any, error) {
				return proto.TextResult("Notifications are turned off on the phone.", true), nil
			},
		},
		{
			name:      "phone timed out",
			assistant: false,
			answer: func(json.RawMessage) (any, error) {
				return proto.TextResult("Timed out waiting for the phone.", true), nil
			},
		},
		{
			name:      "hub app call error",
			assistant: true,
			answer: func(json.RawMessage) (any, error) {
				return nil, errors.New("phone link unavailable")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
			f.sessions["server"] = []proto.Session{
				{MachineID: "server", SessionID: "chat-1", Cwd: "/home/me/.persona/assistant", Assistant: tc.assistant, Title: "Chat"},
			}
			f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, tc.answer)
			st := &phoneNotifyTestStore{}
			s := newServiceOn(t, f, st)
			setSettings(t, s, func(v *Settings) { v.MachineID = "server" })

			res := s.mcpCall(ctx, "server", "chat-1", "phone_notify", json.RawMessage(`{"title":"Alert","body":"Something happened","push_level":"P0"}`), tc.assistant)
			if !res.IsError {
				t.Fatalf("expected error result, got %+v", res)
			}
			if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 1 {
				t.Fatalf("phone calls = %d, want 1 (call must reach AppPhone before failing)", len(calls))
			}
			s.waitWorkEvents()

			events, err := st.WorkEvents(ctx, time.Time{})
			if err != nil {
				t.Fatalf("WorkEvents: %v", err)
			}
			for _, e := range events {
				if e.Kind == northstar.NotifyEventKind {
					t.Fatalf("failed phone_notify recorded north-star event: %+v", e)
				}
			}
			if items := getTestNotifications(t, s); len(items) != 0 {
				t.Fatalf("failed phone_notify recorded notifications: %+v", items)
			}
		})
	}
}

func TestPhoneNotifyRefusedInPageRoutineConversation(t *testing.T) {
	ctx := context.Background()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	f.sessions["server"] = []proto.Session{
		{MachineID: "server", SessionID: "rt-page-1", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Dashboard poll"},
		{MachineID: "server", SessionID: "rt-plain-1", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Plain routine"},
	}
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneTools, func(json.RawMessage) (any, error) {
		return map[string]any{
			"tools": []proto.Tool{
				{Name: "phone_notify"},
				{Name: "phone_device_info"},
			},
		}, nil
	})
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
		return proto.TextResult(`{"scheduled":true,"delay_seconds":0}`, false), nil
	})
	st := &phoneNotifyTestStore{}
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) { v.MachineID = "server" })

	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatalf("lockedSchedule: %v", err)
	}
	sc.Tasks = []schedule.Task{
		{ID: "rt_page", PageID: "page-1", Title: "Health Poll", RunMachineID: "server", RunSessionID: "rt-page-1"},
		{ID: "rt_plain", Title: "Plain Poll", RunMachineID: "server", RunSessionID: "rt-plain-1"},
	}
	sc.Mu.Unlock()

	// Tool listing hides phone_notify alongside notify_user for a page-bound routine conversation.
	listed := s.sessionMCPTools(ctx, "server", "rt-page-1", true, false)
	if slices.ContainsFunc(listed, func(tl proto.Tool) bool { return tl.Name == "phone_notify" }) {
		t.Fatalf("phone_notify must not be listed to a dashboard page routine conversation")
	}
	if !slices.ContainsFunc(listed, func(tl proto.Tool) bool { return tl.Name == "phone_device_info" }) {
		t.Fatalf("unrelated phone_device_info should stay listed to a dashboard page routine conversation")
	}

	// Direct call in the page routine conversation is refused with the same guidance as notify_user.
	notifyRes := s.mcpCall(ctx, "server", "rt-page-1", "notify_user", json.RawMessage(`{"title":"Alert","body":"High load"}`), true)
	if !notifyRes.IsError {
		t.Fatalf("expected notify_user refusal for page routine, got %+v", notifyRes)
	}
	const wantRefusal = "phone_notify is not available to a dashboard routine; update the dashboard with page patch and Persona handles alerts"
	if gotNotify := toolText(notifyRes); gotNotify != "notify_user is not available to a dashboard routine; update the dashboard with page patch and Persona handles alerts" {
		t.Fatalf("unexpected notify_user refusal baseline: %q", gotNotify)
	}

	for _, assistantFlag := range []bool{true, false} {
		res := s.mcpCall(ctx, "server", "rt-page-1", "phone_notify", json.RawMessage(`{"title":"Alert","body":"High load"}`), assistantFlag)
		if !res.IsError {
			t.Fatalf("phone_notify (assistant=%v) should be refused for page routine, got %+v", assistantFlag, res)
		}
		if got := toolText(res); got != wantRefusal {
			t.Fatalf("phone_notify refusal (assistant=%v) = %q, want %q", assistantFlag, got, wantRefusal)
		}
	}
	s.waitWorkEvents()

	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("refused page routine phone_notify still reached phone: %+v", calls)
	}
	events, err := st.WorkEvents(ctx, time.Time{})
	if err != nil {
		t.Fatalf("WorkEvents: %v", err)
	}
	for _, e := range events {
		if e.Kind == northstar.NotifyEventKind {
			t.Fatalf("refused page routine phone_notify recorded north-star event: %+v", e)
		}
	}
	if items := getTestNotifications(t, s); len(items) != 0 {
		t.Fatalf("refused page routine phone_notify recorded notifications: %+v", items)
	}

	// A non-page routine conversation still lists and delivers phone_notify normally, and records it.
	plainListed := s.sessionMCPTools(ctx, "server", "rt-plain-1", true, false)
	if !slices.ContainsFunc(plainListed, func(tl proto.Tool) bool { return tl.Name == "phone_notify" }) {
		t.Fatalf("phone_notify should remain listed to a non-page routine conversation")
	}
	plainRes := s.mcpCall(ctx, "server", "rt-plain-1", "phone_notify", json.RawMessage(`{"title":"Digest","body":"Ready"}`), true)
	if plainRes.IsError {
		t.Fatalf("non-page routine phone_notify failed: %+v", plainRes)
	}
	s.waitWorkEvents()
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 1 {
		t.Fatalf("non-page routine phone calls = %d, want 1", len(calls))
	}
	if items := getTestNotifications(t, s); len(items) != 1 || items[0].Source != "phone_notify" {
		t.Fatalf("non-page routine notifications = %+v, want 1 phone_notify record", items)
	}
}
