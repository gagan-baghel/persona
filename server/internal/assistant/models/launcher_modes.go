package models

import "github.com/nwverse/persona/server/internal/assistant/dispatchcap"

func StartTakesModes(agent string) bool { return dispatchcap.StartTakesModes(agent) }

func StartTakesEffort(agent string) bool { return dispatchcap.StartTakesEffort(agent) }

func StartModesRefused(launcher, agent, permission, effort string) error {
	return dispatchcap.StartModesRefused(launcher, agent, permission, effort)
}
