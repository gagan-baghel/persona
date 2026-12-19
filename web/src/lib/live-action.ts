// Formatting for the live capsule and its tool rows. Keep it behind the chat's lazy capsule.
import { currentLanguage, t } from "../i18n";
import { isChildSessionStep } from "./child-cards";
import { fileName } from "./files";
import { isNestedSubagentStep } from "./tasks";
import { baseToolName } from "./tool-detail";
import { readPersonaToolCall } from "./persona-tool-call";
import { isPersonaTool, mcpServer } from "./turns";
import type { Item } from "./types";
import type { ToolStep, WorkGroupNode, WorkNode } from "./work-groups";

type Input = Record<string, unknown>;
type Kind = "read" | "edit" | "write" | "source" | "command" | "github" | "github_update" | "git" | "git_update" | "test"
  | "mail" | "mail_send" | "lark" | "lark_send" | "phone" | "web_search" | "web_read" | "agent";

const READ = new Set(["read", "notebookread", "view_file", "read_file"]);
const EDIT = new Set(["edit", "multiedit", "notebookedit", "apply_patch", "edit_file", "replace_file_content", "multi_replace_file_content"]);
const WRITE = new Set(["write", "write_file", "write_to_file"]);
const SEARCH = new Set(["grep", "glob", "ls", "lsp", "grep_search", "find_by_name", "list_directory"]);
const COMMAND = new Set(["bash", "shell", "exec_command", "powershell", "run_command", "execute_command"]);
const WEB_SEARCH = new Set(["websearch", "web_search", "search_web"]);
const WEB_READ = new Set(["webfetch", "web_fetch", "read_url_content"]);

const textOf = (value: unknown): string => typeof value === "string" ? value.trim() : "";

function compactSummary(input: Input): string {
  const summary = textOf(input.toolSummary) || textOf(input.description);
  if (!summary || [...summary].length > 28 || /^(?:[/~\\]|[a-z]:[/\\])|[\p{C}\p{Zl}\p{Zp}]|(?:\.\.\.|…)$/iu.test(summary)) return "";
  const language = currentLanguage();
  if (language === "en") return summary;
  // Unmarked prose is only usable when its script offers enough evidence. Han alone cannot identify Japanese.
  const kana = /[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(summary);
  if ((language === "zh-Hans" && kana) || (language === "ja" && !kana)) return "";
  const local = summary.match(/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/gu)?.length ?? 0;
  const latin = summary.match(/\p{Script=Latin}+/gu)?.length ?? 0;
  return (language === "zh-Hans" || language === "ja") && local >= Math.max(2, latin * 2) ? summary : "";
}

function withTarget(kind: Kind, rawTarget = ""): string {
  const action = t(`chat-live-action.${kind}`);
  const chars = [...rawTarget.replace(/[\s\p{C}]+/gu, " ").trim()];
  const target = chars.length > 32 ? chars.slice(0, 31).join("").trimEnd() + "…" : chars.join("");
  return target ? t("chat-live-action.target", { action, target }) : action;
}

function shellWords(raw: string): string[] {
  raw = raw.trim();
  const words: string[] = [];
  for (let i = 0; i < 3; i++) {
    const word = /^[ \t]*(?:"([^"\r\n]+)"|'([^'\r\n]+)'|([^\s"';&|<>]+))(?=\s|[;&|<>]|$)/.exec(raw);
    if (!word) break;
    words.push(word[1] ?? word[2] ?? word[3]);
    raw = raw.slice(word[0].length);
  }
  return words;
}

function commandKind(input: Input): Kind {
  const command = input.command ?? input.cmd ?? input.CommandLine;
  let words = Array.isArray(command) ? command.map(textOf) : shellWords(textOf(command));
  const executable = (word = "") => fileName(word).toLowerCase().replace(/\.exe$/, "");
  if (["bash", "sh", "zsh"].includes(executable(words[0])) && /^-(?:l?c|cl)$/.test(words[1] ?? "") && words[2]) {
    words = shellWords(words[2]);
  }
  const [head, subcommand, operation] = words;
  const exe = executable(head);
  if (exe === "gh" || exe === "github-gh") {
    return ["create", "edit", "close", "reopen", "comment", "merge", "review", "delete", "enable", "disable"].includes(operation)
      ? "github_update" : "github";
  }
  if (exe === "git") {
    return ["show", "log", "diff", "status", "blame", "rev-parse", "ls-files", "grep"].includes(subcommand) ? "git" : "git_update";
  }
  if (["pytest", "vitest", "jest", "ctest", "go-test"].includes(exe)
    || (["go", "cargo", "swift", "npm", "pnpm", "yarn", "bun", "dotnet", "make", "xcodebuild"].includes(exe)
      && (subcommand === "test" || (subcommand === "run" && operation === "test")))) return "test";
  if (["rg", "grep", "ag", "find", "fd"].includes(exe)) return "source";
  if (["cat", "head", "tail", "bat"].includes(exe)) return "read";
  if (exe === "lark-cli") return "lark";
  return "command";
}

