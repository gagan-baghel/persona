// @vitest-environment jsdom
// The Terminal page's tabs (views/terminal/ShellTabs.tsx, #24422): each tab's menu from a right click or its ⋯ with a
// mouse, a long press or a tap on the open tab with a finger; Rename tab… shows the name at once and goes back with the
// hub's words when it refuses; Close tab closes a shell at once and asks first where a program runs; closing the tab on
// screen moves to the next one, or to none, never asking the hub for a new shell; nothing is offered where the host
// cannot do it or the computer is away.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { homeShells, type HomeListing } from "../../lib/home-terminal";
import type { PaneAbilitiesDTO } from "../../lib/host-abilities";
import { answerAsk, getAsk } from "../../lib/node-ask";
import type { NodeActionDeps } from "../../lib/node-actions";
import { buildTerminalTree, type PaneDTO, type PanesResponse } from "../../lib/terminals";
import { Strip, useTabActions } from "./ShellTabs";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  Element.prototype.scrollIntoView ??= function () {};
});

const fake = vi.hoisted(() => ({
  confirm: vi.fn(async (_req: { title: string; message?: string; confirmLabel: string }) => true),
  toast: vi.fn(),
  navigate: vi.fn(),
}));
vi.mock("../../ui/confirm", () => ({ askConfirm: fake.confirm }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: fake.toast }));
vi.mock("../../lib/router", async (original) => ({ ...(await original<typeof import("../../lib/router")>()), navigate: fake.navigate }));

const pane = (n: number, extra: Partial<PaneDTO> = {}): PaneDTO => ({
  pane: `w9:p${n}`, terminal: `pane:w9:p${n}`, tab_id: `w9:t${n}`, workspace_id: "w9", title: "zsh", foreground: "zsh", ...extra,
});

function listingOf(panes: PaneDTO[], labels: Record<number, string> = {}, abilities: PaneAbilitiesDTO = { rename: true, close_tab: true, close_pane: true, home_space: true }): PanesResponse {
  return {
    hosts: [{
      kind: "herdr", stream: true, control: true, new_tab: true, abilities,
      workspaces: [{ id: "w9", label: "Persona ~/", role: "home", cwd: "/home/me" }],
      tabs: [...new Set(panes.map((p) => p.tab_id))].map((id) => {
        const n = Number(id.split(":t")[1]);
        return { id, workspace_id: "w9", label: labels[n] ?? "shell", number: n };
      }),
      panes,
    }],
  };
}

const env = {
  mid: "a",
  data: listingOf([]),
  online: true,
  shown: undefined as string | undefined,
  fine: true,
  reload: vi.fn(async (_ids: string[]) => {}),
  onShownClosed: vi.fn(),
  onClosed: vi.fn(),
  onGone: vi.fn(),
  deps: {} as NodeActionDeps,
};

function Harness() {
  const [closed, setClosed] = useState<ReadonlySet<string>>(() => new Set());
  const listing: Record<string, HomeListing> = { [env.mid]: { data: env.data } };
  const space = buildTerminalTree(env.data, []).find((sp) => sp.home);
  const tabs = useTabActions({
    mid: env.mid, online: env.online, listing, space, shells: homeShells(env.data), shownId: env.shown, reload: env.reload,
    onShownClosed: env.onShownClosed, onClosed: env.onClosed, closed, setClosed, onGone: env.onGone, deps: env.deps,
  });
  return <Strip mid={env.mid} shells={tabs.shells} shownId={env.shown} pending={false} big={!env.fine} fine={env.fine} items={tabs.items} />;
}

