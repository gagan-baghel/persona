package knowledge

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
)

// What the root package's integration tests still reach inside the knowledge base with: the tests that run it with
// a module only the root's test binary links (the iMessage manager over the bus, kb_imessage_disable_test.go and
// kb_archive_recovery_test.go; the recording module switched off, recording_module_off_test.go; the knowledge-history
// module's tools while the database is down, kb_history_tools_test.go). The component's own tests do not use them,
// and the rest moved into this package (#22547, #22701). None is for production code.

// RunLaneSteps runs the steps of the lanes called names (every lane's when none) once each, without a round's
// bookkeeping.
func (c *Component) RunLaneSteps(ctx context.Context, e *kb.Engine, names ...string) {
	for _, l := range c.LaneSet(&Rounds{}).lanes {
		if len(names) == 0 || slices.Contains(names, l.name) {
			l.run(ctx, e)
		}
	}
}

// SetArchivedAt records connector's archive as last asked at at: the zero time makes it due at the next round.
func (c *Component) SetArchivedAt(connector string, at time.Time) {
	c.kb.mu.Lock()
	defer c.kb.mu.Unlock()
	if c.kb.archivedAt == nil {
		c.kb.archivedAt = map[string]time.Time{}
	}
	c.kb.archivedAt[connector] = at
}

// ForgetSelection drops the choice of what is brought in read last, and the last failed read: the next one reads
// the database again.
func (c *Component) ForgetSelection() {
	c.kb.selection.cur.Store(nil)
	c.kb.selection.failedAt.Store(0)
}
