package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestInboxReplyWatchEnforcesPerManagerAgentPrefixes(t *testing.T) {
	t.Run("custom primary alias and route prefixes", func(t *testing.T) {
		h := newTestHub(t)
		fm, busA := connectInboxManager(t, h)
		var relayed atomic.Int32
		fm.mu.Lock()
		fm.http = func(context.Context, assistantwire.HTTPRequest) (any, error) {
			relayed.Add(1)
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"id":"x"}`)}, nil
		}
		fm.mu.Unlock()
		if err := busA.peer.Notify(extwire.EventReport, extwire.Report{
			InboxAgentPrefixesDeclared: true,
			InboxAgentPrefixes:         []string{"/ask", ">>", "/ai"},
		}); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "assistant extension report applied", func() bool {
			rep := h.extReportOf(assistantwire.AssistantID)
			return rep != nil && rep.InboxAgentPrefixesDeclared && len(rep.InboxAgentPrefixes) == 3
		})

		api := http.NewServeMux()
		h.inboxRoutesRelayed(api)
		reply := func(text string) int {
			body, _ := json.Marshal(map[string]string{"text": text})
			r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/reply", strings.NewReader(string(body)))
			r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleAnswer}))
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			return w.Code
		}

		for _, blocked := range []string{"/ask check", "/ASK: check", ">>check", ">> check", "/ai summarize", "@Alice /ask check", "@Alice >>check"} {
			if code := reply(blocked); code != http.StatusForbidden || relayed.Load() != 0 {
				t.Fatalf("watch reply %q: got %d relayed=%d, want 403 and 0 relayed", blocked, code, relayed.Load())
			}
		}
		for i, allowed := range []string{"ordinary reply", "/askx check", "/aix check"} {
			if code := reply(allowed); code != http.StatusOK || relayed.Load() != int32(i+1) {
				t.Fatalf("watch reply %q: got %d relayed=%d, want 200 and %d relayed", allowed, code, relayed.Load(), i+1)
			}
		}
	})

	t.Run("multi-manager isolates prefixes per target manager", func(t *testing.T) {
		h := newTestHub(t)
		fmA, _ := connectInboxManager(t, h)
		var relayedA, relayedB atomic.Int32
		fmA.mu.Lock()
		fmA.http = func(context.Context, assistantwire.HTTPRequest) (any, error) {
			relayedA.Add(1)
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"id":"x"}`)}, nil
		}
		fmA.mu.Unlock()

		muxBus := http.NewServeMux()
		h.busRoutes(muxBus)
		srvB := httptest.NewServer(muxBus)
		t.Cleanup(srvB.Close)
		fmB := &inboxFakeManager{items: map[string]json.RawMessage{}, repos: map[string][]string{}}
		fmB.http = func(context.Context, assistantwire.HTTPRequest) (any, error) {
			relayedB.Add(1)
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"id":"x"}`)}, nil
		}
		tokB := busToken(t, h, "m-work", "Work")
		rB := dialRawBusWith(t, srvB, tokB, fmB.handle)
		if err := rB.call("manager.hello", map[string]any{"id": "m-work"}, nil); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "m-work connected", func() bool { return h.busConnOf("m-work") != nil })

		h.keepExtReport(assistantwire.AssistantID, &extwire.Report{
			InboxAgentPrefixesDeclared: true,
			InboxAgentPrefixes:         []string{"/ask"},
		})
		h.keepExtReport("m-work", &extwire.Report{
			InboxAgentPrefixesDeclared: true,
			InboxAgentPrefixes:         []string{">>"},
		})

		api := http.NewServeMux()
		h.inboxRoutesRelayed(api)
		replyTo := func(manager, text string) int {
			path := "/api/v1/inbox/x/reply"
			if manager != "" {
				path += "?manager=" + manager
			}
			body, _ := json.Marshal(map[string]string{"text": text})
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
			r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleAnswer}))
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			return w.Code
		}

		// Manager A blocks /ask, allows >>.
		if code := replyTo("", "/ask check"); code != http.StatusForbidden || relayedA.Load() != 0 {
			t.Fatalf("manager A /ask: got %d relayedA=%d, want 403/0", code, relayedA.Load())
		}
		if code := replyTo("", ">>check"); code != http.StatusOK || relayedA.Load() != 1 {
			t.Fatalf("manager A >>: got %d relayedA=%d, want 200/1", code, relayedA.Load())
		}
		// Manager B blocks >>, allows /ask.
		if code := replyTo("m-work", ">>check"); code != http.StatusForbidden || relayedB.Load() != 0 {
			t.Fatalf("manager B >>: got %d relayedB=%d, want 403/0", code, relayedB.Load())
		}
		if code := replyTo("m-work", "/ask check"); code != http.StatusOK || relayedB.Load() != 1 {
			t.Fatalf("manager B /ask: got %d relayedB=%d, want 200/1", code, relayedB.Load())
		}
	})

	t.Run("unreadable config fails closed at hub", func(t *testing.T) {
		h := newTestHub(t)
		fm, _ := connectInboxManager(t, h)
		var relayed atomic.Int32
		fm.mu.Lock()
		fm.http = func(context.Context, assistantwire.HTTPRequest) (any, error) {
			relayed.Add(1)
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"id":"x"}`)}, nil
		}
		fm.mu.Unlock()
		h.keepExtReport(assistantwire.AssistantID, &extwire.Report{
			InboxAgentPrefixesDeclared:   true,
			InboxAgentPrefixesUnreadable: true,
		})

		api := http.NewServeMux()
		h.inboxRoutesRelayed(api)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/reply", strings.NewReader(`{"text":"ordinary reply"}`))
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleAnswer}))
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || relayed.Load() != 0 {
			t.Fatalf("unreadable config plain reply: got %d relayed=%d, want 403 and 0 relayed", w.Code, relayed.Load())
		}
	})

	t.Run("default /agent preserved when not installed or legacy report", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			rep  *extwire.Report
		}{
			{"declared empty", &extwire.Report{InboxAgentPrefixesDeclared: true}},
			{"legacy undeclared", &extwire.Report{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newTestHub(t)
				fm, _ := connectInboxManager(t, h)
				var relayed atomic.Int32
				fm.mu.Lock()
				fm.http = func(context.Context, assistantwire.HTTPRequest) (any, error) {
					relayed.Add(1)
					return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"id":"x"}`)}, nil
				}
				fm.mu.Unlock()
				h.keepExtReport(assistantwire.AssistantID, tc.rep)

				api := http.NewServeMux()
				h.inboxRoutesRelayed(api)
				send := func(text string) int {
					body, _ := json.Marshal(map[string]string{"text": text})
					r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/reply", strings.NewReader(string(body)))
					r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleAnswer}))
					w := httptest.NewRecorder()
					api.ServeHTTP(w, r)
					return w.Code
				}
				for _, blocked := range []string{"/agent check", "@Alice /agent check"} {
					if code := send(blocked); code != http.StatusForbidden || relayed.Load() != 0 {
						t.Fatalf("%s %q: got %d relayed=%d, want 403/0", tc.name, blocked, code, relayed.Load())
					}
				}
				if code := send("ordinary reply"); code != http.StatusOK || relayed.Load() != 1 {
					t.Fatalf("%s ordinary: got %d relayed=%d, want 200/1", tc.name, code, relayed.Load())
				}
			})
		}
	})
}
