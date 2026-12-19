import { t } from "../../i18n";
import { replaceContextBlocks, stripLeadingContextBlocks } from "../../lib/compatibility";
import { safeWebURL } from "../../lib/format";
import { sourceMetadataKind } from "../../lib/message-source";
import { parseSystemEventSummary } from "./system-event-summary";

type SectionKind = "report" | "latest" | "question" | "evidence";
type Section = { kind: SectionKind; text: string };

export interface SupervisionTask {
  title: string;
  id?: string;
  url?: string;
  signal: string;
  estimatedMinutes?: number;
  machine?: string;
  session?: string;
  origin?: { id: string; title?: string; url?: string };
  sections: Section[];
}

/** A supervision digest as tasks. A stored one is a digest too long to deliver whole: the server kept it and the
 *  conversation holds its header and the start of its text (server/internal/assistant/event_payload_relay.go). */
export interface SupervisionPrompt {
  /** How many tasks the digest's title counts. */
  count: number;
  /** Every task, or for a stored digest the ones its kept start holds: fewer than `count` when the rest were cut. */
  tasks: SupervisionTask[];
  stored: boolean;
}

const SIGNALS = new Set([
  "all_stopped", "ask", "check", "decision_reply", "estimate_due", "failed", "idle", "inbox",
  "interrupted", "needs_you", "no_progress", "orphaned", "overdue", "park_decided", "parked_due",
  "parked_summary", "pr_conflict", "pr_event", "pr_merged", "report", "review", "review_nudge",
  "stalled", "started", "stuck", "timed_out", "todo_ready", "unjudged",
]);

export function supervisionTriggerLabel(task: SupervisionTask): string {
  if (task.estimatedMinutes !== undefined) return t("chat-supervision.estimate_due_minutes", { minutes: task.estimatedMinutes });
  const signal = SIGNALS.has(task.signal) ? task.signal : "unknown";
  return t(`chat-supervision.signal_${signal}`);
}

// Wire literals from server/internal/prompts/assistant/supervise.md. The frame is shared across
// languages. Individual fields such as the estimate can come from localized templates.
const HEADER = /^📋 督办：你派出去的任务有 (\d+) 个要你处理$/u; // i18n-ignore
const INTRO = "（这是 Persona 的督办消息，不是用户发的。"; // i18n-ignore
const MARKER = /^<persona-supervision level="(?:info|triage|user)"\s*\/>$/;
// A task with several signals in one digest (prompt_context_dedup, #24136) has no signal in its line: each comes on a
// "   - signal=…：" line under it, with that signal's reason.
const ENTRY = /^(?<index>\d+)\. (?:任务)?「(?<title>.+?)」（(?:(?<id>[\w:-]+)(?:，(?=signal=)|(?=[，）])))?(?:signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?)?(?:，audience=[a-z_]+)?(?:，链接 (?<url>[^\s，]+?))?(?:，来源对话：(?:「(?<originTitle>.*?)」（(?<namedOrigin>[\w.:-]+)）|(?<origin>[\w.:-]+))(?:，链接 (?<originURL>[^\s，]+?))?)?）：(?<reason>.*)$/u; // i18n-ignore
const GROUPED_SIGNAL = /^   - signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?：(?<reason>.*)$/u; // i18n-ignore
const ROUND_MARKER = /^<persona-supervision-round\s*\/>$/;
const AGENT_TAIL = /(?:；在 (?<machine>[^；\n]+?))?(?: session_id=(?<session>[\w.:-]+))?(?:；已返工 \d+ 轮)?$/u; // i18n-ignore
const ESTIMATE = /预估 (\d+) 分钟|\bexpected (\d+) minutes?\b|見積もりは (\d+) 分/u; // i18n-ignore: estimate_due.md
// Omitted sections still mark boundaries for the sections shown in the report.
const SECTIONS: readonly [RegExp, SectionKind?, number?][] = [
  [/^最初的要求（[^）]* 用户原话）：/u], // i18n-ignore
  [/^它说：/u, "report"], // i18n-ignore
  [/^- signal=[a-z][a-z0-9_]*(?:\+report)?：/u], // i18n-ignore: the next signal of a grouped task
  [/^Agent 最后说的：/u, "latest"], // i18n-ignore
  [/^它在问：/u, "question"], // i18n-ignore
  [/^- 卡片 interaction_id=[^\s（]+（.*）：/u, "question", 5], // i18n-ignore
  [/^它给的证据：/u, "evidence"], // i18n-ignore
  [/^它交回的文件（.*）：/u], // i18n-ignore
  [/^它自己填的收尾记录（.*?）：/u, "report"], // i18n-ignore
  [/^(?:验收标准用 todo_get|验收标准：|所属需求：|已满足前置：|待办备注|这件事的由来|范围调整时已去掉的标准|上次结论|收件箱事件|后台督办对话推荐|leader 推荐|当时发给用户的决定|这个任务已经定下的事|启动标签最后几行|还能重试|独立评审|只读漂移检查参考)/u], // i18n-ignore
];

