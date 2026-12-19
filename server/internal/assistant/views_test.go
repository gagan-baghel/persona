//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func newViewService(t *testing.T) (*Service, *fakeHub, *fakeViewsStore) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.setSessions("server", proto.Session{SessionID: "conversation-a", Assistant: true}, proto.Session{SessionID: "conversation-b", Assistant: true}, proto.Session{SessionID: "ordinary", Assistant: false})
	st := &fakeViewsStore{}
	s := newServiceOn(t, f, st)
	return s, f, st
}

func TestViewToolsPersistAndScope(t *testing.T) {
	s, f, st := newViewService(t)
	ctx := context.Background()
	out, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_show", json.RawMessage(`{"view":{"fallback":"Progress","sections":[{"items":[{"type":"progress","label":"Build","ratio":0.2}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	var made struct {
		ID      string
		Version int64
	}
	_ = json.Unmarshal([]byte(out), &made)
	if !strings.HasPrefix(made.ID, "view_") || made.Version != 1 {
		t.Fatal(out)
	}
	row, err := st.AssistantView(ctx, "conversation-a", made.ID)
	if err != nil || row.MachineID != "server" {
		t.Fatalf("%+v %v", row, err)
	}
	if !strings.Contains(f.eventTypes(), "assistant_feed") {
		t.Fatal("no feed event")
	}
	args := json.RawMessage(`{"id":"` + made.ID + `"}`)
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-b", "view_get", args); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("foreign read: %v", err)
	}
	update := json.RawMessage(`{"id":"` + made.ID + `","version":1,"view":{"fallback":"Done","sections":[]}}`)
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-b", "view_update", update); err == nil {
		t.Fatal("foreign update accepted")
	}
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_update", update); err != nil {
		t.Fatal(err)
	}
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_update", update); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("stale update: %v", err)
	}
	read, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_get", args)
	if err != nil || !strings.Contains(read, `"version":2`) {
		t.Fatalf("%s %v", read, err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant/conversations/conversation-a/feed", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"views"`) || !strings.Contains(w.Body.String(), `"fallback":"Done"`) {
		t.Fatalf("feed %d %s", w.Code, w.Body.String())
	}
	if len(f.pushed()) != 0 {
		t.Fatal("view created a push notification")
	}
}

func TestViewToolsRejectInvalidAndNonAssistant(t *testing.T) {
	s, f, _ := newViewService(t)
	ctx := context.Background()
	valid := json.RawMessage(`{"view":{"fallback":"Example","sections":[]}}`)
	if _, err := s.viewsComp().ToolView(ctx, "server", "ordinary", "view_show", valid); err == nil {
		t.Fatal("ordinary agent created a card")
	}
	if _, err := s.viewsComp().ToolView(ctx, "server", "missing", "view_show", valid); err == nil {
		t.Fatal("unknown conversation created a card")
	}
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_show", json.RawMessage(`{"view":{"sections":[]}}`)); err == nil || !strings.Contains(err.Error(), "fallback") {
		t.Fatalf("bad view: %v", err)
	}
	// An older hub's persona_view false is not read: the tools are always there and work (#5509).
	f.mu.Lock()
	f.hello.PersonaView = false
	f.mu.Unlock()
	if _, err := s.viewsComp().ToolView(ctx, "server", "conversation-a", "view_show", valid); err != nil {
		t.Fatalf("view_show with an older hub's switch off: %v", err)
	}
	n := 0
	for _, tool := range s.Tools(ctx) {
		if strings.HasPrefix(tool.Name, "view_") {
			n++
			if len(tool.InputSchema) == 0 {
				t.Fatal("no tool schema")
			}
		}
	}
	if n != 3 {
		t.Fatalf("view tools %d", n)
	}
	storeless := newStorelessService(t, f)
	if _, err := storeless.viewsComp().ToolView(ctx, "server", "conversation-a", "view_show", valid); err == nil || !strings.Contains(err.Error(), "durable") {
		t.Fatalf("storeless: %v", err)
	}
}

func TestGoldenViewTools(t *testing.T) {
	for _, name := range []string{"view_show", "view_update", "view_get"} {
		tool := prompts.Tool(name)
		golden(t, name, tool.Description+"\n\n"+string(tool.InputSchema)+"\n")
	}
}

// The page tool (Dashboards, #15017) as each language's owner gets it: the same schema, the language guidance of
// shared/mcp_language in English and Japanese, none for the default (zh-Hans) list.
func TestGoldenPageTool(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		tool := prompts.Tool(views.PageToolName, lang)
		golden(t, "page."+lang, tool.Description+"\n\n"+string(tool.InputSchema)+"\n")
	}
}
