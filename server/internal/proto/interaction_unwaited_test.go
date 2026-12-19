package proto

import "testing"

func TestUnwaitedAcrossRestart(t *testing.T) {
	batch := Interaction{Kind: IxPermission, ToolName: "owner_action_batch", ApprovalBatchID: "oab_test",
		OwnerProposal: true, Resumable: true, NoExpiry: true}
	item := batch
	item.ToolName = "persona_settings"
	item.ApprovalItemID = "oai_test"
	nonPersistent := batch
	nonPersistent.NoExpiry = false
	withoutBatch := batch
	withoutBatch.ApprovalBatchID = ""
	nonResumable := batch
	nonResumable.Resumable = false
	questionProposal := batch
	questionProposal.Kind = IxQuestion
	withoutOwnerMarker := batch
	withoutOwnerMarker.OwnerProposal = false
	ordinary := Interaction{Kind: IxPermission, ToolName: "Bash"}
	detached := ordinary
	detached.Resumable = true
	detached.Detachable = true
	askLater := Interaction{Kind: IxQuestion, ToolName: "ask_user", Resumable: true}
	waitingAsk := Interaction{Kind: IxQuestion, ToolName: "ask_user"}

	for _, tc := range []struct {
		name string
		ix   Interaction
		want bool
	}{
		{"ask_user without waiting", askLater, true},
		{"persistent owner batch", batch, true},
		{"persistent owner item", item, true},
		{"non-persistent owner proposal", nonPersistent, false},
		{"owner proposal without a batch identity", withoutBatch, false},
		{"non-resumable owner proposal", nonResumable, false},
		{"owner proposal on a question", questionProposal, false},
		{"missing owner-proposal marker", withoutOwnerMarker, false},
		{"ordinary permission", ordinary, false},
		{"resumable detached approval", detached, false},
		{"waiting ask_user", waitingAsk, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ix.UnwaitedAcrossRestart(); got != tc.want {
				t.Fatalf("UnwaitedAcrossRestart() = %v, want %v", got, tc.want)
			}
		})
	}

	// The broader update policy must not change the ask_user-specific predicate used by channels.
	if batch.AskedWithoutWaiting() {
		t.Fatal("an owner-action proposal must not satisfy AskedWithoutWaiting")
	}
	if !askLater.AskedWithoutWaiting() {
		t.Fatal("ask_user without waiting lost AskedWithoutWaiting")
	}
}
