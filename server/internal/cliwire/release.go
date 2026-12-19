package cliwire

// ReleaseCardRule is an opt-in, local provider mapping. BotID is an authenticated sender ID, never a display name.
// Path is an absolute path template with exactly one {scope} and {id}, each matching one unescaped segment.
// ReleaseBotID names an authenticated application sender.
type ReleaseBotID string

// ReleaseBotIDType is the verified sender identity kind: an application ID or an open ID.
type ReleaseBotIDType string

const (
	ReleaseBotIDAppID  ReleaseBotIDType = "app_id"
	ReleaseBotIDOpenID ReleaseBotIDType = "open_id"
)

type ReleaseCardRule struct {
	BotID     ReleaseBotID      `json:"bot_id"`
	BotIDType ReleaseBotIDType  `json:"bot_id_type"`
	Host      string            `json:"host"`
	Path      string            `json:"path"`
	Platform  string            `json:"platform"`
	Site      string            `json:"site"`
	Query     map[string]string `json:"query,omitempty"`
}
