package kbwire

import "github.com/nwverse/persona/sdk/go/history"

// Handle kinds.
const (
	HandleEmail    = "email"
	HandlePhone    = "phone"
	HandleGitHub   = "github"
	HandleTelegram = "telegram"
	HandleLark     = "lark"
)

type Handle = history.Handle
