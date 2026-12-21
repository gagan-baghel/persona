package startops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/startfailure"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestExecutionDecisionMatrix(t *testing.T) {
	for _, tc := range []struct {
		code   string
		unsent decision
	}{
		{devicewire.CodeDeadline, retry},
		{devicewire.CodeNodeClosed, retry},
		{proto.CodeAgyPoolFull, retry},
		{proto.TurnErrorRateLimited, retry},
		{proto.CodeAgyColdStartTimeout, retry},
		{proto.CodeNodeOutdated, correct},
		{proto.CodeLauncherMissing, correct},
		{proto.CodeCodexInvalidConfigModel, correct},
		{startfailure.DirectoryMissing, correct},
		{proto.TurnErrorUsageLimit, wait},
		{"engine_missing", wait},
		{proto.CodeAgyStartTimeout, wait},
		{"future_code", stop},
	} {
		f := startfailure.Classify(startfailure.Observe(&rpc.Error{Code: tc.code, Message: "HTTP 429"}, nil, ""))
		for d, want := range map[Delivery]decision{
			NotSent(): tc.unsent, Accepted(): observe, MayHaveExecuted(): query, SiteRetained(): retain, Terminal(): replay,
		} {
			if got := decide(d, f); got != want {
				t.Errorf("%s delivery %v: got %v, want %v", tc.code, d, got, want)
			}
		}
	}
	if decide(Delivery{}, startfailure.Fact{}) != query {
		t.Fatal("missing delivery evidence must stay in doubt")
	}
}

func dispatchError(ctx context.Context, err error) Outcome {
	ctx, attempt := Track(ctx, nil)
	got := Dispatch(ctx, nil, false, func() error { return err })
	return attempt.EncodeResult(i18n.En, nil, 0, got)
}

func TestStartReceiptAfterDispatch(t *testing.T) {
	const op = "22222222-2222-4222-8222-222222222222"
	none := json.RawMessage(`{"delivered":"none","retryable":true}`)
	for _, tc := range []struct {
		name string
		err  error
		want decision
	}{
		{"offline", apierr.ErrOffline, retry},
		{"expired before write", rpc.NotSent(context.DeadlineExceeded), retry},
		{"closed before write", rpc.NotSent(rpc.ErrClosed), retry},
		{"preparation deadline", &rpc.Error{Code: devicewire.CodeDeadline, Data: none}, retry},
		{"temporarily busy", &rpc.Error{Code: proto.CodeAgyPoolFull, Data: none}, retry},
		{"unrecognized", &rpc.Error{Code: "future_code", Message: "HTTP 429", Data: none}, stop},
		{"configuration", &rpc.Error{Code: proto.CodeLauncherMissing, Data: none}, correct},
		{"limit", &rpc.Error{Code: proto.TurnErrorUsageLimit, Data: none}, wait},
		{"shell question", &rpc.Error{Code: proto.CodeShellWaiting, Data: none}, retain},
		{"stalled", &rpc.Error{Code: proto.CodeAgentStartStalled, Data: none}, retain},
		{"accepted", &rpc.Error{Code: devicewire.CodeDeadline, Data: json.RawMessage(`{"delivered":"yes","retryable":true}`)}, observe},
		{"dropped", rpc.ErrDropped, query},
		{"canceled", context.Canceled, query},
		{"timed out", context.DeadlineExceeded, query},
		{"truncated reply", io.ErrUnexpectedEOF, query},
		{"transport code", &rpc.Error{Code: devicewire.CodeNodeClosed, Data: none}, query},
		{"uncertain site", &rpc.Error{Code: proto.CodeAgentStartStalled, Data: json.RawMessage(`{"delivered":"unknown"}`)}, query},
		{"dispatched agy", &rpc.Error{Code: proto.CodeAgyStartTimeout, Data: none}, query},
		{"unknown receipt", &rpc.Error{Code: proto.CodeStartOutcomeUnknown, Data: none}, query},
		{"lost reply", &rpc.Error{Code: proto.TurnErrorRateLimited, Message: "try again"}, query},
		{"explicit unknown", &rpc.Error{Code: devicewire.CodeNodeReconnecting, Data: json.RawMessage(`{"delivered":"unknown","retryable":true}`)}, query},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, d := NewMemStore(nil, 64), New()
			var sends, lookups atomic.Int32
			run := func(ctx context.Context) Outcome {
				ctx, attempt := Track(ctx, st)
				if err := BindTarget(ctx, op, "m1"); err != nil {
					t.Error(err)
				}
				err := Dispatch(ctx, map[string]any{"config_dir": "legacy"}, true, func() error {
					sends.Add(1)
					return tc.err
				})
				return attempt.EncodeResult(i18n.En, nil, 0, err)
			}
			reconcile := func(context.Context, wireids.MachineID) (Outcome, bool) {
				lookups.Add(1)
				return Outcome{}, false
			}
			if got := dispatchDecision(tc.err); got != tc.want {
				t.Fatalf("decision %v, want %v", got, tc.want)
			}
			for range 2 {
				out, err := d.Do(t.Context(), st, i18n.En, op, "caller", "digest", time.Second, run, reconcile)
				var body struct {
					Retryable bool
					Delivered string
				}
				if err != nil || json.Unmarshal(out.body, &body) != nil || body.Retryable != (tc.want == retry) {
					t.Fatalf("outcome %s, err %v", out.body, err)
				}
				if tc.want == observe && body.Delivered != "yes" || tc.want == query && body.Delivered != "unknown" {
					t.Fatalf("delivery evidence lost: %s", out.body)
				}
			}
			row, err := st.AssistantStartOp(t.Context(), op)
			if err != nil {
				t.Fatal(err)
			}
			switch tc.want {
			case retry:
				if row != nil || sends.Load() != 2 || lookups.Load() != 0 {
					t.Fatal("each explicit retry should get one attempt")
				}
			case observe, query:
				if row == nil || row.State != db.AssistantStartOpUnknown || sends.Load() != 1 || lookups.Load() != 1 {
					t.Fatal("expected one dispatch and one receipt query")
				}
			default:
				if row == nil || row.State != db.AssistantStartOpFailed || sends.Load() != 1 || lookups.Load() != 0 {
					t.Fatal("the original refusal should replay")
				}
			}
		})
	}
}

