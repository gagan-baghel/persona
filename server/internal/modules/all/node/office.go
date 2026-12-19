//go:build !persona_without_office && !persona_core_only

package node

import (
	"github.com/nwverse/persona/server/extensions/office"
	"github.com/nwverse/persona/server/internal/nodecmd/commandport"
)

// The Office files module: `personad office …` writes Word, PowerPoint and Excel files and reads them back
// (docs/assistant/office.md).
func init() {
	commandport.AddCommand("office", office.Usage, office.Run)
}
