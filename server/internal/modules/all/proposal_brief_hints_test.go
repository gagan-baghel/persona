//go:build !persona_without_proposal_brief && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/outboundhook"
)

// TestProposalBriefHookHintWiring pins the composition-root binding of the
// proposal-brief extension's stable annotation code onto Core's neutral
// document hint. The Core adapter never names this code itself; this test is
// the drift guard that the one allowed mapping layer stays equivalent to the
// vocabulary emitted by server/extensions/proposal-brief.
func TestProposalBriefHookHintWiring(t *testing.T) {
	got := outboundhook.ClassifyAnnotationCodes([]string{"brief.referenced_doc_stale"})
	if !got.ReferencedDocStale() {
		t.Fatalf("brief.referenced_doc_stale must project the neutral referenced-doc-stale hint, got %+v", got)
	}
	if got.MissingDecisionAsk() || got.DialectResidual() {
		t.Fatalf("document-stale code must not project message hints, got %+v", got)
	}
	// The binding is keyed by the exact provider code; an unrelated code stays neutral.
	if got := outboundhook.ClassifyAnnotationCodes([]string{"brief.unknown_signal"}); got != (outboundhook.AnnotationClassification{}) {
		t.Fatalf("an unregistered brief code must project no hint, got %+v", got)
	}
}
