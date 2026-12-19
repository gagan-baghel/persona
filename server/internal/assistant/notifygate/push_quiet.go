package notifygate

import (
	"context"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The hub's low-distraction mode, as the assistant honours it (docs/server/server.md "Push grading"). The hub filters
// the phone pushes by level; what never was a hub push is the assistant's to hold back: with the switch on, an
// escalated card pushes only when what it asks is the owner's alone (the root's escalateLevel), a card parked with its
// supervisor emits only an internal reminder (the root's ask_route.go quietRemind), and conclusions, "Please verify"
// asks and leader progress reach the owner through the briefing and the board instead of a card (the root's
// quietHoldsAsk, and LeaderReportLevel). With the switch off, everything is as before. Either way no agent card climbs
// to the owner on its own (the root's askTick): that is the supervisor's, switch or not.

// Quiet overrides the hub's answer in tests. The root keeps it on its Service (service.go's pushQuiet) and hands it
// to New; its zero value overrides nothing.
type Quiet struct {
	mu sync.Mutex
	// force, when set, answers instead of the hub's hello (tests).
	force *bool
}

// QuietModeOn says whether the hub's push tiering switch is on, as its hello last said (Hello.QuietPush; the hub sends
// manager.updated when the switch changes). The manager never reads the hub's settings itself (db/settings.go: each
// side has its own), and an older hub that does not send it is off.
func (c *Component) QuietModeOn(ctx context.Context) bool {
	b := c.quiet
	b.mu.Lock()
	force := b.force
	b.mu.Unlock()
	if force != nil {
		return *force
	}
	// An attention mode other than normal counts as the switch on, whatever the switch says (attentionmode).
	return c.host.Hello(ctx).QuietPush || c.host.AttentionNow(ctx).Active()
}

// LeaderReportLevel is the push level a leader report carries to the extensions in low-distraction mode: progress and a goal
// reached are P1 (the briefing's and the work log's, no alert); a decision P0; stuck P1. "" with low-distraction mode off: the
// extensions do as before.
func (c *Component) LeaderReportLevel(ctx context.Context, kind string) string {
	if !c.QuietModeOn(ctx) {
		return ""
	}
	if kind == assistantwire.LeaderDecision {
		return assistantwire.LevelP0
	}
	return assistantwire.LevelP1
}
