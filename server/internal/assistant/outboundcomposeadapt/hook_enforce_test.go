package outboundcomposeadapt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// hookCaptureHost records host Logf lines for zero-leak assertions. It shadows
// the promoted FakeBase.Logf with a capturing implementation.
type hookCaptureHost struct {
	*stubHost
	mu    sync.Mutex
	lines []string
}

func (h *hookCaptureHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, fmt.Sprintf(format, args...))
}

func (h *hookCaptureHost) logText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.lines, "\n")
}

func newHookCaptureComp(t *testing.T, src *hookShadowSource, opts ...ComponentOption) (*Component, *hookCaptureHost, *hookShadowLogCapture) {
	t.Helper()
	sh := newStubHost(t)
	host := &hookCaptureHost{stubHost: sh}
	logs := &hookShadowLogCapture{}
	all := []ComponentOption{
		WithClock(func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) }),
		WithHookProviders(src),
	}
	all = append(all, opts...)
	comp := New(host, all...)
	// Replace the dispatcher's logger with the capture sink while keeping the
	// live source; default budgets stay at production values unless a test
	// shortens them.
	comp.hook.disp = outboundhook.NewDispatcher(
		outboundhook.WithProviderSource(src.OutboundProviders),
		outboundhook.WithLogf(logs.logf),
	)
	return comp, host, logs
}

func hookProviderResult(text string, anns []outboundhookwire.Annotation, codes ...string) outboundhookwire.PrepareResult {
	return outboundhookwire.PrepareResult{
		Text:        text,
		Annotations: anns,
		GuardCodes:  codes,
		Model:       "extension-model-x",
		ProviderID:  "outbound-style",
	}
}

func hookTextResult(text string) outboundhookwire.PrepareResult {
	return hookProviderResult(text, nil)
}

// A real-shape outbound-style candidate preserves the Core rN placeholder; Core
// must validate and render it through the airlock and map the real slot metadata
// onto the wire request. Production inbox drafts carry the bare display label
// ("@Alice", PR-4a.5 shape); the raw mention id must never cross the wire.
func TestHookEnforceMessageAdoptsRealSlotizedCandidate(t *testing.T) {
	src := &hookShadowSource{}
	prov := &hookShadowProvider{id: "outbound-style", prepareRes: hookProviderResult(
		"⟦r1⟧ 方案初稿已经整理好，发群里大家看下。",
		[]outboundhookwire.Annotation{{Code: testHintDecisionAsk, Severity: "soft"}},
		testGuardWhitespace,
	)}
	src.set(prov)
	comp, _, _ := newHookCaptureComp(t, src)

	snap := NewInboxShadowSnapshot(
		"item-hook-1", "lark", "acct-work", "Arch Review", "大家都在等回填方案",
		"m1", "s1", "todo_1", "oc_review_group_6", true,
		"", "", "", "", "", 3, "@Alice 方案写好了，大家看下方案。", "",
	).WithMentions([]connectorwire.InboxMention{{ID: "ou_alice", Name: "Alice"}})

	frozen := comp.ComposeInboxReply(context.Background(), snap)
	if !frozen.Composed() || frozen.UsedBaseline() {
		t.Fatalf("expected hook candidate adopted, got composed=%v usedBaseline=%v kind=%s reason=%s guards=%v",
			frozen.Composed(), frozen.UsedBaseline(), frozen.Outcome().Kind(), frozen.Outcome().FallbackReason(), frozen.Outcome().GuardCodes())
	}
	if !strings.Contains(frozen.FinalText(), "@Alice") {
		t.Fatalf("expected rendered @Alice, got %q", frozen.FinalText())
	}

	req := prov.lastReq
	if req.Surface != outboundhookwire.SurfaceMessage {
		t.Fatalf("surface=%q, want message", req.Surface)
	}
	if req.PrivacyScope != outboundhookwire.PrivacyExternalShared {
		t.Fatalf("privacy scope=%q, want external_shared", req.PrivacyScope)
	}
	if req.Origin != outboundhookwire.OriginInboxAgent {
		t.Fatalf("origin=%q, want inbox_agent", req.Origin)
	}
	if req.Channel != outboundhookwire.ChannelIM {
		t.Fatalf("channel=%q, want im", req.Channel)
	}
	// The normalized draft keeps the bounded display label (the PR-4a.5 bare
	// @Name shape); the raw mention target id/key must never be on the wire.
	if !strings.Contains(req.Text, "@Alice") || strings.Contains(req.Text, "ou_alice") {
		t.Fatalf("wire text must carry the display label without the raw mention id, got %q", req.Text)
	}
	if len(req.Slots) != 1 {
		t.Fatalf("slots=%+v, want exactly one real rN slot", req.Slots)
	}
	if req.Slots[0].ID != "r1" || req.Slots[0].Kind != outboundhookwire.SlotKindMention {
		t.Fatalf("slot metadata=%+v, want r1/mention", req.Slots[0])
	}
	if req.Slots[0].Label != "Alice" {
		t.Fatalf("slot label=%q, want sanitized display label Alice", req.Slots[0].Label)
	}

	anns := frozen.HookAnnotations()
	if len(anns) != 1 || anns[0].Code() != testHintDecisionAsk || anns[0].Severity() != "soft" {
		t.Fatalf("hook annotations not mapped: %+v", anns)
	}
	codes := frozen.HookGuardCodes()
	if len(codes) != 1 || codes[0] != testGuardWhitespace {
		t.Fatalf("hook guard codes not mapped: %+v", codes)
	}
}

