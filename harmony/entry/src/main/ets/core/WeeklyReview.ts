/**
 * Pure Weekly Review & Weekly Review Meeting Call contracts, command classifier,
 * strict `DisallowUnknownFields` serializer, and slide walkthrough controller (`#20703`).
 *
 * Server contract (`schema/wire/weekly-review.schema.json`):
 * - `GET /api/v1/weekly-reviews` -> `{ reviews: ReviewSummaryEntry[] }`
 * - `GET /api/v1/weekly-reviews/{id}` -> `WeeklyReviewEntry`
 * - `POST /api/v1/weekly-reviews` -> `202` `WeeklyReviewEntry` (`state: 'preparing'`)
 * - `POST /api/v1/weekly-reviews/{id}/meeting` -> strict `{ choice: 'slot'|'document'|'skip'|'call', at? }`
 *   (`DisallowUnknownFields`; 409 `weekly-review.call_on` / `call_quiet` / `meeting_slot_gone`, 503 `call_unavailable`)
 * - `GET / PUT /api/v1/weekly-review/settings`
 *
 * Note: Type names are intentionally Harmony-local domain projections (never re-declaring
 * generated `schema/wire/weekly-review.schema.json` `$defs` identifiers).
 */

function isAsciiText(text: string): boolean {
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) > 0x7f) return false;
  }
  return true;
}

function normalizeReviewSpeech(text: string): string {
  return (text || '').toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, '');
}

