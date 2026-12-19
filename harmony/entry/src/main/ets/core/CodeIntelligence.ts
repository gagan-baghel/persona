/**
 * Pure TypeScript helpers for `#20701` `contributes.code_intelligence` extension point:
 * - Feature detection (`code_intelligence`) & live event (`code_intelligence_changed`)
 * - Status endpoint (`GET /api/v1/machines/{mid}/code-intel/status`)
 * - Query endpoints (`POST /api/v1/machines/{mid}/code-intel/{definition,implementation,references,hover,symbols}`)
 * - Extension metadata extraction for `contributes.code_intelligence` / `contributions`
 *
 * Uses Harmony-local type names (`HarmonyCodeIntel*`) to avoid any wire schema collisions.
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export const FEATURE_CODE_INTELLIGENCE: string = 'code_intelligence';
export const EVENT_CODE_INTELLIGENCE_CHANGED: string = 'code_intelligence_changed';
export const CONTRIBUTION_POINT_CODE_INTELLIGENCE: string = 'code_intelligence';

export type HarmonyCodeIntelCapability =
  | 'definition'
  | 'implementation'
  | 'references'
  | 'hover'
  | 'symbols';

export type HarmonyCodeIntelLanguageStatus = 'ok' | 'missing' | 'disabled';

export type HarmonyCodeIntelUnavailableReason =
  | 'no_provider'
  | 'not_on_machine'
  | 'offline'
  | 'failed';

export type HarmonyCodeIntelQueryOp =
  | 'definition'
  | 'implementation'
  | 'references'
  | 'hover'
  | 'symbols';

export interface HarmonyCodeIntelLanguage {
  readonly lang: string;
  readonly status: HarmonyCodeIntelLanguageStatus;
  readonly binary: string;
}

export interface HarmonyCodeIntelStatus {
  readonly available: boolean;
  readonly reason: string;
  readonly extension: string;
  readonly contribution: string;
  readonly name: string;
  readonly capabilities: HarmonyCodeIntelCapability[];
  readonly languages: HarmonyCodeIntelLanguage[];
  readonly roots: string[];
}

export interface HarmonyCodeIntelSymbol {
  readonly name: string;
  readonly kind: string;
  readonly detail: string;
  readonly container: string;
  readonly line: number;
  readonly col: number;
  readonly depth: number;
}

export interface HarmonyCodeIntelSymbolsReply {
  readonly symbols: HarmonyCodeIntelSymbol[];
  readonly no_server: string;
  readonly warming: boolean;
}

export interface HarmonyCodeIntelLocation {
  readonly path: string;
  readonly repo: string;
  readonly rel: string;
  readonly line: number;
  readonly col: number;
  readonly preview: string;
}

export interface HarmonyCodeIntelLocationsReply {
  readonly locations: HarmonyCodeIntelLocation[];
  readonly word: string;
  readonly no_server: string;
  readonly warming: boolean;
}

export interface HarmonyCodeIntelHoverReply {
  readonly text: string;
  readonly markdown: boolean;
  readonly word: string;
  readonly no_server: string;
  readonly warming: boolean;
}

export interface HarmonyCodeIntelProviderMeta {
  readonly extensionId: string;
  readonly extensionName: string;
  readonly enabled: boolean;
  readonly contributionIds: string[];
}

export interface HarmonyCodeIntelSummary {
  readonly available: boolean;
  readonly providerLabel: string;
  readonly readyLanguages: number;
  readonly missingLanguages: number;
  readonly disabledLanguages: number;
  readonly totalLanguages: number;
  readonly reasonKey: string;
}

const VALID_CAPABILITIES: readonly string[] = [
  'definition', 'implementation', 'references', 'hover', 'symbols'
];
const VALID_LANG_STATUSES: readonly string[] = ['ok', 'missing', 'disabled'];

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = rec[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.floor(value) : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

export function supportsCodeIntelligenceFeature(features: readonly string[]): boolean {
  return features.includes(FEATURE_CODE_INTELLIGENCE);
}

export function codeIntelStatusPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/code-intel/status';
}

export function codeIntelQueryPath(machineId: string, op: HarmonyCodeIntelQueryOp): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/code-intel/' + op;
}

export function buildCodeIntelFileQueryBody(
  path: string,
  repo: string = '',
  revision: string = ''
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['path'] = path;
  if (repo) body['repo'] = repo;
  if (revision) body['revision'] = revision;
  return body;
}

export function buildCodeIntelPositionQueryBody(
  path: string,
  line: number,
  col: number,
  repo: string = '',
  revision: string = ''
): Record<string, Object> {
  const body = buildCodeIntelFileQueryBody(path, repo, revision);
  body['line'] = Math.max(1, Math.floor(line));
  body['col'] = Math.max(1, Math.floor(col));
  return body;
}

export function parseHarmonyCodeIntelStatus(raw: Record<string, Object>): HarmonyCodeIntelStatus {
  const available = bool(raw, 'available', false);
  const capabilities: HarmonyCodeIntelCapability[] = [];
  if (Array.isArray(raw['capabilities'])) {
    for (const item of raw['capabilities'] as Object[]) {
      if (typeof item === 'string' && VALID_CAPABILITIES.includes(item) && !capabilities.includes(item as HarmonyCodeIntelCapability)) {
        capabilities.push(item as HarmonyCodeIntelCapability);
      }
    }
  }
  const languages: HarmonyCodeIntelLanguage[] = [];
  if (Array.isArray(raw['languages'])) {
    for (const item of raw['languages'] as Object[]) {
      const rec = asRecord(item);
      const lang = str(rec, 'lang').trim();
      const status = str(rec, 'status').trim();
      if (!lang || !VALID_LANG_STATUSES.includes(status)) continue;
      languages.push({
        lang,
        status: status as HarmonyCodeIntelLanguageStatus,
        binary: str(rec, 'binary')
      });
    }
  }
  const roots: string[] = [];
  if (Array.isArray(raw['roots'])) {
    for (const item of raw['roots'] as Object[]) {
      if (typeof item === 'string' && item.trim()) roots.push(item.trim());
    }
  }
  return {
    available,
    reason: str(raw, 'reason').trim(),
    extension: str(raw, 'extension').trim(),
    contribution: str(raw, 'contribution').trim(),
    name: str(raw, 'name').trim(),
    capabilities,
    languages,
    roots
  };
}

export function parseHarmonyCodeIntelSymbols(raw: Record<string, Object>): HarmonyCodeIntelSymbolsReply {
  const rows = Array.isArray(raw['symbols']) ? (raw['symbols'] as Object[]) : [];
  const symbols: HarmonyCodeIntelSymbol[] = [];
  for (const item of rows) {
    const rec = asRecord(item);
    const name = str(rec, 'name').trim();
    if (!name) continue;
    symbols.push({
      name,
      kind: str(rec, 'kind').trim() || 'symbol',
      detail: str(rec, 'detail'),
      container: str(rec, 'container'),
      line: Math.max(1, num(rec, 'line', 1)),
      col: Math.max(1, num(rec, 'col', 1)),
      depth: Math.max(0, Math.min(64, num(rec, 'depth', 0)))
    });
  }
  return {
    symbols,
    no_server: str(raw, 'no_server').trim(),
    warming: bool(raw, 'warming', false)
  };
}

export function parseHarmonyCodeIntelLocations(raw: Record<string, Object>): HarmonyCodeIntelLocationsReply {
  const rows = Array.isArray(raw['locations']) ? (raw['locations'] as Object[]) : [];
  const locations: HarmonyCodeIntelLocation[] = [];
  for (const item of rows) {
    const rec = asRecord(item);
    const path = str(rec, 'path').trim();
    if (!path) continue;
    locations.push({
      path,
      repo: str(rec, 'repo').trim(),
      rel: str(rec, 'rel').trim(),
      line: Math.max(1, num(rec, 'line', 1)),
      col: Math.max(1, num(rec, 'col', 1)),
      preview: str(rec, 'preview')
    });
  }
  return {
    locations,
    word: str(raw, 'word'),
    no_server: str(raw, 'no_server').trim(),
    warming: bool(raw, 'warming', false)
  };
}

export function parseHarmonyCodeIntelHover(raw: Record<string, Object>): HarmonyCodeIntelHoverReply {
  return {
    text: str(raw, 'text'),
    markdown: bool(raw, 'markdown', false),
    word: str(raw, 'word'),
    no_server: str(raw, 'no_server').trim(),
    warming: bool(raw, 'warming', false)
  };
}

/**
 * Extracts `contributes.code_intelligence` contribution IDs from an extension list row or detail record.
 * Handles both `contributes: { code_intelligence: ["lsp"] | [{ id: "lsp" }] }` and
 * `contributions: [{ point: "code_intelligence", id: "lsp", enabled: true }]`.
 */
