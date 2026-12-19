import { modelDisplayName } from './ModelDisplay.ts';
/**
 * Pure diagnostics and navigation helpers for Chat Power-Reading (`#19529` / Wave 16):
 * - Session context usage & prompt cache hit-rate / expiry chip
 * - Per-reply token usage chip
 * - Unread message separator index
 * - Previous / Next user turn jump index
 */

import type { TranscriptItem } from './Domain.ts';
import { TokenFormat } from './TokenFormat.ts';

export type ContextDiagnosticTier = 'ok' | 'warn' | 'danger';

export interface SessionContextDiagnostic {
  readonly contextTokens: number;
  readonly contextWindow: number;
  readonly usedPercent: number | null;
  readonly tier: ContextDiagnosticTier;
  readonly cacheHitPercent: number | null;
  readonly cacheExpired: boolean;
  readonly compactLabel: string;
}

export interface ModelListPrice {
  readonly input?: number;
  readonly output?: number;
  readonly cache_read?: number;
  readonly cache_write?: number;
  readonly cache_write_1h?: number;
}

export interface ReplyModelTokenBreakdown {
  readonly model: string;
  readonly rawModel: string;
  readonly fast: boolean;
  readonly input: number;
  readonly output: number;
  readonly cacheRead: number;
  readonly cacheWrite: number;
  readonly cacheWrite1h: number;
  readonly total: number;
  readonly costUsd: number | null;
}

export interface ReplyTokenUsage {
  readonly input: number;
  readonly output: number;
  readonly cacheRead: number;
  readonly cacheWrite: number;
  readonly total: number;
  readonly hitRatePercent: number | null;
  readonly compactLabel: string;
  readonly cacheWrite1h: number;
  readonly models: readonly ReplyModelTokenBreakdown[];
  readonly costUsd: number | null;
  readonly hasCache: boolean;
  readonly hitRateExact: number | null;
  readonly lowCache: boolean;
  readonly firstRound: boolean;
  readonly durationMs?: number;
}

export interface ReplyModelCostShare {
  readonly model: string;
  readonly displayName: string;
  readonly costUsd: number;
  readonly costLabel: string;
  readonly share: number;
}

export type ReplyTokenSegmentKind = 'cache_read' | 'cache_write' | 'input' | 'output';

export interface ReplyTokenSegment {
  readonly kind: ReplyTokenSegmentKind;
  readonly count: number;
  readonly formattedCount: string;
  readonly share: number;
  readonly labelKey: string;
}

export interface ReplyCostViewModel {
  readonly totalCostUsd: number | null;
  readonly totalCostLabel: string | null;
  readonly isEstimate: boolean;
  readonly modelCosts: readonly ReplyModelCostShare[];
  readonly showTokens: boolean;
  readonly totalTokens: number;
  readonly formattedTotalTokens: string;
  readonly inputTokens: number;
  readonly outputTokens: number;
  readonly cacheReadTokens: number;
  readonly cacheWriteTokens: number;
  readonly hitRatePercent: number | null;
  readonly hitRateLabel: string;
  readonly segments: readonly ReplyTokenSegment[];
  readonly durationLabel: string;
  readonly singleModelLabel: string;
  readonly modelCount: number;
  readonly lowCache: boolean;
}

export interface ReplyCostViewOptions {
  readonly isPersonaReply: boolean;
  readonly fallbackModel?: string;
  readonly durationMs?: number;
  readonly catalogPrices?: ReadonlyMap<string, ModelListPrice | null>;
}

const LOW_CACHE_MIN_INPUT = 50_000;
const LOW_CACHE_MAX_HIT = 0.2;

export function bareDiagnosticModelId(raw: string): string {
  const trimmed = (raw || '').trim();
  const slash = trimmed.lastIndexOf('/');
  let s = slash >= 0 ? trimmed.slice(slash + 1) : trimmed;
  s = s.replace(/^(?:[a-z]+\.)?anthropic\./i, '');
  s = s.replace(/@[^@]*$/, '');
  s = s.replace(/-v\d+:\d+(?=(?:\[[^\]]*\])?$)/i, '');
  s = s.replace(/-\d{8}(?=(?:\[[^\]]*\])?$)/, '');
  return s || trimmed;
}

export function replyCostModelDisplayName(raw: string): string {
  return modelDisplayName(raw);
}

export function formatReplyCostUsd(usd: number): string {
  if (!Number.isFinite(usd) || usd < 0) return '$0.00';
  if (usd === 0) return '$0.00';
  return usd >= 0.01 ? '$' + usd.toFixed(2) : '<$0.01';
}

export function formatReplyPercent(fraction: number | null): string | null {
  if (fraction === null || !Number.isFinite(fraction)) return null;
  const pct = Math.min(100, Math.max(0, fraction * 100));
  if (Math.abs(pct - Math.round(pct)) < 0.05) return String(Math.round(pct)) + '%';
  return pct.toFixed(1).replace(/\.0$/, '') + '%';
}

