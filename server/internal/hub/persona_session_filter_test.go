package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Per-computer Persona session filter routes (#26244) relay to the computer's owning manager, return 404 for unknown
// computers without calling any manager, keep the legacy manager-wide routes working via ?manager= / default, and
// enforce machine ownership on persona_session_filter broadcasts carrying machine_id.
func TestMachinePersonaSessionFilterRelaysByManagerAndChecksBroadcastOwnership(t *testing.T) {
	h := newTestHub(t)
	h.store = newMemStore()
	h.bus.idents = &memIdents{}
	h.cfg.Machines = []MachineConfig{
		{ID: "ma", Name: "ma", Kind: "local"},
		{ID: "mb", Name: "mb", Kind: "local"},
	}
	for _, cfg := range h.cfg.Machines {
		m := newMachine(h, cfg)
		m.managed = true
		m.connected = true
		registerMachine(h, m)
	}

	busMux := http.NewServeMux()
	h.busRoutes(busMux)
	srv := httptest.NewServer(busMux)
	t.Cleanup(srv.Close)

	type recorded struct {
		manager string
		method  string
		path    string
		role    string
	}
	var mu sync.Mutex
	var calls []recorded
	handlerFor := func(managerID string) func(string, json.RawMessage) (any, error) {
		return func(method string, raw json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return map[string]any{}, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			role := ""
			if vals := req.Header[assistantwire.RoleHeader]; len(vals) > 0 {
				role = vals[0]
			}
			mu.Lock()
			calls = append(calls, recorded{manager: managerID, method: req.Method, path: req.Path, role: role})
			mu.Unlock()
			body, _ := json.Marshal(map[string]any{"who": managerID, "path": req.Path})
			return assistantwire.HTTPResponse{
				Status: http.StatusOK,
				Header: map[string][]string{"Content-Type": {"application/json"}},
				Body:   body,
			}, nil
		}
	}

	tokenA, err := h.createBusToken(context.Background(), assistantwire.AssistantID, "Default manager")
	if err != nil {
		t.Fatal(err)
	}
	tokenB, err := h.createBusToken(context.Background(), "m-0b0b0b", "Second manager")
	if err != nil {
		t.Fatal(err)
	}
	connectGuardManagerWith(t, srv.URL, assistantwire.AssistantID, tokenA, handlerFor(assistantwire.AssistantID))
	connectGuardManagerWith(t, srv.URL, "m-0b0b0b", tokenB, handlerFor("m-0b0b0b"))
	if _, err := h.moveMachine(context.Background(), "mb", "m-0b0b0b"); err != nil {
		t.Fatal(err)
	}

	apiMux := http.NewServeMux()
	h.deviceRoutesRelayed(apiMux)

	doAPI := func(method, path string, header map[string]string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"on":true}`))
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, ownerPhone))
		r.Header.Set("Content-Type", "application/json")
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		apiMux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		header map[string]string
		want   string
	}{
		{"ma GET goes to default manager", http.MethodGet, "/api/v1/machines/ma/persona-session-filter", nil, assistantwire.AssistantID},
		{"ma PUT goes to default manager", http.MethodPut, "/api/v1/machines/ma/persona-session-filter", nil, assistantwire.AssistantID},
		{"mb GET goes to owning manager without query", http.MethodGet, "/api/v1/machines/mb/persona-session-filter", nil, "m-0b0b0b"},
		{"mb PUT goes to owning manager even if header names default", http.MethodPut, "/api/v1/machines/mb/persona-session-filter", map[string]string{ManagerHeader: assistantwire.AssistantID}, "m-0b0b0b"},
		{"legacy GET without manager goes to default", http.MethodGet, "/api/v1/machines/persona-session-filter", nil, assistantwire.AssistantID},
		{"legacy GET with manager query goes to named manager", http.MethodGet, "/api/v1/machines/persona-session-filter?manager=m-0b0b0b", nil, "m-0b0b0b"},
		{"legacy PUT with manager query goes to named manager", http.MethodPut, "/api/v1/machines/persona-session-filter?manager=m-0b0b0b", nil, "m-0b0b0b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := doAPI(tc.method, tc.path, tc.header)
			if code != http.StatusOK || out["who"] != tc.want {
				t.Fatalf("%s %s = %d %v, want 200 who=%q", tc.method, tc.path, code, out, tc.want)
			}
		})
	}

	// Unknown computer returns 404 directly from the hub without calling either manager.
	mu.Lock()
	callsBeforeUnknown := len(calls)
	mu.Unlock()
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		code, _ := doAPI(method, "/api/v1/machines/unknown/persona-session-filter", nil)
		if code != http.StatusNotFound {
			t.Fatalf("%s unknown machine = %d, want 404", method, code)
		}
	}
	mu.Lock()
	if len(calls) != callsBeforeUnknown {
		t.Fatalf("unknown machine relayed %d calls to managers, want 0", len(calls)-callsBeforeUnknown)
	}
	for _, c := range calls {
		if c.role != roleFull {
			t.Fatalf("relayed call %+v role = %q, want %q", c, c.role, roleFull)
		}
	}
	mu.Unlock()

	// Broadcast ownership: manager b's event for its own mb reaches apps with machine_id and manager;
	// a forged event naming another manager's ma is dropped by rewriteManagerMessage.
	app := wsApp(t, h)
	forged, _ := json.Marshal(proto.AgentPreferenceEvent{Type: proto.PersonaSessionFilterEventType, MachineID: wireids.MachineID("ma")})
	if err := h.relayBroadcastFrom("m-0b0b0b", forged); err == nil {
		t.Fatal("hub relayed persona_session_filter for another manager's machine")
	}
	owned, _ := json.Marshal(proto.AgentPreferenceEvent{Type: proto.PersonaSessionFilterEventType, MachineID: wireids.MachineID("mb")})
	if err := h.relayBroadcastFrom("m-0b0b0b", owned); err != nil {
		t.Fatalf("relay owned persona_session_filter: %v", err)
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case raw := <-app.out:
			var ev struct {
				Type      string `json:"type"`
				MachineID string `json:"machine_id"`
				Manager   string `json:"manager"`
			}
			if json.Unmarshal(raw, &ev) != nil || ev.Type != string(proto.PersonaSessionFilterEventType) {
				continue
			}
			if ev.MachineID != "mb" || ev.Manager != "m-0b0b0b" {
				t.Fatalf("broadcast = %s, want machine_id=mb manager=m-0b0b0b", raw)
			}
			return
		case <-timer.C:
			t.Fatal("persona_session_filter broadcast did not reach app")
		}
	}
}
