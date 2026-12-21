package outboundcomposeadapt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// secretHookSentinel stands in for private outbound text. It is placed in the
// request and inside provider errors/panics and must never reach the logs.
const secretHookSentinel = "SECRET_HOOK_OUTBOUND_BODY_DO_NOT_LOG"

// hookShadowProvider is a concurrency-safe scripted outbound provider.
type hookShadowProvider struct {
	id string

	mu          sync.Mutex
	prepareN    int
	observeN    int
	lastReq     outboundhookwire.PrepareRequest
	lastEvent   outboundhookwire.ObserveEvent
	prepareRes  outboundhookwire.PrepareResult
	prepareErr  error
	panicValue  any
	observeSeen chan struct{}
}

func (p *hookShadowProvider) ID() string { return p.id }

func (p *hookShadowProvider) Prepare(_ context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	p.mu.Lock()
	p.prepareN++
	p.lastReq = req
	panicValue := p.panicValue
	prepareErr := p.prepareErr
	res := p.prepareRes
	p.mu.Unlock()
	if panicValue != nil {
		panic(panicValue)
	}
	return res, prepareErr
}

func (p *hookShadowProvider) Observe(_ context.Context, ev outboundhookwire.ObserveEvent) error {
	p.mu.Lock()
	p.observeN++
	p.lastEvent = ev
	seen := p.observeSeen
	p.mu.Unlock()
	if seen != nil {
		select {
		case seen <- struct{}{}:
		default:
		}
	}
	return nil
}

func (p *hookShadowProvider) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prepareN, p.observeN
}

func (p *hookShadowProvider) event() outboundhookwire.ObserveEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastEvent
}

// hookShadowSource is a mutable OutboundProviderSource.
type hookShadowSource struct {
	mu        sync.Mutex
	providers []OutboundProvider
}

func (s *hookShadowSource) OutboundProviders() []OutboundProvider {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]OutboundProvider(nil), s.providers...)
}

func (s *hookShadowSource) set(ps ...OutboundProvider) {
	s.mu.Lock()
	s.providers = ps
	s.mu.Unlock()
}

type hookShadowLogCapture struct {
	mu    sync.Mutex
	lines []string
}

func (l *hookShadowLogCapture) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *hookShadowLogCapture) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func newTestHookShadow(t *testing.T, source *hookShadowSource) (*HookShadow, *hookShadowLogCapture) {
	t.Helper()
	logs := &hookShadowLogCapture{}
	h := newHookShadow(source.OutboundProviders, logs.logf)
	return h, logs
}

func waitHookSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the asynchronous observe delivery")
	}
}

