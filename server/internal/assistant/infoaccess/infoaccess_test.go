package infoaccess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// fakeHost is the component's Host for its tests. It records every call it gets, and every call of the stores it hands
// out, in one ordered list, each with all of its arguments. Values are recorded as they are. Arguments a test cannot
// print are recorded as what they lost of the caller's: each context (lost), SpacesWriter's writer and request
// (theRequest). Handle's handler is recorded by its function's name.
type fakeHost struct {
	store  platform.Store
	calls  []string
	spaces map[string]string   // a conversation's space; a conversation not in it has none ("", false)
	floors map[string][]string // a track's own categories; a space not in it is the main space (none)
	hides  map[string]bool     // the spaces the read gate hides from the reader in ctx
	writer bool                // SpacesWriter's answer; it answers 403 itself when false
	mux    *http.ServeMux
	w      http.ResponseWriter // the writer and the request serve is serving
	r      *http.Request
}

// readerKey is the reader the root's gate puts into a request's context. Every caller's context in these tests carries
// the reader "rd" (serve's requests, callerCtx), so a call whose context lacks it was given some other context.
type readerKey struct{}

// callerCtx is a caller's context as the fake knows one: it carries the reader "rd", and the test's end cancels it.
func callerCtx(t *testing.T) context.Context {
	return context.WithValue(t.Context(), readerKey{}, "rd")
}

// lost is what a call's context lost of its caller's, for the record. Every caller's context carries the reader "rd"
// and can be cancelled, so a context that does both adds nothing; otherwise the record gets " ctx(no reader)",
// " ctx(not cancellable)" or both. detached is for Publish, whose context the caller's end must not cancel: for it,
// " ctx(cancellable)" is the loss.
func lost(ctx context.Context, detached bool) string {
	var gone []string
	if ctx.Value(readerKey{}) != "rd" {
		gone = append(gone, "no reader")
	}
	switch cancellable := ctx.Done() != nil; {
	case cancellable && detached:
		gone = append(gone, "cancellable")
	case !cancellable && !detached:
		gone = append(gone, "not cancellable")
	}
	if len(gone) == 0 {
		return ""
	}
	return " ctx(" + strings.Join(gone, ", ") + ")"
}

// theRequest is what SpacesWriter's arguments lost of the request serve is serving, for the record: nothing when they
// are its writer and its request, else " (another writer)", " (another request)" or both.
func (h *fakeHost) theRequest(w http.ResponseWriter, r *http.Request) string {
	var gone []string
	if w != h.w {
		gone = append(gone, "another writer")
	}
	if r != h.r {
		gone = append(gone, "another request")
	}
	if len(gone) == 0 {
		return ""
	}
	return " (" + strings.Join(gone, ", ") + ")"
}

// funcName is fn's function's name past its package's path, such as infoaccess.(*Component).extensionTrustList-fm for a
// method value.
func funcName(fn any) string {
	name := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
	return name[strings.LastIndex(name, "/")+1:]
}

func (h *fakeHost) record(format string, args ...any) {
	h.calls = append(h.calls, fmt.Sprintf(format, args...))
}

func (h *fakeHost) Handle(pattern string, fn http.HandlerFunc) {
	h.record("Handle(%q, %s)", pattern, funcName(fn))
	h.mux.HandleFunc(pattern, fn)
}

func (h *fakeHost) Store() platform.Store {
	h.record("Store()")
	return h.store
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.record("Logf(%q)", fmt.Sprintf(format, args...))
}

func (h *fakeHost) Publish(ctx context.Context) {
	h.record("Publish(err=%v)%s", ctx.Err(), lost(ctx, true))
}

func (h *fakeHost) ConversationSpace(ctx context.Context, id string) (string, bool) {
	h.record("ConversationSpace(%q)%s", id, lost(ctx, false))
	space, ok := h.spaces[id]
	return space, ok
}

func (h *fakeHost) TrackFloor(ctx context.Context, space string) ([]string, bool) {
	h.record("TrackFloor(%q)%s", space, lost(ctx, false))
	floor, ok := h.floors[space]
	return slices.Clone(floor), ok || space == ""
}

// testCategories are the categories the fake knows, as the root's catalog would.
var testCategories = []string{"finance", "health", "legal_id"}

func (h *fakeHost) NormalCategories(cats []string) ([]string, bool) {
	h.record("NormalCategories(%q)", cats)
	return infotagcap.Normalize(cats, testCategories)
}

func (h *fakeHost) ExtensionHides(ctx context.Context, space string) bool {
	h.record("ExtensionHides(%q)%s", space, lost(ctx, false))
	return h.hides[space]
}

func (h *fakeHost) SpacesWriter(w http.ResponseWriter, r *http.Request) bool {
	h.record("SpacesWriter()%s", h.theRequest(w, r))
	if !h.writer {
		apierr.Write(w, http.StatusForbidden, errors.New("spaces writers only"))
	}
	return h.writer
}

// trustStore is the trusts and grants, recording each call on its host. trustErr fails the reads, writeErr the writes;
// a write answers current. onTrusts runs inside ExtensionTrusts, before it answers.
type trustStore struct {
	h        *fakeHost
	trusts   map[string]db.ExtensionTrust
	trustErr error
	writeErr error
	current  db.ExtensionTrust
	onTrusts func()
}

func (st *trustStore) ExtensionTrustOf(ctx context.Context, extension string) (string, error) {
	st.h.record("ExtensionTrustOf(%q)%s", extension, lost(ctx, false))
	return st.trusts[extension].Trust, st.trustErr
}

