// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NavRailTick } from "../../lib/nav-rail";
import { t } from "../../i18n";

const finePointer = vi.hoisted(() => {
  const state = { matches: true };
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (query: string) => ({
    get matches() { return query === "(pointer: coarse)" ? false : query === "(any-pointer: fine)" ? state.matches : true; },
    addEventListener() {},
    removeEventListener() {},
  });
  g.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  return state;
});

const { NavRail } = await import("./NavRail");
const { TimelineHighlightsDrawer } = await import("./TimelineHighlightsDrawer");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const scrollerWith = (width: number, height: number, contentWidth = Math.min(width, 500)) => {
  const el = document.createElement("div");
  Object.defineProperty(el, "clientWidth", { value: width, configurable: true });
  Object.defineProperty(el, "clientHeight", { value: height, configurable: true });
  const content = el.appendChild(document.createElement("div"));
  content.dataset.chatContent = "";
  Object.defineProperty(content, "clientWidth", { value: contentWidth, configurable: true });
  return el;
};

const settle = async () => {
  for (let i = 0; i < 3; i++) await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  finePointer.matches = true;
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

const mixedTicks: NavRailTick[] = [
  { id: "seg:1", seq: 1, ordinal: 1, preview: "Ordinary question", answerExcerpt: "Ordinary reply." },
  { id: "seg:2", seq: 3, ordinal: 2, preview: "Deploy check", answerExcerpt: "Waiting for approval.", marks: ["needs_you", "starred"], origin: "supervision" },
  { id: "seg:3", seq: 5, ordinal: 3, preview: "Switch itinerary to Arashiyama", answerExcerpt: "Updated Day 3 plan.", marks: ["decision"], origin: "scheduled_task" },
  { id: "seg:4", seq: 7, ordinal: 4, preview: "Split rollout plan", answerExcerpt: "Split into three PRs.", marks: ["starred", "decision", "conclusion"] },
  { id: "seg:5", seq: 9, ordinal: 5, preview: "Final wrap-up", answerExcerpt: "Root cause fixed and verified.", marks: ["conclusion"] },
];

describe("NavRail timeline highlights", () => {
  it("renders zero highlight chrome when highlights is off (pixel-identical baseline)", async () => {
    act(() => root.render(<NavRail ticks={mixedTicks} total={5} scroller={scrollerWith(1000, 600)} onJump={() => {}} reset="off" highlights={false} />));
    await settle();
    expect(host.querySelector("[data-nav-rail]")).not.toBeNull();
    expect(host.querySelector("[data-nav-highlights]")).toBeNull();
    expect(host.querySelector("[data-nav-controls]")).toBeNull();
    expect(host.querySelector("[data-nav-shape]")).toBeNull();
    expect(host.querySelector("[data-nav-active-bar]")).toBeNull();
  });

  it("draws 4-way visual encoding, dashed non-user ticks, star overlay, and semantic preview tags when enabled", async () => {
    const sc = scrollerWith(1000, 600);
    act(() => root.render(<NavRail ticks={mixedTicks} total={5} scroller={sc} onJump={() => {}} reset="on" highlights />));
    await settle();

    expect(host.querySelector('[data-nav-highlights="true"]')).not.toBeNull();
    expect(host.querySelector('[data-nav-shape="diamond"]')).not.toBeNull();
    expect(host.querySelector('[data-nav-shape="diamond-open"]')).not.toBeNull();
    expect(host.querySelector('[data-nav-shape="star"]')).not.toBeNull();
    expect(host.querySelector('[data-nav-shape="square"]')).not.toBeNull();
    expect(host.querySelectorAll('[data-nav-dashed="true"]')).toHaveLength(2);
    expect(host.querySelector("[data-nav-star-overlay]")).not.toBeNull();

    // Hover supervision + needs_you + starred tick: preview card shows origin + pills.
    const supBtn = host.querySelector<HTMLButtonElement>('[data-highlight-origin="supervision"]')!;
    act(() => supBtn.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(host.querySelector("[data-nav-preview-origin]")?.textContent).toBe(t("chat-navrail.origin_supervision"));
    expect([...host.querySelectorAll("[data-nav-mark-pill]")].map((el) => el.getAttribute("data-nav-mark-pill")))
      .toEqual(["needs_you", "starred"]);

    // Hover multi-mark tick: shows up to 3 importance pills (starred, decision, conclusion).
    const starBtn = host.querySelector<HTMLButtonElement>('[data-highlight-primary="starred"]')!;
    act(() => starBtn.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    const pills = [...host.querySelectorAll("[data-nav-mark-pill]")];
    expect(pills.map((el) => el.getAttribute("data-nav-mark-pill"))).toEqual(["starred", "decision", "conclusion"]);
    expect(pills[2].textContent).toContain(t("chat-navrail.mark_conclusion"));
  });

  it("supports prev/next important jump buttons, Shift+Arrow shortcuts, and category filter popover without hiding chat body", async () => {
    const jumped: string[] = [];
    act(() => root.render(<NavRail ticks={mixedTicks} total={5} scroller={scrollerWith(1000, 600)} onJump={(id) => { jumped.push(id); }} reset="ctl" highlights />));
    await settle();

    // Next important button jumps to first important tick (seg:2), then next (seg:3).
    const nextBtn = host.querySelector<HTMLButtonElement>("[data-nav-jump-next]")!;
    act(() => nextBtn.click());
    expect(jumped.at(-1)).toBe("seg:2");
    act(() => nextBtn.click());
    expect(jumped.at(-1)).toBe("seg:3");

    // Shift+ArrowUp jumps back to seg:2.
    const rail = host.querySelector<HTMLElement>("[data-nav-rail]")!;
    act(() => rail.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", shiftKey: true, bubbles: true })));
    expect(jumped.at(-1)).toBe("seg:2");

    // Open filter popover and filter by "starred" (2 matching ticks: seg:2 and seg:4).
    const filterBtn = host.querySelector<HTMLButtonElement>("[data-nav-filter-btn]")!;
    act(() => filterBtn.click());
    const popover = host.querySelector<HTMLElement>("[data-nav-filter-popover]")!;
    expect(popover).not.toBeNull();
    const starredOpt = popover.querySelector<HTMLButtonElement>('[data-nav-filter-option="starred"]')!;
    expect(starredOpt.textContent).toContain("2");
    act(() => starredOpt.click());

    expect(host.querySelectorAll("button[data-tick]")).toHaveLength(2);
    const chip = host.querySelector<HTMLButtonElement>("[data-nav-filter-chip]")!;
    expect(chip).not.toBeNull();
    // Clearing chip restores all 5 ticks.
    act(() => chip.click());
    expect(host.querySelectorAll("button[data-tick]")).toHaveLength(5);
  });

  it("compresses >120 turns into buckets while keeping all important turns and supports LOD toggle", async () => {
    const longTicks: NavRailTick[] = Array.from({ length: 180 }, (_, i) => ({
      id: `seg:${i + 1}`,
      seq: i * 2 + 1,
      ordinal: i + 1,
      preview: `Turn ${i + 1}`,
      ...(i === 20 ? { marks: ["starred"] } : i === 95 ? { marks: ["decision"] } : i === 140 ? { marks: ["conclusion"] } : {}),
    }));
    act(() => root.render(<NavRail ticks={longTicks} total={180} scroller={scrollerWith(1000, 480)} onJump={() => {}} reset="long" highlights />));
    await settle();

    expect(host.querySelectorAll("[data-bucket]").length).toBeGreaterThan(0);
    expect(host.querySelector('[data-highlight-primary="starred"]')).not.toBeNull();
    expect(host.querySelector('[data-highlight-primary="decision"]')).not.toBeNull();
    expect(host.querySelector('[data-highlight-primary="conclusion"]')).not.toBeNull();

    // LOD toggle switches to All turns (no buckets).
    const lod = host.querySelector<HTMLButtonElement>("[data-nav-lod-toggle]")!;
    expect(lod).not.toBeNull();
    act(() => lod.click());
    expect(host.querySelectorAll("[data-bucket]")).toHaveLength(0);
  });

  it("renders the mobile Important turns bottom drawer with pending hint, category filtering, and jump-to-turn", async () => {
    const jumped: string[] = [];
    const closed = vi.fn();
    act(() => root.render(
      <TimelineHighlightsDrawer
        open
        onClose={closed}
        ticks={mixedTicks}
        onJump={(id) => { jumped.push(id); }}
        pending
      />,
    ));
    expect(host.querySelector("[data-timeline-highlights-drawer]")).not.toBeNull();
    expect(host.querySelector("[data-drawer-pending]")?.textContent).toBe(t("chat-navrail.important_turns_pending"));
    // 4 important turns (seg:2, seg:3, seg:4, seg:5).
    expect(host.querySelectorAll("[data-drawer-turn]")).toHaveLength(4);

    // Filter to conclusion only -> 2 turns (seg:4, seg:5).
    act(() => host.querySelector<HTMLButtonElement>('[data-drawer-filter="conclusion"]')!.click());
    expect(host.querySelectorAll("[data-drawer-turn]")).toHaveLength(2);

    // Tap row -> closes drawer and jumps.
    act(() => host.querySelector<HTMLButtonElement>('[data-drawer-turn="seg:5"]')!.click());
    expect(closed).toHaveBeenCalledOnce();
    expect(jumped).toEqual(["seg:5"]);
  });

  it("shows one-click Star / Unstar in the preview card and drawer only when timeline_highlights is enabled", async () => {
    const toggled: string[] = [];
    const jumped: string[] = [];
    const turnStar = (tick: NavRailTick) => ({
      starred: Boolean(tick.marks?.includes("starred")),
      pending: false,
      disabled: false,
      toggle: () => { toggled.push(tick.id); },
    });

    // When highlights is off, even if turnStar is passed, zero star button appears in the preview card.
    act(() => root.render(
      <NavRail ticks={mixedTicks} total={5} scroller={scrollerWith(1000, 600)} onJump={(id) => { jumped.push(id); }} reset="off-star" highlights={false} turnStar={turnStar} />,
    ));
    await settle();
    act(() => host.querySelector<HTMLButtonElement>('button[data-tick="0"]')!.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(host.querySelector("[data-nav-preview]")).not.toBeNull();
    expect(host.querySelector("[data-nav-preview-star]")).toBeNull();

    // When highlights is on, hovering a turn exposes Star / Unstar without jumping on click or Enter.
    act(() => root.render(
      <NavRail ticks={mixedTicks} total={5} scroller={scrollerWith(1000, 600)} onJump={(id) => { jumped.push(id); }} reset="on-star" highlights turnStar={turnStar} />,
    ));
    await settle();
    act(() => host.querySelector<HTMLButtonElement>('button[data-tick="2"]')!.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    const starBtn = host.querySelector<HTMLButtonElement>("[data-nav-preview-star]")!;
    expect(starBtn).not.toBeNull();
    expect(starBtn.getAttribute("aria-pressed")).toBe("false");
    expect(starBtn.getAttribute("aria-label")).toBe(t("chat-navrail.star_turn"));
    act(() => starBtn.click());
    expect(toggled).toEqual(["seg:3"]);
    expect(jumped).toEqual([]);
    // Enter on the focused star button must not trigger rail jump; Escape dismisses the preview.
    act(() => starBtn.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    expect(jumped).toEqual([]);
    act(() => starBtn.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(host.querySelector("[data-nav-preview]")).toBeNull();

    // Hovering an already-starred tick shows aria-pressed="true" and Remove star label.
    act(() => host.querySelector<HTMLButtonElement>('[data-highlight-primary="starred"]')!.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    const unstarBtn = host.querySelector<HTMLButtonElement>("[data-nav-preview-star]")!;
    expect(unstarBtn.getAttribute("aria-pressed")).toBe("true");
    expect(unstarBtn.getAttribute("aria-label")).toBe(t("chat-navrail.unstar_turn"));

    // Drawer renders sibling star buttons (not nested inside jump button) that toggle without closing or jumping.
    const closed = vi.fn();
    act(() => root.render(
      <TimelineHighlightsDrawer open onClose={closed} ticks={mixedTicks} onJump={(id) => { jumped.push(id); }} turnStar={turnStar} />,
    ));
    const drawerStar = host.querySelector<HTMLButtonElement>('[data-drawer-star="seg:4"]')!;
    expect(drawerStar).not.toBeNull();
    expect(drawerStar.closest("[data-drawer-turn]")).toBeNull();
    expect(drawerStar.getAttribute("aria-pressed")).toBe("true");
    act(() => drawerStar.click());
    expect(toggled).toEqual(["seg:3", "seg:4"]);
    expect(closed).not.toHaveBeenCalled();
    expect(jumped).toEqual([]);
  });

  it("renders needs_you ticks without infinite pulse animation and preserves mounted rail DOM across in-place highlight updates", async () => {
    const sc = scrollerWith(1000, 600);
    act(() => root.render(<NavRail ticks={mixedTicks} total={5} scroller={sc} onJump={() => {}} reset="stable-scope" highlights />));
    await settle();

    // needs_you bar must NOT carry any infinite pulse class, and nav-rail.css must not define nav-hl-needs-pulse.
    const needsBtn = host.querySelector<HTMLButtonElement>('[data-highlight-primary="needs_you"]')!;
    expect(needsBtn).not.toBeNull();
    expect(needsBtn.querySelector(".nav-hl-pulse")).toBeNull();
    const css = readFileSync(resolve(import.meta.dirname, "./nav-rail.css"), "utf8");
    expect(css).not.toContain("nav-hl-needs-pulse");
    expect(css).not.toContain("nav-hl-pulse");

    // Pick a filter and capture the exact <nav> DOM element reference.
    const navEl = host.querySelector<HTMLElement>("[data-nav-rail]")!;
    expect(navEl).not.toBeNull();
    act(() => host.querySelector<HTMLButtonElement>("[data-nav-filter-btn]")!.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-nav-filter-option="decision"]')!.click());
    expect(host.querySelectorAll("button[data-tick]")).toHaveLength(2);

    // Simulate an in-place highlight refresh with the SAME reset scope (as fixed in useUserInputs):
    // the exact <nav> DOM node stays mounted with zero unmount flash and preserves the active filter.
    const refreshedTicks: NavRailTick[] = mixedTicks.map((tk) =>
      tk.id === "seg:1" ? { ...tk, marks: ["decision"] } : tk,
    );
    act(() => root.render(<NavRail ticks={refreshedTicks} total={5} scroller={sc} onJump={() => {}} reset="stable-scope" highlights />));
    expect(host.querySelector("[data-nav-rail]")).toBe(navEl);
    expect(host.querySelector("[data-nav-filter-chip]")).not.toBeNull();
    expect(host.querySelectorAll("button[data-tick]")).toHaveLength(3);
  });

  it("mirrors highlights ticks, bucket previews, and CSS selectors when side is left", async () => {
    const sc = scrollerWith(1000, 600);
    const many: NavRailTick[] = Array.from({ length: 130 }, (_, i) => ({
      id: `seg:${i + 1}`,
      ordinal: i + 1,
      preview: `Turn ${i + 1}`,
      answerExcerpt: `Reply ${i + 1}`,
      marks: i === 0 ? ["needs_you"] : i === 129 ? ["decision"] : undefined,
    }));
    act(() => root.render(<NavRail ticks={many} total={130} scroller={sc} onJump={() => {}} reset="hl-left" highlights side="left" />));
    await settle();

    const rail = host.querySelector<HTMLElement>("[data-nav-rail]")!;
    expect(rail.dataset.navSide).toBe("left");
    expect(rail.style.left).toBe("16px");
    expect(rail.style.right).toBe("");

    const tickBtn = host.querySelector<HTMLButtonElement>('button[data-highlight-primary="needs_you"]')!;
    expect(tickBtn.className).not.toContain("flex-row-reverse");
    expect(tickBtn.style.paddingLeft).toBe("11px");
    expect(tickBtn.style.paddingRight).toBe("");

    const buckets = [...host.querySelectorAll<HTMLButtonElement>("button[data-bucket]")];
    const bucketBtn = buckets.at(-1)!;
    expect(bucketBtn.className).not.toContain("flex-row-reverse");
    expect(bucketBtn.style.paddingLeft).toBe("11px");
    act(() => bucketBtn.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, relatedTarget: document.body })));
    const bucketPreview = host.querySelector<HTMLElement>("[data-nav-bucket-preview]")!;
    expect(bucketPreview.style.left).toBe("44px");
    expect(bucketPreview.style.paddingLeft).toBe("12px");
    expect(bucketPreview.style.right).toBe("");

    const css = readFileSync(resolve(import.meta.dirname, "./nav-rail.css"), "utf8");
    for (const selector of [
      '[data-nav-side="left"] .nav-hl-active-bar',
      '[data-nav-side="left"] .nav-hl-shape',
      '[data-nav-side="left"] .nav-hl-star-dot',
      '[data-nav-side="left"] .nav-hl-controls',
      '[data-nav-side="left"] .nav-hl-popover',
      '[data-nav-side="left"] .nav-hl-filter-chip',
      '[data-nav-side="left"] .nav-hl-lod',
    ]) {
      expect(css, selector).toContain(selector);
    }
  });
});
