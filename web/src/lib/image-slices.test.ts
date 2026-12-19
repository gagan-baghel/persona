import { describe, expect, it } from "vitest";
import {
  chooseSlices,
  fittingPrefix,
  LONG_RATIO,
  MIN_SLICE_SHORT,
  planSlices,
  shortSides,
  shouldSlice,
  SLICE_OVERLAP,
  sliceRanges,
  sliceSteps,
  type SliceEncoder,
  type SliceRect,
} from "./image-slices";

const MAX = 1600;
const LIMITS = { max_side: MAX, image_bytes: 3_750_000 };
const ROOM = { count: 20, bytes: 31 * 1024 * 1024 };

describe("shouldSlice", () => {
  it("keeps the shared thresholds", () => {
    expect([LONG_RATIO, SLICE_OVERLAP, MIN_SLICE_SHORT]).toEqual([2, 48, 720]);
  });

  it("cuts only a picture more than twice as long as it is wide", () => {
    expect(shouldSlice(1000, 2000, MAX)).toBe(false); // exactly 2:1
    expect(shouldSlice(2000, 1000, MAX)).toBe(false);
    expect(shouldSlice(1000, 2001, MAX)).toBe(true);
    expect(shouldSlice(2001, 1000, MAX)).toBe(true);
  });

  it("leaves a strip that is already within max_side once its short side is", () => {
    expect(shouldSlice(700, 1500, MAX)).toBe(false);
    expect(shouldSlice(300, 1600, MAX)).toBe(false);
    expect(shouldSlice(300, 1601, MAX)).toBe(true);
  });

  it("leaves ordinary photos and screens alone", () => {
    expect(shouldSlice(4032, 3024, MAX)).toBe(false);
    expect(shouldSlice(1170, 2532, MAX)).toBe(true); // a phone screenshot is long (2.16:1)
    expect(shouldSlice(1080, 2160, MAX)).toBe(false); // 2:1
    expect(shouldSlice(0, 4000, MAX)).toBe(false);
  });

  it("scales the short side down to max_side before comparing", () => {
    // 4000 × 9000: s0 = 1600, k = 0.4, the long side 3600 > 1600
    expect(shouldSlice(4000, 9000, MAX)).toBe(true);
  });
});

describe("sliceRanges and planSlices", () => {
  it("cuts a 1080 × 8400 capture into six 1080 × 1600 slices, the last against the bottom", () => {
    expect(sliceRanges(8400, 1080, 1080, MAX)).toEqual([
      { start: 0, length: 1600 },
      { start: 1552, length: 1600 },
      { start: 3104, length: 1600 },
      { start: 4656, length: 1600 },
      { start: 6208, length: 1600 },
      { start: 6800, length: 1600 },
    ]);
    const rects = planSlices(1080, 8400, 1080, MAX);
    expect(rects.map((r) => [r.width, r.height])).toEqual(Array(6).fill([1080, 1600]));
    expect(rects.every((r) => r.sx === 0 && r.sw === 1080)).toBe(true);
  });

  it("cuts a wide picture left to right", () => {
    const rects = planSlices(8400, 1080, 1080, MAX);
    expect(rects.map((r) => r.sx)).toEqual([0, 1552, 3104, 4656, 6208, 6800]);
    expect(rects.every((r) => r.sy === 0 && r.sh === 1080 && r.sw === 1600 && r.width === 1600 && r.height === 1080)).toBe(true);
  });

  it("scales a wider source: 2160 × 16800 at 1600 is eight 1600 × 1600 slices", () => {
    // k = 1600 / 2160: Ls = 2160 source pixels, the overlap ceil(48 / k) = 65
    expect(sliceRanges(16800, 2160, 1600, MAX).map((r) => r.start)).toEqual([0, 2095, 4190, 6285, 8380, 10475, 12570, 14640]);
    expect(planSlices(2160, 16800, 1600, MAX).every((r) => r.width === 1600 && r.height === 1600 && r.sh === 2160)).toBe(true);
  });

  it("gives one piece the whole length when it fits in one", () => {
    expect(sliceRanges(2300, 1080, 720, MAX)).toEqual([{ start: 0, length: 2300 }]);
    expect(planSlices(1080, 2300, 720, MAX)).toEqual([{ sx: 0, sy: 0, sw: 1080, sh: 2300, width: 720, height: 1533 }]);
  });

  it("always overlaps neighbours by at least 48 output pixels, ends at the far edge and keeps every slice within max_side", () => {
    const sizes: [number, number][] = [];
    for (const short of [300, 719, 720, 1080, 1170, 1179, 1440, 1600, 2160, 3000])
      for (const ratio of [2.01, 2.5, 3.33, 7.77, 12.3, 40]) sizes.push([short, Math.round(short * ratio)]);
    for (const [short, long] of sizes) {
      if (!shouldSlice(short, long, MAX)) continue;
      for (const s of shortSides(Math.min(short, MAX))) {
        const k = s / short;
        const ranges = sliceRanges(long, short, s, MAX);
        const at = `${short} × ${long} at ${s}`;
        expect(ranges[0].start, at).toBe(0);
        expect(ranges.at(-1)!.start + ranges.at(-1)!.length, at).toBe(long);
        for (let i = 1; i < ranges.length; i++) {
          const overlap = ranges[i - 1].start + ranges[i - 1].length - ranges[i].start;
          expect(overlap * k, at).toBeGreaterThanOrEqual(SLICE_OVERLAP - 1e-9);
          expect(ranges[i].length, at).toBe(ranges[0].length);
        }
        for (const rect of planSlices(short, long, s, MAX)) {
          expect(rect.width, at).toBe(s);
          expect(rect.height, at).toBeLessThanOrEqual(MAX);
        }
      }
    }
  });
});