func (st *trustStore) ExtensionTrusts(ctx context.Context) (map[string]db.ExtensionTrust, error) {
	st.h.record("ExtensionTrusts()%s", lost(ctx, false))
	if st.onTrusts != nil {
		st.onTrusts()
	}
	if st.trustErr != nil {
		return nil, st.trustErr
	}
	out := make(map[string]db.ExtensionTrust, len(st.trusts))
	for k, v := range st.trusts {
		out[k] = v
	}
	return out, nil
}

func (st *trustStore) ReplaceExtensionTrust(ctx context.Context, extension, trust string, cats []string, by string, expected *string) (db.ExtensionTrust, error) {
	exp := "<nil>"
	if expected != nil {
		exp = fmt.Sprintf("%q", *expected)
	}
	st.h.record("ReplaceExtensionTrust(%q, %q, %q, %q, %s)%s", extension, trust, cats, by, exp, lost(ctx, false))
	return st.current, st.writeErr
}

func (st *trustStore) SetExtensionGrant(ctx context.Context, extension, category string, granted bool, by string) (db.ExtensionTrust, error) {
	st.h.record("SetExtensionGrant(%q, %q, %v, %q)%s", extension, category, granted, by, lost(ctx, false))
	return st.current, st.writeErr
}

func (st *trustStore) ForgetExtensionTrust(ctx context.Context, extension string) error {
	st.h.record("ForgetExtensionTrust(%q)%s", extension, lost(ctx, false))
	return st.writeErr
}

// catStore is the information categories, recording each call on its host.
type catStore struct {
	h                      *fakeHost
	rows                   map[string][]db.InfoCategory
	readErr, addErr, rmErr error
}

func (st *catStore) AddInfoCategories(ctx context.Context, kind, ref string, cats []string, by, model string) error {
	st.h.record("AddInfoCategories(%q, %q, %q, %q, %q)%s", kind, ref, cats, by, model, lost(ctx, false))
	return st.addErr
}

func (st *catStore) RemoveInfoCategories(ctx context.Context, kind, ref string, cats []string) error {
	st.h.record("RemoveInfoCategories(%q, %q, %q)%s", kind, ref, cats, lost(ctx, false))
	return st.rmErr
}

func (st *catStore) InfoCategories(ctx context.Context, kind string, refs []string) (map[string][]db.InfoCategory, error) {
	st.h.record("InfoCategories(%q, %q)%s", kind, refs, lost(ctx, false))
	if st.readErr != nil {
		return nil, st.readErr
	}
	out := map[string][]db.InfoCategory{}
	for _, ref := range refs {
		out[ref] = st.rows[ref]
	}
	return out, nil
}

// The stores a test hands the Host: the trusts only, the categories only, or neither (a store that keeps no trust and
// no category).
type (
	onlyTrust struct {
		platform.Store
		*trustStore
	}
	onlyCats struct {
		platform.Store
		*catStore
	}
	neitherStore struct{ platform.Store }
)

// newTest is the component on a fresh fake Host with its routes bound, the Host's record of the binding cleared.
func newTest(t *testing.T) (*Component, *fakeHost) {
	t.Helper()
	h := &fakeHost{mux: http.NewServeMux(), writer: true}
	c := New(h, &OwnerCache{})
	c.Routes()
	h.calls = nil
	return c, h
}

// serve sends one request to the bound routes as role (none: the user's own full-access client; "extension" an
// extension's token, which names the extension), its context made from ctx: it carries the reader "rd" for the gate,
// and the request's end cancels it. The roles are the role header's own words, not the package's constants, so a
// constant that drifted from the header fails here.
func (h *fakeHost) serve(ctx context.Context, role, method, path, body string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(context.WithValue(ctx, readerKey{}, "rd"))
	defer cancel()
	r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	if role == "extension" {
		r.Header.Set(assistantwire.ExtensionHeader, "qa-ext")
	}
	w := httptest.NewRecorder()
	h.w, h.r = w, r
	h.mux.ServeHTTP(w, r)
	return w
}

// take returns the calls recorded since the last take, and clears them.
func (h *fakeHost) take() []string {
	out := h.calls
	h.calls = nil
	return out
}

func wantCalls(t *testing.T, step string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: calls\n got  %q\n want %q", step, got, want)
	}
}

// wantAnswer checks w's status and whole body. A body given as {"error":"..."} is what apierr.Write answers for that
// status and message.
func wantAnswer(t *testing.T, step string, w *httptest.ResponseRecorder, code int, body string) {
	t.Helper()
	if msg, ok := strings.CutPrefix(body, `{"error":`); ok {
		var s string
		if err := json.Unmarshal([]byte(strings.TrimSuffix(msg, "}")), &s); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		rec := httptest.NewRecorder()
		apierr.Write(rec, code, errors.New(s))
		body = strings.TrimSpace(rec.Body.String())
	}
	if w.Code != code || strings.TrimSpace(w.Body.String()) != body {
		t.Fatalf("%s: answered %d %s, want %d %s", step, w.Code, w.Body, code, body)
	}
}

func TestRoutesBindTheTrustAndTheCategories(t *testing.T) {
	h := &fakeHost{mux: http.NewServeMux()}
	New(h, &OwnerCache{}).Routes()
	wantCalls(t, "routes", h.take(),
		`Handle("GET /api/v1/assistant/extension-trust", infoaccess.(*Component).extensionTrustList-fm)`,
		`Handle("PUT /api/v1/assistant/extension-trust/{id}", infoaccess.(*Component).extensionTrustSet-fm)`,
		`Handle("PATCH /api/v1/assistant/extension-trust/{id}", infoaccess.(*Component).extensionTrustSet-fm)`,
		`Handle("GET /api/v1/assistant/conversations/{id}/categories", infoaccess.(*Component).conversationCategoriesGet-fm)`,
		`Handle("PUT /api/v1/assistant/conversations/{id}/categories", infoaccess.(*Component).conversationCategoriesSet-fm)`)
}

