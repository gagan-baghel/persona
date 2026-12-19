package models

import (
	"context"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// AssistantStartSpeed is the speed a new assistant conversation started on a preset runs at: the preset's faster
// speed when its launcher runs Codex, which takes it as the native service_tier before the first turn (#6240). No other
// assistant conversation takes a start speed (node/assistant.go refuses one), so those start at the launcher's own
// speed and say so rather than refusing a preset that otherwise fits.
type AssistantStartSpeed struct {
	asked, applied string
}

// AssistantStartSpeedOf is what a new assistant conversation on preset starts at on machine.
func (c *Component) AssistantStartSpeedOf(ctx context.Context, machine string, preset ModelTier) AssistantStartSpeed {
	if !proto.FasterSpeed(preset.Speed) || preset.Launcher == "" {
		return AssistantStartSpeed{}
	}
	out := AssistantStartSpeed{asked: preset.Speed}
	if c.LauncherAgent(ctx, machine, preset.Launcher) == "codex" {
		out.applied = preset.Speed
	}
	return out
}

// ServiceTier is the native tier the start requests; "" requests none.
func (s AssistantStartSpeed) ServiceTier() string { return proto.CodexServiceTier(s.applied) }

// Speed is the faster speed the conversation starts at; "" for the launcher's own.
func (s AssistantStartSpeed) Speed() string { return s.applied }

// Note is the answer's sentence, with a leading space, for a preset speed that was not applied; "" otherwise.
func (s AssistantStartSpeed) Note(lang i18n.Lang) string {
	if s.asked == "" || s.applied != "" {
		return ""
	}
	return " " + i18n.T(lang, "assistant-conversations.speed_not_applied", i18n.Args{"speed": s.asked})
}
