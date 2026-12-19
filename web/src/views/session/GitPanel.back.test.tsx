// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const media = vi.hoisted(() => {
  const state = { narrow: true };
  (globalThis as Record<string, unknown>).matchMedia = (q: string) => ({
    get matches() {
      return q === "(max-width: 1023px)" ? state.narrow : q === "(max-width: 639px)" ? state.narrow : false;
    },
    media: q,
    addEventListener() {},
    removeEventListener() {},
  });
  return state;
});

vi.mock("../../lib/use-fs-live", () => ({ useFsLive: () => {} }));

const { initI18n } = await import("../../i18n");
const { setToken } = await import("../../lib/api");
const { overlayDepth } = await import("../../lib/back-close");
const { closePanel, getPanel, openPanel } = await import("../../lib/panel");
const { getState } = await import("../../lib/store");
const { SidePanel } = await import("../shell/overlays/SidePanel");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
HTMLElement.prototype.scrollTo ??= () => {};
Element.prototype.scrollIntoView ??= () => {};

let host: HTMLDivElement;
let root: Root;
const original = { features: getState().features };

const flush = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); });
};
const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 40)); });
const goBack = () => act(async () => {
  const popped = new Promise<void>((r) => addEventListener("popstate", () => r(), { once: true }));
  history.back();
  await popped;
});

beforeAll(async () => {
  await initI18n("en");
});

beforeEach(async () => {
  media.narrow = true;
  localStorage.clear();
  setToken("synthetic-token");
  history.pushState(null, "", "/s/m1/s1");
  Object.assign(getState(), { features: ["git_write"] });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const u = new URL(String(input), "http://local.invalid");
    if (u.pathname.endsWith("/git/status")) {
      return Response.json({
        is_repo: true,
        branch: "main",
        stashes: 1,
        head: { hash: "abc12340", short: "abc1234", subject: "Initial commit", author: "Author" },
        files: [{ path: "src/app.ts", status: "M", staged: false, unstaged: true }],
        commits: [{ hash: "abc12340", short: "abc1234", subject: "Initial commit", author: "Author" }],
      });
    }
    if (u.pathname.endsWith("/git/show")) {
      return Response.json({
        commit: { hash: "abc12340", short: "abc1234", subject: "Initial commit", author: "Author" },
        files: [{ path: "src/app.ts", status: "M" }],
        diff: "diff --git a/src/app.ts b/src/app.ts\n--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-old\n+new\n",
        truncated: false,
      });
    }
    if (u.pathname.endsWith("/git/diff")) {
      return Response.json({
        path: "src/app.ts",
        diff: "diff --git a/src/app.ts b/src/app.ts\n@@ -1 +1 @@\n-old\n+new\n",
        truncated: false,
      });
    }
    if (u.pathname.endsWith("/git/branches")) {
      return Response.json({ current: "main", branches: [{ name: "main", current: true }] });
    }
    if (u.pathname.endsWith("/git/stashes")) {
      return Response.json({ stashes: [{ ref: "stash@{0}", message: "WIP" }] });
    }
    return Response.json({});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await settle();
});

afterEach(async () => {
  act(() => closePanel());
  await settle();
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  Object.assign(getState(), original);
  setToken("");
  vi.unstubAllGlobals();
});

describe("GitPanel phone Back stack (#11643)", () => {
  it("steps back through commit file diff -> commit -> Git overview -> closes panel", async () => {
    act(() => openPanel({ kind: "git", mid: "m1", sid: "s1", cwd: "/work/repo" }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();

    await vi.waitFor(() => expect(host.textContent).toContain("Initial commit"));
    expect(overlayDepth()).toBe(1);

    // Open a working-tree file diff and go back to overview.
    const changedFile = host.querySelector<HTMLButtonElement>('button[title="src/app.ts"]')!;
    expect(changedFile).toBeTruthy();
    await act(async () => changedFile.click());
    await flush();
    await vi.waitFor(() => expect(overlayDepth()).toBe(2));
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(1);
    expect(host.querySelector('button[title="src/app.ts"]')).toBeTruthy();

    // Open a commit, then its changed file diff (3 overlay levels: SidePanel + commit + commitFile).
    const commitBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Initial commit"))!;
    expect(commitBtn).toBeTruthy();
    await act(async () => commitBtn.click());
    await flush();
    await vi.waitFor(() => expect(overlayDepth()).toBe(2));

    await vi.waitFor(() => expect(host.querySelector('button[title="src/app.ts"]')).toBeTruthy());
    await act(async () => host.querySelector<HTMLButtonElement>('button[title="src/app.ts"]')!.click());
    await flush();
    await vi.waitFor(() => expect(overlayDepth()).toBe(3));

    // Back #1: commit file diff -> commit view.
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(2);
    expect(getPanel()?.kind).toBe("git");

    // Back #2: commit view -> Git overview.
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(1);
    expect(getPanel()?.kind).toBe("git");

    // Back #3: Git overview -> closes SidePanel, staying on conversation.
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(0);
    expect(getPanel()).toBeNull();
    expect(location.pathname).toBe("/s/m1/s1");
  });

  it("writes no overlay entries on desktop viewports", async () => {
    media.narrow = false;
    act(() => openPanel({ kind: "git", mid: "m1", sid: "s1", cwd: "/work/repo" }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();
    await vi.waitFor(() => expect(host.textContent).toContain("Initial commit"));
    expect(overlayDepth()).toBe(0);

    const commitBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Initial commit"))!;
    await act(async () => commitBtn.click());
    await flush();
    expect(overlayDepth()).toBe(0);
  });
});
