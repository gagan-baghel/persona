package assistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The owner's link of a run its computer is on and the live node confirms missing answers 409 agent_not_listed with
// Retry-After and links nothing (#27110): a guessed id, such as a T3 Code thread started over MCP read as "t3code-"
// and its UUID, would otherwise be a link no state ever reaches, its task "working" for good. A miss the node does not
// confirm is linked as before (#27139): the hub's cached read lags a session the node has, or the node's probe fails.
// A run the computer lists is linked with its title, and one on a computer that is off or gone is linked as before,
// where nothing can tell.
func TestTodoLinkOfARunItsComputerDoesNotList(t *testing.T) {
	e := newTodoEnv(t, nil)
	e.sessions("server", scopeListed()...)
	e.f.listSession("server", "lagging")
	e.f.mu.Lock()
	e.f.sessions["laptop"], e.f.sessions["desk"] = nil, nil
	e.f.down = map[string]bool{"laptop": true}
	// desk's read fails as the hub answers a computer that is not connected; the hub's cached read misses "lagging",
	// which the node has; the node's probe of "unprobed" fails. Every other is read as the fake does.
	listed := func(machine string, params json.RawMessage) (proto.Session, bool) {
		var a struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(params, &a)
		for _, c := range e.f.sessions[machine] {
			if c.SessionID == a.SessionID {
				return c, true
			}
		}
		return proto.Session{SessionID: a.SessionID}, false
	}
	e.f.nodes = map[string]nodeAnswer{DeviceSessionGet: func(machine string, params json.RawMessage) (any, error) {
		if machine == "desk" {
			return nil, apierr.ErrOffline
		}
		if c, ok := listed(machine, params); ok && c.SessionID != "lagging" {
			return map[string]any{"session": c, "ok": true}, nil
		}
		return map[string]any{"ok": false}, nil
	}, devicewire.MethodSessionsExists: func(machine string, params json.RawMessage) (any, error) {
		c, ok := listed(machine, params)
		if c.SessionID == "unprobed" {
			return nil, errors.New("sessions.exists: fresh session inventory unavailable")
		}
		return map[string]any{"exists": ok}, nil
	}}
	e.f.mu.Unlock()

	todo := e.create("Hand the demo to a new thread")
	for _, base := range []string{"/api/v1/todos/", "/api/v1/tasks/"} {
		w := e.do("PUT", base+todo.ID+"/agents/server/t3code-guessed", "")
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_not_listed"`) || w.Header().Get("Retry-After") == "" {
			t.Errorf("the owner links a run its computer is on and does not list through %s: %d %s %v", base, w.Code, w.Body, w.Header())
		}
	}
	if a := todoNow(e.s, todo.ID).Agents; len(a) != 0 {
		t.Fatalf("a refused link was stored: %+v", a)
	}

	e.must("PUT", "/api/v1/todos/"+todo.ID+"/agents/server/s1", "")
	linked := map[string]string{}
	for _, a := range todoNow(e.s, todo.ID).Agents {
		linked[a.MachineID+"/"+a.SessionID] = a.Title
	}
	if title, ok := linked["server/s1"]; !ok || title != "Paperwork" {
		t.Errorf("a run the computer lists: linked %v, want server/s1 titled Paperwork", linked)
	}

	// A miss the live node does not confirm links as before (#27139): the node has the session the hub's cached read
	// lags on, or its probe fails.
	for _, sid := range []string{"lagging", "unprobed"} {
		other := e.create("Link " + sid)
		if w := e.do("PUT", "/api/v1/todos/"+other.ID+"/agents/server/"+sid, ""); w.Code != http.StatusOK {
			t.Errorf("the owner links %s, which the node does not confirm missing: %d %s", sid, w.Code, w.Body)
		}
		if a := todoNow(e.s, other.ID).Agents; len(a) != 1 || a[0].SessionID != sid {
			t.Errorf("the owner's link of %s: %+v", sid, a)
		}
	}

	// A computer that is off (laptop), does not answer (desk) or is not one of the hub's (nowhere) cannot tell: the
	// owner's link is kept as before.
	for _, machine := range []string{"laptop", "desk", "nowhere"} {
		other := e.create("Link on " + machine)
		if w := e.do("PUT", "/api/v1/todos/"+other.ID+"/agents/"+machine+"/gone", ""); w.Code != http.StatusOK {
			t.Errorf("the owner links a run on %s, which cannot tell: %d %s", machine, w.Code, w.Body)
		}
		if a := todoNow(e.s, other.ID).Agents; len(a) != 1 || a[0].MachineID != machine || a[0].SessionID != "gone" {
			t.Errorf("the owner's link on %s: %+v", machine, a)
		}
	}
}
