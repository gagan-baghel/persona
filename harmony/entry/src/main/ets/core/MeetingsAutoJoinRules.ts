/**
 * Pure TypeScript contract & helpers for meeting auto-join rules
 * (`GET/PUT /api/v1/meetings/rules`, `schema/wire/meetings.schema.json`, `#34187`).
 * Zero ArkUI / `@kit.*` imports and ArkTS-strict compliant.
 */

import { meetingsErrorStringKey, type MeetingBookingView, type MeetingProviderView } from './MeetingsBooking';

export const MEETINGS_RULES_PATH: string = '/api/v1/meetings/rules';
export const MEETING_RULE_MAX_KEYWORDS: number = 20;
export const MEETING_RULE_MAX_KEYWORD_LENGTH: number = 40;

export type MeetingRuleKindValue = 'organizer' | 'title' | 'accepted';
export const KNOWN_MEETING_RULE_KINDS: readonly MeetingRuleKindValue[] = ['organizer', 'title', 'accepted'];

export type MeetingRuleValidationError =
  | ''
  | 'provider_required'
  | 'duplicate_rule_kind'
  | 'unsupported_rule_kind'
  | 'incomplete_rules'
  | 'title_keywords_required'
  | 'too_many_keywords'
  | 'keyword_too_long'
  | 'invalid_quoting'
  | 'rules_changed';

export interface InFlightRuleKeywordSave {
  readonly provider: string;
  readonly field: 'title' | 'exclude';
  readonly expectedBaseline: readonly string[];
  readonly lifecycleRev: number;
  readonly fieldRev: number;
}

export interface RuleKeywordDraftSettlementState {
  readonly titleDrafts: Record<string, MeetingRuleKeywordDraft>;
  readonly excludeDrafts: Record<string, MeetingRuleKeywordDraft>;
  readonly titleEditors: Record<string, boolean>;
  readonly inFlightSave: InFlightRuleKeywordSave | null;
}

export interface MeetingKeywordParseResult {
  readonly words: readonly string[];
  readonly error: '' | 'invalid_quoting';
}

export interface MeetingRuleSaveKeywordsResult {
  readonly status: 'ok' | 'conflicted' | 'invalid_quoting';
  readonly words: readonly string[];
}

export interface MeetingRuleEntry {
  readonly kind: string;
  readonly on: boolean;
  readonly keywords: readonly string[];
}

export interface MeetingRuleSetView {
  readonly provider: string;
  readonly rules: readonly MeetingRuleEntry[];
  readonly excludeKeywords: readonly string[];
  readonly includePrivate: boolean;
  readonly includeUnanswered: boolean;
}

export interface MeetingRuleSetsView {
  readonly sets: readonly MeetingRuleSetView[];
}

export interface MeetingRuleKeywordDraft {
  readonly text: string;
  /** Diagnostic creation-time snapshot revision; PUT baseline concurrency is checked against the render-time `confirmedRevisionForProvider`. */
  readonly baselineRevision: number;
  readonly baselineKeywords: readonly string[];
  readonly conflicted: boolean;
}

function asRecord(raw: Object | undefined | null): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function readText(rec: Record<string, Object> | null, key: string): string {
  if (!rec) return '';
  const value = rec[key];
  return typeof value === 'string' ? value.trim() : '';
}

function readBool(rec: Record<string, Object> | null, key: string): boolean {
  if (!rec) return false;
  return rec[key] === true;
}

function readServerStringArray(rec: Record<string, Object> | null, key: string): string[] {
  if (!rec || !Array.isArray(rec[key])) return [];
  const rawList = rec[key] as Object[];
  const out: string[] = [];
  for (let i = 0; i < rawList.length; i += 1) {
    if (typeof rawList[i] === 'string') {
      const val = rawList[i] as string;
      if (val !== '') out.push(val);
    }
  }
  return out;
}

/** Returns true for built-in known auto-join rule kinds. */
export function isKnownMeetingRuleKind(kind: string): boolean {
  for (let i = 0; i < KNOWN_MEETING_RULE_KINDS.length; i += 1) {
    if (KNOWN_MEETING_RULE_KINDS[i] === kind) return true;
  }
  return false;
}

const GO_UNICODE_SPACE_RUN_RE = /[\t\n\v\f\r \u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]+/g;
const GO_UNICODE_SPACE_EDGE_RE = /^[\t\n\v\f\r \u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]+|[\t\n\v\f\r \u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]+$/g;
const GO_SIMPLE_FOLD_OVERRIDES: Map<number, number> = new Map<number, number>([
  [0x0131, 0x0131],
  [0x0399, 0x0345],
  [0x039C, 0x00B5],
  [0x03B9, 0x0345],
  [0x03BC, 0x00B5],
  [0x03F4, 0x0398],
  [0x1FBE, 0x0345],
  [0x1FD3, 0x0390],
  [0x1FE3, 0x03B0],
  [0x2126, 0x03A9],
  [0x212A, 0x004B],
  [0x212B, 0x00C5],
  [0xA64A, 0x1C88],
  [0xA64B, 0x1C88],
  [0xFB06, 0xFB05]
]);

