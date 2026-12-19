// @vitest-environment jsdom
// Opening the review panel again while it is up (a changed-files card's Review or file, #5157) brings its scope and its
// file with it; a card's file the review does not list, or a review that cannot be read, opens the file instead.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  (globalThis as { CSS?: unknown }).CSS ??= { escape: (s: string) => s.replace(/["\\]/g, "\\$&") };
});

const calls = vi.hoisted(() => ({ targets: [] as { scope: string; session?: string; base?: string; target?: string; live?: boolean }[], fail: false }));
const apiMock = vi.hoisted(() => vi.fn(async (_path: string) => ({ branches: [
  { name: "main", hash: "a1b2c3d" },
  { name: "release", hash: "b2c3d4e" },
  { name: "feature", current: true, hash: "e5f6a7b" },
  { name: "origin/main", remote: true, hash: "a1b2c3d" },
] })));
vi.mock("../../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/api")>()),
  api: (path: string) => apiMock(path),
}));
vi.mock("../../lib/session-review", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/session-review")>();
  return {
    ...real,
    loadReview: (_mid: string, _cwd: string, target: { scope: string; session?: string; base?: string; target?: string; live?: boolean }) => {
      calls.targets.push({ scope: target.scope, ...(target.session ? { session: target.session } : {}), ...(target.base ? { base: target.base } : {}), ...(target.target ? { target: target.target } : {}), ...(target.live ? { live: true } : {}) });
      if (calls.fail) return Promise.reject(new Error("not a Git repository"));
      return Promise.resolve({
        root: "/w",
        scope: target.scope,
        base: { hash: "a1b2c3d4", short: "a1b2c3d", ref: "origin/main" },
        head: { hash: "e5f6a7b8", short: "e5f6a7b", branch: "work" },
        files: [{ path: "src/a.ts", status: "modified", added: 1, deleted: 1, hunks: [{ old_start: 1, new_start: 1, lines: ["-a", "+b"] }] }],
      });
    },
  };
});
vi.mock("../../lib/use-fs-live", () => ({ useFsLive: () => {} }));

import { closePanel, getPanel, getPanelHistory, openPanel, type ReviewSpot } from "../../lib/panel";
import type { ReviewScope } from "../../lib/session-review";
import { ReviewPanel } from "./ReviewPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  calls.targets = [];
  calls.fail = false;
  closePanel();
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const settle = () => act(async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); });
const draw = (o: { scope?: ReviewScope; base?: string; target?: string; live?: boolean; at?: ReviewSpot; opened: object }) =>
  act(() => root.render(<ReviewPanel mid="m" sid="s" cwd="/w" scope={o.scope} base={o.base} target={o.target} live={o.live} at={o.at} opened={o.opened} onClose={() => {}} />));

describe("the review panel opened again", () => {
  it("takes the new opening's scope while it is up, and goes to a file the review lists", async () => {
    draw({ opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "uncommitted" });
    draw({ scope: "branch", at: { path: "/w/src/a.ts", file: true }, opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "branch" });
    expect(getPanel()).toBeNull();
    await act(async () => { await new Promise((r) => requestAnimationFrame(() => r(null))); });
    const went = (Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>).mock.contexts as Element[];
    expect(went.some((el) => el.getAttribute("data-diff-path") === "src/a.ts")).toBe(true);
  });

  it("asks for the latest turn with the session", async () => {
    draw({ scope: "turn", opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "turn", session: "s" });
  });

  it("keeps a live comment's working-tree side after the turn ends", async () => {
    draw({ scope: "turn", base: "1234567890abcdef", live: true, opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "turn", session: "s", base: "1234567890abcdef", live: true });
  });

  it("opens a comment's commit or turn review at its own diff", async () => {
    draw({ scope: "commit", base: "1234567890abcdef", opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "commit", base: "1234567890abcdef" });
    draw({ scope: "turn", base: "1234567890abcdef", target: "76543210fedcba", opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "turn", session: "s", base: "1234567890abcdef", target: "76543210fedcba" });
  });

  it("opens an unborn first turn by its target alone", async () => {
    draw({ scope: "turn", target: "76543210fedcba", opened: {} });
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "turn", session: "s", target: "76543210fedcba" });
  });

  it("offers This turn and Whole session beside the other review scopes", async () => {
    draw({ opened: {} });
    await settle();
    const tabs = [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    expect(tabs).toHaveLength(5);
    await act(async () => tabs[2]!.click());
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "turn", session: "s" });
    await act(async () => tabs[3]!.click());
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "session", session: "s" });
  });

  it("lets users freely pick base and target branches in Branch mode", async () => {
    apiMock.mockClear();
    draw({ scope: "branch", opened: {} });
    await settle();
    const baseBtn = document.querySelector<HTMLButtonElement>("[data-review-branch-base]");
    const targetBtn = document.querySelector<HTMLButtonElement>("[data-review-branch-target]");
    expect(baseBtn).toBeTruthy();
    expect(targetBtn).toBeTruthy();

    await act(async () => baseBtn!.click());
    await settle();
    expect(apiMock).toHaveBeenCalledWith("/machines/m/git/branches?cwd=%2Fw");
    const releaseItem = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("release"));
    expect(releaseItem).toBeTruthy();
    expect(releaseItem!.textContent).toContain("b2c3d4e");
    await act(async () => releaseItem!.click());
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "branch", base: "release" });

    await act(async () => targetBtn!.click());
    await settle();
    const featureItem = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("feature"));
    expect(featureItem).toBeTruthy();
    await act(async () => featureItem!.click());
    await settle();
    expect(calls.targets.at(-1)).toEqual({ scope: "branch", base: "release", target: "feature" });
  });

  it("opens a card's file the review does not list in the files panel instead, preserving back stack", async () => {
    openPanel({ kind: "task", todo: "todo-1" });
    openPanel({ kind: "review", mid: "m", sid: "s", cwd: "/w", scope: "branch" }, { push: true });
    draw({ opened: {} });
    await settle();
    draw({ scope: "branch", at: { path: "/w/src/other.ts", file: true }, opened: {} });
    await settle();
    expect(getPanel()).toEqual({ kind: "file", mid: "m", path: "/w/src/other.ts", cwd: "/w", sid: "s" });
    expect(getPanelHistory()).toEqual([{ kind: "task", todo: "todo-1" }]);
  });

  it("opens a card's file in the files panel when the review cannot be read (not a repository)", async () => {
    calls.fail = true;
    draw({ scope: "branch", at: { path: "/w/notes.md", file: true }, opened: {} });
    await settle();
    expect(getPanel()).toEqual({ kind: "file", mid: "m", path: "/w/notes.md", cwd: "/w", sid: "s" });
  });

  it("leaves a comment's spot (no file fallback) where it was: no other panel opens", async () => {
    draw({ at: { path: "src/missing.ts", line: 3 }, opened: {} });
    await settle();
    expect(getPanel()).toBeNull();
  });
});
