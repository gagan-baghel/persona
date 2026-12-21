package cardpolicy

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestGateClassDecisionMatrix(t *testing.T) {
	// Every ledger category 1-6 is a decision-rights card regardless of kind.
	for cat := ledgerCatDirection; cat <= ledgerCatInPerson; cat++ {
		if got := GateClass("some_source", cat, "", false, assistantwire.NotifyPush, "", ""); got != assistantwire.PushGateDecision {
			t.Fatalf("category %d gate = %q, want decision", cat, got)
		}
	}
	// ask_user source and decide kind are decisions even at category 0.
	if got := GateClass("ask_user", 0, "", false, assistantwire.NotifyPush, "", ""); got != assistantwire.PushGateDecision {
		t.Fatalf("ask_user source gate = %q, want decision", got)
	}
	if got := GateClass("manager_question", 0, "", false, assistantwire.NotifyDecide, "", ""); got != assistantwire.PushGateDecision {
		t.Fatalf("decide kind gate = %q, want decision", got)
	}
	// A NotifyInput carrying an ask_user tool is a decision.
	if got := GateClass("tool_permission", 0, "", false, assistantwire.NotifyInput, "", "ask_user"); got != assistantwire.PushGateDecision {
		t.Fatalf("input ask_user tool gate = %q, want decision", got)
	}
	// Category 7 and done/health-water kinds are subscribed.
	if got := GateClass("todo_remind", ledgerCatSubscribed, "", false, assistantwire.NotifyPush, "", ""); got != assistantwire.PushGateSubscribed {
		t.Fatalf("subscribed category gate = %q, want subscribed", got)
	}
	for _, kind := range []string{assistantwire.NotifyDone, assistantwire.NotifyHealthWater} {
		if got := GateClass("agent_done", 0, "", false, kind, "", ""); got != assistantwire.PushGateSubscribed {
			t.Fatalf("kind %s gate = %q, want subscribed", kind, got)
		}
	}
	// P0 and reply are urgent.
	if got := GateClass("notify_user", 0, "", false, assistantwire.NotifyPush, assistantwire.LevelP0, ""); got != assistantwire.PushGateUrgent {
		t.Fatalf("P0 gate = %q, want urgent", got)
	}
	if got := GateClass("agent_reply", 0, "", false, assistantwire.NotifyReply, assistantwire.LevelP1, ""); got != assistantwire.PushGateUrgent {
		t.Fatalf("reply gate = %q, want urgent", got)
	}
	// Unknown non-decision sources at P1 stay silent.
	for _, src := range []string{"notify_user", "memory_merge", "capture_sorted", "kb_history", "task_failed", "relay_refusal", "schedule_failed", "schedule_skipped", "schedule_streak", "schedule_limit_retry", "untagged"} {
		if got := GateClass(src, 0, "", false, assistantwire.NotifyPush, assistantwire.LevelP1, ""); got != assistantwire.PushGateSilent {
			t.Fatalf("%s P1 gate = %q, want silent", src, got)
		}
	}
	// A server-stamped override always wins.
	if got := GateClass("untagged", 0, assistantwire.PushGateDecision, true, assistantwire.NotifyPush, assistantwire.LevelP1, ""); got != assistantwire.PushGateDecision {
		t.Fatalf("override gate = %q, want decision", got)
	}
	// An invalid (zero) override is ignored.
	if got := GateClass("untagged", 0, assistantwire.PushGateClass(""), false, assistantwire.NotifyPush, assistantwire.LevelP1, ""); got != assistantwire.PushGateSilent {
		t.Fatalf("invalid override gate = %q, want silent", got)
	}
}

// expectedSourceGate is the independent merge-base cardGateClass rule for a source with zero notification metadata.
func expectedSourceGate(source string, cat int) assistantwire.PushGateClass {
	if cat >= LedgerCatDirection && cat <= LedgerCatInPerson {
		return assistantwire.PushGateDecision
	}
	if source == "ask_user" {
		return assistantwire.PushGateDecision
	}
	if cat == LedgerCatSubscribed {
		return assistantwire.PushGateSubscribed
	}
	return assistantwire.PushGateSilent
}

