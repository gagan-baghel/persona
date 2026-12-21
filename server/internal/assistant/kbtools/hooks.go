package kbtools

import (
	"context"

	"github.com/nwverse/persona/server/internal/kb"
)

// The kb tools' test hook: what only the root's tests take of the component, because those tests still run it through
// the whole Service (a meeting room's reads, recording_integration_test.go). It goes when the last root test that
// uses it moves into this package (docs/server/architecture.md "The assistant root package"). The component's own
// code and tests keep its unexported names; a hook production code could name by accident can never be deleted.

// RecordingsAtForTest is what kb_get adds to calendar item kind/id of e: the recordings matched to it, less those a
// meeting room may not read when ctx is under its scope.
func (c *Component) RecordingsAtForTest(ctx context.Context, e *kb.Engine, kind, id string) string {
	return c.recordingsAt(ctx, e, kind, id)
}
