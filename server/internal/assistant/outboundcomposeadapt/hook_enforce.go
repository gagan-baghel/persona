// hook_enforce.go implements the authoritative enforced main route: Core asks
// the domain-neutral outboundhook dispatcher for candidates and screens every
// candidate through the visiblewrite airlock before adoption.
//
// Safety invariants:
//   - A missing dispatcher, zero providers, timeout, error, panic, empty text or
//     airlock rejection always freezes the deterministic original-draft
//     baseline. The legacy Core LLM engine is never consulted on this route, so
//     there is no dual-track drift or duplicate model charge.
//   - Provider text is untrusted and never logged; only a closed classification
//     code is emitted through the host logger.
//   - Wire slot metadata uses the real Core rN ids and structural kinds with a
//     bounded sanitized label; raw mention target ids/keys and URLs never cross
//     the wire.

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

// hookCodeMaxRunes bounds a provider-supplied code carried onto the frozen
// result. Codes are machine signals, never prose.
const hookCodeMaxRunes = 80

// composeEnforceViaHook runs the enforced outboundhook route and returns a
// FrozenPublishResult. It is the sole enforce implementation: candidates come
// only from the neutral dispatcher and are re-screened by the visiblewrite
// airlock. A missing dispatcher, zero providers, timeout, error, panic, empty
// text or airlock rejection all freeze the deterministic original-draft
// baseline. The legacy Core LLM engine is never consulted.
func (c *Component) composeEnforceViaHook(
	ctx context.Context,
	pendingID string,
	env visiblewrite.Envelope,
	pack outboundcompose.ContextPack,
	req AsyncPublishRequest,
) FrozenPublishResult {
	if c == nil || c.hook == nil {
		c.logHookClassification("message", "hook_not_wired")
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageSkipped,
			WithFunnelEventID(req.eventID),
			WithFunnelReason(FunnelReasonNoProvider),
			WithFunnelChannel(env.Channel().String()),
			WithFunnelOrigin(env.Origin().String()),
			WithFunnelIdentity(req.identity),
			WithFunnelMode(FunnelModeEnforce),
		))
		return freezeHookBaseline(pendingID, env,
			newComposeOutcome(outboundcompose.OutcomeSkippedUnconfigured, outboundcompose.FallbackModelUnconfigured, nil, 0), nil, nil)
	}
	channel := env.Channel().String()
	origin := env.Origin().String()
	emit := func(checker, stage string, extra ...FunnelOption) {
		opts := []FunnelOption{
			WithFunnelEventID(req.eventID),
			WithFunnelChannel(channel),
			WithFunnelOrigin(origin),
			WithFunnelIdentity(req.identity),
			WithFunnelMode(FunnelModeEnforce),
		}
		c.RecordFunnelEvent(NewFunnelEvent(checker, stage, append(opts, extra...)...))
	}
	// Restore the exact eligibility contract the legacy Core composer enforced
	// before the hook cutover: verbatim requests, user-edited drafts, raw
	// code/log blocks and trivial acknowledgements never reach a provider, so a
	// whitespace-only normalization candidate cannot be adopted over them.
	//
	// P3: callers such as ComposeInboxReply emit compose/eligible before reaching
	// here. When this early return fires we must close the funnel with a
	// terminal compose/skipped event, mirroring CheckAsyncEligibility, so an
	// eligible event never dangles without a terminal stage.
	if eligible, reason := outboundcompose.CheckEligibility(env, req.Verbatim(), req.UserEdited()); !eligible {
		c.logHookClassification("message", "skipped_ineligible")
		skipReason := mapEligibilitySkipReason(reason)
		c.RecordComposeSkipped(req, skipReason)
		oc := newComposeOutcome(outboundcompose.OutcomeSkippedIneligible, outboundcompose.FallbackNone, nil, 0)
		return freezeHookBaseline(pendingID, env, oc, nil, nil)
	}
	// One-time idempotent mode/model compatibility bridge before the first
	// provider call so a legacy outbound.compose model pin is seeded onto the
	// extension purpose slots. Best-effort; never blocks adoption.
	c.runModeBridge(ctx)
	prep := visiblewrite.PrepareEnvelope(env)
	wireReq := buildMessageEnforceRequest(env, prep, pack)

	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	start := nowFn()
	results, timedOut := c.hook.enforcePrepare(ctx, wireReq)
	latencyMS := max(int64(0), nowFn().Sub(start).Milliseconds())
	if len(results) == 0 {
		if c.hook.ProviderCount() == 0 {
			// Core-only build or extensions disabled: deterministic baseline.
			c.logHookClassification("message", "no_provider")
			emit(FunnelCheckerOutboundHook, FunnelStageSkipped, WithFunnelReason(FunnelReasonNoProvider))
			emit(FunnelCheckerCompose, FunnelStageSkipped, WithFunnelReason(FunnelReasonNoProvider))
			oc := newComposeOutcome(outboundcompose.OutcomeSkippedUnconfigured, outboundcompose.FallbackModelUnconfigured, nil, latencyMS)
			return freezeHookBaseline(pendingID, env, oc, nil, nil)
		}
		// Every provider timed out, errored or panicked; the dispatcher already
		// logged the fixed fault class anonymously.
		c.logHookClassification("message", "provider_unavailable")
		failReason := FunnelReasonProviderError
		if timedOut {
			failReason = FunnelReasonTimeout
		}
		emit(FunnelCheckerOutboundHook, FunnelStageInvoked, WithFunnelLatencyMS(latencyMS))
		emit(FunnelCheckerOutboundHook, FunnelStageFailed, WithFunnelReason(failReason), WithFunnelLatencyMS(latencyMS))
		emit(FunnelCheckerCompose, FunnelStageInvoked, WithFunnelLatencyMS(latencyMS))
		emit(FunnelCheckerCompose, FunnelStageFailed, WithFunnelReason(failReason), WithFunnelLatencyMS(latencyMS))
		oc := newComposeOutcome(outboundcompose.OutcomeFallbackError, outboundcompose.FallbackProviderError, nil, latencyMS)
		if timedOut {
			oc = newComposeOutcome(outboundcompose.OutcomeFallbackTimeout, outboundcompose.FallbackTimeout, nil, latencyMS)
		}
		return freezeHookBaseline(pendingID, env, oc, nil, nil)
	}
	emit(FunnelCheckerOutboundHook, FunnelStageInvoked, WithFunnelLatencyMS(latencyMS))
	emit(FunnelCheckerCompose, FunnelStageInvoked, WithFunnelLatencyMS(latencyMS))

	var (
		rejectedScreen outboundcompose.HookScreen
		rejectedCode   string
		haveRejection  bool
	)
	for _, res := range results {
		if strings.TrimSpace(res.Text) == "" {
			continue
		}
		screen := outboundcompose.ScreenHookCandidate(
			env, pack,
			outboundcompose.NewHookCandidate(res.Text, res.Model, string(res.ProviderID)),
		)
		if screen.Adopted() {
			anns, codes := classifyHookSignals(res.Annotations, res.GuardCodes)
			emit(FunnelCheckerOutboundHook, FunnelStageApplied, WithFunnelLatencyMS(latencyMS))
			emit(FunnelCheckerCompose, FunnelStageApplied, WithFunnelLatencyMS(latencyMS))
			oc := newComposeOutcome(outboundcompose.OutcomeComposed, outboundcompose.FallbackNone, nil, latencyMS)
			return freezeHookAdopted(pendingID, env, screen.Text(), oc, anns, codes)
		}
		c.logHookClassification("message", screen.RejectCode())
		rejectedScreen = screen
		rejectedCode = screen.RejectCode()
		haveRejection = true
	}

	// Every non-empty candidate was rejected by the airlock: fail open to the
	// deterministic baseline-shaped result (same baseline text/hash). The
	// discarded candidates' advisory annotations/provider codes describe text
	// that never reached the card, so they are not projected onto the baseline.
	// The terminal diagnostic uses the screen's own closed guard codes in oc.
	if haveRejection {
		oc := hookRejectionOutcome(rejectedScreen, rejectedCode, latencyMS)
		rejCodes := sanitizeFunnelCodes(oc.GuardCodes())
		emit(FunnelCheckerCompose, FunnelStageFailed, WithFunnelReason(FunnelReasonAirlockRejected), WithFunnelFindings(len(rejCodes), rejCodes), WithFunnelLatencyMS(latencyMS))
		return freezeHookBaseline(pendingID, env, oc, nil, nil)
	}

	c.logHookClassification("message", "empty_candidate")
	emit(FunnelCheckerCompose, FunnelStageFailed, WithFunnelReason(FunnelReasonEmptyCandidate), WithFunnelLatencyMS(latencyMS))
	oc := newComposeOutcome(outboundcompose.OutcomeFallbackError, outboundcompose.FallbackEmptyOutput, nil, latencyMS)
	return freezeHookBaseline(pendingID, env, oc, nil, nil)
}

