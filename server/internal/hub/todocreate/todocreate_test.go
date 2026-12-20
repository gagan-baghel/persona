package todocreate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// endlessBody is a JSON object whose string value never ends; it counts what was read of it.
type endlessBody struct {
	head []byte
	read int64
}

func (b *endlessBody) Read(p []byte) (int, error) {
	for i := range p {
		if b.read < int64(len(b.head)) {
			p[i] = b.head[b.read]
		} else {
			p[i] = 'a'
		}
		b.read++
	}
	return len(p), nil
}

func (b *endlessBody) Close() error { return nil }

// failingBody is a request body whose read fails with err.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }
func (b failingBody) Close() error             { return nil }

// A body over the limit is answered 413 too_large after about the cap, not read whole.
func TestCheckRefusesBodyOverLimit(t *testing.T) {
	const limit = 4 << 10
	body := &endlessBody{head: []byte(`{"images":[{"id":"`)}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos", nil)
	r.Body = body
	w := httptest.NewRecorder()
	withImages, ok := Check(w, r, limit)
	if withImages || ok {
		t.Fatalf("endless body: images=%v ok=%v, want a refusal", withImages, ok)
	}
	var out struct {
		Code string `json:"code"`
	}
	if w.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Code != proto.CodeTooLarge {
		t.Fatalf("endless body: %d %s, want 413 %q", w.Code, w.Body, proto.CodeTooLarge)
	}
	if body.read > limit+1 {
		t.Fatalf("read %d bytes of an endless body (limit %d)", body.read, limit)
	}
}

// A body of exactly the limit is accepted and restored byte for byte for the relay; one byte over is refused.
func TestCheckReadsAtLimitAndRestores(t *testing.T) {
	const limit = 1 << 10
	const prefix = `{"images":[{"id":"d0000000-0000-4000-8000-000000000001"}],"pad":"`
	const suffix = `"}`
	atLimit := prefix + strings.Repeat("a", limit-len(prefix)-len(suffix)) + suffix
	if len(atLimit) != limit {
		t.Fatalf("test body is %d bytes, want the limit %d", len(atLimit), limit)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(atLimit))
	w := httptest.NewRecorder()
	withImages, ok := Check(w, r, limit)
	if !ok || !withImages {
		t.Fatalf("body of exactly the limit: images=%v ok=%v", withImages, ok)
	}
	restored, err := io.ReadAll(r.Body)
	if err != nil || !bytes.Equal(restored, []byte(atLimit)) {
		t.Fatalf("body of exactly the limit was not restored for the relay: %d bytes, err=%v", len(restored), err)
	}
	over := httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(atLimit+" "))
	ow := httptest.NewRecorder()
	withImages, ok = Check(ow, over, limit)
	if withImages || ok {
		t.Fatalf("body one byte over the limit: images=%v ok=%v, want a refusal", withImages, ok)
	}
	if ow.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body one byte over the limit: %d %s, want 413", ow.Code, ow.Body)
	}
}

// A body that cannot be read at all is answered 400, as the hub answers any other unreadable body.
func TestCheckRefusesUnreadableBody(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos", nil)
	r.Body = failingBody{err: errors.New("connection reset")}
	w := httptest.NewRecorder()
	if withImages, ok := Check(w, r, 1<<10); withImages || ok || w.Code != http.StatusBadRequest {
		t.Fatalf("unreadable body: images=%v ok=%v code=%d, want 400", withImages, ok, w.Code)
	}
}

// Image and image-less bodies within the limit keep their flag and are restored for the relay; malformed JSON takes the
// ordinary validation route.
func TestCheckPassesBodiesThrough(t *testing.T) {
	const limit = 1 << 20
	for _, tc := range []struct {
		name   string
		body   string
		images bool
	}{
		{"image create", `{"title":"Create once","images":[{"id":"d0000000-0000-4000-8000-000000000001","mime":"image/png","data":"aW1hZ2U="}]}`, true},
		{"empty images", `{"title":"Empty images","images":[]}`, false},
		{"null images", `{"title":"Null images","images":null}`, false},
		{"no images", `{"title":"Plain create"}`, false},
		{"malformed JSON", `{"title":`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			withImages, ok := Check(w, r, limit)
			if !ok || withImages != tc.images {
				t.Fatalf("images=%v ok=%v, want images=%v", withImages, ok, tc.images)
			}
			restored, err := io.ReadAll(r.Body)
			if err != nil || string(restored) != tc.body {
				t.Fatalf("body was not restored for the relay: %q, err=%v", restored, err)
			}
			if w.Code != http.StatusOK || w.Body.Len() != 0 {
				t.Fatalf("an accepted body was answered early: %d %s", w.Code, w.Body)
			}
		})
	}
	chunked := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", io.NopCloser(strings.NewReader(`{"text":"hi"}`)))
	chunked.ContentLength = -1
	cw := httptest.NewRecorder()
	if withImages, ok := Check(cw, chunked, limit); !ok || withImages || chunked.ContentLength != 13 {
		t.Fatalf("chunked body: images=%v ok=%v len=%d, want false true 13", withImages, ok, chunked.ContentLength)
	}
	empty := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", http.NoBody)
	if withImages, ok := Check(httptest.NewRecorder(), empty, limit); !ok || withImages {
		t.Fatalf("empty body: images=%v ok=%v, want false true", withImages, ok)
	}
}
