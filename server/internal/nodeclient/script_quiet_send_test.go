package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestQuietSendNodeWireAndValidation(t *testing.T) {
	var seen Request
	calls := 0
	dial := func(_ context.Context, req any) ([]byte, error) {
		calls++
		seen = req.(Request)
		return []byte(`{"status":"ok","kept":true,"deduplicated":false,"conversation_id":"conv-1","queued_count":2,"expires_at":"2026-12-11T00:00:00Z"}`), nil
	}
	rep, err := QuietSendNode(context.Background(), dial, assistantwire.QuietSendRequest{
		ConversationID: "conv-1",
		Text:           "Done.",
		FromTitle:      "CLI",
		FromMachineID:  "m1",
		FromSessionID:  "s1",
		IdempotencyKey: "k1",
	})
	if err != nil || calls != 1 {
		t.Fatalf("QuietSendNode: rep=%+v err=%v calls=%d", rep, err, calls)
	}
	if seen.Kind != assistantwire.MethodConversationQuietSend {
		t.Fatalf("kind = %q, want %q", seen.Kind, assistantwire.MethodConversationQuietSend)
	}
	if !rep.Kept || rep.ConversationID != "conv-1" || rep.QueuedCount != 2 || rep.ExpiresAt != "2026-12-11T00:00:00Z" {
		t.Fatalf("unexpected reply: %+v", rep)
	}
	var payload map[string]any
	if err := json.Unmarshal(seen.Input, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["conversation_id"] != "conv-1" || payload["text"] != "Done." || payload["idempotency_key"] != "k1" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestQuietSendNodeOldNodeAndMalformedReplies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reply    string
		dialErr  error
		wantErr  bool
		wantStat assistantwire.QuietSendStatus
	}{
		{name: "old node", reply: `{"error":"unknown kind"}`, wantStat: assistantwire.QuietSendUnavailable},
		{name: "invalid", reply: `{"status":"invalid","code":"invalid_params","error":"empty"}`, wantStat: assistantwire.QuietSendInvalid},
		{name: "failed", reply: `{"status":"failed","code":"side_chat_readonly","error":"readonly"}`, wantStat: assistantwire.QuietSendFailed},
		{name: "ok missing kept", reply: `{"status":"ok","conversation_id":"conv-1"}`, wantErr: true},
		{name: "unknown status", reply: `{"status":"weird"}`, wantErr: true},
		{name: "bad json", reply: `{not json`, wantErr: true},
		{name: "dial error no retry", dialErr: errors.New("broken pipe"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			dial := func(context.Context, any) ([]byte, error) {
				calls++
				if tc.dialErr != nil {
					return nil, tc.dialErr
				}
				return []byte(tc.reply), nil
			}
			rep, err := QuietSendNode(context.Background(), dial, assistantwire.QuietSendRequest{ConversationID: "conv-1", Text: "hi"})
			if calls != 1 {
				t.Fatalf("dial calls = %d, want 1 (never retry automatically)", calls)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", rep)
				}
				return
			}
			if err != nil || rep.Status != tc.wantStat {
				t.Fatalf("got rep=%+v err=%v, want status %q", rep, err, tc.wantStat)
			}
		})
	}
	if !strings.Contains(assistantwire.MethodConversationQuietSend, "quiet_send") {
		t.Fatal("unexpected kind constant")
	}
}
