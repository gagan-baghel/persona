package extmgr

// End-to-end routing for the transitional builtin outbound extensions. These
// tests drive the real outbound-style and proposal-brief programs in process
// through the public exttest harness, adapt them with the production
// outboundProvider, and fan them out through the production
// outboundhook.Dispatcher. They prove the neutral contract is not just mapped
// in isolation: a message-surface call really reaches outbound-style and a
// document-surface call really reaches proposal-brief.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	outboundstyle "github.com/nwverse/persona/server/extensions/outbound-style"
	proposalbrief "github.com/nwverse/persona/server/extensions/proposal-brief"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// routingLogCapture records dispatcher fault lines for leak assertions.
type routingLogCapture struct {
	mu     sync.Mutex
	lines  []string
	notify chan struct{}
}

func newRoutingLogCapture() *routingLogCapture {
	return &routingLogCapture{notify: make(chan struct{}, 16)}
}

func (l *routingLogCapture) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *routingLogCapture) joined() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// waitForLog blocks until a line containing want is recorded or the deadline
// passes. It is channel-driven rather than a fixed sleep poll.
func (l *routingLogCapture) waitForLog(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if strings.Contains(l.joined(), want) {
			return
		}
		select {
		case <-l.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for log containing %q; got %s", want, l.joined())
		}
	}
}

// extTestOutboundCaller bridges an in-process exttest Host to the
// outboundCaller seam the production adapter consumes. Host.Call has no
// context; the dispatcher's context is still honored at the timeout boundary.
type extTestOutboundCaller struct {
	host *exttest.Host

	mu      sync.Mutex
	records []outboundCallRecord

	// observed is signaled after every outbound.observe call returns.
	observed chan struct{}
}

func (c *extTestOutboundCaller) Call(_ context.Context, method string, params, out any) error {
	raw, _ := json.Marshal(params)
	c.mu.Lock()
	c.records = append(c.records, outboundCallRecord{method: method, params: raw})
	c.mu.Unlock()

	err := c.host.Call(method, params, out)
	if method == "outbound.observe" {
		select {
		case c.observed <- struct{}{}:
		default:
		}
	}
	return err
}

func (c *extTestOutboundCaller) snapshot() []outboundCallRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]outboundCallRecord(nil), c.records...)
}

func newRoutingCaller(t *testing.T, manifest []byte, run exttest.Run) *extTestOutboundCaller {
	t.Helper()
	host := exttest.Start(t, manifest, run)
	return &extTestOutboundCaller{host: host, observed: make(chan struct{}, 16)}
}

// routingDispatcher builds the production dispatcher with the provider behind
// a live source closure, mirroring Manager.OutboundProviders() being passed
// as outboundhook.WithProviderSource.
func routingDispatcher(t *testing.T, provider outboundhookwire.Provider, logs *routingLogCapture) *outboundhook.Dispatcher {
	t.Helper()
	return outboundhook.NewDispatcher(
		outboundhook.WithProviderSource(func() []outboundhookwire.Provider {
			return []outboundhookwire.Provider{provider}
		}),
		outboundhook.WithShadowTimeout(5*time.Second),
		outboundhook.WithObserveTimeout(5*time.Second),
		outboundhook.WithLogf(logs.logf),
	)
}

func waitObserved(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the asynchronous outbound.observe dispatch")
	}
}

