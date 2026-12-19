// The chart engine's smooth lines and hover read-out placement (#27942): the curve goes through every point and never
// past a pair of neighbours (no invented peak or dip, a percent stays within 0–100), a line read-out lists the highest
// value first, and the card stays beside the crosshair, flipping left only at the right edge.
import { describe, expect, it } from "vitest";
import { curvePath, readoutOrder, tipTransform, tipWidth } from "./extension-chart-shape";

type Seg = { from: [number, number]; c1: [number, number]; c2: [number, number]; to: [number, number] };

/** The path's cubic pieces, each with the point it starts from. */
function pieces(d: string): Seg[] {
  const nums = (s: string) => s.trim().split(/[\s,]+/).map(Number);
  const [head, ...rest] = d.split("C");
  let from = nums(head.slice(1)) as [number, number];
  return rest.map((part) => {
    const [a, b, c, e, f, g] = nums(part);
    const seg: Seg = { from, c1: [a, b], c2: [c, e], to: [f, g] };
    from = [f, g];
    return seg;
  });
}

const at = (s: Seg, t: number): [number, number] => {
  const u = 1 - t;
  const p = (i: 0 | 1) => u * u * u * s.from[i] + 3 * u * u * t * s.c1[i] + 3 * u * t * t * s.c2[i] + t * t * t * s.to[i];
  return [p(0), p(1)];
};

const xsOf = (n: number, w = 600) => Array.from({ length: n }, (_, i) => 6 + (i * (w - 12)) / (n - 1));
// a busy computer's half-hours: spikes, a flat run, both ends of the axis
const spiky = [40, 42, 65, 27, 20, 13, 24, 40, 30, 9, 9, 9, 100, 0, 100, 55, 56, 0];

describe("curvePath", () => {
  it("passes through every point", () => {
    const xs = xsOf(spiky.length);
    const segs = pieces(curvePath(xs, spiky));
    expect(segs).toHaveLength(spiky.length - 1);
    expect(segs[0].from).toEqual([+xs[0].toFixed(1), spiky[0]]);
    segs.forEach((s, i) => expect(s.to).toEqual([+xs[i + 1].toFixed(1), spiky[i + 1]]));
  });

  it("stays between each pair of neighbours, so it never leaves 0–100 or draws a peak the data lacks", () => {
    const xs = xsOf(spiky.length);
    for (const s of pieces(curvePath(xs, spiky))) {
      const lo = Math.min(s.from[1], s.to[1]);
      const hi = Math.max(s.from[1], s.to[1]);
      for (let t = 0; t <= 1; t += 1 / 64) {
        const [x, y] = at(s, t);
        // one decimal of rounding in the path data
        expect(y).toBeGreaterThanOrEqual(lo - 0.1);
        expect(y).toBeLessThanOrEqual(hi + 0.1);
        expect(x).toBeGreaterThanOrEqual(s.from[0] - 0.1);
        expect(x).toBeLessThanOrEqual(s.to[0] + 0.1);
      }
    }
  });

  it("keeps a flat run flat and a turning point level", () => {
    const xs = xsOf(5);
    const flat = pieces(curvePath(xs, [9, 9, 9, 9, 9]));
    for (const s of flat) expect([s.c1[1], s.c2[1]]).toEqual([9, 9]);
    // the peak at the middle point leaves it level on both sides
    const peak = pieces(curvePath(xs, [10, 20, 80, 20, 10]));
    expect(peak[1].c2[1]).toBe(80);
    expect(peak[2].c1[1]).toBe(80);
  });

  it("draws two points as a straight line, one as a lone move, none as nothing", () => {
    const [s] = pieces(curvePath([0, 30], [0, 30]));
    expect(s.c1).toEqual([10, 10]);
    expect(s.c2).toEqual([20, 20]);
    expect(curvePath([4], [7])).toBe("M4,7");
    expect(curvePath([], [])).toBe("");
  });

  it("traces the same curve backwards (an area's lower edge), and continues a path with L", () => {
    const xs = xsOf(spiky.length);
    const fwd = pieces(curvePath(xs, spiky));
    const back = curvePath([...xs].reverse(), [...spiky].reverse(), "L");
    expect(back.startsWith("L")).toBe(true);
    const rev = pieces(`M${back.slice(1)}`);
    rev.forEach((s, i) => {
      const f = fwd[fwd.length - 1 - i];
      expect(s.c1).toEqual(f.c2);
      expect(s.c2).toEqual(f.c1);
      expect(s.to).toEqual(f.from);
    });
  });
});

describe("readoutOrder", () => {
  const names = ["alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf"];

  it("lists lines from the highest value down", () => {
    expect(readoutOrder([2, 5, 6, 47, 93, 11, 16], names, true)).toEqual([4, 3, 6, 5, 2, 1, 0]);
  });

  it("orders equal values by name, and leaves out a series with no point there", () => {
    expect(readoutOrder([5, undefined, 5, 9], ["zulu", "x", "kilo", "lima"], true)).toEqual([3, 2, 0]);
  });

  it("keeps the drawing order where the marks are not stacked by value", () => {
    expect(readoutOrder([2, undefined, 6, 1], names, false)).toEqual([0, 2, 3]);
  });
});

describe("the read-out's place", () => {
  it("sits right of the crosshair while it fits", () => {
    expect(tipTransform(100, 600, 150)).toBe("translate3d(110px,0,0)");
  });

  it("flips left of the crosshair near the right edge, by its own width", () => {
    expect(tipTransform(500, 600, 150)).toBe("translate3d(calc(490px - 100%),0,0)");
  });

  it("stays inside a box too narrow for either side", () => {
    expect(tipTransform(200, 300, 200)).toBe("translate3d(0px,0,0)");
    expect(tipTransform(120, 300, 200)).toBe("translate3d(100px,0,0)");
  });

  it("estimates its width from the widest row, with long names cut", () => {
    const short = tipWidth("18:14", [["alpha", "93 %"]]);
    const long = tipWidth("18:14", [["a computer with a very long name indeed", "93 %"]]);
    expect(short).toBeGreaterThanOrEqual(96);
    expect(long).toBeGreaterThan(short);
    expect(long).toBeLessThan(260);
  });
});
