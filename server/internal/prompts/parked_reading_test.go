package prompts

import (
	"strings"
	"testing"
)

func TestParkedReadingsReachBothSupervisorKinds(t *testing.T) {
	for _, renderer := range []struct {
		name   string
		render func([]SuperviseEntry) string
	}{
		{"assistant", func(e []SuperviseEntry) string { return RenderSupervise(Supervise{Entries: e}) }},
		{"worker", RenderWorkerSupervise},
	} {
		t.Run(renderer.name, func(t *testing.T) {
			first := &SuperviseParked{Reason: "Queue still full", Count: 1, Left: 1, Fingerprinted: true}
			firstOut := renderer.render([]SuperviseEntry{{Kind: "parked_due", Title: "First queue reading", Parked: first}})
			if !strings.Contains(firstOut, "remaining identical readings 1") || strings.Contains(firstOut, "remaining identical readings 3") {
				t.Fatalf("first fingerprint reading has the wrong remaining budget: %s", firstOut)
			}
			parked := &SuperviseParked{Reason: "No progress: 2 consecutive identical results", Count: 2, Fingerprinted: true}
			entry := SuperviseEntry{Kind: "parked_due", Title: "Queue result", Parked: parked}
			out := renderer.render([]SuperviseEntry{entry})
			for _, want := range []string{parked.Reason, "identical wait readings 2", "Agent turns do not reset"} {
				if !strings.Contains(out, want) {
					t.Fatalf("parked facts missing %q: %s", want, out)
				}
			}
			parked.ReminderOnly = true
			out = renderer.render([]SuperviseEntry{entry})
			if !strings.Contains(out, "reminder only, no hard re-park limit") || strings.Contains(out, "remaining identical readings") {
				t.Fatalf("external wait has a false hard budget: %s", out)
			}
		})
	}
}
