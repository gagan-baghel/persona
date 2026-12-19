// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import {
  applyToolVisibilityToggle,
  buildCustomMCPServerUpdate,
  buildPinUpdatePayload,
  computeToolByteBreakdown,
  getCapabilityUsage,
  getCLICapabilities,
  getManagedMCPServers,
  getToolVisibility,
  inspectSkillCapability,
  inspectToolCapability,
  isInspectToolNotFoundError,
  isUnsupportedCapabilityError,
  isUnsupportedCapabilityInspectError,
  orderSkillInspectFiles,
  putCapabilityPinning,
  putManagedMCPServer,
  putToolVisibility,
  sceneToVisibilityRole,
  type ManagedMCPServer,
} from "./capabilities-api";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("capabilities-api", () => {
  it.each([
    [{ visibility: "allowed", visibility_disabled: true }, "allowed"],
    [{ visibility: "disabled", visibility_disabled: false }, "disabled"],
    [{ visibility: "allowed" }, "allowed"],
    [{ visibility: "disabled" }, "disabled"],
    [{ visibility: null, visibility_disabled: true }, undefined],
    [{ visibility: "unknown", visibility_disabled: true }, undefined],
    [{ visibility_disabled: false }, "allowed"],
    [{ visibility_disabled: true }, "disabled"],
    [{}, undefined],
  ])("normalizes visibility with the new enum taking precedence: %j", async (fields, expected) => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ items: [{ name: "example", ...fields }] })));
    try {
      const usage = await getCapabilityUsage("assistant", { window: "7d", scene: "main" });
      expect(usage.items[0].visibility).toBe(expected);
    } finally {
      vi.unstubAllGlobals();
    }
  });
  it("maps editable scenes to visibility roles and keeps the all-scenes overview read-only", () => {
    expect(sceneToVisibilityRole("space")).toBe("ordinary");
    expect(sceneToVisibilityRole("ordinary")).toBe("ordinary");
    expect(sceneToVisibilityRole("leader")).toBe("leader");
    expect(sceneToVisibilityRole("main")).toBe("main");
    expect(sceneToVisibilityRole("all")).toBeUndefined();
  });

  it("toggles tool visibility while preserving other roles and sessions", () => {
    const base = {
      roles: {
        leader: { denylist: ["some_tool"] },
        ordinary: { denylist: ["existing_blocked"] },
      },
      sessions: [{ session_id: "s1", denylist: ["x"] }],
    };

    const disabled = applyToolVisibilityToggle(base, "ordinary", "inbox_send", false);
    expect(disabled.roles?.ordinary?.denylist).toEqual(["existing_blocked", "inbox_send"]);
    expect(disabled.roles?.leader?.denylist).toEqual(["some_tool"]);
    expect(disabled.sessions).toEqual(base.sessions);

    const reenabled = applyToolVisibilityToggle(disabled, "ordinary", "inbox_send", true);
    expect(reenabled.roles?.ordinary?.denylist).toEqual(["existing_blocked"]);
  });

  it("builds custom MCP updates with closed enabled/disabled enum strings and null env deletions", () => {
    const created = buildCustomMCPServerUpdate({
      name: "figma-mcp",
      transport: "stdio",
      command: "npx",
      argsText: "-y\n@figma/mcp",
      url: "",
      enabled: true,
      pinMode: "pinned",
      envEntries: [{ key: "FIGMA_TOKEN", value: "secret-val" }],
      removedEnvKeys: [],
    });

    expect(created).toEqual({
      name: "figma-mcp",
      source: "custom",
      transport: "stdio",
      command: "npx",
      args: ["-y", "@figma/mcp"],
      env: { FIGMA_TOKEN: "secret-val" },
      enabled: "enabled",
      pin_mode: "pinned",
    });
    expect(typeof created.enabled).toBe("string");

    const existing: ManagedMCPServer = {
      name: "figma-mcp",
      source: "custom",
      transport: "stdio",
      command: "npx",
      enabled: true,
      pin_mode: "pinned",
      env_keys: ["FIGMA_TOKEN", "OLD_KEY"],
      has_secrets: true,
    };

    const edited = buildCustomMCPServerUpdate(
      {
        name: "figma-mcp",
        transport: "stdio",
        command: "",
        argsText: "",
        url: "",
        enabled: false,
        pinMode: "default",
        envEntries: [{ key: "NEW_KEY", value: "abc" }, { key: "FIGMA_TOKEN", value: "" }],
        removedEnvKeys: ["OLD_KEY"],
      },
      existing,
    );

    expect(edited).toEqual({
      name: "figma-mcp",
      source: "custom",
      transport: "stdio",
      enabled: "disabled",
      pin_mode: "default",
      env: { OLD_KEY: null, NEW_KEY: "abc" },
    });
    expect("command" in edited).toBe(false);
    expect("FIGMA_TOKEN" in (edited.env ?? {})).toBe(false);
  });

  it("clears stdio command, args, and env keys when switching custom MCP from stdio to http", () => {
    const existing: ManagedMCPServer = {
      name: "my-mcp",
      source: "custom",
      transport: "stdio",
      command: "node",
      enabled: true,
      pin_mode: "default",
      env_keys: ["API_KEY"],
      has_secrets: true,
    };

    const switched = buildCustomMCPServerUpdate(
      {
        name: "my-mcp",
        transport: "http",
        command: "",
        argsText: "",
        url: "https://mcp.example.com/sse",
        enabled: true,
        pinMode: "default",
        envEntries: [],
        removedEnvKeys: [],
      },
      existing,
    );

    expect(switched).toEqual({
      name: "my-mcp",
      source: "custom",
      transport: "http",
      url: "https://mcp.example.com/sse",
      command: "",
      args: [],
      env: { API_KEY: null },
      pin_mode: "default",
    });
  });

  it("clears both scene and wildcard overrides when resetting a tool to default", () => {
    const overrides = [
      { kind: "tool" as const, name: "inbox_list", scene: "*", mode: "pinned" as const },
      { kind: "tool" as const, name: "inbox_list", scene: "main", mode: "folded" as const },
    ];
    expect(buildPinUpdatePayload("tool", "inbox_list", "main", "default", overrides)).toEqual({
      updates: [
        { kind: "tool", name: "inbox_list", scene: "main", mode: "default" },
        { kind: "tool", name: "inbox_list", scene: "*", mode: "default" },
      ],
    });
  });

  it("sends MANAGER_HEADER and wraps tool-visibility payloads accurately", async () => {
    const calls: Array<{ url: string; method: string; manager: string | null; body?: unknown }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = (init?.method ?? "GET").toUpperCase();
        const manager = new Headers(init?.headers).get(MANAGER_HEADER);
        const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
        calls.push({ url, method, manager, body });
        if (url.includes("/assistant/capabilities/usage")) {
          return json({ window: "7d", start_day: "2026-12-04", end_day: "2026-12-10", scene: "all", loading_scene: "main", eager_context_bytes: 1024, recommended_budget_bytes: 16384, totals: { calls_total: 0, calls_direct: 0, calls_folded: 0, calls_error: 0, fold_rate: 0, error_rate: 0, avg_duration_ms: 0 }, items: [] });
        }
        if (url.includes("/assistant/capabilities/pinning")) {
          return json({ overrides: [] });
        }
        if (url.includes("/assistant/tool-visibility")) {
          return json({ tool_visibility: { roles: { main: { denylist: ["a"] } } } });
        }
        if (url.includes("/assistant/capabilities/mcp-servers")) {
          return json({ mcp_servers: [], extensions_available: true });
        }
        if (url.includes("/assistant/cli-capabilities")) {
          return json({ launcher: "claude", status: "ready", tools: [], mcp_servers: [], config_files: [] });
        }
        return json({});
      }),
    );

    await getCapabilityUsage("mgr-1", { window: "7d", scene: "all" });
    await putCapabilityPinning("mgr-1", { reset_all: true });
    await getToolVisibility("mgr-1");
    await putToolVisibility("mgr-1", { roles: { main: { denylist: ["a"] } } });
    await getManagedMCPServers("mgr-1");
    await putManagedMCPServer("mgr-1", { name: "x", source: "custom", enabled: "disabled" });
    await getCLICapabilities("mgr-1", { machineId: "m1", launcher: "claude" });

    expect(calls.every((c) => c.manager === "mgr-1")).toBe(true);
    expect(calls[3].body).toEqual({ tool_visibility: { roles: { main: { denylist: ["a"] } } } });
    expect(calls[5].body).toEqual({ name: "x", source: "custom", enabled: "disabled" });
  });

  it("identifies 404 and 501 as unsupported endpoint errors", () => {
    expect(isUnsupportedCapabilityError(new ApiError(404, "not found", {}))).toBe(true);
    expect(isUnsupportedCapabilityError(new ApiError(501, "not implemented", {}))).toBe(true);
    expect(isUnsupportedCapabilityError(new ApiError(500, "internal", {}))).toBe(false);
    expect(isUnsupportedCapabilityError(new Error("network"))).toBe(false);
  });

  it("distinguishes legacy 404/501 inspect errors from capability_tool_unknown 404", () => {
    expect(isUnsupportedCapabilityInspectError(new ApiError(404, "not found", {}))).toBe(true);
    expect(isUnsupportedCapabilityInspectError(new ApiError(501, "not implemented", {}))).toBe(true);
    const unknownTool = new ApiError(404, "tool not found", { code: "capability_tool_unknown" });
    expect(isUnsupportedCapabilityInspectError(unknownTool)).toBe(false);
    expect(isInspectToolNotFoundError(unknownTool)).toBe(true);
    expect(isInspectToolNotFoundError(new ApiError(404, "not found", {}))).toBe(false);
    expect(isUnsupportedCapabilityInspectError(new ApiError(500, "internal", {}))).toBe(false);
  });

  it("inspects Persona tools and sorts properties descending by byte size", async () => {
    const calls: Array<{ url: string; manager: string | null }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), manager: new Headers(init?.headers).get(MANAGER_HEADER) });
        return json({
          kind: "tool",
          name: "task_review",
          source: "persona",
          loading_scene: "main",
          default_state: "eager",
          effective_state: "eager",
          pin_override: "default",
          sensitive_locked: false,
          description: "Full description for task_review.",
          input_schema: '{\n  "type": "object"\n}',
          breakdown: {
            total_bytes: 1200,
            description_bytes: 400,
            schema_bytes: 780,
            schema_description_bytes: 500,
            schema_structure_bytes: 280,
          },
          properties: [
            { name: "small_flag", type: "boolean", required: false, description: "Flag", bytes: 48 },
            { name: "payload", type: "object", required: true, description: "Large structured payload", bytes: 612 },
          ],
        });
      }),
    );

    const res = await inspectToolCapability("mgr-inspect", { name: "task_review", scene: "main" });
    expect(calls).toEqual([
      {
        url: "/api/v1/assistant/capabilities/inspect?kind=tool&name=task_review&scene=main",
        manager: "mgr-inspect",
      },
    ]);
    expect(res.name).toBe("task_review");
    expect(res.breakdown.total_bytes).toBe(1200);
    expect(res.properties.map((p) => p.name)).toEqual(["payload", "small_flag"]);
  });

  it("inspects shared and CLI skills with exact query parameters and SKILL.md ordered first", async () => {
    const calls: Array<{ url: string; manager: string | null }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), manager: new Headers(init?.headers).get(MANAGER_HEADER) });
        return json({
          kind: "skill",
          name: "frontend-motion",
          scope: "cli",
          source: "cli",
          status: "ready",
          total_bytes: 4096,
          files: [
            { path: "references/tokens.md", size_bytes: 1500 },
            { path: "SKILL.md", size_bytes: 2596 },
          ],
          active_file: "references/tokens.md",
          content: "# Tokens",
          content_bytes: 1500,
          truncated: false,
        });
      }),
    );

    await inspectSkillCapability("mgr-1", { name: "persona-builtin", scope: "shared" });
    const cli = await inspectSkillCapability("mgr-1", {
      name: "frontend-motion",
      scope: "cli",
      machineId: "mac-studio",
      launcher: "agy",
      file: "references/tokens.md",
    });

    expect(calls[0]).toEqual({
      url: "/api/v1/assistant/capabilities/inspect?kind=skill&name=persona-builtin&scope=shared",
      manager: "mgr-1",
    });
    expect(calls[1]).toEqual({
      url: "/api/v1/assistant/capabilities/inspect?kind=skill&name=frontend-motion&scope=cli&machine_id=mac-studio&launcher=agy&file=references%2Ftokens.md",
      manager: "mgr-1",
    });
    expect(cli.files.map((f) => f.path)).toEqual(["SKILL.md", "references/tokens.md"]);
    expect(orderSkillInspectFiles([{ path: "a.md", size_bytes: 10 }, { path: "SKILL.md", size_bytes: 20 }]).map((f) => f.path)).toEqual([
      "SKILL.md",
      "a.md",
    ]);
  });

  it("computes proportional tool byte breakdown segments and handles zero bytes safely", () => {
    const segs = computeToolByteBreakdown({
      total_bytes: 1000,
      description_bytes: 500,
      schema_bytes: 500,
      schema_description_bytes: 300,
      schema_structure_bytes: 200,
    });
    expect(segs).toEqual([
      { key: "description", bytes: 500, percent: 50, widthPercent: 50 },
      { key: "schema_description", bytes: 300, percent: 30, widthPercent: 30 },
      { key: "schema_structure", bytes: 200, percent: 20, widthPercent: 20 },
    ]);

    const empty = computeToolByteBreakdown({
      total_bytes: 0,
      description_bytes: 0,
      schema_bytes: 0,
      schema_description_bytes: 0,
      schema_structure_bytes: 0,
    });
    expect(empty.every((s) => s.percent === 0 && s.widthPercent === 0)).toBe(true);
  });
});
