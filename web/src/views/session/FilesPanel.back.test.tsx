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
const { navigate } = await import("../../lib/router");
const { getState } = await import("../../lib/store");
const { SidePanel } = await import("../shell/overlays/SidePanel");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
HTMLElement.prototype.scrollTo ??= () => {};
Element.prototype.scrollIntoView ??= () => {};

let host: HTMLDivElement;
let root: Root;
const original = { features: getState().features, machines: getState().machines };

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
  Object.assign(getState(), {
    features: ["file_edit"],
    machines: [{ id: "m1", name: "Workstation", online: true, home: "/home/me", os: "linux" }],
  });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const u = new URL(String(input), "http://local.invalid");
    if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
    if (u.pathname.endsWith("/fs")) {
      return Response.json({
        path: u.searchParams.get("path") ?? "/home/me/app",
        entries: [
          { name: "README.md", dir: false, size: 42 },
          { name: "notes.txt", dir: false, size: 12 },
        ],
        truncated: false,
      });
    }
    if (u.pathname.endsWith("/file")) {
      const p = u.searchParams.get("path") ?? "/home/me/app/README.md";
      const name = p.split("/").pop() ?? "file";
      return Response.json({
        path: p,
        name,
        text: p.endsWith("README.md") ? "# Readme\n\n[See notes](notes.txt)" : "plain notes content",
        size: 32,
        mime: p.endsWith(".md") ? "text/markdown" : "text/plain",
        is_dir: false,
        truncated: false,
      });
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

describe("FilesPanel phone Back stack (#11643)", () => {
  it("steps back from file preview to the file list before closing the panel", async () => {
    act(() => openPanel({ kind: "files", mid: "m1", sid: "s1", cwd: "/home/me/app" }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();

    await vi.waitFor(() => expect(host.querySelector('button[title="/home/me/app/README.md"]')).toBeTruthy());
    expect(overlayDepth()).toBe(1);

    await act(async () => host.querySelector<HTMLButtonElement>('button[title="/home/me/app/README.md"]')!.click());
    await flush();
    await vi.waitFor(() => expect(overlayDepth()).toBe(2));
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeTruthy();

    // First Back returns to the file list and keeps the Files panel open.
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(1);
    expect(getPanel()?.kind).toBe("files");
    expect(host.querySelector('[data-testid="file-workbench"]')).toBeNull();
    expect(host.querySelector('button[title="/home/me/app/README.md"]')).toBeTruthy();

    // Second Back closes the Files panel and stays on the conversation route.
    await goBack();
    await flush();
    expect(overlayDepth()).toBe(0);
    expect(getPanel()).toBeNull();
    expect(location.pathname).toBe("/s/m1/s1");
  });

  it("closes a standalone FileViewerPanel directly on Back without an empty list step", async () => {
    act(() => openPanel({ kind: "file", mid: "m1", sid: "s1", cwd: "/home/me/app", path: "/home/me/app/notes.txt" }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();

    await vi.waitFor(() => expect(host.querySelector('[data-testid="file-workbench"]')).toBeTruthy());
    expect(overlayDepth()).toBe(1);

    await goBack();
    await flush();
    expect(overlayDepth()).toBe(0);
    expect(getPanel()).toBeNull();
    expect(location.pathname).toBe("/s/m1/s1");
  });

  it("unwinds both panel and preview entries cleanly when navigating away, and writes no overlay entries on desktop", async () => {
    act(() => openPanel({ kind: "files", mid: "m1", sid: "s1", cwd: "/home/me/app", file: "/home/me/app/README.md", kept: true }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();
    await vi.waitFor(() => expect(overlayDepth()).toBe(2));

    await act(async () => navigate("/settings"));
    await settle();
    expect(location.pathname).toBe("/settings");
    expect(overlayDepth()).toBe(0);

    // Returning via Back lands directly on the original conversation with zero dead copies.
    await goBack();
    await flush();
    expect(location.pathname).toBe("/s/m1/s1");
    expect(overlayDepth()).toBe(0);

    // Desktop view writes no history entries at all.
    act(() => closePanel());
    await settle();
    media.narrow = false;
    act(() => openPanel({ kind: "files", mid: "m1", sid: "s1", cwd: "/home/me/app" }));
    await act(async () => root.render(<SidePanel />));
    await settle();
    await flush();
    await vi.waitFor(() => expect(host.querySelector('button[title="/home/me/app/README.md"]')).toBeTruthy());
    expect(overlayDepth()).toBe(0);
    await act(async () => host.querySelector<HTMLButtonElement>('button[title="/home/me/app/README.md"]')!.click());
    await flush();
    expect(overlayDepth()).toBe(0);
  });
});
