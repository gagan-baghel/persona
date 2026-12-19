package assistant

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/trackdispatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Track kinds (#13472, docs/assistant/health.md "Tracks and kinds"). A kind is what its tracks do: a config whose every
// field picks one of the options defined here (a new option is a code change; a new combination is a new kind, config
// only). The built-in kinds are the manager's; the user's are rows (assistant_track_kinds). Nothing branches on a
// kind's name: every decision reads a field of the track's effective config (its kind's, with what the track sets).

// The core owns orchestration and the headless health policy. Domain-space
// kinds are declarative extension contributions.
const (
	trackKindOrchestration = "orchestration"
	trackKindHealth        = "health"
)

// The scenes and rules a kind's usage names (usage.go), by their wire names.
var (
	trackUsageScenes = map[string]scene{"source_track": sceneSourceTrack, "elsewhere": sceneElsewhere, "hand_off": sceneHandOff,
		"lock_screen": sceneLockScreen, "others": sceneOthers, "extension": sceneExtension, "kb_write": sceneKBWrite}
	trackUsageRules = map[string]usageRule{"allow": usageAllow, "relevant": usageRelevant, "minimal": usageMinimal,
		"redact": usageRedact, "confirm": usageConfirm, "deny": usageDeny}
)

// trackKindAll is a usage rule's category for every category, general and unknown information included.
const trackKindAll = "*"

// builtinKindConfigs contains only the core orchestration kind. Health keeps
// its own headless policy kind. Domain-space kinds come from enabled extensions.
func builtinKindConfigs() map[string]assistantwire.TrackKindConfig {
	attention := assistantwire.TrackAttention{PushCap: assistantwire.LevelP0, DeepDefault: "quick", EnterMode: "none"}
	return map[string]assistantwire.TrackKindConfig{
		trackKindOrchestration: {Schema: assistantwire.TrackKindSchema, Template: trackTemplateAssistant, Context: "engineering",
			DefaultCategories: []string{}, TagFocus: []string{}, Rhythms: []assistantwire.TrackRhythm{}, Attention: attention,
			Supervision: "leaders", Usage: []assistantwire.TrackUsageRule{}, Assembly: "assistant", Channels: []string{}},
		trackKindHealth: {Schema: assistantwire.TrackKindSchema, Template: trackTemplateHealth, Context: "track",
			DefaultCategories: []string{categoryHealth}, TagFocus: []string{categoryHealth}, Rhythms: []assistantwire.TrackRhythm{}, Attention: attention,
			Supervision: "none", Usage: []assistantwire.TrackUsageRule{{Scene: "kb_write", Category: "*", Rule: "deny"}}, Assembly: "track", Channels: []string{}},
	}
}

// builtinKindOrder lists the headless kinds the core owns.
var builtinKindOrder = []string{trackKindOrchestration, trackKindHealth}

// trackIconPattern is a design-system icon token's name: never an SF Symbol's (they have dots) or a color.
var trackIconPattern = lazyre.New(`^[a-z][a-zA-Z0-9_]{0,63}$`)

// validTrackIcon: icon is empty or a token name.
func validTrackIcon(icon string) bool { return icon == "" || trackIconPattern.MatchString(icon) }

// validKindSlug: slug may name a user's kind (a track's slug's rules, and not a built-in kind's).
func validKindSlug(slug string) bool {
	return identity.ValidTrackSlug(slug) && slug != trackKindOrchestration && slug != trackKindHealth
}

// errKindSchema is a kind config newer than this manager knows.
var errKindSchema = fmt.Errorf("the kind's config is newer than this assistant (schema above %d): update the assistant", assistantwire.TrackKindSchema)

func parseKindConfig(raw []byte) (assistantwire.TrackKindConfig, error) {
	return trackdispatch.ParseKindConfig(raw, normalKindConfig, errKindSchema)
}

func normalKindConfig(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error) {
	return trackdispatch.NormalKindConfig(c, trackTemplates, validTrackIcon, normalCategories, tightensUsage, errKindSchema)
}

// errUsageLooser is a usage rule looser than the assistant's own: a kind or a track can only tighten.
var errUsageLooser = errors.New("looser than the assistant's own rule: a kind or a track can only tighten how information is used")

// tightensUsage checks that u is at least as strict as usage's own rule for every piece of information it covers: of
// its category, or (for "*") of any category, general and unknown included, outside the track it came from.
func tightensUsage(u assistantwire.TrackUsageRule) error {
	sc, ok := trackUsageScenes[u.Scene]
	if !ok {
		return fmt.Errorf("scene: %q is not one", u.Scene)
	}
	rule, ok := trackUsageRules[u.Rule]
	if !ok {
		return fmt.Errorf("rule: %q is not one", u.Rule)
	}
	var floor usageRule
	switch {
	case u.Category == trackKindAll:
		floor = usage(infoUse{SourceTrack: "-"}, sc, extensionGrant{}) // unknown information: the strictest
	case slices.Contains(infoCategories, u.Category):
		floor = usage(infoUse{Categories: []string{u.Category}, Known: true, SourceTrack: "-"}, sc, extensionGrant{})
	default:
		return fmt.Errorf("category: %q is not an information category or %q", u.Category, trackKindAll)
	}
	if rule < floor {
		return errUsageLooser
	}
	return nil
}

func effectiveTrackConfig(kind assistantwire.TrackKindConfig, template string, cats []string, override []byte) (assistantwire.TrackKindConfig, error) {
	return trackdispatch.EffectiveTrackConfig(kind, template, cats, override, normalKindConfig, normalCategories)
}
