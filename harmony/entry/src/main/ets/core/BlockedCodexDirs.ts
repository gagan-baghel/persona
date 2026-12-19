import type { JsonObject } from './Domain';

const MAX_CODEX_DIR_PATTERNS = 100;
const MAX_CODEX_DIR_PATTERN_BYTES = 512;

export type CodexDirPatternValidationReason =
  | ''
  | 'empty'
  | 'too_long'
  | 'prefix'
  | 'syntax'
  | 'catch_all'
  | 'duplicate'
  | 'default_protected';

export interface CodexDirPatternValidation {
  valid: boolean;
  normalized: string;
  reason: CodexDirPatternValidationReason;
}

export interface CodexDirEntry {
  path: string;
  isDefault: boolean;
  blocked: boolean;
  blockedBy: string;
  source: string;
  running: number;
  sessions: number;
}

export interface BlockedCodexDirsState {
  machineId: string;
  dirs: CodexDirEntry[];
  blocked: string[];
  home: string;
  live: boolean;
}

export interface BlockedCodexDirsToggleResult {
  nextBlocked: string[];
  addedPattern: string;
  removedPatterns: string[];
  rejectedReason: CodexDirPatternValidationReason;
}

export interface BlockedCodexDirsRuleRow {
  pattern: string;
  matchedCount: number;
  directOnly: boolean;
}

function asString(value: Object | undefined): string {
  return typeof value === 'string' ? value : '';
}

function asNumber(value: Object | undefined): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0;
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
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

/** Normalizes POSIX path segments, `.` and `..`, matching Go `filepath.Clean` on POSIX hosts (preserving glob `\` escapes). */
function cleanPosixPath(raw: string): string {
  const slash = raw || '';
  if (!slash) return '.';
  const absolute = slash.startsWith('/');
  const parts = slash.split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (stack.length > 0 && stack[stack.length - 1] !== '..') {
        stack.pop();
      } else if (!absolute) {
        stack.push('..');
      }
      continue;
    }
    stack.push(part);
  }
  if (absolute) {
    return '/' + stack.join('/');
  }
  return stack.length ? stack.join('/') : '.';
}

function posixBase(path: string): string {
  const cleaned = cleanPosixPath(path);
  if (cleaned === '/' || cleaned === '.') return cleaned;
  const idx = cleaned.lastIndexOf('/');
  return idx >= 0 ? cleaned.slice(idx + 1) : cleaned;
}

function posixDir(path: string): string {
  const cleaned = cleanPosixPath(path);
  if (cleaned === '/' || cleaned === '.') return cleaned;
  const idx = cleaned.lastIndexOf('/');
  if (idx < 0) return '.';
  if (idx === 0) return '/';
  return cleaned.slice(0, idx);
}

/** Expands leading `~` or `~/` using `home`, matching Go `proto.ExpandHome`. */
function expandCodexHome(dir: string, home: string): string {
  const trimmed = (dir || '').trim();
  const cleanHome = (home || '').trim().replace(/\/+$/, '');
  if (!trimmed || !cleanHome) return trimmed;
  if (trimmed === '~') return cleanHome;
  if (trimmed.startsWith('~/')) return cleanHome + trimmed.slice(1);
  return trimmed;
}

function compileSegmentGlob(segment: string): { ok: boolean; match: (value: string) => boolean } {
  let regexSource = '^';
  let i = 0;
  while (i < segment.length) {
    const ch = segment[i];
    if (ch === '*') {
      regexSource += '[^/]*';
      i += 1;
    } else if (ch === '?') {
      regexSource += '[^/]';
      i += 1;
    } else if (ch === '\\') {
      if (i + 1 >= segment.length) {
        return { ok: false, match: (): boolean => false };
      }
      const escaped = segment[i + 1].replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      regexSource += escaped;
      i += 2;
    } else if (ch === '[') {
      let j = i + 1;
      if (j < segment.length && segment[j] === '!') j += 1;
      if (j < segment.length && segment[j] === ']') j += 1;
      while (j < segment.length && segment[j] !== ']') {
        if (segment[j] === '\\' && j + 1 < segment.length) {
          j += 2;
        } else {
          j += 1;
        }
      }
      if (j >= segment.length) {
        return { ok: false, match: (): boolean => false };
      }
      const inner = segment.slice(i + 1, j);
      if (!inner || inner === '^' || inner === '!') {
        return { ok: false, match: (): boolean => false };
      }
      const negated = inner.startsWith('^') || inner.startsWith('!');
      const body = negated ? inner.slice(1) : inner;
      if (!body) {
        return { ok: false, match: (): boolean => false };
      }
      regexSource += '[' + (negated ? '^' : '') + body.replace(/\\/g, '\\\\') + ']';
      i = j + 1;
    } else {
      regexSource += ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      i += 1;
    }
  }
  regexSource += '$';
  try {
    const re = new RegExp(regexSource);
    return {
      ok: true,
      match: (value: string): boolean => !value.includes('/') && re.test(value)
    };
  } catch (_) {
    return { ok: false, match: (): boolean => false };
  }
}

