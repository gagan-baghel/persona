package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// startSpokeHarness is a hub with one computer ("box") whose node starts every session as "s-new", and a manager on
// the bus that hears the hub's session.user_spoke events.
func startSpokeHarness(t *testing.T) (*Hub, *guardManager, chan assistantwire.UserSpokeParams) {
	t.Helper()
	h := newTestHub(t)
	if !h.loadMachineTrust(context.Background()) {
		t.Fatal("machine trust could not be initialized")
	}
	modelsNode(t, h, MachineConfig{ID: "box"}, func(method string, _ map[string]any) (any, error) {
		if method == "session.start" {
			return map[string]any{"session": proto.Session{SessionID: "s-new", Cwd: "/work", Agent: "codex"}}, nil
		}
		return map[string]any{}, nil
	})
	h.bus.idents = &memIdents{}
	mux := http.NewServeMux()
	h.busRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	manager := connectGuardManager(t, h, srv.URL, assistantwire.AssistantID, func(string, json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})
	spoke := make(chan assistantwire.UserSpokeParams, 4)
	manager.mu.Lock()
	manager.onEvent = func(method string, raw json.RawMessage) {
		var p assistantwire.UserSpokeParams
		if method == assistantwire.EventUserSpoke && json.Unmarshal(raw, &p) == nil {
			spoke <- p
		}
	}
	manager.mu.Unlock()
	return h, manager, spoke
}

// firstSpoke is the first session.user_spoke the manager hears after a start. The hub then tells it of a marker
// session itself: events reach the manager in order, so hearing the marker first means the start told nothing.
func firstSpoke(t *testing.T, h *Hub, spoke chan assistantwire.UserSpokeParams) assistantwire.UserSpokeParams {
	t.Helper()
	h.asst().userSpoke(context.Background(), assistantwire.UserSpokeParams{
		SessionRef: assistantwire.SessionRef{MachineID: "box", SessionID: "marker"},
		Sender:     assistantwire.UserSpokeSenderOther,
	})
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case got := <-spoke:
		return got
	case <-timer.C:
		t.Fatal("the manager heard no session.user_spoke, not even the marker")
	}
	return assistantwire.UserSpokeParams{}
}

// An owner's start whose first message goes in with it (a Codex, TRAE-X or work-session start, Siri's Ask) tells the
// manager the owner spoke, as a first message sent after a start does (send.go): their recent sessions stay in view.
// Starts that are not the owner's own words do not: no first message, the hub token, an extension, a scoped token, a
// subagent's start, a context handoff's generated prompt.
func TestStartWithFirstMessageTellsManagerTheOwnerSpoke(t *testing.T) {
	owner := &principal{ID: "device-1", Role: roleFull}
	prompt := `{"machine_id":"box","cwd":"/work","launcher":"codex","prompt":"Plan the trip budget"}`
	for _, tc := range []struct {
		name    string
		who     *principal
		body    string
		handoff bool
		want    bool
	}{
		{"owner app, first message", owner, prompt, false, true},
		{"owner app, a picture only", owner, `{"machine_id":"box","cwd":"/work","launcher":"codex","images":[{"mime":"image/png","data":"aW1hZ2U="}]}`, false, true},
		{"owner app, no first message", owner, `{"machine_id":"box","cwd":"/work","launcher":"codex"}`, false, false},
		{"hub token", &principal{Role: roleFull}, prompt, false, false},
		{"extension", &principal{ID: "extension-1", Role: roleExtension, Extension: "helper"}, prompt, false, false},
		{"scoped token", &principal{ID: "scoped-1", Role: roleScoped}, prompt, false, false},
		{"subagent", owner, `{"machine_id":"box","cwd":"/work","launcher":"codex","prompt":"Check it","parent_session_id":"s-parent"}`, false, false},
		{"context handoff", owner, prompt, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, spoke := startSpokeHarness(t)
			var p sessionStartRequest
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", strings.NewReader(tc.body))
			r = r.WithContext(context.WithValue(r.Context(), principalKey{}, *tc.who))
			rec := httptest.NewRecorder()
			h.startSessionWith(rec, r, p, tc.handoff, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("start: %d %s", rec.Code, rec.Body)
			}
			got := firstSpoke(t, h, spoke)
			if !tc.want {
				if got.SessionID != "marker" {
					t.Fatalf("%s told the manager the owner spoke: %+v", tc.name, got)
				}
				return
			}
			if got.MachineID != "box" || got.SessionID != "s-new" || got.At.IsZero() {
				t.Fatalf("owner start: %+v, want box/s-new with a time", got)
			}
			if got.Sender != assistantwire.UserSpokeSenderPerson {
				t.Fatalf("owner start: want explicit sender %q, got %+v", assistantwire.UserSpokeSenderPerson, got)
			}
			// The words stay with the start itself; the event only says the owner wrote to the session.
			if got.Text != "" || got.Source != "" || got.ClientMsgID != "" {
				t.Fatalf("owner start carried more than the fact: %+v", got)
			}
		})
	}
}