function escapeReviewRegex(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function reviewSpeechMatchesAny(said: string, words: readonly string[]): boolean {
  const lower = (said || '').toLowerCase();
  const norm = normalizeReviewSpeech(said);
  if (!norm) return false;
  for (const word of words) {
    if (isAsciiText(word)) {
      const re = new RegExp('\\b' + escapeReviewRegex(word) + '\\b', 'i');
      if (re.test(lower)) return true;
    } else if (norm.includes(normalizeReviewSpeech(word))) {
      return true;
    }
  }
  return false;
}

export type ReviewBuildState = 'preparing' | 'ready' | 'failed' | 'unknown';
export type ReviewSlideKind =
  | 'summary'
  | 'highlights'
  | 'done'
  | 'stuck'
  | 'effort'
  | 'rhythm'
  | 'next'
  | 'sources'
  | 'unknown';
export type ReviewSourceKey =
  | 'todos'
  | 'assistant'
  | 'conversations'
  | 'agents'
  | 'chats'
  | 'knowledge';
export type ReviewMeetingStatus = 'offered' | 'booked' | 'document' | 'skipped' | 'unknown';
export type ReviewMeetingCallStatus = 'ringing' | 'answered' | 'missed' | 'ended' | 'notified' | 'unknown';
export type ReviewMeetingPickChoice = 'slot' | 'document' | 'skip' | 'call';
export type ReviewCallDeliveryMode = 'ring' | 'notify';

export const WEEKLY_REVIEW_SOURCES: readonly ReviewSourceKey[] = [
  'todos',
  'assistant',
  'conversations',
  'agents',
  'chats',
  'knowledge'
];

export interface ReviewSlideItem {
  readonly text: string;
  readonly detail: string;
  readonly project: string;
  readonly at: string;
}

export interface ReviewSlideMeasure {
  readonly label: string;
  readonly value: number;
  readonly unit: string;
}

export interface ReviewRhythmDay {
  readonly date: string;
  readonly hours: number[];
}

export interface ReviewSourceUsage {
  readonly source: string;
  readonly used: boolean;
  readonly count: number;
  readonly note: string;
}

export interface ReviewSlidePage {
  readonly kind: ReviewSlideKind;
  readonly title: string;
  readonly lead: string;
  readonly items: ReviewSlideItem[];
  readonly more: number;
  readonly measures: ReviewSlideMeasure[];
  readonly days: ReviewRhythmDay[];
  readonly script: string;
}

export interface ReviewMeetingInfo {
  readonly state: ReviewMeetingStatus;
  readonly slots: string[];
  readonly at: string;
  readonly todo_id: string;
  readonly minutes: number;
  readonly call: ReviewMeetingCallStatus | '';
}

export interface ReviewSummaryEntry {
  readonly id: string;
  readonly state: ReviewBuildState;
  readonly from: string;
  readonly to: string;
  readonly version: number;
  readonly title: string;
  readonly updated_at: string;
}

export interface WeeklyReviewEntry extends ReviewSummaryEntry {
  readonly pages: ReviewSlidePage[];
  readonly sources: ReviewSourceUsage[];
  readonly problem: string;
  readonly meeting?: ReviewMeetingInfo;
}

export interface ReviewSettingsSources {
  readonly todos: boolean;
  readonly assistant: boolean;
  readonly conversations: boolean;
  readonly agents: boolean;
  readonly chats: boolean;
  readonly knowledge: boolean;
}

export interface ReviewSettingsState {
  readonly enabled: boolean;
  readonly weekday: number;
  readonly time: string;
  readonly sources: ReviewSettingsSources;
  readonly call: ReviewCallDeliveryMode;
}

export type ReviewCallCommandKind = 'next' | 'back' | 'again' | 'stop' | 'question';

export interface ReviewCallCommand {
  readonly kind: ReviewCallCommandKind;
  readonly question: string;
}

// Speech-recognition command vocabularies (EN/ZH/JA), not user-facing display strings.
export const WEEKLY_REVIEW_NEXT_WORDS: readonly string[] = [
  '下一页', '下一个', '继续', '跳过', '往下', // i18n-ignore
  'next', 'skip', 'go on', 'continue', 'move on', // i18n-ignore
  '次', 'スキップ', '続けて' // i18n-ignore
];
export const WEEKLY_REVIEW_BACK_WORDS: readonly string[] = [
  '上一页', '前一页', '返回', '回去', // i18n-ignore
  'back', 'previous', 'go back', // i18n-ignore
  '前のページ', '戻って', '戻る' // i18n-ignore
];
export const WEEKLY_REVIEW_AGAIN_WORDS: readonly string[] = [
  '再讲一遍', '再说一遍', '重复', '没听清', // i18n-ignore
  'again', 'repeat', 'say that again', // i18n-ignore
  'もう一度', '繰り返して' // i18n-ignore
];
export const WEEKLY_REVIEW_STOP_WORDS: readonly string[] = [
  '先到这', '就到这', '到这里', '结束', '挂断', '挂了', '不用了', // i18n-ignore
  'stop', "that's enough", 'hang up', 'bye', "that's all", // i18n-ignore
  'ここまで', '終わり', '切って', '以上' // i18n-ignore
];

const VALID_STATES: readonly string[] = ['preparing', 'ready', 'failed'];
const VALID_PAGE_KINDS: readonly string[] = ['summary', 'highlights', 'done', 'stuck', 'effort', 'rhythm', 'next', 'sources'];
const VALID_MEETING_STATES: readonly string[] = ['offered', 'booked', 'document', 'skipped'];
const VALID_MEETING_CALLS: readonly string[] = ['ringing', 'answered', 'missed', 'ended', 'notified'];
const CLOCK_HHMM_RE: RegExp = /^([01]\d|2[0-3]):[0-5]\d$/;

function str(raw: Record<string, Object>, key: string): string {
  const v = raw[key];
  return typeof v === 'string' ? (v as string) : '';
}

function int(raw: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = raw[key];
  return typeof v === 'number' && Number.isFinite(v as number) ? Math.floor(v as number) : fallback;
}

function parseState(raw: string): ReviewBuildState {
  return VALID_STATES.includes(raw) ? (raw as ReviewBuildState) : 'unknown';
}

function parsePageKind(raw: string): ReviewSlideKind {
  return VALID_PAGE_KINDS.includes(raw) ? (raw as ReviewSlideKind) : 'unknown';
}

function parseMeetingState(raw: string): ReviewMeetingStatus {
  return VALID_MEETING_STATES.includes(raw) ? (raw as ReviewMeetingStatus) : 'unknown';
}

function parseMeetingCall(raw: string): ReviewMeetingCallStatus | '' {
  if (!raw) return '';
  return VALID_MEETING_CALLS.includes(raw) ? (raw as ReviewMeetingCallStatus) : 'unknown';
}

export function parseWeeklyReviewSummary(raw: Record<string, Object>): ReviewSummaryEntry | undefined {
  const id = str(raw, 'id').trim();
  if (!id) return undefined;
  return {
    id: id,
    state: parseState(str(raw, 'state')),
    from: str(raw, 'from'),
    to: str(raw, 'to'),
    version: Math.max(1, int(raw, 'version', 1)),
    title: str(raw, 'title') || id,
    updated_at: str(raw, 'updated_at')
  };
}

export function parseWeeklyReviewList(raw: Record<string, Object>): ReviewSummaryEntry[] {
  const arr = raw['reviews'];
  if (!Array.isArray(arr)) return [];
  const out: ReviewSummaryEntry[] = [];
  for (const item of arr as Object[]) {
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
    const summary = parseWeeklyReviewSummary(item as Record<string, Object>);
    if (summary) out.push(summary);
  }
  return out;
}

function parsePage(raw: Record<string, Object>): ReviewSlidePage {
  const items: ReviewSlideItem[] = [];
  const rawItems = raw['items'];
  if (Array.isArray(rawItems)) {
    for (const entry of rawItems as Object[]) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const r = entry as Record<string, Object>;
      const text = str(r, 'text').trim();
      if (!text) continue;
      items.push({
        text: text,
        detail: str(r, 'detail').trim(),
        project: str(r, 'project').trim(),
        at: str(r, 'at').trim()
      });
    }
  }
  const measures: ReviewSlideMeasure[] = [];
  const rawMeasures = raw['measures'];
  if (Array.isArray(rawMeasures)) {
    for (const entry of rawMeasures as Object[]) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const r = entry as Record<string, Object>;
      const label = str(r, 'label').trim();
      if (!label) continue;
      measures.push({
        label: label,
        value: Math.max(0, int(r, 'value', 0)),
        unit: str(r, 'unit').trim() || 'todos'
      });
    }
  }
  const days: ReviewRhythmDay[] = [];
  const rawDays = raw['days'];
  if (Array.isArray(rawDays)) {
    for (const entry of rawDays as Object[]) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const r = entry as Record<string, Object>;
      const date = str(r, 'date').trim();
      const rawHours = r['hours'];
      if (!date || !Array.isArray(rawHours)) continue;
      const hours: number[] = [];
      for (let h = 0; h < 24; h++) {
        const hv = h < (rawHours as Object[]).length ? (rawHours as Object[])[h] : 0;
        hours.push(typeof hv === 'number' && Number.isFinite(hv as number) ? Math.max(0, Math.floor(hv as number)) : 0);
      }
      days.push({ date: date, hours: hours });
    }
  }
  return {
    kind: parsePageKind(str(raw, 'kind')),
    title: str(raw, 'title').trim(),
    lead: str(raw, 'lead').trim(),
    items: items,
    more: Math.max(0, int(raw, 'more', 0)),
    measures: measures,
    days: days,
    script: str(raw, 'script').trim()
  };
}

