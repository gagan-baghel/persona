// The value axis of a line far from zero, a donut's words in the hole and a line's dots (health charts: a week of
// weigh-ins, a resting heart rate, the day's calories).
import { describe, expect, it } from "vitest";
import { centerLines, dotsFit } from "./extension-chart-shape";
import { linear, niceTicks, valueAxis } from "./extension-ui-presentation";

describe("valueAxis", () => {
  it("hugs a weight that moves within a kilogram and a half instead of starting at zero", () => {
    const a = valueAxis(67.4, 68.6, "line");
    expect(a.lo).toBeGreaterThan(60);
    expect(a.lo).toBeLessThanOrEqual(67.4);
    expect(a.hi).toBeGreaterThanOrEqual(68.6);
    expect(a.ticks).toEqual([67, 67.5, 68, 68.5, 69]);
    // the points take most of the plot's height, not a sliver at its top
    expect((68.6 - 67.4) / (a.hi - a.lo)).toBeGreaterThan(0.5);
  });

  it("hugs a resting heart rate with round ticks", () => {
    const a = valueAxis(56, 62, "line");
    expect(a).toEqual({ lo: 54, hi: 64, ticks: [54, 56, 58, 60, 62, 64] });
  });

  it("keeps two ticks for a compact chart", () => {
    const a = valueAxis(67.4, 68.6, "line", 2);
    expect(a.lo).toBeGreaterThan(60);
    expect(a.ticks.length).toBeLessThanOrEqual(4);
  });

  it("keeps a compact axis (two ticks) off zero: 1.1–2.1 does not round out to 0–3", () => {
    const up = valueAxis(1.1, 2.1, "line", 2);
    expect(up.lo).toBeGreaterThan(0);
    expect(up.lo).toBeLessThanOrEqual(1.1);
    expect(up.hi).toBeGreaterThanOrEqual(2.1);
    expect(up.ticks.every((v) => v > 0)).toBe(true);
    const down = valueAxis(-2.1, -1.1, "line", 2);
    expect(down.hi).toBeLessThan(0);
    expect(down.hi).toBeGreaterThanOrEqual(-1.1);
    expect(down.lo).toBeLessThanOrEqual(-2.1);
    expect(down.ticks.every((v) => v < 0)).toBe(true);
    // a weight in a card, too
    const kg = valueAxis(67.4, 68.6, "line", 2);
    expect(kg.lo).toBeGreaterThan(60);
  });

  it("never crosses zero whatever the tick count", () => {
    for (const count of [1, 2, 3, 4, 6]) {
      for (const [lo, hi] of [[1.1, 2.1], [0.51, 1], [56, 62], [998, 1003]]) {
        expect(valueAxis(lo, hi, "line", count).lo).toBeGreaterThan(0);
        expect(valueAxis(-hi, -lo, "line", count).hi).toBeLessThan(0);
      }
    }
  });

  it("keeps zero for a line close to it or crossing it", () => {
    expect(valueAxis(2, 93, "line")).toEqual(niceTicks(2, 93));
    expect(valueAxis(6000, 12000, "line")).toEqual(niceTicks(6000, 12000)); // as far from zero as it spreads
    expect(valueAxis(-3, 5, "line")).toEqual(niceTicks(-3, 5));
    expect(valueAxis(0, 8, "line").lo).toBe(0);
  });

  it("always starts bars and areas at zero, however narrow their values", () => {
    for (const kind of ["bar", "area"]) {
      expect(valueAxis(67.4, 68.6, kind)).toEqual(niceTicks(67.4, 68.6));
      expect(valueAxis(67.4, 68.6, kind).lo).toBe(0);
    }
  });

  it("never crosses zero when it pads, for values below zero too", () => {
    const up = valueAxis(0.9, 1, "line");
    expect(up.lo).toBeGreaterThanOrEqual(0);
    const down = valueAxis(-68.6, -67.4, "line");
    expect(down.hi).toBeLessThanOrEqual(0);
    expect(down.lo).toBeLessThanOrEqual(-68.6);
    expect(down.hi).toBeLessThan(-60);
  });

  it("puts a flat line in the middle of a small range around it", () => {
    const a = valueAxis(68, 68, "line");
    expect(a.lo).toBeLessThan(68);
    expect(a.hi).toBeGreaterThan(68);
    expect(a.lo).toBeGreaterThan(50);
  });

  it("falls back to the plain axis for numbers that are not finite", () => {
    expect(valueAxis(Number.NaN, 5, "line")).toEqual(niceTicks(Number.NaN, 5));
  });

  it("never returns a NaN or non-terminating axis for extreme, equal, or non-finite inputs", () => {
    // Hub-valid extreme finite readings whose span, rounded bounds, or ulp step would overflow/underflow/stall.
    const cases: readonly (readonly [number, number])[] = [
      [-1e308, 1e308],
      [0, 1.7e308],
      [-1.7e308, 0],
      [1.75e308, 1.75e308],
      [-1.75e308, -1.75e308],
      [0, 1e-323],
      [-1e-323, 1e-323],
      [1e16, 1e16 + 4],
      [-1e16 - 4, -1e16],
      [1e20, 1e20],
      [-Infinity, Infinity],
      [Number.NaN, Number.NaN],
    ];
    for (const [min, max] of cases) {
      for (const zero of [false, true]) {
        const a = niceTicks(min, max, 4, zero);
        expect(Number.isFinite(a.lo)).toBe(true);
        expect(Number.isFinite(a.hi)).toBe(true);
        expect(a.ticks.length).toBeGreaterThan(0);
        expect(a.ticks.every(Number.isFinite)).toBe(true);
      }
      for (const kind of ["line", "bar"] as const) {
        const v = valueAxis(min, max, kind);
        expect(Number.isFinite(v.lo)).toBe(true);
        expect(Number.isFinite(v.hi)).toBe(true);
        expect(v.ticks.every(Number.isFinite)).toBe(true);
      }
    }
    const y = linear(0, 1, 148, 6);
    expect(y(1.7e308)).toBe(6);
    expect(y(-1e308)).toBe(148);
    expect(Number.isFinite(linear(-1e308, 1e308, 148, 6)(1e308))).toBe(true);
  });
});

describe("centerLines", () => {
  it("puts a number over its unit", () => {
    expect(centerLines("2,250 kcal")).toEqual(["2,250", "kcal"]);
    expect(centerLines("1,830 千卡")).toEqual(["1,830", "千卡"]);
    expect(centerLines("7.5 h")).toEqual(["7.5", "h"]);
  });

  it("keeps words with no unit after a number on one line", () => {
    expect(centerLines("86%")).toEqual(["86%", ""]);
    expect(centerLines("Today")).toEqual(["Today", ""]);
    expect(centerLines("Day 3")).toEqual(["Day 3", ""]);
    expect(centerLines(" 2,250 ")).toEqual(["2,250", ""]);
  });
});

describe("dotsFit", () => {
  it("marks every point of a week on a phone", () => {
    expect(dotsFit(7, 300)).toBe(true);
    expect(dotsFit(30, 300)).toBe(false); // about 10px apart: only the latest
    expect(dotsFit(30, 1000)).toBe(true);
    expect(dotsFit(1, 300)).toBe(false);
  });
});
