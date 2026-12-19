package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/rpc"
)

// kernelRoutes are a test registry's ports: the patterns installed, in order, and nothing else.
type kernelRoutes struct{ routes []string }

func (p *kernelRoutes) Install(r seam.Route) { r.Accept(p) }
func (p *kernelRoutes) VisitRoute(pattern string, _ http.HandlerFunc) {
	p.routes = append(p.routes, pattern)
}
func (p *kernelRoutes) Full(*http.Request) bool                 { return true }
func (p *kernelRoutes) Write(http.ResponseWriter, error, error) {}
func (p *kernelRoutes) Report(*http.Request, defect.Defect)     {}

// The component's own routes go through the kernel, each one the hub relays, and each only once. The route families
// the Host registers for the assistant (the recording module's and the task lessons') stay the assistant's and are
// not among them.
func TestModuleRegistersItsRoutesThroughTheKernel(t *testing.T) {
	f := newFakeHub()
	c := New(f, Options{Dir: t.TempDir()})
	t.Cleanup(c.End)
	p := &kernelRoutes{}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(NewModule(c))
	reg.Seal()

	if len(p.routes) == 0 {
		t.Fatal("the knowledge base registered no route through the kernel")
	}
	for _, pattern := range p.routes {
		if !slices.Contains(assistantwire.Routes, pattern) && !slices.Contains(assistantwire.InboxRoutes, pattern) {
			t.Errorf("%q is no route the hub relays", pattern)
		}
		if !strings.Contains(pattern, "/kb") && !strings.Contains(pattern, "/recordings/") {
			t.Errorf("%q is not one of the knowledge base's own routes", pattern)
		}
	}
	sorted := slices.Clone(p.routes)
	slices.Sort(sorted)
	if once := slices.Compact(sorted); len(once) != len(p.routes) {
		t.Errorf("a route is registered twice: %v", p.routes)
	}
}

// A component reaches no kernel before the assistant registered its Module, and registers through only one.
func TestModuleRegistersOnce(t *testing.T) {
	f := newFakeHub()
	c := New(f, Options{Dir: t.TempDir()})
	t.Cleanup(c.End)
	raises(t, "registered its Module", func() { c.route("GET /api/v1/kb-trash", func(http.ResponseWriter, *http.Request) {}) })

	p := &kernelRoutes{}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(NewModule(c))
	second := seam.NewRegistry(p, p, p, p)
	raises(t, "through a kernel already", func() { second.Register(NewModule(c)) })
	raises(t, "the component is nil", func() { NewModule(nil) })
}

// The knowledge base's archive and history-import loops are registered by name, and a loop name is taken once in the
// whole registry: another module's loop of either name is refused.
func TestModuleRegistersItsLoopsByName(t *testing.T) {
	f := newFakeHub()
	c := New(f, Options{Dir: t.TempDir()})
	t.Cleanup(c.End)
	p := &kernelRoutes{}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(NewModule(c))
	for _, name := range []string{"knowledge-archive", "knowledge-history"} {
		raises(t, `loop "`+name+`" is registered twice, by "knowledge" and "other-`+name+`"`, func() {
			reg.Register(otherLoop(name))
		})
	}
}

// otherLoop is a module with one loop, named as the string; the module is "other-" and that name.
type otherLoop string

func (o otherLoop) Name() seam.ModuleName { return seam.NewModuleName("other-" + string(o)) }
func (o otherLoop) Register(k seam.Kernel) {
	k.Loop(seam.NewLoopName(string(o)), func(context.Context) {})
}

