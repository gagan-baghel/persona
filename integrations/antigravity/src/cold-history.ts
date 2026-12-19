import { isPagePrompt, page, type PageParams, type PageResult, type RuntimeItem } from "../../runtime-sdk/index.js";

const MAX_HISTORY_BYTES = 48 * 1024 * 1024;
const SOFT_ENTRY_BYTES = 1024 * 1024;
const MAX_ENTRY_BYTES = 8 * 1024 * 1024;
const MAX_TAIL_ITEMS = 2500;
const TARGET_TAIL_TURNS = 10;
const TARGET_TAIL_TURN_ITEMS = 2000;
const MAX_ENTRIES = 256;
// A tip is what an unchanged conversation's history ends with (its history token and last seq), kept apart from the
// tails and for every transcript size: a read after the tip of a transcript that has not changed (the Hub probes
// each conversation's tail every 30 s) is answered from it without reading or parsing the transcript again.
const MAX_TIPS = 4096;
const MAX_TIP_BYTES = 16 * 1024;

export interface ColdMappedSnapshot {
  items: RuntimeItem[];
  history: string;
  toSeq: number;
}

export interface ColdHistoryEntry {
  bytes: number;
  tail?: RuntimeItem[];
  complete?: boolean;
  history: string;
  toSeq: number;
  minSeq?: number;
  prefixMaxSeq?: number;
  prefixPagePrompts?: number;
  prefixPromptDistance?: number;
  item?: RuntimeItem;
  [key: string]: unknown;
}

export interface ColdHistoryMetadata {
  history: string;
  toSeq: number;
  [key: string]: unknown;
}

function objWeight(obj: unknown, depth = 0): number {
  if (!obj || typeof obj !== "object" || depth > 4) return 64;
  let n = 64;
  if (Array.isArray(obj)) {
    for (let i = 0; i < obj.length; i++) {
      const v = obj[i];
      n += typeof v === "string" ? v.length * 2 : v && typeof v === "object" ? objWeight(v, depth + 1) : 8;
    }
    return n;
  }
  const rec = obj as Record<string, unknown>;
  for (const k in rec) {
    const v = rec[k];
    n += k.length * 2 + (typeof v === "string" ? v.length * 2 : v && typeof v === "object" ? objWeight(v, depth + 1) : 8);
  }
  return n;
}

function estimateItemBytes(item: RuntimeItem): number {
  let n = 256 + (typeof item.text === "string" ? item.text.length * 2 : 0);
  if (item.tool_input && typeof item.tool_input === "object") n += objWeight(item.tool_input);
  const task = item.task as { detail?: unknown } | undefined;
  if (typeof task?.detail === "string") n += task.detail.length * 2 + 128;
  if (item.image && typeof item.image === "object") n += objWeight(item.image);
  return n;
}

function cloneValue<T>(v: T): T {
  if (!v || typeof v !== "object") return v;
  if (Array.isArray(v)) return v.map((el) => (el === undefined ? null : cloneValue(el))) as unknown as T;
  const out: Record<string, unknown> = {};
  for (const [k, val] of Object.entries(v as Record<string, unknown>)) {
    if (val === undefined) continue;
    out[k] = cloneValue(val);
  }
  return out as T;
}

function isUserTurnBoundary(items: readonly RuntimeItem[], i: number): boolean {
  const it = items[i];
  if (!it || it.role !== "user" || (it.kind !== "text" && it.kind !== "image")) return false;
  const prev = items[i - 1];
  return !(prev?.role === "user" && (prev?.kind === "text" || prev?.kind === "image") && prev?.seq === it.seq);
}

function countPagePrompts(items: readonly RuntimeItem[], end = items.length): number {
  let turns = 0;
  for (let i = end - 1; i >= 0; i--) {
    if (isUserTurnBoundary(items, i) && isPagePrompt(items[i]!)) turns++;
  }
  return turns;
}

function hasUserTurnItem(items: readonly RuntimeItem[], end = items.length): boolean {
  for (let i = end - 1; i >= 0; i--) {
    const it = items[i];
    if (it && it.role === "user" && (it.kind === "text" || it.kind === "image")) return true;
  }
  return false;
}

export interface ColdHistoryTip {
  history: string;
  toSeq: number;
  lastSeq: number;
  minSeq: number;
  [key: string]: unknown;
}

export interface ColdHistoryCache {
  get(key: string): ColdHistoryEntry | undefined;
  tip(key: string): ColdHistoryTip | undefined;
  saveTip(key: string, entry: ColdHistoryMetadata, mapped: ColdMappedSnapshot): void;
  readonly tips: number;
  saveTail(key: string, entry: ColdHistoryMetadata, mapped: ColdMappedSnapshot): void;
  saveItem(key: string, entry: ColdHistoryMetadata, item: RuntimeItem): void;
  clear(): void;
}