// Only the user's own full-access client lists or changes who reads what (#13246): an extension's token, a scoped
// device or an agent gets 403 before anything is read or written.
func TestOnlyTheUserListsOrChangesTrust(t *testing.T) {
	_, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{}}
	h.store = onlyTrust{trustStore: st}
	forbidden := `{"error":"only the user changes this, in the app"}`
	for _, role := range []string{"extension", "agent", "scoped", "answer_only"} {
		for _, req := range [][3]string{
			{http.MethodGet, "/api/v1/assistant/extension-trust", ""},
			{http.MethodPut, "/api/v1/assistant/extension-trust/qa", `{"trust":"owner","categories":[]}`},
			{http.MethodPatch, "/api/v1/assistant/extension-trust/qa", `{"category":"health","action":"grant"}`},
		} {
			w := h.serve(context.Background(), role, req[0], req[1], req[2])
			wantAnswer(t, role+" "+req[0], w, http.StatusForbidden, forbidden)
			wantCalls(t, role+" "+req[0], h.take())
		}
	}
	for _, role := range []string{"", "full"} {
		w := h.serve(context.Background(), role, http.MethodGet, "/api/v1/assistant/extension-trust", "")
		wantAnswer(t, "the user's own "+role, w, http.StatusOK, `{"default_revision":"unset","items":[],"supports_grant_patch":true}`)
		wantCalls(t, "the user's own "+role, h.take(), "Store()", "ExtensionTrusts()")
	}
}

// The list is every extension the store has a row for, sorted, each as the app shows it: a trust other than owner is a
// third party's, its categories the known ones (none: []), with its revision.
func TestTrustListShowsEachExtensionSorted(t *testing.T) {
	_, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{
		"qa-c": {Extension: "qa-c", Trust: "admin", Categories: []string{"health"}, Revision: "r3"},
		"qa-a": {Extension: "qa-a", Trust: assistantwire.ExtensionTrustOwner, Revision: "r1"},
		"qa-b": {Extension: "qa-b", Trust: assistantwire.ExtensionTrustThirdParty, Categories: []string{"passwords", "Health", "finance"}, Revision: "r2"},
	}}
	h.store = onlyTrust{trustStore: st}
	w := h.serve(context.Background(), "", http.MethodGet, "/api/v1/assistant/extension-trust", "")
	wantAnswer(t, "list", w, http.StatusOK, `{"default_revision":"unset","items":[`+
		`{"extension":"qa-a","trust":"owner","categories":[],"revision":"r1"},`+
		`{"extension":"qa-b","trust":"third_party","categories":["finance","health"],"revision":"r2"},`+
		`{"extension":"qa-c","trust":"third_party","categories":["health"],"revision":"r3"}],"supports_grant_patch":true}`)
	// The store's map has no order, so neither have the views' category reads: compare them as a set.
	got := h.take()
	slices.Sort(got[2:])
	wantCalls(t, "list", got, "Store()", "ExtensionTrusts()",
		`NormalCategories(["health"])`, `NormalCategories(["passwords" "Health" "finance"])`, `NormalCategories([])`)

	st.trustErr = errors.New("boom")
	wantAnswer(t, "a failed read", h.serve(context.Background(), "", http.MethodGet, "/api/v1/assistant/extension-trust", ""),
		http.StatusInternalServerError, `{"error":"boom"}`)
	wantCalls(t, "a failed read", h.take(), "Store()", "ExtensionTrusts()")

	h.store = neitherStore{}
	wantAnswer(t, "no trust store", h.serve(context.Background(), "", http.MethodGet, "/api/v1/assistant/extension-trust", ""),
		http.StatusServiceUnavailable, `{"error":"extension trust store unavailable"}`)
	wantCalls(t, "no trust store", h.take(), "Store()")
}