describe("shortSides and sliceSteps", () => {
  it("tries narrower sides down to 720, never below, never twice", () => {
    expect(shortSides(1080)).toEqual([1080, 864, 720]);
    expect(shortSides(1600)).toEqual([1600, 1280, 720]);
    expect(shortSides(880)).toEqual([880, 720]);
    expect(shortSides(800)).toEqual([800, 720]);
    expect(shortSides(720)).toEqual([720]);
    expect(shortSides(600)).toEqual([600]);
  });

  it("lowers the quality first, then the resolution", () => {
    expect(sliceSteps(1080)).toEqual([
      { short: 1080, quality: 0.75 },
      { short: 1080, quality: 0.6 },
      { short: 864, quality: 0.6 },
      { short: 720, quality: 0.6 },
    ]);
    expect(sliceSteps(600)).toEqual([{ short: 600, quality: 0.75 }, { short: 600, quality: 0.6 }]);
  });
});

describe("fittingPrefix", () => {
  it("takes slices in order while both the count and the bytes allow", () => {
    expect(fittingPrefix([10, 10, 10], { count: 5, bytes: 100 })).toBe(3);
    expect(fittingPrefix([10, 10, 10], { count: 2, bytes: 100 })).toBe(2);
    expect(fittingPrefix([10, 50, 10], { count: 5, bytes: 40 })).toBe(1);
    expect(fittingPrefix([10], { count: 0, bytes: 100 })).toBe(0);
  });
});