function parseMeeting(raw: Record<string, Object>): ReviewMeetingInfo {
  const slots: string[] = [];
  const rawSlots = raw['slots'];
  if (Array.isArray(rawSlots)) {
    for (const s of rawSlots as Object[]) {
      if (typeof s === 'string' && (s as string).trim().length > 0) slots.push((s as string).trim());
    }
  }
  return {
    state: parseMeetingState(str(raw, 'state')),
    slots: slots,
    at: str(raw, 'at').trim(),
    todo_id: str(raw, 'todo_id').trim(),
    minutes: Math.max(1, int(raw, 'minutes', 30)),
    call: parseMeetingCall(str(raw, 'call'))
  };
}

export function parseWeeklyReview(raw: Record<string, Object>): WeeklyReviewEntry | undefined {
  const summary = parseWeeklyReviewSummary(raw);
  if (!summary) return undefined;
  const pages: ReviewSlidePage[] = [];
  const rawPages = raw['pages'];
  if (Array.isArray(rawPages)) {
    for (const entry of rawPages as Object[]) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      pages.push(parsePage(entry as Record<string, Object>));
    }
  }
  const sources: ReviewSourceUsage[] = [];
  const rawSources = raw['sources'];
  if (Array.isArray(rawSources)) {
    for (const entry of rawSources as Object[]) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const r = entry as Record<string, Object>;
      sources.push({
        source: str(r, 'source').trim(),
        used: r['used'] === true,
        count: Math.max(0, int(r, 'count', 0)),
        note: str(r, 'note').trim()
      });
    }
  }
  let meeting: ReviewMeetingInfo | undefined = undefined;
  const rawMeeting = raw['meeting'];
  if (rawMeeting && typeof rawMeeting === 'object' && !Array.isArray(rawMeeting)) {
    meeting = parseMeeting(rawMeeting as Record<string, Object>);
  }
  return {
    id: summary.id,
    state: summary.state,
    from: summary.from,
    to: summary.to,
    version: summary.version,
    title: summary.title,
    updated_at: summary.updated_at,
    pages: pages,
    sources: sources,
    problem: str(raw, 'problem').trim(),
    meeting: meeting
  };
}

