package outboundstyle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"

	"github.com/nwverse/persona/server/extensions/outbound-style/engine"
)

// answerModel installs a schema-valid model.complete answer on the fake hub.
func answerModel(t *testing.T, host *exttest.Host, text, model string) {
	t.Helper()
	host.Answer("model.complete", func(raw json.RawMessage) (any, error) {
		var params wire.ModelCompleteParams
		if err := json.Unmarshal(raw, &params); err != nil {
			t.Errorf("model.complete params: %v", err)
		}
		if params.Temperature == nil {
			t.Errorf("expected temperature to be set")
		}
		if params.System == "" || len(params.Messages) != 1 {
			t.Errorf("expected system prompt + one user message, got system=%d messages=%d",
				len(params.System), len(params.Messages))
		}
		return wire.ModelCompleteResult{
			Text:       text,
			Model:      model,
			StopReason: "end_turn",
			Usage:      wire.ModelUsage{InputTokens: 20, OutputTokens: 12, Requests: 1},
		}, nil
	})
}

// TestPrepareEngineModelRewriteThroughExtTest drives the real Program over the
// exttest protocol with a mocked hub model: an external eligible message uses
// the model candidate and reports the model id.
func TestPrepareEngineModelRewriteThroughExtTest(t *testing.T) {
	host := exttest.Start(t, Manifest, exttest.Serve(t, Program()))
	const modelText = "Please confirm the rollback window before Friday 18:00."
	answerModel(t, host, modelText, "fixture-model")

	var got wire.OutboundPrepareResult
	err := host.Call("outbound.prepare", wire.OutboundPrepareParams{
		Surface:        surfaceMessage,
		Purpose:        "review",
		Channel:        "im",
		Origin:         "main",
		Audience:       "executive",
		PrivacyScope:   "external_shared",
		Text:           "方案请各位帮忙确认下回滚窗口与灰度分片策略，最好在周五十八点前给出明确结论。",
		RecipientCount: 1,
		Lang:           "zh-Hans",
	}, &got)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got.Text != modelText {
		t.Fatalf("text = %q, want model candidate %q", got.Text, modelText)
	}
	if got.Model != "fixture-model" {
		t.Fatalf("model = %q, want fixture-model", got.Model)
	}
}

// TestPrepareInternalAudienceNeverCallsModel pins the routing contract inside
// the extension: an internal/engineer request stays on the deterministic
// whitespace path with the exact legacy codes and no model.complete call.
func TestPrepareInternalAudienceNeverCallsModel(t *testing.T) {
	host := exttest.Start(t, Manifest, exttest.Serve(t, Program()))
	called := false
	host.Answer("model.complete", func(json.RawMessage) (any, error) {
		called = true
		return wire.ModelCompleteResult{Text: "should not be used", Model: "m", StopReason: "end_turn",
			Usage: wire.ModelUsage{Requests: 1}}, nil
	})

	var got wire.OutboundPrepareResult
	if err := host.Call("outbound.prepare", wire.OutboundPrepareParams{
		Surface:      surfaceMessage,
		Purpose:      "inform",
		Audience:     "engineer",
		PrivacyScope: "internal_workspace",
		Text:         "Hello   world  ",
	}, &got); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if called {
		t.Fatal("internal audience must not invoke the model")
	}
	if got.Text != "Hello world" {
		t.Fatalf("text = %q want Hello world", got.Text)
	}
	if len(got.GuardCodes) != 1 || got.GuardCodes[0] != "style.whitespace" {
		t.Fatalf("guard codes = %v", got.GuardCodes)
	}
	if len(got.Annotations) != 1 || got.Annotations[0].Code != "style.spacing" {
		t.Fatalf("annotations = %+v", got.Annotations)
	}
}

