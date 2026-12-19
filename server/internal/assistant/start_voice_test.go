//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A call from the new-conversation page (docs/assistant/voice.md "6.14 Calling from a new conversation"): the app
// opens the conversation with POST /api/v1/assistant/conversations and an empty prompt, and binds the call to it. The
// conversation starts idle with nothing sent to the model, is listed like any other, waits for its name, and is named
// after the first turn the call relays into it.
func TestVoiceStartOpensAnEmptyConversation(t *testing.T) {
	ctx := context.Background()
	s, f := titleService(t, []string{searchTitle})
	r := appRequest(t, s, "POST", "/api/v1/assistant/conversations", `{"prompt":""}`, "en")
	var out struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 {
		t.Fatalf("voice start: %d %s", r.Code, r.Body)
	}
	sid := out.Session.SessionID
	if sid == "" || out.Session.MachineID != "server" || out.Session.Status != proto.StatusIdle || out.Session.State != proto.StateIdle {
		t.Fatalf("started: %+v", out.Session)
	}
	if text, _ := f.lastSend(t)["text"].(string); text != "" {
		t.Fatalf("a voice start sent the model %q", text)
	}
	if s.settings(ctx).Main == sid {
		t.Fatal("a voice start without main became the main conversation")
	}
	if by, _ := s.titleOf(sid); by != titlePending {
		t.Fatalf("not waiting for its name: %q", by)
	}
	// the node lists it as it lists every conversation, idle and with no line yet: the sidebar keeps it
	f.setSessions("server", proto.Session{SessionID: sid, Assistant: true, Status: proto.StatusIdle})
	listed := s.viewConversations(ctx, s.settings(ctx), false, "")
	if !slices.ContainsFunc(listed, func(c proto.Session) bool { return c.SessionID == sid }) {
		t.Fatalf("not listed: %+v", listed)
	}
	// the call relays the first instruction (POST …/messages); once that turn ends the conversation is named from it
	f.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: searchAsk}, proto.Item{Role: "assistant", Kind: proto.KindText, Text: searchReply})
	s.titleAfterTurn(ctx, "server", sid)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	titles, ok := s.conversationTitles()
	if !ok || titles[sid].title != titleDay(time.Now(), shanghai)+" | "+searchTitle {
		t.Fatalf("named %q (read: %v)", titles[sid].title, ok)
	}
}

// The main page with no main conversation yet calls the main conversation: the same empty start with main, which
// installs it as the main one and waits for the first message the call relays.
func TestVoiceStartOpensTheMainConversation(t *testing.T) {
	s, f := titleService(t, nil)
	r := appRequest(t, s, "POST", "/api/v1/assistant/conversations", `{"prompt":"","main":true}`, "en")
	var out struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 {
		t.Fatalf("voice start: %d %s", r.Code, r.Body)
	}
	if out.Session.SessionID == "" || out.Session.Status != proto.StatusIdle || s.settings(context.Background()).Main != out.Session.SessionID {
		t.Fatalf("main start: %+v, main %q", out.Session, s.settings(context.Background()).Main)
	}
	if text, _ := f.lastSend(t)["text"].(string); text != "" {
		t.Fatalf("a voice start sent the model %q", text)
	}
}

// The web opens it through the durable start (`?defer_start=`, the receipt it polls): an empty prompt is admitted,
// runs, and settles with the idle conversation, nothing sent to the model.
func TestVoiceStartThroughTheDurableStart(t *testing.T) {
	h, _, _ := handoffHub(t)
	st := useInteractiveLatencyStore(h)
	path := "/api/v1/assistant/conversations?defer_start=" + handoffClient
	status, receipt := inboxCall(t, h.Service, "POST", path, `{"prompt":""}`)
	if status != 202 || receipt["operation_id"] != handoffClient || receipt["state"] != "queued" {
		t.Fatalf("admission status=%d %v", status, receipt)
	}
	row, err := st.ClaimAssistantTurn(t.Context())
	if err != nil || row == nil {
		t.Fatalf("claim %+v %v", row, err)
	}
	h.Service.runInteractiveTurn(t.Context(), st, *row)
	status, receipt = inboxCall(t, h.Service, "GET", "/api/v1/assistant/turns/"+handoffClient, "")
	sess, _ := receipt["session"].(map[string]any)
	if status != 200 || receipt["state"] != "done" || sess["session_id"] == "" || sess["status"] != proto.StatusIdle {
		t.Fatalf("settled status=%d %v", status, receipt)
	}
	if text, _ := h.f.lastSend(t)["text"].(string); text != "" {
		t.Fatalf("a voice start sent the model %q", text)
	}
}

// The main page's call through the durable start the web uses: an empty main start is admitted, runs, installs the
// conversation it opened as the main one and settles with it, idle, nothing sent to the model. (The first message the
// call relays then carries what an earlier main conversation left: hub TestNewMainStartedEmptyCarriesOverInTheFirstMessage.)
func TestVoiceStartTheMainConversationThroughTheDurableStart(t *testing.T) {
	h, _, _ := handoffHub(t)
	st := useInteractiveLatencyStore(h)
	status, receipt := inboxCall(t, h.Service, "POST", "/api/v1/assistant/conversations?defer_start="+handoffClient, `{"prompt":"","main":true}`)
	if status != 202 || receipt["state"] != "queued" {
		t.Fatalf("admission status=%d %v", status, receipt)
	}
	row, err := st.ClaimAssistantTurn(t.Context())
	if err != nil || row == nil {
		t.Fatalf("claim %+v %v", row, err)
	}
	h.Service.runInteractiveTurn(t.Context(), st, *row)
	status, receipt = inboxCall(t, h.Service, "GET", "/api/v1/assistant/turns/"+handoffClient, "")
	sess, _ := receipt["session"].(map[string]any)
	sid, _ := sess["session_id"].(string)
	if status != 200 || receipt["state"] != "done" || sid == "" || sess["status"] != proto.StatusIdle {
		t.Fatalf("settled status=%d %v", status, receipt)
	}
	if main := h.Service.settings(t.Context()).Main; main != sid {
		t.Fatalf("main conversation %q, the call opened %q", main, sid)
	}
	if text, _ := h.f.lastSend(t)["text"].(string); text != "" {
		t.Fatalf("a voice start sent the model %q", text)
	}
}
