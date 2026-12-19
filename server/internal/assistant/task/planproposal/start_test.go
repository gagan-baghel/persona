package planproposal

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestWorkerPlanMessages(t *testing.T) {
	seen := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		body := WorkerRejection(lang)
		if body["code"] != "worker_plan_rejected" || body["error"] != i18n.T(lang, "assistant-tasks.worker_plan_rejected") {
			t.Fatalf("rejection in %s: %v", lang, body)
		}
		for _, key := range []string{"assistant-tasks.worker_plan_covered", "assistant-tasks.worker_plan_rejected"} {
			text := i18n.T(lang, key)
			if text == "" || text == key || seen[text] {
				t.Fatalf("missing translation: %s %s", lang, key)
			}
			seen[text] = true
		}
	}
}

func TestStartIndicesDisjoint(t *testing.T) {
	skip, allow, err := StartIndices(2, []int{0}, []int{1})
	if err != nil || !skip[0] || !allow[1] {
		t.Fatalf("indices: %v %v %v", skip, allow, err)
	}
	for _, pair := range [][2]int{{-1, 0}, {0, 2}, {1, 1}} {
		if _, _, err := StartIndices(2, []int{pair[0]}, []int{pair[1]}); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
}
