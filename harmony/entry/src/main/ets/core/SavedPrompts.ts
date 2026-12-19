/**
 * Pure TypeScript Saved Prompts helpers aligned with `server/internal/assistant/saved/prompts.go`
 * and `web/src/lib/saved-prompts.ts`.
 * Zero ArkUI dependencies so host Node test suites can import directly.
 */

export const SAVED_PROMPTS_PATH = '/api/v1/assistant/saved-prompts';
export const SAVED_PROMPT_NAME_MAX = 32;
export const SAVED_PROMPT_TEXT_MAX = 8000;
export const SAVED_PROMPTS_MAX = 100;
export const SAVED_PROMPTS_CACHE_KEY = 'saved_prompts';

export interface SavedPrompt {
  readonly id: string;
  readonly name: string;
  readonly text: string;
  readonly created_at?: string;
  readonly updated_at?: string;
}

export interface SavedPromptTemplate {
  readonly id: string;
  readonly name: string;
  readonly titleKey: string;
  readonly textKey: string;
}

export type SavedPromptValidationCode = '' | 'empty' | 'too_long' | 'invalid_chars' | 'taken' | 'control_chars';

export interface SavedPromptValidation {
  readonly valid: boolean;
  readonly value: string;
  readonly code: SavedPromptValidationCode;
  readonly errorKey: string;
  readonly length: number;
}

const ALLOWED_NAME_PATTERN = /^(?:[\p{L}\p{N}\p{Mn}._-])+$/u;
const CONTROL_CHAR_PATTERN = /[\p{Cc}]/u;

export const BUILT_IN_QUICK_TEMPLATES: readonly SavedPromptTemplate[] = [
  {
    id: 'tpl-review',
    name: 'review',
    titleKey: 'quick_tpl_review_title',
    textKey: 'quick_tpl_review_text'
  },
  {
    id: 'tpl-debug',
    name: 'debug',
    titleKey: 'quick_tpl_debug_title',
    textKey: 'quick_tpl_debug_text'
  },
  {
    id: 'tpl-summary',
    name: 'summary',
    titleKey: 'quick_tpl_summary_title',
    textKey: 'quick_tpl_summary_text'
  },
  {
    id: 'tpl-release-notes',
    name: 'release-notes',
    titleKey: 'quick_tpl_release_notes_title',
    textKey: 'quick_tpl_release_notes_text'
  },
  {
    id: 'tpl-handoff',
    name: 'handoff',
    titleKey: 'quick_tpl_handoff_title',
    textKey: 'quick_tpl_handoff_text'
  }
];

