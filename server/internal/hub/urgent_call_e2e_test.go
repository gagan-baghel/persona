package hub

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// TestUrgentCallEndToEnd rings the owner's phone through every real piece between the assistant and the push relay
// (docs/assistant/urgent-call.md "End-to-end check"): the assistant's Service, its BusHub on the hub's bus, the hub's
// call.ring and its pushes, to one phone that registered a PushKit token with a fake relay. The ring is found by a
// type assertion and the apps' urgent_call message by its event type, so a move that loses either still compiles and
// passes the component's own tests; this one would fail.
func TestUrgentCallEndToEnd(t *testing.T) {
	t.Run("the test call rings the phone and the apps hear it", func(t *testing.T) {
		u := newUrgentE2E(t)
		app := wsApp(t, u.h)
		w := httptest.NewRecorder()
		u.a.svc.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/assistant/urgent-call/test", nil))
		var res struct {
			Call    struct{ ID string } `json:"call"`
			Devices int                 `json:"devices"`
			Reason  string              `json:"reason"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if w.Code != 200 || res.Devices != 1 || res.Reason != "" || res.Call.ID == "" {
			t.Fatalf("test call: %d %s", w.Code, w.Body)
		}
		u.rang(t, res.Call.ID)
		heardRinging(t, app, res.Call.ID)
	})

	t.Run("a matter that matches a rule rings the phone", func(t *testing.T) {
		u := newUrgentE2E(t)
		u.turnOn(t)
		app := wsApp(t, u.h)
		out := u.tool(t)
		id := u.onlyCall(t).ID
		if !strings.Contains(out, "Ringing the owner's phone now (call "+id+")") {
			t.Fatalf("urgent_call answered %q", out)
		}
		u.rang(t, id)
		heardRinging(t, app, id)
	})

	t.Run("with calls off the matter goes to the phone as a P0 push", func(t *testing.T) {
		u := newUrgentE2E(t)
		if out := u.tool(t); !strings.Contains(out, "Did not ring") || !strings.Contains(out, "Sent it as a P0 notification") {
			t.Fatalf("urgent_call answered %q", out)
		}
		r := u.f.wait(t, 1)[0]
		if r.PushType != "alert" || r.Token != callAlertToken {
			t.Fatalf("the phone's push %+v", r)
		}
		aps, _ := opened(t, u.priv, r)["aps"].(map[string]any)
		alert, _ := aps["alert"].(map[string]any)
		if alert["title"] != urgentE2EArgs["title"] {
			t.Fatalf("the phone opened %v", aps)
		}
		if n := u.callCount(); n != 0 {
			t.Fatalf("%d calls kept for a matter that did not ring", n)
		}
	})
}

// urgentE2EArgs is the urgent_call tool's arguments for a matter that matches the built-in money_loss rule.
var urgentE2EArgs = map[string]any{"title": "Cloud bill running away", "why": "rule", "rule": "money_loss",
	"happening": "GPU instances charged 2300 in the last hour and still climbing", "body": "Stop these instances now?"}

// urgentE2E is a hub with one phone that takes calls (callHub) and the assistant connected to it, keeping its settings
// and calls in memory.
type urgentE2E struct {
	h    *Hub
	a    *testAssistant
	f    *relayAPNs
	priv *ecdh.PrivateKey
	st   *urgentCallStore
}

func newUrgentE2E(t *testing.T) *urgentE2E {
	t.Helper()
	h, f, priv, _ := callHub(t, true)
	st := &urgentCallStore{settingsOnlyStore: &settingsOnlyStore{set: map[string][]byte{}}, calls: map[string]db.UrgentCall{}}
	return &urgentE2E{h: h, a: connectAssistant(t, h, st), f: f, priv: priv, st: st}
}

// turnOn turns urgent calls on as Settings › Urgent calls does: it reads the settings and saves them switched on.
func (u *urgentE2E) turnOn(t *testing.T) {
	t.Helper()
	w := httptest.NewRecorder()
	u.a.svc.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant/urgent-call", nil))
	var got struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != 200 || err != nil || got.Settings == nil {
		t.Fatalf("GET settings: %d %s", w.Code, w.Body)
	}
	got.Settings["enabled"] = true
	body, _ := json.Marshal(got.Settings)
	w = httptest.NewRecorder()
	u.a.svc.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/assistant/urgent-call", strings.NewReader(string(body))))
	if w.Code != 200 {
		t.Fatalf("PUT settings: %d %s", w.Code, w.Body)
	}
}

// tool runs urgent_call with urgentE2EArgs as a conversation's model does: a node's mcp.call reaches the manager.
func (u *urgentE2E) tool(t *testing.T) string {
	t.Helper()
	args, _ := json.Marshal(urgentE2EArgs)
	res := u.h.asst().Tool(t.Context(), assistantwire.ToolCall{Name: "urgent_call", Arguments: args, MachineID: "server", SessionID: "conv"})
	if res.IsError {
		t.Fatalf("urgent_call: %s", textOf(res))
	}
	return textOf(res)
}

// rang: the phone got one VoIP push for call id, sealed for it, and the call's row says it is ringing.
func (u *urgentE2E) rang(t *testing.T, id string) {
	t.Helper()
	r := u.f.wait(t, 1)[0]
	if r.PushType != "voip" || r.Token != callVoIPToken || r.Topic != "app.example.voip" {
		t.Fatalf("the phone's push %+v", r)
	}
	call, _ := opened(t, u.priv, r)["urgent_call"].(map[string]any)
	if call["id"] != id || call["manager"] != assistantwire.AssistantID {
		t.Fatalf("the phone opened %v, want call %s", call, id)
	}
	if c, ok, _ := u.st.UrgentCall(t.Context(), id); !ok || c.State != "ringing" {
		t.Fatalf("the call's row %+v (kept %v)", c, ok)
	}
}

func (u *urgentE2E) onlyCall(t *testing.T) db.UrgentCall {
	t.Helper()
	u.st.mu.Lock()
	defer u.st.mu.Unlock()
	if len(u.st.calls) != 1 {
		t.Fatalf("calls kept: %+v", u.st.calls)
	}
	for _, c := range u.st.calls {
		return c
	}
	return db.UrgentCall{}
}

func (u *urgentE2E) callCount() int {
	u.st.mu.Lock()
	defer u.st.mu.Unlock()
	return len(u.st.calls)
}

// heardRinging waits for the apps' urgent_call message that says call id rings.
func heardRinging(t *testing.T, app *client, id string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case raw := <-app.out:
			var ev map[string]any
			if json.Unmarshal(raw, &ev) == nil && ev["type"] == "urgent_call" && ev["id"] == id {
				if ev["state"] != "ringing" {
					t.Fatalf("the apps heard %s", raw)
				}
				return
			}
		case <-deadline:
			t.Fatalf("no urgent_call message for %s reached the app", id)
		}
	}
}

// urgentCallStore is an assistant store that keeps its settings and urgent calls in memory; the rest of
// assistant.Store is unset (settingsOnlyStore).
type urgentCallStore struct {
	*settingsOnlyStore
	mu    sync.Mutex
	calls map[string]db.UrgentCall
}

func (s *urgentCallStore) InsertUrgentCall(_ context.Context, c db.UrgentCall) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[c.ID] = c
	return nil
}

func (s *urgentCallStore) UrgentCall(_ context.Context, id string) (db.UrgentCall, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.calls[id]
	return c, ok, nil
}

func (s *urgentCallStore) UrgentCallsSince(_ context.Context, since time.Time) ([]db.UrgentCall, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.UrgentCall
	for _, c := range s.calls {
		if !c.CreatedAt.Before(since) {
			out = append(out, c)
		}
	}
	return out, nil
}

// UrgentCallsDue has no due steps: the test does not wait for a retry or a reminder.
func (s *urgentCallStore) UrgentCallsDue(context.Context, time.Time) ([]db.UrgentCall, time.Time, error) {
	return nil, time.Time{}, nil
}

func (s *urgentCallStore) UpdateUrgentCall(_ context.Context, c db.UrgentCall) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[c.ID] = c
	return true, nil
}