// A change the routes cannot take is 400 before anything is written, and leaves the owners kept and unpublished: an
// id too long, a body that is not the change, a trust other than owner or third_party, an unknown category, a grant
// change without a known category and a grant or revoke action.
func TestTrustChangesTheRoutesRefuse(t *testing.T) {
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}}
	h.store = onlyTrust{trustStore: st}
	if got := c.ExtensionOwners(callerCtx(t)); !slices.Equal(got, []string{"qa"}) {
		t.Fatalf("owners: %v", got)
	}
	h.take()
	path := "/api/v1/assistant/extension-trust/qa"
	known := `{"error":"a known category and a grant or revoke action are required"}`
	for _, tc := range []struct {
		method, path, body, answer string
		calls                      []string
	}{
		{http.MethodPut, "/api/v1/assistant/extension-trust/" + strings.Repeat("x", 201), `{"trust":"owner"}`, `{"error":"invalid extension id"}`, nil},
		{http.MethodPut, path, `{"trust":"admin","categories":[]}`, `{"error":"trust must be owner or third_party"}`, []string{"Store()"}},
		{http.MethodPut, path, `{"categories":[]}`, `{"error":"trust must be owner or third_party"}`, []string{"Store()"}},
		{http.MethodPut, path, `{"trust":"third_party","categories":["passwords"]}`, `{"error":"unknown category"}`,
			[]string{"Store()", `NormalCategories(["passwords"])`}},
		{http.MethodPut, path, `{"trust":"third_party","categories":["health","passwords"]}`, `{"error":"unknown category"}`,
			[]string{"Store()", `NormalCategories(["health" "passwords"])`}},
		{http.MethodPut, path, `{"trust":`, `{"error":"unexpected EOF"}`, []string{"Store()"}},
		{http.MethodPatch, path, `{"category":"health"}`, known, []string{"Store()", `NormalCategories(["health"])`}},
		{http.MethodPatch, path, `{"category":"health","action":"replace"}`, known, []string{"Store()", `NormalCategories(["health"])`}},
		{http.MethodPatch, path, `{"category":"passwords","action":"grant"}`, known, []string{"Store()", `NormalCategories(["passwords"])`}},
		{http.MethodPatch, path, `{"category":"","action":"grant"}`, known, []string{"Store()", `NormalCategories([""])`}},
		{http.MethodPatch, path, `{"action":"revoke"}`, known, []string{"Store()", `NormalCategories([""])`}},
		{http.MethodPatch, path, `[]`, `{"error":"json: cannot unmarshal array into Go value of type assistantwire.ExtensionGrantChange"}`, []string{"Store()"}},
	} {
		step := tc.method + " " + tc.body
		wantAnswer(t, step, h.serve(context.Background(), "", tc.method, tc.path, tc.body), http.StatusBadRequest, tc.answer)
		wantCalls(t, step, h.take(), tc.calls...)
	}
	// A body past 64 KiB is not read on.
	big := `{"trust":"owner","categories":["` + strings.Repeat("x", 1<<16) + `"]}`
	if w := h.serve(context.Background(), "", http.MethodPut, path, big); w.Code != http.StatusBadRequest {
		t.Fatalf("a body past 64 KiB: %d %s", w.Code, w.Body)
	}
	wantCalls(t, "a body past 64 KiB", h.take(), "Store()")
	// An empty id, which the mux does not route.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/extension-trust/", strings.NewReader(`{"trust":"owner"}`))
	r.SetPathValue("id", "")
	c.extensionTrustSet(w, r)
	wantAnswer(t, "an empty id", w, http.StatusBadRequest, `{"error":"invalid extension id"}`)
	wantCalls(t, "an empty id", h.take())
	// The owners were kept through all of it.
	if got := c.ExtensionOwners(callerCtx(t)); !slices.Equal(got, []string{"qa"}) {
		t.Fatalf("owners after the refusals: %v", got)
	}
	wantCalls(t, "owners after the refusals", h.take(), "Store()")

	h.store = neitherStore{}
	wantAnswer(t, "no trust store", h.serve(context.Background(), "", http.MethodPut, path, `{"trust":"owner"}`),
		http.StatusServiceUnavailable, `{"error":"extension trust store unavailable"}`)
	wantCalls(t, "no trust store", h.take(), "Store()")
}

// A change the store takes is written as the user's, empties the owners kept, is published (on a context its request
// ending does not cancel) and answers the stored trust as the app shows it.
func TestTrustChangesAreWrittenAndPublished(t *testing.T) {
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{},
		current: db.ExtensionTrust{Extension: "qa", Trust: assistantwire.ExtensionTrustOwner, Categories: []string{"health", "passwords"}, Revision: "r2"}}
	h.store = onlyTrust{trustStore: st}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	view := `{"extension":"qa","trust":"owner","categories":["health"],"revision":"r2"}`
	for _, tc := range []struct {
		method, body string
		write        string
	}{
		{http.MethodPut, `{"trust":"owner","categories":[" Health ","health"],"expected_revision":"r1"}`,
			`ReplaceExtensionTrust("qa", "owner", ["health"], "user", "r1")`},
		{http.MethodPut, `{"trust":"third_party","categories":[]}`, `ReplaceExtensionTrust("qa", "third_party", [], "user", <nil>)`},
		{http.MethodPut, `{"trust":"third_party"}`, `ReplaceExtensionTrust("qa", "third_party", [], "user", <nil>)`},
		{http.MethodPatch, `{"category":"Finance","action":"grant"}`, `SetExtensionGrant("qa", "finance", true, "user")`},
		{http.MethodPatch, `{"category":"health","action":"revoke"}`, `SetExtensionGrant("qa", "health", false, "user")`},
	} {
		// Load the owners, so the change has something to empty.
		st.trusts = map[string]db.ExtensionTrust{"qa-old": {Trust: assistantwire.ExtensionTrustOwner}}
		c.ExtensionOwners(callerCtx(t))
		st.trusts = map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}
		h.take()
		step := tc.method + " " + tc.body
		wantAnswer(t, step, h.serve(ended, "", tc.method, "/api/v1/assistant/extension-trust/qa", tc.body), http.StatusOK, view)
		var in struct {
			Categories []string `json:"categories"`
			Category   string   `json:"category"`
		}
		_ = json.Unmarshal([]byte(tc.body), &in)
		norm := fmt.Sprintf("NormalCategories(%q)", in.Categories)
		if tc.method == http.MethodPatch {
			norm = fmt.Sprintf("NormalCategories(%q)", []string{in.Category})
		}
		wantCalls(t, step, h.take(), "Store()", norm, tc.write, "Publish(err=<nil>)", `NormalCategories(["health" "passwords"])`)
		if got := c.ExtensionOwners(callerCtx(t)); !slices.Equal(got, []string{"qa"}) {
			t.Fatalf("%s: the owners were not read again: %v", step, got)
		}
		wantCalls(t, step+": owners", h.take(), "Store()", "ExtensionTrusts()")
	}
}