function sourceKind(name: string, tool: string): Kind | undefined {
  const server = mcpServer(name)?.toLowerCase().replace(/^plugin_/, "");
  const family = !server || isPersonaTool(name) ? tool.split("_")[0] : server;
  const sending = /(?:^|_)(?:send|reply|forward|post)(?:_|$)/.test(tool);
  if (family === "github" || family === "github-mcp-server") {
    return /(?:^|_)(?:create|update|add|delete|merge|write)(?:_|$)/.test(tool) ? "github_update" : "github";
  }
  if (family === "mail" || family === "gmail" || family === "outlook") return sending ? "mail_send" : "mail";
  if (family === "lark" || family === "larkcli" || family === "feishu") return sending ? "lark_send" : "lark";
  if (family === "phone") return "phone";
  if (["browser", "playwright", "chrome-devtools"].includes(family)) return "web_read";
  return undefined;
}

/** A real tool's activity; internal prose only helps when short and in the interface language. */
export function liveToolLabel(use: Item): string {
  const { name = "", input = {} } = readPersonaToolCall(use);
  const tool = baseToolName(name).toLowerCase();
  const source = sourceKind(name, tool);
  if (source) return withTarget(source);
  if (READ.has(tool) || EDIT.has(tool) || WRITE.has(tool)) {
    const kind = READ.has(tool) ? "read" : EDIT.has(tool) ? "edit" : "write";
    const path = textOf(input.file_path) || textOf(input.notebook_path) || textOf(input.path) || textOf(input.AbsolutePath);
    return withTarget(kind, path && fileName(path));
  }
  if (SEARCH.has(tool)) return withTarget("source");
  if (COMMAND.has(tool)) {
    const kind = commandKind(input);
    return kind === "command" ? compactSummary(input) || withTarget(kind) : withTarget(kind);
  }
  if (WEB_SEARCH.has(tool)) return withTarget("web_search");
  if (WEB_READ.has(tool)) {
    try {
      const url = new URL(textOf(input.url));
      if (url.protocol === "https:" || url.protocol === "http:") return withTarget("web_read", url.hostname);
    } catch {
      // An incomplete or invalid URL has no usable target.
    }
    return withTarget("web_read");
  }
  if (tool === "agent" || tool === "task" || tool === "workflow") {
    return withTarget("agent", compactSummary(input) || (tool === "workflow" ? textOf(input.workflow) || textOf(input.name) : ""));
  }
  return compactSummary(input) || t("lib-work-groups.working");
}

interface ToolProgress {
  calls: number;
  completed: number;
  active?: ToolStep;
}

function collect(nodes: readonly WorkNode[], progress: ToolProgress, active: boolean) {
  for (let i = nodes.length - 1; i >= 0; i--) {
    const node = nodes[i];
    if (node.kind === "group") {
      collect(node.children, progress, active && node.live);
      continue;
    }
    const step = node.step;
    if (step.kind === "fold") {
      // The transcript pairs calls with results before folding. Its count survives opening the range.
      const calls = step.item.fold?.tools ?? 0;
      progress.calls += calls;
      progress.completed += calls;
    }
    if (step.kind !== "tool" || isChildSessionStep(step) || isNestedSubagentStep(step)) continue;
    progress.calls++;
    if (step.result) progress.completed++;
    else if (active && !progress.active) progress.active = step;
  }
}

/** Progress of the trace already in view, including paired calls counted by the server in folded ranges. */
export function liveActivity(group: WorkGroupNode, fallback: string) {
  const progress: ToolProgress = { calls: 0, completed: 0 };
  collect(group.children, progress, group.live);
  return {
    label: progress.active ? liveToolLabel(progress.active.use) : fallback,
    calls: progress.calls,
    completed: progress.completed,
  };
}
