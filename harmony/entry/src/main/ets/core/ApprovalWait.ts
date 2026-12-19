import type { JsonObject, JsonValue, ToolInspectionStep, TranscriptItem, WorkInspectionStep } from './Domain';

// Exact approval-receipt denial prefixes emitted by the Go hub
// (server/internal/i18n/locales/<lang>/agent-receipts.json: perm_prefix_owner/dispatcher/chain/policy).
// Non-ASCII entries are Unicode-escaped so source-code copy ratchets never mistake protocol match data for UI copy.
const APPROVAL_DENIAL_PREFIXES: readonly string[] = [
  'The owner rejected this tool call from the Persona app.',
  'The conversation that dispatched you \u2014 your supervising conversation \u2014 rejected this tool call.',
  'A supervising conversation above your dispatching conversation on the custody chain rejected this tool call.',
  'Your resolved capability level automatically denied this tool call before any card was created; this is a capability-policy decision, not an action by the owner.',
  '\u7528\u6237\u672c\u4eba\u5728 Persona \u5ba2\u6237\u7aef\u4e0a\u62d2\u7edd\u4e86\u8fd9\u6b21\u5de5\u5177\u8c03\u7528\u3002',
  '\u6d3e\u51fa\u4f60\u7684\u5bf9\u8bdd\uff08\u4f60\u7684\u7763\u529e\u65b9\uff09\u62d2\u7edd\u4e86\u8fd9\u6b21\u5de5\u5177\u8c03\u7528\u3002',
  '\u5728\u5f52\u5c5e\u94fe\u4e0a\uff0c\u6d3e\u51fa\u4f60\u7684\u5bf9\u8bdd\u7684\u4e0a\u4e00\u7ea7\u7763\u529e\u5bf9\u8bdd\u62d2\u7edd\u4e86\u8fd9\u6b21\u5de5\u5177\u8c03\u7528\u3002',
  '\u4f60\u89e3\u6790\u51fa\u7684\u80fd\u529b\u7b49\u7ea7\u5728\u751f\u6210\u5361\u7247\u4e4b\u524d\u81ea\u52a8\u62d2\u7edd\u4e86\u8fd9\u6b21\u5de5\u5177\u8c03\u7528\uff1b\u8fd9\u662f\u80fd\u529b\u7b56\u7565\u51b3\u5b9a\uff0c\u4e0d\u662f\u7528\u6237\u672c\u4eba\u7684\u64cd\u4f5c\u3002',
  '\u30aa\u30fc\u30ca\u30fc\u304c Persona \u30a2\u30d7\u30ea\u304b\u3089\u3053\u306e\u30c4\u30fc\u30eb\u547c\u3073\u51fa\u3057\u3092\u62d2\u5426\u3057\u307e\u3057\u305f\u3002',
  '\u3042\u306a\u305f\u3092\u6d3e\u9063\u3057\u305f\u4f1a\u8a71\uff08\u76e3\u7763\u5143\u306e\u4f1a\u8a71\uff09\u304c\u3053\u306e\u30c4\u30fc\u30eb\u547c\u3073\u51fa\u3057\u3092\u62d2\u5426\u3057\u307e\u3057\u305f\u3002',
  '\u6240\u6709\u6a29\u30c1\u30a7\u30fc\u30f3\u4e0a\u3067\u3001\u3042\u306a\u305f\u3092\u6d3e\u9063\u3057\u305f\u4f1a\u8a71\u306e\u4e00\u6bb5\u4e0a\u306e\u76e3\u7763\u4f1a\u8a71\u304c\u3053\u306e\u30c4\u30fc\u30eb\u547c\u3073\u51fa\u3057\u3092\u62d2\u5426\u3057\u307e\u3057\u305f\u3002',
  '\u89e3\u6c7a\u3055\u308c\u305f\u80fd\u529b\u30ec\u30d9\u30eb\u306b\u3088\u308a\u3001\u30ab\u30fc\u30c9\u304c\u4f5c\u6210\u3055\u308c\u308b\u524d\u306b\u3053\u306e\u30c4\u30fc\u30eb\u547c\u3073\u51fa\u3057\u304c\u81ea\u52d5\u7684\u306b\u62d2\u5426\u3055\u308c\u307e\u3057\u305f\u3002\u3053\u308c\u306f\u80fd\u529b\u30dd\u30ea\u30b7\u30fc\u306e\u5224\u5b9a\u3067\u3042\u308a\u3001\u30aa\u30fc\u30ca\u30fc\u306e\u64cd\u4f5c\u3067\u306f\u3042\u308a\u307e\u305b\u3093\u3002'
];

