package nodekit

import (
	"context"
	"errors"
	"time"
)

// LegacyShellConfigDir is the CLAUDE_CONFIG_DIR the legacy Claude profile takes from the login shell, "" when the shell
// exports none. started is the shell environment a probe of this same start already read (a shell launcher's probe
// sees it before the launcher runs, Probe.Shell); nil when there is none (a managed or external launcher, a wrapper
// script read from its text). Only then is shell asked: the node's kept shell probe, renewed in the background while it
// is in use, which runs one shared login shell only when it is cold (after a quiet hour or a node restart). This used to
// be a login shell of its own on every start: every scheduled task's new conversation asks for this profile, and on a
// busy computer a login shell outlasts what the start can wait.
//
// Both are kept probes: an edit to a file the startup files source is seen once the probe ages out (up to ten
// minutes), and only exported variables count. When shell fails for another reason than time, the service's own value
// (fallback) stands; when it runs out of time, the start is refused before anything was spawned or written
// (PreparationTimeout), not with a bare deadline the hub reads as a lost answer.
func LegacyShellConfigDir(ctx context.Context, started map[string]string, shell func(context.Context) (map[string]string, error), fallback string) (string, error) {
	if started != nil {
		return started["CLAUDE_CONFIG_DIR"], nil
	}
	began := time.Now()
	env, err := shell(ctx)
	switch {
	case err == nil:
		return env["CLAUDE_CONFIG_DIR"], nil
	case errors.Is(err, context.DeadlineExceeded):
		return "", PreparationTimeout(ctx, began)
	case ctx.Err() != nil:
		return "", ctx.Err()
	}
	return fallback, nil
}
