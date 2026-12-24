package outboundcomposeadapt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/larkfamily"
	"github.com/nwverse/persona/server/internal/assistant/outboundreceipt"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

const (
	defaultMaxConcurrentAsync = 16
)

// AsyncPublishRequest is an immutable input for RunAsyncDetached: the decoupled async pipeline
// that returns a pendingActionID immediately, runs compose/fallback within deadline in the
// background, freezes the immutable payload hash, and publishes the card ONCE.
type AsyncPublishRequest struct {
	actionID   string
	cardID     string
	dedupScope string
	envelope   visiblewrite.Envelope
	contextReq ContextRequest
	deadline   time.Duration
	verbatim   bool
	userEdited bool
	mode       outboundcompose.Mode
	onAbort    func(context.Context)
	eventID    string
	identity   string
	intent     *outboundcompose.OutboundIntent
}

// AsyncPublishOption configures optional fields on AsyncPublishRequest.
type AsyncPublishOption func(*AsyncPublishRequest)

func WithAsyncCardID(cardID string) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if s := strings.TrimSpace(cardID); s != "" {
			r.cardID = s
		}
	}
}

func WithAsyncDedupScope(scope string) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if s := strings.TrimSpace(scope); s != "" {
			r.dedupScope = s
		}
	}
}

func WithAsyncDeadline(d time.Duration) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if d > 0 {
			r.deadline = d
		}
	}
}

func WithAsyncMode(mode outboundcompose.Mode) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if mode.Valid() {
			r.mode = mode
		}
	}
}

func WithAsyncVerbatim(v bool) AsyncPublishOption {
	return func(r *AsyncPublishRequest) { r.verbatim = v }
}

func WithAsyncUserEdited(v bool) AsyncPublishOption {
	return func(r *AsyncPublishRequest) { r.userEdited = v }
}

// WithAsyncOnAbort registers a cleanup callback invoked if background publishFn panics before
// settling, allowing callers to finalize pre-written journal entries without adding extra recover
// sites outside outboundcomposeadapt.
func WithAsyncOnAbort(fn func(context.Context)) AsyncPublishOption {
	return func(r *AsyncPublishRequest) { r.onAbort = fn }
}

func WithAsyncEventID(id string) AsyncPublishOption {
	return func(r *AsyncPublishRequest) { r.eventID = outboundvoice.NormalizeOutboundEventID(id) }
}

func WithAsyncIdentity(identity string) AsyncPublishOption {
	return func(r *AsyncPublishRequest) { r.identity = normalizeFunnelIdentity(identity) }
}

// WithAsyncIntent attaches a first-class OutboundIntent to the async compose request.
func WithAsyncIntent(intent outboundcompose.OutboundIntent) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if intent.HasContent() {
			cp := intent
			r.intent = &cp
		}
	}
}

// WithAsyncGroupOptions propagates non-KB group chat shape from prepared sender options so
// non-KB group chats are classified as im_group instead of im_dm.
func WithAsyncGroupOptions(prepOptions []assistantwire.InboxOutboundOption, defaultSender proto.SenderKey) AsyncPublishOption {
	return func(r *AsyncPublishRequest) {
		if primary := outboundvoice.PrimaryOption(prepOptions, defaultSender); primary != nil && primary.ChatScope == connectorwire.OutboundChatScopeGroup {
			r.contextReq.isGroup = true
		}
	}
}

// NewAsyncPublishRequest constructs an immutable AsyncPublishRequest.
func NewAsyncPublishRequest(actionID string, env visiblewrite.Envelope, ctxReq ContextRequest, opts ...AsyncPublishOption) AsyncPublishRequest {
	id := strings.TrimSpace(actionID)
	if id == "" {
		id = env.ActionID()
	}
	if id == "" {
		id = newPendingActionID()
	}
	req := AsyncPublishRequest{
		actionID:   id,
		envelope:   env,
		contextReq: ctxReq,
		deadline:   outboundcompose.DefaultIMDeadline,
		mode:       outboundcompose.ModeEnforce,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&req)
		}
	}
	return req
}

func (r AsyncPublishRequest) ActionID() string                { return r.actionID }
func (r AsyncPublishRequest) CardID() string                  { return r.cardID }
func (r AsyncPublishRequest) DedupScope() string              { return r.dedupScope }
func (r AsyncPublishRequest) Envelope() visiblewrite.Envelope { return r.envelope }
func (r AsyncPublishRequest) ContextReq() ContextRequest      { return r.contextReq }
func (r AsyncPublishRequest) Deadline() time.Duration         { return r.deadline }
func (r AsyncPublishRequest) Verbatim() bool                  { return r.verbatim }
func (r AsyncPublishRequest) UserEdited() bool                { return r.userEdited }
func (r AsyncPublishRequest) Mode() outboundcompose.Mode      { return r.mode }
func (r AsyncPublishRequest) EventID() string                 { return r.eventID }
func (r AsyncPublishRequest) Identity() string                { return r.identity }
func (r AsyncPublishRequest) Intent() (outboundcompose.OutboundIntent, bool) {
	if r.intent == nil {
		return outboundcompose.OutboundIntent{}, false
	}
	return *r.intent, true
}

// WithEventID returns a copy of r with the normalized opaque outbound event ID set.
func (r AsyncPublishRequest) WithEventID(id string) AsyncPublishRequest {
	r.eventID = outboundvoice.NormalizeOutboundEventID(id)
	return r
}

// WithOnAbort returns a copy of r with the given abort callback set.
func (r AsyncPublishRequest) WithOnAbort(fn func(context.Context)) AsyncPublishRequest {
	r.onAbort = fn
	return r
}

// FrozenPublishResult is the immutable, hash-bound payload handed once to the card publisher after
// background compose or baseline fallback completes (Invariant I1: never mutated after publication).
type FrozenPublishResult struct {
	pendingActionID        string
	actionToken            string
	finalText              string
	baselineText           string
	adopted                bool
	composed               bool
	usedBaseline           bool
	degraded               bool
	degradedExplicitIntent bool
	candidateHash          string
	preSendWarnings        []string
	missingDecisionAsk     bool
	dialectResidual        bool
	rendererVersion        string
	canonicalPayloadHash   string
	outcome                composeOutcome
	// hookAnnotations/hookGuardCodes carry the legal, classified signals from the
	// outboundhook provider whose candidate was screened. They are advisory
	// hints only; the Core visiblewrite airlock stays authoritative for adoption.
	hookAnnotations []HookAnnotation
	hookGuardCodes  []string
}