function goSimpleFoldCodePoint(cp: number): number {
  const override = GO_SIMPLE_FOLD_OVERRIDES.get(cp);
  if (override !== undefined) {
    return override;
  }
  const ch = String.fromCodePoint(cp);
  const lo = ch.toLowerCase();
  const hi = ch.toUpperCase();
  let best = cp;
  if (Array.from(lo).length === 1) {
    const lcp = lo.codePointAt(0);
    if (lcp !== undefined && lcp < best) best = lcp;
  }
  if (Array.from(hi).length === 1) {
    const hcp = hi.codePointAt(0);
    if (hcp !== undefined && hcp < best) best = hcp;
  }
  return best;
}

/** Computes a Go `strings.EqualFold()` equivalence key per Unicode code point. */
export function goEqualFoldKey(word: string): string {
  let out = '';
  for (let i = 0; i < word.length; ) {
    const cp = word.codePointAt(i);
    if (cp === undefined) break;
    out += String.fromCodePoint(goSimpleFoldCodePoint(cp));
    i += cp > 0xFFFF ? 2 : 1;
  }
  return out;
}

function dedupKeywordsCaseInsensitive(words: readonly string[]): string[] {
  const seen: Set<string> = new Set<string>();
  const out: string[] = [];
  for (let i = 0; i < words.length; i += 1) {
    const word = words[i] || '';
    if (normalizeMeetingKeywordSpaces(word) === '') continue;
    const foldKey = goEqualFoldKey(word.replace(GO_UNICODE_SPACE_EDGE_RE, ''));
    if (!seen.has(foldKey)) {
      seen.add(foldKey);
      out.push(word);
    }
  }
  return out;
}

/** Normalizes leading/trailing Go `unicode.IsSpace` runs and collapses internal runs to `' '`, matching Go `oneSpaced()`. */
export function normalizeMeetingKeywordSpaces(word: string): string {
  return (word || '').replace(GO_UNICODE_SPACE_EDGE_RE, '').replace(GO_UNICODE_SPACE_RUN_RE, ' ');
}

/** Applies Go `keywordsOf()` normalization: `oneSpaced()`, skip empty, `strings.EqualFold` dedup. */
export function canonicalizeMeetingKeywordsForServer(words: readonly string[]): string[] {
  const seen: Set<string> = new Set<string>();
  const out: string[] = [];
  for (let i = 0; i < words.length; i += 1) {
    const canonical = normalizeMeetingKeywordSpaces(words[i] || '');
    if (!canonical) continue;
    const foldKey = goEqualFoldKey(canonical);
    if (!seen.has(foldKey)) {
      seen.add(foldKey);
      out.push(canonical);
    }
  }
  return out;
}

/** Returns whether two keyword arrays match identically after Go `keywordsOf()` canonicalization. */
export function sameCanonicalRuleKeywordList(a: readonly string[], b: readonly string[]): boolean {
  return sameRuleKeywordList(
    canonicalizeMeetingKeywordsForServer(a),
    canonicalizeMeetingKeywordsForServer(b)
  );
}