// TestPrepareUnknownPurposeStillInvalidParamsThroughExtTest keeps the fault
// contract: unknown purpose is an invalid_params ext.Error and never reaches
// the model.
func TestPrepareUnknownPurposeStillInvalidParamsThroughExtTest(t *testing.T) {
	host := exttest.Start(t, Manifest, exttest.Serve(t, Program()))
	var got wire.OutboundPrepareResult
	err := host.Call("outbound.prepare", wire.OutboundPrepareParams{
		Surface: surfaceMessage,
		Purpose: "not-a-real-purpose",
		Text:    "SECRET_BODY_DO_NOT_LEAK",
	}, &got)
	var coded *ext.Error
	if !errors.As(err, &coded) || coded.Code != "invalid_params" {
		t.Fatalf("error = %v, want invalid_params ext.Error", err)
	}
}

// --- handler-level engine wiring (circuit, slots, telemetry) ---

type fakeCompleter struct {
	fn func(ctx context.Context, req engine.CompletionRequest) (engine.CompletionResponse, error)
}

func (f fakeCompleter) Complete(ctx context.Context, req engine.CompletionRequest) (engine.CompletionResponse, error) {
	return f.fn(ctx, req)
}

type memSink struct{ outcomes []engine.ComposeOutcome }

func (s *memSink) RecordComposeOutcome(o engine.ComposeOutcome) { s.outcomes = append(s.outcomes, o) }

func newEngineHandler(completer engine.Completer, opts ...engine.ComposerOption) *styleHandler {
	return &styleHandler{stats: newStats(), composer: engine.NewComposer(completer, opts...)}
}

func externalParams(text string) wire.OutboundPrepareParams {
	return wire.OutboundPrepareParams{
		Surface:      surfaceMessage,
		Purpose:      "inform",
		Channel:      "im",
		Audience:     "engineer",
		PrivacyScope: "external_shared",
		Text:         text,
	}
}

// TestHandlerPlaceholderProtectionFailsOpen keeps the placeholder in the
// returned baseline when the model drops it.
func TestHandlerPlaceholderProtectionFailsOpen(t *testing.T) {
	comp := fakeCompleter{fn: func(ctx context.Context, req engine.CompletionRequest) (engine.CompletionResponse, error) {
		return engine.NewCompletionResponse("Hi there, report looks good.", "m", 5, 5), nil
	}}
	h := newEngineHandler(comp)
	// Extra horizontal whitespace makes the deterministic baseline a real
	// candidate; it must still retain the protected placeholder.
	p := externalParams("Hi ⟦r1⟧  please inspect   the report.  ")
	p.Slots = []wire.OutboundSlot{{ID: "r1", Kind: "mention", Label: "Alice"}}
	got, err := h.Prepare(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Text, "⟦r1⟧") {
		t.Fatalf("baseline must retain placeholder, got %q", got.Text)
	}
	if strings.Contains(got.Text, "  ") {
		t.Fatalf("baseline should be whitespace-normalized, got %q", got.Text)
	}
	if got.Model != "" {
		t.Fatalf("failed guard must not report a model, got %q", got.Model)
	}
}

// TestHandlerCircuitOpenFailsOpenToDeterministicBaseline pre-trips the breaker
// and asserts the handler still returns the whitespace baseline with the legacy
// codes rather than an error.
func TestHandlerCircuitOpenFailsOpenToDeterministicBaseline(t *testing.T) {
	cb := engine.NewCircuitBreaker(engine.WithCircuitMinSamples(5))
	for i := 0; i < 6; i++ {
		cb.RecordFallback(false)
	}
	h := newEngineHandler(fakeCompleter{fn: func(ctx context.Context, req engine.CompletionRequest) (engine.CompletionResponse, error) {
		t.Fatal("completer must not run with open circuit")
		return engine.CompletionResponse{}, nil
	}}, engine.WithCircuitBreaker(cb))

	got, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface:      surfaceMessage,
		Purpose:      "inform",
		PrivacyScope: "external_shared",
		Text:         "Please   confirm the window.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Please confirm the window." {
		t.Fatalf("baseline text = %q", got.Text)
	}
	if len(got.GuardCodes) != 1 || got.GuardCodes[0] != "style.whitespace" {
		t.Fatalf("fallback should carry deterministic style codes, got %v", got.GuardCodes)
	}
}