// The assistant starts its supervised task sessions with a device call (session.start, agent_start): the hub hands
// it to the node as it is and tells the manager nothing, so those sessions never read as the owner's own.
func TestAssistantStartDoesNotTellTheOwnerSpoke(t *testing.T) {
	h, manager, spoke := startSpokeHarness(t)
	params, _ := json.Marshal(map[string]any{"cwd": "/work", "launcher": "codex", "prompt": "Fix the flaky sync test"})
	var out json.RawMessage
	if err := manager.call(t, assistantwire.MethodDevice, assistantwire.DeviceCall{Device: "box", Method: assistantwire.DeviceSessionStart, Params: params}, &out); err != nil {
		t.Fatalf("assistant start: %v", err)
	}
	if !strings.Contains(string(out), "s-new") {
		t.Fatalf("assistant start answered %s", out)
	}
	if got := firstSpoke(t, h, spoke); got.SessionID != "marker" {
		t.Fatalf("the assistant's start told the manager the owner spoke: %+v", got)
	}
}

// Only a start the owner makes now and that ran tells the manager: not one the hub held while its computer was away,
// not that held start played again when the computer is back (possibly hours later, while the owner is away), and not
// one the node refused.
func TestHeldReplayedOrFailedStartDoesNotTellTheOwnerSpoke(t *testing.T) {
	spokeOn := func(gm *guardManager) chan assistantwire.UserSpokeParams {
		spoke := make(chan assistantwire.UserSpokeParams, 4)
		gm.mu.Lock()
		gm.onEvent = func(method string, raw json.RawMessage) {
			var p assistantwire.UserSpokeParams
			if method == assistantwire.EventUserSpoke && json.Unmarshal(raw, &p) == nil {
				spoke <- p
			}
		}
		gm.mu.Unlock()
		return spoke
	}
	body := `{"machine_id":"box","cwd":"/work","launcher":"codex","prompt":"Summarize the logs"}`

	t.Run("held", func(t *testing.T) {
		h, _, _, gm := heldStartHub(t, false)
		spoke := spokeOn(gm)
		if w := postStart(h, ownerPhone, proto.FeatureAgentStartHold, "55555555-5555-4555-8555-555555555555", body); w.Code != http.StatusAccepted {
			t.Fatalf("held start: %d %s", w.Code, w.Body)
		}
		if got := firstSpoke(t, h, spoke); got.SessionID != "marker" {
			t.Fatalf("a held start told the manager the owner spoke: %+v", got)
		}
	})
	t.Run("replayed", func(t *testing.T) {
		h, _, mgr, gm := heldStartHub(t, true)
		spoke := spokeOn(gm)
		mgr.onNodeCall = func(devicewire.NodeCall) (any, error) {
			return map[string]any{"session": proto.Session{SessionID: "s-replayed", Launcher: "codex", Cwd: "/work", Agent: "codex"}}, nil
		}
		var reply devicewire.ReplayHeldStartReply
		if err := gm.call(t, devicewire.MethodReplayHeldStart, devicewire.ReplayHeldStartRequest{Call: devicewire.HeldStartCall{
			MachineID: "box", OpID: "66666666-6666-4666-8666-666666666666", Params: json.RawMessage(body),
			Principal: devicewire.HeldStartPrincipal{ID: "dev-phone", Role: roleFull}, Lang: "en",
		}}, &reply); err != nil || reply.Outcome != devicewire.ReplayOutcomeStarted {
			t.Fatalf("replay: %+v %v", reply, err)
		}
		if got := firstSpoke(t, h, spoke); got.SessionID != "marker" {
			t.Fatalf("a replayed start told the manager the owner spoke: %+v", got)
		}
	})
	t.Run("refused", func(t *testing.T) {
		h, _, mgr, gm := heldStartHub(t, true)
		spoke := spokeOn(gm)
		mgr.onNodeCall = func(devicewire.NodeCall) (any, error) {
			return nil, &rpc.Error{Code: "launcher_failed", Message: "the launcher did not start"}
		}
		if w := postStart(h, ownerPhone, "", "", body); w.Code == http.StatusOK {
			t.Fatalf("refused start answered %d %s", w.Code, w.Body)
		}
		if got := firstSpoke(t, h, spoke); got.SessionID != "marker" {
			t.Fatalf("a refused start told the manager the owner spoke: %+v", got)
		}
	})
}
