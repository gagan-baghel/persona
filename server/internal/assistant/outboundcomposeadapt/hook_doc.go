// hook_doc.go implements the enforced/shadow document route: the document-brief
// outboundhook provider produces a Decision Brief candidate, Core re-validates
// the brief body through the authoritative doc guards and re-assembles the
// canonical envelope. Provider annotations are projected through the neutral
// hint registry bound by the composition root, while the Core account+scope
// ledger remains the authoritative stale count (I6).

package outboundcomposeadapt

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// hookDocEnforceBudget matches the document-brief extension's single-pass
// generation timeout (30s) instead of IM's shorter 4s enforced prepare budget.
const hookDocEnforceBudget = outboundcompose.DefaultDocBriefDeadline

// composeDocBriefViaHook asks the document provider for a candidate and screens
// it through Core's doc airlock. It always returns a DocBriefResult whose
// FinalDoc is byte-for-byte rawBody on any failure. The Core DocBriefGenerator
// engine has been removed; the outboundhook dispatcher is the only candidate
// source. A nil dispatcher is a fail-open seam that returns the untouched body.
func (c *Component) composeDocBriefViaHook(
	ctx context.Context,
	mode outboundcompose.Mode,
	env visiblewrite.Envelope,
	req DocBriefRequest,
	pack outboundcompose.ContextPack,
) outboundcompose.DocBriefResult {
	if c == nil || c.hook == nil {
		var now func() time.Time
		if c != nil {
			now = c.now
		}
		return outboundcompose.SkipDocBrief(
			now, env, req.operation, req.rawBody, mode,
			outboundcompose.OutcomeSkippedUnconfigured, outboundcompose.FallbackModelUnconfigured,
		)
	}

	// One-time idempotent model compatibility bridge (see mode_bridge.go).
	c.runModeBridge(ctx)

	scope := req.privacyScope
	if !scope.Valid() {
		scope = visiblewrite.PrivacyExternalShared
	}
	prep := visiblewrite.PrepareEnvelope(env)
	wireReq := outboundhookwire.PrepareRequest{
		Surface:      outboundhookwire.SurfaceDocument,
		Purpose:      hookDocPurpose(req),
		Channel:      outboundhookwire.ChannelDocument,
		Origin:       hookEnforceOrigin(req.origin),
		Audience:     hookEnforceAudience(env.AudienceRegister()),
		PrivacyScope: hookPrivacyScope(scope),
		// The document provider needs the real body to run its link/precheck
		// analysis; Core re-validates and re-assembles afterward.
		Text:  req.rawBody,
		Ask:   strings.TrimSpace(req.ask),
		Slots: hookEnforceSlots(prep.SlotTable()),
		Lang:  "",
	}

	results := c.hook.enforcePrepareWithTimeout(ctx, wireReq, hookDocEnforceBudget)
	providerCodes := make([]string, 0)
	var candidate *outboundhookwire.PrepareResult
	for i := range results {
		// The doc result carries one body-free signal channel: both legal
		// annotations (the document provider's stale-reference hint) and guard
		// codes are surfaced as HookCodes for hint mapping. They are never
		// merged into Core's canonical telemetry guard codes inside AdoptHookBrief.
		anns, codes := classifyHookSignals(results[i].Annotations, results[i].GuardCodes)
		for _, ann := range anns {
			providerCodes = append(providerCodes, ann.Code())
		}
		providerCodes = append(providerCodes, codes...)
		if candidate == nil && strings.TrimSpace(results[i].Text) != "" {
			r := results[i]
			candidate = &r
		}
	}
	providerCodes = dedupStrings(providerCodes)

	if len(results) == 0 {
		if c.hook.ProviderCount() == 0 {
			c.logHookClassification("document", "no_provider")
		} else {
			c.logHookClassification("document", "provider_unavailable")
		}
	}

	if candidate == nil {
		if len(results) > 0 {
			c.logHookClassification("document", "empty_candidate")
		}
		return outboundcompose.AdoptHookBrief(
			c.now, env, req.operation, req.rawBody, req.docTitle, pack,
			outboundcompose.NewHookCandidate("", "", ""), mode, providerCodes,
		)
	}

	adoption := outboundcompose.AdoptHookBrief(
		c.now, env, req.operation, req.rawBody, req.docTitle, pack,
		outboundcompose.NewHookCandidate(candidate.Text, candidate.Model, string(candidate.ProviderID)),
		mode, providerCodes,
	)
	if !adoption.Inserted() && mode == outboundcompose.ModeEnforce {
		// The candidate failed the Core doc airlock; AdoptHookBrief already
		// returned the untouched body and emitted anonymous telemetry.
		c.logHookClassification("document", firstDocGuardCode(adoption.Outcome().GuardCodes()))
	}
	return adoption
}

// hookDocPurpose maps the Core proposal intent onto the neutral purpose
// vocabulary. proposal_review is preserved as the open wire value because the
// document-brief provider explicitly accepts it; the four closed wire purposes
// cover the rest.
func hookDocPurpose(req DocBriefRequest) outboundhookwire.Purpose {
	if req.purpose == visiblewrite.PurposeProposalReview {
		return outboundhookwire.Purpose("proposal_review")
	}
	if req.purpose.Valid() {
		return HookPurpose(req.purpose.String())
	}
	return outboundhookwire.PurposeReview
}

// hookReferencesStaleDoc reports whether any provider annotation flags a
// referenced stale document. The provider-specific code is bound to the neutral
// AnnotationHintReferencedDocStale value by the composition root, so this is a
// neutral classification rather than a module literal.
func hookReferencesStaleDoc(results []outboundhookwire.PrepareResult) bool {
	codes := make([]string, 0)
	for _, res := range results {
		for _, ann := range res.Annotations {
			codes = append(codes, sanitizeHookCode(ann.Code))
		}
	}
	return outboundhook.ClassifyAnnotationCodes(codes).ReferencedDocStale()
}

// prepareDocStaleAnnotations runs a bounded shadow-budget document prepare for
// link-staleness annotations only. The request uses PurposeInform so the
// document-brief engine skips model composition; only deterministic precheck
// and ledger annotations are produced. Fail-open: any fault yields no signal.
func (c *Component) prepareDocStaleAnnotations(ctx context.Context, text string, scope visiblewrite.PrivacyScope) []outboundhookwire.PrepareResult {
	if c == nil || c.hook == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	return c.hook.runPrepare(ctx, outboundhookwire.PrepareRequest{
		Surface:      outboundhookwire.SurfaceDocument,
		Purpose:      outboundhookwire.PurposeInform,
		Channel:      outboundhookwire.ChannelDocument,
		Origin:       outboundhookwire.OriginMain,
		Audience:     outboundhookwire.AudienceExecutive,
		PrivacyScope: hookPrivacyScope(scope),
		Text:         text,
	})
}

func (h *HookShadow) enforcePrepareWithTimeout(ctx context.Context, req outboundhookwire.PrepareRequest, timeout time.Duration) []outboundhookwire.PrepareResult {
	if h == nil || h.disp == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = hookEnforceBudget
	}
	prepareCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	h.stats.prepareCalls.Add(1)
	results := h.disp.PrepareWithTimeout(prepareCtx, req, timeout)
	h.stats.prepareCandidates.Add(int64(len(results)))
	for _, res := range results {
		if strings.TrimSpace(res.Text) != "" {
			h.stats.prepareRewrites.Add(1)
		}
	}
	return results
}

func firstDocGuardCode(codes []string) string {
	for _, code := range codes {
		if c := sanitizeHookCode(code); c != "" {
			return c
		}
	}
	return "doc_guard_rejected"
}

func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
