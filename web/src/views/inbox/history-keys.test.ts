import { describe, expect, it } from "vitest";
import { nextRow } from "./history-keys";

const rows = ["a", "b", "c"];

describe("walking the History list", () => {
  it("moves one row at a time, in the order the list drew them", () => {
    expect(nextRow(rows, "a", "ArrowDown")).toBe("b");
    expect(nextRow(rows, "b", "ArrowDown")).toBe("c");
    expect(nextRow(rows, "c", "ArrowUp")).toBe("b");
  });

  it("starts at the near end when the reader was not on a row", () => {
    expect(nextRow(rows, null, "ArrowDown")).toBe("a");
    expect(nextRow(rows, undefined, "ArrowUp")).toBe("c");
  });

  it("stops at both ends rather than wrapping, so a held key cannot loop the list", () => {
    expect(nextRow(rows, "c", "ArrowDown")).toBeUndefined();
    expect(nextRow(rows, "a", "ArrowUp")).toBeUndefined();
  });

  it("has nowhere to go in an empty list", () => {
    expect(nextRow([], null, "ArrowDown")).toBeUndefined();
    expect(nextRow([], "a", "ArrowUp")).toBeUndefined();
  });

  it("treats a row it does not hold as being outside the list (a row the filter just dropped)", () => {
    expect(nextRow(rows, "gone", "ArrowDown")).toBe("a");
  });
});
