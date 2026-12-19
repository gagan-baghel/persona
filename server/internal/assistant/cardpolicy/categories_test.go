package cardpolicy

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestCategoryPushLevelMatrix checks the per-category push level the root table loop asserted:
// owner decision buckets 1-6 interrupt P0; everything else waits P1.
func TestCategoryPushLevelMatrix(t *testing.T) {
	for src, cat := range CategoryTable {
		want := assistantwire.LevelP1
		if cat >= LedgerCatDirection && cat <= LedgerCatInPerson {
			want = assistantwire.LevelP0
		}
		if got := PushLevelForSource(src, cat, proto.Interaction{}); got != want {
			t.Errorf("%s: level %q, want %q", src, got, want)
		}
	}
	if got := PushLevelForSource("unknown_source", CategoryOf("unknown_source"), proto.Interaction{}); got != assistantwire.LevelP1 {
		t.Fatalf("unknown source level = %q, want P1", got)
	}
}

// TestCategoryTableSixKinds pins the decision-rights kind the design gives each source;
// the root reflection guard separately keeps every source constant in this table.
func TestCategoryTableSixKinds(t *testing.T) {
	for src, want := range map[string]int{
		"secret_form": LedgerCatInPerson, "agent_secret_form": LedgerCatInPerson,
		"outbound_write": LedgerCatOutward,
		"plan_money":     LedgerCatMoney, "plan_outward": LedgerCatOutward, "plan_irreversible": LedgerCatIrrevers,
		"leader_needs_user": LedgerCatDirection, "decision": LedgerCatDirection, "ask_escalated": LedgerCatDirection,
		"decision_direction": LedgerCatDirection, "decision_owner_knows": LedgerCatOwnerKnows,
		"owner_turn_question": LedgerCatOwnerKnows,
		"decision_outward":    LedgerCatOutward, "decision_irreversible": LedgerCatIrrevers,
		"ask_escalated_direction": LedgerCatDirection, "ask_escalated_owner_knows": LedgerCatOwnerKnows,
		"ask_escalated_outward": LedgerCatOutward, "ask_escalated_irreversible": LedgerCatIrrevers,
		"todo_remind": LedgerCatSubscribed, "health_water": LedgerCatSubscribed, "page_alert": LedgerCatSubscribed,
		"external_watch": LedgerCatSubscribed, "minutes_ready": LedgerCatSubscribed,
		"day_recap": LedgerCatSubscribed, "brief_fallback": LedgerCatSubscribed, "agent_done": LedgerCatSubscribed,
		"agent_cards_to_owner": LedgerCatSubscribed,
		"confirm_outbound":     LedgerCatNone, "settings_change": LedgerCatNone, "agent_permission": LedgerCatNone,
		"agent_plan": LedgerCatNone, "agent_question": LedgerCatNone, "plan_waiting": LedgerCatNone,
		"ask_user": LedgerCatNone, "tool_permission": LedgerCatNone, "manager_question": LedgerCatNone,
		"task_failed": LedgerCatNone, "untagged": LedgerCatNone,
		"a source nobody named": LedgerCatNone,
	} {
		if got := CategoryOf(src); got != want {
			t.Errorf("%s: kind %d, want %d", src, got, want)
		}
	}
}
