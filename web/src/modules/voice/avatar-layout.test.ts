// The avatar's layout maths and its display mode kept on the device (avatar-layout.ts): a portrait (the service's
// 448x768), an older service's square, and no size said at all, in each place the page draws it.
import { describe, expect, it } from "vitest";
import {
  AVATAR_BANNER_SHOWN, AVATAR_ENABLED_KEY, AVATAR_MODE_KEY, avatarAspect, avatarPlace, bannerPicture, defaultAvatarMode,
  fillPicture, pipAvatarWindow, readAvatarMode, shownAvatarMode, sideColumnWidth, writeAvatarMode,
} from "./avatar-layout";

const PORTRAIT = { width: 448, height: 768 };
const SQUARE = { width: 512, height: 512 };
const close = (a: number, b: number) => expect(Math.abs(a - b)).toBeLessThan(0.51);

function memory(init: Record<string, string> = {}) {
  const m = new Map(Object.entries(init));
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    map: m,
  };
}

describe("the picture's shape", () => {
  it("is the decoded frame's, else the size said ahead, else a square", () => {
    expect(avatarAspect(null, null)).toBe(1);
    expect(avatarAspect(undefined, PORTRAIT)).toBeCloseTo(7 / 12, 5);
    expect(avatarAspect(SQUARE, PORTRAIT)).toBe(1);
    expect(avatarAspect({ width: 0, height: 768 }, PORTRAIT)).toBeCloseTo(7 / 12, 5);
    expect(avatarAspect({ width: 448, height: 0 }, { width: 0, height: 0 })).toBe(1);
  });
});

describe("the display mode", () => {
  it("defaults to Full screen on a narrow page and Side by side on a wide one, the chosen one winning", () => {
    expect(defaultAvatarMode(true)).toBe("full");
    expect(defaultAvatarMode(false)).toBe("side");
    expect(shownAvatarMode(null, true)).toBe("full");
    expect(shownAvatarMode(null, false)).toBe("side");
    expect(shownAvatarMode("voice", false)).toBe("voice");
    expect(shownAvatarMode("full", false)).toBe("full");
    expect(shownAvatarMode("side", true)).toBe("side");
  });

  it("is kept on the device, an old Show avatar off reads as Voice only, and anything else as no choice", () => {
    const s = memory();
    expect(readAvatarMode(s)).toBeNull();
    writeAvatarMode("side", s);
    expect(s.map.get(AVATAR_MODE_KEY)).toBe("side");
    expect(readAvatarMode(s)).toBe("side");
    writeAvatarMode("voice", s);
    expect(readAvatarMode(s)).toBe("voice");
    expect(readAvatarMode(memory({ [AVATAR_ENABLED_KEY]: "false" }))).toBe("voice");
    expect(readAvatarMode(memory({ [AVATAR_ENABLED_KEY]: "true" }))).toBeNull();
    expect(readAvatarMode(memory({ [AVATAR_ENABLED_KEY]: "false", [AVATAR_MODE_KEY]: "full" }))).toBe("full");
    expect(readAvatarMode(memory({ [AVATAR_MODE_KEY]: "huge" }))).toBeNull();
    expect(readAvatarMode(null)).toBeNull();
    const broken = { getItem: () => { throw new Error("denied"); }, setItem: () => { throw new Error("denied"); } };
    expect(readAvatarMode(broken)).toBeNull();
    expect(() => writeAvatarMode("full", broken)).not.toThrow();
  });

  it("puts the stage over the call, beside it, over the conversation as a banner, or in one row", () => {
    expect(avatarPlace("full", false, false)).toBe("cover");
    expect(avatarPlace("full", false, true)).toBe("cover");
    expect(avatarPlace("side", false, false)).toBe("side");
    expect(avatarPlace("full", true, false)).toBe("cover");
    // a narrow page's card or keyboard: Full screen gives way to the banner for as long as it needs the room
    expect(avatarPlace("full", true, true)).toBe("banner");
    expect(avatarPlace("side", true, false)).toBe("banner");
    expect(avatarPlace("side", true, true)).toBe("banner");
    expect(avatarPlace("voice", true, false)).toBe("row");
    expect(avatarPlace("voice", false, true)).toBe("row");
  });
});