// A native channel <at> tag is lifted to the canonical ⟦rN⟧ placeholder by
// PrepareEnvelope, so the enforce wire text is fully slotized in that shape.
func TestHookEnforceMessageNativeAtTagIsSlotizedOnWire(t *testing.T) {
	src := &hookShadowSource{}
	prov := &hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult(
		"⟦r1⟧ 方案初稿已经整理好，请确认。",
	)}
	src.set(prov)
	comp, host, logs := newHookCaptureComp(t, src)

	snap := NewInboxShadowSnapshot(
		"item-hook-at", "lark", "acct-work", "Arch Review", "回填方案",
		"m1", "s1", "todo_1", "oc_review_group_6", true,
		"", "", "", "", "", 3,
		`<at user_id="ou_alice">Alice</at> 方案写好了，大家看下。`, "",
	).WithMentions([]connectorwire.InboxMention{{ID: "ou_alice", Name: "Alice"}})

	frozen := comp.ComposeInboxReply(context.Background(), snap)
	if !frozen.Composed() {
		t.Fatalf("expected slotized candidate adopted, kind=%s reason=%s",
			frozen.Outcome().Kind(), frozen.Outcome().FallbackReason())
	}
	if got := prov.lastReq.Text; !strings.Contains(got, "⟦r1⟧") || strings.Contains(got, "<at") || strings.Contains(got, "ou_alice") {
		t.Fatalf("native at tag must be lifted to r1 placeholder without raw id, got %q", got)
	}
	if !strings.Contains(frozen.FinalText(), "@Alice") {
		t.Fatalf("expected rendered @Alice, got %q", frozen.FinalText())
	}
	if leaked := host.logText() + "\n" + logs.text(); strings.Contains(leaked, "ou_alice") {
		t.Fatal("raw mention id leaked into logs")
	}
}

// Tampered / illegal / violating candidates must be rejected to the baseline.
func TestHookEnforceMessageRejectsTamperedCandidatesToBaseline(t *testing.T) {
	cases := []struct {
		name      string
		candidate string
	}{
		{"unknown_slot_placeholder", "⟦r9⟧ 方案初稿已经整理好，发群里大家看下。"},
		{"injected_illegal_link", "SyncWorker 已修复重试边界，详见 https://evil.example.com/x 请确认。"},
		{"injected_fenced_code", "```go\nsecret()\n```\nSyncWorker 已修复重试边界，请确认。"},
		{"invisible_control_rune", "SyncWorker 已修复\u200b重试边界，请确认。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &hookShadowSource{}
			src.set(&hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult(tc.candidate)})
			comp, host, logs := newHookCaptureComp(t, src)

			req := BuildMessageSendAsyncRequest(
				"m1", "s1", "send-reject-"+tc.name, "ix_reject_"+tc.name, "scope-reject-"+tc.name,
				"larkcli", "oc_group_1", "", "Eng Group",
				"SyncWorker 修好了重试边界，请确认。", "确认合入",
				visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
				visiblewrite.OriginMain, outboundcompose.ModeEnforce,
			)
			frozen := comp.ComposeSync(context.Background(), req)
			if frozen.Composed() || !frozen.UsedBaseline() {
				t.Fatalf("tampered candidate must fail open to baseline, got composed=%v used=%v", frozen.Composed(), frozen.UsedBaseline())
			}
			if frozen.FinalText() != frozen.BaselineText() {
				t.Fatalf("rejected candidate changed text: final=%q baseline=%q", frozen.FinalText(), frozen.BaselineText())
			}
			if frozen.CanonicalPayloadHash() == "" {
				t.Fatal("baseline frozen result must carry canonical hash")
			}
			combined := host.logText() + "\n" + logs.text()
			if strings.Contains(combined, tc.candidate) {
				t.Fatalf("rejected candidate body leaked into logs:\n%s", combined)
			}
		})
	}
}

