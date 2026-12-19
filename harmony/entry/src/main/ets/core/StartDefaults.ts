import type { JsonObject } from './Domain';

const MAX_START_DEFAULTS_RULES = 16;
const MAX_START_DEFAULTS_CANDIDATES = 16;
const MAX_START_DEFAULTS_MATCHER_ITEMS = 16;
const MAX_START_DEFAULTS_MATCHER_BYTES = 128;
const MAX_WEIGHT = 1000;
const MAX_PRIORITY = 1000;
const VALID_EFFORTS: readonly string[] = ['low', 'medium', 'high', 'xhigh', 'max', 'auto'];
const VALID_AGY_MODES: readonly string[] = ['boost', 'goal', 'teamwork'];
const VALID_GOALS: readonly string[] = ['done_when', 'off'];

export const START_DEFAULTS_ENDPOINT = '/api/v1/assistant/start-defaults';

export interface StartDefaultsMatch {
  supervisor: string[];
  role: string;
  readonly?: boolean;
  directions: string[];
  projects: string[];
  invalid?: boolean;
}

export interface StartDefaultsCandidate {
  name: string;
  priority: number;
  weight: number;
}

export interface StartDefaultsThen {
  candidates: StartDefaultsCandidate[];
  effort: string;
  ultracode?: boolean;
  agyMode: string;
  goal: string;
  planFirst: boolean;
}

export interface StartDefaultsRule {
  appliesWhen: StartDefaultsMatch;
  then: StartDefaultsThen;
}

export interface StartDefaultsPolicy {
  rules: StartDefaultsRule[];
  expiresAt: string;
  by: string;
}

export interface StartFacts {
  supervisor: string;
  role: string;
  readonly: boolean;
  direction: string;
  project: string;
}

export type StartDefaultsMatchScope = 'direction_project' | 'direction' | 'project' | 'global' | 'none';

export interface ResolvedStartDefaults {
  matchedRuleIndex: number;
  scope: StartDefaultsMatchScope;
  rule?: StartDefaultsRule;
  candidate?: StartDefaultsCandidate;
  presetName: string;
  effort: string;
  agyMode: string;
  goal: string;
  ultracode?: boolean;
  planFirst: boolean;
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function asString(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function asBool(value: Object | undefined): boolean | undefined {
  return typeof value === 'boolean' ? value : undefined;
}

function asInt(value: Object | undefined, fallback: number = 0): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.floor(value) : fallback;
}

function asDistinctStrings(value: Object | undefined): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const item of value) {
    const clean = asString(item);
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      out.push(clean);
    }
  }
  return out;
}

function utf8ByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code <= 0x7f) {
      bytes += 1;
    } else if (code <= 0x7ff) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff) {
      bytes += 4;
      i += 1;
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

function validMatcherID(id: string): boolean {
  if (!id || utf8ByteLength(id) > MAX_START_DEFAULTS_MATCHER_BYTES) return false;
  return /^[\p{L}\p{N}\-_.:]+$/u.test(id);
}

function validateMatcherList(raw: Object | undefined): { values: string[]; invalid: boolean } {
  if (raw === undefined || raw === null) return { values: [], invalid: false };
  if (!Array.isArray(raw)) return { values: [], invalid: true };
  const arr = raw as Object[];
  if (arr.length > MAX_START_DEFAULTS_MATCHER_ITEMS) return { values: [], invalid: true };
  const out: string[] = [];
  const seen = new Set<string>();
  for (const entry of arr) {
    const clean = asString(entry);
    if (!validMatcherID(clean) || seen.has(clean)) {
      return { values: [], invalid: true };
    }
    seen.add(clean);
    out.push(clean);
  }
  return { values: out, invalid: false };
}

function parseCandidate(raw: Object | undefined): StartDefaultsCandidate | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const name = asString(rec['name']);
  if (!name || name.length > 64 || name.includes('\u0000')) return undefined;
  const priorityRaw = asInt(rec['priority'], 0);
  const weightRaw = asInt(rec['weight'], 1);
  return {
    name,
    priority: Math.max(0, Math.min(MAX_PRIORITY, priorityRaw)),
    weight: Math.max(1, Math.min(MAX_WEIGHT, weightRaw <= 0 ? 1 : weightRaw))
  };
}

