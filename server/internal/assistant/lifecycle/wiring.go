package lifecycle

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/freshness"
	"github.com/nwverse/persona/server/internal/db"
)

// RunRootLoop is the assistant root package's single wiring entry for the lifecycle sweep. The root passes its store
// (the concrete *db.DB, or the root Store interface whose dynamic value is one), a standby probe, the existing
// manual-decision choke point (Service.askTodoDecided, which owns the ask claim hold and the relay/close path) and
// the Service logger. The lifecycle package never imports the assistant root, so there is no import cycle: all root
// behaviour reaches the runner through these function values and the small ItemStore/SettingsReader surfaces.
//
// A store that does not implement the lifecycle surfaces (a bare test Service without a database) makes the loop a
// no-op, matching the root's other optional background loops.
func RunRootLoop(ctx context.Context, store any, standby func(context.Context) bool,
	reconcileManualDecision func(context.Context, db.TodoDecisionRow), logf func(format string, args ...any), opts ...RunnerOption,
) {
	items, _ := store.(ItemStore)
	settings, _ := store.(SettingsReader)
	if items == nil || settings == nil {
		return
	}
	opts = append([]RunnerOption{WithStandby(standby), WithManualDecisionReconciler(reconcileManualDecision), WithLogger(logf)}, opts...)
	if sources, ok := store.(freshness.Store); ok {
		opts = append(opts, WithFreshness(freshness.New(sources, nil)))
	}
	NewRunner(items, settings, opts...).Run(ctx)
}
