package sample

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// fakeHost is the component's Host in its tests: the platform's fake, and the answers the Host asks of the other parts
// of the assistant, which this struct gains as the Host does.
type fakeHost struct {
	*platformtest.FakeBase
}

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package"). A test of what
// the component keeps or decides goes beside this one, on the same fake.
func TestNewTakesNoService(t *testing.T) {
	c := New(fakeHost{platformtest.NewBase(t)})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
}
