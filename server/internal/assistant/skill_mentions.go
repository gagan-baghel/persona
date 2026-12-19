package assistant

import (
	"cmp"
	"context"

	"github.com/nwverse/persona/server/internal/assistant/tooltelemetry"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (s *Service) skillOwner() string { return cmp.Or(s.id, assistantwire.AssistantID) }

func (s *Service) capabilityInventory() tooltelemetry.Inventory {
	return tooltelemetry.NewInventory(s.device, s.session, s.assistantCwd, s.isGuest, s.call,
		func(ctx context.Context) assistantwire.Profile {
			cfg := s.settings(ctx)
			return assistantwire.Profile{MachineID: cfg.MachineID, Main: cfg.Main, MainMachineID: cfg.mainRouteMachine(), Launcher: cfg.Launcher}
		}, s.sendModel, func(ctx context.Context) i18n.Lang {
			return s.models().RequestCtxLang(ctx)
		}, func(ctx context.Context, space bool) assistantwire.PinnedSkillSelection {
			return s.fleet.telemetry.PinnedSkills(ctx, space, s.lang(ctx).Name())
		}, s.skillOwner, s.commandGate.WriteBoundary)
}

func (s *Service) skillCatalogFor(ctx context.Context, machine, sid string, params map[string]any) (assistantskills.Catalog, error) {
	return s.capabilityInventory().SkillCatalog(ctx, machine, sid, params)
}

func (s *Service) validateSkillSelections(ctx context.Context, machine, sid string, params map[string]any) error {
	return s.capabilityInventory().ValidateSkillSelections(ctx, machine, sid, params)
}

func (s *Service) validateTaskSelections(ctx context.Context, machine, sid string, params map[string]any, promptSelections bool) error {
	return s.capabilityInventory().ValidateTaskSelections(ctx, machine, sid, params, promptSelections)
}
