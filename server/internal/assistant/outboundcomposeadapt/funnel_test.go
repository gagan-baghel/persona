package outboundcomposeadapt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func readTelemetryRecords(t *testing.T, dir string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, telemetryFileName))
	if err != nil {
		t.Fatalf("read %s: %v", telemetryFileName, err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid jsonl line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func funnelRecords(records []map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range records {
		if r["event"] == funnelEventName {
			out = append(out, r)
		}
	}
	return out
}

func TestFunnelEventSerializationZeroPIIAndAllSixStages(t *testing.T) {
	dir := t.TempDir()
	var logLines []string
	sink := NewLogAndFileSink(dir, func(format string, args ...any) {
		logLines = append(logLines, strings.TrimSpace(format))
	})
	ts := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	eventID := outboundvoice.NewOutboundEventID()

	stages := []string{
		FunnelStageEligible,
		FunnelStageInvoked,
		FunnelStageApplied,
		FunnelStageSkipped,
		FunnelStageFailed,
		FunnelStagePlatformReceipt,
	}
	for _, stage := range stages {
		sink.RecordFunnelEvent(NewFunnelEvent(
			FunnelCheckerVisibleWrite, stage,
			WithFunnelEventID(eventID),
			WithFunnelReason(FunnelReasonSent),
			WithFunnelChannel("example-im"),
			WithFunnelOrigin("leader"),
			WithFunnelIdentity("bot"),
			WithFunnelMode("advisory"),
			WithFunnelFindings(2, []string{"RAW_INTERNAL_HANDLE", "99999999", "not valid code", "BARE_NUMERIC_ID", eventID}),
			WithFunnelHasMessageRef(true),
			WithFunnelLatencyMS(42),
		), ts)
	}
	// Invalid checker/stage are silently dropped.
	sink.RecordFunnelEvent(NewFunnelEvent("bad_checker", FunnelStageInvoked), ts)
	sink.RecordFunnelEvent(NewFunnelEvent(FunnelCheckerCompose, "bad_stage"), ts)

	raw, err := os.ReadFile(filepath.Join(dir, telemetryFileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"99999999", "not valid code", "example-im", "bad_checker", "bad_stage"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("funnel JSONL leaked %q: %s", forbidden, string(raw))
		}
	}

	recs := readTelemetryRecords(t, dir)
	if len(recs) != len(stages) {
		t.Fatalf("record count = %d, want %d", len(recs), len(stages))
	}
	for i, stage := range stages {
		r := recs[i]
		if r["event"] != funnelEventName || r["stage"] != stage || r["checker"] != FunnelCheckerVisibleWrite {
			t.Fatalf("rec[%d] = %+v, want stage %q", i, r, stage)
		}
		if r["event_id"] != eventID || r["recorded_at"] != "2026-07-01T12:00:00Z" || r["origin"] != "leader" || r["identity"] != "bot" {
			t.Fatalf("rec[%d] metadata = %+v", i, r)
		}
		if stage == FunnelStagePlatformReceipt {
			if r["has_message_ref"] != true {
				t.Fatalf("platform_receipt missing has_message_ref=true: %+v", r)
			}
		} else if _, has := r["has_message_ref"]; has {
			t.Fatalf("stage %s must not emit has_message_ref: %+v", stage, r)
		}
		if r["latency_ms"] != float64(42) || r["finding_count"] != float64(2) {
			t.Fatalf("rec[%d] numeric fields = %+v", i, r)
		}
	}
	if len(logLines) != len(stages) {
		t.Fatalf("log line count = %d, want %d", len(logLines), len(stages))
	}
}

func TestFunnelConcurrentAndNilSafety(t *testing.T) {
	var nilComp *Component
	nilComp.RecordFunnelEvent(NewFunnelEvent(FunnelCheckerCompose, FunnelStageInvoked))
	nilComp.RecordAuditedPreSend("im", "card", "user", connectorwire.SentOriginMain, proto.OutboundVoiceGateModeOff, nil, outboundvoice.AuditedRowMeta{})
	nilComp.RecordAuditedSettlement(context.Background(), "im", "", outboundvoice.AuditedRowMeta{}, connectorwire.SentOriginMain, "user", "ref_1", false, nil, nil, nil)

	var nilSink *LogAndFileSink
	nilSink.RecordFunnelEvent(NewFunnelEvent(FunnelCheckerCompose, FunnelStageInvoked), time.Now())

	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	comp := New(host)
	noSinkComp := &Component{}
	noSinkComp.RecordFunnelEvent(NewFunnelEvent(FunnelCheckerCompose, FunnelStageInvoked))

	const workers = 12
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			comp.RecordFunnelEvent(NewFunnelEvent(
				FunnelCheckerCompose, FunnelStageSkipped,
				WithFunnelEventID(outboundvoice.NewOutboundEventID()),
				WithFunnelReason(FunnelReasonModeOff),
				WithFunnelChannel("im"),
				WithFunnelOrigin("leader"),
			))
		}()
	}
	wg.Wait()
	if recs := funnelRecords(readTelemetryRecords(t, dir)); len(recs) != workers {
		t.Fatalf("concurrent funnel record count = %d, want %d", len(recs), workers)
	}
}