function matchesEqual(a: StartDefaultsMatch, b: StartDefaultsMatch): boolean {
  if (a.invalid || b.invalid) return false;
  if (a.role !== b.role || a.readonly !== b.readonly) return false;
  if (a.supervisor.length !== b.supervisor.length) return false;
  for (let i = 0; i < a.supervisor.length; i++) {
    if (a.supervisor[i] !== b.supervisor[i]) return false;
  }
  if (a.directions.length !== b.directions.length) return false;
  for (let i = 0; i < a.directions.length; i++) {
    if (a.directions[i] !== b.directions[i]) return false;
  }
  if (a.projects.length !== b.projects.length) return false;
  for (let i = 0; i < a.projects.length; i++) {
    if (a.projects[i] !== b.projects[i]) return false;
  }
  return true;
}

function parseMatch(raw: Record<string, Object> | undefined): StartDefaultsMatch {
  const rec = raw || {};
  const dirs = validateMatcherList(rec['directions']);
  const projs = validateMatcherList(rec['projects']);
  return {
    supervisor: asDistinctStrings(rec['supervisor']),
    role: asString(rec['role']),
    readonly: asBool(rec['readonly']),
    directions: dirs.values,
    projects: projs.values,
    invalid: dirs.invalid || projs.invalid
  };
}

function parseThen(raw: Record<string, Object> | undefined): StartDefaultsThen {
  const rec = raw || {};
  const listRaw = Array.isArray(rec['candidates'])
    ? (rec['candidates'] as Object[])
    : Array.isArray(rec['presets'])
      ? (rec['presets'] as Object[])
      : [];
  const candidates: StartDefaultsCandidate[] = [];
  for (const entry of listRaw) {
    if (candidates.length >= MAX_START_DEFAULTS_CANDIDATES) break;
    const parsed = parseCandidate(entry);
    if (parsed) candidates.push(parsed);
  }
  const effortRaw = asString(rec['effort']);
  const agyModeRaw = asString(rec['agy_mode']);
  const goalRaw = asString(rec['goal']);
  return {
    candidates,
    effort: VALID_EFFORTS.includes(effortRaw) ? effortRaw : '',
    ultracode: asBool(rec['ultracode']),
    agyMode: VALID_AGY_MODES.includes(agyModeRaw) ? agyModeRaw : '',
    goal: VALID_GOALS.includes(goalRaw) ? goalRaw : '',
    planFirst: Boolean(asBool(rec['plan_first']))
  };
}

/** Parses `GET /api/v1/assistant/start-defaults` payload supporting `applies_when` / `when` and `candidates` / `presets`. */
export function parseStartDefaultsPolicy(raw: JsonObject | undefined): StartDefaultsPolicy {
  const root = (raw || {}) as Record<string, Object>;
  const policyObj = asRecord(root['policy']) || asRecord(root['start_defaults']) || root;
  const rulesRaw = Array.isArray(policyObj['rules']) ? (policyObj['rules'] as Object[]) : [];
  const rules: StartDefaultsRule[] = [];
  for (const item of rulesRaw) {
    if (rules.length >= MAX_START_DEFAULTS_RULES) break;
    const rec = asRecord(item);
    if (!rec) continue;
    const appliesObj = asRecord(rec['applies_when']);
    const whenObj = asRecord(rec['when']);
    const thenObj = asRecord(rec['then']);
    if (!thenObj) continue;

    let match: StartDefaultsMatch;
    if (appliesObj && whenObj) {
      const a = parseMatch(appliesObj);
      const b = parseMatch(whenObj);
      match = matchesEqual(a, b) ? a : { supervisor: [], role: '', directions: [], projects: [], invalid: true };
    } else if (appliesObj) {
      match = parseMatch(appliesObj);
    } else if (whenObj) {
      match = parseMatch(whenObj);
    } else {
      match = parseMatch(undefined);
    }
    rules.push({
      appliesWhen: match,
      then: parseThen(thenObj)
    });
  }
  return {
    rules,
    expiresAt: asString(policyObj['expires_at']),
    by: asString(policyObj['by'])
  };
}

function matchesRule(rule: StartDefaultsRule, facts: StartFacts): boolean {
  const m = rule.appliesWhen;
  if (m.invalid) return false;
  if (m.supervisor.length > 0 && !m.supervisor.includes(facts.supervisor)) return false;
  if (m.role && m.role !== facts.role) return false;
  if (m.readonly !== undefined && m.readonly !== facts.readonly) return false;
  if (m.directions.length > 0 && (!facts.direction || !m.directions.includes(facts.direction))) return false;
  if (m.projects.length > 0 && (!facts.project || !m.projects.includes(facts.project))) return false;
  return true;
}

function ruleScope(rule: StartDefaultsRule): StartDefaultsMatchScope {
  const hasDir = rule.appliesWhen.directions.length > 0;
  const hasProj = rule.appliesWhen.projects.length > 0;
  if (hasDir && hasProj) return 'direction_project';
  if (hasDir) return 'direction';
  if (hasProj) return 'project';
  return 'global';
}