func TestImplicitProfileCorrectionOnlyOnce(t *testing.T) {
	outdated := &rpc.Error{Code: proto.CodeNodeOutdated}
	for _, tc := range []struct {
		name     string
		implicit bool
		err      error
		calls    int
	}{
		{"old node", true, outdated, 2},
		{"legacy", true, errors.New(assistantwire.ConfigDirClaudeOnly), 2},
		{"explicit", false, outdated, 1},
		{"explicit legacy", false, errors.New(assistantwire.ConfigDirClaudeOnly), 1},
		{"diagnostic", true, fmt.Errorf("diagnostic: %s", assistantwire.ConfigDirClaudeOnly), 1},
		{"late error", true, errors.Join(outdated, rpc.ErrDropped), 1},
		{"timeout", true, errors.Join(outdated, context.DeadlineExceeded), 1},
		{"accepted", true, &rpc.Error{Code: proto.CodeNodeOutdated, Data: json.RawMessage(`{"delivered":"yes"}`)}, 1},
		{"uncertain", true, &rpc.Error{Code: proto.CodeNodeOutdated, Data: json.RawMessage(`{"delivered":"unknown"}`)}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"config_dir": "legacy", "permission_mode": "plan", "op_id": "same", "launcher": "selected", "model": "selected", "service_tier": "fast"}
			want := maps.Clone(params)
			calls := 0
			err := Dispatch(t.Context(), params, tc.implicit, func() error {
				calls++
				if calls == 2 {
					delete(want, "config_dir")
				}
				if !maps.Equal(params, want) {
					t.Errorf("unexpected params: %v", params)
				}
				return tc.err
			})
			if calls != tc.calls || err != tc.err || !maps.Equal(params, want) {
				t.Fatalf("calls %d, err %v, params %v", calls, err, params)
			}
		})
	}
}

func TestStartReceiptUsesTheDispatchBoundary(t *testing.T) {
	ctx, a := Track(t.Context(), nil)
	if out := a.EncodeResult(i18n.En, nil, 0, apierr.ErrOffline); out.disposition != dispositionRetryable {
		t.Fatal("an offline preparation did not release the receipt")
	}
	if err := Dispatch(ctx, nil, false, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if out := a.EncodeResult(i18n.En, nil, 0, apierr.ErrOffline); out.disposition != dispositionUnknown {
		t.Fatal("a local error after a successful call reopened the receipt")
	}
	refusal := &rpc.Error{Code: proto.CodeAgyPoolFull, Data: json.RawMessage(`{"delivered":"none","retryable":false}`)}
	if out := dispatchError(t.Context(), refusal); out.disposition != dispositionFailed {
		t.Fatal("a temporary failure overrode the peer's retry veto")
	}
}

func TestProfileCorrectionKeepsTheLastDelivery(t *testing.T) {
	ctx, a := Track(t.Context(), nil)
	calls := 0
	err := Dispatch(ctx, map[string]any{"config_dir": "legacy"}, true, func() error {
		calls++
		if calls == 1 {
			return &rpc.Error{Code: proto.CodeNodeOutdated}
		}
		return rpc.ErrDropped
	})
	if out := a.EncodeResult(i18n.En, nil, 0, err); calls != 2 || out.disposition != dispositionUnknown {
		t.Fatalf("calls=%d, outcome=%s", calls, out.body)
	}
}
