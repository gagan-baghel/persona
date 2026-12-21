package assistant

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/sceneuse"
)

// Using information by scene is internal/assistant/sceneuse's (docs/assistant/health.md "Using information by
// scene"). The root keeps its own names for the library's types and constants, which its files and tests use; the
// Tables the rules read, built from track_kinds.go's wire maps, which the kinds' check (tightensUsage) reads too; the
// extensions' grant, whose Hides is the knowledge base's DocGrant (extension_trust.go); and policyOf, which sums the
// rules up as the root's TrackPolicy.

type (
	scene     = sceneuse.Scene
	usageRule = sceneuse.UsageRule
	infoUse   = sceneuse.InfoUse
)

const (
	sceneSourceTrack = sceneuse.SceneSourceTrack
	sceneElsewhere   = sceneuse.SceneElsewhere
	sceneHandOff     = sceneuse.SceneHandOff
	sceneLockScreen  = sceneuse.SceneLockScreen
	sceneOthers      = sceneuse.SceneOthers
	sceneExtension   = sceneuse.SceneExtension
	sceneKBWrite     = sceneuse.SceneKBWrite
)

const (
	usageAllow    = sceneuse.UsageAllow
	usageRelevant = sceneuse.UsageRelevant
	usageMinimal  = sceneuse.UsageMinimal
	usageRedact   = sceneuse.UsageRedact
	usageConfirm  = sceneuse.UsageConfirm
	usageDeny     = sceneuse.UsageDeny
)

// scenes are the seven scenes in their order (sceneuse.Scenes). Only the root's tests read it.
var scenes = sceneuse.Scenes()

// usageTables are track_kinds.go's wire names of the scenes and the rules, and its category for every category: the
// maps the kinds' check reads, not a copy.
var usageTables = sceneuse.NewTables(trackUsageScenes, trackUsageRules, trackKindAll)

// usage is what info may do in scene sc (sceneuse's Usage, on usageTables); grant is the reading extension's, for
// sceneExtension only.
func usage(info infoUse, sc scene, grant extensionGrant) usageRule {
	return usageTables.Usage(info, sc, grant)
}

// baseUsage is usage before the track's rules (sceneuse.BaseUsage). Only track_settings_test.go calls it.
func baseUsage(info infoUse, sc scene, grant extensionGrant) usageRule {
	return sceneuse.BaseUsage(info, sc, grant)
}

// extensionGrant is what an extension may read (sceneExtension): an extension the user owns (trust owner, such as
// their memory extension) reads everything; a third-party one reads the sensitive categories the user granted it.
type extensionGrant struct {
	Owner      bool
	Categories []string
}

// Covers: g lets an extension read information of cats, every one of which it was granted (all known).
func (g extensionGrant) Covers(info infoUse) bool {
	if g.Owner {
		return true
	}
	if !info.Known {
		return false
	}
	for _, c := range info.Categories {
		if !slices.Contains(g.Categories, c) {
			return false
		}
	}
	return true
}

// policyOf sums up usage for information info as the switches the call sites read (TrackPolicy), each the rule of one
// scene: the lock screen redacts, a third-party extension without grants is denied, the knowledge base is denied, a
// hand-off is confirmed, and outside its track it is used only when on topic (which keeps the main chat's file tools
// out of its track's directory). A switch is on for its rule or any stricter one, so a track rule that tightens a scene
// past it (deny on the lock screen, say) never turns it off.
func policyOf(info infoUse) TrackPolicy {
	return TrackPolicy{
		Redact:             usage(info, sceneLockScreen, extensionGrant{}) >= usageRedact,
		HideFromExtensions: usage(info, sceneExtension, extensionGrant{}) == usageDeny,
		NoKBWrite:          usage(info, sceneKBWrite, extensionGrant{}) == usageDeny,
		ConfirmOutbound:    usage(info, sceneHandOff, extensionGrant{}) >= usageConfirm,
		DenyMainRead:       usage(info, sceneElsewhere, extensionGrant{}) >= usageMinimal,
	}
}