func TestOriginPropagationAcrossMessageSendPaths(t *testing.T) {
	// 1. BuildMessageSendAsyncRequest carries leader origin and defaults zero origin to main.
	leaderReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-1", "ix_1", "scope-1",
		"example-im", "ch_1", "", "Room", "Draft body", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "example:user",
		OriginFromSentKind(connectorwire.SentOriginLeader), outboundcompose.ModeEnforce,
		WithAsyncEventID("obe_0123456789abcdef0123456789abcdef"),
	)
	if leaderReq.Envelope().Origin() != visiblewrite.OriginLeader {
		t.Fatalf("BuildMessageSendAsyncRequest origin = %q, want leader", leaderReq.Envelope().Origin().String())
	}
	defaultReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-2", "ix_2", "scope-2",
		"example-im", "ch_1", "", "Room", "Draft body", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "example:user",
		OriginFromSentKind(""), outboundcompose.ModeEnforce,
	)
	if defaultReq.Envelope().Origin() != visiblewrite.OriginMain {
		t.Fatalf("empty origin defaulted to %q, want main", defaultReq.Envelope().Origin().String())
	}

	// 2. HookPrepareMessageSend forwards leader origin into PrepareRequest.
	src := &hookShadowSource{}
	prov := &hookShadowProvider{id: "p1"}
	src.set(prov)
	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	comp := New(host, WithHookProviders(src))

	comp.HookPrepareMessageSend(context.Background(), "im", "acct", "Draft body", "", "inform", nil, visiblewrite.PrivacyExternalShared, visiblewrite.OriginLeader)
	if prov.lastReq.Origin != outboundhookwire.OriginLeader {
		t.Fatalf("HookPrepareMessageSend origin = %q, want leader", prov.lastReq.Origin)
	}
}

