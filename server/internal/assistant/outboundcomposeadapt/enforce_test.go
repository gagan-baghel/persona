package outboundcomposeadapt

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func TestRunAsyncDetachedInFlightPublishSingleCardDedup(t *testing.T) {
	host := newStubHost(t)
	host.mode = outboundcompose.ModeEnforce

	releaseModel := make(chan struct{})
	var providerCalls, onOwnedCalls, publishCalls atomic.Int32
	publishedCh := make(chan FrozenPublishResult, 4)

	src := &hookShadowSource{}
	src.set(&countingBlockingHookProvider{
		id:      "outbound-style",
		calls:   &providerCalls,
		release: releaseModel,
		res: outboundhookwire.PrepareResult{
			Text:       "SyncWorker 已修复重试边界，请确认。",
			Model:      "compose-v1",
			ProviderID: "outbound-style",
		},
	})
	comp := New(host, WithHookProviders(src), WithLegacyHookFallbackForTest())

	req1 := BuildMessageSendAsyncRequest(
		"m1", "s1", "outbound:send-1", "ix_card_1", "scope-dedup-1",
		"larkcli", "oc_group_1", "", "Eng Group",
		"SyncWorker 修好了重试边界，请确认。", "确认合入",
		visiblewrite.IntentPurpose{}, false, "thread_ref_1", nil, "", false, "lark:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
	)
	req2 := BuildMessageSendAsyncRequest(
		"m1", "s1", "outbound:send-1", "ix_card_2", "scope-dedup-1",
		"larkcli", "oc_group_1", "", "Eng Group",
		"SyncWorker 修好了重试边界，请确认。", "确认合入",
		visiblewrite.IntentPurpose{}, false, "thread_ref_1", nil, "", false, "lark:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
	)

	// Launch first request (blocks in completer until releaseModel closes).
	cardID1, dedup1, err1 := comp.RunAsyncDetachedDeduplicated(req1, func(id string) error {
		onOwnedCalls.Add(1)
		return nil
	}, func(_ context.Context, res FrozenPublishResult) {
		publishCalls.Add(1)
		publishedCh <- res
	})
	if err1 != nil || dedup1 || cardID1 != "ix_card_1" {
		t.Fatalf("first call = (%q, %v, %v), want (ix_card_1, false, nil)", cardID1, dedup1, err1)
	}

	// Concurrent retried calls sharing dedupScope MUST return the exact same cardID1 without
	// invoking onOwned, spawning duplicate goroutines, or publishing duplicate cards (Invariant I3).
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, dedup, err := comp.RunAsyncDetachedDeduplicated(req2, func(string) error {
				onOwnedCalls.Add(1)
				return nil
			}, func(_ context.Context, res FrozenPublishResult) {
				publishCalls.Add(1)
				publishedCh <- res
			})
			if err != nil || !dedup || id != "ix_card_1" {
				t.Errorf("concurrent retry = (%q, %v, %v), want (ix_card_1, true, nil)", id, dedup, err)
			}
		}()
	}
	wg.Wait()

	close(releaseModel)
	select {
	case res := <-publishedCh:
		if res.PendingActionID() != "ix_card_1" || !res.Composed() || res.CanonicalPayloadHash() == "" {
			t.Fatalf("unexpected frozen publish result: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for single publishFn invocation")
	}

	if onOwnedCalls.Load() != 1 || providerCalls.Load() != 1 || publishCalls.Load() != 1 {
		t.Fatalf("invariant I3 violated: onOwned=%d providerCalls=%d publishCalls=%d (want 1/1/1)",
			onOwnedCalls.Load(), providerCalls.Load(), publishCalls.Load())
	}

	// Verify onOwned failure cleanly releases inFlightPublish reservation so a retry succeeds.
	failReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "outbound:send-2", "ix_card_fail", "scope-fail-release",
		"larkcli", "oc_group_1", "", "Eng Group",
		"SyncWorker 修好了重试边界，请确认。", "", visiblewrite.IntentPurpose{}, false, "", nil, "", false, "lark:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
	)
	if _, _, err := comp.RunAsyncDetachedDeduplicated(failReq, func(string) error {
		return errors.New("journal write failed")
	}, func(context.Context, FrozenPublishResult) {}); err == nil {
		t.Fatal("expected onOwned error to propagate")
	}
	done2 := make(chan FrozenPublishResult, 1)
	id2, dedup2, err2 := comp.RunAsyncDetachedDeduplicated(failReq, func(string) error { return nil }, func(_ context.Context, res FrozenPublishResult) {
		done2 <- res
	})
	if err2 != nil || dedup2 || id2 != "ix_card_fail" {
		t.Fatalf("retry after onOwned failure = (%q, %v, %v), want (ix_card_fail, false, nil)", id2, dedup2, err2)
	}
	<-done2
}

