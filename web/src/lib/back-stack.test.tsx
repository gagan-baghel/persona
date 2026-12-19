// @vitest-environment jsdom
import { act, StrictMode, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { overlayDepth, useCloseOnBack } from "./back-close";
import { useBackStack } from "./back-stack";
import { navigate } from "./router";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 40)); });
const flush = async () => { for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); }); };
const goBack = () => act(async () => {
  const popped = new Promise<void>((r) => addEventListener("popstate", () => r(), { once: true }));
  history.back();
  await popped;
});

beforeEach(async () => {
  history.pushState(null, "", "/s/m/a");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await settle();
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  await settle();
});

describe("useBackStack (#11643)", () => {
  it("registers child levels above parent panel even when mounted directly at depth > 0 in StrictMode", async () => {
    const events: string[] = [];
    let pushLevel!: () => void;

    function Child({ narrow }: { narrow: boolean }) {
      const [levels, setLevels] = useState(["file-1"]);
      pushLevel = () => setLevels((l) => [...l, `file-${l.length + 1}`]);
      useBackStack(
        levels.length,
        (n) => {
          events.push(`pop:${n}`);
          setLevels((l) => l.slice(0, n));
        },
        narrow,
      );
      return <div data-levels={levels.join(",")} />;
    }

    function Parent({ narrow }: { narrow: boolean }) {
      const [open, setOpen] = useState(true);
      useCloseOnBack(
        open,
        (navigating) => {
          if (navigating) return;
          events.push("close-panel");
          setOpen(false);
        },
        narrow,
      );
      return open ? <Child narrow={narrow} /> : null;
    }

    await act(async () => root.render(<StrictMode><Parent narrow /></StrictMode>));
    await flush();
    expect(overlayDepth()).toBe(2);

    await act(async () => pushLevel());
    await flush();
    expect(overlayDepth()).toBe(3);

    await goBack();
    await flush();
    expect(events).toEqual(["pop:1"]);
    expect(overlayDepth()).toBe(2);

    await goBack();
    await flush();
    expect(events).toEqual(["pop:1", "pop:0"]);
    expect(overlayDepth()).toBe(1);

    await goBack();
    await flush();
    expect(events).toEqual(["pop:1", "pop:0", "close-panel"]);
    expect(overlayDepth()).toBe(0);
  });

  it("ignores navigating callbacks so route navigation preserves stack state until unmount, and unwinds when narrow turns off", async () => {
    const popped = vi.fn();
    const panelClosed = vi.fn();

    function Child({ narrow }: { narrow: boolean }) {
      useBackStack(2, popped, narrow);
      return <div />;
    }

    function Parent({ narrow }: { narrow: boolean }) {
      useCloseOnBack(true, (navigating) => { if (!navigating) panelClosed(); }, narrow);
      return <Child narrow={narrow} />;
    }

    await act(async () => root.render(<Parent narrow />));
    await flush();
    expect(overlayDepth()).toBe(3);

    // Turning narrow off (rotation to desktop) removes all overlay entries without firing pop/close.
    await act(async () => root.render(<Parent narrow={false} />));
    await settle();
    expect(overlayDepth()).toBe(0);
    expect(popped).not.toHaveBeenCalled();
    expect(panelClosed).not.toHaveBeenCalled();

    // Turning narrow back on re-registers all entries; navigating unwinds them cleanly without popping child state.
    await act(async () => root.render(<Parent narrow />));
    await flush();
    expect(overlayDepth()).toBe(3);

    await act(async () => navigate("/settings"));
    await settle();
    expect(location.pathname).toBe("/settings");
    expect(overlayDepth()).toBe(0);
    expect(popped).not.toHaveBeenCalled();
    expect(panelClosed).not.toHaveBeenCalled();

    await goBack();
    await flush();
    expect(location.pathname).toBe("/s/m/a");
    expect(overlayDepth()).toBe(0);
  });
});
