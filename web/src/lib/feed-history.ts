// Loaded when the transcript reaches beyond the feed tail (scrolling, search or a jump).
import { api, ApiError, enc } from "./api";
import { getFeedState, type FeedPage, type FeedTail } from "./feed";
import { stampedHeaders } from "./manager-choice";
import { timeNs } from "./times";

export async function readEarlierFeed(conversation: string, endpoint: string, tail: FeedTail, earlier: { through: number }, deps: {
  floor: bigint | undefined;
  current: () => boolean;
  revision: () => number;
  apply: (page: FeedPage, readingAt: number) => void;
  refresh: (clearFloor?: string) => void;
}): Promise<void> {
  const headers = stampedHeaders(tail.manager);
  try {
    // At the same timestamp, another page may still have items with lower IDs.
    while (tail.older && !(tail.oldest !== undefined && tail.oldest < earlier.through) && deps.current()) {
      const cursor = tail.older;
      const readingAt = deps.revision();
      const page = await api<FeedPage>(`${endpoint}?older_cursor=${enc(cursor)}&plans=ref`, { headers });
      if (!deps.current()) return;
      if (timeNs(page.clear_floor_at) !== (deps.floor ?? null)) {
        deps.refresh(page.clear_floor_at);
        return;
      }
      if (page.older_cursor === cursor) return;
      tail.older = page.older_cursor;
      if (page.items?.length) tail.oldest = Date.parse(page.items[0].at);
      deps.apply(withUnseenHistory(conversation, page), readingAt);
    }
  } catch (e) {
    // The manager rejects an older cursor if a clear moved its floor while we were away.
    if (deps.current() && e instanceof ApiError && e.status === 400) deps.refresh();
    else throw e;
  }
}

function withUnseenHistory(conversation: string, page: FeedPage): FeedPage {
  const { feeds, plans, taskCards } = getFeedState();
  const heldItems = new Set(feeds[conversation]?.map((item) => item.id));
  const cards = new Map(taskCards[conversation]?.map((card) => [card.id, card]));
  return {
    ...page,
    items: (page.items ?? []).filter((item) => !heldItems.has(item.id)),
    plans: page.plans && Object.fromEntries(Object.entries(page.plans).filter(([id]) => !plans[id])),
    // A historical projection can supply an unseen slot or a strictly newer version of a held one.
    task_cards: page.task_cards?.filter((card) => {
      const previous = cards.get(card.id);
      return !previous || (timeNs(card.updated_at) ?? 0n) > (timeNs(previous.updated_at) ?? 0n);
    }),
  };
}
