// Package sceneuse decides what a piece of information may do where it is used (#7891): the rules of
// docs/assistant/health.md "Using information by scene", by the information's categories and the scene it goes to
// (usage.go).
//
// The wire names of a track's usage rules (assistantwire.TrackUsageRule: a scene's, a rule's, and "*" for every
// category) stay the assistant root package's, in its track_kinds.go, which checks each rule against them when a kind
// or a track is saved. Usage reads them from the Tables the root builds from those same maps (NewTables), so a name
// the check accepts is never one the rules ignore. The root keeps its own names for these types and constants as
// aliases (its sceneuse_wire.go), which the comments in usage.go use, beside the extensions' grant, which is a Grant.
//
//persona:layer library
package sceneuse

// Grant is what an extension may read (SceneExtension): Covers says whether it may read info, which BaseUsage asks
// only of sensitive information. The root's extensionGrant is one: an extension the user owns reads everything; a
// third-party one reads the sensitive categories the user granted it. A nil Grant covers nothing, as the root's zero
// grant covers no sensitive information.
type Grant interface {
	Covers(info InfoUse) bool
}

// Tables are the wire names Usage reads a track's rules by: its scenes', its rules', and all, the category a rule
// names to cover every category. They are the root's (track_kinds.go), shared and never copied (the package doc). The
// zero Tables knows no scene, so it applies no track rule.
type Tables struct {
	scenes map[string]Scene
	rules  map[string]UsageRule
	all    string
}

// NewTables is the Tables of the scenes and the rules by their wire names, with all the category that covers every
// category. It keeps the maps it is given, which nothing may change after.
func NewTables(scenes map[string]Scene, rules map[string]UsageRule, all string) Tables {
	return Tables{scenes: scenes, rules: rules, all: all}
}