export function extractCodeIntelContributionsFromExtension(
  extensionRecord: Record<string, Object>
): string[] {
  const out: string[] = [];
  const contributes = asRecord(extensionRecord['contributes']);
  const rawList = contributes[CONTRIBUTION_POINT_CODE_INTELLIGENCE];
  if (Array.isArray(rawList)) {
    for (const item of rawList as Object[]) {
      if (typeof item === 'string') {
        const clean = item.trim();
        if (clean && !out.includes(clean)) out.push(clean);
      } else {
        const id = str(asRecord(item), 'id').trim();
        if (id && !out.includes(id)) out.push(id);
      }
    }
  }
  const contributions = extensionRecord['contributions'];
  if (Array.isArray(contributions)) {
    for (const item of contributions as Object[]) {
      const rec = asRecord(item);
      if (str(rec, 'point').trim() !== CONTRIBUTION_POINT_CODE_INTELLIGENCE) continue;
      const id = str(rec, 'id').trim();
      if (id && !out.includes(id)) out.push(id);
    }
  }
  return out;
}

export function extractCodeIntelligenceProviders(
  extensions: readonly Record<string, Object>[]
): HarmonyCodeIntelProviderMeta[] {
  const out: HarmonyCodeIntelProviderMeta[] = [];
  for (const ext of extensions) {
    const ids = extractCodeIntelContributionsFromExtension(ext);
    if (ids.length === 0) continue;
    const extensionId = str(ext, 'id').trim();
    if (!extensionId) continue;
    out.push({
      extensionId,
      extensionName: str(ext, 'name').trim() || extensionId,
      enabled: bool(ext, 'enabled', false),
      contributionIds: ids
    });
  }
  return out;
}

export function codeIntelUnavailableReasonKey(reason: string): string {
  switch ((reason || '').trim()) {
    case 'not_on_machine': return 'code_intel_reason_not_on_machine';
    case 'offline': return 'code_intel_reason_offline';
    case 'failed': return 'code_intel_reason_failed';
    default: return 'code_intel_reason_no_provider';
  }
}

export function summarizeHarmonyCodeIntelStatus(
  status: HarmonyCodeIntelStatus
): HarmonyCodeIntelSummary {
  let readyLanguages = 0;
  let missingLanguages = 0;
  let disabledLanguages = 0;
  for (const lang of status.languages) {
    if (lang.status === 'ok') readyLanguages++;
    else if (lang.status === 'missing') missingLanguages++;
    else if (lang.status === 'disabled') disabledLanguages++;
  }
  return {
    available: status.available,
    providerLabel: status.name || status.extension || status.contribution,
    readyLanguages,
    missingLanguages,
    disabledLanguages,
    totalLanguages: status.languages.length,
    reasonKey: status.available ? '' : codeIntelUnavailableReasonKey(status.reason)
  };
}
