import { modelDisplayName } from './ModelDisplay.ts';
// Pure logic for Agent Engine Switch (`pending_switch`, `apply_switch`, `engine_history`),
// `<persona-context kind="engine-switch" ...>` divider parsing, read-only stretch slicing,
// and `ModelChangeDivider` exchange boundary analysis. Strict ArkTS compatible.
import type { TranscriptItem } from './Domain';
import { legacyContextTag } from './WireCompatibility.ts';
import {
  normalizeDriverId,
  parseDriverDescriptor,
  resolveDriver
} from './DriverDescriptor.ts';
import type { DriverDescriptorWire } from './DriverDescriptor.ts';

export const LAUNCHER_SWITCH_FEATURE: string = 'launcher_switch';
export const ENGINE_SWITCH_FEATURE: string = 'engine_switch';
export const ENGINE_SWITCH_KIND: string = 'engine-switch';
export const SWITCH_SEND_WAIT_MS: number = 510000;

const LEADING_CONTEXT_TAG_RE: RegExp = new RegExp(
  '^<(persona-context|' + legacyContextTag + ')\\b([^>]*)>([\\s\\S]*?)<\\/(persona-context|' + legacyContextTag + ')>'
);

const VALID_ENGINE_ID_RE: RegExp = /^[A-Za-z0-9][A-Za-z0-9._:/-]*$/;

/**
 * Resolves an engine identifier for switch envelopes using optional catalog descriptors,
 * built-in/static alias folding, and safe unknown-driver degradation (no closed allowlist).
 */
export function resolveEngineSwitchId(
  raw: string,
  catalog?: readonly (DriverDescriptorWire | string)[]
): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  const needle = normalizeDriverId(trimmed);
  if (catalog && catalog.length > 0 && needle) {
    for (let i = 0; i < catalog.length; i++) {
      const entry = catalog[i];
      if (typeof entry === 'string') {
        if (normalizeDriverId(entry) === needle) return entry.trim().toLowerCase();
      } else {
        const parsed = parseDriverDescriptor(entry as Object);
        if (!parsed) continue;
        const candidateId = parsed.family || (parsed.ext_id || '').trim().toLowerCase() || (parsed.runtime_id || '').trim().toLowerCase();
        if (candidateId && normalizeDriverId(candidateId) === needle) return candidateId;
        if (parsed.display_name && normalizeDriverId(parsed.display_name) === needle) {
          return candidateId || trimmed.toLowerCase();
        }
        if (parsed.aliases && parsed.aliases.some((alias: string) => normalizeDriverId(alias) === needle)) {
          return candidateId || trimmed.toLowerCase();
        }
      }
    }
  }
  const resolved = resolveDriver(trimmed);
  if (resolved.knownCore || resolved.source === 'static') return resolved.id;
  return VALID_ENGINE_ID_RE.test(trimmed) ? trimmed.toLowerCase() : '';
}

export interface PendingSwitchInfo {
  launcher: string;
  model: string;
  effort: string;
  agent: string;
  at: string;
}

export interface EngineLegInfo {
  sessionId: string;
  agent: string;
  until: string;
}

export interface EngineSwitchContext {
  from: string;
  to: string;
  model: string;
  resumed: boolean;
  text: string;
  handoffId?: string;
  todoId?: string;
  fromTier?: string;
  toTier?: string;
}

export interface ParsedEngineSwitchText {
  engineSwitch?: EngineSwitchContext;
  remainingText: string;
}

export interface StretchSlice {
  legIndex: number;
  sessionId: string;
  agent: string;
  until: string;
  afterMs: number | undefined;
  beforeMs: number | undefined;
}

export interface RefusalFallbackMeta {
  readonly originalModel: string;
  readonly fallbackModel: string;
  readonly category?: string;
  readonly subtype?: string;
  readonly explanation?: string;
  readonly text?: string;
}

export interface ModelChangePoint {
  lineIndex: number;
  before: boolean;
  id: string;
  from: string;
  to: string;
  fromLabel: string;
  toLabel: string;
  hasRefusal?: boolean;
  refusalCategory?: string;
  mergedNoticeLineId?: string;
  standaloneRefusalOnly?: boolean;
}

