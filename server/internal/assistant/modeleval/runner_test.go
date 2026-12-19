package modeleval

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
)

// Run speaks the Messages API: the system prompt and the last tool marked for caching, the key in x-api-key, each tool
// call answered with the case's canned result under the call's id, and the calls returned in order once the model
// stops calling tools.
func TestRunPlaysACaseAgainstTheMessagesAPI(t *testing.T) {
	tools := Tools(t, filepath.Join("..", "..", "hub"))
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "k" {
			t.Errorf("request %s with key %q", r.URL.Path, r.Header.Get("x-api-key"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		n := len(bodies)
		mu.Unlock()
		if n == 1 {
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"reading"},{"type":"tool_use","id":"tu1","name":"agent_read","input":{"session_id":"s1"}}],
				"usage":{"input_tokens":10,"output_tokens":2}}`))
			return
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"done"}],"usage":{"input_tokens":12,"output_tokens":1}}`))
	}))
	defer srv.Close()

	calls, spent, err := Run(ai.Config{BaseURL: srv.URL, APIKey: "k", Model: "m"}, "the instructions", "the event", tools,
		map[string]string{"agent_read": `{"text":"canned"}`})
	if err != nil || len(calls) != 1 || calls[0].Tool != "agent_read" || calls[0].Args["session_id"] != "s1" {
		t.Fatalf("calls %+v, err %v", calls, err)
	}
	if spent.Calls != 2 || spent.Input != 22 || spent.Output != 3 {
		t.Fatalf("spent %+v", spent)
	}
	mu.Lock()
	defer mu.Unlock()
	first, _ := json.Marshal(bodies[0])
	var req struct {
		System []struct {
			Type, Text   string
			CacheControl struct{ Type string } `json:"cache_control"`
		}
		Tools []map[string]any
	}
	if err := json.Unmarshal(first, &req); err != nil || len(req.System) != 1 || req.System[0].Type != "text" ||
		req.System[0].Text != "the instructions" || req.System[0].CacheControl.Type != "ephemeral" {
		t.Fatalf("system %s", first)
	}
	last := req.Tools[len(req.Tools)-1]
	if last["name"] != "Bash" || last["cache_control"].(map[string]any)["type"] != "ephemeral" || len(req.Tools) != len(tools) {
		t.Fatalf("tools end with %v (%d of %d)", last, len(req.Tools), len(tools))
	}
	if _, marked := tools[len(tools)-1]["cache_control"]; marked {
		t.Fatal("Run marked the caller's tool list")
	}
	second, _ := json.Marshal(bodies[1]["messages"])
	var msgs []struct {
		Role    string
		Content json.RawMessage
	}
	if err := json.Unmarshal(second, &msgs); err != nil || len(msgs) != 3 || msgs[2].Role != "user" {
		t.Fatalf("messages %s", second)
	}
	var results []struct {
		Type    string
		ID      string `json:"tool_use_id"`
		Content string
	}
	if err := json.Unmarshal(msgs[2].Content, &results); err != nil || len(results) != 1 || results[0].Type != "tool_result" ||
		results[0].ID != "tu1" || results[0].Content != `{"text":"canned"}` {
		t.Fatalf("tool results %s", msgs[2].Content)
	}
}
