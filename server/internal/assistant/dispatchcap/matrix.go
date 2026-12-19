package dispatchcap

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	PurposeMain      = "assistant.main"
	PurposeSupervise = "assistant.supervise"
	PurposeAgent     = "inbox.agent"
)

// Start options and purpose eligibility are independent. For example, TRAE
// accepts chat permissions through its app server but rejects terminal modes.
type launcherProfile struct {
	modes                                []string
	fixedModes, refuseMode               bool
	effort, codexEffort, apiReasoning    bool
	planPhase                            bool
	chatModes                            bool
	inboxModes                           proto.PermissionModeSet
	nativeInbox, nativeReview, companion bool
	headless, needsAssistant             bool
	nativeLark, larkExcluded             bool
}

// Unknown launchers pass options through to the node. An explicit advertised
// list overrides discovery defaults except for Claude and untyped launchers.
var standard = launcherProfile{modes: proto.PermissionModes, effort: true}

var profiles = map[string]launcherProfile{
	"":       {modes: proto.PermissionModes, fixedModes: true, effort: true, nativeInbox: true, nativeReview: true, headless: true, larkExcluded: true},
	"claude": {modes: proto.PermissionModes, fixedModes: true, effort: true, planPhase: true, nativeInbox: true, nativeReview: true, headless: true, nativeLark: true},
	"codex":  {modes: proto.PermissionModes, effort: true, codexEffort: true, apiReasoning: true, planPhase: true, nativeInbox: true, nativeReview: true, headless: true, nativeLark: true},
	"agy":    {modes: proto.PermissionModes, effort: true, companion: true, headless: true, needsAssistant: true, inboxModes: proto.PermissionModeSetOf(proto.ModeDefault, "acceptEdits", proto.ModeBypass)},
	"cursor": {modes: []string{proto.ModeDefault, "acceptEdits", proto.ModePlan, proto.ModeBypass}, effort: true, larkExcluded: true},
	"pi":     {larkExcluded: true},
	"omp":    {refuseMode: true, headless: true, needsAssistant: true},
	"traex":  {refuseMode: true, effort: true, codexEffort: true, chatModes: true, nativeInbox: true, larkExcluded: true},
}

func profile(agent string) launcherProfile {
	if p, ok := profiles[agent]; ok {
		return p
	}
	return standard
}

// Discovery supplies machine-specific facts. These rules decide which facts
// a purpose requires, including legacy untyped terminal launchers.
func KnownAgent(agent string) bool {
	_, ok := profiles[agent]
	return agent != "" && ok
}

func NativeInbox(agent string) bool           { return profile(agent).nativeInbox }
func NativeReview(agent string) bool          { return profile(agent).nativeReview }
func CompanionAgent(agent string) bool        { return profile(agent).companion }
func NeedsAssistantBackend(agent string) bool { return profile(agent).needsAssistant }
func HeadlessAgent(agent string) bool         { return profile(agent).headless }

func LarkAgentAllowed(agent string, runtime, assistant bool) bool {
	p := profile(agent)
	if runtime {
		return assistant && !p.chatModes
	}
	return !p.larkExcluded && (p.nativeLark || assistant)
}

func UsesChatModes(agent string) bool { return profile(agent).chatModes }

func StartTakesModes(agent string) bool  { return len(profile(agent).modes) > 0 }
func StartTakesEffort(agent string) bool { return profile(agent).effort }

// StartModesRefused is the refusal of a permission mode or effort the caller named for a launcher whose agent the node
// refuses them for (traex, omp); nil when it named none, or for a work agent, which the node starts without them.
func StartModesRefused(launcher, agent, permission, effort string) error {
	switch {
	case !profile(agent).refuseMode:
		return nil
	case permission != "":
		return fmt.Errorf("launcher %s runs %s, which takes no permission mode (%s): leave permission out; "+
			"set readonly true for a task that only reads, and its first message carries the read-only constraint", launcher, agent, permission)
	case effort != "" && !StartTakesEffort(agent):
		return fmt.Errorf("launcher %s runs %s, which takes no effort (%s): leave effort out", launcher, agent, effort)
	}
	return nil
}

// EffortLevels distinguishes native reasoning controls from managed Messages requests.
func EffortLevels(kind, agent string, launcher, messages bool) []string {
	p := profile(agent)
	levels := proto.EffortLevels
	if launcher && ((kind == "launcher" && p.codexEffort) || (kind == "api" && p.apiReasoning && !messages)) {
		levels = proto.CodexEffortLevels
	}
	if kind == "api" {
		return append(slices.Clone(levels), "off", "none")
	}
	return slices.Clone(levels)
}

func PermissionModes(agent string, listed proto.PermissionModeSet) []string {
	return slices.Clone(profile(agent).supportedModes(listed))
}

func (p launcherProfile) supportedModes(listed proto.PermissionModeSet) []string {
	if !p.fixedModes && listed != 0 {
		return listed.List()
	}
	return p.modes
}

func TraexChatPurpose(id string) bool {
	return id == "assistant" || id == PurposeMain || id == PurposeSupervise || id == "schedule" || strings.HasPrefix(id, "task.") || id == assistantwire.PurposeOwnerWordsProgress
}

func PermissionModeSupported(agent string, listed proto.PermissionModeSet, mode string) bool {
	return mode == "" || slices.Contains(profile(agent).supportedModes(listed), mode)
}

// Inbox TRAE uses the app-server's permission modes. Its terminal launcher has no mode setting.
// Inbox Antigravity (agy) forbids plan (rejects Persona MCP calls) and auto (cannot guarantee command gating and must
// never degrade to bypassPermissions).
func PermissionModeSupportedForPurpose(purpose, agent string, listed proto.PermissionModeSet, mode string) bool {
	if mode == "" {
		return true
	}
	p := profile(agent)
	if purpose == PurposeAgent && (mode == proto.ModePlan || p.inboxModes != 0 && !p.inboxModes.Has(mode)) {
		return false
	}
	if p.chatModes && (purpose == PurposeAgent || TraexChatPurpose(purpose)) {
		return slices.Contains(proto.PermissionModes, mode)
	}
	return PermissionModeSupported(agent, listed, mode)
}

// SpawnMode preserves a more restrictive launch preference within the verified
// ceiling. A missing preference cannot establish write authority.
func SpawnMode(ceiling, sessionMode, assignedMode string) string {
	mode := cmp.Or(sessionMode, assignedMode)
	if _, known := PermissionModeRank(mode); !known || !Covers(ceiling, "workspace") {
		return proto.ModePlan
	}
	if !Covers(ceiling, ModeRequiredCeiling(mode)) {
		return proto.ModeDefault
	}
	return mode
}