// HookAnnotation is the adapter-local, body-free view of a provider annotation.
// Only the closed code and severity survive; provider prose is dropped so a
// provider-controlled message can never reach logs or card text unchanged.
type HookAnnotation struct {
	code     string
	severity string
}

func newHookAnnotation(code, severity string) HookAnnotation {
	return HookAnnotation{code: code, severity: severity}
}

// Code returns the allowlisted annotation classification code.
func (a HookAnnotation) Code() string { return a.code }

// Severity returns the closed severity token (for example "soft").
func (a HookAnnotation) Severity() string { return a.severity }

func (f FrozenPublishResult) PendingActionID() string      { return f.pendingActionID }
func (f FrozenPublishResult) EventID() string              { return f.actionToken }
func (f FrozenPublishResult) FinalText() string            { return f.finalText }
func (f FrozenPublishResult) BaselineText() string         { return f.baselineText }
func (f FrozenPublishResult) Composed() bool               { return f.composed }
func (f FrozenPublishResult) UsedBaseline() bool           { return f.usedBaseline }
func (f FrozenPublishResult) Degraded() bool               { return f.degraded }
func (f FrozenPublishResult) DegradedExplicitIntent() bool { return f.degradedExplicitIntent }
func (f FrozenPublishResult) CandidateHash() string        { return f.candidateHash }
func (f FrozenPublishResult) PreSendWarnings() []string    { return slices.Clone(f.preSendWarnings) }
func (f FrozenPublishResult) DialectResidual() bool        { return f.dialectResidual }
func (f FrozenPublishResult) HasDialectResidual() bool     { return f.dialectResidual }

// EffectiveAnnotations returns (missingDecisionAsk, dialectResidual) for the text
// that actually reached the card. When a composed result was rejected by the
// caller's post-validation (composed && !applied), the card shows the
// deterministic baseline, for which the extension's candidate annotations are
// not valid; both advisory hints are then reported false rather than leaking
// signals computed for the discarded draft.
func (f FrozenPublishResult) EffectiveAnnotations(applied bool) (missingDecisionAsk, dialectResidual bool) {
	if f.composed && !applied {
		return false, false
	}
	return f.missingDecisionAsk, f.dialectResidual
}

// EffectivePreSendWarnings returns defensive-copied sender-only warnings for the
// text that actually reached the card:
//   - Returns nil when !f.adopted (blocks degraded, fallback, airlock-rejected,
//     timeout, breaker-open, and shadow candidates from leaking warnings).
//   - Returns nil when f.composed && !applied (blocks candidates rejected by
//     post-compose guards such as ApplyComposedMessageSendText or
//     ApplyComposedInboxMentions).
//   - Otherwise returns slices.Clone(f.preSendWarnings), covering both an
//     adopted rewrite that applied and an adopted verbatim-baseline result
//     carrying legitimate sender warnings (for example a missing URL or
//     undefined term).
func (f FrozenPublishResult) EffectivePreSendWarnings(applied bool) []string {
	if !f.adopted || (f.composed && !applied) {
		return nil
	}
	return slices.Clone(f.preSendWarnings)
}

func (f FrozenPublishResult) RendererVersion() string      { return f.rendererVersion }
func (f FrozenPublishResult) CanonicalPayloadHash() string { return f.canonicalPayloadHash }
func (f FrozenPublishResult) Outcome() composeOutcome      { return f.outcome }

// HookAnnotations returns a defensive copy of the classified provider annotations.
func (f FrozenPublishResult) HookAnnotations() []HookAnnotation {
	return slices.Clone(f.hookAnnotations)
}

// HookGuardCodes returns a defensive copy of the provider guard codes.
func (f FrozenPublishResult) HookGuardCodes() []string {
	return slices.Clone(f.hookGuardCodes)
}

// ComponentOption configures a Component instance.
type ComponentOption func(*Component)

func WithClock(now func() time.Time) ComponentOption {
	return func(c *Component) {
		if now != nil {
			c.now = now
		}
	}
}

// WithTelemetrySink overrides the anonymous log+file sink. It is a test seam;
// production wiring always builds the default rotating sink.
func WithTelemetrySink(sink *LogAndFileSink) ComponentOption {
	return func(c *Component) {
		if sink != nil {
			c.sink = sink
		}
	}
}

// MessageSendShadowEligible evaluates orthogonal external-human audience eligibility for
// message_send drafts: eligibility depends strictly on whether the target is an external human
// (excluding privacy-review and self-chat targets), decoupled from BotDM options or defaultSender.
// All eligible targets fail closed with internalWorkspace=false (PrivacyExternalShared).
func MessageSendShadowEligible(
	identity string,
	protoOpts []proto.SenderOption,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
	needsPrivacyReview bool,
) (eligible bool, internalWorkspace bool) {
	ok, internalWS, _ := messageSendShadowEligibility(identity, protoOpts, prepOptions, defaultSender, needsPrivacyReview)
	return ok, internalWS
}

func messageSendShadowEligibility(
	_ string,
	_ []proto.SenderOption,
	prepOptions []assistantwire.InboxOutboundOption,
	_ proto.SenderKey,
	needsPrivacyReview bool,
) (eligible bool, internalWorkspace bool, skipReason string) {
	if needsPrivacyReview {
		return false, false, FunnelReasonPrivacyBlocked
	}
	for _, opt := range prepOptions {
		if isSelfChatOption(opt) {
			return false, false, FunnelReasonSelfChat
		}
	}
	// External human eligibility is orthogonal to sender identity (bot vs user) and BotDM option
	// presence: a 1:1 DM with a human colleague often carries [botOpt(BotDM), userOpt(OwnerDM)]
	// with defaultSender=bot and must still run the Core communication primitive.
	return true, false, ""
}

