package inboxcontext

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestHandoffOpSeed(t *testing.T) {
	if got := HandoffOpSeed("item-1", "check", nil); got != "inbox handoff\nitem-1\ncheck" {
		t.Fatalf("nil images seed = %q, want legacy seed", got)
	}
	if got := HandoffOpSeed("item-1", "check", []proto.Image{}); got != "inbox handoff\nitem-1\ncheck" {
		t.Fatalf("empty images seed = %q, want legacy seed", got)
	}

	a := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "image/png", Data: "AAAA"}})
	b := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "image/png", Data: "BBBB"}})
	c := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "image/jpeg", Data: "AAAA"}})
	if !strings.HasPrefix(a, "inbox handoff\nitem-1\n\nimages:") || len(strings.TrimPrefix(a, "inbox handoff\nitem-1\n\nimages:")) != 64 {
		t.Fatalf("unexpected image seed format: %q", a)
	}
	if a == b || a == c || b == c {
		t.Fatalf("distinct image-only handoffs collided: a=%q b=%q c=%q", a, b, c)
	}
	if a2 := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "image/png", Data: "AAAA"}}); a != a2 {
		t.Fatalf("seed is not deterministic: %q vs %q", a, a2)
	}

	// Length framing prevents concatenation collisions across mime/data and element boundaries.
	x := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "ab", Data: "c"}})
	y := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "a", Data: "bc"}})
	if x == y {
		t.Fatalf("mime/data boundary collision: %q", x)
	}
	m1 := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "a", Data: "b"}, {Mime: "c", Data: "d"}})
	m2 := HandoffOpSeed("item-1", "", []proto.Image{{Mime: "a", Data: "bcd"}})
	if m1 == m2 {
		t.Fatalf("element boundary collision: %q", m1)
	}
}

func TestDecodeHandoffBody(t *testing.T) {
	type payload struct {
		Text string `json:"text"`
	}
	var got payload
	r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", reqbody.NewRelayed([]byte(`{"text":"hello"}`)))
	w := httptest.NewRecorder()
	if !DecodeHandoffBody(w, r, &got) || got.Text != "hello" {
		t.Fatalf("relayed decode failed: ok=%v got=%+v code=%d", got.Text == "hello", got, w.Code)
	}

	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", strings.NewReader(`{"text":`))
	badW := httptest.NewRecorder()
	if DecodeHandoffBody(badW, badReq, &payload{}) || badW.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d %s, want 400", badW.Code, badW.Body)
	}

	big := make([]byte, proto.MessageBodyLimit+1)
	copy(big, `{"text":"`)
	for i := 9; i < len(big)-2; i++ {
		big[i] = 'a'
	}
	copy(big[len(big)-2:], `"}`)
	bigReq := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", bytes.NewReader(big))
	bigW := httptest.NewRecorder()
	var out struct {
		Code string `json:"code"`
	}
	if DecodeHandoffBody(bigW, bigReq, &payload{}) || bigW.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(bigW.Body.Bytes(), &out) != nil || out.Code != proto.CodeTooLarge {
		t.Fatalf("oversized body = %d %s, want 413 %q", bigW.Code, bigW.Body, proto.CodeTooLarge)
	}
}
