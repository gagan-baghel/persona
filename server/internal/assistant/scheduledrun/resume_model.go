package scheduledrun

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ConversationPick is a kept conversation model pick as the apps get it (models.ModelPick).
type ConversationPick interface{ ProtoPick() *proto.ModelPick }

// PickSource reads conversation sid's pick on machine; false when it has none there (models.Component.ModelPickOf).
// ResolvePickedModelEffort is the catalog and effort check a conversation pick passes before it is sent
// (models.Component.ResolvePickedModelEffort): a model the launcher no longer offers or an effort it does not take is
// refused, and a logical model with a known variant folds to that variant.
type PickSource[P ConversationPick] interface {
	ModelPickOf(ctx context.Context, machine, sid string) (P, bool)
	ResolvePickedModelEffort(ctx context.Context, machine, launcher, model, effort string) (proto.CatalogModelMatch, error)
}

// ResumeBinding is the binding a scheduled run that goes on in its own conversation sid sends. The task's own model
// and effort (override: its record, its tier, or a launcher fallback's) win; what it leaves unset follows the model
// picked for that conversation (the chat's menu, Switch) before run, the defaults the execution resolved on launcher.
// Without the pick, a task that names no model resumed a conversation pinned to one on the launcher's default.
//
// run was checked against the catalog when the execution was resolved; what the pick adds is checked here the same
// way before dispatch, so a model since removed from the catalog or an effort the picked model does not take does not
// fail the run on the node. Only the part that fails falls back: an unsupported effort is dropped and the picked model
// kept, a model that is no longer offered goes back to run.
func ResumeBinding[P ConversationPick](ctx context.Context, picks PickSource[P], machine, sid, launcher string, run, override assistantwire.ModelBinding) assistantwire.ModelBinding {
	pick, picked := picks.ModelPickOf(ctx, machine, sid)
	if !picked {
		return run
	}
	want := resumeBinding(launcher, run, override, pick.ProtoPick())
	if want == run {
		return run
	}
	for _, try := range resumeFallbacks(run, override, want) {
		match, err := picks.ResolvePickedModelEffort(ctx, machine, launcher, try.Model, try.Effort)
		if err != nil {
			continue
		}
		if match.Folded {
			try.Model, try.Effort = match.ConcreteModel, ""
		}
		return try
	}
	return run
}

// resumeFallbacks lists the bindings ResumeBinding tries, most of the pick first: the pick's model and effort, then
// the pick's model with run's effort, then the pick's model with the launcher's default effort when the effort is not
// the task's own. run itself is the last resort and needs no second check.
func resumeFallbacks(run, override, want assistantwire.ModelBinding) []assistantwire.ModelBinding {
	out := []assistantwire.ModelBinding{want}
	if want.Model == run.Model {
		return out
	}
	add := func(effort string) {
		try := want
		try.Effort = effort
		if !slices.Contains(out, try) {
			out = append(out, try)
		}
	}
	add(run.Effort)
	if override.Effort == "" {
		add("")
	}
	return out
}

// resumeBinding is ResumeBinding's choice: task over conversation pick over resolved defaults. A pick for another
// launcher is left alone, since the conversation goes on with the launcher the execution resolved. The pick's effort
// only comes with its model, or when it names the model the run uses anyway or none.
func resumeBinding(launcher string, run, override assistantwire.ModelBinding, pick *proto.ModelPick) assistantwire.ModelBinding {
	if pick == nil || (pick.Launcher != "" && pick.Launcher != launcher) {
		return run
	}
	fromPick := false
	if override.Model == "" && pick.Model != "" {
		run.Model, fromPick = pick.Model, true
	}
	if override.Effort == "" && pick.Effort != "" && (fromPick || pick.Model == "" || pick.Model == run.Model) {
		run.Effort = pick.Effort
	}
	return run
}
