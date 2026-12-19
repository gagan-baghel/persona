// What the chat on every first screen reads from lib/tool-detail.ts: a Codex patch as a diff, a tool's base name, the
// questions an AskUserQuestion or ask_user asked, and a long text without the mark the hub adds where it cut it. Their
// own file so that the rest of tool-detail.ts (the password cards, the answer parsing, the permission card's fields)
// loads with the cards that draw it, not on the first screen.
import type { Op } from "./diff-lines";
import { parseDiff } from "./files";

const s = (v: unknown) => (typeof v === "string" ? v.trim() : "");

/** A Codex file change (the hub maps it to an Edit with `diff`): one block per hunk; a new or deleted file the hub
 *  sends as its whole content (no hunks) is all added, or all removed when `change` is `delete` (Android patchDiff). */
export function patchDiffs(patch: string, change?: string): Op[][] {
  if (!patch.split("\n").some((l) => l.startsWith("@@"))) {
    if (!patch) return [];
    return [patch.replace(/\n$/, "").split("\n").map((text) => ({ kind: change === "delete" ? ("del" as const) : ("add" as const), text }))];
  }
  const out: Op[][] = [];
  for (const l of parseDiff(patch)) {
    if (l.kind === "hunk") out.push([]);
    else if (l.kind === "add" || l.kind === "del" || l.kind === "context") out[out.length - 1].push({ kind: l.kind === "context" ? "same" : l.kind, text: l.text });
  }
  return out.filter((d) => d.length);
}

/** The base name of a tool: an MCP tool's own name (mcp__persona__ask_user → ask_user). */
export function baseToolName(name: string): string {
  return name.startsWith("mcp__") ? (name.split("__").pop() ?? name) : name;
}

export interface ToolQuestion {
  question: string;
  header?: string;
  multiSelect: boolean;
  options: { label: string; description?: string }[];
}

/** The questions an AskUserQuestion / ask_user call asked (empty when its input has none). */
export function toolQuestions(input: Record<string, unknown> | undefined): ToolQuestion[] {
  const qs = Array.isArray(input?.questions) ? (input.questions as unknown[]) : [];
  return qs.flatMap((raw) => {
    const q = (raw ?? {}) as Record<string, unknown>;
    // kept untrimmed: the hub writes the answer with the raw strings (`- <question> → <answer>`), so matching needs them
    const question = typeof q.question === "string" ? q.question : "";
    if (!question.trim()) return [];
    const options = (Array.isArray(q.options) ? (q.options as unknown[]) : []).flatMap((o) => {
      const opt = (typeof o === "string" ? { label: o } : (o ?? {})) as Record<string, unknown>;
      const label = typeof opt.label === "string" ? opt.label : "";
      return label.trim() ? [{ label, description: s(opt.description) || undefined }] : [];
    });
    return [{ question, header: s(q.header) || undefined, multiSelect: q.multiSelect === true || q.multi_select === true, options }];
  });
}

/** The note the hub appends where it cut a long text for the page (`\n…` then the hub's Chinese "truncated, … N bytes in all"). */
const CUT_MARK = "\n…（已截断"; // i18n-ignore: matches the hub's text

/** A cut text without the hub's note (the "Show all" button says it instead). */
export function withoutCutMark(text: string): string {
  const at = text.lastIndexOf(CUT_MARK);
  if (at < 0) return text;
  return text.slice(0, at > 0 && text[at - 1] === "\r" ? at - 1 : at);
}
