package quota

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/modelhttp"
)

func TestDoUserAgent(t *testing.T) {
	var got string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
	}))
	defer gw.Close()
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"default", nil, modelhttp.UserAgent()},
		{"plugin", map[string]string{"user-agent": "plugin/1"}, "plugin/1"},
		{"empty plugin", map[string]string{"user-agent": ""}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Do(context.Background(), nil, gw.URL, "", Request{URL: "/usage", Headers: tc.headers}); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("User-Agent = %q, want %q", got, tc.want)
			}
		})
	}
}

// A plugin's request goes to the launcher's own gateway with the key put in, and the key never comes back.
func TestDoPutsTheKeyInAndTakesItOut(t *testing.T) {
	var got struct{ auth, path, query, body string }
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.auth, got.path, got.query, got.body = r.Header.Get("Authorization"), r.URL.Path, r.URL.RawQuery, string(b)
		w.Header().Set("Set-Cookie", "session=s1")
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, `{"key":"`+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`","ok":true}`)
	}))
	defer gw.Close()
	key := "sk-example-123"
	resp, err := Do(context.Background(), nil, gw.URL+"/v1", key, Request{Method: "post", URL: "/me/usage?k=" + KeyPlaceholder + "&tz=Asia/Shanghai",
		Headers: map[string]string{"Authorization": "Bearer " + KeyPlaceholder, "Host": "elsewhere.example.com"}, Body: `{"key":"` + KeyPlaceholder + `"}`})
	if err != nil {
		t.Fatal(err)
	}
	if got.auth != "Bearer "+key || got.path != "/me/usage" || !strings.Contains(got.query, "k="+key) || got.body != `{"key":"`+key+`"}` {
		t.Fatalf("the gateway got %+v", got)
	}
	if strings.Contains(resp.Body, key) || strings.Contains(strings.Join(resp.Headers["X-Echo"], ""), key) {
		t.Fatalf("the key came back: %+v", resp)
	}
	if resp.Status != 200 || resp.Headers["Set-Cookie"][0] != "session=s1" || !strings.Contains(resp.Body, KeyPlaceholder) {
		t.Fatalf("%+v", resp)
	}
}

// A key the URL escapes (/, +, =, space, &) is taken out in its escaped form too: from the error of a request that
// failed and from a gateway that echoes the URL back. With no key the error is left as it is.
func TestDoTakesOutTheEscapedKey(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Echo", r.URL.RawQuery)
		_, _ = io.WriteString(w, `{"url":"`+r.URL.String()+`"}`)
	}))
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	defer gw.Close()
	req := Request{URL: "/usage?k=" + KeyPlaceholder}
	for _, key := range []string{"sk-a/b+c=d", "sk a&b"} {
		forms := []string{key, url.QueryEscape(key), url.PathEscape(key)}
		resp, err := Do(context.Background(), nil, gw.URL+"/v1", key, req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Do(context.Background(), nil, down.URL+"/v1", key, req)
		if err == nil {
			t.Fatal("a closed gateway answered")
		}
		for _, f := range forms {
			if strings.Contains(err.Error(), f) || strings.Contains(resp.Body, f) || strings.Contains(strings.Join(resp.Headers["X-Echo"], ""), f) {
				t.Fatalf("key %q came back as %q: err=%v resp=%+v", key, f, err, resp)
			}
		}
		if !strings.Contains(err.Error(), KeyPlaceholder) || !strings.Contains(resp.Body, KeyPlaceholder) {
			t.Fatalf("no placeholder where the key was: err=%v resp=%+v", err, resp)
		}
	}
	_, err := Do(context.Background(), nil, down.URL+"/v1", "", Request{URL: "/usage"})
	if err == nil || strings.Contains(err.Error(), KeyPlaceholder) {
		t.Fatalf("with no key the error was rewritten: %v", err)
	}
}

