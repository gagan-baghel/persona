package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestAssistantInitializationNamesOnlyMountedTools(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	installFoldRecorder(t, []byte(`{"tools":[{"name":"ask_user"},{"name":"agents_list"},{"name":"lark_search"}]}`), nil)
	init, rpcErr := handle(t.Context(), "test", request{Method: "initialize"})
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	instructions := init.(map[string]any)["instructions"].(string)
	for _, name := range []string{"ask_user", "agents_list", "lark_search"} {
		if !strings.Contains(instructions, name) {
			t.Errorf("mounted tool %q missing from instructions", name)
		}
	}
	for _, name := range []string{"notify_user", "schedule_followup", "agents_*", "lark_*", "AskUserQuestion"} {
		if strings.Contains(instructions, name) {
			t.Errorf("unmounted tool %q mentioned in instructions", name)
		}
	}
}

func TestClaudeInitializationDeduplicatesEnglishGuidance(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	tool := prompts.Tool("ask_user", "en")
	suffix := prompts.MCPLanguageGuidance("en")
	if suffix == "" || !strings.HasSuffix(tool.Description, suffix) {
		t.Fatal("shared guidance does not match the rendered tool suffix")
	}
	for _, tc := range []struct {
		name, client, initial, listed string
		wantGlobal, wantTrim          bool
	}{
		{"matching locale", "claude-code", "en", "en", true, true},
		{"old node during initialization", "claude-code", "", "en", false, false},
		{"locale changed", "claude-code", "en", "ja", true, false},
		{"other client", "codex", "en", "en", false, false},
		{"Chinese account", "claude-code", "zh-Hans", "zh-Hans", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := func(lang string) []byte {
				t.Helper()
				visible := tool
				if lang == "zh-Hans" {
					visible = prompts.Tool(tool.Name, lang)
				}
				body, err := json.Marshal(map[string]any{
					"tool_language": lang,
					"tools": []map[string]any{
						{"name": visible.Name, "description": visible.Description, "input_schema": visible.InputSchema},
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				return body
			}
			recorder := installFoldRecorder(t, list(tc.initial), nil)
			ctx := context.WithValue(context.Background(), mcpLanguageKey{}, new(atomic.Pointer[string]))
			params, _ := json.Marshal(map[string]any{"clientInfo": map[string]string{"name": tc.client}})
			init, rpcErr := handle(ctx, "test", request{Method: "initialize", Params: params})
			if rpcErr != nil {
				t.Fatal(rpcErr)
			}
			wantCount := 0
			if tc.wantGlobal {
				wantCount = 1
			}
			if got := strings.Count(init.(map[string]any)["instructions"].(string), suffix); got != wantCount {
				t.Fatalf("initialize guidance count = %d, want %d", got, wantCount)
			}
			recorder.listBody = list(tc.listed)
			result, rpcErr := handle(ctx, "test", request{Method: "tools/list"})
			if rpcErr != nil {
				t.Fatal(rpcErr)
			}
			wantDescription := tool.Description
			if tc.listed == "zh-Hans" {
				wantDescription = prompts.Tool(tool.Name, tc.listed).Description
			}
			if tc.wantTrim {
				wantDescription = strings.TrimSuffix(wantDescription, suffix)
			}
			tools := result.(map[string]any)["tools"].([]map[string]any)
			if len(tools) != 1 || tools[0]["description"] != wantDescription {
				t.Fatalf("unexpected tools/list description for %s", tc.name)
			}
			if tc.wantTrim {
				combined := init.(map[string]any)["instructions"].(string) + tools[0]["description"].(string)
				if strings.Count(combined, suffix) != 1 {
					t.Fatal("English guidance must appear once across initialize and tools/list")
				}
				for _, name := range []string{"agents_*", "lark_*", "AskUserQuestion"} {
					if strings.Contains(combined, name) {
						t.Errorf("unexpected tool guidance %q", name)
					}
				}
			}
		})
	}
}
