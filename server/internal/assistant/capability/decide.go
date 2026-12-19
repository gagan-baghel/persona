package capability

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Decide settles the card ix that a session at level raises, from the level alone (section 3.2.3). Inspecting, reading
// the network and reporting are within every level: they are allowed and never become a card. A write or leaving plan
// mode past a read-only level is refused with its reason, and never becomes a card or climbs a chain either. Anything
// else defers unless the node verified a write inside the granted workspace. The zero Level or Interaction is a defect.
func Decide(level Level, ix Interaction) Verdict {
	level.known("capability.Decide")
	if ix.interaction == 0 {
		defect.Raise("capability.Decide", "the zero Interaction")
	}
	switch ix {
	case InteractionInspect(), InteractionNetRead(), InteractionReport():
		return verdictAllow{}
	case InteractionWrite(), InteractionWorkspaceWrite():
		if ix == InteractionWorkspaceWrite() && level == LevelWorkspace() {
			return verdictAllow{}
		}
		if level == LevelReadonly() {
			return verdictDeny{reason: reasonReadonlyWrite()}
		}
	case InteractionLeavePlan():
		if level == LevelReadonly() {
			return verdictDeny{reason: reasonReadonlyPlanExit()}
		}
	}
	return verdictDefer{}
}
