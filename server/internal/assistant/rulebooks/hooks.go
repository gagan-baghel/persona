package rulebooks

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The rulebooks' test hooks (#7891): what only the root's view tests (rulebook_materialize_test.go) and its factbooks
// settings test (rulebooks_test.go) take of the component, because they still run the rulebooks through the whole
// Service and its devices. Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The names are the component's own: a hook production
// code could name by accident can never be deleted.

// Why a view is pushed, as the root's view tests send and read it.
const (
	ViewChange    = rulebookViewChange
	ViewExpiry    = rulebookViewExpiry
	ViewReconnect = rulebookViewReconnect
)

// FactbookConfigs are the managed factbooks the owner set up, each valid one in the order saved (loadFactbooks).
func (c *Component) FactbookConfigs(ctx context.Context) []assistantwire.FactbookConfig {
	return c.loadFactbooks(ctx)
}

// SendView renders cfg from entries at now and has its computer write it, as a push does (sendRulebookView).
func (c *Component) SendView(ctx context.Context, cfg assistantwire.RulebookConfig, entries []proto.AssistantEntry, now time.Time, reason string, force bool) {
	c.sendRulebookView(ctx, cfg, entries, now, reason, force)
}

// MarkViewChanged schedules a push of rulebook slug's view, as a write does (rulebookViewChanged).
func (c *Component) MarkViewChanged(slug string) { c.rulebookViewChanged(slug) }

// ViewPending says whether rulebook slug's view waits for machine to connect again.
func (c *Component) ViewPending(machine, slug string) bool {
	c.views.mu.Lock()
	defer c.views.mu.Unlock()
	_, ok := c.views.pending[machine][slug]
	return ok
}

// UseViewPush has push take the views' pushes instead of the computers.
func (c *Component) UseViewPush(push func(ctx context.Context, slug, reason string, force bool)) {
	c.views.mu.Lock()
	defer c.views.mu.Unlock()
	c.views.push = push
}

// UseViewDebounce sets how long after a rulebook's last change its view is pushed, until the returned func puts the
// product's value back.
func UseViewDebounce(d time.Duration) (restore func()) {
	old := rulebookViewDebounce
	rulebookViewDebounce = d
	return func() { rulebookViewDebounce = old }
}
