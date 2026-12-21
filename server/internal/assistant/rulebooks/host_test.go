package rulebooks

import (
	"context"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fakeHost is the component's Host in its tests: the platform's fake, the settings a test gives it, and no node,
// leader, direction or hub behind it.
type fakeHost struct {
	*platformtest.FakeBase
	installed bool
	rulebooks []assistantwire.RulebookConfig
	factbooks []assistantwire.FactbookConfig
}

func (fakeHost) NodeCall(context.Context, string, string, any, any) error {
	return assistantwire.ErrNoDevice
}

func (fakeHost) Running() bool { return false }

func (h fakeHost) StoreInstalled() bool { return h.installed }

func (h fakeHost) SavedRulebooks(context.Context) []assistantwire.RulebookConfig { return h.rulebooks }

func (h fakeHost) SavedFactbooks(context.Context) []assistantwire.FactbookConfig { return h.factbooks }

func (fakeHost) SaveRulebooks(context.Context, []assistantwire.RulebookConfig) error { return nil }

func (fakeHost) SaveFactbooks(context.Context, []assistantwire.FactbookConfig) error { return nil }

func (fakeHost) SettingsChanged(context.Context) {}

func (fakeHost) OwnMachine(context.Context) string { return "" }

func (fakeHost) MainConversation(context.Context) string { return "" }

func (fakeHost) OwnerReader(context.Context, string, string) bool { return true }

func (fakeHost) IsLeader(context.Context, string) bool { return false }

func (fakeHost) DirectionProject(context.Context, string) (string, bool) { return "", false }

func (fakeHost) EntriesReadAccess(string) (bool, bool) { return false, false }

func (fakeHost) EntriesChanged(assistantwire.AssistantEntriesChanged) error { return nil }

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package"). It reads the
// rulebooks the owner set up only once a store is installed, and only the valid ones, in the order saved.
func TestNewTakesNoService(t *testing.T) {
	ctx := context.Background()
	h := fakeHost{FakeBase: platformtest.NewBase(t), rulebooks: []assistantwire.RulebookConfig{
		exampleRulebook(), {Slug: "../not-a-slug", Title: "x"}, {Slug: "second-book", Title: "Second"}}}
	c := New(h)
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	if got := c.LoadRulebooks(ctx); got == nil || len(got) != 0 {
		t.Fatalf("rulebooks without a store: %+v", got)
	}
	h.installed = true
	c = New(h)
	var slugs []string
	for _, b := range c.LoadRulebooks(ctx) {
		slugs = append(slugs, b.Slug)
	}
	if !slices.Equal(slugs, []string{"example-book", "second-book"}) {
		t.Fatalf("rulebooks %v", slugs)
	}
}
