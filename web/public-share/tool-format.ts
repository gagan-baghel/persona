// Pure, CSP-safe formatter that turns raw tool call JSON on public Agent share pages
// into readable action summaries with collapsed output details while preserving redaction markers.
import type { Translator } from "./i18n";
import type { Execution } from "./types";

type ToolExecution = Extract<Execution, { kind: "tool" }>;

export interface ToolPresentation {
  /** Localized action verb (e.g. "Ran", "Read", "Edited", "Called"). */
  verb: string;
  /** Cleaned tool display label when using the generic "Called" verb. */
  toolLabel?: string;
  /** Primary inline argument shown in monospace next to the verb. */
  target?: string;
  /** Optional short caption (for example a shell command's description). */
  note?: string;
  /** Secondary arguments formatted for the collapsed details disclosure. */
  extraArgs?: string;
  /** Formatted non-empty tool outputs for the collapsed details disclosure. */
  outputs: string[];
  /** True when the call has no result entry at all (still running, interrupted, or result never arrived). */
  unfinished: boolean;
  /** True when tool output indicates an error, refusal, or non-zero exit. */
  failed: boolean;
  /** Concise single-line failure excerpt shown in the summary when failed. */
  failureSummary?: string;
}

const COMMAND_TOOLS = new Set(["bash", "exec_command", "shell", "powershell", "run_command", "terminal"]);
const READ_TOOLS = new Set(["read", "read_file", "readfile", "view_file", "cat"]);
const EDIT_TOOLS = new Set(["edit", "multiedit", "multi_edit", "notebookedit", "edit_file", "str_replace_editor", "apply_patch"]);
const CREATE_TOOLS = new Set(["write", "write_file", "create_file", "write_to_file"]);
const SEARCH_TOOLS = new Set(["grep", "glob", "search", "websearch", "web_search", "find_by_name", "grep_search"]);
const LIST_TOOLS = new Set(["ls", "list_dir", "list_files", "list_directory"]);
const VISIT_TOOLS = new Set(["webfetch", "web_fetch", "fetch_url", "fetch"]);

const PRIORITY_ARG_KEYS = [
  "command",
  "cmd",
  "file_path",
  "path",
  "file",
  "notebook_path",
  "pattern",
  "query",
  "q",
  "url",
  "target",
  "pkg",
  "title",
  "name",
  "id",
];

const ERROR_PATTERNS: readonly RegExp[] = [
  /^\s*(?:error|fatal|exception|panic|traceback\b)/i,
  /\bexit\s+(?:status|code)\s+[1-9]\d*\b/i,
  /\b(?:permission\s+denied|command\s+failed|command\s+not\s+found|no\s+such\s+file|enoent|eacces|eperm)\b/i,
  /\b(?:blocked\s+by|refused\s+by|denied\s+by|not\s+allowed|classifier\s+refused)\b/i,
  /^FAIL\t/m,
];

function trimStr(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function positiveInt(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? Math.trunc(value) : null;
}

function commandOf(obj: Record<string, unknown>): string {
  if (Array.isArray(obj.command)) {
    return obj.command.map((part) => String(part ?? "")).join(" ").trim();
  }
  return trimStr(obj.command) || trimStr(obj.cmd);
}

function filePathOf(obj: Record<string, unknown>): string {
  return trimStr(obj.file_path) || trimStr(obj.path) || trimStr(obj.file) || trimStr(obj.notebook_path);
}

function formatReadableName(rawName: string): string {
  const trimmed = rawName.trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("mcp__")) {
    const parts = trimmed.slice(5).split("__").filter(Boolean);
    if (parts.length >= 2) {
      const server = parts[0].replace(/_/g, " ");
      const tool = parts.slice(1).join(" · ").replace(/_/g, " ");
      return `${server} · ${tool}`;
    }
  }
  return trimmed;
}

function parseJsonObject(raw: string): Record<string, unknown> | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return null;
  try {
    const parsed: unknown = JSON.parse(trimmed);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>;
    }
  } catch {
    return null;
  }
  return null;
}

export function formatToolPayload(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if ((trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"))) {
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      return raw;
    }
  }
  return raw;
}

function formatRemainingArgs(obj: Record<string, unknown>, consumedKeys: Set<string>): string | undefined {
  const rest: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(obj)) {
    if (consumedKeys.has(key) || value === undefined || value === null || value === "") continue;
    rest[key] = value;
  }
  const entries = Object.entries(rest);
  if (entries.length === 0) return undefined;
  const allSimple = entries.every(([, v]) => typeof v === "string" || typeof v === "number" || typeof v === "boolean");
  if (allSimple) {
    return entries
      .map(([k, v]) => {
        const str = String(v);
        return str.includes("\n") ? `${k}:\n${str}` : `${k}: ${str}`;
      })
      .join("\n");
  }
  try {
    return JSON.stringify(rest, null, 2);
  } catch {
    return undefined;
  }
}

function firstScalarSummary(obj: Record<string, unknown>, consumedKeys: Set<string>): string | undefined {
  for (const key of PRIORITY_ARG_KEYS) {
    if (!Object.hasOwn(obj, key)) continue;
    const val = obj[key];
    if (Array.isArray(val) && key === "command") {
      const joined = val.map((x) => String(x ?? "")).join(" ").trim();
      if (joined) {
        consumedKeys.add(key);
        return joined;
      }
    }
    if (typeof val === "string" && val.trim()) {
      consumedKeys.add(key);
      return val.trim();
    }
    if (typeof val === "number" || typeof val === "boolean") {
      consumedKeys.add(key);
      return `${key}=${String(val)}`;
    }
  }
  const parts: string[] = [];
  for (const [key, val] of Object.entries(obj)) {
    if (parts.length >= 2) break;
    if (typeof val === "string" && val.trim() && !val.includes("\n") && val.trim().length <= 80) {
      consumedKeys.add(key);
      parts.push(`${key}=${val.trim()}`);
    } else if (typeof val === "number" || typeof val === "boolean") {
      consumedKeys.add(key);
      parts.push(`${key}=${String(val)}`);
    }
  }
  return parts.length > 0 ? parts.join(" · ") : undefined;
}

