import type { JsonObject, JsonValue, TranscriptItem } from './Domain';
import { parseMarkdownEntityRoute, safeHttpUrl } from './Markdown.ts';
import { legacyContextTag } from './WireCompatibility.ts';

const contextPattern = '<(persona-context|' + legacyContextTag + ')\\b([^>]*)>([\\s\\S]*?)<\\/\\1>';
const leadingContext = new RegExp('^\\s*' + contextPattern + '\\s*');
const contextBlocks = new RegExp(contextPattern, 'g');

function object(value: JsonValue | undefined): JsonObject | undefined {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

function text(value: JsonValue | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function sourceFromContext(raw: string): JsonObject | null | undefined {
  let body = raw;
  for (let match = leadingContext.exec(body); match; match = leadingContext.exec(body)) {
    if (/\bkind="message-source"/.test(match[2])) {
      try { return object(JSON.parse(match[3]) as JsonValue) || null; }
      catch { return null; }
    }
    body = body.slice(match[0].length);
  }
  return undefined;
}

export function supervisionBody(raw: string): string {
  let body = raw;
  for (let match = leadingContext.exec(body); match; match = leadingContext.exec(body)) {
    body = body.slice(match[0].length);
  }
  return body.trim();
}

export interface SupervisionInput {
  readonly text: string;
  readonly conversation: string;
}

export interface SupervisionRun {
  readonly status: 'running' | 'done' | 'stopped';
  readonly model: string;
}

export interface SupervisionActivity extends SupervisionInput, SupervisionRun {}

export function supervisionInput(item: TranscriptItem, enabled: boolean): SupervisionInput | undefined {
  if (!enabled || item.kind !== 'text' || item.role !== 'user') return undefined;
  const raw = item.text || '';
  const injected = object(item.injected);
  const explicit = object(item.source);
  if (injected?.kind === 'task_notice') return undefined;
  if (!text(explicit?.kind) && (item.client_msg_id || item.from)) return undefined;
  const source = text(explicit?.kind) ? explicit : sourceFromContext(raw);
  if (source !== undefined &&
    (!source || source.kind !== 'supervision' || source.author === 'user' ||
      source.owner_subscribed === true || source.owner_quoted === true)) return undefined;
  if (!source && injected?.state !== 'supervise') {
    const lines = supervisionBody(raw).split(/\r?\n/u);
    if (!HEADER.test(lines[0]) || !lines.slice(1, 4).some((line: string): boolean =>
      line.startsWith(INTRO) || line === LEGACY_INTRO)) return undefined;
  }
  return { text: text(injected?.detail) || raw.trim() || text(injected?.line),
    conversation: text(source?.conversation_id) };
}

export function supervisionRun(items: readonly TranscriptItem[], running: boolean): SupervisionRun {
  let model = '';
  for (let index = items.length - 1; index >= 0; index--) {
    const item = items[index];
    if (item.role !== 'assistant' || item.kind !== 'text' || item.narration) continue;
    model = text(item.model);
    if (model) break;
  }
  const last = items[items.length - 1];
  return { status: running ? 'running' : last?.kind === 'provider_error' ||
    last?.is_error === true && last.role === 'assistant' && last.kind === 'text' ? 'stopped' : 'done', model: model };
}

function safeWebURL(raw: string | undefined): string | undefined {
  return raw && (safeHttpUrl(raw) || parseMarkdownEntityRoute(raw)) ? raw : undefined;
}

/** A Hub link under the paired base path can use the ordinary native entity router. */
export function supervisionLinkAddress(address: string, hubBase: string): string {
  const base = hubBase.replace(/\/+$/, '');
  if (!base || !address.startsWith(base + '/')) return address;
  const relative = address.slice(base.length);
  return parseMarkdownEntityRoute(relative) ? relative : address;
}

export function supervisionTaskAddress(task: SupervisionTask): string {
  return task.url || (task.id ? 'persona://task/' + encodeURIComponent(task.id) : '');
}

export function supervisionConversationAddress(id: string, current: string, url?: string): string {
  if (!id) return '';
  if (id === current && !url) return '';
  return url || '/persona/' + encodeURIComponent(id);
}

interface SupervisionMachineRef {
  id: string;
  title: string;
  manager?: string;
}

interface SupervisionSessionRef {
  id: string;
  session: string;
  machine: string;
  manager?: string;
}

export function supervisionSessionAddress(
  task: SupervisionTask, owner: string, machineRows: readonly SupervisionMachineRef[],
  sessions: readonly SupervisionSessionRef[]
): string {
  const session = task.session || '';
  if (!session) return '';
  const machines = machineRows.filter((machine: SupervisionMachineRef): boolean =>
    (!machine.manager || machine.manager === owner) && (machine.id === task.machine || machine.title === task.machine));
  const known = sessions.filter((candidate: SupervisionSessionRef): boolean => {
    if (candidate.manager && candidate.manager !== owner) return false;
    if (task.machine && candidate.machine !== task.machine &&
      !machines.some((machine: SupervisionMachineRef): boolean => machine.id === candidate.machine)) return false;
    const id = candidate.session || candidate.id;
    return id === session || (session.length >= 8 && id.startsWith(session));
  });
  const exact = known.filter((candidate: SupervisionSessionRef): boolean => (candidate.session || candidate.id) === session);
  const eligible = exact.length ? exact : known;
  if (eligible.length > 1) return '';
  const target = eligible[0];
  const machine = target?.machine || (machines.length === 1 ? machines[0].id : '');
  const id = target ? target.session || target.id : session;
  return machine ? 'persona://session/' + encodeURIComponent(machine) + '/' + encodeURIComponent(id) : '';
}

type SectionKind = "report" | "latest" | "question" | "evidence";
export interface SupervisionSection { kind: SectionKind; text: string; }

export interface SupervisionTask {
  title: string;
  id?: string;
  url?: string;
  signal: string;
  estimatedMinutes?: number;
  machine?: string;
  session?: string;
  origin?: { id: string; title?: string; url?: string };
  sections: SupervisionSection[];
}

const SIGNALS = new Set([
  "all_stopped", "ask", "check", "decision_reply", "estimate_due", "failed", "idle", "inbox",
  "interrupted", "needs_you", "no_progress", "orphaned", "overdue", "park_decided", "parked_due",
  "parked_summary", "pr_conflict", "pr_event", "pr_merged", "report", "review", "review_nudge",
  "stalled", "started", "stuck", "timed_out", "todo_ready", "unjudged",
]);

export function supervisionSignalKey(signal: string): string {
  return 'supervision_activity_signal_' + (SIGNALS.has(signal) ? signal : 'unknown');
}

// Wire literals from server/internal/prompts/assistant/supervise.md. The frame is shared across
// languages. Individual fields such as the estimate can come from localized templates.
const HEADER = /^📋 督办：你派出去的任务有 (\d+) 个要你处理$/u; // i18n-ignore
const INTRO = "（这是 Persona 的督办消息，不是用户发的。"; // i18n-ignore
const LEGACY_INTRO = "这是 Persona 的督办消息"; // i18n-ignore
const MARKER = /^<persona-supervision level="(?:info|triage|user)"\s*\/>$/;
const ENTRY = /^(?<index>\d+)\. (?:任务)?「(?<title>.+?)」（(?<id>[\w:-]+)?(?:，?signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?)?(?:，链接 (?<url>[^\s，]+?))?(?:，来源对话：(?:「(?<originTitle>.*?)」（(?<namedOrigin>[\w.:-]+)）|(?<origin>[\w.:-]+))(?:，链接 (?<originURL>[^\s，]+?))?)?）：(?<reason>.*)$/u; // i18n-ignore
const GROUP_SIGNAL = /^   - signal=([a-z][a-z0-9_]*)(?:\+report)?：(.*)$/u; // i18n-ignore
const AGENT_TAIL = /(?:；在 (?<machine>[^；\n]+?))?(?: session_id=(?<session>[\w.:-]+))?(?:；已返工 \d+ 轮)?$/u; // i18n-ignore
const ESTIMATE = /预估 (\d+) 分钟|\bexpected (\d+) minutes?\b|見積もりは (\d+) 分/u; // i18n-ignore: estimate_due.md
// Omitted sections still mark boundaries for the sections shown in the report.
const SECTIONS: readonly [RegExp, SectionKind?, number?][] = [
  [/^最初的要求（[^）]* 用户原话）：/u], // i18n-ignore
  [/^它说：/u, "report"], // i18n-ignore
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
  if (GROUP_SIGNAL.test(line)) return [{ index, kind: undefined, indent: 3, first: '' }];
  const content = line.slice(3);
  for (const [pattern, kind, indent = 3] of SECTIONS) {
    const prefix = pattern.exec(content)?.[0];
    if (prefix) return [{ index, kind, indent, first: content.slice(prefix.length).trimStart() }];
  }
  return [];
}

function readSections(lines: string[], markers: ReturnType<typeof sectionAt>): SupervisionSection[] {
  return markers.flatMap(({ index, kind, indent, first }, position) => {
    if (!kind) return [];
    const pad = " ".repeat(indent);
    const body = [first, ...lines.slice(index + 1, markers[position + 1]?.index).map((line) => line.startsWith(pad) ? line.slice(indent) : line)]
      .join("\n");
    const text = body.replace(contextBlocks, "")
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

/** An incomplete or unfamiliar frame stays readable as its full original input. */
export function parseSupervisionPrompt(raw: string): SupervisionTask[] | undefined {
  const lines = supervisionBody(raw).split(/\r?\n/u);
  const count = Number(HEADER.exec(lines[0])?.[1]);
  if (!count || !lines.slice(1, 4).some((line: string): boolean =>
    line.startsWith(INTRO) || line === LEGACY_INTRO)) return undefined;

  const entries = lines.flatMap((line, index) => {
    const fields = ENTRY.exec(line)?.groups;
    return fields ? [{ index, fields }] : [];
  });
  if (entries.length !== count || entries.some(({ fields }, i) => Number(fields.index) !== i + 1)
      || !lines.slice(1, entries[0].index).some((line) => MARKER.test(line))) return undefined;

  return entries.map(({ index, fields }, position) => {
    const body = lines.slice(index + 1, entries[position + 1]?.index);
    const markers = body.flatMap(sectionAt);
    const groupLead = !fields.signal && GROUP_SIGNAL.exec(body[0] || "");
    const signal = fields.signal || (groupLead ? groupLead[1] : "unknown");
    const detailsStart = groupLead ? 1 : 0;
    const detailsEnd = markers.find((marker) => marker.index >= detailsStart)?.index;
    const reason = [groupLead ? groupLead[2] : fields.reason, ...body.slice(detailsStart, detailsEnd)].join("\n").trimEnd();
    const agent = AGENT_TAIL.exec(reason)?.groups;
    const estimate = signal === "estimate_due" ? ESTIMATE.exec(reason) : undefined;
    const origin = fields.namedOrigin || fields.origin;
    const sections = readSections(body, markers);
    const prs = signal === "pr_merged" && mergedPREvidence(reason);
    if (prs) sections.push({ kind: "evidence", text: prs });
    return {
      title: fields.title,
      id: fields.id,
      url: safeWebURL(fields.url),
      signal,
      estimatedMinutes: estimate ? Number(estimate[1] ?? estimate[2] ?? estimate[3]) : undefined,
      machine: agent?.machine,
      session: agent?.session,
      origin: origin ? { id: origin, title: fields.originTitle, url: safeWebURL(fields.originURL) } : undefined,
      sections,
    };
  });
}