// MessageSendComposeEligible enforces orthogonal external-human audience eligibility for
// message_send drafts, including local KB self-chat and pure bot-chat exclusion.
// All eligible targets fail closed to PrivacyExternalShared (internalWorkspace=false).
func (c *Component) MessageSendComposeEligible(
	identity string,
	protoOpts []proto.SenderOption,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
	needsPrivacyReview bool,
	channel, target, chatTitle, ownerName string,
) (eligible bool, internalWorkspace bool) {
	ok, internalWS, _ := c.messageSendComposeEligibility(identity, protoOpts, prepOptions, defaultSender, needsPrivacyReview, channel, target, chatTitle, ownerName)
	return ok, internalWS
}

func (c *Component) messageSendComposeEligibility(
	identity string,
	protoOpts []proto.SenderOption,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
	needsPrivacyReview bool,
	channel, target, chatTitle, ownerName string,
) (eligible bool, internalWorkspace bool, skipReason string) {
	ok, _, reason := messageSendShadowEligibility(identity, protoOpts, prepOptions, defaultSender, needsPrivacyReview)
	if !ok {
		return false, false, reason
	}
	switch c.classifyMessageSendAudience(channel, target, chatTitle, ownerName, prepOptions, defaultSender) {
	case outboundreceipt.AudienceSelf:
		return false, false, FunnelReasonSelfChat
	case outboundreceipt.AudienceBot:
		return false, false, FunnelReasonBotIdentity
	default:
		return true, false, ""
	}
}

func (c *Component) classifyMessageSendAudience(
	channel, target, chatTitle, ownerName string,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
) outboundreceipt.RecipientAudience {
	for _, opt := range prepOptions {
		if isSelfChatOption(opt) {
			return outboundreceipt.AudienceSelf
		}
	}
	if outboundvoice.IsSelfChatIdentifier(target) || outboundvoice.IsSelfChatLabel(chatTitle) {
		return outboundreceipt.AudienceSelf
	}
	isGroup := false
	if primary := outboundvoice.PrimaryOption(prepOptions, defaultSender); primary != nil {
		isGroup = primary.ChatScope == connectorwire.OutboundChatScopeGroup
	}
	if !isGroup && strings.TrimSpace(ownerName) != "" && strings.TrimSpace(chatTitle) != "" &&
		strings.EqualFold(strings.TrimSpace(ownerName), strings.TrimSpace(chatTitle)) {
		return outboundreceipt.AudienceSelf
	}
	if c != nil && c.host != nil {
		if eng, _ := c.host.Knowledge(); eng != nil && eng.Store != nil {
			targets := []string{target}
			for _, opt := range prepOptions {
				for _, cand := range []string{opt.ResolvedTarget, opt.DispatchTarget} {
					if cand != "" && !slices.Contains(targets, cand) {
						targets = append(targets, cand)
					}
				}
			}
			for _, cand := range targets {
				if chat := lookupSameChatLocal(eng.Store, channel, cand); chat != nil {
					if chat.Kind == "bot" {
						return outboundreceipt.AudienceBot
					}
					if outboundvoice.IsSelfChatLabel(chat.Name) ||
						outboundvoice.IsSelfChatIdentifier(chat.SourceID) ||
						outboundvoice.IsSelfChatIdentifier(chat.ID) {
						return outboundreceipt.AudienceSelf
					}
					if chat.Kind == "dm" && len(chat.People) > 0 {
						allSelf := true
						for _, pid := range chat.People {
							p, ok := eng.Store.Person(pid)
							if !ok || p == nil || p.Status != "self" {
								allSelf = false
								break
							}
						}
						if allSelf {
							return outboundreceipt.AudienceSelf
						}
					}
				}
			}
		}
	}
	return outboundreceipt.AudienceExternalHuman
}

func isSelfChatOption(opt assistantwire.InboxOutboundOption) bool {
	if outboundvoice.IsSelfChatIdentifier(opt.ResolvedTarget) ||
		outboundvoice.IsSelfChatIdentifier(opt.DispatchTarget) {
		return true
	}
	if outboundvoice.IsSelfChatLabel(opt.ResolvedName) || outboundvoice.IsSelfChatLabel(opt.Detail) {
		return true
	}
	if opt.ChatScope == connectorwire.OutboundChatScopeOwnerDM {
		if ownerFromLabel := extractMeLabelName(opt.Label); ownerFromLabel != "" &&
			strings.EqualFold(ownerFromLabel, strings.TrimSpace(opt.ResolvedName)) {
			return true
		}
	}
	return false
}

func (c *Component) isSelfChatTarget(
	channel, target, chatTitle, ownerName string,
	prepOptions []assistantwire.InboxOutboundOption,
	defaultSender proto.SenderKey,
) bool {
	aud := c.classifyMessageSendAudience(channel, target, chatTitle, ownerName, prepOptions, defaultSender)
	return aud == outboundreceipt.AudienceSelf || aud == outboundreceipt.AudienceBot
}

func extractMeLabelName(label string) string {
	s := strings.TrimSpace(label)
	for _, pair := range [][2]string{
		{"Me (", ")"},
		{"本人（", "）"}, // i18n-ignore: matches localized zh-Hans sender_user_label_named format
		{"本人(", ")"}, // i18n-ignore: matches localized zh-Hans sender_user_label_named variant
	} {
		if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) {
			inner := strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])])
			if inner != "" && !strings.EqualFold(inner, "lark-cli") && !strings.EqualFold(inner, "plugin") {
				return inner
			}
		}
	}
	return ""
}

// ResolveInboxShadowTarget resolves a canonical chat/thread target and conservative workspace
// classification for an Inbox reply without falling back to raw item IDs.
// Because Lark groups can be cross-tenant/external and InboxLark.IsGroup does not attest
// same-tenant membership, all resolved Inbox targets fail closed with internalWorkspace=false
// (PrivacyExternalShared).
func ResolveInboxShadowTarget(source, larkFeedID string, larkIsGroup bool, connThread, mailThread, mailFrom string) (target string, internalWorkspace bool) {
	_ = larkIsGroup
	if feed := strings.TrimSpace(larkFeedID); feed != "" {
		return feed, false
	}
	if thread := strings.TrimSpace(connThread); thread != "" {
		if larkfamily.IsSource(source) {
			if chat := larkfamily.Chat(thread); chat != "" {
				return chat, false
			}
		}
		return thread, false
	}
	if mt := strings.TrimSpace(mailThread); mt != "" {
		return mt, false
	}
	return strings.TrimSpace(mailFrom), false
}

