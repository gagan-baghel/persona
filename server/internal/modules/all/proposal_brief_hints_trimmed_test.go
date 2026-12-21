//go:build persona_without_proposal_brief || persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/outboundhook"
)

// TestProposalBriefHintAbsentWhenTrimmed locks the neutral degradation: in a
// core-only or proposal-brief-trimmed build the composition-root registration
// is compiled out, so the provider's proprietary stale code carries no Core
// card hint. The authoritative local account+scope ledger count still drives
// the document staleness signal independently.
func TestProposalBriefHintAbsentWhenTrimmed(t *testing.T) {
	got := outboundhook.ClassifyAnnotationCodes([]string{"brief.referenced_doc_stale"})
	if got != (outboundhook.AnnotationClassification{}) {
		t.Fatalf("trimmed/core-only build must leave brief.referenced_doc_stale unclassified, got %+v", got)
	}
}
