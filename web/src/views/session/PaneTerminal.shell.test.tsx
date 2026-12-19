// @vitest-environment jsdom
// The single-pane terminal as the Terminal page draws it (`/shell`, #24422): the saved commands from a header button
// where the key bar is not shown (a mouse), from the key bar where it is (a finger), a shell's defaults while nobody
// edited the list and an edited list as it is; a pick types the command without Return, ↵ runs it on purpose; the
// open tab's Rename tab… and Close tab first in the header's ⋯, whose "Close this pane" they stand for.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { DEFAULT_SHORTCUTS, SHELL_SHORTCUTS } from "../../lib/terminal";
import type { MenuItem } from "../../ui/atoms";
import { TERMINAL_HISTORY } from "../terminal/terminal-actions-placements";
import { PaneTerminal } from "./TerminalPanel";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
});

const env = vi.hoisted(() => ({
  machines: [{ id: "m1", name: "Server", online: true }],
  sessions: {},
  features: ["terminal_panes", "terminal_control", "terminal_stream"],
  feeds: [] as { typeText: ReturnType<typeof vi.fn>; focus: ReturnType<typeof vi.fn>; loadOlder: ReturnType<typeof vi.fn> }[],
  snapshot: {
    mode: "stream" as const,
    loaded: true,
    ready: true,
    offline: false,
    stale: false,
    paused: false,
    wants: true,
    control: "active" as "active" | "starting" | "off" | "declined" | "busy" | "fitted",
    typing: true,
    wrap: false,
    older: [] as string[],
    hasOlder: false,
    loadingOlder: false,
    atLimit: false,
    cols: 120,
    rows: 40,
    fontFamily: "monospace",
    fontSize: 13,
    palette: {},
    mods: { ctrl: "off", alt: "off", shift: "off", usedWhileHeld: false },
    selection: false,
  },
}));

vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  useStore: (read: (s: unknown) => unknown) => read(env),
  getSession: () => undefined,
  refresh: vi.fn(async () => {}),
}));

vi.mock("./terminal/feed", () => ({
  TerminalFeed: class {
    cwd = "";
    driving = true;
    typeText = vi.fn();
    focus = vi.fn();
    loadOlder = vi.fn(async () => {});
    constructor() {
      env.feeds.push(this);
    }
    subscribe = () => () => {};
    snapshot = () => env.snapshot;
    mount = vi.fn(async () => {});
    dispose = vi.fn();
    retry = vi.fn();
    setWants = vi.fn();
    setWrap = vi.fn();
    hasSelection = () => false;
    selectedText = () => "";
    clearFind = vi.fn();
    pressKey = vi.fn();
    pressBare = vi.fn();
  },
}));

let host: HTMLDivElement, slot: HTMLSpanElement, root: Root;
const SHORTCUTS = () => t("session-terminal-keybar.shortcuts");
const buttons = (label: string) => [...document.querySelectorAll<HTMLButtonElement>(`button[aria-label="${label}"]`)];
const popoverRows = () => [...document.querySelectorAll<HTMLButtonElement>(`[role="dialog"][aria-label="${t("session-terminal-shortcuts.title")}"] button[title]:not([aria-label])`)].map((b) => b.textContent);

function draw(props: Partial<Parameters<typeof PaneTerminal>[0]> = {}) {
  return act(async () =>
    root.render(<PaneTerminal mid="m1" sid="pane:w9:p1" slot={slot} live compact fullSupported={false} shortcutDefaults={SHELL_SHORTCUTS} shortcutsInHeader {...props} />),
  );
}

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem("persona.terminal.keyBar", "0"); // a mouse: no key bar
  env.feeds.length = 0;
  env.snapshot = {
    mode: "stream",
    loaded: true,
    ready: true,
    offline: false,
    stale: false,
    paused: false,
    wants: true,
    control: "active",
    typing: true,
    wrap: false,
    older: [],
    hasOlder: false,
    loadingOlder: false,
    atLimit: false,
    cols: 120,
    rows: 40,
    fontFamily: "monospace",
    fontSize: 13,
    palette: {},
    mods: { ctrl: "off", alt: "off", shift: "off", usedWhileHeld: false },
    selection: false,
  };
  host = document.createElement("div");
  slot = document.createElement("span");
  document.body.append(slot, host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  document.body.innerHTML = "";
});

