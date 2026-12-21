import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import type { ScenePin, SceneShape } from "../../lib/extension-wire";
import { drawScene, sceneBounds, sceneCamera, sceneFaces, sceneGeometry, sceneProjection } from "./scene-geometry";

const scene = JSON.parse(readFileSync("../schema/extension/examples/View.v11-scene-flat.json", "utf8")).sections[0].items[0];

describe("UI 11 scene geometry", () => {
  it("resolves and clamps the default camera", () => {
    expect(sceneCamera()).toEqual({ yaw: 225, pitch: 35, zoom: 1 });
    expect(sceneCamera({ yaw: -90, pitch: 2, zoom: 20 })).toEqual({ yaw: 270, pitch: 10, zoom: 4 });
  });

  it("builds top and side faces for every shape kind, including rounded box corners", () => {
    const shapes: SceneShape[] = [
      { kind: "box", center: [0, 0], size: [1, 2], bottom: 0, top: 1 },
      { kind: "box", center: [0, 0], size: [1, 2], round: 0.2, bottom: 0, top: 1 },
      { kind: "cylinder", center: [0, 0], radius: 1, bottom: 0, top: 1 },
      { kind: "prism", points: [[0, 0], [1, 0], [0, 1]], bottom: 0, top: 1 },
    ];
    const faces = sceneFaces(shapes);
    expect(faces.filter((f) => f.top)).toHaveLength(4);
    expect(faces).toHaveLength(5 + 49 + 25 + 4);
    expect(faces.filter((f) => f.bevel)).toHaveLength(16);
    expect(faces.filter((f) => f.bevel).every((f) => f.points.some((p) => p.h === 1))).toBe(true);
    expect(faces.filter((f) => f.normal).every((f) => Math.abs(Math.hypot(...f.normal!) - 1) < 1e-9)).toBe(true);
  });

  it("draws a wall-marked box as an ordinary box when the app has no cutaway", () => {
    const wall: SceneShape = { kind: "box", center: [0, 0], size: [4, 0.1], bottom: 0, top: 2.5, wall: true };
    expect(sceneFaces([wall])).toEqual(sceneFaces([{ ...wall, wall: false }]));
  });

  it("fits the merged flat example at every quarter turn without using pins for its bounds", () => {
    const bounds = sceneBounds(scene.shapes);
    expect(bounds.maxX).toBeLessThanOrEqual(8.1);
    for (const yaw of [0, 90, 180, 270, 360]) {
      const project = sceneProjection(bounds, { yaw, pitch: 35, zoom: 1 }, 800, 450);
      for (const face of sceneFaces(scene.shapes)) for (const point of face.points) {
        const p = project(point.x, point.y, point.h);
        expect(p.x).toBeGreaterThanOrEqual(0);
        expect(p.x).toBeLessThanOrEqual(800);
        expect(p.y).toBeGreaterThanOrEqual(0);
        expect(p.y).toBeLessThanOrEqual(450);
      }
    }
  });

  it("fits square-on and diagonal views from their projected extents", () => {
    const bounds = { minX: 0, maxX: 2, minY: 0, maxY: 8, minH: 0, maxH: 1 };
    const corners = [0, 2].flatMap((x) => [0, 8].flatMap((y) => [0, 1].map((h) => ({ x, y, h }))));
    const extents = (yaw: number, zoom = 1) => {
      const project = sceneProjection(bounds, { yaw, pitch: 35, zoom }, 800, 450);
      const points = corners.map((p) => project(p.x, p.y, p.h));
      const xs = points.map((p) => p.x), ys = points.map((p) => p.y);
      return { width: Math.max(...xs) - Math.min(...xs), height: Math.max(...ys) - Math.min(...ys), center: project(1, 4, 0.5) };
    };
    const square = extents(0), diagonal = extents(45), zoomed = extents(0, 2);
    expect(square.width).toBeCloseTo(714.285714, 6);
    expect(square.height).toBeCloseTo(175.562939, 6);
    expect(diagonal.width).toBeCloseTo(582.786301, 6);
    expect(diagonal.height).toBeCloseTo(401.785714, 6);
    expect(square.width).toBeGreaterThan(diagonal.width);
    expect(zoomed.width).toBeCloseTo(square.width * 2, 6);
    expect(zoomed.height).toBeCloseTo(square.height * 2, 6);
    expect(zoomed.center).toMatchObject({ x: 400, y: 225 });
  });

  it("keeps the target centered and zooms around it", () => {
    const bounds = sceneBounds(scene.shapes);
    const cx = (bounds.minX + bounds.maxX) / 2, cy = (bounds.minY + bounds.maxY) / 2, h = (bounds.minH + bounds.maxH) / 2;
    const one = sceneProjection(bounds, { yaw: 225, pitch: 35, zoom: 1 }, 800, 450);
    const two = sceneProjection(bounds, { yaw: 225, pitch: 35, zoom: 2 }, 800, 450);
    expect(one(cx, cy, h)).toMatchObject({ x: 400, y: 225 });
    expect(two(cx, cy, h)).toMatchObject({ x: 400, y: 225 });
    expect(two(bounds.maxX, cy, h).x - 400).toBeCloseTo(2 * (one(bounds.maxX, cy, h).x - 400));
  });

  it("uses finite camera defaults when any camera field is non-finite", () => {
    for (const camera of [{ yaw: NaN }, { yaw: Infinity }, { pitch: NaN }, { zoom: -Infinity }]) {
      const resolved = sceneCamera(camera);
      expect(Number.isFinite(resolved.yaw)).toBe(true);
      expect(Number.isFinite(resolved.pitch)).toBe(true);
      expect(Number.isFinite(resolved.zoom)).toBe(true);
    }
    expect(sceneCamera({ yaw: Infinity, pitch: NaN, zoom: Infinity })).toEqual({ yaw: 225, pitch: 35, zoom: 1 });
  });

  it("drops malformed and non-finite shapes without discarding a valid neighbour", () => {
    const good: SceneShape = { kind: "box", center: [0, 0], size: [1, 1], bottom: 0, top: 1 };
    const malformed = [
      null,
      { ...good, center: null },
      { ...good, size: [1, Infinity] },
      { ...good, bottom: NaN },
      { kind: "cylinder", center: [0, 0], radius: -1, bottom: 0, top: 1 },
      { kind: "prism", points: [], bottom: 0, top: 1, material: "metal" },
      { kind: "prism", points: [[0, 0], [1, 0]], bottom: 0, top: 1 },
      { kind: "prism", points: [[0, 0], [1, 0], null], bottom: 0, top: 1 },
      { kind: "prism", points: [[0, 0], [1, 0], [1e400, 1]], bottom: 0, top: 1 },
    ] as unknown as SceneShape[];
    expect(() => sceneGeometry(malformed)).not.toThrow();
    expect(sceneGeometry(malformed).faces).toEqual([]);
    expect(Object.values(sceneBounds(malformed)).every(Number.isFinite)).toBe(true);
    const mixed = sceneGeometry([good, ...malformed]);
    expect(mixed.faces).toHaveLength(5);
    expect(mixed.faces.every((face) => face.points.every((p) => [p.x, p.y, p.h].every(Number.isFinite)))).toBe(true);
    expect(sceneFaces([{ kind: "prism", points: [], bottom: 0, top: 1, material: "metal" }])).toEqual([]);
    const extreme = sceneBounds([
      { kind: "box", center: [-1e308, 0], size: [1, 1], bottom: 0, top: 1 },
      { kind: "box", center: [1e308, 0], size: [1, 1], bottom: 0, top: 1 },
    ]);
    expect(Number.isFinite(extreme.maxX - extreme.minX)).toBe(true);
  });

  it("never gives Canvas non-finite geometry, rejects invalid colors and bounds texture work to the viewport", () => {
    const gradient = { addColorStop: vi.fn() };
    const linear = vi.fn(() => gradient), radial = vi.fn(() => gradient);
    let drawCalls = 0;
    const context = new Proxy({}, {
      get: (target, key) => {
        if (key === "createLinearGradient") return linear;
        if (key === "createRadialGradient") return radial;
        if (!(key in target)) (target as Record<PropertyKey, unknown>)[key] = vi.fn(() => { drawCalls++; });
        return (target as Record<PropertyKey, unknown>)[key];
      },
      set: (target, key, value) => { (target as Record<PropertyKey, unknown>)[key] = value; return true; },
    }) as CanvasRenderingContext2D;
    const bounds = { minX: -1, maxX: 1, minY: -1, maxY: 1, minH: 0, maxH: 1 };
    const huge = 1e12;
    expect(() => drawScene(context, 800, 450, {
      bounds,
      faces: [
        { points: [], material: "metal", top: true },
        { points: [{ x: Infinity, y: 0, h: 0 }, { x: 0, y: 0, h: 0 }, { x: 0, y: 1, h: 0 }], material: "metal", top: true },
        { points: [{ x: 0, y: 0, h: 0 }, { x: 1, y: 0, h: 0 }, { x: 0, y: 1, h: 0 }], material: "matte", color: 123 as unknown as string, top: true },
        { points: [{ x: -huge, y: -huge, h: 0 }, { x: huge, y: -huge, h: 0 }, { x: huge, y: huge, h: 0 }, { x: -huge, y: huge, h: 0 }], material: "tile", top: true },
      ],
    }, [
      { id: "bad", at: [Infinity, 0], label: "bad", light: { on: true } },
      { id: "ok", at: [0, 0], label: "ok", light: { on: true } },
    ] as ScenePin[], { yaw: 225, pitch: 35, zoom: Infinity }, false)).not.toThrow();
    expect(linear).not.toHaveBeenCalled();
    expect(radial).toHaveBeenCalledTimes(1);
    expect(radial.mock.calls[0].every(Number.isFinite)).toBe(true);
    expect(drawCalls).toBeLessThan(250);
  });
});
