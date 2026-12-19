// Package modeleval holds the assistant's model evaluations: tests that ask a real model and run only when an
// environment variable names one, kept out of the root package's test binary (#23010), with the checks that keep
// their cases well formed on every run. Its non-test code is what they share with the root package's notify judgment
// evaluation: the assistant's tool list and a runner that plays one case against a Messages API endpoint.
//
//persona:layer testkit
package modeleval

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/mcptoolgolden"
)

// Call is one tool call a model made.
type Call struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

// bash stands in for Claude Code's shell, which the instructions send the model to for gh and git. Like the hub's
// tools, it is a JSON tool definition.
const bash = `{"name": "Bash",
	"description": "Run a shell command on this computer and return its output (gh, git, ls and other command line tools).",
	"input_schema": {"type": "object", "required": ["command"], "properties": {"command": {"type": "string"}}}}`

// Tools is the assistant's tool list as the hub offers it, plus Bash. hub is the directory of package
// server/internal/hub as the calling test sees it (its MCP tool goldens are read from there).
func Tools(t testing.TB, hub string) []map[string]any {
	t.Helper()
	b, err := mcptoolgolden.Load(filepath.Join(hub, mcptoolgolden.Dir), "assistant")
	if err != nil {
		t.Fatal(err)
	}
	var tools []map[string]any
	if err := json.Unmarshal(b, &tools); err != nil {
		t.Fatal(err)
	}
	var sh map[string]any
	if err := json.Unmarshal([]byte(bash), &sh); err != nil {
		t.Fatal(err)
	}
	return append(tools, sh)
}

// cacheControl marks a request part for prompt caching; ephemeral is the only kind Run asks for.
type cacheControl struct {
	Type string `json:"type"`
}

var ephemeral = &cacheControl{Type: "ephemeral"}

// textBlock is a text part of the request (the system prompt).
type textBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

// toolResult answers one of the model's tool calls.
type toolResult struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
}

// Usage is what the runs spent, as the upstream reported it.
type Usage struct{ Calls, Input, CacheWrite, CacheRead, Output int }

// Add is u and v together.
func (u Usage) Add(v Usage) Usage {
	return Usage{u.Calls + v.Calls, u.Input + v.Input, u.CacheWrite + v.CacheWrite, u.CacheRead + v.CacheRead, u.Output + v.Output}
}

// Run plays one case against the model: the event as the first message, canned results for its tool calls,
// until it stops calling tools or after 12 model calls. It returns every tool call in order. The system prompt and the
// tool list are marked for prompt caching, as Claude Code does, so repeated runs pay for them once.
func Run(cfg ai.Config, system, event string, tools []map[string]any, results map[string]string) ([]Call, Usage, error) {
	trace, spent, err := runModel(cfg, system, event, tools, func(call Call) string {
		if result, ok := results[call.Tool]; ok {
			return result
		}
		return `{"ok":true}`
	})
	return trace.calls, spent, err
}

// modelTrace keeps assistant text per Messages API response so an evaluation can inspect inline output and tool
// arguments from every attempt, including an invalid card the model later corrects.
type modelTrace struct {
	calls   []Call
	replies []string
	stop    string
}

func runModel(cfg ai.Config, system, event string, tools []map[string]any, simulate func(Call) string) (modelTrace, Usage, error) {
	var trace modelTrace
	var spent Usage
	key := cfg.APIKey
	if key == "" {
		path := cfg.APIKeyFile
		if strings.HasPrefix(path, "~/") {
			home, _ := os.UserHomeDir()
			path = filepath.Join(home, path[2:])
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return trace, spent, err
		}
		key = strings.TrimSpace(string(b))
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	cached := slices.Clone(tools)
	last := maps.Clone(cached[len(cached)-1])
	last["cache_control"] = ephemeral
	cached[len(cached)-1] = last
	systemBlocks := []textBlock{{Type: "text", Text: system, CacheControl: ephemeral}}
	messages := []map[string]any{{"role": "user", "content": event}}
	for range 12 {
		body := map[string]any{"model": cfg.Model, "max_tokens": 4096, "system": systemBlocks, "tools": cached, "messages": messages}
		if cfg.ReasoningEffort != "" {
			body["output_config"] = map[string]any{"effort": cfg.ReasoningEffort}
		}
		b, _ := json.Marshal(body)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		req, _ := http.NewRequestWithContext(ctx, "POST", base+"/messages", bytes.NewReader(b))
		req.Header.Set("content-type", "application/json")
		req.Header.Set("anthropic-version", "2023-06-01")
		if cfg.Bearer {
			req.Header.Set("authorization", "Bearer "+key)
		} else {
			req.Header.Set("x-api-key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			return trace, spent, err
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if resp.StatusCode != 200 {
			return trace, spent, fmt.Errorf("status %d: %.300s", resp.StatusCode, raw)
		}
		var reply struct {
			Content    []map[string]any `json:"content"`
			StopReason string           `json:"stop_reason"`
			Usage      struct {
				Input      int `json:"input_tokens"`
				CacheWrite int `json:"cache_creation_input_tokens"`
				CacheRead  int `json:"cache_read_input_tokens"`
				Output     int `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			return trace, spent, err
		}
		spent = spent.Add(Usage{1, reply.Usage.Input, reply.Usage.CacheWrite, reply.Usage.CacheRead, reply.Usage.Output})
		messages = append(messages, map[string]any{"role": "assistant", "content": reply.Content})
		var outs []toolResult
		var assistantText []string
		for _, block := range reply.Content {
			if block["type"] == "text" {
				if text, ok := block["text"].(string); ok {
					assistantText = append(assistantText, text)
				}
			}
			if block["type"] != "tool_use" {
				continue
			}
			name, _ := block["name"].(string)
			args, _ := block["input"].(map[string]any)
			id, _ := block["id"].(string)
			call := Call{Tool: name, Args: args}
			trace.calls = append(trace.calls, call)
			outs = append(outs, toolResult{Type: "tool_result", ToolUseID: id, Content: simulate(call)})
		}
		trace.replies = append(trace.replies, strings.Join(assistantText, "\n"))
		trace.stop = reply.StopReason
		if len(outs) == 0 {
			return trace, spent, nil
		}
		messages = append(messages, map[string]any{"role": "user", "content": outs})
	}
	return trace, spent, nil
}