// A replacement against a revision that moved answers 409 with the stored trust as current, and writes nothing more:
// the owners kept stay and nothing is published.
func TestStaleTrustRevisionIsAConflictWithTheCurrentOne(t *testing.T) {
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}},
		current: db.ExtensionTrust{Extension: "qa", Trust: "", Categories: []string{"finance"}, Revision: "r9"}, writeErr: db.ErrExtensionTrustMoved}
	h.store = onlyTrust{trustStore: st}
	c.ExtensionOwners(callerCtx(t))
	h.take()
	w := h.serve(context.Background(), "", http.MethodPut, "/api/v1/assistant/extension-trust/qa", `{"trust":"owner","categories":[],"expected_revision":"r1"}`)
	wantAnswer(t, "stale", w, http.StatusConflict,
		`{"code":"extension_trust_moved","current":{"extension":"qa","trust":"third_party","categories":["finance"],"revision":"r9"},"error":"Conflict"}`)
	wantCalls(t, "stale", h.take(), "Store()", `NormalCategories([])`, `ReplaceExtensionTrust("qa", "owner", [], "user", "r1")`,
		`NormalCategories(["finance"])`)
	st.writeErr = fmt.Errorf("wrapped: %w", db.ErrExtensionTrustMoved)
	w = h.serve(context.Background(), "", http.MethodPatch, "/api/v1/assistant/extension-trust/qa", `{"category":"health","action":"grant"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"current":{"extension":"qa"`) {
		t.Fatalf("stale grant: %d %s", w.Code, w.Body)
	}
	wantCalls(t, "stale grant", h.take(), "Store()", `NormalCategories(["health"])`, `SetExtensionGrant("qa", "health", true, "user")`,
		`NormalCategories(["finance"])`)
	if got := c.ExtensionOwners(callerCtx(t)); !slices.Equal(got, []string{"qa"}) {
		t.Fatalf("owners: %v", got)
	}
	wantCalls(t, "owners kept", h.take(), "Store()")
}

// A write the store fails may still have changed rows: the owners kept are emptied, and nothing is published.
func TestAFailedTrustWriteEmptiesTheOwnersAndIsNotPublished(t *testing.T) {
	for _, tc := range []struct{ method, body, write string }{
		{http.MethodPut, `{"trust":"owner"}`, `ReplaceExtensionTrust("qa", "owner", [], "user", <nil>)`},
		{http.MethodPatch, `{"category":"health","action":"grant"}`, `SetExtensionGrant("qa", "health", true, "user")`},
	} {
		c, h := newTest(t)
		st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}, writeErr: errors.New("disk full")}
		h.store = onlyTrust{trustStore: st}
		c.ExtensionOwners(callerCtx(t))
		h.take()
		wantAnswer(t, tc.method, h.serve(context.Background(), "", tc.method, "/api/v1/assistant/extension-trust/qa", tc.body),
			http.StatusInternalServerError, `{"error":"disk full"}`)
		var in struct {
			Categories []string `json:"categories"`
			Category   string   `json:"category"`
		}
		_ = json.Unmarshal([]byte(tc.body), &in)
		norm := fmt.Sprintf("NormalCategories(%q)", in.Categories)
		if tc.method == http.MethodPatch {
			norm = fmt.Sprintf("NormalCategories(%q)", []string{in.Category})
		}
		wantCalls(t, tc.method, h.take(), "Store()", norm, tc.write)
		c.ExtensionOwners(callerCtx(t))
		wantCalls(t, tc.method+": owners read again", h.take(), "Store()", "ExtensionTrusts()")
	}
}

// The owners are the extensions marked as the user's own, sorted, read once and kept: a failed read is not kept, nor a
// read that a change raced, and no store that keeps trusts is none.
func TestExtensionOwnersAreKeptUntilAChange(t *testing.T) {
	ctx := callerCtx(t)
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{
		"qa-z": {Trust: assistantwire.ExtensionTrustOwner},
		"qa-m": {Trust: assistantwire.ExtensionTrustThirdParty},
		"qa-a": {Trust: assistantwire.ExtensionTrustOwner},
		"qa-x": {Trust: "admin"},
		"qa-b": {},
	}}
	h.store = onlyTrust{trustStore: st}
	got := c.ExtensionOwners(ctx)
	if !slices.Equal(got, []string{"qa-a", "qa-z"}) {
		t.Fatalf("owners: %v", got)
	}
	wantCalls(t, "first read", h.take(), "Store()", "ExtensionTrusts()")
	// The store's map has no order, so one read can come out sorted by chance: the owners are sorted on each of 32 more
	// reads, each of a fresh cache.
	var reads []string
	for range 32 {
		if got := New(h, &OwnerCache{}).ExtensionOwners(ctx); !slices.Equal(got, []string{"qa-a", "qa-z"}) {
			t.Fatalf("a fresh cache's owners: %v", got)
		}
		reads = append(reads, "Store()", "ExtensionTrusts()")
	}
	wantCalls(t, "fresh caches", h.take(), reads...)
	got[0] = "changed by the caller"
	st.trusts["qa-c"] = db.ExtensionTrust{Trust: assistantwire.ExtensionTrustOwner}
	kept := c.ExtensionOwners(ctx)
	if !slices.Equal(kept, []string{"qa-a", "qa-z"}) {
		t.Fatalf("kept owners: %v", kept)
	}
	kept[0] = "changed by the caller"
	if got := c.ExtensionOwners(ctx); !slices.Equal(got, []string{"qa-a", "qa-z"}) {
		t.Fatalf("kept owners after a caller changed its copy: %v", got)
	}
	wantCalls(t, "kept", h.take(), "Store()", "Store()")
	if got := New(h, c.owners).ExtensionOwners(ctx); !slices.Equal(got, []string{"qa-a", "qa-z"}) {
		t.Fatalf("another component on the same cache: %v", got)
	}
	wantCalls(t, "the same cache", h.take(), "Store()")

	// A failed read answers none, is logged and is not kept.
	c2, h2 := newTest(t)
	st2 := &trustStore{h: h2, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}, trustErr: errors.New("boom")}
	h2.store = onlyTrust{trustStore: st2}
	if got := c2.ExtensionOwners(ctx); got != nil {
		t.Fatalf("a failed read: %v", got)
	}
	wantCalls(t, "a failed read", h2.take(), "Store()", "ExtensionTrusts()", `Logf("extension trust: read: boom")`)
	st2.trustErr = nil
	if got := c2.ExtensionOwners(ctx); !slices.Equal(got, []string{"qa"}) {
		t.Fatalf("after a failed read: %v", got)
	}
	wantCalls(t, "after a failed read", h2.take(), "Store()", "ExtensionTrusts()")

	// A read that a change raced answers what it read, but is not kept.
	c3, h3 := newTest(t)
	st3 := &trustStore{h: h3, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}}
	h3.store = onlyTrust{trustStore: st3}
	st3.onTrusts = func() {
		st3.onTrusts = nil
		if err := c3.ForgetExtensionTrust(ctx, "qa-gone"); err != nil {
			t.Error(err)
		}
	}
	if got := c3.ExtensionOwners(ctx); !slices.Equal(got, []string{"qa"}) {
		t.Fatalf("the raced read: %v", got)
	}
	wantCalls(t, "the raced read", h3.take(), "Store()", "ExtensionTrusts()", "Store()", `ForgetExtensionTrust("qa-gone")`, "Publish(err=<nil>)")
	c3.ExtensionOwners(ctx)
	wantCalls(t, "after the raced read", h3.take(), "Store()", "ExtensionTrusts()")

	// A store that keeps no trust has no owners, and reads nothing.
	c4, h4 := newTest(t)
	h4.store = neitherStore{}
	if got := c4.ExtensionOwners(ctx); got != nil {
		t.Fatalf("no trust store: %v", got)
	}
	h4.store = nil
	if got := c4.ExtensionOwners(ctx); got != nil {
		t.Fatalf("no store: %v", got)
	}
	wantCalls(t, "no trust store", h4.take(), "Store()", "Store()")
}

