// @vitest-environment jsdom
// The graph canvas's walkthrough, bands and inspector (#31932): a grouped `layered` graph drawn in bands (one frame per
// group) and listed by group in the outline; the walkthrough opening on the whole graph, its camera moving only for a
// step out of sight; the inspector's connections, steps and fold; the outline and the canvas showing each other's
// hover; the 125% opening; a card's preview proportions and step count; the phone's sheet. The camera's own rules are
// lib/graph-camera.ts, checked at the end without a canvas.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readView, type UIItem } from "../../lib/extension-ui";
import { t } from "../../i18n";
import { around, farFlight, fitView, fly, freeArea, inSight } from "../../lib/graph-camera";
import { forgetGraphStores, GraphCanvas } from "./ViewBody10";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
// matchMedia answers what each test asks for (none by default: no hover, no phone, no reduced motion)
const media = vi.hoisted(() => ({ on: new Set<string>() }));
vi.hoisted(() => {
  (globalThis as Record<string, unknown>).matchMedia = (q: string) => ({ matches: media.on.has(q), addEventListener() {}, removeEventListener() {} });
});

// A service architecture with groups, made up: one group spans the whole height, two edges skip layers.
const ARCH = {
  sections: [{ items: [{
    type: "graph",
    key: "arch",
    layout: "layered",
    direction: "down",
    nodes: [
      { id: "console", title: "Console", group: "Entry" },
      { id: "monitor", title: "Monitor", group: "Control" },
      { id: "store", title: "Store", group: "Data" },
      { id: "api", title: "API", group: "Control", detail: "Splits a batch into sessions." },
      { id: "triage", title: "Triage", group: "Control" },
      { id: "queue", title: "Queue", group: "Control" },
      { id: "scheduler", title: "Scheduler", group: "Platform" },
      { id: "worker", title: "Worker", group: "Platform" },
      { id: "bench", title: "Workbench", group: "Entry" },
    ],
    edges: [
      { from: "console", to: "api", label: "Preview" },
      { from: "console", to: "bench", label: "Deep link" },
      { from: "monitor", to: "triage" },
      { from: "monitor", to: "queue" },
      { from: "store", to: "queue" },
      { from: "api", to: "queue", label: "Create" },
      { from: "queue", to: "scheduler" },
      { from: "scheduler", to: "worker" },
      { from: "worker", to: "bench" },
    ],
    steps: [
      { title: "1. Preview a batch", detail: "The console asks the API.", nodes: ["console", "api", "queue"], edges: [{ from: "console", to: "api" }, { from: "api", to: "queue" }] },
      { title: "Run it", nodes: ["scheduler", "worker", "bench"], edges: [{ from: "scheduler", to: "worker" }, { from: "worker", to: "bench" }] },
    ],
  }] }],
};
const draw = (view: unknown, over: Partial<UIItem> = {}) => ({ ...readView(view as object).sections[0].items[0], ...over }) as UIItem;

let host: HTMLDivElement;
let root: Root;
const mount = async (item: UIItem, compact = false) => {
  await act(async () => root.render(<GraphCanvas key={item.key} item={item} compact={compact} busy="" onPress={() => {}} />));
  await act(async () => {});
};
const size = (w: number, h: number) => {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(w);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(h);
};
const box = (el: Element) => {
  const s = (el as HTMLElement).style;
  return { x: Number.parseFloat(s.left), y: Number.parseFloat(s.top), w: Number.parseFloat(s.width), h: Number.parseFloat(s.height) };
};
const transformOf = (el: Element | null) =>
  (el as HTMLElement).style.transform.match(/translate\(([-\d.]+)px, ([-\d.]+)px\) scale\(([-\d.]+)\)/)!.slice(1).map(Number);

