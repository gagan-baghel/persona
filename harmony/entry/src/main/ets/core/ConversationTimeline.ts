export interface TimelineMessage {
  readonly id: string;
  readonly role: string;
  readonly at: number;
}
export interface TimelineCard {
  readonly id: string;
  readonly at: number;
}
export interface TimelineEntry {
  readonly id: string;
  readonly messageId: string;
  readonly cardId: string;
}

/** A card follows its exchange, before the next input, so it never splits a streamed answer. */
export function mergeConversationTimeline(messages: readonly TimelineMessage[], cards: readonly TimelineCard[]): TimelineEntry[] {
  const byId = new Map<string, TimelineCard>();
  for (const card of cards) if (card.id) byId.set(card.id, card);
  const ordered = [...byId.values()].sort((a, b) => a.at - b.at || a.id.localeCompare(b.id));
  const result: TimelineEntry[] = [];
  let cursor = 0;
  const appendCard = (card: TimelineCard): void => { result.push({ id: 'feed:' + card.id, messageId: '', cardId: card.id }); };
  for (const message of messages) {
    if (message.role === 'user' && message.at > 0) {
      while (cursor < ordered.length && ordered[cursor].at < message.at) appendCard(ordered[cursor++]);
    }
    result.push({ id: 'message:' + message.id, messageId: message.id, cardId: '' });
  }
  while (cursor < ordered.length) appendCard(ordered[cursor++]);
  return result;
}

export interface TimelineRowIdentity { readonly id: string; }

interface MessageIdentity { readonly id: string; readonly itemId?: string; }

interface IndexedTimelineRow extends TimelineRowIdentity {
  readonly readingId: string;
  readonly message?: MessageIdentity;
}

type PositionKind = 'line' | 'reading' | 'message';

/** First visible row for each form of a navigation target in the reconciled list. */
export class TimelinePositionIndex {
  private rows?: readonly IndexedTimelineRow[];
  private revision: number = -1;
  private count: number = -1;
  private positions: Map<string, number> = new Map<string, number>();

  private remember(kind: PositionKind, id: string | undefined, index: number): void {
    if (!id) return;
    const key = kind + ':' + id;
    if (!this.positions.has(key)) this.positions.set(key, index);
  }

  get(rows: readonly IndexedTimelineRow[], revision: number, kind: PositionKind, id: string): number {
    if (!id) return -1;
    if (rows !== this.rows || revision !== this.revision || rows.length !== this.count) {
      this.positions.clear();
      for (let i = 0; i < rows.length; i++) {
        const row = rows[i];
        this.remember('line', row.id, i);
        this.remember('reading', row.readingId, i);
        this.remember('message', row.message?.itemId, i);
        this.remember('message', row.message?.id, i);
      }
      this.rows = rows;
      this.revision = revision;
      this.count = rows.length;
    }
    return this.positions.get(kind + ':' + id) ?? -1;
  }
}

// Limit positional arguments when a long cached history is opened in one pass.
function insertTimelineRange<T>(current: T[], at: number, next: readonly T[], start: number, end: number): void {
  const chunk = 2048;
  for (let i = start; i < end; i += chunk) {
    current.splice(at + i - start, 0, ...next.slice(i, Math.min(i + chunk, end)));
  }
}

// Reuse overlapping slots, then resize once at the edge of the range. In a
// bulk reorder that edge is the array tail, so no retained suffix moves twice.
function replaceTimelineRange<T>(current: T[], at: number, remove: number, rows: readonly T[], start: number, end: number): void {
  const count = end - start;
  const overlap = Math.min(remove, count);
  for (let i = 0; i < overlap; i++) {
    if (current[at + i] !== rows[start + i]) current[at + i] = rows[start + i];
  }
  if (remove > count) current.splice(at + count, remove - count);
  else if (count > remove) insertTimelineRange(current, at + remove, rows, start + remove, end);
}

/** Update native Repeat/List in place; return whether its rows changed. */
export function reconcileTimelineRows<T extends TimelineRowIdentity>(current: T[], next: readonly T[], same: (a: T, b: T) => boolean = (a, b) => a === b): boolean {
  let changed = false;
  let start = 0;
  while (start < current.length && start < next.length && current[start].id === next[start].id) {
    if (!same(current[start], next[start])) { current[start] = next[start]; changed = true; }
    start++;
  }
  if (start === current.length || start === next.length) {
    if (current.length === next.length) return changed;
    replaceTimelineRange(current, start, current.length - start, next, start, next.length);
    return true;
  }

  // Index from the tail so pop() consumes duplicate IDs in original display order.
  const byId = new Map<string, number[]>();
  for (let i = current.length - 1; i >= start; i--) {
    const id = current[i].id;
    const positions = byId.get(id);
    if (positions) positions.push(i);
    else byId.set(id, [i]);
  }

  const ordered: T[] = [];
  let firstOld = -1, firstNew = -1, retained = 0;
  let contiguous = true;
  for (let i = start; i < next.length; i++) {
    const row = next[i];
    const old = byId.get(row.id)?.pop();
    if (old === undefined) {
      ordered.push(row);
      continue;
    }
    if (retained === 0) { firstOld = old; firstNew = i; }
    else if (old !== firstOld + retained || i !== firstNew + retained) contiguous = false;
    retained++;
    ordered.push(same(current[old], row) ? current[old] : row);
  }

  const oldLength = current.length;
  if (contiguous && retained > 0) {
    // Keep the native anchor for a history prepend, live append or pruning at
    // either end of a retained run. Its rows only rebind for content changes.
    const before = firstNew - start;
    replaceTimelineRange(current, start, firstOld - start, ordered, 0, before);
    for (let i = 0; i < retained; i++) {
      if (current[firstNew + i] !== ordered[before + i]) current[firstNew + i] = ordered[before + i];
    }
    replaceTimelineRange(current, firstNew + retained, oldLength - firstOld - retained,
      ordered, before + retained, ordered.length);
  } else {
    replaceTimelineRange(current, start, oldLength - start, ordered, 0, ordered.length);
  }
  return true;
}