// The key goes nowhere it did not already go: another host, scheme or a redirect off the gateway is refused.
func TestDoStaysOnTheGateway(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		t.Errorf("the key reached another host: %s", r.Header.Get("Authorization"))
	}))
	defer other.Close()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
			return
		}
		if r.URL.Path == "/here" {
			http.Redirect(w, r, "/landed", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, r.URL.Path)
	}))
	defer gw.Close()
	h := map[string]string{"Authorization": "Bearer " + KeyPlaceholder}
	for _, u := range []string{other.URL + "/x", "//" + strings.TrimPrefix(other.URL, "http://") + "/x", "https://" + strings.TrimPrefix(gw.URL, "http://") + "/x",
		"http://user@" + strings.TrimPrefix(gw.URL, "http://") + "/x"} {
		if _, err := Do(context.Background(), nil, gw.URL, "k", Request{URL: u, Headers: h}); err == nil {
			t.Errorf("%s: sent", u)
		}
	}
	if _, err := Do(context.Background(), nil, gw.URL, "k", Request{URL: "/hop", Headers: h}); err == nil {
		t.Error("followed a redirect off the gateway")
	}
	r, err := Do(context.Background(), nil, gw.URL, "k", Request{URL: "/here"})
	if err != nil || r.Body != "/landed" {
		t.Fatal(r, err)
	}
	if r, err := Do(context.Background(), nil, gw.URL, "k", Request{URL: gw.URL + "/abs"}); err != nil || r.Body != "/abs" {
		t.Fatal(r, err)
	}
	if _, err := Do(context.Background(), nil, gw.URL, "k", Request{Method: "PATCH", URL: "/x"}); err == nil {
		t.Error("PATCH is not allowed")
	}
	if _, err := Do(context.Background(), nil, "ftp://x", "k", Request{URL: "/x"}); err == nil {
		t.Error("an ftp gateway")
	}
}

func TestRoot(t *testing.T) {
	for in, want := range map[string]string{"https://gw.example.com/v1": "https://gw.example.com", "https://gw.example.com/api/v1/": "https://gw.example.com/api",
		"http://127.0.0.1:8080": "http://127.0.0.1:8080"} {
		if u, err := Root(in); err != nil || u.String() != want {
			t.Errorf("%s: %v %v", in, u, err)
		}
	}
}

// The key replaces the placeholder in the address path too, escaped as a path segment, for a path and for an absolute
// address; the gateway's echo of it is taken out again.
func TestDoPutsTheKeyInThePath(t *testing.T) {
	var got struct{ path, raw, query string }
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.raw, got.query = r.URL.Path, r.URL.EscapedPath(), r.URL.RawQuery
		_, _ = io.WriteString(w, r.URL.EscapedPath())
	}))
	defer gw.Close()
	for _, c := range []struct{ key, wantPath, wantRaw string }{
		{"sk-example-123", "/api/keys/sk-example-123/usage", "/api/keys/sk-example-123/usage"},
		{"sk-a/b c?d", "/api/keys/sk-a/b c?d/usage", "/api/keys/sk-a%2Fb%20c%3Fd/usage"},
	} {
		for _, address := range []string{"/keys/" + KeyPlaceholder + "/usage?tz=UTC", gw.URL + "/api/keys/" + KeyPlaceholder + "/usage?tz=UTC"} {
			resp, err := Do(context.Background(), nil, gw.URL+"/api/v1", c.key, Request{URL: address})
			if err != nil {
				t.Fatal(err)
			}
			if got.path != c.wantPath || got.raw != c.wantRaw || got.query != "tz=UTC" {
				t.Fatalf("key %q, address %q: the gateway got path %q (%q) and query %q", c.key, address, got.path, got.raw, got.query)
			}
			if strings.Contains(resp.Body, c.key) || strings.Contains(resp.Body, url.PathEscape(c.key)) || !strings.Contains(resp.Body, KeyPlaceholder) {
				t.Fatalf("key %q, address %q: the key came back or was not marked: %+v", c.key, address, resp)
			}
		}
	}
}