let host: HTMLDivElement, root: Root;
const draw = () => act(async () => root.render(<Harness />));
const tab = (tabId: string) => host.querySelector<HTMLElement>(`[data-shell-tab="${tabId}"]`)!;
const labels = () => [...host.querySelectorAll("a")].map((a) => a.textContent);
const menuRows = () => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
const row = (label: string) => menuRows().find((el) => el.textContent?.includes(label));
const choose = async (label: string) => {
  const el = row(label);
  expect(el, label).toBeTruthy();
  await act(async () => el!.click());
};
const rightClick = (el: HTMLElement) => act(async () => el.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 20 })));
function pointer(type: string, el: HTMLElement, x = 10) {
  const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: 10 });
  Object.defineProperty(e, "pointerType", { value: "touch" });
  el.dispatchEvent(e);
}
/** The rename dialog's answer (lib/node-ask.ts, what views/NodeAskDialog.tsx answers). */
async function answerName(name: string | null) {
  const ask = getAsk();
  expect(ask?.kind).toBe("text");
  await act(async () => {
    answerAsk();
    (ask as Extract<NonNullable<typeof ask>, { kind: "text" }>).resolve(name);
  });
}

beforeEach(async () => {
  await initI18n("en");
  env.mid = "a";
  env.data = listingOf([pane(1), pane(2, { title: "npm run build", foreground: "npm" }), pane(3)], { 2: "build" });
  env.online = true;
  env.shown = "pane:w9:p1";
  env.fine = true;
  env.reload = vi.fn(async () => {});
  env.onShownClosed = vi.fn();
  env.onClosed = vi.fn();
  env.onGone = vi.fn();
  env.deps = {
    post: vi.fn(async () => ({})),
    renameWorkspace: vi.fn(async () => ({})),
    renameTab: vi.fn(async () => ({})),
    launchers: vi.fn(async () => []),
    newAgent: vi.fn(),
    openSession: vi.fn(),
    copy: vi.fn(),
    notify: vi.fn(),
    changed: vi.fn(),
  };
  fake.confirm.mockReset().mockResolvedValue(true);
  fake.toast.mockReset();
  fake.navigate.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  document.body.innerHTML = "";
  vi.useRealTimers();
});

describe("a tab's menu", () => {
  it("opens from a right click and from the tab's ⋯ with a mouse, with Rename tab… and Close tab", async () => {
    await draw();
    expect(labels()).toEqual(["1shell", "2build", "3shell"]);
    await rightClick(tab("w9:t2"));
    expect(menuRows().map((el) => el.textContent)).toEqual([expect.stringContaining(t("terminal-shellpage.rename_tab")), expect.stringContaining(t("lib-node-actions.close_tab"))]);
    await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(menuRows()).toEqual([]);
    const more = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("terminal-shellpage.tab_actions", { name: "build" })}"]`)!;
    expect(more.getAttribute("aria-haspopup")).toBe("menu");
    await act(async () => more.click());
    expect(row(t("terminal-shellpage.rename_tab"))).toBeTruthy();
  });

  it("offers only what the host does, and nothing while the computer is away", async () => {
    env.data = listingOf([pane(1)], {}, { rename: false, close_tab: true, home_space: true });
    await draw();
    await rightClick(tab("w9:t1"));
    expect(menuRows().map((el) => el.textContent)).toEqual([expect.stringContaining(t("lib-node-actions.close_tab"))]);
    await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    env.data = listingOf([pane(1)], {}, { rename: false, close_tab: false, home_space: true });
    await draw();
    await rightClick(tab("w9:t1"));
    expect(menuRows()).toEqual([]);
    expect(host.querySelector("button[aria-haspopup]")).toBeNull(); // no ⋯ either
    env.data = listingOf([pane(1)]);
    env.online = false;
    await draw();
    await rightClick(tab("w9:t1"));
    expect(menuRows()).toEqual([]);
  });

  it("opens with a finger from a long press on any tab, and from a tap on the open one; a tap elsewhere goes there", async () => {
    env.fine = false;
    vi.useFakeTimers();
    await draw();
    // the open tab says it has a menu, and a tap opens it instead of going to itself
    const open = tab("w9:t1").querySelector("a")!;
    expect(open.getAttribute("aria-haspopup")).toBe("menu");
    await act(async () => open.click());
    expect(row(t("terminal-shellpage.rename_tab"))).toBeTruthy();
    expect(fake.navigate).not.toHaveBeenCalled();
    await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    // a long press on another tab: its menu, and the lift's click does not go to the tab
    const other = tab("w9:t3");
    await act(async () => pointer("pointerdown", other));
    await act(async () => vi.advanceTimersByTime(500));
    expect(row(t("lib-node-actions.close_tab"))).toBeTruthy();
    await act(async () => {
      pointer("pointerup", other);
      other.querySelector("a")!.click();
    });
    expect(fake.navigate).not.toHaveBeenCalled();
    await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    // a finger that moves (scrolling the strip) opens nothing; a later tap goes to the tab
    await act(async () => vi.advanceTimersByTime(1200));
    await act(async () => pointer("pointerdown", other, 10));
    await act(async () => pointer("pointermove", other, 40));
    await act(async () => vi.advanceTimersByTime(500));
    expect(menuRows()).toEqual([]);
    await act(async () => other.querySelector("a")!.click());
    expect(fake.navigate).toHaveBeenCalledWith({ name: "shell", mid: "a", id: "pane:w9:p3" }, true);
  });
});