// hookRejectionOutcome maps the closed screen reject code onto the legacy
// outcome/fallback classification so existing funnel and card consumers keep
// their vocabulary.
func hookRejectionOutcome(screen outboundcompose.HookScreen, fallbackCode string, latencyMS int64) composeOutcome {
	codes := screen.GuardCodes()
	if len(codes) == 0 && strings.TrimSpace(fallbackCode) != "" {
		codes = []string{fallbackCode}
	}
	codes = sanitizeFunnelCodes(codes)
	if screen.RejectCode() == "length_budget_exceeded" {
		return newComposeOutcome(outboundcompose.OutcomeFallbackLengthBudget, outboundcompose.FallbackLengthBudget, codes, latencyMS)
	}
	if screen.RejectCode() == "empty_candidate" {
		return newComposeOutcome(outboundcompose.OutcomeFallbackError, outboundcompose.FallbackEmptyOutput, codes, latencyMS)
	}
	return newComposeOutcome(outboundcompose.OutcomeFallbackGuard, outboundcompose.FallbackGuard, codes, latencyMS)
}

// buildMessageEnforceRequest maps the authoritative Core envelope onto the
// neutral message prepare request using the slotized NormalizedDraft and the
// real SlotTable. Audience shape comes from the assembled ContextPack, which is
// where the resolved group size and executive/engineer register live (the bare
// ContextRequest carries only caller-supplied hints and is often unknown).
func buildMessageEnforceRequest(
	env visiblewrite.Envelope,
	prep visiblewrite.PreparedWrite,
	pack outboundcompose.ContextPack,
) outboundhookwire.PrepareRequest {
	req := outboundhookwire.PrepareRequest{
		Surface:        outboundhookwire.SurfaceMessage,
		Purpose:        hookEnforcePurpose(env),
		Channel:        HookChannel(env.Channel().String()),
		Origin:         hookEnforceOrigin(env.Origin()),
		Audience:       hookEnforceAudience(pack.AudienceRegister()),
		PrivacyScope:   hookPrivacyScope(env.Scope()),
		Text:           prep.NormalizedDraft(),
		Ask:            strings.TrimSpace(env.Ask()),
		IsGroup:        pack.IsGroup(),
		RecipientCount: pack.RecipientCount(),
		Slots:          hookEnforceSlots(prep.SlotTable()),
	}
	return req
}

