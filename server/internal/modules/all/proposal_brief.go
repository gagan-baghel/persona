//go:build !persona_without_proposal_brief && !persona_core_only

package all

import (
	proposalbrief "github.com/nwverse/persona/server/extensions/proposal-brief"
	"github.com/nwverse/persona/server/internal/assistant/outboundcomposeadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// proposal-brief is a transitional built-in standard extension for the
// domain-neutral outbound hook (Tracking #34534, PR-3). It ships in-tree so the
// document-surface shadow parity migration can run against a real provider
// before the same-ID hand-off to the official extension repository. It is off
// by default: it only answers outbound.prepare/outbound.observe, the host runs
// it in shadow mode, and it never changes the authoritative document path.
func init() {
	// Composition-root wiring: tell the Core mode bridge which extension model
	// purpose owns the document domain. Core stays module-name-free.
	outboundcomposeadapt.RegisterModeBridgeTarget(
		"proposal-brief",
		outboundcomposeadapt.ModeBridgeDomainDoc,
		assistantwire.ExtensionPurposePrefix+"proposal-brief",
	)
	// Bind this extension's document annotation vocabulary onto Core's neutral
	// card hint category. This is the one layer allowed to name the provider's
	// code namespace; the Core adapter only projects the neutral hints. The call
	// records a module switch seam, so a switched-off/trimmed module contributes
	// no classification and the document hint degrades to the authoritative
	// local ledger count alone.
	outboundhook.RegisterAnnotationHints("proposal-brief", map[string]outboundhookwire.AnnotationHint{
		"brief.referenced_doc_stale": outboundhookwire.AnnotationHintReferencedDocStale,
	})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "proposal-brief", Subcommand: "proposal-brief",
		Summary:  "Run the proposal brief reference extension",
		Manifest: proposalbrief.Manifest,
		Run:      proposalbrief.Run,
	})
}
