package outboundcomposeadapt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

const (
	funnelEventName = "outbound_funnel"

	// Closed anonymous checker identifiers.
	FunnelCheckerVoiceLint    = "voice_lint"
	FunnelCheckerVisibleWrite = "visible_write"
	FunnelCheckerOutboundHook = "outbound_hook"
	FunnelCheckerCompose      = "compose"

	// Closed anonymous 6-stage execution funnel stages.
	FunnelStageEligible        = "eligible"
	FunnelStageInvoked         = "invoked"
	FunnelStageApplied         = "applied"
	FunnelStageSkipped         = "skipped"
	FunnelStageFailed          = "failed"
	FunnelStagePlatformReceipt = "platform_receipt"

	// Closed anonymous reason tokens.
	FunnelReasonModeOff           = "mode_off"
	FunnelReasonBotIdentity       = "bot_identity"
	FunnelReasonOwnerAuthored     = "owner_authored"
	FunnelReasonFastPathStanding  = "fast_path_standing"
	FunnelReasonFastPathComposite = "fast_path_composite"
	FunnelReasonFastPathDelegated = "fast_path_delegated"
	FunnelReasonPrivacyBlocked    = "privacy_blocked"
	FunnelReasonSelfChat          = "self_chat"
	FunnelReasonNoProvider        = "no_provider"
	FunnelReasonTimeout           = "timeout"
	FunnelReasonAirlockRejected   = "airlock_rejected"
	FunnelReasonProviderError     = "provider_error"
	FunnelReasonEmptyCandidate    = "empty_candidate"
	FunnelReasonAlreadyDelivered  = "already_delivered"
	FunnelReasonRefused           = "refused"
	FunnelReasonUnavailable       = "unavailable"
	FunnelReasonSent              = "sent"
	FunnelReasonUnknown           = "unknown"

	// Closed anonymous sender identity labels.
	FunnelIdentityUser    = "user"
	FunnelIdentityBot     = "bot"
	FunnelIdentityUnknown = "unknown"

	// Closed anonymous checker mode labels.
	FunnelModeOff      = "off"
	FunnelModeShadow   = "shadow"
	FunnelModeEnforce  = "enforce"
	FunnelModeAdvisory = "advisory"
	FunnelModeStrict   = "strict"
)

// FunnelEvent is an immutable, strictly anonymous record describing one stage transition in the
// 6-stage outbound checker execution funnel. All fields are unexported; zero prose, target IDs,
// or raw delivery references are accepted.
type FunnelEvent struct {
	eventID       string
	checker       string
	stage         string
	reason        string
	channel       string
	origin        string
	identity      string
	mode          string
	findingCount  int
	codes         []string
	hasMessageRef bool
	latencyMS     int64
}

// FunnelOption configures optional fields on FunnelEvent.
type FunnelOption func(*FunnelEvent)

func WithFunnelEventID(id string) FunnelOption {
	return func(e *FunnelEvent) { e.eventID = outboundvoice.NormalizeOutboundEventID(id) }
}

func WithFunnelReason(reason string) FunnelOption {
	return func(e *FunnelEvent) { e.reason = normalizeFunnelReason(reason) }
}

func WithFunnelChannel(channel string) FunnelOption {
	return func(e *FunnelEvent) {
		if strings.TrimSpace(channel) != "" {
			e.channel = string(HookChannel(channel))
		}
	}
}

func WithFunnelOrigin(origin string) FunnelOption {
	return func(e *FunnelEvent) { e.origin = normalizeFunnelOrigin(origin) }
}

func WithFunnelIdentity(identity string) FunnelOption {
	return func(e *FunnelEvent) { e.identity = normalizeFunnelIdentity(identity) }
}

func WithFunnelMode(mode string) FunnelOption {
	return func(e *FunnelEvent) { e.mode = normalizeFunnelMode(mode) }
}

func WithFunnelFindings(count int, codes []string) FunnelOption {
	return func(e *FunnelEvent) {
		e.findingCount, e.codes = normalizeFunnelFindings(count, codes)
	}
}

func normalizeFunnelFindings(count int, codes []string) (int, []string) {
	if len(codes) == 0 {
		return max(0, count), nil
	}
	clean, accepted := sanitizeFunnelCodesWithAccepted(codes)
	if accepted == 0 {
		return 0, nil
	}
	dropped := len(codes) - accepted
	return max(len(clean), count-dropped), clean
}

