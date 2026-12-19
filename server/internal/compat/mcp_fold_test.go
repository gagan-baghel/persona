package compat

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The shared fold canonical-name mapping (#23568) must unpack
// persona_tool_call / persona_call envelopes to the real original tool name at
// every node display/tracking site, with safe fallbacks for untrusted JSON.

func TestFoldInnerCallMapping(t *testing.T) {
	env := func(name string, args any) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"name": name, "arguments": args})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	cases := []struct {
		name      string
		toolName  string
		input     json.RawMessage
		wantInner string
		wantArgs  string
		wantOK    bool
	}{
		{name: "bare canonical", toolName: FoldCallTool, input: env("mail_send", map[string]any{"to": "a@example.com"}), wantInner: "mail_send", wantArgs: `{"to":"a@example.com"}`, wantOK: true},
		{name: "bare agy alias", toolName: FoldCallAlias, input: env("todo_list", map[string]any{}), wantInner: "todo_list", wantArgs: `{}`, wantOK: true},
		{name: "canonical persona namespace", toolName: "mcp__persona__" + FoldCallTool, input: env("kb_search", map[string]any{"q": "x"}), wantInner: "kb_search", wantArgs: `{"q":"x"}`, wantOK: true},
		{name: "legacy pre-rename namespace", toolName: "mcp__" + MCPServer + "__" + FoldCallTool, input: env("phone_contacts_search", map[string]any{}), wantInner: "phone_contacts_search", wantArgs: `{}`, wantOK: true},
		{name: "legacy namespace agy alias", toolName: "mcp__" + MCPServer + "__" + FoldCallAlias, input: env("report_to_supervisor", map[string]any{"kind": "done"}), wantInner: "report_to_supervisor", wantArgs: `{"kind":"done"}`, wantOK: true},
		{name: "persona plugin namespace", toolName: "mcp__plugin_persona__" + FoldCallAlias, input: env("ask_user", map[string]any{}), wantInner: "ask_user", wantArgs: `{}`, wantOK: true},
		{name: "antigravity single underscore", toolName: "mcp_persona_persona_tool_call", input: env("mail_send", map[string]any{}), wantInner: "mail_send", wantArgs: `{}`, wantOK: true},
		{name: "antigravity hex suffix", toolName: "mcp_persona_1234abcd_persona_call", input: env("todo_create", map[string]any{"title": "t"}), wantInner: "todo_create", wantArgs: `{"title":"t"}`, wantOK: true},
		{name: "runtime dot form", toolName: "persona.persona_tool_call", input: env("ask_user", map[string]any{}), wantInner: "ask_user", wantArgs: `{}`, wantOK: true},
		{name: "name trimmed", toolName: FoldCallTool, input: env("  mail_send  ", map[string]any{}), wantInner: "mail_send", wantArgs: `{}`, wantOK: true},
		{name: "missing arguments defaults object", toolName: FoldCallTool, input: json.RawMessage(`{"name":"todo_list"}`), wantInner: "todo_list", wantArgs: `{}`, wantOK: true},
		{name: "null arguments defaults object", toolName: FoldCallTool, input: json.RawMessage(`{"name":"todo_list","arguments":null}`), wantInner: "todo_list", wantArgs: `{}`, wantOK: true},
		{name: "legacy query parameter", toolName: FoldCallAlias, input: json.RawMessage(`{"name":"todo_list","query":"tasks","arguments":{}}`), wantInner: "todo_list", wantArgs: `{}`, wantOK: true},

		{name: "ordinary tool unchanged", toolName: "mcp__persona__mail_send", input: env("mail_send", map[string]any{}), wantOK: false},
		{name: "bare ordinary name", toolName: "mail_send", input: env("mail_send", map[string]any{}), wantOK: false},
		{name: "empty inner name", toolName: FoldCallTool, input: env("   ", map[string]any{}), wantOK: false},
		{name: "missing inner name", toolName: FoldCallTool, input: json.RawMessage(`{"arguments":{}}`), wantOK: false},
		{name: "arguments string", toolName: FoldCallTool, input: env("mail_send", "nope"), wantOK: false},
		{name: "arguments array", toolName: FoldCallTool, input: env("mail_send", []string{"x"}), wantOK: false},
		{name: "arguments number", toolName: FoldCallTool, input: env("mail_send", 3), wantOK: false},
		{name: "arguments boolean", toolName: FoldCallTool, input: env("mail_send", true), wantOK: false},
		{name: "foreign plugin namespace", toolName: "mcp__plugin_example__" + FoldCallTool, input: env("ask_user", map[string]any{}), wantOK: false},
		{name: "unknown envelope field", toolName: FoldCallTool, input: json.RawMessage(`{"name":"ask_user","question":"Review?"}`), wantOK: false},
		{name: "legacy query on canonical call", toolName: FoldCallTool, input: json.RawMessage(`{"name":"ask_user","query":null}`), wantOK: false},
		{name: "duplicate name", toolName: FoldCallTool, input: json.RawMessage(`{"name":"ask_user","na\u006de":"notify_user","arguments":{}}`), wantOK: false},
		{name: "duplicate arguments", toolName: FoldCallTool, input: json.RawMessage(`{"name":"ask_user","arguments":{},"arguments":null}`), wantOK: false},
		{name: "trailing value", toolName: FoldCallTool, input: json.RawMessage(`{"name":"ask_user","arguments":{}} null`), wantOK: false},
		{name: "malformed envelope json", toolName: FoldCallTool, input: json.RawMessage(`{not json`), wantOK: false},
		{name: "empty input", toolName: FoldCallTool, input: nil, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inner, args, ok := FoldInnerCall(tc.toolName, tc.input)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (inner=%q args=%s)", ok, tc.wantOK, inner, args)
			}
			if !tc.wantOK {
				return
			}
			if inner != tc.wantInner {
				t.Errorf("inner = %q, want %q", inner, tc.wantInner)
			}
			if string(args) != tc.wantArgs {
				t.Errorf("args = %s, want %s", args, tc.wantArgs)
			}
			if len(args) == 0 {
				t.Error("successful unpack must always return a JSON object")
			}
			var probe map[string]any
			if err := json.Unmarshal(args, &probe); err != nil {
				t.Errorf("inner args not a JSON object: %v (%s)", err, args)
			}
		})
	}
}