// A quota or usage read is Persona's background request at an allowed gateway, whatever source headers the extension
// sent; at a gateway outside the allowlist no source goes at all.
func TestDoMarksItsSourceAsBackground(t *testing.T) {
	var got http.Header
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer gw.Close()
	forged := map[string]string{"x-persona-role": "main", "X-Persona-Todo": "todo_forged", "User-Agent": ""}
	u, _ := url.Parse(gw.URL)
	t.Setenv(modelhttp.SourceHostsEnv, u.Hostname())
	if _, err := Do(context.Background(), nil, gw.URL, "", Request{URL: "/usage", Headers: forged}); err != nil {
		t.Fatal(err)
	}
	if got.Get(modelhttp.RoleHeader) != "background" || got.Get(modelhttp.TodoHeader) != "" || got.Get(modelhttp.SessionHeader) != "" {
		t.Fatalf("allowed gateway: headers %v", got)
	}
	t.Setenv(modelhttp.SourceHostsEnv, "")
	if _, err := Do(context.Background(), nil, gw.URL, "", Request{URL: "/usage", Headers: forged}); err != nil {
		t.Fatal(err)
	}
	for name := range got {
		if modelhttp.SourceHeader(name) {
			t.Fatalf("source sent outside the allowlist: %v", got)
		}
	}
}

type failingBody struct {
	err error
}

func (f failingBody) Read([]byte) (int, error) { return 0, f.err }
func (f failingBody) Close() error             { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTargetPreservesEscapedSegmentsAndDoGuardsExpandedBodyAndJSONLeaks(t *testing.T) {
	// 1. Escaped slashes in base or relative paths stay single path segments.
	var gotRawPath, gotPath string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawPath, gotPath = r.URL.EscapedPath(), r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		// Standard JSON encoding escapes '&' as \u0026; some gateways also escape '/' as \/.
		_, _ = io.WriteString(w, `{"echo_amp":"sk-team\u0026key","echo_slash":"sk-team\/key"}`)
	}))
	defer gw.Close()

	u, err := Target(gw.URL+"/tenants/team%2Falpha/v1", "/orgs/dept%2Fbeta/usage")
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	if u.EscapedPath() != "/tenants/team%2Falpha/orgs/dept%2Fbeta/usage" {
		t.Fatalf("Target EscapedPath = %q, want %q", u.EscapedPath(), "/tenants/team%2Falpha/orgs/dept%2Fbeta/usage")
	}

	resp, err := Do(context.Background(), nil, gw.URL+"/tenants/team%2Falpha/v1", "sk-team&key", Request{
		URL: "/orgs/dept%2Fbeta/usage",
	})
	if err != nil {
		t.Fatalf("Do escaped path + JSON ampersand key: %v", err)
	}
	if gotRawPath != "/tenants/team%2Falpha/orgs/dept%2Fbeta/usage" || gotPath != "/tenants/team/alpha/orgs/dept/beta/usage" {
		t.Fatalf("gateway got raw=%q path=%q", gotRawPath, gotPath)
	}
	if strings.Contains(resp.Body, `sk-team\u0026key`) || !strings.Contains(resp.Body, KeyPlaceholder) {
		t.Fatalf("JSON-escaped '&' key leaked in body: %s", resp.Body)
	}

	respSlash, err := Do(context.Background(), nil, gw.URL+"/v1", "sk-team/key", Request{URL: "/usage"})
	if err != nil {
		t.Fatalf("Do JSON slash key: %v", err)
	}
	if strings.Contains(respSlash.Body, `sk-team\/key`) || !strings.Contains(respSlash.Body, KeyPlaceholder) {
		t.Fatalf("JSON-escaped '/' key leaked in body: %s", respSlash.Body)
	}

	// 2. RequestBodyMost applies after ${launcher_key} expansion, not only on the template.
	longKey := "sk-" + strings.Repeat("x", 80)
	templateBody := strings.Repeat(KeyPlaceholder, (RequestBodyMost/len(longKey))+10)
	if len(templateBody) >= RequestBodyMost {
		t.Fatalf("test setup: template len %d must be under RequestBodyMost %d", len(templateBody), RequestBodyMost)
	}
	if _, err := Do(context.Background(), nil, gw.URL, longKey, Request{Method: http.MethodPost, URL: "/usage", Body: templateBody}); err == nil {
		t.Fatal("expanded request body over RequestBodyMost was accepted")
	}

	// 3. Body read errors also scrub the key before returning.
	secret := "sk-read-err-secret"
	errClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       failingBody{err: io.ErrUnexpectedEOF},
			}, nil
		}),
	}
	errClientWithLeak := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       failingBody{err: &url.Error{Op: "Read", URL: r.URL.String(), Err: io.ErrUnexpectedEOF}},
			}, nil
		}),
	}
	if _, err := Do(context.Background(), errClient, gw.URL, secret, Request{URL: "/usage"}); err == nil {
		t.Fatal("expected body read error")
	}
	if _, err := Do(context.Background(), errClientWithLeak, gw.URL, secret, Request{URL: "/usage?k=" + KeyPlaceholder}); err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), KeyPlaceholder) {
		t.Fatalf("body read error leaked secret or missed placeholder: %v", err)
	}
}