type inFlightPublishEntry struct {
	cardID string
	ready  chan struct{}
	err    error
}

// Component owns Persona's runtime outbound compose orchestration: the neutral
// outboundhook enforce route with Core airlock re-screening and strict
// fail-open baseline, scoped ActionID+Revision dedup, local zero-RPC Context
// Pack assembly, bounded background execution, and the decoupled async
// card-publish primitive. The document-brief vertical now runs only through the
// outboundhook dispatcher (the optional document-brief module supplies
// candidates); Core retains the authoritative doc airlock and the I6 ledger.
type Component struct {
	host               Host
	docLedger          *DocWriteLedger
	sink               *LogAndFileSink
	now                func() time.Time
	asyncCap           int
	asyncSem           chan struct{}
	asyncWG            sync.WaitGroup
	inFlightMu         sync.Mutex
	inFlightPublish    map[string]*inFlightPublishEntry
	hook               *HookShadow
	legacyHookFallback bool
	completer          outboundcompose.Completer
	ownerStyleSamples  OwnerStyleSamplesFunc
	actionLedger       *outboundreceipt.ActionLedger
	bridge             modeBridgeState
	// bridgeContributors is the optional installed-extension lister used by the
	// mode bridge when the static composition-root target is absent (trimmed
	// builds). Nil in tests/embeddings.
	bridgeContributors modeBridgeContributorSource
	// moduleOn reports whether a registered bridge target's owner module is
	// runtime-on (moduleswitch.Set.On). Nil means every module is on.
	moduleOn func(moduleID string) bool
}

// New constructs a Component wired to the anonymous log+file telemetry sink
// and the local document write ledger. The model client seam on Host is no
// longer consumed here: all LLM candidates arrive through outboundhook
// providers owned by the optional modules/extensions.
func New(host Host, opts ...ComponentOption) *Component {
	c := &Component{
		host:            host,
		now:             time.Now,
		asyncCap:        defaultMaxConcurrentAsync,
		inFlightPublish: make(map[string]*inFlightPublishEntry),
	}
	kbDir := ""
	if host != nil {
		_, kbDir = host.Knowledge()
		c.sink = NewLogAndFileSink(kbDir, host.Logf)
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.asyncSem = make(chan struct{}, c.asyncCap)
	c.docLedger = NewDocWriteLedger(kbDir, c.now)
	if c.actionLedger == nil {
		var logf func(string, ...any)
		if host != nil {
			logf = host.Logf
		}
		c.actionLedger = outboundreceipt.NewActionLedger(
			outboundreceipt.WithLedgerClock(c.now),
			outboundreceipt.WithBreakerLogf(logf),
		)
	}
	return c
}

// InboxShadowSnapshot is a strictly scalar, immutable value snapshot of an InboxItem captured
// while the caller holds its inbox mutex so background shadow dispatch never reads mutable
// InboxItem pointer fields after unlock (eliminating data races). All fields are unexported.
type InboxShadowSnapshot struct {
	itemID      string
	source      string
	account     string
	title       string
	incomingCtx string
	machine     string
	session     string
	todoID      string
	larkFeedID  string
	larkIsGroup bool
	connThread  string
	mailThread  string
	mailFrom    string
	fromMachine string
	fromSession string
	version     int
	draft       string
	ask         string
	mentions    []connectorwire.InboxMention
	eventID     string
	valid       bool
}

// NewInboxShadowSnapshot constructs an immutable InboxShadowSnapshot from scalar values read
// under the inbox lock.
func NewInboxShadowSnapshot(
	itemID, source, account, title, incomingCtx string,
	machine, session, todoID string,
	larkFeedID string, larkIsGroup bool,
	connThread, mailThread, mailFrom string,
	fromMachine, fromSession string,
	version int, draft, ask string,
) InboxShadowSnapshot {
	if strings.TrimSpace(itemID) == "" || strings.TrimSpace(draft) == "" {
		return InboxShadowSnapshot{}
	}
	return InboxShadowSnapshot{
		itemID:      itemID,
		source:      source,
		account:     account,
		title:       title,
		incomingCtx: incomingCtx,
		machine:     machine,
		session:     session,
		todoID:      todoID,
		larkFeedID:  larkFeedID,
		larkIsGroup: larkIsGroup,
		connThread:  connThread,
		mailThread:  mailThread,
		mailFrom:    mailFrom,
		fromMachine: fromMachine,
		fromSession: fromSession,
		version:     version,
		draft:       draft,
		ask:         ask,
		valid:       true,
	}
}

func (s InboxShadowSnapshot) Valid() bool         { return s.valid }
func (s InboxShadowSnapshot) Machine() string     { return s.machine }
func (s InboxShadowSnapshot) Session() string     { return s.session }
func (s InboxShadowSnapshot) FromMachine() string { return s.fromMachine }
func (s InboxShadowSnapshot) FromSession() string { return s.fromSession }
func (s InboxShadowSnapshot) Draft() string       { return s.draft }
func (s InboxShadowSnapshot) EventID() string     { return s.eventID }

// WithDraft returns a copy of s with an updated draft text while keeping all other snapshot fields immutable.
func (s InboxShadowSnapshot) WithDraft(draft string) InboxShadowSnapshot {
	cp := s
	cp.draft = draft
	cp.valid = strings.TrimSpace(cp.itemID) != "" && strings.TrimSpace(draft) != ""
	return cp
}

// WithMentions returns a copy of s carrying structured reply mentions so Inbox composition protects
// every authorized @mention token.
func (s InboxShadowSnapshot) WithMentions(mentions []connectorwire.InboxMention) InboxShadowSnapshot {
	cp := s
	cp.mentions = slices.Clone(mentions)
	return cp
}

// WithEventID returns a copy of s carrying a normalized opaque outbound event ID.
func (s InboxShadowSnapshot) WithEventID(id string) InboxShadowSnapshot {
	cp := s
	cp.eventID = outboundvoice.NormalizeOutboundEventID(id)
	return cp
}

// ComposeInboxReply runs synchronous, deadline-bounded (30s) outbound
// composition for an Inbox reply suggestion or on-demand draft with
// fail-closed PrivacyExternalShared scope, ActionID "inbox:"+itemID, and
// Revision=expectedVersion. It uses the outboundhook enforce route with the
// Core airlock re-screen and strict deterministic-baseline fail-open.
func (c *Component) ComposeInboxReply(ctx context.Context, snap InboxShadowSnapshot) FrozenPublishResult {
	if c != nil && snap.eventID == "" {
		snap.eventID = c.BeginMessageSendIngress()
	}
	if c == nil || !snap.valid || strings.TrimSpace(snap.draft) == "" {
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageSkipped,
			WithFunnelEventID(snap.eventID),
			WithFunnelReason(FunnelReasonEmptyCandidate),
			WithFunnelChannel(snap.source),
			WithFunnelOrigin(visiblewrite.OriginInboxAgent.String()),
			WithFunnelMode(FunnelModeEnforce),
		))
		return FrozenPublishResult{
			finalText:    snap.draft,
			baselineText: snap.draft,
			usedBaseline: true,
		}
	}
	target, internalWS := ResolveInboxShadowTarget(snap.source, snap.larkFeedID, snap.larkIsGroup, snap.connThread, snap.mailThread, snap.mailFrom)
	if target == "" {
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageSkipped,
			WithFunnelEventID(snap.eventID),
			WithFunnelReason(FunnelReasonUnknown),
			WithFunnelChannel(snap.source),
			WithFunnelOrigin(visiblewrite.OriginInboxAgent.String()),
			WithFunnelMode(FunnelModeEnforce),
		))
		return FrozenPublishResult{
			finalText:    snap.draft,
			baselineText: snap.draft,
			usedBaseline: true,
		}
	}
	c.RecordFunnelEvent(NewFunnelEvent(
		FunnelCheckerCompose, FunnelStageEligible,
		WithFunnelEventID(snap.eventID),
		WithFunnelChannel(snap.source),
		WithFunnelOrigin(visiblewrite.OriginInboxAgent.String()),
		WithFunnelMode(FunnelModeEnforce),
	))
	return c.ComposeSync(ctx, buildInboxComposeRequest(snap, target, internalWS, outboundcompose.ModeEnforce))
}