export function createColdHistoryCache(): ColdHistoryCache {
  const entries = new Map<string, ColdHistoryEntry>();
  const tips = new Map<string, ColdHistoryTip>();
  let bytes = 0;

  function remove(key: string): void {
    const entry = entries.get(key);
    if (!entry) return;
    bytes -= entry.bytes;
    entries.delete(key);
  }

  function save(key: string, entry: ColdHistoryEntry): void {
    remove(key);
    while (entries.size >= MAX_ENTRIES || bytes + entry.bytes > MAX_HISTORY_BYTES) {
      const oldest = entries.keys().next();
      if (oldest.done) break;
      remove(oldest.value);
    }
    entries.set(key, entry);
    bytes += entry.bytes;
  }

  return {
    get(key: string): ColdHistoryEntry | undefined {
      const entry = entries.get(key);
      if (entry) {
        entries.delete(key);
        entries.set(key, entry);
      }
      return entry;
    },
    tip(key: string): ColdHistoryTip | undefined {
      const entry = tips.get(key);
      if (entry) {
        tips.delete(key);
        tips.set(key, entry);
      }
      return entry;
    },
    saveTip(key: string, entry: ColdHistoryMetadata, mapped: ColdMappedSnapshot): void {
      let lastSeq = 0;
      let minSeq = Infinity;
      for (const item of mapped.items) {
        if (!item) continue;
        if (item.seq > lastSeq) lastSeq = item.seq;
        if (item.seq < minSeq) minSeq = item.seq;
      }
      const tip: ColdHistoryTip = {
        ...entry,
        history: mapped.history,
        toSeq: mapped.toSeq,
        lastSeq,
        minSeq: Number.isFinite(minSeq) ? minSeq : 1,
      };
      tips.delete(key);
      let size = 0;
      try {
        // The revision is the transcript's shared revision record, held elsewhere too: it is not the tip's own size.
        size = JSON.stringify(tip, (name: string, value: unknown) => (name === "revision" ? undefined : value)).length;
      } catch {
        return;
      }
      if (size > MAX_TIP_BYTES) return;
      while (tips.size >= MAX_TIPS) {
        const oldest = tips.keys().next();
        if (oldest.done) break;
        tips.delete(oldest.value);
      }
      tips.set(key, tip);
    },
    get tips(): number {
      return tips.size;
    },
    saveTail(key: string, entry: ColdHistoryMetadata, mapped: ColdMappedSnapshot): void {
      const { items, history, toSeq } = mapped;
      const tail: RuntimeItem[] = [];
      let first = items.length;
      let entryBytes = 512 + history.length * 2;
      let tailPrompts = 0;
      // Keep complete step groups so page() can still honor sequence boundaries.
      // Expand beyond SOFT_ENTRY_BYTES (up to MAX_ENTRY_BYTES) only while still needed to cover TARGET_TAIL_TURNS / TARGET_TAIL_TURN_ITEMS.
      while (first > 0 && tail.length < MAX_TAIL_ITEMS) {
        const lastItem = items[first - 1];
        if (!lastItem) break;
        const seq = lastItem.seq;
        let start = first;
        let groupBytes = 0;
        const group: RuntimeItem[] = [];
        while (start > 0) {
          const candidate = items[start - 1];
          if (!candidate || candidate.seq !== seq) break;
          --start;
          groupBytes += estimateItemBytes(candidate);
          if (entryBytes + groupBytes > MAX_ENTRY_BYTES) break;
          group.push(candidate);
        }
        if (entryBytes + groupBytes > MAX_ENTRY_BYTES) break;
        if (
          tail.length > 0 &&
          entryBytes + groupBytes > SOFT_ENTRY_BYTES &&
          (tailPrompts >= TARGET_TAIL_TURNS || tail.length >= TARGET_TAIL_TURN_ITEMS)
        ) {
          break;
        }
        for (let k = start; k < first; k++) {
          if (isUserTurnBoundary(items, k) && isPagePrompt(items[k]!)) tailPrompts++;
        }
        for (const candidate of group) {
          tail.push(cloneValue(candidate));
        }
        first = start;
        entryBytes += groupBytes;
      }
      if (tail.length || !first) {
        let minSeq = Infinity;
        let prefixMaxSeq = 0;
        let prefixPagePrompts = 0;
        let lastPrefixPrompt = -1;
        for (let i = 0; i < first; i++) {
          const item = items[i];
          if (!item) continue;
          const s = item.seq;
          if (s < minSeq) minSeq = s;
          if (s > prefixMaxSeq) prefixMaxSeq = s;
          if (isUserTurnBoundary(items, i) && isPagePrompt(item)) {
            prefixPagePrompts++;
            lastPrefixPrompt = i;
          }
        }
        tail.reverse();
        for (const tailItem of tail) {
          if (tailItem.seq < minSeq) minSeq = tailItem.seq;
        }
        save(key, {
          ...entry,
          bytes: entryBytes,
          tail,
          complete: first === 0,
          history,
          toSeq,
          minSeq: Number.isFinite(minSeq) ? minSeq : 0,
          prefixMaxSeq,
          prefixPagePrompts,
          prefixPromptDistance: lastPrefixPrompt >= 0 ? first - lastPrefixPrompt : 0,
        });
      }
    },
    saveItem(key: string, entry: ColdHistoryMetadata, item: RuntimeItem): void {
      const entryBytes = estimateItemBytes(item);
      if (entryBytes <= MAX_ENTRY_BYTES) {
        save(key, { ...entry, bytes: entryBytes, item: cloneValue(item) });
      }
    },
    clear(): void {
      entries.clear();
      tips.clear();
      bytes = 0;
    },
  };
}