func TestComposeInboxReplyHookAdoptionPrivacyAndGroupReviewAnnotation(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: st}
	// Group chat with 6 members triggers Group Review Contract without any live RPC!
	if err := st.PutChat(&kb.Chat{
		ID: kb.ChatID("lark", "oc_review_group_6"), Source: "lark", SourceID: "oc_review_group_6",
		Kind: "group", Name: "Arch Review",
		People: []string{"p1", "p2", "p3", "p4", "p5", "p6"}, Projects: []string{"secret-proj"}, Created: now,
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.PutProject(&kb.Project{Slug: "secret-proj", Name: "Secret Proj", Kind: "short", Status: "active", Created: now, Updated: now})
	_ = st.PutSummary(kb.KindProject, "secret-proj", "# Secret\n\nINTERNAL_WORKSPACE_SECRET_99\n")

	host := newStubHost(t)
	host.mode = outboundcompose.ModeEnforce
	host.kbEng = eng
	host.todoCtx = NewTodoContext("todo_1", "Internal", "INTERNAL_TODO_SECRET_99", "secret-proj", false)
	host.hasTodo = true

	src := &hookShadowSource{}
	prov := &hookShadowProvider{
		id: "outbound-style",
		prepareRes: hookProviderResult(
			"⟦r1⟧ 方案初稿已经整理好，发群里大家看下。",
			[]outboundhookwire.Annotation{{Code: testHintDecisionAsk, Severity: "soft"}},
		),
	}
	src.set(prov)
	comp := New(host, WithClock(func() time.Time { return now }), WithHookProviders(src), WithLegacyHookFallbackForTest())

	snap := NewInboxShadowSnapshot(
		"item-review-1", "lark", "acct-work", "Arch Review", "大家都在等回填方案",
		"m1", "s1", "todo_1", "oc_review_group_6", true,
		"", "", "", "", "", 3, "@Alice 方案写好了，大家看下方案。", "",
	).WithMentions([]connectorwire.InboxMention{{ID: "ou_alice", Name: "Alice"}})

	frozen := comp.ComposeInboxReply(context.Background(), snap)
	if !frozen.Composed() || frozen.UsedBaseline() {
		t.Fatalf("expected hook candidate adopted, got outcome=%s fallback=%s guards=%v",
			frozen.Outcome().Kind(), frozen.Outcome().FallbackReason(), frozen.Outcome().GuardCodes())
	}
	if !strings.Contains(frozen.FinalText(), "@Alice") {
		t.Fatalf("expected @Alice mention preserved in FinalText, got %q", frozen.FinalText())
	}
	// The hook wire carries only the draft/ask/slots/audience shape, never KB or
	// todo snippet bodies; internal workspace/todo secrets must not cross to a provider.
	wireText := prov.lastReq.Text + "\n" + prov.lastReq.Ask
	for _, secret := range []string{"INTERNAL_WORKSPACE_SECRET_99", "INTERNAL_TODO_SECRET_99"} {
		if strings.Contains(wireText, secret) {
			t.Fatalf("hook wire leaked workspace snippet %q:\n%s", secret, wireText)
		}
	}
	// The provider's missing-decision soft annotation is projected onto the
	// card hint through the composition-registered neutral mapping; Core no
	// longer evaluates Group Review itself.
	if missing, _ := frozen.EffectiveAnnotations(true); !missing {
		t.Fatalf("expected the decision-ask annotation to set missingDecisionAsk, anns=%+v", frozen.HookAnnotations())
	}
}

func TestComposeInboxReplyHookIneligibleEmitsTerminalSkippedFunnel(t *testing.T) {
	// P3 regression: ComposeInboxReply emits compose/eligible before ComposeSync;
	// when CheckEligibility rejects the draft inside the enforce hook path, a
	// terminal compose/skipped event with a closed reason must still land.
	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	host.mode = outboundcompose.ModeEnforce
	comp := New(host, WithHookProviders(&hookShadowSource{}), WithLegacyHookFallbackForTest())

	snap := NewInboxShadowSnapshot(
		"item-p3-1", "lark", "acct-work", "Arch Review", "大家都在等回填方案",
		"m1", "s1", "todo_1", "oc_review_group_6", true,
		"", "", "", "", "", 3, "好的", "",
	).WithEventID(outboundvoice.NewOutboundEventID())
	// "好的" is a trivial acknowledgement -> CheckEligibility rejects trivial_ack.
	frozen := comp.ComposeInboxReply(context.Background(), snap)
	if frozen.Composed() {
		t.Fatalf("trivial ack must not be composed, got %q", frozen.FinalText())
	}
	recs := funnelRecords(readTelemetryRecords(t, dir))
	eventID := outboundvoice.NormalizeOutboundEventID(snap.EventID())
	var eligible, skipped bool
	for _, r := range recs {
		if r["event_id"] != eventID || r["checker"] != FunnelCheckerCompose {
			continue
		}
		switch r["stage"] {
		case FunnelStageEligible:
			eligible = true
		case FunnelStageSkipped:
			skipped = true
			if reason, _ := r["reason"].(string); reason != FunnelReasonUnknown {
				t.Fatalf("trivial_ack skip reason = %q, want %q", reason, FunnelReasonUnknown)
			}
		}
	}
	if !eligible {
		t.Fatalf("expected a compose/eligible event for %s: %+v", eventID, recs)
	}
	if !skipped {
		t.Fatalf("expected terminal compose/skipped event after eligibility rejection for %s: %+v", eventID, recs)
	}
}

func TestMessageSendComposeEligibleExcludesSelfChatAndFailsClosed(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.PutPerson(&kb.Person{ID: "p_self", Source: "lark", SourceID: "u_self", Name: "Alice", Status: "self"})
	_ = st.PutPerson(&kb.Person{ID: "p_bob", Source: "lark", SourceID: "u_bob", Name: "Bob", Status: "active"})
	_ = st.PutChat(&kb.Chat{ID: kb.ChatID("lark", "oc_self_dm"), Source: "lark", SourceID: "oc_self_dm", Kind: "dm", Name: "Notes", People: []string{"p_self"}, Created: now})
	_ = st.PutChat(&kb.Chat{ID: kb.ChatID("lark", "oc_bob_dm"), Source: "lark", SourceID: "oc_bob_dm", Kind: "dm", Name: "Bob", People: []string{"p_self", "p_bob"}, Created: now})
	_ = st.PutChat(&kb.Chat{ID: kb.ChatID("lark", "oc_bot_room"), Source: "lark", SourceID: "oc_bot_room", Kind: "bot", Name: "Helper", Created: now})

	host := newStubHost(t)
	host.kbEng = &kb.Engine{Store: st}
	comp := New(host)

	userProto := []proto.SenderOption{{Key: "lark:user", Identity: "user"}}
	selfDMOpt := []assistantwire.InboxOutboundOption{{
		Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser,
		ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Alice)", ResolvedName: "Alice",
	}}
	fileHelperOpt := []assistantwire.InboxOutboundOption{{
		Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser,
		ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Alice)", ResolvedName: "文件传输助手",
	}}
	bobDMOpt := []assistantwire.InboxOutboundOption{{
		Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser,
		ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Alice)", ResolvedName: "Bob",
	}}
	groupOpt := []assistantwire.InboxOutboundOption{{
		Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser,
		ChatScope: connectorwire.OutboundChatScopeGroup, Label: "Me (Alice)", ResolvedName: "Team",
	}}

	if ok, _ := MessageSendShadowEligible("user", userProto, selfDMOpt, "lark:user", false); ok {
		t.Fatal("self-chat OwnerDM (Me (Alice) -> Alice) must be excluded")
	}
	if ok, _ := MessageSendShadowEligible("user", userProto, fileHelperOpt, "lark:user", false); ok {
		t.Fatal("file helper self-chat must be excluded")
	}
	if ok, _ := comp.MessageSendComposeEligible("user", userProto, nil, "", false, "lark", "oc_self_dm", "Notes", "Alice"); ok {
		t.Fatal("KB self-only DM must be excluded")
	}
	if ok, _ := comp.MessageSendComposeEligible("user", userProto, nil, "", false, "lark", "oc_bot_room", "Helper", "Alice"); ok {
		t.Fatal("KB bot chat must be excluded")
	}
	if ok, _ := comp.MessageSendComposeEligible("user", userProto, nil, "", false, "lark", "self", "", "Alice"); ok {
		t.Fatal("explicit target=self must be excluded")
	}
	if ok, internalWS := comp.MessageSendComposeEligible("user", userProto, bobDMOpt, "lark:user", false, "lark", "oc_bob_dm", "Bob", "Alice"); !ok || internalWS {
		t.Fatalf("normal 1:1 DM with Bob = (%v, %v), want (true, false)", ok, internalWS)
	}
	if ok, internalWS := comp.MessageSendComposeEligible("user", userProto, groupOpt, "lark:user", false, "lark", "oc_team_1", "Team", "Alice"); !ok || internalWS {
		t.Fatalf("Lark group = (%v, %v), want (true, false)", ok, internalWS)
	}

	// Disabled larkcli:bot default with an enabled personal user option falls through to Airlock
	// compose while keeping active enabled bot and self-chat/bot-only cases excluded.
	disabledBotWithUserProto := []proto.SenderOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: proto.OutboundIdentityBot, Disabled: true},
		{Key: "plugone:user", Connector: "plugone", Identity: proto.OutboundIdentityUser},
	}
	disabledBotWithUserPrep := []assistantwire.InboxOutboundOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: connectorwire.OutboundIdentityBot, ChatScope: connectorwire.OutboundChatScopeGroup, Disabled: true},
		{Key: "plugone:user", Connector: "plugone", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeGroup, Label: "Me (Alice)", ResolvedName: "Team"},
	}
	if ok, internalWS := MessageSendShadowEligible("bot", disabledBotWithUserProto, disabledBotWithUserPrep, "larkcli:bot", false); !ok || internalWS {
		t.Fatalf("disabled bot default + enabled user group = (%v, %v), want (true, false)", ok, internalWS)
	}
	disabledBotWithSelfPrep := []assistantwire.InboxOutboundOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: connectorwire.OutboundIdentityBot, ChatScope: connectorwire.OutboundChatScopeGroup, Disabled: true},
		{Key: "plugone:user", Connector: "plugone", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Alice)", ResolvedName: "Alice"},
	}
	if ok, _ := MessageSendShadowEligible("bot", disabledBotWithUserProto, disabledBotWithSelfPrep, "larkcli:bot", false); ok {
		t.Fatal("disabled bot default + self-chat user option must be excluded")
	}
	enabledBotWithUserProto := []proto.SenderOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: proto.OutboundIdentityBot},
		{Key: "plugone:user", Connector: "plugone", Identity: proto.OutboundIdentityUser},
	}
	enabledBotWithUserPrep := []assistantwire.InboxOutboundOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: connectorwire.OutboundIdentityBot, ChatScope: connectorwire.OutboundChatScopeGroup},
		{Key: "plugone:user", Connector: "plugone", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeGroup, Label: "Me (Alice)", ResolvedName: "Team"},
	}
	if ok, internalWS := MessageSendShadowEligible("bot", enabledBotWithUserProto, enabledBotWithUserPrep, "larkcli:bot", false); !ok || internalWS {
		t.Fatalf("external-human group with bot default sender must be eligible (orthogonal routing), got (%v, %v)", ok, internalWS)
	}
	disabledBotDMWithUnknownUserPrep := []assistantwire.InboxOutboundOption{
		{Key: "larkcli:bot", Connector: "larkcli", Identity: connectorwire.OutboundIdentityBot, ChatScope: connectorwire.OutboundChatScopeBotDM, Disabled: true, ResolvedName: "Peer"},
		{Key: "plugone:user", Connector: "plugone", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeUnknown, Label: "Me (Alice)", ResolvedName: "Peer"},
	}
	if ok, internalWS := MessageSendShadowEligible("bot", disabledBotWithUserProto, disabledBotDMWithUnknownUserPrep, "larkcli:bot", false); !ok || internalWS {
		t.Fatalf("external-human DM with disabled BotDM option must remain eligible, got (%v, %v)", ok, internalWS)
	}
	disabledSelfWithUnknownUserPrep := []assistantwire.InboxOutboundOption{
		{Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Alice)", ResolvedName: "Alice", Disabled: true},
		{Key: "plugone:user", Connector: "plugone", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeUnknown, Label: "Me (Alice)", ResolvedName: "Notes"},
	}
	if ok, _ := MessageSendShadowEligible("user", userProto, disabledSelfWithUnknownUserPrep, "plugone:user", false); ok {
		t.Fatal("disabled self-chat option alongside unknown-scope user option must be excluded")
	}
}