func buildInboxComposeRequest(
	snap InboxShadowSnapshot,
	target string,
	internalWS bool,
	mode outboundcompose.Mode,
	extraOpts ...AsyncPublishOption,
) AsyncPublishRequest {
	ch, scope := resolveShadowChannelAndScope(snap.source, internalWS)
	policy, ok := visiblewrite.LookupBuiltin("inbox_suggest")
	if !ok {
		policy = visiblewrite.NewToolPolicy("inbox_suggest", visiblewrite.AudienceHumanExternal)
	}
	actionID := "inbox:" + strings.TrimSpace(snap.itemID)
	if strings.TrimSpace(snap.itemID) == "" {
		actionID = snap.eventID
	}
	envOpts := []visiblewrite.EnvelopeOption{
		visiblewrite.WithActionID(actionID),
		visiblewrite.WithRevision(uint64(max(1, snap.version))),
		visiblewrite.WithChannel(ch),
		visiblewrite.WithOrigin(visiblewrite.OriginInboxAgent),
		visiblewrite.WithPrivacyScope(scope),
		visiblewrite.WithAsk(snap.ask),
		visiblewrite.WithTarget(visiblewrite.NewPayloadTarget(ch, target, visiblewrite.WithTargetAccountScope(snap.account))),
	}
	if len(snap.mentions) > 0 {
		refs := make([]visiblewrite.MentionRef, 0, len(snap.mentions))
		for _, m := range snap.mentions {
			refs = append(refs, visiblewrite.NewMentionRef(string(m.ID), m.Name, ""))
		}
		envOpts = append(envOpts, visiblewrite.WithMentions(refs))
	}
	env := visiblewrite.NewEnvelope(policy, snap.draft, envOpts...)
	ctxReq := NewContextRequest(
		snap.machine, snap.session, snap.source, target, scope, snap.draft,
		WithTodoID(snap.todoID),
		WithAccountScope(snap.account),
		WithChatTitle(snap.title),
		WithAskText(snap.ask),
		WithIncomingContext(snap.incomingCtx),
		WithConversationShape(0, snap.larkIsGroup),
	)
	reqOpts := []AsyncPublishOption{
		WithAsyncMode(mode),
		WithAsyncDeadline(outboundcompose.DefaultInboxDeadline),
		WithAsyncEventID(snap.eventID),
	}
	reqOpts = append(reqOpts, extraOpts...)
	return NewAsyncPublishRequest(actionID, env, ctxReq, reqOpts...)
}