export function coldTailPage(
  entry: ColdHistoryEntry | undefined,
  params: PageParams,
): PageResult | undefined {
  if (!entry || !Array.isArray(entry.tail)) return undefined;
  if (typeof params.through_seq === "number" && params.through_seq > 0) {
    const from = typeof params.from_seq === "number" ? params.from_seq : 1;
    if (entry.complete || (typeof entry.prefixMaxSeq === "number" && from > entry.prefixMaxSeq)) {
      return page(entry.tail, params, entry);
    }
    return undefined;
  }
  if (params.after_seq != null) {
    if (params.after_seq >= entry.toSeq) return page([], params, entry);
    if (
      entry.complete ||
      (typeof entry.prefixMaxSeq === "number" && params.after_seq >= entry.prefixMaxSeq)
    ) {
      return page(entry.tail, params, entry);
    }
    return undefined;
  }
  const beforeSeq = typeof params.before_seq === "number" && params.before_seq > 0 ? params.before_seq : 0;
  if (beforeSeq > 0) {
    if (entry.complete) return page(entry.tail, params, entry);
    if (beforeSeq === 1 && typeof entry.minSeq === "number" && entry.minSeq >= 1) {
      return { items: [], has_more: false, history: entry.history, to_seq: 0 };
    }
    if (typeof entry.prefixMaxSeq !== "number" || beforeSeq <= entry.prefixMaxSeq) return undefined;
  }
  if (entry.complete) return page(entry.tail, params, entry);
  if (typeof entry.prefixMaxSeq !== "number") return undefined;
  const tailBefore = beforeSeq > 0 ? entry.tail.filter((it) => it.seq < beforeSeq) : entry.tail;
  if (!tailBefore.length || tailBefore[0]!.seq <= entry.prefixMaxSeq) return undefined;
  const result = page(entry.tail, params, entry);
  // A partial tail can answer only when page() over the full history is proven to stay within tailBefore.
  if (!(typeof params.turns === "number" && params.turns > 0)) {
    const limit = typeof params.limit === "number" && params.limit > 0 ? Math.min(params.limit, 500) : 80;
    if (result.has_more) return result;
    return tailBefore.length >= limit ? { ...result, has_more: true } : undefined;
  }
  const want = Math.min(Math.max(1, Math.floor(params.turns)), 10);
  const maxItems =
    typeof params.limit === "number" && params.limit > 0
      ? Math.min(Math.max(1, Math.floor(params.limit)), 2000)
      : 2000;
  if (countPagePrompts(result.items) >= want || tailBefore.length >= maxItems) {
    return result.has_more ? result : { ...result, has_more: true };
  }
  const noReachablePrefixPrompt =
    entry.prefixPagePrompts === 0 ||
    (typeof entry.prefixPromptDistance === "number" &&
      entry.prefixPromptDistance > 0 &&
      entry.prefixPromptDistance + tailBefore.length > maxItems);
  if (noReachablePrefixPrompt && countPagePrompts(tailBefore) === 0 && hasUserTurnItem(tailBefore)) {
    return result.has_more ? result : { ...result, has_more: true };
  }
  return undefined;
}

// coldTipPage answers, from the tip of an unchanged transcript, the reads that end past it: after_seq at or beyond the
// last seq (the Hub's tail probe; page() would find nothing after it), or the empty older page before seq 1 (the
// history-token probe). Anything that needs items is left to the full read.
export function coldTipPage(entry: ColdHistoryTip | undefined, params: PageParams): PageResult | undefined {
  if (!entry) return undefined;
  if (typeof params.through_seq === "number" && params.through_seq > 0) return undefined;
  if (params.after_seq != null) {
    return params.after_seq >= entry.toSeq && params.after_seq >= entry.lastSeq ? page([], params, entry) : undefined;
  }
  if (params.before_seq === 1 && entry.minSeq >= 1) return page([], params, entry);
  return undefined;
}