func TestComposeSyncHookDialectResidualAnnotationPropagation(t *testing.T) {
	host := newStubHost(t)
	host.mode = outboundcompose.ModeEnforce

	// Dialect residual is an extension-owned soft signal carried as a classified
	// annotation; Core no longer runs the n-gram dialect detector on the route.
	src := &hookShadowSource{}
	src.set(&hookShadowProvider{
		id:         "outbound-style",
		prepareRes: hookProviderResult("SyncWorker 这里仍然保留了钳零收逻辑，请确认。", []outboundhookwire.Annotation{{Code: testHintDialect, Severity: "soft"}}),
	})
	comp := New(host, WithHookProviders(src), WithLegacyHookFallbackForTest())

	req := BuildMessageSendAsyncRequest(
		"m1", "s1", "outbound:oneshot-1", "ix_oneshot_1", "scope-oneshot-1",
		"larkcli", "oc_group_1", "", "Eng",
		"SyncWorker 命中钳零收，请确认。", "确认合入",
		visiblewrite.PurposeAsk, false, "thread_9", nil, "", false, "lark:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
	)
	frozen := comp.ComposeSync(context.Background(), req)
	if !frozen.Composed() || !frozen.DialectResidual() || !frozen.HasDialectResidual() {
		t.Fatalf("expected composed with dialect residual annotation, got composed=%v residual=%v",
			frozen.Composed(), frozen.DialectResidual())
	}
	if _, dialect := frozen.EffectiveAnnotations(true); !dialect {
		t.Fatal("EffectiveAnnotations(true) must report the dialect residual hint")
	}
}