// hookEnforcePurpose resolves the effective purpose through the same Core rules
// as Group Review: an explicit valid intent wins verbatim; otherwise review /
// signoff signals are inferred from ask + draft; a genuinely informational draft
// falls back to inform. It must not collapse an inferred review/signoff purpose
// to inform before the provider sees it.
func hookEnforcePurpose(env visiblewrite.Envelope) outboundhookwire.Purpose {
	if p := outboundcompose.ResolveEffectivePurpose(env); p.Valid() {
		return HookPurpose(p.String())
	}
	return outboundhookwire.PurposeInform
}

func hookEnforceOrigin(o visiblewrite.Origin) outboundhookwire.Origin {
	switch o {
	case visiblewrite.OriginMain:
		return outboundhookwire.OriginMain
	case visiblewrite.OriginLeader:
		return outboundhookwire.OriginLeader
	case visiblewrite.OriginInboxAgent:
		return outboundhookwire.OriginInboxAgent
	case visiblewrite.OriginDesktop:
		return outboundhookwire.OriginDesktop
	case visiblewrite.OriginAPI:
		return outboundhookwire.OriginAPI
	case visiblewrite.OriginBotGroup:
		return outboundhookwire.OriginBotGroup
	case visiblewrite.OriginNodeCLI:
		return outboundhookwire.OriginNodeCLI
	default:
		return outboundhookwire.OriginMain
	}
}

func hookEnforceAudience(r visiblewrite.AudienceRegister) outboundhookwire.Audience {
	if r == visiblewrite.RegisterEngineer {
		return outboundhookwire.AudienceEngineer
	}
	return outboundhookwire.AudienceExecutive
}

// hookEnforceSlots converts the real rN slot table into neutral metadata. The
// id is the Core placeholder id so the extension can preserve ⟦rN⟧ tokens; the
// label is the same bounded sanitized label the Core prompt uses. Raw mention
// ids/keys and full URLs are never emitted.
func hookEnforceSlots(table visiblewrite.SlotTable) []outboundhookwire.SlotMeta {
	slots := table.Slots()
	if len(slots) == 0 {
		return nil
	}
	out := make([]outboundhookwire.SlotMeta, 0, len(slots))
	for _, slot := range slots {
		if !slot.Authorized() {
			continue
		}
		out = append(out, outboundhookwire.SlotMeta{
			ID:    outboundhookwire.SlotID(slot.ID()),
			Kind:  hookEnforceSlotKind(slot.Kind()),
			Label: outboundcompose.SafeSlotLabel(slot),
		})
	}
	return out
}

