package assistant

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/changelogwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

func (s *Service) summarizeChangelog(ctx context.Context, input assistantwire.ChangelogSummaryInput) (assistantwire.ChangelogSummaryDraft, error) {
	for i := range input.Settings {
		setting := &input.Settings[i]
		switch setting.Key {
		case orchestrationPolicyKey:
			setting.Enabled = changelogwire.SettingStateFor(s.settings(ctx).autonomousOn())
		case agentCommunicationKey:
			if enabled, err := s.agentCommunicationEnabled(ctx); err == nil {
				setting.Enabled = changelogwire.SettingStateFor(enabled)
			}
		}
	}
	var draft assistantwire.ChangelogSummaryDraft
	data, err := json.Marshal(input)
	if err != nil {
		return draft, err
	}
	lang := i18n.Resolve(input.Locale).Or(i18n.Fallback)
	reply, err := s.models().PurposeModel(purposeTriage).Chat(ctx, ai.Request{
		System:    prompts.RenderChangelogSummary(prompts.ChangelogSummary{Language: string(lang), LanguageName: lang.Name()}),
		Messages:  []ai.Message{{Role: ai.RoleUser, Content: string(data)}},
		MaxTokens: 2400, BoundOutput: true, DisableThinking: true,
	})
	if err != nil {
		return draft, err
	}
	if reply.Truncated {
		return draft, ai.ErrTruncated
	}
	if err := json.Unmarshal([]byte(reply.Text), &draft); err != nil {
		return assistantwire.ChangelogSummaryDraft{}, err
	}
	return draft, nil
}
