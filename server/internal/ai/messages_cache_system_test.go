package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMessagesCacheSystem(t *testing.T) {
	const cache = `{"error":{"message":"Unknown field: cache_control"}}`
	const effort = `{"error":{"message":"Unknown field: thinking"}}`
	const ok = `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"cache_read_input_tokens":7,"cache_creation_input_tokens":3}}`
	// Each attempt records the options actually sent. The last call follows expiry.
	for _, tc := range []struct {
		name   string
		errors []string
		want   []string
	}{
		{"cache", []string{cache}, []string{"CE", "E", "E", "CE"}},
		{"effort", []string{effort}, []string{"CE", "C", "C", "CE"}},
		{"cache first", []string{cache, effort}, []string{"CE", "E", "", "", "CE"}},
		{"effort first", []string{effort, cache}, []string{"CE", "C", "", "", "CE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := fakeClock(t)
			c := New(Config{BaseURL: "https://example.com", Model: "claude-test"})
			req := Request{System: "fixed", DisableThinking: true, Messages: []Message{{Role: RoleUser, Content: "hello"}}, MaxTokens: 64}
			var attempts []string
			hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				var flags string
				if body["system"] != req.System {
					want := []any{map[string]any{"type": "text", "text": "fixed", "cache_control": map[string]any{"type": "ephemeral"}}}
					if !req.CacheSystem || req.System == "" || !reflect.DeepEqual(body["system"], want) {
						t.Fatalf("system = %#v", body["system"])
					}
					flags += "C"
				}
				if body["thinking"] != nil {
					flags += "E"
				}
				status, reply := 200, ok
				if req.CacheSystem && req.System != "" {
					if len(attempts) < len(tc.errors) {
						status, reply = 400, tc.errors[len(attempts)]
					}
					attempts = append(attempts, flags)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}}, nil
			})}
			call := func() {
				reply, _, err := c.messages(context.Background(), hc, t.Name(), req)
				if err != nil || reply.Usage.CacheReadInputTokens != 7 || reply.Usage.CacheCreationInputTokens != 3 {
					t.Fatalf("reply=%+v err=%v", reply, err)
				}
			}
			call()
			req.CacheSystem = true
			req.System = ""
			call()
			req.System = "fixed"
			call()
			clk.add(59 * time.Minute)
			call()
			clk.add(time.Minute)
			call()
			if !slices.Equal(attempts, tc.want) {
				t.Fatalf("got %q, want %q", attempts, tc.want)
			}
		})
	}
}

func TestMessagesRejectsCacheSystem(t *testing.T) {
	for _, msg := range []string{
		"system must be a string",
		"system.0.cache_control: Extra inputs are not permitted",
		`{"error":{"param":"cache_control","message":"not supported"}}`,
		`{"detail":[{"loc":["body","system",0,"cache_control"],"msg":"Extra inputs are not permitted"}]}`,
	} {
		if !messagesRejectsCacheSystem([]byte(msg)) {
			t.Errorf("missed %s", msg)
		}
	}
	for _, msg := range []string{
		"invalid max_tokens", "unknown field: thinking", "prompt is too long", "invalid value for cache_control.type",
		"unsupported parameter: temperature with cache_control",
		`{"error":{"param":"messages","message":"cache_control is not supported"}}`,
	} {
		if messagesRejectsCacheSystem([]byte(msg)) {
			t.Errorf("unexpected fallback for %s", msg)
		}
	}
}