const RULE_KEYWORD_QUOTED_RE = /[,，、;；\n\r"\t\v\f\u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]| {2,}|^ | $/;

function isRuleKeywordDelimiter(ch: string): boolean {
  return ch === ',' || ch === '，' || ch === '、' || ch === ';' || ch === '；' || ch === '\n' || ch === '\r';
}

/** Formats confirmed keywords losslessly so delimiters, Go spaces, repeated spaces, or quotes inside a single keyword round-trip intact. */
export function formatRuleKeywordsInput(words: readonly string[]): string {
  const parts: string[] = [];
  for (let i = 0; i < words.length; i += 1) {
    const w = words[i];
    if (RULE_KEYWORD_QUOTED_RE.test(w)) {
      parts.push('"' + w.replace(/"/g, '""') + '"');
    } else {
      parts.push(w);
    }
  }
  return parts.join(', ');
}

function finalizeParsedKeywordToken(rawToken: string, wasQuoted: boolean): string {
  if (wasQuoted) {
    return normalizeMeetingKeywordSpaces(rawToken) === '' ? '' : rawToken;
  }
  return normalizeMeetingKeywordSpaces(rawToken);
}

/**
 * Parses comma/semicolon/newline/Chinese-comma separated keywords with strict RFC 4180 double-quote checks,
 * rejecting unterminated opening quotes or non-whitespace characters after a closing quote.
 */
export function parseRuleKeywordsInputChecked(raw: string): MeetingKeywordParseResult {
  if (!raw) return { words: [], error: '' };
  const tokens: string[] = [];
  let current = '';
  let inQuotes = false;
  let sawQuote = false;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw.charAt(i);
    if (inQuotes) {
      if (ch === '"') {
        if (i + 1 < raw.length && raw.charAt(i + 1) === '"') {
          current += '"';
          i += 1;
        } else {
          inQuotes = false;
          sawQuote = true;
        }
      } else {
        current += ch;
      }
      continue;
    }
    if (isRuleKeywordDelimiter(ch)) {
      const token = finalizeParsedKeywordToken(current, sawQuote);
      if (token) tokens.push(token);
      current = '';
      sawQuote = false;
      continue;
    }
    if (sawQuote) {
      if (ch.replace(GO_UNICODE_SPACE_EDGE_RE, '') === '') {
        continue;
      }
      return { words: [], error: 'invalid_quoting' };
    }
    if (ch === '"') {
      if (current.replace(GO_UNICODE_SPACE_EDGE_RE, '') !== '') {
        return { words: [], error: 'invalid_quoting' };
      }
      inQuotes = true;
      current = '';
      continue;
    }
    current += ch;
  }
  if (inQuotes) {
    return { words: [], error: 'invalid_quoting' };
  }
  const tail = finalizeParsedKeywordToken(current, sawQuote);
  if (tail) tokens.push(tail);
  return { words: dedupKeywordsCaseInsensitive(tokens), error: '' };
}

/** Convenience keyword parser returning extracted words (empty on malformed quoting; UI save paths use `parseRuleKeywordsInputChecked`). */
export function parseRuleKeywordsInput(raw: string): string[] {
  return parseRuleKeywordsInputChecked(raw).words.slice();
}

/**
 * Normalizes one `MeetingRuleSet` into a typed view (`kind`, `on`, `keywords`).
 * Known kinds appear in canonical order; any unknown server-advertised rule kinds are
 * preserved for read-only display and fail closed on replacement PUT writes.
 */
export function parseMeetingRuleSet(raw: Object | undefined | null): MeetingRuleSetView | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const provider = readText(rec, 'provider');
  if (!provider) return null;

  const byKind: Map<string, MeetingRuleEntry> = new Map<string, MeetingRuleEntry>();
  const seenUnknownKinds: Set<string> = new Set<string>();
  const unknownRules: MeetingRuleEntry[] = [];
  if (Array.isArray(rec['rules'])) {
    const rawRules = rec['rules'] as Object[];
    for (let i = 0; i < rawRules.length; i += 1) {
      const rRec = asRecord(rawRules[i]);
      if (!rRec) continue;
      const kind = readText(rRec, 'kind');
      if (!kind) continue;
      if (isKnownMeetingRuleKind(kind)) {
        if (!byKind.has(kind)) {
          byKind.set(kind, {
            kind: kind,
            on: readBool(rRec, 'on'),
            keywords: readServerStringArray(rRec, 'keywords')
          });
        }
      } else if (!seenUnknownKinds.has(kind)) {
        seenUnknownKinds.add(kind);
        unknownRules.push({
          kind: kind,
          on: readBool(rRec, 'on'),
          keywords: readServerStringArray(rRec, 'keywords')
        });
      }
    }
  }

  const normalized: MeetingRuleEntry[] = [];
  for (let i = 0; i < KNOWN_MEETING_RULE_KINDS.length; i += 1) {
    const knownKind = KNOWN_MEETING_RULE_KINDS[i];
    const existing = byKind.get(knownKind);
    normalized.push(existing ? existing : { kind: knownKind, on: false, keywords: [] });
  }
  for (let i = 0; i < unknownRules.length; i += 1) {
    normalized.push(unknownRules[i]);
  }

  return {
    provider: provider,
    rules: normalized,
    excludeKeywords: readServerStringArray(rec, 'exclude_keywords'),
    includePrivate: readBool(rec, 'include_private'),
    includeUnanswered: readBool(rec, 'include_unanswered')
  };
}

/** Parses `GET /api/v1/meetings/rules`. */
export function parseMeetingRuleSets(raw: Object | undefined | null): MeetingRuleSetsView {
  const rec = asRecord(raw);
  const sets: MeetingRuleSetView[] = [];
  if (rec && Array.isArray(rec['sets'])) {
    const items = rec['sets'] as Object[];
    for (let i = 0; i < items.length; i += 1) {
      const parsed = parseMeetingRuleSet(items[i]);
      if (parsed) sets.push(parsed);
    }
  }
  return { sets: sets };
}

function isStringArray(raw: Object | undefined | null): boolean {
  if (!Array.isArray(raw)) return false;
  const list = raw as Object[];
  for (let i = 0; i < list.length; i += 1) {
    if (typeof list[i] !== 'string') return false;
  }
  return true;
}

/**
 * Strictly validates one authoritative `MeetingRuleSet` from a PUT ACK (`expectedProvider`)
 * or editable GET response before updating the confirmed baseline.
 */
export function parseMeetingRuleSetAck(
  raw: Object | undefined | null,
  expectedProvider: string
): MeetingRuleSetView | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const cleanExpected = expectedProvider.trim();
  const provider = readText(rec, 'provider');
  if (!cleanExpected || provider !== cleanExpected) return null;
  const keys = Object.keys(rec);
  if (!keys.includes('rules') || !Array.isArray(rec['rules'])) return null;
  const rawRules = rec['rules'] as Object[];
  const seenKinds: Set<string> = new Set<string>();
  for (let i = 0; i < rawRules.length; i += 1) {
    const rRec = asRecord(rawRules[i]);
    if (!rRec) return null;
    const kind = readText(rRec, 'kind');
    if (!kind || seenKinds.has(kind)) return null;
    seenKinds.add(kind);
    const rKeys = Object.keys(rRec);
    if (rKeys.includes('on') && typeof rRec['on'] !== 'boolean') return null;
    if (rKeys.includes('keywords') && !isStringArray(rRec['keywords'])) return null;
    if (kind === 'title' && rRec['on'] === true && readServerStringArray(rRec, 'keywords').length === 0) {
      return null;
    }
  }
  for (let i = 0; i < KNOWN_MEETING_RULE_KINDS.length; i += 1) {
    if (!seenKinds.has(KNOWN_MEETING_RULE_KINDS[i])) return null;
  }
  if (keys.includes('exclude_keywords') && !isStringArray(rec['exclude_keywords'])) return null;
  if (keys.includes('include_private') && typeof rec['include_private'] !== 'boolean') return null;
  if (keys.includes('include_unanswered') && typeof rec['include_unanswered'] !== 'boolean') return null;
  return parseMeetingRuleSet(rec);
}

