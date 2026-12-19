import { afterEach, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { liveActivity, liveToolLabel } from "./live-action";
import type { Step } from "./turns";
import type { Item } from "./types";
import type { ToolStep, WorkGroupNode } from "./work-groups";

const call = (name: string, input: Item["tool_input"]): Item => ({
  id: "call#0", seq: 1, role: "assistant", kind: "tool_use", tool_name: name, tool_input: input,
});

afterEach(async () => { await initI18n("zh-Hans"); });

describe("live tool labels", () => {
  it.each([
    ["Read", { file_path: "/example/src/inbox_handoff.go" }, "正在读文件 · inbox_handoff.go"],
    ["Edit", { file_path: "C:\\project\\main.ts" }, "正在改文件 · main.ts"],
    ["Write", { file_path: "/example/notes.md" }, "正在写文件 · notes.md"],
    ["Read", ["invalid"], "正在读文件"],
    ["Grep", { pattern: "example|check", path: "src/" }, "正在查源码"],
    ["WebSearch", { query: "Long query with internal details" }, "正在搜索网页"],
    ["WebFetch", { url: "https://docs.example.com/example?q=check" }, "正在读网页 · docs.example.com"],
    ["WebFetch", { url: "file:///example/notes.md" }, "正在读网页"],
    ["Bash", { command: "/example/bin/gh issue list" }, "正在查 GitHub"],
    ["Bash", { command: "gh issue comment 1" }, "正在更新 GitHub"],
    ["Bash", { command: "git log -1" }, "正在查代码记录"],
    ["Bash", { command: "git fetch" }, "正在操作 Git"],
    ["Bash", { command: "go test ./..." }, "正在跑测试"],
    ["exec_command", { command: ["/bin/zsh", "-lc", "npm run test"] }, "正在跑测试"],
    ["PowerShell", { command: ["C:\\tools\\gh.exe", "issue", "list"] }, "正在查 GitHub"],
    ["Bash", { command: "printf 'go test ./...'" }, "正在运行命令"],
    ["Bash", { command: "go\n test" }, "正在运行命令"],
    ["Bash", { command: "rg sample" }, "正在查源码"],
    ["mcp__github__search_issues", {}, "正在查 GitHub"],
    ["mcp_persona_0123456789ab_lark_search", {}, "正在查飞书"],
    ["mcp__persona__mail_search", {}, "正在查邮件"],
    ["mcp__persona__mail_send", {}, "正在发邮件"],
    ["mcp__persona__phone_contacts_search", {}, "正在使用手机"],
    ["mcp__playwright__browser_snapshot", {}, "正在读网页"],
    ["UnknownTool", { description: "Find related work and check the surrounding conversation" }, "进行中"],
    ["Agent", { description: "Inspect the issue", prompt: "Review the full internal task description" }, "正在协调任务"],
  ] as const)("%s with %j gets a label grounded in the call", (name, input, expected) => {
    expect(liveToolLabel(call(name, input as Item["tool_input"]))).toBe(expected);
  });

  it.each([
    ["en", "Collect references", "Collect references", "Running a command"],
    ["zh-Hans", "整理参考资料", "整理参考资料", "正在运行命令"],
    ["ja", "参考資料をまとめる", "参考資料をまとめる", "コマンドを実行中"],
  ])("only reuses a short and locale-appropriate summary in %s", async (lang, summary, expected, fallback) => {
    await initI18n(lang);
    expect(liveToolLabel(call("Bash", { toolSummary: summary }))).toBe(expected);
    expect(liveToolLabel(call("Bash", { description: "Collect details\nand verify related work" }))).toBe(fallback);
    expect(liveToolLabel(call("Bash", { toolSummary: "Search GitHub for related latency and progress UI details" }))).toBe(fallback);
    if (lang !== "en") expect(liveToolLabel(call("Bash", { description: "Review build logs" }))).toBe(fallback);
  });

  it("keeps only a short basename without cutting an emoji in half", () => {
    expect(liveToolLabel(call("Read", { file_path: "/example/" + "a".repeat(30) + "🚀.txt" })))
      .toBe("正在读文件 · " + "a".repeat(30) + "🚀…");
  });
});

const tool = (id: string, name: string, result = false): ToolStep => ({
  kind: "tool", id, use: { ...call(name, {}), id },
  result: result ? { id: id + "-result", seq: 2, role: "user", kind: "tool_result", is_error: true } : undefined,
  images: [],
});
const group = (children: WorkGroupNode["children"], live = true): WorkGroupNode => ({ kind: "group", id: "group", children, live });
const step = (s: Step) => ({ kind: "step" as const, step: s });

describe("live progress", () => {
  it("uses the latest pending call and counts matching results across runs, including errors", () => {
    const first = group([step(tool("first", "Grep", true)), step(tool("older", "Bash"))], false);
    const second = group([step(tool("parallel-call", "Read")), step(tool("newest-running", "Edit")), step(tool("fast-call", "WebSearch", true))]);
    const g = group([first, second, step(tool("child:session", "Agent", true)), step(tool("subagent:card", "Agent"))]);
    expect(liveActivity(g, "Thinking…")).toEqual({ label: "正在改文件", calls: 5, completed: 2 });
    expect(liveActivity(group([first]), "Thinking…")).toEqual({ label: "Thinking…", calls: 2, completed: 1 });
  });

  it("preserves the server's completed count when a folded range opens", () => {
    const fold: Step = { kind: "fold", id: "fold", item: { id: "fold", seq: 1, role: "assistant", kind: "fold", fold: { through_seq: 30, items: 30, tools: 8, thoughts: 0 } } };
    const tail = [step(tool("known-done", "Grep", true)), step(tool("known-active", "Read"))];
    const unfolded = Array.from({ length: 8 }, (_, i) => step(tool("earlier-" + i, "Edit", true)));
    const expected = { label: "正在读文件", calls: 10, completed: 9 };
    expect(liveActivity(group([step(fold), ...tail]), "Working…")).toEqual(expected);
    expect(liveActivity(group([...unfolded, ...tail]), "Working…")).toEqual(expected);
  });
});
