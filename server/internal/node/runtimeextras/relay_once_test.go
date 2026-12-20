package runtimeextras

import (
	"context"
	"testing"
)

func TestApplyRuntimeSendIDsKeepsOnceIDSeparateFromClientMsgID(t *testing.T) {
	t.Run("relay once_id never populates client_msg_id", func(t *testing.T) {
		ctx := WithOnceID(context.Background(), "relay-abc123")
		params := map[string]any{"session_id": "agy-1", "text": "digest"}
		ApplyRuntimeSendIDs(ctx, params, "")
		if got := params["once_id"]; got != "relay-abc123" {
			t.Fatalf("once_id = %v, want relay-abc123", got)
		}
		if _, exists := params["client_msg_id"]; exists {
			t.Fatalf("once_id leaked into client_msg_id: %+v", params)
		}
	})

	t.Run("owner client_msg_id forwarded without once_id", func(t *testing.T) {
		params := map[string]any{"session_id": "agy-1", "text": "hello"}
		ApplyRuntimeSendIDs(context.Background(), params, "client-1")
		if got := params["client_msg_id"]; got != "client-1" {
			t.Fatalf("client_msg_id = %v, want client-1", got)
		}
		if _, exists := params["once_id"]; exists {
			t.Fatalf("unexpected once_id: %+v", params)
		}
	})

	t.Run("empty ids omit both fields", func(t *testing.T) {
		ctx := WithOnceID(context.Background(), "")
		params := map[string]any{"session_id": "agy-1"}
		ApplyRuntimeSendIDs(ctx, params, "")
		if _, ok := params["once_id"]; ok {
			t.Fatalf("empty once_id set on params: %+v", params)
		}
		if _, ok := params["client_msg_id"]; ok {
			t.Fatalf("empty client_msg_id set on params: %+v", params)
		}
	})
}

func TestResolveAssistantDedupKey(t *testing.T) {
	if got := ResolveAssistantDedupKey("s1", "relay-1", "client-1"); got != "s1\x00relay-1" {
		t.Fatalf("ResolveAssistantDedupKey(s1, once, client) = %q, want s1's relay-1", got)
	}
	if got := ResolveAssistantDedupKey("s1", "", "client-1"); got != "s1\x00client-1" {
		t.Fatalf("ResolveAssistantDedupKey(s1, '', client) = %q, want s1's client-1", got)
	}
	if a, b := ResolveAssistantDedupKey("s1", "relay-1", ""), ResolveAssistantDedupKey("s2", "relay-1", ""); a == b {
		t.Fatalf("the same once_id to two conversations shares the key %q: the second one's message would not go in", a)
	}
	if got := ResolveAssistantDedupKey("s1", "", ""); got != "" {
		t.Fatalf("ResolveAssistantDedupKey(s1, '', '') = %q, want empty", got)
	}
}
