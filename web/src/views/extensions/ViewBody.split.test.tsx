// @vitest-environment jsdom
// Split layout side-pane drawer behavior on narrow screens: selecting an interactive sidebar row or link collapses the
// drawer just like picking a file in file_tree, while static rows, disabled/busy rows, inline row controls/menus, and
// directory toggles keep the drawer open. Desktop lg:block presentation stays intact.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { loadPages } from "../../lib/lazy-page";
import { readView, type UIAction, type UIView } from "../../lib/extension-ui";
import { openLink } from "../../lib/links";
import { INERT, ViewSections, type ViewHandlers } from "./ViewBody";
import { streamItemRenderer } from "./NativeStreamItems";

vi.mock("../../lib/links", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/links")>();
  return { ...actual, openLink: vi.fn() };
});

const viewport = vi.hoisted(() => {
  const state = { narrow: false };
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = (query: string) => ({
    get matches() { return state.narrow && query === "(max-width: 1023px)"; },
    addEventListener() {},
    removeEventListener() {},
  });
  return state;
});

let host: HTMLDivElement | null = null;
let root: Root | null = null;

beforeAll(() => loadPages(), 60_000);

afterEach(() => {
  act(() => root?.unmount());
  root = null;
  host?.remove();
  host = null;
  viewport.narrow = false;
  vi.clearAllMocks();
});

function mountSplit(view: UIView, extra: Partial<Parameters<typeof ViewSections>[0]> = {}) {
  host = document.createElement("div");
  document.body.append(host);
  const r = createRoot(host);
  root = r;
  act(() => r.render(<ViewSections view={view} {...INERT} {...extra} />));
  return {
    host,
    rerender: (nextView: UIView, nextExtra: Partial<Parameters<typeof ViewSections>[0]> = {}) => {
      act(() => r.render(<ViewSections view={nextView} {...INERT} {...nextExtra} />));
    },
  };
}

const click = (el: Element | null | undefined) => {
  if (!el) throw new Error("target element not found");
  act(() => (el as HTMLElement).click());
};

const drawerToggle = (el: HTMLElement) => el.querySelector<HTMLButtonElement>("aside > button[aria-expanded]")!;
const drawerBody = (el: HTMLElement) => el.querySelector<HTMLDivElement>("aside > div")!;
const buttonByText = (el: Element, text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.includes(text));
const nativeStream = (extra: Partial<ViewHandlers> = {}) => {
  const press = extra.onPress ?? INERT.onPress;
  const handlers: ViewHandlers = { ...INERT, canPress: () => true, ...extra, onPress: (a, destructive, picked) => { press(a, destructive); picked?.(); } };
  return { ...handlers, nodeHandlers: () => handlers, renderItem: streamItemRenderer() };
};

const SPLIT_ROW_VIEW: UIView = readView({
  layout: "split",
  sections: [
    {
      key: "nav",
      pane: "side",
      title: "Navigation",
      items: [
        { type: "row", key: "group-label", title: "Static heading row" },
        {
          type: "row",
          key: "item-a",
          title: "Overview",
          action: { id: "select_overview", values: { page: "overview" } },
        },
        {
          type: "row",
          key: "item-b",
          title: "Details",
          action: { id: "select_details", set: { tab: "details" } },
          control: { kind: "switch", name: "pin_details", on: false, action: { id: "toggle_pin" } },
          actions: [{ title: "Rename", action: { id: "rename_details" } }],
        },
        {
          type: "row",
          key: "item-open",
          title: "External guide",
          action: { id: "open_guide", open: "https://example.com/guide" },
        },
        {
          type: "row",
          key: "item-push",
          title: "Subpage",
          action: { id: "open_subpage", push: { state: "sub" } },
        },
        {
          type: "row",
          key: "item-step",
          title: "Priority",
          control: { kind: "stepper", name: "prio", value: 1, min: 0, max: 5, step: 1, action: { id: "set_prio" } },
        },
        {
          type: "row",
          key: "item-locked",
          title: "Disabled item",
          action: { id: "select_locked" },
        },
        {
          type: "link",
          key: "ext-doc",
          title: "Documentation",
          url: "https://example.com/docs",
        },
      ],
    },
    {
      key: "main",
      items: [{ type: "text", key: "body", text: "Main detail content" }],
    },
  ],
});