describe("Full screen", () => {
  it("fills a phone's call area with a portrait, cutting a little off its sides", () => {
    const b = fillPicture(390, 790, 448 / 768);
    expect(b.height).toBe(790);
    close(b.width, 460.8);
    close(b.left, -35.4);
    expect(b.top).toBe(0);
  });

  it("shows a portrait whole in a wide window, its edge colour on both sides", () => {
    const b = fillPicture(1030, 800, 448 / 768);
    expect(b.height).toBe(800);
    close(b.width, 466.7);
    close(b.left, (1030 - 466.7) / 2);
    expect(b.top).toBe(0);
  });

  it("shows a square whole on a phone rather than cutting half of it off", () => {
    const b = fillPicture(390, 790, 1);
    expect(b).toEqual({ width: 390, height: 390, left: 0, top: 200 });
  });

  it("treats no size said as a square, and an empty area as nothing", () => {
    expect(fillPicture(390, 790, avatarAspect(null, null))).toEqual(fillPicture(390, 790, 1));
    expect(fillPicture(0, 790, 1)).toEqual({ width: 0, height: 0, left: 0, top: 0 });
    expect(fillPicture(390, 790, Number.NaN)).toEqual(fillPicture(390, 790, 1));
  });
});

describe("Side by side", () => {
  it("gives a wide window's portrait a column 30-40% wide that it fills", () => {
    const w = sideColumnWidth(1030, 776, 448 / 768);
    expect(w).toBe(412); // 40%: the portrait at full height would be 453 px wide
    const b = fillPicture(w, 776, 448 / 768);
    expect(b.height).toBe(776);
    expect(b.width).toBeGreaterThan(w); // a little off its sides, never bars
    expect(sideColumnWidth(1300, 776, 448 / 768)).toBe(Math.round(776 * (448 / 768))); // between: as wide as it is
    expect(sideColumnWidth(1600, 400, 448 / 768)).toBe(480); // never under 30%
  });

  it("shows a square whole in its column, centred, and no size said as a square", () => {
    const w = sideColumnWidth(1030, 776, 1);
    expect(w).toBe(412);
    expect(fillPicture(w, 776, 1)).toEqual({ width: 412, height: 412, left: 0, top: 182 });
    expect(sideColumnWidth(1030, 776, avatarAspect(null, null))).toBe(w);
    expect(sideColumnWidth(0, 776, 1)).toBe(0);
  });

  it("cuts a narrow page's banner from the portrait's top down to its face and shoulders", () => {
    const b = bannerPicture(390, 300, 448 / 768);
    expect(b.top).toBe(0);
    close(b.height, 300 / AVATAR_BANNER_SHOWN);
    close(b.width, (300 / AVATAR_BANNER_SHOWN) * (448 / 768));
    close(b.left, (390 - b.width) / 2);
    // the compact banner while a card or the keyboard needs the room: the same cut, smaller
    const c = bannerPicture(390, 132, 448 / 768);
    expect(c.top).toBe(0);
    close(c.height / 132, 1 / AVATAR_BANNER_SHOWN);
  });

  it("shows a square, or no size said, whole and centred in the banner", () => {
    expect(bannerPicture(390, 300, 1)).toEqual({ width: 300, height: 300, left: 45, top: 0 });
    expect(bannerPicture(390, 300, avatarAspect(null, null))).toEqual(bannerPicture(390, 300, 1));
  });

  it("never lets a banner's portrait be wider than the page", () => {
    const b = bannerPicture(200, 300, 448 / 768);
    expect(b.width).toBe(200);
    expect(b.top).toBe(0);
  });
});

describe("the Picture-in-Picture window", () => {
  it("is a portrait window of the picture's shape over a row of buttons", () => {
    expect(pipAvatarWindow(448 / 768)).toEqual({ width: 240, height: 411 + 56 });
    expect(pipAvatarWindow(9 / 16)).toEqual({ width: 240, height: 427 + 56 });
    expect(pipAvatarWindow(9 / 21)).toEqual({ width: 240, height: 427 + 56 });
    expect(pipAvatarWindow(1)).toEqual({ width: 240, height: 240 + 56 });
    expect(pipAvatarWindow(avatarAspect(null, null))).toEqual(pipAvatarWindow(1));
  });
});