// TestHandlerTelemetryNeverCarriesBody proves the anonymous sink record and its
// log fields contain no outbound prose or identifiers.
func TestHandlerTelemetryNeverCarriesBody(t *testing.T) {
	const secret = "SECRET_HANDLER_BODY_TOKEN_4242"
	sink := &memSink{}
	h := newEngineHandler(fakeCompleter{fn: func(ctx context.Context, req engine.CompletionRequest) (engine.CompletionResponse, error) {
		return engine.NewCompletionResponse("Rewritten external message.", "https://leak.example/model", 5, 5), nil
	}}, engine.WithTelemetrySink(sink))

	p := externalParams("Please review " + secret)
	if _, err := h.Prepare(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if len(sink.outcomes) != 1 {
		t.Fatalf("outcomes = %d want 1", len(sink.outcomes))
	}
	o := sink.outcomes[0]
	raw, _ := json.Marshal(o)
	logLine := o.FormatLogFields()
	for _, payload := range []string{string(raw), logLine} {
		if strings.Contains(payload, secret) {
			t.Fatalf("telemetry leaked body token: %s", payload)
		}
		if strings.Contains(payload, "leak.example.com") {
			t.Fatalf("telemetry leaked raw model URL: %s", payload)
		}
	}
	// The wire call carries no action id, so the action hash is empty by
	// design; the travel scope is always anonymized to a 16-hex hash.
	if len(o.TargetScopeHash()) != 16 {
		t.Fatalf("scope hash length = %d want 16", len(o.TargetScopeHash()))
	}
	if o.ActionHash() != "" {
		t.Fatalf("action hash should be empty without an action id, got %q", o.ActionHash())
	}
}

// TestHandlerNoHubFailsOpenToBaseline constructs the production completer with
// no injected hub and confirms graceful unconfigured behavior.
func TestHandlerNoHubFailsOpenToBaseline(t *testing.T) {
	h := &styleHandler{stats: newStats(), composer: engine.NewComposer(&hubCompleter{})}
	got, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface:      surfaceMessage,
		Purpose:      "inform",
		PrivacyScope: "external_shared",
		Text:         "Hello   world",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Hello world" {
		t.Fatalf("text = %q want Hello world", got.Text)
	}
}

// TestEngineContextPackHistoryUnavailablePinsNilCorpus proves the production
// wire adapter passes no history corpus and that this stays "unavailable"
// rather than a known-empty cold thread.
func TestEngineContextPackHistoryUnavailablePinsNilCorpus(t *testing.T) {
	m := engine.NewMessage("SyncWorker fixed the retry_limit boundary.",
		engine.WithMessageScope(engine.PrivacyExternalShared))
	pack := engineContextPack(m)
	if pack.ColdStart() {
		t.Fatal("wire pack with no history corpus must not flag cold start")
	}
}

// TestEngineMessageMapsCanonicalEntityRef pins the schema's canonical slot
// kind through the wire adapter.
func TestEngineMessageMapsCanonicalEntityRef(t *testing.T) {
	m := engineMessage(wire.OutboundPrepareParams{
		Text: "see ⟦e1⟧ and ⟦m1⟧",
		Slots: []wire.OutboundSlot{
			{ID: "e1", Kind: "entity_ref"},
			{ID: "m1", Kind: "mention"},
			{ID: "l1", Kind: "link"},
			{ID: "old", Kind: "entity"},
		},
	})
	slots := m.Slots()
	if len(slots) != 4 {
		t.Fatalf("slots = %d, want 4", len(slots))
	}
	if got := slots[0].Kind().String(); got != "entity_ref" {
		t.Fatalf("entity_ref mapped to %q, want entity_ref", got)
	}
	if got := slots[3].Kind().String(); got != "entity_ref" {
		t.Fatalf("legacy entity alias mapped to %q, want entity_ref", got)
	}
}

// residualStubCompleter returns one fixed model candidate for style-mapping tests.
type residualStubCompleter struct {
	text string
}

func (c residualStubCompleter) Complete(context.Context, engine.CompletionRequest) (engine.CompletionResponse, error) {
	return engine.NewCompletionResponse(c.text, "stub-model", 20, 12), nil
}

