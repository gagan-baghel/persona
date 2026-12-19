package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestRequestEffectiveEffort(t *testing.T) {
	for _, tc := range []struct {
		api, model, level, want string
	}{
		{"messages", "generic", "off", "off"},
		{"messages", "claude-sonnet-5-5", "off", "low"},
		{"messages", "claude-opus-5-5", "off", "low"},
		{"messages", "generic", "minimal", ""},
		{"messages", "generic", "xhigh", "xhigh"},
		{"chat", "generic", "disabled", "off"},
		{"chat", "generic", "minimal", "minimal"},
		{"responses", "generic", "none", "off"},
		{"responses", "generic", "max", "max"},
		{"responses", "chat-latest", "high", ""},
	} {
		t.Run(tc.api+"/"+tc.model+"/"+tc.level, func(t *testing.T) {
			cfg := Config{API: tc.api, Model: tc.model, ReasoningEffort: tc.level, BaseURL: "https://api.openai.com/v1", APIKey: "fixture"}
			client := NewWith(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if tc.want == "" && (body["reasoning"] != nil || body["thinking"] != nil || body["output_config"] != nil) {
					t.Errorf("unexpected effort in %v", body)
				}
				return okStreamResponse(r, tc.api), nil
			}))
			req := shortRequest(false)
			var got []string
			req.OnEffort = func(level string) { got = append(got, level) }
			if _, err := client.Chat(t.Context(), req); err != nil || !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("reported %q, want %q: %v", got, tc.want, err)
			}
		})
	}
}

func TestRequestEffectiveEffortClearedOnCompatibilityRetry(t *testing.T) {
	for _, tc := range []struct{ api, field, rejection string }{
		{"messages", "thinking", `{"error":{"message":"Unsupported parameter: 'thinking'"}}`},
		{"chat", "reasoning_effort", `{"error":{"message":"Unsupported parameter: 'reasoning_effort'"}}`},
		{"responses", "reasoning", responsesNoneRejected},
	} {
		t.Run(tc.api, func(t *testing.T) {
			cfg := Config{API: tc.api, Model: "retry-" + tc.api, BaseURL: "https://retry.example/v1", APIKey: "fixture", ReasoningEffort: "high"}
			calls := 0
			client := NewWith(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				calls++
				if (body[tc.field] != nil) != (calls == 1) {
					t.Errorf("attempt %d: %v", calls, body)
				}
				if calls == 1 {
					return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(tc.rejection))}, nil
				}
				return okStreamResponse(r, tc.api), nil
			}))
			var got []string
			req := shortRequest(true)
			req.OnEffort = func(level string) { got = append(got, level) }
			if _, err := client.Chat(t.Context(), req); err != nil || !slices.Equal(got, []string{"off", ""}) {
				t.Fatalf("retry reported %q: %v", got, err)
			}
			if tc.api != "responses" {
				got = nil
				if _, err := client.Chat(t.Context(), req); err != nil || !slices.Equal(got, []string{""}) {
					t.Fatalf("cached rejection reported %q: %v", got, err)
				}
			}
		})
	}
}