export interface ModelChangeCandidateLine {
  id: string;
  role: string;
  startsExchange: boolean;
  inFoldedRound: boolean;
  isSupervisionOrRecap: boolean;
  isUserNoticeOrImages: boolean;
  replyModel: string;
  replySeq: number;
  refusalFallback?: RefusalFallbackMeta;
}

export interface SessionHistoryLookupRow {
  group: string;
  manager: string;
  machine: string;
  sessionId: string;
  engineHistory: EngineLegInfo[];
}

export function atMs(stamp: string | undefined): number | undefined {
  if (!stamp) return undefined;
  const parsed = Date.parse(stamp);
  return Number.isFinite(parsed) ? parsed : undefined;
}

export function parsePendingSwitch(data: Record<string, Object>): PendingSwitchInfo | undefined {
  const raw = data['pending_switch'];
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = raw as Record<string, Object>;
  const launcher = typeof rec['launcher'] === 'string' ? (rec['launcher'] as string).trim() : '';
  if (!launcher) return undefined;
  return {
    launcher,
    model: typeof rec['model'] === 'string' ? (rec['model'] as string).trim() : '',
    effort: typeof rec['effort'] === 'string' ? (rec['effort'] as string).trim() : '',
    agent: typeof rec['agent'] === 'string' ? (rec['agent'] as string).trim() : '',
    at: typeof rec['at'] === 'string' ? (rec['at'] as string).trim() : ''
  };
}

export function parseEngineHistory(data: Record<string, Object>): EngineLegInfo[] {
  const raw = data['engine_history'];
  if (!Array.isArray(raw)) return [];
  const out: EngineLegInfo[] = [];
  for (const entry of raw as Object[]) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
    const rec = entry as Record<string, Object>;
    const sessionId = typeof rec['session_id'] === 'string' ? (rec['session_id'] as string).trim() : '';
    const agent = typeof rec['agent'] === 'string' ? (rec['agent'] as string).trim() : '';
    const until = typeof rec['until'] === 'string' ? (rec['until'] as string).trim() : '';
    if (!sessionId) continue;
    out.push({ sessionId, agent, until });
  }
  return out;
}

export function stretchesKey(history: readonly EngineLegInfo[]): string {
  return history.filter((l: EngineLegInfo) => !!l.sessionId).map((l: EngineLegInfo) => l.sessionId + '@' + l.until).join('|');
}

export function engineSessionKey(machine: string, sessionId: string, group: string = '', manager: string = ''): string {
  return JSON.stringify([group, manager, machine, sessionId]);
}

/** Collects historical leg session identities referenced by another listed row's `engine_history` so list views hide them. */
export function historicalEngineSessionKeys(rows: readonly SessionHistoryLookupRow[]): Set<string> {
  const hidden = new Set<string>();
  for (const row of rows) {
    if (!row.engineHistory.length) continue;
    for (const leg of row.engineHistory) {
      if (!leg.sessionId || leg.sessionId === row.sessionId) continue;
      hidden.add(engineSessionKey(row.machine, leg.sessionId, row.group, row.manager));
      hidden.add(engineSessionKey(row.machine, leg.sessionId, '', ''));
    }
  }
  return hidden;
}

export function engineSwitchHome(
  rows: readonly SessionHistoryLookupRow[],
  machine: string,
  sessionId: string
): SessionHistoryLookupRow | undefined {
  if (!machine || !sessionId) return undefined;
  if (rows.some((r: SessionHistoryLookupRow) => r.machine === machine && r.sessionId === sessionId)) return undefined;
  return rows.find((r: SessionHistoryLookupRow) =>
    r.machine === machine && r.engineHistory.some((leg: EngineLegInfo) => leg.sessionId === sessionId)
  );
}

function unescapeXmlAttr(value: string): string {
  return value
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, '\'')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');
}

function readXmlAttr(attrsRaw: string, attrName: string): string {
  const re = new RegExp('\\b' + attrName + '="([^"]*)"');
  const m = re.exec(attrsRaw);
  return m ? unescapeXmlAttr(m[1]).trim() : '';
}