export function parseWeeklyReviewSettings(raw: Record<string, Object>): ReviewSettingsState {
  const weekdayRaw = int(raw, 'weekday', 5);
  const weekday = weekdayRaw >= 1 && weekdayRaw <= 7 ? weekdayRaw : 5;
  const timeRaw = str(raw, 'time').trim();
  const time = CLOCK_HHMM_RE.test(timeRaw) ? timeRaw : '17:00';
  const rawSources = raw['sources'];
  const srcObj: Record<string, Object> =
    rawSources && typeof rawSources === 'object' && !Array.isArray(rawSources)
      ? (rawSources as Record<string, Object>)
      : {};
  const callRaw = str(raw, 'call').trim();
  const callMode: ReviewCallDeliveryMode = callRaw === 'notify' ? 'notify' : 'ring';
  return {
    enabled: raw['enabled'] === true,
    weekday: weekday,
    time: time,
    sources: {
      todos: srcObj['todos'] !== false,
      assistant: srcObj['assistant'] !== false,
      conversations: srcObj['conversations'] !== false,
      agents: srcObj['agents'] !== false,
      chats: srcObj['chats'] !== false,
      knowledge: srcObj['knowledge'] !== false
    },
    call: callMode
  };
}

export function serializeWeeklyReviewSettings(settings: ReviewSettingsState): Record<string, Object> {
  const weekday = settings.weekday >= 1 && settings.weekday <= 7 ? Math.floor(settings.weekday) : 5;
  const time = CLOCK_HHMM_RE.test(settings.time) ? settings.time : '17:00';
  const sources: Record<string, Object> = {};
  sources['todos'] = settings.sources.todos;
  sources['assistant'] = settings.sources.assistant;
  sources['conversations'] = settings.sources.conversations;
  sources['agents'] = settings.sources.agents;
  sources['chats'] = settings.sources.chats;
  sources['knowledge'] = settings.sources.knowledge;
  const out: Record<string, Object> = {};
  out['enabled'] = settings.enabled;
  out['weekday'] = weekday;
  out['time'] = time;
  out['sources'] = sources;
  out['call'] = settings.call === 'notify' ? 'notify' : 'ring';
  return out;
}

/**
 * Strictly serializes `POST /api/v1/weekly-reviews/{id}/meeting` body
 * matching server `DisallowUnknownFields`: ONLY `choice` (and `at` when `choice === 'slot'`).
 */
export function serializeWeeklyReviewMeetingPick(
  choice: ReviewMeetingPickChoice,
  at?: string
): Record<string, Object> {
  const out: Record<string, Object> = {};
  out['choice'] = choice;
  if (choice === 'slot' && at && at.trim().length > 0) {
    out['at'] = at.trim();
  }
  return out;
}

/**
 * Maps server error responses from `POST /api/v1/weekly-reviews/{id}/meeting` to i18n keys.
 */
