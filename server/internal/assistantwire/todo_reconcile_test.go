package assistantwire

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

func TestTodoReconcileDetailReconcileProposalJSON(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	total := 0
	detail := TodoReconcileDetail{TodoItemDetail: TodoItemDetail{Rounds: []TodoRound{}, RoundsTotal: &total},
		ReconcileProposals: []ReconcileProposal{{ID: "rcp_1", TodoID: wireids.TodoID("todo_1"), EvidenceGrade: ReconcileEvidenceGradeA,
			EvidenceKind: ReconcileEvidenceExternalComplete, Summary: "done", ProofRef: "https://proof.example/run-1",
			DeepLink: "https://hub.example/todos/todo_1", CreatedAt: at, State: ReconcileProposalProposed}}}
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["rounds"]; !ok {
		t.Fatalf("embedded detail fields were lost: %s", raw)
	}
	proposals, ok := doc["reconcile_proposals"].([]any)
	if !ok || len(proposals) != 1 {
		t.Fatalf("reconcile_proposals=%v", doc["reconcile_proposals"])
	}
	proposal := proposals[0].(map[string]any)
	if proposal["id"] != "rcp_1" || proposal["evidence_grade"] != "A" || proposal["deep_link"] != "https://hub.example/todos/todo_1" {
		t.Fatalf("proposal=%v", proposal)
	}
	if _, leaked := proposal["evidence_fingerprint"]; leaked {
		t.Fatal("internal fingerprint leaked into the read projection")
	}
}
