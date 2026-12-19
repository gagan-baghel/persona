package attentionmode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fakeHost is the attention mode's Host for its own tests: a mux, an optional store, the spaces of the conversations
// it knows, its machine and the tracks it knows. It records every publish, every space it was asked for and every
// line it logs.
type fakeHost struct {
	mux     *http.ServeMux
	store   platform.Store
	machine string
	spaces  map[string]string
	tracks  map[string]bool

	mu        sync.Mutex
	published int
	asked     []string
	logs      []string
	publishes chan struct{}
}

func newFakeHost(st platform.Store) *fakeHost {
	return &fakeHost{mux: http.NewServeMux(), store: st, machine: "hubmac", spaces: map[string]string{},
		tracks: map[string]bool{"qa-plain": true}, publishes: make(chan struct{}, 16)}
}

func (h *fakeHost) Handle(pattern string, fn http.HandlerFunc) { h.mux.HandleFunc(pattern, fn) }

func (h *fakeHost) Store() platform.Store { return h.store }

func (h *fakeHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func (h *fakeHost) PublishSoon() {
	h.mu.Lock()
	h.published++
	h.mu.Unlock()
	select {
	case h.publishes <- struct{}{}:
	default:
	}
}

func (h *fakeHost) SelfSpace(_ context.Context, self string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, self)
	space, ok := h.spaces[self]
	return space, ok
}

func (h *fakeHost) SelfMachine(context.Context) string { return h.machine }

func (h *fakeHost) TrackKnown(_ context.Context, slug string) bool {
	return slug == "" || h.tracks[slug]
}

func (h *fakeHost) publishCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.published
}

func (h *fakeHost) spacesAsked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.asked...)
}

// newMode is the attention mode on a fake Host over st (nil: no store), its routes served, reading the clock now.
func newMode(t *testing.T, st platform.Store, now func() time.Time) (*Component, *fakeHost) {
	t.Helper()
	h := newFakeHost(st)
	c := New(h, &Clock{now: now})
	c.Routes()
	return c, h
}

// call calls an attention route as role ("" is full) and decodes the answer.
func call(t *testing.T, h *fakeHost, method, role, body string) (int, map[string]json.RawMessage) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/v1/assistant/attention", strings.NewReader(body))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	h.mux.ServeHTTP(w, r)
	var out map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s as %q: %d %s: %v", method, role, w.Code, w.Body.Bytes(), err)
	}
	return w.Code, out
}

