package settings_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

type profileMarshaler func() ([]byte, error)

func (p profileMarshaler) MarshalJSON() ([]byte, error) { return p() }

func TestWriteProfile(t *testing.T) {
	const body = "{\"notes\":\"\\u003csample\\u003e\"}\n"
	sum := sha256.Sum256([]byte(body))
	tag := `W/"a1-` + hex.EncodeToString(sum[:16]) + `"`
	strong := strings.TrimPrefix(tag, "W/")
	for _, tc := range []struct {
		name   string
		values []string
		match  bool
	}{
		{name: "no validator"},
		{name: "mismatch", values: []string{`W/"old"`}},
		{name: "weak match", values: []string{tag}, match: true},
		{name: "strong match", values: []string{strong}, match: true},
		{name: "list", values: []string{`W/"old,opaque", ` + strong + `, "other"`}, match: true},
		{name: "multiple header lines", values: []string{`"old"`, tag}, match: true},
		{name: "wildcard", values: []string{"*"}, match: true},
		{name: "quoted wildcard", values: []string{`"old,*,opaque"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil)
			for _, value := range tc.values {
				r.Header.Add("If-None-Match", value)
			}
			w := httptest.NewRecorder()
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Add("Vary", "Origin")
			if tc.match {
				w.Header().Set("Content-Length", "1")
			}
			encodes := 0
			settings.WriteProfile(w, r, profileMarshaler(func() ([]byte, error) {
				encodes++
				return []byte(`{"notes":"<sample>"}`), nil
			}), false)
			if encodes != 1 {
				t.Fatalf("encoded %d times, want 1", encodes)
			}
			res := w.Result()
			defer res.Body.Close()
			if res.Header.Get("ETag") != tag || res.Header.Get("Cache-Control") != "no-store" ||
				!slices.Equal(res.Header.Values("Vary"), []string{"Origin", "Accept-Encoding"}) {
				t.Fatalf("headers = %v, want ETag %s and the cache headers", res.Header, tag)
			}
			if tc.match {
				if res.StatusCode != http.StatusNotModified || w.Body.Len() != 0 || res.Header.Get("Content-Length") != "" {
					t.Fatalf("matched: status %d, body %q, headers %v", res.StatusCode, w.Body, res.Header)
				}
				return
			}
			if res.StatusCode != http.StatusOK || w.Body.String() != body || res.Header.Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatalf("unmatched: status %d, body %q, headers %v", res.StatusCode, w.Body, res.Header)
			}
		})
	}
}
