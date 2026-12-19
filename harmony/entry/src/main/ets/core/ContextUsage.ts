export const CONTEXT_WARN_USED: number = 80;
export const CONTEXT_DANGER_USED: number = 90;

export type ContextUsageTier = 'ok' | 'warn' | 'danger';

export interface UnifiedContextUsage {
  readonly tokens: number;
  readonly window: number;
  readonly usedPercent: number;
  readonly leftPercent: number;
  readonly tier: ContextUsageTier;
  readonly cacheHitPercent: number | null;
  readonly cacheExpired: boolean;
  readonly cacheExpiresAtMs: number | null;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (raw === undefined || raw === null || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function positiveInt(raw: Object | undefined): number {
  return typeof raw === 'number' && Number.isFinite(raw) && raw > 0 ? Math.trunc(raw) : 0;
}

export function contextTierForPercent(usedPercent: number): ContextUsageTier {
  if (usedPercent >= CONTEXT_DANGER_USED) return 'danger';
  if (usedPercent >= CONTEXT_WARN_USED) return 'warn';
  return 'ok';
}

function extractCacheStats(
  primary: Record<string, Object> | null,
  fallback: Record<string, Object> | null,
  nowMs: number,
): { cacheHitPercent: number | null; cacheExpired: boolean; cacheExpiresAtMs: number | null } {
  const sources: Record<string, Object>[] = [];
  if (primary) sources.push(primary);
  if (fallback) sources.push(fallback);

  let cacheHitPercent: number | null = null;
  let cacheExpired = false;
  let cacheExpiresAtMs: number | null = null;

  for (const src of sources) {
    const promptCache = asObj(src['prompt_cache']);
    const usageObj = asObj(src['usage']);

    if (cacheHitPercent === null) {
      if (promptCache && typeof promptCache['hit_rate'] === 'number' && Number.isFinite(promptCache['hit_rate'] as number)) {
        const rawRate = promptCache['hit_rate'] as number;
        const pct = Math.round(rawRate <= 1 ? rawRate * 100 : rawRate);
        cacheHitPercent = Math.min(100, Math.max(0, pct));
      } else {
        const cacheRead = positiveInt(promptCache?.['cache_read']) || positiveInt(usageObj?.['cache_read']);
        const cacheWrite =
          positiveInt(promptCache?.['cache_write'] ?? promptCache?.['tokens']) ||
          positiveInt(usageObj?.['cache_write']);
        const inputTokens = positiveInt(promptCache?.['in']) || positiveInt(usageObj?.['in']);
        const denom = inputTokens + cacheWrite + cacheRead;
        if (denom > 0 && cacheRead > 0) {
          cacheHitPercent = Math.min(100, Math.max(0, Math.round((cacheRead / denom) * 100)));
        }
      }
    }

    if (cacheExpiresAtMs === null && promptCache && typeof promptCache['expires_at'] === 'string') {
      const exp = Date.parse(promptCache['expires_at'] as string);
      if (Number.isFinite(exp)) {
        cacheExpiresAtMs = exp;
        cacheExpired = nowMs >= exp;
      }
    }
  }

  return { cacheHitPercent, cacheExpired, cacheExpiresAtMs };
}

/**
 * Merges session snapshot (`session.context_tokens` / `session.context_window`) with optional
 * `/sessions/{mid}/{sid}/info` payload, respecting `usage_unknown` and prompt cache TTL.
 */
export function computeContextUsage(
  sessionData: Object | null | undefined,
  infoData?: Object | null | undefined,
  nowMs: number = Date.now(),
): UnifiedContextUsage | null {
  const session = asObj(sessionData);
  const info = asObj(infoData);
  if (info?.['usage_unknown'] === true || session?.['usage_unknown'] === true) {
    return null;
  }

  const tokens = positiveInt(info?.['context_tokens']) || positiveInt(session?.['context_tokens']);
  const window = positiveInt(info?.['context_window']) || positiveInt(session?.['context_window']);
  if (tokens <= 0 || window <= 0) {
    return null;
  }

  const usedPercent = Math.min(100, Math.max(0, Math.round((tokens / window) * 100)));
  const leftPercent = Math.max(0, 100 - usedPercent);
  const tier = contextTierForPercent(usedPercent);
  const cache = extractCacheStats(info, session, nowMs);

  return {
    tokens,
    window,
    usedPercent,
    leftPercent,
    tier,
    cacheHitPercent: cache.cacheHitPercent,
    cacheExpired: cache.cacheExpired,
    cacheExpiresAtMs: cache.cacheExpiresAtMs,
  };
}