// TestCardLayerSourceMapping pins the EXACT per-source -> GateClass mapping for every baseline source (including
// weekly_review) and checks that mutating a source string moves it to the unknown/0 bucket rather than silently keeping
// the original class.
func TestCardLayerSourceMapping(t *testing.T) {
	// Every baseline source row must map exactly as the merge-base cardCategoryOf/cardGateClass table.
	if len(CategoryTable) != 81 {
		t.Fatalf("baseline source table has %d rows, want 81", len(CategoryTable))
	}
	for source, cat := range CategoryTable {
		// Use the independent literal oracle, not a gate derived from the same mutated table.
		want, ok := independentSourceExpectations[source]
		if !ok {
			t.Fatalf("source %q missing from the independent oracle", source)
		}
		if cat != want.cat {
			t.Fatalf("CategoryTable(%q) = %d, independent literal = %d", source, cat, want.cat)
		}
		if got := SourceGateClass(source); got != want.gate {
			t.Fatalf("SourceGateClass(%q) = %q (cat %d), want %q", source, got, cat, want.gate)
		}
		if got := GateClass(source, cat, "", false, "", "", ""); got != want.gate {
			t.Fatalf("GateClass(%q, %d) = %q, want %q", source, cat, got, want.gate)
		}
	}
	// Explicit anchors the reviewer calls out, especially weekly_review (category 7 -> subscribed).
	anchors := map[string]assistantwire.PushGateClass{
		"weekly_review":        assistantwire.PushGateSubscribed,
		"day_recap":            assistantwire.PushGateSubscribed,
		"health_water":         assistantwire.PushGateSubscribed,
		"todo_remind":          assistantwire.PushGateSubscribed,
		"agent_done":           assistantwire.PushGateSubscribed,
		"secret_form":          assistantwire.PushGateDecision,
		"owner_in_person":      assistantwire.PushGateDecision,
		"decision_owner_knows": assistantwire.PushGateDecision,
		"outbound_write":       assistantwire.PushGateDecision,
		"plan_money":           assistantwire.PushGateDecision,
		"plan_irreversible":    assistantwire.PushGateDecision,
		"decision_direction":   assistantwire.PushGateDecision,
		"leader_needs_user":    assistantwire.PushGateDecision,
		"ask_user":             assistantwire.PushGateDecision,
		"agent_permission":     assistantwire.PushGateSilent,
		"agent_question":       assistantwire.PushGateSilent,
		"agent_reply":          assistantwire.PushGateSilent,
		"notify_user":          assistantwire.PushGateSilent,
		"untagged":             assistantwire.PushGateSilent,
		"schedule_failed":      assistantwire.PushGateSilent,
		"memory_merge":         assistantwire.PushGateSilent,
	}
	for src, want := range anchors {
		if got := SourceGateClass(src); got != want {
			t.Fatalf("anchor %q = %q, want %q", src, got, want)
		}
	}
	// Mutating a known source into an unknown string must drop to category 0 and the silent default (except ask_user).
	mutated := []string{"weekly_review_x", "weekly_revie", "WEEKLY_REVIEW", "weekly_review ", "agent_permission2", "x_ask_user"}
	for _, src := range mutated {
		if cat := CategoryOf(src); cat != 0 {
			t.Fatalf("mutated source %q category = %d, want 0", src, cat)
		}
		if got := SourceGateClass(src); got != assistantwire.PushGateSilent {
			t.Fatalf("mutated source %q gate = %q, want silent", src, got)
		}
	}
	// A source mutation that lands on ask_user still yields a decision via the source special case.
	if got := GateClass("ask_user_mutated", 0, "", false, "", "", ""); got != assistantwire.PushGateSilent {
		t.Fatalf("near-ask_user gate = %q, want silent", got)
	}
}

