import type { JsonObject, JsonValue } from './Domain';

export interface TodoHandoffBudget {
  readonly limitTokens: number;
  readonly reservedTokens: number;
  readonly keptTokens: number;
  readonly omittedItems: number;
}

export interface HandoffSourceRange {
  readonly machine: string;
  readonly session: string;
  readonly fromSeq: number;
  readonly toSeq: number;
  readonly itemCount: number;
  readonly history: string;
  readonly agent: string;
  readonly omitted: boolean;
  readonly truncated: boolean;
}

export type HandoffDeliveryStatus = 'pending' | 'accepted' | 'rejected' | 'unknown';

export interface TodoHandoffMetadata {
  readonly sourceModel: string;
  readonly sourceTier: string;
  readonly targetModel: string;
  readonly targetTier: string;
  readonly budget?: TodoHandoffBudget;
}

export interface TodoHandoff extends TodoHandoffMetadata {
  readonly id: string;
  readonly summary: string;
  readonly targetMachine: string;
  readonly sourceRanges: HandoffSourceRange[];
  readonly deliveryStatus?: HandoffDeliveryStatus;
  readonly deliveryError: string;
  readonly deliveredAt: string;
}

function record(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

function text(value: JsonValue | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function count(value: JsonValue | undefined): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}

function budgetOf(value: JsonValue | undefined): TodoHandoffBudget | undefined {
  const row = record(value);
  const limitTokens = count(row?.limit_tokens);
  if (!limitTokens) return undefined;
  return {
    limitTokens,
    reservedTokens: count(row?.reserved_tokens) ?? 0,
    keptTokens: count(row?.kept_tokens) ?? 0,
    omittedItems: count(row?.omitted_items) ?? 0,
  };
}

function rangesOf(value: JsonValue | undefined): HandoffSourceRange[] {
  const ranges: HandoffSourceRange[] = [];
  if (!Array.isArray(value)) return ranges;
  for (const entry of value) {
    const row = record(entry);
    const machine = text(row?.machine_id), session = text(row?.session_id);
    const fromSeq = count(row?.from_seq), toSeq = count(row?.to_seq);
    if (!machine || !session || fromSeq === undefined || toSeq === undefined || toSeq < fromSeq) continue;
    ranges.push({
      machine, session, fromSeq, toSeq, itemCount: count(row?.item_count) ?? 0,
      history: text(row?.history), agent: text(row?.agent), omitted: row?.omitted === true, truncated: row?.truncated === true,
    });
  }
  return ranges;
}

export function decodeTodoHandoff(value: JsonValue | undefined): TodoHandoff | undefined {
  const row = record(value);
  const id = text(row?.id);
  if (!row || !id) return undefined;
  const status = text(row.delivery_status);
  const deliveryStatus = !status ? undefined :
    status === 'pending' || status === 'accepted' || status === 'rejected' ? status : 'unknown';
  const deliveredAt = text(row.delivered_at);
  return {
    id, summary: text(row.summary), targetMachine: text(row.target_machine),
    sourceModel: text(row.source_model), sourceTier: text(row.source_tier),
    targetModel: text(row.target_model), targetTier: text(row.target_tier),
    budget: budgetOf(row.budget), sourceRanges: rangesOf(row.source_ranges), deliveryStatus,
    deliveryError: text(row.delivery_error),
    deliveredAt: Number.isFinite(Date.parse(deliveredAt)) ? deliveredAt : '',
  };
}

export function findTodoHandoff(value: JsonValue | undefined, handoffId: string): TodoHandoff | undefined {
  const list = record(value)?.handoffs;
  if (!Array.isArray(list)) return undefined;
  for (const item of list) {
    if (text(record(item)?.id) === handoffId) return decodeTodoHandoff(item);
  }
  return undefined;
}

export function todoHandoffPath(todo: string, method: string = 'POST'): string {
  // Wave 1 (#34278): the Core twin is plural /api/v1/tasks/{id}/handoffs for both GET and POST;
  // POST's legacy singular /handoff is reached through HubRepository's strict N-1 fallback.
  const encoded = encodeURIComponent(todo);
  return '/api/v1/tasks/' + encoded + '/handoffs';
}

export function handoffRangePath(range: HandoffSourceRange, fromSeq: number): string {
  return '/api/v1/sessions/' + encodeURIComponent(range.machine) + '/' + encodeURIComponent(range.session) +
    '/items?from_seq=' + String(fromSeq) + '&through_seq=' + String(range.toSeq) + '&lazy_images=1' +
    (range.history ? '&history=' + encodeURIComponent(range.history) : '');
}

export interface HandoffRangePage {
  readonly rows: string[];
  readonly next?: number;
}

export function decodeHandoffRangePage(value: JsonValue, range: HandoffSourceRange, fromSeq: number): HandoffRangePage | undefined {
  const row = record(value);
  if (!row || (range.history && row.history !== range.history)) return undefined;
  const entries = Array.isArray(row.items) ? row.items : [];
  const rows: string[] = [];
  let last = fromSeq - 1;
  for (const entry of entries) {
    const item = record(entry), seq = count(item?.seq);
    if (seq === undefined || seq < fromSeq || seq > range.toSeq) continue;
    last = Math.max(last, seq);
    const summary = text(item?.text) || text(item?.tool_name);
    if (summary) rows.push(summary);
  }
  const more = row.more === true || row.has_more === true;
  return { rows, next: more && last >= fromSeq && last < range.toSeq ? last + 1 : undefined };
}

export type HandoffAction = 'role' | 'engine';

export function handoffActionBody(action: HandoffAction, target: string, machine: string, operation: string, preview: boolean): JsonObject {
  return {
    operation_id: operation,
    tier: action === 'role' ? target : undefined,
    rerun: action === 'role' ? true : undefined,
    launcher: action === 'engine' ? target : undefined,
    machine: action === 'engine' && machine ? machine : undefined,
    preview: preview ? true : undefined,
  };
}
