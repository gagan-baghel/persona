import type { FeedItem } from "./feed";
import type { ChatLine } from "./turns";
import { timeOrNaN as time } from "./times";

type QuietRound = Extract<ChatLine, { kind: "supervision" }>;
export interface BackgroundActivityRound {
  line: QuietRound;
  feed: FeedItem[];
}

const ROUND_FEED: ReadonlySet<FeedItem["kind"]> = new Set(["task", "routed", "answered"]);

/** A round in Background activity: quiet supervision, or any round lib/main-chat-fold.ts classified (both mark `activity`). */
function isBackgroundRound(line: ChatLine): line is QuietRound {
  return line.kind === "supervision" && (line.activity === true || line.foldCategory !== undefined);
}

/** Feed written during a background round: [its first input, the next real input). Owner answer relays and other cards never move. */
function inRound(item: FeedItem, line: QuietRound): boolean {
  if (!ROUND_FEED.has(item.kind)) return false;
  if (item.kind === "routed" && item.body?.relay === "answer") return false;
  const at = time(item.at);
  // Missing boundaries parse as NaN. Only the far boundary may be open.
  return at >= time(line.start) && !(at >= time(line.until));
}

/** Split before disclosure or day dividers: hidden rounds and their cards never create an empty main-timeline row/day. */
export function splitBackgroundActivity(lines: ChatLine[], feed: FeedItem[], from?: number): {
  timeline: ChatLine[];
  timelineFeed: FeedItem[];
  activity: BackgroundActivityRound[];
} {
  const timeline: ChatLine[] = [];
  const activity: BackgroundActivityRound[] = [];
  const hidden = new Set<string>();
  for (const line of lines) {
    if (!isBackgroundRound(line)) {
      timeline.push(line);
      continue;
    }
    const cards = feed.filter((item) => (from === undefined || time(item.at) >= from) && inRound(item, line));
    for (const item of cards) hidden.add(item.id);
    activity.push({ line, feed: cards });
  }
  return {
    timeline,
    timelineFeed: hidden.size ? feed.filter((item) => !hidden.has(item.id)) : feed,
    activity,
  };
}
