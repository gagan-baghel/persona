// @vitest-environment jsdom
// Tab in an open menu (#2434): the menu closes and the key keeps its default, so the browser moves the focus on from the
// menu's button. The menu keeps the DOM focus on its button and draws the highlight, so without this Tab moved the focus
// to a control behind a menu that stayed open.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Menu } from "./atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
let button: HTMLButtonElement;

beforeEach(() => {
  window.matchMedia = ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
  // jsdom has no CSS.escape; the menu's outside-press check calls it
  const css = ((globalThis as { CSS?: Partial<typeof CSS> }).CSS ??= {});
  css.escape ??= (s: string) => s.replace(/[^\w-]/g, (c) => `\\${c}`);
  button = document.createElement("button");
  host = document.createElement("div");
  document.body.append(button, host);
  root = createRoot(host);
  button.focus();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  button.remove();
});

function Open() {
  const [open, setOpen] = useState(true);
  return open ? <Menu anchor={button} onClose={() => setOpen(false)} items={[{ key: "copy", label: "Copy", onSelect: () => {} }, { key: "close", label: "Close", confirm: "Close now", onSelect: () => {} }]} /> : null;
}

const key = (k: string, shiftKey = false) => {
  const e = new KeyboardEvent("keydown", { key: k, shiftKey, bubbles: true, cancelable: true });
  act(() => void (document.activeElement ?? document.body).dispatchEvent(e));
  return e;
};

describe("Tab in an open menu", () => {
  it.each([false, true])("closes it and lets the focus move on from its button (Shift: %s)", (shift) => {
    act(() => root.render(<Open />));
    key("ArrowDown");
    const tab = key("Tab", shift);
    expect(document.querySelector("[data-menu]")).toBeNull();
    expect(tab.defaultPrevented).toBe(false);
    expect(document.activeElement).toBe(button);
  });

  it("gives the focus back to the button first when the pointer left it on a row asking to confirm", () => {
    act(() => root.render(<Open />));
    const row = [...document.querySelectorAll<HTMLElement>("[role=menuitem]")].find((b) => b.textContent === "Close")!;
    row.focus();
    act(() => row.click());
    expect(row.textContent).toBe("Close now");
    const tab = key("Tab");
    expect(document.querySelector("[data-menu]")).toBeNull();
    expect(tab.defaultPrevented).toBe(false);
    expect(document.activeElement).toBe(button);
  });
});