export function engineSwitchOf(
  kind: string,
  attrsRaw: string,
  innerBody: string,
  collaborationRoles: boolean = false,
  catalog?: readonly (DriverDescriptorWire | string)[]
): EngineSwitchContext | undefined {
  if (kind !== ENGINE_SWITCH_KIND) return undefined;
  const from = readXmlAttr(attrsRaw, 'from');
  const to = readXmlAttr(attrsRaw, 'to');
  if (!from || !to) return undefined;
  const model = readXmlAttr(attrsRaw, 'model');
  const resumed = readXmlAttr(attrsRaw, 'resumed') === '1';
  const handoffId = readXmlAttr(attrsRaw, 'handoff_id');
  const todoId = readXmlAttr(attrsRaw, 'todo_id');
  const text = innerBody.trim();
  if (collaborationRoles && handoffId && todoId) {
    return { from, to, model, resumed, text, handoffId, todoId,
      fromTier: readXmlAttr(attrsRaw, 'from_tier'), toTier: readXmlAttr(attrsRaw, 'to_tier') };
  }
  const resolvedFrom = resolveEngineSwitchId(from, catalog);
  const resolvedTo = resolveEngineSwitchId(to, catalog);
  if (!resolvedFrom || !resolvedTo || resolvedFrom === resolvedTo) return undefined;
  return { from: resolvedFrom, to: resolvedTo, model, resumed, text };
}

/**
 * Extracts leading `<persona-context kind="engine-switch" ...>...</persona-context>` blocks from user prompt text
 * while preserving non-engine `<persona-context>` blocks (forwards/quotes/workspaces) verbatim for Compatibility.ts.
 */
export function parseEngineSwitchText(
  input: string,
  collaborationRoles: boolean = false,
  catalog?: readonly (DriverDescriptorWire | string)[]
): ParsedEngineSwitchText {
  let remaining = input || '';
  let captured: EngineSwitchContext | undefined = undefined;
  const preservedPrefix: string[] = [];

  for (let i = 0; i < 32; i++) {
    const trimmedStart = remaining.replace(/^\s+/, '');
    const m = LEADING_CONTEXT_TAG_RE.exec(trimmedStart);
    if (!m || m[1] !== m[4]) break;
    const tag = m[1];
    const attrs = m[2];
    const body = m[3];
    const kind = readXmlAttr(attrs, 'kind');
    const sw = tag === 'persona-context' ? engineSwitchOf(kind, attrs, body, collaborationRoles, catalog) : undefined;
    if (sw && !captured) {
      captured = sw;
    } else {
      preservedPrefix.push(m[0]);
    }
    remaining = trimmedStart.slice(m[0].length).replace(/^\s+/, '');
  }

  const combinedRemaining = preservedPrefix.length
    ? preservedPrefix.join('\n') + (remaining ? '\n\n' + remaining : '')
    : (captured ? remaining : input);

  return {
    engineSwitch: captured,
    remainingText: combinedRemaining
  };
}

/** Computes `(afterMs, beforeMs]` time windows for each stretch in `engine_history` (#5054, supporting A -> B -> A). */
export function stretchWindows(history: readonly EngineLegInfo[]): StretchSlice[] {
  const windows: StretchSlice[] = [];
  for (let i = 0; i < history.length; i++) {
    const leg = history[i];
    if (!leg.sessionId) continue;
    let afterMs: number | undefined = undefined;
    for (let j = i - 1; j >= 0; j--) {
      const ts = atMs(history[j].until);
      if (ts !== undefined) {
        afterMs = ts;
        break;
      }
    }
    const beforeMs = atMs(leg.until);
    windows.push({
      legIndex: i,
      sessionId: leg.sessionId,
      agent: leg.agent,
      until: leg.until,
      afterMs,
      beforeMs
    });
  }
  return windows;
}

/** Splits an earlier session's transcript into per-stretch item groups when the same session appears in multiple stretches. */
export function splitStretches(
  items: readonly TranscriptItem[],
  history: readonly EngineLegInfo[],
  targetSessionId: string
): Map<number, TranscriptItem[]> {
  const result = new Map<number, TranscriptItem[]>();
  const allWindows = stretchWindows(history);
  const matching = allWindows.filter((w: StretchSlice) => w.sessionId === targetSessionId);
  if (!matching.length) return result;

  for (const w of matching) result.set(w.legIndex, []);
  let currentTs = items.map((item: TranscriptItem) => atMs(typeof item['ts'] === 'string' ? (item['ts'] as string) : undefined))
    .find((v: number | undefined) => v !== undefined);
  if (currentTs === undefined && matching.length === 1) {
    result.set(matching[0].legIndex, items.slice());
    return result;
  }
  for (const item of items) {
    const ts = atMs(typeof item['ts'] === 'string' ? (item['ts'] as string) : undefined);
    if (ts !== undefined) currentTs = ts;
    for (const w of matching) {
      const afterOk = w.afterMs === undefined || (currentTs !== undefined && currentTs > w.afterMs);
      const beforeOk = w.beforeMs === undefined || (currentTs !== undefined && currentTs <= w.beforeMs);
      if (afterOk && beforeOk) {
        result.get(w.legIndex)!.push(item);
        break;
      }
    }
  }
  return result;
}

