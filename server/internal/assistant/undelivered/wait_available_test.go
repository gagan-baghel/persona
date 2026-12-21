package undelivered

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A conversation whose runtime refuses a kept message before running anything because its model cannot run on the
// account now (Antigravity's session/set_model -32602 not executed, then "Unknown model ID"; an account that must be
// verified) flips its row to working and back with every try. Those flips are the try's own, not news that the
// model or the account changed, so they do not wake the message: it waits for its backoff, stays kept once, goes in
// once when the runtime takes it, and the owner's Retry still sends it at once (#33276). A refusal a change can cure
// (the runtime could not read the conversation) still wakes on the next change (#17094).
func TestUnavailableModelRefusalWaitsForTheBackoff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refusal error
		wakes   bool
	}{
		{"unknown_model", &rpc.Error{Message: "Unknown model ID: synthetic-model"}, false},
		{"set_model_not_executed", &rpc.Error{Message: "session/set_model: model_not_found (not executed)"}, false},
		{"account_verification", &rpc.Error{Message: "Verification Required: verify your account to continue."}, false},
		{"unreadable_session", &rpc.Error{Code: "agent_error", Message: "Failed to read session conv1; retry, or load it with session/load"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newBook(t)
			keep(t, c, "msg-1", "hello")
			before, _ := c.Views(context.Background())
			kept := before["conv1"][0].Attempts
			var mu sync.Mutex
			refuse, tries, sent := true, 0, 0
			h.HandleCalls(func(_ context.Context, _, method string, params any) (any, error) {
				if method != assistantwire.DeviceSessionSend {
					return nil, nil
				}
				mu.Lock()
				defer mu.Unlock()
				tries++
				if refuse {
					return nil, tc.refusal
				}
				sent++
				return nil, nil
			})
			count := func() (int, int) {
				mu.Lock()
				defer mu.Unlock()
				return tries, sent
			}
			list := func(status string) assistantwire.DeviceSessions {
				return assistantwire.DeviceSessions{MachineID: "server", Sessions: []proto.Session{{SessionID: "conv1", Status: status}}}
			}
			// The first list wakes it; every try then flips the row to working and back, as the issue's 443 tries did.
			c.Seen(list(proto.StatusIdle))
			c.undeliveredPass(context.Background(), time.Now())
			for range 50 {
				c.Seen(list(proto.StatusWorking))
				c.undeliveredPass(context.Background(), time.Now())
				c.Seen(list(proto.StatusIdle))
				c.undeliveredPass(context.Background(), time.Now())
			}
			n, _ := count()
			if !tc.wakes && n != 1 {
				t.Fatalf("%d tries while the row only flipped with its own tries, want 1: the backoff decides", n)
			}
			if tc.wakes && n < 50 {
				t.Fatalf("%d tries, want every change on the list to wake a refusal a change can cure", n)
			}
			views, _ := c.Views(context.Background())
			if q := views["conv1"]; len(q) != 1 || q[0].State != proto.UndeliveredWaiting || q[0].ID != "msg-1" {
				t.Fatalf("kept %+v, want msg-1 kept once and waiting", q)
			}
			if tc.wakes {
				return
			}
			if q := views["conv1"]; q[0].Attempts != kept+1 || !q[0].NextAt.After(time.Now()) {
				t.Fatalf("kept %+v, want one attempt and its next try at the backoff step", q[0])
			}
			// The owner's Retry is a decision, not a flip: it goes at once, and is refused again.
			c.Routes()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/conv1/undelivered/msg-1/retry", nil)
			req.SetPathValue("id", "conv1")
			req.SetPathValue("msg", "msg-1")
			rec := httptest.NewRecorder()
			h.Route("POST /api/v1/assistant/conversations/{id}/undelivered/{msg}/retry")(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("Retry answered %d: %s", rec.Code, rec.Body)
			}
			c.undeliveredPass(context.Background(), time.Now())
			if n, _ := count(); n != 2 {
				t.Fatalf("%d tries after the owner's Retry, want it tried at once", n)
			}
			// The account is verified meanwhile: the next backoff step sends it, once.
			mu.Lock()
			refuse = false
			mu.Unlock()
			c.Seen(list(proto.StatusWorking))
			c.undeliveredPass(context.Background(), time.Now())
			if n, s := count(); n != 2 || s != 0 {
				t.Fatalf("%d tries, %d sent before the backoff step, want none", n-2, s)
			}
			c.undeliveredPass(context.Background(), time.Now().Add(time.Hour))
			c.undeliveredPass(context.Background(), time.Now().Add(2*time.Hour))
			if _, s := count(); s != 1 {
				t.Fatalf("sent %d times once the runtime took it, want once", s)
			}
			if c.HasKept(context.Background(), "conv1", "msg-1") {
				t.Fatal("still kept after it went in")
			}
		})
	}
}
