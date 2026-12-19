import { describe, expect, it } from "vitest";
import { FOLD_SCROLL, foldFade, moreAbove, moreBelow, scrollsAFold, scrollsBy } from "./fold-scroll";

describe("a fold that scrolls", () => {
  const top = { scrollTop: 0, clientHeight: 240, scrollHeight: 480 };
  const middle = { ...top, scrollTop: 120 };
  const end = { ...top, scrollTop: 240 };

  it("fades while there is more below, not at its end", () => {
    expect(moreBelow(top)).toBe(true);
    expect(moreBelow(middle)).toBe(true);
    expect(moreBelow(end)).toBe(false);
    expect(moreBelow({ scrollTop: 0, clientHeight: 240, scrollHeight: 240 })).toBe(false);
  });

  // #22963: the fade follows where it is scrolled (the owner, 2026-12-05): its top only the bottom, the middle both, its
  // end only the top, and none for a block that does not scroll
  it("fades the edges with more past them, and none when it does not scroll", () => {
    const fade = (b: typeof top) => foldFade(moreAbove(b), moreBelow(b));
    expect(fade(top)).toBe("linear-gradient(180deg,black calc(100% - 28px),transparent)");
    expect(fade(middle)).toBe("linear-gradient(180deg,transparent,black 28px,black calc(100% - 28px),transparent)");
    expect(fade(end)).toBe("linear-gradient(180deg,transparent,black 28px)");
    expect(fade({ scrollTop: 0, clientHeight: 240, scrollHeight: 240 })).toBeUndefined();
    expect(moreAbove(top)).toBe(false);
    expect(moreAbove(middle)).toBe(true);
  });

  it("takes the wheel until its top or end, then the chat scrolls on", () => {
    expect(scrollsBy(top, 40)).toBe(true);
    expect(scrollsBy(top, -40)).toBe(false);
    expect(scrollsBy(middle, -40)).toBe(true);
    expect(scrollsBy(end, 40)).toBe(false);
    expect(scrollsBy(end, -40)).toBe(true);
    expect(scrollsBy(middle, 0)).toBe(false);
  });

  it("is found from where the wheel is, inside the chat only", () => {
    const fold: Element = { closest: () => fold, ...middle } as unknown as Element;
    const chat = { contains: (n: unknown) => n === fold } as unknown as Element;
    const other = { contains: () => false } as unknown as Element;
    expect(scrollsAFold(fold, chat, 40)).toBe(true);
    expect(scrollsAFold(fold, other, 40)).toBe(false);
    expect(scrollsAFold(null, chat, 40)).toBe(false);
    expect(FOLD_SCROLL).toBe("data-fold-scroll");
  });
});
