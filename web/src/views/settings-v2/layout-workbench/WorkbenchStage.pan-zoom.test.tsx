// @vitest-environment jsdom
// Regression tests for unified embedded & fullscreen canvas zoom, drag-to-pan, 5px click threshold,
// wheel non-hijacking, pinch zoom, overlay dismissal, and CSS viewport containment (#28869).
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { UI_PLACEMENTS_FEATURE } from "../../../lib/early-contract";
import { loadPages } from "../../../lib/lazy-page";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../../lib/manager-choice";
import { resetRoster, setRoster, type Manager } from "../../../lib/managers";
import { resetSidebarPrefs } from "../../../lib/sidebar-pages";
import { connect, reset as resetStore } from "../../../lib/store";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementOwnerRef,
} from "../../../lib/ui-placements-wire";
import { CONVERSATION_TASKS } from "../../chat/conversation-header-placements";
import { InterfaceLayoutPage } from "../InterfaceLayoutPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = FakeSocket.OPEN;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: string[] = [];
  constructor() {
    FakeSocket.last = this;
  }
  send(message: string) {
    this.sent.push(message);
  }
  close() {
    this.readyState = 3;
  }
  push(message: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(message) });
  }
}

const OWNER: UIPlacementOwnerRef = {
  kind: "hub_public",
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

function makeSnapshot() {
  return {
    owner: OWNER,
    revision: uIPlacementRevision("1"),
    scopes: [
      {
        scope: uIPlacementScope("web:regular"),
        regions: [
          {
            region_id: uIPlacementRegionID("core/conversation.header"),
            entries: [
              { id: uIPlacementID(CONVERSATION_TASKS), visibility: "pinned" },
            ],
          },
        ],
      },
    ],
  };
}

function mockViewportGeometry(el: HTMLElement, width = 920, height = 480) {
  Object.defineProperty(el, "clientWidth", { configurable: true, value: width });
  Object.defineProperty(el, "clientHeight", { configurable: true, value: height });
  el.getBoundingClientRect = () =>
    ({
      left: 40,
      top: 100,
      width,
      height,
      right: 40 + width,
      bottom: 100 + height,
      x: 40,
      y: 100,
      toJSON: () => ({}),
    }) as DOMRect;
}

function installObservers(width = 920, height = 480) {
  class FakeResizeObserver {
    private cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe(target: Element) {
      mockViewportGeometry(target as HTMLElement, width, height);
      this.cb(
        [{ contentRect: { width, height } } as ResizeObserverEntry],
        {} as ResizeObserver,
      );
    }
    unobserve() {}
    disconnect() {}
  }
  class FakeIntersectionObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  vi.stubGlobal("ResizeObserver", FakeResizeObserver);
  vi.stubGlobal("IntersectionObserver", FakeIntersectionObserver);
}

function makePointerEvent(
  type: string,
  init: {
    pointerId?: number;
    button?: number;
    clientX?: number;
    clientY?: number;
    pointerType?: string;
  } = {},
): Event {
  const ev = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    button: init.button ?? 0,
    clientX: init.clientX ?? 0,
    clientY: init.clientY ?? 0,
  });
  Object.defineProperty(ev, "pointerId", { value: init.pointerId ?? 1 });
  Object.defineProperty(ev, "pointerType", { value: init.pointerType ?? "mouse" });
  return ev;
}

