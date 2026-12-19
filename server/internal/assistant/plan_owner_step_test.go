//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"
)

// A task that spends money, speaks outward as the owner or takes an irreversible step they have not agreed to still
// waits for their Start, from the main conversation as from a lead, and its push is counted as that kind of the six.
func TestOwnerStepKeepsTheCard(t *testing.T) {
	for step, want := range map[string]struct {
		source string
		kind   int
	}{
		ownerStepMoney:        {cardPlanMoney, cardCatMoney},
		ownerStepOutward:      {cardPlanOutward, cardCatOutward},
		ownerStepIrreversible: {cardPlanIrreversible, cardCatIrreversible},
	} {
		for _, self := range []string{"conv1", "lead1"} {
			s, f := newQuietService(t)
			s.mainPlansWait = false
			setSettings(t, s, func(v *Settings) { v.Leaders = []string{"lead1"} })
			f.known["lead1"] = true
			ctx := context.Background()
			res, err := s.toolTaskPlan(ctx, self, planArgsWithStep(t, step))
			if err != nil {
				t.Fatalf("%s %s: %v", self, step, err)
			}
			if strings.Contains(res, "without asking") || !strings.Contains(res, "card") {
				t.Fatalf("%s %s: the plan did not wait on its card: %s", self, step, res)
			}
			s.todos.mu.RLock()
			started := len(s.todos.todos)
			s.todos.mu.RUnlock()
			if started != 0 {
				t.Fatalf("%s %s: %d task(s) started before the owner's Start", self, step, started)
			}
			if got := f.pushed(); len(got) != 1 {
				t.Fatalf("%s %s: the card, with the owner away, pushes once: %+v", self, step, got)
			}
			if c := cardsToday(t, s)[want.source]; c.Category != want.kind || c.N != 1 {
				t.Errorf("%s %s: counted %+v, want %s kind %d once", self, step, c, want.source, want.kind)
			}
		}
	}
}
