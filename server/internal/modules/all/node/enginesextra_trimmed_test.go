//go:build persona_without_engines_extra || persona_core_only

package node

import (
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/engineport"
)

// When the engines-extra module is compiled out (or the core-only build), the composition root's enginesextra.go is
// absent, so no BotMux provider is registered: the node core reads the port as absent and runs without BotMux.
func TestExtraBotmuxPortAbsentWhenTrimmed(t *testing.T) {
	if bm, on := engineport.GetBotmux(moduleswitch.Set{}); on {
		t.Fatalf("BotMux port provided in a trimmed build: %+v", bm)
	}
	// The default set must still be a valid (empty) answer, not a panic.
	if _, on := engineport.GetBotmux(moduleswitch.Off("engines-extra")); on {
		t.Fatal("BotMux port present under the off set in a trimmed build")
	}
}
