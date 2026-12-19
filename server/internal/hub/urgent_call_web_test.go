package hub

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// A ring reaches the computers only when the manager says so, and only those that ring for calls: a browser with no
// page open whose subscription declares it gets a push of kind call; a full-role page open now that declares it is
// counted (it shows the call from the manager's urgent_call event) and its browser is not pushed; an older browser or
// page, or a read-only one, is neither. With no phone, a computer that rang is enough for the call not to be "no
// phone".
func TestRingCallRingsTheComputersThatRing(t *testing.T) {
	f := newFakePushService(t)
	h := webPushHub(t, f)
	mux := h.routes()
	ringing := f.browser(t, "/push/ring")
	subscribe(t, h, mux, "web-ring", ringing, `,"features":["urgent_call_ring"]`)
	older := f.browser(t, "/push/older")
	subscribe(t, h, mux, "web-older", older, "")
	ctx := context.Background()

	// Computers off: the phones only, and there is none.
	if res := h.ringCall(ctx, "assistant", testRing); res.Devices != 0 || res.Reason != assistantwire.CallNoPhone {
		t.Fatalf("off: %+v", res)
	}
	f.none(t)

	// On: the browser that rings is pushed the call, in its language, under the call's own tag; the older one is not.
	ring := testRing
	ring.Computers = true
	if res := h.ringCall(ctx, "assistant", ring); res.Devices != 1 || res.Reason != "" {
		t.Fatalf("on: %+v", res)
	}
	r := f.next(t)
	if r.path != "/push/ring" {
		t.Fatalf("pushed %s", r.path)
	}
	msg := webOpened(t, ringing, r)
	want := map[string]any{"kind": "call", "id": "call_7f3a", "call_kind": "urgent", "conversation_id": "conv_1", "title": i18n.T(i18n.En, "hub-webpush.call_urgent"),
		"body": "登录失败率 18%", "link": "/persona/conv_1"}
	for k, v := range want {
		if msg[k] != v {
			t.Fatalf("%s = %v, want %v (%v)", k, msg[k], v, msg)
		}
	}
	if got := r.header.Get("Urgency"); got != "high" {
		t.Fatalf("urgency %q", got)
	}
	f.none(t)

	// A review meeting's call says so.
	review := ring
	review.Kind = assistantwire.UrgentCallKindReview
	h.ringCall(ctx, "assistant", review)
	if msg := webOpened(t, ringing, f.next(t)); msg["title"] != i18n.T(i18n.En, "hub-webpush.call_review") || msg["call_kind"] != "review" {
		t.Fatalf("review: %v", msg)
	}

	// Its page open and ringing: counted once (two tabs), not pushed. A read-only page and an older page are not counted.
	for _, p := range []struct {
		device, role, hello string
	}{
		{"credential-1", roleFull, `{"type":"client_hello","device_id":"web-ring","platform":"web","features":["urgent_call_ring"]}`},
		{"credential-1", roleFull, `{"type":"client_hello","device_id":"web-ring","platform":"web","features":["urgent_call_ring"]}`},
		{"credential-2", "readonly", `{"type":"client_hello","device_id":"web-shared","platform":"web","features":["urgent_call_ring"]}`},
		{"credential-3", roleFull, `{"type":"client_hello","device_id":"web-older-page","platform":"web"}`},
	} {
		c := &client{device: p.device, role: p.role, out: make(chan []byte, 8)}
		h.mu.Lock()
		h.clients[c] = struct{}{}
		h.mu.Unlock()
		h.onClientMessage(ctx, c, []byte(p.hello))
	}
	if res := h.ringCall(ctx, "assistant", ring); res.Devices != 1 || res.Reason != "" {
		t.Fatalf("page open: %+v", res)
	}
	f.none(t)
}
