package larksync

import (
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var linkPattern = lazyre.New(syncalgo.LinkPattern)

// TokenFromURL returns the document, wiki or minutes token used by the knowledge base.
func TokenFromURL(u string) (kind, token string) { return syncalgo.TokenFromURL(u) }

func docLinkFromURL(u string) (objType, token string, ok bool) {
	typ, token, ok := syncalgo.DocLinkFromURL(u)
	return string(typ), token, ok
}

func trimLinkURL(u string) string { return syncalgo.TrimLinkURL(u) }

// MessageFingerprint matches messages across sync and gateway reads.
func MessageFingerprint(chatName, sender string, at time.Time, body string) string {
	return syncalgo.MessageFingerprint(chatName, sender, at, body)
}