// TestOutboundRoutingStyleMessageThroughDispatcher proves a message prepare
// travels Dispatcher -> extmgr adapter -> real outbound-style program and the
// normalized candidate maps back through the contract.
func TestOutboundRoutingStyleMessageThroughDispatcher(t *testing.T) {
	caller := newRoutingCaller(t, outboundstyle.Manifest, exttest.Serve(t, outboundstyle.Program()))
	provider := &outboundProvider{id: "outbound-style", caller: caller}
	logs := newRoutingLogCapture()
	disp := routingDispatcher(t, provider, logs)

	req := outboundhookwire.PrepareRequest{
		Surface:        outboundhookwire.SurfaceMessage,
		Purpose:        outboundhookwire.PurposeInform,
		Channel:        outboundhookwire.ChannelIM,
		Origin:         outboundhookwire.OriginMain,
		Audience:       outboundhookwire.AudienceEngineer,
		PrivacyScope:   outboundhookwire.PrivacyInternalWorkspace,
		Text:           "Hello   world  ",
		Lang:           "en",
		RecipientCount: 1,
	}
	results := disp.PrepareShadow(context.Background(), req)
	if len(results) != 1 {
		t.Fatalf("PrepareShadow results = %d, want 1: %+v", len(results), results)
	}
	got := results[0]
	if got.Text != "Hello world" {
		t.Fatalf("style candidate text = %q, want %q", got.Text, "Hello world")
	}
	if len(got.GuardCodes) != 1 || got.GuardCodes[0] != "style.whitespace" {
		t.Fatalf("guard codes = %v, want [style.whitespace]", got.GuardCodes)
	}
	if len(got.Annotations) != 1 || got.Annotations[0].Code != "style.spacing" {
		t.Fatalf("annotations = %+v, want style.spacing", got.Annotations)
	}

	// The wire params the real program received must carry the neutral surface.
	records := caller.snapshot()
	if len(records) != 1 || records[0].method != "outbound.prepare" {
		t.Fatalf("extension calls = %+v, want one outbound.prepare", records)
	}
	var params map[string]any
	if err := json.Unmarshal(records[0].params, &params); err != nil {
		t.Fatal(err)
	}
	if params["surface"] != "message" || params["purpose"] != "inform" {
		t.Fatalf("program params surface/purpose = %v/%v", params["surface"], params["purpose"])
	}
	if logs.joined() != "" {
		t.Fatalf("a successful prepare must not emit fault logs: %s", logs.joined())
	}
}

// TestOutboundRoutingStyleExternalScopesReachModel proves the PR-4a.5 fix end
// to end: when the neutral request carries external_shared or public, the real
// outbound-style program passes its eligibility gate and reaches
// model.complete, returning the model candidate. An empty scope (the pre-fix
// Core hook behaviour) would skip the model entirely.
func TestOutboundRoutingStyleExternalScopesReachModel(t *testing.T) {
	for _, scope := range []outboundhookwire.PrivacyScope{
		outboundhookwire.PrivacyExternalShared,
		outboundhookwire.PrivacyPublic,
	} {
		t.Run(string(scope), func(t *testing.T) {
			host := exttest.Start(t, outboundstyle.Manifest, exttest.Serve(t, outboundstyle.Program()))
			caller := &extTestOutboundCaller{host: host, observed: make(chan struct{}, 16)}
			modelCalls := 0
			host.Answer("model.complete", func(json.RawMessage) (any, error) {
				modelCalls++
				return wire.ModelCompleteResult{
					Text:       "Please confirm the rollback window by Friday.",
					Model:      "fixture-model",
					StopReason: "end_turn",
					Usage:      wire.ModelUsage{InputTokens: 20, OutputTokens: 12, Requests: 1},
				}, nil
			})
			provider := &outboundProvider{id: "outbound-style", caller: caller}
			disp := routingDispatcher(t, provider, newRoutingLogCapture())

			results := disp.PrepareShadow(context.Background(), outboundhookwire.PrepareRequest{
				Surface:      outboundhookwire.SurfaceMessage,
				Purpose:      outboundhookwire.PurposeReview,
				Channel:      outboundhookwire.ChannelIM,
				Origin:       outboundhookwire.OriginMain,
				PrivacyScope: scope,
				Text:         "Please confirm the rollback window before Friday.",
				Lang:         "en",
			})
			if modelCalls != 1 {
				t.Fatalf("scope %s: model.complete calls = %d, want 1 (scope must pass eligibility)", scope, modelCalls)
			}
			if len(results) != 1 {
				t.Fatalf("PrepareShadow results = %d, want 1: %+v", len(results), results)
			}
			if results[0].Text != "Please confirm the rollback window by Friday." {
				t.Fatalf("candidate = %q, want model candidate", results[0].Text)
			}

			records := caller.snapshot()
			if len(records) != 1 || records[0].method != "outbound.prepare" {
				t.Fatalf("extension calls = %+v, want one outbound.prepare", records)
			}
			var params map[string]any
			if err := json.Unmarshal(records[0].params, &params); err != nil {
				t.Fatal(err)
			}
			if params["privacy_scope"] != string(scope) {
				t.Fatalf("wire privacy_scope = %q, want %q", params["privacy_scope"], scope)
			}
		})
	}
}

