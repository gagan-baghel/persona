package turnchanges_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/turnchanges"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

const path = "/api/v1/agents/turn-changes/settings"

// ports are the kernel's ports as package assistant gives them, on a mux of the test's own.
type ports struct {
	mux    *http.ServeMux
	full   bool
	bodies int
}

func (p *ports) Install(r seam.Route) { r.Accept(p) }
func (p *ports) VisitRoute(pattern string, serve http.HandlerFunc) {
	p.mux.HandleFunc(pattern, serve)
}
func (p *ports) Full(*http.Request) bool { return p.full }
func (p *ports) Write(w http.ResponseWriter, _, bad error) {
	p.bodies++
	http.Error(w, bad.Error(), http.StatusBadRequest)
}
func (p *ports) Report(*http.Request, defect.Defect) {}

// onceStore is the MemStore with the database's write-if-never-written, as db.DB has it.
type onceStore struct{ *platformtest.MemStore }

func (s onceStore) PutSettingIfUnset(ctx context.Context, key string, v any) error {
	if _, found := s.Raw(key); found {
		return nil
	}
	return s.PutSetting(ctx, key, v)
}

type answer struct {
	Shown      *bool `json:"shown"`
	Configured *bool `json:"configured"`
	CanWrite   *bool `json:"can_write"`
}

// served is the module registered on a full device's mux over base.
func served(t *testing.T, base *platformtest.FakeBase) *ports {
	t.Helper()
	p := &ports{mux: http.NewServeMux(), full: true}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(turnchanges.NewModule(base))
	reg.Seal()
	return p
}

func call(t *testing.T, p *ports, method, body string) (int, answer) {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	p.mux.ServeHTTP(w, r)
	var a answer
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("%s %s: %v in %s", method, body, err, w.Body)
		}
		if a.Shown == nil || a.Configured == nil || a.CanWrite == nil {
			t.Fatalf("%s %s: every field is sent, got %s", method, body, w.Body)
		}
	}
	return w.Code, a
}

func want(t *testing.T, a answer, shown, configured, canWrite bool) {
	t.Helper()
	if *a.Shown != shown || *a.Configured != configured || *a.CanWrite != canWrite {
		t.Errorf("got shown=%v configured=%v can_write=%v, want %v %v %v", *a.Shown, *a.Configured, *a.CanWrite, shown,
			configured, canWrite)
	}
}

func TestTheRoutesAreTheOnesTheHubRelays(t *testing.T) {
	for _, r := range []string{assistantwire.RouteTurnChangesGet, assistantwire.RouteTurnChangesPut} {
		if !strings.HasSuffix(r, " "+path) {
			t.Errorf("%q is not on %s", r, path)
		}
	}
}

func TestOffUntilTheOwnerChooses(t *testing.T) {
	base := platformtest.NewBase(t)
	p := served(t, base)
	code, a := call(t, p, http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET: %d", code)
	}
	want(t, a, false, false, true)
	p.full = false
	_, a = call(t, p, http.MethodGet, "")
	want(t, a, false, false, false)
	if n := base.MemStore().Puts(); n != 0 {
		t.Errorf("a read wrote %d settings", n)
	}
}

func TestASaveIsEveryDevices(t *testing.T) {
	base := platformtest.NewBase(t)
	p := served(t, base)
	code, a := call(t, p, http.MethodPut, `{"shown":true}`)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	want(t, a, true, true, true)
	if raw, _ := base.MemStore().Raw("agents.turn_changes"); string(raw) != "true" {
		t.Errorf("stored %s, want true", raw)
	}
	p.full = false // another device, one that may only read, sees it too
	_, a = call(t, p, http.MethodGet, "")
	want(t, a, true, true, false)

	p.full = true
	_, a = call(t, p, http.MethodPut, `{"shown":false}`)
	want(t, a, false, true, true)
}

