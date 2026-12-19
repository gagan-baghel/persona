package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBrowserAnnotationTargetsAndReceipts(t *testing.T) {
	h := newTestHub(t)
	h.store = &clientOpsStore{sharedStore: newSentStore(), ops: map[string]db.ClientOp{}}
	var sends atomic.Int32
	pipeNodeRPC(t, h, "box", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		if method != "session.send" {
			return nil, nil
		}
		sends.Add(1)
		var p struct {
			Session string `json:"session_id"`
			ID      string `json:"client_msg_id"`
			Text    string `json:"text"`
		}
		if err := json.Unmarshal(raw, &p); err != nil || p.Text != "An annotation for "+p.Session ||
			!clientOpUUID.MatchString(p.ID) {
			t.Errorf("unexpected node send: %s (%v)", raw, err)
		}
		return map[string]bool{"ok": true, "queued": p.Session == "queued"}, nil
	})
	m := h.byID["box"]
	var prepares, spokes atomic.Int32
	h.bus.idents = &memIdents{}
	busMux := http.NewServeMux()
	h.busRoutes(busMux)
	srv := httptest.NewServer(busMux)
	t.Cleanup(srv.Close)
	manager := connectGuardManager(t, h, srv.URL, assistantwire.AssistantID, func(method string, raw json.RawMessage) (any, error) {
		if method != assistantwire.MethodSendParams {
			return map[string]any{}, nil
		}
		prepares.Add(1)
		var p assistantwire.SendParams
		if err := json.Unmarshal(raw, &p); err != nil || p.MachineID != "box" || p.SessionID != "conversation" {
			t.Errorf("unexpected assistant preparation: %s (%v)", raw, err)
		}
		return map[string]any{"params": p.Params}, nil
	})
	manager.mu.Lock()
	manager.onEvent = func(method string, _ json.RawMessage) {
		if method == assistantwire.EventUserSpoke {
			spokes.Add(1)
		}
	}
	manager.mu.Unlock()
	archived := proto.Session{SessionID: "archived", Status: proto.StatusIdle, Assistant: true, Archived: true}
	hidden := proto.Session{SessionID: "hidden", Status: proto.StatusIdle, Assistant: true}
	hidden.SetHiddenByDirectory(true)
	deleted := proto.Session{SessionID: "deleted", Status: proto.StatusIdle, Assistant: true}
	deleted.SetDeleted(true)
	editSessions(m, func([]proto.Session) []proto.Session {
		return []proto.Session{
			{SessionID: "main", Status: proto.StatusIdle, Assistant: true},
			{SessionID: "conversation", Status: proto.StatusIdle, Assistant: true},
			{SessionID: "agent", Status: proto.StatusDone, Agent: "claude"},
			{SessionID: "queued", Status: proto.StatusWorking, Agent: "agy"},
			{SessionID: "offline", Status: proto.StatusOffline, Assistant: true},
			{SessionID: "starting", Status: proto.StatusIdle, Starting: true},
			{SessionID: "read-only", Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true}},
			{SessionID: "private", Status: proto.StatusIdle, Space: "private"},
			archived, hidden, deleted,
		}
	})
	mux := http.NewServeMux()
	h.sessionRoutes(mux)
	full := principal{Role: roleFull, ID: "browser"}
	post := func(mid, sid string, seq int, p principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+mid+"/"+sid+"/annotation-messages",
			strings.NewReader(fmt.Sprintf(`{"text":%q}`, "An annotation for "+sid)))
		r.Header.Set("X-Persona-Op-Id", fmt.Sprintf("00000000-0000-4000-8000-%012d", seq))
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for i, sid := range []string{"archived", "hidden", "deleted", "private", "offline", "read-only", "starting", "missing"} {
		if w := post("box", sid, i+1, full); w.Code != http.StatusNotFound || errorCodeOf(w.Body.Bytes()) != "annotation_target_unavailable" {
			t.Fatalf("%s: %d %s", sid, w.Code, w.Body)
		}
	}
	if w := post("missing-box", "main", 10, full); w.Code != http.StatusNotFound {
		t.Fatalf("missing machine: %d %s", w.Code, w.Body)
	}
	m.mu.Lock()
	m.online = false
	m.mu.Unlock()
	if w := post("box", "conversation", 11, full); w.Code != http.StatusNotFound {
		t.Fatalf("offline machine: %d %s", w.Code, w.Body)
	}
	m.mu.Lock()
	m.online = true
	m.mu.Unlock()
	h.setLeaving("box", true)
	if w := post("box", "agent", 12, full); w.Code != http.StatusNotFound {
		t.Fatalf("untrusted machine: %d %s", w.Code, w.Body)
	}
	h.setLeaving("box", false)
	for _, p := range []principal{{Role: roleFull}, {Role: roleFull, ID: "browser", PairHash: "unredeemed"}, {Role: roleExtension, ID: "extension"}} {
		if w := post("box", "conversation", 13, p); w.Code != http.StatusForbidden {
			t.Fatalf("unpaired caller: %d %s", w.Code, w.Body)
		}
	}
	if prepares.Load() != 0 || sends.Load() != 0 || spokes.Load() != 0 {
		t.Fatal("a refused target started sending")
	}
	for i, sid := range []string{"conversation", "agent"} {
		w := post("box", sid, 20+i, full)
		want := fmt.Sprintf(`{"delivered":"yes","machine_id":"box","session_id":%q}`, sid)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("delivery to %s: %d %s", sid, w.Code, w.Body)
		}
	}
	if w := post("box", "queued", 22, full); w.Code == http.StatusOK || !strings.Contains(w.Body.String(), `"delivered":"unknown"`) {
		t.Fatalf("queue mistaken for delivery: %d %s", w.Code, w.Body)
	}
	editSessions(m, func([]proto.Session) []proto.Session { return []proto.Session{archived} })
	if w := post("box", "conversation", 20, full); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"session_id":"conversation"`) {
		t.Fatalf("receipt after the target disappeared: %d %s", w.Code, w.Body)
	}
	if w := post("box", "main", 20, full); w.Code != http.StatusConflict {
		t.Fatalf("op id reused for a different target: %d %s", w.Code, w.Body)
	}
	if prepares.Load() != 1 || sends.Load() != 3 {
		t.Fatalf("%d assistant preparations, %d node sends", prepares.Load(), sends.Load())
	}
}
