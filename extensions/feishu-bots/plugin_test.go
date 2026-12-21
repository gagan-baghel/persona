package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona-extensions/extensions/feishu-bots/internal/app"
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestConformance(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	if err := wire.ValidateJSON("Manifest", manifest); err != nil {
		t.Fatalf("manifest schema validation failed: %v", err)
	}
	exttest.Check(t, manifest, exttest.Serve(t, program()))
}

func TestMCPToolsConformance(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	exttest.CheckMCPTools(t, manifest, exttest.Serve(t, program()))
}

func TestMultiBotLifecycleAndIsolation(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	svc := app.New(version, manifest)
	prog := svc.Program()

	initParams := &ext.Init{
		InitializeParams: wire.InitializeParams{
			Extension: &wire.ExtensionInfo{ID: app.ExtensionID, Version: version, DataDir: t.TempDir()},
		},
	}
	ctx := context.Background()
	if _, err := prog.Init(ctx, initParams, nil); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	mcpHandler := prog.Namespaces[ext.MCPToolsNamespace]

	// 1. Describe + Do for Bot #1 (SRE Oncall Bot with L1 shadow + L2.5 triage + meeting auto-join).
	descRaw, _ := json.Marshal(wire.MCPToolCallParams{
		Contribution: "feishubots_upsert_bot",
		Args:         wire.MCPToolArguments(`{"bot_id":"oncall-bot","name":"Oncall Bot"}`),
	})
	descRes, err := mcpHandler(ctx, "describe", descRaw)
	if err != nil {
		t.Fatalf("describe failed: %v", err)
	}
	if d, ok := descRes.(wire.MCPToolDescribeResult); !ok || d.Summary == "" {
		t.Fatalf("unexpected describe result: %#v", descRes)
	}

	do1Raw, _ := json.Marshal(wire.MCPToolDoParams{
		Contribution: "feishubots_upsert_bot",
		RequestID:    "req-1",
		Args: wire.MCPToolArguments(`{
			"bot_id": "oncall-bot",
			"name": "Oncall Bot",
			"enabled": false,
			"app_id": "cli_oncall_1",
			"app_secret": "sec_secret_should_not_leak",
			"system_prompt": "You are an SRE oncall triage specialist.",
			"route_mode": "per_thread",
			"permit_mode": "ask_owner",
			"default_shadow": true,
			"meeting_auto_join": true,
			"meeting_title_keywords": ["复盘", "Postmortem"]
		}`),
	})
	if _, err := mcpHandler(ctx, "do", do1Raw); err != nil {
		t.Fatalf("upsert oncall-bot failed: %v", err)
	}

	// 2. Do for Bot #2 (Architecture Review Bot with different prompt and new_each isolation).
	do2Raw, _ := json.Marshal(wire.MCPToolDoParams{
		Contribution: "feishubots_upsert_bot",
		RequestID:    "req-2",
		Args: wire.MCPToolArguments(`{
			"bot_id": "review-bot",
			"name": "Review Bot",
			"enabled": false,
			"app_id": "cli_review_2",
			"app_secret": "sec_secret_2",
			"system_prompt": "You are a strict architecture reviewer.",
			"route_mode": "new_each",
			"permit_mode": "owner_only"
		}`),
	})
	if _, err := mcpHandler(ctx, "do", do2Raw); err != nil {
		t.Fatalf("upsert review-bot failed: %v", err)
	}

	// 3. Add wildcard L2.5 triage rule to Bot #1.
	ruleRaw, _ := json.Marshal(wire.MCPToolDoParams{
		Contribution: "feishubots_set_rule",
		RequestID:    "req-3",
		Args: wire.MCPToolArguments(`{
			"bot_id": "oncall-bot",
			"rule_id": "dynamic-oncall",
			"chat_id": "*",
			"chat_name_pattern": "(?i)oncall",
			"chat_exclude_pattern": "(?i)\\[solved\\]",
			"mode": "triage",
			"trigger_on_join": true,
			"cooldown_sec": 180
		}`),
	})
	if _, err := mcpHandler(ctx, "do", ruleRaw); err != nil {
		t.Fatalf("set rule failed: %v", err)
	}

	// 4. Read list via mcp_tools.call and verify both bots present and secrets redacted.
	listRaw, _ := json.Marshal(wire.MCPToolCallParams{
		Contribution: "feishubots_list",
		Args:         wire.MCPToolArguments(`{}`),
	})
	res, err := mcpHandler(ctx, "call", listRaw)
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	listText := res.(wire.MCPToolCallResult).Text
	if strings.Contains(listText, "sec_secret_should_not_leak") || strings.Contains(listText, "sec_secret_2") {
		t.Fatalf("secret leaked in output: %s", listText)
	}
	if !strings.Contains(listText, "oncall-bot") || !strings.Contains(listText, "review-bot") || !strings.Contains(listText, "dynamic-oncall") {
		t.Fatalf("missing expected bots/rules in list output: %s", listText)
	}

	// 5. Render declarative UI page and validate against Persona's View schema.
	view, err := prog.UI[app.ExtensionID].Render(ctx, &ext.UIRequest{UIParams: wire.UIParams{Contribution: app.ExtensionID}})
	if err != nil {
		t.Fatalf("ui render failed: %v", err)
	}
	viewJSON, _ := json.Marshal(view)
	if err := exttest.CheckView(viewJSON, false); err != nil {
		t.Fatalf("CheckView failed: %v", err)
	}

	// 6. Execute scheduled meeting auto-join runner cleanly.
	if _, err := prog.Schedules["meeting-auto-join"](ctx, nil, wire.ScheduleRunParams{
		Contribution: "meeting-auto-join",
		Run:          "20261222T013000Z-test01",
		Attempt:      1,
	}); err != nil {
		t.Fatalf("schedule run failed: %v", err)
	}
}
