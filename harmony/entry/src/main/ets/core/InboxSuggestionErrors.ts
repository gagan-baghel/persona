/**
 * Pure TypeScript Inbox suggestion failure decoding, embedded-item backfill,
 * done fallback banner rules (`#24028`), and concrete external entity display
 * with mail-thread grouping hints (`#24291`).
 *
 * Zero `@kit.*` imports so Node host tests import and verify directly.
 */

export type InboxSuggestionOutcomeKind = 'done' | 'stale' | 'failed';

export interface InboxSuggestionOutcome {
  readonly kind: InboxSuggestionOutcomeKind;
  readonly item?: Record<string, Object>;
  readonly messageKey: string;
  readonly rawMessage: string;
  readonly delivered: string;
  readonly retryable: boolean;
}

export interface InboxFallbackBanner {
  readonly kind: 'error' | 'notice';
  readonly text: string;
  readonly isError: boolean;
}

export interface ExternalEntityLike {
  readonly kind: string;
  readonly provider: string;
  readonly name?: string;
  readonly label?: string;
  readonly detail?: string;
  readonly channel?: string;
  readonly containerKind?: string;
  readonly containerId?: string;
  readonly itemKind?: string;
  readonly itemId?: string;
  readonly defaultBind?: boolean;
  readonly deliveryRoute?: string;
}