export function classifyWeeklyReviewMeetingError(status: number, codeOrMessage: string): string {
  const raw = (codeOrMessage || '').toLowerCase();
  if (status === 409) {
    if (raw.includes('call_on')) return 'weekly_review_err_call_on';
    if (raw.includes('call_quiet')) return 'weekly_review_err_call_quiet';
    if (raw.includes('meeting_slot_gone') || raw.includes('slot_gone')) return 'weekly_review_err_slot_gone';
    if (raw.includes('meeting_not_ready')) return 'weekly_review_err_not_ready';
    if (raw.includes('meeting_not_booked')) return 'weekly_review_err_not_booked';
    return 'weekly_review_err_conflict';
  }
  if (status === 503 || raw.includes('call_unavailable')) {
    return 'weekly_review_err_call_unavailable';
  }
  if (status === 403) return 'permission_denied';
  if (status === 404) return 'weekly_review_err_not_found';
  return 'failed';
}

/** Few enough words to be a slide command: <=4 ASCII words or <=8 non-ASCII characters. */
export function isShortReviewCommand(text: string): boolean {
  const trimmed = (text || '').trim();
  if (!trimmed) return false;
  if (isAsciiText(trimmed)) {
    const words = trimmed.split(/\s+/).filter((w: string) => w.length > 0);
    return words.length <= 4;
  }
  return Array.from(normalizeReviewSpeech(trimmed)).length <= 8;
}

/**
 * Classifies spoken text during a weekly review walkthrough (EN/ZH/JA):
 * `next` | `back` | `again` | `stop` | `question`.
 * Longer phrases that happen to include a command word ("what's first up next week?") are questions.
 */
export function classifyWeeklyReviewCommand(said: string): ReviewCallCommand {
  const text = (said || '').trim();
  if (!text) return { kind: 'question', question: '' };
  if (!isShortReviewCommand(text)) return { kind: 'question', question: text };
  if (reviewSpeechMatchesAny(text, WEEKLY_REVIEW_STOP_WORDS)) return { kind: 'stop', question: '' };
  if (reviewSpeechMatchesAny(text, WEEKLY_REVIEW_AGAIN_WORDS)) return { kind: 'again', question: '' };
  if (reviewSpeechMatchesAny(text, WEEKLY_REVIEW_BACK_WORDS)) return { kind: 'back', question: '' };
  if (reviewSpeechMatchesAny(text, WEEKLY_REVIEW_NEXT_WORDS)) return { kind: 'next', question: '' };
  return { kind: 'question', question: text };
}

/** Returns what Persona speaks for a review slide: its `script`, else `title` + `lead`. */
export function weeklyReviewPageScript(page: ReviewSlidePage): string {
  if (page.script.trim().length > 0) return page.script.trim();
  const parts: string[] = [];
  if (page.title.trim()) parts.push(page.title.trim());
  if (page.lead.trim()) parts.push(page.lead.trim());
  return parts.join('. ');
}

export interface WalkthroughCommandResult {
  readonly nextIndex: number;
  readonly action: 'advance' | 'rewind' | 'repeat' | 'stop' | 'detour';
  readonly question: string;
}

export function applyWeeklyReviewWalkthroughCommand(
  currentIndex: number,
  pageCount: number,
  said: string
): WalkthroughCommandResult {
  const cmd = classifyWeeklyReviewCommand(said);
  const lastIdx = Math.max(0, pageCount - 1);
  if (cmd.kind === 'stop') {
    return { nextIndex: currentIndex, action: 'stop', question: '' };
  }
  if (cmd.kind === 'again') {
    return { nextIndex: currentIndex, action: 'repeat', question: '' };
  }
  if (cmd.kind === 'back') {
    return { nextIndex: Math.max(0, currentIndex - 1), action: 'rewind', question: '' };
  }
  if (cmd.kind === 'next') {
    if (currentIndex >= lastIdx) {
      return { nextIndex: lastIdx, action: 'stop', question: '' };
    }
    return { nextIndex: currentIndex + 1, action: 'advance', question: '' };
  }
  return { nextIndex: currentIndex, action: 'detour', question: cmd.question };
}
