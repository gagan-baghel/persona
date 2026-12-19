package cardpolicy

import (
	"encoding/json"
	"strings"
	"testing"
)

// ledgerCategory mirrors the root cardCategories table for the sources these matrices use.
func ledgerCategory(src string) int {
	switch src {
	case "decision", "decision_direction", "ask_escalated_direction":
		return LedgerCatDirection
	case "decision_owner_knows", "ask_escalated_owner_knows":
		return LedgerCatOwnerKnows
	case "outbound_write", "decision_outward":
		return LedgerCatOutward
	case "decision_irreversible", "plan_irreversible":
		return LedgerCatIrrevers
	case "secret_form":
		return LedgerCatInPerson
	case "todo_remind", "health_water", "agent_done", "page_alert", "minutes_ready", "day_recap", "brief_fallback":
		return LedgerCatSubscribed
	default:
		return LedgerCatNone
	}
}

func TestLedgerTallyAndReportMatrix(t *testing.T) {
	rows := []LedgerCount{
		{Source: "decision", Category: LedgerCatDirection, Owner: "lead1", N: 3},
		{Source: "secret_form", Category: LedgerCatInPerson, Owner: "conv1", N: 1},
		{Source: "task_failed", Category: LedgerCatNone, Owner: "lead1", N: 1},
		{Source: "agent_permission", Category: LedgerCatNone, Owner: "lead1", N: 2},
		{Source: "task_failed", Category: LedgerCatNone, Owner: "conv1", N: 1},
		{Source: "settings_change", Category: LedgerCatDirection, Owner: "conv1", N: 1}, // saved under an older table
	}
	tally := TallyLedger(rows, ledgerCategory)
	if tally.Total != 9 || tally.ByKind[LedgerCatDirection] != 3 || tally.ByKind[LedgerCatInPerson] != 1 || tally.ByKind[LedgerCatNone] != 5 {
		t.Fatalf("tally = %+v", tally)
	}
	got := FormatLedgerReport("2026-11-22", rows, ledgerCategory)
	for _, want := range []string{
		"Card ledger for 2026-11-22", "Pushed to the owner's phone: 9.",
		"1 goals and direction: 3 — decision×3\n", "2 only the owner knows: 0\n", "3 outward as the owner: 0\n", "4 money: 0\n",
		"5 irreversible, never said: 0\n", "6 only the owner in person: 1 — secret_form×1\n",
		"Subscribed alerts and reminders (not decisions, not bugs): 0\n",
		"None of the six (each one a bug): 5 — agent_permission×2, task_failed×2, settings_change×1.",
		"not the owner",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report lacks %q:\n%s", want, got)
		}
	}
	if got := FormatLedgerReport("2026-11-22", nil, ledgerCategory); got != "" {
		t.Errorf("nothing pushed = %q, want no report", got)
	}
	bug := FormatLedgerReport("2026-11-22", []LedgerCount{{Source: "task_failed", N: 1}}, ledgerCategory)
	if !strings.Contains(bug, "platform defect") || !strings.Contains(bug, "platform's supervisor") {
		t.Fatalf("defect report missing platform wording:\n%s", bug)
	}
	if ok := FormatLedgerReport("2026-11-22", []LedgerCount{{Source: "decision", N: 1}}, ledgerCategory); strings.Contains(ok, "platform defect") {
		t.Fatalf("a day with no defect names one:\n%s", ok)
	}
}

func TestLedgerReportPerKindBreakdown(t *testing.T) {
	rows := []LedgerCount{
		{Source: "decision_direction", Owner: "lead1", N: 9},
		{Source: "ask_escalated_direction", Owner: "lead1", N: 2},
		{Source: "decision", Owner: "lead2", N: 1},
		{Source: "decision_owner_knows", Owner: "lead1", N: 2},
		{Source: "ask_escalated_owner_knows", Owner: "lead1", N: 2}, // tie ordering
		{Source: "outbound_write", Owner: "conv1", N: 3},
		{Source: "decision_outward", Owner: "lead1", N: 1},
		{Source: "decision_irreversible", Owner: "lead1", N: 2},
		{Source: "plan_irreversible", Owner: "lead1", N: 1},
		{Source: "secret_form", Owner: "conv1", N: 1},
		{Source: "agent_done", Owner: "sess1", N: 5, Held: 12},
		{Source: "todo_remind", Owner: "conv1", N: 3},
		{Source: "health_water", Owner: "conv1", N: 3}, // tie ordering
		{Source: "task_failed", Owner: "lead1", N: 2},
		{Source: "ask_held", Owner: "conv1", N: 0, Held: 4},
	}
	report := FormatLedgerReport("2026-11-25", rows, ledgerCategory)
	for _, want := range []string{
		"Card ledger for 2026-11-25 (decision rights: the owner decides only six kinds of things). Pushed to the owner's phone: 37.",
		"1 goals and direction: 12 — decision_direction×9, ask_escalated_direction×2, decision×1\n",
		"2 only the owner knows: 4 — ask_escalated_owner_knows×2, decision_owner_knows×2\n",
		"3 outward as the owner: 4 — outbound_write×3, decision_outward×1\n",
		"4 money: 0\n",
		"5 irreversible, never said: 3 — decision_irreversible×2, plan_irreversible×1\n",
		"6 only the owner in person: 1 — secret_form×1\n",
		"Subscribed alerts and reminders (not decisions, not bugs): 11 — agent_done×5, health_water×3, todo_remind×3\n",
		"None of the six (each one a bug): 2 — task_failed×2.",
		"Held by push grading (not pushed to phone): 16 — agent_done×12, ask_held×4\n",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "4 money: 0 —") {
		t.Errorf("zero category included breakdown dash:\n%s", report)
	}
	if strings.Contains(report, "ask_held×4.") {
		t.Errorf("held ask_held leaked into Bugs line:\n%s", report)
	}
}

