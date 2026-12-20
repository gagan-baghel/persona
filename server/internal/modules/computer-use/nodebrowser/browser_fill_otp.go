package nodebrowser

import (
	"time"

	"github.com/nwverse/persona/server/internal/node/nodekit"
)

// The TOTP codec is shared with the node root's Cua driver fill path and lives in node/nodekit; these keep the
// browser fill call sites and the moved tests on their original names.
var errNotOTP = nodekit.ErrNotOTP

func currentCode(value []byte, now time.Time) (string, error) {
	return nodekit.CurrentCode(value, now)
}
