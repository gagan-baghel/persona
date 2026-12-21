package scheduledrun

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type testPick struct {
	machine string
	pick    proto.ModelPick
}

func (p testPick) ProtoPick() *proto.ModelPick { return &p.pick }

// testPicks keeps picks by session id, each for one computer, as models.Component.ModelPickOf reads them.
type testPicks map[string]testPick

func (b testPicks) ModelPickOf(_ context.Context, machine, sid string) (testPick, bool) {
	p, ok := b[sid]
	return p, ok && p.machine == machine
}

// testPicks offers every model and effort; catalogPicks narrows that to a catalog.
func (testPicks) ResolvePickedModelEffort(context.Context, string, string, string, string) (proto.CatalogModelMatch, error) {
	return proto.CatalogModelMatch{}, nil
}

// catalogPicks checks picks against a catalog the way models.Component.ResolvePickedModelEffort does: a model it does
// not list is refused, so is an effort the model does not take, and a logical model folds to its listed variant.
type catalogPicks struct {
	testPicks
	efforts map[string][]string // model → efforts it takes; nil takes none
	folds   map[string]string   // logical model → the concrete variant it folds to
	machine string              // the computer the check must be asked about
	checked []assistantwire.ModelBinding
}

func (c *catalogPicks) ResolvePickedModelEffort(_ context.Context, machine, launcher, model, effort string) (proto.CatalogModelMatch, error) {
	c.checked = append(c.checked, assistantwire.ModelBinding{Provider: "launcher." + launcher, Model: model, Effort: effort})
	if machine != c.machine {
		return proto.CatalogModelMatch{}, errors.New("checked on another computer")
	}
	if concrete, ok := c.folds[model]; ok {
		return proto.CatalogModelMatch{Matched: true, ConcreteModel: concrete, Folded: true}, nil
	}
	efforts, listed := c.efforts[model]
	switch {
	case model != "" && !listed:
		return proto.CatalogModelMatch{}, errors.New("model not offered")
	case effort != "" && !slices.Contains(efforts, effort):
		return proto.CatalogModelMatch{EffortUnsupported: true}, errors.New("effort unsupported")
	}
	return proto.CatalogModelMatch{Matched: model != "", ConcreteModel: model}, nil
}

