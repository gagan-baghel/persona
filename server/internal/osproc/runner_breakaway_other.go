//go:build !windows

package osproc

// CheckRunnerBreakaway: off Windows no supervisor job holds a runner, so it outlives its node by its own session
// (RunnerCommand); there is nothing to fail closed on.
func CheckRunnerBreakaway() error { return nil }
