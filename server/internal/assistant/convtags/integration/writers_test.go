package integration_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
)

// Each ordinary writer chooses a real transaction. A second manager completes a move inside it.
func TestProfileGroupWritersAttentionAndRetention(t *testing.T) {
	for _, w := range g.Writers() {
		t.Run(w.Name, func(t *testing.T) {
			if w.Path == g.Attention && !workspaceCompiled() {
				t.Skip("task-workspace module not compiled")
			}
			st := new(g.CompositeStore)
			g.Seed(t, st, "mac")
			g.SeedSideRows(t, st)
			n := g.Inventory("mac", g.Main, g.Other)
			winner := manager(st, n, nil)
			loser := assistant.New(assistant.Options{Hub: g.ObservedHub{Hub: n}, Store: func() assistant.Store { return st }, ModulesOff: assistant.ReadModuleSwitch(t.Context(), st, t.Logf)})
			old := view(t, loser, "").Groups
			if len(old) != 1 || old[0].Tag != "planning" {
				t.Fatalf("loser did not see original group: %v", old)
			}
			w.Lose(t, st, loser, winner, "mac")
		})
	}
}
