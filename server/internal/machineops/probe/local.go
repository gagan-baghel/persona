package probe

import (
	"log"
	"os"
	"path/filepath"
)

// Local shares a toolchain cache across calls for one machine. The logger identifies
// an active log file to exclude from reclaimable space.
type Local struct {
	home, dir string
	logger    *log.Logger
	toolchain toolchainState
}

// NewLocal uses the caller's home and Persona data directory.
func NewLocal(home, dir string, logger *log.Logger) *Local {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if dir == "" && home != "" {
		dir = filepath.Join(home, ".persona")
	}
	return &Local{home: home, dir: dir, logger: logger}
}