func TestRunAsyncDetachedDeduplicatedPanicCleanupFallbackActionIDAndOnAbort(t *testing.T) {
	host := newStubHost(t)
	host.mode = outboundcompose.ModeEnforce

	// 1. Panic inside onOwned MUST clean inFlightPublish and unblock any concurrent waiter without deadlocking.
	onOwnedEntered := make(chan struct{})
	releasePanic := make(chan struct{})
	comp := New(host)
	env := testEnvelope("act-panic-dedup", "整理好了看下")
	ctxReq := NewContextRequest("m1", "s1", "larkcli", "oc_group_1", visiblewrite.PrivacyExternalShared, env.Draft())
	// Empty dedupScope MUST fall back to req.Envelope().ActionID() ("act-panic-dedup").
	reqA := NewAsyncPublishRequest("act-panic-dedup", env, ctxReq, WithAsyncCardID("ix_panic_a"), WithAsyncMode(outboundcompose.ModeEnforce))
	reqB := NewAsyncPublishRequest("act-panic-dedup", env, ctxReq, WithAsyncCardID("ix_panic_b"), WithAsyncMode(outboundcompose.ModeEnforce))

	panicDone := make(chan any, 1)
	go func() {
		defer func() { panicDone <- recover() }()
		_, _, _ = comp.RunAsyncDetachedDeduplicated(reqA, func(string) error {
			close(onOwnedEntered)
			<-releasePanic
			panic("simulated onOwned panic")
		}, func(context.Context, FrozenPublishResult) {})
	}()

	<-onOwnedEntered
	waiterDone := make(chan string, 1)
	pubDone := make(chan FrozenPublishResult, 1)
	go func() {
		id, deduped, err := comp.RunAsyncDetachedDeduplicated(reqB, func(string) error { return nil }, func(_ context.Context, res FrozenPublishResult) {
			pubDone <- res
		})
		if err != nil || deduped {
			waiterDone <- "unexpected:" + id
			return
		}
		waiterDone <- id
	}()

	// Give waiter a moment to attach to existing.ready, then trigger onOwned panic.
	runtimeYield()
	close(releasePanic)
	if r := <-panicDone; r == nil {
		t.Fatal("expected onOwned panic to propagate to panicking caller")
	}
	select {
	case id := <-waiterDone:
		if id != "ix_panic_b" {
			t.Fatalf("waiter after onOwned panic got %q, want ix_panic_b", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent waiter deadlocked after onOwned panic")
	}
	select {
	case <-pubDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for waiter publish after onOwned panic recovery")
	}

	// 2. Empty dedupScope falls back to ActionID and deduplicates concurrent callers.
	providerStarted := make(chan struct{})
	blockProvider := make(chan struct{})
	var providerOnce sync.Once
	blockSrc := &hookShadowSource{}
	blockSrc.set(&hookFuncProvider{
		id: "block-style",
		fn: func(ctx context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			providerOnce.Do(func() { close(providerStarted) })
			select {
			case <-blockProvider:
				return outboundhookwire.PrepareResult{
					Text:       "已整理回填方案，请确认。",
					Model:      "m1",
					ProviderID: "block-style",
				}, nil
			case <-ctx.Done():
				return outboundhookwire.PrepareResult{}, ctx.Err()
			}
		},
	})
	comp2 := New(host, WithHookProviders(blockSrc), WithLegacyHookFallbackForTest())
	env2 := testEnvelope("act-fallback-id", "整理好了看下")
	pubCh := make(chan FrozenPublishResult, 2)
	id1, dedup1, err1 := comp2.RunAsyncDetachedDeduplicated(
		NewAsyncPublishRequest("act-fallback-id", env2, ctxReq, WithAsyncCardID("ix_fb_1"), WithAsyncMode(outboundcompose.ModeEnforce)),
		nil,
		func(_ context.Context, res FrozenPublishResult) { pubCh <- res },
	)
	if err1 != nil || dedup1 || id1 != "ix_fb_1" {
		t.Fatalf("first call = (%q, %v, %v), want (ix_fb_1, false, nil)", id1, dedup1, err1)
	}
	<-providerStarted
	id2, dedup2, err2 := comp2.RunAsyncDetachedDeduplicated(
		NewAsyncPublishRequest("act-fallback-id", env2, ctxReq, WithAsyncCardID("ix_fb_2"), WithAsyncMode(outboundcompose.ModeEnforce)),
		nil,
		func(_ context.Context, res FrozenPublishResult) { pubCh <- res },
	)
	if err2 != nil || !dedup2 || id2 != "ix_fb_1" {
		t.Fatalf("empty dedupScope fallback to ActionID failed: (%q, %v, %v), want (ix_fb_1, true, nil)", id2, dedup2, err2)
	}
	close(blockProvider)
	select {
	case <-pubCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for deduped publish")
	}

	// 3. Worker publishFn panic MUST release inFlightPublish AND invoke onAbort.
	abortCalled := make(chan struct{}, 1)
	reqPanicPub := NewAsyncPublishRequest(
		"act-worker-panic", testEnvelope("act-worker-panic", "整理好了看下"), ctxReq,
		WithAsyncCardID("ix_wp_1"), WithAsyncDedupScope("scope-wp-1"), WithAsyncMode(outboundcompose.ModeEnforce),
		WithAsyncOnAbort(func(context.Context) { abortCalled <- struct{}{} }),
	)
	_, _, err := comp.RunAsyncDetachedDeduplicated(reqPanicPub, nil, func(context.Context, FrozenPublishResult) {
		panic("simulated publishFn panic")
	})
	if err != nil {
		t.Fatalf("RunAsyncDetachedDeduplicated returned %v", err)
	}
	select {
	case <-abortCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("expected onAbort callback after publishFn panic")
	}
	// Verify inFlightPublish reservation was released cleanly (a subsequent call is NOT deduplicated).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		comp.inFlightMu.Lock()
		_, stillActive := comp.inFlightPublish["scope-wp-1"]
		comp.inFlightMu.Unlock()
		if !stillActive {
			break
		}
		runtimeYield()
	}
	comp.inFlightMu.Lock()
	_, stillActive := comp.inFlightPublish["scope-wp-1"]
	comp.inFlightMu.Unlock()
	if stillActive {
		t.Fatal("inFlightPublish entry leaked after worker publishFn panic")
	}
}

func TestFrozenPublishResultEffectiveAnnotationsOnRejectedComposition(t *testing.T) {
	// A hook-adopted candidate carries the extension's missing-decision signal.
	// When the caller's post-validation rejects the composed text (applied=false),
	// the card shows the deterministic baseline, so candidate annotations must NOT
	// leak onto it: EffectiveAnnotations(false) returns false/false.
	env := visiblewrite.NewEnvelope(
		visiblewrite.ResolvePolicy("message_send", nil, true),
		"请评审方案：是否保留旧接口？",
		visiblewrite.WithActionID("act-eff-1"),
		visiblewrite.WithChannel(visiblewrite.ChannelIM),
		visiblewrite.WithPrivacyScope(visiblewrite.PrivacyExternalShared),
		visiblewrite.WithIntent(visiblewrite.NewCommunicationIntent(visiblewrite.PurposeReview)),
	)
	anns := []HookAnnotation{newHookAnnotation(testHintDecisionAsk, "soft")}
	oc := newComposeOutcome(outboundcompose.OutcomeComposed, outboundcompose.FallbackNone, nil, 1)
	frozen := freezeHookAdopted("ix-eff-1", env, "方案初稿已同步给大家看下。", oc, anns, nil)
	if !frozen.Composed() || !frozen.missingDecisionAsk {
		t.Fatalf("expected adopted result with missing-decision hint, got composed=%v hint=%+v", frozen.Composed(), frozen)
	}
	if missingApplied, _ := frozen.EffectiveAnnotations(true); !missingApplied {
		t.Fatal("EffectiveAnnotations(true) should report the adopted draft's MissingDecisionAsk=true")
	}
	if missingRejected, dialectRejected := frozen.EffectiveAnnotations(false); missingRejected || dialectRejected {
		t.Fatalf("EffectiveAnnotations(false) leaked candidate annotations onto fallback baseline: missing=%v dialect=%v", missingRejected, dialectRejected)
	}

	// A pure baseline freeze never carries advisory hints.
	baseline := freezeDirectBaseline("ix-eff-2", env)
	if missing, dialect := baseline.EffectiveAnnotations(false); missing || dialect {
		t.Fatalf("direct baseline must carry no hints: missing=%v dialect=%v", missing, dialect)
	}
}

func TestIsSelfChatTargetCanonicalLocalizedParity(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.PutPerson(&kb.Person{ID: "p_other", Source: "lark", SourceID: "u_other", Name: "Peer", Status: "active"})
	_ = st.PutChat(&kb.Chat{
		ID:       kb.ChatID("lark", "oc_zh_helper_grp"),
		Source:   "lark",
		SourceID: "oc_zh_helper_grp",
		Kind:     "group",
		Name:     "文件传输助手",
		People:   []string{"p_other"},
		Created:  now,
	})
	_ = st.PutChat(&kb.Chat{
		ID:       kb.ChatID("wechat", "filehelper"),
		Source:   "wechat",
		SourceID: "filehelper",
		Kind:     "group",
		Name:     "Scratch",
		Created:  now,
	})

	host := newStubHost(t)
	host.kbEng = &kb.Engine{Store: st}
	comp := New(host)
	userProto := []proto.SenderOption{{Key: "lark:user", Identity: "user"}}

	// Every canonical localized self-chat alias (plus fullwidth/separator variants) MUST classify
	// as self-chat via chatTitle, target, and prepOptions.
	aliases := append(outboundvoice.CanonicalSelfChatLabels(), "我（自己）", "Self-Chat", "File_Helper")
	for _, alias := range aliases {
		if !comp.isSelfChatTarget("lark", "oc_any", alias, "Owner", nil, "") {
			t.Fatalf("isSelfChatTarget missed chatTitle alias %q", alias)
		}
		if ok, _ := comp.MessageSendComposeEligible("user", userProto, nil, "", false, "lark", "oc_any", alias, "Owner"); ok {
			t.Fatalf("MessageSendComposeEligible failed to exclude chatTitle alias %q", alias)
		}
		opt := []assistantwire.InboxOutboundOption{{
			Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser,
			ChatScope: connectorwire.OutboundChatScopeOwnerDM, Label: "Me (Owner)", ResolvedName: alias,
		}}
		if ok, _ := MessageSendShadowEligible("user", userProto, opt, "lark:user", false); ok {
			t.Fatalf("MessageSendShadowEligible failed to exclude option alias %q", alias)
		}
	}

	// Group-shaped KB self-chat with a non-self participant and bare filehelper KB chat MUST classify as self-chat
	// even when caller passes an empty chatTitle.
	if !comp.isSelfChatTarget("lark", "oc_zh_helper_grp", "", "Owner", nil, "") {
		t.Fatal("isSelfChatTarget missed KB group-shaped 文件传输助手")
	}
	if !comp.isSelfChatTarget("wechat", "filehelper", "", "Owner", nil, "") {
		t.Fatal("isSelfChatTarget missed wechat filehelper target")
	}
	if !comp.isSelfChatTarget("wechat", "wechat-filehelper", "", "Owner", nil, "") {
		t.Fatal("isSelfChatTarget missed prefixed wechat-filehelper target")
	}
}