func TestHookChannelMapping(t *testing.T) {
	cases := []struct {
		in   string
		want outboundhookwire.Channel
	}{
		{"", outboundhookwire.ChannelGeneric},
		{"  ", outboundhookwire.ChannelGeneric},
		{"mail", outboundhookwire.ChannelEmail},
		{"email", outboundhookwire.ChannelEmail},
		{"Gmail", outboundhookwire.ChannelEmail},
		{"lark-doc", outboundhookwire.ChannelDocument},
		{"feishu wiki", outboundhookwire.ChannelDocument},
		{"google drive", outboundhookwire.ChannelDocument},
		{"github", outboundhookwire.ChannelCodeReview},
		{"gitlab", outboundhookwire.ChannelCodeReview},
		{"code-review", outboundhookwire.ChannelCodeReview},
		{"pr", outboundhookwire.ChannelCodeReview},
		{"mr", outboundhookwire.ChannelCodeReview},
		{"reply", outboundhookwire.ChannelReply},
		{"thread", outboundhookwire.ChannelReply},
		{"web", outboundhookwire.ChannelWebPublish},
		{"publish", outboundhookwire.ChannelWebPublish},
		{"lark", outboundhookwire.ChannelIM},
		{"feishu", outboundhookwire.ChannelIM},
		{"slack", outboundhookwire.ChannelIM},
		{"telegram", outboundhookwire.ChannelIM},
		{"sms", outboundhookwire.ChannelIM},
		{"unknown-vendor-xyz", outboundhookwire.ChannelGeneric},
	}
	for _, tc := range cases {
		if got := HookChannel(tc.in); got != tc.want {
			t.Errorf("HookChannel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestHookMentionSlotsAreStructuralOnly proves target values (user refs and
// display names) never survive into the neutral slot metadata.
func TestHookMentionSlotsAreStructuralOnly(t *testing.T) {
	outbound := []connectorwire.OutboundMention{{Ref: "ou_sensitive_user_ref", Name: "Sensitive Display Name"}}
	slots := hookOutboundMentionSlots(outbound)
	if len(slots) != 1 {
		t.Fatalf("slots = %d, want 1", len(slots))
	}
	if slots[0].ID != outboundhookwire.SlotID("mention-1") || slots[0].Kind != outboundhookwire.SlotKindMention {
		t.Fatalf("slot identity/kind = %q/%q", slots[0].ID, slots[0].Kind)
	}
	if slots[0].Label != "" {
		t.Fatalf("slot label must be dropped, got %q", slots[0].Label)
	}
	if raw := fmt.Sprintf("%+v", slots); strings.Contains(raw, "ou_sensitive") || strings.Contains(raw, "Sensitive") {
		t.Fatalf("slot metadata leaked target values: %s", raw)
	}

	inbox := []connectorwire.InboxMention{{ID: "user-42", Name: "Another Name"}}
	isSlots := hookMentionSlots(inbox)
	if len(isSlots) != 1 || isSlots[0].Label != "" {
		t.Fatalf("inbox slots = %+v, want one label-free positional slot", isSlots)
	}
	if raw := fmt.Sprintf("%+v", isSlots); strings.Contains(raw, "user-42") || strings.Contains(raw, "Another") {
		t.Fatalf("inbox slot metadata leaked target values: %s", raw)
	}

	if got := hookOutboundMentionSlots(nil); got != nil {
		t.Fatalf("nil mentions should map to nil slots, got %+v", got)
	}
}

func TestHookShadowPrepareCountersAndCandidateCounts(t *testing.T) {
	source := &hookShadowSource{}
	good := &hookShadowProvider{id: "good", prepareRes: outboundhookwire.PrepareResult{Text: "candidate text"}}
	source.set(good)
	h, _ := newTestHookShadow(t, source)

	req := outboundhookwire.PrepareRequest{Surface: outboundhookwire.SurfaceMessage, Text: "draft body"}
	h.PrepareMessageShadow(context.Background(), req)

	if pn, _ := good.counts(); pn != 1 {
		t.Fatalf("provider prepare calls = %d, want 1", pn)
	}
	if got := good.lastReq.Text; got != "draft body" {
		t.Fatalf("provider received text %q", got)
	}
	if snap := h.stats.snapshot(); snap.PrepareCalls != 1 || snap.PrepareCandidates != 1 || snap.PrepareRewrites != 1 {
		t.Fatalf("counters after one rewrite = %+v", snap)
	}

	// Blank text is skipped before any provider call or counter increment.
	h.PrepareMessageShadow(context.Background(), outboundhookwire.PrepareRequest{Text: "   "})
	if pn, _ := good.counts(); pn != 1 {
		t.Fatalf("blank text must not call providers, calls = %d", pn)
	}
	if snap := h.stats.snapshot(); snap.PrepareCalls != 1 {
		t.Fatalf("blank text must not increment calls, got %+v", snap)
	}
}

// TestHookPurposeNormalization checks the validated Core intent maps onto the
// neutral purpose vocabulary and that an absent or unknown purpose defaults to
// inform instead of being hardcoded by every caller.
func TestHookPurposeNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want outboundhookwire.Purpose
	}{
		{"", outboundhookwire.PurposeInform},
		{"   ", outboundhookwire.PurposeInform},
		{"inform", outboundhookwire.PurposeInform},
		{"ASK", outboundhookwire.PurposeAsk},
		{" review ", outboundhookwire.PurposeReview},
		{"Signoff", outboundhookwire.PurposeSignoff},
		// proposal_review is rejected by ValidateMessageSendPurpose upstream;
		// if it ever arrives here the open vocabulary still fails safe to inform.
		{"proposal_review", outboundhookwire.PurposeInform},
		{"unknown", outboundhookwire.PurposeInform},
	}
	for _, tc := range cases {
		if got := HookPurpose(tc.in); got != tc.want {
			t.Errorf("HookPurpose(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestHookPrepareMessageSendPurposeAndRecipientCount proves the explicit purpose
// survives into the prepare request and that mentions are structural slots only:
// their count must never be reported as RecipientCount when the real audience is
// unknown, and the zero value is omitted on the wire.
func TestHookPrepareMessageSendPurposeAndRecipientCount(t *testing.T) {
	for _, purpose := range []string{"ask", "review", "signoff"} {
		t.Run(purpose, func(t *testing.T) {
			source := &hookShadowSource{}
			provider := &hookShadowProvider{id: "p"}
			source.set(provider)
			c := &Component{}
			WithHookProviders(source)(c)

			mentions := []connectorwire.OutboundMention{{Ref: "ou_1", Name: "A"}, {Ref: "ou_2", Name: "B"}}
			c.HookPrepareMessageSend(context.Background(), "lark", "scope", "draft body", "ask text", purpose, mentions, visiblewrite.PrivacyExternalShared, visiblewrite.OriginMain)

			req := provider.lastReq
			if req.Purpose != outboundhookwire.Purpose(purpose) {
				t.Fatalf("purpose = %q, want %q", req.Purpose, purpose)
			}
			if req.RecipientCount != 0 {
				t.Fatalf("RecipientCount = %d with %d mentions and no known audience, want 0",
					req.RecipientCount, len(mentions))
			}
			if len(req.Slots) != len(mentions) {
				t.Fatalf("slots = %d, want %d structural mention slots", len(req.Slots), len(mentions))
			}
			raw, err := json.Marshal(wire.OutboundPrepareParams{RecipientCount: req.RecipientCount})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "recipient_count") {
				t.Fatalf("zero RecipientCount must be omitted from the wire JSON, got %s", raw)
			}
		})
	}

	// An omitted explicit purpose defaults to inform even when mentions exist.
	source := &hookShadowSource{}
	provider := &hookShadowProvider{id: "p"}
	source.set(provider)
	c := &Component{}
	WithHookProviders(source)(c)
	c.HookPrepareMessageSend(context.Background(), "lark", "scope", "draft body", "", "",
		[]connectorwire.OutboundMention{{Ref: "ou_1", Name: "A"}}, visiblewrite.PrivacyExternalShared, visiblewrite.OriginMain)
	if provider.lastReq.Purpose != outboundhookwire.PurposeInform {
		t.Fatalf("default purpose = %q, want inform", provider.lastReq.Purpose)
	}
	if provider.lastReq.RecipientCount != 0 {
		t.Fatalf("default RecipientCount = %d, want 0", provider.lastReq.RecipientCount)
	}
}

// TestHookPrivacyScopeMapsCoreVocabulary pins the canonical Core -> neutral
// mapping for every travel boundary, including the fail-closed unknown default.
func TestHookPrivacyScopeMapsCoreVocabulary(t *testing.T) {
	cases := []struct {
		name string
		in   visiblewrite.PrivacyScope
		want outboundhookwire.PrivacyScope
	}{
		{"owner private", visiblewrite.PrivacyOwnerPrivate, outboundhookwire.PrivacyOwnerPrivate},
		{"internal workspace", visiblewrite.PrivacyInternalWorkspace, outboundhookwire.PrivacyInternalWorkspace},
		{"external shared", visiblewrite.PrivacyExternalShared, outboundhookwire.PrivacyExternalShared},
		{"public", visiblewrite.PrivacyPublic, outboundhookwire.PrivacyPublic},
		{"invalid fails closed external", visiblewrite.PrivacyScope{}, outboundhookwire.PrivacyExternalShared},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookPrivacyScope(tc.in); got != tc.want {
				t.Fatalf("hookPrivacyScope(%q) = %q, want %q", tc.in.String(), got, tc.want)
			}
		})
	}
}

// TestHookPrepareMessageSendForwardsPrivacyScope proves the scope supplied by
// the caller context reaches the neutral PrepareRequest unchanged after the
// canonical mapping.
func TestHookPrepareMessageSendForwardsPrivacyScope(t *testing.T) {
	for _, scope := range []visiblewrite.PrivacyScope{
		visiblewrite.PrivacyExternalShared,
		visiblewrite.PrivacyPublic,
		visiblewrite.PrivacyOwnerPrivate,
		visiblewrite.PrivacyInternalWorkspace,
	} {
		source := &hookShadowSource{}
		provider := &hookShadowProvider{id: "p"}
		source.set(provider)
		c := &Component{}
		WithHookProviders(source)(c)

		c.HookPrepareMessageSend(context.Background(), "lark", "acct", "draft", "", "inform", nil, scope, visiblewrite.OriginMain)
		if got := provider.lastReq.PrivacyScope; got != hookPrivacyScope(scope) {
			t.Fatalf("scope %s -> wire %q, want %q", scope.String(), got, hookPrivacyScope(scope))
		}
	}
}

// TestHookPrepareInboxMapsScopeFromSnapshotContext proves the inbox hook
// derives the real Core scope from the snapshot source, matching
// ComposeInboxReply's channel/scope classification.
func TestHookPrepareInboxMapsScopeFromSnapshotContext(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   outboundhookwire.PrivacyScope
	}{
		{"email is external shared", "email", outboundhookwire.PrivacyExternalShared},
		{"github is public", "github", outboundhookwire.PrivacyPublic},
		{"web publish is public", "web_publish", outboundhookwire.PrivacyPublic},
		{"lark IM fails closed external", "lark", outboundhookwire.PrivacyExternalShared},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := &hookShadowSource{}
			provider := &hookShadowProvider{id: "p"}
			source.set(provider)
			c := &Component{}
			WithHookProviders(source)(c)

			snap := NewInboxShadowSnapshot("item-1", tc.source, "acct", "title", "",
				"machine", "session", "todo", "", false, "", "", "", "", "", 1, "draft", "ask")
			c.HookPrepareInbox(context.Background(), snap)
			if got := provider.lastReq.PrivacyScope; got != tc.want {
				t.Fatalf("source %q scope = %q, want %q", tc.source, got, tc.want)
			}
		})
	}
}

