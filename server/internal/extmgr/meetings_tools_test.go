package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/meetings"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// The assistant's meeting tools (meetings_tools.go): offered while a provider can join meetings, to the assistant and
// never to Agents or guests; a booking made through them is kept with the source chat, shown by the apps' routes like
// any other and audited by the assistant.
func TestMeetingToolsAreTheAssistantsWhileAProviderCanJoin(t *testing.T) {
	w := newBotWorld(t)
	w.h.meetingsRoutes(w.mux.(*http.ServeMux))
	w.pair(t)
	svc := installFakeMeetingService(w.h)
	ctx := t.Context()
	offered := func(assistant bool) []string {
		agents, own := w.h.AgentTools(ctx, assistant)
		var out []string
		for _, tl := range append(agents, own...) {
			if isMeetingTool(tl.Name) {
				out = append(out, tl.Name)
			}
		}
		return out
	}
	call := func(ctx context.Context, name, args string) (map[string]any, proto.ToolResult) {
		t.Helper()
		res, handled := w.h.CallTool(ctx, "mac", "sess-main", name, json.RawMessage(args), true)
		if !handled {
			t.Fatalf("%s was not handled", name)
		}
		out := map[string]any{}
		_ = json.Unmarshal([]byte(res.Content[0].Text), &out)
		return out, res
	}

	// No provider: nothing offered, and a call from an older list is refused, saying why.
	if got := offered(true); len(got) != 0 {
		t.Fatalf("offered without a provider: %v", got)
	}
	if out, res := call(ctx, meetings.ToolBookings, `{}`); !res.IsError || out["code"] != codeMeetingsOff || out["message"] == "" {
		t.Fatalf("bookings without a provider: %+v", res)
	}

	svc.provider = routeProvider{start: time.Now().Add(26 * time.Hour).Truncate(time.Second)}
	if got := offered(true); !slices.Equal(got, meetings.ToolNames()) {
		t.Fatalf("offered with a provider: %v", got)
	}
	if got := offered(false); len(got) != 0 {
		t.Fatalf("Agents got %v", got)
	}
	for _, name := range meetings.ToolNames() {
		known, reads := w.h.ToolAccess(name)
		if !known || reads != (name == meetings.ToolUpcoming || name == meetings.ToolBookings) {
			t.Errorf("ToolAccess(%s) = %v, %v", name, known, reads)
		}
	}
	if _, handled := w.h.CallTool(ctx, "mac", "sess-agent", meetings.ToolBook, json.RawMessage(`{"event_id":"ev_1"}`), false); handled {
		t.Fatal("an Agent's call was handled")
	}
	guest := connector.WithToolCallScope(ctx, false, true)
	if res, _ := w.h.CallTool(guest, "mac", "sess-guest", meetings.ToolBook, json.RawMessage(`{"event_id":"ev_1"}`), true); !res.IsError ||
		!strings.Contains(res.Content[0].Text, "not offered") {
		t.Fatalf("a guest's call = %+v", res)
	}

	// Every weekly from now on, asked in the chat.
	out, res := call(ctx, meetings.ToolBook, `{"title":"weekly","repeat":"series"}`)
	booking, _ := out["booking"].(map[string]any)
	if res.IsError || out["status"] != "booked" || booking["source"] != "chat" || booking["repeat"] != "series" {
		t.Fatalf("book = %s", res.Content[0].Text)
	}
	id, _ := booking["id"].(string)
	code, list := w.doAsCaller(t, ownApp, "GET", "/api/v1/meetings/bookings", "")
	if b, _ := list["bookings"].([]any); code != http.StatusOK || len(b) != 1 || b[0].(map[string]any)["source"] != "chat" ||
		b[0].(map[string]any)["id"] != id {
		t.Fatalf("the apps' list = %d %v", code, list)
	}
	w.audited(t, auditMeetingsBook, func(detail string) {
		if !strings.Contains(detail, `"source":"chat"`) || !strings.Contains(detail, `"repeat":"series"`) || strings.Contains(detail, "Weekly") {
			t.Errorf("book audit %s", detail)
		}
	})
	// A passcode given for it now is answered and audited as a change, never the passcode itself.
	if out, res := call(ctx, meetings.ToolBook, `{"title":"weekly","repeat":"series","passcode":"2468"}`); res.IsError ||
		out["status"] != "passcode_changed" {
		t.Fatalf("a new passcode = %s", res.Content[0].Text)
	}
	st := w.h.store.(*botStore)
	st.mu.Lock()
	last, _ := json.Marshal(st.audit[len(st.audit)-1])
	st.mu.Unlock()
	if !strings.Contains(string(last), auditMeetingsBook) || !strings.Contains(string(last), `"passcode":"changed"`) || strings.Contains(string(last), "2468") {
		t.Fatalf("passcode audit %s", last)
	}
	if out, res := call(ctx, meetings.ToolUpcoming, `{}`); res.IsError || out["status"] != "ok" {
		t.Fatalf("upcoming = %s", res.Content[0].Text)
	}
	if out, res := call(ctx, meetings.ToolCancel, `{"booking_id":"`+id+`","scope":"series"}`); res.IsError || out["status"] != "cancelled" {
		t.Fatalf("cancel = %s", res.Content[0].Text)
	}
	w.audited(t, auditMeetingsBookCancel, func(detail string) {
		if !strings.Contains(detail, `"source":"chat"`) {
			t.Errorf("cancel audit %s", detail)
		}
	})
}

