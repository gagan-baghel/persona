/**
 * Pure TypeScript protocol contracts, Go-aligned SHA-256 content hashing,
 * tolerant N+1 wire decoding, and anti-rubber-stamp presentation logic for
 * RFC #24087 Cross-Model Review:
 *   - Explicit independent session review (#1808)
 *   - Supervision AutoReview details (#2173)
 *   - One-click Plan & Decision Second Opinion (PR 3)
 *
 * Zero ArkUI imports so Node host tests (`node --test`) and ArkTS UI components
 * share the exact same deterministic implementation.
 */

// ---------------------------------------------------------------------------
// Wire Constants & Routes
// ---------------------------------------------------------------------------

export const SESSION_REVIEW_FEATURE: string = 'session_review';
export const SECOND_OPINION_FEATURE: string = 'module.second-opinion';
export const SESSION_REVIEW_TOOL_NAME: string = 'persona_session_review';
export const CROSS_MODEL_MANAGER_HEADER: string = 'X-Persona-Manager';
export const SECOND_OPINION_TIMEOUT_MS: number = 120000;

export function sessionReviewPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent(machineId) + '/' + encodeURIComponent(sessionId) + '/review';
}

export function secondOpinionStatusPath(): string {
  return '/api/v1/modules/second-opinion/status';
}

export function secondOpinionReviewPath(): string {
  return '/api/v1/modules/second-opinion/review';
}

/**
 * Builds optional `X-Persona-Manager` override headers for second-opinion endpoints.
 * - When `manager` is empty/unspecified, returns `undefined` so `HubTransport` preserves the
 *   currently active profile's `managerId` without silently redirecting to the default manager.
 * - When `manager` explicitly equals `defaultManager`, returns `{ 'X-Persona-Manager': '' }`
 *   so `HubTransport` suppresses any non-default active-profile header and routes to default.
 * - Otherwise returns `{ 'X-Persona-Manager': cleanManager }`.
 */
export function secondOpinionManagerHeaders(
  manager?: string,
  defaultManager?: string
): Record<string, string> | undefined {
  const cleanManager = trimText(manager);
  if (!cleanManager) {
    return undefined;
  }
  const cleanDefault = trimText(defaultManager);
  const headers: Record<string, string> = {};
  if (cleanDefault && cleanManager === cleanDefault) {
    headers[CROSS_MODEL_MANAGER_HEADER] = '';
    return headers;
  }
  headers[CROSS_MODEL_MANAGER_HEADER] = cleanManager;
  return headers;
}

export function supportsSessionReview(features: readonly string[] | undefined | null): boolean {
  return Array.isArray(features) && features.includes(SESSION_REVIEW_FEATURE);
}

export function supportsSecondOpinion(features: readonly string[] | undefined | null): boolean {
  return Array.isArray(features) && features.includes(SECOND_OPINION_FEATURE);
}

// ---------------------------------------------------------------------------
// Internal Safe Record Helpers (Strict ArkTS Compatible)
// ---------------------------------------------------------------------------

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (value === undefined || value === null || typeof value !== 'object' || Array.isArray(value)) {
    return undefined;
  }
  return value as Record<string, Object>;
}

function trimText(value: string | undefined | null): string {
  return typeof value === 'string' ? value.trim() : '';
}

function rawStringField(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? (val as string) : '';
}

function trimmedStringField(obj: Record<string, Object> | undefined, key: string): string {
  return rawStringField(obj, key).trim();
}

function optionalStringField(obj: Record<string, Object> | undefined, key: string): string | undefined {
  if (!obj) return undefined;
  const val = obj[key];
  return typeof val === 'string' && (val as string).length > 0 ? (val as string) : undefined;
}

function optionalIntField(obj: Record<string, Object> | undefined, key: string): number | undefined {
  if (!obj) return undefined;
  const val = obj[key];
  if (typeof val === 'number' && Number.isFinite(val as number)) {
    return Math.trunc(val as number);
  }
  return undefined;
}

function optionalBoolField(obj: Record<string, Object> | undefined, key: string): boolean | undefined {
  if (!obj) return undefined;
  const val = obj[key];
  return typeof val === 'boolean' ? (val as boolean) : undefined;
}

function stringListField(obj: Record<string, Object> | undefined, key: string): string[] {
  if (!obj) return [];
  const raw = obj[key];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (let i = 0; i < (raw as Object[]).length; i++) {
    const item = (raw as Object[])[i];
    if (typeof item === 'string') {
      const clean = (item as string).trim();
      if (clean) out.push(clean);
    }
  }
  return out;
}

// ---------------------------------------------------------------------------
// #1808 Session Review DTOs & Presentation
// ---------------------------------------------------------------------------

export interface SessionReviewReviewer {
  readonly launcher: string;
  readonly label: string;
  readonly agent?: string;
}

export interface SessionReviewRequest {
  readonly provider?: string;
  readonly launcher?: string;
  readonly model?: string;
  readonly effort?: string;
}

export interface SessionReviewStartResponse {
  readonly running: boolean;
  readonly reviewer_session_id: string;
  readonly started_at: string;
}

export interface SessionReviewStateResponse {
  readonly running: boolean;
  readonly has_changes: boolean;
  readonly started_at?: string;
  readonly default_launcher?: string;
  readonly default_model?: string;
  readonly default_effort?: string;
  readonly reviewers: SessionReviewReviewer[];
}

export type SessionReviewStartErrorKind =
  | 'read_only_unsupported'
  | 'review_running'
  | 'no_change'
  | 'session_busy'
  | 'not_supported'
  | 'no_session'
  | 'other';

export interface SessionReviewStartError {
  readonly kind: SessionReviewStartErrorKind;
  readonly code: string;
  readonly message: string;
}

export function buildSessionReviewRequestBody(req?: SessionReviewRequest): Record<string, Object> {
  const body: Record<string, Object> = {};
  if (!req) return body;
  const provider = trimText(req.provider);
  const launcher = trimText(req.launcher);
  const model = trimText(req.model);
  const effort = trimText(req.effort);
  if (provider) body['provider'] = provider;
  if (launcher) body['launcher'] = launcher;
  if (model) body['model'] = model;
  if (effort) body['effort'] = effort;
  return body;
}

export function parseSessionReviewState(raw: Object | undefined | null): SessionReviewStateResponse {
  const obj = asRecord(raw);
  const reviewers: SessionReviewReviewer[] = [];
  const seen = new Set<string>();
  const rawReviewers = obj ? obj['reviewers'] : undefined;
  if (Array.isArray(rawReviewers)) {
    for (let i = 0; i < (rawReviewers as Object[]).length; i++) {
      const item = asRecord((rawReviewers as Object[])[i]);
      if (!item) continue;
      const launcher = trimmedStringField(item, 'launcher');
      if (!launcher || seen.has(launcher)) continue;
      seen.add(launcher);
      const label = trimmedStringField(item, 'label') || launcher;
      const agent = trimmedStringField(item, 'agent') || undefined;
      let reviewer: SessionReviewReviewer;
      if (agent) {
        reviewer = { launcher, label, agent };
      } else {
        reviewer = { launcher, label };
      }
      reviewers.push(reviewer);
    }
  }
  return {
    running: optionalBoolField(obj, 'running') === true,
    has_changes: optionalBoolField(obj, 'has_changes') === true,
    started_at: trimmedStringField(obj, 'started_at') || undefined,
    default_launcher: trimmedStringField(obj, 'default_launcher') || undefined,
    default_model: trimmedStringField(obj, 'default_model') || undefined,
    default_effort: trimmedStringField(obj, 'default_effort') || undefined,
    reviewers
  };
}