func hookEnforceSlotKind(k visiblewrite.SlotKind) outboundhookwire.SlotKind {
	switch k {
	case visiblewrite.SlotMention:
		return outboundhookwire.SlotKindMention
	case visiblewrite.SlotLink:
		return outboundhookwire.SlotKindLink
	case visiblewrite.SlotEntityRef:
		return outboundhookwire.SlotKindEntityRef
	default:
		return outboundhookwire.SlotKindEntityRef
	}
}

// classifyHookSignals projects provider annotations and guard codes onto the
// body-free adapter view, retaining only closed, bounded codes and severities.
func classifyHookSignals(
	anns []outboundhookwire.Annotation,
	codes []string,
) ([]HookAnnotation, []string) {
	outAnns := make([]HookAnnotation, 0, len(anns))
	seenAnn := make(map[string]struct{}, len(anns))
	for _, a := range anns {
		code := sanitizeHookCode(a.Code)
		if code == "" {
			continue
		}
		sev := string(a.Severity)
		if sev != string(outboundhookwire.SeveritySoft) && sev != string(outboundhookwire.SeverityInfo) {
			sev = ""
		}
		key := code + "\x00" + sev
		if _, dup := seenAnn[key]; dup {
			continue
		}
		seenAnn[key] = struct{}{}
		outAnns = append(outAnns, newHookAnnotation(code, sev))
	}
	outCodes := make([]string, 0, len(codes))
	seenCode := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		code := sanitizeHookCode(c)
		if code == "" {
			continue
		}
		if _, dup := seenCode[code]; dup {
			continue
		}
		seenCode[code] = struct{}{}
		outCodes = append(outCodes, code)
	}
	return outAnns, outCodes
}

// sanitizeHookCode accepts only bounded machine-code characters so a
// provider-controlled code cannot carry prose, newlines or log injection.
func sanitizeHookCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	runes := []rune(code)
	if len(runes) > hookCodeMaxRunes {
		runes = runes[:hookCodeMaxRunes]
	}
	for _, r := range runes {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-' || r == ':':
		default:
			return ""
		}
	}
	return string(runes)
}

// logHookClassification emits only a fixed scope and a closed classification
// code. It never includes candidate text, provider messages or identifiers.
func (c *Component) logHookClassification(scope, code string) {
	if c == nil || c.host == nil || code == "" {
		return
	}
	c.host.Logf("outbound compose hook %s fail-open: %s", scope, sanitizeHookCode(code))
}

// composeOutcome is the adapter-local, body-free terminal classification of one
// enforced compose attempt on the outboundhook route. It carries only closed
// Core enums, anonymous guard codes and a bounded latency; the legacy Core
// ComposeOutcome record (dialect/Group Review/telemetry fields) was removed with
// the Core IM engine because the optional outbound provider owns those advisory
// signals and the composition root maps them onto neutral card hints.
type composeOutcome struct {
	kind       outboundcompose.OutcomeKind
	reason     outboundcompose.FallbackReason
	guardCodes []string
	latencyMS  int64
}

func newComposeOutcome(
	kind outboundcompose.OutcomeKind,
	reason outboundcompose.FallbackReason,
	guardCodes []string,
	latencyMS int64,
) composeOutcome {
	if latencyMS < 0 {
		latencyMS = 0
	}
	return composeOutcome{
		kind:       kind,
		reason:     reason,
		guardCodes: append([]string(nil), guardCodes...),
		latencyMS:  latencyMS,
	}
}

// Kind returns the closed outcome kind.
func (o composeOutcome) Kind() outboundcompose.OutcomeKind { return o.kind }

// FallbackReason returns the closed fallback reason.
func (o composeOutcome) FallbackReason() outboundcompose.FallbackReason { return o.reason }

// GuardCodes returns a defensive copy of the closed airlock guard codes.
func (o composeOutcome) GuardCodes() []string {
	return append([]string(nil), o.guardCodes...)
}

// LatencyMs returns the bounded elapsed provider latency in milliseconds.
func (o composeOutcome) LatencyMs() int64 { return o.latencyMS }

// hookSignalsFromAnnotations projects classified provider annotations onto the
// two card soft-hint booleans. The code->neutral-hint map is owned by the
// composition root and lives in the neutral outboundhook dispatcher; this
// adapter never names a provider's proprietary code namespace. An unregistered
// code carries no card hint.
func hookSignalsFromAnnotations(anns []HookAnnotation) (missingDecisionAsk, dialectResidual bool) {
	codes := make([]string, 0, len(anns))
	for _, a := range anns {
		codes = append(codes, a.Code())
	}
	classified := outboundhook.ClassifyAnnotationCodes(codes)
	return classified.MissingDecisionAsk(), classified.DialectResidual()
}