describe("UI 10: the walkthrough, the bands and the inspector", () => {
  beforeEach(() => {
    forgetGraphStores();
    media.on.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.querySelectorAll("[role=dialog]").forEach((d) => d.remove());
    vi.restoreAllMocks();
  });

  it("draws a grouped layered graph in bands: one frame per group, holding its own members and no one else's", async () => {
    size(1200, 800);
    await mount(draw(ARCH));
    const frames = [...host.querySelectorAll("[data-graph-frame]")];
    expect(frames.map((f) => f.getAttribute("data-graph-frame"))).toEqual(["Entry", "Control", "Data", "Platform"]);
    const nodes = new Map([...host.querySelectorAll("[data-graph-at]")].map((el) => [el.getAttribute("data-graph-at")!, box(el)]));
    const group = Object.fromEntries((draw(ARCH).nodes ?? []).map((n) => [n.id, n.group]));
    for (const f of frames) {
      const fb = box(f);
      for (const [id, nb] of nodes) {
        const inside = nb.x >= fb.x && nb.y >= fb.y && nb.x + nb.w <= fb.x + fb.w && nb.y + nb.h <= fb.y + fb.h;
        const meets = nb.x < fb.x + fb.w && fb.x < nb.x + nb.w && nb.y < fb.y + fb.h && fb.y < nb.y + nb.h;
        if (group[id] === f.getAttribute("data-graph-frame")) expect(inside, `${id} inside its frame`).toBe(true);
        else expect(meets, `${id} outside ${f.getAttribute("data-graph-frame")}`).toBe(false);
      }
    }
    // every edge ends in an arrowhead
    expect([...host.querySelectorAll("[data-graph-edge]")].every((e) => /^url\(#graph-arrow-/.test(e.getAttribute("marker-end") ?? ""))).toBe(true);
  });

  it("lists each group once in the outline, its members in reading order, and walks that list with j / k", async () => {
    size(1200, 800);
    await mount(draw(ARCH));
    const groups = [...host.querySelectorAll(".graph-outline-group")].map((g) => g.textContent);
    expect(groups).toEqual(["Entry", "Control", "Platform", "Data"]);
    const rows = [...host.querySelectorAll("[data-graph-outline-node]")].map((r) => r.getAttribute("data-graph-outline-node"));
    expect(rows.slice(0, 2)).toEqual(["console", "bench"]); // the Entry group together, though the reading order splits it
    const outline = host.querySelector("[data-graph-outline]")!;
    const key = (k: string) => act(() => void outline.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })));
    key("j");
    key("j");
    expect(document.activeElement?.getAttribute("data-graph-outline-node")).toBe("bench");
  });

  it("opens on the whole graph; a step dims the rest, and the camera stays when the step is already in sight", async () => {
    size(1600, 1000); // the whole drawing fits: every step is in sight
    await mount(draw(ARCH));
    const layer = host.querySelector("[data-graph-layer]")!;
    const opening = transformOf(layer);
    expect(host.querySelector("[data-graph-dim]")).toBeNull();
    const [, next] = host.querySelectorAll<HTMLButtonElement>("[data-graph-steps] button");
    act(() => next.click());
    await act(async () => {});
    const dimmed = [...host.querySelectorAll("[data-graph-at][data-graph-dim]")].map((e) => e.getAttribute("data-graph-at"));
    expect(dimmed.sort()).toEqual(["bench", "monitor", "scheduler", "store", "triage", "worker"]);
    expect(host.querySelector('[data-graph-frame="Data"]')!.hasAttribute("data-graph-dim")).toBe(true);
    expect(host.querySelector('[data-graph-frame="Control"]')!.hasAttribute("data-graph-dim")).toBe(false);
    expect(transformOf(layer)).toEqual(opening); // nothing to fly to
    // the step's own title, without the author's "1.", in the status a screen reader hears
    expect(host.querySelector("[data-graph-steps] [role=status]")!.textContent).toMatch(/^Preview a batch/);
  });

  it("flies the camera to a step out of sight, and back to the whole graph's fit", async () => {
    size(500, 300); // the drawing overflows: the second step starts out of sight
    await mount(draw(ARCH));
    const layer = host.querySelector("[data-graph-layer]")!;
    const [previous, next] = host.querySelectorAll<HTMLButtonElement>("[data-graph-steps] button");
    act(() => next.click());
    act(() => next.click());
    await act(async () => {});
    const [x, y, zoom] = transformOf(layer);
    // the step's nodes are inside the stage now
    for (const id of ["scheduler", "worker", "bench"]) {
      const b = box(host.querySelector(`[data-graph-at="${id}"]`)!);
      expect(x + b.x * zoom).toBeGreaterThanOrEqual(-1);
      expect(y + (b.y + b.h) * zoom).toBeLessThanOrEqual(301);
    }
    act(() => previous.click());
    act(() => previous.click());
    await act(async () => {});
    const lw = Number.parseFloat((layer as HTMLElement).style.width);
    const lh = Number.parseFloat((layer as HTMLElement).style.height);
    expect(transformOf(layer)[2]).toBeCloseTo(Math.max(0.25, Math.min((500 - 80) / lw, (300 - 80) / lh)), 6);
  });

  it("a node without an action opens its inspector: what it joins (each a way there), its steps and its fold", async () => {
    size(1200, 800);
    await mount(draw(ARCH));
    act(() => host.querySelector<HTMLElement>('[data-graph-node="queue"]')!.click());
    await act(async () => {});
    const inspector = host.querySelector("[data-graph-inspector]")!;
    expect(inspector.textContent).toContain("Control"); // its group
    const joins = [...inspector.querySelectorAll("[data-graph-inspector-edge]")].map((b) => b.getAttribute("data-graph-inspector-edge"));
    expect(joins).toEqual(["monitor queue", "store queue", "api queue", "queue scheduler"]);
    expect(inspector.querySelector('[data-graph-inspector-edge="api queue"]')!.getAttribute("aria-label")).toBe(
      `${t("extensions-viewbody.graph_from", { title: "API" })}${t("extensions-viewbody.read_sep")}Create`,
    );
    // its edges are brought forward on the canvas
    expect(host.querySelector('[data-graph-edge="api queue"]')!.hasAttribute("data-graph-near")).toBe(true);
    expect(host.querySelector('[data-graph-edge="console api"]')!.hasAttribute("data-graph-near")).toBe(false);
    // a step chip switches to that step
    act(() => inspector.querySelector<HTMLElement>('[data-graph-inspector-step="0"]')!.click());
    await act(async () => {});
    expect(host.querySelector('[data-graph-node="queue"]')!.hasAttribute("data-graph-step-node")).toBe(true);
    // its fold folds what only it leads to
    act(() => host.querySelector<HTMLElement>("[data-graph-inspector-fold]")!.click());
    await act(async () => {});
    expect(host.querySelector('[data-graph-node="worker"]')).toBeNull();
    // a connection goes to that node
    act(() => host.querySelector<HTMLElement>('[data-graph-inspector-edge="api queue"]')!.click());
    await act(async () => {});
    expect(host.querySelector('[data-graph-node="api"]')!.getAttribute("aria-current")).toBe("true");
    expect(host.querySelector("[data-graph-inspector]")!.textContent).toContain("Splits a batch into sessions.");
  });

  it("the outline and the canvas show each other's hover", async () => {
    size(1200, 800);
    await mount(draw(ARCH));
    // React makes enter and leave out of over and out, with where the pointer came from
    const move = (from: Element | null, to: Element) => {
      if (from) act(() => void from.dispatchEvent(new PointerEvent("pointerout", { bubbles: true, relatedTarget: to })));
      act(() => void to.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, relatedTarget: from })));
    };
    const row = host.querySelector('[data-graph-outline-node="triage"]')!;
    move(null, row);
    expect(host.querySelector('[data-graph-node="triage"]')!.hasAttribute("data-graph-hover")).toBe(true);
    expect(host.querySelector('[data-graph-edge="monitor triage"]')!.hasAttribute("data-graph-near")).toBe(true);
    const store = host.querySelector('[data-graph-node="store"]')!;
    move(row, store);
    expect(host.querySelector('[data-graph-node="triage"]')!.hasAttribute("data-graph-hover")).toBe(false);
    expect(host.querySelector('[data-graph-outline-node="store"]')!.hasAttribute("data-graph-hover")).toBe(true);
  });

  it("opens a small graph on a large stage up to 125%, and Fit goes no further", async () => {
    size(3000, 2000);
    const small = { sections: [{ items: [{ type: "graph", key: "small", nodes: [{ id: "a", title: "A" }, { id: "b", title: "B" }], edges: [{ from: "a", to: "b" }] }] }] };
    await mount(draw(small));
    const layer = host.querySelector("[data-graph-layer]")!;
    expect(transformOf(layer)[2]).toBeCloseTo(1.25, 6);
    act(() => host.querySelector<HTMLButtonElement>(`[aria-label="${t("extensions-viewbody.graph_fit")}"]`)!.click());
    expect(transformOf(layer)[2]).toBeCloseTo(1.25, 6);
  });

  it("a card's preview takes the drawing's proportions (200 to 320 px) and says how many steps it has", async () => {
    size(600, 400);
    await mount(draw(ARCH), true);
    const preview = host.querySelector<HTMLElement>(".graph-preview")!;
    const h = Number.parseFloat(preview.style.height);
    expect(h).toBeGreaterThanOrEqual(200);
    expect(h).toBeLessThanOrEqual(320);
    expect(preview.querySelector(".graph-preview-chip")!.textContent).toBe(t("extensions-viewbody.graph_steps_count", { count: 2 }));
    expect(host.querySelector("[data-graph-steps]")).toBeNull(); // the walkthrough is in Full screen
  });

  it("on a phone, Full screen draws the canvas whole with the sheet: the step at its peek, a node's details halfway", async () => {
    media.on.add("(max-width: 767px)");
    size(390, 800);
    await mount(draw(ARCH), true);
    act(() => host.querySelector<HTMLButtonElement>(".graph-preview")!.click());
    await act(async () => {});
    const dialog = document.querySelector<HTMLElement>("[role=dialog]")!;
    const sheet = () => dialog.querySelector<HTMLElement>("[data-graph-sheet]")!;
    expect(sheet().getAttribute("data-graph-sheet")).toBe("peek");
    expect(sheet().querySelector("[data-graph-steps]")).not.toBeNull();
    expect(dialog.querySelector("[data-graph-outline-pane]")).toBeNull(); // the outline is in the sheet, pulled up
    // the zoom buttons ride the sheet's top edge
    expect(dialog.querySelector<HTMLElement>(".graph-zoom-stack")!.style.bottom).not.toBe("");
    act(() => dialog.querySelector<HTMLElement>('[data-graph-node="queue"]')!.click());
    await act(async () => {});
    expect(sheet().getAttribute("data-graph-sheet")).toBe("half");
    expect(sheet().querySelector("[data-graph-inspector]")).not.toBeNull();
    // a tap on the handle goes up one; the whole list is there once it is pulled up
    act(() => dialog.querySelector<HTMLElement>("[data-graph-inspector-close]")!.click());
    await act(async () => {});
    expect(sheet().querySelector("[data-graph-outline]")).not.toBeNull();
  });
});

