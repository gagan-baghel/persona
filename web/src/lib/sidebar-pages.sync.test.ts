// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
// Loaded once while the file is collected, outside the test timeout (docs/lessons/testing.md, #4955); each case still
// resets the modules and imports its own copy.
import "./start-page";

// start-page registers its hello and navigation listeners on the mocked store and connects its PUT sends through
// sidebar-pages' onSidebarPrefsSaved; it also keeps module-level sync counters. Each row gets a fresh module graph
// (vi.resetModules below) so the rows do not share counters or cached prefs. A PUT echo from the previous row's
// instance can still arrive late and adopt into the shared localStorage, so afterEach flushes that promise chain and
// beforeEach clears localStorage. The hubEvents map is hoisted and shared; beforeEach clears it and the fresh module
// re-registers its listeners.
const hubEvents = vi.hoisted(() => new Map<string, (msg: Record<string, unknown>) => void>());
vi.mock("./ui-placements-client", () => ({ usePublicUIPlacementsReadOnly: () => "unsupported" }));
vi.mock("./store", () => ({
  onHubEvent: (type: string, handler: (msg: Record<string, unknown>) => void) => hubEvents.set(type, handler),
  useStore: vi.fn(),
}));

// Drain the mocked fetch/Response promise chain (the PUT echo is adopted in start-page's `.then`) so a response from
// this case cannot resolve into the next one. This flushes microtasks and one macrotask; it is not a fixed wait.
const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
  await new Promise((resolve) => setTimeout(resolve, 0));
};

beforeEach(() => {
  vi.resetModules();
  hubEvents.clear();
  localStorage.clear();
});

afterEach(async () => {
  await flush();
  vi.unstubAllGlobals();
});

it.each([false, true])("round-trips pages.more=%s and fields this browser does not edit", async (more) => {
  const original = { order: ["home"], shown: [], hidden: [], more, layoutHint: { compact: false } };
  const writes: unknown[] = [];
  const { setPairedToken } = await import("./api");
  const { getSidebarPrefs, setPageShown } = await import("./sidebar-pages");
  await import("./start-page");

  setPairedToken("test-token");
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    if (new URL(input, location.href).pathname !== "/api/v1/navigation") return Response.json({});
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      writes.push(body);
      return Response.json(body);
    }
    return Response.json({ pages: original });
  }));

  hubEvents.get("hello")!({ type: "hello", features: [] });
  // Wait for this row's GET to be adopted, keyed on `more` (different per row) rather than `order` (identical in both).
  await vi.waitFor(() => expect(getSidebarPrefs().more).toBe(more));
  setPageShown("kb", true);

  const updated = { ...original, shown: ["kb"] };
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  expect(writes).toEqual([{ pages: updated }]);
  expect(getSidebarPrefs()).toEqual(updated);
});