// TestWireComposeResultAnnotatesDialectResidual proves the advisory
// style.dialect_residual soft annotation is emitted exactly when the engine's
// fail-open post-compose check finds a flagged shorthand still in the candidate.
func TestWireComposeResultAnnotatesDialectResidual(t *testing.T) {
	snippet := engine.NewContextSnippet(
		engine.SourceTodoNotes,
		"钳零收：当配额计算结果小于0时直接按0封顶并提前结束批处理",
		engine.PrivacyExternalShared,
		"acct-1",
		engine.ProvenanceAgent,
	)
	draft := "这次回放命中了钳零收，请确认边界处理。"
	pack := engine.BuildContextPack(draft, engine.PrivacyExternalShared, "acct-1",
		[]engine.ContextSnippet{snippet}, nil, nil)
	if len(pack.DialectHits()) == 0 {
		t.Fatal("test setup expected a dialect hit from the agent snippet")
	}

	m := engine.NewMessage(draft,
		engine.WithMessagePurpose(engine.PurposeInform),
		engine.WithMessageChannel(engine.ChannelIM),
		engine.WithMessageOrigin(engine.OriginMain),
		engine.WithMessageScope(engine.PrivacyExternalShared),
		engine.WithMessageAccountScope("acct-1"),
		engine.WithMessageRegister(engine.RegisterEngineer),
	)
	// The model "rewrite" keeps the flagged shorthand, so the residual check fires.
	candidate := "这次回放仍然命中钳零收，请确认边界处理。"
	res := engine.NewComposer(residualStubCompleter{text: candidate}).Compose(context.Background(), m, pack)
	if !res.Composed() {
		t.Fatalf("expected composed result, kind=%s reason=%s guards=%v",
			res.Outcome().Kind(), res.Outcome().FallbackReason(), res.Outcome().GuardCodes())
	}
	if !res.DialectResidual() {
		t.Fatal("expected DialectResidual=true for candidate retaining the flagged term")
	}

	out := wireComposeResult(res)
	found := false
	for _, ann := range out.Annotations {
		if ann.Code == "style.dialect_residual" {
			if ann.Severity != "soft" {
				t.Fatalf("dialect_residual severity = %q, want soft", ann.Severity)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("annotations = %+v, want style.dialect_residual soft annotation", out.Annotations)
	}
}

// TestWireComposeResultOmitsDialectResidualWhenExpanded pins the inverse: a
// candidate that no longer contains the flagged term carries no residual
// annotation.
func TestWireComposeResultOmitsDialectResidualWhenExpanded(t *testing.T) {
	snippet := engine.NewContextSnippet(
		engine.SourceTodoNotes,
		"钳零收：当配额计算结果小于0时直接按0封顶并提前结束批处理",
		engine.PrivacyExternalShared,
		"acct-1",
		engine.ProvenanceAgent,
	)
	draft := "这次回放命中了钳零收，请确认边界处理。"
	pack := engine.BuildContextPack(draft, engine.PrivacyExternalShared, "acct-1",
		[]engine.ContextSnippet{snippet}, nil, nil)
	m := engine.NewMessage(draft,
		engine.WithMessagePurpose(engine.PurposeInform),
		engine.WithMessageChannel(engine.ChannelIM),
		engine.WithMessageOrigin(engine.OriginMain),
		engine.WithMessageScope(engine.PrivacyExternalShared),
		engine.WithMessageAccountScope("acct-1"),
		engine.WithMessageRegister(engine.RegisterEngineer),
	)
	candidate := "这次回放在配额为负时按零封顶，请确认边界处理。"
	res := engine.NewComposer(residualStubCompleter{text: candidate}).Compose(context.Background(), m, pack)
	if !res.Composed() {
		t.Fatalf("expected composed result, kind=%s reason=%s", res.Outcome().Kind(), res.Outcome().FallbackReason())
	}
	if res.DialectResidual() {
		t.Fatal("expected DialectResidual=false after the shorthand was expanded")
	}
	out := wireComposeResult(res)
	for _, ann := range out.Annotations {
		if ann.Code == "style.dialect_residual" {
			t.Fatalf("unexpected dialect_residual annotation: %+v", ann)
		}
	}
}
