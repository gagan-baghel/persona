package knowledge

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The settings document: off until saved, the user's alone, validated, compare-and-swap on the switch.
func TestKBOrganizingSettingsRoutes(t *testing.T) {
	f := newFakeHub()
	st := newKBStore()
	s := kbServiceOn(t, f, st, t.TempDir(), nil)
	call := func(method, body, role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/kb/organizing/settings", strings.NewReader(body))
		if role != "" {
			r.Header.Set(assistantwire.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	doc := func(w *httptest.ResponseRecorder) kbOrganizingDoc {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body)
		}
		var d kbOrganizingDoc
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := doc(call("GET", "", "full")); d.Enabled || d.Limits == nil || d.Limits.DailyTopics != 20 || d.Limits.DailyCalls != 16 {
		t.Fatalf("nothing saved: %+v", d)
	}
	if s.kbOrganizingNow().Enabled {
		t.Fatal("organizing is on with nothing saved")
	}
	if d := doc(call("PUT", `{"enabled":true,"expected_enabled":false}`, "full")); !d.Enabled {
		t.Fatalf("PUT: %+v", d)
	}
	if !s.kbOrganizingNow().Enabled {
		t.Fatal("the lane does not see the switch at once")
	}
	var stored json.RawMessage
	if ok, err := st.Setting(context.Background(), OrganizingKey, &stored); !ok || err != nil || !strings.Contains(string(stored), `"enabled":true`) {
		t.Fatalf("stored %s %v %v", stored, ok, err)
	}
	if w := call("PUT", `{"enabled":false,"expected_enabled":false}`, "full"); w.Code != 409 {
		t.Fatalf("a stale compare-and-swap: HTTP %d", w.Code)
	}
	if !s.kbOrganizingNow().Enabled {
		t.Fatal("a refused PUT changed the switch")
	}
	if d := doc(call("PUT", `{"enabled":true,"limits":{"daily_topics":5}}`, "")); d.Limits.DailyTopics != 5 || d.Limits.DailyCalls != 16 {
		t.Fatalf("limits: %+v", d)
	}
	if d := doc(call("PUT", `{"enabled":true}`, "full")); d.Limits.DailyTopics != 5 { // not sent: as they were
		t.Fatalf("limits not sent were changed: %+v", d)
	}
	for name, body := range map[string]string{
		"no switch":       `{}`,
		"unknown field":   `{"enabled":true,"weekly":true}`,
		"too many topics": `{"enabled":true,"limits":{"daily_topics":61}}`,
		"negative calls":  `{"enabled":true,"limits":{"daily_calls":-1}}`,
		"not json":        `{"enabled":`,
	} {
		if w := call("PUT", body, "full"); w.Code != 400 {
			t.Errorf("%s: HTTP %d", name, w.Code)
		}
	}
	// Not an extension's, not a read-only device's: neither to read nor to write.
	for _, role := range []string{roleExtension, "readonly", "guest"} {
		if w := call("GET", "", role); w.Code != 403 {
			t.Errorf("GET as %s: HTTP %d", role, w.Code)
		}
		if w := call("PUT", `{"enabled":false}`, role); w.Code != 403 {
			t.Errorf("PUT as %s: HTTP %d", role, w.Code)
		}
	}
	if !s.kbOrganizingNow().Enabled {
		t.Fatal("a refused caller changed the switch")
	}
	// A database that cannot be read reads as off, even after it was on.
	s.kb.organizing.cur.Store(nil)
	st.setDown(true)
	if s.kbOrganizingNow().Enabled {
		t.Fatal("organizing is on while its settings cannot be read")
	}
}

// The routes are the user's, relayed by the hub like the selection's; they come from the knowledge domain's own file
// (assistantwire/kb_rpc.go), not the central literal in bus.go, which takes no new name.
func TestKBOrganizingRoutesAreRegistered(t *testing.T) {
	for _, pattern := range []string{"GET /api/v1/kb/organizing/settings", "PUT /api/v1/kb/organizing/settings"} {
		if !slices.Contains(assistantwire.Routes, pattern) {
			t.Errorf("%s is not among the relayed routes", pattern)
		}
	}
}