function globMatchSinglePath(pattern: string, candidate: string): boolean {
  const patSegs = pattern.split('/');
  const candSegs = candidate.split('/');
  if (patSegs.length !== candSegs.length) return false;
  for (let i = 0; i < patSegs.length; i++) {
    const compiled = compileSegmentGlob(patSegs[i]);
    if (!compiled.ok || !compiled.match(candSegs[i])) return false;
  }
  return true;
}

/** Reports whether `pattern` syntax matches Go `ValidCodexDirPattern` (`ValidDirPattern`). */
function validCodexDirPattern(pattern: string): boolean {
  const p = pattern || '';
  if (!p.startsWith('/') && !p.startsWith('~/') && !p.startsWith('*')) {
    return false;
  }
  const segs = p.split('/');
  for (const seg of segs) {
    if (seg === '**') continue;
    if (!compileSegmentGlob(seg).ok) return false;
  }
  return true;
}

function blocksEverything(raw: string): boolean {
  const clean = cleanPosixPath(raw);
  if (!raw || clean === '.' || clean === '~' || clean === '/') return true;
  if (clean === '..' || clean.startsWith('../')) return true;
  const trimmedRootStars = clean.replace(/^\/+/, '').replace(/^\*+|\*+$/g, '');
  if (!trimmedRootStars) return true;
  if (clean.startsWith('~/')) {
    const rest = clean.slice(2);
    if (rest.includes('**') && rest.replace(/[/*]/g, '') === '') {
      return true;
    }
  }
  return false;
}

/** Trims and normalizes one block pattern while rejecting catch-alls (`*`, `**`, `/*`, `/**`, `~/**`). */
function cleanCodexDirPattern(raw: string): { ok: boolean; pattern: string; reason: CodexDirPatternValidationReason } {
  const trimmed = (raw || '').trim();
  if (!trimmed) {
    return { ok: false, pattern: '', reason: 'empty' };
  }
  if (blocksEverything(trimmed)) {
    return { ok: false, pattern: '', reason: 'catch_all' };
  }
  if (!trimmed.startsWith('/') && !trimmed.startsWith('~/') && !trimmed.startsWith('*')) {
    return { ok: false, pattern: '', reason: 'prefix' };
  }
  const normalized = trimmed.replace(/\/+$/, '');
  if (!normalized || blocksEverything(normalized)) {
    return { ok: false, pattern: '', reason: 'catch_all' };
  }
  if (!validCodexDirPattern(normalized)) {
    return { ok: false, pattern: '', reason: 'syntax' };
  }
  if (utf8ByteLength(normalized) > MAX_CODEX_DIR_PATTERN_BYTES) {
    return { ok: false, pattern: '', reason: 'too_long' };
  }
  return { ok: true, pattern: normalized, reason: '' };
}

/** Cleans, deduplicates, and filters invalid/catch-all Codex directory patterns preserving order. */
function cleanCodexDirPatterns(patterns: string[]): string[] {
  const out: string[] = [];
  for (const raw of patterns || []) {
    const res = cleanCodexDirPattern(raw);
    if (res.ok && !out.includes(res.pattern)) {
      out.push(res.pattern);
    }
  }
  return out.slice(0, MAX_CODEX_DIR_PATTERNS);
}

/** Recursive `**` glob matcher matching Go `dirGlobMatch` in `server/internal/proto/agentdirs.go`. */
function dirGlobMatch(pattern: string, candidate: string): boolean {
  const pSlash = pattern || '';
  if (!pSlash.includes('**')) {
    return globMatchSinglePath(pattern, candidate);
  }
  const patSegs = pSlash.split('/');
  if (!patSegs.some((seg: string) => seg === '**')) {
    return globMatchSinglePath(pattern, candidate);
  }
  const pathSegs = (candidate || '').split('/');
  let dp: boolean[] = new Array<boolean>(pathSegs.length + 1).fill(false);
  dp[0] = true;
  for (const ps of patSegs) {
    const next: boolean[] = new Array<boolean>(pathSegs.length + 1).fill(false);
    if (ps === '**') {
      next[0] = dp[0];
      for (let j = 1; j <= pathSegs.length; j++) {
        next[j] = dp[j] || next[j - 1];
      }
    } else {
      const compiled = compileSegmentGlob(ps);
      if (compiled.ok) {
        for (let j = 1; j <= pathSegs.length; j++) {
          if (dp[j - 1] && compiled.match(pathSegs[j - 1])) {
            next[j] = true;
          }
        }
      }
    }
    dp = next;
  }
  return dp[pathSegs.length];
}

/** Returns the first pattern blocking `dir` or its ancestors (matching Go `CodexDirBlockedBy`). */
function codexDirBlockedBy(dir: string, home: string, patterns: string[]): string {
  if (!dir || !patterns || !patterns.length) return '';
  const d = cleanPosixPath(expandCodexHome(dir, home));
  for (const raw of patterns) {
    const cleaned = cleanCodexDirPattern(raw);
    if (!cleaned.ok) continue;
    const p = cleanPosixPath(expandCodexHome(cleaned.pattern, home));
    let c = d;
    for (;;) {
      if (dirGlobMatch(p, c)) return raw;
      const base = posixBase(c);
      const compiled = compileSegmentGlob(p);
      if (compiled.ok && compiled.match(base)) return raw;
      const parent = posixDir(c);
      if (parent === c || parent === '.' || parent === '/' || parent === '~') break;
      c = parent;
    }
  }
  return '';
}

/** Returns true when `dir` refers to the machine's protected default Codex home (`~/.codex` or `legacy_home`). */
function isDefaultCodexDir(dir: string, home: string = '', legacyHome: string = ''): boolean {
  const clean = cleanPosixPath(expandCodexHome(dir, home));
  if (legacyHome && clean === cleanPosixPath(expandCodexHome(legacyHome, home))) return true;
  if (home) {
    const cleanDefault = cleanPosixPath(home.replace(/\/+$/, '') + '/.codex');
    if (clean === cleanDefault) return true;
  }
  return clean === cleanPosixPath('~/.codex');
}

/** Validates user-entered block pattern before adding it on the device UI. */
export function validateCodexDirPatternInput(
  raw: string,
  existingBlocked: string[],
  home: string = '',
  legacyHome: string = ''
): CodexDirPatternValidation {
  const cleaned = cleanCodexDirPattern(raw);
  if (!cleaned.ok) {
    return { valid: false, normalized: '', reason: cleaned.reason };
  }
  if (existingBlocked.includes(cleaned.pattern)) {
    return { valid: false, normalized: cleaned.pattern, reason: 'duplicate' };
  }
  if (isDefaultCodexDir(cleaned.pattern, home, legacyHome)) {
    return { valid: false, normalized: cleaned.pattern, reason: 'default_protected' };
  }
  return { valid: true, normalized: cleaned.pattern, reason: '' };
}

/** URL for `GET /api/v1/machines/{mid}/codex-dirs`. */
export function codexDirsGetPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/codex-dirs';
}

/** URL for `PUT /api/v1/machines/{mid}/codex-dirs/blocked`. */
export function codexDirsBlockedPutPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/codex-dirs/blocked';
}

/** Builds request body for `PUT /api/v1/machines/{mid}/codex-dirs/blocked`. */
export function buildBlockedCodexDirsPayload(patterns: string[]): Record<string, Object> {
  return { blocked: cleanCodexDirPatterns(patterns) as Object };
}

/** Parses `GET`/`PUT` response from `/api/v1/machines/{mid}/codex-dirs` while enforcing default `~/.codex` protection. */
export function parseBlockedCodexDirsState(machineId: string, raw: JsonObject | undefined): BlockedCodexDirsState {
  const rec = (raw || {}) as Record<string, Object>;
  const home = asString(rec['home']).trim();
  const live = Boolean(rec['live']);
  const blockedRaw = Array.isArray(rec['blocked']) ? (rec['blocked'] as Object[]).map((v: Object) => asString(v)).filter((v: string) => !!v.trim()) : [];
  const blocked = cleanCodexDirPatterns(blockedRaw);
  const dirsRaw = Array.isArray(rec['dirs']) ? (rec['dirs'] as Object[]) : [];
  const dirs: CodexDirEntry[] = [];
  for (const item of dirsRaw) {
    const obj = asRecord(item);
    if (!obj) continue;
    const path = asString(obj['path']).trim();
    if (!path) continue;
    const isDef = Boolean(obj['default']) || isDefaultCodexDir(path, home);
    const serverBlockedBy = asString(obj['blocked_by']).trim();
    const matchedBy = isDef ? '' : (serverBlockedBy || codexDirBlockedBy(path, home, blocked));
    const isBlocked = !isDef && (Boolean(obj['blocked']) || !!matchedBy);
    dirs.push({
      path,
      isDefault: isDef,
      blocked: isBlocked,
      blockedBy: isDef ? '' : matchedBy,
      source: asString(obj['source']).trim() || (isDef ? 'default' : 'found'),
      running: Math.max(0, Math.floor(asNumber(obj['running']))),
      sessions: Math.max(0, Math.floor(asNumber(obj['sessions'])))
    });
  }
  return {
    machineId: (machineId || '').trim(),
    dirs,
    blocked,
    home,
    live
  };
}

/** Computes next `blocked` slice when toggling a directory's blocked state cleanly (never blocking `~/.codex`). */
export function toggleCodexDirBlocked(
  currentBlocked: string[],
  dirPath: string,
  home: string,
  block: boolean,
  legacyHome: string = ''
): BlockedCodexDirsToggleResult {
  const cleanCurrent = cleanCodexDirPatterns(currentBlocked);
  if (block) {
    if (isDefaultCodexDir(dirPath, home, legacyHome)) {
      return {
        nextBlocked: cleanCurrent,
        addedPattern: '',
        removedPatterns: [],
        rejectedReason: 'default_protected'
      };
    }
    const validation = validateCodexDirPatternInput(dirPath, cleanCurrent, home, legacyHome);
    if (!validation.valid) {
      return {
        nextBlocked: cleanCurrent,
        addedPattern: '',
        removedPatterns: [],
        rejectedReason: validation.reason
      };
    }
    return {
      nextBlocked: cleanCurrent.concat([validation.normalized]),
      addedPattern: validation.normalized,
      removedPatterns: [],
      rejectedReason: ''
    };
  }

  const removed: string[] = [];
  const next: string[] = [];
  for (const pat of cleanCurrent) {
    if (codexDirBlockedBy(dirPath, home, [pat])) {
      removed.push(pat);
    } else {
      next.push(pat);
    }
  }
  return {
    nextBlocked: next,
    addedPattern: '',
    removedPatterns: removed,
    rejectedReason: ''
  };
}

/** Summarizes configured blocked patterns alongside how many listed directories they match. */
export function summarizeBlockedCodexDirRules(
  blocked: string[],
  dirs: CodexDirEntry[],
  home: string
): BlockedCodexDirsRuleRow[] {
  return cleanCodexDirPatterns(blocked).map((pattern: string): BlockedCodexDirsRuleRow => {
    let matchedCount = 0;
    let directOnly = true;
    const cleanPat = cleanPosixPath(expandCodexHome(pattern, home));
    for (const entry of dirs) {
      if (entry.isDefault) continue;
      if (codexDirBlockedBy(entry.path, home, [pattern])) {
        matchedCount += 1;
        if (cleanPosixPath(expandCodexHome(entry.path, home)) !== cleanPat) {
          directOnly = false;
        }
      }
    }
    if (matchedCount === 0) directOnly = false;
    return { pattern, matchedCount, directOnly };
  });
}

/** Maps `/api/v1/machines/{mid}/codex-dirs*` HTTP failures to localized i18n keys or server user messages. */
export function mapBlockedCodexDirsError(status: number, code: string, userMessage: string): string {
  const cleanMsg = (userMessage || '').trim();
  if (cleanMsg) return cleanMsg;
  const cleanCode = (code || '').trim().toLowerCase();
  if (status === 403 || cleanCode === 'read_only') return 'codex_dirs_read_only';
  if (status === 400 || cleanCode === 'bad_request') return 'codex_dirs_invalid_pattern';
  if (status === 404 || status === 503) return 'codex_dirs_unavailable';
  return cleanCode || 'failed';
}
