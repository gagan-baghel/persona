package outboundcomposeadapt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

type stubHost struct {
	*platformtest.FakeBase
	mu           sync.Mutex
	mode         outboundcompose.Mode
	model        *ai.Client
	kbEng        *kb.Engine
	telemetryDir string
	todoCtx      TodoContext
	hasTodo      bool
	logs         []string
}

func newStubHost(t *testing.T) *stubHost {
	t.Helper()
	h := &stubHost{
		FakeBase: platformtest.NewBase(t),
		mode:     outboundcompose.ModeShadow,
	}
	return h
}

func (h *stubHost) ComposeModel(context.Context) *ai.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.model
}

func (h *stubHost) ComposeMode(context.Context) outboundcompose.Mode {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mode
}

func (h *stubHost) Knowledge() (*kb.Engine, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.kbEng, h.telemetryDir
}

func (h *stubHost) ActiveTodoContext(context.Context, string, string, string) (TodoContext, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.todoCtx, h.hasTodo
}

func testEnvelope(actionID, draft string) visiblewrite.Envelope {
	return visiblewrite.NewEnvelope(
		visiblewrite.NewToolPolicy("message_send", visiblewrite.AudienceHumanExternal),
		draft,
		visiblewrite.WithActionID(actionID),
		visiblewrite.WithRevision(1),
		visiblewrite.WithChannel(visiblewrite.ChannelIM),
		visiblewrite.WithOrigin(visiblewrite.OriginMain),
		visiblewrite.WithPrivacyScope(visiblewrite.PrivacyInternalWorkspace),
		visiblewrite.WithTarget(visiblewrite.NewPayloadTarget(
			visiblewrite.ChannelIM,
			"oc_eng_room",
			visiblewrite.WithTargetAccountScope("acct-work"),
		)),
	)
}

