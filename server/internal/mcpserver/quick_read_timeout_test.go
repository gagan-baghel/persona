package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestQuickKBReadToolSetIsNarrow(t *testing.T) {
	for _, name := range []string{
		"kb_search", "kb_get", "kb_list", "kb_graph",
		"kb_agent_search", "kb_agent_read", "kb_folder_search", "kb_folder_read", "kb_history_status",
	} {
		if _, ok := quickKBReadTools[name]; !ok {
			t.Errorf("read-only KB tool %q is missing from the short-timeout set", name)
		}
	}
	for _, name := range []string{
		"ask_user", "task_review", "interaction_answer", "kb_update", "kb_relations",
		"kb_history_plan", "kb_history_resume", "kb_history_stop", "mail_send",
	} {
		if _, ok := quickKBReadTools[name]; ok {
			t.Errorf("long-running, human-interaction or write tool %q must not get the short timeout", name)
		}
	}
}

func TestWithToolCallTimeoutKeepsLongCallsAndEarlierParentDeadline(t *testing.T) {
	old := quickReadTimeout
	quickReadTimeout = time.Second
	t.Cleanup(func() { quickReadTimeout = old })

	for _, name := range []string{"ask_user", "task_review", "kb_update", "kb_relations", "mail_send"} {
		ctx, cancel, quick := withToolCallTimeout(context.Background(), name)
		deadline, ok := ctx.Deadline()
		cancel()
		if quick || !ok {
			t.Fatalf("%s: quick=%v deadline=%v", name, quick, ok)
		}
		if remaining := time.Until(deadline); remaining < CallTimeout-time.Minute {
			t.Fatalf("%s: remaining timeout %v, want the full CallTimeout", name, remaining)
		}
	}

	parent, parentCancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer parentCancel()
	ctx, cancel, quick := withToolCallTimeout(parent, "kb_search")
	defer cancel()
	if !quick {
		t.Fatal("kb_search did not use the quick path")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("kb_search has no deadline")
	}
	if remaining := time.Until(deadline); remaining > 100*time.Millisecond {
		t.Fatalf("parent's earlier deadline was not honored: %v remains", remaining)
	}
}

func TestBlockedKBSearchReturnsRetryableTimeoutPromptly(t *testing.T) {
	oldTimeout := quickReadTimeout
	oldDial := dialNode
	quickReadTimeout = 25 * time.Millisecond
	t.Cleanup(func() {
		quickReadTimeout = oldTimeout
		dialNode = oldDial
	})
	dialNode = func(ctx context.Context, _ any) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	start := time.Now()
	out, rpcErr := handle(context.Background(), "test", toolsCallRequest("kb_search"))
	elapsed := time.Since(start)
	if rpcErr != nil {
		t.Fatalf("tools/call RPC error: %v", rpcErr)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("blocked kb_search took %v, want the short timeout", elapsed)
	}
	text, isError := resultTextAndError(t, out)
	if !isError {
		t.Fatalf("timeout result is not marked as an error: %s", text)
	}
	for _, want := range []string{"timed out", "read-only", "Retrying is safe", "not the node-unreachable"} {
		if !strings.Contains(text, want) {
			t.Fatalf("timeout text %q lacks %q", text, want)
		}
	}
}

func TestHumanAndOrdinaryCallsOutliveTheKBShortTimeout(t *testing.T) {
	oldTimeout := quickReadTimeout
	oldDial := dialNode
	quickReadTimeout = 20 * time.Millisecond
	t.Cleanup(func() {
		quickReadTimeout = oldTimeout
		dialNode = oldDial
	})

	for _, name := range []string{"ask_user", "task_review", "kb_update", "kb_relations", "mail_send"} {
		t.Run(name, func(t *testing.T) {
			dialNode = func(ctx context.Context, _ any) ([]byte, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(70 * time.Millisecond):
					return json.Marshal(proto.TextResult("completed", false))
				}
			}
			out, rpcErr := handle(context.Background(), "test", toolsCallRequest(name))
			if rpcErr != nil {
				t.Fatalf("tools/call RPC error: %v", rpcErr)
			}
			text, isError := resultTextAndError(t, out)
			if isError || !strings.Contains(text, "completed") {
				t.Fatalf("%s was cut off by the KB timeout: error=%v text=%q", name, isError, text)
			}
		})
	}
}

func TestKBSearchUnreachableNodeDoesNotGetReadOnlyRetryText(t *testing.T) {
	oldDial := dialNode
	oldRedial := callRedialFor
	callRedialFor = 0
	t.Cleanup(func() {
		dialNode = oldDial
		callRedialFor = oldRedial
	})
	dialNode = func(context.Context, any) ([]byte, error) {
		return nil, nodeclient.ErrNoNode
	}

	out, rpcErr := handle(context.Background(), "test", toolsCallRequest("kb_search"))
	if rpcErr != nil {
		t.Fatalf("tools/call RPC error: %v", rpcErr)
	}
	text, isError := resultTextAndError(t, out)
	if !isError {
		t.Fatalf("unreachable-node result is not marked as an error: %s", text)
	}
	if !strings.Contains(text, "not reachable") {
		t.Fatalf("text %q does not identify an unreachable node", text)
	}
	if strings.Contains(text, "Retrying is safe") || strings.Contains(text, "read-only query timeout") {
		t.Fatalf("unreachable node was misreported as a read-only timeout: %q", text)
	}
}

func toolsCallRequest(name string) request {
	return request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"` + name + `","arguments":{}}`),
	}
}

func resultTextAndError(t *testing.T, out any) (string, bool) {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode tool result %s: %v", raw, err)
	}
	var text strings.Builder
	for _, part := range result.Content {
		text.WriteString(part.Text)
	}
	return text.String(), result.IsError
}
