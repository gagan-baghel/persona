package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/node/nodekit"
)

// These small wrappers keep the node root's existing call sites for helpers whose canonical implementation now lives
// in node/nodekit (shared with the computer-use module) or node/secgate. They are the root-side names the Cua and
// screen paths have always used.

// plistString reads one raw key from a macOS plist.
func plistString(ctx context.Context, plist, key string) string {
	return nodekit.PlistString(ctx, plist, key)
}

// currentCode computes the TOTP/code a secret fill puts in at now.
func currentCode(value []byte, now time.Time) (string, error) { return nodekit.CurrentCode(value, now) }

// scrubText hides session fill values in text; the redaction engine lives in node/secgate.
func scrubText(scrub *nodekit.SecretScrubber, text string) string { return nodekit.String(scrub, text) }
