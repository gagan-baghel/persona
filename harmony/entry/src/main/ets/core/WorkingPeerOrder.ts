// Keep equally urgent running items in the order the reader first saw. All other positions,
// including new priorities and explicitly sorted sections, belong to the current projection.
export class WorkingPeerOrder {
  private readonly recorded = new Map<string, Map<number, string[]>>();
  private readonly previous: Map<string, Map<number, string[]>> | undefined;
  readonly scope: string;

  constructor(scope: string, previous?: WorkingPeerOrder) {
    this.scope = scope;
    this.previous = previous?.scope === scope ? previous.recorded : undefined;
  }

  arrange<T>(group: string, items: T[], key: (item: T) => string, priority: (item: T) => number | undefined): T[] {
    const lanes = new Map<number, number[]>();
    items.forEach((item: T, index: number) => {
      const rank = priority(item);
      if (rank === undefined) return;
      const slots = lanes.get(rank);
      if (slots) slots.push(index);
      else lanes.set(rank, [index]);
    });
    if (!lanes.size) return items;
    const recorded = new Map<number, string[]>();
    this.recorded.set(group, recorded);
    const prior = this.previous?.get(group);
    let result = items;
    lanes.forEach((slots: number[], rank: number) => {
      const earlier = prior?.get(rank);
      if (!earlier || slots.length === 1) {
        recorded.set(rank, slots.map((index: number) => key(items[index])));
        return;
      }
      const remaining = new Map<string, T>();
      for (const slot of slots) remaining.set(key(items[slot]), items[slot]);
      const order: string[] = [];
      const place = (id: string, item: T): void => {
        const slot = slots[order.length];
        if (items[slot] !== item) {
          if (result === items) result = items.slice();
          result[slot] = item;
        }
        order.push(id);
      };
      for (const id of earlier) {
        if (remaining.has(id)) {
          place(id, remaining.get(id)!);
          remaining.delete(id);
        }
      }
      remaining.forEach((item: T, id: string) => place(id, item));
      recorded.set(rank, order);
    });
    return result;
  }
}