func TestComposeOutcomeAndFunnelEventIDCorrelationAndHookPaths(t *testing.T) {
	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	src := &hookShadowSource{}
	comp := New(host, WithHookProviders(src))

	// 1. No provider in enforce -> skipped/no_provider for outbound_hook and compose, plus correlated ComposeOutcome.
	eidSkip := outboundvoice.NewOutboundEventID()
	reqSkip := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-skip", "ix_skip", "scope-skip",
		"im", "ch_1", "", "Team", "Please review the rollout checklist.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginLeader, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidSkip), WithAsyncIdentity("user"),
	)
	_ = comp.ComposeSync(context.Background(), reqSkip)

	// 2. Provider adopts candidate -> invoked + applied, correlated ComposeOutcome.
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{Text: "Please review the rollout checklist today.", Model: "m1"}})
	eidApply := outboundvoice.NewOutboundEventID()
	reqApply := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-apply", "ix_apply", "scope-apply",
		"im", "ch_1", "", "Team", "Please review the rollout checklist.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginLeader, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidApply), WithAsyncIdentity("user"),
	)
	frozen := comp.ComposeSync(context.Background(), reqApply)
	if !frozen.Composed() {
		t.Fatalf("expected composed result, got %+v", frozen)
	}

	// 3. Provider errors -> failed/provider_error.
	src.set(&hookShadowProvider{id: "p1", prepareErr: errors.New("boom")})
	eidFail := outboundvoice.NewOutboundEventID()
	reqFail := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-fail", "ix_fail", "scope-fail",
		"im", "ch_1", "", "Team", "Please review the rollout checklist.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginAPI, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidFail), WithAsyncIdentity("user"),
	)
	_ = comp.ComposeSync(context.Background(), reqFail)

	// 4. Audited fast-path pre-send + settlement -> fast_path_standing, visible_write invoked, platform_receipt without raw ref.
	eidFast := outboundvoice.NewOutboundEventID()
	meta := outboundvoice.NewAuditedRowMeta(eidFast, outboundvoice.CheckerStatusObservationsOnly, true, 1, []string{"BARE_NUMERIC_ID"})
	comp.RecordAuditedPreSend("im", "standing_authorization", "bot", connectorwire.SentOriginMain, proto.OutboundVoiceGateModeOff, nil, meta)
	comp.RecordAuditedSettlement(context.Background(), "im", "", meta, connectorwire.SentOriginMain, "bot", "secret_raw_msg_ref_12345", false, nil, nil, nil)

	raw, err := os.ReadFile(filepath.Join(dir, telemetryFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret_raw_msg_ref_12345") {
		t.Fatalf("raw message_ref leaked into JSONL: %s", string(raw))
	}

	recs := readTelemetryRecords(t, dir)
	hasRec := func(pred func(map[string]any) bool) bool {
		return slices.ContainsFunc(recs, pred)
	}
	// The legacy Core ComposeOutcome disk record was removed with the IM engine;
	// terminal funnel events are the correlation surface now.
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidSkip && r["checker"] == FunnelCheckerCompose && r["stage"] == FunnelStageSkipped && r["reason"] == FunnelReasonNoProvider
	}) {
		t.Fatalf("missing skipped/no_provider funnel record for %s", eidSkip)
	}
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidApply && r["checker"] == FunnelCheckerCompose && r["stage"] == FunnelStageApplied
	}) {
		t.Fatalf("missing applied funnel record for %s", eidApply)
	}
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidFail && r["checker"] == FunnelCheckerCompose && r["stage"] == FunnelStageFailed && r["reason"] == FunnelReasonProviderError
	}) {
		t.Fatalf("missing failed/provider_error funnel record for %s", eidFail)
	}
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidFast && r["checker"] == FunnelCheckerCompose && r["stage"] == FunnelStageSkipped && r["reason"] == FunnelReasonFastPathStanding
	}) {
		t.Fatalf("missing fast_path_standing funnel record for %s", eidFast)
	}
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidFast && r["checker"] == FunnelCheckerVisibleWrite && r["stage"] == FunnelStageInvoked && r["finding_count"] == float64(1)
	}) {
		t.Fatalf("missing visible_write invoked funnel record for %s", eidFast)
	}
	if !hasRec(func(r map[string]any) bool {
		return r["event"] == funnelEventName && r["event_id"] == eidFast && r["stage"] == FunnelStagePlatformReceipt && r["reason"] == FunnelReasonSent && r["has_message_ref"] == true
	}) {
		t.Fatalf("missing platform_receipt funnel record for %s", eidFast)
	}
}

