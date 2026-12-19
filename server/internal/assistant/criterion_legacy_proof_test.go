//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestCriterionLegacyEvidenceWithoutRevisionNeverExpires(t *testing.T) {
	at := time.Now().UTC()
	proofAt := at.Add(-time.Hour)
	const ref = "https://github.com/example/demo/pull/13"
	for _, tc := range []struct {
		name      string
		artifacts []assistantwire.CriterionArtifact
	}{
		{"text only", nil},
		{"unpinned PR", []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindPr, URL: ref, Stale: true}}},
		{"build only", []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindDeploy, Build: "old-build", Stale: true}}},
		{"unversioned file", []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindFile, Path: "/tmp/report.html", Stale: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := Todo{criterionObservations: []assistantwire.CriterionArtifact{
				{Kind: assistantwire.CriterionArtifactKindPr, URL: ref, CurrentHeadOid: "new-head", ObservedState: "review", ObservedAt: at.Format(time.RFC3339Nano), VersionChangedAt: at.Format(time.RFC3339Nano)},
				{Kind: assistantwire.CriterionArtifactKindDeploy, CurrentBuild: "new-build", ObservedState: "not_in", ObservedAt: at.Format(time.RFC3339Nano), VersionChangedAt: at.Format(time.RFC3339Nano)},
			}}
			original := db.TodoCriterion{Criterion: "Delivery verified", State: "met", Evidence: "PR merged; merge commit included in old-build; screenshot reviewed", At: &proofAt, EvidenceAt: &proofAt, Artifacts: tc.artifacts, By: "supervisor:example"}
			got := criterionView(task, original)
			if got.State != "met" || slices.ContainsFunc(got.Artifacts, func(a assistantwire.CriterionArtifact) bool { return a.Stale }) {
				t.Fatalf("unversioned proof expired: %+v", got)
			}
			if got.Evidence != original.Evidence || got.By != original.By || len(got.Artifacts) != len(original.Artifacts) {
				t.Fatal("read projection rewrote legacy proof")
			}
		})
	}
}

func TestCriterionMergedReferenceWithCheckedMergeCommitRemainsMet(t *testing.T) {
	s, _, task := newSupervisedService(t)
	const delivery = "https://github.com/example/demo/pull/12"
	const reference = "https://github.com/example/demo/pull/13"
	const merge = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const originalHead = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	s.setTaskStage(context.Background(), task.ID, "deploy", delivery)
	at := time.Now().UTC().Add(-time.Hour)
	_, _, err := s.updateSupervision(context.Background(), task.ID, func(v *Supervision) bool {
		checks := completeReviewChecks(task)
		checks[1].Evidence = "Both PRs merged; checked merge commit is in old-build; screenshot reviewed"
		checks[1].Artifacts = []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindPr, URL: reference, HeadOid: merge}, {Kind: assistantwire.CriterionArtifactKindImage, Path: "/tmp/preview.png", MachineID: "box"}}
		v.applyChecks(checks, at, "supervisor:conv1")
		v.State = reviewUserCheck
		v.Reviews = []TaskReview{{At: at, Verdict: reviewAccepted, Checks: checks}}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	s.observeCriterionPR(context.Background(), task.ID, TodoPRStatus{URL: reference, State: "merged", HeadOID: originalHead, CheckedAt: time.Now().UTC()})
	raw := todoNow(s, task.ID)
	view := formatTodo(raw)
	if raw.Supervision.Criteria[1].State != "met" || view.Supervision.Criteria[1].State != "met" || view.Supervision.Criteria[1].Artifacts[0].Stale {
		t.Fatalf("merged reference invalidated check: %+v", view.Supervision.Criteria[1])
	}
	if raw.Supervision.Criteria[1].Artifacts[0].HeadOid != merge || raw.PRURL != delivery || slices.Contains(raw.PRs, reference) {
		t.Fatal("read observation rewrote evidence or promoted reference to delivery")
	}
	args, _ := json.Marshal(map[string]string{"id": task.ID})
	output, err := s.toolTodoGet(context.Background(), "box", "conv1", args)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`2. [met]`, `"head_oid":"` + merge + `"`, `"current_head_oid":"` + originalHead + `"`, `"observed_state":"merged"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("tool hid proof or projected pending, missing %q: %s", want, output)
		}
	}
}
