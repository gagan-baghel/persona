package node

import (
	"slices"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

var errWebBundleReviewSession = i18n.Err("web-bundle.restricted_session")

func webBundleSessionReserved(ids ...string) bool {
	return slices.ContainsFunc(ids, extwire.IsWebBundleReviewSession)
}