// TestShadowMessageSendWithHookClassifiesScopeFromCallContext drives the real
// production entry point with the full send context: public channels map to
// public, ordinary IM/mail to external_shared, and self-chat to owner_private.
func TestShadowMessageSendWithHookClassifiesScopeFromCallContext(t *testing.T) {
	cases := []struct {
		name      string
		channel   string
		target    string
		chatTitle string
		ownerName string
		want      outboundhookwire.PrivacyScope
	}{
		{"github public", "github", "pr-123", "PR", "", outboundhookwire.PrivacyPublic},
		{"mail external", "mail", "someone@example.com", "", "", outboundhookwire.PrivacyExternalShared},
		{"lark IM external", "lark", "oc_123", "team chat", "", outboundhookwire.PrivacyExternalShared},
		{"self chat owner private", "lark", "self", "Saved Messages", "Owner", outboundhookwire.PrivacyOwnerPrivate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := &hookShadowSource{}
			provider := &hookShadowProvider{id: "p"}
			source.set(provider)
			c := &Component{}
			WithHookProviders(source)(c)

			c.ShadowMessageSendWithHook(context.Background(), outboundcompose.ModeOff,
				"machine", "session", "act-1",
				tc.channel, tc.target, "acct", tc.chatTitle, "draft body", "ask", "inform",
				"user", nil, nil, "", false, nil, "", false, visiblewrite.OriginMain, "", tc.ownerName)
			if got := provider.lastReq.PrivacyScope; got != tc.want {
				t.Fatalf("scope = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestHookShadowFailOpenAndNeverLogsText covers error and panic providers that
// embed the outbound sentinel. The shadow call must return normally, count the
// attempt, and the fault log must contain only fixed classifications.
func TestHookShadowFailOpenAndNeverLogsText(t *testing.T) {
	source := &hookShadowSource{}
	errProvider := &hookShadowProvider{
		id:         "error-provider",
		prepareErr: errors.New("upstream echoed: " + secretHookSentinel),
	}
	panicProvider := &hookShadowProvider{
		id:         "panic-provider",
		panicValue: secretHookSentinel,
	}
	source.set(errProvider, panicProvider)
	h, logs := newTestHookShadow(t, source)

	// Must not panic or return an error: PrepareMessageShadow has no result.
	h.PrepareMessageShadow(context.Background(), outboundhookwire.PrepareRequest{
		Surface: outboundhookwire.SurfaceMessage,
		Text:    secretHookSentinel,
	})

	if snap := h.stats.snapshot(); snap.PrepareCalls != 1 || snap.PrepareCandidates != 0 || snap.PrepareRewrites != 0 {
		t.Fatalf("all-fault snapshot counters = %+v", snap)
	}
	joined := logs.text()
	if strings.Contains(joined, secretHookSentinel) {
		t.Fatalf("fault log leaked outbound text/panic value: %s", joined)
	}
	if !strings.Contains(joined, "prepare failed") || !strings.Contains(joined, "prepare panicked") {
		t.Fatalf("expected fixed fault classifications, got: %s", joined)
	}
}

func TestHookShadowObserveSentIsAnonymousAndAsync(t *testing.T) {
	seen := make(chan struct{}, 1)
	provider := &hookShadowProvider{id: "obs", observeSeen: seen}
	source := &hookShadowSource{}
	source.set(provider)
	h, _ := newTestHookShadow(t, source)

	h.ObserveSentShadow(context.Background(), "Lark", "  acct-scope-1  ")
	waitHookSignal(t, seen)

	ev := provider.event()
	if ev.Surface != outboundhookwire.SurfaceMessage || ev.Kind != outboundhookwire.ObserveSent ||
		ev.Channel != outboundhookwire.ChannelIM {
		t.Fatalf("sent event = %+v", ev)
	}
	wantHash := hashNormalizedAccountScope("acct-scope-1")
	if ev.AccountHash != wantHash || ev.AccountHash == "" || ev.AccountHash == "acct-scope-1" {
		t.Fatalf("account hash = %q, want normalized hash %q", ev.AccountHash, wantHash)
	}
	if snap := h.stats.snapshot(); snap.SentObserves != 1 {
		t.Fatalf("sent observes = %d, want 1", snap.SentObserves)
	}
}

func TestHookShadowObserveDocWriteHashesReference(t *testing.T) {
	seen := make(chan struct{}, 1)
	provider := &hookShadowProvider{id: "doc", observeSeen: seen}
	source := &hookShadowSource{}
	source.set(provider)
	h, _ := newTestHookShadow(t, source)

	raw := []byte(`{"method":"POST","path":"/open-apis/docx/v1/documents/DOCTOKEN123/blocks/b1","account_scope":"acct-xyz"}`)
	h.ObserveDocWriteShadow(context.Background(), raw)
	waitHookSignal(t, seen)

	ev := provider.event()
	if ev.Surface != outboundhookwire.SurfaceDocument || ev.Kind != outboundhookwire.ObserveDocWrite ||
		ev.Channel != outboundhookwire.ChannelDocument {
		t.Fatalf("doc event = %+v", ev)
	}
	wantDocRef := HashDocKey32("feishu:docx/DOCTOKEN123")
	if ev.DocRef != wantDocRef {
		t.Fatalf("doc_ref = %q, want hash %q", ev.DocRef, wantDocRef)
	}
	if ev.DocRef == "DOCTOKEN123" || strings.Contains(fmt.Sprintf("%+v", ev), "DOCTOKEN123") {
		t.Fatalf("raw doc token leaked into event: %+v", ev)
	}
	if ev.AccountHash != hashNormalizedAccountScope("acct-xyz") {
		t.Fatalf("account hash = %q", ev.AccountHash)
	}
	if snap := h.stats.snapshot(); snap.DocWriteObserves != 1 {
		t.Fatalf("doc observes = %d, want 1", snap.DocWriteObserves)
	}

	// A non-write or unparseable payload is ignored without an observation.
	before := h.stats.snapshot().DocWriteObserves
	h.ObserveDocWriteShadow(context.Background(), []byte(`{"method":"GET","path":"/open-apis/docx/v1/documents/DOCTOKEN123"}`))
	if after := h.stats.snapshot().DocWriteObserves; after != before {
		t.Fatalf("non-write payload must not observe: before=%d after=%d", before, after)
	}
}

// TestComponentHookOptionAndPrivacyGate verifies the production option seam and
// the privacy gate folded into ShadowMessageSendWithHook.
func TestComponentHookOptionAndPrivacyGate(t *testing.T) {
	source := &hookShadowSource{}
	provider := &hookShadowProvider{id: "seam", prepareRes: outboundhookwire.PrepareResult{Text: "ok"}}
	source.set(provider)

	c := &Component{}
	WithHookProviders(source)(c)
	if c.hook == nil {
		t.Fatal("WithHookProviders must install a hook")
	}

	mentions := []connectorwire.OutboundMention{{Ref: "ou_1", Name: "A"}}

	// Privacy-blocked drafts never reach a provider even though the hook is on.
	if blocked := c.ShadowMessageSendWithHook(
		context.Background(), outboundcompose.ModeOff,
		"mac", "sess", "act", "lark", "target", "scope", "chat", "draft body", "ask", "",
		"", nil, nil, "", true, mentions, "", false, visiblewrite.OriginMain, "",
	); blocked {
		t.Fatal("ModeOff must report legacy shadow not run")
	}
	if pn, _ := provider.counts(); pn != 0 {
		t.Fatalf("privacy-blocked draft must not call providers, calls=%d", pn)
	}

	// Unblocked draft in ModeOff runs the neutral prepare but not the legacy shadow.
	if ran := c.ShadowMessageSendWithHook(
		context.Background(), outboundcompose.ModeOff,
		"mac", "sess", "act", "lark", "target", "scope", "chat", "draft body", "ask", "",
		"", nil, nil, "", false, mentions, "", false, visiblewrite.OriginMain, "",
	); ran {
		t.Fatal("ModeOff must not run the legacy shadow pipeline")
	}
	if pn, _ := provider.counts(); pn != 1 {
		t.Fatalf("unblocked draft should call providers once, calls=%d", pn)
	}
	if snap := c.HookShadowCounters(); snap.PrepareCalls != 1 {
		t.Fatalf("component counters = %+v", snap)
	}

	// The doc-write combined delegate always observes, even in ModeOff.
	raw := []byte(`{"method":"POST","path":"/open-apis/doc/v2/DOCTOKEN456/batch_update","account":"acct-2"}`)
	c.RecordNodeDocWriteWithHook(context.Background(), raw, outboundcompose.ModeOff)
	if snap := c.HookShadowCounters(); snap.DocWriteObserves != 1 {
		t.Fatalf("ModeOff doc write must still observe, counters=%+v", snap)
	}

	// The inbox combined delegate runs the hook for a valid snapshot regardless
	// of mode, and skips the legacy shadow outside ModeShadow.
	snap := InboxShadowSnapshot{
		valid: true, source: "email", draft: "inbox draft", ask: "reply",
		mentions: []connectorwire.InboxMention{{ID: "u1", Name: "N"}},
	}
	c.ShadowInboxReplyWithHook(context.Background(), outboundcompose.ModeOff, snap)
	if snap2 := c.HookShadowCounters(); snap2.PrepareCalls != 2 {
		t.Fatalf("inbox prepare should add one call, counters=%+v", snap2)
	}
}

// TestHookNilReceiversAreNoops keeps components built without the option
// (core-only builds and unit tests) safe at every call site.
func TestHookNilReceiversAreNoops(t *testing.T) {
	var c *Component
	c.HookPrepareMessageSend(context.Background(), "lark", "scope", "text", "ask", "", nil, visiblewrite.PrivacyExternalShared, visiblewrite.OriginMain)
	c.HookPrepareInbox(context.Background(), InboxShadowSnapshot{})
	c.HookObserveSent(context.Background(), "lark", "scope")
	c.HookObserveDocWrite(context.Background(), []byte(`{}`))
	if got := c.HookShadowCounters(); got != (hookCounterSnapshot{}) {
		t.Fatalf("nil component counters = %+v", got)
	}

	var h *HookShadow
	h.PrepareMessageShadow(context.Background(), outboundhookwire.PrepareRequest{Text: "x"})
	h.ObserveSentShadow(context.Background(), "lark", "scope")
	h.ObserveDocWriteShadow(context.Background(), []byte(`{}`))
}
