// @vitest-environment jsdom
// A message's pictures as one tidy block (the owner, 2026-12-02, plan A): its rows for every count from 1 to 25, the
// lone picture's box, and "+N" on the ninth past nine, which opens the viewer there.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { GRID_MAX, lonePicture, photoGrid, PhotoGrid, type GridPicture } from "./PhotoGrid";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("photoGrid", () => {
  it("lays every count out as full rows, the fuller first, no row longer than three and never more than nine drawn", () => {
    const expected: Record<number, number[]> = { 2: [2], 3: [3], 4: [2, 2], 5: [3, 2], 6: [3, 3], 7: [3, 2, 2], 8: [3, 3, 2], 9: [3, 3, 3] };
    for (let n = 2; n <= 25; n++) {
      const { rows, width, rowHeight } = photoGrid(n);
      expect(rows).toEqual(expected[Math.min(n, GRID_MAX)]);
      expect(rows.reduce((a, b) => a + b, 0)).toBe(Math.min(n, GRID_MAX));
      // never taller than three rows of 104 (318 px), never wider than three 104s
      expect(rows.length * rowHeight + (rows.length - 1) * 3).toBeLessThanOrEqual(318);
      expect(width).toBeLessThanOrEqual(318);
    }
    expect(photoGrid(2)).toMatchObject({ width: 263, rowHeight: 130 });
  });

  it("gives wide photos room while capping tall photos at 240 pixels", () => {
    expect(lonePicture(16 / 10)).toEqual({ width: 240, height: 150 });
    expect(lonePicture(2.5)).toEqual({ width: 300, height: 120 });
    expect(lonePicture(3)).toEqual({ width: 320, height: 107 });
    expect(lonePicture(5)).toEqual({ width: 320, height: 107 });
    expect(lonePicture(1 / 8)).toEqual({ width: 120, height: 240 });
  });

  it.each([undefined, 0, -1, Infinity, NaN])("uses a square placeholder for ratio %s", (ratio) => {
    expect(lonePicture(ratio)).toEqual({ width: 200, height: 200 });
  });
});

describe("PhotoGrid", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });
  const pictures = (n: number, open = vi.fn()): GridPicture[] =>
    Array.from({ length: n }, (_, i) => ({ key: `p${i}`, label: `picture ${i + 1}`, draw: <img alt="" />, open: () => open(i) }));

  it("draws nine of thirteen, the ninth saying how many more and opening the viewer there", () => {
    const open = vi.fn();
    act(() => root.render(<PhotoGrid pictures={pictures(13, open)} />));
    const tiles = [...host.querySelectorAll<HTMLButtonElement>("[data-photo-grid] button")];
    expect(tiles).toHaveLength(9);
    expect(tiles.slice(0, 8).map((b) => b.getAttribute("aria-label"))).toEqual(Array.from({ length: 8 }, (_, i) => `picture ${i + 1}`));
    expect(tiles[8].getAttribute("aria-label")).toBe(t("chat-attachedphotos.more", { count: 5 }));
    expect(tiles[8].textContent).toBe("+5");
    act(() => tiles[8].click());
    expect(open).toHaveBeenCalledWith(8);
    // three rows of three, each as wide as the block
    expect([...host.querySelectorAll("[data-photo-grid] > div")].map((row) => row.children.length)).toEqual([3, 3, 3]);
  });

  it("draws one picture at its shape, nine without a count, and nothing for none", () => {
    act(() => root.render(<PhotoGrid pictures={[{ ...pictures(1)[0], ratio: 3 }]} />));
    const lone = host.querySelector<HTMLElement>("[data-photo-grid]")!;
    expect([lone.style.width, lone.style.maxWidth]).toEqual(["320px", "100%"]);
    expect(lone.style.aspectRatio).toBe("320 / 107");
    act(() => root.render(<PhotoGrid pictures={pictures(9)} />));
    expect(host.querySelector("[data-photo-grid] span")).toBeNull();
    act(() => root.render(<PhotoGrid pictures={[]} />));
    expect(host.querySelector("[data-photo-grid]")).toBeNull();
  });
});
