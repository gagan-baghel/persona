import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { fromGCJ02, isShifted, toGCJ02, type LatLon } from "./gcj02";

// The shift onto GCJ-02 tiles (#20774): the AMap extension's conversion, pinned by spec/fixtures/map-tiles/gcj02.json.
const fixture = JSON.parse(readFileSync(new URL("../../../spec/fixtures/map-tiles/gcj02.json", import.meta.url), "utf8")) as {
  cases: { name: string; input: LatLon; expected: LatLon }[];
};

describe("GCJ-02", () => {
  it.each(fixture.cases.map((c) => [c.name, c] as const))("%s", (_, c) => {
    const g = toGCJ02(c.input);
    expect(Math.abs(g.lat - c.expected.lat)).toBeLessThan(1e-8);
    expect(Math.abs(g.lon - c.expected.lon)).toBeLessThan(1e-8);
    expect(isShifted(c.input)).toBe(c.expected.lat !== c.input.lat || c.expected.lon !== c.input.lon);
    // Shifted back, the point is where it was (well under a metre).
    const w = fromGCJ02(g);
    expect(Math.abs(w.lat - c.input.lat)).toBeLessThan(1e-7);
    expect(Math.abs(w.lon - c.input.lon)).toBeLessThan(1e-7);
  });

  it("has cases on both sides of the boxes", () => {
    expect(fixture.cases.some((c) => isShifted(c.input))).toBe(true);
    expect(fixture.cases.some((c) => !isShifted(c.input))).toBe(true);
  });
});