function sectionAt(line: string, index: number) {
  if (!line.startsWith("   ")) return [];
  const content = line.slice(3);
  for (const [pattern, kind, indent = 3] of SECTIONS) {
    const prefix = pattern.exec(content)?.[0];
    if (prefix) return [{ index, kind, indent, first: content.slice(prefix.length).trimStart() }];
  }
  return [];
}

function readSections(lines: string[], markers: ReturnType<typeof sectionAt>): Section[] {
  return markers.flatMap(({ index, kind, indent, first }, position) => {
    if (!kind) return [];
    const pad = " ".repeat(indent);
    const body = [first, ...lines.slice(index + 1, markers[position + 1]?.index).map((line) => line.startsWith(pad) ? line.slice(indent) : line)]
      .join("\n");
    const text = replaceContextBlocks(body, () => "")
      .replace(/^<persona-supervision(?:-round)?(?: [^>\n]+)?\s*\/>$/gm, "").replace(/^\n+/u, "").trimEnd();
    if (!text) return [];
    return [{ kind, text }];
  });
}

function mergedPREvidence(reason: string): string {
  return [...new Set(reason.match(/https?:\/\/[^\s、，（）()<>]+\/pull\/\d+\b/gi))]
    .map((url) => safeWebURL(url))
    .filter(Boolean)
    .map((url) => "- " + url).join("\n");
}

function readTasks(lines: string[], stored: boolean): SupervisionTask[] | undefined {
  // A stored digest's kept start ends wherever its byte budget did, usually inside a line (the whole text is at least
  // four times the budget). A cut line is kept only for a task's title and signal; any other is dropped, so a half
  // link or a half report never shows. A task whose cut line misses even its signal is left out.
  let cut = -1;
  if (stored) {
    const tail = lines.at(-1) ?? "";
    if (ENTRY.test(tail) || GROUPED_SIGNAL.test(tail)) cut = lines.length - 1;
    else lines = lines.slice(0, -1);
  }
  const entries = lines.flatMap((line, index) => {
    const fields = ENTRY.exec(line)?.groups;
    return fields ? [{ index, fields }] : [];
  });
  if (entries.some(({ fields }, i) => Number(fields.index) !== i + 1)) return undefined;

  const tasks: SupervisionTask[] = [];
  for (const [position, { index, fields }] of entries.entries()) {
    const body = lines.slice(index + 1, entries[position + 1]?.index);
    const grouped = fields.signal ? undefined : GROUPED_SIGNAL.exec(body[0] ?? "")?.groups;
    const signal = fields.signal ?? grouped?.signal;
    if (!signal) {
      if (index === cut) break;
      return undefined;
    }
    const markers = body.flatMap(sectionAt);
    const reason = grouped ? grouped.reason : [fields.reason, ...(stored ? [] : body.slice(0, markers[0]?.index))].join("\n").trimEnd();
    // A cut reason can end inside a computer's name, a session id or a pull request's number: none of them is read.
    const whole = (grouped ? index + 1 : index) !== cut;
    const agent = whole ? AGENT_TAIL.exec(reason)?.groups : undefined;
    const estimate = signal === "estimate_due" ? ESTIMATE.exec(reason) : undefined;
    const origin = fields.namedOrigin || fields.origin;
    const sections = readSections(body, markers);
    const prs = whole && signal === "pr_merged" && mergedPREvidence(reason);
    if (prs) sections.push({ kind: "evidence", text: prs });
    tasks.push({
      title: fields.title,
      id: fields.id,
      url: safeWebURL(fields.url),
      signal,
      estimatedMinutes: estimate ? Number(estimate[1] ?? estimate[2] ?? estimate[3]) : undefined,
      machine: agent?.machine,
      session: agent?.session,
      origin: origin ? { id: origin, title: fields.originTitle, url: safeWebURL(fields.originURL) } : undefined,
      sections,
    });
  }
  return tasks;
}

