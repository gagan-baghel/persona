package node

import (
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// canonicalizeFoldInteraction rewrites a runtime permission interaction that
// asks for a folded meta-tool (persona_tool_call or the historical
// persona_call alias) into the real inner tool identity before the card is
// sent and before AlwaysKeys are computed (#23568). The pure mapping
// lives in compat and is shared with the CC hook path, tool-view correlation
// and the Codex live-tool reader; this helper additionally refreshes the card
// summary when the runtime supplied none. Malformed envelopes are left untouched
// so the request fails closed on the meta name.
func canonicalizeFoldInteraction(ix *proto.Interaction) {
	if ix == nil {
		return
	}
	inner, innerArgs, ok := compat.FoldInnerCall(ix.ToolName, ix.ToolInput)
	if !ok {
		return
	}
	ix.ToolName = compat.FoldCanonicalName(ix.ToolName, ix.ToolInput)
	ix.ToolInput = innerArgs
	if strings.TrimSpace(ix.Summary) == "" {
		ix.Summary = toolSummary(inner, innerArgs)
	}
}
