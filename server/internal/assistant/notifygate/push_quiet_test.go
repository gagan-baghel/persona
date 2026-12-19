package notifygate

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The switch is on when the hub's hello says so, or while an attention mode other than normal is in force; a
// leader report then carries P0 for a decision and P1 for everything else, and nothing with the switch off.
func TestQuietModeFollowsTheHelloAndTheAttentionMode(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	g := h.gate()
	kinds := []string{assistantwire.LeaderProgress, assistantwire.LeaderReached, assistantwire.LeaderDecision, assistantwire.LeaderStuck}
	quietLevels := map[string]string{
		assistantwire.LeaderProgress: assistantwire.LevelP1,
		assistantwire.LeaderReached:  assistantwire.LevelP1,
		assistantwire.LeaderDecision: assistantwire.LevelP0,
		assistantwire.LeaderStuck:    assistantwire.LevelP1,
	}
	check := func(name string, on bool) {
		t.Helper()
		if got := g.QuietModeOn(ctx); got != on {
			t.Errorf("%s: QuietModeOn = %v, want %v", name, got, on)
		}
		for _, k := range kinds {
			want := ""
			if on {
				want = quietLevels[k]
			}
			if got := g.LeaderReportLevel(ctx, k); got != want {
				t.Errorf("%s: LeaderReportLevel(%q) = %q, want %q", name, k, got, want)
			}
		}
	}

	check("an older hub, normal mode", false)
	h.attention = assistantwire.Attention{Mode: assistantwire.AttentionNormal}
	check("normal mode", false)
	h.SetHello(assistantwire.Hello{QuietPush: true})
	check("the switch on", true)
	h.SetHello(assistantwire.Hello{})
	h.attention = assistantwire.Attention{Mode: assistantwire.AttentionImmersive}
	check("immersive mode, the switch off", true)
	h.attention = assistantwire.Attention{}
	check("back to nothing", false)
}

// A test's override answers instead of the hello and the attention mode, either way, until it is taken back.
func TestQuietOverrideAnswersUntilItIsTakenBack(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	g := h.gate()
	on, off := true, false

	h.quiet.force = &on
	if !g.QuietModeOn(ctx) || g.LeaderReportLevel(ctx, assistantwire.LeaderDecision) != assistantwire.LevelP0 {
		t.Error("forced on over a hello that says off: want on")
	}
	h.SetHello(assistantwire.Hello{QuietPush: true})
	h.attention = assistantwire.Attention{Mode: assistantwire.AttentionImmersive}
	h.quiet.force = &off
	if g.QuietModeOn(ctx) || g.LeaderReportLevel(ctx, assistantwire.LeaderDecision) != "" {
		t.Error("forced off over the switch and immersive mode: want off")
	}
	h.quiet.force = nil
	if !g.QuietModeOn(ctx) {
		t.Error("override taken back: want the hello's on")
	}
	// The override is the one handed to New: a gate made later reads it too.
	h.quiet.force = &off
	if h.gate().QuietModeOn(ctx) {
		t.Error("a new gate on the same switch: want the override's off")
	}
}