/** The digest's frame, or undefined when it is not one (any other source, an unfamiliar header). */
function digestLines(raw: string): { count: number; lines: string[]; marker: number } | undefined {
  const metadata = sourceMetadataKind(raw);
  if (metadata.found && metadata.kind !== "supervision") return undefined;
  const lines = stripLeadingContextBlocks(raw).trim().split(/\r?\n/u);
  const count = Number(HEADER.exec(lines[0])?.[1]);
  if (!count || !lines[1]?.startsWith(INTRO)) return undefined;
  return { count, lines, marker: lines.findIndex((line, i) => i >= 2 && MARKER.test(line)) };
}

/** An incomplete or unfamiliar frame is not read: the caller shows its words (supervisionFallbackText). */
export function readSupervisionPrompt(raw: string): SupervisionPrompt | undefined {
  const frame = digestLines(raw);
  if (!frame || frame.marker < 0) return undefined;
  const { count, lines, marker } = frame;
  const inline = readTasks(lines.slice(marker + 1), false);
  if (inline?.length === count) return { count, tasks: inline, stored: false };

  // Stored: the header, then the server's summary of the kept text, whose excerpt is the digest's start.
  const rest = lines.slice(marker + 1).filter((line) => !ROUND_MARKER.test(line)).join("\n").trim();
  const summary = parseSystemEventSummary(rest);
  if (summary?.source !== "supervision") return undefined;
  const tasks = readTasks(summary.excerpt.split(/\r?\n/u), true);
  return tasks?.length && tasks.length <= count ? { count, tasks, stored: true } : undefined;
}

/** The tasks of a supervision digest (a stored one's may be only its first), or undefined when it is not one. */
export function parseSupervisionPrompt(raw: string): SupervisionTask[] | undefined {
  return readSupervisionPrompt(raw)?.tasks;
}

const MARKUP_LINE = /^<persona-supervision(?:-round)?(?:\s[^>\n]*)?\s*\/>$/u;

/** A digest no reader understands, as words for a person: its title and what follows the envelope written for the
 *  model, without context blocks or markers. Any other text loses only those. */
export function supervisionFallbackText(raw: string): { title?: string; body: string } {
  const lines = replaceContextBlocks(raw, () => "").trim().split(/\r?\n/u);
  let title: string | undefined;
  let body = lines;
  if (HEADER.test(lines[0] ?? "")) {
    title = lines[0];
    const marker = lines.findLastIndex((line, i) => i >= 1 && i <= 6 && MARKUP_LINE.test(line.trim()));
    body = lines.slice(marker >= 0 ? marker + 1 : lines[1]?.startsWith(INTRO) ? 2 : 1);
  }
  const text = body.filter((line) => !MARKUP_LINE.test(line.trim())).join("\n").replace(/\n{3,}/gu, "\n\n").trim();
  return { title, body: text };
}