func TestOnlyAFullDeviceMayChangeIt(t *testing.T) {
	base := platformtest.NewBase(t)
	p := served(t, base)
	p.full = false
	if code, _ := call(t, p, http.MethodPut, `{"shown":true}`); code != http.StatusForbidden {
		t.Errorf("PUT from a read-only device: %d, want 403", code)
	}
	if n := base.MemStore().Puts(); n != 0 {
		t.Errorf("a refused PUT wrote %d settings", n)
	}
}

func TestABodyWithoutShownIsRefused(t *testing.T) {
	base := platformtest.NewBase(t)
	p := served(t, base)
	for _, body := range []string{`{}`, `{"only_if_unset":true}`, `{"shown":"yes"}`, `not json`} {
		if code, _ := call(t, p, http.MethodPut, body); code != http.StatusBadRequest {
			t.Errorf("PUT %s: %d, want 400", body, code)
		}
	}
	if p.bodies != 4 || base.MemStore().Puts() != 0 {
		t.Errorf("%d bodies answered by the kernel, %d settings written; want 4 and 0", p.bodies, base.MemStore().Puts())
	}
}

// A browser carries over the choice it kept before the hub had one, but never over one someone already made.
func TestOnlyIfUnsetKeepsAChoiceMade(t *testing.T) {
	base := platformtest.NewBase(t)
	base.SetStore(onceStore{base.MemStore()})
	p := served(t, base)
	_, a := call(t, p, http.MethodPut, `{"shown":true,"only_if_unset":true}`)
	want(t, a, true, true, true)

	base = platformtest.NewBase(t)
	mem := base.MemStore()
	base.SetStore(onceStore{mem})
	p = served(t, base)
	call(t, p, http.MethodPut, `{"shown":false}`)
	_, a = call(t, p, http.MethodPut, `{"shown":true,"only_if_unset":true}`)
	want(t, a, false, true, true) // what is kept now, another device's choice
	if raw, _ := mem.Raw("agents.turn_changes"); string(raw) != "false" {
		t.Errorf("stored %s, want false", raw)
	}
}

func TestOnlyIfUnsetNeedsAStoreThatCanDoIt(t *testing.T) {
	base := platformtest.NewBase(t) // the bare MemStore has no PutSettingIfUnset
	p := served(t, base)
	if code, _ := call(t, p, http.MethodPut, `{"shown":true,"only_if_unset":true}`); code != http.StatusServiceUnavailable {
		t.Errorf("PUT only_if_unset: %d, want 503", code)
	}
	if base.MemStore().Puts() != 0 {
		t.Error("it wrote the setting anyway")
	}
}

func TestWithoutADatabaseItSaysSo(t *testing.T) {
	base := platformtest.NewBase(t)
	base.SetStore(nil)
	p := served(t, base)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if code, _ := call(t, p, method, `{"shown":true}`); code != http.StatusServiceUnavailable {
			t.Errorf("%s without a store: %d, want 503", method, code)
		}
	}
}

func TestAStoreFailureIsNotAnAnswer(t *testing.T) {
	base := platformtest.NewBase(t)
	p := served(t, base)
	base.MemStore().FailSettings(errors.New("down"))
	if code, _ := call(t, p, http.MethodGet, ""); code != http.StatusServiceUnavailable {
		t.Errorf("GET on a failing store: %d, want 503", code)
	}
	base = platformtest.NewBase(t)
	p = served(t, base)
	base.MemStore().FailPuts(errors.New("down"))
	if code, _ := call(t, p, http.MethodPut, `{"shown":true}`); code != http.StatusServiceUnavailable {
		t.Errorf("PUT on a failing store: %d, want 503", code)
	}
}

func TestAModuleComesFromNewModule(t *testing.T) {
	raised(t, "turnchanges.NewModule: the base is nil", func() { turnchanges.NewModule(nil) })
	raised(t, "turnchanges.Module.Register: a Module comes from NewModule", func() {
		p := &ports{mux: http.NewServeMux()}
		seam.NewRegistry(p, p, p, p).Register(turnchanges.Module{})
	})
}

func raised(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		if d, ok := recover().(defect.Defect); !ok || !strings.Contains(d.Error(), want) {
			t.Errorf("want a defect saying %q, got %v", want, d)
		}
	}()
	f()
}
