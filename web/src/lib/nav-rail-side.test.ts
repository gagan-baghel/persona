// @vitest-environment jsdom
// Settings › Appearance › Message navigation bar (lib/nav-rail-side.ts): Right is the default and stores nothing.
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { NAV_RAIL_SIDE_KEY, NAV_RAIL_SIDES, navRailSide, setNavRailSide, useNavRailSide } from "./nav-rail-side";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Probe() {
  const side = useNavRailSide();
  return createElement("span", { "data-probe-side": "" }, side);
}

describe("nav rail side preference", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    localStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    localStorage.clear();
  });

  it("defaults to right and treats unknown stored values as right", () => {
    expect(NAV_RAIL_SIDES).toEqual(["right", "left"]);
    expect(navRailSide()).toBe("right");
    expect(localStorage.getItem(NAV_RAIL_SIDE_KEY)).toBeNull();

    localStorage.setItem(NAV_RAIL_SIDE_KEY, "unexpected");
    expect(navRailSide()).toBe("right");
  });

  it("persists left in localStorage and removes the key when reset to right", () => {
    setNavRailSide("left");
    expect(localStorage.getItem(NAV_RAIL_SIDE_KEY)).toBe("left");
    expect(navRailSide()).toBe("left");

    setNavRailSide("right");
    expect(localStorage.getItem(NAV_RAIL_SIDE_KEY)).toBeNull();
    expect(navRailSide()).toBe("right");
  });

  it("syncs useNavRailSide across local updates and cross-tab storage events", async () => {
    await act(async () => root.render(createElement(Probe)));
    const read = () => host.querySelector("[data-probe-side]")?.textContent;
    expect(read()).toBe("right");

    await act(async () => setNavRailSide("left"));
    expect(read()).toBe("left");

    // Another tab resets back to default (key removed)
    localStorage.removeItem(NAV_RAIL_SIDE_KEY);
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: NAV_RAIL_SIDE_KEY }));
    });
    expect(read()).toBe("right");

    // Another tab switches to left
    localStorage.setItem(NAV_RAIL_SIDE_KEY, "left");
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: NAV_RAIL_SIDE_KEY }));
    });
    expect(read()).toBe("left");

    // Storage cleared in another tab (key === null)
    localStorage.clear();
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: null }));
    });
    expect(read()).toBe("right");
  });
});