describe("chooseSlices", () => {
  /** An encoder whose slices weigh `size(rect, quality)` bytes; base64 is 4/3 of that. Records every slice it encodes. */
  function encoder(size: (rect: SliceRect, quality: number) => number) {
    const calls: { width: number; height: number; quality: number }[] = [];
    const encode: SliceEncoder = async (rect, quality) => {
      calls.push({ width: rect.width, height: rect.height, quality });
      const bytes = size(rect, quality);
      return { mime: "image/jpeg", data: "x".repeat(Math.ceil(bytes / 3) * 4), bytes };
    };
    return { encode, calls };
  }

  it("takes every slice at s0 and 0.75 when the message has room", async () => {
    const { encode, calls } = encoder(() => 300);
    const choice = await chooseSlices(1080, 8400, LIMITS, ROOM, encode);
    expect(choice).toMatchObject({ kind: "all", total: 6 });
    expect(choice?.kind === "all" && choice.slices.length).toBe(6);
    expect(calls).toEqual(Array(6).fill({ width: 1080, height: 1600, quality: 0.75 }));
  });

  it("drops to 0.6 when a slice is over image_bytes at 0.75, and gives up the first try at that slice", async () => {
    const { encode, calls } = encoder((_, q) => (q > 0.7 ? LIMITS.image_bytes + 1 : 1000));
    const choice = await chooseSlices(1080, 8400, LIMITS, ROOM, encode);
    expect(choice).toMatchObject({ kind: "all", total: 6 });
    expect(calls.filter((c) => c.quality === 0.75)).toHaveLength(1);
    expect(calls.filter((c) => c.quality === 0.6)).toHaveLength(6);
  });

  it("then narrows the slices when they are too heavy together", async () => {
    // 1080-wide slices are 1200 base64 characters each at any quality, 864-wide 800: 6 × 1200 > 6000 ≥ 5 × 800
    const { encode, calls } = encoder((rect) => (rect.width > 1000 ? 900 : 600));
    const choice = await chooseSlices(1080, 8400, LIMITS, { count: 20, bytes: 6000 }, encode);
    expect(choice).toMatchObject({ kind: "all", total: 5 });
    expect(calls.at(-1)).toEqual({ width: 864, height: 1600, quality: 0.6 });
    expect(choice?.kind === "all" && choice.slices.length).toBe(5);
  });

  it("narrows the slices when the message cannot take that many, without encoding the steps that cannot fit", async () => {
    const { encode, calls } = encoder(() => 300);
    const choice = await chooseSlices(1080, 8400, LIMITS, { count: 5, bytes: ROOM.bytes }, encode);
    expect(choice).toMatchObject({ kind: "all", total: 5 });
    expect(calls).toEqual(Array(5).fill({ width: 864, height: 1600, quality: 0.6 }));
  });

  it("sends the first slices of the last step that fit, and says how many there were", async () => {
    const { encode, calls } = encoder(() => 300);
    const choice = await chooseSlices(1080, 8400, LIMITS, { count: 3, bytes: ROOM.bytes }, encode);
    // 720 wide: Ls = 2400, the overlap 72, four slices
    expect(choice).toMatchObject({ kind: "prefix", total: 4 });
    expect(choice?.kind === "prefix" && choice.slices.length).toBe(3);
    expect(calls).toEqual(Array(3).fill({ width: 720, height: 1600, quality: 0.6 }));
  });

  it("stops the prefix at the bytes the message has left", async () => {
    const { encode } = encoder(() => 300); // 400 base64 characters each
    const choice = await chooseSlices(1080, 8400, LIMITS, { count: 20, bytes: 1000 }, encode);
    expect(choice).toMatchObject({ kind: "prefix", total: 4 });
    expect(choice?.kind === "prefix" && choice.slices.length).toBe(2);
  });

  it("reports why none fits: no picture left in the count, or not even one slice's bytes", async () => {
    const { encode: none, calls } = encoder(() => 300);
    expect(await chooseSlices(1080, 8400, LIMITS, { count: 0, bytes: ROOM.bytes }, none)).toEqual({ kind: "none", why: "count", total: 4 });
    expect(calls).toEqual([]);
    const { encode } = encoder(() => 300);
    expect(await chooseSlices(1080, 8400, LIMITS, { count: 20, bytes: 100 }, encode)).toEqual({ kind: "none", why: "bytes", total: 4 });
    const { encode: heavy } = encoder(() => LIMITS.image_bytes + 1);
    expect(await chooseSlices(1080, 8400, LIMITS, ROOM, heavy)).toEqual({ kind: "none", why: "bytes", total: 4 });
  });

  it("gives up when a slice cannot be encoded", async () => {
    expect(await chooseSlices(1080, 8400, LIMITS, ROOM, async () => null)).toBeNull();
  });

  it("cuts a wide picture into slices as tall as its short side", async () => {
    const { encode, calls } = encoder(() => 300);
    expect(await chooseSlices(8400, 1080, LIMITS, ROOM, encode)).toMatchObject({ kind: "all", total: 6 });
    expect(calls[0]).toEqual({ width: 1600, height: 1080, quality: 0.75 });
  });
});
