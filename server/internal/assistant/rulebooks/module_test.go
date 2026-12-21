package rulebooks

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/proto"
)

// modulePorts are a test registry's ports; tool and loop registration use none of them.
type modulePorts struct{}

func (modulePorts) Install(seam.Route)                      {}
func (modulePorts) Full(*http.Request) bool                 { return true }
func (modulePorts) Write(http.ResponseWriter, error, error) {}
func (modulePorts) Report(*http.Request, defect.Defect)     {}

// moduleCallerHost wraps fakeHost and records the identity ToolRead asks OwnerReader with.
type moduleCallerHost struct {
	fakeHost
	gotMachine, gotSession string
	allow                  bool
}

func (h *moduleCallerHost) OwnerReader(_ context.Context, machine, session string) bool {
	h.gotMachine, h.gotSession = machine, session
	return h.allow
}

func newModuleRegistry(c *Component) *seam.Registry {
	p := modulePorts{}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(NewModule(c))
	return reg
}

// The module answers rulebook_read with the caller identity the root tagged on the context, so the owner check
// sees exactly the machine and conversation the central dispatch used to pass as arguments. A context without the
// carrier (a hub-internal call) yields empty identity, as the old direct call's zero arguments did.
func TestModuleReadPassesCallerIdentity(t *testing.T) {
	base := platformtest.NewBase(t)
	h := &moduleCallerHost{fakeHost: fakeHost{FakeBase: base}, allow: false}
	c := New(h)
	reg := newModuleRegistry(c)
	reg.Seal()

	ctx := platform.WithToolCaller(context.Background(), "box", "main-example")
	out, ok, err := reg.RunTool(ctx, ReadToolName, nil)
	if ok == false {
		t.Fatal("rulebook_read was not registered")
	}
	if err == nil || !strings.Contains(err.Error(), "only available in the owner's assistant conversations") {
		t.Fatalf("want the owner-refusal error, got out=%q err=%v", out, err)
	}
	if h.gotMachine != "box" || h.gotSession != "main-example" {
		t.Fatalf("OwnerReader got %q/%q, want box/main-example", h.gotMachine, h.gotSession)
	}

	// A hub-internal dispatch carries no model-tool caller: empty strings, still refused by the owner check.
	_, _, err = reg.RunTool(context.Background(), ReadToolName, nil)
	if err == nil {
		t.Fatal("an untagged call must still be owner-checked")
	}
	if h.gotMachine != "" || h.gotSession != "" {
		t.Fatalf("untagged call passed %q/%q, want empty identity", h.gotMachine, h.gotSession)
	}
}

// With the owner allowed and a rulebook in the ledger, the registered tool returns the same rendered read the
// central case returned; the adapter only supplies identity and the clock.
func TestModuleReadAnswersTheBook(t *testing.T) {
	base := platformtest.NewBase(t)
	book := exampleRulebook()
	store := leaderStore{
		MemStore: base.MemStore(),
		rules:    map[string][]proto.AssistantEntry{book.Slug: {exampleRule("e-1", "style", "reply.length", 1, "Keep replies short.")}},
		kept:     &leaderKept{},
	}
	base.SetStore(store)
	h := &moduleCallerHost{fakeHost: fakeHost{FakeBase: base, installed: true, rulebooks: []assistantwire.RulebookConfig{book}}, allow: true}
	c := New(h)
	reg := newModuleRegistry(c)
	reg.Seal()

	ctx := platform.WithToolCaller(context.Background(), "box", "main-example")
	out, ok, err := reg.RunTool(ctx, ReadToolName, nil)
	if !ok || err != nil {
		t.Fatalf("RunTool ok=%v err=%v", ok, err)
	}
	if !strings.Contains(out, "- Keep replies short.") {
		t.Fatalf("rendered read missing the rule: %s", out)
	}
	if h.gotMachine != "box" || h.gotSession != "main-example" {
		t.Fatalf("OwnerReader got %q/%q", h.gotMachine, h.gotSession)
	}
}

// The tool and loop names are taken once: a second module registering either is a constructor-time defect naming
// both owners, as the seam's own duplicate tests require.
func TestModuleNamesAreTakenOnce(t *testing.T) {
	c := New(fakeHost{FakeBase: platformtest.NewBase(t)})
	p := modulePorts{}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(NewModule(c))

	raisesModule(t, `rulebook_read" is registered twice, by "rulebooks" and "other-tool"`, func() {
		reg.Register(otherRulebooksTool{})
	})
	raisesModule(t, `loop "rulebook-views" is registered twice, by "rulebooks" and "other-loop"`, func() {
		reg.Register(otherRulebooksLoop{})
	})
}

type otherRulebooksTool struct{}

func (otherRulebooksTool) Name() seam.ModuleName { return seam.NewModuleName("other-tool") }
func (otherRulebooksTool) Register(k seam.Kernel) {
	k.Tool(seam.NewTool(ReadToolName, func(context.Context, json.RawMessage) (string, error) { return "", nil }))
}

type otherRulebooksLoop struct{}

func (otherRulebooksLoop) Name() seam.ModuleName { return seam.NewModuleName("other-loop") }
func (otherRulebooksLoop) Register(k seam.Kernel) {
	k.Loop(seam.NewLoopName("rulebook-views"), func(context.Context) {})
}

func raisesModule(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		d, ok := recover().(defect.Defect)
		if !ok {
			t.Fatalf("want a defect.Defect containing %q, got none", want)
		}
		if !strings.Contains(d.Error(), want) {
			t.Fatalf("defect %q does not say %q", d.Error(), want)
		}
	}()
	f()
}

// The registered rulebook-views loop runs an immediate check through StartLoops: a materialized book's push hook
// is signalled. The tick is shortened only for the test and restored afterwards.
func TestModuleRegistersAndRunsTheViewLoop(t *testing.T) {
	old := rulebookViewCheckEvery
	rulebookViewCheckEvery = 10 * time.Millisecond
	t.Cleanup(func() { rulebookViewCheckEvery = old })

	book := exampleRulebook()
	book.Materialize = assistantwire.RulebookMaterialize{Enabled: true, MachineID: "box", TargetSlug: "example-view"}
	h := fakeHost{FakeBase: platformtest.NewBase(t), installed: true, rulebooks: []assistantwire.RulebookConfig{book}}
	c := New(h)
	rounds := make(chan struct{}, 16)
	c.UseViewPush(func(context.Context, string, string, bool) {
		select {
		case rounds <- struct{}{}:
		default:
		}
	})

	reg := newModuleRegistry(c)
	reg.Seal()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg.StartLoops(ctx)

	select {
	case <-rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("the registered rulebook-views loop did not run its immediate check in time")
	}
}

// Component.ViewLoop exits when its context is canceled, rather than leaving the registered goroutine running.
func TestViewLoopStopsOnContextCancel(t *testing.T) {
	old := rulebookViewCheckEvery
	rulebookViewCheckEvery = time.Hour // the first check is immediate; cancellation must not wait for the tick
	t.Cleanup(func() { rulebookViewCheckEvery = old })

	c := New(fakeHost{FakeBase: platformtest.NewBase(t)})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.ViewLoop(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ViewLoop did not return after context cancellation")
	}
}
