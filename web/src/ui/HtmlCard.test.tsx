// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hostMocks = vi.hoisted(() => ({
  claimSlot: vi.fn(),
  releaseSlot: vi.fn(),
  runCard: vi.fn(),
}));

vi.mock("../lib/html-runtime/host", () => ({
  claimSlot: hostMocks.claimSlot,
  releaseSlot: hostMocks.releaseSlot,
  runCard: hostMocks.runCard,
}));

import { t } from "../i18n";
import HtmlCard from "./HtmlCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class MockIntersectionObserver {
  private cb: IntersectionObserverCallback;
  constructor(cb: IntersectionObserverCallback) {
    this.cb = cb;
  }
  observe(target: Element) {
    this.cb([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
  }
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return [];
  }
}

describe("HtmlCard portal recovery actions and untitled fallback title", () => {
  let host: HTMLDivElement;
  let root: Root;
  const origInnerWidth = window.innerWidth;
  const origIO = globalThis.IntersectionObserver;

  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1280 });
    globalThis.IntersectionObserver = MockIntersectionObserver as unknown as typeof IntersectionObserver;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    host.remove();
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: origInnerWidth });
    globalThis.IntersectionObserver = origIO;
  });

  const baseProps = {
    conversation: "conv-1",
    cardKey: "card-1",
    version: 1,
    page: "main",
    fallback: "Fallback summary text",
  };

  it("renders only the portal header Run button when queued in side_panel or fullscreen", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    for (const mode of ["side_panel", "fullscreen"] as const) {
      await act(async () => {
        root.render(
          <HtmlCard
            {...baseProps}
            item={{ kind: "html", html: "<p>hello</p>" } as never}
            displayMode={mode}
          />,
        );
      });

      const portal = document.body.querySelector<HTMLElement>(`[data-card-display-portal="${mode}"]`);
      expect(portal).not.toBeNull();
      expect(portal?.querySelector("[data-html-recovery]")).toBeNull();

      const runLabel = t("ui-htmlcard.run");
      const runButtons = [...(portal?.querySelectorAll("button") ?? [])].filter(
        (btn) => btn.textContent?.trim() === runLabel,
      );
      expect(runButtons).toHaveLength(1);
    }
  });

  it("renders only the portal header Run again button when stopped in fullscreen", async () => {
    hostMocks.claimSlot.mockReturnValue({ id: "slot-1" });
    hostMocks.runCard.mockImplementation((opts: { onState: (s: { kind: string; reason?: string }) => void }) => {
      queueMicrotask(() => opts.onState({ kind: "stopped", reason: "crash" }));
      return { stop: vi.fn() };
    });

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="fullscreen"
        />,
      );
    });
    await act(async () => {
      await Promise.resolve();
    });

    const portal = document.body.querySelector<HTMLElement>('[data-card-display-portal="fullscreen"]');
    expect(portal).not.toBeNull();
    expect(portal?.querySelector("[data-html-recovery]")).toBeNull();

    const retryLabel = t("ui-htmlcard.retry");
    const retryButtons = [...(portal?.querySelectorAll("button") ?? [])].filter(
      (btn) => btn.textContent?.trim() === retryLabel,
    );
    expect(retryButtons).toHaveLength(1);
  });

  it("preserves the inline recovery action bar when queued in inline mode", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="inline"
        />,
      );
    });

    const recovery = host.querySelector<HTMLElement>("[data-html-recovery]");
    expect(recovery).not.toBeNull();
    const runLabel = t("ui-htmlcard.run");
    const runButtons = [...(recovery?.querySelectorAll("button") ?? [])].filter(
      (btn) => btn.textContent?.trim() === runLabel,
    );
    expect(runButtons).toHaveLength(1);
  });

  it("returns focus to the replacement fullscreen button after the portal closes", async () => {
    hostMocks.claimSlot.mockReturnValue(null);
    await act(async () => {
      root.render(<HtmlCard {...baseProps} item={{ kind: "html", html: "<p>hello</p>" } as never} displayMode="inline" />);
    });
    const expand = () => host.querySelector<HTMLButtonElement>('[data-html-mode="fullscreen"]')!;
    expand().focus();
    await act(async () => expand().click());
    const portal = document.body.querySelector<HTMLElement>('[data-card-display-portal="fullscreen"]')!;
    expect(portal.contains(document.activeElement)).toBe(true);
    await act(async () => {
      portal.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(document.querySelector('[data-card-display-portal]')).toBeNull();
    expect(document.activeElement).toBe(expand());
  });

  it("uses the mode-neutral frame label for untitled cards in side_panel mode", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="side_panel"
        />,
      );
    });

    const expectedTitle = t("ui-htmlcard.frame");
    const fullscreenLabel = t("ui-htmlcard.mode_fullscreen");
    expect(expectedTitle).not.toBe(fullscreenLabel);

    const portal = document.body.querySelector<HTMLElement>('[data-card-display-portal="side_panel"]');
    expect(portal).not.toBeNull();
    expect(portal?.getAttribute("aria-label")).toBe(expectedTitle);
    const portalTitleEl = portal?.querySelector(".p-frosted-panel-head span");
    expect(portalTitleEl?.textContent).toBe(expectedTitle);

    const inlinePlaceholderTitle = host.querySelector('[data-assistant-card="html"] .truncate');
    expect(inlinePlaceholderTitle?.textContent).toBe(expectedTitle);
  });

  it("applies height shrink immediately when the scroll container is not scrollable", async () => {
    let pushHeight: ((h: number) => void) | undefined;
    hostMocks.claimSlot.mockReturnValue({ id: "slot-1" });
    hostMocks.runCard.mockImplementation(
      (opts: { onState: (s: { kind: string }) => void; onHeight: (h: number) => void }) => {
        pushHeight = opts.onHeight;
        queueMicrotask(() => opts.onState({ kind: "running" }));
        return { stop: vi.fn() };
      },
    );

    const sc = document.createElement("div");
    sc.setAttribute("data-chat-scroll", "");
    Object.defineProperty(sc, "scrollHeight", { configurable: true, value: 500 });
    Object.defineProperty(sc, "clientHeight", { configurable: true, value: 500 });
    Object.defineProperty(sc, "scrollTop", { configurable: true, writable: true, value: 0 });
    host.append(sc);

    const localRoot = createRoot(sc);
    try {
      await act(async () => {
        localRoot.render(
          <HtmlCard
            {...baseProps}
            item={{ kind: "html", html: "<p>hello</p>" } as never}
            displayMode="inline"
          />,
        );
      });
      await act(async () => {
        await Promise.resolve();
      });

      expect(pushHeight).toBeDefined();

      await act(async () => {
        pushHeight!(320);
      });
      const frameBox = sc.querySelector<HTMLElement>("[data-html-frame-height]");
      expect(frameBox?.getAttribute("data-html-frame-height")).toBe("320");

      await act(async () => {
        pushHeight!(180);
      });
      expect(frameBox?.getAttribute("data-html-frame-height")).toBe("180");
    } finally {
      await act(async () => {
        localRoot.unmount();
      });
    }
  });

  it("defers height shrink at the bottom of a scrollable container until scrolled away", async () => {
    let pushHeight: ((h: number) => void) | undefined;
    hostMocks.claimSlot.mockReturnValue({ id: "slot-1" });
    hostMocks.runCard.mockImplementation(
      (opts: { onState: (s: { kind: string }) => void; onHeight: (h: number) => void }) => {
        pushHeight = opts.onHeight;
        queueMicrotask(() => opts.onState({ kind: "running" }));
        return { stop: vi.fn() };
      },
    );

    const sc = document.createElement("div");
    sc.setAttribute("data-chat-scroll", "");
    Object.defineProperty(sc, "scrollHeight", { configurable: true, value: 800 });
    Object.defineProperty(sc, "clientHeight", { configurable: true, value: 500 });
    Object.defineProperty(sc, "scrollTop", { configurable: true, writable: true, value: 300 });
    host.append(sc);

    const localRoot = createRoot(sc);
    try {
      await act(async () => {
        localRoot.render(
          <HtmlCard
            {...baseProps}
            item={{ kind: "html", html: "<p>hello</p>" } as never}
            displayMode="inline"
          />,
        );
      });
      await act(async () => {
        await Promise.resolve();
      });

      expect(pushHeight).toBeDefined();

      await act(async () => {
        pushHeight!(320);
      });
      const frameBox = sc.querySelector<HTMLElement>("[data-html-frame-height]");
      expect(frameBox?.getAttribute("data-html-frame-height")).toBe("320");

      // At the bottom of a scrollable container (belowSpace = 0), shrink is deferred.
      await act(async () => {
        pushHeight!(180);
      });
      expect(frameBox?.getAttribute("data-html-frame-height")).toBe("320");

      // Once scrolled up away from the bottom edge, deferred shrink releases.
      sc.scrollTop = 0;
      await act(async () => {
        sc.dispatchEvent(new Event("scroll"));
      });
      expect(frameBox?.getAttribute("data-html-frame-height")).toBe("180");
    } finally {
      await act(async () => {
        localRoot.unmount();
      });
    }
  });
});
