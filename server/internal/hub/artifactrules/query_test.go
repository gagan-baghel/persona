package artifactrules

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"
)

func TestParseStateList(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte("todos"))

	// Defaults.
	opts, ok := ParseStateList(url.Values{})
	if !ok || opts.Limit != ListDefault || opts.Prefix != "" || opts.IncludeValues {
		t.Fatalf("defaults = %+v ok=%v", opts, ok)
	}

	// include_values variants.
	for _, v := range []string{"", "0", "false"} {
		q := url.Values{}
		q.Set("include_values", v)
		if opts, ok := ParseStateList(q); !ok || opts.IncludeValues {
			t.Fatalf("include_values=%q -> %+v ok=%v", v, opts, ok)
		}
	}
	for _, v := range []string{"1", "true"} {
		q := url.Values{}
		q.Set("include_values", v)
		if opts, ok := ParseStateList(q); !ok || !opts.IncludeValues {
			t.Fatalf("include_values=%q -> %+v ok=%v", v, opts, ok)
		}
	}
	if _, ok := ParseStateList(url.Values{"include_values": []string{"yes"}}); ok {
		t.Fatal("bogus include_values must fail")
	}

	// Limit is parsed and capped at the normal maximum.
	q := url.Values{"limit": []string{"5"}}
	if opts, ok := ParseStateList(q); !ok || opts.Limit != 5 {
		t.Fatalf("limit=5 -> %+v", opts)
	}
	q = url.Values{"limit": []string{"9999"}}
	if opts, ok := ParseStateList(q); !ok || opts.Limit != ListMax {
		t.Fatalf("limit cap -> %+v", opts)
	}
	for _, bad := range []string{"0", "-1", "abc"} {
		if _, ok := ParseStateList(url.Values{"limit": []string{bad}}); ok {
			t.Fatalf("limit=%q must fail", bad)
		}
	}

	// include_values tightens the cap and sets the value byte budget.
	q = url.Values{"include_values": []string{"1"}, "limit": []string{"200"}}
	opts, ok = ParseStateList(q)
	if !ok || opts.Limit != ValuesMax || opts.MaxValueBytes != ValuesBytes {
		t.Fatalf("values opts = %+v ok=%v", opts, ok)
	}

	// A valid cursor decodes to the key.
	q = url.Values{"cursor": []string{cursor}}
	if opts, ok := ParseStateList(q); !ok || opts.Cursor != "todos" {
		t.Fatalf("cursor -> %+v ok=%v", opts, ok)
	}
	// A cursor that is not valid base64 or not a valid key fails.
	for _, bad := range []string{"not base64!!", base64.RawURLEncoding.EncodeToString([]byte("a..b"))} {
		if _, ok := ParseStateList(url.Values{"cursor": []string{bad}}); ok {
			t.Fatalf("cursor=%q must fail", bad)
		}
	}

	// Prefix validation.
	if _, ok := ParseStateList(url.Values{"prefix": []string{"bad key"}}); ok {
		t.Fatal("invalid prefix must fail")
	}
	if _, ok := ParseStateList(url.Values{"prefix": []string{"todo"}}); !ok {
		t.Fatal("valid prefix must pass")
	}
}

func TestParseIfMatch(t *testing.T) {
	newReq := func(header string) *http.Request {
		r := &http.Request{Header: http.Header{}}
		if header != "" {
			r.Header.Set("If-Match", header)
		}
		return r
	}
	if v, ok := ParseIfMatch(newReq("")); !ok || v != nil {
		t.Fatalf("empty If-Match = %v ok=%v", v, ok)
	}
	for _, h := range []string{`"42"`, `42`, `W/"42"`} {
		v, ok := ParseIfMatch(newReq(h))
		if !ok || v == nil || *v != 42 {
			t.Errorf("If-Match %q -> %v ok=%v", h, v, ok)
		}
	}
	if v, ok := ParseIfMatch(newReq(`"0"`)); !ok || v == nil || *v != 0 {
		t.Fatalf("zero If-Match = %v ok=%v", v, ok)
	}
	for _, bad := range []string{"abc", `"x"`, "-1", `" -1"`} {
		if _, ok := ParseIfMatch(newReq(bad)); ok {
			t.Errorf("If-Match %q must fail", bad)
		}
	}
}

func TestStateKeyParam(t *testing.T) {
	good := mustParseURL(t, "/s/tok/__state/mine/item?key=todos")
	r := &http.Request{URL: good}
	if key, ok := StateKeyParam(r); !ok || key != "todos" {
		t.Fatalf("key param = %q ok=%v", key, ok)
	}
	for _, raw := range []string{"/s/x/item", "/s/x/item?key=a..b", "/s/x/item?key=", "/s/x/item?key=a&key=b"} {
		u := mustParseURL(t, raw)
		if _, ok := StateKeyParam(&http.Request{URL: u}); ok {
			t.Errorf("StateKeyParam(%q) must fail", raw)
		}
	}
}