// P2 regression (ma-review comment 4980310314): when every provider candidate
// is rejected by the airlock, the discarded candidate's advisory annotations
// must not be projected onto the deterministic baseline. The baseline card must
// carry neither missing-decision nor dialect-residual hints, even though the
// rejected candidate carried both. The adopted path is unaffected and still
// projects the same hints.
func TestHookEnforceRejectedCandidateAdvisoryAnnotationsDoNotLeak(t *testing.T) {
	advisory := []outboundhookwire.Annotation{
		{Code: testHintDecisionAsk, Severity: "soft"},
		{Code: testHintDialect, Severity: "soft"},
	}

	t.Run("all_rejected_freezes_clean_baseline", func(t *testing.T) {
		src := &hookShadowSource{}
		// The injected unauthorized link makes the airlock reject this
		// candidate; its annotations describe only that discarded text.
		src.set(&hookShadowProvider{
			id:         "outbound-style",
			prepareRes: hookProviderResult("SyncWorker 已修复重试边界，详见 https://evil.example.com/x 请确认。", advisory, testGuardWhitespace),
		})
		comp, _, _ := newHookCaptureComp(t, src)

		req := BuildMessageSendAsyncRequest(
			"m1", "s1", "send-reject-annot", "ix_reject_annot", "scope-reject-annot",
			"larkcli", "oc_group_1", "", "Eng Group",
			"SyncWorker 修好了重试边界，请确认。", "确认合入",
			visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
			visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		)
		frozen := comp.ComposeSync(context.Background(), req)

		if frozen.Composed() || !frozen.UsedBaseline() {
			t.Fatalf("rejected candidate must freeze baseline, composed=%v used=%v", frozen.Composed(), frozen.UsedBaseline())
		}
		if frozen.FinalText() != frozen.BaselineText() {
			t.Fatalf("rejected candidate changed text: final=%q baseline=%q", frozen.FinalText(), frozen.BaselineText())
		}
		if anns := frozen.HookAnnotations(); len(anns) != 0 {
			t.Fatalf("baseline must carry no discarded candidate annotations, got %+v", anns)
		}
		if codes := frozen.HookGuardCodes(); len(codes) != 0 {
			t.Fatalf("baseline must carry no discarded provider guard codes, got %v", codes)
		}
		if frozen.DialectResidual() || frozen.HasDialectResidual() {
			t.Fatal("baseline must not expose the rejected candidate's dialect residual hint")
		}
		for _, applied := range []bool{false, true} {
			missing, dialect := frozen.EffectiveAnnotations(applied)
			if missing || dialect {
				t.Fatalf("EffectiveAnnotations(%v) leaked rejected-candidate hints: missing=%v dialect=%v", applied, missing, dialect)
			}
		}
	})

	t.Run("adopted_candidate_still_projects_hints", func(t *testing.T) {
		src := &hookShadowSource{}
		src.set(&hookShadowProvider{
			id:         "outbound-style",
			prepareRes: hookProviderResult("SyncWorker 已修复重试边界，请确认。", advisory),
		})
		comp, _, _ := newHookCaptureComp(t, src)

		req := BuildMessageSendAsyncRequest(
			"m1", "s1", "send-adopt-annot", "ix_adopt_annot", "scope-adopt-annot",
			"larkcli", "oc_group_1", "", "Eng Group",
			"SyncWorker 修好了重试边界，请确认。", "确认合入",
			visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
			visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		)
		frozen := comp.ComposeSync(context.Background(), req)
		if !frozen.Composed() {
			t.Fatalf("clean candidate should be adopted, outcome=%s guards=%v",
				frozen.Outcome().Kind(), frozen.Outcome().GuardCodes())
		}
		if missing, dialect := frozen.EffectiveAnnotations(true); !missing || !dialect {
			t.Fatalf("adopted candidate must project both advisory hints: missing=%v dialect=%v", missing, dialect)
		}
		if len(frozen.HookAnnotations()) != 2 {
			t.Fatalf("adopted result should retain both classified annotations, got %+v", frozen.HookAnnotations())
		}
	})
}

