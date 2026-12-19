/**
 * Pure TypeScript protocol helpers for Delegation (`delegating`, `delegate`, `answered_by`, `reanswer`),
 * `ownerApprovalPhrase` exact owner reply, and `"Deny and Explain…"`.
 */

export const DELEGATED_QUESTIONS_SEPARATOR = '；';
export const DELEGATED_PICKS_SEPARATOR = ', ';
export const DELEGATED_HISTORY_LIMIT = 500;
export const DELEGATED_KEPT_MAX = 50;

export type DelegateLineField = 'what' | 'why_now' | 'recommend' | 'cost' | 'reason' | 'deadline';

export interface DelegateContext {
  readonly what: string;
  readonly why_now: string;
  readonly recommend: string;
  readonly cost: string;
  readonly reason: string;
  readonly deadline: string;
}

export interface DelegateLine {
  readonly field: DelegateLineField;
  readonly labelKey: string;
  readonly text: string;
}

export interface DelegatedQuestionOption {
  readonly preview?: string;
  readonly label: string;
  readonly description: string;
}

export interface DelegatedQuestion {
  readonly question: string;
  readonly header: string;
  readonly multiSelect: boolean;
  readonly options: readonly DelegatedQuestionOption[];
}

export interface InteractionResolutionInfo {
  readonly answered_by: string;
  readonly reason: string;
  readonly answers: Record<string, string>;
}

export interface DelegatedAnswer {
  readonly id: string;
  readonly interactionId: string;
  readonly group: string;
  readonly machineId: string;
  readonly sessionId: string;
  readonly manager: string;
  readonly questions: readonly DelegatedQuestion[];
  readonly answers: Record<string, string>;
  readonly reason: string;
  readonly at: number;
  readonly reanswerable: boolean;
  readonly rawInteraction: Record<string, Object>;
}

export interface InteractionReansweredPayload {
  readonly id: string;
  readonly answers: Record<string, string>;
}

const DELEGATE_FIELDS: readonly DelegateLineField[] = ['what', 'why_now', 'recommend', 'cost', 'reason', 'deadline'];

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function trimmedText(rec: Record<string, Object>, key: string): string {
  const val = rec[key];
  return typeof val === 'string' ? val.trim() : '';
}

function rawBool(rec: Record<string, Object>, key: string): boolean {
  return rec[key] === true;
}

function rawRows(rec: Record<string, Object>, key: string): Record<string, Object>[] {
  const val = rec[key];
  if (!Array.isArray(val)) return [];
  const out: Record<string, Object>[] = [];
  for (const item of val as Object[]) {
    if (item && typeof item === 'object' && !Array.isArray(item)) out.push(item as Record<string, Object>);
  }
  return out;
}

function unwrapInteraction(raw: Record<string, Object>): Record<string, Object> {
  const nested = asRecord(raw['interaction']);
  return Object.keys(nested).length > 0 ? nested : raw;
}

function delegateLabelKey(field: DelegateLineField): string {
  switch (field) {
    case 'what': return 'delegate_field_what';
    case 'why_now': return 'delegate_field_why_now';
    case 'recommend': return 'delegate_field_recommend';
    case 'cost': return 'delegate_field_cost';
    case 'reason': return 'delegate_field_reason';
    case 'deadline': return 'delegate_field_deadline';
  }
}

function isMeaningfulDateMs(ms: number): boolean {
  return Number.isFinite(ms) && ms > 946684800000; // > 2000-01-01
}

export function formatDelegateDeadline(iso: string): string {
  const clean = iso.trim();
  if (!clean) return '';
  const ms = Date.parse(clean);
  if (!isMeaningfulDateMs(ms)) return '';
  try {
    return new Date(ms).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  } catch (_) {
    return clean;
  }
}

export function isDelegatingInteraction(raw: Record<string, Object>): boolean {
  const ix = unwrapInteraction(raw);
  return trimmedText(ix, 'kind') === 'question' && rawBool(ix, 'delegating');
}

