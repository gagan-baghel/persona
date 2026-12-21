/**
 * Batch "Accept all N" plain verification helper aligned with:
 * - `web/src/lib/accept-verifications.ts`
 * - `server/internal/assistant/todo_accept_verifications.go`
 *
 * Pure TypeScript with zero ArkUI dependencies.
 */

export const ACCEPT_ALL_MIN: number = 2;
export const ACCEPT_ALL_MAX: number = 50;
// Wave 1 (#34278): canonical Core twin; HubRepository retries the legacy /todos route on an N-1 Hub.
export const ACCEPT_VERIFICATIONS_PATH: string = '/api/v1/tasks/accept-verifications';

export type AcceptVerificationResultKind = 'accepted' | 'handled' | 'skipped' | 'failed';

export interface AcceptVerificationItem {
  readonly todo_id: string;
  readonly asked_at?: string;
}

export interface AcceptVerificationResult {
  readonly todo_id: string;
  readonly result: AcceptVerificationResultKind;
  readonly code?: string;
  readonly error?: string;
}

export interface AcceptVerificationsReply {
  readonly results: AcceptVerificationResult[];
  readonly accepted: number;
  readonly handled: number;
  readonly skipped: number;
  readonly failed: number;
}

export interface VerificationCandidate {
  readonly todo: Record<string, Object>;
  readonly asks?: number;
}

export interface AcceptAllFeedbackSummary {
  readonly kind: 'success' | 'partial' | 'error';
  readonly messageKey: string;
  readonly acceptedCount: number;
  readonly leftCount: number;
  readonly detailCode: string;
}

