package assistantwire

import "github.com/nwverse/persona/server/internal/proto"

type AgyPoolMode string

const (
	AgyPoolExplicit     AgyPoolMode = "explicit"
	AgyPoolAutoFallback AgyPoolMode = "auto_fallback"
	AgyPoolPooled       AgyPoolMode = "pooled"
)

func (m AgyPoolMode) CrossAccount() bool {
	return m == AgyPoolAutoFallback || m == AgyPoolPooled
}

type AgyProfileView struct {
	ID                   proto.AgyProfileID `json:"id,omitempty"`
	DisplayName          string             `json:"display_name,omitempty"`
	Launcher             string             `json:"launcher,omitempty"`
	Enabled              proto.OptionalBool `json:"enabled,omitzero"`
	SignedIn             proto.OptionalBool `json:"signed_in,omitzero"`
	DuplicateOf          string             `json:"duplicate_of,omitempty"`
	ActiveSessions       *int               `json:"active_sessions,omitempty"`
	IsolationMode        string             `json:"isolation_mode,omitempty"`
	PoolMode             AgyPoolMode        `json:"pool_mode,omitempty"`
	LoginCommand         string             `json:"login_command,omitempty"`
	HeadlessLoginCommand string             `json:"headless_login_command,omitempty"`
	Gemini5h             *float64           `json:"gemini_5h,omitempty"`
	ClaudeGPT5h          *float64           `json:"claude_gpt_5h,omitempty"`
}

type AgyProfiles struct {
	Profiles []AgyProfileView `json:"profiles,omitempty"`
	PoolMode AgyPoolMode      `json:"pool_mode,omitempty"`
}

type AgyProfileChange struct {
	ID                 proto.AgyProfileID `json:"id,omitempty"`
	DisplayName        *string            `json:"display_name,omitempty"`
	Enabled            proto.OptionalBool `json:"enabled,omitzero"`
	PoolMode           AgyPoolMode        `json:"pool_mode,omitempty"`
	ConfirmNonIsolated bool               `json:"confirm_non_isolated,omitempty"`
}

const (
	AgyProfilesListRPC   = "agy.profiles.list"
	AgyProfilesAddRPC    = "agy.profiles.add"
	AgyProfilesPatchRPC  = "agy.profiles.patch"
	AgyProfilesDeleteRPC = "agy.profiles.delete"
)
