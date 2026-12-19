import { describe, expect, it, vi } from "vitest";
import { cardState, focusedCard, focusedCardKey, focusedFirst, requestRoute } from "./card-focus";

describe("card focus", () => {
  const cards = [{ id: "a" }, { id: "b" }, { id: "c" }];
  it("moves the tapped card to the front and keeps the others' order", () => {
    expect(focusedFirst(cards, "c").map((c) => c.id)).toEqual(["c", "a", "b"]);
  });
  it("returns the same list when the card is first, not there, or none was tapped", () => {
    expect(focusedFirst(cards, "a")).toBe(cards);
    expect(focusedFirst(cards, "gone")).toBe(cards);
    expect(focusedFirst(cards, undefined)).toBe(cards);
  });
  it("reads the card only from the entry that carries it and issues distinct keys per click", () => {
    const first = cardState("b");
    const second = cardState("b");
    expect(focusedCard(first)).toBe("b");
    expect(focusedCardKey(first)).not.toBe(focusedCardKey(second));
    expect(focusedCardKey({ card: "b" })).toBe("b");
    expect(focusedCard(null)).toBeUndefined();
    expect(focusedCardKey(null)).toBeUndefined();
    expect(focusedCard({ overlay: "x" })).toBeUndefined();
  });

  it("advances cardSeq past a preserved history.state.cardSeq after a page reload", () => {
    vi.stubGlobal("history", { state: { card: "b", cardSeq: 999 } });
    try {
      const next = cardState("b");
      expect(next.cardSeq).toBe(1000);
      expect(focusedCardKey(next)).not.toBe(focusedCardKey({ card: "b", cardSeq: 999 }));
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("opens a card where it is answered: its session, a child's parent, a worker's own link (its lead's Team, #5180)", () => {
    const ix = { id: "i", machine_id: "mac", session_id: "s" };
    expect(requestRoute(ix)).toEqual({ name: "session", mid: "mac", sid: "s" });
    expect(requestRoute({ ...ix, folded_under: "p" })).toEqual({ name: "session", mid: "mac", sid: "p" });
    expect(requestRoute({ ...ix, folded_under: "lead", folded_as: "worker" })).toEqual({ name: "session", mid: "mac", sid: "s" });
    expect(requestRoute({ ...ix, session_id: "" })).toEqual({ name: "request", id: "i" });
  });
});
