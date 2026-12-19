package prompts

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAskTodoNotesPreservesContextViewFallback(t *testing.T) {
	ix := proto.Interaction{
		SessionTitle: "Release planning",
		CreatedAt:    time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Questions:    []proto.Question{{Question: "Proceed?", Options: []proto.QuestionOption{{Label: "Wait"}}}},
		ContextView:  wire.ContextViewJSON(`{"title":"Rollout comparison","fallback":"The canary covers one region.","sections":[{"items":[{"type":"text","text":"One region"}]}]}`),
	}
	got := AskTodoNotes(i18n.En, time.UTC, ix)
	if summary, option := strings.Index(got, "The canary covers one region."), strings.Index(got, "Wait"); summary < 0 || option <= summary {
		t.Fatalf("notes did not put the fallback before the options: %q", got)
	}
	if strings.Contains(got, "Rollout comparison") {
		t.Fatalf("notes included the view title instead of just its fallback: %q", got)
	}
}