/**
 * Parses an authoritative `GET /api/v1/meetings/rules` snapshot for editable replacement PUTs,
 * rejecting missing `sets`, incomplete provider rule lists, malformed fields, or duplicate providers.
 */
export function parseAuthoritativeMeetingRuleSets(raw: Object | undefined | null): MeetingRuleSetsView | null {
  const rec = asRecord(raw);
  if (!rec || !Array.isArray(rec['sets'])) return null;
  const items = rec['sets'] as Object[];
  const seenProviders: Set<string> = new Set<string>();
  const sets: MeetingRuleSetView[] = [];
  for (let i = 0; i < items.length; i += 1) {
    const itemRec = asRecord(items[i]);
    const provider = readText(itemRec, 'provider');
    if (!provider || seenProviders.has(provider)) return null;
    const verified = parseMeetingRuleSetAck(items[i], provider);
    if (!verified) return null;
    seenProviders.add(provider);
    sets.push(verified);
  }
  return { sets: sets };
}

function keywordCodePointLength(word: string): number {
  return Array.from(word).length;
}

/** Returns true when `set` contains any auto-join rule kind that this client version does not know how to round-trip safely. */
export function hasUnknownMeetingRuleKind(set: MeetingRuleSetView): boolean {
  for (let i = 0; i < set.rules.length; i += 1) {
    if (!isKnownMeetingRuleKind(set.rules[i].kind)) {
      return true;
    }
  }
  return false;
}

/** Validates replacement rule sets (failing closed on unknown server kinds or missing built-in kinds) and Go-canonical keyword limits before `PUT /api/v1/meetings/rules`. */
export function validateMeetingRuleSet(set: MeetingRuleSetView): MeetingRuleValidationError {
  if (!set.provider.trim()) return 'provider_required';
  const seenKinds: Set<string> = new Set<string>();
  for (let i = 0; i < set.rules.length; i += 1) {
    const rule = set.rules[i];
    if (seenKinds.has(rule.kind)) return 'duplicate_rule_kind';
    seenKinds.add(rule.kind);
    if (!isKnownMeetingRuleKind(rule.kind)) {
      return 'unsupported_rule_kind';
    }
    if (rule.kind === 'title') {
      const canonicalTitleWords = canonicalizeMeetingKeywordsForServer(rule.keywords);
      if (canonicalTitleWords.length > MEETING_RULE_MAX_KEYWORDS) return 'too_many_keywords';
      for (let j = 0; j < canonicalTitleWords.length; j += 1) {
        if (keywordCodePointLength(canonicalTitleWords[j]) > MEETING_RULE_MAX_KEYWORD_LENGTH) return 'keyword_too_long';
      }
      if (rule.on && canonicalTitleWords.length === 0) {
        return 'title_keywords_required';
      }
    }
  }
  for (let i = 0; i < KNOWN_MEETING_RULE_KINDS.length; i += 1) {
    if (!seenKinds.has(KNOWN_MEETING_RULE_KINDS[i])) {
      return 'incomplete_rules';
    }
  }
  const canonicalExcludeWords = canonicalizeMeetingKeywordsForServer(set.excludeKeywords);
  if (canonicalExcludeWords.length > MEETING_RULE_MAX_KEYWORDS) return 'too_many_keywords';
  for (let i = 0; i < canonicalExcludeWords.length; i += 1) {
    if (keywordCodePointLength(canonicalExcludeWords[i]) > MEETING_RULE_MAX_KEYWORD_LENGTH) return 'keyword_too_long';
  }
  return '';
}

/** Serializes complete known-kind replacement PUTs, refusing sets that include unknown server-advertised rule kinds or omit built-in kinds. */
export function buildMeetingRuleSetPayload(set: MeetingRuleSetView): Record<string, Object> | null {
  if (validateMeetingRuleSet(set) !== '') return null;
  const rulesOut: Record<string, Object>[] = [];
  for (let i = 0; i < set.rules.length; i += 1) {
    const rule = set.rules[i];
    const obj: Record<string, Object> = {
      kind: rule.kind,
      on: rule.on
    };
    if (rule.kind === 'title') {
      const canonicalTitleWords = canonicalizeMeetingKeywordsForServer(rule.keywords);
      if (canonicalTitleWords.length > 0) {
        obj['keywords'] = canonicalTitleWords;
      }
    }
    rulesOut.push(obj);
  }
  return {
    provider: set.provider.trim(),
    rules: rulesOut,
    exclude_keywords: canonicalizeMeetingKeywordsForServer(set.excludeKeywords),
    include_private: set.includePrivate,
    include_unanswered: set.includeUnanswered
  };
}

