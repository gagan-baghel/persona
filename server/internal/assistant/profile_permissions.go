package assistant

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s *Service) managerIdentity() string {
	if s.id != "" {
		return s.id
	}
	return assistantwire.AssistantID
}

// New permission preferences require an explicit owner, including the default manager.
// A delayed settings save must not follow a changed roster default or page selection.
func (s *Service) explicitSettingsTarget(w http.ResponseWriter, r *http.Request) bool {
	return s.settingsTarget(w, r, true)
}

func (s *Service) settingsTarget(w http.ResponseWriter, r *http.Request, required bool) bool {
	return settings.RequireManager(w, r, s.managerIdentity(), required)
}

// permissionDefaults describes this manager's implemented scoped persistence and new-session
// inheritance contract. The hub must forward it unchanged, never infer it from its own version.
// Native execution remains the node's responsibility for both Claude and Codex.
type permissionDefaults struct {
	Version int      `json:"version"`
	Manager string   `json:"manager"`
	Modes   []string `json:"modes"`
}

func (s *Service) permissionDefaults() permissionDefaults {
	return permissionDefaults{Version: 1, Manager: s.managerIdentity(), Modes: append([]string(nil), proto.PermissionModes...)}
}