func WithFunnelHasMessageRef(has bool) FunnelOption {
	return func(e *FunnelEvent) { e.hasMessageRef = has }
}

func WithFunnelLatencyMS(ms int64) FunnelOption {
	return func(e *FunnelEvent) {
		if ms < 0 {
			ms = 0
		}
		e.latencyMS = ms
	}
}

// NewFunnelEvent constructs an immutable FunnelEvent with closed-vocabulary normalization.
func NewFunnelEvent(checker, stage string, opts ...FunnelOption) FunnelEvent {
	ev := FunnelEvent{
		checker: normalizeFunnelChecker(checker),
		stage:   normalizeFunnelStage(stage),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&ev)
		}
	}
	if ev.stage != FunnelStagePlatformReceipt {
		ev.hasMessageRef = false
	}
	return ev
}

func (e FunnelEvent) Valid() bool         { return e.checker != "" && e.stage != "" }
func (e FunnelEvent) EventID() string     { return e.eventID }
func (e FunnelEvent) Checker() string     { return e.checker }
func (e FunnelEvent) Stage() string       { return e.stage }
func (e FunnelEvent) Reason() string      { return e.reason }
func (e FunnelEvent) Channel() string     { return e.channel }
func (e FunnelEvent) Origin() string      { return e.origin }
func (e FunnelEvent) Identity() string    { return e.identity }
func (e FunnelEvent) Mode() string        { return e.mode }
func (e FunnelEvent) FindingCount() int   { return e.findingCount }
func (e FunnelEvent) Codes() []string     { return slices.Clone(e.codes) }
func (e FunnelEvent) HasMessageRef() bool { return e.hasMessageRef }
func (e FunnelEvent) LatencyMS() int64    { return e.latencyMS }

