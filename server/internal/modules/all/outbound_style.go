//go:build !persona_without_outbound_style && !persona_core_only

package all

import (
	outboundstyle "github.com/nwverse/persona/server/extensions/outbound-style"
	"github.com/nwverse/persona/server/internal/assistant/outboundcomposeadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// outbound-style is a transitional built-in standard extension for the
// domain-neutral outbound hook (Tracking #34534, PR-3). It ships in-tree so the
// message-surface shadow parity migration can run against a real provider
// before the same-ID hand-off to the official extension repository. It is off
// by default: it only answers outbound.prepare/outbound.observe, the host runs
// it in shadow mode, and it never changes the authoritative send path.
func init() {
	// Composition-root wiring: tell the Core mode bridge which extension model
	// purpose owns the message domain. Core stays module-name-free.
	outboundcomposeadapt.RegisterModeBridgeTarget(
		"outbound-style",
		outboundcomposeadapt.ModeBridgeDomainCompose,
		assistantwire.ExtensionPurposePrefix+"outbound-style",
	)
	// Bind this extension's advisory annotation vocabulary onto Core's neutral
	// card hint categories. This is the one layer allowed to name the provider's
	// code namespace; the Core adapter only projects the neutral hints. The call
	// records a module switch seam, so a switched-off/trimmed module contributes
	// no classification.
	outboundhook.RegisterAnnotationHints("outbound-style", map[string]outboundhookwire.AnnotationHint{
		"style.group_review":     outboundhookwire.AnnotationHintMissingDecisionAsk,
		"style.dialect_residual": outboundhookwire.AnnotationHintDialectResidual,
	})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "outbound-style", Subcommand: "outbound-style",
		Summary:  "Run the outbound style reference extension",
		Manifest: outboundstyle.Manifest,
		Run:      outboundstyle.Run,
	})
}
