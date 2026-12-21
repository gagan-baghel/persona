package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type handoffImageStore struct {
	draftServiceMemStore
	platformtest.InteractiveQueue
}

type handoffImageHub struct {
	draftAgentTestHub
	sendMu   sync.Mutex
	sentOnce []map[string]any
}

func (h *handoffImageHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == w.DeviceSessionSendOnce || call.Method == w.DeviceSessionSend {
		var p map[string]any
		_ = json.Unmarshal(call.Params, &p)
		h.sendMu.Lock()
		h.sentOnce = append(h.sentOnce, p)
		h.sendMu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	}
	return h.draftAgentTestHub.DeviceCall(ctx, call)
}

func (h *handoffImageHub) sendOnceCalls() []map[string]any {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	return append([]map[string]any(nil), h.sentOnce...)
}

func (h *handoffImageHub) startCalls() []draftAgentStartCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]draftAgentStartCall(nil), h.starts...)
}

func newHandoffImageHarness(t *testing.T, withMain bool) (*assistant.Service, *handoffImageStore, *handoffImageHub) {
	t.Helper()
	st := &handoffImageStore{}
	st.inbox = map[string][]byte{}
	st.done = map[string]*time.Time{}
	now := time.Now().UTC()
	seedInboxItem(t, &st.draftServiceMemStore, &assistant.InboxItem{
		ID: "gh:o/r#42", Source: "github", Kind: "mention", Account: "gh",
		Title: "Check screenshot", Preview: "See attached", UpdatedAt: now,
	})
	cfg := assistant.Settings{MachineID: "srv"}
	sessions := map[string]proto.Session{
		"conv-1": {MachineID: "srv", SessionID: "conv-1", Title: "Project chat", Assistant: true, Status: proto.StatusIdle, UpdatedAt: now},
	}
	if withMain {
		cfg.Main = "main-1"
		sessions["main-1"] = proto.Session{MachineID: "srv", SessionID: "main-1", Assistant: true, Status: proto.StatusIdle, UpdatedAt: now}
	}
	if err := st.PutSetting(t.Context(), "assistant", cfg); err != nil {
		t.Fatal(err)
	}
	hub := &handoffImageHub{
		draftAgentTestHub: draftAgentTestHub{
			hello: assistant.Hello{
				Owner: "Owner", Locale: "en",
				Assistant: assistant.Placement{MachineID: "srv", Machines: []string{"srv"}},
			},
			devices: []w.Device{{ID: "srv", Name: "Server", Home: "/tmp", Online: true, Reachable: true}},
			launchers: map[string][]proto.Launcher{
				"srv": {{Name: "claude", Agent: "claude", Source: "builtin", Assistant: true, InboxPolicy: true}},
			},
			sessionsByID: sessions,
		},
	}
	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return st },
		Logf:  func(string, ...any) {},
	})
	stopAssistant(t, svc)
	return svc, st, hub
}

func postJSON(svc *assistant.Service, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, reqbody.NewRelayed([]byte(body)))
	req.Header.Set(assistant.RoleHeader, "full")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

func waitTurnDone(t *testing.T, ctx context.Context, st *handoffImageStore, id string) *db.AssistantTurn {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var row *db.AssistantTurn
	for {
		row, _ = st.AssistantTurn(ctx, id)
		if row != nil && row.State == "done" {
			return row
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			return row
		case <-ctx.Done():
			return row
		}
	}
}

