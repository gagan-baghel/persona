package callerror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestStartNotSent(t *testing.T) {
	legacy := assistantwire.ConfigDirClaudeOnly
	for _, err := range []error{
		rpc.NotSent(context.DeadlineExceeded), rpc.NotSent(rpc.ErrClosed), rpc.ErrNotWritten,
		&rpc.Error{Code: devicewire.CodeNodeReconnecting},
		&rpc.Error{Code: devicewire.CodeDeadline, Message: context.DeadlineExceeded.Error(), Data: json.RawMessage(`{"delivered":"none"}`)},
		&rpc.Error{Code: proto.CodeNodeOutdated}, fmt.Errorf("send: %w", &rpc.Error{Message: legacy}),
	} {
		if !StartNotSent(err) {
			t.Errorf("lost pre-dispatch refusal: %v", err)
		}
	}

	refusal := &rpc.Error{Code: proto.CodeNodeOutdated}
	for _, err := range []error{
		nil, rpc.ErrDropped, rpc.ErrClosed, io.ErrUnexpectedEOF, context.Canceled, context.DeadlineExceeded,
		errors.Join(refusal, context.Canceled), errors.Join(refusal, rpc.ErrDropped), errors.Join(refusal, io.EOF),
		errors.New("runtime log: " + legacy), &rpc.Error{Code: "future_error", Message: legacy},
		&rpc.Error{Code: proto.CodeLauncherMissing}, &rpc.Error{Code: assistantwire.CodeAssistantStartFailed},
		&rpc.Error{Code: "delivery_unknown", Data: json.RawMessage(`{"delivered":"none"}`)},
	} {
		if StartNotSent(err) {
			t.Errorf("missing proof of non-execution: %+v", err)
		}
	}
	for _, data := range []string{`{`, `{"delivered":null}`, `{"delivered":"later"}`, `{"delivered":"unknown"}`, `{"delivered":"yes"}`} {
		err := &rpc.Error{Code: proto.CodeNodeOutdated, Data: json.RawMessage(data)}
		if StartNotSent(err) || StartNotSent(rpc.NotSent(err)) {
			t.Errorf("conflicting or malformed evidence: %s", data)
		}
	}
}