// An extension the extension manager authenticated is the user's own only when its trust row says owner: a failed
// read or no trust store is not.
func TestExtensionIsOwnerOnlyByItsRow(t *testing.T) {
	ctx := callerCtx(t)
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{
		"qa-own":   {Trust: assistantwire.ExtensionTrustOwner},
		"qa-third": {Trust: assistantwire.ExtensionTrustThirdParty},
		"qa-odd":   {Trust: "Owner"},
	}}
	h.store = onlyTrust{trustStore: st}
	for ext, want := range map[string]bool{"qa-own": true, "qa-third": false, "qa-odd": false, "qa-none": false} {
		if got := c.ExtensionIsOwner(ctx, ext); got != want {
			t.Errorf("%s: %v", ext, got)
		}
		wantCalls(t, ext, h.take(), "Store()", fmt.Sprintf("ExtensionTrustOf(%q)", ext))
	}
	st.trustErr = errors.New("boom")
	if c.ExtensionIsOwner(ctx, "qa-own") {
		t.Fatal("a failed read is the user's own")
	}
	wantCalls(t, "a failed read", h.take(), "Store()", `ExtensionTrustOf("qa-own")`, `Logf("extension trust: read: boom")`)
	h.store = neitherStore{}
	if c.ExtensionIsOwner(ctx, "qa-own") {
		t.Fatal("no trust store is the user's own")
	}
	wantCalls(t, "no trust store", h.take(), "Store()")
}

// A removed extension's trust and grants go (assistant.extension_trust_forget): the owners kept are emptied whether
// or not the store managed it, and the change is published, on a context the call's ending does not cancel, only
// when it did.
func TestForgetExtensionTrust(t *testing.T) {
	ended, cancel := context.WithCancel(callerCtx(t))
	cancel()
	c, h := newTest(t)
	st := &trustStore{h: h, trusts: map[string]db.ExtensionTrust{"qa": {Trust: assistantwire.ExtensionTrustOwner}}}
	h.store = onlyTrust{trustStore: st}
	load := func() {
		c.ExtensionOwners(callerCtx(t))
		h.take()
	}
	load()
	if err := c.ForgetExtensionTrust(ended, "qa"); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, "forget", h.take(), "Store()", `ForgetExtensionTrust("qa")`, "Publish(err=<nil>)")
	c.ExtensionOwners(callerCtx(t))
	wantCalls(t, "owners after forget", h.take(), "Store()", "ExtensionTrusts()")

	st.writeErr = errors.New("disk full")
	if err := c.ForgetExtensionTrust(ended, "qa"); err == nil || err.Error() != "disk full" {
		t.Fatalf("a failed forget: %v", err)
	}
	wantCalls(t, "a failed forget", h.take(), "Store()", `ForgetExtensionTrust("qa")`)
	c.ExtensionOwners(callerCtx(t))
	wantCalls(t, "owners after a failed forget", h.take(), "Store()", "ExtensionTrusts()")

	if err := c.ForgetExtensionTrust(ended, ""); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, "no extension", h.take(), "Store()")
	h.store = neitherStore{}
	if err := c.ForgetExtensionTrust(ended, "qa"); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, "no trust store", h.take(), "Store()")
	h.store = onlyTrust{trustStore: st}
	c.ExtensionOwners(callerCtx(t))
	wantCalls(t, "owners kept through the no-ops", h.take(), "Store()")
}