// Timeout / error / panic / no-provider all fail open to the baseline with zero
// body leakage.
func TestHookEnforceMessageProviderFaultsFailOpenWithoutLeakage(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		src := &hookShadowSource{}
		started := make(chan struct{})
		release := make(chan struct{})
		p := &blockingHookProvider{id: "outbound-style", started: started, release: release}
		src.set(p)
		comp, host, logs := newHookCaptureComp(t, src)
		comp.hook.disp = outboundhook.NewDispatcher(
			outboundhook.WithProviderSource(src.OutboundProviders),
			outboundhook.WithEnforceTimeout(40*time.Millisecond),
			outboundhook.WithLogf(logs.logf),
		)

		req := testHookSyncRequest("send-timeout", "SyncWorker 超时回退测试正文。")
		done := make(chan FrozenPublishResult, 1)
		go func() { done <- comp.ComposeSync(context.Background(), req) }()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("provider was not invoked")
		}
		start := time.Now()
		var frozen FrozenPublishResult
		select {
		case frozen = <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("timeout fail-open did not return")
		}
		close(release)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("timeout fail-open took %v", d)
		}
		if frozen.Composed() || frozen.FinalText() != frozen.BaselineText() {
			t.Fatalf("timeout must freeze baseline, got composed=%v", frozen.Composed())
		}
		assertNoSecretLeak(t, host, logs)
	})

	t.Run("error", func(t *testing.T) {
		src := &hookShadowSource{}
		src.set(&hookShadowProvider{
			id:         "outbound-style",
			prepareErr: errors.New(secretHookSentinel),
		})
		comp, host, logs := newHookCaptureComp(t, src)
		frozen := comp.ComposeSync(context.Background(), testHookSyncRequest("send-err", "SyncWorker 错误回退正文。"))
		if frozen.Composed() || frozen.FinalText() != frozen.BaselineText() {
			t.Fatal("provider error must fail open to baseline")
		}
		assertNoSecretLeak(t, host, logs)
	})

	t.Run("panic", func(t *testing.T) {
		src := &hookShadowSource{}
		src.set(&hookShadowProvider{id: "outbound-style", panicValue: secretHookSentinel})
		comp, host, logs := newHookCaptureComp(t, src)
		frozen := comp.ComposeSync(context.Background(), testHookSyncRequest("send-panic", "SyncWorker 恐慌回退正文。"))
		if frozen.Composed() || frozen.FinalText() != frozen.BaselineText() {
			t.Fatal("provider panic must fail open to baseline")
		}
		assertNoSecretLeak(t, host, logs)
	})

	t.Run("no_provider_core_only", func(t *testing.T) {
		src := &hookShadowSource{}
		comp, _, _ := newHookCaptureComp(t, src)
		frozen := comp.ComposeSync(context.Background(), testHookSyncRequest("send-none", "SyncWorker 无提供者正文。"))
		if frozen.Composed() || !frozen.UsedBaseline() || frozen.FinalText() != frozen.BaselineText() {
			t.Fatal("zero providers must fail open to baseline")
		}
		if frozen.Outcome().Kind() != outboundcompose.OutcomeSkippedUnconfigured {
			t.Fatalf("no-provider outcome kind=%s, want skipped_unconfigured", frozen.Outcome().Kind())
		}
	})
}

// The async detached path must also adopt the hook candidate and preserve the
// single-publish contract.
func TestHookEnforceAsyncDetachedAdoptsCandidate(t *testing.T) {
	src := &hookShadowSource{}
	src.set(&hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult("SyncWorker 已修复重试边界，请确认。")})
	comp, _, _ := newHookCaptureComp(t, src)

	req := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-async-hook", "ix_async_hook", "scope-async-hook",
		"larkcli", "oc_group_1", "", "Eng",
		"SyncWorker 修好了重试边界，请确认。", "确认",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
	)
	pub := make(chan FrozenPublishResult, 1)
	id := comp.RunAsyncDetached(req, func(_ context.Context, res FrozenPublishResult) { pub <- res })
	if id != "ix_async_hook" {
		t.Fatalf("pending id=%q", id)
	}
	select {
	case frozen := <-pub:
		if !frozen.Composed() || frozen.FinalText() != "SyncWorker 已修复重试边界，请确认。" {
			t.Fatalf("async hook candidate not adopted: %+v", frozen)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async hook publish")
	}
}

// Document route: a provider returning the canonical marker envelope is
// extracted, re-validated and re-assembled by Core with the raw body suffix.
func TestHookEnforceDocBriefAdoptsAssembledEnvelopeAndMapsStaleCode(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	sh := newStubHost(t)
	host := &docBriefStubHost{stubHost: sh, docBriefMode: outboundcompose.ModeEnforce}
	src := &hookShadowSource{}
	envelope := outboundcompose.DocBriefMarker + "\n" + adaptValidBrief + "\n\n---\n\n" + adaptProposalBody
	src.set(&hookShadowProvider{
		id: "proposal-brief",
		prepareRes: hookProviderResult(envelope,
			[]outboundhookwire.Annotation{{Code: testHintReferencedDocStale, Severity: "info"}},
		),
	})
	comp := New(host, WithClock(func() time.Time { return now }), WithHookProviders(src))

	req := NewDocBriefRequest(
		"mac", "s1", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody,
		WithDocBriefActionID("act_doc_hook"),
		WithDocBriefDocKey("https://team.feishu.cn/docx/doxcnHookDoc1"),
		WithDocBriefAccountScope("acct-a"),
		WithDocBriefAsk("请确认七天双写灰度方案"),
	)
	res := comp.RunProposalDecisionBrief(context.Background(), req)
	if !res.Inserted() {
		t.Fatalf("hook brief should be adopted: kind=%s reason=%s codes=%v",
			res.Outcome().Kind(), res.Outcome().FallbackReason(), res.Outcome().GuardCodes())
	}
	if !strings.HasPrefix(res.FinalDoc(), outboundcompose.DocBriefMarker+"\n") ||
		!strings.HasSuffix(res.FinalDoc(), "\n\n---\n\n"+adaptProposalBody) {
		t.Fatal("Core must re-assemble canonical envelope preserving rawBody suffix")
	}
	if res.BriefText() != adaptValidBrief {
		t.Fatal("brief body should be extracted exactly")
	}
	codes := res.HookCodes()
	if !containsString(codes, testHintReferencedDocStale) {
		t.Fatalf("provider stale code not mapped onto DocBriefResult: %v", codes)
	}
	if _, ok := comp.DocWriteLedger().Lookup("https://team.feishu.cn/docx/doxcnHookDoc1", "acct-a", visiblewrite.PrivacyExternalShared); !ok {
		t.Fatal("enforce hook insertion should record the doc_write ledger entry")
	}
}