async function flush(ticks = 6) {
  for (let i = 0; i < ticks; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("WorkbenchStage unified pan & zoom (embedded + fullscreen)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await initI18n("en");
    await loadPages();
  }, 60_000);

  beforeEach(async () => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    localStorage.clear();
    resetSidebarPrefs();
    resetStore();
    resetRoster();
    resetManagerChoice();
    setPairedToken("test-token");
    vi.stubGlobal("WebSocket", FakeSocket);
    installObservers(920, 480);

    const manager = {
      id: "m-owner",
      name: "Hub",
      online: true,
      default: true,
      ui_placements_v1: true,
    } as Manager;
    setRoster({ default: manager.id, managers: [manager] });
    setRosterDefault(manager.id);
    chooseManager(manager.id);

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes("/api/v1/navigation/placements")) {
          return new Response(JSON.stringify(makeSnapshot()), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        return new Response(JSON.stringify({}), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }),
    );

    connect();
    FakeSocket.last.onopen?.();
    FakeSocket.last.push({
      type: "hello",
      protocol_version: 2,
      hub_id: "hub-test",
      features: [UI_PLACEMENTS_FEATURE],
    });
    await flush();
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    vi.unstubAllGlobals();
  });

  it("enforces controlled embedded viewport height and hardware-accelerated single transform in CSS", () => {
    const canvasCss = readFileSync(resolve(__dirname, "styles/canvas-shell.css"), "utf-8");
    const shellCss = readFileSync(resolve(__dirname, "styles/shell.css"), "utf-8");

    expect(canvasCss).toMatch(/\.uil-stage-viewport\s*\{[^}]*height:\s*clamp\(/s);
    expect(canvasCss).toMatch(/\.uil-stage-viewport\s*\{[^}]*overflow:\s*hidden;/s);
    expect(canvasCss).toMatch(/\.uil-stage-viewport\[data-panning="true"\][^}]*cursor:\s*grabbing/s);
    expect(shellCss).toMatch(/\.uil-fs-stage-col\s+\.uil-stage-viewport\s*\{[^}]*height:\s*100%;/s);
  });

  it("supports embedded zoom (34%-200%), Ctrl/Cmd+wheel anchored zoom, non-hijacked plain wheel, and one-click fit reset", async () => {
    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await flush();

    const canvas = host.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    const scaleBox = host.querySelector<HTMLElement>('[data-testid="uil-scale-box"]')!;
    const zoomIn = host.querySelector<HTMLButtonElement>('[data-testid="uil-zoom-in"]')!;
    const zoomOut = host.querySelector<HTMLButtonElement>('[data-testid="uil-zoom-out"]')!;
    const zoomReset = host.querySelector<HTMLButtonElement>('[data-testid="uil-zoom-reset"]')!;
    mockViewportGeometry(canvas, 920, 480);

    const defaultZoom = Number(canvas.dataset.zoom);
    expect(defaultZoom).toBeLessThanOrEqual(64);
    expect(scaleBox.style.transform).toContain("translate3d(0px, 0px, 0)");
    expect(zoomReset.getAttribute("aria-label")).toContain(`${defaultZoom}%`);
    expect(zoomReset.title.length).toBeGreaterThan(0);

    // 1. Plain wheel without Ctrl/Cmd must NOT call preventDefault() or zoom (preserves Settings page scroll).
    const plainWheel = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      deltaY: -120,
      clientX: 500,
      clientY: 300,
    });
    await act(async () => {
      canvas.dispatchEvent(plainWheel);
    });
    expect(plainWheel.defaultPrevented).toBe(false);
    expect(Number(canvas.dataset.zoom)).toBe(defaultZoom);

    // 2. Ctrl + wheel zooms in anchored to pointer offset and prevents browser page zoom.
    const ctrlWheel = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      ctrlKey: true,
      deltaY: -120,
      clientX: 700, // right of viewport center (500)
      clientY: 200, // above viewport center (340)
    });
    await act(async () => {
      canvas.dispatchEvent(ctrlWheel);
    });
    expect(ctrlWheel.defaultPrevented).toBe(true);
    const afterCtrlZoom = Number(canvas.dataset.zoom);
    expect(afterCtrlZoom).toBeGreaterThan(defaultZoom);
    // Anchoring to right-top pointer shifts canvas left/down to keep the pointed pixel stationary.
    expect(Number(canvas.dataset.panX)).toBeLessThan(0);
    expect(Number(canvas.dataset.panY)).toBeGreaterThan(0);

    // 3. Cmd (metaKey) + wheel also zooms cleanly.
    const metaWheel = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      metaKey: true,
      deltaY: -120,
      clientX: 500,
      clientY: 340,
    });
    await act(async () => {
      canvas.dispatchEvent(metaWheel);
    });
    expect(metaWheel.defaultPrevented).toBe(true);
    expect(Number(canvas.dataset.zoom)).toBeGreaterThan(afterCtrlZoom);

    // 4. Button zoom reaches 200% upper bound and 34% lower bound.
    for (let i = 0; i < 20 && !zoomIn.disabled; i++) {
      await act(async () => zoomIn.click());
    }
    expect(canvas.dataset.zoom).toBe("200");
    expect(zoomIn.disabled).toBe(true);

    // 5. Clicking zoom percentage resets both zoom and pan back to fit & centered.
    await act(async () => zoomReset.click());
    expect(Number(canvas.dataset.zoom)).toBe(defaultZoom);
    expect(canvas.dataset.panX).toBe("0");
    expect(canvas.dataset.panY).toBe("0");

    for (let i = 0; i < 10 && !zoomOut.disabled; i++) {
      await act(async () => zoomOut.click());
    }
    expect(canvas.dataset.zoom).toBe("34");
    expect(zoomOut.disabled).toBe(true);
  });

  it("distinguishes <5px click (opens FloatBar) from >=5px drag-to-pan (pans, suppresses click, dismisses FloatBar) in embedded mode", async () => {
    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await flush();

    const canvas = host.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    mockViewportGeometry(canvas, 920, 480);

    const tasksBtn = host.querySelector<HTMLElement>(`[data-ui-placement="${CONVERSATION_TASKS}"]`)!;
    expect(tasksBtn).not.toBeNull();

    // 1. Sub-threshold pointer jitter (< 5px) followed by click opens the ControlFloatBar normally.
    await act(async () => {
      tasksBtn.dispatchEvent(makePointerEvent("pointerdown", { clientX: 300, clientY: 160 }));
      window.dispatchEvent(makePointerEvent("pointermove", { clientX: 303, clientY: 162 })); // ~3.6px < 5px
      window.dispatchEvent(makePointerEvent("pointerup", { clientX: 303, clientY: 162 }));
      tasksBtn.click();
    });
    await flush();
    expect(canvas.dataset.panX).toBe("0");
    expect(canvas.dataset.panY).toBe("0");
    expect(document.body.querySelector('[data-testid="uil-quick-popover"]')).not.toBeNull();

    // 2. Dragging >= 5px starting on the same button enters panning, dismisses FloatBar, updates transform,
    // and suppresses the synthetic click on release so FloatBar does NOT re-open.
    await act(async () => {
      tasksBtn.dispatchEvent(makePointerEvent("pointerdown", { clientX: 300, clientY: 160 }));
      window.dispatchEvent(makePointerEvent("pointermove", { clientX: 360, clientY: 190 }));
    });
    expect(canvas.dataset.panning).toBe("true");
    expect(canvas.dataset.panX).toBe("60");
    expect(canvas.dataset.panY).toBe("30");
    expect(document.body.querySelector('[data-testid="uil-quick-popover"]')).toBeNull();

    await act(async () => {
      window.dispatchEvent(makePointerEvent("pointerup", { clientX: 360, clientY: 190 }));
      tasksBtn.click();
    });
    await flush();
    expect(canvas.dataset.panning).toBeUndefined();
    expect(document.body.querySelector('[data-testid="uil-quick-popover"]')).toBeNull();

    // 3. Subsequent normal click works immediately after suppressed drag click.
    await act(async () => {
      tasksBtn.click();
    });
    await flush();
    expect(document.body.querySelector('[data-testid="uil-quick-popover"]')).not.toBeNull();
  });

  it("supports middle-button drag, Space+drag, touch two-finger pinch, and pan clamping in both embedded and fullscreen modes", async () => {
    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await flush();

    // Enter fullscreen mode via the toggle button
    const fsBtn = host.querySelector<HTMLButtonElement>('[data-testid="uil-fullscreen-toggle"]')!;
    await act(async () => fsBtn.click());
    await flush();

    const fsRoot = document.body.querySelector<HTMLElement>('[data-uil-fullscreen="true"]')!;
    expect(fsRoot).not.toBeNull();
    const canvas = fsRoot.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    const scaleBox = fsRoot.querySelector<HTMLElement>('[data-testid="uil-scale-box"]')!;
    mockViewportGeometry(canvas, 1100, 760);

    // 1. Middle-button drag pans immediately and clamps huge drags.
    await act(async () => {
      canvas.dispatchEvent(makePointerEvent("pointerdown", { button: 1, clientX: 400, clientY: 300 }));
      window.dispatchEvent(makePointerEvent("pointermove", { button: 1, clientX: 9000, clientY: -9000 }));
    });
    expect(canvas.dataset.panning).toBe("true");
    const clampedX = Number(canvas.dataset.panX);
    const clampedY = Number(canvas.dataset.panY);
    expect(clampedX).toBeGreaterThan(0);
    expect(clampedX).toBeLessThan(1000);
    expect(clampedY).toBeLessThan(0);
    expect(Math.abs(clampedY)).toBeLessThan(1000);
    await act(async () => {
      window.dispatchEvent(makePointerEvent("pointerup", { button: 1, clientX: 9000, clientY: -9000 }));
    });

    // 2. Space + drag enters space-pan mode and pans smoothly.
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent("keydown", { code: "Space", key: " ", bubbles: true }));
    });
    expect(canvas.dataset.spacePan).toBe("true");
    await act(async () => {
      canvas.dispatchEvent(makePointerEvent("pointerdown", { button: 0, clientX: 500, clientY: 400 }));
      window.dispatchEvent(makePointerEvent("pointermove", { button: 0, clientX: 460, clientY: 430 }));
      window.dispatchEvent(makePointerEvent("pointerup", { button: 0, clientX: 460, clientY: 430 }));
      window.dispatchEvent(new KeyboardEvent("keyup", { code: "Space", key: " ", bubbles: true }));
    });
    expect(canvas.dataset.spacePan).toBeUndefined();
    expect(scaleBox.style.transform).toContain("translate3d(");

    // 3. Touch two-finger pinch zooms smoothly and cleans up all touch pointers so subsequent
    // single-finger touch tap and drag work normally without stale pinch state.
    const zoomReset = fsRoot.querySelector<HTMLButtonElement>('[data-testid="uil-zoom-reset"]')!;
    await act(async () => zoomReset.click());
    const baseZoom = Number(canvas.dataset.zoom);

    await act(async () => {
      canvas.dispatchEvent(makePointerEvent("pointerdown", { pointerId: 10, pointerType: "touch", clientX: 450, clientY: 350 }));
      canvas.dispatchEvent(makePointerEvent("pointerdown", { pointerId: 11, pointerType: "touch", clientX: 550, clientY: 350 }));
      window.dispatchEvent(makePointerEvent("pointermove", { pointerId: 10, pointerType: "touch", clientX: 400, clientY: 350 }));
      window.dispatchEvent(makePointerEvent("pointermove", { pointerId: 11, pointerType: "touch", clientX: 600, clientY: 350 }));
      // First finger lifts, then second finger lifts later: second finger must also be removed.
      window.dispatchEvent(makePointerEvent("pointerup", { pointerId: 10, pointerType: "touch", clientX: 400, clientY: 350 }));
      window.dispatchEvent(makePointerEvent("pointerup", { pointerId: 11, pointerType: "touch", clientX: 600, clientY: 350 }));
    });
    const zoomAfterPinch = Number(canvas.dataset.zoom);
    expect(zoomAfterPinch).toBeGreaterThan(baseZoom);

    // Subsequent single-finger touch drag pans cleanly without re-triggering pinch zoom.
    const panXBeforeSingleTouch = Number(canvas.dataset.panX);
    await act(async () => {
      canvas.dispatchEvent(makePointerEvent("pointerdown", { pointerId: 12, pointerType: "touch", clientX: 500, clientY: 360 }));
      window.dispatchEvent(makePointerEvent("pointermove", { pointerId: 12, pointerType: "touch", clientX: 540, clientY: 380 }));
      window.dispatchEvent(makePointerEvent("pointerup", { pointerId: 12, pointerType: "touch", clientX: 540, clientY: 380 }));
    });
    expect(Number(canvas.dataset.zoom)).toBe(zoomAfterPinch);
    expect(Number(canvas.dataset.panX)).toBe(panXBeforeSingleTouch + 40);

    // Subsequent single-finger touch tap (<5px) on a preview control opens FloatBar normally.
    await new Promise((r) => setTimeout(r, 140));
    const fsTasksBtn = fsRoot.querySelector<HTMLElement>(`[data-ui-placement="${CONVERSATION_TASKS}"]`)!;
    await act(async () => {
      fsTasksBtn.dispatchEvent(makePointerEvent("pointerdown", { pointerId: 13, pointerType: "touch", clientX: 300, clientY: 160 }));
      window.dispatchEvent(makePointerEvent("pointerup", { pointerId: 13, pointerType: "touch", clientX: 300, clientY: 160 }));
      fsTasksBtn.click();
    });
    await flush();
    expect(Number(canvas.dataset.zoom)).toBe(zoomAfterPinch);
    expect(document.body.querySelector('[data-testid="uil-quick-popover"]')).not.toBeNull();

    // 4. Switching form factor to Phone resets zoom & pan cleanly.
    const phoneBtn = fsRoot.querySelector<HTMLButtonElement>('[data-form-btn="compact"]')!;
    await act(async () => phoneBtn.click());
    await flush();
    expect(canvas.dataset.panX).toBe("0");
    expect(canvas.dataset.panY).toBe("0");

    // 5. Exiting fullscreen resets embedded view cleanly.
    const exitBtn = fsRoot.querySelector<HTMLButtonElement>('[data-testid="uil-fullscreen-toggle"]')!;
    await act(async () => exitBtn.click());
    await flush();
    const embeddedCanvas = host.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    expect(embeddedCanvas.dataset.panX).toBe("0");
    expect(embeddedCanvas.dataset.panY).toBe("0");
  });
});
