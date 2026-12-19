// @vitest-environment jsdom
// The command Put in terminal brought to the Terminal page (views/terminal/pending-paste.ts, lib/pending-paste.ts,
// docs/web/web.md "Put in terminal"): typed without Enter once the page drives the shell, with a toast naming the tab and
// the computer; copied instead (and said so) when another device holds it, a program other than a shell is in front,
// several lines meet a shell that may run each, the page will not show that shell, or 15 seconds pass.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { Resolution } from "../../lib/home-terminal";
import { pendingPasteFor, setPendingPaste } from "../../lib/pending-paste";
import type { PanesResponse } from "../../lib/terminals";
import type { FeedView, TerminalFeed } from "../session/terminal/feed";
import { usePendingPaste } from "./pending-paste";

vi.hoisted(() => Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }));

const said = vi.hoisted(() => ({ toasts: [] as { text: string; tone?: string; action?: { label: string } }[], clip: [] as string[], clipOk: true }));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: (text: string, tone?: string, action?: { label: string }) => said.toasts.push({ text, tone, action }),
  writeClipboard: async (text: string) => (said.clip.push(text), said.clipOk),
}));

class Feed {
  typed: [string, boolean][] = [];
  private view: Partial<FeedView> = { typing: false, wants: true, control: "starting" };
  private listeners = new Set<() => void>();
  constructor(readonly mid: string, readonly sid: string) {}
  subscribe = (l: () => void) => (this.listeners.add(l), () => void this.listeners.delete(l));
  snapshot = () => this.view as FeedView;
  set(v: Partial<FeedView>) {
    this.view = { ...this.view, ...v };
    this.listeners.forEach((l) => l());
  }
  typeText(text: string, run: boolean) {
    this.typed.push([text, run]);
  }
}

const listing = (foreground: string): PanesResponse => ({
  hosts: [{
    kind: "herdr", stream: true, control: true, new_tab: true, abilities: { home_space: true },
    workspaces: [{ id: "w9", label: "Persona ~/", role: "home" }],
    tabs: [{ id: "w9:t3", workspace_id: "w9", label: "build", number: 3 }],
    panes: [{ pane: "w9:p3", terminal: "pane:w9:p3", tab_id: "w9:t3", workspace_id: "w9", foreground }],
  }],
});

let host: HTMLDivElement, root: Root;
const show = (id = "pane:w9:p3"): Resolution => ({ kind: "show", mid: "a", id, replace: false });
interface PageProps { feed: Feed | null; data?: PanesResponse; touch?: boolean; resolution?: Resolution | null }
function Page(p: PageProps) {
  usePendingPaste({
    route: { mid: "a", id: "pane:w9:p3" },
    resolution: p.resolution === undefined ? show() : p.resolution,
    feed: p.feed as unknown as TerminalFeed,
    data: p.data,
    touch: Boolean(p.touch),
  });
  return null;
}
const draw = (p: PageProps) => act(async () => root.render(<Page {...p} />));
const pend = (text: string, lines = 1, fresh = false) =>
  act(() => setPendingPaste({ mid: "a", id: "pane:w9:p3", text, lines, computer: "Server", fresh }));
const flush = () => act(async () => { for (let i = 0; i < 3; i++) await Promise.resolve(); });

beforeEach(async () => {
  await initI18n("en");
  vi.useFakeTimers();
  said.toasts = [];
  said.clip = [];
  said.clipOk = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  act(() => vi.runOnlyPendingTimers()); // a command a test left waiting goes
  vi.useRealTimers();
});

it("types it without Enter once the page drives the shell, and says where", async () => {
  pend("npm test");
  const feed = new Feed("a", "pane:w9:p3");
  await draw({ feed, data: listing("zsh") });
  expect(feed.typed).toEqual([]); // the hub has not answered yet
  await act(async () => feed.set({ typing: true, control: "active" }));
  expect(feed.typed).toEqual([["npm test", false]]);
  expect(said.toasts).toEqual([{ text: t("chat-putinterminal.pasted", { tab: "build", computer: "Server" }), tone: "ok", action: undefined }]);
  expect(pendingPasteFor("a", "pane:w9:p3")).toBeNull();
  // once
  await act(async () => feed.set({ control: "active" }));
  await act(async () => vi.advanceTimersByTime(20_000));
  expect(feed.typed).toHaveLength(1);
  expect(said.clip).toEqual([]);
});

it("on a touch screen, says to tap ⏎", async () => {
  pend("ls");
  const feed = new Feed("a", "pane:w9:p3");
  act(() => feed.set({ typing: true, control: "active" }));
  await draw({ feed, data: listing("bash"), touch: true });
  expect(said.toasts[0].text).toBe(t("chat-putinterminal.pasted_touch", { tab: "build", computer: "Server" }));
});

it("waits for the listing before typing", async () => {
  pend("ls");
  const feed = new Feed("a", "pane:w9:p3");
  feed.set({ typing: true, control: "active" });
  await draw({ feed });
  expect(feed.typed).toEqual([]);
  await draw({ feed, data: listing("zsh") });
  expect(feed.typed).toEqual([["ls", false]]);
});