export function parseDelegateContext(raw: Record<string, Object>): DelegateContext | undefined {
  const ix = unwrapInteraction(raw);
  const d = asRecord(ix['delegate']);
  if (Object.keys(d).length === 0) return undefined;
  const ctx: DelegateContext = {
    what: trimmedText(d, 'what'),
    why_now: trimmedText(d, 'why_now'),
    recommend: trimmedText(d, 'recommend'),
    cost: trimmedText(d, 'cost'),
    reason: trimmedText(d, 'reason'),
    deadline: trimmedText(d, 'deadline')
  };
  if (!ctx.what && !ctx.why_now && !ctx.recommend && !ctx.cost && !ctx.reason && !ctx.deadline) {
    return undefined;
  }
  return ctx;
}

export function parseDelegatedQuestions(raw: Record<string, Object>): DelegatedQuestion[] {
  const ix = unwrapInteraction(raw);
  const questions: DelegatedQuestion[] = [];
  for (const row of rawRows(ix, 'questions')) {
    // The question is the exact answer key, including any surrounding spaces.
    const question = typeof row['question'] === 'string' ? (row['question'] as string) : '';
    if (!question.trim()) continue;
    const options: DelegatedQuestionOption[] = [];
    for (const opt of rawRows(row, 'options')) {
      const label = typeof opt['label'] === 'string' ? (opt['label'] as string) : '';
      if (!label) continue;
      const desc = typeof opt['description'] === 'string' ? (opt['description'] as string) : '';
      const preview = typeof opt['preview'] === 'string' ? (opt['preview'] as string) : '';
      options.push(preview.trim() ? { label, description: desc, preview } : { label, description: desc });
    }
    questions.push({
      question,
      header: trimmedText(row, 'header'),
      multiSelect: rawBool(row, 'multi_select'),
      options
    });
  }
  return questions;
}

export function delegateContextLines(
  d: DelegateContext | undefined,
  formatDeadline: (iso: string) => string = formatDelegateDeadline
): DelegateLine[] {
  if (!d) return [];
  const lines: DelegateLine[] = [];
  for (const field of DELEGATE_FIELDS) {
    const raw = field === 'deadline' ? formatDeadline(d.deadline) : d[field].trim();
    if (!raw) continue;
    lines.push({
      field,
      labelKey: delegateLabelKey(field),
      text: raw
    });
  }
  return lines;
}

export function labelsOfAnswerOnQuestion(answer: string, q: DelegatedQuestion): string[] | undefined {
  const a = answer.trim();
  if (!a) return [];
  const labels = q.options.map((o) => o.label);
  if (labels.includes(a)) return [a];
  if (!q.multiSelect) return undefined;
  const parts = a.split(DELEGATED_PICKS_SEPARATOR).map((p) => p.trim()).filter((p) => p.length > 0);
  if (parts.length > 0 && parts.every((p) => labels.includes(p))) return parts;
  return undefined;
}

export function recommendedLabelsForQuestions(
  questions: readonly DelegatedQuestion[],
  recommend: string | undefined
): string[][] {
  const r = (recommend ?? '').trim();
  if (questions.length === 0) return [];
  const parts = questions.length > 1 ? r.split(DELEGATED_QUESTIONS_SEPARATOR) : [r];
  const fits = parts.length === questions.length;
  return questions.map((q, i) => (fits ? (labelsOfAnswerOnQuestion(parts[i], q) ?? []) : []));
}

export function delegateContextDisplay(
  raw: Record<string, Object>,
  formatDeadline: (iso: string) => string = formatDelegateDeadline
): { readonly lines: DelegateLine[]; readonly picks: string[][] } {
  const questions = parseDelegatedQuestions(raw);
  const delegate = parseDelegateContext(raw);
  const picks = recommendedLabelsForQuestions(questions, delegate?.recommend);
  const onOptions = picks.length > 0 && picks.every((p) => p.length > 0);
  const lines = delegateContextLines(delegate, formatDeadline).filter(
    (line) => !(line.field === 'recommend' && onOptions)
  );
  return { lines, picks };
}

export function delegatedAnnounces(
  incoming: Record<string, Object>,
  previous?: Record<string, Object>
): boolean {
  if (isDelegatingInteraction(incoming)) return false;
  if (!previous) return true;
  if (isDelegatingInteraction(previous)) return true;
  const a = trimmedText(unwrapInteraction(incoming), 'created_at');
  const b = trimmedText(unwrapInteraction(previous), 'created_at');
  if (a && b) {
    const ta = Date.parse(a);
    const tb = Date.parse(b);
    if (Number.isFinite(ta) && Number.isFinite(tb)) return ta > tb;
    return a > b;
  }
  return false;
}

