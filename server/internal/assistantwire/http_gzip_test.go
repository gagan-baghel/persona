package assistantwire_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestHTTPResponseWithBodyGzip(t *testing.T) {
	const threshold = 8 << 10
	for _, tc := range []struct {
		name   string
		size   int
		accept bool
		status int
		header http.Header
	}{
		{"below threshold", threshold - 1, true, http.StatusOK, nil},
		{"old hub", threshold, false, http.StatusOK, nil},
		{"already encoded", threshold, true, http.StatusOK, http.Header{"Content-Encoding": {"br"}}},
		{"already encoded lowercase", threshold, true, http.StatusOK, http.Header{"content-encoding": {"br"}}},
		{"error", threshold, true, http.StatusBadRequest, nil},
		{"not modified", 0, true, http.StatusNotModified, http.Header{"Etag": {`W/"snapshot"`}}},
		{"partial", threshold, true, http.StatusPartialContent, http.Header{"Content-Range": {"bytes 0-8191/16384"}}},
		{"sets cookies", threshold, true, http.StatusOK, http.Header{"Set-Cookie": {"example=value"}}},
		{"sets cookies lowercase", threshold, true, http.StatusOK, http.Header{"set-cookie": {"example=value"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := assistantwire.HTTPResponse{Status: tc.status, Header: tc.header, Body: bytes.Repeat([]byte("a"), tc.size)}
			if got := res.WithBodyGzip(tc.accept); !reflect.DeepEqual(got, res) {
				t.Fatalf("response changed: status %d, header %v, body %d bytes", got.Status, got.Header, len(got.Body))
			}
		})
	}

	for _, tc := range []struct {
		name       string
		vary, want []string
	}{
		{"append", []string{"Origin", "Accept-Language"}, []string{"Origin", "Accept-Language", "Accept-Encoding"}},
		{"already varies", []string{"Origin, accept-encoding"}, []string{"Origin, accept-encoding"}},
		{"wildcard", []string{"*"}, []string{"*"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{
				"Content-Type": {"application/json"}, "Content-Length": {"8192"}, "Vary": tc.vary, "Etag": {`"snapshot"`},
			}
			body := append([]byte(`{"text":"`), bytes.Repeat([]byte("a"), threshold-len(`{"text":""}`))...)
			body = append(body, `"}`...)
			res := assistantwire.HTTPResponse{Status: http.StatusOK, Header: h, Body: body}
			got := res.WithBodyGzip(true)
			hdr := http.Header(got.Header)
			if got.Status != res.Status || hdr.Get("Content-Encoding") != "gzip" || hdr.Get("Content-Length") != "" ||
				hdr.Get("Content-Type") != "application/json" || hdr.Get("ETag") != `W/"snapshot"` ||
				!slices.Equal(hdr.Values("Vary"), tc.want) {
				t.Fatalf("response status %d headers %v", got.Status, hdr)
			}
			z, err := gzip.NewReader(bytes.NewReader(got.Body))
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			decoded, err := io.ReadAll(z)
			if err != nil || !bytes.Equal(decoded, body) {
				t.Fatalf("decoded %d bytes, want original %d bytes: %v", len(decoded), len(body), err)
			}
			if h.Get("Content-Encoding") != "" || h.Get("Content-Length") != "8192" {
				t.Fatalf("original headers changed: %v", h)
			}
		})
	}

	t.Run("non-canonical compressible headers", func(t *testing.T) {
		raw := map[string][]string{
			"content-type":   {"application/json"},
			"content-length": {"8192"},
			"vary":           {"Origin"},
			"etag":           {`"snapshot"`},
		}
		body := append([]byte(`{"text":"`), bytes.Repeat([]byte("a"), threshold-len(`{"text":""}`))...)
		body = append(body, `"}`...)
		got := (assistantwire.HTTPResponse{Status: http.StatusOK, Header: raw, Body: body}).WithBodyGzip(true)
		for k := range got.Header {
			if http.CanonicalHeaderKey(k) != k {
				t.Fatalf("non-canonical output key %q in %v", k, got.Header)
			}
		}
		hdr := http.Header(got.Header)
		if hdr.Get("Content-Encoding") != "gzip" || hdr.Get("Content-Length") != "" ||
			hdr.Get("Content-Type") != "application/json" || hdr.Get("ETag") != `W/"snapshot"` ||
			!slices.Equal(hdr.Values("Vary"), []string{"Origin", "Accept-Encoding"}) {
			t.Fatalf("unexpected compressed headers: %v", hdr)
		}
	})
}

func TestHTTPBodyGzipLegacyEnvelope(t *testing.T) {
	type legacyRequest struct {
		Method string `json:"method"`
		Path   string `json:"path"`
	}
	legacy := legacyRequest{Method: http.MethodGet, Path: "/api/v1/assistant"}
	raw, err := rpc.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var current assistantwire.HTTPRequest
	if err := json.Unmarshal(raw, &current); err != nil || current.AcceptBodyGzip {
		t.Fatalf("old hub request: %+v, %v", current, err)
	}
	same, err := rpc.Marshal(current)
	if err != nil || !bytes.Equal(same, raw) {
		t.Fatalf("optional field must be omitted: %s, %v", same, err)
	}
	current.AcceptBodyGzip = true
	newWire, err := rpc.Marshal(current)
	if err != nil || !bytes.Contains(newWire, []byte(`"accept_body_gzip":true`)) {
		t.Fatalf("new hub request: %s, %v", newWire, err)
	}
	var old legacyRequest
	if err := json.Unmarshal(newWire, &old); err != nil || old != legacy {
		t.Fatalf("old manager request: %+v, %v", old, err)
	}
}

func TestHTTPBodyGzipBusSize(t *testing.T) {
	var fixture bytes.Buffer
	fixture.WriteString(`{"items":[`)
	for i := range 3717 {
		if i > 0 {
			fixture.WriteByte(',')
		}
		fmt.Fprintf(&fixture, `{"id":"%x","source":"mail","title":"Synthetic message %04d","text":"Review the draft before the next planning meeting and send the notes to the team.","unread":%t}`,
			sha256.Sum256(fmt.Appendf(nil, "%04d", i)), i, i%3 == 0)
	}
	fixture.WriteString(`]}`)
	plain := assistantwire.HTTPResponse{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: fixture.Bytes()}
	zipped := plain.WithBodyGzip(true)
	wireSize := func(res assistantwire.HTTPResponse) int {
		t.Helper()
		line, err := rpc.Marshal(struct {
			ID     string                     `json:"id"`
			Result assistantwire.HTTPResponse `json:"result"`
		}{"1", res})
		if err != nil {
			t.Fatal(err)
		}
		return len(line) + 1 // newline in the bus RPC line
	}
	before, after := wireSize(plain), wireSize(zipped)
	t.Logf("body %d B → gzip %d B; base64 %d B → %d B; bus RPC line %d B → %d B",
		fixture.Len(), len(zipped.Body), base64.StdEncoding.EncodedLen(fixture.Len()), base64.StdEncoding.EncodedLen(len(zipped.Body)), before, after)
	if after >= before {
		t.Fatalf("gzip should shrink the bus reply: %d -> %d bytes", before, after)
	}
}
