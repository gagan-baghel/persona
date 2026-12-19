//go:build !windows

package nodecmd

import (
	"log"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/nodeupdate"
)

func adoptWindowsHandoverStartup(string, *log.Logger) string { return "" }

func configureResidentRuntimeHost(*node.RuntimeHost, string) {}

func spawnResidentReplacement(exe, _ string, _ *node.ResidentTransport, _ *node.RuntimeHost, logger *log.Logger) error {
	markRestart(logger)
	return nodeupdate.Restart(exe)
}
