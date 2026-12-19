package sessionreview

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// What the session review uses of the root package's small helpers, here so it does not reach back for them. Each is a
// copy of the root's (named after it), which keeps its own.

// settingComparer is a store that writes a setting only when its revision is still expected, as the real store does;
// the book writes plainly to a store without it (the root's standing_authorizations.go, standingCASStore).
type settingComparer interface {
	CompareSetting(context.Context, string, int64, any) (bool, error)
}

// errGone is an answer to a card or question that is not there any more (answered, withdrawn, expired): final, the
// hub does not keep it to try again (the root's agents_work_act.go).
func errGone(id string) error {
	return &rpc.Error{Code: assistantwire.CodeGone, Message: "no card or question " + id + " any more"}
}

// errText is err's text, or that the node made none (the root's supervise_autoreview.go).
func errText(err error) string {
	if err == nil {
		return "the node made none"
	}
	return err.Error()
}

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
