package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAnswerLocalAssistantReservesTerminalOutputForHub(t *testing.T) {
	result, err := AnswerLocalAssistant(t.Context(), func(context.Context, string, json.RawMessage) (any, error) {
		t.Fatal("local terminal output request reached the assistant")
		return nil, nil
	}, devicewire.MethodTerminalOutput, json.RawMessage(`{}`))
	var refusal *rpc.Error
	if result != nil || !errors.As(err, &refusal) || refusal.Code != "forbidden" {
		t.Fatalf("local terminal output returned %s, %v, want forbidden", result, err)
	}
}