/** Extracts live-stretch items when the currently active session ID also ran an earlier stretch (A -> B -> A). */
export function liveStretch(
  items: readonly TranscriptItem[],
  history: readonly EngineLegInfo[],
  liveSessionId: string
): TranscriptItem[] | undefined {
  const legs = history.filter((l: EngineLegInfo) => !!l.sessionId);
  if (!legs.length || !legs.some((l: EngineLegInfo) => l.sessionId === liveSessionId)) return undefined;
  const after = atMs(legs[legs.length - 1].until);
  let at = items.map((i: TranscriptItem) => atMs(typeof i['ts'] === 'string' ? (i['ts'] as string) : undefined))
    .find((v: number | undefined) => v !== undefined);
  return items.filter((i: TranscriptItem) => {
    const parsed = atMs(typeof i['ts'] === 'string' ? (i['ts'] as string) : undefined);
    if (parsed !== undefined) at = parsed;
    return at !== undefined && (after === undefined || at > after);
  });
}

export function bareModel(raw: string): string {
  const trimmed = (raw || '').trim();
  const slash = trimmed.lastIndexOf('/');
  let s = slash >= 0 ? trimmed.slice(slash + 1) : trimmed;
  s = s.replace(/^(?:[a-z]+\.)?anthropic\./i, '');
  s = s.replace(/@[^@]*$/, '');
  s = s.replace(/-v\d+:\d+(?=(?:\[[^\]]*\])?$)/i, '');
  s = s.replace(/-\d{8}(?=(?:\[[^\]]*\])?$)/, '');
  return s || trimmed;
}

export function replyModelName(raw: string): string {
  return modelDisplayName(raw);
}

export function normalizeReplyModel(raw: string): string {
  const trimmed = (raw || '').trim();
  return !trimmed || trimmed === '<synthetic>' ? '' : trimmed;
}

function modelEquals(aId: string, bId: string): boolean {
  const aCanonical = bareModel(aId).toLowerCase();
  const bCanonical = bareModel(bId).toLowerCase();
  if (aCanonical === bCanonical) return true;
  return replyModelName(aId) === replyModelName(bId);
}

interface PendingExchangeRefusal {
  original: string;
  to: string;
  category: string;
  noticeLineId: string;
  noticeIndex: number;
}

/** Identifies exchange boundaries where consecutive assistant replies use different canonical models (`ModelChangeDivider`),
 *  merging matching `model_refusal` / `model_refusal_fallback` notices onto the exchange divider or emitting a standalone
 *  quiet divider when no matching exchange boundary preceded it (`f7844dd2e8`). */
