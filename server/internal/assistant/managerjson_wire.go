package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/ownconfig"
	"github.com/nwverse/persona/server/internal/proto"
)

// The root's side of manager.json's reader (internal/assistant/ownconfig): the names the root and its tests read it
// by. Each read takes supervise_batch.go's bound of assistant.supervision_batch_minutes.

// ownConfig is manager.json's sections (ownconfig.Config).
type ownConfig = ownconfig.Config

func readOwnConfig(file string) (ownConfig, error) {
	return ownconfig.Read(file, maxSupervisionBatchMinutes)
}

func readCommandGatePolicy(file string) (proto.CommandGatePolicy, error) {
	return ownconfig.ReadCommandGatePolicy(file, maxSupervisionBatchMinutes)
}
