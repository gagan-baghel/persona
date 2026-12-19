//go:build !persona_without_imessage && !persona_core_only

package node

import (
	"github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/internal/node/imessageport"
)

// The built-in fallback and the Darwin program share the same read-only handler.
func init() { imessageport.Provide(imessage.ServeLocal) }
