// @vitest-environment jsdom
// The cold first screen draws with only its part of the catalog (#23435): the shell is rendered here, on the routes a
// page can open on, after startI18n has loaded the startup part alone, and any key it reads that the part lacks
// throws (src/i18n/index.ts `missing`, under test). The rest never arrives here, as on a page whose rest is still on its
// way; the shell is drawn once and put away before its lazy pages come in, which in the build wait for the rest
// (vite.config.ts holdLazyImports).
// The build's own check (src/startup-preload.ts startupGaps / startupSurplus) reads the compiled code for every key;
// this one shows the real shell, with real data in it, agrees.
import { flushSync } from "react-dom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } } as unknown as typeof IntersectionObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("../lib/store", async (load) => ({ ...(await load<typeof import("../lib/store")>()), connect: () => {}, disconnect: () => {} }));
// the rest of the catalog never arrives here: as on a page whose rest is still loading, the first screen has only its part
vi.mock("./locales/zh-Hans/_meta.json?catalog=client-rest", () => new Promise(() => {}));
import { setToken } from "../lib/api";
import { applyCompleteSessions, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { App } from "../App";
import { initI18n, startI18n } from "./index";

const machines: Machine[] = [{ id: "mac", name: "MacBook", online: true }];
const sessions: Session[] = [
  { machine_id: "mac", session_id: "s1", title: "Fix the login race", cwd: "/code/app", status: "working", state: "working" },
  { machine_id: "mac", session_id: "s2", title: "Write release notes", cwd: "/code/docs", status: "idle", state: "idle" },
] as Session[];
const answers: Record<string, unknown> = { "/api/v1/sessions": { sessions }, "/api/v1/machines": { machines } };

/** The routes a cold page can open on: home, the Agents list, an Agent's chat, the Inbox, Settings. */
const ROUTES = ["/", "/a", "/s/mac/s1", "/inbox", "/settings"];

const EARLY = /was read before the rest of the catalog was in/;

beforeAll(async () => {
  setToken("tok");
  vi.stubGlobal("fetch", vi.fn((url: string) => Promise.resolve(new Response(JSON.stringify(answers[new URL(url, "http://x").pathname] ?? {}), { headers: { "Content-Type": "application/json" } }))));
  await startI18n("zh-Hans");
  act(() => applyCompleteSessions(sessions, [], { features: [] }));
}, 30_000);

afterAll(async () => {
  reset();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
}, 30_000);

describe("the cold first screen with only its part of the catalog", () => {
  it.each(ROUTES)("draws %s without a key the part lacks", (route) => {
    const early: string[] = [];
    const note = (e: unknown) => {
      const message = e instanceof Error ? e.message : String(e);
      if (EARLY.test(message)) early.push(message);
    };
    const consoleError = vi.spyOn(console, "error").mockImplementation((...args: unknown[]) => args.forEach(note));
    history.replaceState(null, "", route);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host, { onCaughtError: note, onUncaughtError: note, onRecoverableError: note });
    try {
      flushSync(() => root.render(<App />));
    } catch (e) {
      note(e);
    } finally {
      flushSync(() => root.unmount());
      host.remove();
      consoleError.mockRestore();
    }
    expect(host.childElementCount).toBe(0);
    expect(early, "add these keys (or their namespace) to src/i18n/startup-namespaces.json").toEqual([]);
  });
});