// Turning Join online meetings on or off, and the owner leaving, tell the running conversations their tools changed:
// the meeting tools come and go with them.
func TestTurningJoiningOnOrOffRelistsTheAssistantsTools(t *testing.T) {
	w := newBotWorld(t)
	w.pair(t)
	changed := 0
	w.h.opts.MCPToolsChanged = func() { changed++ }
	for i, body := range []string{`{"features":{"meetings":true}}`, `{"features":{"cards":false}}`, `{"features":{"meetings":false}}`,
		`{"features":{"meetings":true}}`, ""} {
		method, path := "PUT", "/api/v1/bots/feishu"
		if body == "" {
			method, path = "DELETE", "/api/v1/bots/feishu/owner"
		}
		if code := w.doAs(t, "dev_phone", method, path, body); code != http.StatusOK {
			t.Fatalf("%s %s: %d", method, body, code)
		}
		if want := []int{1, 1, 2, 3, 4}[i]; changed != want {
			t.Fatalf("after %s %s the tools were relisted %d times, want %d", method, body, changed, want)
		}
	}
}

// The meeting tools are found through tool search: no scene's core, legacy core or compact surface lists them, so
// every scene defers them, with folding on or off, and the core prompt does not carry them.
func TestMeetingToolsAreDeferredInEveryScene(t *testing.T) {
	names := append([]string{"ask_user", "notify_user"}, meetings.ToolNames()...)
	for _, scene := range toolfold.AllScenes() {
		for _, core := range [][]string{toolfold.Core(scene), toolfold.SOTACoreForScene(scene), toolfold.LegacyCoreTools,
			toolfold.LegacyLeaderCoreTools, toolfold.WorkGuideTools} {
			for _, name := range meetings.ToolNames() {
				if slices.Contains(core, name) {
					t.Errorf("%s: %s is in a core set", scene.Name(), name)
				}
			}
		}
		for _, folding := range []bool{false, true} {
			plan := toolfold.Decide(toolfold.NewInput(scene, names, toolfold.WithDeferring(true), toolfold.WithFolding(folding),
				toolfold.WithLeader(true), toolfold.WithTaskKernel(true)))
			for i := 2; i < len(names); i++ {
				if !plan.DeferAt(i) {
					t.Errorf("%s (folding %v): %s is loaded up front", scene.Name(), folding, names[i])
				}
			}
		}
	}
}
