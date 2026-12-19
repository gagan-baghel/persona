package assistant

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/skillimport"
	"github.com/nwverse/persona/server/internal/proto"
)

// skillImport is the skill import (internal/assistant/skillimport): a skill ZIP previewed, installed, cancelled,
// undone or looked up on the assistant's computer. It holds no state of its own, so each use makes it on the Service,
// a Service a test builds as a literal too.
func (s *Service) skillImport() *skillimport.Component {
	return skillimport.New(&skillImportHost{s, s})
}

// skillImportRoutes registers POST /api/v1/skills/import (service.go calls it). The handler is bound once, here; the
// component it is bound to holds only its Host, which reads the settings, the computer and the id when a request
// comes, so nothing it holds goes stale.
func (s *Service) skillImportRoutes() {
	s.handle("POST /api/v1/skills/import", s.skillImport().ImportSkill)
}

// toolSkillImport is the MCP tool skill_import (tools.go runs it).
func (s *Service) toolSkillImport(ctx context.Context, machine, self string, raw json.RawMessage) (string, error) {
	return s.skillImport().Tool(ctx, machine, self, raw)
}

// skillImportHost is the skill import's Host: the Service it forwards to, held in a field (platform_host.go says why).
type skillImportHost struct {
	platform.Base
	s *Service
}

var _ skillimport.Host = (*skillImportHost)(nil)

func (h *skillImportHost) Ask(ctx context.Context, ix proto.Interaction) (proto.Resolution, error) {
	return h.s.ask(ctx, ix)
}

func (h *skillImportHost) AssistantMachine(ctx context.Context) string {
	return h.s.settings(ctx).MachineID
}

func (h *skillImportHost) MissingAssistantMachine(ctx context.Context) error {
	return h.s.missingAssistantMachine(ctx)
}

func (h *skillImportHost) AssistantCwd(d Device) string { return h.s.assistantCwd(d) }

func (h *skillImportHost) AssistantRel() string { return h.s.assistantRel() }

func (h *skillImportHost) AssistantID() string { return h.s.id }

// SettingsChange is the settings' change lock (profile.go's settingsBook), handed out, not copied.
func (h *skillImportHost) SettingsChange() sync.Locker { return &h.s.prefs.change }