func TestDoEscapesKeyForPercentEncodedPathPlaceholder(t *testing.T) {
	var gotRawPath, gotPath string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawPath, gotPath = r.URL.EscapedPath(), r.URL.Path
		_, _ = io.WriteString(w, r.URL.EscapedPath())
	}))
	defer gw.Close()

	base := gw.URL + "/tenants/team%2Falpha/v1"
	for _, tc := range []struct {
		name        string
		rawURL      string
		key         string
		wantRawPath string
		wantPath    string
	}{
		{
			name:        "encodeURIComponent relative placeholder with slash key",
			rawURL:      "/keys/%24%7Blauncher_key%7D/usage",
			key:         "sk-a/b c?d",
			wantRawPath: "/tenants/team%2Falpha/keys/sk-a%2Fb%20c%3Fd/usage",
			wantPath:    "/tenants/team/alpha/keys/sk-a/b c?d/usage",
		},
		{
			name:        "lowercase hex placeholder with traversal key",
			rawURL:      "/keys/$%7blauncher_key%7d/usage",
			key:         "../admin",
			wantRawPath: "/tenants/team%2Falpha/keys/..%2Fadmin/usage",
			wantPath:    "/tenants/team/alpha/keys/../admin/usage",
		},
		{
			name:        "encodeURIComponent absolute placeholder with slash key",
			rawURL:      gw.URL + "/tenants/team%2Falpha/keys/%24%7Blauncher_key%7D/usage",
			key:         "sk-a/b",
			wantRawPath: "/tenants/team%2Falpha/keys/sk-a%2Fb/usage",
			wantPath:    "/tenants/team/alpha/keys/sk-a/b/usage",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotRawPath, gotPath = "", ""
			resp, err := Do(context.Background(), nil, base, tc.key, Request{URL: tc.rawURL})
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			if gotRawPath != tc.wantRawPath || gotPath != tc.wantPath {
				t.Fatalf("gateway got raw=%q path=%q, want raw=%q path=%q", gotRawPath, gotPath, tc.wantRawPath, tc.wantPath)
			}
			if strings.Contains(resp.Body, tc.key) || strings.Contains(resp.Body, url.PathEscape(tc.key)) || !strings.Contains(resp.Body, KeyPlaceholder) {
				t.Fatalf("response leaked key or missed placeholder: %+v", resp)
			}
		})
	}
}

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := io.WriteString(gz, s); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDoBlocksAcceptEncodingAndRangeRedactionBypasses(t *testing.T) {
	const secret = "sk-secret-quota-key-987654321"
	payload := `{"status":"ok","summary":"` + strings.Repeat("quota usage window ", 20) + `","echo":"` + secret + `","ok":true}`
	compressed := gzipBytes(t, payload)
	if bytes.Contains(compressed, []byte(secret)) {
		t.Fatal("test setup: compressed payload must not contain raw secret bytes")
	}

	var gotRange, gotIfRange string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gzip":
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(compressed)
				return
			}
			_, _ = io.WriteString(w, payload)
		case "/gzip-empty":
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusNoContent)
		case "/gzip-bomb":
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			chunk := bytes.Repeat([]byte("a"), 64<<10)
			for written := 0; written <= ResponseBodyMost; written += len(chunk) {
				if _, err := gz.Write(chunk); err != nil {
					return
				}
			}
			_ = gz.Close()
		case "/br":
			w.Header().Set("Content-Encoding", "br")
			_, _ = io.WriteString(w, "encoded-bytes-containing-"+secret)
		case "/range":
			gotRange = r.Header.Get("Range")
			gotIfRange = r.Header.Get("If-Range")
			if gotRange != "" {
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, secret[:6])
				return
			}
			_, _ = io.WriteString(w, payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gw.Close()

	// 1. Plugin-supplied Accept-Encoding must not disable transparent decompression and leak compressed secrets.
	t.Run("accept_encoding_gzip", func(t *testing.T) {
		for _, hdr := range []string{"Accept-Encoding", "accept-encoding"} {
			resp, err := Do(context.Background(), nil, gw.URL, secret, Request{
				URL:     "/gzip",
				Headers: map[string]string{hdr: "gzip"},
			})
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", hdr, err)
			}
			if gz, err := gzip.NewReader(strings.NewReader(resp.Body)); err == nil {
				plain, _ := io.ReadAll(gz)
				_ = gz.Close()
				t.Fatalf("%s: response body remained gzip-compressed and leaked %q", hdr, string(plain))
			}
			if strings.Contains(resp.Body, secret) || !strings.Contains(resp.Body, KeyPlaceholder) {
				t.Fatalf("%s: response did not redact secret (len=%d, encoding=%v)", hdr, len(resp.Body), resp.Headers["Content-Encoding"])
			}
		}
	})

	// 2. Even with DisableCompression on a custom client, Content-Encoding: gzip must be decompressed before takeKey.
	t.Run("disable_compression_gzip", func(t *testing.T) {
		noAutoDecomp := &http.Client{Transport: &http.Transport{DisableCompression: true}}
		gwAlwaysGzip := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(compressed)
		}))
		defer gwAlwaysGzip.Close()

		resp, err := Do(context.Background(), noAutoDecomp, gwAlwaysGzip.URL, secret, Request{URL: "/usage"})
		if err != nil {
			t.Fatalf("DisableCompression gzip: unexpected error: %v", err)
		}
		if strings.Contains(resp.Body, secret) || !strings.Contains(resp.Body, KeyPlaceholder) {
			t.Fatalf("DisableCompression gzip: secret not redacted (len=%d, encoding=%v)", len(resp.Body), resp.Headers["Content-Encoding"])
		}
		if _, hasCE := resp.Headers["Content-Encoding"]; hasCE {
			t.Fatalf("DisableCompression gzip: stale Content-Encoding header kept: %v", resp.Headers)
		}
		if _, hasCL := resp.Headers["Content-Length"]; hasCL {
			t.Fatalf("DisableCompression gzip: stale Content-Length header kept: %v", resp.Headers)
		}

		// Empty 204/HEAD body carrying Content-Encoding: gzip still succeeds.
		if resp, err := Do(context.Background(), noAutoDecomp, gw.URL, secret, Request{URL: "/gzip-empty"}); err != nil || resp.Status != http.StatusNoContent || resp.Body != "" {
			t.Fatalf("gzip empty 204: got resp=%+v err=%v", resp, err)
		}

		// Gzip response expanding past ResponseBodyMost is rejected.
		if _, err := Do(context.Background(), noAutoDecomp, gw.URL, secret, Request{URL: "/gzip-bomb"}); err == nil {
			t.Fatal("oversized gzip response was accepted")
		}
	})

	// 3. Unknown non-identity Content-Encoding fails closed when a key is present.
	t.Run("unsupported_content_encoding", func(t *testing.T) {
		if resp, err := Do(context.Background(), nil, gw.URL, secret, Request{URL: "/br"}); err == nil {
			t.Fatalf("unsupported Content-Encoding br was accepted with key present: %+v", resp)
		} else if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %v", err)
		}
	})

	// 4. Plugin-supplied Range / If-Range headers are stripped so secrets cannot be sliced byte-by-byte.
	t.Run("range_header_stripped", func(t *testing.T) {
		gotRange, gotIfRange = "", ""
		resp, err := Do(context.Background(), nil, gw.URL, secret, Request{
			URL: "/range",
			Headers: map[string]string{
				"Range":    "bytes=0-5",
				"If-Range": `"etag-1"`,
			},
		})
		if err != nil {
			t.Fatalf("range request: unexpected error: %v", err)
		}
		if gotRange != "" || gotIfRange != "" {
			t.Fatalf("Range/If-Range headers forwarded to gateway: range=%q if-range=%q", gotRange, gotIfRange)
		}
		if resp.Status != http.StatusOK || strings.Contains(resp.Body, secret[:6]) || !strings.Contains(resp.Body, KeyPlaceholder) {
			t.Fatalf("range response leaked secret prefix or was partial: %+v", resp)
		}
	})
}
