package taskcaps

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func fullCapabilities() []string {
	return []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskInbox,
		assistantwire.CapabilityTaskDecisionLater, assistantwire.CapabilityTaskSearch,
		assistantwire.CapabilityTaskSummaryV2, assistantwire.CapabilityTaskRounds,
		assistantwire.CapabilityTaskWriteAckV2,
	}
}

func TestPresencePredicates(t *testing.T) {
	all := Of(true, fullCapabilities())
	if !all.Contracts() || !all.Writes() || !all.Inbox() || !all.DecisionLater() || !all.Search() ||
		!all.SummaryV2() || !all.Rounds() || !all.WriteAckV2() {
		t.Fatalf("the full capability set must offer every predicate: %+v", all)
	}

	var none Presence
	if none.Contracts() || none.Writes() || none.Inbox() || none.DecisionLater() || none.Search() ||
		none.SummaryV2() || none.Rounds() || none.WriteAckV2() {
		t.Fatal("the zero presence offers no task capability")
	}

	// The contract needs both the kernel opt-in and the contract + read-route names.
	if withoutKernel := Of(false, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
	}); withoutKernel.Contracts() {
		t.Fatal("contracts reported without the kernel snapshot opt-in")
	}
	withoutRead := Of(true, []string{assistantwire.CapabilityTaskContracts})
	if withoutRead.Contracts() || withoutRead.Writes() {
		t.Fatal("contracts reported without the read-route capability")
	}
	// Finer caps never stand alone: writes need the contract, search and rounds too.
	stripped := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSearch, assistantwire.CapabilityTaskSummaryV2,
	})
	if !stripped.Writes() || stripped.Inbox() || stripped.DecisionLater() || !stripped.Search() ||
		!stripped.SummaryV2() || stripped.Rounds() || stripped.WriteAckV2() {
		t.Fatalf("predicate layering wrong: %+v", stripped)
	}
	// WriteAckV2 needs the write-route capability itself, not just the ack name.
	ackWithoutWrites := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteAckV2,
	})
	if ackWithoutWrites.WriteAckV2() {
		t.Fatal("write-ack v2 reported without the write-routes capability")
	}
}

func TestAggregateFollowsEveryManager(t *testing.T) {
	full := Of(true, fullCapabilities())
	// A manager that connected before the contract exists: no contract names at all.
	noContract := Of(true, []string{assistantwire.CapabilityConfigOwn})
	// An older manager: writes/search present, but neither the v2 summary nor the rounds page nor the v2 ack.
	older := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSearch,
	})

	contracts, writes, search, summaryV2, rounds, writeAckV2 := Aggregate([]Presence{full, full})
	if !contracts || !writes || !search || !summaryV2 || !rounds || !writeAckV2 {
		t.Fatalf("all-full aggregate = %v %v %v %v %v %v, want every flag",
			contracts, writes, search, summaryV2, rounds, writeAckV2)
	}

	// One manager without the contract suppresses the whole negotiated list.
	if contracts, _, _, _, _, _ := Aggregate([]Presence{full, noContract}); contracts {
		t.Fatal("contracts true while a manager lacks the contract")
	}

	// One older manager drops only the summary_v2, rounds and write_ack_v2 flags, keeping the shared older flags.
	contracts, writes, search, summaryV2, rounds, writeAckV2 = Aggregate([]Presence{full, older})
	if !contracts || !writes || !search || summaryV2 || rounds || writeAckV2 {
		t.Fatalf("aggregate with an older manager = contracts %v writes %v search %v summaryV2 %v rounds %v writeAckV2 %v",
			contracts, writes, search, summaryV2, rounds, writeAckV2)
	}

	// One manager without search drops search but keeps summary_v2, rounds and write_ack_v2.
	searchMissing := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSummaryV2,
		assistantwire.CapabilityTaskRounds, assistantwire.CapabilityTaskWriteAckV2,
	})
	contracts, writes, search, summaryV2, rounds, writeAckV2 = Aggregate([]Presence{full, searchMissing})
	if !contracts || !writes || search || !summaryV2 || !rounds || !writeAckV2 {
		t.Fatalf("aggregate without search = contracts %v writes %v search %v summaryV2 %v rounds %v writeAckV2 %v",
			contracts, writes, search, summaryV2, rounds, writeAckV2)
	}

	// One manager without rounds drops only rounds while summary_v2 and write_ack_v2 stay.
	roundsMissing := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSearch,
		assistantwire.CapabilityTaskSummaryV2, assistantwire.CapabilityTaskWriteAckV2,
	})
	contracts, writes, search, summaryV2, rounds, writeAckV2 = Aggregate([]Presence{full, roundsMissing})
	if !contracts || !writes || !search || !summaryV2 || rounds || !writeAckV2 {
		t.Fatalf("aggregate without rounds = contracts %v writes %v search %v summaryV2 %v rounds %v writeAckV2 %v",
			contracts, writes, search, summaryV2, rounds, writeAckV2)
	}

	// One manager without the v2 write ack drops only that flag while rounds and summary_v2 stay.
	ackMissing := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSearch,
		assistantwire.CapabilityTaskSummaryV2, assistantwire.CapabilityTaskRounds,
	})
	contracts, writes, search, summaryV2, rounds, writeAckV2 = Aggregate([]Presence{full, ackMissing})
	if !contracts || !writes || !search || !summaryV2 || !rounds || writeAckV2 {
		t.Fatalf("aggregate without write-ack v2 = contracts %v writes %v search %v summaryV2 %v rounds %v writeAckV2 %v",
			contracts, writes, search, summaryV2, rounds, writeAckV2)
	}

	// An empty roster has no participants, so the contract is not published.
	if contracts, _, _, _, _, _ := Aggregate(nil); contracts {
		t.Fatal("aggregate of an empty roster must not publish the contract")
	}
}

func TestFeaturesOrdersAndGates(t *testing.T) {
	full := Of(true, fullCapabilities())
	wantFull := []string{
		assistantwire.CapabilityTaskContracts,
		assistantwire.CapabilityTaskWriteRoutes,
		assistantwire.CapabilityTaskSearch,
		assistantwire.CapabilityTaskSummaryV2,
		assistantwire.CapabilityTaskRounds,
		assistantwire.CapabilityTaskWriteAckV2,
	}
	if got := Features([]Presence{full, full}); !slices.Equal(got, wantFull) {
		t.Fatalf("full Features = %v, want %v in protocol order", got, wantFull)
	}

	// An older manager drops only the newer flags; the shared order of what remains is preserved.
	older := Of(true, []string{
		assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes,
		assistantwire.CapabilityTaskWriteRoutes, assistantwire.CapabilityTaskSearch,
	})
	wantOlder := []string{
		assistantwire.CapabilityTaskContracts,
		assistantwire.CapabilityTaskWriteRoutes,
		assistantwire.CapabilityTaskSearch,
	}
	if got := Features([]Presence{full, older}); !slices.Equal(got, wantOlder) {
		t.Fatalf("older-mixed Features = %v, want %v", got, wantOlder)
	}

	// A manager without the contract suppresses the whole list.
	noContract := Of(true, []string{assistantwire.CapabilityConfigOwn})
	if got := Features([]Presence{full, noContract}); got != nil {
		t.Fatalf("Features with a contract-less manager = %v, want nil", got)
	}
	if got := Features(nil); got != nil {
		t.Fatalf("Features of an empty roster = %v, want nil", got)
	}
}