func TestNewAttentionValidates(t *testing.T) {
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	known := func(slug string) bool { return slug == "qa-plain" }
	for _, c := range []struct {
		name string
		set  assistantwire.AttentionSet
		ok   bool
	}{
		{"normal needs no minutes", assistantwire.AttentionSet{Mode: "normal"}, true},
		{"unknown mode", assistantwire.AttentionSet{Mode: "focus", Minutes: 30}, false},
		{"empty mode", assistantwire.AttentionSet{Minutes: 30}, false},
		{"a mode needs a time limit", assistantwire.AttentionSet{Mode: "quiet"}, false},
		{"a minute at least", assistantwire.AttentionSet{Mode: "fragment", Minutes: 0}, false},
		{"a day at most", assistantwire.AttentionSet{Mode: "quiet", Minutes: 24*60 + 1}, false},
		{"a whole day", assistantwire.AttentionSet{Mode: "quiet", Minutes: 24 * 60}, true},
		{"negative minutes", assistantwire.AttentionSet{Mode: "immersive", Minutes: -5}, false},
		{"a known track in focus", assistantwire.AttentionSet{Mode: "immersive", Minutes: 30, Focus: &assistantwire.AttentionFocus{Track: "qa-plain"}}, true},
		{"an unknown track in focus", assistantwire.AttentionSet{Mode: "immersive", Minutes: 30, Focus: &assistantwire.AttentionFocus{Track: "qa-gone"}}, false},
		{"a session in focus", assistantwire.AttentionSet{Mode: "immersive", Minutes: 30, Focus: &assistantwire.AttentionFocus{MachineID: "mac", SessionID: "s1"}}, true},
		{"a session id too long", assistantwire.AttentionSet{Mode: "immersive", Minutes: 30, Focus: &assistantwire.AttentionFocus{SessionID: strings.Repeat("x", 201)}}, false},
	} {
		a, ok := newAttention(c.set, assistantwire.AttentionByUser, now, known)
		if ok != c.ok {
			t.Errorf("%s: ok %v, want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if a.SetBy != assistantwire.AttentionByUser || !a.SetAt.Equal(now) {
			t.Errorf("%s: set by %q at %v", c.name, a.SetBy, a.SetAt)
		}
		if a.Mode == assistantwire.AttentionNormal && !a.Until.IsZero() {
			t.Errorf("%s: normal has an end %v", c.name, a.Until)
		}
		if a.Mode != assistantwire.AttentionNormal && !a.Until.Equal(now.Add(time.Duration(c.set.Minutes)*time.Minute)) {
			t.Errorf("%s: ends %v", c.name, a.Until)
		}
	}
	// A focus is immersive mode's only.
	if a, ok := newAttention(assistantwire.AttentionSet{Mode: "quiet", Minutes: 30, Focus: &assistantwire.AttentionFocus{Track: "qa-plain"}},
		assistantwire.AttentionByUser, now, known); !ok || a.Focus != nil {
		t.Errorf("quiet with a focus: %+v %v", a, ok)
	}
}

// A question is in focus when the focus names its task's track, the session that reports, or the task's supervising
// conversation; with no focus, nothing is.
func TestQuestionInFocus(t *testing.T) {
	const supervisor = "lead" // the task's supervising conversation
	cases := []struct {
		name  string
		f     *assistantwire.AttentionFocus
		track string
		want  bool
	}{
		{"no focus", nil, "qa-finance", false},
		{"track", &assistantwire.AttentionFocus{Track: "qa-finance"}, "qa-finance", true},
		{"other track", &assistantwire.AttentionFocus{Track: "qa-plain"}, "qa-finance", false},
		{"reporting session", &assistantwire.AttentionFocus{MachineID: "mac", SessionID: "s1"}, "", true},
		{"reporting session, any machine", &assistantwire.AttentionFocus{SessionID: "s1"}, "", true},
		{"reporting session, other machine", &assistantwire.AttentionFocus{MachineID: "pc", SessionID: "s1"}, "", false},
		{"supervisor", &assistantwire.AttentionFocus{MachineID: "hubmac", SessionID: "lead"}, "", true},
		{"supervisor, other machine", &assistantwire.AttentionFocus{MachineID: "pc", SessionID: "lead"}, "", false},
		{"other session", &assistantwire.AttentionFocus{SessionID: "s9"}, "", false},
	}
	for _, c := range cases {
		if got := questionInFocus(c.f, c.track, "hubmac", supervisor, "mac", "s1"); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A read that began before a write does not cache what it read: the write's mode stays cached.
func TestAttentionStaleReadKeepsTheWrite(t *testing.T) {
	var c Clock
	c.mu.Lock()
	gen := c.gen // a read begins
	c.gen++      // putAttention writes quiet and caches it
	written := assistantwire.Attention{Mode: assistantwire.AttentionQuiet}
	c.cached, c.cachedAt = &written, time.Now()
	c.mu.Unlock()
	c.remember(gen, assistantwire.Attention{Mode: assistantwire.AttentionNormal}) // the read ends with the old value
	if c.cached == nil || c.cached.Mode != assistantwire.AttentionQuiet {
		t.Fatalf("cached %+v, want the write's quiet", c.cached)
	}
	c.remember(c.gen, assistantwire.Attention{Mode: assistantwire.AttentionFragment}) // a read with no write meanwhile
	if c.cached.Mode != assistantwire.AttentionFragment {
		t.Fatalf("cached %+v, want the fresh read", c.cached)
	}
}

// The PUT route stores the mode under its key, reports it in the profile, and its end puts it back to normal by the
// system; GET hides the focus from a client without full access.
func TestRoutesStoreTheModeAndItEnds(t *testing.T) {
	st := &platformtest.MemStore{}
	var mu sync.Mutex
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	c, h := newMode(t, st, func() time.Time { mu.Lock(); defer mu.Unlock(); return now })

	code, out := call(t, h, http.MethodGet, "", "")
	if code != http.StatusOK || string(out["can_write"]) != "true" || string(out["max_minutes"]) != "1440" {
		t.Fatalf("GET before any: %d %v", code, out)
	}
	var modes []string
	if err := json.Unmarshal(out["modes"], &modes); err != nil || strings.Join(modes, ",") != strings.Join(assistantwire.AttentionModes, ",") {
		t.Fatalf("modes %s: %v", out["modes"], err)
	}
	if c.Profile(context.Background()) != nil {
		t.Fatal("a profile mode before any was set")
	}

	code, out = call(t, h, http.MethodPut, "full", `{"mode":"immersive","minutes":30,"focus":{"track":"qa-plain","machine_id":"mac","session_id":"s1"}}`)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d %v", code, out)
	}
	want := assistantwire.Attention{Mode: assistantwire.AttentionImmersive, SetBy: assistantwire.AttentionByUser, SetAt: now,
		Until: now.Add(30 * time.Minute), Focus: &assistantwire.AttentionFocus{Track: "qa-plain", MachineID: "mac", SessionID: "s1"}}
	var stored assistantwire.Attention
	raw, ok := st.Raw("assistant.attention")
	if !ok || json.Unmarshal(raw, &stored) != nil || !sameAttention(stored, want) {
		t.Fatalf("stored %s, want %+v", raw, want)
	}
	if h.publishCount() != 1 {
		t.Fatalf("published %d times, want once", h.publishCount())
	}
	if p := c.Profile(context.Background()); p == nil || !sameAttention(*p, want) {
		t.Fatalf("profile %+v", p)
	}
	code, out = call(t, h, http.MethodGet, "extension", "")
	if got := decode(t, out["attention"]); code != http.StatusOK || got.Mode != assistantwire.AttentionImmersive || got.Focus != nil ||
		string(out["can_write"]) != "false" {
		t.Errorf("extension GET: %d %+v %s", code, got, out["can_write"])
	}

	// Its time runs out: normal in force at once, and normal stored by the system at the next turn of the loop.
	mu.Lock()
	now = now.Add(31 * time.Minute)
	mu.Unlock()
	if got := c.Now(context.Background()); got.Active() || c.Profile(context.Background()) != nil {
		t.Fatalf("after its end: %+v", got)
	}
	if next := c.attentionDue(context.Background()); !next.IsZero() {
		t.Errorf("next end %v", next)
	}
	if got := c.attentionStored(context.Background()); got.Mode != assistantwire.AttentionNormal || got.SetBy != assistantwire.AttentionBySystem || !got.SetAt.Equal(now) {
		t.Errorf("stored after its end: %+v", got)
	}
	if h.publishCount() != 2 {
		t.Errorf("published %d times, want twice", h.publishCount())
	}
}

func TestPutRefusals(t *testing.T) {
	_, h := newMode(t, &platformtest.MemStore{}, nil)
	for _, role := range []string{"extension", "agent", "scoped"} {
		if code, _ := call(t, h, http.MethodPut, role, `{"mode":"quiet","minutes":30}`); code != http.StatusForbidden {
			t.Errorf("%s PUT: %d", role, code)
		}
	}
	for _, body := range []string{`{"mode":"quiet"}`, `{"mode":"immersive","minutes":30,"focus":{"track":"qa-gone"}}`} {
		if code, out := call(t, h, http.MethodPut, "full", body); code != http.StatusBadRequest || string(out["code"]) != `"attention_invalid"` {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if code, _ := call(t, h, http.MethodPut, "full", `{"mode":`); code != http.StatusBadRequest {
		t.Errorf("a broken body: %d", code)
	}
	if code, _ := call(t, h, http.MethodPut, "full", `{"mode":"quiet","minutes":30,"pad":"`+strings.Repeat("x", 4<<10)+`"}`); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over 4 KiB: %d", code)
	}
	if h.publishCount() != 0 {
		t.Errorf("published %d times after refusals", h.publishCount())
	}

	// No store: normal in force, and a PUT is refused as the store's.
	_, none := newMode(t, nil, nil)
	if code, out := call(t, none, http.MethodPut, "full", `{"mode":"quiet","minutes":30}`); code != http.StatusServiceUnavailable || string(out["code"]) != `"attention_store"` {
		t.Errorf("PUT without a store: %d %v", code, out)
	}
}

// A store that cannot be read never turns a mode on, and a mode read once is served from the cache for a while.
func TestModeReadsAreCached(t *testing.T) {
	st := &platformtest.MemStore{}
	c, _ := newMode(t, st, nil)
	if err := c.putAttention(context.Background(), assistantwire.Attention{Mode: assistantwire.AttentionQuiet, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	st.FailSettings(errors.New("down"))
	if got := c.Now(context.Background()); got.Mode != assistantwire.AttentionQuiet {
		t.Fatalf("cached mode %+v, want quiet", got)
	}
	again, _ := newMode(t, st, nil) // a new Clock has nothing cached: it reads the failing store
	if got := again.Now(context.Background()); got.Mode != assistantwire.AttentionNormal {
		t.Fatalf("mode on a failing store %+v, want normal", got)
	}
}

// Immersive mode defers a question unless the focus names the track of the conversation the task came from, the
// reporting session, or the supervising conversation on the assistant's own machine.
func TestDefersQuestionReadsTheTaskThroughTheHost(t *testing.T) {
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	c, h := newMode(t, &platformtest.MemStore{}, func() time.Time { return now })
	h.spaces["origin-a"] = "qa-plain"
	h.spaces["origin-b"] = "qa-other"
	put := func(mode string, f *assistantwire.AttentionFocus) {
		t.Helper()
		if err := c.putAttention(context.Background(), assistantwire.Attention{Mode: mode, Until: now.Add(time.Hour), Focus: f}); err != nil {
			t.Fatal(err)
		}
	}

	put(assistantwire.AttentionQuiet, &assistantwire.AttentionFocus{Track: "qa-plain"})
	if c.DefersQuestion(context.Background(), "origin-b", "lead", "mac", "s1") || len(h.spacesAsked()) != 0 {
		t.Fatalf("quiet mode deferred a question or asked for a space: %v", h.spacesAsked())
	}

	put(assistantwire.AttentionImmersive, &assistantwire.AttentionFocus{Track: "qa-plain"})
	if c.DefersQuestion(context.Background(), "origin-a", "", "mac", "s1") {
		t.Error("a question from the focused track was deferred")
	}
	if !c.DefersQuestion(context.Background(), "origin-b", "", "mac", "s1") {
		t.Error("a question from another track was not deferred")
	}
	if !c.DefersQuestion(context.Background(), "", "", "mac", "s1") {
		t.Error("a question with no origin was not deferred")
	}
	if got := strings.Join(h.spacesAsked(), ","); got != "origin-a,origin-b" {
		t.Errorf("spaces asked for %q, want origin-a,origin-b (none for no origin)", got)
	}

	put(assistantwire.AttentionImmersive, &assistantwire.AttentionFocus{MachineID: "hubmac", SessionID: "lead"})
	if c.DefersQuestion(context.Background(), "", "lead", "mac", "s1") {
		t.Error("a question of the focused supervisor's task was deferred")
	}
	h.machine = "pc"
	if !c.DefersQuestion(context.Background(), "", "lead", "mac", "s1") {
		t.Error("a supervisor on another machine than the assistant's counted as in focus")
	}
}

// An end the store refuses is logged, and the mode it could not end stays stored.
func TestAFailedEndIsLogged(t *testing.T) {
	st := &platformtest.MemStore{}
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	c, h := newMode(t, st, func() time.Time { return now })
	if err := c.putAttention(context.Background(), assistantwire.Attention{Mode: assistantwire.AttentionQuiet, Until: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	st.FailPuts(errors.New("down"))
	if next := c.attentionDue(context.Background()); !next.IsZero() {
		t.Errorf("next end %v", next)
	}
	h.mu.Lock()
	logs := strings.Join(h.logs, "\n")
	h.mu.Unlock()
	if logs != "assistant: attention: back to normal: down" {
		t.Errorf("logged %q", logs)
	}
	if got := c.attentionStored(context.Background()); got.Mode != assistantwire.AttentionQuiet || h.publishCount() != 1 {
		t.Errorf("stored %+v, published %d times, after a failed end", got, h.publishCount())
	}
}

// readSignal is a store that says when a read of a setting has returned.
type readSignal struct {
	*platformtest.MemStore
	read chan struct{}
}

func (r readSignal) Setting(ctx context.Context, key string, out any) (bool, error) {
	found, err := r.MemStore.Setting(ctx, key, out)
	select {
	case r.read <- struct{}{}:
	default:
	}
	return found, err
}

// Loop ends a mode when its time is over and the hub is told: a mode set while it sleeps with none to end wakes it.
// It returns when its context ends.
func TestLoopEndsTheModeOnTime(t *testing.T) {
	st := readSignal{MemStore: &platformtest.MemStore{}, read: make(chan struct{}, 1)}
	c, h := newMode(t, st, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Loop(ctx); close(done) }()
	select {
	case <-st.read: // the loop found no mode: it sleeps until it is woken
	case <-time.After(10 * time.Second):
		t.Fatal("Loop did not read the stored mode")
	}
	if err := c.putAttention(context.Background(), assistantwire.Attention{Mode: assistantwire.AttentionFragment,
		SetBy: assistantwire.AttentionByUser, Until: time.Now().Add(200 * time.Millisecond)}); err != nil {
		t.Fatal(err)
	}
	<-h.publishes // the PUT's
	select {
	case <-h.publishes: // the end's
	case <-time.After(10 * time.Second):
		t.Fatal("the mode did not end")
	}
	if got := c.attentionStored(context.Background()); got.Mode != assistantwire.AttentionNormal || got.SetBy != assistantwire.AttentionBySystem {
		t.Errorf("stored after its end: %+v", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Loop did not return when its context ended")
	}
}

func decode(t *testing.T, raw json.RawMessage) assistantwire.Attention {
	t.Helper()
	var a assistantwire.Attention
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatalf("attention %s: %v", raw, err)
	}
	return a
}

// sameAttention: two modes say the same on the wire, every field of them (their times in UTC).
func sameAttention(a, b assistantwire.Attention) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}
