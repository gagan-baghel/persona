// In-conversation search (docs/web/web.md "Search in chat", Android ChatSearch.kt, parity N26): where a hit sits in the
// chat's lines, for going to it; paging back and fetching the folded work for the search. The matching itself is
// chat-search-match.ts, which only the search panel loads (off the first screen).
import type { Item } from "./types";
import { sortItems, type ChatLine, type Segment, type Step } from "./turns";
import type { WorkNode } from "./work-groups";

export type SearchCategory = "text" | "quoted" | "thinking" | "tool_name" | "tool_input" | "tool_output" | "event";

/** One match: the item, what of it matched, the text around the first match. */
export interface ChatSearchHit {
  itemId: string;
  category: SearchCategory;
  snippet: string;
  /** [start, end) offsets of every match in the snippet (UTF-16, as the DOM counts). */
  ranges: [number, number][];
}

export interface ChatSearchResults {
  hits: ChatSearchHit[];
  /** More matched than SEARCH_LIMIT. */
  truncated: boolean;
}

/** The items a step draws (a tool call: its call, result and pictures). */
export function stepItemIds(step: Step): string[] {
  return step.kind === "tool" ? [step.use.id, ...(step.result ? [step.result.id] : []), ...step.images.map((i) => i.id)] : [step.item.id];
}

/** The items under work nodes, nested groups included. */
export function nodeItemIds(nodes: WorkNode[]): string[] {
  return nodes.flatMap((n) => (n.kind === "group" ? nodeItemIds(n.children) : stepItemIds(n.step)));
}

/** The items an exchange can reveal, including work still folded into it. A deferred SegmentView uses the same list
 *  as the chat's search landing, so its lightweight placeholder never hides the requested target. */
export function segmentItemIds(s: Segment): string[] {
  return [...(s.user ? [s.user.id, ...(s.user.rawInput ?? s.user.images).map((i) => i.id)] : []), ...s.steps.flatMap(stepItemIds), ...(s.answer ? [s.answer.id] : []), ...s.folds.map((f) => f.id)];
}

export function lineItemIds(line: ChatLine): string[] {
  switch (line.kind) {
    case "supervision":
      return line.lines.flatMap(lineItemIds);
    case "segment":
      return segmentItemIds(line.seg);
    case "recaps":
      return line.items.map((i) => i.id);
    default:
      return [line.item.id];
  }
}

/** The line a hit is on: the one that draws it (the work a wake started is its own exchange's line, #9140), else the line
 *  of the nearest item before it that a line draws (another block of your message, a notice folded into a compaction). */
export function lineOfItem(lines: ChatLine[], items: Item[], itemId: string): string | undefined {
  const owner = new Map<string, string>();
  const claim = (l: ChatLine) => lineItemIds(l).forEach((id) => owner.has(id) || owner.set(id, l.id));
  lines.forEach(claim);
  const direct = owner.get(itemId);
  if (direct) return direct;
  let last: string | undefined;
  for (const it of sortItems(items)) {
    if (it.id === itemId) return last;
    last = owner.get(it.id) ?? last;
  }
  return undefined;
}

// The chat can page on demand for search, a jump or a saved reading place.
export function loadEarlierForSearch(options: Parameters<typeof import("./chat-search-history").loadEarlierForSearch>[0]) {
  return import("./chat-search-history").then((m) => m.loadEarlierForSearch(options), () => "load_failed" as const);
}

export const untilStill: typeof import("./chat-search-history").untilStill = (options) =>
  import("./chat-search-history").then((m) => m.untilStill(options), () => "missing" as const);