export function parseSessionReviewStart(raw: Object | undefined | null): SessionReviewStartResponse {
  const obj = asRecord(raw);
  return {
    running: optionalBoolField(obj, 'running') === true,
    reviewer_session_id: trimmedStringField(obj, 'reviewer_session_id'),
    started_at: trimmedStringField(obj, 'started_at')
  };
}

/**
 * Extracts a human-readable Hub error message from `userMessage` or a JSON `rawBody`
 * (`user_message`, `error`, `message`), returning `''` when neither contains displayable text.
 */
export function extractHubErrorMessage(rawBody?: string, userMessage?: string): string {
  const cleanUser = trimText(userMessage);
  if (cleanUser) return cleanUser;
  if (rawBody && rawBody.trim().startsWith('{')) {
    try {
      const parsed = asRecord(JSON.parse(rawBody) as Object);
      if (parsed) {
        return trimmedStringField(parsed, 'user_message') ||
          trimmedStringField(parsed, 'error') ||
          trimmedStringField(parsed, 'message');
      }
    } catch (_) {
      // Ignore malformed error body.
    }
  }
  return '';
}

export function classifySessionReviewStartError(
  status: number,
  code: string,
  userMessage: string = '',
  rawBody: string = ''
): SessionReviewStartError {
  let bodyCode = trimText(code);
  let bodyMessage = '';
  if (rawBody && rawBody.trim().startsWith('{')) {
    try {
      const parsed = asRecord(JSON.parse(rawBody) as Object);
      if (parsed) {
        const parsedCode = trimmedStringField(parsed, 'code');
        const parsedMsg = trimmedStringField(parsed, 'user_message') ||
          trimmedStringField(parsed, 'error') ||
          trimmedStringField(parsed, 'message');
        if (parsedCode) bodyCode = parsedCode;
        if (parsedMsg) bodyMessage = parsedMsg;
      }
    } catch (_) {
      // Ignore malformed error body and fall back to status/code.
    }
  }
  const effectiveMessage = trimText(userMessage) || bodyMessage;
  if (status === 409 && bodyCode === 'read_only_unsupported') {
    return { kind: 'read_only_unsupported', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'read_only_unsupported') {
    return { kind: 'read_only_unsupported', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'review_running') {
    return { kind: 'review_running', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'no_change') {
    return { kind: 'no_change', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'session_busy') {
    return { kind: 'session_busy', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'not_supported') {
    return { kind: 'not_supported', code: bodyCode, message: effectiveMessage };
  }
  if (bodyCode === 'no_session') {
    return { kind: 'no_session', code: bodyCode, message: effectiveMessage };
  }
  return { kind: 'other', code: bodyCode, message: effectiveMessage };
}

export function sessionReviewTargetKey(scope: string, machineId: string, sessionId: string): string {
  return JSON.stringify([trimText(scope), trimText(machineId), trimText(sessionId)]);
}

/**
 * Whether the heterogeneous "Review with..." picker should be shown.
 * Mirrors Web PR 1 and Apple PR 4-B: shows when multiple reviewers exist OR when
 * the sole available reviewer differs from `default_launcher`.
 */
export function showSessionReviewerPicker(state: SessionReviewStateResponse | undefined | null): boolean {
  if (!state || state.running || !state.has_changes) return false;
  if (state.reviewers.length === 0) return false;
  const defaultInReviewers = state.reviewers.some(
    (option: SessionReviewReviewer) => option.launcher === state.default_launcher
  );
  if (state.reviewers.length === 1 && defaultInReviewers) return false;
  return true;
}

export interface SessionReviewBusyInput {
  readonly starting: boolean;
  readonly sessionStarting: boolean;
  readonly sessionStatusIsStarting: boolean;
  readonly isWorking: boolean;
  readonly isNeedsYou: boolean;
  readonly totalInteractionsCount: number;
  readonly pendingReviewInteractionsCount: number;
  readonly sessionPendingInteractions: number;
}

/**
 * Mirrors Web `SessionReviewMenuItem`: source session is busy when starting, working,
 * or waiting on a non-review interaction card. An idle session with only a pending
 * `persona_session_review` card is NOT busy.
 */
export function isSessionReviewSourceBusy(input: SessionReviewBusyInput): boolean {
  const otherPending = Math.max(0, input.totalInteractionsCount - input.pendingReviewInteractionsCount);
  const unlistedOther = Math.max(0, input.sessionPendingInteractions - input.totalInteractionsCount);
  return input.starting ||
    input.sessionStarting ||
    input.sessionStatusIsStarting ||
    input.isWorking ||
    otherPending > 0 ||
    unlistedOther > 0 ||
    (input.isNeedsYou && input.pendingReviewInteractionsCount === 0);
}

/** Formats `"launcher (model)"` when both are non-empty and distinct; else whichever is set. */
export function formatReviewerLabel(launcher?: string, model?: string): string {
  const l = trimText(launcher);
  const m = trimText(model);
  if (l && m && m !== l) return l + ' (' + m + ')';
  return l || m;
}

export type SessionReviewCardKind = 'code' | 'plan' | 'decision' | string;

export function isAdvisoryReviewKind(reviewKind?: string): boolean {
  const clean = trimText(reviewKind);
  return clean === 'plan' || clean === 'decision';
}

export interface SessionReviewOptionSplit {
  readonly sendIndex: number;
  readonly dismissIndex: number;
}

/** Splits a 2-option review question into `(sendIndex, dismissIndex)` (`action === 'defer'` is dismiss). */
export function splitSessionReviewOptions(actions: readonly string[]): SessionReviewOptionSplit | undefined {
  if (actions.length !== 2) return undefined;
  let sendIndex = actions.findIndex((a: string) => a !== 'defer');
  if (sendIndex < 0) sendIndex = 0;
  let dismissIndex = actions.findIndex((a: string) => a === 'defer');
  if (dismissIndex < 0) {
    dismissIndex = sendIndex === 0 ? 1 : 0;
  }
  if (dismissIndex === sendIndex) return undefined;
  return { sendIndex, dismissIndex };
}

export interface SessionReviewCardInput {
  readonly summary?: string;
  readonly reviewKind?: string;
  readonly reviewCount?: number;
  readonly blockingCount?: number;
  readonly reviewerLauncher?: string;
  readonly reviewerModel?: string;
  readonly kindLabel?: string;
  readonly findingsText?: string;
  readonly blockingText?: string;
  readonly question?: string;
  readonly header?: string;
  readonly fallbackTitle: string;
  readonly fallbackKicker: string;
}

export interface SessionReviewCardView {
  readonly kicker: string;
  readonly title: string;
  readonly reviewerLabel: string;
  readonly reviewKind: string;
  readonly advisoryOnly: boolean;
  readonly hasBlocking: boolean;
}

export function projectSessionReviewCard(input: SessionReviewCardInput): SessionReviewCardView {
  const cleanKind = trimText(input.reviewKind);
  const kindLabel = trimText(input.kindLabel);
  const summary = trimText(input.summary);
  const reviewer = formatReviewerLabel(input.reviewerLauncher, input.reviewerModel);
  let kicker = '';
  if (summary) {
    if (kindLabel && !summary.startsWith(kindLabel)) {
      kicker = kindLabel + ' · ' + summary;
    } else {
      kicker = summary;
    }
  } else {
    const parts: string[] = [];
    if (kindLabel) parts.push(kindLabel);
    if (input.reviewCount !== undefined && trimText(input.findingsText)) {
      parts.push(trimText(input.findingsText));
    }
    if (input.blockingCount !== undefined && input.blockingCount > 0 && trimText(input.blockingText)) {
      parts.push(trimText(input.blockingText));
    }
    if (reviewer) parts.push(reviewer);
    kicker = parts.length > 0 ? parts.join(' · ') : (trimText(input.header) || input.fallbackKicker);
  }
  const firstQuestionLine = (input.question || '').split(/\r?\n/)[0].trim();
  const title = firstQuestionLine || trimText(input.header) || input.fallbackTitle;
  return {
    kicker,
    title,
    reviewerLabel: reviewer,
    reviewKind: cleanKind || 'code',
    advisoryOnly: isAdvisoryReviewKind(cleanKind),
    hasBlocking: input.blockingCount !== undefined && input.blockingCount > 0
  };
}

// ---------------------------------------------------------------------------
// #2173 AutoReview DTOs, Closed 10-Value Outcome Mapping & View Projection
// ---------------------------------------------------------------------------

export const AUTO_REVIEW_KNOWN_OUTCOMES: readonly string[] = [
  'clean',
  'blocking',
  'rework_cap_reached',
  'timed_out',
  'budget_exceeded',
  'permission_blocked',
  'unavailable',
  'skipped',
  'failed',
  'cancelled'
];

export type AutoReviewKnownOutcome =
  | 'clean'
  | 'blocking'
  | 'rework_cap_reached'
  | 'timed_out'
  | 'budget_exceeded'
  | 'permission_blocked'
  | 'unavailable'
  | 'skipped'
  | 'failed'
  | 'cancelled';

export type AutoReviewSemanticTone = 'positive' | 'danger' | 'caution' | 'neutral';

export interface AutoReviewSummary {
  readonly id: string;
  readonly state: string;
  readonly count?: number;
  readonly blocking?: number;
  readonly findings?: string;
  readonly started_at?: string;
  readonly deadline_at?: string;
  readonly ended_at?: string;
  readonly launcher?: string;
  readonly model?: string;
  readonly effort?: string;
  readonly outcome?: string;
  readonly rework_round?: number;
  readonly turns?: number;
  readonly tool_calls?: number;
  readonly dedup_joined?: boolean;
  readonly error?: string;
}

export interface AutoReviewProjection {
  readonly running: boolean;
  readonly outcome: string;
  readonly outcomeLabelKey: string;
  readonly tone: AutoReviewSemanticTone;
  readonly reviewerLabel: string;
  readonly findings: string;
  readonly error: string;
  readonly count?: number;
  readonly blocking?: number;
  readonly reworkRound?: number;
  readonly turns?: number;
  readonly toolCalls?: number;
  readonly dedupJoined: boolean;
  readonly showFindingsCount: boolean;
}

export function isKnownAutoReviewOutcome(value: string): boolean {
  return AUTO_REVIEW_KNOWN_OUTCOMES.includes(value);
}

/**
 * Decodes `supervision.auto_review` with N+1 tolerance. Unknown future `outcome` strings
 * are preserved losslessly without failing decoding.
 */
export function parseAutoReviewSummary(raw: Object | undefined | null): AutoReviewSummary | undefined {
  const obj = asRecord(raw);
  if (!obj) return undefined;
  const id = trimmedStringField(obj, 'id');
  const state = trimmedStringField(obj, 'state');
  const outcome = trimmedStringField(obj, 'outcome') || undefined;
  const findings = optionalStringField(obj, 'findings');
  const error = optionalStringField(obj, 'error');
  const launcher = trimmedStringField(obj, 'launcher') || undefined;
  const model = trimmedStringField(obj, 'model') || undefined;
  const effort = trimmedStringField(obj, 'effort') || undefined;
  const started_at = trimmedStringField(obj, 'started_at') || undefined;
  const deadline_at = trimmedStringField(obj, 'deadline_at') || undefined;
  const ended_at = trimmedStringField(obj, 'ended_at') || undefined;
  const count = optionalIntField(obj, 'count');
  const blocking = optionalIntField(obj, 'blocking');
  const rework_round = optionalIntField(obj, 'rework_round');
  const turns = optionalIntField(obj, 'turns');
  const tool_calls = optionalIntField(obj, 'tool_calls');
  const dedup_joined = optionalBoolField(obj, 'dedup_joined');
  if (!id && !state && !outcome && !findings && !error) return undefined;
  return {
    id,
    state,
    count,
    blocking,
    findings,
    started_at,
    deadline_at,
    ended_at,
    launcher,
    model,
    effort,
    outcome,
    rework_round,
    turns,
    tool_calls,
    dedup_joined,
    error
  };
}

/** Wire-only `supervision.auto_review_running` flag (does not mutate closed `supervision.state`). */
export function parseSupervisionAutoReviewRunning(supervision: Object | undefined | null): boolean {
  const obj = asRecord(supervision);
  return optionalBoolField(obj, 'auto_review_running') === true;
}

export function isAutoReviewRunning(
  review: AutoReviewSummary | undefined | null,
  runningFlag: boolean = false
): boolean {
  return runningFlag || (!!review && review.state === 'running');
}

/** Explicit `outcome` when reported by the Hub; else inferred from legacy `state`. */
export function effectiveAutoReviewOutcome(review: AutoReviewSummary | undefined | null): string {
  if (!review) return '';
  const explicit = trimText(review.outcome);
  if (explicit) return explicit;
  const st = trimText(review.state);
  if (st === 'clean' || st === 'blocking' || st === 'skipped' || st === 'failed' || st === 'cancelled') {
    return st;
  }
  return '';
}

export function autoReviewOutcomeTone(outcome: string): AutoReviewSemanticTone {
  switch (trimText(outcome)) {
    case 'clean':
      return 'positive';
    case 'blocking':
    case 'rework_cap_reached':
      return 'danger';
    case 'timed_out':
    case 'budget_exceeded':
    case 'permission_blocked':
    case 'unavailable':
    case 'failed':
      return 'caution';
    case 'skipped':
    case 'cancelled':
    default:
      return 'neutral';
  }
}

/** Maps all 10 closed `AutoReviewOutcome` values to resource keys; returns `''` for unknown future strings. */
export function autoReviewOutcomeLabelKey(outcome: string): string {
  const clean = trimText(outcome);
  switch (clean) {
    case 'clean': return 'auto_review_outcome_clean';
    case 'blocking': return 'auto_review_outcome_blocking';
    case 'rework_cap_reached': return 'auto_review_outcome_rework_cap_reached';
    case 'timed_out': return 'auto_review_outcome_timed_out';
    case 'budget_exceeded': return 'auto_review_outcome_budget_exceeded';
    case 'permission_blocked': return 'auto_review_outcome_permission_blocked';
    case 'unavailable': return 'auto_review_outcome_unavailable';
    case 'skipped': return 'auto_review_outcome_skipped';
    case 'failed': return 'auto_review_outcome_failed';
    case 'cancelled': return 'auto_review_outcome_cancelled';
    default: return '';
  }
}

export function projectAutoReviewView(
  review: AutoReviewSummary | undefined | null,
  runningFlag: boolean = false
): AutoReviewProjection | undefined {
  const running = isAutoReviewRunning(review, runningFlag);
  if (!review && !running) return undefined;
  const outcome = effectiveAutoReviewOutcome(review);
  const tone: AutoReviewSemanticTone = running ? 'neutral' : autoReviewOutcomeTone(outcome);
  const showFindingsCount = review?.count !== undefined && (
    review.count > 0 ||
    outcome === 'clean' ||
    outcome === 'blocking' ||
    outcome === 'rework_cap_reached'
  );
  return {
    running,
    outcome,
    outcomeLabelKey: running ? 'auto_review_running' : autoReviewOutcomeLabelKey(outcome),
    tone,
    reviewerLabel: review ? formatReviewerLabel(review.launcher, review.model) : '',
    findings: trimText(review?.findings),
    error: trimText(review?.error),
    count: review?.count,
    blocking: review?.blocking,
    reworkRound: review?.rework_round,
    turns: review?.turns,
    toolCalls: review?.tool_calls,
    dedupJoined: review?.dedup_joined === true,
    showFindingsCount
  };
}

// ---------------------------------------------------------------------------
// PR 3 Second Opinion DTOs, Anti-Rubber-Stamp Semantics & Error Classification
// ---------------------------------------------------------------------------

export type SecondOpinionKind = 'plan' | 'decision';

/** Closed two-value outcome to deter rubber-stamp approvals (`approve` and `pass` are forbidden). */
export type SecondOpinionOutcome = 'blocking_found' | 'no_blocking_found';

export type SecondOpinionFindingSeverity = 'blocking' | 'concern' | 'note';

/** Deliberately omits `'positive'` / green: `no_blocking_found` MUST render neutral. */
export type SecondOpinionOutcomeTone = 'danger' | 'neutral';

export type SecondOpinionSeverityTone = 'danger' | 'caution' | 'neutral';

export interface SecondOpinionDraftTask {
  readonly title?: string;
  readonly prompt?: string;
  readonly machine?: string;
  readonly cwd?: string;
  readonly launcher?: string;
  readonly model?: string;
  readonly effort?: string;
  readonly permission?: string;
  readonly readonly?: boolean;
}

export interface SecondOpinionDecisionOption {
  readonly label?: string;
  readonly leads_to?: string;
}

export interface SecondOpinionDecisionInput {
  readonly todo_id: string;
  readonly asked_at?: string;
  readonly title: string;
  readonly question?: string;
  readonly headline?: string;
  readonly detail?: string;
  readonly recommend?: string;
  readonly why_owner?: string;
  readonly cost_of_waiting?: string;
  readonly options?: readonly SecondOpinionDecisionOption[];
}

export interface SecondOpinionFinding {
  readonly severity: SecondOpinionFindingSeverity;
  readonly title: string;
  readonly detail: string;
  readonly evidence_ref: string;
  readonly what_would_change_decision: string;
}

export interface SecondOpinionFileReceipt {
  readonly path: string;
  readonly sha256: string;
  readonly bytes_read: number;
  readonly truncated?: boolean;
}

export interface SecondOpinionQuota {
  readonly direction_id: string;
  readonly used: number;
  readonly limit: number;
  readonly resets_at: string;
}

export interface SecondOpinionStatus {
  readonly configured: boolean;
  readonly provider?: string;
  readonly model?: string;
  readonly daily_limit: number;
  readonly provider_repo_allowlist_count: number;
}

export interface SecondOpinionRequest {
  readonly kind: SecondOpinionKind;
  readonly plan_id?: string;
  readonly todo_id?: string;
  readonly draft_tasks?: readonly SecondOpinionDraftTask[];
  readonly focus?: string;
  readonly force_refresh?: boolean;
  readonly lang?: string;
}

export interface SecondOpinionResult {
  readonly opinion_id: string;
  readonly kind: SecondOpinionKind;
  readonly plan_id?: string;
  readonly todo_id?: string;
  readonly outcome: SecondOpinionOutcome;
  readonly summary: string;
  readonly findings: SecondOpinionFinding[];
  readonly uncovered_scope: string[];
  readonly content_hash: string;
  readonly report_markdown: string;
  readonly provider: string;
  readonly model: string;
  readonly cached: boolean;
  readonly advisory_only: boolean;
  readonly context_files?: SecondOpinionFileReceipt[];
  readonly quota: SecondOpinionQuota;
}

export type SecondOpinionErrorKind =
  | 'not_configured'
  | 'quota_exceeded'
  | 'invalid_request'
  | 'target_not_found'
  | 'reviewer_unavailable'
  | 'network'
  | 'timeout'
  | 'server'
  | 'other';

export interface SecondOpinionError {
  readonly kind: SecondOpinionErrorKind;
  readonly code: string;
  readonly message: string;
  readonly used?: number;
  readonly limit?: number;
}

export function parseSecondOpinionOutcome(raw: string): SecondOpinionOutcome | undefined {
  if (raw === 'blocking_found' || raw === 'no_blocking_found') return raw;
  return undefined;
}

export function parseSecondOpinionKind(raw: string): SecondOpinionKind | undefined {
  if (raw === 'plan' || raw === 'decision') return raw;
  return undefined;
}

export function parseSecondOpinionSeverity(raw: string): SecondOpinionFindingSeverity {
  if (raw === 'blocking' || raw === 'concern' || raw === 'note') return raw;
  return 'note';
}

export function parseSecondOpinionQuota(raw: Object | undefined | null): SecondOpinionQuota {
  const obj = asRecord(raw);
  return {
    direction_id: trimmedStringField(obj, 'direction_id'),
    used: optionalIntField(obj, 'used') ?? 0,
    limit: optionalIntField(obj, 'limit') ?? 0,
    resets_at: trimmedStringField(obj, 'resets_at')
  };
}

export function parseSecondOpinionStatus(raw: Object | undefined | null): SecondOpinionStatus {
  const obj = asRecord(raw);
  return {
    configured: optionalBoolField(obj, 'configured') === true,
    provider: trimmedStringField(obj, 'provider') || undefined,
    model: trimmedStringField(obj, 'model') || undefined,
    daily_limit: optionalIntField(obj, 'daily_limit') ?? 0,
    provider_repo_allowlist_count: optionalIntField(obj, 'provider_repo_allowlist_count') ?? 0
  };
}

export function parseSecondOpinionResult(raw: Object | undefined | null): SecondOpinionResult | undefined {
  const obj = asRecord(raw);
  if (!obj) return undefined;
  const opinion_id = trimmedStringField(obj, 'opinion_id');
  const kind = parseSecondOpinionKind(trimmedStringField(obj, 'kind'));
  const outcome = parseSecondOpinionOutcome(trimmedStringField(obj, 'outcome'));
  if (!opinion_id || !kind || !outcome) return undefined;

  const findings: SecondOpinionFinding[] = [];
  const rawFindings = obj['findings'];
  if (Array.isArray(rawFindings)) {
    for (let i = 0; i < (rawFindings as Object[]).length; i++) {
      const fObj = asRecord((rawFindings as Object[])[i]);
      if (!fObj) continue;
      const finding: SecondOpinionFinding = {
        severity: parseSecondOpinionSeverity(trimmedStringField(fObj, 'severity')),
        title: rawStringField(fObj, 'title'),
        detail: rawStringField(fObj, 'detail'),
        evidence_ref: rawStringField(fObj, 'evidence_ref'),
        what_would_change_decision: rawStringField(fObj, 'what_would_change_decision')
      };
      findings.push(finding);
    }
  }

  let context_files: SecondOpinionFileReceipt[] | undefined = undefined;
  const rawFiles = obj['context_files'];
  if (Array.isArray(rawFiles)) {
    const parsedFiles: SecondOpinionFileReceipt[] = [];
    for (let i = 0; i < (rawFiles as Object[]).length; i++) {
      const fileObj = asRecord((rawFiles as Object[])[i]);
      if (!fileObj) continue;
      const path = trimmedStringField(fileObj, 'path');
      if (!path) continue;
      const truncated = optionalBoolField(fileObj, 'truncated');
      const sha256 = trimmedStringField(fileObj, 'sha256');
      const bytesRead = optionalIntField(fileObj, 'bytes_read') ?? 0;
      let receipt: SecondOpinionFileReceipt;
      if (truncated !== undefined) {
        receipt = {
          path,
          sha256,
          bytes_read: bytesRead,
          truncated
        };
      } else {
        receipt = {
          path,
          sha256,
          bytes_read: bytesRead
        };
      }
      parsedFiles.push(receipt);
    }
    if (parsedFiles.length > 0) context_files = parsedFiles;
  }

  return {
    opinion_id,
    kind,
    plan_id: trimmedStringField(obj, 'plan_id') || undefined,
    todo_id: trimmedStringField(obj, 'todo_id') || undefined,
    outcome,
    summary: rawStringField(obj, 'summary'),
    findings,
    uncovered_scope: stringListField(obj, 'uncovered_scope'),
    content_hash: trimmedStringField(obj, 'content_hash'),
    report_markdown: rawStringField(obj, 'report_markdown'),
    provider: trimmedStringField(obj, 'provider'),
    model: trimmedStringField(obj, 'model'),
    cached: optionalBoolField(obj, 'cached') === true,
    advisory_only: optionalBoolField(obj, 'advisory_only') !== false,
    context_files,
    quota: parseSecondOpinionQuota(obj['quota'])
  };
}

export function buildSecondOpinionRequestBody(req: SecondOpinionRequest): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['kind'] = req.kind;
  if (req.plan_id && req.plan_id.trim()) body['plan_id'] = req.plan_id.trim();
  if (req.todo_id && req.todo_id.trim()) body['todo_id'] = req.todo_id.trim();
  if (req.draft_tasks && req.draft_tasks.length > 0) {
    const normalized = normalizePlanDraftTasks(req.draft_tasks);
    const wireTasks: Record<string, Object>[] = [];
    for (let i = 0; i < normalized.length; i++) {
      const t = normalized[i];
      const rec: Record<string, Object> = {};
      rec['title'] = t.title ?? '';
      rec['prompt'] = t.prompt ?? '';
      rec['machine'] = t.machine ?? '';
      rec['cwd'] = t.cwd ?? '';
      rec['launcher'] = t.launcher ?? '';
      rec['model'] = t.model ?? '';
      rec['effort'] = t.effort ?? '';
      rec['permission'] = t.permission ?? '';
      rec['readonly'] = t.readonly === true;
      wireTasks.push(rec);
    }
    body['draft_tasks'] = wireTasks;
  }
  if (req.focus && req.focus.trim()) body['focus'] = req.focus.trim();
  if (req.force_refresh === true) body['force_refresh'] = true;
  if (req.lang && req.lang.trim()) body['lang'] = req.lang.trim();
  return body;
}

export function secondOpinionOutcomeTone(outcome: SecondOpinionOutcome): SecondOpinionOutcomeTone {
  return outcome === 'blocking_found' ? 'danger' : 'neutral';
}

export function secondOpinionFindingTone(severity: SecondOpinionFindingSeverity): SecondOpinionSeverityTone {
  if (severity === 'blocking') return 'danger';
  if (severity === 'concern') return 'caution';
  return 'neutral';
}

/**
 * Anti-rubber-stamp UX: `no_blocking_found` defaults `uncovered_scope` expanded so the owner
 * explicitly sees what the independent reviewer could not verify before approving.
 */
export function secondOpinionInitialUncoveredExpanded(outcome: SecondOpinionOutcome): boolean {
  return outcome === 'no_blocking_found';
}

export function isSecondOpinionStale(
  opinion: SecondOpinionResult | undefined | null,
  currentHash: string
): boolean {
  if (!opinion || !currentHash) return false;
  return opinion.content_hash !== currentHash;
}

export function classifySecondOpinionError(
  status: number,
  code: string,
  userMessage: string = '',
  rawBody: string = ''
): SecondOpinionError {
  let bodyCode = '';
  let bodyMessage = '';
  let quotaUsed: number | undefined = undefined;
  let quotaLimit: number | undefined = undefined;
  if (rawBody && rawBody.trim().startsWith('{')) {
    try {
      const parsed = asRecord(JSON.parse(rawBody) as Object);
      if (parsed) {
        bodyCode = trimmedStringField(parsed, 'code');
        bodyMessage = trimmedStringField(parsed, 'user_message') ||
          trimmedStringField(parsed, 'error') ||
          trimmedStringField(parsed, 'message');
        const quotaObj = asRecord(parsed['quota']);
        if (quotaObj) {
          quotaUsed = optionalIntField(quotaObj, 'used');
          quotaLimit = optionalIntField(quotaObj, 'limit');
        }
        if (quotaUsed === undefined) quotaUsed = optionalIntField(parsed, 'used');
        if (quotaLimit === undefined) quotaLimit = optionalIntField(parsed, 'limit');
      }
    } catch (_) {
      // Ignore unparseable error bodies.
    }
  }
  const effectiveCode = bodyCode || trimText(code);
  const effectiveMessage = trimText(userMessage) || bodyMessage;

  if (effectiveCode === 'not_configured') {
    return { kind: 'not_configured', code: effectiveCode, message: effectiveMessage };
  }
  if (effectiveCode === 'quota_exceeded' || status === 429) {
    return {
      kind: 'quota_exceeded',
      code: effectiveCode || 'quota_exceeded',
      message: effectiveMessage,
      used: quotaUsed ?? 0,
      limit: quotaLimit ?? 10
    };
  }
  if (effectiveCode === 'invalid_request' || effectiveCode === 'worktree_required' ||
      effectiveCode === 'provider_repo_not_allowed' || effectiveCode === 'context_file_denied') {
    return { kind: 'invalid_request', code: effectiveCode, message: effectiveMessage };
  }
  if (effectiveCode === 'target_not_found' || status === 404) {
    return { kind: 'target_not_found', code: effectiveCode || 'target_not_found', message: effectiveMessage };
  }
  if (effectiveCode === 'reviewer_unavailable' || status === 503) {
    return { kind: 'reviewer_unavailable', code: effectiveCode || 'reviewer_unavailable', message: effectiveMessage };
  }
  if (status === 408 || status === 504 || effectiveCode.includes('timeout') || effectiveCode.includes('timed_out')) {
    return { kind: 'timeout', code: effectiveCode || 'timeout', message: effectiveMessage };
  }
  if (status === 0 || effectiveCode.startsWith('transport_failed') || effectiveCode === 'offline' || effectiveCode === 'network_error') {
    return { kind: 'network', code: effectiveCode || 'network', message: effectiveMessage };
  }
  if (status >= 500) {
    return { kind: 'server', code: effectiveCode || 'server_error', message: effectiveMessage };
  }
  return { kind: 'other', code: effectiveCode, message: effectiveMessage };
}

export function secondOpinionTargetKey(
  kind: SecondOpinionKind,
  planId: string,
  todoId: string,
  askedAt: string,
  manager: string = '',
  scope: string = ''
): string {
  const base = kind === 'plan'
    ? 'plan:' + trimText(planId)
    : 'decision:' + trimText(todoId) + ':' + trimText(askedAt);
  const cleanManager = trimText(manager);
  const cleanScope = trimText(scope);
  if (!cleanManager && !cleanScope) return base;
  return base + '|' + cleanManager + '|' + cleanScope;
}

// ---------------------------------------------------------------------------
// Pure TypeScript Zero-Dependency SHA-256 & Go-Aligned Canonical JSON Hashing
// ---------------------------------------------------------------------------

const SHA256_K: Uint32Array = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2
]);

function utf8Encode(input: string): Uint8Array {
  const bytes: number[] = [];
  for (let i = 0; i < input.length; i++) {
    const c = input.charCodeAt(i);
    if (c < 0x80) {
      bytes.push(c);
    } else if (c < 0x800) {
      bytes.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
    } else if (c >= 0xd800 && c <= 0xdbff) {
      if (i + 1 < input.length) {
        const c2 = input.charCodeAt(i + 1);
        if (c2 >= 0xdc00 && c2 <= 0xdfff) {
          const cp = 0x10000 + (((c - 0xd800) << 10) | (c2 - 0xdc00));
          bytes.push(
            0xf0 | (cp >> 18),
            0x80 | ((cp >> 12) & 0x3f),
            0x80 | ((cp >> 6) & 0x3f),
            0x80 | (cp & 0x3f)
          );
          i++;
          continue;
        }
      }
      // Replace lone high surrogate with U+FFFD to match UTF-8 semantics.
      bytes.push(0xef, 0xbf, 0xbd);
    } else if (c >= 0xdc00 && c <= 0xdfff) {
      // Replace lone low surrogate with U+FFFD to match UTF-8 semantics.
      bytes.push(0xef, 0xbf, 0xbd);
    } else {
      bytes.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
    }
  }
  return new Uint8Array(bytes);
}

function rotr32(x: number, n: number): number {
  return (x >>> n) | (x << (32 - n));
}

/** Deterministic pure-TS FIPS 180-4 SHA-256 returning 64 lowercase hex characters. */
export function sha256Hex(input: string): string {
  const bytes = utf8Encode(input);
  const bitLen = bytes.length * 8;
  const padLen = ((bytes.length + 9 + 63) >> 6) << 6;
  const buf = new Uint8Array(padLen);
  buf.set(bytes);
  buf[bytes.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(padLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(padLen - 4, bitLen >>> 0, false);

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;
  const w = new Uint32Array(64);

  for (let offset = 0; offset < padLen; offset += 64) {
    for (let i = 0; i < 16; i++) {
      w[i] = view.getUint32(offset + i * 4, false);
    }
    for (let i = 16; i < 64; i++) {
      const w15 = w[i - 15];
      const w2 = w[i - 2];
      const s0 = rotr32(w15, 7) ^ rotr32(w15, 18) ^ (w15 >>> 3);
      const s1 = rotr32(w2, 17) ^ rotr32(w2, 19) ^ (w2 >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    let f = h5;
    let g = h6;
    let h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = rotr32(e, 6) ^ rotr32(e, 11) ^ rotr32(e, 25);
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
      const S0 = rotr32(a, 2) ^ rotr32(a, 13) ^ rotr32(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      h = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }

  return [h0, h1, h2, h3, h4, h5, h6, h7]
    .map((v: number) => v.toString(16).padStart(8, '0'))
    .join('');
}

export function sha256Prefixed(input: string): string {
  return 'sha256:' + sha256Hex(input);
}

/**
 * Encodes one JSON string value byte-identically to Go's `json.Encoder` with `SetEscapeHTML(false)`
 * (`server/internal/assistant/secondopinionadapt/hash.go`):
 * - `<`, `>`, `&`, and `/` are emitted raw (never HTML-escaped).
 * - Control bytes `< 0x20` emit `\b`, `\t`, `\n`, `\f`, `\r`, or `\u00xx`.
 * - Per Go stdlib `encoding/json/encode.go:1047-1059`, `U+2028` (LINE SEPARATOR) and `U+2029`
 *   (PARAGRAPH SEPARATOR) are unconditionally escaped as `\u2028` and `\u2029` even when
 *   `SetEscapeHTML(false)` is set, whereas JS `JSON.stringify` emits them raw in ES2019+.
 */
export function canonicalJsonString(value: string): string {
  let out = '"';
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code === 0x22) {
      out += '\\"';
    } else if (code === 0x5c) {
      out += '\\\\';
    } else if (code === 0x08) {
      out += '\\b';
    } else if (code === 0x09) {
      out += '\\t';
    } else if (code === 0x0a) {
      out += '\\n';
    } else if (code === 0x0c) {
      out += '\\f';
    } else if (code === 0x0d) {
      out += '\\r';
    } else if (code < 0x20) {
      out += '\\u' + code.toString(16).padStart(4, '0');
    } else if (code === 0x2028) {
      // Go stdlib encoding/json/encode.go:1047-1059 unconditionally escapes U+2028 even with SetEscapeHTML(false).
      out += '\\u2028';
    } else if (code === 0x2029) {
      // Go stdlib encoding/json/encode.go:1047-1059 unconditionally escapes U+2029 even with SetEscapeHTML(false).
      out += '\\u2029';
    } else if (code >= 0xd800 && code <= 0xdbff) {
      if (i + 1 < value.length) {
        const next = value.charCodeAt(i + 1);
        if (next >= 0xdc00 && next <= 0xdfff) {
          out += value.slice(i, i + 2);
          i++;
          continue;
        }
      }
      out += '\\ufffd';
    } else if (code >= 0xdc00 && code <= 0xdfff) {
      out += '\\ufffd';
    } else {
      out += value[i];
    }
  }
  out += '"';
  return out;
}

/**
 * Exact match for Go stdlib `unicode.IsSpace` (25 BMP code points).
 * Unlike JS `String.prototype.trim()`, Go trims `U+0085` (NEL) and preserves `U+FEFF` (BOM).
 */
export function isGoSpaceCode(code: number): boolean {
  return (code >= 0x0009 && code <= 0x000d) ||
    code === 0x0020 ||
    code === 0x0085 ||
    code === 0x00a0 ||
    code === 0x1680 ||
    (code >= 0x2000 && code <= 0x200a) ||
    code === 0x2028 ||
    code === 0x2029 ||
    code === 0x202f ||
    code === 0x205f ||
    code === 0x3000;
}

/** Trims leading and trailing whitespace using Go `strings.TrimSpace` / `unicode.IsSpace` semantics. */
export function goTrimSpace(value?: string): string {
  if (!value) return '';
  let start = 0;
  let end = value.length;
  while (start < end && isGoSpaceCode(value.charCodeAt(start))) {
    start++;
  }
  while (end > start && isGoSpaceCode(value.charCodeAt(end - 1))) {
    end--;
  }
  return start === 0 && end === value.length ? value : value.slice(start, end);
}

/** Normalizes editable draft task fields to match Go `secondopinionadapt.PlanContentHash`. */
export function normalizePlanDraftTasks(tasks: readonly SecondOpinionDraftTask[]): SecondOpinionDraftTask[] {
  const out: SecondOpinionDraftTask[] = [];
  for (let i = 0; i < tasks.length; i++) {
    const task = tasks[i];
    const rawPerm = goTrimSpace(task.permission);
    const normalized: SecondOpinionDraftTask = {
      title: goTrimSpace(task.title),
      prompt: goTrimSpace(task.prompt),
      machine: goTrimSpace(task.machine),
      cwd: goTrimSpace(task.cwd),
      launcher: goTrimSpace(task.launcher),
      model: goTrimSpace(task.model),
      effort: goTrimSpace(task.effort),
      permission: rawPerm === 'default' ? '' : rawPerm,
      readonly: task.readonly === true
    };
    out.push(normalized);
  }
  return out;
}

/**
 * Canonical JSON string for a task plan matching Go `canonicalPlanHashPayload` field order verbatim:
 * `{"kind":"plan","plan_id":"...","tasks":[{"title":"","prompt":"","machine":"","cwd":"","launcher":"","model":"","effort":"","permission":"","readonly":false}]}`
 */
export function canonicalPlanJSON(planId: string, tasks: readonly SecondOpinionDraftTask[]): string {
  const normalized = normalizePlanDraftTasks(tasks);
  let out = '{"kind":' + canonicalJsonString('plan') + ',"plan_id":' + canonicalJsonString(planId) + ',"tasks":[';
  for (let i = 0; i < normalized.length; i++) {
    if (i > 0) out += ',';
    const t = normalized[i];
    out += '{"title":' + canonicalJsonString(t.title ?? '');
    out += ',"prompt":' + canonicalJsonString(t.prompt ?? '');
    out += ',"machine":' + canonicalJsonString(t.machine ?? '');
    out += ',"cwd":' + canonicalJsonString(t.cwd ?? '');
    out += ',"launcher":' + canonicalJsonString(t.launcher ?? '');
    out += ',"model":' + canonicalJsonString(t.model ?? '');
    out += ',"effort":' + canonicalJsonString(t.effort ?? '');
    out += ',"permission":' + canonicalJsonString(t.permission ?? '');
    out += ',"readonly":' + (t.readonly === true ? 'true' : 'false') + '}';
  }
  out += ']}';
  return out;
}

/** Deterministic `sha256:<64hex>` content hash matching Go `secondopinionadapt.PlanContentHash` byte-for-byte. */
export function planContentHash(planId: string, tasks: readonly SecondOpinionDraftTask[]): string {
  return sha256Prefixed(canonicalPlanJSON(planId, tasks));
}

function daysInMonth(month: number, year: number): number {
  if (month === 2) {
    return (year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)) ? 29 : 28;
  }
  if (month === 4 || month === 6 || month === 9 || month === 11) return 30;
  return 31;
}

/** Howard Hinnant's proleptic Gregorian `days_from_civil`. */
function daysFromCivil(year: number, month: number, day: number): number {
  const y = month <= 2 ? year - 1 : year;
  const era = Math.trunc((y >= 0 ? y : y - 399) / 400);
  const yoe = y - era * 400;
  const doy = Math.trunc((153 * (month > 2 ? month - 3 : month + 9) + 2) / 5) + day - 1;
  const doe = yoe * 365 + Math.trunc(yoe / 4) - Math.trunc(yoe / 100) + doy;
  return era * 146097 + doe - 719468;
}

interface CivilDate {
  readonly year: number;
  readonly month: number;
  readonly day: number;
}

/** Howard Hinnant's proleptic Gregorian `civil_from_days`. */
function civilFromDays(z: number): CivilDate {
  const shifted = z + 719468;
  const era = Math.trunc((shifted >= 0 ? shifted : shifted - 146096) / 146097);
  const doe = shifted - era * 146097;
  const yoe = Math.trunc((doe - Math.trunc(doe / 1460) + Math.trunc(doe / 36524) - Math.trunc(doe / 146096)) / 365);
  const y = yoe + era * 400;
  const doy = doe - (365 * yoe + Math.trunc(yoe / 4) - Math.trunc(yoe / 100));
  const mp = Math.trunc((5 * doy + 2) / 153);
  const day = doy - Math.trunc((153 * mp + 2) / 5) + 1;
  const month = mp < 10 ? mp + 3 : mp - 9;
  const year = y + (month <= 2 ? 1 : 0);
  return { year, month, day };
}

function parseRFC3339WholeSeconds(s: string): number | undefined {
  const match = /^(\d{4})-(\d{2})-(\d{2})[Tt ](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(?:([Zz])|([+-])(\d{2}):(\d{2}))$/.exec(s);
  if (!match) return undefined;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6]);
  if (month < 1 || month > 12 || day < 1 || day > daysInMonth(month, year)) return undefined;
  if (hour >= 24 || minute >= 60 || second >= 60) return undefined;

  let offsetSeconds = 0;
  if (!match[8]) {
    const sign = match[9] === '-' ? -1 : 1;
    const oh = Number(match[10]);
    const om = Number(match[11]);
    if (oh >= 24 || om >= 60) return undefined;
    offsetSeconds = sign * (oh * 3600 + om * 60);
  }
  const days = daysFromCivil(year, month, day);
  return days * 86400 + hour * 3600 + minute * 60 + second - offsetSeconds;
}

function formatCanonicalUTC(epochSeconds: number): string {
  let dayCount = Math.trunc(epochSeconds / 86400);
  let rem = epochSeconds - dayCount * 86400;
  if (rem < 0) {
    rem += 86400;
    dayCount -= 1;
  }
  const civil = civilFromDays(dayCount);
  if (civil.year <= 1) return '';
  const hour = Math.trunc(rem / 3600);
  const minute = Math.trunc((rem % 3600) / 60);
  const second = rem % 60;
  return String(civil.year).padStart(4, '0') + '-' +
    String(civil.month).padStart(2, '0') + '-' +
    String(civil.day).padStart(2, '0') + 'T' +
    String(hour).padStart(2, '0') + ':' +
    String(minute).padStart(2, '0') + ':' +
    String(second).padStart(2, '0') + 'Z';
}

/**
 * Normalizes an RFC 3339 `asked_at` string to whole-second UTC RFC 3339 (truncating fractional
 * seconds toward zero). Go zero time (`year <= 1`) and empty strings normalize to `""`.
 */
export function canonicalAskedAt(raw?: string): string {
  const s = goTrimSpace(raw);
  if (!s) return '';
  const wholeSeconds = parseRFC3339WholeSeconds(s);
  if (wholeSeconds !== undefined) {
    return formatCanonicalUTC(wholeSeconds);
  }
  const parsedMs = Date.parse(s);
  if (Number.isFinite(parsedMs)) {
    return formatCanonicalUTC(Math.floor(parsedMs / 1000));
  }
  return s;
}

/**
 * Canonical JSON string for an owner decision matching Go `canonicalDecisionHashPayload` verbatim:
 * `{"kind":"decision","todo_id":"","asked_at":"","title":"","question":"","headline":"","detail":"","recommend":"","why_owner":"","cost_of_waiting":"","options":[{"label":"","leads_to":""}]}`
 */
export function canonicalDecisionJSON(input: SecondOpinionDecisionInput): string {
  let out = '{"kind":' + canonicalJsonString('decision');
  out += ',"todo_id":' + canonicalJsonString(input.todo_id);
  out += ',"asked_at":' + canonicalJsonString(canonicalAskedAt(input.asked_at));
  out += ',"title":' + canonicalJsonString(goTrimSpace(input.title));
  out += ',"question":' + canonicalJsonString(goTrimSpace(input.question));
  out += ',"headline":' + canonicalJsonString(goTrimSpace(input.headline));
  out += ',"detail":' + canonicalJsonString(goTrimSpace(input.detail));
  out += ',"recommend":' + canonicalJsonString(goTrimSpace(input.recommend));
  out += ',"why_owner":' + canonicalJsonString(goTrimSpace(input.why_owner));
  out += ',"cost_of_waiting":' + canonicalJsonString(goTrimSpace(input.cost_of_waiting));
  out += ',"options":[';
  const options = input.options ?? [];
  for (let i = 0; i < options.length; i++) {
    if (i > 0) out += ',';
    const opt = options[i];
    out += '{"label":' + canonicalJsonString(goTrimSpace(opt.label)) +
      ',"leads_to":' + canonicalJsonString(goTrimSpace(opt.leads_to)) + '}';
  }
  out += ']}';
  return out;
}

/** Deterministic `sha256:<64hex>` content hash matching Go `secondopinionadapt.DecisionContentHash` byte-for-byte. */
export function decisionContentHash(input: SecondOpinionDecisionInput): string {
  return sha256Prefixed(canonicalDecisionJSON(input));
}

/** Convenience builder extracting a `SecondOpinionDecisionInput` from raw Todo fields and `todo.ask`. */
export function decisionInputFromRawAsk(
  todoId: string,
  title: string,
  rawAsk: Record<string, Object> | undefined | null,
  fallbackAskedAt: string = ''
): SecondOpinionDecisionInput {
  const ask = asRecord(rawAsk);
  const options: SecondOpinionDecisionOption[] = [];
  const rawOptions = ask ? ask['options'] : undefined;
  if (Array.isArray(rawOptions)) {
    for (let i = 0; i < (rawOptions as Object[]).length; i++) {
      const opt = asRecord((rawOptions as Object[])[i]);
      if (!opt) continue;
      const option: SecondOpinionDecisionOption = {
        label: rawStringField(opt, 'label'),
        leads_to: rawStringField(opt, 'leads_to')
      };
      options.push(option);
    }
  }
  return {
    todo_id: todoId,
    asked_at: rawStringField(ask, 'asked_at') || fallbackAskedAt,
    title,
    question: rawStringField(ask, 'question'),
    headline: rawStringField(ask, 'headline'),
    detail: rawStringField(ask, 'detail'),
    recommend: rawStringField(ask, 'recommend'),
    why_owner: rawStringField(ask, 'why_owner'),
    cost_of_waiting: rawStringField(ask, 'cost_of_waiting'),
    options
  };
}

/** Convenience extractor mapping raw plan task JSON records to `SecondOpinionDraftTask[]`. */
export function draftTasksFromRawPlanTasks(rawTasks: readonly Record<string, Object>[]): SecondOpinionDraftTask[] {
  const out: SecondOpinionDraftTask[] = [];
  for (let i = 0; i < rawTasks.length; i++) {
    const task = asRecord(rawTasks[i]);
    if (!task) continue;
    const draft: SecondOpinionDraftTask = {
      title: rawStringField(task, 'title'),
      prompt: rawStringField(task, 'prompt'),
      machine: rawStringField(task, 'machine'),
      cwd: rawStringField(task, 'cwd'),
      launcher: rawStringField(task, 'launcher'),
      model: rawStringField(task, 'model'),
      effort: rawStringField(task, 'effort'),
      permission: rawStringField(task, 'permission'),
      readonly: optionalBoolField(task, 'readonly') === true
    };
    out.push(draft);
  }
  return out;
}

/**
 * Resolves the live content hash used for Second Opinion staleness detection.
 *
 * When a caller has no `currentHash` and no real `todo.ask` payload (for example, an
 * assistant review card whose parent todo is not loaded), returns `""` so staleness
 * detection never hashes unrelated card fields into a false stale banner.
 */
export function resolveSecondOpinionContentHash(
  kind: SecondOpinionKind,
  currentHash: string,
  planId: string,
  planTasks: SecondOpinionDraftTask[],
  todoId: string,
  decisionTitle: string,
  decisionAsk: Record<string, Object>,
  askedAt: string
): string {
  if (currentHash) return currentHash;
  if (kind === 'plan' && planId.trim()) {
    return planContentHash(planId, planTasks);
  }
  if (kind === 'decision' && todoId.trim() && Object.keys(decisionAsk).length > 0) {
    return decisionContentHash(decisionInputFromRawAsk(todoId, decisionTitle, decisionAsk, askedAt));
  }
  return '';
}

/**
 * Estimates extra row heights appended by Session Review entries inside the keyboard-up
 * actions chooser popup so `composerPopupLayout` allocates enough height without clipping.
 */
export function sessionActionsExtraRowHeights(
  eligible: boolean,
  hasSubtitle: boolean,
  showPicker: boolean,
  reviewerCount: number,
  rowHeightVp: number,
  subRowHeightVp: number
): number[] {
  if (!eligible) return [];
  const heights: number[] = [hasSubtitle ? Math.round(rowHeightVp * 1.45) : rowHeightVp];
  if (showPicker) {
    heights.push(rowHeightVp);
    const count = reviewerCount > 0 ? reviewerCount : 0;
    for (let i = 0; i < count; i++) {
      heights.push(subRowHeightVp);
    }
  }
  return heights;
}