describe("Rename tab…", () => {
  it("shows the new name at once and keeps it once the hub said yes and the listing was read", async () => {
    let answer!: () => void;
    env.deps.renameTab = vi.fn(() => new Promise<unknown>((done) => { answer = () => done({}); }));
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("terminal-shellpage.rename_tab"));
    expect(getAsk()).toMatchObject({ kind: "text", title: t("terminal-shellpage.rename_title"), label: t("lib-node-actions.tab_name"), value: "shell" });
    await answerName("  logs ");
    expect(env.deps.renameTab).toHaveBeenCalledWith(expect.objectContaining({ kind: "tab", mid: "a", tabId: "w9:t1", host: "herdr" }), "logs");
    expect(labels()).toEqual(["1logs", "2build", "3shell"]); // before the hub answered
    // the hub says yes; the listing read after it has the name
    env.data = listingOf([pane(1), pane(2, { foreground: "npm" }), pane(3)], { 1: "logs", 2: "build" });
    await act(async () => answer());
    expect(env.reload).toHaveBeenCalledWith(["a"]);
    await draw();
    expect(labels()).toEqual(["1logs", "2build", "3shell"]);
    expect(env.deps.notify).toHaveBeenCalledWith(t("lib-node-actions.tab_renamed"), "ok");
  });

  it("goes back to the name the computer has, with the hub's words, when it refuses", async () => {
    env.deps.renameTab = vi.fn(async () => Promise.reject(new Error("tab w9:t1 is not running")));
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("terminal-shellpage.rename_tab"));
    await answerName("logs");
    expect(labels()).toEqual(["1shell", "2build", "3shell"]);
    expect(fake.toast).toHaveBeenCalledWith(t("lib-node-actions.rename_failed", { error: "tab w9:t1 is not running" }), "error");
    expect(env.reload).not.toHaveBeenCalled();
  });

  it("sends nothing for a name left as it was, or a cancelled dialog", async () => {
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("terminal-shellpage.rename_tab"));
    await answerName("shell");
    await rightClick(tab("w9:t1"));
    await choose(t("terminal-shellpage.rename_tab"));
    await answerName(null);
    expect(env.deps.renameTab).not.toHaveBeenCalled();
  });
});