type funnelEventWire struct {
	Event         string   `json:"event"`
	RecordedAt    string   `json:"recorded_at"`
	EventID       string   `json:"event_id,omitempty"`
	Checker       string   `json:"checker"`
	Stage         string   `json:"stage"`
	Reason        string   `json:"reason,omitempty"`
	Channel       string   `json:"channel,omitempty"`
	Origin        string   `json:"origin,omitempty"`
	Identity      string   `json:"identity,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	FindingCount  int      `json:"finding_count,omitempty"`
	Codes         []string `json:"codes,omitempty"`
	HasMessageRef bool     `json:"has_message_ref,omitempty"`
	LatencyMS     int64    `json:"latency_ms,omitempty"`
}

func (e FunnelEvent) toWire(recordedAt time.Time) (funnelEventWire, bool) {
	checker := normalizeFunnelChecker(e.checker)
	stage := normalizeFunnelStage(e.stage)
	if checker == "" || stage == "" {
		return funnelEventWire{}, false
	}
	if recordedAt.IsZero() {
		recordedAt = time.Now().UTC()
	}
	findingCount, codes := normalizeFunnelFindings(e.findingCount, e.codes)
	wire := funnelEventWire{
		Event:        funnelEventName,
		RecordedAt:   recordedAt.UTC().Format(time.RFC3339),
		EventID:      outboundvoice.NormalizeOutboundEventID(e.eventID),
		Checker:      checker,
		Stage:        stage,
		Reason:       normalizeFunnelReason(e.reason),
		Origin:       normalizeFunnelOrigin(e.origin),
		Identity:     normalizeFunnelIdentity(e.identity),
		Mode:         normalizeFunnelMode(e.mode),
		FindingCount: findingCount,
		Codes:        codes,
		LatencyMS:    max(int64(0), e.latencyMS),
	}
	if strings.TrimSpace(e.channel) != "" {
		wire.Channel = string(HookChannel(e.channel))
	}
	if stage == FunnelStagePlatformReceipt {
		wire.HasMessageRef = e.hasMessageRef
	}
	return wire, true
}

// RecordFunnelEvent writes a strictly anonymous outbound_funnel event to the structured server log
// and, when dir is configured, appends one compact JSONL line to outbound_compose.jsonl.
func (s *LogAndFileSink) RecordFunnelEvent(ev FunnelEvent, recordedAt time.Time) {
	if s == nil {
		return
	}
	wire, ok := ev.toWire(recordedAt)
	if !ok {
		return
	}
	if s.logf != nil {
		s.logf("outboundcompose: %s", formatFunnelLogFields(wire))
	}
	if s.dir == "" {
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(wire); err != nil {
		return
	}
	s.appendJSONL(buf.Bytes())
}

// RecordFunnelEvent emits one anonymous outbound_funnel stage event through the Component's
// telemetry sink. Nil receivers, nil sinks, and non-file sinks are fail-open no-ops.
func (c *Component) RecordFunnelEvent(ev FunnelEvent) {
	if c == nil || c.sink == nil {
		return
	}
	now := time.Now().UTC()
	if c.now != nil {
		now = c.now().UTC()
	}
	c.sink.RecordFunnelEvent(ev, now)
}

// OriginFromSentKind maps a ledger SentOriginKind onto the visiblewrite.Origin enum, defaulting to
// visiblewrite.OriginMain when empty or unrecognized.
func OriginFromSentKind(kind connectorwire.SentOriginKind) visiblewrite.Origin {
	switch kind {
	case connectorwire.SentOriginMain:
		return visiblewrite.OriginMain
	case connectorwire.SentOriginLeader:
		return visiblewrite.OriginLeader
	case connectorwire.SentOriginInboxAgent:
		return visiblewrite.OriginInboxAgent
	case connectorwire.SentOriginDesktop:
		return visiblewrite.OriginDesktop
	case connectorwire.SentOriginAPI:
		return visiblewrite.OriginAPI
	default:
		return visiblewrite.OriginMain
	}
}

func normalizeOriginOrMain(o visiblewrite.Origin) visiblewrite.Origin {
	if o.Valid() {
		return o
	}
	return visiblewrite.OriginMain
}

// MessageSendEnforceEligible evaluates full enforce-mode eligibility for a message_send draft and
// emits the corresponding compose eligible/skipped funnel event with a closed reason.
func (c *Component) MessageSendEnforceEligible(
	eventID, channel, target, chatTitle, ownerName, identity string,
	protoOpts []proto.SenderOption,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
	needsPrivacyReview, shadowPrivacyBlocked, autoSendEligible bool,
	origin visiblewrite.Origin,
) bool {
	effID := ResolveMessageSendIdentity(identity, prepOptions, defaultSender)
	originStr := normalizeOriginOrMain(origin).String()
	skip := func(reason string) bool {
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageSkipped,
			WithFunnelEventID(eventID),
			WithFunnelReason(reason),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
			WithFunnelMode(FunnelModeEnforce),
		))
		return false
	}
	if needsPrivacyReview || shadowPrivacyBlocked {
		return skip(FunnelReasonPrivacyBlocked)
	}
	if autoSendEligible {
		return skip(FunnelReasonBotIdentity)
	}
	ok, _, skipReason := c.messageSendComposeEligibility(identity, protoOpts, prepOptions, defaultSender, false, channel, target, chatTitle, ownerName)
	if !ok {
		return skip(skipReason)
	}
	c.RecordFunnelEvent(NewFunnelEvent(
		FunnelCheckerCompose, FunnelStageEligible,
		WithFunnelEventID(eventID),
		WithFunnelChannel(channel),
		WithFunnelOrigin(originStr),
		WithFunnelIdentity(effID),
		WithFunnelMode(FunnelModeEnforce),
	))
	return true
}

// RecordComposeSkipped emits a compose/skipped funnel event for req when an enforce caller
// declines to dispatch after MessageSendEnforceEligible returned true.
func (c *Component) RecordComposeSkipped(req AsyncPublishRequest, reason string) {
	if c == nil {
		return
	}
	c.RecordFunnelEvent(NewFunnelEvent(
		FunnelCheckerCompose, FunnelStageSkipped,
		WithFunnelEventID(req.eventID),
		WithFunnelReason(reason),
		WithFunnelChannel(req.envelope.Channel().String()),
		WithFunnelOrigin(req.envelope.Origin().String()),
		WithFunnelIdentity(req.identity),
		WithFunnelMode(outboundcompose.NormalizeMode(req.mode).String()),
	))
}

// CheckAsyncEligibility evaluates outboundcompose.CheckEligibility for req and emits a
// compose/skipped funnel event when the envelope is ineligible (e.g. verbatim or empty draft).
func (c *Component) CheckAsyncEligibility(req AsyncPublishRequest) bool {
	if ok, reason := outboundcompose.CheckEligibility(req.envelope, req.verbatim, req.userEdited); !ok {
		c.RecordComposeSkipped(req, mapEligibilitySkipReason(reason))
		return false
	}
	return true
}

func mapEligibilitySkipReason(reason string) string {
	switch strings.TrimSpace(reason) {
	case "empty_draft":
		return FunnelReasonEmptyCandidate
	case "user_edited":
		return FunnelReasonOwnerAuthored
	default:
		return FunnelReasonUnknown
	}
}

// RecordAuditedPreSend emits anonymous pre-transport funnel events for a committed audited send row:
// fast-path bypass skips (standing_authorization, composite_one_shot, agent_communication), voice_lint
// status, and deterministic visible_write entity-observation results.
func (c *Component) RecordAuditedPreSend(
	channel, kind, identity string,
	originKind connectorwire.SentOriginKind,
	gateMode proto.OutboundVoiceGateMode,
	lintReport *proto.VoiceLintReport,
	meta outboundvoice.AuditedRowMeta,
) {
	if c == nil {
		return
	}
	originStr := originKind.String()
	effID := resolveFunnelIdentity(identity, meta.IsBot())
	eventID := meta.EventID()
	normGate := outboundvoice.NormalizeGateMode(gateMode)
	modeStr := string(normGate)

	if fastReason := fastPathSkipReason(kind); fastReason != "" {
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageSkipped,
			WithFunnelEventID(eventID),
			WithFunnelReason(fastReason),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
		))
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerVoiceLint, FunnelStageSkipped,
			WithFunnelEventID(eventID),
			WithFunnelReason(fastReason),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
			WithFunnelMode(modeStr),
		))
	} else {
		switch {
		case meta.CheckerStatus() == outboundvoice.CheckerStatusSkippedOwnerAuthored:
			c.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerVoiceLint, FunnelStageSkipped,
				WithFunnelEventID(eventID),
				WithFunnelReason(FunnelReasonOwnerAuthored),
				WithFunnelChannel(channel),
				WithFunnelOrigin(originStr),
				WithFunnelIdentity(effID),
				WithFunnelMode(modeStr),
			))
		case meta.IsBot() || meta.CheckerStatus() == outboundvoice.CheckerStatusSkippedBotIdentity:
			c.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerVoiceLint, FunnelStageSkipped,
				WithFunnelEventID(eventID),
				WithFunnelReason(FunnelReasonBotIdentity),
				WithFunnelChannel(channel),
				WithFunnelOrigin(originStr),
				WithFunnelIdentity(effID),
				WithFunnelMode(modeStr),
			))
		case meta.CheckerStatus() == outboundvoice.CheckerStatusSkippedEmpty:
			c.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerVoiceLint, FunnelStageSkipped,
				WithFunnelEventID(eventID),
				WithFunnelReason(FunnelReasonEmptyCandidate),
				WithFunnelChannel(channel),
				WithFunnelOrigin(originStr),
				WithFunnelIdentity(effID),
				WithFunnelMode(modeStr),
			))
		case normGate == proto.OutboundVoiceGateModeOff && lintReport == nil:
			c.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerVoiceLint, FunnelStageSkipped,
				WithFunnelEventID(eventID),
				WithFunnelReason(FunnelReasonModeOff),
				WithFunnelChannel(channel),
				WithFunnelOrigin(originStr),
				WithFunnelIdentity(effID),
				WithFunnelMode(modeStr),
			))
		default:
			findingCount, codes := summarizeVoiceLintFindings(lintReport)
			c.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerVoiceLint, FunnelStageInvoked,
				WithFunnelEventID(eventID),
				WithFunnelChannel(channel),
				WithFunnelOrigin(originStr),
				WithFunnelIdentity(effID),
				WithFunnelMode(modeStr),
				WithFunnelFindings(findingCount, codes),
			))
		}
	}

	switch meta.CheckerStatus() {
	case outboundvoice.CheckerStatusSkippedOwnerAuthored:
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerVisibleWrite, FunnelStageSkipped,
			WithFunnelEventID(eventID),
			WithFunnelReason(FunnelReasonOwnerAuthored),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
		))
	case outboundvoice.CheckerStatusSkippedEmpty:
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerVisibleWrite, FunnelStageSkipped,
			WithFunnelEventID(eventID),
			WithFunnelReason(FunnelReasonEmptyCandidate),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
		))
	default:
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerVisibleWrite, FunnelStageInvoked,
			WithFunnelEventID(eventID),
			WithFunnelChannel(channel),
			WithFunnelOrigin(originStr),
			WithFunnelIdentity(effID),
			WithFunnelFindings(meta.ObservationCount(), meta.ObservationCodes()),
		))
	}
}

// RecordAuditedSettlement delivers the anonymous observe-sent hook (when freshly sent) and emits the
// platform_receipt funnel stage on success (or failed when sendErr != nil) with has_message_ref only
// (never the raw delivery reference).
func (c *Component) RecordAuditedSettlement(
	ctx context.Context,
	channel, accountScope string,
	meta outboundvoice.AuditedRowMeta,
	originKind connectorwire.SentOriginKind,
	identity, messageRef string,
	already bool,
	sendErr, errRefused, errUnavailable error,
) {
	if c == nil {
		return
	}
	originStr := originKind.String()
	effID := resolveFunnelIdentity(identity, meta.IsBot())
	eventID := meta.EventID()
	if sendErr == nil && !already {
		c.hookObserveSent(ctx, channel, accountScope, eventID, originStr, effID)
	}
	stage := FunnelStagePlatformReceipt
	if sendErr != nil {
		stage = FunnelStageFailed
	}
	c.RecordFunnelEvent(NewFunnelEvent(
		FunnelCheckerOutboundHook, stage,
		WithFunnelEventID(eventID),
		WithFunnelReason(receiptFunnelReason(already, sendErr, errRefused, errUnavailable)),
		WithFunnelChannel(channel),
		WithFunnelOrigin(originStr),
		WithFunnelIdentity(effID),
		WithFunnelHasMessageRef(sendErr == nil && strings.TrimSpace(messageRef) != ""),
	))
}

func fastPathSkipReason(kind string) string {
	switch strings.TrimSpace(kind) {
	case "standing_authorization":
		return FunnelReasonFastPathStanding
	case outboundvoice.KindCompositeOneShot:
		return FunnelReasonFastPathComposite
	case "agent_communication":
		return FunnelReasonFastPathDelegated
	default:
		return ""
	}
}

func receiptFunnelReason(already bool, sendErr, errRefused, errUnavailable error) string {
	if sendErr == nil {
		if already {
			return FunnelReasonAlreadyDelivered
		}
		return FunnelReasonSent
	}
	if errors.Is(sendErr, context.DeadlineExceeded) {
		return FunnelReasonTimeout
	}
	if errRefused != nil && errors.Is(sendErr, errRefused) {
		return FunnelReasonRefused
	}
	if errUnavailable != nil && errors.Is(sendErr, errUnavailable) {
		return FunnelReasonUnavailable
	}
	return FunnelReasonUnknown
}

func summarizeVoiceLintFindings(rep *proto.VoiceLintReport) (int, []string) {
	if rep == nil {
		return 0, nil
	}
	total := len(rep.HardBlocks) + len(rep.SoftHints)
	if total == 0 {
		return 0, nil
	}
	raw := make([]string, 0, total)
	for _, hb := range rep.HardBlocks {
		if hb.Code != "" {
			raw = append(raw, string(hb.Code))
		}
	}
	for _, sh := range rep.SoftHints {
		if sh.Code != "" {
			raw = append(raw, string(sh.Code))
		}
	}
	if len(raw) == 0 {
		return total, nil
	}
	clean, accepted := sanitizeFunnelCodesWithAccepted(raw)
	return accepted, clean
}

func resolveFunnelIdentity(identity string, isBot bool) string {
	if isBot {
		return FunnelIdentityBot
	}
	switch strings.ToLower(strings.TrimSpace(identity)) {
	case FunnelIdentityUser:
		return FunnelIdentityUser
	case FunnelIdentityBot:
		return FunnelIdentityBot
	default:
		return FunnelIdentityUnknown
	}
}

// ResolveMessageSendIdentity resolves the closed sender identity label ("user", "bot", or
// "unknown") from prepared sender options and defaultSender, falling back to the raw identity flag.
func ResolveMessageSendIdentity(identity string, prepOptions []assistantwire.InboxOutboundOption, defaultSender proto.SenderKey) string {
	if primary := outboundvoice.PrimaryOption(prepOptions, defaultSender); primary != nil && !primary.Disabled {
		if primary.Identity == connectorwire.OutboundIdentityBot {
			return FunnelIdentityBot
		}
		if primary.Identity == connectorwire.OutboundIdentityUser {
			return FunnelIdentityUser
		}
	}
	if outboundvoice.IsBotSenderKey(string(defaultSender)) || strings.EqualFold(strings.TrimSpace(identity), FunnelIdentityBot) {
		return FunnelIdentityBot
	}
	if strings.EqualFold(strings.TrimSpace(identity), FunnelIdentityUser) {
		return FunnelIdentityUser
	}
	return FunnelIdentityUnknown
}

func normalizeFunnelChecker(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FunnelCheckerVoiceLint:
		return FunnelCheckerVoiceLint
	case FunnelCheckerVisibleWrite:
		return FunnelCheckerVisibleWrite
	case FunnelCheckerOutboundHook:
		return FunnelCheckerOutboundHook
	case FunnelCheckerCompose:
		return FunnelCheckerCompose
	default:
		return ""
	}
}

func normalizeFunnelStage(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FunnelStageEligible:
		return FunnelStageEligible
	case FunnelStageInvoked:
		return FunnelStageInvoked
	case FunnelStageApplied:
		return FunnelStageApplied
	case FunnelStageSkipped:
		return FunnelStageSkipped
	case FunnelStageFailed:
		return FunnelStageFailed
	case FunnelStagePlatformReceipt:
		return FunnelStagePlatformReceipt
	default:
		return ""
	}
}

func normalizeFunnelReason(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	switch trimmed {
	case FunnelReasonModeOff,
		FunnelReasonBotIdentity,
		FunnelReasonOwnerAuthored,
		FunnelReasonFastPathStanding,
		FunnelReasonFastPathComposite,
		FunnelReasonFastPathDelegated,
		FunnelReasonPrivacyBlocked,
		FunnelReasonSelfChat,
		FunnelReasonNoProvider,
		FunnelReasonTimeout,
		FunnelReasonAirlockRejected,
		FunnelReasonProviderError,
		FunnelReasonEmptyCandidate,
		FunnelReasonAlreadyDelivered,
		FunnelReasonRefused,
		FunnelReasonUnavailable,
		FunnelReasonSent,
		FunnelReasonUnknown:
		return trimmed
	default:
		return FunnelReasonUnknown
	}
}

func normalizeFunnelOrigin(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "main", "leader", "inbox_agent", "desktop", "api":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func normalizeFunnelIdentity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case FunnelIdentityUser:
		return FunnelIdentityUser
	case FunnelIdentityBot:
		return FunnelIdentityBot
	default:
		return FunnelIdentityUnknown
	}
}

func normalizeFunnelMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FunnelModeOff, FunnelModeShadow, FunnelModeEnforce, FunnelModeAdvisory, FunnelModeStrict:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func sanitizeFunnelCodes(in []string) []string {
	clean, _ := sanitizeFunnelCodesWithAccepted(in)
	return clean
}

func sanitizeFunnelCodesWithAccepted(in []string) ([]string, int) {
	if len(in) == 0 {
		return nil, 0
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	accepted := 0
	for _, item := range in {
		code := sanitizeHookCode(item)
		if code == "" || strings.HasPrefix(strings.ToLower(code), outboundvoice.OutboundEventIDPrefix) || !hasASCIILetter(code) {
			continue
		}
		accepted++
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	if len(out) == 0 {
		return nil, 0
	}
	slices.SortFunc(out, cmp.Compare)
	return out, accepted
}

func hasASCIILetter(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}

func formatFunnelLogFields(w funnelEventWire) string {
	parts := make([]string, 0, 12)
	parts = append(parts, "event="+w.Event, "checker="+w.Checker, "stage="+w.Stage)
	if w.EventID != "" {
		parts = append(parts, "event_id="+w.EventID)
	}
	if w.Reason != "" {
		parts = append(parts, "reason="+w.Reason)
	}
	if w.Channel != "" {
		parts = append(parts, "channel="+w.Channel)
	}
	if w.Origin != "" {
		parts = append(parts, "origin="+w.Origin)
	}
	if w.Identity != "" {
		parts = append(parts, "identity="+w.Identity)
	}
	if w.Mode != "" {
		parts = append(parts, "mode="+w.Mode)
	}
	if w.FindingCount > 0 {
		parts = append(parts, fmt.Sprintf("finding_count=%d", w.FindingCount))
	}
	if len(w.Codes) > 0 {
		parts = append(parts, "codes="+strings.Join(w.Codes, ","))
	}
	if w.HasMessageRef {
		parts = append(parts, "has_message_ref=true")
	}
	if w.LatencyMS > 0 {
		parts = append(parts, fmt.Sprintf("latency_ms=%d", w.LatencyMS))
	}
	return strings.Join(parts, " ")
}