func TestFoldCanonicalNamePreservesQualification(t *testing.T) {
	envelope := func(inner string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"name": inner, "arguments": map[string]any{}})
		return raw
	}
	cases := []struct {
		toolName string
		inner    string
		want     string
	}{
		{FoldCallTool, "mail_send", "mail_send"},
		{FoldCallAlias, "todo_list", "todo_list"},
		{"mcp__persona__" + FoldCallTool, "mail_send", "mcp__persona__mail_send"},
		{"mcp__" + MCPServer + "__" + FoldCallTool, "mail_send", "mcp__" + MCPServer + "__mail_send"},
		{"mcp__" + MCPServer + "__" + FoldCallAlias, "kb_search", "mcp__" + MCPServer + "__kb_search"},
		{"mcp__plugin_persona__" + FoldCallAlias, "ask_user", "mcp__plugin_persona__ask_user"},
		{"mcp_persona_persona_tool_call", "mail_send", "mcp__persona__mail_send"},
		{"persona.persona_call", "ask_user", "persona.ask_user"},
		// Non-fold and malformed inputs pass through byte-for-byte.
		{"mcp__persona__mail_send", "mail_send", "mcp__persona__mail_send"},
		{FoldCallTool, "", FoldCallTool}, // empty name -> fallback unchanged
		{FoldCallTool, "bad-args", FoldCallTool},
	}
	for _, tc := range cases {
		var input json.RawMessage
		if tc.inner != "" && tc.inner != "bad-args" {
			input = envelope(tc.inner)
		} else if tc.inner == "bad-args" {
			input = json.RawMessage(`{"name":"mail_send","arguments":"nope"}`)
		} else {
			input = json.RawMessage(`{"name":"  ","arguments":{}}`)
		}
		if got := FoldCanonicalName(tc.toolName, input); got != tc.want {
			t.Errorf("FoldCanonicalName(%q) = %q, want %q", tc.toolName, got, tc.want)
		}
	}
}