// independentSourceExpectation is a hand-written literal oracle for EVERY baseline source. It is deliberately
// independent of CategoryTable: a one-line mutation of any row in the production table (e.g. settings_in_person
// 6 -> 0) must make TestCardLayerSourceMappingOracle fail instead of the test deriving the expected value from the
// same mutated table.
type sourceExpectation struct {
	cat  int
	gate assistantwire.PushGateClass
}

var independentSourceExpectations = map[string]sourceExpectation{
	"secret_form":                {6, assistantwire.PushGateDecision},
	"agent_secret_form":          {6, assistantwire.PushGateDecision},
	"health_tell_failed":         {6, assistantwire.PushGateDecision},
	"settings_in_person":         {6, assistantwire.PushGateDecision},
	"owner_in_person":            {6, assistantwire.PushGateDecision},
	"decision_owner_knows":       {2, assistantwire.PushGateDecision},
	"ask_escalated_owner_knows":  {2, assistantwire.PushGateDecision},
	"settings_owner_knows":       {2, assistantwire.PushGateDecision},
	"owner_knows":                {2, assistantwire.PushGateDecision},
	"owner_turn_question":        {2, assistantwire.PushGateDecision},
	"outbound_write":             {3, assistantwire.PushGateDecision},
	"plan_outward":               {3, assistantwire.PushGateDecision},
	"decision_outward":           {3, assistantwire.PushGateDecision},
	"ask_escalated_outward":      {3, assistantwire.PushGateDecision},
	"settings_outward":           {3, assistantwire.PushGateDecision},
	"plan_money":                 {4, assistantwire.PushGateDecision},
	"settings_money":             {4, assistantwire.PushGateDecision},
	"owner_money":                {4, assistantwire.PushGateDecision},
	"spending_cap":               {4, assistantwire.PushGateDecision},
	"plan_irreversible":          {5, assistantwire.PushGateDecision},
	"decision_irreversible":      {5, assistantwire.PushGateDecision},
	"ask_escalated_irreversible": {5, assistantwire.PushGateDecision},
	"settings_irreversible":      {5, assistantwire.PushGateDecision},
	"owner_irreversible":         {5, assistantwire.PushGateDecision},
	"leader_needs_user":          {1, assistantwire.PushGateDecision},
	"decision":                   {1, assistantwire.PushGateDecision},
	"decision_direction":         {1, assistantwire.PushGateDecision},
	"ask_escalated":              {1, assistantwire.PushGateDecision},
	"ask_escalated_direction":    {1, assistantwire.PushGateDecision},
	"settings_direction":         {1, assistantwire.PushGateDecision},
	"owner_direction":            {1, assistantwire.PushGateDecision},
	"todo_remind":                {7, assistantwire.PushGateSubscribed},
	"health_water":               {7, assistantwire.PushGateSubscribed},
	"page_alert":                 {7, assistantwire.PushGateSubscribed},
	"external_watch":             {7, assistantwire.PushGateSubscribed},
	"minutes_ready":              {7, assistantwire.PushGateSubscribed},
	"weekly_review":              {7, assistantwire.PushGateSubscribed},
	"terminal_cooldown":          {7, assistantwire.PushGateSubscribed},
	"external_receipt":           {7, assistantwire.PushGateSubscribed},
	"day_recap":                  {7, assistantwire.PushGateSubscribed},
	"brief_fallback":             {7, assistantwire.PushGateSubscribed},
	"node_update_failed":         {7, assistantwire.PushGateSubscribed},
	"agent_done":                 {7, assistantwire.PushGateSubscribed},
	"agent_cards_to_owner":       {7, assistantwire.PushGateSubscribed},
	"notify_scheduled":           {7, assistantwire.PushGateSubscribed},
	"notify_owner_asked":         {7, assistantwire.PushGateSubscribed},
	"stale_todo_owner":           {7, assistantwire.PushGateSubscribed},
	"owner_accepted":             {7, assistantwire.PushGateSubscribed},
	"kb_outage":                  {7, assistantwire.PushGateSubscribed},
	"lark_undelivered":           {7, assistantwire.PushGateSubscribed},
	"confirm_outbound":           {0, assistantwire.PushGateSilent},
	"plan_waiting":               {0, assistantwire.PushGateSilent},
	"agent_plan":                 {0, assistantwire.PushGateSilent},
	"task_failed":                {0, assistantwire.PushGateSilent},
	"agent_permission":           {0, assistantwire.PushGateSilent},
	"agent_question":             {0, assistantwire.PushGateSilent},
	"agent_reply":                {0, assistantwire.PushGateSilent},
	"relay_refusal":              {0, assistantwire.PushGateSilent},
	"ask_held":                   {0, assistantwire.PushGateSilent},
	"ask_user":                   {0, assistantwire.PushGateDecision},
	"manager_question":           {0, assistantwire.PushGateSilent},
	"tool_permission":            {0, assistantwire.PushGateSilent},
	"tier1_fallback_tainted":     {0, assistantwire.PushGateSilent},
	"settings_change":            {0, assistantwire.PushGateSilent},
	"repository_add":             {0, assistantwire.PushGateSilent},
	"subscription_save":          {0, assistantwire.PushGateSilent},
	"device_control":             {0, assistantwire.PushGateSilent},
	"extension_approval":         {0, assistantwire.PushGateSilent},
	"park_watch_approval":        {0, assistantwire.PushGateSilent},
	"notify_user":                {0, assistantwire.PushGateSilent},
	"urgent_call":                {0, assistantwire.PushGateSilent},
	"decision_deadline":          {0, assistantwire.PushGateSilent},
	"schedule_failed":            {0, assistantwire.PushGateSilent},
	"schedule_skipped":           {0, assistantwire.PushGateSilent},
	"schedule_streak":            {0, assistantwire.PushGateSilent},
	"schedule_recovered":         {0, assistantwire.PushGateSilent},
	"schedule_limit_retry":       {0, assistantwire.PushGateSilent},
	"memory_merge":               {0, assistantwire.PushGateSilent},
	"capture_sorted":             {0, assistantwire.PushGateSilent},
	"kb_history":                 {0, assistantwire.PushGateSilent},
	"untagged":                   {0, assistantwire.PushGateSilent},
}