// Document guard violations and absence of providers fail open to untouched body.
func TestHookEnforceDocBriefRejectsAndNoProvider(t *testing.T) {
	t.Run("short_brief_rejected", func(t *testing.T) {
		host := &docBriefStubHost{stubHost: newStubHost(t), docBriefMode: outboundcompose.ModeEnforce}
		src := &hookShadowSource{}
		src.set(&hookShadowProvider{id: "proposal-brief", prepareRes: hookTextResult("太短的摘要")})
		comp := New(host, WithHookProviders(src))
		req := NewDocBriefRequest("m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody)
		res := comp.RunProposalDecisionBrief(context.Background(), req)
		if res.Inserted() || res.FinalDoc() != adaptProposalBody {
			t.Fatal("invalid short brief must leave rawBody untouched")
		}
	})

	t.Run("injected_link_rejected", func(t *testing.T) {
		host := &docBriefStubHost{stubHost: newStubHost(t), docBriefMode: outboundcompose.ModeEnforce}
		tampered := strings.Replace(adaptValidBrief, "避免单个异常批次",
			"避免单个异常批次见 https://evil.example.com/inject", 1)
		src := &hookShadowSource{}
		src.set(&hookShadowProvider{id: "proposal-brief", prepareRes: hookTextResult(tampered)})
		comp := New(host, WithHookProviders(src))
		req := NewDocBriefRequest("m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody)
		res := comp.RunProposalDecisionBrief(context.Background(), req)
		if res.Inserted() || res.FinalDoc() != adaptProposalBody {
			t.Fatal("brief with injected unauthorized link must be rejected to rawBody")
		}
	})

	t.Run("no_provider", func(t *testing.T) {
		host := &docBriefStubHost{stubHost: newStubHost(t), docBriefMode: outboundcompose.ModeEnforce}
		src := &hookShadowSource{}
		comp := New(host, WithHookProviders(src))
		req := NewDocBriefRequest("m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody)
		res := comp.RunProposalDecisionBrief(context.Background(), req)
		if res.Inserted() || res.FinalDoc() != adaptProposalBody {
			t.Fatal("no document provider must fail open to rawBody")
		}
	})

	t.Run("shadow_never_mutates", func(t *testing.T) {
		host := &docBriefStubHost{stubHost: newStubHost(t), docBriefMode: outboundcompose.ModeShadow}
		src := &hookShadowSource{}
		envelope := outboundcompose.DocBriefMarker + "\n" + adaptValidBrief + "\n\n---\n\n" + adaptProposalBody
		src.set(&hookShadowProvider{id: "proposal-brief", prepareRes: hookTextResult(envelope)})
		comp := New(host, WithHookProviders(src))
		req := NewDocBriefRequest("m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody)
		res := comp.RunProposalDecisionBrief(context.Background(), req)
		if res.Inserted() || res.FinalDoc() != adaptProposalBody || res.BriefText() == "" {
			t.Fatal("shadow hook run must keep rawBody but retain brief text")
		}
	})
}

// CheckLocalDocLinks maps the provider stale annotation to the localized hint
// even when the Core ledger has no record; shadow still returns no hint.
func TestHookCheckLocalDocLinksMapsProviderStaleAnnotation(t *testing.T) {
	src := &hookShadowSource{}
	src.set(&hookShadowProvider{
		id: "proposal-brief",
		prepareRes: outboundhookwire.PrepareResult{Annotations: []outboundhookwire.Annotation{
			{Code: testHintReferencedDocStale, Severity: "info", Message: "provider prose must not surface"},
		}},
	})
	comp, _, _ := newHookCaptureComp(t, src)
	text := "请评审 https://team.feishu.cn/docx/doxcnHookLinkStale1"

	cnt, hint := comp.CheckLocalDocLinks(context.Background(), outboundcompose.ModeEnforce, text, "acct-a", visiblewrite.PrivacyExternalShared, i18n.En, false)
	if hint == "" {
		t.Fatal("provider brief.referenced_doc_stale annotation must produce the localized hint")
	}
	if want := i18n.T(i18n.En, "assistant-outbound.doc_stale_local_hint"); hint != want {
		t.Fatalf("hint=%q want %q", hint, want)
	}
	// Core count stays authoritative at zero because the local ledger has no record.
	if cnt != 0 {
		t.Fatalf("hook signal must not inflate Core stale count, got %d", cnt)
	}

	cntShadow, hintShadow := comp.CheckLocalDocLinks(context.Background(), outboundcompose.ModeShadow, text, "acct-a", visiblewrite.PrivacyExternalShared, i18n.En, false)
	if hintShadow != "" {
		t.Fatalf("shadow must never return a card hint, got %q", hintShadow)
	}
	_ = cntShadow
}

func assertNoSecretLeak(t *testing.T, host *hookCaptureHost, logs *hookShadowLogCapture) {
	t.Helper()
	combined := host.logText() + "\n" + logs.text()
	if strings.Contains(combined, secretHookSentinel) {
		t.Fatalf("secret fault text leaked into anonymous logs:\n%s", combined)
	}
}

type blockingHookProvider struct {
	id      string
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *blockingHookProvider) ID() string { return p.id }

func (p *blockingHookProvider) Prepare(ctx context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	p.once.Do(func() { close(p.started) })
	select {
	case <-p.release:
		return outboundhookwire.PrepareResult{Text: "should-not-adopt-after-timeout"}, nil
	case <-ctx.Done():
		return outboundhookwire.PrepareResult{}, ctx.Err()
	}
}

func (p *blockingHookProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

func testHookSyncRequest(actionID, draft string) AsyncPublishRequest {
	return NewAsyncPublishRequest(
		actionID,
		testEnvelope(actionID, draft),
		NewContextRequest("m1", "s1", "larkcli", "oc_group_1", visiblewrite.PrivacyExternalShared, draft),
		WithAsyncCardID("ix_"+actionID),
		WithAsyncMode(outboundcompose.ModeEnforce),
	)
}

func containsString(in []string, want string) bool {
	for _, s := range in {
		if s == want {
			return true
		}
	}
	return false
}

// Privacy gate for document-link hooks: a privacy-screen-blocked draft must
// never be fanned out to a provider, in either enforce or shadow, and the same
// holds for an explicit owner_private scope. A normal external draft still
// reaches the provider as the control.
func TestHookPrivacyBlockedDraftMakesZeroDocHookPrepareCalls(t *testing.T) {
	docText := "请评审 https://team.feishu.cn/docx/doxcnPrivacyGate1 里的方案"

	cases := []struct {
		name           string
		mode           outboundcompose.Mode
		scope          visiblewrite.PrivacyScope
		privacyBlocked bool
		wantCalls      int
	}{
		{"enforce_privacy_blocked", outboundcompose.ModeEnforce, visiblewrite.PrivacyExternalShared, true, 0},
		{"shadow_privacy_blocked", outboundcompose.ModeShadow, visiblewrite.PrivacyExternalShared, true, 0},
		{"enforce_owner_private", outboundcompose.ModeEnforce, visiblewrite.PrivacyOwnerPrivate, false, 0},
		{"shadow_owner_private", outboundcompose.ModeShadow, visiblewrite.PrivacyOwnerPrivate, false, 0},
		{"enforce_external_control", outboundcompose.ModeEnforce, visiblewrite.PrivacyExternalShared, false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &hookShadowSource{}
			prov := &hookShadowProvider{
				id: "document-brief",
				prepareRes: outboundhookwire.PrepareResult{Annotations: []outboundhookwire.Annotation{
					{Code: testHintReferencedDocStale, Severity: "info"},
				}},
			}
			src.set(prov)
			comp, _, _ := newHookCaptureComp(t, src)

			_, _ = comp.CheckLocalDocLinks(
				context.Background(), tc.mode, docText, "acct-a", tc.scope, i18n.En, tc.privacyBlocked,
			)
			prepareN, _ := prov.counts()
			if prepareN != tc.wantCalls {
				t.Fatalf("Prepare calls=%d, want %d", prepareN, tc.wantCalls)
			}
			if tc.wantCalls == 0 && strings.Contains(prov.lastReq.Text, "doxcnPrivacyGate1") {
				t.Fatal("blocked/owner-private document text must not cross to the provider")
			}
		})
	}
}

// The restored CheckEligibility gate keeps verbatim requests, user-edited
// drafts, raw fenced/indented code or log blocks and trivial acknowledgements
// away from providers and returns the deterministic baseline unchanged.
func TestHookIneligibleDraftsSkipProviderAndFreezeBaseline(t *testing.T) {
	fenced := "```go\nfunc retry() error { return nil }\n```\nSyncWorker 重试边界说明。"
	indentedLog := "    $ go test ./...\n    $ git status --short\n    $ git push origin feature"

	cases := []struct {
		name     string
		build    func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult)
		wantText string
	}{
		{
			name: "fenced_code_block_sync",
			build: func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult) {
				comp, _, _ := newHookCaptureComp(t, src)
				req := BuildMessageSendAsyncRequest(
					"m1", "s1", "send-ineligible-fence", "ix_ineligible_fence", "scope-fence",
					"larkcli", "oc_group_1", "", "Eng Group",
					fenced, "", visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
					visiblewrite.OriginMain,
					outboundcompose.ModeEnforce,
				)
				return comp, comp.ComposeSync(context.Background(), req)
			},
			wantText: "```go",
		},
		{
			name: "trivial_ack_sync",
			build: func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult) {
				comp, _, _ := newHookCaptureComp(t, src)
				req := BuildMessageSendAsyncRequest(
					"m1", "s1", "send-ineligible-ack", "ix_ineligible_ack", "scope-ack",
					"larkcli", "oc_group_1", "", "Eng Group",
					"收到", "", visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
					visiblewrite.OriginMain,
					outboundcompose.ModeEnforce,
				)
				return comp, comp.ComposeSync(context.Background(), req)
			},
			wantText: "收到",
		},
		{
			name: "explicit_verbatim_sync",
			build: func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult) {
				comp, _, _ := newHookCaptureComp(t, src)
				req := BuildMessageSendAsyncRequest(
					"m1", "s1", "send-ineligible-verbatim", "ix_ineligible_verbatim", "scope-verbatim",
					"larkcli", "oc_group_1", "", "Eng Group",
					"SyncWorker 已修复重试边界，请确认。", "原样发送", visiblewrite.IntentPurpose{}, true, "", nil, "", false, "lark:user",
					visiblewrite.OriginMain,
					outboundcompose.ModeEnforce,
				)
				return comp, comp.ComposeSync(context.Background(), req)
			},
			wantText: "SyncWorker",
		},
		{
			name: "user_edited_sync",
			build: func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult) {
				comp, _, _ := newHookCaptureComp(t, src)
				req := NewAsyncPublishRequest(
					"send-ineligible-edited",
					testEnvelope("send-ineligible-edited", "SyncWorker 已修复重试边界，请确认。"),
					NewContextRequest("m1", "s1", "larkcli", "oc_group_1", visiblewrite.PrivacyExternalShared, "SyncWorker 已修复重试边界，请确认。"),
					WithAsyncCardID("ix_ineligible_edited"),
					WithAsyncMode(outboundcompose.ModeEnforce),
					WithAsyncUserEdited(true),
				)
				return comp, comp.ComposeSync(context.Background(), req)
			},
			wantText: "SyncWorker",
		},
		{
			name: "repeatedly_indented_inbox_draft",
			build: func(t *testing.T, src *hookShadowSource) (*Component, FrozenPublishResult) {
				comp, _, _ := newHookCaptureComp(t, src)
				snap := NewInboxShadowSnapshot(
					"item-ineligible-indent", "lark", "acct-work", "运维排障群", "把命令历史发我",
					"m1", "s1", "todo_1", "oc_ops_group", true,
					"", "", "", "", "", 3, indentedLog, "",
				)
				return comp, comp.ComposeInboxReply(context.Background(), snap)
			},
			wantText: "$ go test",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &hookShadowSource{}
			prov := &hookShadowProvider{
				id:         "outbound-style",
				prepareRes: hookTextResult("Provider 候选文本绝不能被采纳。"),
			}
			src.set(prov)
			comp, frozen := tc.build(t, src)
			prepareN, _ := prov.counts()
			if prepareN != 0 {
				t.Fatalf("ineligible draft must make 0 Prepare calls, got %d", prepareN)
			}
			if frozen.Composed() || !frozen.UsedBaseline() {
				t.Fatalf("ineligible draft must freeze baseline, composed=%v usedBaseline=%v", frozen.Composed(), frozen.UsedBaseline())
			}
			if frozen.FinalText() != frozen.BaselineText() {
				t.Fatalf("baseline changed: final=%q baseline=%q", frozen.FinalText(), frozen.BaselineText())
			}
			if !strings.Contains(frozen.FinalText(), tc.wantText) {
				t.Fatalf("baseline must preserve the original %q content, got %q", tc.wantText, frozen.FinalText())
			}
			if got := frozen.Outcome().Kind(); got != outboundcompose.OutcomeSkippedIneligible {
				t.Fatalf("outcome kind=%s, want %s", got, outboundcompose.OutcomeSkippedIneligible)
			}
			_ = comp
		})
	}
}