// The alias registration golden: legacy policy marks exactly the alias env with
// PERSONA_MCP_ALIAS=1 and keeps the canonical entry clean; negotiated policy
// registers only persona with no marker anywhere.
func TestMCPRegistrationAliasMarkerGolden(t *testing.T) {
	env := map[string]string{"PERSONA_HOME": "/node/dir"}
	legacy := MCPRegistrationServers(map[string]any{"persona": map[string]any{"command": "personad", "args": []string{"mcp"}, "env": env}}, true)
	if len(legacy) != 2 {
		t.Fatalf("legacy servers = %v", legacy)
	}
	persona := legacy["persona"].(map[string]any)
	alias := legacy[MCPServer].(map[string]any)
	personaEnv := persona["env"].(map[string]string)
	aliasEnv := alias["env"].(map[string]string)
	if personaEnv[FoldAliasEnv] != "" {
		t.Fatalf("canonical env must not be marked: %v", personaEnv)
	}
	if aliasEnv[FoldAliasEnv] != "1" {
		t.Fatalf("alias env golden mismatch: %v", aliasEnv)
	}
	if personaEnv["PERSONA_HOME"] != "/node/dir" || aliasEnv["PERSONA_HOME"] != "/node/dir" {
		t.Fatalf("PERSONA_HOME lost: persona=%v alias=%v", personaEnv, aliasEnv)
	}
	// The marker must survive JSON round-tripping as the generated mcp.json emits it.
	wrapped, err := json.Marshal(map[string]any{"mcpServers": legacy})
	if err != nil {
		t.Fatal(err)
	}
	var round struct {
		Servers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(wrapped, &round); err != nil {
		t.Fatal(err)
	}
	if round.Servers["persona"].Env[FoldAliasEnv] != "" {
		t.Fatalf("golden JSON: persona unexpectedly marked: %s", wrapped)
	}
	if round.Servers[MCPServer].Env[FoldAliasEnv] != "1" {
		t.Fatalf("golden JSON: alias missing marker: %s", wrapped)
	}

	negotiated := MCPRegistrationServers(map[string]any{"persona": map[string]any{"command": "personad", "args": []string{"mcp"}, "env": map[string]string{"PERSONA_HOME": "/node/dir"}}}, false)
	if len(negotiated) != 1 || negotiated[MCPServer] != nil {
		t.Fatalf("negotiated policy must register only persona: %v", negotiated)
	}
	negotiatedEnv := negotiated["persona"].(map[string]any)["env"].(map[string]string)
	if negotiatedEnv[FoldAliasEnv] != "" {
		t.Fatalf("negotiated persona must not carry the alias marker: %v", negotiatedEnv)
	}
}

func TestIsFoldMetaToolRecognizesAliases(t *testing.T) {
	for _, name := range []string{
		FoldCallTool, FoldCallAlias,
		"mcp__persona__" + FoldCallTool, "mcp__" + MCPServer + "__" + FoldCallAlias,
		"mcp_persona_" + FoldCallTool, "persona." + FoldCallTool,
	} {
		if !IsFoldMetaTool(name) {
			t.Errorf("IsFoldMetaTool(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"mail_send", "mcp__persona__mail_send", "persona.just_tool", "Bash", ""} {
		if IsFoldMetaTool(name) {
			t.Errorf("IsFoldMetaTool(%q) = true, want false", name)
		}
	}
}

// Guard against accidental drift between the compat constants and the mcpserver
// wire names (the mcpserver package has its own unexported constants with the
// same literals; this test pins the shared contract).
func TestFoldMetaNamesAreWireContract(t *testing.T) {
	if !reflect.DeepEqual(FoldCallTool, "persona_tool_call") || !reflect.DeepEqual(FoldCallAlias, "persona_call") {
		t.Fatal("fold meta wire names drifted")
	}
}