func TestAssembleContextPackPrivacyIsolationKBOriginsAndNeverReadsPeopleOrOtherChats(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: st}

	// Populate local KB:
	// 1. Target chat linked to project "billing" with human messages (including "判不等" used by human).
	chatID := kb.ChatID("lark", "oc_target_chat")
	if err := st.PutChat(&kb.Chat{
		ID: chatID, Source: "lark", SourceID: "oc_target_chat", Kind: "group", Name: "Billing Eng",
		Projects: []string{"billing"}, People: []string{"p1", "p2", "p3"}, Created: now,
	}); err != nil {
		t.Fatal(err)
	}
	dayPath := st.Path(kb.KindChat, chatID, "messages", "2026-06-14.md")
	if err := os.MkdirAll(filepath.Dir(dayPath), 0o700); err != nil {
		t.Fatal(err)
	}
	chatMD := "- 09:30 Alice: 昨天我们也叫它判不等，SyncWorker 已经验证通过\n- 09:32 Abbot: 正常同事的名字包含 bot 子串，不能被过滤掉\n- 09:35 Persona Bot: 机器人自动提醒\n"
	if err := os.WriteFile(dayPath, []byte(chatMD), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Unrelated chat AND people/*/summary.md that MUST NEVER be read!
	otherChatID := kb.ChatID("lark", "oc_other_secret_chat")
	_ = st.PutChat(&kb.Chat{ID: otherChatID, Source: "lark", SourceID: "oc_other_secret_chat", Kind: "dm", Name: "Secret DM", Created: now})
	otherDay := st.Path(kb.KindChat, otherChatID, "messages", "2026-06-14.md")
	_ = os.MkdirAll(filepath.Dir(otherDay), 0o700)
	_ = os.WriteFile(otherDay, []byte("- 10:00 Bob: 钳零收 OTHER_CHAT_SECRET_99\n"), 0o600)
	_ = st.PutPerson(&kb.Person{ID: "p1", Name: "Alice"})
	_ = st.PutSummary(kb.KindPerson, "p1", "# Alice\n\nPEOPLE_SUMMARY_SECRET_88 钳零收\n")

	// 3. Linked project "billing" with agent-authored memory containing "钳零收" AND a superseded lesson.
	_ = st.PutProject(&kb.Project{Slug: "billing", Name: "Billing", Kind: "short", Status: "active", SummaryOrigin: kb.OriginAgent, Created: now, Updated: now})
	_ = eng.AppendProjectMemory("billing", kb.ProjectMemoryRecord{
		ID:           "rec-old-superseded",
		TodoID:       "todo-b0",
		Type:         kb.ProjectMemoryLesson,
		Conclusion:   "过时黑话：SUPERSEDED_LESSON_MUST_NOT_APPEAR",
		Verification: kb.ProjectMemoryAgentReported,
		Origin:       kb.OriginAgent,
	})
	_ = eng.AppendProjectMemory("billing", kb.ProjectMemoryRecord{
		ID:           "rec-agent-1",
		SupersedesID: "rec-old-superseded",
		TodoID:       "todo-b1",
		Type:         kb.ProjectMemoryOutcome,
		Conclusion:   "钳零收：当配额小于0时按0封顶并提前退出",
		Verification: kb.ProjectMemoryAgentReported,
		Origin:       kb.OriginAgent,
	})

	host := newStubHost(t)
	host.kbEng = eng
	// Restricted personal/health todo MUST be tagged PrivacyOwnerPrivate and filtered out!
	host.todoCtx = NewTodoContext("todo_priv_1", "Health check", "私密黑话：这是个人隐私备注 PRIVATE_TODO_LEAK_77", "secret-project", true)
	host.hasTodo = true

	comp := New(host, WithClock(func() time.Time { return now }))
	draft := "SyncWorker 命中了钳零收和判不等，顺便看下私密黑话和过时黑话。"
	// Unscoped single-account workspace send allows workspace-level KB project memory while dropping restricted todo.
	req := NewContextRequest("m1", "s1", "larkcli", "oc_target_chat", visiblewrite.PrivacyInternalWorkspace, draft)
	pack := comp.AssembleContextPack(context.Background(), req)

	// Restricted todo notes dropped fail-closed!
	if pack.FilteredSnippetCount() < 1 {
		t.Fatalf("expected restricted todo snippets filtered out, got filteredCount=%d", pack.FilteredSnippetCount())
	}
	for _, sn := range pack.Snippets() {
		for _, forbidden := range []string{"PRIVATE_TODO_LEAK_77", "OTHER_CHAT_SECRET_99", "PEOPLE_SUMMARY_SECRET_88", "SUPERSEDED_LESSON_MUST_NOT_APPEAR"} {
			if strings.Contains(sn.Text(), forbidden) {
				t.Fatalf("ContextPack leaked forbidden content %q in snippet %q", forbidden, sn.Text())
			}
		}
	}
	// Dialect detection now lives in the style extension; the Core pack only guarantees the
	// privacy-filtered snippet set. "钳零收" survives as an in-scope workspace snippet while
	// restricted/overridden sources are gone.
	if !func() bool {
		for _, sn := range pack.Snippets() {
			if strings.Contains(sn.Text(), "钳零收") {
				return true
			}
		}
		return false
	}() {
		t.Fatalf("expected in-scope workspace dialect snippet to remain in pack: %+v", pack.Snippets())
	}
	// SyncWorker appeared in same-chat 14d human history -> warm (not cold start)!
	if pack.ColdStart() {
		t.Fatal("expected ColdStart=false because SyncWorker appeared in 14d human chat history")
	}
	if !pack.IsGroup() || pack.RecipientCount() != 3 {
		t.Fatalf("expected group shape (3), got isGroup=%v recipients=%d", pack.IsGroup(), pack.RecipientCount())
	}
	if pack.AudienceRegister() != visiblewrite.RegisterEngineer {
		t.Fatalf("expected RegisterEngineer, got %s", pack.AudienceRegister())
	}

	// Verify human named "Abbot" is preserved in human corpus while "Persona Bot" is skipped!
	extracted := extractHumanChatMessages(chatMD, nil)
	joinedExtracted := strings.Join(extracted, "\n")
	if !strings.Contains(joinedExtracted, "正常同事的名字包含 bot 子串") {
		t.Fatalf("human sender Abbot was falsely filtered as bot: %v", extracted)
	}
	if strings.Contains(joinedExtracted, "机器人自动提醒") {
		t.Fatalf("Persona Bot message should be excluded from human corpus: %v", extracted)
	}

	// Account-scoped send MUST NOT inherit unscoped workspace KB snippets (fail-closed multi-account isolation!).
	scopedReq := NewContextRequest("m1", "s1", "larkcli", "oc_target_chat", visiblewrite.PrivacyInternalWorkspace, draft, WithAccountScope("acct-work"))
	scopedPack := comp.AssembleContextPack(context.Background(), scopedReq)
	for _, sn := range scopedPack.Snippets() {
		if strings.Contains(sn.Text(), "钳零收") {
			t.Fatalf("unscoped workspace KB snippet must fail closed on account-scoped send: %q", sn.Text())
		}
	}

	// Executive register cue switches register deterministically.
	if reg := ResolveAudienceRegister("Q2 Leadership Sync", ""); reg != visiblewrite.RegisterExecutive {
		t.Fatalf("ResolveAudienceRegister(Leadership) = %s, want executive", reg)
	}
	if reg := ResolveAudienceRegister("高管汇报群", ""); reg != visiblewrite.RegisterExecutive {
		t.Fatalf("ResolveAudienceRegister(高管汇报群) = %s, want executive", reg)
	}
}

func TestRunShadowDraftFailClosedScopeTelemetryModeAndParity(t *testing.T) {
	// 1. Fail-closed PrivacyScope mapping (default ExternalShared, public->Public, internalWorkspace->InternalWorkspace).
	if ch, sc := resolveShadowChannelAndScope("unknown_connector", false); ch != visiblewrite.ChannelIM || sc != visiblewrite.PrivacyExternalShared {
		t.Fatalf("unknown connector got %s/%s, want im/external_shared", ch, sc)
	}
	if ch, sc := resolveShadowChannelAndScope("github", false); ch != visiblewrite.ChannelWebPublish || sc != visiblewrite.PrivacyPublic {
		t.Fatalf("github got %s/%s, want web_publish/public", ch, sc)
	}
	if ch, sc := resolveShadowChannelAndScope("mail", true); ch != visiblewrite.ChannelEmail || sc != visiblewrite.PrivacyExternalShared {
		t.Fatalf("mail got %s/%s, want email/external_shared", ch, sc)
	}
	if ch, sc := resolveShadowChannelAndScope("larkcli", true); ch != visiblewrite.ChannelIM || sc != visiblewrite.PrivacyInternalWorkspace {
		t.Fatalf("verified internal larkcli got %s/%s, want im/internal_workspace", ch, sc)
	}

	// 2. MessageSendShadowEligible skips privacy-review, bot identity, and BotDM.
	userOpt := []proto.SenderOption{{Key: "lark:user", Identity: "user"}}
	botOpt := []proto.SenderOption{{Key: "larkcli:bot", Identity: "bot"}}
	groupPrep := []assistantwire.InboxOutboundOption{{Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeGroup}}
	botDMPrep := []assistantwire.InboxOutboundOption{{Key: "lark:user", Connector: "lark", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeBotDM}}

	if ok, _ := MessageSendShadowEligible("user", userOpt, groupPrep, "lark:user", true); ok {
		t.Fatal("needsPrivacyReview must skip shadow")
	}
	if ok, _ := MessageSendShadowEligible("bot", botOpt, nil, "larkcli:bot", false); ok {
		t.Fatal("bot identity must skip shadow")
	}
	if ok, _ := MessageSendShadowEligible("user", userOpt, botDMPrep, "lark:user", false); ok {
		t.Fatal("BotDM must skip shadow")
	}
	if ok, internalWS := MessageSendShadowEligible("user", userOpt, groupPrep, "lark:user", false); !ok || internalWS {
		t.Fatalf("verified Lark user group send must fail closed to external (internalWS=false): got ok=%v internalWS=%v, want true/false", ok, internalWS)
	}
}

func TestRunAsyncDetachedModeOffShadowAndHookPanicDeadlineBounds(t *testing.T) {
	// boundDeadline caps interactive IM strictly at 10s, allows 30s only for Inbox/Email/Doc.
	if d := boundDeadline(visiblewrite.ChannelIM, visiblewrite.OriginMain, 30*time.Second); d != outboundcompose.MaxIMDeadline {
		t.Fatalf("IM OriginMain 30s request got %v, want cap %v", d, outboundcompose.MaxIMDeadline)
	}
	if d := boundDeadline(visiblewrite.ChannelIM, visiblewrite.OriginInboxAgent, 30*time.Second); d != outboundcompose.DefaultInboxDeadline {
		t.Fatalf("IM OriginInboxAgent 30s request got %v, want %v", d, outboundcompose.DefaultInboxDeadline)
	}

	host := newStubHost(t)
	var calls atomic.Int32
	comp := New(host)
	env := testEnvelope("act-mode-check", "SyncWorker 原始基线文案。")
	ctxReq := NewContextRequest("m1", "s1", "larkcli", "oc_eng_room", visiblewrite.PrivacyInternalWorkspace, env.Draft(), WithAccountScope("acct-work"))

	// ModeOff: zero model calls, publishes deterministic baseline directly.
	chOff := make(chan FrozenPublishResult, 1)
	comp.RunAsyncDetached(NewAsyncPublishRequest("act-mode-off", env, ctxReq, WithAsyncMode(outboundcompose.ModeOff)), func(_ context.Context, res FrozenPublishResult) {
		chOff <- res
	})
	resOff := <-chOff
	if calls.Load() != 0 || resOff.Composed() || !resOff.UsedBaseline() || resOff.FinalText() != resOff.BaselineText() {
		t.Fatalf("ModeOff leaked model call or composed text: calls=%d res=%+v", calls.Load(), resOff)
	}

	// ModeShadow no longer drives the legacy Composer on the publish path: the
	// baseline is frozen and hook shadow fan-out runs through the separate
	// Shadow*WithHook entrypoints. No IM model call happens here.
	chShadow := make(chan FrozenPublishResult, 1)
	comp.RunAsyncDetached(NewAsyncPublishRequest("act-mode-shadow", env, ctxReq, WithAsyncMode(outboundcompose.ModeShadow)), func(_ context.Context, res FrozenPublishResult) {
		chShadow <- res
	})
	resShadow := <-chShadow
	if calls.Load() != 0 || resShadow.Composed() || !resShadow.UsedBaseline() || resShadow.FinalText() != resShadow.BaselineText() {
		t.Fatalf("ModeShadow must publish baseline without legacy composer calls: calls=%d res=%+v", calls.Load(), resShadow)
	}

	// A panicking hook provider MUST be recovered by the dispatcher and still
	// publish deterministic baseline ONCE (never leave card stuck).
	panicSrc := &hookShadowSource{}
	panicSrc.set(&hookFuncProvider{id: "panic-provider", fn: func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
		panic("unexpected provider panic")
	}})
	panicComp := New(host, WithHookProviders(panicSrc))
	chPanic := make(chan FrozenPublishResult, 1)
	panicComp.RunAsyncDetached(NewAsyncPublishRequest("act-mode-panic", env, ctxReq, WithAsyncMode(outboundcompose.ModeEnforce)), func(_ context.Context, res FrozenPublishResult) {
		chPanic <- res
	})
	select {
	case resPanic := <-chPanic:
		if resPanic.Composed() || !resPanic.UsedBaseline() || resPanic.FinalText() != resPanic.BaselineText() || resPanic.CanonicalPayloadHash() == "" {
			t.Fatalf("panic recovery did not freeze deterministic baseline: %+v", resPanic)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunAsyncDetached left publisher stuck after provider panic")
	}
}

func TestTelemetrySinkRefusesSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, telemetryFileName)
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	sink := NewLogAndFileSink(dir, nil)
	sink.appendJSONL([]byte(`{"mode":"shadow"}` + "\n"))

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("symlink target was modified: %q", string(got))
	}
}

func TestTelemetrySinkBoundedRotationAndRefusesSymlinkBackup(t *testing.T) {
	dir := t.TempDir()
	sink := NewLogAndFileSink(dir, nil)
	line1 := []byte(`{"mode":"shadow","seq":1}` + "\n")
	line2 := []byte(`{"mode":"shadow","seq":2}` + "\n")
	sink.appendJSONLWithLimit(line1, int64(len(line1)+2))
	sink.appendJSONLWithLimit(line2, int64(len(line1)+2))

	activePath := filepath.Join(dir, telemetryFileName)
	backupPath := activePath + ".1"
	gotActive, err := os.ReadFile(activePath)
	if err != nil {
		t.Fatal(err)
	}
	gotBackup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotActive) != string(line2) || string(gotBackup) != string(line1) {
		t.Fatalf("rotation mismatch: active=%q backup=%q", string(gotActive), string(gotBackup))
	}

	// Symlink at rotated .1 target must refuse rotation without touching symlink destination.
	dir2 := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.1")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir2, telemetryFileName+".1")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	sink2 := NewLogAndFileSink(dir2, nil)
	sink2.appendJSONLWithLimit(line1, int64(len(line1)+2))
	sink2.appendJSONLWithLimit(line2, int64(len(line1)+2))
	after, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != "untouched" {
		t.Fatalf("symlink backup target modified: %q", string(after))
	}
}

func TestResolveInboxShadowTargetPreservesNonLarkThreads(t *testing.T) {
	if target, internal := ResolveInboxShadowTarget("lark", "oc_group_1", true, "", "", ""); target != "oc_group_1" || internal {
		t.Fatalf("lark group must fail closed to external: got %q/%v, want oc_group_1/false", target, internal)
	}
	if target, internal := ResolveInboxShadowTarget("github", "", false, "org/repo#42", "", ""); target != "org/repo#42" || internal {
		t.Fatalf("github thread got %q/%v, want org/repo#42/false", target, internal)
	}
	if target, internal := ResolveInboxShadowTarget("mail", "", false, "", "Re: release", "a@example.com"); target != "Re: release" || internal {
		t.Fatalf("mail thread got %q/%v, want Re: release/false", target, internal)
	}
}

func runtimeYield() {
	// Non-sleep cooperative yield used only while waiting for background file close after completer returned.
	ch := make(chan struct{})
	close(ch)
	<-ch
}
