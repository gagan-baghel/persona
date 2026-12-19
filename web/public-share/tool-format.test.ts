import { describe, expect, it } from "vitest";
import { createTranslator } from "./i18n";
import { formatToolSummary } from "./tool-format";

const en = createTranslator("en");
const zh = createTranslator("zh-Hans");
const ja = createTranslator("ja");

describe("public-share tool summary formatting", () => {
  it("formats Bash commands readably while preserving [REDACTED] markers and captions", () => {
    const res = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-1",
        name: "Bash",
        arguments: JSON.stringify({
          command: "curl -H 'Authorization: Bearer [REDACTED]' https://example.com/health",
          description: "Check health endpoint",
        }),
        results: [{ text: "200 OK" }],
      },
      en,
    );
    expect(res.verb).toBe("Ran");
    expect(res.target).toContain("[REDACTED]");
    expect(res.note).toBe("Check health endpoint");
    expect(res.extraArgs).toBeUndefined();
    expect(res.outputs).toEqual(["200 OK"]);
    expect(res.failed).toBe(false);
  });

  it("formats Read, Edit, Grep, and MCP tools cleanly across locales", () => {
    const readRes = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-2",
        name: "Read",
        arguments: JSON.stringify({ file_path: "server/main.go", offset: 10, limit: 20 }),
        results: [{ text: "package main" }],
      },
      zh,
    );
    expect(readRes.verb).toBe("读取了");
    expect(readRes.target).toBe("server/main.go:10-29");
    expect(readRes.extraArgs).toBeUndefined();

    const grepRes = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-3",
        name: "Grep",
        arguments: JSON.stringify({ pattern: "shareCSP", path: "server/internal" }),
        results: [{ text: "sharing_http.go:46" }],
      },
      ja,
    );
    expect(grepRes.verb).toBe("検索");
    expect(grepRes.target).toBe("shareCSP · server/internal");

    const mcpRes = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-4",
        name: "mcp__github__create_issue",
        arguments: JSON.stringify({ title: "Fix favicon" }),
        results: [],
      },
      en,
    );
    expect(mcpRes.verb).toBe("Called");
    expect(mcpRes.toolLabel).toBe("github · create issue");
    expect(mcpRes.target).toBe("Fix favicon");
  });

  it("highlights failed tool calls with a concise error summary", () => {
    const failed = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-5",
        name: "Bash",
        arguments: JSON.stringify({ command: "rm -rf /protected" }),
        results: [{ text: "Error: permission denied — command blocked by policy\nexit status 1" }],
      },
      en,
    );
    expect(failed.failed).toBe(true);
    expect(failed.failureSummary).toContain("permission denied");
  });

  it("marks a tool call with no result entry as unfinished without throwing", () => {
    const pending = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-pending",
        name: "Bash",
        arguments: JSON.stringify({ command: "npm test -- --run" }),
        results: [],
      },
      en,
    );
    expect(pending.unfinished).toBe(true);
    expect(pending.outputs).toEqual([]);
    expect(pending.failed).toBe(false);
    expect(pending.verb).toBe("Ran");
    expect(pending.target).toBe("npm test -- --run");

    // A payload that omitted the results field entirely (older server shape).
    const missing = formatToolSummary(
      { kind: "tool", tool_id: "t-missing", name: "Read", arguments: '{"file_path":"README.md"}' } as unknown as Parameters<typeof formatToolSummary>[0],
      zh,
    );
    expect(missing.unfinished).toBe(true);
    expect(missing.verb).toBe("读取了");

    const finished = formatToolSummary(
      { kind: "tool", tool_id: "t-done", name: "Bash", arguments: '{"command":"echo ok"}', results: [{ text: "ok" }] },
      en,
    );
    expect(finished.unfinished).toBe(false);
  });

  it("falls back safely on non-JSON or hostile arguments", () => {
    const raw = formatToolSummary(
      {
        kind: "tool",
        tool_id: "t-6",
        name: "<b>tool</b>",
        arguments: "<iframe src=x>",
        results: [{ text: "<svg onload=alert(1)>" }],
      },
      en,
    );
    expect(raw.verb).toBe("Called");
    expect(raw.toolLabel).toBe("<b>tool</b>");
    expect(raw.target).toBe("<iframe src=x>");
    expect(raw.outputs).toEqual(["<svg onload=alert(1)>"]);
  });
});
