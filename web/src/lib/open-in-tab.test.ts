// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { contextMenuProps } from "../ui/context-menu";
import { inDesktopApp, openInNewTabItems } from "./open-in-tab";
import { mainChatHref, parse } from "./router";

type DesktopWindow = { personaDesktop?: unknown };

afterEach(() => {
  delete (window as DesktopWindow).personaDesktop;
  vi.restoreAllMocks();
});

describe("Open in new tab (the user, 2026-12-11)", () => {
  it("opens the row's own address in a tab of its own in a browser", () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const items = openInNewTabItems("/s/example-computer/example-agent");
    expect(items.map((it) => [it.key, it.label])).toEqual([["open-tab", "在新标签页打开"]]); // i18n-ignore
    void items[0].onSelect();
    expect(open).toHaveBeenCalledExactlyOnceWith("/s/example-computer/example-agent", "_blank", "noopener");
  });

  it("offers nothing in the desktop app, which keeps its own windows", () => {
    (window as DesktopWindow).personaDesktop = {};
    expect(inDesktopApp()).toBe(true);
    expect(openInNewTabItems("/persona")).toEqual([]);
  });

  it("gives the main chat an address that opens it, not the Start page", () => {
    expect(mainChatHref("")).toBe("/persona");
    expect(parse("/persona", "")).toEqual({ name: "persona" });
  });
});

describe("a row's right click", () => {
  const event = (shiftKey: boolean) => {
    const target = document.createElement("a");
    return { shiftKey, clientX: 1, clientY: 1, currentTarget: target, target, preventDefault: vi.fn() } as unknown as React.MouseEvent<HTMLElement>;
  };

  it("opens the app's menu, and with Shift leaves the browser its own (Open link in new tab)", () => {
    const open = vi.fn();
    const plain = event(false);
    contextMenuProps(open).onContextMenu(plain);
    expect(plain.preventDefault).toHaveBeenCalled();
    expect(open).toHaveBeenCalledTimes(1);
    const shifted = event(true);
    contextMenuProps(open).onContextMenu(shifted);
    expect(shifted.preventDefault).not.toHaveBeenCalled();
    expect(open).toHaveBeenCalledTimes(1);
  });

  it("opens the app's menu with Shift too in the desktop app, which has no menu of its own", () => {
    (window as DesktopWindow).personaDesktop = {};
    const open = vi.fn();
    const shifted = event(true);
    contextMenuProps(open).onContextMenu(shifted);
    expect(shifted.preventDefault).toHaveBeenCalled();
    expect(open).toHaveBeenCalledTimes(1);
  });
});
