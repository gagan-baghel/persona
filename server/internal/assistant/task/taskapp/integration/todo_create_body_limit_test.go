package integration_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/proto"
)

// oversizedProbeBody streams an unterminated JSON string up to abortAt bytes so a missing body limit
// fails fast in tests instead of exhausting test memory, while recording exact bytes read.
type oversizedProbeBody struct {
	head    []byte
	abortAt int64
	read    int64
}

func (b *oversizedProbeBody) Read(p []byte) (int, error) {
	if b.read >= b.abortAt {
		return 0, errors.New("handler read past oversized probe cap without rejecting")
	}
	n := len(p)
	if rem := b.abortAt - b.read; int64(n) > rem {
		n = int(rem)
	}
	for i := 0; i < n; i++ {
		if b.read < int64(len(b.head)) {
			p[i] = b.head[b.read]
		} else {
			p[i] = 'a'
		}
		b.read++
	}
	return n, nil
}

func (b *oversizedProbeBody) Close() error { return nil }

func newTodoCreateTestService(t *testing.T) *assistant.Service {
	t.Helper()
	h := &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")}
	return assistant.New(assistant.Options{Hub: h, Logf: func(string, ...any) {}})
}

func tinyTodoPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func buildPaddedTodoJSON(t *testing.T, totalBytes int) []byte {
	t.Helper()
	const prefix = `{"title":"At limit","notes":"`
	const suffix = `"}`
	padLen := totalBytes - len(prefix) - len(suffix)
	if padLen < 0 {
		t.Fatalf("totalBytes %d smaller than JSON framing", totalBytes)
	}
	out := make([]byte, totalBytes)
	copy(out, prefix)
	for i := len(prefix); i < totalBytes-len(suffix); i++ {
		out[i] = 'a'
	}
	copy(out[totalBytes-len(suffix):], suffix)
	return out
}

func clipBody(b []byte) string {
	if len(b) > 256 {
		return string(b[:256]) + "...(truncated)"
	}
	return string(b)
}

func TestTodoCreateRejectsOversizedBodyWith413(t *testing.T) {
	s := newTodoCreateTestService(t)
	for _, path := range []string{"/api/v1/todos", "/api/v1/tasks"} {
		t.Run(path+"/stream_over_limit", func(t *testing.T) {
			probe := &oversizedProbeBody{
				head:    []byte(`{"title":"Oversized","notes":"`),
				abortAt: proto.MessageBodyLimit + (1 << 20),
			}
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Body = probe
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)

			var out struct {
				Code string `json:"code"`
			}
			if rec.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Code != proto.CodeTooLarge {
				t.Fatalf("POST %s oversized stream: status=%d body=%s, want 413 %q", path, rec.Code, clipBody(rec.Body.Bytes()), proto.CodeTooLarge)
			}
			if probe.read > proto.MessageBodyLimit+4096 {
				t.Fatalf("POST %s read %d bytes from oversized stream (limit %d)", path, probe.read, proto.MessageBodyLimit)
			}
		})

		t.Run(path+"/one_byte_over_limit", func(t *testing.T) {
			over := buildPaddedTodoJSON(t, proto.MessageBodyLimit+1)
			for _, tc := range []struct {
				name string
				body io.ReadCloser
			}{
				{"direct", io.NopCloser(bytes.NewReader(over))},
				{"relayed", reqbody.NewRelayed(over)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodPost, path, nil)
					req.Body = tc.body
					req.ContentLength = int64(len(over))
					rec := httptest.NewRecorder()
					s.ServeHTTP(rec, req)

					var out struct {
						Code string `json:"code"`
					}
					if rec.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Code != proto.CodeTooLarge {
						t.Fatalf("POST %s (%s) 1 byte over limit: status=%d body=%s, want 413 %q", path, tc.name, rec.Code, clipBody(rec.Body.Bytes()), proto.CodeTooLarge)
					}
				})
			}
		})
	}
}

func TestTodoCreateAcceptsBodyAtExactLimit(t *testing.T) {
	s := newTodoCreateTestService(t)
	atLimit := buildPaddedTodoJSON(t, proto.MessageBodyLimit)
	for _, path := range []string{"/api/v1/todos", "/api/v1/tasks"} {
		for _, tc := range []struct {
			name string
			body io.ReadCloser
		}{
			{"direct", io.NopCloser(bytes.NewReader(atLimit))},
			{"relayed", reqbody.NewRelayed(atLimit)},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, path, nil)
				req.Body = tc.body
				req.ContentLength = int64(len(atLimit))
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("POST %s (%s) at exact limit (%d bytes): status=%d body=%s, want 200",
						path, tc.name, len(atLimit), rec.Code, clipBody(rec.Body.Bytes()))
				}
			})
		}
	}
}

func TestTodoCreateNormalWithAndWithoutImages(t *testing.T) {
	s := newTodoCreateTestService(t)
	pngData := tinyTodoPNG(t)

	for _, path := range []string{"/api/v1/todos", "/api/v1/tasks"} {
		t.Run(path+"/without_images", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"title":"Plain create","notes":"no images"}`))
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Plain create"`) {
				t.Fatalf("POST %s without images: status=%d body=%s", path, rec.Code, rec.Body.String())
			}
		})

		t.Run(path+"/with_image", func(t *testing.T) {
			payload, _ := json.Marshal(map[string]any{
				"title": "Image create",
				"notes": "screenshot attached",
				"images": []map[string]any{{
					"id":   "d0000000-0000-4000-8000-000000000001",
					"mime": "image/png",
					"data": pngData,
				}},
			})
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Image create"`) {
				t.Fatalf("POST %s with image: status=%d body=%s", path, rec.Code, rec.Body.String())
			}
			if path == "/api/v1/todos" && !strings.Contains(rec.Body.String(), `"image/png"`) {
				t.Fatalf("POST %s with image missing image metadata: %s", path, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), pngData) {
				t.Fatalf("POST %s response leaked raw base64 image data", path)
			}
		})
	}
}