// A conversation's categories are for the user or an extension granted the spaces scope, and an extension the read
// gate hides a conversation's track from is answered as if the conversation were not there, before its id is even
// checked.
func TestConversationCategoriesAreBehindTheGate(t *testing.T) {
	_, h := newTest(t)
	cats := &catStore{h: h, rows: map[string][]db.InfoCategory{}}
	h.store = onlyCats{catStore: cats}
	h.spaces = map[string]string{"main-1": "", "slee-1": "health", "bad id!": "health"}
	h.floors = map[string][]string{"health": {"health"}}
	h.hides = map[string]bool{"health": true}
	path := func(id string) string { return "/api/v1/assistant/conversations/" + id + "/categories" }
	notFound := `{"error":"conversation not found"}`
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		body := ""
		if method == http.MethodPut {
			body = `{}`
		}
		h.writer = false
		wantAnswer(t, method+" not a writer", h.serve(context.Background(), "extension", method, path("slee-1"), body),
			http.StatusForbidden, `{"error":"spaces writers only"}`)
		wantCalls(t, method+" not a writer", h.take(), "SpacesWriter()")
		h.writer = true

		wantAnswer(t, method+" hidden", h.serve(context.Background(), "extension", method, path("slee-1"), body), http.StatusNotFound, notFound)
		wantCalls(t, method+" hidden", h.take(), "SpacesWriter()", `ConversationSpace("slee-1")`, `ExtensionHides("health")`)
		wantAnswer(t, method+" hidden, bad id", h.serve(context.Background(), "extension", method, path("bad%20id%21"), body), http.StatusNotFound, notFound)
		wantCalls(t, method+" hidden, bad id", h.take(), "SpacesWriter()", `ConversationSpace("bad id!")`, `ExtensionHides("health")`)

		// The user is not asked about: the gate is the reading extension's.
		if w := h.serve(context.Background(), "", method, path("slee-1"), body); w.Code != http.StatusOK {
			t.Fatalf("%s the user: %d %s", method, w.Code, w.Body)
		}
		if got := h.take(); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "ExtensionHides") }) {
			t.Fatalf("%s the user asked the gate: %q", method, got)
		}
		// A conversation in no track's space is not hidden by a track.
		if w := h.serve(context.Background(), "extension", method, path("main-1"), body); w.Code != http.StatusOK {
			t.Fatalf("%s main: %d %s", method, w.Code, w.Body)
		}
		if got := h.take(); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "ExtensionHides") }) {
			t.Fatalf("%s main asked the gate: %q", method, got)
		}
		wantAnswer(t, method+" bad id", h.serve(context.Background(), "", method, path("bad%20id%21"), body),
			http.StatusBadRequest, `{"error":"invalid conversation id"}`)
		wantCalls(t, method+" bad id", h.take(), "SpacesWriter()", `ConversationSpace("bad id!")`)
	}
	// An id the session ids' pattern refuses: 129 characters, where 128 pass.
	long := strings.Repeat("a", 129)
	wantAnswer(t, "129 characters", h.serve(context.Background(), "", http.MethodGet, path(long), ""),
		http.StatusBadRequest, `{"error":"invalid conversation id"}`)
	wantCalls(t, "129 characters", h.take(), "SpacesWriter()", fmt.Sprintf("ConversationSpace(%q)", long))
	if w := h.serve(context.Background(), "", http.MethodGet, path(long[:128]), ""); w.Code != http.StatusOK {
		t.Fatalf("128 characters: %d %s", w.Code, w.Body)
	}
	h.take()
	// An extension the gate does not hide the track from reads it.
	h.hides = map[string]bool{}
	wantAnswer(t, "not hidden", h.serve(context.Background(), "extension", http.MethodGet, path("slee-1"), ""),
		http.StatusOK, `{"categories":["health"],"floor":["health"],"removed":[]}`)
	wantCalls(t, "not hidden", h.take(), "SpacesWriter()", `ConversationSpace("slee-1")`, `ExtensionHides("health")`,
		`ConversationSpace("slee-1")`, `TrackFloor("health")`, "Store()", `InfoCategories("conversation", ["slee-1"])`,
		`NormalCategories(["health"])`, `NormalCategories([])`)
}

// A conversation's categories as the app shows them: its track's own (the floor, kept first in what it carries), what
// it was tagged with, and what the user took away, each known one once.
func TestConversationCategoriesAsTheAppShowsThem(t *testing.T) {
	_, h := newTest(t)
	cats := &catStore{h: h, rows: map[string][]db.InfoCategory{"slee-1": {
		{Category: "finance"}, {Category: "health"}, {Category: "legal_id", RemovedByUser: true},
		{Category: "passwords", RemovedByUser: true}, {Category: "legal_id", RemovedByUser: true},
	}}}
	h.store = onlyCats{catStore: cats}
	h.spaces = map[string]string{"slee-1": "health", "main-1": ""}
	h.floors = map[string][]string{"health": {"health"}}
	get := func(id string) *httptest.ResponseRecorder {
		return h.serve(context.Background(), "", http.MethodGet, "/api/v1/assistant/conversations/"+id+"/categories", "")
	}
	wantAnswer(t, "tagged", get("slee-1"), http.StatusOK, `{"categories":["finance","health"],"floor":["health"],"removed":["legal_id"]}`)
	wantCalls(t, "tagged", h.take(), "SpacesWriter()", `ConversationSpace("slee-1")`, `ConversationSpace("slee-1")`, `TrackFloor("health")`,
		"Store()", `InfoCategories("conversation", ["slee-1"])`, `NormalCategories(["health" "finance" "health"])`,
		`NormalCategories(["legal_id" "passwords" "legal_id"])`)
	wantAnswer(t, "nothing", get("main-1"), http.StatusOK, `{"categories":[],"floor":[],"removed":[]}`)
	wantCalls(t, "nothing", h.take(), "SpacesWriter()", `ConversationSpace("main-1")`, `ConversationSpace("main-1")`, `TrackFloor("")`,
		"Store()", `InfoCategories("conversation", ["main-1"])`, `NormalCategories([])`, `NormalCategories([])`)

	// A store that keeps no categories shows the floor alone.
	h.store = neitherStore{}
	wantAnswer(t, "no category store", get("slee-1"), http.StatusOK, `{"categories":["health"],"floor":["health"],"removed":[]}`)
	wantCalls(t, "no category store", h.take(), "SpacesWriter()", `ConversationSpace("slee-1")`, `ConversationSpace("slee-1")`,
		`TrackFloor("health")`, "Store()", `NormalCategories(["health"])`, `NormalCategories([])`)
	h.store = onlyCats{catStore: cats}
	cats.readErr = errors.New("boom")
	wantAnswer(t, "a failed read", get("slee-1"), http.StatusInternalServerError, `{"error":"boom"}`)
	wantCalls(t, "a failed read", h.take(), "SpacesWriter()", `ConversationSpace("slee-1")`, `ConversationSpace("slee-1")`,
		`TrackFloor("health")`, "Store()", `InfoCategories("conversation", ["slee-1"])`)
}

