//go:build !persona_without_outbound_style && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/outboundhook"
)

// TestOutboundStyleHookHintWiring pins the composition-root binding of the
// outbound-style extension's stable annotation codes onto Core's neutral card
// hints. The Core adapter never names these codes itself; this test is the
// drift guard that the one allowed mapping layer keeps them equivalent to the
// extension's emitted vocabulary (see server/extensions/outbound-style).
func TestOutboundStyleHookHintWiring(t *testing.T) {
	if got := outboundhook.ClassifyAnnotationCodes([]string{"style.group_review"}); !got.MissingDecisionAsk() || got.DialectResidual() {
		t.Fatalf("style.group_review must project only missing-decision, got %+v", got)
	}
	if got := outboundhook.ClassifyAnnotationCodes([]string{"style.dialect_residual"}); got.MissingDecisionAsk() || !got.DialectResidual() {
		t.Fatalf("style.dialect_residual must project only dialect-residual, got %+v", got)
	}
	if got := outboundhook.ClassifyAnnotationCodes([]string{"style.unknown_signal"}); got != (outboundhook.AnnotationClassification{}) {
		t.Fatalf("an unregistered code must project no hint, got %+v", got)
	}
}