// BuildMessageSendAsyncRequest builds a fail-closed PrivacyExternalShared AsyncPublishRequest for
// message_send with stable ActionID=sendID, Revision=1, optional purpose/verbatim/contextRefs,
// cardID, and in-flight dedup scope.
func BuildMessageSendAsyncRequest(
	machine, session, sendID, cardID, dedupScope string,
	channel, target, accountScope, chatTitle, draft, ask string,
	purpose visiblewrite.IntentPurpose,
	verbatim bool,
	priorThreadRef string,
	mentions []connectorwire.OutboundMention,
	replyTo string,
	replyInThread bool,
	defaultSender string,
	origin visiblewrite.Origin,
	mode outboundcompose.Mode,
	opts ...AsyncPublishOption,
) AsyncPublishRequest {
	ch, scope := resolveShadowChannelAndScope(channel, false)
	targetOpts := []visiblewrite.PayloadTargetOption{
		visiblewrite.WithTargetAccountScope(accountScope),
	}
	if replyTo != "" {
		targetOpts = append(targetOpts, visiblewrite.WithTargetReplyTo(replyTo))
	}
	if replyInThread {
		targetOpts = append(targetOpts, visiblewrite.WithTargetReplyInThread(true))
	}
	if defaultSender != "" {
		targetOpts = append(targetOpts, visiblewrite.WithTargetSender(defaultSender))
	}
	policy, ok := visiblewrite.LookupBuiltin("message_send")
	if !ok {
		policy = visiblewrite.NewToolPolicy("message_send", visiblewrite.AudienceHumanExternal)
	}
	envOpts := []visiblewrite.EnvelopeOption{
		visiblewrite.WithActionID(sendID),
		visiblewrite.WithRevision(1),
		visiblewrite.WithChannel(ch),
		visiblewrite.WithOrigin(normalizeOriginOrMain(origin)),
		visiblewrite.WithPrivacyScope(scope),
		visiblewrite.WithAsk(ask),
		visiblewrite.WithTarget(visiblewrite.NewPayloadTarget(ch, target, targetOpts...)),
	}
	if purpose.Valid() {
		envOpts = append(envOpts, visiblewrite.WithIntent(visiblewrite.NewCommunicationIntent(purpose)))
	}
	if ref := strings.TrimSpace(priorThreadRef); ref != "" {
		envOpts = append(envOpts, visiblewrite.WithContextRefs([]string{ref}))
	}
	if len(mentions) > 0 {
		refs := make([]visiblewrite.MentionRef, 0, len(mentions))
		for _, m := range mentions {
			refs = append(refs, visiblewrite.NewMentionRef(m.Ref, m.Name, ""))
		}
		envOpts = append(envOpts, visiblewrite.WithMentions(refs))
	}
	env := visiblewrite.NewEnvelope(policy, draft, envOpts...)
	ctxReq := NewContextRequest(
		machine, session, channel, target, scope, draft,
		WithAccountScope(accountScope),
		WithChatTitle(chatTitle),
		WithAskText(ask),
	)
	scopeKey := strings.TrimSpace(dedupScope)
	if scopeKey == "" {
		scopeKey = strings.TrimSpace(sendID)
	}
	reqOpts := []AsyncPublishOption{
		WithAsyncCardID(cardID),
		WithAsyncDedupScope(scopeKey),
		WithAsyncMode(mode),
		WithAsyncVerbatim(verbatim),
		WithAsyncDeadline(outboundcompose.DefaultIMDeadline),
	}
	reqOpts = append(reqOpts, opts...)
	return NewAsyncPublishRequest(sendID, env, ctxReq, reqOpts...)
}

// ComposeSync runs bounded synchronous outbound composition (used for
// one-shot non-live IM cards and Inbox replies) through the outboundhook
// enforce route with the Core airlock re-screen and strict baseline fail-open.
func (c *Component) ComposeSync(ctx context.Context, req AsyncPublishRequest) FrozenPublishResult {
	pendingID := req.cardID
	if pendingID == "" {
		pendingID = req.actionID
	}
	if pendingID == "" {
		pendingID = newPendingActionID()
	}
	env := req.envelope
	if env.ActionID() != req.actionID && req.actionID != "" {
		env = cloneEnvelopeWithActionID(env, req.actionID)
	}
	if c == nil || !req.mode.Valid() || req.mode == outboundcompose.ModeOff {
		return freezeDirectBaseline(pendingID, env)
	}
	if ctx == nil {
		ctx = c.baseRunCtx()
	}
	deadline := boundDeadline(env.Channel(), env.Origin(), req.deadline)
	runCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	pack := c.AssembleContextPack(runCtx, req.contextReq)
	switch req.mode {
	case outboundcompose.ModeEnforce:
		return c.dispatchEnforce(runCtx, pendingID, env, pack, req)
	case outboundcompose.ModeShadow:
		return c.dispatchShadow(runCtx, pendingID, env, pack, req)
	default:
		return freezeDirectBaseline(pendingID, env)
	}
}

func resolveShadowChannelAndScope(channel string, internalWorkspace bool) (visiblewrite.Channel, visiblewrite.PrivacyScope) {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "github", "web", "web_publish", "blog", "public":
		return visiblewrite.ChannelWebPublish, visiblewrite.PrivacyPublic
	case "mail", "email":
		return visiblewrite.ChannelEmail, visiblewrite.PrivacyExternalShared
	case "doc", "docs", "feishu_doc", "lark_doc":
		if internalWorkspace {
			return visiblewrite.ChannelDoc, visiblewrite.PrivacyInternalWorkspace
		}
		return visiblewrite.ChannelDoc, visiblewrite.PrivacyExternalShared
	default:
		if internalWorkspace {
			return visiblewrite.ChannelIM, visiblewrite.PrivacyInternalWorkspace
		}
		// Fail-closed default for external, DM, or unknown connectors.
		return visiblewrite.ChannelIM, visiblewrite.PrivacyExternalShared
	}
}

// RunAsyncDetached immediately returns pendingActionID without blocking the caller, runs
// Prepare + ContextPack + Compose + Guard in a bounded background goroutine within the
// deadline (IM 10s / cap 12s; Inbox 30s), freezes the immutable payload with its canonical SHA-256
// hash, and invokes publishFn strictly ONCE.
// Mode semantics:
//   - ModeOff (or invalid): bypasses KB & LLM and publishes deterministic baseline directly.
//   - ModeShadow: runs compose for telemetry, but ALWAYS freezes and publishes baseline text.
//   - ModeEnforce: freezes and publishes composed output (or deterministic baseline on fallback).
func (c *Component) RunAsyncDetached(req AsyncPublishRequest, publishFn func(context.Context, FrozenPublishResult)) string {
	if strings.TrimSpace(req.dedupScope) != "" {
		id, _, _ := c.RunAsyncDetachedDeduplicated(req, nil, publishFn)
		return id
	}
	id, _, _ := c.runAsyncDetachedInternal(req, false, nil, publishFn)
	return id
}

