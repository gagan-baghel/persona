// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  DEFAULT_ROW_DISPLAY,
  getHiddenNavPages,
  getSidebarRowDisplay,
  HIDDEN_NAV_PAGES_KEY,
  isDefaultRowDisplay,
  isNavPageHidden,
  isProtectedNavPage,
  parseHiddenNavPages,
  parseRowDisplay,
  resetHiddenNavPages,
  resetSidebarRowDisplay,
  restoreHiddenNavPages,
  restoreSidebarRowDisplay,
  ROW_DISPLAY_KEY,
  setNavPageHidden,
  setSidebarRowDisplayOption,
  toggleNavPageHidden,
  toggleSidebarRowDisplayOption,
} from "./sidebar-display";

beforeEach(() => {
  localStorage.clear();
  resetSidebarRowDisplay();
  resetHiddenNavPages();
});

afterEach(() => {
  localStorage.clear();
  resetSidebarRowDisplay();
  resetHiddenNavPages();
});

describe("sidebar row display preferences", () => {
  it("defaults to existing metadata enabled and directionBadge hidden without writing to localStorage", () => {
    expect(getSidebarRowDisplay()).toEqual(DEFAULT_ROW_DISPLAY);
    expect(getSidebarRowDisplay().directionBadge).toBe(false);
    expect(isDefaultRowDisplay(getSidebarRowDisplay())).toBe(true);
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBeNull();
  });

  it("toggles each metadata option independently and cleans storage when back at defaults", () => {
    toggleSidebarRowDisplayOption("machineBadge");
    expect(getSidebarRowDisplay()).toEqual({
      todoTag: true,
      directionBadge: false,
      machineBadge: false,
      originMark: true,
      timestamp: true,
      secondaryHints: true,
    });
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBe('{"machineBadge":false}');

    toggleSidebarRowDisplayOption("directionBadge");
    expect(getSidebarRowDisplay().directionBadge).toBe(true);
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBe('{"directionBadge":true,"machineBadge":false}');

    setSidebarRowDisplayOption("originMark", false);
    setSidebarRowDisplayOption("timestamp", false);
    setSidebarRowDisplayOption("secondaryHints", false);
    expect(getSidebarRowDisplay()).toEqual({
      todoTag: true,
      directionBadge: true,
      machineBadge: false,
      originMark: false,
      timestamp: false,
      secondaryHints: false,
    });

    const before = resetSidebarRowDisplay();
    expect(before).toEqual({
      todoTag: true,
      directionBadge: true,
      machineBadge: false,
      originMark: false,
      timestamp: false,
      secondaryHints: false,
    });
    expect(getSidebarRowDisplay()).toEqual(DEFAULT_ROW_DISPLAY);
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBeNull();

    restoreSidebarRowDisplay(before);
    expect(getSidebarRowDisplay()).toEqual(before);
  });

  it("recovers safely from corrupted storage values and syncs across tabs", () => {
    expect(parseRowDisplay("not-json")).toEqual(DEFAULT_ROW_DISPLAY);
    expect(parseRowDisplay("null")).toEqual(DEFAULT_ROW_DISPLAY);
    expect(parseRowDisplay('{"machineBadge":"nope","directionBadge":"nope","originMark":false}')).toEqual({
      todoTag: true,
      directionBadge: false,
      machineBadge: true,
      originMark: false,
      timestamp: true,
      secondaryHints: true,
    });
    expect(parseRowDisplay('{"directionBadge":true}').directionBadge).toBe(true);

    localStorage.setItem(ROW_DISPLAY_KEY, '{"timestamp":false}');
    window.dispatchEvent(new StorageEvent("storage", { key: ROW_DISPLAY_KEY }));
    expect(getSidebarRowDisplay().timestamp).toBe(false);
    expect(getSidebarRowDisplay().directionBadge).toBe(false);
    expect(getSidebarRowDisplay().machineBadge).toBe(true);

    localStorage.clear();
    window.dispatchEvent(new StorageEvent("storage", { key: null }));
    expect(getSidebarRowDisplay()).toEqual(DEFAULT_ROW_DISPLAY);
  });
});

describe("sidebar hidden navigation page preferences", () => {
  it("hides and restores optional built-in and extension pages while protecting core Settings", () => {
    expect(getHiddenNavPages().size).toBe(0);
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toBeNull();

    toggleNavPageHidden("review-center");
    toggleNavPageHidden("p:demo/panel");
    expect(isNavPageHidden("review-center")).toBe(true);
    expect(isNavPageHidden("p:demo/panel")).toBe(true);
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toBe('["p:demo/panel","review-center"]');

    // Core protected entry cannot be hidden through API or tampered storage
    expect(isProtectedNavPage("settings")).toBe(true);
    setNavPageHidden("settings", true);
    toggleNavPageHidden("settings");
    expect(isNavPageHidden("settings")).toBe(false);
    expect(parseHiddenNavPages('["settings","review-center"]').has("settings")).toBe(false);
    expect(parseHiddenNavPages('["settings","review-center"]').has("review-center")).toBe(true);

    const before = resetHiddenNavPages();
    expect(before.sort()).toEqual(["p:demo/panel", "review-center"]);
    expect(getHiddenNavPages().size).toBe(0);
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toBeNull();

    restoreHiddenNavPages([...before, "settings"]);
    expect([...getHiddenNavPages()].sort()).toEqual(["p:demo/panel", "review-center"]);
  });

  it("syncs hidden navigation pages across tabs via storage events", () => {
    localStorage.setItem(HIDDEN_NAV_PAGES_KEY, '["kb","p:ext/tool"]');
    window.dispatchEvent(new StorageEvent("storage", { key: HIDDEN_NAV_PAGES_KEY }));
    expect(isNavPageHidden("kb")).toBe(true);
    expect(isNavPageHidden("p:ext/tool")).toBe(true);

    localStorage.removeItem(HIDDEN_NAV_PAGES_KEY);
    window.dispatchEvent(new StorageEvent("storage", { key: HIDDEN_NAV_PAGES_KEY }));
    expect(getHiddenNavPages().size).toBe(0);
  });
});