func TestFunnelShadowInboxFastPathsAndRejections(t *testing.T) {
	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	src := &hookShadowSource{}
	comp := New(host, WithHookProviders(src))

	userOpt := []proto.SenderOption{{Key: "ext:user", Identity: "user"}}
	botOpt := []proto.SenderOption{{Key: "ext:bot", Identity: "bot"}}

	// Privacy blocked + mode_off in ShadowMessageSendWithHook.
	eidPriv := outboundvoice.NewOutboundEventID()
	comp.ShadowMessageSendWithHook(context.Background(), outboundcompose.ModeOff,
		"m1", "s1", "a1", "im", "ch_1", "", "Room", "Draft body", "", "inform",
		"user", userOpt, nil, "ext:user", true, nil, "", false, visiblewrite.OriginMain, eidPriv)

	// Bot identity skip in shadow mode.
	eidBot := outboundvoice.NewOutboundEventID()
	comp.ShadowMessageSendWithHook(context.Background(), outboundcompose.ModeShadow,
		"m1", "s1", "a2", "im", "ch_1", "", "Room", "Draft body", "", "inform",
		"bot", botOpt, nil, "ext:bot", false, nil, "", false, visiblewrite.OriginLeader, eidBot)

	// Self-chat skip in shadow mode.
	eidSelf := outboundvoice.NewOutboundEventID()
	comp.ShadowMessageSendWithHook(context.Background(), outboundcompose.ModeShadow,
		"m1", "s1", "a3", "im", "self", "", "Saved Messages", "Draft body", "", "inform",
		"user", userOpt, nil, "ext:user", false, nil, "", false, visiblewrite.OriginMain, eidSelf, "Owner")

	// ComposeInboxReply empty & eligible paths.
	eidInboxEmpty := outboundvoice.NewOutboundEventID()
	comp.ComposeInboxReply(context.Background(), InboxShadowSnapshot{eventID: eidInboxEmpty, source: "im"})
	eidInbox := outboundvoice.NewOutboundEventID()
	snap := NewInboxShadowSnapshot("item-9", "im", "", "Room", "", "m1", "s1", "", "", false, "thread-1", "", "", "", "", 1, "Please confirm tomorrow's release plan.", "").WithEventID(eidInbox)
	comp.ComposeInboxReply(context.Background(), snap)

	// Airlock rejected candidate (introduces unexpected fenced code block).
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{Text: "```go\nfmt.Println(1)\n```"}})
	eidRej := outboundvoice.NewOutboundEventID()
	reqRej := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-rej", "ix_rej", "scope-rej",
		"im", "ch_1", "", "Team", "Please confirm tomorrow's release plan.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidRej), WithAsyncIdentity("user"),
	)
	_ = comp.ComposeSync(context.Background(), reqRej)

	// Empty candidate.
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{Text: "   "}})
	eidEmpty := outboundvoice.NewOutboundEventID()
	reqEmpty := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-empty", "ix_empty", "scope-empty",
		"im", "ch_1", "", "Team", "Please confirm tomorrow's release plan.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidEmpty), WithAsyncIdentity("user"),
	)
	_ = comp.ComposeSync(context.Background(), reqEmpty)

	// Fast paths: composite_one_shot and agent_communication, plus owner_authored and error settlements.
	errRefused := errors.New("refused")
	errUnavail := errors.New("unavailable")
	eidComp := outboundvoice.NewOutboundEventID()
	compMeta := outboundvoice.NewAuditedRowMeta(eidComp, outboundvoice.CheckerStatusObservationsOnly, true, 0, nil)
	comp.RecordAuditedPreSend("im", outboundvoice.KindCompositeOneShot, "bot", connectorwire.SentOriginMain, proto.OutboundVoiceGateModeOff, nil, compMeta)
	comp.RecordAuditedSettlement(context.Background(), "im", "", compMeta, connectorwire.SentOriginMain, "bot", "ref-should-not-emit", false, errRefused, errRefused, errUnavail)

	eidDel := outboundvoice.NewOutboundEventID()
	delMeta := outboundvoice.NewAuditedRowMeta(eidDel, outboundvoice.CheckerStatusChecked, false, 0, nil)
	comp.RecordAuditedPreSend("im", "agent_communication", "user", connectorwire.SentOriginAPI, proto.OutboundVoiceGateModeOff, nil, delMeta)
	comp.RecordAuditedSettlement(context.Background(), "im", "", delMeta, connectorwire.SentOriginAPI, "user", "ref-should-not-emit", false, errUnavail, errRefused, errUnavail)

	eidTimeout := outboundvoice.NewOutboundEventID()
	timeoutMeta := outboundvoice.NewAuditedRowMeta(eidTimeout, outboundvoice.CheckerStatusChecked, false, 0, nil)
	comp.RecordAuditedSettlement(context.Background(), "im", "", timeoutMeta, connectorwire.SentOriginMain, "user", "ref-should-not-emit", false, context.DeadlineExceeded, errRefused, errUnavail)

	eidUnknownErr := outboundvoice.NewOutboundEventID()
	unknownErrMeta := outboundvoice.NewAuditedRowMeta(eidUnknownErr, outboundvoice.CheckerStatusChecked, false, 0, nil)
	comp.RecordAuditedSettlement(context.Background(), "im", "", unknownErrMeta, connectorwire.SentOriginMain, "user", "", false, errors.New("other transport error"), errRefused, errUnavail)

	eidOwner := outboundvoice.NewOutboundEventID()
	ownerMeta := outboundvoice.NewAuditedRowMeta(eidOwner, outboundvoice.CheckerStatusSkippedOwnerAuthored, false, 0, nil)
	comp.RecordAuditedPreSend("im", "user_direct", "user", connectorwire.SentOriginDesktop, proto.OutboundVoiceGateModeAdvisory, nil, ownerMeta)
	comp.RecordAuditedSettlement(context.Background(), "im", "", ownerMeta, connectorwire.SentOriginDesktop, "user", "ref-dup", true, nil, errRefused, errUnavail)

	recs := funnelRecords(readTelemetryRecords(t, dir))
	has := func(eventID, checker, stage, reason string) bool {
		return slices.ContainsFunc(recs, func(r map[string]any) bool {
			gotReason, _ := r["reason"].(string)
			return r["event_id"] == eventID && r["checker"] == checker && r["stage"] == stage && gotReason == reason
		})
	}
	for _, want := range [][4]string{
		{eidPriv, FunnelCheckerOutboundHook, FunnelStageSkipped, FunnelReasonPrivacyBlocked},
		{eidPriv, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonModeOff},
		{eidBot, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonBotIdentity},
		{eidSelf, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonSelfChat},
		{eidInboxEmpty, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonEmptyCandidate},
		{eidInbox, FunnelCheckerCompose, FunnelStageEligible, ""},
		{eidRej, FunnelCheckerCompose, FunnelStageFailed, FunnelReasonAirlockRejected},
		{eidEmpty, FunnelCheckerCompose, FunnelStageFailed, FunnelReasonEmptyCandidate},
		{eidComp, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonFastPathComposite},
		{eidComp, FunnelCheckerVoiceLint, FunnelStageSkipped, FunnelReasonFastPathComposite},
		{eidComp, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonRefused},
		{eidDel, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonFastPathDelegated},
		{eidDel, FunnelCheckerVoiceLint, FunnelStageSkipped, FunnelReasonFastPathDelegated},
		{eidDel, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonUnavailable},
		{eidTimeout, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonTimeout},
		{eidUnknownErr, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonUnknown},
		{eidOwner, FunnelCheckerVoiceLint, FunnelStageSkipped, FunnelReasonOwnerAuthored},
		{eidOwner, FunnelCheckerVisibleWrite, FunnelStageSkipped, FunnelReasonOwnerAuthored},
		{eidOwner, FunnelCheckerOutboundHook, FunnelStagePlatformReceipt, FunnelReasonAlreadyDelivered},
	} {
		if !has(want[0], want[1], want[2], want[3]) {
			t.Errorf("missing funnel record %v", want)
		}
	}
	for _, r := range recs {
		if r["stage"] == FunnelStageFailed {
			if _, ok := r["has_message_ref"]; ok {
				t.Errorf("failed settlement must omit has_message_ref: %+v", r)
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, telemetryFileName)); err != nil || strings.Contains(string(raw), "ref-should-not-emit") {
		t.Fatalf("failed settlement leaked raw message_ref or read failed: err=%v raw=%s", err, string(raw))
	}
}