export const DEMO_SAVED_PROMPTS: readonly SavedPrompt[] = [
  {
    id: 'demo-sp-review',
    name: 'review',
    text: 'Review this diff for regressions, edge cases, race conditions, and missing tests. Group findings by severity and point to exact lines.',
    created_at: '2026-12-01T09:00:00Z',
    updated_at: '2026-12-01T09:00:00Z'
  },
  {
    id: 'demo-sp-standup',
    name: 'standup',
    text: 'Summarize completed work from recent commits, active blockers, and today\'s top priorities in 3 concise bullet points.',
    created_at: '2026-12-01T09:05:00Z',
    updated_at: '2026-12-01T09:05:00Z'
  },
  {
    id: 'demo-sp-debug',
    name: 'debug',
    text: 'Trace the root cause from these logs and stack trace. Identify the minimal fix and list the exact verification steps.',
    created_at: '2026-12-01T09:10:00Z',
    updated_at: '2026-12-01T09:10:00Z'
  },
  {
    id: 'demo-sp-release-notes',
    name: 'release-notes',
    text: 'Draft user-facing release notes grouped into Highlights, Fixes, and Breaking Changes, keeping each item to one clear sentence.',
    created_at: '2026-12-01T09:15:00Z',
    updated_at: '2026-12-01T09:15:00Z'
  }
];

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanString(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function rawString(value: Object | undefined): string {
  return typeof value === 'string' ? value : '';
}

export function cleanSavedPromptName(raw: string): string {
  return (raw || '').trim().replace(/^\//, '');
}

export function isAllowedSavedPromptName(name: string): boolean {
  return !!name && ALLOWED_NAME_PATTERN.test(name);
}

export function normalizeSavedPromptText(raw: string): string {
  return (raw || '').replace(/\r\n?/g, '\n').trim();
}

export function hasDisallowedControlChars(text: string): boolean {
  for (const ch of text || '') {
    if (ch === '\n' || ch === '\t') continue;
    if (CONTROL_CHAR_PATTERN.test(ch)) return true;
  }
  return false;
}

export function validateSavedPromptName(
  raw: string,
  existing: readonly SavedPrompt[] = [],
  editingId: string = ''
): SavedPromptValidation {
  const value = cleanSavedPromptName(raw);
  const length = Array.from(value).length;
  if (length === 0) {
    return { valid: false, value, code: 'empty', errorKey: 'saved_prompts_name_rule', length };
  }
  if (length > SAVED_PROMPT_NAME_MAX) {
    return { valid: false, value, code: 'too_long', errorKey: 'saved_prompts_name_rule', length };
  }
  if (!isAllowedSavedPromptName(value)) {
    return { valid: false, value, code: 'invalid_chars', errorKey: 'saved_prompts_name_rule', length };
  }
  const lower = value.toLowerCase();
  if (existing.some((prompt: SavedPrompt) => prompt.id !== editingId && prompt.name.toLowerCase() === lower)) {
    return { valid: false, value, code: 'taken', errorKey: 'saved_prompts_name_taken', length };
  }
  return { valid: true, value, code: '', errorKey: '', length };
}

export function validateSavedPromptText(raw: string): SavedPromptValidation {
  const value = normalizeSavedPromptText(raw);
  const length = Array.from(value).length;
  if (length === 0) {
    return { valid: false, value, code: 'empty', errorKey: 'saved_prompts_text_rule', length };
  }
  if (length > SAVED_PROMPT_TEXT_MAX) {
    return { valid: false, value, code: 'too_long', errorKey: 'saved_prompts_text_rule', length };
  }
  if (hasDisallowedControlChars(value)) {
    return { valid: false, value, code: 'control_chars', errorKey: 'saved_prompts_text_rule', length };
  }
  return { valid: true, value, code: '', errorKey: '', length };
}

export function savedPromptPreview(text: string, maxChars: number = 140): string {
  const normalized = normalizeSavedPromptText(text);
  if (!normalized) return '';
  const lines = normalized
    .split('\n')
    .map((line: string) => line.trim())
    .filter((line: string) => !!line);
  if (lines.length === 0) return '';
  const joined = lines.slice(0, 2).join('\n');
  const limit = Math.max(1, maxChars);
  const chars = Array.from(joined);
  if (chars.length <= limit && lines.length <= 2) {
    return joined;
  }
  const clipped = chars.length > limit ? chars.slice(0, limit).join('').trimEnd() : joined;
  return clipped + '…';
}

export function savedPromptsConcernsManager(
  eventManager: string | undefined | null,
  activeManager: string | undefined | null
): boolean {
  const target = (eventManager || '').trim();
  if (!target) return true;
  const active = (activeManager || '').trim();
  return !!active && target === active;
}

export function parseSavedPrompt(raw: Object | undefined | null): SavedPrompt | undefined {
  const rec = asRecord(raw);
  const id = cleanString(rec['id']);
  const name = cleanSavedPromptName(rawString(rec['name']));
  const text = rawString(rec['text']);
  if (!id || !name || !text.trim()) return undefined;
  const createdAt = cleanString(rec['created_at']);
  const updatedAt = cleanString(rec['updated_at']);
  return {
    id: id,
    name: name,
    text: text,
    created_at: createdAt || undefined,
    updated_at: updatedAt || undefined
  };
}

export function parseSavedPromptsResponse(raw: Record<string, Object> | undefined | null): SavedPrompt[] {
  const rec = asRecord(raw);
  const rawPrompts = Array.isArray(rec['prompts']) ? (rec['prompts'] as Object[]) : [];
  const prompts: SavedPrompt[] = [];
  for (const item of rawPrompts) {
    const parsed = parseSavedPrompt(item);
    if (parsed) prompts.push(parsed);
  }
  return prompts;
}

export function parseSavedPromptResponse(raw: Record<string, Object> | undefined | null): SavedPrompt | undefined {
  const rec = asRecord(raw);
  return parseSavedPrompt(rec['prompt']);
}

export function encodeSavedPromptsCache(prompts: readonly SavedPrompt[]): string {
  return JSON.stringify({ prompts: prompts });
}

export function decodeSavedPromptsCache(raw: string | undefined | null): SavedPrompt[] {
  const text = (raw || '').trim();
  if (!text) return [];
  try {
    const parsed = JSON.parse(text) as Object;
    if (Array.isArray(parsed)) {
      const list: SavedPrompt[] = [];
      for (const item of parsed as Object[]) {
        const prompt = parseSavedPrompt(item);
        if (prompt) list.push(prompt);
      }
      return list;
    }
    return parseSavedPromptsResponse(parsed as Record<string, Object>);
  } catch (_) {
    return [];
  }
}

export function filterSavedPrompts(prompts: readonly SavedPrompt[], query: string): SavedPrompt[] {
  const clean = (query || '').trim().toLowerCase();
  if (!clean) return prompts.slice();
  const terms = clean.split(/\s+/).filter((term: string) => !!term);
  if (terms.length === 0) return prompts.slice();

  return prompts.filter((prompt: SavedPrompt) => {
    const slashName = ('/' + prompt.name).toLowerCase();
    const name = prompt.name.toLowerCase();
    const text = prompt.text.toLowerCase();
    return terms.every((term: string) => slashName.includes(term) || name.includes(term) || text.includes(term));
  });
}

export function matchComposerSlashPrompt(prompts: readonly SavedPrompt[], draft: string): SavedPrompt[] {
  if (!draft || !draft.startsWith('/') || /\s/.test(draft)) {
    return [];
  }
  const query = draft.slice(1).toLowerCase();
  return prompts.filter((prompt: SavedPrompt) => prompt.name.toLowerCase().startsWith(query));
}

export function insertSavedPromptText(currentDraft: string, promptText: string): string {
  const insertion = normalizeSavedPromptText(promptText);
  if (!insertion) return currentDraft || '';
  const draft = currentDraft || '';
  const trimmed = draft.trim();
  if (!trimmed) {
    return insertion;
  }
  if (trimmed.startsWith('/') && !/\s/.test(trimmed)) {
    return insertion;
  }
  if (draft.endsWith('\n\n')) {
    return draft + insertion;
  }
  if (draft.endsWith('\n')) {
    return draft + '\n' + insertion;
  }
  return draft.replace(/[ \t]+$/, '') + '\n\n' + insertion;
}

export function swapSavedPromptOrder(prompts: readonly SavedPrompt[], id: string, direction: -1 | 1): SavedPrompt[] {
  const index = prompts.findIndex((prompt: SavedPrompt) => prompt.id === id);
  const target = index + direction;
  if (index < 0 || target < 0 || target >= prompts.length) {
    return prompts.slice();
  }
  const next = prompts.slice();
  const current = next[index];
  next[index] = next[target];
  next[target] = current;
  return next;
}

export function nextUniqueSavedPromptName(baseName: string, existing: readonly SavedPrompt[]): string {
  const clean = cleanSavedPromptName(baseName) || 'prompt';
  const taken = new Set<string>(existing.map((p: SavedPrompt) => p.name.toLowerCase()));
  if (!taken.has(clean.toLowerCase())) {
    return clean;
  }
  const baseChars = Array.from(clean);
  for (let i = 2; i < 1000; i++) {
    const suffix = '-' + String(i);
    const maxPrefix = Math.max(1, SAVED_PROMPT_NAME_MAX - suffix.length);
    const candidate = (baseChars.length > maxPrefix ? baseChars.slice(0, maxPrefix).join('') : clean) + suffix;
    if (!taken.has(candidate.toLowerCase())) {
      return candidate;
    }
  }
  return clean;
}
