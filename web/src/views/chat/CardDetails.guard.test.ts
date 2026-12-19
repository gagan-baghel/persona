// @vitest-environment node
// Nothing scrolls inside a waiting card (#24195; docs/design/DESIGN_SYSTEM.md 3.10.1, the owner's 2026-12-06 decision
// on the card audit's D4): a long text folds to its first lines and Details opens the whole of it beside the chat
// (CardDetails.tsx). These are the cards that once had a box scrolling inside; none may grow one again. The card area
// as a whole may still scroll (ChatView's dock), and so may a message's fold (fold-scroll.tsx): those are not cards.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/** A box that scrolls by itself: an overflow that scrolls, or the scrolling fold messages use. */
const INNER_SCROLL = /overflow(?:-[xy])?-(?:auto|scroll)\b|overflow(?:X|Y)?:\s*["'](?:auto|scroll)["']|<ScrollFold\b|useFoldScroll\(/;

const whole = (file: string) => readFileSync(join(__dirname, file), "utf8");

/** One function's source in a file holding several kinds of card. */
function part(file: string, name: string): string {
  const src = whole(file);
  const start = src.indexOf(`function ${name}(`);
  if (start < 0) throw new Error(`${name} is not in ${file}`);
  const next = src.slice(start + 1).search(/\n(?:export )?function \w+\(/);
  return next < 0 ? src.slice(start) : src.slice(start, start + 1 + next);
}

const CARDS: [string, () => string][] = [
  ["the tool approval (PermissionCard.tsx)", () => whole("PermissionCard.tsx")],
  ["the terminal's command ask (CommandScreenCard.tsx)", () => whole("CommandScreenCard.tsx")],
  ["the terminal's multi-select question (MultiScreenCard.tsx)", () => whole("MultiScreenCard.tsx")],
  ["the command's input prompt (CommandInputCard.tsx)", () => whole("CommandInputCard.tsx")],
  ["the secret run (SecretCards.tsx)", () => whole("SecretCards.tsx")],
  ["the session review (SessionReviewCard.tsx)", () => whole("SessionReviewCard.tsx")],
  ["the terminal's question (Interactions.tsx PlainScreenCard)", () => part("Interactions.tsx", "PlainScreenCard")],
  ["the Agent's plan (Interactions.tsx PlanCard)", () => part("Interactions.tsx", "PlanCard")],
];

describe("nothing scrolls inside a waiting card (#24195)", () => {
  it.each(CARDS)("%s folds its text instead of scrolling inside", (_, source) => {
    const lines = source().split("\n").filter((line) => INNER_SCROLL.test(line));
    expect(lines, "fold it with CardText / CardFold (views/chat/CardDetails.tsx): its first lines, the whole in Details").toEqual([]);
  });

  it("knows a box that scrolls inside when it sees one", () => {
    expect(INNER_SCROLL.test('<pre className="max-h-48 overflow-auto">')).toBe(true);
    expect(INNER_SCROLL.test('className="max-h-56 overflow-y-auto"')).toBe(true);
    expect(INNER_SCROLL.test("style={{ overflowY: \"auto\" }}")).toBe(true);
    expect(INNER_SCROLL.test("<ScrollFold className={DETAIL_FOLD}>")).toBe(true);
    expect(INNER_SCROLL.test('className="max-h-36 overflow-hidden"')).toBe(false);
  });
});
