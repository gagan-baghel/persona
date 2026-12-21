package prompts

import (
	"strings"
	"testing"
)

// The held-escalation wording distinguishes a can_wait decision that blocked the direction's
// only work from the 2h no-briefing fallback, and states the not-pushed fact for both.
func TestRenderSuperviseHeldWording(t *testing.T) {
	render := func(held, timeout bool) string {
		return RenderSupervise(Supervise{Escalated: true, Entries: []SuperviseEntry{{
			ID: "t1", Title: "Task", Kind: "escalated", Detail: "Decide the rollout", Recommend: "Ship it",
			Held: held, HeldTimeout: timeout,
		}}})
	}
	only := render(true, false)
	if !strings.Contains(only, "its decision can wait (can_wait)") || !strings.Contains(only, "no phone push and no card") ||
		!strings.Contains(only, "blocking the direction's only active work") || strings.Contains(only, "2h no-briefing fallback") ||
		strings.Contains(only, "结论卡已经发给用户") {
		t.Fatalf("only-work held wording:\n%s", only)
	}
	fallback := render(true, true)
	if !strings.Contains(fallback, "2h no-briefing fallback") || strings.Contains(fallback, "blocking the direction") {
		t.Fatalf("fallback held wording:\n%s", fallback)
	}
	plain := render(false, false)
	if strings.Contains(plain, "can_wait") || !strings.Contains(plain, "结论卡已经发给用户") {
		t.Fatalf("plain escalation wording changed:\n%s", plain)
	}
}