function pickTopPriorityCandidate(
  candidates: StartDefaultsCandidate[],
  roll?: (totalWeight: number) => number
): StartDefaultsCandidate | undefined {
  if (!candidates.length) return undefined;
  let topPriority = candidates[0].priority;
  for (let i = 1; i < candidates.length; i++) {
    if (candidates[i].priority > topPriority) topPriority = candidates[i].priority;
  }
  const topGroup = candidates.filter((c: StartDefaultsCandidate) => c.priority === topPriority);
  if (topGroup.length === 1) return topGroup[0];
  const firstWeight = topGroup[0].weight;
  const weightsDiffer = topGroup.some((c: StartDefaultsCandidate) => c.weight !== firstWeight);
  if (!weightsDiffer || !roll) return topGroup[0];
  let totalWeight = 0;
  for (const c of topGroup) totalWeight += c.weight;
  if (totalWeight <= 0) return topGroup[0];
  let left = Math.max(0, Math.min(totalWeight - 1, Math.floor(roll(totalWeight))));
  for (const c of topGroup) {
    if (left < c.weight) return c;
    left -= c.weight;
  }
  return topGroup[topGroup.length - 1];
}

function policyExpired(expiresAt: string, nowMs: number): boolean {
  const raw = (expiresAt || '').trim();
  if (!raw) return false;
  const parsed = Date.parse(raw);
  if (!Number.isFinite(parsed)) return true;
  return parsed <= nowMs;
}

/**
 * Resolves effective start defaults matching `start_defaults.go`:
 * - Expired policies return `'none'`.
 * - Rules are evaluated strictly in array order (`first fitting rule wins`, matching `matchStartDefaults`).
 * - Goal is taken from the first fitting rule naming a non-empty `goal` if omitted on the first match.
 */
export function resolveStartDefaults(
  policy: StartDefaultsPolicy | undefined,
  facts: StartFacts,
  nowMs: number = Date.now(),
  roll?: (totalWeight: number) => number
): ResolvedStartDefaults {
  const empty: ResolvedStartDefaults = {
    matchedRuleIndex: -1,
    scope: 'none',
    presetName: '',
    effort: '',
    agyMode: '',
    goal: '',
    ultracode: undefined,
    planFirst: false
  };
  if (!policy || !policy.rules.length || policyExpired(policy.expiresAt, nowMs)) return empty;

  let firstIndex = -1;
  let firstRule: StartDefaultsRule | undefined = undefined;
  let resolvedGoal = '';

  for (let i = 0; i < policy.rules.length; i++) {
    const rule = policy.rules[i];
    if (!matchesRule(rule, facts)) continue;
    if (firstIndex === -1) {
      firstIndex = i;
      firstRule = rule;
    }
    if (!resolvedGoal && rule.then.goal) {
      resolvedGoal = rule.then.goal;
    }
    if (firstRule && resolvedGoal) break;
  }

  if (!firstRule) return empty;
  const candidate = pickTopPriorityCandidate(firstRule.then.candidates, roll);
  return {
    matchedRuleIndex: firstIndex,
    scope: ruleScope(firstRule),
    rule: firstRule,
    candidate,
    presetName: candidate?.name || '',
    effort: firstRule.then.effort || '',
    agyMode: firstRule.then.agyMode || '',
    goal: firstRule.then.goal || resolvedGoal,
    ultracode: firstRule.then.ultracode,
    planFirst: firstRule.then.planFirst
  };
}

/** Returns the resolved default value for a specific picker `kind` (`preset` | `effort`). */
export function startDefaultValueForPickerKind(resolved: ResolvedStartDefaults, kind: string): string {
  if (kind === 'preset') return resolved.presetName;
  if (kind === 'effort') return resolved.effort;
  return '';
}

/** Formats concise summary of a matched start-defaults rule for workspace banners. */
export function formatStartDefaultsSummary(resolved: ResolvedStartDefaults): string {
  if (resolved.scope === 'none') return '';
  const parts: string[] = [];
  if (resolved.presetName) parts.push(resolved.presetName);
  if (resolved.effort) parts.push(resolved.effort);
  if (resolved.agyMode) parts.push(resolved.agyMode);
  if (resolved.ultracode === true) parts.push('ultracode');
  else if (resolved.ultracode === false) parts.push('ultracode:off');
  if (resolved.planFirst) parts.push('plan_first');
  if (resolved.goal) parts.push('goal:' + resolved.goal);
  return parts.join(' · ');
}