function asObj(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function text(obj: Record<string, Object>, key: string): string {
  const val = obj[key];
  return typeof val === 'string' ? val : '';
}

function num(obj: Record<string, Object>, key: string): number {
  const val = obj[key];
  return typeof val === 'number' && Number.isFinite(val) ? Math.max(0, Math.floor(val)) : 0;
}

export type AcceptanceRecheckReason = 'repository' | 'links' | 'completion' | 'delivery';

export interface AcceptanceRecheckView {
  readonly reason: AcceptanceRecheckReason;
  readonly requestedAt: string;
  readonly queued: boolean;
}

export function parseAcceptanceRecheck(todo: Record<string, Object> | undefined): AcceptanceRecheckView | undefined {
  if (!todo) return undefined;
  const sup = asObj(todo['supervision']);
  const raw = sup['acceptance_recheck'];
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const obj = raw as Record<string, Object>;
  const rawReason = text(obj, 'reason').trim();
  const reason: AcceptanceRecheckReason =
    rawReason === 'repository' || rawReason === 'links' || rawReason === 'completion' ? rawReason : 'delivery';
  const requestedAt = text(obj, 'requested_at').trim();
  const queued = obj['queued'] === true;
  return { reason, requestedAt, queued };
}

export function acceptanceRecheckReasonKey(reason: AcceptanceRecheckReason): string {
  switch (reason) {
    case 'repository': return 'brief_row_recheck_reason_repository';
    case 'links': return 'brief_row_recheck_reason_links';
    case 'completion': return 'brief_row_recheck_reason_completion';
    default: return 'brief_row_recheck_reason_delivery';
  }
}

export function acceptanceRecheckDetailKey(queued: boolean): string {
  return queued ? 'brief_row_recheck_queued' : 'brief_row_recheck_retrying';
}

/**
 * Returns the verification payload item for a plain `user_check` to-do row, or
 * `undefined` if the row has closed, has active agent asks, is not `user_check`,
 * is waiting for supervisor acceptance recheck, or carries a non-verification ask (`decide` / `cannot`).
 */
export function verificationItem(
  todo: Record<string, Object>,
  asks: number = 0
): AcceptVerificationItem | undefined {
  const id = text(todo, 'id').trim();
  if (!id) return undefined;
  if (text(todo, 'done_at').trim()) return undefined;
  if (asks > 0) return undefined;
  if (parseAcceptanceRecheck(todo)) return undefined;

  const sup = asObj(todo['supervision']);
  const reviewState = text(sup, 'state').trim();
  if (reviewState !== 'user_check') return undefined;

  const ask = asObj(todo['ask']);
  const verdict = text(ask, 'verdict').trim();
  const askedAt = text(ask, 'asked_at').trim();
  const hasOpenAsk = !!verdict && !!askedAt;
  const outcome = text(ask, 'outcome').trim();

  if (hasOpenAsk) {
    if (outcome === '' || outcome === 'done') {
      return { todo_id: id, asked_at: askedAt };
    }
    return undefined;
  }
  return { todo_id: id };
}

/**
 * Extracts eligible plain verification items from tray candidates in display order,
 * deduplicated by `todo_id` and bounded to `ACCEPT_ALL_MAX` (50).
 */
export function acceptAllItems(rows: readonly VerificationCandidate[]): AcceptVerificationItem[] {
  const out: AcceptVerificationItem[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const asks = row.asks !== undefined ? row.asks : 0;
    const item = verificationItem(row.todo, asks);
    if (!item || seen.has(item.todo_id)) continue;
    seen.add(item.todo_id);
    out.push(item);
    if (out.length >= ACCEPT_ALL_MAX) break;
  }
  return out;
}

export function isAcceptAllEligibleCount(count: number): boolean {
  return count >= ACCEPT_ALL_MIN;
}

export function buildAcceptVerificationsPayload(
  conversation: string,
  items: readonly AcceptVerificationItem[]
): Record<string, Object> {
  const wireItems: Record<string, Object>[] = [];
  for (const item of items.slice(0, ACCEPT_ALL_MAX)) {
    const entry: Record<string, Object> = {};
    entry['todo_id'] = item.todo_id;
    if (item.asked_at) entry['asked_at'] = item.asked_at;
    wireItems.push(entry);
  }
  const body: Record<string, Object> = {};
  body['conversation'] = conversation.trim();
  body['items'] = wireItems;
  return body;
}

export function parseAcceptVerificationsReply(raw: Record<string, Object>): AcceptVerificationsReply {
  const rawResults = Array.isArray(raw['results']) ? (raw['results'] as Object[]) : [];
  const results: AcceptVerificationResult[] = [];
  let countedAccepted = 0;
  let countedHandled = 0;
  let countedSkipped = 0;
  let countedFailed = 0;

  for (const entry of rawResults) {
    const rec = asObj(entry);
    const todoId = text(rec, 'todo_id').trim();
    if (!todoId) continue;
    const rawKind = text(rec, 'result').trim();
    const kind: AcceptVerificationResultKind =
      rawKind === 'accepted' || rawKind === 'handled' || rawKind === 'skipped' || rawKind === 'failed'
        ? rawKind
        : 'failed';
    if (kind === 'accepted') countedAccepted++;
    else if (kind === 'handled') countedHandled++;
    else if (kind === 'skipped') countedSkipped++;
    else countedFailed++;
    const code = text(rec, 'code').trim();
    const errText = text(rec, 'error').trim();
    results.push({
      todo_id: todoId,
      result: kind,
      code: code || undefined,
      error: errText || undefined
    });
  }

  const accepted = raw['accepted'] !== undefined ? num(raw, 'accepted') : countedAccepted;
  const handled = raw['handled'] !== undefined ? num(raw, 'handled') : countedHandled;
  const skipped = raw['skipped'] !== undefined ? num(raw, 'skipped') : countedSkipped;
  const failed = raw['failed'] !== undefined ? num(raw, 'failed') : countedFailed;

  return { results, accepted, handled, skipped, failed };
}

export function acceptVerificationErrorKey(status: number, code: string = ''): string {
  const cleanCode = (code || '').trim();
  if (cleanCode === 'not_main_conversation') return 'accept_all_not_main';
  if (cleanCode === 'not_verification') return 'accept_all_not_verification';
  if (cleanCode === 'round_changed' || cleanCode === 'todo_accept_round_changed') return 'accept_all_round_changed';
  if (cleanCode === 'owner_approval' || cleanCode === 'active_work' || cleanCode === 'dismissed') return 'accept_all_none';
  if (status === 403) return 'permission_denied';
  if (status === 400) return 'failed';
  return 'failed';
}

export function summarizeAcceptVerificationCounts(
  accepted: number,
  handled: number,
  skipped: number,
  failed: number,
  detailCode: string = ''
): AcceptAllFeedbackSummary {
  const doneCount = accepted + handled;
  const leftCount = skipped + failed;

  if (leftCount === 0 && doneCount > 0) {
    return {
      kind: 'success',
      messageKey: doneCount === 1 ? 'accept_all_done_one' : 'accept_all_done_other',
      acceptedCount: doneCount,
      leftCount: 0,
      detailCode: ''
    };
  }
  if (doneCount === 0 && leftCount > 0) {
    let messageKey = 'accept_all_none';
    if (detailCode === 'not_main_conversation') messageKey = 'accept_all_not_main';
    else if (detailCode === 'not_verification') messageKey = 'accept_all_not_verification';
    else if (detailCode === 'round_changed' || detailCode === 'todo_accept_round_changed') messageKey = 'accept_all_round_changed';
    else if (skipped === 0 && failed > 0 && !detailCode) messageKey = 'failed';
    return {
      kind: 'error',
      messageKey,
      acceptedCount: 0,
      leftCount,
      detailCode
    };
  }
  return {
    kind: 'partial',
    messageKey: 'accept_all_partial',
    acceptedCount: doneCount,
    leftCount,
    detailCode
  };
}

export function summarizeAcceptVerificationsReply(reply: AcceptVerificationsReply): AcceptAllFeedbackSummary {
  const detailItem = reply.results.find((r: AcceptVerificationResult) =>
    (r.result === 'skipped' || r.result === 'failed') && !!r.code
  );
  return summarizeAcceptVerificationCounts(
    reply.accepted,
    reply.handled,
    reply.skipped,
    reply.failed,
    detailItem?.code || ''
  );
}
