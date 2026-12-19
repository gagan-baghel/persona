// The file panel's image pinch (#23169): the same zoom model as the chat viewer, only for a pinch / ctrl + wheel.
import { describe, expect, it } from "vitest";
import { IDENTITY } from "../../../lib/image-zoom";
import { fittedIn, pinchView, viewTransform } from "./image-pinch";

const rect = (left: number, top: number, width: number, height: number) => ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON() {} }) as DOMRect;

describe("fittedIn", () => {
  it("reads the 1× box back from a picture drawn zoomed and moved", () => {
    const canvas = rect(100, 50, 400, 300);
    expect(fittedIn(rect(150, 100, 300, 200), canvas, IDENTITY)).toEqual({ fit: { x: 50, y: 50, width: 300, height: 200 }, area: { width: 400, height: 300 } });
    // drawn at 2× moved by (-100, -60): the same fitted box
    expect(fittedIn(rect(50, 40, 600, 400), canvas, { scale: 2, x: -100, y: -60 }).fit).toEqual({ x: 50, y: 50, width: 300, height: 200 });
  });
});

describe("pinchView", () => {
  const fit = { x: 50, y: 50, width: 300, height: 200 },
    area = { width: 400, height: 300 };
  const pinch = { deltaY: -50, deltaMode: 0, ctrlKey: true };

  it("zooms in at the pointer for a pinch, keeping the point under it", () => {
    const v = pinchView(IDENTITY, pinch, { x: 200, y: 150 }, fit, area)!;
    expect(v.scale).toBeGreaterThan(1.5);
    // the picture's middle stays under the pointer
    expect(fit.x + v.x + 150 * v.scale).toBeCloseTo(200);
    expect(fit.y + v.y + 100 * v.scale).toBeCloseTo(150);
  });

  it("leaves a plain wheel to scroll the panel", () => {
    expect(pinchView(IDENTITY, { ...pinch, ctrlKey: false }, { x: 200, y: 150 }, fit, area)).toBeNull();
  });

  it("never zooms out past fit or in past 6×", () => {
    expect(pinchView(IDENTITY, { ...pinch, deltaY: 500 }, { x: 200, y: 150 }, fit, area)).toEqual(IDENTITY);
    expect(pinchView(IDENTITY, { ...pinch, deltaY: -5000 }, { x: 200, y: 150 }, fit, area)!.scale).toBe(6);
  });

  it("does nothing before the picture has a size", () => {
    expect(pinchView(IDENTITY, pinch, { x: 0, y: 0 }, { x: 0, y: 0, width: 0, height: 0 }, area)).toBeNull();
  });
});

describe("viewTransform", () => {
  it("draws nothing at fit and the view once zoomed", () => {
    expect(viewTransform(IDENTITY)).toBeUndefined();
    expect(viewTransform({ scale: 2, x: -10, y: 5 })).toBe("translate(-10px, 5px) scale(2)");
  });
});