// A routine that names no model resumes its conversation on the model picked for it, not the launcher's default;
// a routine that names one keeps its own. Effort follows the same order.
func TestResumeBindingPrefersTaskThenConversationPick(t *testing.T) {
	pinned := proto.ModelPick{Launcher: "claude", Model: "pinned-model", Effort: "medium"}
	bare := assistantwire.ModelBinding{Provider: "launcher.claude"}
	for _, tc := range []struct {
		name     string
		run      assistantwire.ModelBinding
		override assistantwire.ModelBinding
		pick     proto.ModelPick
		want     assistantwire.ModelBinding
	}{
		{"no task model follows the pick", bare, assistantwire.ModelBinding{}, pinned,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "medium"}},
		{"pick over an inherited default", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "low"}, assistantwire.ModelBinding{}, pinned,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "medium"}},
		{"task model wins", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model", Effort: "high"},
			assistantwire.ModelBinding{Model: "task-model", Effort: "high"}, pinned,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model", Effort: "high"}},
		{"task model without effort leaves the pick's effort for another model", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model"},
			assistantwire.ModelBinding{Model: "task-model"}, pinned,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model"}},
		{"task effort only takes the pick's model", assistantwire.ModelBinding{Provider: "launcher.claude", Effort: "high"},
			assistantwire.ModelBinding{Effort: "high"}, pinned,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "high"}},
		{"effort-only pick", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model"}, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Effort: "xhigh"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "xhigh"}},
		{"pick for another launcher is left alone", bare, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "codex", Model: "other-model", Effort: "high"}, bare},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picks := testPicks{"own-chat": {machine: "mac", pick: tc.pick}}
			if got := ResumeBinding(t.Context(), picks, "mac", "own-chat", "claude", tc.run, tc.override); got != tc.want {
				t.Fatalf("ResumeBinding = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Without a pick for the conversation on its computer, the run keeps the defaults it resolved.
func TestResumeBindingWithoutAPickKeepsTheResolvedDefaults(t *testing.T) {
	run := assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "low"}
	picks := testPicks{
		"elsewhere":  {machine: "other", pick: proto.ModelPick{Launcher: "claude", Model: "elsewhere-model", Effort: "high"}},
		"other-chat": {machine: "mac", pick: proto.ModelPick{Launcher: "claude", Model: "unrelated-model"}},
	}
	for _, sid := range []string{"elsewhere", "unpicked"} {
		if got := ResumeBinding(t.Context(), picks, "mac", sid, "claude", run, assistantwire.ModelBinding{}); got != run {
			t.Fatalf("%s: ResumeBinding = %+v, want %+v", sid, got, run)
		}
	}
}

// A pick taken over at resume passes the same catalog and effort check as one sent from the chat, and only the part
// that fails falls back: a model removed from the catalog goes back to the run's defaults, an effort the picked model
// does not take is dropped while the model is kept, and a valid pick is kept whole (folded like any other pick).
func TestResumeBindingChecksTheConversationPick(t *testing.T) {
	run := assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "low"}
	efforts := map[string][]string{
		"default-model": {"low", "medium", "high"},
		"pinned-model":  {"low", "medium", "high"},
		"no-effort":     nil,
	}
	for _, tc := range []struct {
		name     string
		run      assistantwire.ModelBinding
		override assistantwire.ModelBinding
		pick     proto.ModelPick
		want     assistantwire.ModelBinding
	}{
		{"valid pick is kept", run, assistantwire.ModelBinding{}, proto.ModelPick{Launcher: "claude", Model: "pinned-model", Effort: "high"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "high"}},
		{"model removed from the catalog falls back to the defaults", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "retired-model", Effort: "high"}, run},
		{"model removed from the catalog without an effort falls back to the defaults", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "retired-model"}, run},
		{"unsupported effort is dropped and the picked model kept", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "pinned-model", Effort: "xhigh"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "low"}},
		{"inherited effort the picked model does not take is dropped", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "no-effort"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "no-effort"}},
		{"picked effort neither model takes leaves the model to the launcher's default effort", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "no-effort", Effort: "high"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "no-effort"}},
		{"the task's own effort is never dropped for the pick's model", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "high"},
			assistantwire.ModelBinding{Effort: "high"}, proto.ModelPick{Launcher: "claude", Model: "no-effort"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "high"}},
		{"unsupported effort-only pick keeps the defaults", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Effort: "xhigh"}, run},
		{"supported effort-only pick is kept", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Effort: "medium"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "medium"}},
		{"logical pick folds to its variant", run, assistantwire.ModelBinding{},
			proto.ModelPick{Launcher: "claude", Model: "logical-model", Effort: "high"},
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "logical-model-high"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picks := &catalogPicks{
				testPicks: testPicks{"own-chat": {machine: "mac", pick: tc.pick}},
				efforts:   efforts,
				folds:     map[string]string{"logical-model": "logical-model-high"},
				machine:   "mac",
			}
			if got := ResumeBinding(t.Context(), picks, "mac", "own-chat", "claude", tc.run, tc.override); got != tc.want {
				t.Fatalf("ResumeBinding = %+v, want %+v (checked %+v)", got, tc.want, picks.checked)
			}
		})
	}
}

// The resolved defaults were checked when the execution was resolved: without a pick, or with one that changes
// nothing, the resume asks the catalog nothing more.
func TestResumeBindingDoesNotRecheckTheDefaults(t *testing.T) {
	run := assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "low"}
	for _, pick := range []proto.ModelPick{
		{Launcher: "claude", Model: "default-model", Effort: "low"},
		{Launcher: "codex", Model: "other-model"},
	} {
		picks := &catalogPicks{testPicks: testPicks{"own-chat": {machine: "mac", pick: pick}}, machine: "mac"}
		for _, sid := range []string{"own-chat", "unpicked"} {
			if got := ResumeBinding(t.Context(), picks, "mac", sid, "claude", run, assistantwire.ModelBinding{}); got != run || len(picks.checked) > 0 {
				t.Fatalf("%s %+v: ResumeBinding = %+v, checked %+v; want %+v unchecked", sid, pick, got, picks.checked, run)
			}
		}
	}
}