describe("lib/graph-camera", () => {
  it("fits a box into the free part of a stage, centred, its zoom held", () => {
    const area = freeArea(1000, 600, { right: 344 });
    expect(area).toEqual({ x: 0, y: 0, w: 656, h: 600 });
    const v = fitView({ x: 100, y: 100, w: 200, h: 100 }, area, 40, 0.25, 1.25);
    expect(v.zoom).toBe(1.25); // held at the top
    expect(v.x + (100 + 100) * v.zoom).toBeCloseTo(328, 6); // the box's centre at the free area's centre
    expect(inSight({ x: 100, y: 100, w: 200, h: 100 }, v, area, 12)).toBe(true);
    expect(inSight({ x: 900, y: 100, w: 200, h: 100 }, v, area, 12)).toBe(false);
    expect(around([{ x: 0, y: 0, w: 10, h: 10 }, { x: 20, y: 5, w: 10, h: 10 }])).toEqual({ x: 0, y: 0, w: 30, h: 15 });
    expect(around([])).toBeNull();
    expect(farFlight({ x: 0, y: 0, zoom: 1 }, { x: 600, y: 0, zoom: 1 }, 1000, 600)).toBe(true);
    expect(farFlight({ x: 0, y: 0, zoom: 1 }, { x: 100, y: 0, zoom: 1 }, 1000, 600)).toBe(false);
  });

  it("writes the transform at once and plays the way there, with a dip on a long flight, but not under Reduce Motion", () => {
    const parent = document.createElement("div");
    const pane = document.createElement("div");
    parent.append(pane);
    const calls: { frames: Keyframe[]; opts: KeyframeAnimationOptions }[] = [];
    (pane as unknown as { animate: unknown }).animate = (frames: Keyframe[], opts: KeyframeAnimationOptions) => {
      calls.push({ frames, opts });
      return { cancel() {} };
    };
    fly(pane, { x: 0, y: 0, zoom: 1 }, { x: 300, y: 0, zoom: 1 }, 520, 0.08);
    expect(pane.style.transform).toBe("translate(300px, 0px) scale(1)");
    expect(calls).toHaveLength(1);
    expect(calls[0].opts.duration).toBe(520);
    expect(calls[0].frames).toHaveLength(3);
    expect(String(calls[0].frames[1].transform)).toContain("scale(0.92)");
    media.on.add("(prefers-reduced-motion: reduce)");
    fly(pane, { x: 300, y: 0, zoom: 1 }, { x: 0, y: 0, zoom: 1 }, 520);
    expect(pane.style.transform).toBe("translate(0px, 0px) scale(1)");
    expect(calls).toHaveLength(1); // jumped
    media.on.clear();
  });
});
