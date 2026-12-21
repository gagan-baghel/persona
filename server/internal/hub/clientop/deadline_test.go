package clientop

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

type wrappedDeadlineNone struct {
	rpc   *rpc.Error
	cause error
}

func (e wrappedDeadlineNone) Error() string   { return e.rpc.Message }
func (e wrappedDeadlineNone) Unwrap() []error { return []error{e.rpc, e.cause} }

func TestDeadlineDeliveredNone(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"bare deadline", &rpc.Error{Code: devicewire.CodeDeadline, Message: "deadline"}, false},
		{"unknown deadline", &rpc.Error{Code: devicewire.CodeDeadline, Message: "deadline", Data: json.RawMessage(`{"delivered":"unknown"}`)}, false},
		{"delivered none retryable", &rpc.Error{Code: devicewire.CodeDeadline, Message: "prep", Data: json.RawMessage(`{"delivered":"none","retryable":true,"stage":"preparation_timeout"}`)}, true},
		{"delivered none canceled", &rpc.Error{Code: devicewire.CodeDeadline, Message: "canceled", Data: json.RawMessage(`{"delivered":"none","retryable":false}`)}, true},
		{"wrapped deadline none", wrappedDeadlineNone{
			rpc:   &rpc.Error{Code: devicewire.CodeDeadline, Message: "prep", Data: json.RawMessage(`{"delivered":"none","retryable":true}`)},
			cause: context.DeadlineExceeded,
		}, true},
		{"other code delivered none", &rpc.Error{Code: "input_draft", Message: "draft", Data: json.RawMessage(`{"delivered":"none"}`)}, false},
	}
	for _, tc := range cases {
		if got := DeadlineDeliveredNone(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestClassifyHeldStartNodeErr(t *testing.T) {
	reason := func(body []byte) string { return string(body) }
	cases := []struct {
		name           string
		err            error
		offline        bool
		managerOffline bool
		want           string
	}{
		{"nil", nil, false, false, devicewire.ReplayOutcomeUnclear},
		{"offline", fmt.Errorf("away"), true, false, devicewire.ReplayOutcomeNotSent},
		{"manager offline", fmt.Errorf("mgr away"), false, true, devicewire.ReplayOutcomeUnclear},
		{"rpc dropped", rpc.ErrDropped, false, false, devicewire.ReplayOutcomeUnclear},
		{"bare deadline exceeded", context.DeadlineExceeded, false, false, devicewire.ReplayOutcomeUnclear},
		{"bare canceled", context.Canceled, false, false, devicewire.ReplayOutcomeUnclear},
		{"bare CodeDeadline", &rpc.Error{Code: devicewire.CodeDeadline, Message: "late"}, false, false, devicewire.ReplayOutcomeUnclear},
		{"CodeDeadline delivered unknown", &rpc.Error{Code: devicewire.CodeDeadline, Message: "late", Data: json.RawMessage(`{"delivered":"unknown","retryable":true}`)}, false, false, devicewire.ReplayOutcomeUnclear},
		{"CodeDeadline delivered none retryable", &rpc.Error{Code: devicewire.CodeDeadline, Message: "prep", Data: json.RawMessage(`{"delivered":"none","retryable":true,"stage":"preparation_timeout"}`)}, false, false, devicewire.ReplayOutcomeNotSent},
		{"wrapped CodeDeadline delivered none retryable", wrappedDeadlineNone{
			rpc:   &rpc.Error{Code: devicewire.CodeDeadline, Message: "prep", Data: json.RawMessage(`{"delivered":"none","retryable":true,"stage":"preparation_timeout"}`)},
			cause: context.DeadlineExceeded,
		}, false, false, devicewire.ReplayOutcomeNotSent},
		{"CodeDeadline delivered none not retryable", &rpc.Error{Code: devicewire.CodeDeadline, Message: "context canceled", Data: json.RawMessage(`{"delivered":"none","retryable":false}`)}, false, false, devicewire.ReplayOutcomeRefused},
		{"node closed", &rpc.Error{Code: devicewire.CodeNodeClosed, Message: "closed"}, false, false, devicewire.ReplayOutcomeUnclear},
		{"ordinary refusal", &rpc.Error{Code: "launcher_missing", Message: "missing", Data: json.RawMessage(`{"delivered":"none"}`)}, false, false, devicewire.ReplayOutcomeRefused},
	}
	for _, tc := range cases {
		got := ClassifyHeldStartNodeErr(tc.err, nil, tc.offline, tc.managerOffline, reason)
		if got.Outcome != tc.want {
			t.Errorf("%s: outcome = %q, want %q", tc.name, got.Outcome, tc.want)
		}
	}
}