export function markModelChanges(lines: readonly ModelChangeCandidateLine[]): ModelChangePoint[] {
  let previousId = '';
  const marks: ModelChangePoint[] = [];
  let start = 0;
  let boundary = -1;
  let before = false;
  let lastMarkIdx = -1;
  let hasReplyInExchange = false;
  let pendingRefusal: PendingExchangeRefusal | undefined = undefined;

  const pushRefusalPoint = (
    lineIndex: number,
    placeBefore: boolean,
    fromId: string,
    toId: string,
    category: string,
    noticeLineId: string,
    standaloneOnly: boolean
  ): void => {
    marks.push({
      lineIndex,
      before: placeBefore,
      id: 'mc-' + noticeLineId,
      from: fromId,
      to: toId,
      fromLabel: fromId ? replyModelName(fromId) : '',
      toLabel: toId ? replyModelName(toId) : '',
      hasRefusal: true,
      refusalCategory: category || undefined,
      mergedNoticeLineId: noticeLineId,
      standaloneRefusalOnly: standaloneOnly || undefined
    });
    lastMarkIdx = marks.length - 1;
    if (toId) previousId = toId;
  };

  const finish = (end: number): void => {
    if (end <= start) {
      start = end;
      if (pendingRefusal) {
        const ref = pendingRefusal;
        pendingRefusal = undefined;
        pushRefusalPoint(ref.noticeIndex, true, ref.original || previousId || ref.to, ref.to, ref.category, ref.noticeLineId, false);
      }
      hasReplyInExchange = false;
      return;
    }
    let latestModel = '';
    let latestSeq = -1;
    for (let i = start; i < end; i++) {
      const line = lines[i];
      if (line.inFoldedRound || line.isSupervisionOrRecap) continue;
      const modelId = normalizeReplyModel(line.replyModel);
      if (!modelId) continue;
      if (!latestModel || line.replySeq >= latestSeq) {
        latestModel = modelId;
        latestSeq = line.replySeq;
      }
    }
    const refusal = pendingRefusal;
    pendingRefusal = undefined;
    hasReplyInExchange = false;
    start = end;
    if (!latestModel) {
      if (refusal) {
        pushRefusalPoint(
          refusal.noticeIndex,
          true,
          refusal.original || previousId || refusal.to,
          refusal.to,
          refusal.category,
          refusal.noticeLineId,
          false
        );
      }
      return;
    }
    const prev = previousId;
    previousId = latestModel;
    if (boundary >= 0 && refusal && modelEquals(refusal.to, latestModel)) {
      const fromModel = prev && !modelEquals(prev, latestModel) ? prev : (refusal.original || prev || latestModel);
      marks.push({
        lineIndex: boundary,
        before,
        id: 'mc-' + lines[boundary].id,
        from: fromModel,
        to: latestModel,
        fromLabel: replyModelName(fromModel),
        toLabel: replyModelName(latestModel),
        hasRefusal: true,
        refusalCategory: refusal.category || undefined,
        mergedNoticeLineId: refusal.noticeLineId
      });
      lastMarkIdx = marks.length - 1;
      return;
    }
    if (prev && !modelEquals(prev, latestModel) && boundary >= 0) {
      marks.push({
        lineIndex: boundary,
        before,
        id: 'mc-' + lines[boundary].id,
        from: prev,
        to: latestModel,
        fromLabel: replyModelName(prev),
        toLabel: replyModelName(latestModel)
      });
      lastMarkIdx = marks.length - 1;
    }
    if (refusal) {
      pushRefusalPoint(
        refusal.noticeIndex,
        true,
        refusal.original || prev || refusal.to,
        refusal.to,
        refusal.category,
        refusal.noticeLineId,
        false
      );
    }
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.inFoldedRound) continue;
    if (line.refusalFallback) {
      const ref = line.refusalFallback;
      const fallbackTarget = normalizeReplyModel(ref.fallbackModel);
      const originalTarget = normalizeReplyModel(ref.originalModel) || previousId;
      if (fallbackTarget && boundary >= start && !hasReplyInExchange) {
        // Notice arrived inside an open exchange after its user prompt and before the fallback reply:
        // attach to that exchange once its fallback reply arrives rather than splitting inside the exchange.
        pendingRefusal = {
          original: originalTarget,
          to: fallbackTarget,
          category: ref.category || '',
          noticeLineId: line.id,
          noticeIndex: i
        };
        continue;
      }
      finish(i);
      if (fallbackTarget && lastMarkIdx >= 0 && modelEquals(marks[lastMarkIdx].to, fallbackTarget)) {
        marks[lastMarkIdx].hasRefusal = true;
        if (ref.category) marks[lastMarkIdx].refusalCategory = ref.category;
        marks[lastMarkIdx].mergedNoticeLineId = line.id;
      } else if (fallbackTarget) {
        const fromId = originalTarget || previousId || fallbackTarget;
        pushRefusalPoint(i, true, fromId, fallbackTarget, ref.category || '', line.id, false);
      } else {
        pushRefusalPoint(i, true, '', '', ref.category || '', line.id, true);
      }
      boundary = -1;
      before = false;
      start = i + 1;
      continue;
    }
    const opening = line.role === 'user';
    if (opening || line.startsExchange) {
      finish(i);
      boundary = i;
      before = opening ? false : !line.isUserNoticeOrImages;
    }
    if (!line.isSupervisionOrRecap && normalizeReplyModel(line.replyModel)) {
      hasReplyInExchange = true;
    }
  }
  finish(lines.length);
  return marks;
}