export interface ApprovalDecisionLike {
  id: string;
  kind: string;
  status: string;
  machine: string;
  session: string;
  raw: string;
}

interface ParsedPermissionCard {
  machineId: string;
  sessionId: string;
  toolUseId: string;
  command: string;
  createdAtMs: number;
}

interface AwaitingStepCandidate {
  key: string;
  toolUseId: string;
  command: string;
  hasResult: boolean;
  position: number;
  useTsMs: number;
}

function asJsonObject(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

function readStringField(obj: JsonObject | undefined, key: string): string {
  if (!obj) return '';
  const value = obj[key];
  return typeof value === 'string' ? value.trim() : '';
}

function parseTimestampMs(raw: string): number {
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

/** Normalize a Bash/exec tool input's `command` or `cmd` (string or argv array). */
export function commandFromToolInput(input: JsonValue | undefined): string {
  const obj = asJsonObject(input);
  if (!obj) return '';
  const value = obj['command'] !== undefined ? obj['command'] : obj['cmd'];
  if (Array.isArray(value)) {
    const parts: string[] = [];
    for (const item of value) {
      parts.push(typeof item === 'string' ? item : String(item));
    }
    return parts.join(' ').trim();
  }
  return typeof value === 'string' ? value.trim() : '';
}

/** True when a tool result is an approval denial rather than an ordinary command failure. */
export function resultIsApprovalDenied(result: TranscriptItem | null | undefined): boolean {
  if (!result) return false;
  const outcomeObj = asJsonObject(result.outcome);
  if (readStringField(outcomeObj, 'status').toLowerCase() === 'denied') return true;
  if (result.is_error !== true) return false;
  const text = typeof result.text === 'string' ? result.text : '';
  if (!text) return false;
  for (const prefix of APPROVAL_DENIAL_PREFIXES) {
    if (text.includes(prefix)) return true;
  }
  return false;
}

function parsePendingPermissionCard(decision: ApprovalDecisionLike): ParsedPermissionCard | undefined {
  const outerKind = (decision.kind || '').trim().toLowerCase();
  if (outerKind !== 'permission') return undefined;
  const status = (decision.status || 'open').trim().toLowerCase();
  if (status !== 'open' && status !== 'pending') return undefined;

  let root: JsonObject | undefined;
  if (decision.raw) {
    try {
      root = asJsonObject(JSON.parse(decision.raw) as JsonValue);
    } catch {
      root = undefined;
    }
  }
  const inner = asJsonObject(root?.['interaction']) ?? root;
  const innerKind = (readStringField(inner, 'kind') || readStringField(root, 'kind')).trim().toLowerCase();
  if (innerKind && innerKind !== 'permission') return undefined;
  const toolName = readStringField(inner, 'tool_name') || readStringField(root, 'tool_name');
  if (toolName === 'AskUserQuestion') return undefined;
  if (inner?.['display_only'] === true || root?.['display_only'] === true) return undefined;
  if (readStringField(inner, 'mirror_of') || readStringField(root, 'mirror_of')) return undefined;

  const machineId = (decision.machine || readStringField(inner, 'machine_id') || readStringField(root, 'machine_id')).trim();
  const sessionId = (decision.session || readStringField(inner, 'session_id') || readStringField(root, 'session_id')).trim();
  const toolUseId = readStringField(inner, 'tool_use_id') || readStringField(root, 'tool_use_id');
  const command = commandFromToolInput(inner?.['tool_input'] ?? root?.['tool_input']);
  const createdAt = readStringField(inner, 'created_at') || readStringField(root, 'created_at');
  if (!toolUseId && !command) return undefined;

  return {
    machineId,
    sessionId,
    toolUseId,
    command,
    createdAtMs: parseTimestampMs(createdAt)
  };
}

function resolveCardCandidate(
  card: ParsedPermissionCard,
  candidates: readonly AwaitingStepCandidate[]
): AwaitingStepCandidate | undefined {
  if (card.toolUseId) {
    const byId: AwaitingStepCandidate[] = [];
    for (const candidate of candidates) {
      if (candidate.toolUseId === card.toolUseId) byId.push(candidate);
    }
    if (byId.length === 1) return byId[0];
  }
  if (!card.command) return undefined;

  const matches: AwaitingStepCandidate[] = [];
  for (const candidate of candidates) {
    if (candidate.command !== card.command) continue;
    if (card.toolUseId && candidate.toolUseId && candidate.toolUseId !== card.toolUseId) continue;
    matches.push(candidate);
  }
  if (matches.length === 0) return undefined;
  if (matches.length === 1) return matches[0];

  matches.sort((a: AwaitingStepCandidate, b: AwaitingStepCandidate): number => {
    if (a.useTsMs !== b.useTsMs) return a.useTsMs - b.useTsMs;
    return a.position - b.position;
  });

  const atOrBefore: AwaitingStepCandidate[] = [];
  for (const candidate of matches) {
    if (candidate.useTsMs <= card.createdAtMs) atOrBefore.push(candidate);
  }
  const pool = atOrBefore.length > 0 ? atOrBefore : matches;
  return pool[pool.length - 1];
}

/**
 * Assign pending permission cards one-to-one against tool inspection steps.
 * ID-bearing cards anchor exact matches first; command-only cards resolve over both
 * live and finished steps so a card stays pinned to its chosen call across completion
 * rather than jumping to an identical sibling. Only unfinished steps are returned.
 */
export function awaitingApprovalStepIds(
  decisions: readonly ApprovalDecisionLike[],
  steps: readonly WorkInspectionStep[],
  machineId: string = '',
  sessionId: string = ''
): string[] {
  if (decisions.length === 0 || steps.length === 0) return [];

  const scopeMachine = machineId.trim();
  const scopeSession = sessionId.trim();
  const cards: ParsedPermissionCard[] = [];
  for (const decision of decisions) {
    const parsed = parsePendingPermissionCard(decision);
    if (!parsed) continue;
    if (scopeSession && parsed.sessionId && parsed.sessionId !== scopeSession) continue;
    if (scopeMachine && parsed.machineId && parsed.machineId !== scopeMachine) continue;
    cards.push(parsed);
  }
  if (cards.length === 0) return [];

  const candidates: AwaitingStepCandidate[] = [];
  let position = 0;
  for (const step of steps) {
    if (step.kind !== 'tool') continue;
    const toolStep = step as ToolInspectionStep;
    const toolUseId = typeof toolStep.use.tool_use_id === 'string' ? toolStep.use.tool_use_id.trim() : '';
    const command = commandFromToolInput(toolStep.use.tool_input ?? toolStep.use.input);
    const useTs = typeof toolStep.use.ts === 'string' ? toolStep.use.ts.trim() : '';
    candidates.push({
      key: toolStep.id,
      toolUseId,
      command,
      hasResult: Boolean(toolStep.result) || (Array.isArray(toolStep.results) && toolStep.results.length > 0),
      position: position++,
      useTsMs: parseTimestampMs(useTs)
    });
  }
  if (candidates.length === 0) return [];

  // ID-bearing cards claim exact matches before command-only cards fall back to command matching.
  const ordered = cards.slice().sort((a: ParsedPermissionCard, b: ParsedPermissionCard): number => {
    const aHas = a.toolUseId ? 1 : 0;
    const bHas = b.toolUseId ? 1 : 0;
    return bHas - aHas;
  });

  const claimed = new Set<string>();
  const awaiting: string[] = [];
  for (const card of ordered) {
    const available: AwaitingStepCandidate[] = [];
    for (const candidate of candidates) {
      if (!claimed.has(candidate.key)) available.push(candidate);
    }
    const chosen = resolveCardCandidate(card, available);
    if (!chosen || !chosen.key) continue;
    claimed.add(chosen.key);
    if (!chosen.hasResult) awaiting.push(chosen.key);
  }
  return awaiting;
}