// hookSixPersonExecutiveComponent builds a hook component whose local KB knows
// a six-person executive register group.
func hookSixPersonExecutiveComponent(t *testing.T, src *hookShadowSource) (*Component, *hookCaptureHost) {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if err := st.PutChat(&kb.Chat{
		ID: kb.ChatID("lark", "oc_exec_group_6"), Source: "lark", SourceID: "oc_exec_group_6",
		Kind: "group", Name: "管理层周报评审群", People: []string{"p1", "p2", "p3", "p4", "p5", "p6"}, Created: now,
	}); err != nil {
		t.Fatal(err)
	}
	comp, host, _ := newHookCaptureComp(t, src)
	host.kbEng = &kb.Engine{Store: st}
	return comp, host
}

// The real assembled Group / RecipientCount / executive Register must reach
// the provider on both the message-send and inbox-reply routes. Reading the bare
// ContextRequest instead of the assembled ContextPack used to send zeroed shape.
func TestHookGroupAndExecutiveMetadataReachProvider(t *testing.T) {
	t.Run("message_send_route", func(t *testing.T) {
		src := &hookShadowSource{}
		prov := &hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult("管理层评审材料已整理，请各位负责人审阅。")}
		src.set(prov)
		comp, _ := hookSixPersonExecutiveComponent(t, src)

		req := BuildMessageSendAsyncRequest(
			"m1", "s1", "send-group-meta", "ix_group_meta", "scope-group",
			"larkcli", "oc_exec_group_6", "acct-work", "管理层周报评审群",
			"材料整理好了，麻烦大家过目。", "请汇报进展", visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
			visiblewrite.OriginMain,
			outboundcompose.ModeEnforce,
		)
		comp.ComposeSync(context.Background(), req)

		if prov.prepareN != 1 {
			t.Fatalf("expected one Prepare call, got %d", prov.prepareN)
		}
		if !prov.lastReq.IsGroup {
			t.Fatal("wire IsGroup must be true for the KB-resolved six-person group")
		}
		if prov.lastReq.RecipientCount < 5 {
			t.Fatalf("wire RecipientCount=%d, want >=5 real KB recipients", prov.lastReq.RecipientCount)
		}
		if prov.lastReq.Audience != outboundhookwire.AudienceExecutive {
			t.Fatalf("wire Audience=%q, want executive", prov.lastReq.Audience)
		}
	})

	t.Run("inbox_reply_route", func(t *testing.T) {
		src := &hookShadowSource{}
		prov := &hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult("管理层评审材料已整理，请各位负责人审阅。")}
		src.set(prov)
		comp, _ := hookSixPersonExecutiveComponent(t, src)

		snap := NewInboxShadowSnapshot(
			"item-group-meta", "lark", "acct-work", "管理层周报评审群", "请汇报本周进展",
			"m1", "s1", "todo_1", "oc_exec_group_6", true,
			"", "", "", "", "", 3, "材料整理好了，麻烦大家过目。", "请汇报本周进展",
		)
		comp.ComposeInboxReply(context.Background(), snap)

		if prov.prepareN != 1 {
			t.Fatalf("expected one Prepare call, got %d", prov.prepareN)
		}
		if !prov.lastReq.IsGroup || prov.lastReq.RecipientCount < 5 {
			t.Fatalf("wire group shape=(%v,%d), want group with >=5 recipients", prov.lastReq.IsGroup, prov.lastReq.RecipientCount)
		}
		if prov.lastReq.Audience != outboundhookwire.AudienceExecutive {
			t.Fatalf("wire Audience=%q, want executive", prov.lastReq.Audience)
		}
	})
}