function detectFailure(outputs: readonly string[]): { failed: boolean; summary?: string } {
  for (const out of outputs) {
    const trimmed = out.trim();
    if (!trimmed) continue;
    const matched = ERROR_PATTERNS.some((re) => re.test(trimmed));
    if (!matched) continue;
    const lines = trimmed
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    const preferred =
      lines.find((line) => ERROR_PATTERNS.some((re) => re.test(line))) ?? lines[0] ?? trimmed;
    const concise = preferred.length > 140 ? `${preferred.slice(0, 137).trimEnd()}…` : preferred;
    return { failed: true, summary: concise };
  }
  return { failed: false };
}

export function formatToolSummary(item: ToolExecution, t: Translator): ToolPresentation {
  const resultEntries = Array.isArray(item.results) ? item.results : [];
  const outputs = resultEntries
    .map((res) => formatToolPayload(res.text))
    .filter((text) => text.trim().length > 0);
  // No result entry means the call never finished from the share's perspective;
  // a result that only formats to empty text still counts as a completed call.
  const unfinished = resultEntries.length === 0;
  const failure = detectFailure(outputs);
  const normalized = item.name.trim().toLowerCase();
  const obj = parseJsonObject(item.arguments);
  const consumed = new Set<string>();

  if (!obj) {
    const rawArg = item.arguments.trim();
    const isShortSingleLine = rawArg.length > 0 && !rawArg.includes("\n") && rawArg.length <= 140;
    return {
      verb: t("public-share.tool_verb_call"),
      toolLabel: formatReadableName(item.name),
      ...(isShortSingleLine ? { target: rawArg } : {}),
      ...(!isShortSingleLine && rawArg ? { extraArgs: rawArg } : {}),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (COMMAND_TOOLS.has(normalized)) {
    const cmd = commandOf(obj);
    if (cmd) {
      consumed.add("command");
      consumed.add("cmd");
    }
    const desc = trimStr(obj.description);
    if (desc) consumed.add("description");
    return {
      verb: t("public-share.tool_verb_run"),
      ...(cmd ? { target: cmd } : {}),
      ...(desc && desc !== cmd ? { note: desc } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (READ_TOOLS.has(normalized)) {
    const file = filePathOf(obj);
    if (file) {
      consumed.add("file_path");
      consumed.add("path");
      consumed.add("file");
    }
    const offset = positiveInt(obj.offset);
    const limit = positiveInt(obj.limit);
    let target = file;
    if (file && offset !== null && limit !== null && limit > 0) {
      consumed.add("offset");
      consumed.add("limit");
      const start = Math.max(1, offset);
      target = `${file}:${start}-${start + limit - 1}`;
    } else if (file && offset !== null) {
      consumed.add("offset");
      target = `${file}:${offset}`;
    }
    return {
      verb: t("public-share.tool_verb_read"),
      ...(target ? { target } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (EDIT_TOOLS.has(normalized)) {
    const file = filePathOf(obj);
    if (file) {
      consumed.add("file_path");
      consumed.add("path");
      consumed.add("file");
      consumed.add("notebook_path");
    }
    return {
      verb: t("public-share.tool_verb_edit"),
      ...(file ? { target: file } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (CREATE_TOOLS.has(normalized)) {
    const file = filePathOf(obj);
    if (file) {
      consumed.add("file_path");
      consumed.add("path");
      consumed.add("file");
    }
    return {
      verb: t("public-share.tool_verb_create"),
      ...(file ? { target: file } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (SEARCH_TOOLS.has(normalized)) {
    const pattern = trimStr(obj.pattern) || trimStr(obj.query) || trimStr(obj.q);
    const scope = trimStr(obj.path) || trimStr(obj.glob);
    if (pattern) {
      consumed.add("pattern");
      consumed.add("query");
      consumed.add("q");
    }
    if (scope) {
      consumed.add("path");
      consumed.add("glob");
    }
    const target = [pattern, scope].filter(Boolean).join(" · ");
    return {
      verb: t("public-share.tool_verb_search"),
      ...(target ? { target } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (LIST_TOOLS.has(normalized)) {
    const dir = trimStr(obj.path) || trimStr(obj.dir) || trimStr(obj.directory);
    if (dir) {
      consumed.add("path");
      consumed.add("dir");
      consumed.add("directory");
    }
    return {
      verb: t("public-share.tool_verb_list"),
      ...(dir ? { target: dir } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  if (VISIT_TOOLS.has(normalized)) {
    const url = trimStr(obj.url);
    if (url) consumed.add("url");
    return {
      verb: t("public-share.tool_verb_visit"),
      ...(url ? { target: url } : {}),
      extraArgs: formatRemainingArgs(obj, consumed),
      outputs,
      unfinished,
      failed: failure.failed,
      ...(failure.summary ? { failureSummary: failure.summary } : {}),
    };
  }

  const target = firstScalarSummary(obj, consumed);
  return {
    verb: t("public-share.tool_verb_call"),
    toolLabel: formatReadableName(item.name),
    ...(target ? { target } : {}),
    extraArgs: formatRemainingArgs(obj, consumed),
    outputs,
    unfinished,
    failed: failure.failed,
    ...(failure.summary ? { failureSummary: failure.summary } : {}),
  };
}