// TestOutboundRoutingStyleFaultFailsOpenAndNeverLogsText drives the real
// program's invalid-context error through the dispatcher. The send-shadow
// caller observes an empty result set, never an error; the fault log contains
// only the fixed classification and never the outbound text.
func TestOutboundRoutingStyleFaultFailsOpenAndNeverLogsText(t *testing.T) {
	caller := newRoutingCaller(t, outboundstyle.Manifest, exttest.Serve(t, outboundstyle.Program()))
	provider := &outboundProvider{id: "outbound-style", caller: caller}
	logs := newRoutingLogCapture()
	disp := routingDispatcher(t, provider, logs)

	// The secret is the outbound text; the extension rejects the unknown
	// purpose before any candidate is produced. The request text itself must
	// never appear in the fault log.
	const secret = "SECRET_ROUTING_STYLE_BODY_DO_NOT_LOG"
	req := outboundhookwire.PrepareRequest{
		Surface: outboundhookwire.SurfaceMessage,
		Purpose: "not-a-real-purpose",
		Channel: outboundhookwire.ChannelIM,
		Text:    secret,
	}
	results := disp.PrepareShadow(context.Background(), req)
	if len(results) != 0 {
		t.Fatalf("a faulty provider must be skipped fail-open, got %+v", results)
	}
	logs.waitForLog(t, "prepare failed")
	if joined := logs.joined(); strings.Contains(joined, secret) {
		t.Fatalf("fault log leaked outbound text: %s", joined)
	}
}

// TestOutboundRoutingProposalBriefDocumentThroughDispatcher proves the
// document-surface program is reached through the same dispatcher and that
// document observations with an opaque reference are accepted while a
// missing reference is rejected by the real extension.
func TestOutboundRoutingProposalBriefDocumentThroughDispatcher(t *testing.T) {
	caller := newRoutingCaller(t, proposalbrief.Manifest, exttest.Serve(t, proposalbrief.Program()))
	provider := &outboundProvider{id: "proposal-brief", caller: caller}
	logs := newRoutingLogCapture()
	disp := routingDispatcher(t, provider, logs)

	// Empty ask plus a short body deterministically yields advisory findings.
	req := outboundhookwire.PrepareRequest{
		Surface: outboundhookwire.SurfaceDocument,
		Purpose: outboundhookwire.PurposeInform,
		Channel: outboundhookwire.ChannelDocument,
		Text:    "Short brief body.",
	}
	results := disp.PrepareShadow(context.Background(), req)
	if len(results) != 1 {
		t.Fatalf("document PrepareShadow results = %d, want 1: %+v", len(results), results)
	}
	var foundObjective bool
	for _, a := range results[0].Annotations {
		if a.Code == "brief.objective_missing" {
			foundObjective = true
		}
	}
	if !foundObjective {
		t.Fatalf("document annotations = %+v, want brief.objective_missing", results[0].Annotations)
	}

	// The real extension rejects a doc_write without a reference.
	bad := outboundhookwire.ObserveEvent{
		Surface: outboundhookwire.SurfaceDocument,
		Kind:    outboundhookwire.ObserveDocWrite,
		Channel: outboundhookwire.ChannelDocument,
	}
	if err := provider.Observe(context.Background(), bad); err == nil {
		t.Fatal("proposal-brief must reject a doc_write without doc_ref")
	}

	// The direct validation call above also signaled the caller's channel;
	// drain that stale signal so the wait below matches the async dispatch.
	select {
	case <-caller.observed:
	default:
	}

	// A valid observation fans out asynchronously through the dispatcher and
	// reaches the program with only anonymous metadata.
	good := outboundhookwire.ObserveEvent{
		Surface:     outboundhookwire.SurfaceDocument,
		Kind:        outboundhookwire.ObserveDocWrite,
		Channel:     outboundhookwire.ChannelDocument,
		AccountHash: "acct-hash-anon",
		DocRef:      "doc-ref-anon",
	}
	disp.Observe(context.Background(), good)
	waitObserved(t, caller.observed)

	records := caller.snapshot()
	var observe *outboundCallRecord
	for i := range records {
		if records[i].method == "outbound.observe" {
			observe = &records[i]
		}
	}
	if observe == nil {
		t.Fatalf("no outbound.observe reached the program: %+v", records)
	}
	var params map[string]any
	if err := json.Unmarshal(observe.params, &params); err != nil {
		t.Fatal(err)
	}
	if params["surface"] != "document" || params["kind"] != "doc_write" ||
		params["doc_ref"] != "doc-ref-anon" || params["account_hash"] != "acct-hash-anon" ||
		params["channel"] != "doc" {
		t.Fatalf("document observe params not mapped anonymously: %v", params)
	}
}
