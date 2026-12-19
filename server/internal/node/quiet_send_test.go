package node

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestQuietSendCrossesTheNodeSocket(t *testing.T) {
	h := newScriptHub(t, answerWith(proto.Resolution{}), notifyOK)
	h.direction = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		return assistantwire.QuietSendReply{
			Status:         assistantwire.QuietSendOK,
			Kept:           true,
			Deduplicated:   false,
			ConversationID: "conv-lead-1",
			QueuedCount:    1,
			ExpiresAt:      "2026-12-11T08:00:00Z",
		}, nil
	}
	rep, err := nodeclient.QuietSendNode(context.Background(), h.dial, assistantwire.QuietSendRequest{
		ConversationID: "conv-lead-1",
		Text:           "Completed audit; notes saved.",
		FromTitle:      "Terminal · audit",
		FromMachineID:  "box",
		FromSessionID:  "agent-1",
		IdempotencyKey: "audit-01",
	})
	if err != nil || rep.Status != assistantwire.QuietSendOK || !rep.Kept || rep.ConversationID != "conv-lead-1" || rep.QueuedCount != 1 {
		t.Fatalf("quiet send reply: %+v %v", rep, err)
	}
	h.mu.Lock()
	calls := append([]scriptDirectionCall(nil), h.directionCalls...)
	h.mu.Unlock()
	if len(calls) != 1 || calls[0].method != assistantwire.MethodConversationQuietSend {
		t.Fatalf("forwarded calls: %+v", calls)
	}
	var forwarded map[string]any
	if json.Unmarshal(calls[0].params, &forwarded) != nil ||
		forwarded["conversation_id"] != "conv-lead-1" ||
		forwarded["text"] != "Completed audit; notes saved." ||
		forwarded["from_title"] != "Terminal · audit" ||
		forwarded["from_machine_id"] != "box" ||
		forwarded["from_session_id"] != "agent-1" ||
		forwarded["idempotency_key"] != "audit-01" {
		t.Fatalf("forwarded quiet send input: %s", calls[0].params)
	}
}

func TestQuietSendSocketReportsOldNodeAndManagerFailure(t *testing.T) {
	old := newScriptHub(t, answerWith(proto.Resolution{}), notifyOK)
	rep, err := nodeclient.QuietSendNode(context.Background(), old.dial, assistantwire.QuietSendRequest{
		ConversationID: "conv-lead-1",
		Text:           "hello",
	})
	if err != nil || rep.Status != assistantwire.QuietSendUnavailable || rep.Reason != "unknown kind" {
		t.Fatalf("old manager reply: %+v %v", rep, err)
	}

	failed := newScriptHub(t, answerWith(proto.Resolution{}), notifyOK)
	failed.direction = func(context.Context, string, json.RawMessage) (any, error) { return nil, errors.New("manager offline") }
	rep, err = nodeclient.QuietSendNode(context.Background(), failed.dial, assistantwire.QuietSendRequest{
		ConversationID: "conv-lead-1",
		Text:           "hello",
	})
	if err != nil || rep.Status != assistantwire.QuietSendUnavailable || !strings.Contains(rep.Reason, "manager offline") {
		t.Fatalf("manager failure reply: %+v %v", rep, err)
	}
}