export function formatReplyDuration(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms) || ms <= 0) return '';
  if (ms < 1000) return String(Math.round(ms)) + 'ms';
  const totalSeconds = Math.floor(ms / 1000);
  const days = Math.floor(totalSeconds / 86400);
  const hours = Math.floor((totalSeconds % 86400) / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (days > 0) return `${days}d ${hours}h ${minutes}m`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  if (minutes > 0) return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`;
  return `${seconds}s`;
}

export interface DiagnosticLineLike {
  readonly id: string;
  readonly role: string;
  readonly at: number;
  readonly seenAt?: number;
  readonly unread?: boolean;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function asNonNegInt(raw: Object | undefined): number {
  return typeof raw === 'number' && Number.isFinite(raw) && raw > 0 ? Math.trunc(raw) : 0;
}

export function extractSessionContextDiagnostic(
  sessionData: Object | null | undefined,
  nowMs: number = Date.now()
): SessionContextDiagnostic | null {
  const s = asObj(sessionData);
  if (!s) return null;
  const contextTokens = asNonNegInt(s['context_tokens']);
  const contextWindow = asNonNegInt(s['context_window']);
  const promptCache = asObj(s['prompt_cache']);
  const usageObj = asObj(s['usage']);

  let cacheRead = asNonNegInt(usageObj?.['cache_read']);
  let cacheWrite = asNonNegInt(usageObj?.['cache_write']);
  let inputTokens = asNonNegInt(usageObj?.['in']);
  if (promptCache) {
    if (!cacheRead) cacheRead = asNonNegInt(promptCache['cache_read']);
    if (!cacheWrite) cacheWrite = asNonNegInt(promptCache['cache_write'] ?? promptCache['tokens']);
    if (!inputTokens) inputTokens = asNonNegInt(promptCache['in']);
  }

  let cacheHitPercent: number | null = null;
  if (typeof promptCache?.['hit_rate'] === 'number' && Number.isFinite(promptCache['hit_rate'] as number)) {
    const rawRate = promptCache['hit_rate'] as number;
    cacheHitPercent = Math.round((rawRate <= 1 ? rawRate * 100 : rawRate));
  } else {
    const promptDenom = inputTokens + cacheWrite + cacheRead;
    if (promptDenom > 0 && cacheRead > 0) {
      cacheHitPercent = Math.round((cacheRead / promptDenom) * 100);
    }
  }

  let cacheExpired = false;
  if (typeof promptCache?.['expires_at'] === 'string') {
    const exp = Date.parse(promptCache['expires_at'] as string);
    if (Number.isFinite(exp) && nowMs >= exp) {
      cacheExpired = true;
    }
  }

  if (contextTokens <= 0 && cacheHitPercent === null && !cacheExpired) {
    return null;
  }

  let usedPercent: number | null = null;
  let tier: ContextDiagnosticTier = 'ok';
  if (contextTokens > 0 && contextWindow > 0) {
    usedPercent = Math.min(100, Math.max(0, Math.round((contextTokens / contextWindow) * 100)));
    if (usedPercent >= 90) tier = 'danger';
    else if (usedPercent >= 80) tier = 'warn';
  }

  const parts: string[] = [];
  if (contextTokens > 0 && usedPercent !== null) {
    parts.push(`${TokenFormat.count(contextTokens)} / ${TokenFormat.count(contextWindow)} (${usedPercent}%)`);
  } else if (contextTokens > 0) {
    parts.push(`${TokenFormat.count(contextTokens)} ctx`);
  }
  if (cacheHitPercent !== null) {
    parts.push(`${cacheHitPercent}% cache`);
  } else if (cacheExpired) {
    parts.push('cache expired');
  }

  return {
    contextTokens,
    contextWindow,
    usedPercent,
    tier,
    cacheHitPercent,
    cacheExpired,
    compactLabel: parts.join(' · ')
  };
}

function asNonNegFloat(raw: Object | undefined): number | null {
  return typeof raw === 'number' && Number.isFinite(raw) && raw >= 0 ? raw : null;
}

function asStr(raw: Object | undefined): string {
  return typeof raw === 'string' ? raw.trim() : '';
}

function parseModelPriceObject(raw: Object | undefined): ModelListPrice | null {
  const obj = asObj(raw);
  if (!obj) return null;
  const input = asNonNegFloat(obj['input'] ?? obj['in']);
  const output = asNonNegFloat(obj['output'] ?? obj['out']);
  const cacheRead = asNonNegFloat(obj['cache_read'] ?? obj['cacheRead']);
  const cacheWrite = asNonNegFloat(obj['cache_write'] ?? obj['cacheWrite']);
  const cacheWrite1h = asNonNegFloat(obj['cache_write_1h'] ?? obj['cacheWrite1h']);
  if (input === null && output === null && cacheRead === null && cacheWrite === null && cacheWrite1h === null) {
    return null;
  }
  return {
    input: input ?? undefined,
    output: output ?? undefined,
    cache_read: cacheRead ?? undefined,
    cache_write: cacheWrite ?? undefined,
    cache_write_1h: cacheWrite1h ?? undefined
  };
}

export function parseCatalogPricesResponse(raw: Object | null | undefined): Map<string, ModelListPrice | null> {
  const result = new Map<string, ModelListPrice | null>();
  const root = asObj(raw);
  const models = root && Array.isArray(root['models']) ? (root['models'] as Object[]) : [];
  for (let i = 0; i < models.length; i++) {
    const entry = asObj(models[i]);
    if (!entry) continue;
    const id = bareDiagnosticModelId(asStr(entry['id']));
    if (!id) continue;
    result.set(id, parseModelPriceObject(entry['price']));
  }
  return result;
}

function computeModelCostUsd(model: ReplyModelTokenBreakdown, price: ModelListPrice | null | undefined): number | null {
  if (!price || model.fast) return null;
  if (model.input > 0 && price.input === undefined) return null;
  if (model.output > 0 && price.output === undefined) return null;
  if (model.cacheRead > 0 && price.cache_read === undefined) return null;
  if (model.cacheWrite > 0 && price.cache_write === undefined) return null;
  const write1h = Math.min(model.cacheWrite1h, model.cacheWrite);
  const write1hPrice = price.cache_write_1h ?? price.cache_write ?? 0;
  return (
    model.input * (price.input ?? 0) +
    model.output * (price.output ?? 0) +
    model.cacheRead * (price.cache_read ?? 0) +
    (model.cacheWrite - write1h) * (price.cache_write ?? 0) +
    write1h * write1hPrice
  ) / 1_000_000;
}

export function parseReplyTokenUsage(rawUsage: Object | null | undefined): ReplyTokenUsage | null {
  if (!rawUsage) return null;
  const list: Record<string, Object>[] = [];
  let firstRound = false;
  let rootDurationMs: number | undefined = undefined;
  let rootExplicitCost: number | null = null;

  if (Array.isArray(rawUsage)) {
    for (const entry of rawUsage as Object[]) {
      const obj = asObj(entry);
      if (obj) {
        if (obj['first'] === true) firstRound = true;
        list.push(obj);
      }
    }
  } else {
    const obj = asObj(rawUsage);
    if (obj) {
      firstRound = obj['first'] === true;
      const dMs = asNonNegInt(obj['duration_ms'] ?? obj['durationMs'] ?? obj['ms']);
      if (dMs > 0) rootDurationMs = dMs;
      rootExplicitCost = asNonNegFloat(obj['cost_usd'] ?? obj['estimated_cost'] ?? obj['total_cost'] ?? obj['cost']);
      const nestedEntries = Array.isArray(obj['entries'])
        ? (obj['entries'] as Object[])
        : Array.isArray(obj['models'])
          ? (obj['models'] as Object[])
          : null;
      if (nestedEntries) {
        for (const entry of nestedEntries) {
          const itemObj = asObj(entry);
          if (itemObj) {
            if (itemObj['first'] === true) firstRound = true;
            list.push(itemObj);
          }
        }
      } else {
        list.push(obj);
      }
    }
  }
  if (list.length === 0) return null;

  interface MutableBreakdown {
    model: string;
    rawModel: string;
    fast: boolean;
    input: number;
    output: number;
    cacheRead: number;
    cacheWrite: number;
    cacheWrite1h: number;
    costUsd: number | null;
    hasExplicitCost: boolean;
  }

  const reportBuckets = new Map<string, MutableBreakdown>();
  const modelBuckets = new Map<string, MutableBreakdown>();

  const ensureBucket = (into: Map<string, MutableBreakdown>, key: string, rawModel: string, model: string, fast: boolean): MutableBreakdown => {
    let b = into.get(key);
    if (!b) {
      b = {
        model,
        rawModel,
        fast,
        input: 0,
        output: 0,
        cacheRead: 0,
        cacheWrite: 0,
        cacheWrite1h: 0,
        costUsd: null,
        hasExplicitCost: false
      };
      into.set(key, b);
    }
    return b;
  };

  for (const u of list) {
    const rawModel = asStr(u['model']);
    const model = rawModel ? bareDiagnosticModelId(rawModel) : '';
    const fast = u['fast'] === true;
    const modelKey = `${model}\n${fast ? 1 : 0}`;
    const uIn = asNonNegInt(u['in'] ?? u['input']);
    const uOut = asNonNegInt(u['out'] ?? u['output']);
    const uCR = asNonNegInt(u['cache_read'] ?? u['cacheRead']);
    const uCW = asNonNegInt(u['cache_write'] ?? u['cacheWrite']);
    const uCW1h = asNonNegInt(u['cache_write_1h'] ?? u['cacheWrite1h']);
    const uCost = asNonNegFloat(u['cost_usd'] ?? u['estimated_cost'] ?? u['cost']);
    if (rootDurationMs === undefined) {
      const entryMs = asNonNegInt(u['duration_ms'] ?? u['durationMs'] ?? u['ms']);
      if (entryMs > 0) rootDurationMs = entryMs;
    }

    ensureBucket(modelBuckets, modelKey, rawModel, model, fast);
    const reportId = asStr(u['id']);
    if (reportId) {
      const rep = ensureBucket(reportBuckets, `${reportId}\n${modelKey}`, rawModel, model, fast);
      rep.input = Math.max(rep.input, uIn);
      rep.output = Math.max(rep.output, uOut);
      rep.cacheRead = Math.max(rep.cacheRead, uCR);
      rep.cacheWrite = Math.max(rep.cacheWrite, uCW);
      rep.cacheWrite1h = Math.max(rep.cacheWrite1h, uCW1h);
      if (uCost !== null) {
        rep.costUsd = rep.costUsd === null ? uCost : Math.max(rep.costUsd, uCost);
        rep.hasExplicitCost = true;
      }
    } else {
      const target = modelBuckets.get(modelKey)!;
      target.input += uIn;
      target.output += uOut;
      target.cacheRead += uCR;
      target.cacheWrite += uCW;
      target.cacheWrite1h += uCW1h;
      if (uCost !== null) {
        target.costUsd = (target.costUsd ?? 0) + uCost;
        target.hasExplicitCost = true;
      }
    }
  }

  for (const [rKey, rep] of reportBuckets) {
    const modelKey = rKey.slice(rKey.indexOf('\n') + 1);
    const target = modelBuckets.get(modelKey);
    if (!target) continue;
    target.input += rep.input;
    target.output += rep.output;
    target.cacheRead += rep.cacheRead;
    target.cacheWrite += rep.cacheWrite;
    target.cacheWrite1h += rep.cacheWrite1h;
    if (rep.hasExplicitCost && rep.costUsd !== null) {
      target.costUsd = (target.costUsd ?? 0) + rep.costUsd;
      target.hasExplicitCost = true;
    }
  }

  const models: ReplyModelTokenBreakdown[] = [];
  let input = 0;
  let output = 0;
  let cacheRead = 0;
  let cacheWrite = 0;
  let cacheWrite1h = 0;
  let summedExplicitCost = 0;
  let allModelsHaveExplicitCost = true;

  for (const bucket of modelBuckets.values()) {
    const rowTotal = bucket.input + bucket.output + bucket.cacheRead + bucket.cacheWrite;
    if (rowTotal <= 0) continue;
    input += bucket.input;
    output += bucket.output;
    cacheRead += bucket.cacheRead;
    cacheWrite += bucket.cacheWrite;
    cacheWrite1h += bucket.cacheWrite1h;
    if (bucket.hasExplicitCost && bucket.costUsd !== null) {
      summedExplicitCost += bucket.costUsd;
    } else {
      allModelsHaveExplicitCost = false;
    }
    models.push({
      model: bucket.model,
      rawModel: bucket.rawModel,
      fast: bucket.fast,
      input: bucket.input,
      output: bucket.output,
      cacheRead: bucket.cacheRead,
      cacheWrite: bucket.cacheWrite,
      cacheWrite1h: bucket.cacheWrite1h,
      total: rowTotal,
      costUsd: bucket.hasExplicitCost ? bucket.costUsd : null
    });
  }

  const total = input + output + cacheRead + cacheWrite;
  if (total <= 0) return null;

  const prompt = input + cacheRead + cacheWrite;
  const hasCache = cacheRead > 0 || cacheWrite > 0;
  const hitRateExact = prompt > 0 && hasCache ? cacheRead / prompt : (prompt > 0 && cacheRead > 0 ? cacheRead / prompt : null);
  const hitRatePercent = prompt > 0 && cacheRead > 0 ? Math.round((cacheRead / prompt) * 100) : null;
  const lowCache = !firstRound && prompt >= LOW_CACHE_MIN_INPUT && hitRateExact !== null && hitRateExact < LOW_CACHE_MAX_HIT;

  let costUsd: number | null = null;
  if (models.length > 0 && allModelsHaveExplicitCost) {
    costUsd = summedExplicitCost;
  } else if (rootExplicitCost !== null) {
    costUsd = rootExplicitCost;
  }

  const parts: string[] = [`${TokenFormat.count(total)} tok`];
  if (output > 0) parts.push(`${TokenFormat.count(output)} out`);
  if (hitRatePercent !== null) parts.push(`${hitRatePercent}% cache`);

  return {
    input,
    output,
    cacheRead,
    cacheWrite,
    total,
    hitRatePercent,
    compactLabel: parts.join(' · '),
    cacheWrite1h,
    models,
    costUsd,
    hasCache,
    hitRateExact,
    lowCache,
    firstRound,
    durationMs: rootDurationMs
  };
}

export function collectReplyModelCatalogIds(usage: ReplyTokenUsage | null | undefined, fallbackModel?: string): string[] {
  if (!usage) return [];
  const ids: string[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < usage.models.length; i++) {
    const id = bareDiagnosticModelId(usage.models[i].model || fallbackModel || '');
    if (id && !seen.has(id)) {
      seen.add(id);
      ids.push(id);
    }
  }
  if (ids.length === 0 && fallbackModel) {
    const id = bareDiagnosticModelId(fallbackModel);
    if (id) ids.push(id);
  }
  return ids;
}

export function buildReplyCostViewModel(
  usage: ReplyTokenUsage,
  options: ReplyCostViewOptions
): ReplyCostViewModel {
  const prices = options.catalogPrices;
  const rawModelCosts: { model: string; cost: number }[] = [];
  let costComplete = usage.models.length > 0;
  const lookupPrice = (id: string): ModelListPrice | null | undefined => {
    if (!prices || !id) return undefined;
    if (prices.has(id)) return prices.get(id);
    if (/\[1m\]$/i.test(id)) {
      const baseId = id.slice(0, -4);
      if (prices.has(baseId)) return prices.get(baseId);
    }
    return undefined;
  };
  for (let i = 0; i < usage.models.length; i++) {
    const m = usage.models[i];
    const effectiveModelId = bareDiagnosticModelId(m.model || options.fallbackModel || '');
    const explicit = m.costUsd;
    const fromCatalog = effectiveModelId ? computeModelCostUsd(m, lookupPrice(effectiveModelId)) : null;
    const resolvedCost = explicit !== null ? explicit : fromCatalog;
    if (resolvedCost === null) {
      costComplete = false;
    } else if (resolvedCost > 0) {
      const key = effectiveModelId || m.model;
      let existing: { model: string; cost: number } | undefined = undefined;
      for (let j = 0; j < rawModelCosts.length; j++) {
        if (rawModelCosts[j].model === key) { existing = rawModelCosts[j]; break; }
      }
      if (existing) existing.cost += resolvedCost;
      else rawModelCosts.push({ model: key, cost: resolvedCost });
    }
  }

  let totalCostUsd: number | null = null;
  if (costComplete) {
    let sum = 0;
    for (let i = 0; i < rawModelCosts.length; i++) sum += rawModelCosts[i].cost;
    totalCostUsd = sum > 0 ? sum : (usage.costUsd !== null && usage.costUsd > 0 ? usage.costUsd : null);
  } else if (usage.costUsd !== null && usage.costUsd > 0) {
    totalCostUsd = usage.costUsd;
  }

  const priced = totalCostUsd !== null && totalCostUsd > 0;
  const modelCosts: ReplyModelCostShare[] = [];
  if (priced && rawModelCosts.length >= 2) {
    for (let i = 0; i < rawModelCosts.length; i++) {
      const row = rawModelCosts[i];
      modelCosts.push({
        model: row.model,
        displayName: replyCostModelDisplayName(row.model) || row.model,
        costUsd: row.cost,
        costLabel: formatReplyCostUsd(row.cost),
        share: totalCostUsd! > 0 ? Math.min(1, Math.max(0, row.cost / totalCostUsd!)) : 0
      });
    }
  }

  const segmentDefs: { kind: ReplyTokenSegmentKind; count: number; labelKey: string }[] = [
    { kind: 'cache_read', count: usage.cacheRead, labelKey: 'reply_cost_cache_read' },
    { kind: 'cache_write', count: usage.cacheWrite, labelKey: 'reply_cost_cache_write' },
    { kind: 'input', count: usage.input, labelKey: 'reply_cost_input' },
    { kind: 'output', count: usage.output, labelKey: 'reply_cost_output' }
  ];
  const segments: ReplyTokenSegment[] = [];
  for (let i = 0; i < segmentDefs.length; i++) {
    const def = segmentDefs[i];
    if (def.count <= 0) continue;
    segments.push({
      kind: def.kind,
      count: def.count,
      formattedCount: TokenFormat.count(def.count),
      share: usage.total > 0 ? def.count / usage.total : 0,
      labelKey: def.labelKey
    });
  }

  const distinctNames: string[] = [];
  for (let i = 0; i < usage.models.length; i++) {
    const id = usage.models[i].model || options.fallbackModel || '';
    const display = replyCostModelDisplayName(id);
    if (display && !distinctNames.includes(display)) distinctNames.push(display);
  }
  if (distinctNames.length === 0 && options.fallbackModel) {
    const display = replyCostModelDisplayName(options.fallbackModel);
    if (display) distinctNames.push(display);
  }

  const prompt = usage.input + usage.cacheRead + usage.cacheWrite;
  const hitFraction = prompt > 0 && usage.hasCache ? usage.cacheRead / prompt : null;
  const hitLabel = formatReplyPercent(hitFraction) ?? (usage.hitRatePercent !== null ? String(usage.hitRatePercent) + '%' : '');

  const durationLabel = formatReplyDuration(options.durationMs ?? usage.durationMs);

  return {
    totalCostUsd: priced ? totalCostUsd : null,
    totalCostLabel: priced ? formatReplyCostUsd(totalCostUsd!) : null,
    isEstimate: options.isPersonaReply,
    modelCosts,
    showTokens: usage.total > 0,
    totalTokens: usage.total,
    formattedTotalTokens: TokenFormat.count(usage.total),
    inputTokens: usage.input,
    outputTokens: usage.output,
    cacheReadTokens: usage.cacheRead,
    cacheWriteTokens: usage.cacheWrite,
    hitRatePercent: hitFraction !== null ? Math.round(hitFraction * 100) : usage.hitRatePercent,
    hitRateLabel: hitLabel,
    segments,
    durationLabel,
    singleModelLabel: modelCosts.length < 2 && distinctNames.length === 1 ? distinctNames[0] : '',
    modelCount: distinctNames.length,
    lowCache: usage.lowCache
  };
}

export function replyUsageFooterLabel(
  usage: ReplyTokenUsage,
  isPersonaReply: boolean,
  t: (key: string) => string,
  catalogPrices?: ReadonlyMap<string, ModelListPrice | null>,
  fallbackModel?: string
): string {
  const vm = buildReplyCostViewModel(usage, { isPersonaReply, catalogPrices, fallbackModel });
  if (vm.totalCostLabel) {
    return (isPersonaReply ? t('reply_cost_approx_footer') : t('reply_cost_worth_footer'))
      .replace('{amount}', vm.totalCostLabel);
  }
  return usage.compactLabel;
}

export function findFirstUnreadLineIndex(
  lines: readonly DiagnosticLineLike[],
  seenAtMs: number
): number {
  let explicitIdx = -1;
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].unread === true) {
      explicitIdx = i;
      break;
    }
  }
  if (explicitIdx > 0) return explicitIdx;
  if (!Number.isFinite(seenAtMs) || seenAtMs <= 0) return -1;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.role !== 'user' && line.at > seenAtMs) {
      // Only show separator when there is at least one earlier message before it
      return i > 0 ? i : -1;
    }
  }
  return -1;
}

export function findAdjacentUserTurnIndex(
  lines: readonly DiagnosticLineLike[],
  currentFirstVisible: number,
  direction: -1 | 1
): number {
  const userIndices: number[] = [];
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].role === 'user') userIndices.push(i);
  }
  if (userIndices.length === 0) return -1;
  if (direction < 0) {
    for (let i = userIndices.length - 1; i >= 0; i--) {
      if (userIndices[i] < currentFirstVisible) return userIndices[i];
    }
    return userIndices[0];
  }
  for (let i = 0; i < userIndices.length; i++) {
    if (userIndices[i] > currentFirstVisible) return userIndices[i];
  }
  return userIndices[userIndices.length - 1];
}

export interface ExchangeReplyUsageLookup {
  readonly byAnswerId: ReadonlyMap<string, ReplyTokenUsage>;
  readonly rawItemIds: ReadonlySet<string>;
}

interface OrderedTranscriptEntry {
  item: TranscriptItem;
  offset: number;
}

interface ExchangeSegmentAcc {
  entry: string;
  userIDs: string[];
  items: TranscriptItem[];
  ownEntries: Record<string, Object>[];
  reportEntries: Record<string, Object>[];
  answerID: string;
  durationMs: number;
  first: boolean;
}

interface ExchangeReportAcc {
  id: string;
  model: string;
  fast: boolean;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  cacheWrite1h: number;
  costUsd: number | null;
  k: number;
  launched: boolean;
}

function itemBlockPart(id: string): number {
  const hash = id.lastIndexOf('#');
  if (hash < 0) return 0;
  const parsed = Number(id.slice(hash + 1));
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : 0;
}

function orderTranscriptForUsage(items: readonly TranscriptItem[]): TranscriptItem[] {
  const entries: OrderedTranscriptEntry[] = items.map((item: TranscriptItem, offset: number): OrderedTranscriptEntry => ({
    item,
    offset
  }));
  entries.sort((a: OrderedTranscriptEntry, b: OrderedTranscriptEntry): number => {
    const seqA = typeof a.item.seq === 'number' ? a.item.seq : 0;
    const seqB = typeof b.item.seq === 'number' ? b.item.seq : 0;
    if (seqA !== seqB) return seqA - seqB;
    const partA = itemBlockPart(a.item.id || '');
    const partB = itemBlockPart(b.item.id || '');
    if (partA !== partB) return partA - partB;
    return a.offset - b.offset;
  });
  return entries.map((e: OrderedTranscriptEntry): TranscriptItem => e.item);
}

function itemToolCallId(item: TranscriptItem): string {
  const raw = item.tool_use_id ?? item.toolUseId;
  return typeof raw === 'string' ? raw : '';
}

function extractUsageRows(raw: Object | undefined): Record<string, Object>[] {
  if (!raw) return [];
  if (Array.isArray(raw)) {
    const rows: Record<string, Object>[] = [];
    for (let i = 0; i < raw.length; i++) {
      const rec = asObj(raw[i] as Object);
      if (rec) rows.push(rec);
    }
    return rows;
  }
  const single = asObj(raw);
  return single ? [single] : [];
}

function itemUsageEntries(item: TranscriptItem, wantReports: boolean): Record<string, Object>[] {
  const foldObj = asObj(item.fold as Object | undefined);
  const directRows = extractUsageRows((item as Object as Record<string, Object>)['usage']);
  const foldRows = foldObj ? extractUsageRows(foldObj['usage']) : [];
  const allRows = directRows.concat(foldRows);
  const out: Record<string, Object>[] = [];
  for (let i = 0; i < allRows.length; i++) {
    const row = allRows[i];
    if ((row['report'] === true) === wantReports) out.push(row);
  }
  return out;
}

function isViewFeedbackOnlyItem(item: TranscriptItem): boolean {
  if (item.role !== 'user' || item.kind !== 'text' || typeof item.text !== 'string') return false;
  if (!item.text.includes('<persona-view-errors')) return false;
  const stripped = item.text.replace(/<persona-view-errors\b[^>]*>[\s\S]*?<\/persona-view-errors>\s*/g, '');
  return stripped.trim().length === 0;
}

function isTurnInterruptItem(item: TranscriptItem): boolean {
  const rec = item as Object as Record<string, Object>;
  return item.kind === 'notice' && !rec['task'] && typeof item.text === 'string' && item.text.includes('中断');
}

function isWakeItem(item: TranscriptItem): boolean {
  if (item.wake !== true) return false;
  if (item.kind === 'notice') return true;
  if (item.kind === 'tool_result') {
    const taskObj = asObj((item as Object as Record<string, Object>)['task']);
    return asStr(taskObj?.['kind']) === 'agent';
  }
  return false;
}

function isUserUsageMessage(item: TranscriptItem): boolean {
  if (item.role !== 'user') return false;
  if (item.kind === 'text') return true;
  return item.kind === 'image' && !itemToolCallId(item);
}

function launchedTaskIdFromText(text: string | undefined): string {
  if (typeof text !== 'string' || !text) return '';
  const m = /(?:running in background with ID:?|agentId:|Monitor started \(task:?|moved to the background \(ID:?)\s*([A-Za-z0-9_-]+)/.exec(text);
  return m ? m[1] : '';
}

function collectTaskCallOwners(items: readonly TranscriptItem[]): Map<string, string> {
  const byTask = new Map<string, string>();
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rec = it as Object as Record<string, Object>;
    const taskObj = asObj(rec['task']);
    const call = itemToolCallId(it) || asStr(taskObj?.['tool_use_id']);
    if (!call) continue;
    const taskId = asStr(taskObj?.['task_id']) || (it.kind === 'tool_result' ? launchedTaskIdFromText(it.text) : '');
    if (taskId) byTask.set(taskId, call);
  }
  const calls = new Map<string, string>();
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rec = it as Object as Record<string, Object>;
    const taskObj = asObj(rec['task']);
    if (!taskObj || !it.id) continue;
    const mapped = byTask.get(asStr(taskObj['task_id'])) || '';
    const call = itemToolCallId(it) || asStr(taskObj['tool_use_id']) || mapped;
    if (call) calls.set(it.id, call);
  }
  return calls;
}

function collectAttachedAgentNoticeIds(items: readonly TranscriptItem[], calls: ReadonlyMap<string, string>): Set<string> {
  const launches = new Set<string>();
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rec = it as Object as Record<string, Object>;
    const toolName = asStr(rec['tool_name']);
    if (it.kind === 'tool_use' && (toolName === 'Agent' || toolName === 'Task')) {
      const callId = itemToolCallId(it);
      if (callId) launches.add(callId);
    }
  }
  const attached = new Set<string>();
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rec = it as Object as Record<string, Object>;
    const taskObj = asObj(rec['task']);
    if (it.kind === 'notice' && asStr(taskObj?.['kind']) === 'agent' && it.id) {
      const call = calls.get(it.id);
      if (call && launches.has(call)) attached.add(it.id);
    }
  }
  return attached;
}

/**
 * Aggregates full-exchange token usage across work steps, thinking, `fold.usage`, narration,
 * subagent `report: true` updates (deduplicated by `id`), and `first: true` round marking
 * (`TurnUsage.swift:357-524`, `item.go:431`), keyed by each exchange's final `answerID`.
 */
export function aggregateExchangeReplyUsages(items: readonly TranscriptItem[]): ExchangeReplyUsageLookup {
  const rawItemIds = new Set<string>();
  for (let i = 0; i < items.length; i++) {
    if (items[i].id) rawItemIds.add(items[i].id);
  }
  if (items.length === 0) {
    return { byAnswerId: new Map<string, ReplyTokenUsage>(), rawItemIds };
  }

  const ordered = orderTranscriptForUsage(items);
  const calls = collectTaskCallOwners(ordered);
  const attached = collectAttachedAgentNoticeIds(ordered, calls);
  const segs: ExchangeSegmentAcc[] = [];

  for (let i = 0; i < ordered.length; i++) {
    const it = ordered[i];
    if ((it.id && attached.has(it.id)) || isViewFeedbackOnlyItem(it)) continue;
    if (isUserUsageMessage(it)) {
      const hash = (it.id || '').indexOf('#');
      const entry = hash >= 0 ? it.id.slice(0, hash) : (it.id || '');
      const open = segs.length > 0 ? segs[segs.length - 1] : undefined;
      if (open && open.entry === entry && open.items.length === 0) {
        if (it.id) open.userIDs.push(it.id);
      } else {
        segs.push({
          entry,
          userIDs: it.id ? [it.id] : [],
          items: [],
          ownEntries: [],
          reportEntries: [],
          answerID: '',
          durationMs: 0,
          first: false
        });
      }
      continue;
    }
    if (segs.length === 0 || isWakeItem(it)) {
      segs.push({
        entry: '',
        userIDs: [],
        items: [],
        ownEntries: [],
        reportEntries: [],
        answerID: '',
        durationMs: 0,
        first: false
      });
    }
    const currentSeg = segs[segs.length - 1];
    currentSeg.items.push(it);
    const own = itemUsageEntries(it, false);
    for (let uIdx = 0; uIdx < own.length; uIdx++) {
      currentSeg.ownEntries.push(own[uIdx]);
    }
    if (it.kind === 'turn_duration') {
      const td = asObj((it as Object as Record<string, Object>)['turn_duration']);
      const dMs = td ? asNonNegInt(td['duration_ms']) : 0;
      if (dMs > 0) currentSeg.durationMs = dMs;
    }
    if (it.role === 'assistant' && it.kind === 'text' && typeof it.text === 'string' && it.text.trim().length > 0 && it.id) {
      currentSeg.answerID = it.id;
    }
  }

  // Place deduplicated `report: true` entries onto their launching exchange segment (`placeReports`).
  let hasAnyReports = false;
  for (let i = 0; i < ordered.length; i++) {
    if (itemUsageEntries(ordered[i], true).length > 0) { hasAnyReports = true; break; }
  }
  if (hasAnyReports && segs.length > 0) {
    const at = new Map<string, number>();
    const ownKey = (id: string, k: number): void => {
      if (id && !at.has(id)) at.set(id, k);
    };
    const lastResult = new Map<string, string>();
    for (let i = 0; i < ordered.length; i++) {
      const it = ordered[i];
      if (it.kind === 'tool_result' && it.id) {
        const call = itemToolCallId(it);
        if (call) lastResult.set(call, it.id);
      }
    }
    for (let k = 0; k < segs.length; k++) {
      const seg = segs[k];
      for (let u = 0; u < seg.userIDs.length; u++) ownKey(seg.userIDs[u], k);
      const leadingWakeId = seg.userIDs.length === 0 && seg.items.length > 0 && isWakeItem(seg.items[0]) ? seg.items[0].id : '';
      for (let m = 0; m < seg.items.length; m++) {
        const it = seg.items[m];
        if (isTurnInterruptItem(it) || it.kind === 'turn_duration' || it.kind === 'tool_result') continue;
        if (leadingWakeId && it.id === leadingWakeId) continue;
        if (it.kind === 'text' && (!it.text || it.text.trim().length === 0)) continue;
        if (it.id) ownKey(it.id, k);
        if (it.kind === 'tool_use') {
          const call = itemToolCallId(it);
          if (call) {
            ownKey('call:' + call, k);
            const resultId = lastResult.get(call);
            if (resultId) ownKey(resultId, k);
          }
        }
      }
      if (seg.answerID) ownKey(seg.answerID, k);
    }

    const reports = new Map<string, ExchangeReportAcc>();
    const reportOrder: string[] = [];
    let here = 0;
    for (let i = 0; i < ordered.length; i++) {
      const it = ordered[i];
      if (it.id) {
        const owned = at.get(it.id);
        if (owned !== undefined) here = owned;
      }
      const list = itemUsageEntries(it, true);
      if (list.length === 0) continue;
      let launch: number | undefined = undefined;
      const rec = it as Object as Record<string, Object>;
      const taskObj = asObj(rec['task']);
      const callCandidates = [itemToolCallId(it), asStr(taskObj?.['tool_use_id']), it.id ? (calls.get(it.id) || '') : ''];
      for (let c = 0; c < callCandidates.length; c++) {
        const call = callCandidates[c];
        if (!call) continue;
        const targetK = at.get('call:' + call);
        if (targetK !== undefined) { launch = targetK; break; }
      }
      for (let r = 0; r < list.length; r++) {
        const u = list[r];
        const repId = asStr(u['id']);
        if (!repId) continue;
        const repModel = asStr(u['model']);
        const repFast = u['fast'] === true;
        const bucketKey = repId + '\n' + repModel + '\n' + (repFast ? '1' : '0');
        let acc = reports.get(bucketKey);
        if (!acc) {
          acc = {
            id: repId,
            model: repModel,
            fast: repFast,
            input: 0,
            output: 0,
            cacheRead: 0,
            cacheWrite: 0,
            cacheWrite1h: 0,
            costUsd: null,
            k: here,
            launched: false
          };
          reports.set(bucketKey, acc);
          reportOrder.push(bucketKey);
        }
        acc.input = Math.max(acc.input, asNonNegInt(u['in'] ?? u['input']));
        acc.output = Math.max(acc.output, asNonNegInt(u['out'] ?? u['output']));
        acc.cacheRead = Math.max(acc.cacheRead, asNonNegInt(u['cache_read'] ?? u['cacheRead']));
        acc.cacheWrite = Math.max(acc.cacheWrite, asNonNegInt(u['cache_write'] ?? u['cacheWrite']));
        acc.cacheWrite1h = Math.max(acc.cacheWrite1h, asNonNegInt(u['cache_write_1h'] ?? u['cacheWrite1h']));
        const rCost = asNonNegFloat(u['cost_usd'] ?? u['estimated_cost'] ?? u['cost']);
        if (rCost !== null) acc.costUsd = acc.costUsd === null ? rCost : Math.max(acc.costUsd, rCost);
        if (launch !== undefined && (!acc.launched || launch < acc.k)) {
          acc.k = launch;
          acc.launched = true;
        }
      }
    }

    for (let r = 0; r < reportOrder.length; r++) {
      const acc = reports.get(reportOrder[r]);
      if (!acc || acc.k < 0 || acc.k >= segs.length) continue;
      const entryObj: Record<string, Object> = {};
      if (acc.model) entryObj['model'] = acc.model as Object;
      entryObj['in'] = acc.input as Object;
      entryObj['out'] = acc.output as Object;
      entryObj['cache_read'] = acc.cacheRead as Object;
      entryObj['cache_write'] = acc.cacheWrite as Object;
      entryObj['cache_write_1h'] = acc.cacheWrite1h as Object;
      if (acc.fast) entryObj['fast'] = true as Object;
      if (acc.costUsd !== null) entryObj['cost_usd'] = acc.costUsd as Object;
      segs[acc.k].reportEntries.push(entryObj);
    }
  }

  for (let i = 0; i < segs.length; i++) {
    if (segs[i].ownEntries.length > 0 || segs[i].reportEntries.length > 0) {
      segs[i].first = true;
      break;
    }
  }

  const byAnswerId = new Map<string, ReplyTokenUsage>();
  for (let i = 0; i < segs.length; i++) {
    const seg = segs[i];
    if (!seg.answerID) continue;
    const combined = seg.ownEntries.concat(seg.reportEntries);
    if (combined.length === 0) continue;
    const envelope: Record<string, Object> = {};
    envelope['entries'] = combined as Object;
    if (seg.first) envelope['first'] = true as Object;
    if (seg.durationMs > 0) envelope['duration_ms'] = seg.durationMs as Object;
    const parsed = parseReplyTokenUsage(envelope as Object);
    if (parsed) byAnswerId.set(seg.answerID, parsed);
  }
  return { byAnswerId, rawItemIds };
}

// ============================================================================
// Wave 44D: Indexed collection helpers (#25996 parity) & DEBUG Chat Traces (#26100)
// ============================================================================

/** Builds a first-wins key -> item map in O(N) so repeated lookups execute in O(1). */
function buildFirstMatchMap<T>(items: readonly T[], keyOf: (item: T) => string): Map<string, T> {
  const map = new Map<string, T>();
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    const key = keyOf(item);
    if (key && !map.has(key)) map.set(key, item);
  }
  return map;
}

/**
 * Snapshot-keyed index cache backed by a WeakMap on the immutable array reference.
 * Rebuilds at most once in O(N) per array replacement and serves subsequent key lookups in O(1).
 */
export class SnapshotIndexCache<T> {
  private readonly cache: WeakMap<readonly T[], Map<string, T>> = new WeakMap<readonly T[], Map<string, T>>();

  private ensure(items: readonly T[], keyOf: (item: T) => string): Map<string, T> {
    let map = this.cache.get(items);
    if (!map) {
      map = buildFirstMatchMap(items, keyOf);
      this.cache.set(items, map);
    }
    return map;
  }

  get(items: readonly T[], key: string, keyOf: (item: T) => string): T | undefined {
    if (!key || items.length === 0) return undefined;
    return this.ensure(items, keyOf).get(key);
  }

  has(items: readonly T[], key: string, keyOf: (item: T) => string): boolean {
    if (!key || items.length === 0) return false;
    return this.ensure(items, keyOf).has(key);
  }
}

/**
 * WeakMap-backed string Set cache keyed on an immutable `readonly string[]` array reference.
 * Replaces repeated `.includes(...)` O(N) scans inside render/filter loops with O(1) `.has(...)`.
 */
export class SnapshotStringSetCache {
  private readonly cache: WeakMap<readonly string[], Set<string>> = new WeakMap<readonly string[], Set<string>>();

  forArray(values: readonly string[] | undefined): Set<string> {
    if (!values || values.length === 0) return EMPTY_STRING_SET;
    let set = this.cache.get(values);
    if (!set) {
      set = new Set<string>(values);
      this.cache.set(values, set);
    }
    return set;
  }
}

const EMPTY_STRING_SET: Set<string> = new Set<string>();

export const CHAT_TRACE_CAPACITY: number = 80;
export const CHAT_TRACE_MAX_CHATS: number = 64;

// HubTransport can obtain its error code from a response body or its socket reason from
// a native exception. Only known protocol/transport codes may cross into the clipboard.
const TRACE_FAILURE_CODES: ReadonlySet<string> = new Set<string>([
  'bad_gateway', 'bad_request', 'cancelled', 'certificate_timeout', 'client_closed',
  'cloudflare_access_rejected', 'cloudflare_access_required', 'connect_failed', 'connect_timeout',
  'connection_closed', 'dns_no_addresses', 'forbidden', 'frame_too_large', 'http_error',
  'hub_identity_mismatch', 'hub_pin_mismatch', 'hub_unavailable', 'internal_error',
  'invalid_frame', 'invalid_upgrade', 'not_found', 'offline', 'permission_denied',
  'redirect_refused', 'request_failed', 'response_invalid', 'response_too_large', 'server_closed',
  'service_unavailable', 'socket_closed', 'socket_write_failed', 'socket_write_timeout',
  'transport_failed', 'unauthorized', 'upgrade_rejected', 'upgrade_write_timeout'
]);

function traceFailureCode(raw: Object | undefined): string {
  return typeof raw === 'string' && TRACE_FAILURE_CODES.has(raw) ? raw : '-';
}

function formatChatTraceLink(state: string, stalled: boolean, grace: boolean, why: string): string {
  const suffix = ' stalled=' + (stalled ? '1' : '0') + ' grace=' + (grace ? '1' : '0');
  if (state === 'connecting' || state === 'idle') return 'link ' + state + suffix;
  if (state === 'connected' || state === 'online' || state === 'ready') return 'link connected' + suffix;
  return 'link failed(' + traceFailureCode(why || state) + ')' + suffix;
}

function formatChatTraceFailure(error: Object | Error | null | undefined): string {
  if (!error) return 'Error -';
  const rec = error as Record<string, Object>;
  const status = rec['status'];
  const code = traceFailureCode(rec['code']);
  if (typeof status === 'number' || rec['name'] === 'HttpFailure') {
    const httpStatus = typeof status === 'number' && Number.isInteger(status) && status >= 100 && status <= 599 ? status : 0;
    return 'hub status=' + String(httpStatus) + ' code=' + code;
  }
  if (rec['name'] === 'AbortError' || code === 'cancelled' || rec['message'] === 'cancelled') return 'Error cancelled';
  return 'Error ' + (code === '-' ? traceFailureCode(rec['message']) : code);
}

type ChatTraceStoreLifecycleReason = 'dropped' | 'evicted' | 'cleared';
type ChatTraceReadPhase = 'items' | 'fill' | 'reload';

/** Presence of a bucket is the user's consent to capture diagnostics for precisely that chat. */
export class ChatTraceRecorder {
  private readonly buckets: Map<string, string[]> = new Map<string, string[]>();

  private readonly listeners: Set<(key: string) => void> = new Set<(key: string) => void>();

  observe(chatKey: string, changed: (enabled: boolean, count: number) => void): () => void {
    const listener = (key: string): void => {
      if (key === chatKey) changed(this.isEnabled(key), this.count(key));
    };
    this.listeners.add(listener);
    listener(chatKey);
    return (): void => { this.listeners.delete(listener); };
  }

  private notify(chatKey: string): void {
    this.listeners.forEach((listener: (key: string) => void): void => listener(chatKey));
  }

  isEnabled(chatKey: string): boolean { return this.buckets.has(chatKey); }

  setEnabled(chatKey: string, enabled: boolean): void {
    if (!enabled) {
      if (this.buckets.delete(chatKey)) this.notify(chatKey);
      return;
    }
    if (!chatKey || this.buckets.has(chatKey)) return;
    if (this.buckets.size >= CHAT_TRACE_MAX_CHATS) {
      const oldest = this.buckets.keys().next();
      if (!oldest.done) {
        this.buckets.delete(oldest.value);
        this.notify(oldest.value);
      }
    }
    this.buckets.set(chatKey, []);
    this.notify(chatKey);
  }

  private append(chatKey: string, line: string, nowMs?: number): void {
    const bucket = this.buckets.get(chatKey);
    if (!bucket) return;
    this.buckets.delete(chatKey);
    if (bucket.length >= CHAT_TRACE_CAPACITY) bucket.shift();
    const stamp = new Date(nowMs ?? Date.now()).toISOString().slice(11, 23);
    bucket.push('[' + stamp + '] ' + line);
    this.buckets.set(chatKey, bucket);
    this.notify(chatKey);
  }

  noteLines(chatKey: string, count: number, running: boolean, nowMs?: number): void {
    if (this.isEnabled(chatKey)) this.append(chatKey, 'lines=' + String(count) + ' running=' + (running ? '1' : '0'), nowMs);
  }

  noteLink(chatKey: string, state: string, stalled: boolean = false, grace: boolean = false,
    why: string = '', nowMs?: number): void {
    if (this.isEnabled(chatKey)) this.append(chatKey, formatChatTraceLink(state, stalled, grace, why), nowMs);
  }

  noteLinkShown(chatKey: string, phase: 'connected' | 'failed', nowMs?: number): void {
    if (this.isEnabled(chatKey)) this.append(chatKey, phase === 'connected' ? 'link shown connected' : 'link shown failed', nowMs);
  }

  noteStoreMade(chatKey: string, items: number, covered: number, nowMs?: number): void {
    if (this.isEnabled(chatKey)) this.append(chatKey, 'store made items=' + String(items) + ' covered=' + String(covered), nowMs);
  }

  noteStoreLifecycle(chatKey: string, reason: ChatTraceStoreLifecycleReason, nowMs?: number): void {
    if (!this.isEnabled(chatKey)) return;
    const cause = reason === 'dropped' ? 'dropped: its group went away' : reason === 'evicted' ? 'evicted from memory' : 'cleared';
    this.append(chatKey, 'store ' + cause, nowMs);
  }

  noteStoreEmptied(chatKey: string, kind: string, before: number, after: number, resetsBefore: number,
    resetsAfter: number, historyChanged: boolean, nowMs?: number): void {
    if (!this.isEnabled(chatKey)) return;
    const batch = kind === 'replace' || kind === 'after' || kind === 'snapshot' ? kind : 'batch';
    this.append(chatKey, 'store emptied by ' + batch + ' batch: items ' + String(before) + '→' + String(after) +
      ' resets ' + String(resetsBefore) + '→' + String(resetsAfter) + ' history ' + (historyChanged ? 'changed' : 'same'), nowMs);
  }

  noteReadFailure(chatKey: string, phase: ChatTraceReadPhase, error: Object | Error | null | undefined,
    covered: number = 0, autoRetry: boolean = false, nowMs?: number): void {
    if (!this.isEnabled(chatKey)) return;
    const failure = formatChatTraceFailure(error);
    if (phase === 'fill') this.append(chatKey, 'fill failed after covered=' + String(covered) + ': ' + failure, nowMs);
    else if (phase === 'reload') this.append(chatKey, 'reload failed: ' + failure, nowMs);
    else this.append(chatKey, 'items failed: ' + failure + (autoRetry ? ' (auto retry)' : ''), nowMs);
  }

  noteHubErrorFrame(chatKey: string, items: number, anchored: boolean, nowMs?: number): void {
    if (this.isEnabled(chatKey)) {
      this.append(chatKey, 'hub error frame (items ' + String(items) + ', anchored ' + (anchored ? '1' : '0') + ')', nowMs);
    }
  }

  count(chatKey: string): number { return this.buckets.get(chatKey)?.length || 0; }

  text(chatKey: string, localizedEntryCount: string): string {
    const rows = this.buckets.get(chatKey);
    if (!rows || rows.length === 0) return '';
    return [localizedEntryCount.replace('{count}', String(rows.length)), ...rows].join('\n');
  }
}

export const chatTrace: ChatTraceRecorder = new ChatTraceRecorder();
