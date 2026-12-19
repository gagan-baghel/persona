package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func captureLogs(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var logs []string
	old := logf
	logf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	t.Cleanup(func() { logf = old })
	return &logs
}

func TestJSONMaxNoThinkingWireFormat(t *testing.T) {
	t.Run("messages sends thinking disabled and preserves it across retry", func(t *testing.T) {
		var bodies []map[string]any
		calls := 0
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			bodies = append(bodies, body)
			calls++
			w.Header().Set("Content-Type", "application/json")
			if calls == 1 {
				fmt.Fprint(w, `{"model":"m-test","content":[{"type":"text","text":"{\"ok\":"}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":100}}`)
				return
			}
			fmt.Fprint(w, `{"model":"m-test","content":[{"type":"text","text":"{\"ok\":true}"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":12}}`)
		}))
		defer s.Close()

		c := New(Config{API: "messages", BaseURL: s.URL, APIKey: "example-key", Model: "m-test"})
		var out struct {
			OK bool `json:"ok"`
		}
		if err := c.JSONMaxNoThinking(context.Background(), "sys", "usr", 100, &out); err != nil {
			t.Fatalf("JSONMaxNoThinking: %v", err)
		}
		if !out.OK {
			t.Fatalf("expected ok=true")
		}
		if len(bodies) != 2 {
			t.Fatalf("expected 2 attempts, got %d", len(bodies))
		}
		for i, b := range bodies {
			thinking, _ := b["thinking"].(map[string]any)
			if thinking == nil || thinking["type"] != "disabled" {
				t.Fatalf("attempt %d: thinking = %#v, want {type: disabled}", i+1, b["thinking"])
			}
		}
		if bodies[0]["max_tokens"] != float64(100) || bodies[1]["max_tokens"] != float64(200) {
			t.Fatalf("max_tokens progression = (%v, %v), want (100, 200)", bodies[0]["max_tokens"], bodies[1]["max_tokens"])
		}
	})

	t.Run("chat completions sends reasoning_effort none", func(t *testing.T) {
		var body map[string]any
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&body)
			fmt.Fprint(w, "data: {\"model\":\"m-chat\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"{\\\"ok\\\":true}\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		defer s.Close()

		c := New(Config{API: "chat", BaseURL: s.URL, APIKey: "example-key", Model: "m-chat"})
		var out struct {
			OK bool `json:"ok"`
		}
		if err := c.JSONMaxNoThinking(context.Background(), "sys", "usr", 500, &out); err != nil {
			t.Fatalf("JSONMaxNoThinking: %v", err)
		}
		if body["reasoning_effort"] != "none" {
			t.Fatalf("reasoning_effort = %#v, want none", body["reasoning_effort"])
		}
	})
}