func TestInboxHandoffImagesDirectAndValidation(t *testing.T) {
	const imgData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	svc, st, hub := newHandoffImageHarness(t, true)

	// Image-only handoff succeeds and forwards images without storing base64 in inbox_items.
	rec := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff", `{"text":"","images":[{"mime":"image/png","data":"`+imgData+`"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("image-only handoff = %d %s", rec.Code, rec.Body)
	}
	calls := hub.sendOnceCalls()
	if len(calls) != 1 {
		t.Fatalf("sendOnce calls = %d, want 1", len(calls))
	}
	imgs, _ := calls[0]["images"].([]any)
	if len(imgs) != 1 {
		t.Fatalf("sendOnce images = %#v, want 1 image", calls[0]["images"])
	}
	if first, _ := imgs[0].(map[string]any); first["mime"] != "image/png" || first["data"] != imgData {
		t.Fatalf("sendOnce image payload = %#v", first)
	}
	raw, ok, err := st.InboxItem(t.Context(), "gh:o/r#42")
	if err != nil || !ok || strings.Contains(string(raw), imgData) {
		t.Fatalf("stored inbox item missing or leaked raw base64: ok=%v err=%v", ok, err)
	}

	// Second image-only handoff with different bytes does not collide on empty-text op seed.
	rec2 := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff", `{"text":"","images":[{"mime":"image/png","data":"DIFFERENT_BYTES"}]}`)
	if rec2.Code != http.StatusOK || len(hub.sendOnceCalls()) != 2 {
		t.Fatalf("second image-only handoff = %d %s, calls=%d", rec2.Code, rec2.Body, len(hub.sendOnceCalls()))
	}

	// Record-only request rejects images.
	recOnly := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff",
		`{"session":{"machine_id":"srv","session_id":"conv-1"},"kind":"conversation","images":[{"mime":"image/png","data":"`+imgData+`"}]}`)
	if recOnly.Code != http.StatusBadRequest || !strings.Contains(recOnly.Body.String(), "images must be empty when session is set") {
		t.Fatalf("record-only with images = %d %s", recOnly.Code, recOnly.Body)
	}

	// >20 images returns 413 images_over_limit.
	many := make([]proto.Image, proto.HubImageLimits.For("").PerMessage+1)
	for i := range many {
		many[i] = proto.Image{Mime: "image/png", Data: "AAAA"}
	}
	manyBody, _ := json.Marshal(map[string]any{"text": "", "images": many})
	overCount := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff", string(manyBody))
	if overCount.Code != http.StatusRequestEntityTooLarge || !strings.Contains(overCount.Body.String(), proto.CodeImagesOverLimit) {
		t.Fatalf(">20 images = %d %s", overCount.Code, overCount.Body)
	}

	// Body > 1 MiB succeeds (cap raised from 1 MiB to proto.MessageBodyLimit), > 32 MiB returns 413 too_large.
	bigData := strings.Repeat("A", (1<<20)+64*1024)
	bigRec := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff", `{"text":"","images":[{"mime":"image/png","data":"`+bigData+`"}]}`)
	if bigRec.Code != http.StatusOK {
		t.Fatalf(">1MiB handoff = %d %s", bigRec.Code, bigRec.Body)
	}
	raw, _, _ = st.InboxItem(t.Context(), "gh:o/r#42")
	if strings.Contains(string(raw), "AAAAAAAAAAAA") {
		t.Fatal("stored inbox item leaked large image payload")
	}

	tooBig := `{"text":"` + strings.Repeat("a", proto.MessageBodyLimit+1) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/gh:o%2Fr%2342/handoff", strings.NewReader(tooBig))
	req.Header.Set(assistant.RoleHeader, "full")
	tbRec := httptest.NewRecorder()
	svc.ServeHTTP(tbRec, req)
	if tbRec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(tbRec.Body.String(), proto.CodeTooLarge) {
		t.Fatalf(">32MiB handoff = %d %s", tbRec.Code, tbRec.Body)
	}

	// When no main conversation exists yet, image-only handoff starts Main with images.
	svcNew, _, hubNew := newHandoffImageHarness(t, false)
	if r := postJSON(svcNew, "/api/v1/inbox/gh:o%2Fr%2342/handoff", `{"text":"","images":[{"mime":"image/png","data":"`+imgData+`"}]}`); r.Code != http.StatusOK {
		t.Fatalf("start main image-only = %d %s", r.Code, r.Body)
	}
	starts := hubNew.startCalls()
	if len(starts) != 1 {
		t.Fatalf("start main calls = %d, want 1", len(starts))
	}
	if imgs, _ := starts[0].Params["images"].([]any); len(imgs) != 1 {
		t.Fatalf("start main images = %#v, want 1", starts[0].Params["images"])
	}
}