// The user adds back or takes away a conversation's categories: as the user's, the known ones only, never one of its
// track's own; then the categories as the app shows them.
func TestConversationCategoryChanges(t *testing.T) {
	_, h := newTest(t)
	cats := &catStore{h: h, rows: map[string][]db.InfoCategory{"slee-1": {{Category: "finance"}}}}
	h.store = onlyCats{catStore: cats}
	h.spaces = map[string]string{"slee-1": "health"}
	h.floors = map[string][]string{"health": {"health"}}
	put := func(body string) *httptest.ResponseRecorder {
		return h.serve(context.Background(), "", http.MethodPut, "/api/v1/assistant/conversations/slee-1/categories", body)
	}
	gate := []string{"SpacesWriter()", `ConversationSpace("slee-1")`}
	for _, tc := range []struct {
		body, answer string
		calls        []string
	}{
		{`{"add":["passwords"]}`, `{"error":"unknown category"}`, []string{`NormalCategories(["passwords"])`, `NormalCategories([])`}},
		{`{"remove":["passwords"]}`, `{"error":"unknown category"}`, []string{`NormalCategories([])`, `NormalCategories(["passwords"])`}},
		{`{"add":`, `{"error":"unexpected EOF"}`, nil},
	} {
		wantAnswer(t, tc.body, put(tc.body), http.StatusBadRequest, tc.answer)
		wantCalls(t, tc.body, h.take(), append(slices.Clone(gate), tc.calls...)...)
	}
	big := `{"add":["` + strings.Repeat("x", 1<<16) + `"]}`
	if w := put(big); w.Code != http.StatusBadRequest {
		t.Fatalf("a body past 64 KiB: %d %s", w.Code, w.Body)
	}
	wantCalls(t, "a body past 64 KiB", h.take(), gate...)
	wantAnswer(t, "the track's own", put(`{"add":["finance"],"remove":["Health"]}`), http.StatusConflict,
		`{"error":"a track's own categories cannot be taken away"}`)
	wantCalls(t, "the track's own", h.take(), append(slices.Clone(gate), `NormalCategories(["finance"])`, `NormalCategories(["Health"])`,
		`ConversationSpace("slee-1")`, `TrackFloor("health")`)...)

	change := append(slices.Clone(gate), `NormalCategories(["Finance" "health"])`, `NormalCategories(["Legal_ID"])`,
		`ConversationSpace("slee-1")`, `TrackFloor("health")`, "Store()")
	wantAnswer(t, "a change", put(`{"add":["Finance","health"],"remove":["Legal_ID"]}`), http.StatusOK,
		`{"categories":["finance","health"],"floor":["health"],"removed":[]}`)
	wantCalls(t, "a change", h.take(), append(slices.Clone(change),
		`AddInfoCategories("conversation", "slee-1", ["finance" "health"], "user", "")`,
		`RemoveInfoCategories("conversation", "slee-1", ["legal_id"])`,
		`ConversationSpace("slee-1")`, `TrackFloor("health")`, "Store()", `InfoCategories("conversation", ["slee-1"])`,
		`NormalCategories(["health" "finance"])`, `NormalCategories([])`)...)

	cats.rmErr = errors.New("rm failed")
	wantAnswer(t, "a failed removal", put(`{"add":["Finance","health"],"remove":["Legal_ID"]}`), http.StatusInternalServerError, `{"error":"rm failed"}`)
	wantCalls(t, "a failed removal", h.take(), append(slices.Clone(change),
		`AddInfoCategories("conversation", "slee-1", ["finance" "health"], "user", "")`,
		`RemoveInfoCategories("conversation", "slee-1", ["legal_id"])`)...)
	cats.addErr = errors.New("add failed")
	wantAnswer(t, "a failed addition", put(`{"add":["Finance","health"],"remove":["Legal_ID"]}`), http.StatusInternalServerError, `{"error":"add failed"}`)
	wantCalls(t, "a failed addition", h.take(), append(slices.Clone(change),
		`AddInfoCategories("conversation", "slee-1", ["finance" "health"], "user", "")`)...)
	cats.addErr, cats.rmErr, cats.readErr = nil, nil, errors.New("read failed")
	wantAnswer(t, "a failed read after", put(`{"add":["Finance","health"],"remove":["Legal_ID"]}`), http.StatusInternalServerError, `{"error":"read failed"}`)
	wantCalls(t, "a failed read after", h.take(), append(slices.Clone(change),
		`AddInfoCategories("conversation", "slee-1", ["finance" "health"], "user", "")`,
		`RemoveInfoCategories("conversation", "slee-1", ["legal_id"])`,
		`ConversationSpace("slee-1")`, `TrackFloor("health")`, "Store()", `InfoCategories("conversation", ["slee-1"])`)...)

	h.store = onlyTrust{trustStore: &trustStore{h: h}}
	wantAnswer(t, "no category store", put(`{"add":["Finance","health"],"remove":["Legal_ID"]}`), http.StatusServiceUnavailable,
		`{"error":"category store unavailable"}`)
	wantCalls(t, "no category store", h.take(), change...)
}
