package models

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// No model in the request means the source's own default model, not "any model": a default pinned to another model
// of the same source is switched whatever its effort (review on #30049).
func TestSwitchAllPostgresNoModelMeansTheSourceDefault(t *testing.T) {
	for _, effort := range []string{"high", "low"} {
		t.Run("row effort "+effort, func(t *testing.T) {
			r := newOverrideRig(t)
			r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-old", Effort: effort})
			result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Effort: "high",
				DryRun: true, ExpectedRevision: r.catalog().OverridesRevision}))
			change, ok := switchChange(result, assistantwire.ModelSwitchTargetKindDefault, "assistant")
			if !ok || change.After.Model == "claude-old" || change.After.Effort != "high" {
				t.Fatalf("a default pinned to another model of the source was not switched to its default: %+v", result)
			}
		})
	}
}

func TestSwitchMatchesReadsAnEmptyModelAsTheSourceDefault(t *testing.T) {
	target := func(model, effort string) assistantwire.ModelBinding {
		return assistantwire.ModelBinding{Provider: "launcher.claude", Model: model, Effort: effort}
	}
	for _, tc := range []struct {
		name              string
		effective, target assistantwire.ModelBinding
		sourceDefault     string
		want              bool
	}{
		{"pinned elsewhere, same effort, default unknown", target("claude-old", "high"), target("", "high"), "", false},
		{"pinned elsewhere, other effort, default unknown", target("claude-old", "low"), target("", "high"), "", false},
		{"pinned elsewhere, same effort, default known", target("claude-old", "high"), target("", "high"), "claude-default", false},
		{"pinned to the default, same effort", target("claude-default", "high"), target("", "high"), "claude-default", true},
		{"pinned to the default, other effort", target("claude-default", "low"), target("", "high"), "claude-default", false},
		{"no model on either side", target("", "high"), target("", "high"), "", true},
		{"named model", target("claude-new", "high"), target("claude-new", "high"), "claude-default", true},
		{"other provider", assistantwire.ModelBinding{Provider: "launcher.codex", Effort: "high"}, target("", "high"), "", false},
	} {
		if got := switchMatches(tc.effective, tc.target, tc.sourceDefault); got != tc.want {
			t.Errorf("%s: switchMatches = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// An ordinary conversation made to follow the defaults follows them on its next message (the send path reads the
// mark), until a model is picked for it again.
func TestSwitchAllPostgresMarksTheConversationsItMakesFollow(t *testing.T) {
	r := newOverrideRig(t)
	r.put(ModelPicksKey, map[string]ModelPick{"session-1": {MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(10, 0).UTC()}})
	if r.c.FollowsDefaults(t.Context(), "server", "session-1") {
		t.Fatal("marked before any switch")
	}
	r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-other",
		ExpectedRevision: r.catalog().OverridesRevision}))
	if r.c.FollowsDefaults(t.Context(), "server", "session-1") {
		t.Fatal("marked without follow_defaults")
	}
	r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new", FollowDefaults: true,
		ExpectedRevision: r.catalog().OverridesRevision}))
	if !r.c.FollowsDefaults(t.Context(), "server", "session-1") || r.c.FollowsDefaults(t.Context(), "inbox", "session-1") {
		t.Fatal("not marked on its own machine after follow_defaults")
	}
	var stored map[string]followMark
	if _, err := r.db.Setting(t.Context(), FollowDefaultsKey, &stored); err != nil || stored["session-1"].MachineID != "server" {
		t.Fatalf("stored marks = %+v, %v", stored, err)
	}
	if err := r.c.SetModelPick(t.Context(), "session-1", &ModelPick{MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(20, 0).UTC()}); err != nil {
		t.Fatal(err)
	}
	if r.c.FollowsDefaults(t.Context(), "server", "session-1") {
		t.Fatal("still marked after a model was picked again")
	}
}