describe("Menu active descendant", () => {
  const items = (): React.ComponentProps<typeof Menu>["items"] => [
    { key: "copy", label: "Copy", onSelect: () => {} },
    { key: "locked", label: "Locked", disabled: true, onSelect: () => {} },
    { key: "move", label: "Move", onSelect: () => {} },
  ];
  const rows = () => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
  const menu = () => document.querySelector<HTMLElement>('[role="menu"]')!;

  it("waits for placement to make the panel visible before focusing it and does not re-focus on resize", () => {
    const seen: string[] = [];
    const focused = (event: FocusEvent) => {
      const el = event.target as HTMLElement | null;
      if (el?.getAttribute("role") === "menu") seen.push(getComputedStyle(el).visibility);
    };
    document.addEventListener("focusin", focused);
    try {
      act(() => root.render(<Menu anchor={button} onClose={() => {}} items={items()} />));
      // jsdom accepts a hidden panel's focus; record the style too, which real Chromium requires to be visible.
      expect(seen).toEqual(["visible"]);
      expect(document.activeElement).toBe(menu());

      // Repositioning on resize or re-rendering must not re-focus the panel or pull focus off an active row.
      const row = rows()[0];
      row.focus();
      act(() => void window.dispatchEvent(new Event("resize")));
      act(() => root.render(<Menu anchor={button} onClose={() => {}} items={items()} />));
      expect(seen).toEqual(["visible"]);
      expect(document.activeElement).toBe(row);
    } finally {
      document.removeEventListener("focusin", focused);
    }
  });

  it("leaves no delayed focus behind when closed right after opening", async () => {
    const other = document.createElement("button");
    document.body.append(other);
    try {
      act(() => root.render(<Open />));
      expect(document.activeElement?.getAttribute("role")).toBe("menu");
      key("Escape");
      expect(document.querySelector("[data-menu]")).toBeNull();
      expect(document.activeElement).toBe(button);
      other.focus();
      await act(async () => {
        await Promise.resolve();
      });
      expect(document.activeElement).toBe(other);
    } finally {
      other.remove();
    }
  });

  it("moves the focus into the menu and names the highlighted row on its panel", () => {
    act(() => root.render(<Menu anchor={button} onClose={() => {}} items={items()} />));
    const ids = rows().map((row) => row.id);
    expect(ids.every(Boolean)).toBe(true);
    expect(new Set(ids).size).toBe(3);
    // a plain button cannot carry aria-activedescendant, so the menu panel takes the focus and names the row
    expect(button.getAttribute("aria-activedescendant")).toBeNull();
    expect(document.activeElement).toBe(menu());
    expect(menu().getAttribute("aria-activedescendant")).toBeNull();

    key("ArrowDown");
    expect(document.activeElement).toBe(menu());
    expect(button.getAttribute("aria-activedescendant")).toBeNull();
    expect(menu().getAttribute("aria-activedescendant")).toBe(ids[0]);

    key("ArrowDown");
    expect(rows()[2].id).toBe(ids[2]);
    expect(button.getAttribute("aria-activedescendant")).toBeNull();
    expect(menu().getAttribute("aria-activedescendant")).toBe(ids[2]);
    expect(document.activeElement).toBe(menu());

    key("ArrowUp");
    expect(menu().getAttribute("aria-activedescendant")).toBe(ids[0]);
    act(() => root.render(<Menu anchor={button} onClose={() => {}} items={items()} />));
    expect(rows()[0].id).toBe(ids[0]);
    expect(menu().getAttribute("aria-activedescendant")).toBe(ids[0]);
  });

  it.each(["ArrowRight", "Enter"])("waits for a submenu to be visible before focusing it via %s and returns focus on ArrowLeft", (openKey) => {
    const seen: Array<{ panel: HTMLElement; visibility: string }> = [];
    const focused = (event: FocusEvent) => {
      const el = event.target as HTMLElement | null;
      if (el?.getAttribute("role") === "menu") seen.push({ panel: el, visibility: getComputedStyle(el).visibility });
    };
    document.addEventListener("focusin", focused);
    try {
      act(() => root.render(<Menu anchor={button} onClose={() => {}} items={[{ key: "more", label: "More", children: [{ key: "child", label: "Child", onSelect: () => {} }], onSelect: () => {} }]} />));
      const parentRow = rows()[0];
      key("ArrowDown");
      key(openKey);
      const panels = [...document.querySelectorAll<HTMLElement>('[role="menu"]')];
      const child = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((row) => row.textContent === "Child")!;
      expect(panels).toHaveLength(2);
      expect(child.id).not.toBe("");
      expect(panels[1].getAttribute("aria-activedescendant")).toBe(child.id);
      expect(document.activeElement).toBe(panels[1]);
      expect(button.getAttribute("aria-activedescendant")).toBeNull();
      expect(seen).toEqual([
        { panel: panels[0], visibility: "visible" },
        { panel: panels[1], visibility: "visible" },
      ]);

      key("ArrowLeft");
      expect(document.querySelectorAll('[role="menu"]')).toHaveLength(1);
      expect(document.activeElement).toBe(panels[0]);
      expect(panels[0].getAttribute("aria-activedescendant")).toBe(parentRow.id);
      expect(seen).toEqual([
        { panel: panels[0], visibility: "visible" },
        { panel: panels[1], visibility: "visible" },
        { panel: panels[0], visibility: "visible" },
      ]);
    } finally {
      document.removeEventListener("focusin", focused);
    }
  });

  it("returns the focus to its button when a key closes it", () => {
    act(() => root.render(<Open />));
    key("ArrowDown");
    expect(document.activeElement?.getAttribute("role")).toBe("menu");
    key("Escape");
    expect(document.querySelector("[data-menu]")).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("keeps a typing field's focus and names the row on it", () => {
    const field = document.createElement("input");
    field.setAttribute("role", "combobox");
    document.body.append(field);
    field.focus();
    try {
      act(() => root.render(<Menu anchor={field} onClose={() => {}} items={items()} />));
      const ids = rows().map((row) => row.id);
      expect(document.activeElement).toBe(field);
      expect(field.getAttribute("aria-activedescendant")).toBeNull();

      key("ArrowDown");
      expect(document.activeElement).toBe(field);
      expect(field.getAttribute("aria-activedescendant")).toBe(ids[0]);

      // the field's own value comes back when the menu closes
      act(() => root.render(null));
      expect(field.getAttribute("aria-activedescendant")).toBeNull();
    } finally {
      field.remove();
    }
  });

  it("keeps a typing field's focus when a button-anchored menu and submenu open from it", () => {
    const composer = document.createElement("textarea");
    const seen: string[] = [];
    const focused = (event: FocusEvent) => {
      const el = event.target as HTMLElement | null;
      if (el?.getAttribute("role") === "menu") seen.push(getComputedStyle(el).visibility);
    };
    document.body.append(composer);
    composer.focus();
    document.addEventListener("focusin", focused);
    try {
      act(() => root.render(<Menu anchor={button} onClose={() => {}} items={[{ key: "more", label: "More", children: [{ key: "child", label: "Child", onSelect: () => {} }], onSelect: () => {} }]} />));
      expect(seen).toEqual([]);
      expect(document.activeElement).toBe(composer);

      key("ArrowDown");
      key("ArrowRight");
      const child = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((row) => row.textContent === "Child")!;
      expect(seen).toEqual([]);
      expect(document.activeElement).toBe(composer);
      expect(composer.getAttribute("aria-activedescendant")).toBe(child.id);

      act(() => root.render(null));
      expect(composer.getAttribute("aria-activedescendant")).toBeNull();
      expect(document.activeElement).toBe(composer);
    } finally {
      document.removeEventListener("focusin", focused);
      composer.remove();
    }
  });
});