/** Returns whether any rule in the set is currently enabled. */
export function hasAnyAutoJoinRuleEnabled(set: MeetingRuleSetView): boolean {
  for (let i = 0; i < set.rules.length; i += 1) {
    if (set.rules[i].on) return true;
  }
  return false;
}

/** Produces an immutable updated copy of a rule set with one rule toggled or updated. */
export function withUpdatedRule(
  set: MeetingRuleSetView,
  kind: string,
  on: boolean,
  keywords?: readonly string[]
): MeetingRuleSetView {
  const nextRules: MeetingRuleEntry[] = [];
  let found = false;
  for (let i = 0; i < set.rules.length; i += 1) {
    const cur = set.rules[i];
    if (cur.kind === kind) {
      found = true;
      nextRules.push({
        kind: cur.kind,
        on: on,
        keywords: keywords !== undefined ? dedupKeywordsCaseInsensitive(keywords) : cur.keywords
      });
    } else {
      nextRules.push({
        kind: cur.kind,
        on: cur.on,
        keywords: cur.keywords
      });
    }
  }
  if (!found) {
    nextRules.push({
      kind: kind,
      on: on,
      keywords: keywords !== undefined ? dedupKeywordsCaseInsensitive(keywords) : []
    });
  }
  return {
    provider: set.provider,
    rules: nextRules,
    excludeKeywords: set.excludeKeywords,
    includePrivate: set.includePrivate,
    includeUnanswered: set.includeUnanswered
  };
}

/** Maps validation or rule error codes to localized string resource keys. */
export function meetingRuleErrorStringKey(validationErr: string, errorCode: string): string {
  if (validationErr === 'unsupported_rule_kind') return 'meetings_rule_err_unsupported_kind';
  if (validationErr === 'title_keywords_required') return 'meetings_rule_err_title_required';
  if (validationErr === 'too_many_keywords') return 'meetings_rule_err_too_many';
  if (validationErr === 'keyword_too_long') return 'meetings_rule_err_too_long';
  if (validationErr === 'invalid_quoting') return 'meetings_rule_err_invalid_quoting';
  if (validationErr === 'rules_changed') return 'meetings_rule_err_changed';
  if (validationErr === 'incomplete_rules') return 'meetings_generic_failed';
  if (validationErr !== '') return 'meetings_generic_failed';
  return meetingsErrorStringKey(errorCode);
}

/** Filters bookings to only upcoming rule-booked occurrences (`source === 'rule' && b.next !== null`). */
export function filterRuleBookings(
  bookings: readonly MeetingBookingView[],
  provider: string = ''
): MeetingBookingView[] {
  const cleanProvider = provider.trim();
  const out: MeetingBookingView[] = [];
  for (let i = 0; i < bookings.length; i += 1) {
    const b = bookings[i];
    if (b.source !== 'rule' || !b.next) continue;
    if (cleanProvider && b.provider !== cleanProvider) continue;
    out.push(b);
  }
  return out;
}

/** Returns whether two keyword arrays match identically in order and content. */
export function sameRuleKeywordList(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

export function hasStructuredRuleDraft(drafts: Record<string, MeetingRuleKeywordDraft>, provider: string): boolean {
  return Object.prototype.hasOwnProperty.call(drafts, provider) && drafts[provider] !== undefined;
}

/** Records a baseline-bound draft for `provider`, preserving original baseline and conflict status across subsequent edits. */
export function withStructuredRuleDraft(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  text: string,
  baselineRevision: number,
  confirmedKeywords: readonly string[]
): Record<string, MeetingRuleKeywordDraft> {
  const next: Record<string, MeetingRuleKeywordDraft> = {};
  const keys = Object.keys(drafts);
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    next[k] = drafts[k];
  }
  const existing = hasStructuredRuleDraft(drafts, provider) ? drafts[provider] : undefined;
  if (existing) {
    next[provider] = {
      text: text,
      baselineRevision: existing.baselineRevision,
      baselineKeywords: existing.baselineKeywords,
      conflicted: existing.conflicted || !sameRuleKeywordList(existing.baselineKeywords, confirmedKeywords)
    };
  } else {
    next[provider] = {
      text: text,
      baselineRevision: baselineRevision,
      baselineKeywords: confirmedKeywords.slice(),
      conflicted: false
    };
  }
  return next;
}

/** Rebases an unconflicted draft onto a newly committed own PUT result without discarding newer typing. */
export function rebaseStructuredRuleDraft(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  expectedBaselineKeywords: readonly string[],
  nextConfirmedKeywords: readonly string[],
  nextBaselineRevision: number
): Record<string, MeetingRuleKeywordDraft> {
  if (!hasStructuredRuleDraft(drafts, provider)) return drafts;
  const existing = drafts[provider];
  if (existing.conflicted || !sameRuleKeywordList(existing.baselineKeywords, expectedBaselineKeywords)) {
    return drafts;
  }
  const parsed = parseRuleKeywordsInputChecked(existing.text);
  if (parsed.error === '' && sameCanonicalRuleKeywordList(parsed.words, nextConfirmedKeywords)) {
    return withoutStructuredRuleDraft(drafts, provider);
  }
  const next: Record<string, MeetingRuleKeywordDraft> = {};
  const keys = Object.keys(drafts);
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    next[k] = drafts[k];
  }
  next[provider] = {
    text: existing.text,
    baselineRevision: nextBaselineRevision,
    baselineKeywords: nextConfirmedKeywords.slice(),
    conflicted: false
  };
  return next;
}