describe("saved commands on the Terminal page", () => {
  it("opens from the header with a mouse, a shell's defaults, and a pick types without Return", async () => {
    await draw();
    const [button] = buttons(SHORTCUTS());
    expect(slot.contains(button)).toBe(true);
    await act(async () => button.click());
    expect(popoverRows()).toEqual([...SHELL_SHORTCUTS]);
    expect(popoverRows()).not.toContain("/compact");
    const feed = env.feeds.at(-1)!;
    const gitStatus = [...document.querySelectorAll<HTMLButtonElement>("[role=dialog] button[title]")].find((b) => b.textContent === "git status")!;
    await act(async () => gitStatus.click());
    expect(feed.typeText).toHaveBeenCalledWith("git status", false);
    expect(feed.focus).toHaveBeenCalled(); // the keyboard is the terminal's again: Return runs it
    expect(popoverRows()).toEqual([]);
    // ↵ runs one on purpose
    await act(async () => button.click());
    await act(async () => buttons(t("session-terminal-shortcuts.run", { command: "ls -la" }))[0].click());
    expect(feed.typeText).toHaveBeenLastCalledWith("ls -la", true);
  });

  it("shows a list the user edited as it is", async () => {
    localStorage.setItem("persona.terminal.shortcuts", JSON.stringify(["make test", "/compact"]));
    await draw();
    await act(async () => buttons(SHORTCUTS())[0].click());
    expect(popoverRows()).toEqual(["make test", "/compact"]);
  });

  it("is in the key bar where it is shown (a finger), not twice", async () => {
    localStorage.setItem("persona.terminal.keyBar", "1");
    await draw();
    const all = buttons(SHORTCUTS());
    expect(all).toHaveLength(1);
    expect(slot.contains(all[0])).toBe(false);
    await act(async () => all[0].click());
    expect(popoverRows()).toEqual([...SHELL_SHORTCUTS]);
    const cd = [...document.querySelectorAll<HTMLButtonElement>("[role=dialog] button[title]:not([aria-label])")].find((b) => b.textContent === "cd ~")!;
    await act(async () => cd.click());
    expect(env.feeds.at(-1)!.typeText).toHaveBeenCalledWith("cd ~", false);
  });

  it("keeps Claude Code's defaults beside an Agent (no defaults given) and no header button", async () => {
    localStorage.setItem("persona.terminal.keyBar", "1");
    await draw({ shortcutDefaults: undefined, shortcutsInHeader: undefined });
    expect(buttons(SHORTCUTS()).filter((b) => slot.contains(b))).toEqual([]);
    await act(async () => buttons(SHORTCUTS())[0].click());
    expect(popoverRows()).toEqual(DEFAULT_SHORTCUTS);
  });

  it("starts the editor from the defaults it showed", async () => {
    await draw();
    await act(async () => buttons(SHORTCUTS())[0].click());
    const edit = [...document.querySelectorAll<HTMLButtonElement>("[role=dialog] button")].find((b) => b.textContent === t("session-terminal-shortcuts.edit"))!;
    await act(async () => edit.click());
    const editor = [...document.querySelectorAll('[role="dialog"]')].find((d) => d.textContent?.includes(t("session-terminal-shortcuts.editor_hint")))!;
    expect(editor).toBeTruthy();
    for (const s of SHELL_SHORTCUTS) expect(editor.textContent).toContain(s);
  });
});

describe("the open tab in the header's ⋯", () => {
  const tabItems: MenuItem[] = [
    { key: "shell-tab-rename", label: "Rename tab…", onSelect: vi.fn() },
    { key: "shell-tab-close", label: "Close tab", danger: true, divider: true, onSelect: vi.fn() },
  ];
  it("lists Rename tab… and Close tab first, and leaves out Close this pane for a tab of one pane", async () => {
    await draw({ tabItems, omitPaneItems: ["node-close-pane"] });
    await act(async () => buttons(t("session-terminalpanel.pane_actions"))[0].click());
    const rows = [...document.querySelectorAll('[role="menuitem"], [role="menuitemcheckbox"]')].map((el) => el.textContent ?? "");
    expect(rows[0]).toContain("Rename tab…");
    expect(rows[1]).toContain("Close tab");
    expect(rows.some((r) => r.includes(t("session-terminalpanel.close_this_pane")))).toBe(false);
    expect(rows.some((r) => r.includes(t("session-terminalpanel.settings")))).toBe(true);
  });
});

describe("zero-CLS Take control / View only transitions (#27676)", () => {
  it("keeps the header shortcuts button mounted and disabled in View only when the key bar is off, and unmounted in both states when the key bar is on", async () => {
    env.snapshot = { ...env.snapshot, wants: false, control: "off", typing: false };
    await draw();
    const [btn] = buttons(SHORTCUTS());
    expect(btn).toBeTruthy();
    expect(slot.contains(btn)).toBe(true);
    expect(btn.disabled).toBe(true);

    // With the key bar enabled, View only must not suddenly mount a header shortcuts button either.
    act(() => root.unmount());
    localStorage.setItem("persona.terminal.keyBar", "1");
    root = createRoot(host);
    await draw();
    expect(buttons(SHORTCUTS()).filter((b) => slot.contains(b))).toEqual([]);
  });

  it("shows Taking control… inside ModeSwitch without mounting a sibling SizeLabel in the header flow", async () => {
    env.snapshot = { ...env.snapshot, wants: true, control: "starting", typing: false };
    await draw();
    expect(slot.textContent).not.toContain(t("session-terminalpanel.size_starting"));
    const control = slot.querySelector<HTMLButtonElement>(`button[role="radio"][aria-checked="true"]`)!;
    expect(control.textContent).toBe(t("session-terminalpanel.mode_control"));
    expect(control.getAttribute("aria-busy")).toBe("true");
    expect(control.hasAttribute("data-starting")).toBe(true);
    expect(control.title).toContain(t("session-terminalpanel.size_starting"));
  });

  it("renders HistoryStatus as an absolute overlay pill rather than a flow-displacing bar above the viewport", async () => {
    env.snapshot = { ...env.snapshot, wants: false, control: "off", typing: false, hasOlder: true };
    await draw();
    const pill = host.querySelector<HTMLButtonElement>("[data-history-status]")!;
    expect(pill).toBeTruthy();
    expect(pill.textContent).toContain(t("session-terminalpanel.load_older"));
    // since #29559 the pill sits in its UI placement (core/terminal.history), and that wrapper in the absolute overlay
    const placed = pill.closest<HTMLElement>(`[data-ui-placement="${TERMINAL_HISTORY}"]`);
    expect(placed).toBeTruthy();
    expect(placed!.parentElement?.className).toContain("absolute");
    // The outer panel root only holds the single flex viewport wrapper — no h-7 sibling above it.
    const panelRoot = host.firstElementChild!;
    expect(panelRoot.children).toHaveLength(1);
    await act(async () => pill.click());
    expect(env.feeds.at(-1)!.loadOlder).toHaveBeenCalledTimes(1);
  });
});
