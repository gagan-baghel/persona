//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTodoGetIncludesCriterionArtifacts(t *testing.T) {
	s, _, task := newSupervisedService(t)
	_, _, err := s.updateSupervision(context.Background(), task.ID, func(v *Supervision) bool {
		v.applyChecks([]ReviewCheck{{Criterion: v.DoneWhen[0], Met: true, Evidence: "Verified report", Artifacts: []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindPr, URL: "https://github.com/example/demo/pull/13", HeadOid: "checked-head"}}}}, time.Now().UTC(), "supervisor:conv1")
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	output, err := s.toolTodoGet(context.Background(), "box", "conv1", []byte(`{"id":"`+task.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Verified report", "artifacts:", `"kind":"pr"`, `"head_oid":"checked-head"`, `"url":"https://github.com/example/demo/pull/13"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q: %s", want, output)
		}
	}
}