describe("Close tab", () => {
  it("closes a shell at its prompt at once, and the strip leaves it out once the hub said so", async () => {
    await draw();
    await rightClick(tab("w9:t3"));
    await choose(t("lib-node-actions.close_tab"));
    expect(fake.confirm).not.toHaveBeenCalled();
    expect(env.deps.post).toHaveBeenCalledWith("a", "tabs/close", { tab_id: "w9:t3", kind: "herdr" });
    expect(labels()).toEqual(["1shell", "2build"]);
    expect(env.onClosed).toHaveBeenCalledWith("a", ["pane:w9:p3"]);
    expect(env.onShownClosed).not.toHaveBeenCalled(); // not the tab on screen
    expect(env.reload).toHaveBeenCalledWith(["a"]);
    // the next read has it no more: gone as any terminal a read no longer lists
    env.data = listingOf([pane(1), pane(2, { foreground: "npm" })], { 2: "build" });
    await draw();
    expect(env.onGone).toHaveBeenCalledWith(["a\npane:w9:p3"]);
  });

  it("asks first where a program other than the shell runs, naming it; Cancel keeps the tab", async () => {
    fake.confirm.mockResolvedValueOnce(false);
    await draw();
    await rightClick(tab("w9:t2"));
    await choose(t("lib-node-actions.close_tab"));
    expect(fake.confirm).toHaveBeenCalledWith({
      title: t("terminal-shellpage.close_title", { name: "build" }),
      message: t("terminal-shellpage.close_running", { program: "npm" }),
      confirmLabel: t("lib-node-actions.close_tab"),
      destructive: true,
    });
    expect(env.deps.post).not.toHaveBeenCalled();
    expect(labels()).toEqual(["1shell", "2build", "3shell"]);
    await rightClick(tab("w9:t2"));
    await choose(t("lib-node-actions.close_tab"));
    expect(env.deps.post).toHaveBeenCalledWith("a", "tabs/close", { tab_id: "w9:t2", kind: "herdr" });
  });

  it("names an Agent in the tab as the app does", async () => {
    // a tab split in two: a shell, and Claude Code beside it
    env.data = listingOf([pane(1), pane(2, { tab_id: "w9:t1", agent: "claude", foreground: "node" })]);
    fake.confirm.mockResolvedValueOnce(false);
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("lib-node-actions.close_tab"));
    expect(fake.confirm).toHaveBeenCalledWith(expect.objectContaining({ message: t("terminal-shellpage.close_running", { program: "Claude Code" }) }));
  });

  it("moves from the tab on screen to the next one, and to none after the last, asking the hub for no shell", async () => {
    env.shown = "pane:w9:p2";
    await draw();
    await rightClick(tab("w9:t2"));
    await choose(t("lib-node-actions.close_tab"));
    expect(env.onShownClosed).toHaveBeenCalledWith("pane:w9:p3");
    env.data = listingOf([pane(1)]);
    env.shown = "pane:w9:p1";
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("lib-node-actions.close_tab"));
    expect(env.onShownClosed).toHaveBeenLastCalledWith(undefined);
    expect(vi.mocked(env.deps.post).mock.calls.map((c) => c[1])).toEqual(["tabs/close", "tabs/close"]); // never "panes"
  });

  it("leaves the page where it is when it moved to another computer before the hub answered", async () => {
    let answer!: () => void;
    env.deps.post = vi.fn(() => new Promise<unknown>((done) => { answer = () => done({}); }));
    await draw();
    await rightClick(tab("w9:t1"));
    await choose(t("lib-node-actions.close_tab"));
    // on computer b, whose shell on screen has the same address as a's closing one
    env.mid = "b";
    await draw();
    await act(async () => answer());
    expect(env.onShownClosed).not.toHaveBeenCalled();
    expect(env.onClosed).toHaveBeenCalledWith("a", ["pane:w9:p1"]);
  });

  it("keeps the tab with the hub's words when the close fails", async () => {
    env.deps.post = vi.fn(async () => Promise.reject(new Error("machine a is offline")));
    await draw();
    await rightClick(tab("w9:t3"));
    await choose(t("lib-node-actions.close_tab"));
    expect(labels()).toEqual(["1shell", "2build", "3shell"]);
    expect(tab("w9:t3").getAttribute("aria-busy")).toBeNull();
    expect(fake.toast).toHaveBeenCalledWith(t("lib-node-actions.close_failed", { error: "machine a is offline" }), "error");
    expect(env.onClosed).not.toHaveBeenCalled();
  });

  it("marks the tab while the hub has not answered", async () => {
    let answer!: () => void;
    env.deps.post = vi.fn(() => new Promise<unknown>((done) => { answer = () => done({}); }));
    await draw();
    await rightClick(tab("w9:t3"));
    await choose(t("lib-node-actions.close_tab"));
    expect(tab("w9:t3").getAttribute("aria-busy")).toBe("true");
    await rightClick(tab("w9:t3"));
    expect(menuRows()).toEqual([]); // nothing more to do with it meanwhile
    await act(async () => answer());
    expect(labels()).toEqual(["1shell", "2build"]);
  });
});
