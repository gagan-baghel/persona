// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { captureScrollAnchor, distanceFromBottom, restoreScrollAnchor, scrollToLatest, scrollToMessage, scrollToStart } from "./scroll";

function makeMessage(id: string, rect: Partial<DOMRect> = {}): HTMLElement {
  const el = document.createElement("article");
  el.className = "public-message";
  el.id = `msg-${id}`;
  const fullRect: DOMRect = {
    x: 0,
    y: rect.top ?? 0,
    width: 720,
    height: rect.height ?? 0,
    top: rect.top ?? 0,
    bottom: rect.bottom ?? (rect.top ?? 0) + (rect.height ?? 0),
    left: 0,
    right: 720,
    toJSON: () => ({}),
  };
  el.getBoundingClientRect = vi.fn(() => fullRect);
  return el;
}

describe("public share scroll anchor preservation and positioning", () => {
  it("picks the first message below the sticky header and restores exact visual top after prepend", () => {
    const host = document.createElement("section");
    document.body.replaceChildren(host);

    const aboveHeader = makeMessage("m-189", { top: -40, bottom: 50, height: 90 });
    let anchorTop = 96;
    const anchorMsg = makeMessage("m-190", { top: anchorTop, bottom: anchorTop + 120, height: 120 });
    anchorMsg.getBoundingClientRect = vi.fn(() => ({
      x: 0,
      y: anchorTop,
      width: 720,
      height: 120,
      top: anchorTop,
      bottom: anchorTop + 120,
      left: 0,
      right: 720,
      toJSON: () => ({}),
    }));
    host.append(aboveHeader, anchorMsg);

    const anchor = captureScrollAnchor(host, 76);
    expect(anchor.element).toBe(anchorMsg);
    expect(anchor.topBefore).toBe(96);

    // Simulate prepending 30 messages pushing anchorMsg down by 3600px.
    const older = makeMessage("m-160", { top: 0, bottom: 120, height: 120 });
    host.insertBefore(older, aboveHeader);
    anchorTop = 3696;

    const scrollBy = vi.fn();
    const fakeWin = { scrollY: 120, scrollBy, scrollTo: vi.fn() } as unknown as Window;
    const delta = restoreScrollAnchor(anchor, document, fakeWin);
    expect(delta).toBe(3600);
    expect(scrollBy).toHaveBeenCalledWith({ top: 3600, behavior: "auto" });
  });

  it("does not double-scroll when layout already holds the anchor at topBefore", () => {
    const host = document.createElement("section");
    document.body.replaceChildren(host);
    const anchorMsg = makeMessage("m-190", { top: 96, bottom: 216, height: 120 });
    host.append(anchorMsg);

    const anchor = captureScrollAnchor(host, 76);
    const scrollBy = vi.fn();
    const scrollTo = vi.fn();
    const fakeWin = { scrollY: 200, scrollBy, scrollTo } as unknown as Window;
    const delta = restoreScrollAnchor(anchor, document, fakeWin);
    expect(delta).toBe(0);
    expect(scrollBy).not.toHaveBeenCalled();
    expect(scrollTo).not.toHaveBeenCalled();
  });

  it("falls back to scrollHeight delta when layout rects are empty (jsdom)", () => {
    const host = document.createElement("section");
    document.body.replaceChildren(host);
    const msg = makeMessage("m-1", { top: 0, bottom: 0, height: 0 });
    host.append(msg);

    let scrollHeight = 2000;
    const fakeDoc = {
      documentElement: {
        get scrollHeight() {
          return scrollHeight;
        },
      },
    } as unknown as Document;
    const scrollTo = vi.fn();
    const fakeWin = { scrollY: 150, scrollBy: vi.fn(), scrollTo } as unknown as Window;

    const anchor = captureScrollAnchor(host, 0, fakeDoc, fakeWin);
    scrollHeight = 5200;
    const delta = restoreScrollAnchor(anchor, fakeDoc, fakeWin);
    expect(delta).toBe(3200);
    expect(scrollTo).toHaveBeenCalledWith({ top: 3350, behavior: "auto" });
  });

  it("positions viewport at start, latest, or target message and computes bottom distance", () => {
    const scrollTo = vi.fn();
    const fakeDoc = { documentElement: { scrollHeight: 4000 } } as unknown as Document;
    const fakeWin = { scrollY: 1000, innerHeight: 800, scrollTo } as unknown as Window;

    expect(distanceFromBottom(fakeDoc, fakeWin)).toBe(2200);

    scrollToStart(true, fakeWin);
    expect(scrollTo).toHaveBeenLastCalledWith({ top: 0, behavior: "smooth" });

    scrollToLatest(null, false, fakeDoc, fakeWin);
    expect(scrollTo).toHaveBeenLastCalledWith({ top: 3200, behavior: "auto" });

    const target = document.createElement("article");
    target.scrollIntoView = vi.fn();
    scrollToMessage(target, true);
    expect(target.scrollIntoView).toHaveBeenCalledWith({ behavior: "smooth", block: "start" });
  });
});
