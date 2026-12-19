package ownerstyle

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package"); its routes
// are the tone adaptation's one.
func TestNewTakesNoService(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(toneHost{FakeBase: base, f: newFakeHub()})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	c.Routes()
	if got, want := base.Patterns(), []string{assistantwire.RouteOutboundAdaptTone}; !slices.Equal(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}