/** Removes any structured draft entry for `provider`. */
export function withoutStructuredRuleDraft(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string
): Record<string, MeetingRuleKeywordDraft> {
  const next: Record<string, MeetingRuleKeywordDraft> = {};
  const keys = Object.keys(drafts);
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    if (k !== provider) next[k] = drafts[k];
  }
  return next;
}

/** Resolves displayed keyword text from structured drafts without wiping empty drafts. */
export function resolveStructuredRuleDraftText(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[]
): string {
  if (hasStructuredRuleDraft(drafts, provider)) {
    return drafts[provider].text;
  }
  return formatRuleKeywordsInput(confirmedKeywords);
}

/** Reports whether an onChange callback merely echoes initial formatted confirmed keywords for an unedited structured draft. */
export function isUntouchedStructuredRuleDraft(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  val: string,
  confirmedKeywords: readonly string[]
): boolean {
  return !hasStructuredRuleDraft(drafts, provider) && val === formatRuleKeywordsInput(confirmedKeywords);
}

/** Reports whether an editable draft was edited against a baseline that has since changed in confirmed state. */
export function isStructuredRuleDraftConflicted(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[]
): boolean {
  if (!hasStructuredRuleDraft(drafts, provider)) return false;
  const draft = drafts[provider];
  return draft.conflicted || !sameRuleKeywordList(draft.baselineKeywords, confirmedKeywords);
}

/**
 * Reconciles open drafts against refreshed confirmed rule sets: drops missing providers and
 * convergent drafts matching confirmed keywords, and flags divergent baseline changes.
 */
export function reconcileStructuredRuleDrafts(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  confirmedSets: readonly MeetingRuleSetView[],
  field: 'title' | 'exclude'
): Record<string, MeetingRuleKeywordDraft> {
  const keys = Object.keys(drafts);
  if (keys.length === 0) return drafts;
  const setByProvider: Map<string, MeetingRuleSetView> = new Map<string, MeetingRuleSetView>();
  for (let i = 0; i < confirmedSets.length; i += 1) {
    setByProvider.set(confirmedSets[i].provider, confirmedSets[i]);
  }
  const next: Record<string, MeetingRuleKeywordDraft> = {};
  let changed = false;
  for (let i = 0; i < keys.length; i += 1) {
    const p = keys[i];
    const draft = drafts[p];
    const set = setByProvider.get(p);
    if (!set) {
      changed = true;
      continue;
    }
    let currentKeywords: readonly string[] = set.excludeKeywords;
    if (field === 'title') {
      currentKeywords = [];
      for (let j = 0; j < set.rules.length; j += 1) {
        if (set.rules[j].kind === 'title') {
          currentKeywords = set.rules[j].keywords;
          break;
        }
      }
    }
    if (sameRuleKeywordList(draft.baselineKeywords, currentKeywords)) {
      next[p] = draft;
    } else {
      if (!draft.conflicted) {
        const parsed = parseRuleKeywordsInputChecked(draft.text);
        if (parsed.error === '' && sameCanonicalRuleKeywordList(parsed.words, currentKeywords)) {
          changed = true;
          continue;
        }
      }
      if (!draft.conflicted) changed = true;
      next[p] = {
        text: draft.text,
        baselineRevision: draft.baselineRevision,
        baselineKeywords: draft.baselineKeywords,
        conflicted: true
      };
    }
  }
  return changed ? next : drafts;
}

/** Validates and resolves keywords for Save, distinguishing `'conflicted'` vs `'invalid_quoting'`. */
export function resolveStructuredKeywordsForSaveChecked(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[]
): MeetingRuleSaveKeywordsResult {
  if (!hasStructuredRuleDraft(drafts, provider)) {
    return { status: 'ok', words: confirmedKeywords.slice() };
  }
  if (isStructuredRuleDraftConflicted(drafts, provider, confirmedKeywords)) {
    return { status: 'conflicted', words: [] };
  }
  const parsed = parseRuleKeywordsInputChecked(drafts[provider].text);
  if (parsed.error === 'invalid_quoting') {
    return { status: 'invalid_quoting', words: [] };
  }
  return { status: 'ok', words: parsed.words };
}

/** Returns parsed keywords when valid and unconflicted, preserved confirmed keywords when untouched, or `null` otherwise. */
export function resolveStructuredKeywordsForSave(
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[]
): string[] | null {
  const checked = resolveStructuredKeywordsForSaveChecked(drafts, provider, confirmedKeywords);
  return checked.status === 'ok' ? checked.words.slice() : null;
}

/** True when the title rule is active, explicitly opened for editing, or retains a structured title draft (e.g. conflicted after remote disable). */
export function shouldShowRuleTitleEditor(
  set: MeetingRuleSetView,
  titleEditors: Record<string, boolean>,
  titleDrafts: Record<string, MeetingRuleKeywordDraft>
): boolean {
  for (let i = 0; i < set.rules.length; i += 1) {
    if (set.rules[i].kind === 'title' && set.rules[i].on) return true;
  }
  if (Object.prototype.hasOwnProperty.call(titleEditors, set.provider) && titleEditors[set.provider] === true) {
    return true;
  }
  return hasStructuredRuleDraft(titleDrafts, set.provider);
}

