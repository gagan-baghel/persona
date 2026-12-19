package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
)

func getRaw(t *testing.T, h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "127.0.0.1:43210"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decodeJSONObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode JSON %q: %v", string(body), err)
	}
	return out
}

func mapKeysSorted(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// signInTestStore provides settings + bus/manager identities in memory for sign-in identity tests.
type signInTestStore struct {
	*settingsStore
	idents map[string]db.BusIdentity
}

func newSignInTestStore() *signInTestStore {
	return &signInTestStore{
		settingsStore: &settingsStore{vals: map[string][]byte{}},
		idents:        map[string]db.BusIdentity{},
	}
}

func (s *signInTestStore) SaveBusIdentity(_ context.Context, b db.BusIdentity, _ string) error {
	s.idents[b.ID] = b
	return nil
}

func (s *signInTestStore) BusIdentityByHash(context.Context, string) (*db.BusIdentity, error) {
	return nil, nil
}

func (s *signInTestStore) BusIdentities(context.Context) ([]db.BusIdentity, error) {
	out := make([]db.BusIdentity, 0, len(s.idents))
	for _, b := range s.idents {
		out = append(out, b)
	}
	return out, nil
}

func (s *signInTestStore) DeleteBusIdentity(_ context.Context, id string) (bool, error) {
	_, ok := s.idents[id]
	delete(s.idents, id)
	return ok, nil
}

func (s *signInTestStore) BusIdentityByID(_ context.Context, id string) (*db.BusIdentity, error) {
	b, ok := s.idents[id]
	if !ok {
		return nil, nil
	}
	return &b, nil
}

func (s *signInTestStore) SeeBusIdentity(context.Context, string, *db.BusIdentity) error {
	return nil
}

func (s *signInTestStore) RenameBusIdentity(_ context.Context, id, name string) (bool, error) {
	b, ok := s.idents[id]
	if !ok {
		return false, nil
	}
	b.Name = name
	s.idents[id] = b
	return true, nil
}

func (s *signInTestStore) AddManagerInstallCode(context.Context, string, db.ManagerInstallCode) error {
	return nil
}

func (s *signInTestStore) RedeemManagerInstallCode(context.Context, string, string) (*db.ManagerInstallCode, string, error) {
	return nil, "", nil
}

func (s *signInTestStore) ExpireManagerInstallCode(context.Context, string) (bool, error) {
	return false, nil
}

func (s *signInTestStore) ManagerInstallCodeByHash(context.Context, string) (*db.ManagerInstallCode, error) {
	return nil, nil
}

func (s *signInTestStore) PendingManagerInstalls(context.Context) ([]db.ManagerInstallCode, error) {
	return nil, nil
}

func TestSignInIdentityMinimalFieldsAndProtectedFiles(t *testing.T) {
	h := newTestHub(t)
	h.cfg.Name = "Private Home Hub"
	st := newSignInTestStore()
	h.store = st
	h.bus.idents = st
	mux := h.routes()
	master := h.cfg.Token

	// 1. Default built-in look with no custom name (and even with the unrenamed "助手" seed):
	// exposes ONLY assistant_name and look_id, with Persona defaults; avatar endpoint returns 404.
	if err := st.SaveBusIdentity(t.Context(), db.BusIdentity{ID: assistantwire.AssistantID, Role: bus.RoleManager, Name: defaultBuiltinMgrName}, "hash"); err != nil {
		t.Fatal(err)
	}
	w := getRaw(t, mux, http.MethodGet, signInIdentityPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("default identity: status %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	obj := decodeJSONObject(t, w.Body.Bytes())
	if wantKeys := []string{"assistant_name", "look_id"}; !reflect.DeepEqual(mapKeysSorted(obj), wantKeys) {
		t.Fatalf("default identity keys = %v, want exactly %v (body=%s)", mapKeysSorted(obj), wantKeys, w.Body.String())
	}
	if obj["assistant_name"] != "Persona" || obj["look_id"] != "persona" {
		t.Fatalf("unexpected default identity: %+v", obj)
	}
	if w := getRaw(t, mux, http.MethodGet, signInAvatarPathPrefix+"light", nil); w.Code != http.StatusNotFound {
		t.Fatalf("default look light avatar should be 404, got %d", w.Code)
	}
	if w := getRaw(t, mux, http.MethodGet, signInAvatarPathPrefix+"dark", nil); w.Code != http.StatusNotFound {
		t.Fatalf("default look dark avatar should be 404, got %d", w.Code)
	}

	// 2. Choose an extension look (aurora: has light/dark SVGs, accent colors, localized names, and dot files;
	// pebble is also present as an unchosen look).
	dir := exampleLooksDir(t)
	reportLooks(h, lookReport(t, dir))
	if code, out := call(t, mux, http.MethodPut, "/api/v1/looks/current", master, `{"id":"aurora"}`); code != http.StatusOK {
		t.Fatalf("choose aurora: %d %+v", code, out)
	}

	// Localized fallback when assistant has not been renamed ("助手" seed still present):
	for _, tc := range []struct {
		lang string
		want string
	}{
		{"en-US,en;q=0.9", "Aurora"},
		{"ja-JP,ja;q=0.9", "オーロラ"},
		{"zh-CN,zh;q=0.9", "极光"},
	} {
		w := getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"Accept-Language": tc.lang})
		if w.Code != http.StatusOK {
			t.Fatalf("identity (%s): %d %s", tc.lang, w.Code, w.Body.String())
		}
		got := decodeJSONObject(t, w.Body.Bytes())
		wantKeys := []string{"accent", "assistant_name", "avatar_dark", "avatar_light", "look_id", "look_rev"}
		if !reflect.DeepEqual(mapKeysSorted(got), wantKeys) {
			t.Fatalf("custom identity keys = %v, want exactly %v (body=%s)", mapKeysSorted(got), wantKeys, w.Body.String())
		}
		if got["assistant_name"] != tc.want {
			t.Fatalf("Accept-Language %s: assistant_name = %v, want %q", tc.lang, got["assistant_name"], tc.want)
		}
		if got["look_id"] != "aurora" || got["look_rev"] == "" {
			t.Fatalf("unexpected look id/rev: %+v", got)
		}
		accent, ok := got["accent"].(map[string]any)
		if !ok || !reflect.DeepEqual(mapKeysSorted(accent), []string{"dark", "light"}) {
			t.Fatalf("unexpected accent shape: %+v", got["accent"])
		}
		if accent["light"] != "#3f4fe0" || accent["dark"] != "#8c98ff" {
			t.Fatalf("unexpected accent colors: %+v", accent)
		}
	}

	// Verify exact light and dark avatar files are served without auth, with proper MIME/CSP/cache headers.
	w = getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"Accept-Language": "en"})
	custom := decodeJSONObject(t, w.Body.Bytes())
	lightURL := custom["avatar_light"].(string)
	darkURL := custom["avatar_dark"].(string)
	rev := custom["look_rev"].(string)
	if lightURL != signInAvatarPathPrefix+"light?rev="+rev || darkURL != signInAvatarPathPrefix+"dark?rev="+rev {
		t.Fatalf("unexpected avatar URLs: light=%q dark=%q rev=%q", lightURL, darkURL, rev)
	}

	lightResp := getRaw(t, mux, http.MethodGet, lightURL, nil)
	darkResp := getRaw(t, mux, http.MethodGet, darkURL, nil)
	if lightResp.Code != http.StatusOK || darkResp.Code != http.StatusOK {
		t.Fatalf("avatar status: light=%d dark=%d", lightResp.Code, darkResp.Code)
	}
	if lightResp.Header().Get("Content-Type") != "image/svg+xml" || darkResp.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("avatar content types: light=%q dark=%q", lightResp.Header().Get("Content-Type"), darkResp.Header().Get("Content-Type"))
	}
	if !strings.Contains(lightResp.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("SVG avatar missing sandbox CSP: %q", lightResp.Header().Get("Content-Security-Policy"))
	}
	if !strings.Contains(lightResp.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("rev-matched avatar missing immutable Cache-Control: %q", lightResp.Header().Get("Cache-Control"))
	}
	if bytes.Equal(lightResp.Body.Bytes(), darkResp.Body.Bytes()) {
		t.Fatal("aurora light and dark avatars must serve distinct light/dark files")
	}
	// Mismatched or missing rev must not be cached immutably.
	staleResp := getRaw(t, mux, http.MethodGet, signInAvatarPathPrefix+"light?rev=stale", nil)
	if staleResp.Code != http.StatusOK || staleResp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("stale rev avatar: status=%d cache=%q", staleResp.Code, staleResp.Header().Get("Cache-Control"))
	}

	// 3. All other look files and APIs MUST stay protected without auth!
	for _, protected := range []string{
		"/api/v1/looks",
		"/api/v1/personas",
		"/api/v1/personas/aurora/looks/aurora/avatar.svg",
		"/api/v1/personas/aurora/looks/aurora/idle.png",
		"/api/v1/personas/aurora/persona.json",
		"/api/v1/personas/pebble/looks/pebble/avatar.svg",
	} {
		resp := getRaw(t, mux, http.MethodGet, protected, nil)
		if resp.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s: status %d, want 401", protected, resp.Code)
		}
	}
	for _, badAvatar := range []string{
		signInAvatarPathPrefix + "idle",
		signInAvatarPathPrefix + "persona.json",
		signInAvatarPathPrefix + "light/extra",
		signInAvatarPathPrefix + "%2e%2e/pebble",
		signInAvatarPathPrefix,
	} {
		resp := getRaw(t, mux, http.MethodGet, badAvatar, nil)
		if resp.Code != http.StatusNotFound {
			t.Errorf("invalid avatar variant %s: status %d, want 404", badAvatar, resp.Code)
		}
	}
	// A dot-dot path cleaned by ServeMux redirects outside the avatar prefix and is then refused by auth (401).
	dotDot := getRaw(t, mux, http.MethodGet, signInAvatarPathPrefix+"../pebble", nil)
	if dotDot.Code != http.StatusTemporaryRedirect {
		t.Errorf("dot-dot avatar path: status %d, want 307", dotDot.Code)
	} else if loc := dotDot.Header().Get("Location"); loc != "" {
		if follow := getRaw(t, mux, http.MethodGet, loc, nil); follow.Code != http.StatusUnauthorized {
			t.Errorf("dot-dot redirect target %s: status %d, want 401", loc, follow.Code)
		}
	}
	// Non-GET/HEAD methods are rejected cleanly.
	if w := getRaw(t, mux, http.MethodPost, signInIdentityPath, nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST %s: status %d, want 405", signInIdentityPath, w.Code)
	}
	if w := getRaw(t, mux, http.MethodPost, signInAvatarPathPrefix+"light", nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST avatar: status %d, want 405", w.Code)
	}
	// Public plaintext traffic is still refused by the transport gate.
	pubReq := httptest.NewRequest(http.MethodGet, signInIdentityPath, nil)
	pubReq.RemoteAddr = "198.51.100.20:43210"
	pubW := httptest.NewRecorder()
	mux.ServeHTTP(pubW, pubReq)
	if pubW.Code != http.StatusForbidden {
		t.Errorf("public plaintext %s: status %d, want 403", signInIdentityPath, pubW.Code)
	}

	// Look without a dark variant (pebble): /avatar/dark falls back to the light still image.
	if code, out := call(t, mux, http.MethodPut, "/api/v1/looks/current", master, `{"id":"pebble"}`); code != http.StatusOK {
		t.Fatalf("choose pebble: %d %+v", code, out)
	}
	wPeb := getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"Accept-Language": "en"})
	peb := decodeJSONObject(t, wPeb.Body.Bytes())
	if wantKeys := []string{"assistant_name", "avatar_dark", "avatar_light", "look_id", "look_rev"}; !reflect.DeepEqual(mapKeysSorted(peb), wantKeys) {
		t.Fatalf("pebble (no colors) keys = %v, want %v", mapKeysSorted(peb), wantKeys)
	}
	pebLight := getRaw(t, mux, http.MethodGet, peb["avatar_light"].(string), nil)
	pebDark := getRaw(t, mux, http.MethodGet, peb["avatar_dark"].(string), nil)
	if pebLight.Code != http.StatusOK || pebDark.Code != http.StatusOK || !bytes.Equal(pebLight.Body.Bytes(), pebDark.Body.Bytes()) {
		t.Fatalf("pebble dark fallback mismatch: light=(%d,%dB) dark=(%d,%dB)", pebLight.Code, pebLight.Body.Len(), pebDark.Code, pebDark.Body.Len())
	}
	// Switch back to aurora for the rename & prefix assertions below.
	if code, out := call(t, mux, http.MethodPut, "/api/v1/looks/current", master, `{"id":"aurora"}`); code != http.StatusOK {
		t.Fatalf("re-choose aurora: %d %+v", code, out)
	}

	// 4. Renaming the default manager overrides the look's localized name across all languages.
	if code, out := call(t, mux, http.MethodPatch, "/api/v1/managers/"+assistantwire.AssistantID, master, `{"name":"Nova"}`); code != http.StatusOK {
		t.Fatalf("rename default manager: %d %+v", code, out)
	}
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		w := getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"Accept-Language": lang})
		got := decodeJSONObject(t, w.Body.Bytes())
		if got["assistant_name"] != "Nova" {
			t.Fatalf("renamed assistant (%s): got %v, want Nova", lang, got["assistant_name"])
		}
	}

	// 5. Switching the default manager follows the new default manager's name.
	if err := st.SaveBusIdentity(t.Context(), db.BusIdentity{ID: "m-work01", Role: bus.RoleManager, Name: "Studio"}, "hash-2"); err != nil {
		t.Fatal(err)
	}
	h.ownersChanged()
	if code, out := call(t, mux, http.MethodPatch, "/api/v1/managers/m-work01", master, `{"default":true}`); code != http.StatusOK {
		t.Fatalf("switch default manager: %d %+v", code, out)
	}
	wDef := getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"Accept-Language": "en"})
	if got := decodeJSONObject(t, wDef.Body.Bytes()); got["assistant_name"] != "Studio" {
		t.Fatalf("switched default manager: got %v, want Studio", got["assistant_name"])
	}

	// 6. Reverse-proxy sub-path (X-Forwarded-Prefix) is preserved in avatar URLs.
	w = getRaw(t, mux, http.MethodGet, signInIdentityPath, map[string]string{"X-Forwarded-Prefix": "/persona"})
	prefixed := decodeJSONObject(t, w.Body.Bytes())
	if prefixed["avatar_light"] != "/persona"+signInAvatarPathPrefix+"light?rev="+rev {
		t.Fatalf("prefixed avatar_light = %v", prefixed["avatar_light"])
	}
}

