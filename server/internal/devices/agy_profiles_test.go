package devices

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyProfileUsageDoesNotBorrowDefaultOrSiblingWindows(t *testing.T) {
	read := func(source, model string, used float64) proto.UsageAccount {
		return proto.UsageAccount{Local: true, Origin: "box/source/" + source, Windows: []proto.UsageWindow{
			{Model: model, WindowMinutes: 300, UsedPercent: used},
		}}
	}
	profiles := []assistantwire.AgyProfileView{{Launcher: "agy"}, {ID: "one", Launcher: "agy@one"}, {ID: "two", Launcher: "agy@two"}}
	addAgyProfileUsage(profiles, []proto.UsageAccount{{Provider: "antigravity", LocalReadings: []proto.UsageAccount{
		read("runtime:agy", "gemini", 12),
		read("agy-profile:one", "gemini", 40),
		read("agy-profile:two", "claude/gpt", 84),
	}}}, "box")
	if a, b, c := profiles[0], profiles[1], profiles[2]; a.Gemini5h == nil || *a.Gemini5h != 12 ||
		b.Gemini5h == nil || *b.Gemini5h != 40 || b.ClaudeGPT5h != nil ||
		c.Gemini5h != nil || c.ClaudeGPT5h == nil || *c.ClaudeGPT5h != 84 {
		t.Fatalf("readings crossed accounts: %+v", profiles)
	}
}

func TestAgyProfilesHTTPRejectsUnknownInputBeforeCallingNode(t *testing.T) {
	d := newTestDevices(t)
	node := &testNode{}
	connectedMachine(t, d, "box", node)
	handler := d.Handler(http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/machines/box/agy-profiles", strings.NewReader(`{"token":"fixture"}`))
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	if out.Code != http.StatusBadRequest || strings.Contains(out.Body.String(), "fixture") || len(node.seen("agy.profiles")) != 0 {
		t.Fatalf("unexpected response or node calls: %d %s %v", out.Code, out.Body, node.seen("agy.profiles"))
	}
}

func TestAgyProfileUsageTakesMaxNonExpiredWindowPerScope(t *testing.T) {
	now := time.Now()
	future := now.Add(2 * time.Hour)
	past := now.Add(-10 * time.Minute)
	profiles := []assistantwire.AgyProfileView{{ID: "one", Launcher: "agy@one"}}
	addAgyProfileUsage(profiles, []proto.UsageAccount{{
		Provider: "antigravity",
		LocalReadings: []proto.UsageAccount{{
			Local:  true,
			Origin: "box/source/agy-profile:one",
			Windows: []proto.UsageWindow{
				{Model: "Gemini Models", WindowMinutes: 300, UsedPercent: 92, ResetsAt: &future},
				{Model: "gemini", WindowMinutes: 300, UsedPercent: 8, ResetsAt: &future},
				{Model: "Gemini Models", WindowMinutes: 300, UsedPercent: 99, ResetsAt: &past},
				{Model: "Claude and GPT models", WindowMinutes: 300, UsedPercent: 85, ResetsAt: &future},
				{Model: "Third party", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &future},
				{Model: "Partner models", WindowMinutes: 300, UsedPercent: 100, ResetsAt: &past},
			},
		}},
	}}, "box")
	got := profiles[0]
	if got.Gemini5h == nil || *got.Gemini5h != 92 {
		t.Fatalf("Gemini5h = %v, want 92", got.Gemini5h)
	}
	if got.ClaudeGPT5h == nil || *got.ClaudeGPT5h != 85 {
		t.Fatalf("ClaudeGPT5h = %v, want 85", got.ClaudeGPT5h)
	}
}

func TestAgyProfilesHTTPMapsConflictAndNotFound(t *testing.T) {
	for _, tc := range []struct {
		code       string
		wantStatus int
	}{
		{"already_exists", http.StatusConflict},
		{"not_found", http.StatusNotFound},
	} {
		out := httptest.NewRecorder()
		writeAgyProfilesError(out, &rpc.Error{Code: tc.code, Message: "profile error"})
		if out.Code != tc.wantStatus {
			t.Fatalf("code %q -> HTTP %d, want %d (body=%s)", tc.code, out.Code, tc.wantStatus, out.Body.String())
		}
	}
}