export type RuleTitleToggleDecision =
  | 'submit'
  | 'open_pending_editor'
  | 'cancel_pending_editor'
  | 'block_conflicted_draft';

/** Decides how toggling the `title` auto-join rule behaves without activating stored keywords hidden behind a draft. */
export function decideTitleRuleToggleAction(
  ruleCurrentlyOn: boolean,
  existingKeywords: readonly string[],
  nextOn: boolean,
  hasDraft: boolean,
  draftConflicted: boolean
): RuleTitleToggleDecision {
  if (nextOn) {
    if (draftConflicted) {
      return 'block_conflicted_draft';
    }
    if (!ruleCurrentlyOn && (existingKeywords.length === 0 || hasDraft)) {
      return 'open_pending_editor';
    }
    return 'submit';
  }
  if (!ruleCurrentlyOn) {
    return draftConflicted ? 'block_conflicted_draft' : 'cancel_pending_editor';
  }
  return 'submit';
}

/** True when saving title keywords turns an inactive rule on or introduces a canonical keyword not already confirmed. */
export function isTitleKeywordEditBroadening(
  ruleCurrentlyOn: boolean,
  confirmedKeywords: readonly string[],
  nextKeywords: readonly string[]
): boolean {
  if (!ruleCurrentlyOn) return true;
  const confirmedFolded: Set<string> = new Set<string>();
  const canonicalConfirmed = canonicalizeMeetingKeywordsForServer(confirmedKeywords);
  for (let i = 0; i < canonicalConfirmed.length; i += 1) {
    confirmedFolded.add(goEqualFoldKey(canonicalConfirmed[i]));
  }
  const canonicalNext = canonicalizeMeetingKeywordsForServer(nextKeywords);
  for (let i = 0; i < canonicalNext.length; i += 1) {
    if (!confirmedFolded.has(goEqualFoldKey(canonicalNext[i]))) {
      return true;
    }
  }
  return false;
}

/** True when broadening auto-join rules should pause until an unsaved or conflicted exclusion draft is saved or discarded. */
export function shouldBlockRuleBroadeningForExcludeDraft(
  isBroadening: boolean,
  excludeDrafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string
): boolean {
  return isBroadening && hasStructuredRuleDraft(excludeDrafts, provider);
}

/**
 * Returns true only when `provider`'s calendar is `'ready'` and the latest bookings
 * snapshot is confirmed current with zero pending reconciliation or active save.
 */
export function canShowNoMatchedRuleBookings(
  provider: string,
  providers: readonly MeetingProviderView[],
  bookingsLoaded: boolean,
  bookingsSnapshotCurrent: boolean,
  bookingLoading: boolean,
  bookingErrorCode: string,
  ruleReconcileRequired: boolean,
  ruleSavingProvider: string,
  rulesBaselineCurrent: boolean = true,
  rulesLoading: boolean = false
): boolean {
  if (!bookingsLoaded || !bookingsSnapshotCurrent || bookingLoading || bookingErrorCode !== '' ||
    ruleReconcileRequired || ruleSavingProvider !== '' || !rulesBaselineCurrent || rulesLoading) {
    return false;
  }
  const clean = provider.trim();
  for (let i = 0; i < providers.length; i += 1) {
    if (providers[i].provider === clean && providers[i].calendar === 'ready') {
      return true;
    }
  }
  return false;
}

function pruneRuleTitleEditors(
  editors: Record<string, boolean>,
  confirmedSets: readonly MeetingRuleSetView[]
): Record<string, boolean> {
  const editorProviders = Object.keys(editors);
  if (editorProviders.length === 0) return editors;
  const liveProviders: Set<string> = new Set<string>();
  for (let i = 0; i < confirmedSets.length; i += 1) {
    liveProviders.add(confirmedSets[i].provider);
  }
  let changed = false;
  const next: Record<string, boolean> = {};
  for (let i = 0; i < editorProviders.length; i += 1) {
    const p = editorProviders[i];
    if (liveProviders.has(p)) {
      next[p] = editors[p];
    } else {
      changed = true;
    }
  }
  return changed ? next : editors;
}

function withoutRuleTitleEditor(editors: Record<string, boolean>, provider: string): Record<string, boolean> {
  if (!Object.prototype.hasOwnProperty.call(editors, provider)) return editors;
  const next: Record<string, boolean> = {};
  const keys = Object.keys(editors);
  for (let i = 0; i < keys.length; i += 1) {
    const k = keys[i];
    if (k !== provider) next[k] = editors[k];
  }
  return next;
}

/**
 * Reconciles structured keyword drafts and title editor flags against confirmed rule sets,
 * skipping reconciliation for the field currently guarded by an active save settlement.
 */
