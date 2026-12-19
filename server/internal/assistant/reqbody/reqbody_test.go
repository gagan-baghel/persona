package reqbody

import (
	"bytes"
	"fmt"
	"github.com/nwverse/persona/server/internal/recordingwire"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
)

// startBody is what POST /api/v1/assistant/conversations decodes (start.go).
type startBody struct {
	Prompt         string        `json:"prompt"`
	Images         []proto.Image `json:"images"`
	Launcher       string        `json:"launcher"`
	PermissionMode string        `json:"permission_mode"`
	Effort         string        `json:"effort"`
	Main           bool          `json:"main"`
	Purpose        string        `json:"purpose"`
	MachineID      string        `json:"machine_id"`
	Space          string        `json:"space"`
	ReportTasks    bool          `json:"report_tasks"`
	Guest          *guestSpec    `json:"guest"`
}

// guestSpec is the assistant's GuestSpec as a start's body carries it.
type guestSpec struct {
	Tools []string `json:"tools"`
}

// decoded is what came of decoding a body: the value, the error, and the response a route answers with it
// (apierr.Write 400, as start.go and kb_recordings.go do).
type decoded struct {
	value  any
	err    string
	status int
	header http.Header
	body   string
}

// decodeWith decodes body, of a request that says its length, into *v with decode.
func decodeWith[T any](decode func(http.ResponseWriter, *http.Request, any, int64) error, body io.ReadCloser, n int, v T, limit int64) decoded {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", nil)
	r.Body, r.ContentLength = body, int64(n)
	w := httptest.NewRecorder()
	err := decode(w, r, &v, limit)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
	}
	return decoded{v, fmt.Sprintf("%T %v", err, err), w.Code, w.Header(), w.Body.String()}
}

// sameAsDecodeBody: DecodeLarge of a relayed body says what Decode (encoding/json's Decoder) says of it.
func sameAsDecodeBody[T any](t *testing.T, b []byte, v T, limit int64) {
	t.Helper()
	got := decodeWith(DecodeLarge, NewRelayed(b), len(b), v, limit)
	want := decodeWith(Decode, io.NopCloser(bytes.NewReader(b)), len(b), v, limit)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%T of %q (limit %d):\n got %#v\nwant %#v", v, b, limit, got, want)
	}
}

func TestDecodeLargeBodyIsDecodeBody(t *testing.T) {
	for _, c := range []struct {
		name    string
		body    string
		limit   func(n int64) int64 // of a body of n bytes; nil: 1 MiB
		inPlace bool                // decoded where it is, into both (else Decode does it)
	}{
		{"valid", `{"prompt":"hi","purpose":"none","images":[{"mime":"image/png","data":"AAEC"}],"guest":{"tools":["a","b"]}}`, nil, true},
		{"valid recording", `{"revision":3,"started_at":"2024-05-01T10:00:00Z","duration":1.5,"segments":[{"start":0,"end":1.5,"text":"x"}],"complete":true}`, nil, true},
		{"other names", `{"PROMPT":"a","Revision":2,"report_Tasks":true}`, nil, true},
		{"escapes", `{"prompt":"\u2028\u2029\ud800x\"\\\/\u00e9","title":"\ud83d\ude00"}`, nil, true},
		{"null", `null`, nil, true},
		{"null field", `{"guest":null,"ended_at":null}`, nil, true},
		{"trailing data", `{"prompt":"a"} {"prompt":"b"}`, nil, true},
		{"trailing garbage", `{"prompt":"a"}}garbage`, nil, true},
		{"trailing whitespace", "{\"prompt\":\"a\"} \n\t\r", nil, true},
		{"leading whitespace", " \n{\"prompt\":\"a\"}", nil, true},
		{"syntax error", `{"prompt":"a",}`, nil, false},
		{"cut short", `{"prompt":`, nil, false},
		{"open", `{`, nil, false},
		{"bad literal", `nul`, nil, false},
		{"control character", "{\"prompt\":\"a\x01\"}", nil, false},
		{"type error", `{"prompt":1,"purpose":"after"}`, nil, false},
		{"type error inside", `{"guest":{"tools":"a"},"revision":"x","title":"after"}`, nil, false},
		{"bad time", `{"started_at":"yesterday","title":"after"}`, nil, false},
		{"too large a number", `{"revision":12345678901234567890,"duration":1e400}`, nil, false},
		{"array", `[]`, nil, false},
		{"string", `"str"`, nil, false},
		{"unknown field", `{"nope":{"deep":[1,2]},"prompt":"a"}`, nil, true},
		{"duplicate key", `{"prompt":"a","prompt":"b","guest":{"tools":["a"]},"guest":{"tools":["b"]}}`, nil, true},
		{"invalid UTF-8", "{\"prompt\":\"a\xffb\xc3\",\"pro\xffmpt\":\"c\"}", nil, true},
		{"empty body", ``, nil, false},
		{"only whitespace", " \n ", nil, false},
		{"at the limit", `{"prompt":"at the limit"}`, func(n int64) int64 { return n }, true},
		{"over the limit", `{"prompt":"over the limit"}`, func(n int64) int64 { return n - 1 }, false},
		{"over the limit, first value within", `{"prompt":"a"}  {"prompt":"b"}`, func(n int64) int64 { return n - 10 }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, limit := []byte(c.body), int64(1<<20)
			if c.limit != nil {
				limit = c.limit(int64(len(b)))
			}
			sameAsDecodeBody(t, b, startBody{}, limit)
			sameAsDecodeBody(t, b, recordingwire.RecordingUpload{}, limit)
			sameAsDecodeBody[any](t, b, nil, limit)
			sameAsDecodeBody(t, b, map[string]string(nil), limit)
			if inPlace := int64(len(b)) <= limit && decodeInPlace(b, new(startBody)) == nil && decodeInPlace(b, new(recordingwire.RecordingUpload)) == nil; inPlace != c.inPlace {
				t.Errorf("decoded in place: %v, want %v", inPlace, c.inPlace)
			}
		})
	}
}

// TestDecodeLargeBodyOtherwise: a value already set, a body read already, or one that is not relayed: Decode.
func TestDecodeLargeBodyOtherwise(t *testing.T) {
	set := startBody{Space: "health", Purpose: "set"}
	for _, b := range []string{`{"prompt":"a"}`, `{"prompt":"a","purpose":1}`, `{"guest":{"tools":["a"]}}`} {
		sameAsDecodeBody(t, []byte(b), set, 1<<20)

		read := NewRelayed([]byte(b))
		_, _ = read.Read(make([]byte, 1))
		got := decodeWith(DecodeLarge, read, len(b), startBody{}, 1<<20)
		want := decodeWith(Decode, io.NopCloser(bytes.NewReader([]byte(b)[1:])), len(b), startBody{}, 1<<20)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("read already %q:\n got %#v\nwant %#v", b, got, want)
		}

		got = decodeWith(DecodeLarge, io.NopCloser(bytes.NewReader([]byte(b))), len(b), startBody{}, 1<<20)
		want = decodeWith(Decode, io.NopCloser(bytes.NewReader([]byte(b))), len(b), startBody{}, 1<<20)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("not relayed %q:\n got %#v\nwant %#v", b, got, want)
		}
	}
}