// RunAsyncDetachedDeduplicated is RunAsyncDetached with in-process inFlightPublish deduplication
// keyed by req.DedupScope() (falling back to req.Envelope().ActionID(), then req.ActionID()).
// Concurrent or retried calls sharing an active dedup key return the same pendingCardID with
// deduplicated=true without invoking onOwned, spawning a second goroutine, or publishing a
// duplicate card (Invariant I3). If onOwned returns an error or panics, the reservation is cleaned
// up and waiting callers unblock cleanly without deadlocking.
func (c *Component) RunAsyncDetachedDeduplicated(
	req AsyncPublishRequest,
	onOwned func(pendingCardID string) error,
	publishFn func(context.Context, FrozenPublishResult),
) (pendingCardID string, deduplicated bool, err error) {
	return c.runAsyncDetachedInternal(req, true, onOwned, publishFn)
}

func (c *Component) runAsyncDetachedInternal(
	req AsyncPublishRequest,
	dedupEnabled bool,
	onOwned func(pendingCardID string) error,
	publishFn func(context.Context, FrozenPublishResult),
) (pendingCardID string, deduplicated bool, err error) {
	pendingID := req.cardID
	if pendingID == "" {
		pendingID = req.actionID
	}
	if pendingID == "" {
		pendingID = newPendingActionID()
	}
	if c == nil || publishFn == nil {
		return pendingID, false, nil
	}
	dedupKey := ""
	if dedupEnabled {
		dedupKey = strings.TrimSpace(req.dedupScope)
		if dedupKey == "" {
			dedupKey = strings.TrimSpace(req.envelope.ActionID())
		}
		if dedupKey == "" {
			dedupKey = strings.TrimSpace(req.actionID)
		}
	}
	var entry *inFlightPublishEntry
	if dedupKey != "" {
		for {
			c.inFlightMu.Lock()
			if existing, active := c.inFlightPublish[dedupKey]; active {
				c.inFlightMu.Unlock()
				<-existing.ready
				if existing.err == nil {
					return existing.cardID, true, nil
				}
				continue
			}
			entry = &inFlightPublishEntry{cardID: pendingID, ready: make(chan struct{})}
			c.inFlightPublish[dedupKey] = entry
			c.inFlightMu.Unlock()
			break
		}
	}
	var readyOnce sync.Once
	finishReady := func(readyErr error) {
		readyOnce.Do(func() {
			if entry == nil {
				return
			}
			if readyErr != nil {
				c.inFlightMu.Lock()
				if c.inFlightPublish[dedupKey] == entry {
					delete(c.inFlightPublish, dedupKey)
				}
				entry.err = readyErr
				c.inFlightMu.Unlock()
			}
			close(entry.ready)
		})
	}
	launched := false
	defer func() {
		if !launched {
			finishReady(errors.New("async publish aborted before launch"))
		}
	}()
	releaseInFlight := func() {
		if dedupKey == "" {
			return
		}
		c.inFlightMu.Lock()
		if c.inFlightPublish[dedupKey] == entry {
			delete(c.inFlightPublish, dedupKey)
		}
		c.inFlightMu.Unlock()
	}

	// Prepare execution context and envelope BEFORE running onOwned so a panic in setup never
	// leaves an orphaned journal entry or deadlocked dedup waiter.
	baseCtx := c.baseRunCtx()
	env := req.envelope
	if req.actionID != "" && env.ActionID() != req.actionID {
		env = cloneEnvelopeWithActionID(env, req.actionID)
	} else if env.ActionID() == "" {
		env = cloneEnvelopeWithActionID(env, pendingID)
	}
	deadline := boundDeadline(env.Channel(), env.Origin(), req.deadline)
	if onOwned != nil {
		if ownErr := onOwned(pendingID); ownErr != nil {
			finishReady(ownErr)
			return "", false, ownErr
		}
	}
	publishBaseline := func() {
		publishFn(baseCtx, freezeDirectBaseline(pendingID, env))
	}
	safeAbort := func() {
		if req.onAbort == nil {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				c.logPanic("abort", r)
			}
		}()
		req.onAbort(baseCtx)
	}
	safePublishBaseline := func() {
		defer func() {
			if r := recover(); r != nil {
				c.logPanic("baseline publish", r)
				safeAbort()
			}
		}()
		publishBaseline()
	}

	// ModeOff bypasses KB, LLM, and background concurrency queue completely.
	if !req.mode.Valid() || req.mode == outboundcompose.ModeOff {
		launched = true
		finishReady(nil)
		c.asyncWG.Add(1)
		go func() {
			defer c.asyncWG.Done()
			defer releaseInFlight()
			safePublishBaseline()
		}()
		return pendingID, false, nil
	}

	// Bound concurrent async compose goroutines; if saturated, fail open immediately to baseline.
	select {
	case c.asyncSem <- struct{}{}:
	default:
		c.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerCompose, FunnelStageFailed,
			WithFunnelEventID(req.eventID),
			WithFunnelReason(FunnelReasonUnavailable),
			WithFunnelChannel(env.Channel().String()),
			WithFunnelOrigin(env.Origin().String()),
			WithFunnelIdentity(req.identity),
			WithFunnelMode(req.mode.String()),
		))
		launched = true
		finishReady(nil)
		c.asyncWG.Add(1)
		go func() {
			defer c.asyncWG.Done()
			defer releaseInFlight()
			safePublishBaseline()
		}()
		return pendingID, false, nil
	}

	launched = true
	finishReady(nil)
	c.asyncWG.Add(1)
	go func() {
		// Register asyncWG.Done and releaseInFlight as the outermost defers so even a panic
		// inside logPanic or safePublishBaseline cannot leak the reservation or stall tests.
		defer c.asyncWG.Done()
		defer releaseInFlight()
		published := false
		defer func() {
			<-c.asyncSem
			if r := recover(); r != nil {
				c.logPanic("async", r)
				if !published {
					published = true
					safePublishBaseline()
				} else {
					safeAbort()
				}
			}
		}()
		runCtx, cancel := context.WithTimeout(baseCtx, deadline)
		defer cancel()
		pack := c.AssembleContextPack(runCtx, req.contextReq)
		var frozen FrozenPublishResult
		switch req.mode {
		case outboundcompose.ModeEnforce:
			frozen = c.dispatchEnforce(runCtx, pendingID, env, pack, req)
		case outboundcompose.ModeShadow:
			frozen = c.dispatchShadow(runCtx, pendingID, env, pack, req)
		default:
			frozen = freezeDirectBaseline(pendingID, env)
		}
		published = true
		publishFn(baseCtx, frozen)
	}()
	return pendingID, false, nil
}

