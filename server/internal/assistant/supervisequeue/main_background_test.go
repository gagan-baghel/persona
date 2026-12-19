package supervisequeue

import "testing"

// HoldsMainTurn names background work into the main conversation and never hides what the owner must see now: a
// decision, the owner's own words, an answer to them, or a card an agent is blocked on.
func TestHoldsMainTurn(t *testing.T) {
	for _, tool := range []string{"supervise", "task_notice", "spawn_notice", "task_end", "pr_followup", "conversation_send", "conversation_new"} {
		if !HoldsMainTurn(tool, "done", "", false, false, false, false, false) {
			t.Errorf("%s: background work into the main conversation is not held", tool)
		}
	}
	for _, tc := range []struct {
		name                                          string
		tool, state, card                             string
		urgent, ownerWords, answers, interject, owner bool
	}{
		{"a supervision digest that waits on a decision", "supervise", "", "", true, false, false, false, false},
		{"a quiet task's needs notice", "task_notice", "needs", "", false, false, false, false, false},
		{"a quiet task's interrupted notice", "task_notice", "interrupted", "", false, false, false, false, false},
		{"a quiet task's failed notice", "task_notice", "failed", "", false, false, false, false, false},
		{"a spawned conversation's failed notice", "spawn_notice", "failed", "", false, false, false, false, false},
		{"a spawned conversation's needs notice", "spawn_notice", "needs", "", false, false, false, false, false},
		{"a spawned conversation's interrupted notice", "spawn_notice", "interrupted", "", false, false, false, false, false},
		{"a message carrying the owner's words", "conversation_send", "", "", false, true, false, false, false},
		{"an answer to a request the receiver sent", "conversation_send", "", "", false, false, true, false, false},
		{"a decision reply to the owner's own input", "supervise", "", "", false, false, false, true, false},
		{"the owner's own answer to a card", "conversation_send", "", "", false, false, false, false, true},
		{"a card relay", "agent_permission", "", "ix1", false, false, false, false, false},
		{"a tool the policy does not name", "notify_user", "", "", false, false, false, false, false},
		{"no tool at all", "", "", "", false, false, false, false, false},
	} {
		if HoldsMainTurn(tc.tool, tc.state, tc.card, tc.urgent, tc.ownerWords, tc.answers, tc.interject, tc.owner) {
			t.Errorf("%s is held; it must reach the owner at once", tc.name)
		}
	}
}

func TestHasDeliveryTrackedSignal(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"empty", "", false},
		{"routine review signal", `[{"Todo":"t1","Kind":"review","Key":"r1"}]`, false},
		{"task result signal", `[{"Todo":"t1","Kind":"review","Key":"r1","task_result_id":"res_1"}]`, true},
		{"todo delivery signal", `[{"Todo":"t1","Kind":"review","Key":"r1","todo_deliveries":[{"id":"d1"}]}]`, true},
		{"mixed batch with task result", `[{"Todo":"t1","Kind":"review"},{"Todo":"t2","Kind":"review","task_result_id":"res_2"}]`, true},
		{"malformed payload fails closed", `{not-json`, true},
	} {
		if got := HasDeliveryTrackedSignal(tc.raw); got != tc.want {
			t.Errorf("%s: HasDeliveryTrackedSignal(%q) = %v, want %v", tc.name, tc.raw, got, tc.want)
		}
	}
}

// Every tool the policy names is one the root really sends into a conversation: a renamed tool would silently stop
// being held, and the switch would quietly lose its effect for that kind.
func TestHeldBackgroundToolsAreKnownTools(t *testing.T) {
	want := []string{"supervise", "task_notice", "spawn_notice", "task_end", "pr_followup", "conversation_send", "conversation_new"}
	if len(heldBackgroundTools) != len(want) {
		t.Fatalf("held tools = %v, want %v", heldBackgroundTools, want)
	}
	for i, name := range want {
		if heldBackgroundTools[i] != name {
			t.Fatalf("held tools = %v, want %v", heldBackgroundTools, want)
		}
	}
}