func TestSignInIndexHTMLInjectionAndCaching(t *testing.T) {
	h := newTestHub(t)
	st := newSignInTestStore()
	h.store = st
	h.bus.idents = st
	webDir := filepath.Join(h.cfg.dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const sampleIndex = `<!doctype html><html><head><base href="/" /><link rel="icon" href="app-icon-64.png" type="image/png" media="(prefers-color-scheme: light)" /><link rel="icon" href="app-icon-dark-64.png" type="image/png" media="(prefers-color-scheme: dark)" /><link rel="manifest" href="manifest.webmanifest" /><meta name="apple-mobile-web-app-title" content="Persona" /><title>Persona</title></head><body><div id="root"></div></body></html>`
	const sampleManifest = `{"name":"Persona","short_name":"Persona"}`
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte(sampleIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "manifest.webmanifest"), []byte(sampleManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := h.routes()
	master := h.cfg.Token

	// Default look + no custom name: title, apple-mobile-web-app-title, favicons, and manifest stay untouched.
	wDefault := getRaw(t, mux, http.MethodGet, "/", nil)
	if wDefault.Code != http.StatusOK {
		t.Fatalf("GET /: %d", wDefault.Code)
	}
	bodyDefault := wDefault.Body.String()
	if !strings.Contains(bodyDefault, `<title>Persona</title>`) ||
		!strings.Contains(bodyDefault, `href="app-icon-64.png"`) ||
		!strings.Contains(bodyDefault, `href="app-icon-dark-64.png"`) ||
		!strings.Contains(bodyDefault, `<meta name="apple-mobile-web-app-title" content="Persona" />`) ||
		!strings.Contains(bodyDefault, `<script id="persona-signin-identity" type="application/json">{"assistant_name":"Persona","look_id":"persona"}</script>`) {
		t.Fatalf("unexpected default index.html: %s", bodyDefault)
	}
	etagDefault := wDefault.Header().Get("ETag")
	if etagDefault == "" {
		t.Fatal("missing ETag on served index.html")
	}
	// Conditional request with matching ETag returns 304.
	w304 := getRaw(t, mux, http.MethodGet, "/", map[string]string{"If-None-Match": etagDefault})
	if w304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET / with matching ETag: got %d, want 304", w304.Code)
	}

	// Switch to custom look (aurora) and rename assistant to a name with HTML metacharacters.
	dir := exampleLooksDir(t)
	reportLooks(h, lookReport(t, dir))
	if code, out := call(t, mux, http.MethodPut, "/api/v1/looks/current", master, `{"id":"aurora"}`); code != http.StatusOK {
		t.Fatalf("choose aurora: %d %+v", code, out)
	}
	if err := st.SaveBusIdentity(t.Context(), db.BusIdentity{ID: assistantwire.AssistantID, Role: bus.RoleManager, Name: `Mochi & </script><Friends>`}, "hash"); err != nil {
		t.Fatal(err)
	}
	h.managersChanged()

	// Previous ETag must no longer match -> 200 OK with injected title, favicons, and escaped JSON bootstrap.
	wCustom := getRaw(t, mux, http.MethodGet, "/", map[string]string{"If-None-Match": etagDefault})
	if wCustom.Code != http.StatusOK {
		t.Fatalf("GET / after look+name change with old ETag: got %d, want 200", wCustom.Code)
	}
	bodyCustom := wCustom.Body.String()
	if !strings.Contains(bodyCustom, `<title>Mochi &amp; &lt;/script&gt;&lt;Friends&gt;</title>`) {
		t.Fatalf("title not injected/escaped: %s", bodyCustom)
	}
	if !strings.Contains(bodyCustom, `<meta name="apple-mobile-web-app-title" content="Mochi &amp; &lt;/script&gt;&lt;Friends&gt;" />`) {
		t.Fatalf("apple-mobile-web-app-title not injected/escaped: %s", bodyCustom)
	}
	if strings.Count(bodyCustom, "</script>") != 1 || !strings.Contains(bodyCustom, `\u003c/script\u003e`) {
		t.Fatalf("script tag breakout not escaped in JSON bootstrap: %s", bodyCustom)
	}
	if !strings.Contains(bodyCustom, `href="api/v1/auth/identity/avatar/light?rev=`) ||
		!strings.Contains(bodyCustom, `href="api/v1/auth/identity/avatar/dark?rev=`) ||
		!strings.Contains(bodyCustom, `data-file="app-icon-64.png"`) ||
		!strings.Contains(bodyCustom, `type="image/svg+xml"`) {
		t.Fatalf("custom favicons not injected: %s", bodyCustom)
	}
	if strings.Contains(bodyCustom, "</script><") && !strings.Contains(bodyCustom, "</script></head>") {
		t.Fatalf("unexpected script tag injection: %s", bodyCustom)
	}
	// Manifest remains untouched.
	wMan := getRaw(t, mux, http.MethodGet, "/manifest.webmanifest", nil)
	if wMan.Code != http.StatusOK || wMan.Body.String() != sampleManifest {
		t.Fatalf("manifest changed: %d %s", wMan.Code, wMan.Body.String())
	}
}

func TestMeshMemberMatchesCenterSignInIdentity(t *testing.T) {
	center := startTestHub(t, hubA, "Primary Hub", nil, nil)
	member := startTestHub(t, hubB, "Entry Hub", nil, nil)

	// Give center and member distinct stores for bus identities AND distinct local looks so we prove
	// the member always reflects the center hub, never its own local look or local assistant name.
	centerIdents := newSignInTestStore()
	memberIdents := newSignInTestStore()
	center.h.bus.idents = centerIdents
	member.h.bus.idents = memberIdents
	if err := centerIdents.SaveBusIdentity(t.Context(), db.BusIdentity{ID: assistantwire.AssistantID, Role: bus.RoleManager, Name: "Astra"}, "h-center"); err != nil {
		t.Fatal(err)
	}
	if err := memberIdents.SaveBusIdentity(t.Context(), db.BusIdentity{ID: assistantwire.AssistantID, Role: bus.RoleManager, Name: "WrongLocalName"}, "h-member"); err != nil {
		t.Fatal(err)
	}

	const sampleIndex = `<!doctype html><html><head><base href="/" /><link rel="icon" href="app-icon-64.png" type="image/png" media="(prefers-color-scheme: light)" /><link rel="icon" href="app-icon-dark-64.png" type="image/png" media="(prefers-color-scheme: dark)" /><link rel="manifest" href="manifest.webmanifest" /><meta name="apple-mobile-web-app-title" content="Persona" /><title>Persona</title></head><body><div id="root"></div></body></html>`
	for _, mh := range []*testHub{center, member} {
		webDir := filepath.Join(mh.h.cfg.dir, "web")
		if err := os.MkdirAll(webDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte(sampleIndex), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Only center has aurora; member has pebble chosen locally.
	dir := exampleLooksDir(t)
	reportLooks(center.h, lookReport(t, dir, "aurora"))
	reportLooks(member.h, lookReport(t, dir, "pebble"))
	if code, body := center.do(t, http.MethodPut, "/api/v1/looks/current", center.h.cfg.Token, `{"id":"aurora"}`); code != http.StatusOK {
		t.Fatalf("center choose aurora: %d %s", code, body)
	}
	if code, body := member.do(t, http.MethodPut, "/api/v1/looks/current", member.h.cfg.Token, `{"id":"pebble"}`); code != http.StatusOK {
		t.Fatalf("member choose pebble: %d %s", code, body)
	}

	// Pair member into center's group.
	joinAtCenter(t, member, center, center.id())

	// 1. Unauthenticated GET /api/v1/auth/identity on BOTH hubs returns the exact same center identity.
	fetchNoAuth := func(mh *testHub, target string) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, mh.srv.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := mh.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, b
	}

	cCode, _, cBody := fetchNoAuth(center, signInIdentityPath)
	mCode, _, mBody := fetchNoAuth(member, signInIdentityPath)
	if cCode != http.StatusOK || mCode != http.StatusOK {
		t.Fatalf("identity status: center=%d (%s) member=%d (%s)", cCode, cBody, mCode, mBody)
	}
	cObj := decodeJSONObject(t, cBody)
	mObj := decodeJSONObject(t, mBody)
	if !reflect.DeepEqual(cObj, mObj) {
		t.Fatalf("member identity differs from center:\ncenter: %+v\nmember: %+v", cObj, mObj)
	}
	if cObj["assistant_name"] != "Astra" || cObj["look_id"] != "aurora" {
		t.Fatalf("unexpected center identity: %+v", cObj)
	}

	// 2. Unauthenticated avatar light/dark on member serves center's exact aurora still avatar bytes
	// even though member does not have aurora locally.
	for _, key := range []string{"avatar_light", "avatar_dark"} {
		u := cObj[key].(string)
		cc, _, cb := fetchNoAuth(center, u)
		mc, _, mb := fetchNoAuth(member, u)
		if cc != http.StatusOK || mc != http.StatusOK || !bytes.Equal(cb, mb) {
			t.Fatalf("%s mismatch: center=(%d, %dB) member=(%d, %dB)", key, cc, len(cb), mc, len(mb))
		}
	}

	// 3. Member's index.html SSR syncs center's identity via hubRecord and never leaks WrongLocalName or pebble.
	eventually(t, 10*time.Second, "member index.html reflects center Astra + aurora", func() bool {
		code, _, body := fetchNoAuth(member, "/")
		s := string(body)
		return code == http.StatusOK &&
			strings.Contains(s, `<title>Astra</title>`) &&
			strings.Contains(s, `"look_id":"aurora"`) &&
			!strings.Contains(s, "WrongLocalName") &&
			!strings.Contains(s, "pebble")
	})

	// 4. Switching center back to default look and renaming updates member's index.html and API too.
	if code, body := center.do(t, http.MethodPut, "/api/v1/looks/current", center.h.cfg.Token, `{"id":"persona"}`); code != http.StatusOK {
		t.Fatalf("center reset look: %d %s", code, body)
	}
	if _, err := centerIdents.RenameBusIdentity(t.Context(), assistantwire.AssistantID, defaultBuiltinMgrName); err != nil {
		t.Fatal(err)
	}
	center.h.managersChanged()

	eventually(t, 10*time.Second, "member index.html reverts to default Persona branding", func() bool {
		code, _, body := fetchNoAuth(member, "/")
		s := string(body)
		return code == http.StatusOK &&
			strings.Contains(s, `<title>Persona</title>`) &&
			strings.Contains(s, `href="app-icon-64.png"`) &&
			strings.Contains(s, `"look_id":"persona"`)
	})
	mCode, _, mBody = fetchNoAuth(member, signInIdentityPath)
	mObj = decodeJSONObject(t, mBody)
	if mCode != http.StatusOK || mObj["assistant_name"] != "Persona" || mObj["look_id"] != "persona" {
		t.Fatalf("member reverted identity = %d %+v", mCode, mObj)
	}
}