export interface ExternalEntityDisplayInfo {
  readonly name: string;
  readonly label?: string;
  readonly detail?: string;
  readonly iconKey: 'mail' | 'merge' | 'pull_request' | 'issue' | 'chat' | 'doc' | 'repo' | 'link';
  readonly isMailThread: boolean;
  readonly groupingHintKey?: string;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function str(obj: Record<string, Object> | null, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val.trim() : '';
}

function bool(obj: Record<string, Object> | null, key: string): boolean {
  return !!obj && obj[key] === true;
}

function parseBodyRecord(errObj: Record<string, Object> | null): Record<string, Object> | null {
  if (!errObj) return null;
  const directDetails = asObj(errObj['details']);
  if (directDetails) return directDetails;
  const fields = asObj(errObj['fields']);
  if (fields && asObj(fields['item'])) return fields;
  const rawBody = str(errObj, 'rawBody') || str(errObj, 'body');
  if (!rawBody) return null;
  try {
    return asObj(JSON.parse(rawBody) as Object);
  } catch {
    return null;
  }
}

/**
 * Decodes an embedded `item` payload from ANY suggestion or retry HTTP error response
 * (409, 502, 503, 404, 410, 400, 429), rejecting blank IDs or IDs belonging to another item.
 */
export function extractEmbeddedInboxItem(
  error: Object | null | undefined,
  expectedItemID?: string
): Record<string, Object> | undefined {
  const errObj = asObj(error);
  const body = parseBodyRecord(errObj) || errObj;
  if (!body) return undefined;
  const item = asObj(body['item']);
  if (!item) return undefined;
  const itemId = str(item, 'id');
  if (!itemId) return undefined;
  const expected = (expectedItemID || '').trim();
  if (expected && itemId !== expected) return undefined;
  return item;
}

export function isInboxRecordDone(item: Record<string, Object> | null | undefined): boolean {
  if (!item) return false;
  if (item['done'] === true) return true;
  if (str(item, 'done_at').length > 0) return true;
  const triage = str(item, 'triage').toLowerCase();
  return triage === 'done' || triage === 'dismissed' || str(item, 'status').toLowerCase() === 'done';
}

export function hasInboxCurrentSuggestion(item: Record<string, Object> | null | undefined): boolean {
  if (!item) return false;
  const suggestion = asObj(item['suggestion']);
  return !!suggestion && Object.keys(suggestion).length > 0;
}

/** Maps suggestion/retry wire error codes and statuses to Harmony localization keys. */
export function mapInboxSuggestionErrorKey(
  code: string,
  delivered: string = '',
  status: number = 0
): string {
  const c = (code || '').trim().toLowerCase();
  if (c === 'suggestion_stale') return 'inbox_suggestion_stale_updated';
  if (c === 'inbox_retry_stale') return 'inbox_retry_stale';
  if (c === 'assistant_in_doubt') return 'inbox_error_assistant_in_doubt';
  if (c === 'inbox_item_done') return 'inbox_error_item_done';
  if (c === 'conversation_busy' || c === 'busy') return 'inbox_error_conversation_busy';
  if (c === 'node_reconnecting') return 'inbox_error_node_reconnecting';
  if (c === 'node_unreachable') {
    return (delivered || '').trim().toLowerCase() === 'none'
      ? 'inbox_error_node_unreachable_offline'
      : 'inbox_error_node_unreachable';
  }
  if (status === 404 || status === 410) return 'inbox_error_item_unavailable';
  if (status === 502 || status === 503) return 'inbox_error_service_unavailable';
  return '';
}

/**
 * Decodes an Inbox suggestion confirm/instruct/retry failure into a deterministic outcome:
 * - Preserves `item` across non-409 statuses when `expectedItemID` matches (or no expectation set)
 * - Maps known error codes cleanly while honoring non-empty server `user_message` / `message`
 * - Omits blank `request_id` when tagging 5xx diagnostics
 */
export function parseInboxSuggestionFailure(
  error: Object | null | undefined,
  expectedItemID?: string,
  isRetry: boolean = false
): InboxSuggestionOutcome {
  const errObj = asObj(error);
  const body = parseBodyRecord(errObj);
  const fields = asObj(errObj ? errObj['fields'] : undefined);
  const status = errObj && typeof errObj['status'] === 'number' ? (errObj['status'] as number) : 0;
  const code = str(errObj, 'code') || str(body, 'code') || str(fields, 'code');
  const delivered = str(body, 'delivered') || str(fields, 'delivered') || str(errObj, 'delivered');
  const retryable = bool(body, 'retryable') || bool(fields, 'retryable') || bool(errObj, 'retryable');
  const userMessage = str(errObj, 'userMessage') || str(body, 'user_message') || str(fields, 'user_message');
  const serverMessage = str(body, 'error') || str(body, 'message') || str(errObj, 'message');
  const reqId = (str(errObj, 'requestId') || str(body, 'request_id')).trim();
  const item = extractEmbeddedInboxItem(error, expectedItemID);

  if (status === 409 && ((isRetry && code === 'inbox_retry_stale') || (!isRetry && code === 'suggestion_stale'))) {
    return {
      kind: 'stale',
      item,
      messageKey: isRetry ? 'inbox_retry_stale' : 'inbox_suggestion_stale_updated',
      rawMessage: userMessage || serverMessage,
      delivered,
      retryable
    };
  }

  const mappedKey = mapInboxSuggestionErrorKey(code, delivered, status);
  let rawMessage = userMessage || '';
  if (!rawMessage && !mappedKey) {
    rawMessage = serverMessage;
    if (rawMessage && status >= 500 && reqId) {
      rawMessage = rawMessage + ' (' + reqId + ')';
    }
  } else if (!rawMessage && code === 'internal' && status >= 500 && reqId) {
    rawMessage = serverMessage ? serverMessage + ' (' + reqId + ')' : '';
  }

  return {
    kind: 'failed',
    item,
    messageKey: userMessage ? '' : mappedKey,
    rawMessage,
    delivered,
    retryable
  };
}

/**
 * Closes the suggestion instruction/confirm editor when done, stale (server moved on),
 * or when a failure payload backfills an embedded `item` that is already done or cleared its suggestion.
 */
export function shouldCloseSuggestionSheet(outcome: InboxSuggestionOutcome): boolean {
  if (outcome.kind === 'done' || outcome.kind === 'stale') return true;
  if (!outcome.item) return false;
  return isInboxRecordDone(outcome.item) || !hasInboxCurrentSuggestion(outcome.item);
}

/**
 * Renders the feedback banner below the Inbox summary when the suggestion card no longer owns it:
 * when the item is done, terminal/action `error` wins ahead of `notice` so failures like `inbox_item_done`
 * never disappear silently after auto-closing the suggestion sheet.
 */
export function resolveInboxFallbackBanner(
  itemIsDone: boolean,
  hasSuggestion: boolean,
  error: string,
  notice: string
): InboxFallbackBanner | null {
  if (!itemIsDone && hasSuggestion) return null;
  const cleanErr = (error || '').trim();
  const cleanNotice = (notice || '').trim();
  if (itemIsDone && cleanErr) {
    return { kind: 'error', text: cleanErr, isError: true };
  }
  if (cleanNotice) {
    return { kind: 'notice', text: cleanNotice, isError: false };
  }
  return null;
}

// ── External Entity Identity & Mail Thread Grouping (#24291) ──

/** Checks `provider === 'mail' | 'email'` BEFORE `kind === 'thread'` so mail threads always show mail icon. */
export function entityKindIconKey(
  kind: string,
  provider?: string
): 'mail' | 'merge' | 'pull_request' | 'issue' | 'chat' | 'doc' | 'repo' | 'link' {
  const p = (provider || '').trim().toLowerCase();
  if (p === 'mail' || p === 'email') return 'mail';
  const k = (kind || '').trim().toLowerCase();
  if (k === 'merge_request' || k === 'mr' || (p === 'gitlab' && (k === 'pull_request' || k === 'pr'))) {
    return 'merge';
  }
  if (k === 'pull_request' || k === 'pr') return 'pull_request';
  if (k === 'issue') return 'issue';
  if (k === 'mail' || k === 'email' || k === 'mailbox' || k === 'mail_thread') return 'mail';
  if (k === 'chat' || k === 'group' || k === 'topic' || k === 'thread' || k === 'lark_chat' || k === 'lark_thread') {
    return 'chat';
  }
  if (k === 'doc' || k === 'document' || k === 'lark_doc') return 'doc';
  if (k === 'repository' || k === 'repo') return 'repo';
  return 'link';
}

export function isMailThreadEntity(kind: string, provider?: string): boolean {
  const p = (provider || '').trim().toLowerCase();
  const k = (kind || '').trim().toLowerCase();
  return (p === 'mail' || p === 'email') && (k === 'thread' || k === 'mail_thread');
}

export function isGenericProviderLabel(rawLabel: string | undefined | null, provider: string): boolean {
  const label = (rawLabel || '').trim().toLowerCase();
  if (!label) return true;
  const p = (provider || '').trim().toLowerCase();
  if (label === p) return true;
  if ((p === 'lark' || p === 'feishu') && (label === 'lark' || label === 'feishu')) return true;
  if ((p === 'mail' || p === 'email') && (label === 'mail' || label === 'email')) return true;
  return false;
}

export function mailThreadGroupingHintKey(): string {
  return 'inbox_mail_thread_grouping_hint';
}

/** Extracts normalized `ExternalEntityLike` objects from raw `item['external_entities']` or `bindings`. */
export function parseExternalEntities(rawList: Object | null | undefined): ExternalEntityLike[] {
  if (!Array.isArray(rawList)) return [];
  const out: ExternalEntityLike[] = [];
  for (const raw of rawList as Object[]) {
    const obj = asObj(raw);
    if (!obj) continue;
    const refObj = asObj(obj['ref']) || asObj(obj['external_ref']) || obj;
    const containerObj = asObj(refObj['container']);
    const itemObj = asObj(refObj['item']);
    const metaObj = asObj(obj['meta']);
    const kind = str(obj, 'kind') || str(itemObj, 'kind') || str(containerObj, 'kind');
    const provider = str(refObj, 'provider') || str(obj, 'provider');
    if (!kind && !provider) continue;
    out.push({
      kind: kind || 'entity',
      provider,
      name: str(obj, 'name') || str(obj, 'title') || undefined,
      label: str(obj, 'label') || undefined,
      detail: str(obj, 'detail') || str(metaObj, 'detail') || undefined,
      channel: str(refObj, 'channel') || undefined,
      containerKind: str(containerObj, 'kind') || undefined,
      containerId: str(containerObj, 'id') || undefined,
      itemKind: str(itemObj, 'kind') || undefined,
      itemId: str(itemObj, 'id') || undefined,
      defaultBind: obj['default_bind'] === true,
      deliveryRoute: str(obj, 'delivery_route') || undefined
    });
  }
  return out;
}

/**
 * Formats concrete human-readable display metadata for an external entity,
 * filtering generic provider tokens and exposing `isMailThread` + `groupingHintKey`.
 */
export function formatExternalEntityDisplay(entity: ExternalEntityLike): ExternalEntityDisplayInfo {
  const rawName = (entity.name || '').trim();
  const rawLabel = (entity.label || '').trim();
  const rawDetail = (entity.detail || '').trim();
  const readableLabel = rawLabel && !isGenericProviderLabel(rawLabel, entity.provider) ? rawLabel : '';
  const channelDetail = [entity.channel, entity.containerId].filter((part?: string) => !!(part && part.trim())).join(' · ');
  const fallbackName =
    readableLabel ||
    rawLabel ||
    rawDetail ||
    (entity.itemId || '').trim() ||
    (entity.containerId || '').trim() ||
    entity.kind.trim() ||
    entity.provider;
  const name = rawName || fallbackName;
  const label = rawLabel && rawLabel !== name ? rawLabel : undefined;
  const candidateDetail = rawDetail || (isMailThreadEntity(entity.kind, entity.provider) ? channelDetail : '');
  const detail = candidateDetail && candidateDetail !== name ? candidateDetail : undefined;
  const mailThread = isMailThreadEntity(entity.kind, entity.provider);
  return {
    name,
    label,
    detail,
    iconKey: entityKindIconKey(entity.kind, entity.provider),
    isMailThread: mailThread,
    groupingHintKey: mailThread ? mailThreadGroupingHintKey() : undefined
  };
}

/** Builds clean binding hint fields `{ label?, detail? }` when concrete name/detail are present. */
export function buildExternalEntityBindingHints(entity: ExternalEntityLike): Record<string, Object> {
  const payload: Record<string, Object> = {};
  const label = (entity.name || '').trim();
  const detail = (entity.detail || '').trim();
  if (label && !isGenericProviderLabel(label, entity.provider)) {
    payload['label'] = label;
  }
  if (detail) {
    payload['detail'] = detail;
  }
  return payload;
}
