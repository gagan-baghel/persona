package localext

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

var DigestPattern = lazyre.New(`^[0-9a-f]{64}$`)

// CheckPluginProgram validates the identity, version and optional digest of a
// node plugin program. It is the pure validation half of the plugin host; the
// identity slot/state transitions stay in the node root.
func CheckPluginProgram(p proto.PluginNodeProgram) error {
	if !extension.ValidID(p.ID.String()) {
		return fmt.Errorf("plugin id %q", p.ID)
	}
	if _, err := extension.ParseVersion(p.Version); err != nil {
		return fmt.Errorf("plugin %s version %q", p.ID, p.Version)
	}
	if p.Digest != "" && !DigestPattern.MatchString(p.Digest) {
		return fmt.Errorf("plugin %s digest", p.ID)
	}
	return nil
}