export function reconcileRuleDraftStateOnConfirmed(
  state: RuleKeywordDraftSettlementState,
  confirmedSets: readonly MeetingRuleSetView[],
  baselineCurrent: boolean,
  savingProvider: string
): RuleKeywordDraftSettlementState {
  if (!baselineCurrent || savingProvider !== '') return state;
  const suppressTitle = state.inFlightSave !== null && state.inFlightSave.field === 'title';
  const suppressExclude = state.inFlightSave !== null && state.inFlightSave.field === 'exclude';
  const nextTitleDrafts = suppressTitle
    ? state.titleDrafts
    : reconcileStructuredRuleDrafts(state.titleDrafts, confirmedSets, 'title');
  const nextExcludeDrafts = suppressExclude
    ? state.excludeDrafts
    : reconcileStructuredRuleDrafts(state.excludeDrafts, confirmedSets, 'exclude');
  const nextTitleEditors = pruneRuleTitleEditors(state.titleEditors, confirmedSets);
  return {
    titleDrafts: nextTitleDrafts,
    excludeDrafts: nextExcludeDrafts,
    titleEditors: nextTitleEditors,
    inFlightSave: state.inFlightSave
  };
}

/**
 * Settles a keyword save completion: clears matching in-flight suppression, clears or rebases the
 * saved field draft according to lifecycle/edit revisions, and reconciles against confirmed sets.
 */
export function settleRuleKeywordSaveState(
  state: RuleKeywordDraftSettlementState,
  save: InFlightRuleKeywordSave,
  currentLifecycleRev: number,
  currentFieldRev: number,
  saved: MeetingRuleSetView | null,
  nextConfirmedRev: number,
  confirmedSets: readonly MeetingRuleSetView[],
  baselineCurrent: boolean,
  savingProvider: string
): RuleKeywordDraftSettlementState {
  const matchesActive = state.inFlightSave !== null &&
    state.inFlightSave.provider === save.provider &&
    state.inFlightSave.field === save.field &&
    state.inFlightSave.lifecycleRev === save.lifecycleRev &&
    state.inFlightSave.fieldRev === save.fieldRev;
  const nextInFlight = matchesActive ? null : state.inFlightSave;
  let nextTitleDrafts = state.titleDrafts;
  let nextExcludeDrafts = state.excludeDrafts;
  let nextTitleEditors = state.titleEditors;
  if (saved !== null) {
    let nextWords: readonly string[] = saved.excludeKeywords;
    if (save.field === 'title') {
      nextWords = [];
      for (let i = 0; i < saved.rules.length; i += 1) {
        if (saved.rules[i].kind === 'title') {
          nextWords = saved.rules[i].keywords;
          break;
        }
      }
    }
    if (currentLifecycleRev === save.lifecycleRev && currentFieldRev === save.fieldRev) {
      if (save.field === 'title') {
        nextTitleEditors = withoutRuleTitleEditor(nextTitleEditors, save.provider);
        nextTitleDrafts = withoutStructuredRuleDraft(nextTitleDrafts, save.provider);
      } else {
        nextExcludeDrafts = withoutStructuredRuleDraft(nextExcludeDrafts, save.provider);
      }
    } else if (save.field === 'title') {
      nextTitleDrafts = rebaseStructuredRuleDraft(
        nextTitleDrafts,
        save.provider,
        save.expectedBaseline,
        nextWords,
        nextConfirmedRev
      );
    } else {
      nextExcludeDrafts = rebaseStructuredRuleDraft(
        nextExcludeDrafts,
        save.provider,
        save.expectedBaseline,
        nextWords,
        nextConfirmedRev
      );
    }
  }
  return reconcileRuleDraftStateOnConfirmed(
    {
      titleDrafts: nextTitleDrafts,
      excludeDrafts: nextExcludeDrafts,
      titleEditors: nextTitleEditors,
      inFlightSave: nextInFlight
    },
    confirmedSets,
    baselineCurrent,
    savingProvider
  );
}

export interface RuleKeywordSaveDecision {
  readonly action: 'skip' | 'invalid_quoting' | 'save';
  readonly words: readonly string[];
}

/** Pure decision helper shared by title & exclusion keyword save handlers and unit tests. */
export function decideRuleKeywordSave(
  canMutate: boolean,
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[]
): RuleKeywordSaveDecision {
  if (!canMutate) {
    return { action: 'skip', words: [] };
  }
  const checked = resolveStructuredKeywordsForSaveChecked(drafts, provider, confirmedKeywords);
  if (checked.status === 'invalid_quoting') {
    return { action: 'invalid_quoting', words: [] };
  }
  if (checked.status !== 'ok') {
    return { action: 'skip', words: [] };
  }
  return { action: 'save', words: checked.words };
}

/** Executes the shared keyword save branching (`invalid_quoting` vs committed `onSave` mutation). */
export function dispatchRuleKeywordSave(
  canMutate: boolean,
  drafts: Record<string, MeetingRuleKeywordDraft>,
  provider: string,
  confirmedKeywords: readonly string[],
  onInvalidQuoting: () => void,
  onSave: (words: readonly string[]) => void
): 'skip' | 'invalid_quoting' | 'save' {
  const decision = decideRuleKeywordSave(canMutate, drafts, provider, confirmedKeywords);
  if (decision.action === 'invalid_quoting') {
    onInvalidQuoting();
  } else if (decision.action === 'save') {
    onSave(decision.words);
  }
  return decision.action;
}
