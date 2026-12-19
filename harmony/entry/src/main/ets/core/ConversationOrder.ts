/**
 * Pure TypeScript Assistant conversation ordering & serialized Hub writer.
 * Mirrors iOS `ConversationOrder.swift` / `ConversationArrange.swift` (#23772)
 * and Web `conversation-order.ts` / `conversation-order-save.ts` (#21215).
 */

export const CONVERSATION_ORDER_UNSUPPORTED = 'conversation_order_unsupported';

export interface ConversationMovePair {
  readonly from: string;
  readonly to: string;
}

export interface ConversationOrderAck {
  readonly acknowledged: boolean;
  readonly order: string[];
}

export interface ConversationOrderResult {
  readonly outcome: 'saved' | 'superseded';
  readonly order: string[];
}

interface PendingConversationOrder {
  readonly scope: string;
  readonly order: string[];
}

interface RankedConversationRow<Row> {
  readonly row: Row;
  readonly rank: number;
  readonly index: number;
}

/** Normalizes a `conversation_order` array from GET/PUT `/api/v1/assistant`. */
export function parseConversationOrder(raw: Object | undefined): string[] | undefined {
  if (!raw || !Array.isArray(raw)) return undefined;
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item !== 'string') continue;
    const id = item.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

export function isConversationOrderAcknowledged(
  response: Record<string, Object> | undefined,
  sentOrder: readonly string[]
): ConversationOrderAck {
  const parsed = response ? parseConversationOrder(response['conversation_order']) : undefined;
  if (parsed === undefined && sentOrder.length > 0) {
    return { acknowledged: false, order: [] };
  }
  return { acknowledged: true, order: parsed ?? [] };
}

export function sameConversationOrder(a: readonly string[] | undefined, b: readonly string[]): boolean {
  if (!a || a.length !== b.length) return false;
  for (let i = 0; i < b.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

/**
 * Lists the conversations named by `order` first, in its order, and any remaining conversations afterward
 * preserving their input order (newest first).
 */
export function sortByConversationOrder<Row>(
  rows: readonly Row[],
  order: readonly string[] | undefined,
  idOf: (row: Row) => string
): Row[] {
  if (!order || order.length === 0) return rows.slice();
  const rank = new Map<string, number>();
  for (let i = 0; i < order.length; i++) {
    const named = order[i];
    if (named && !rank.has(named)) rank.set(named, i);
  }
  const unnamed = order.length;
  const wrapped: RankedConversationRow<Row>[] = rows.map((row: Row, index: number): RankedConversationRow<Row> => {
    const r = rank.get(idOf(row));
    return { row, rank: r !== undefined ? r : unnamed, index };
  });
  wrapped.sort((a: RankedConversationRow<Row>, b: RankedConversationRow<Row>): number => {
    if (a.rank !== b.rank) return a.rank - b.rank;
    return a.index - b.index;
  });
  return wrapped.map((entry: RankedConversationRow<Row>): Row => entry.row);
}

function appendRemainingSaved(ids: string[], saved: readonly string[]): string[] {
  const seen = new Set<string>(ids);
  const out = ids.slice();
  for (const id of saved) {
    if (id && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

/**
 * Full order to save after `from` takes `to`'s place among `ids` (every arranged conversation).
 * Ids saved by another device outside `ids` are preserved at the end in their saved order.
 */
export function afterConversationMove(
  ids: readonly string[],
  saved: readonly string[] | undefined,
  from: string,
  to: string
): string[] {
  const next = ids.slice();
  const source = next.indexOf(from);
  const target = next.indexOf(to);
  if (source >= 0 && target >= 0 && source !== target) {
    const moved = next.splice(source, 1);
    next.splice(target, 0, moved[0]);
  }
  return appendRemainingSaved(next, saved ?? []);
}

/** Move Up (`step = -1`) or Move Down (`step = 1`) in a visible list `shown`. */
export function afterConversationStep(
  ids: readonly string[],
  shown: readonly string[],
  saved: readonly string[] | undefined,
  id: string,
  step: -1 | 1
): string[] | undefined {
  const at = shown.indexOf(id);
  const target = at + step;
  if (at < 0 || target < 0 || target >= shown.length) return undefined;
  return afterConversationMove(ids, saved, id, shown[target]);
}

/** Converts ArkUI `ForEach.onMove(from, to)` indices in `shown` to a `{ from, to }` id pair. */
export function moveConversationIndices(
  shown: readonly string[],
  fromIndex: number,
  toIndex: number
): ConversationMovePair | undefined {
  if (fromIndex < 0 || fromIndex >= shown.length) return undefined;
  if (toIndex < 0 || toIndex >= shown.length || toIndex === fromIndex) return undefined;
  const from = shown[fromIndex];
  const to = shown[toIndex];
  if (!from || !to || from === to) return undefined;
  return { from, to };
}

/**
 * Serialized optimistic Hub writer shared across Recent and All Chats.
 * Keeps the newest move visible while earlier writes settle and suppresses superseded errors.
 */
export class ConversationOrderCoordinator {
  private pendingState: PendingConversationOrder | undefined = undefined;
  private revision: number = 0;
  private tail: Promise<void> = Promise.resolve();

  pending(): PendingConversationOrder | undefined {
    return this.pendingState;
  }

  pendingOrder(scope: string): readonly string[] | undefined {
    if (this.pendingState && this.pendingState.scope === scope) return this.pendingState.order;
    return undefined;
  }

  shown(scope: string, saved: readonly string[] | undefined): string[] {
    if (this.pendingState && this.pendingState.scope === scope) return this.pendingState.order.slice();
    return saved ? saved.slice() : [];
  }

  resetPending(): void {
    this.revision++;
    this.pendingState = undefined;
  }

  async save(
    order: readonly string[],
    scope: string,
    put: (order: string[]) => Promise<Record<string, Object> | undefined>,
    keep: (savedOrder: string[]) => void
  ): Promise<ConversationOrderResult> {
    this.revision += 1;
    const mine = this.revision;
    const nextOrder = order.slice();
    this.pendingState = { scope, order: nextOrder };
    const previous = this.tail;

    let savedOrder: string[] = [];
    const run = (async (): Promise<void> => {
      try {
        await previous;
      } catch (_) {}
      const response = await put(nextOrder);
      const ack = isConversationOrderAcknowledged(response, nextOrder);
      if (!ack.acknowledged) {
        throw new Error(CONVERSATION_ORDER_UNSUPPORTED);
      }
      savedOrder = ack.order;
    })();
    this.tail = run.catch((): void => {});

    try {
      await run;
      if (this.revision === mine) this.pendingState = undefined;
      keep(savedOrder);
      return { outcome: 'saved', order: savedOrder };
    } catch (error) {
      if (this.revision !== mine) {
        return { outcome: 'superseded', order: [] };
      }
      this.pendingState = undefined;
      throw error;
    }
  }
}
