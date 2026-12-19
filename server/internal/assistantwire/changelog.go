package assistantwire

import (
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/changelogwire"
)

const MethodChangelogSummary = "assistant.changelog_summary"

var ChangelogSummaryMethod = buswire.Method[ChangelogSummaryInput, ChangelogSummaryDraft]{Name: MethodChangelogSummary}

// These Settings v2 keys are owned by the Assistant manager.
const (
	OrchestrationPolicySettingKey = "assistant.orchestration_policy"
	AgentCommunicationSettingKey  = "assistant.agent_communication"
	StandingAuthSettingKey        = "assistant.standing_authorizations"
)

type ChangelogSummaryInput struct {
	Locale   string                    `json:"locale"`
	Changes  []ChangelogSummaryChange  `json:"changes"`
	Settings []ChangelogSummarySetting `json:"settings"`
}

type ChangelogSummaryChange struct {
	Kind     changelogwire.ChangeKind `json:"kind"`
	Title    string                   `json:"title"`
	PRNumber int                      `json:"pr_number,omitempty"`
}

type ChangelogSummarySetting struct {
	Key          string                     `json:"key"`
	Description  string                     `json:"description"`
	SettingsPath string                     `json:"settings_path"`
	Enabled      changelogwire.SettingState `json:"enabled,omitzero"`
}

type ChangelogSummaryDraft struct {
	Highlights []ChangelogHighlightDraft `json:"highlights"`
}

// Only candidate keys and PR numbers come back from the model. The Hub supplies all actions, URLs and current state.
type ChangelogHighlightDraft struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	PRNumber    int    `json:"pr_number,omitempty"`
	SettingKey  string `json:"setting_key,omitempty"`
}
