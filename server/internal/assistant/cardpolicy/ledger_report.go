package cardpolicy

import (
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// LedgerKindCount is the number of decision-rights buckets: 0 none-of-the-six,
// 1-6 owner decisions, 7 owner-subscribed alerts.
const LedgerKindCount = 8

const (
	LedgerCatNone       = 0
	LedgerCatDirection  = 1
	LedgerCatOwnerKnows = 2
	LedgerCatOutward    = 3
	LedgerCatMoney      = 4
	LedgerCatIrrevers   = 5
	LedgerCatInPerson   = 6
	LedgerCatSubscribed = 7
)

// LedgerCount is the stored row shape; the persistence contract lives in
// assistantwire so the JSON tags are owned by the contract layer.
type LedgerCount = assistantwire.CardLedgerCount

// ledgerTally is one day's count: pushed in total, per kind, per-source breakdowns,
// bugs (kind 0), and pushes held by grading (excluded from Total/Bugs). It is the
// unexported implementation; LedgerTally is the alias cross-package callers name.
type ledgerTally struct {
	Total        int
	ByKind       [LedgerKindCount]int
	BySource     [LedgerKindCount]map[string]int
	Bugs         map[string]int
	Held         int
	HeldBySource map[string]int
}

// LedgerTally names the tally implementation for the assistant root's white-box
// tests and self-check. The concrete struct stays unexported.
type LedgerTally = ledgerTally

// LedgerKindNames are the categories as the ledger report names them.
var LedgerKindNames = [LedgerKindCount]string{
	"none of the six",
	"goals and direction",
	"only the owner knows",
	"outward as the owner",
	"money",
	"irreversible, never said",
	"only the owner in person",
	"owner-subscribed alerts and reminders",
}

// TallyLedger counts rows, each by the kind categoryOf gives its source now (a row
// saved before a table change is counted as the table says today).
func TallyLedger(rows []LedgerCount, categoryOf func(string) int) LedgerTally {
	t := ledgerTally{Bugs: map[string]int{}, HeldBySource: map[string]int{}}
	for _, r := range rows {
		cat := categoryOf(r.Source)
		if cat < 0 || cat >= LedgerKindCount {
			cat = LedgerCatNone
		}
		if r.N > 0 {
			t.Total += r.N
			t.ByKind[cat] += r.N
			if t.BySource[cat] == nil {
				t.BySource[cat] = map[string]int{}
			}
			t.BySource[cat][r.Source] += r.N
			if cat == LedgerCatNone {
				t.Bugs[r.Source] += r.N
			}
		}
		if r.Held > 0 {
			t.Held += r.Held
			t.HeldBySource[r.Source] += r.Held
		}
	}
	return t
}

// FormatLedgerReport renders the main conversation's daily card ledger; "" when nothing
// was pushed or held.
func FormatLedgerReport(day string, rows []LedgerCount, categoryOf func(string) int) string {
	t := TallyLedger(rows, categoryOf)
	if t.Total == 0 && t.Held == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Card ledger for %s (decision rights: the owner decides only six kinds of things). Pushed to the owner's phone: %d.\n", day, t.Total)
	for k := 1; k <= 6; k++ {
		fmt.Fprintf(&b, "%d %s: %d", k, LedgerKindNames[k], t.ByKind[k])
		if detail := FormatCardSources(t.BySource[k]); detail != "" {
			fmt.Fprintf(&b, " — %s", detail)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Subscribed alerts and reminders (not decisions, not bugs): %d", t.ByKind[LedgerCatSubscribed])
	if detail := FormatCardSources(t.BySource[LedgerCatSubscribed]); detail != "" {
		fmt.Fprintf(&b, " — %s", detail)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "None of the six (each one a bug): %d", t.ByKind[LedgerCatNone])
	if detail := FormatCardSources(t.Bugs); detail != "" {
		fmt.Fprintf(&b, " — %s", detail)
	}
	b.WriteString(".\n")
	if t.Held > 0 {
		fmt.Fprintf(&b, "Held by push grading (not pushed to phone): %d", t.Held)
		if detail := FormatCardSources(t.HeldBySource); detail != "" {
			fmt.Fprintf(&b, " — %s", detail)
		}
		b.WriteByte('\n')
	}
	b.WriteString("For you, not the owner: settle what is none of the six with the supervisors or yourself, and do not pass this on to the owner.")
	if len(t.Bugs) > 0 {
		b.WriteString(" Each source above is a platform defect: hand each one, unless a task for it is open already, to the platform's supervisor as a task to fix where the card is made.")
	}
	return b.String()
}