type funnelBlockingHookProvider struct{ id string }

func (p funnelBlockingHookProvider) ID() string { return p.id }

func (p funnelBlockingHookProvider) Prepare(ctx context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	<-ctx.Done()
	return outboundhookwire.PrepareResult{}, ctx.Err()
}

func (p funnelBlockingHookProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

// countingBlockingHookProvider blocks Prepare until release is closed (or ctx
// ends), counting calls and returning a fixed result. It models a slow in-flight
// provider for dedup/in-flight orchestration tests.
type countingBlockingHookProvider struct {
	id      string
	calls   *atomic.Int32
	release <-chan struct{}
	res     outboundhookwire.PrepareResult
}

func (p *countingBlockingHookProvider) ID() string { return p.id }

func (p *countingBlockingHookProvider) Prepare(ctx context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	if p.calls != nil {
		p.calls.Add(1)
	}
	select {
	case <-p.release:
		return p.res, nil
	case <-ctx.Done():
		return outboundhookwire.PrepareResult{}, ctx.Err()
	}
}

func (p *countingBlockingHookProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

func TestFunnelHookTimeoutBudgetAndNilDispatcher(t *testing.T) {
	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	src := &hookShadowSource{}
	src.set(funnelBlockingHookProvider{id: "slow"})
	comp := New(host, WithHookProviders(src))
	comp.hook.prepareBudget = 20 * time.Millisecond
	comp.hook.enforceBudget = 20 * time.Millisecond

	// Outer context stays alive (ctx.Err() == nil); inner prepareCtx timeout must emit reason="timeout".
	eidShadow := outboundvoice.NewOutboundEventID()
	comp.HookPrepareMessageSend(context.Background(), "im", "", "Please review this update.", "", "inform", nil, visiblewrite.PrivacyExternalShared, visiblewrite.OriginLeader, eidShadow)

	eidEnforce := outboundvoice.NewOutboundEventID()
	req := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-to", "ix_to", "scope-to",
		"im", "ch_1", "", "Team", "Please review this update.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginLeader, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidEnforce), WithAsyncIdentity("user"),
	)
	_ = comp.ComposeSync(context.Background(), req)

	// Empty text with a live dispatcher emits skipped/empty_candidate.
	eidEmpty := outboundvoice.NewOutboundEventID()
	comp.HookPrepareMessageSend(context.Background(), "im", "", "   ", "", "inform", nil, visiblewrite.PrivacyExternalShared, visiblewrite.OriginMain, eidEmpty)

	// HookShadow with nil dispatcher emits skipped/no_provider (not empty_candidate).
	comp.hook = &HookShadow{}
	eidNilDisp := outboundvoice.NewOutboundEventID()
	comp.HookPrepareMessageSend(context.Background(), "im", "", "Please review this update.", "", "inform", nil, visiblewrite.PrivacyExternalShared, visiblewrite.OriginMain, eidNilDisp)

	recs := funnelRecords(readTelemetryRecords(t, dir))
	has := func(eventID, checker, stage, reason string) bool {
		return slices.ContainsFunc(recs, func(r map[string]any) bool {
			gotReason, _ := r["reason"].(string)
			return r["event_id"] == eventID && r["checker"] == checker && r["stage"] == stage && gotReason == reason
		})
	}
	for _, want := range [][4]string{
		{eidShadow, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonTimeout},
		{eidEnforce, FunnelCheckerOutboundHook, FunnelStageFailed, FunnelReasonTimeout},
		{eidEnforce, FunnelCheckerCompose, FunnelStageFailed, FunnelReasonTimeout},
		{eidEmpty, FunnelCheckerOutboundHook, FunnelStageSkipped, FunnelReasonEmptyCandidate},
		{eidNilDisp, FunnelCheckerOutboundHook, FunnelStageSkipped, FunnelReasonNoProvider},
	} {
		if !has(want[0], want[1], want[2], want[3]) {
			t.Errorf("missing funnel record %v in %+v", want, recs)
		}
	}
}

func TestFunnelEnforceIdentityAndIneligible(t *testing.T) {
	userPrep := []assistantwire.InboxOutboundOption{{
		Key: "ext:user", Connector: "ext", Identity: connectorwire.OutboundIdentityUser, ChatScope: connectorwire.OutboundChatScopeGroup,
	}}
	if got := ResolveMessageSendIdentity("bot", userPrep, "ext:user"); got != FunnelIdentityUser {
		t.Fatalf("ResolveMessageSendIdentity(bot override to user) = %q, want user", got)
	}
	if got := ResolveMessageSendIdentity("user", nil, "ext:bot"); got != FunnelIdentityBot {
		t.Fatalf("ResolveMessageSendIdentity(user with bot defaultSender) = %q, want bot", got)
	}

	dir := t.TempDir()
	host := newStubHost(t)
	host.telemetryDir = dir
	comp := New(host)

	resolved := ResolveMessageSendIdentity("bot", userPrep, "ext:user")
	eidVerbatim := outboundvoice.NewOutboundEventID()
	verbReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-v", "ix_v", "scope-v",
		"im", "ch_1", "", "Team", "Please review the rollout checklist.", "",
		visiblewrite.IntentPurpose{}, true, "", nil, "", false, "ext:user",
		visiblewrite.OriginLeader, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidVerbatim), WithAsyncIdentity(resolved),
	)
	if verbReq.Identity() != FunnelIdentityUser {
		t.Fatalf("verbReq.Identity() = %q, want user", verbReq.Identity())
	}
	if comp.CheckAsyncEligibility(verbReq) {
		t.Fatal("expected verbatim request to be ineligible")
	}

	eidEmpty := outboundvoice.NewOutboundEventID()
	emptyReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-e", "ix_e", "scope-e",
		"im", "ch_1", "", "Team", "   ", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidEmpty), WithAsyncIdentity(resolved),
	)
	if comp.CheckAsyncEligibility(emptyReq) {
		t.Fatal("expected empty draft request to be ineligible")
	}

	var nilComp *Component
	if nilComp.CheckAsyncEligibility(verbReq) {
		t.Fatal("nil Component must still evaluate CheckEligibility")
	}

	eidEligible := outboundvoice.NewOutboundEventID()
	okReq := BuildMessageSendAsyncRequest(
		"m1", "s1", "send-ok", "ix_ok", "scope-ok",
		"im", "ch_1", "", "Team", "Please review the rollout checklist.", "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidEligible), WithAsyncIdentity(resolved),
	)
	if !comp.CheckAsyncEligibility(okReq) {
		t.Fatal("expected normal draft request to be eligible")
	}

	recs := funnelRecords(readTelemetryRecords(t, dir))
	has := func(eventID, checker, stage, reason, identity, mode string) bool {
		return slices.ContainsFunc(recs, func(r map[string]any) bool {
			gotReason, _ := r["reason"].(string)
			gotID, _ := r["identity"].(string)
			gotMode, _ := r["mode"].(string)
			return r["event_id"] == eventID && r["checker"] == checker && r["stage"] == stage && gotReason == reason && gotID == identity && gotMode == mode
		})
	}
	if !has(eidVerbatim, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonUnknown, FunnelIdentityUser, FunnelModeEnforce) {
		t.Errorf("missing verbatim skipped record for %s in %+v", eidVerbatim, recs)
	}
	if !has(eidEmpty, FunnelCheckerCompose, FunnelStageSkipped, FunnelReasonEmptyCandidate, FunnelIdentityUser, FunnelModeEnforce) {
		t.Errorf("missing empty skipped record for %s in %+v", eidEmpty, recs)
	}
	if slices.ContainsFunc(recs, func(r map[string]any) bool { return r["event_id"] == eidEligible && r["stage"] == FunnelStageSkipped }) {
		t.Errorf("eligible request must not emit skipped record: %+v", recs)
	}
}

