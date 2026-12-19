package link

import (
	"context"
	"testing"
)

func TestModeWatchObservesChangesBeforeItsGoroutineStarts(t *testing.T) {
	for _, selected := range []string{ModeActive, ModePassive} {
		t.Run(selected, func(t *testing.T) {
			actual := ModePassive
			if selected == ModePassive {
				actual = ModeActive
			}
			path := newConfigPath(t)
			setTestMode(t, path, actual, "127.0.0.1:0")
			got := currentMode(path)
			requireThat(t, got == actual, "mode = %s, want %s", got, actual)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go watchMode(ctx, path, selected, cancel)
			receiveWithin(t, ctx.Done(), 2*modeCheck, "the watcher accepted an already changed file as its initial mode")
		})
	}
}