func TestInboxHandoffQueueValidationAndDelivery(t *testing.T) {
	const imgData = "QUEUED_IMAGE_BASE64_PAYLOAD"
	t.Run("validation", func(t *testing.T) {
		svc, _, _ := newHandoffImageHarness(t, true)
		bad := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff/queue", `{"text":"  ","client_id":"11111111-1111-4111-8111-111111111111"}`)
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("empty queue = %d %s", bad.Code, bad.Body)
		}
		many := make([]proto.Image, proto.HubImageLimits.For("").PerMessage+1)
		for i := range many {
			many[i] = proto.Image{Mime: "image/png", Data: "AA"}
		}
		mb, _ := json.Marshal(map[string]any{"text": "", "images": many, "client_id": "11111111-1111-4111-8111-111111111112"})
		if r := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff/queue", string(mb)); r.Code != http.StatusRequestEntityTooLarge || !strings.Contains(r.Body.String(), proto.CodeImagesOverLimit) {
			t.Fatalf("queue >20 = %d %s", r.Code, r.Body)
		}
	})

	startQueue := func(t *testing.T) (*assistant.Service, *handoffImageStore, *handoffImageHub, context.Context) {
		t.Helper()
		svc, st, hub := newHandoffImageHarness(t, true)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			svc.Run(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
		return svc, st, hub, ctx
	}

	t.Run("main", func(t *testing.T) {
		svc, st, hub, ctx := startQueue(t)
		const mainID = "22222222-2222-4222-8222-222222222222"
		if q := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff/queue",
			`{"text":"","main":true,"images":[{"mime":"image/png","data":"`+imgData+`"}],"client_id":"`+mainID+`"}`); q.Code != http.StatusAccepted {
			t.Fatalf("queue main = %d %s", q.Code, q.Body)
		}
		row := waitTurnDone(t, ctx, st, mainID)
		calls := hub.sendOnceCalls()
		if len(calls) != 1 || calls[0]["session_id"] != "main-1" {
			t.Fatalf("queued main sendOnce calls = %#v, row=%+v", calls, row)
		}
		if imgs, _ := calls[0]["images"].([]any); len(imgs) != 1 {
			t.Fatalf("queued main images = %#v", calls[0]["images"])
		}
		if raw, _, _ := st.InboxItem(ctx, "gh:o/r#42"); strings.Contains(string(raw), imgData) {
			t.Fatal("queued main handoff leaked raw base64 into inbox_items")
		}
	})

	t.Run("conversation", func(t *testing.T) {
		svc, st, hub, ctx := startQueue(t)
		const convID = "33333333-3333-4333-8333-333333333333"
		if qc := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff/queue",
			`{"text":"","session":{"machine_id":"srv","session_id":"conv-1"},"images":[{"mime":"image/png","data":"`+imgData+`"}],"client_id":"`+convID+`"}`); qc.Code != http.StatusAccepted {
			t.Fatalf("queue conv = %d %s", qc.Code, qc.Body)
		}
		row := waitTurnDone(t, ctx, st, convID)
		calls := hub.sendOnceCalls()
		if len(calls) != 1 || calls[0]["session_id"] != "conv-1" {
			t.Fatalf("queued conv sendOnce calls = %#v, row=%+v", calls, row)
		}
		if imgs, _ := calls[0]["images"].([]any); len(imgs) != 1 {
			t.Fatalf("queued conv images = %#v", calls[0]["images"])
		}
		if raw, _, _ := st.InboxItem(ctx, "gh:o/r#42"); strings.Contains(string(raw), imgData) {
			t.Fatal("queued conv handoff leaked raw base64 into inbox_items")
		}
	})

	t.Run("new", func(t *testing.T) {
		svc, st, hub, ctx := startQueue(t)
		const newID = "44444444-4444-4444-8444-444444444444"
		if qn := postJSON(svc, "/api/v1/inbox/gh:o%2Fr%2342/handoff/queue",
			`{"text":"look","images":[{"mime":"image/png","data":"`+imgData+`"}],"client_id":"`+newID+`"}`); qn.Code != http.StatusAccepted {
			t.Fatalf("queue new = %d %s", qn.Code, qn.Body)
		}
		row := waitTurnDone(t, ctx, st, newID)
		starts := hub.startCalls()
		if len(starts) != 1 {
			t.Fatalf("queued new start calls = %d, row=%+v", len(starts), row)
		}
		if imgs, _ := starts[0].Params["images"].([]any); len(imgs) != 1 {
			t.Fatalf("queued new start images = %#v", starts[0].Params["images"])
		}
		if raw, _, _ := st.InboxItem(ctx, "gh:o/r#42"); strings.Contains(string(raw), imgData) {
			t.Fatal("queued new handoff leaked raw base64 into inbox_items")
		}
	})
}