func TestTruncationLogBreakdownAndNoContentLeak(t *testing.T) {
	const (
		secretThink  = "SECRET_THINKING_PAYLOAD_XYZ"
		secretAnswer = "SECRET_ANSWER_PAYLOAD_ABC"
		secretPrompt = "SECRET_USER_PROMPT_999"
	)

	t.Run("messages stream estimates from block runes without logging content", func(t *testing.T) {
		logs := captureLogs(t)
		thinkingChunk := strings.Repeat(secretThink, 10) // 270 runes
		answerChunk := secretAnswer                      // 25 runes (plus 5 chars = 30 runes)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m-think\",\"usage\":{\"input_tokens\":100}}}\n\n")
			fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n")
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":%q}}\n\n", thinkingChunk)
			fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", "{\""+answerChunk+"\":1")
			fmt.Fprintf(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":1000}}\n\n")
			fmt.Fprintf(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		defer s.Close()

		c := New(Config{API: "messages", BaseURL: s.URL, APIKey: "example-key", Model: "m-think"})
		reply, err := c.Chat(context.Background(), Request{System: secretPrompt, Messages: []Message{{Role: RoleUser, Content: secretPrompt}}, MaxTokens: 1000})
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if !reply.Truncated {
			t.Fatalf("expected Truncated=true")
		}
		joined := strings.Join(*logs, "\n")
		for _, want := range []string{
			"ai: reply truncated",
			"api=messages",
			"model=m-think",
			"max_tokens=1000",
			"output_tokens=1000",
			"thinking_tokens=900",
			"answer_tokens=100",
			"breakdown=blocks",
			"disable_thinking=false",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("log %q missing %q", joined, want)
			}
		}
		for _, secret := range []string{secretThink, secretAnswer, secretPrompt} {
			if strings.Contains(joined, secret) {
				t.Errorf("log leaked content %q: %s", secret, joined)
			}
		}
	})

	t.Run("messages whole prefers provider reasoning_tokens usage", func(t *testing.T) {
		logs := captureLogs(t)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"model":"m-whole","content":[{"type":"thinking","thinking":%q},{"type":"text","text":%q}],"stop_reason":"max_tokens","usage":{"input_tokens":50,"output_tokens":1200,"reasoning_tokens":1050}}`, secretThink, secretAnswer)
		}))
		defer s.Close()

		c := New(Config{API: "messages", BaseURL: s.URL, APIKey: "example-key", Model: "m-whole"})
		if _, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: secretPrompt}}, MaxTokens: 1200}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		joined := strings.Join(*logs, "\n")
		for _, want := range []string{"output_tokens=1200", "thinking_tokens=1050", "answer_tokens=150", "breakdown=usage"} {
			if !strings.Contains(joined, want) {
				t.Errorf("log %q missing %q", joined, want)
			}
		}
		for _, secret := range []string{secretThink, secretAnswer, secretPrompt} {
			if strings.Contains(joined, secret) {
				t.Errorf("log leaked content %q", secret)
			}
		}
	})

	t.Run("chat completions logs completion_tokens_details reasoning_tokens", func(t *testing.T) {
		logs := captureLogs(t)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "data: {\"model\":\"m-chat\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":%q,\"content\":%q},\"finish_reason\":\"length\"}]}\n\n", secretThink, secretAnswer)
			fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":800,\"completion_tokens_details\":{\"reasoning_tokens\":720}}}\n\ndata: [DONE]\n\n")
		}))
		defer s.Close()

		c := New(Config{API: "chat", BaseURL: s.URL, APIKey: "example-key", Model: "m-chat"})
		if _, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: secretPrompt}}, MaxTokens: 800}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		joined := strings.Join(*logs, "\n")
		for _, want := range []string{"api=chat", "output_tokens=800", "thinking_tokens=720", "answer_tokens=80", "breakdown=usage"} {
			if !strings.Contains(joined, want) {
				t.Errorf("log %q missing %q", joined, want)
			}
		}
		for _, secret := range []string{secretThink, secretAnswer, secretPrompt} {
			if strings.Contains(joined, secret) {
				t.Errorf("log leaked content %q", secret)
			}
		}
	})

	t.Run("responses incomplete max_output_tokens logs breakdown without changing error", func(t *testing.T) {
		logs := captureLogs(t)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "data: {\"type\":\"response.reasoning_text.delta\",\"delta\":%q}\n\n", secretThink)
			fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", secretAnswer)
			fmt.Fprint(w, "data: {\"type\":\"response.incomplete\",\"response\":{\"model\":\"m-resp\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"usage\":{\"input_tokens\":30,\"output_tokens\":500,\"output_tokens_details\":{\"reasoning_tokens\":440}}}}\n\n")
		}))
		defer s.Close()

		c := New(Config{API: "responses", BaseURL: s.URL, APIKey: "example-key", Model: "m-resp"})
		_, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: secretPrompt}}, MaxTokens: 500, BoundOutput: true})
		if err == nil || errors.Is(err, ErrRefused) {
			t.Fatalf("expected non-refusal error for response.incomplete, got %v", err)
		}
		joined := strings.Join(*logs, "\n")
		for _, want := range []string{"api=responses", "output_tokens=500", "thinking_tokens=440", "answer_tokens=60", "breakdown=usage"} {
			if !strings.Contains(joined, want) {
				t.Errorf("log %q missing %q", joined, want)
			}
		}
		for _, secret := range []string{secretThink, secretAnswer, secretPrompt} {
			if strings.Contains(joined, secret) {
				t.Errorf("log leaked content %q", secret)
			}
		}
	})

	t.Run("gemini MAX_TOKENS logs thoughtsTokenCount without leaking thought text", func(t *testing.T) {
		logs := captureLogs(t)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"modelVersion":"m-gem","candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":%q,"thought":true},{"text":%q}]}}],"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":90,"thoughtsTokenCount":910,"totalTokenCount":1050}}`, secretThink, secretAnswer)
		}))
		defer s.Close()

		c := New(Config{API: "gemini", BaseURL: s.URL, APIKey: "example-key", Model: "m-gem"})
		reply, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: secretPrompt}}, MaxTokens: 1000})
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if reply.Text != secretAnswer {
			t.Fatalf("reply.Text = %q, want %q (thought part must be excluded)", reply.Text, secretAnswer)
		}
		joined := strings.Join(*logs, "\n")
		for _, want := range []string{"api=gemini", "thinking_tokens=910", "answer_tokens=90", "breakdown=usage"} {
			if !strings.Contains(joined, want) {
				t.Errorf("log %q missing %q", joined, want)
			}
		}
		for _, secret := range []string{secretThink, secretAnswer, secretPrompt} {
			if strings.Contains(joined, secret) {
				t.Errorf("log leaked content %q", secret)
			}
		}
	})

	t.Run("non-truncated reply logs nothing", func(t *testing.T) {
		logs := captureLogs(t)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"model":"m-ok","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
		}))
		defer s.Close()

		c := New(Config{API: "messages", BaseURL: s.URL, APIKey: "example-key", Model: "m-ok"})
		if _, err := c.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}, MaxTokens: 100}); err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if len(*logs) != 0 {
			t.Fatalf("expected no truncation log, got %v", *logs)
		}
	})
}