describe("ViewBody split layout sidebar drawer", () => {
  it("closes the narrow-screen drawer when selecting an interactive sidebar row (action, set/choose, open, push) and keeps lg:block for desktop", () => {
    viewport.narrow = true;
    const pressed: UIAction[] = [];
    const { host: el, rerender } = mountSplit(SPLIT_ROW_VIEW, {
      chosen: "select_overview",
      onPress: (a) => pressed.push(a),
    });

    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(body.classList.contains("hidden")).toBe(true);
    expect(body.classList.contains("lg:block")).toBe(true);

    // Open drawer and pick a selectable row with local set action.
    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(body.classList.contains("block")).toBe(true);
    expect(body.classList.contains("hidden")).toBe(false);

    const overviewBtn = buttonByText(body, "Overview")!;
    expect(overviewBtn.getAttribute("aria-pressed")).toBe("true");
    expect(overviewBtn.className).toContain("bg-accent-tint");

    const detailsBtn = buttonByText(body, "Details")!;
    detailsBtn.focus();
    click(detailsBtn);
    expect(pressed.map((a) => a.id)).toEqual(["select_details"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle);
    expect(body.classList.contains("hidden")).toBe(true);
    expect(body.classList.contains("lg:block")).toBe(true);

    // Re-open with updated chosen highlight and pick an open-link row.
    rerender(SPLIT_ROW_VIEW, { chosen: "select_details", onPress: (a) => pressed.push(a) });
    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(buttonByText(body, "Details")?.getAttribute("aria-pressed")).toBe("true");

    click(buttonByText(body, "External guide"));
    expect(pressed.map((a) => a.id)).toEqual(["select_details", "open_guide"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(body.classList.contains("hidden")).toBe(true);

    // Re-open and pick a push navigation row.
    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    click(buttonByText(body, "Subpage"));
    expect(pressed.map((a) => a.id)).toEqual(["select_details", "open_guide", "open_subpage"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(body.classList.contains("hidden")).toBe(true);
  });

  it("closes the narrow-screen drawer on primary link click, but not on modified or non-primary clicks", () => {
    viewport.narrow = true;
    const { host: el } = mountSplit(SPLIT_ROW_VIEW);
    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    const link = body.querySelector<HTMLAnchorElement>('a[href="https://example.com/docs"]')!;

    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Modified clicks and a middle click keep their native behavior and leave the drawer open.
    for (const init of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      act(() => {
        link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ...init }));
      });
      expect(openLink).not.toHaveBeenCalled();
      expect(toggle.getAttribute("aria-expanded")).toBe("true");
    }

    // Plain primary click opens the link, collapses the drawer, and leaves focus on its visible toggle.
    link.focus();
    act(() => {
      link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
    });
    expect(openLink).toHaveBeenCalledWith("https://example.com/docs", "Documentation", undefined);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle);
    expect(body.classList.contains("hidden")).toBe(true);
  });

  it("does not close the drawer on static rows, disabled/busy rows, or inline row controls and auxiliary menu actions", () => {
    const pressed: UIAction[] = [];
    const controls: [string, string][] = [];
    const { host: el, rerender } = mountSplit(SPLIT_ROW_VIEW, {
      onPress: (a) => pressed.push(a),
      onControl: (c, v) => controls.push([c.name, v]),
      canPress: (a) => a.id !== "select_locked",
    });
    const toggle = drawerToggle(el);
    const body = drawerBody(el);

    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Static row without action must not close drawer.
    const staticRow = [...body.querySelectorAll("div")].find((d) => d.textContent === "Static heading row")!;
    click(staticRow);
    expect(pressed).toEqual([]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Disabled row (canPress === false) must not fire onPress or close drawer.
    const lockedBtn = buttonByText(body, "Disabled item") as HTMLButtonElement;
    expect(lockedBtn.disabled).toBe(true);
    click(lockedBtn);
    expect(pressed).toEqual([]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Trailing switch inside an interactive row must not close drawer.
    const sw = body.querySelector<HTMLButtonElement>('[role="switch"]')!;
    click(sw);
    expect(controls).toEqual([["pin_details", "true"]]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Inline stepper inside a row must not close drawer.
    const stepperGroup = body.querySelector('[role="group"][aria-label="Priority"]')!;
    const plusBtn = stepperGroup.querySelectorAll("button")[1];
    click(plusBtn);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Row auxiliary "…" menu button and its menu item must not close drawer.
    const moreBtn = body.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]')!;
    click(moreBtn);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const renameItem = [...document.body.querySelectorAll('[role="menuitem"]')].find((m) => m.textContent?.includes("Rename"));
    click(renameItem);
    expect(pressed.map((a) => a.id)).toEqual(["rename_details"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Busy state disables interactive rows and must not fire onPress or close drawer.
    rerender(SPLIT_ROW_VIEW, {
      busy: "select_overview",
      onPress: (a) => pressed.push(a),
      canPress: (a) => a.id !== "select_locked",
    });
    const overviewBtn = buttonByText(body, "Overview") as HTMLButtonElement;
    expect(overviewBtn.disabled).toBe(true);
    click(overviewBtn);
    expect(pressed.map((a) => a.id)).toEqual(["rename_details"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
  });

  it("closes the narrow-screen drawer for a native-stream row and restores focus without scrolling", () => {
    viewport.narrow = true;
    const pressed: UIAction[] = [];
    const { host: el } = mountSplit(SPLIT_ROW_VIEW, nativeStream({ onPress: (a) => pressed.push(a) }));
    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    const focus = vi.spyOn(toggle, "focus");

    click(toggle);
    const row = buttonByText(body, "Overview")!;
    row.focus();
    click(row);

    expect(pressed.map((a) => a.id)).toEqual(["select_overview"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(document.activeElement).toBe(toggle);
    expect(body.classList.contains("hidden")).toBe(true);
  });

  it("closes the narrow-screen drawer for a native-stream link only on an unmodified primary click", () => {
    viewport.narrow = true;
    const { host: el } = mountSplit(SPLIT_ROW_VIEW, nativeStream());
    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    const link = buttonByText(body, "Documentation")!;

    click(toggle);
    for (const init of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      act(() => {
        link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ...init }));
      });
      expect(toggle.getAttribute("aria-expanded")).toBe("true");
    }
    // Existing external-link activation is unchanged; only drawer dismissal is primary-click-only.
    expect(openLink).toHaveBeenCalledTimes(5);
    vi.mocked(openLink).mockClear();

    const focus = vi.spyOn(toggle, "focus");
    link.focus();
    act(() => {
      link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
    });
    expect(openLink).toHaveBeenCalledWith("https://example.com/docs", "Documentation");
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(document.activeElement).toBe(toggle);
  });

  it("keeps the native-stream drawer open for disabled or busy rows and inline auxiliary controls", () => {
    viewport.narrow = true;
    const pressed: UIAction[] = [];
    const onPress = (a: UIAction) => pressed.push(a);
    const canPress = (a: UIAction) => a.id !== "select_locked";
    const { host: el, rerender } = mountSplit(SPLIT_ROW_VIEW, nativeStream({ onPress, canPress }));
    const toggle = drawerToggle(el);
    const body = drawerBody(el);

    click(toggle);
    const disabledRow = buttonByText(body, "Disabled item")!;
    expect(disabledRow.disabled).toBe(true);
    click(disabledRow);
    expect(pressed).toEqual([]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    click(body.querySelector('[role="switch"]'));
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    const more = buttonByText(body, "Details")!.parentElement!.querySelector<HTMLButtonElement>("button[title]")!;
    click(more);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    click(buttonByText(body, "Rename"));
    expect(pressed.map((a) => a.id)).toEqual(["rename_details"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    rerender(SPLIT_ROW_VIEW, nativeStream({ busy: "select_overview", onPress, canPress }));
    const busyRow = buttonByText(body, "Overview")!;
    expect(busyRow.disabled).toBe(true);
    click(busyRow);
    expect(pressed.map((a) => a.id)).toEqual(["rename_details"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
  });

  it("matches file_tree behavior: folder toggles stay open, file selection closes the drawer", () => {
    viewport.narrow = true;
    const acted: [string, Record<string, string> | undefined][] = [];
    const view: UIView = readView({
      layout: "split",
      sections: [
        {
          key: "files",
          pane: "side",
          title: "Files",
          items: [
            {
              type: "file_tree",
              key: "tree",
              selected: "src/app.ts",
              action: { id: "open_file" },
              entries: [
                { path: "src/app.ts", status: "modified" },
                { path: "src/util.ts", status: "added" },
              ],
            },
          ],
        },
        {
          key: "main",
          items: [{ type: "text", key: "code", text: "Code pane" }],
        },
      ],
    });

    const { host: el } = mountSplit(view, { onAct: (a, v) => { acted.push([a.id, v]); } });
    const toggle = drawerToggle(el);
    const body = drawerBody(el);

    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Clicking directory toggle collapses/expands folder without closing the drawer.
    const dirBtn = body.querySelector<HTMLButtonElement>('[role="tree"] button[aria-expanded]')!;
    expect(dirBtn.getAttribute("aria-expanded")).toBe("true");
    click(dirBtn);
    expect(dirBtn.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    click(dirBtn);
    expect(dirBtn.getAttribute("aria-expanded")).toBe("true");
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    // Clicking a file triggers onAct and closes the drawer.
    const fileBtn = [...body.querySelectorAll<HTMLButtonElement>('[role="tree"] button')].find((b) => b.textContent?.includes("util.ts"))!;
    fileBtn.focus();
    click(fileBtn);
    expect(acted).toEqual([["open_file", { path: "src/util.ts" }]]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle);
    expect(body.classList.contains("hidden")).toBe(true);
  });

  it("preserves diff reveal scrolling when an action-free file tree closes the drawer", () => {
    viewport.narrow = true;
    const view: UIView = readView({
      layout: "split",
      sections: [
        {
          key: "files",
          pane: "side",
          title: "Files",
          items: [
            {
              type: "file_tree",
              key: "tree",
              entries: [{ path: "src/util.ts", status: "modified" }],
            },
          ],
        },
        {
          key: "main",
          items: [{ type: "text", key: "diff", text: "Diff for src/util.ts" }],
        },
      ],
    });

    const { host: el } = mountSplit(view);
    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    const target = el.querySelector<HTMLElement>("p")!;
    target.dataset.diffPath = "src/util.ts";
    const reveal = vi.fn();
    target.scrollIntoView = reveal;
    const focus = vi.spyOn(toggle, "focus");

    click(toggle);
    const fileBtn = [...body.querySelectorAll<HTMLButtonElement>('[role="tree"] button')].find((b) => b.textContent?.includes("util.ts"))!;
    fileBtn.focus();
    click(fileBtn);

    expect(reveal).toHaveBeenCalledWith(expect.objectContaining({ block: "start" }));
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(reveal.mock.invocationCallOrder[0]).toBeLessThan(focus.mock.invocationCallOrder[0]!);
    expect(document.activeElement).toBe(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
  });

  it("keeps keyboard focus on the clicked row when desktop lg:block stays visible", () => {
    const pressed: UIAction[] = [];
    const { host: el } = mountSplit(SPLIT_ROW_VIEW, {
      onPress: (a) => pressed.push(a),
    });
    const body = drawerBody(el);
    const overviewBtn = buttonByText(body, "Overview") as HTMLButtonElement;

    // On desktop (>=1024px), the drawer toggle stays false while lg:block keeps the side pane visible.
    overviewBtn.focus();
    click(overviewBtn);
    expect(pressed.map((a) => a.id)).toEqual(["select_overview"]);
    expect(document.activeElement).toBe(overviewBtn);
    expect(drawerToggle(el).getAttribute("aria-expanded")).toBe("false");
    expect(body.classList.contains("lg:block")).toBe(true);
  });

  it("keeps row focus on desktop even when the drawer was opened at a narrower size", () => {
    viewport.narrow = true;
    const pressed: UIAction[] = [];
    const { host: el } = mountSplit(SPLIT_ROW_VIEW, {
      onPress: (a) => pressed.push(a),
    });
    const toggle = drawerToggle(el);
    const body = drawerBody(el);
    const overviewBtn = buttonByText(body, "Overview") as HTMLButtonElement;

    click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    overviewBtn.focus();
    viewport.narrow = false;
    click(overviewBtn);

    expect(pressed.map((a) => a.id)).toEqual(["select_overview"]);
    expect(document.activeElement).toBe(overviewBtn);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(body.classList.contains("lg:block")).toBe(true);
  });
});