it("copies it instead when another device holds the shell", async () => {
  pend("make");
  const feed = new Feed("a", "pane:w9:p3");
  await draw({ feed, data: listing("zsh") });
  await act(async () => feed.set({ control: "busy" }));
  expect(feed.typed).toEqual([]);
  expect(said.clip).toEqual(["make"]);
  expect(said.toasts[0].text).toBe(t("chat-putinterminal.copied_instead", { why: t("chat-putinterminal.why_busy", { tab: "build" }) }));
});

it("never types into another program, nor several lines into bash", async () => {
  pend("ls");
  const feed = new Feed("a", "pane:w9:p3");
  feed.set({ typing: true, control: "active" });
  await draw({ feed, data: listing("vim") });
  expect(feed.typed).toEqual([]);
  expect(said.toasts[0].text).toContain(t("chat-putinterminal.why_program", { tab: "build", program: "vim" }));

  await draw({ feed, data: listing("bash") });
  await pend("cd app\nmake", 2);
  expect(feed.typed).toEqual([]);
  expect(said.toasts[1].text).toContain(t("chat-putinterminal.why_lines", { tab: "build" }));

  await draw({ feed, data: listing("zsh") });
  await pend("cd app\nmake", 2);
  expect(feed.typed).toEqual([["cd app\nmake", false]]);
});

it("types one line where the host cannot say what is in front only into a tab this press opened", async () => {
  const feed = new Feed("a", "pane:w9:p3");
  feed.set({ typing: true, control: "active" });
  await draw({ feed, data: listing("") });
  await pend("ls", 1, true);
  expect(feed.typed).toEqual([["ls", false]]);

  // a shell that was there before: it waits for the listing to name it, and is copied when it never does
  await pend("rm -rf build");
  await draw({ feed, data: { ...listing("") } });
  expect(feed.typed).toHaveLength(1);
  await act(async () => vi.advanceTimersByTime(15_000));
  await flush();
  expect(feed.typed).toHaveLength(1);
  expect(said.clip).toEqual(["rm -rf build"]);
});

it("after 15 seconds, copies it; a browser that refuses gets a Copy to tap", async () => {
  said.clipOk = false;
  pend("npm run dev");
  const feed = new Feed("a", "pane:w9:p3");
  await draw({ feed, data: listing("zsh") });
  await act(async () => vi.advanceTimersByTime(14_000));
  expect(said.clip).toEqual([]);
  await act(async () => vi.advanceTimersByTime(1_000));
  await flush();
  expect(said.clip).toEqual(["npm run dev"]);
  expect(said.toasts[0].text).toBe(t("chat-putinterminal.copy_instead", { why: t("chat-putinterminal.why_timeout", { computer: "Server" }) }));
  expect(said.toasts[0].action?.label).toBe(t("ui-markdown.copy"));
  expect(pendingPasteFor("a", "pane:w9:p3")).toBeNull();
});

it("after 15 seconds, copies it even when the Terminal page is not on screen any more", async () => {
  pend("git pull");
  await act(async () => vi.advanceTimersByTime(15_000));
  await flush();
  expect(said.clip).toEqual(["git pull"]);
  expect(said.toasts[0].text).toBe(t("chat-putinterminal.copied_instead", { why: t("chat-putinterminal.why_timeout", { computer: "Server" }) }));
});

it("copies it at once when the page will not show that shell: closed meanwhile, its computer offline or out of reach", async () => {
  const feed = new Feed("a", "pane:w9:p1");
  feed.set({ typing: true, control: "active" });
  // the address's shell was closed on another device: the page shows the space's other shell in its place
  pend("ls");
  await draw({ feed, data: listing("zsh"), resolution: { kind: "show", mid: "a", id: "pane:w9:p1", replace: true } });
  await flush();
  expect(feed.typed).toEqual([]);
  expect(said.clip).toEqual(["ls"]);
  expect(said.toasts[0].text).toBe(t("chat-putinterminal.copied_instead", { why: t("chat-putinterminal.why_gone", { computer: "Server" }) }));
  expect(pendingPasteFor("a", "pane:w9:p3")).toBeNull();

  for (const [resolution, key] of [
    [{ kind: "closed", mid: "a" }, "chat-putinterminal.why_gone"],
    [{ kind: "offline", mid: "a" }, "chat-putinterminal.why_offline"],
    [{ kind: "error", mid: "a", error: "timed out" }, "chat-putinterminal.why_unreachable"],
    [{ kind: "unsupported", mid: "a", why: "outdated" }, "chat-putinterminal.why_unreachable"],
  ] as [Resolution, string][]) {
    said.toasts = [];
    await draw({ feed: null, resolution: { kind: "loading", mid: "a" } });
    await pend("ls");
    expect(said.toasts).toEqual([]); // still on its way
    await draw({ feed: null, resolution });
    await flush();
    expect(said.toasts[0]?.text, resolution.kind).toBe(t("chat-putinterminal.copied_instead", { why: t(key, { computer: "Server" }) }));
  }
});

it("leaves a command meant for another shell alone", async () => {
  act(() => setPendingPaste({ mid: "a", id: "pane:w9:p1", text: "ls", lines: 1, computer: "Server", fresh: false }));
  const feed = new Feed("a", "pane:w9:p3");
  feed.set({ typing: true, control: "active" });
  await draw({ feed, data: listing("zsh") });
  expect(feed.typed).toEqual([]);
  expect(pendingPasteFor("a", "pane:w9:p1")).not.toBeNull();
});