export function answersInObject(value: Object | undefined): Record<string, string> {
  const rec = asRecord(value);
  const out: Record<string, string> = {};
  for (const key of Object.keys(rec)) {
    const val = rec[key];
    if (typeof val === 'string') out[key] = val;
  }
  return out;
}

export function parseResolutionInfo(raw: Record<string, Object>): InteractionResolutionInfo {
  const res = asRecord(raw['resolution']);
  const source = Object.keys(res).length > 0 ? res : raw;
  return {
    answered_by: trimmedText(source, 'answered_by'),
    reason: typeof source['reason'] === 'string' ? (source['reason'] as string) : '',
    answers: answersInObject(source['answers'])
  };
}

export function parseDelegatedHistory(
  records: readonly Record<string, Object>[],
  group: string = '',
  fallbackManager: string = ''
): DelegatedAnswer[] {
  const out: DelegatedAnswer[] = [];
  for (const rec of records) {
    const status = trimmedText(rec, 'status');
    const ix = unwrapInteraction(rec);
    if (status !== 'resolved' || trimmedText(ix, 'kind') !== 'question') continue;
    const res = parseResolutionInfo(rec);
    if (res.answered_by !== 'assistant') continue;
    const id = trimmedText(ix, 'id');
    if (!id) continue;
    const questions = parseDelegatedQuestions(ix);
    const hasReanswerableFlag = typeof rec['reanswerable'] === 'boolean';
    const reanswerable = hasReanswerableFlag ? (rec['reanswerable'] === true) : questions.length > 0;
    const rawAt = Date.parse(trimmedText(rec, 'resolved_at'));
    const at = isMeaningfulDateMs(rawAt) ? rawAt : 0;
    const manager = trimmedText(ix, 'manager') || trimmedText(rec, 'manager') || fallbackManager;
    const uid = group ? `${group}|${id}` : id;
    out.push({
      id: uid,
      interactionId: id,
      group,
      machineId: trimmedText(ix, 'machine_id') || trimmedText(rec, 'machine_id'),
      sessionId: trimmedText(ix, 'session_id') || trimmedText(rec, 'session_id'),
      manager,
      questions,
      answers: res.answers,
      reason: res.reason,
      at,
      reanswerable,
      rawInteraction: ix
    });
  }
  out.sort((a, b) => b.at - a.at);
  return out;
}

export function initialReanswerPicks(
  questions: readonly DelegatedQuestion[],
  answers: Record<string, string>
): { readonly picked: Record<number, string[]>; readonly custom: Record<number, string> } {
  const picked: Record<number, string[]> = {};
  const custom: Record<number, string> = {};
  for (let i = 0; i < questions.length; i++) {
    const q = questions[i];
    const a = (answers[q.question] ?? '').trim();
    const labels = labelsOfAnswerOnQuestion(a, q);
    picked[i] = labels ?? [];
    if (!labels && a) custom[i] = a;
  }
  return { picked, custom };
}

export function formReanswerAnswers(
  questions: readonly DelegatedQuestion[],
  picked: Record<number, string[]>,
  custom: Record<number, string>
): Record<string, string> {
  const out: Record<string, string> = {};
  for (let i = 0; i < questions.length; i++) {
    const q = questions[i];
    const typed = (custom[i] ?? '').trim();
    out[q.question] = typed || (picked[i] ?? []).join(DELEGATED_PICKS_SEPARATOR);
  }
  return out;
}

export function initialReanswerState(
  answer: DelegatedAnswer,
  reanswered?: Record<string, string>
): { readonly picked: string[][]; readonly custom: string[]; readonly current: Record<string, string> } {
  const current = latestDelegatedAnswers(answer.answers, reanswered);
  const init = initialReanswerPicks(answer.questions, current);
  const picked: string[][] = [];
  const custom: string[] = [];
  for (let i = 0; i < answer.questions.length; i++) {
    picked.push(init.picked[i] ? [...init.picked[i]] : []);
    custom.push(init.custom[i] ?? '');
  }
  return { picked, custom, current };
}