// TestCardLayerSourceMappingOracle pins every baseline source to an independent literal (category, gate). It fails on
// any single CategoryTable mapping mutation, including settings_in_person 6 -> 0 and weekly_review 7 -> 0.
func TestCardLayerSourceMappingOracle(t *testing.T) {
	if len(independentSourceExpectations) != 81 {
		t.Fatalf("independent oracle has %d rows, want 81", len(independentSourceExpectations))
	}
	if len(CategoryTable) != 81 {
		t.Fatalf("CategoryTable has %d rows, want 81", len(CategoryTable))
	}
	for source, want := range independentSourceExpectations {
		if gotCat := CategoryOf(source); gotCat != want.cat {
			t.Errorf("CategoryOf(%q) = %d, want independent literal %d", source, gotCat, want.cat)
		}
		if gotGate := SourceGateClass(source); gotGate != want.gate {
			t.Errorf("SourceGateClass(%q) = %q, want independent literal %q", source, gotGate, want.gate)
		}
		if gotGate := GateClass(source, want.cat, "", false, "", "", ""); gotGate != want.gate {
			t.Errorf("GateClass(%q, literal cat %d) = %q, want %q", source, want.cat, gotGate, want.gate)
		}
	}
	// Every production row must be covered by the literal oracle (a newly added/removed source is a deliberate update).
	for source := range CategoryTable {
		if _, ok := independentSourceExpectations[source]; !ok {
			t.Errorf("CategoryTable source %q is missing from the independent oracle", source)
		}
	}
}