func TestFunnelHookGuardCodesZeroPIIAndFindingCount(t *testing.T) {
	dir := t.TempDir()
	logs := &hookShadowLogCapture{}
	host := newStubHost(t)
	src := &hookShadowSource{}
	comp := New(host, WithHookProviders(src), WithTelemetrySink(NewLogAndFileSink(dir, logs.logf)))

	draft := "Please review the rollout checklist."
	untrusted := []string{
		"ou_secret_adopt", "user:token_adopt",
		"ou_secret_guard", "user:token_guard",
		"ou_secret_len", "user:token_len",
	}

	// 1. Adopted candidate with untrusted provider GuardCodes: none may reach telemetry.
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{
		Text:       "Please review the rollout checklist today.",
		Model:      "m1",
		GuardCodes: []string{"ou_secret_adopt", "user:token_adopt"},
	}})
	eidAdopt := outboundvoice.NewOutboundEventID()
	resAdopt := comp.ComposeSync(context.Background(), BuildMessageSendAsyncRequest(
		"m1", "s1", "send-a", "ix_a", "scope-a",
		"im", "ch_1", "", "Team", draft, "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidAdopt), WithAsyncIdentity("user"),
	))
	if !resAdopt.Composed() {
		t.Fatalf("expected adopted candidate, got %+v", resAdopt)
	}

	// 2. Rejected candidate (unexpected fenced code block): only Core guard code is recorded.
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{
		Text:       "```go\nfmt.Println(1)\n```",
		GuardCodes: []string{"ou_secret_guard", "user:token_guard"},
	}})
	eidGuard := outboundvoice.NewOutboundEventID()
	_ = comp.ComposeSync(context.Background(), BuildMessageSendAsyncRequest(
		"m1", "s1", "send-g", "ix_g", "scope-g",
		"im", "ch_1", "", "Team", draft, "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidGuard), WithAsyncIdentity("user"),
	))

	// 3. Rejected candidate (length budget): Outcome.GuardCodes is empty, falls back to Core RejectCode only.
	src.set(&hookShadowProvider{id: "p1", prepareRes: outboundhookwire.PrepareResult{
		Text:       draft + " " + strings.Repeat("extra ", 400),
		GuardCodes: []string{"ou_secret_len", "user:token_len"},
	}})
	eidLen := outboundvoice.NewOutboundEventID()
	_ = comp.ComposeSync(context.Background(), BuildMessageSendAsyncRequest(
		"m1", "s1", "send-l", "ix_l", "scope-l",
		"im", "ch_1", "", "Team", draft, "",
		visiblewrite.IntentPurpose{}, false, "", nil, "", false, "ext:user",
		visiblewrite.OriginMain, outboundcompose.ModeEnforce,
		WithAsyncEventID(eidLen), WithAsyncIdentity("user"),
	))

	rawBytes, err := os.ReadFile(filepath.Join(dir, telemetryFileName))
	if err != nil {
		t.Fatal(err)
	}
	rawJSONL := string(rawBytes)
	rawLogs := logs.text()
	for _, secret := range untrusted {
		if strings.Contains(rawJSONL, secret) {
			t.Fatalf("untrusted provider guard code %q leaked into JSONL: %s", secret, rawJSONL)
		}
		if strings.Contains(rawLogs, secret) {
			t.Fatalf("untrusted provider guard code %q leaked into logs: %s", secret, rawLogs)
		}
	}

	recs := funnelRecords(readTelemetryRecords(t, dir))
	find := func(eventID, stage string) map[string]any {
		for _, r := range recs {
			if r["event_id"] == eventID && r["checker"] == FunnelCheckerCompose && r["stage"] == stage {
				return r
			}
		}
		return nil
	}
	if r := find(eidAdopt, FunnelStageApplied); r == nil || r["codes"] != nil || r["finding_count"] != nil {
		t.Fatalf("adopted compose event must have no untrusted codes/count: %+v", r)
	}
	if r := find(eidGuard, FunnelStageFailed); r == nil {
		t.Fatalf("missing guard-rejected record for %s", eidGuard)
	} else if codes, _ := r["codes"].([]any); len(codes) == 0 || r["finding_count"] != float64(len(codes)) {
		t.Fatalf("guard-rejected record codes/count mismatch: %+v", r)
	}
	if r := find(eidLen, FunnelStageFailed); r == nil {
		t.Fatalf("missing length-rejected record for %s", eidLen)
	} else {
		codes, _ := r["codes"].([]any)
		if len(codes) != 1 || codes[0] != "length_budget_exceeded" || r["finding_count"] != float64(1) {
			t.Fatalf("length-rejected record want [length_budget_exceeded] count=1, got %+v", r)
		}
	}

	// 4. WithFunnelFindings: dropped codes subtract from count, repeated/aggregated valid counts stay intact, nil codes preserve explicit count.
	dropped := NewFunnelEvent(FunnelCheckerVisibleWrite, FunnelStageInvoked, WithFunnelFindings(5, []string{"BAD CODE", "99999999"}))
	if dropped.FindingCount() != 0 || len(dropped.Codes()) != 0 {
		t.Fatalf("all-dropped findings = count %d codes %v, want 0/nil", dropped.FindingCount(), dropped.Codes())
	}
	deduped := NewFunnelEvent(FunnelCheckerVisibleWrite, FunnelStageInvoked, WithFunnelFindings(3, []string{"CODE_A", "CODE_A", "99999999"}))
	if deduped.FindingCount() != 2 || !slices.Equal(deduped.Codes(), []string{"CODE_A"}) {
		t.Fatalf("deduped findings = count %d codes %v, want 2/[CODE_A]", deduped.FindingCount(), deduped.Codes())
	}
	aggregated := NewFunnelEvent(FunnelCheckerVisibleWrite, FunnelStageInvoked, WithFunnelFindings(3, []string{"BARE_NUMERIC_ID", "RAW_INTERNAL_HANDLE"}))
	if aggregated.FindingCount() != 3 || !slices.Equal(aggregated.Codes(), []string{"BARE_NUMERIC_ID", "RAW_INTERNAL_HANDLE"}) {
		t.Fatalf("aggregated findings = count %d codes %v, want 3/[BARE_NUMERIC_ID RAW_INTERNAL_HANDLE]", aggregated.FindingCount(), aggregated.Codes())
	}
	explicit := NewFunnelEvent(FunnelCheckerVisibleWrite, FunnelStageInvoked, WithFunnelFindings(3, nil))
	if explicit.FindingCount() != 3 || len(explicit.Codes()) != 0 {
		t.Fatalf("explicit count findings = count %d codes %v, want 3/nil", explicit.FindingCount(), explicit.Codes())
	}
	neg := NewFunnelEvent(FunnelCheckerVisibleWrite, FunnelStageInvoked, WithFunnelFindings(-2, nil))
	if neg.FindingCount() != 0 {
		t.Fatalf("negative explicit count = %d, want 0", neg.FindingCount())
	}

	// 5. RecordAuditedPreSend preserves aggregated observation_count (3) across 2 unique codes in JSONL.
	eidObs := outboundvoice.NewOutboundEventID()
	obsMeta := outboundvoice.NewAuditedRowMeta(eidObs, outboundvoice.CheckerStatusObservationsOnly, true, 3, []string{"BARE_NUMERIC_ID", "RAW_INTERNAL_HANDLE"})
	comp.RecordAuditedPreSend("im", "card", "bot", connectorwire.SentOriginMain, proto.OutboundVoiceGateModeOff, nil, obsMeta)
	if !slices.ContainsFunc(funnelRecords(readTelemetryRecords(t, dir)), func(r map[string]any) bool {
		codes, _ := r["codes"].([]any)
		return r["event_id"] == eidObs && r["checker"] == FunnelCheckerVisibleWrite && r["stage"] == FunnelStageInvoked && r["finding_count"] == float64(3) && len(codes) == 2
	}) {
		t.Fatalf("expected visible_write/invoked with finding_count=3 and 2 unique codes for %s", eidObs)
	}
	// summarizeVoiceLintFindings preserves repeated valid codes while dropping invalid ones.
	lintCount, lintCodes := summarizeVoiceLintFindings(&proto.VoiceLintReport{
		HardBlocks: []proto.VoiceLintHardBlock{{Code: "CODE_A"}, {Code: "CODE_A"}},
		SoftHints:  []proto.VoiceLintSoftHint{{Code: "99999999"}},
	})
	if lintCount != 2 || !slices.Equal(lintCodes, []string{"CODE_A"}) {
		t.Fatalf("summarizeVoiceLintFindings = count %d codes %v, want 2/[CODE_A]", lintCount, lintCodes)
	}
}