func TestCardSessionMissingMatrix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  string
		coded bool
		msg   string
		want  bool
	}{
		{"coded session not found", "session_not_found", true, "", true},
		{"coded unknown session", "unknown_session", true, "", true},
		{"coded session unreadable", "session_unreadable", true, "", true},
		{"coded generic not found", "not_found", true, "", true},
		{"coded gone", "session_gone", true, "", true},
		{"coded conversation deleted", "conversation_deleted", true, "", true},
		{"other code", "permission_denied", true, "", false},
		{"message token", "", false, "rpc: session_not_found on node", true},
		{"plain other message", "", false, "connection refused", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CardSessionMissing(tc.code, tc.coded, tc.msg); got != tc.want {
				t.Fatalf("CardSessionMissing = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSubscribedAlertsSeparatedFromDirection pins that owner-subscribed alerts count in
// bucket 7 even when a legacy row was saved under category 1, and never become bugs.
func TestSubscribedAlertsSeparatedFromDirection(t *testing.T) {
	subscribed := []string{"todo_remind", "health_water", "page_alert", "minutes_ready", "day_recap", "brief_fallback", "agent_done"}
	var rows []LedgerCount
	for _, src := range subscribed {
		if got := CategoryOf(src); got != LedgerCatSubscribed {
			t.Errorf("%s category = %d, want %d", src, got, LedgerCatSubscribed)
		}
		rows = append(rows, LedgerCount{Source: src, Category: LedgerCatDirection, Owner: "conv1", N: 2})
	}
	rows = append(rows, LedgerCount{Source: "decision_direction", Category: LedgerCatDirection, Owner: "lead1", N: 3})
	tally := TallyLedger(rows, ledgerCategory)
	if tally.Total != 17 || tally.ByKind[LedgerCatDirection] != 3 || tally.ByKind[LedgerCatSubscribed] != 14 || tally.ByKind[LedgerCatNone] != 0 || len(tally.Bugs) != 0 {
		t.Fatalf("tally = %+v", tally)
	}
	report := FormatLedgerReport("2026-11-25", rows, ledgerCategory)
	for _, want := range []string{"1 goals and direction: 3 — decision_direction×3\n", "Subscribed alerts and reminders (not decisions, not bugs): 14 — ", "None of the six (each one a bug): 0."} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "platform defect") {
		t.Errorf("subscribed alerts triggered platform defect wording:\n%s", report)
	}
}

// TestLegacyLedgerRowsDecodeAndTally pins 8-day JSON rows without the new fields or split
// source names still decode and tally under the current table.
func TestLegacyLedgerRowsDecodeAndTally(t *testing.T) {
	const legacyJSON = `[{"source":"decision","category":1,"owner":"lead1","n":4},{"source":"ask_escalated","category":1,"owner":"lead1","n":2},{"source":"leader_needs_user","category":1,"owner":"lead1","n":1}]`
	var rows []LedgerCount
	if err := json.Unmarshal([]byte(legacyJSON), &rows); err != nil {
		t.Fatalf("unmarshal legacy rows: %v", err)
	}
	tally := TallyLedger(rows, CategoryOf)
	if tally.Total != 7 || tally.ByKind[LedgerCatDirection] != 7 || len(tally.Bugs) != 0 || tally.Held != 0 {
		t.Fatalf("legacy tally = %+v, want Total=7 Direction=7 Bugs=0 Held=0", tally)
	}
}