// The resolved effective purpose (explicit or inferred review/signoff) must
// survive onto the wire instead of being hard-overwritten to inform when the
// explicit intent slot is empty.
func TestHookEffectivePurposeReachesProvider(t *testing.T) {
	cases := []struct {
		name     string
		purpose  visiblewrite.IntentPurpose
		ask      string
		draft    string
		wantWire outboundhookwire.Purpose
	}{
		{"explicit_signoff", visiblewrite.PurposeSignoff, "", "请确认发布窗口。", outboundhookwire.PurposeSignoff},
		{"explicit_review", visiblewrite.PurposeReview, "", "请评审方案。", outboundhookwire.PurposeReview},
		{"inferred_review_from_empty_intent", visiblewrite.IntentPurpose{}, "请评审这个方案", "方案初稿如下，请大家评审并给出意见。", outboundhookwire.PurposeReview},
		{"inferred_signoff_from_empty_intent", visiblewrite.IntentPurpose{}, "请审批并签字确认", "定稿版本已附上，请审批。", outboundhookwire.PurposeSignoff},
		{"plain_inform_fallback", visiblewrite.IntentPurpose{}, "", "同步一下今天的进展：修复已合并。", outboundhookwire.PurposeInform},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &hookShadowSource{}
			prov := &hookShadowProvider{id: "outbound-style", prepareRes: hookTextResult("已按目的整理措辞。")}
			src.set(prov)
			comp, _, _ := newHookCaptureComp(t, src)

			req := BuildMessageSendAsyncRequest(
				"m1", "s1", "send-purpose-"+tc.name, "ix_purpose_"+tc.name, "scope-purpose",
				"larkcli", "oc_group_1", "", "Eng Group",
				tc.draft, tc.ask, tc.purpose, false, "", nil, "", false, "lark:user",
				visiblewrite.OriginMain,
				outboundcompose.ModeEnforce,
			)
			comp.ComposeSync(context.Background(), req)
			if prov.prepareN != 1 {
				t.Fatalf("expected one Prepare call, got %d", prov.prepareN)
			}
			if prov.lastReq.Purpose != tc.wantWire {
				t.Fatalf("wire purpose=%q, want %q", prov.lastReq.Purpose, tc.wantWire)
			}
		})
	}
}