export function changedReanswerForState(
  answer: DelegatedAnswer,
  reanswered: Record<string, string> | undefined,
  picked: readonly (readonly string[])[],
  custom: readonly string[]
): Record<string, string> {
  const current = latestDelegatedAnswers(answer.answers, reanswered);
  const pickedRec: Record<number, string[]> = {};
  const customRec: Record<number, string> = {};
  for (let i = 0; i < answer.questions.length; i++) {
    pickedRec[i] = picked[i] ? [...picked[i]] : [];
    customRec[i] = custom[i] ?? '';
  }
  const after = formReanswerAnswers(answer.questions, pickedRec, customRec);
  return changedReanswerAnswers(current, after, answer.questions);
}

export function sameDelegatedAnswer(
  q: DelegatedQuestion | undefined,
  a: string,
  b: string
): boolean {
  const x = a.trim();
  const y = b.trim();
  if (x === y) return true;
  if (!q || !q.multiSelect) return false;
  const lx = labelsOfAnswerOnQuestion(x, q);
  const ly = labelsOfAnswerOnQuestion(y, q);
  if (!lx || !ly || lx.length === 0 || ly.length === 0) return false;
  return [...lx].sort().join('\n') === [...ly].sort().join('\n');
}

export function changedReanswerAnswers(
  before: Record<string, string>,
  after: Record<string, string>,
  questions: readonly DelegatedQuestion[] = []
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const question of Object.keys(after)) {
    const now = (after[question] ?? '').trim();
    if (!now) continue;
    const match = questions.find((q) => q.question === question);
    if (!sameDelegatedAnswer(match, now, before[question] ?? '')) {
      out[question] = now;
    }
  }
  return out;
}

export function latestDelegatedAnswers(
  original: Record<string, string>,
  changed?: Record<string, string>
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const k of Object.keys(original)) out[k] = original[k];
  if (changed) {
    for (const k of Object.keys(changed)) out[k] = changed[k];
  }
  return out;
}

export function parseInteractionReansweredEvent(
  frame: Record<string, Object>
): InteractionReansweredPayload | undefined {
  if (trimmedText(frame, 'type') !== 'interaction_reanswered') return undefined;
  const id = trimmedText(frame, 'id');
  if (!id) return undefined;
  const res = asRecord(frame['resolution']);
  return {
    id,
    answers: answersInObject(res['answers'])
  };
}

export function reanswerErrorKey(
  status: number,
  code: string,
  userMessage: string = ''
): string {
  if (status === 403) return 'delegate_error_answer_only';
  if (status === 409) return 'delegate_error_not_delegated';
  if (status === 400) return 'delegate_error_no_answer';
  if (status === 502) return userMessage || 'delegate_error_not_sent';
  if (status === 503 && code === 'assistant_offline') return 'delegate_error_assistant_offline';
  if (status === 404 && (!code || code === 'http_error')) return 'delegate_error_unsupported';
  return userMessage || 'delegate_error_failed';
}

/**
 * Proposal-only exact owner reply (`owner_proposal === true` + non-empty `owner_approval_phrases[0]`).
 * Ordinary permission cards never advertise an exact owner reply even if `owner_approval_phrases` is present.
 */
export function extractOwnerApprovalPhrase(raw: Record<string, Object>): string {
  const ix = unwrapInteraction(raw);
  if (trimmedText(ix, 'kind') !== 'permission' || !rawBool(ix, 'owner_proposal')) return '';
  if (trimmedText(ix, 'approval_batch_id')) return '';
  const phrases = ix['owner_approval_phrases'];
  if (!Array.isArray(phrases)) return '';
  for (const entry of phrases as Object[]) {
    if (typeof entry === 'string' && entry.trim().length > 0) return entry;
  }
  return '';
}

export function buildOwnerApprovalReplyBody(
  interactionId: string,
  createdAt: string,
  phrase: string,
  eventId: string
): Record<string, Object> {
  const body: Record<string, Object> = {
    text: phrase,
    client_msg_id: eventId,
    approval_reply_to: interactionId
  };
  if (createdAt) body['approval_reply_created_at'] = createdAt;
  return body;
}

export function buildDenyAndExplainResolution(explanation: string): Record<string, Object> {
  const trimmed = explanation.trim();
  if (!trimmed) return { allow: false };
  return { allow: false, message: trimmed };
}
