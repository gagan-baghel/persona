//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// flakyPhoneHub fails the phone's tool list while fails is not 0 (counting down; below 0: always), then lists tools.
type flakyPhoneHub struct {
	Hub   Hub
	mu    sync.Mutex
	fails int
	asked int
	tools []proto.Tool
}

func (h *flakyPhoneHub) appCall(ctx context.Context, p AppCall) (json.RawMessage, error) {
	if p.AppID != assistantwire.AppPhone || p.Method != assistantwire.PhoneTools {
		return h.Hub.AppCall(ctx, p)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.fails != 0 {
		if h.fails > 0 {
			h.fails--
		}
		return nil, errors.New("the hub's link is down")
	}
	return json.Marshal(map[string]any{"tools": h.tools})
}

func (h *flakyPhoneHub) set(fails int, tools ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fails, h.asked, h.tools = fails, 0, []proto.Tool{}
	for _, name := range tools {
		h.tools = append(h.tools, proto.Tool{Name: name})
	}
}

func (h *flakyPhoneHub) askedTimes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

func flakyPhoneService(t *testing.T) (*Service, *flakyPhoneHub) {
	t.Helper()
	retry := phoneToolRetry
	phoneToolRetry = time.Millisecond
	t.Cleanup(func() { phoneToolRetry = retry })
	h := &flakyPhoneHub{Hub: newFakeHub()}
	return New(Options{Hub: &hubOver{Hub: h.Hub, appCall: h.appCall}, Logf: t.Logf}), h
}

func phoneToolNames(tools []proto.Tool) []string {
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestAssistantInstructionsRequireDevicePhoneTools(t *testing.T) {
	s, h := flakyPhoneService(t)
	h.set(0, "phone_write_queue_list", "phone_write_queue_cancel", "mail_search")
	withoutPhone := s.claudeMD(context.Background(), "", false)
	for _, unwanted := range []string{"- **iPhone**", "phone_reminders_create", "phone_calendar_events", "快捷指令只能", "家庭设备先"} {
		if strings.Contains(withoutPhone, unwanted) {
			t.Errorf("queue-only tools still inject phone procedure %q", unwanted)
		}
	}

	// Android-style basic phone tools must not inject iPhone location-reminder or system-op procedures.
	h.set(0, "phone_device_info", "phone_notify", "phone_notifications_list", "phone_health_summary", "phone_workouts_recent", "phone_workout_detail")
	withAndroidBasic := s.claudeMD(context.Background(), "", false)
	if !strings.Contains(withAndroidBasic, "- **iPhone**") {
		t.Error("basic device phone tools lost phone overview line")
	}
	for _, unwanted := range []string{"phone_reminders_create", "phone_maps_route", "快捷指令只能", "家庭设备先", "occurrence_start"} {
		if strings.Contains(withAndroidBasic, unwanted) {
			t.Errorf("basic device phone tools injected unavailable iPhone procedure %q", unwanted)
		}
	}

	h.set(0, "phone_reminders_create", "phone_reminders_list")
	withReminders := s.claudeMD(context.Background(), "", false)
	for _, want := range []string{"- **iPhone**", "phone_reminders_create"} {
		if !strings.Contains(withReminders, want) {
			t.Errorf("reminder phone tools lost procedure %q", want)
		}
	}
	for _, unwanted := range []string{"iPhone 日历（`phone_calendar_events`）", "phone_maps_route", "快捷指令只能", "家庭设备先"} {
		if strings.Contains(withReminders, unwanted) {
			t.Errorf("reminder-only phone tools injected unrelated procedure %q", unwanted)
		}
	}

	h.set(0, "phone_maps_route", "phone_shortcuts_run")
	withSystemOps := s.claudeMD(context.Background(), "", false)
	for _, want := range []string{"- **iPhone**", "phone_maps_route", "快捷指令只能", "家庭设备先"} {
		if !strings.Contains(withSystemOps, want) {
			t.Errorf("system-op phone tools lost procedure %q", want)
		}
	}
	if strings.Contains(withSystemOps, "phone_reminders_create") {
		t.Error("system-op phone tools injected unavailable location-reminder procedure")
	}

	h.set(0, "phone_device_info", "phone_calendar_events", "phone_calendar_update_event")
	withBasicAndCalendarWrite := s.claudeMD(context.Background(), "", false)
	for _, want := range []string{"- **iPhone**", "occurrence_start", "`span` 只在用户说了「以后都…」时用 `future`"} {
		if !strings.Contains(withBasicAndCalendarWrite, want) {
			t.Errorf("basic + calendar write lost safeguard %q", want)
		}
	}
	for _, unwanted := range []string{"phone_reminders_create", "phone_maps_route", "快捷指令只能", "家庭设备先"} {
		if strings.Contains(withBasicAndCalendarWrite, unwanted) {
			t.Errorf("basic + calendar write injected unrelated iPhone procedure %q", unwanted)
		}
	}

	h.set(0, "phone_calendar_events")
	withCalendar := s.claudeMD(context.Background(), "", false)
	if !strings.Contains(withCalendar, "手机日历（`phone_calendar_events`）") {
		t.Error("the available phone calendar is missing from schedule guidance")
	}
	for _, unwanted := range []string{"- **iPhone**", "phone_reminders_create", "快捷指令只能", "家庭设备先"} {
		if strings.Contains(withCalendar, unwanted) {
			t.Errorf("calendar-only tools still inject unrelated phone procedure %q", unwanted)
		}
	}

	h.set(0, "phone_calendar_create_event")
	if withCreate := s.claudeMD(context.Background(), "", false); strings.Contains(withCreate, "phone_reminders_create") ||
		strings.Contains(withCreate, "手机日历（`phone_calendar_events`）") || strings.Contains(withCreate, "occurrence_start") {
		t.Error("calendar create alone injected reminder, query, or update procedures")
	}

	h.set(0, "phone_calendar_events", "phone_calendar_update_event", "phone_calendar_delete_event")
	withCalendarWrites := s.claudeMD(context.Background(), "", false)
	for _, want := range []string{"occurrence_start", "`span` 只在用户说了「以后都…」时用 `future`"} {
		if !strings.Contains(withCalendarWrites, want) {
			t.Errorf("calendar update/delete lost safeguard %q", want)
		}
	}
	for _, unwanted := range []string{"phone_contacts_search", "phone_reminders_create", "快捷指令只能", "家庭设备先"} {
		if strings.Contains(withCalendarWrites, unwanted) {
			t.Errorf("calendar update/delete injected unrelated procedure %q", unwanted)
		}
	}
}

// A conversation that starts while the hub's link comes back still gets the phone's tools (#6422).
func TestPhoneToolsAskTheHubAgain(t *testing.T) {
	s, h := flakyPhoneService(t)
	h.set(2, "phone_reminders_create")
	if got := phoneToolNames(s.phoneTools(context.Background())); !slices.Equal(got, []string{"phone_reminders_create"}) {
		t.Fatalf("tools = %v", got)
	}
	if n := h.askedTimes(); n != 3 {
		t.Fatalf("asked %d times, want 3", n)
	}
	// The conversation's list itself carries them.
	h.set(1, "phone_reminders_create")
	if got := phoneToolNames(s.mcpTools(context.Background(), false)); !slices.Contains(got, "phone_reminders_create") {
		t.Fatalf("mcpTools = %v", got)
	}
}

// A hub that keeps failing: the list it last gave, not none for the conversation's whole life.
func TestPhoneToolsTakeTheHubsLastList(t *testing.T) {
	s, h := flakyPhoneService(t)
	h.set(0, "phone_reminders_create", "phone_location_current")
	s.phoneTools(context.Background())
	h.set(-1)
	if got := phoneToolNames(s.phoneTools(context.Background())); !slices.Equal(got, []string{"phone_reminders_create", "phone_location_current"}) {
		t.Fatalf("tools = %v", got)
	}
	if n := h.askedTimes(); n != phoneToolTries {
		t.Fatalf("asked %d times, want %d", n, phoneToolTries)
	}
}

// What the hub answers is what the phone offers now: an empty list (every source turned off) replaces the kept one.
func TestPhoneToolsAnEmptyAnswerIsKeptToo(t *testing.T) {
	s, h := flakyPhoneService(t)
	h.set(0, "phone_reminders_create")
	s.phoneTools(context.Background())
	h.set(0)
	if got := s.phoneTools(context.Background()); len(got) != 0 {
		t.Fatalf("tools = %v, want none", phoneToolNames(got))
	}
	h.set(-1)
	if got := s.phoneTools(context.Background()); len(got) != 0 {
		t.Fatalf("after a failure: %v, want the empty list kept", phoneToolNames(got))
	}
}

// A manager the hub never answered has nothing to fall back on; a request that stopped waiting is not retried.
func TestPhoneToolsNoneBeforeTheHubAnswered(t *testing.T) {
	s, h := flakyPhoneService(t)
	h.set(-1)
	if got := s.phoneTools(context.Background()); got != nil {
		t.Fatalf("tools = %v, want none", phoneToolNames(got))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.set(-1)
	s.phoneTools(ctx)
	if n := h.askedTimes(); n != 1 {
		t.Fatalf("a cancelled request asked %d times, want 1", n)
	}
}

// The model-facing create result names the attested phone that executed it, without losing the quick-result payload.
func TestPhoneCreateResultsNameExecutingDevice(t *testing.T) {
	for _, tc := range []struct {
		name, tool, payload        string
		sourceName, sourcePlatform string
	}{
		{
			name: "Android calendar", tool: "phone_calendar_create_event",
			payload:        `{"id":"E1","title":"Dentist","start":"2026-11-13T15:30:00Z","end":"2026-11-13T16:00:00Z","calendar":"Personal"}`,
			sourceName:     "Pixel 9",
			sourcePlatform: "android",
		},
		{
			name: "iOS reminder", tool: "phone_reminders_create",
			payload:        `{"id":"R1","title":"Call","due":"2026-11-13T15:30:00Z","list":"Personal"}`,
			sourceName:     "Work iPhone",
			sourcePlatform: "ios",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHub()
			h.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
				return map[string]any{
					"content":                []proto.Content{{Type: "text", Text: tc.payload}},
					"is_error":               false,
					"source_device_name":     tc.sourceName,
					"source_device_platform": tc.sourcePlatform,
				}, nil
			})
			s := newTestService(t, h)
			result := s.mcpCall(context.Background(), "server", "s1", tc.tool, json.RawMessage(`{}`), false)
			if result.IsError || len(result.Content) != 1 || result.Content[0].Type != "text" {
				t.Fatalf("create result = %+v", result)
			}
			var got, want map[string]any
			if err := json.Unmarshal([]byte(toolText(result)), &got); err != nil {
				t.Fatalf("create result text is not JSON: %q: %v", toolText(result), err)
			}
			if err := json.Unmarshal([]byte(tc.payload), &want); err != nil {
				t.Fatal(err)
			}
			want["source_device_name"], want["source_device_platform"] = tc.sourceName, tc.sourcePlatform
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("create result text = %s, want %s", gotJSON, wantJSON)
			}
		})
	}
}
