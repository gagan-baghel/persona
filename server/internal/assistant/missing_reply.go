package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/missingreply"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// firstReplySendID is an internal ledger key. The first input can be vouched for by the
// hub's start request even though the node intentionally assigns it no client message ID.
const firstReplySendID = assistantwire.FirstMessageIDPrefix + "answer-again"

// missingReply is the root side of the missingreply component (#7891); spawned/start/fleet
// call the component directly. The edges are existing Service method values, so no root
// wrapper method is added per capability.
func (s *Service) missingReply() *missingreply.Component {
	return missingreply.New(missingreply.NewHost(s, s,
		missingreply.WithAfterSettle(s.afterSettle),
		missingreply.WithAppendFeedOnce(s.appendFeedOnce),
		missingreply.WithHeldBy(s.heldBy),
		missingreply.WithHistorySource(s.historySource),
		missingreply.WithQueuedFor(s.queuedFor),
		missingreply.WithSendParams(s.sendParams),
		missingreply.WithClaimReply(s.humanSent.claimReply),
	))
}
