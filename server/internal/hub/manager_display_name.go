package hub

import (
	"context"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The built-in assistant's roster name is seeded as defaultBuiltinMgrName (the Chinese word for "assistant",
// created by assistant_process.go / setup_manager.go when unrenamed): the hub's source language was Simplified
// Chinese and the seed never followed the install or UI language. Existing hubs keep that stored name, so the roster
// projection presents the localized default for a request language while the stored value is still the untouched seed.
//
// An owner who explicitly renames the built-in assistant (PATCH /api/v1/managers/{id} with a name) sets
// managerBuiltinNameCustomKey; with that marker the stored name is the owner's choice and is never localized — even
// if they deliberately chose the same literal defaultBuiltinMgrName.
//
// One unavoidable limitation: hubs whose owner renamed the built-in to exactly defaultBuiltinMgrName BEFORE this
// marker existed have no record of the explicit action, so they are indistinguishable from the untouched seed and are
// localized. That one-time ambiguity is accepted; every rename from this build onward is recorded.

// managerBuiltinNameCustomKey marks that the built-in manager's name was explicitly saved by the owner via PATCH.
const managerBuiltinNameCustomKey = "managers.builtin_name_custom"

// managerDisplayName projects a manager's name for the request language. For the built-in manager whose stored name
// is still the untouched seed and which was never explicitly renamed, it returns the localized default
// (hub-managers.builtin_assistant_name). Every other name — an owner-chosen name (including an explicit choice of the
// seed literal), or a non-built-in manager — is returned as stored.
func managerDisplayName(l i18n.Lang, builtin bool, name string, explicitlyRenamed bool) string {
	if builtin && !explicitlyRenamed && name == defaultBuiltinMgrName {
		return i18n.T(l, "hub-managers.builtin_assistant_name")
	}
	return name
}

// builtinNameCustom reports whether the owner explicitly renamed the built-in manager (the marker written by the
// PATCH handler). A missing or unreadable marker means "not recorded as renamed".
func (h *Hub) builtinNameCustom(ctx context.Context) bool {
	s := h.managerStore()
	if s == nil {
		return false
	}
	var custom bool
	found, err := s.Setting(ctx, managerBuiltinNameCustomKey, &custom)
	return err == nil && found && custom
}
