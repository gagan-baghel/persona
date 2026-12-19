package models

import (
	"strings"
	"testing"
)

func TestChatProbeCompleted(t *testing.T) {
	// A response after the eight MiB budget must not count as a successful probe.
	overBudget := strings.Repeat(": ignored\n", (8<<20)/len(": ignored\n")+1) +
		`data: {"choices":[{"delta":{"content":"pong"},"finish_reason":"stop"}]}` + "\n\n"
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"not a stream", `{"error":"not a stream"}`, false},
		{"error event", `data: {"error":{"message":"failed"}}` + "\n\n", false},
		{"partial without finish", `data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n", false},
		{"done only", `data: [DONE]` + "\n\n", false},
		{"stop without content", `data: {"choices":[{"finish_reason":"stop"}]}` + "\n\n", false},
		{"blank content", `data: {"choices":[{"delta":{"content":"  "}}]}` + "\n\ndata: [DONE]\n\n", false},
		{"other choice index", `data: {"choices":[{"index":1,"delta":{"content":"other"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n", false},
		{"content filter", `data: {"choices":[{"finish_reason":"content_filter"}]}` + "\n\n", false},
		{"refusal", `data: {"choices":[{"delta":{"refusal":"No"}}]}` + "\n\n", false},
		{"error after answer", `data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"stop"}]}` + "\n\ndata: {\"error\":{\"message\":\"failed\"}}\n\n", false},
		{"invalid json", `data: {invalid}` + "\n\n", false},
		{"over budget", overBudget, false},
		{"content then done", `data: {"choices":[{"delta":{"content":"pong"}}]}` + "\n\ndata: [DONE]\n\n", true},
		{"finish length", `data: {"choices":[{"index":0,"delta":{"content":"pong"},"finish_reason":"length"}]}` + "\n\n", true},
		{"stop then usage", `data: {"choices":[{"index":0,"delta":{"content":"pong"},"finish_reason":"stop"}]}` + "\n\ndata: {\"choices\":[],\"usage\":{}}\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chatProbeCompleted(strings.NewReader(tc.body)); got != tc.want {
				t.Fatalf("chatProbeCompleted = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChatLauncherValidation(t *testing.T) {
	for _, agent := range []string{"", "claude", "codex", "agy", "omp"} {
		in := LauncherInput{Name: "sample", Kind: "launcher", API: "chat", Agent: agent, BaseURL: "https://api.example.com", Model: "m"}
		if err := in.Check(); err == nil {
			t.Fatalf("accepted chat launcher for %q", agent)
		}
	}
	in := LauncherInput{Name: "sample", Kind: "api", API: "chat", BaseURL: "https://api.example.com", Model: "m"}
	if err := in.Check(); err != nil {
		t.Fatalf("chat direct provider: %v", err)
	}
}