func (c *Component) waitAsync() {
	if c != nil {
		c.asyncWG.Wait()
	}
}

func (c *Component) logPanic(scope string, r any) {
	if c != nil && c.host != nil {
		c.host.Logf("outbound compose %s panic: %v\n%s", scope, r, debug.Stack())
	}
}

func (c *Component) baseRunCtx() context.Context {
	if c.host != nil {
		if ctx := c.host.RunCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func boundDeadline(ch visiblewrite.Channel, origin visiblewrite.Origin, requested time.Duration) time.Duration {
	if origin == visiblewrite.OriginInboxAgent || ch == visiblewrite.ChannelEmail || ch == visiblewrite.ChannelDoc {
		if requested <= 0 || requested > outboundcompose.DefaultInboxDeadline {
			return outboundcompose.DefaultInboxDeadline
		}
		return requested
	}
	// Interactive IM & default channels: 10s default, hard cap 12s (Invariant I5).
	if requested <= 0 {
		return outboundcompose.DefaultIMDeadline
	}
	if requested > outboundcompose.MaxIMDeadline {
		return outboundcompose.MaxIMDeadline
	}
	return requested
}

func freezeDirectBaseline(pendingID string, env visiblewrite.Envelope) FrozenPublishResult {
	return freezeHookResult(pendingID, env, "", false, composeOutcome{}, nil, nil)
}

// freezeHookBaseline freezes the deterministic prepared baseline for a hook
// route that did not adopt a candidate. The outcome carries the closed terminal
// classification; annotations/guard codes are the last screened candidate's
// advisory signals when available.
func freezeHookBaseline(
	pendingID string,
	env visiblewrite.Envelope,
	oc composeOutcome,
	anns []HookAnnotation,
	codes []string,
) FrozenPublishResult {
	return freezeHookResult(pendingID, env, "", false, oc, anns, codes)
}

// freezeHookAdopted freezes an airlock-adopted, rendered hook candidate.
func freezeHookAdopted(
	pendingID string,
	env visiblewrite.Envelope,
	rendered string,
	oc composeOutcome,
	anns []HookAnnotation,
	codes []string,
) FrozenPublishResult {
	return freezeHookResult(pendingID, env, rendered, true, oc, anns, codes)
}

// freezeHookResult is the single freezer for the hook-only route. When
// composedText is empty it freezes the prepared baseline; otherwise it freezes
// the adopted rendered text. The canonical payload hash is computed over the
// envelope cloned to the frozen text exactly as the legacy freezers did.
func freezeHookResult(
	pendingID string,
	env visiblewrite.Envelope,
	composedText string,
	composed bool,
	oc composeOutcome,
	anns []HookAnnotation,
	codes []string,
) FrozenPublishResult {
	prep := visiblewrite.PrepareEnvelope(env)
	baseline := prep.BaselineBody()
	finalText := baseline
	if composed && strings.TrimSpace(composedText) != "" {
		finalText = composedText
	}
	rendererVer := env.RendererVersion()
	if rendererVer == "" {
		rendererVer = visiblewrite.RendererVersionV1
	}
	frozenEnv := cloneEnvelope(env, pendingID, finalText)
	missingDecision, dialectResidual := hookSignalsFromAnnotations(anns)
	return FrozenPublishResult{
		pendingActionID:      pendingID,
		finalText:            finalText,
		baselineText:         baseline,
		adopted:              composed && strings.TrimSpace(composedText) != "",
		composed:             composed && finalText != baseline,
		usedBaseline:         !composed || finalText == baseline,
		missingDecisionAsk:   missingDecision,
		dialectResidual:      dialectResidual,
		rendererVersion:      rendererVer,
		canonicalPayloadHash: visiblewrite.CanonicalPayloadHash(frozenEnv),
		outcome:              oc,
		hookAnnotations:      slices.Clone(anns),
		hookGuardCodes:       slices.Clone(codes),
	}
}

func cloneEnvelopeWithActionID(env visiblewrite.Envelope, actionID string) visiblewrite.Envelope {
	return cloneEnvelope(env, actionID, env.Draft())
}

func cloneEnvelope(env visiblewrite.Envelope, actionID, draft string) visiblewrite.Envelope {
	opts := []visiblewrite.EnvelopeOption{
		visiblewrite.WithActionID(actionID),
		visiblewrite.WithRevision(env.Revision()),
		visiblewrite.WithRendererVersion(env.RendererVersion()),
		visiblewrite.WithChannel(env.Channel()),
		visiblewrite.WithOrigin(env.Origin()),
		visiblewrite.WithPrivacyScope(env.Scope()),
		visiblewrite.WithAudienceRegister(env.AudienceRegister()),
		visiblewrite.WithTarget(env.Target()),
		visiblewrite.WithAsk(env.Ask()),
		visiblewrite.WithContextRefs(env.ContextRefs()),
		visiblewrite.WithAllowedContextSnippets(env.AllowedContextSnippets()),
		visiblewrite.WithEnvelopeEntityRefs(env.Refs()),
		visiblewrite.WithMentions(env.Mentions()),
		visiblewrite.WithLinks(env.Links()),
		visiblewrite.WithAttachments(env.Attachments()),
		visiblewrite.WithChanges(env.Changes()),
		visiblewrite.WithEnvelopeHandlePrefixes(env.HandlePrefixes()),
		visiblewrite.WithEnvelopeAutolinks(env.Autolinks()),
		visiblewrite.WithEnvelopeHumanRefs(env.HumanRefs()),
	}
	if intent, ok := env.Intent(); ok {
		opts = append(opts, visiblewrite.WithIntent(intent))
	}
	if handoff, ok := env.Handoff(); ok {
		opts = append(opts, visiblewrite.WithEnvelopeHandoff(handoff))
	}
	if facts := env.Facts(); len(facts) > 0 {
		opts = append(opts, visiblewrite.WithFacts(slices.Clone(facts)))
	}
	return visiblewrite.NewEnvelope(env.Policy(), draft, opts...)
}

func newPendingActionID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "act_pending"
	}
	return "act_" + hex.EncodeToString(buf[:])
}