// kernelComponent is the knowledge base on f in a directory of its own, on with the hub's default kb settings, and the
// sealed registry it registered through: the assistant's New, with the kernel at hand.
func kernelComponent(t *testing.T, f *fakeHub) (*Component, *seam.Registry) {
	t.Helper()
	f.SetStore(&platformtest.MemStore{})
	f.mu.Lock()
	f.hello.KB = &assistantwire.KBSettings{}
	f.logf = testLogf(t)
	f.mu.Unlock()
	c := New(f, Options{Dir: t.TempDir()})
	t.Cleanup(c.End)
	reg := seam.NewRegistry(f, f, f, f)
	reg.Register(NewModule(c))
	reg.Seal()
	return c, reg
}

// kbMethods are the bus methods assistantwire lists as the knowledge base's module's.
func kbMethods(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range assistantwire.ModuleMethods() {
		if strings.HasPrefix(m, "kb.") {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatal("assistantwire lists no kb.* method as a module's")
	}
	return out
}

// sameAnswer fails unless the kernel's answer to a call (reply, err) is the one Request gives (out, oerr): the same
// error, its code and message, or the same reply once both are read back as JSON.
func sameAnswer(t *testing.T, call string, reply json.RawMessage, err error, out any, oerr error) {
	t.Helper()
	if (err == nil) != (oerr == nil) {
		t.Errorf("%s: the kernel answers %s, %v; Request %v, %v", call, reply, err, out, oerr)
		return
	}
	if err != nil {
		var a, b *rpc.Error
		if errors.As(err, &a) != errors.As(oerr, &b) || err.Error() != oerr.Error() ||
			a != nil && (a.Code != b.Code || string(a.Data) != string(b.Data)) {
			t.Errorf("%s: the kernel's error %#v, Request's %#v", call, err, oerr)
		}
		return
	}
	want, merr := rpc.Marshal(out)
	if merr != nil {
		t.Fatalf("%s: %v", call, merr)
	}
	var got, wanted any
	if json.Unmarshal(reply, &got) != nil || json.Unmarshal(want, &wanted) != nil || !reflect.DeepEqual(got, wanted) {
		t.Errorf("%s: the kernel replies %s, Request %s", call, reply, want)
	}
}

// The hub's kb.* calls come through the kernel, each answered as Request answers it: every method assistantwire lists
// as the module's is registered, decodes as strictly (DecodeParams refuses an unknown field, more than one object and
// what is no object; the others decode as encoding/json does) and answers the same errors and replies, also while the
// knowledge base is read-only (kb.update refuses before it reads its params).
func TestModuleAnswersTheHubsCallsAsRequestDoes(t *testing.T) {
	ctx := context.Background()
	params := []string{``, `null`, `[]`, `"x"`, `{}`, `{} {}`, `{"from_a_newer_peer":1}`, `{"kind":"nope"}`,
		`{"limit":-1}`, `{"query":"example"}`, `{"chat_id":"example"}`, `{"since":"2026-01-02T00:00:00Z"}`,
		`{"id":"example","day":"2026-01-02"}`, `{"extension":"feed","params":{}}`, `{"kind":"projects","id":"example"}`}
	for _, readOnly := range []bool{false, true} {
		f := newFakeHub()
		c, reg := kernelComponent(t, f)
		f.mu.Lock()
		f.hello.KB.ReadOnly = readOnly
		f.mu.Unlock()
		for _, m := range kbMethods(t) {
			if _, ok, _ := c.Request(ctx, m, json.RawMessage(`[]`)); !ok {
				t.Errorf("Request does not answer %s, which assistantwire lists as the knowledge base's", m)
			}
			for _, p := range params {
				if m == assistantwire.MethodKBForget && p != `` && p != `[]` && p != `{} {}` {
					continue // it deletes: the second call would find less
				}
				reply, ok, err := reg.Answer(ctx, m, json.RawMessage(p))
				if !ok {
					t.Errorf("the kernel does not answer %s", m)
					break
				}
				out, _, oerr := c.Request(ctx, m, json.RawMessage(p))
				sameAnswer(t, m+" "+p, reply, err, out, oerr)
			}
		}
		if _, err := c.Get(ctx); err != nil {
			t.Fatalf("read-only %v: the knowledge base did not open: %v", readOnly, err)
		}
	}
	f := newFakeHub()
	_, reg := kernelComponent(t, f)
	var bad *rpc.Error
	if _, _, err := reg.Answer(ctx, assistantwire.MethodKBList, json.RawMessage(`{"from_a_newer_peer":1}`)); !errors.As(err, &bad) ||
		!strings.Contains(bad.Message, "unknown field") {
		t.Errorf("kb.list with a field it lacks: %v, want DecodeParams's invalid_params", err)
	}
	if _, _, err := reg.Answer(ctx, assistantwire.MethodKBContext, json.RawMessage(`{"chat_id":"example","from_a_newer_peer":1}`)); err != nil {
		t.Errorf("kb.context with a field it lacks: %v, want it decoded as encoding/json does", err)
	}
}

// The hub's kb.* events come through the kernel: a kick has the loop go round soon, and a turn that does not decode is
// the error BusHub.event logs.
func TestModuleTakesTheHubsEvents(t *testing.T) {
	ctx := context.Background()
	c, reg := kernelComponent(t, newFakeHub())
	if ok, err := reg.Event(ctx, assistantwire.EventKBKick, nil); !ok || err != nil || len(c.kb.kick) == 0 {
		t.Errorf("kb.kick: %v, %v, kicked %v; want the loop kicked", ok, err, len(c.kb.kick) > 0)
	}
	ok, err := reg.Event(ctx, assistantwire.EventKBAgentTurn, json.RawMessage(`[]`))
	_, oerr := c.Event(ctx, assistantwire.EventKBAgentTurn, json.RawMessage(`[]`))
	if !ok || err == nil || oerr == nil || err.Error() != oerr.Error() {
		t.Errorf("kb.agent_turn that does not decode: %v, %v; want Event's error %v", ok, err, oerr)
	}
	for _, e := range assistantwire.ModuleEvents() {
		if ok, _ := reg.Event(ctx, e, json.RawMessage(`{}`)); strings.HasPrefix(e, "kb.") && !ok {
			t.Errorf("the kernel does not take %s, which assistantwire lists as the knowledge base's", e)
		}
	}
}

// The hooks the assistant ran for the knowledge base itself come through the kernel: a kept hello files the agents'
// turns that waited for the hub's kb settings, and once the service stops the knowledge base no longer opens.
func TestModuleHooksFileWaitingTurnsAndEndTheKnowledgeBase(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	c, reg := kernelComponent(t, f)
	f.mu.Lock()
	settings := f.hello.KB
	f.hello.KB = nil // no word from the hub yet
	f.mu.Unlock()
	if _, err := c.Get(ctx); !errors.Is(err, ErrKBNotOpen) {
		t.Fatalf("before the hub's kb settings: %v, want ErrKBNotOpen", err)
	}
	c.kb.mu.Lock()
	c.kb.waiting = []assistantwire.KBAgentTurn{{MachineID: "mac", SessionID: "s1", Line: "done"}}
	c.kb.mu.Unlock()
	f.mu.Lock()
	f.hello.KB = settings
	f.mu.Unlock()
	reg.Helloed(ctx)
	if c.Waiting() {
		t.Error("a kept hello left the waiting turns unfiled")
	}
	reg.Stopped()
	c.Close()
	if _, err := c.Get(ctx); !errors.Is(err, ErrKBNotOpen) {
		t.Errorf("after the service stopped: %v, want ErrKBNotOpen", err)
	}
}

// raises runs f and fails unless it raised a defect whose message says want.
func raises(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		t.Helper()
		d, isDefect := recover().(defect.Defect)
		switch {
		case !isDefect:
			t.Errorf("want a defect.Defect containing %q, got none", want)
		case !strings.Contains(d.Error(), want):
			t.Errorf("defect %q does not say %q", d.Error(), want)
		}
	}()
	f()
}
