// @vitest-environment jsdom
// Real-store Overview extension cards isolation across assistant switches (#18655):
// - Same card ID across two assistants renders distinct content with separate X-Persona-Manager headers,
//   partitioned kept views (no cross-assistant flash in light or dark mode), manager-scoped actions,
//   and manager-scoped invalidation events
// - Stale gone state from Assistant A's 404 card never hides Assistant B's card with the same ID
// - Switching to an assistant without cards hides prior cards immediately without flashing (light & dark)
// - Clicking a card or "See all" opens the target extension page under the currently selected assistant
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIPlace } from "../../lib/extension-ui";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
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
});

const hub = vi.hoisted(() => ({
  features: ["extensions", "extension_ui_slots"] as string[],
  listeners: new Map<string, ((msg: Record<string, unknown>) => void)[]>(),
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    appSocketReady: () => true,
    onAppSocket: () => () => {},
    getState: () => ({ ...real.getState(), features: hub.features, conn: "online", version: "1" }),
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      select({ ...real.getState(), features: hub.features, conn: "online", version: "1" } as ReturnType<typeof real.getState>),
    onHubEvent: (type: string, l: (msg: Record<string, unknown>) => void) => {
      hub.listeners.set(type, [...(hub.listeners.get(type) ?? []), l]);
      return () => {};
    },
  };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Overview's own sections (lib/overview-cards.ts SECTIONS), none of them drawn
const NONE = {
  computers: null,
  tokens: null,
  knowledge: null,
  persona: null,
};

const cardPlace = (extension: string, id: string, title: string, opens?: string): UIPlace => ({
  extension,
  extension_name: extension,
  id,
  title,
  placement: "overview_card",
  size: "compact",
  ...(opens ? { opens } : {}),
});

type Call = { path: string; method: string; manager: string | null; action?: string };

let host: HTMLDivElement;
let root: Root;
let calls: Call[];
let slotResponses: Record<string, UIPlace[] | (() => Promise<UIPlace[]>)>;
let drawHandler: (path: string, manager: string | null, body: Record<string, unknown> | null) => Response | Promise<Response>;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const emit = (type: string, msg: Record<string, unknown>) =>
  hub.listeners.get(type)?.forEach((l) => l({ type, ...msg }));

const flush = async () => {
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const waitFor = async (check: () => void) => {
  await vi.waitFor(async () => {
    await act(async () => {
      await Promise.resolve();
    });
    check();
  }, { timeout: 5000 });
};

async function loadOverview() {
  const { initI18n } = await import("../../i18n");
  await initI18n("en");
  const { OverviewBody } = await import("../OverviewBody");
  const { ExtensionNavPage } = await import("./ExtensionSlots");
  const { loadPages } = await import("../../lib/lazy-page");
  await loadPages();
  const managers = await import("../../lib/manager-choice");
  const router = await import("../../lib/router");
  return { OverviewBody, ExtensionNavPage, managers, router };
}

// Cold-transform the Overview graph and every lazy page outside the per-test 5s budget (docs/lessons/testing.md); each test still resets and re-imports.
beforeAll(() => loadOverview(), 60_000);

beforeEach(() => {
  vi.resetModules();
  localStorage.clear();
  localStorage.setItem("persona.token", `synthetic-${Math.random()}`);
  history.replaceState(null, "", "/overview");
  document.documentElement.classList.remove("dark");
  Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
  hub.features = ["extensions", "extension_ui_slots"];
  hub.listeners.clear();
  calls = [];
  slotResponses = {};
  drawHandler = () => json({ error: "not found" }, 404);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      const manager = new Headers(init?.headers).get("X-Persona-Manager");
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null;
      const action = typeof body?.action === "string" ? body.action : undefined;
      calls.push({ path: url.pathname, method: init?.method ?? "GET", manager, action });
      if (url.pathname === "/api/v1/extensions/-/ui") {
        const entry = slotResponses[manager ?? "home"] ?? [];
        const list = typeof entry === "function" ? await entry() : entry;
        return json({ ui: list });
      }
      if (url.pathname.includes("/-/ui/")) {
        return drawHandler(url.pathname, manager, body);
      }
      return json({});
    }),
  );
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.documentElement.classList.remove("dark");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("OverviewBody per-assistant extension card isolation (#18655)", () => {
  it.each(["light", "dark"] as const)(
    "isolates same-ID cards across assistants (draws, kept view cache, actions, invalidation) without stale flash (%s mode)",
    async (scheme) => {
      if (scheme === "dark") document.documentElement.classList.add("dark");
      const { OverviewBody, managers } = await loadOverview();
      managers.resetManagerChoice();
      managers.setRosterDefault("home");

      let homeRenders = 0;
      let workRenders = 0;
      let releaseWorkDraw!: (res: Response) => void;
      let holdWorkDraw = true;
      slotResponses = {
        home: [cardPlace("example-quota", "left", "Home Quota", "detail")],
        work: [cardPlace("example-quota", "left", "Work Quota", "detail")],
      };
      drawHandler = (path, manager, body) => {
        if (!path.endsWith("/example-quota/-/ui/left")) return json({ error: "not found" }, 404);
        if (body?.action === "bump") {
          return json({ view: { sections: [{ items: [{ type: "text", text: `Acted on ${manager}` }] }] } });
        }
        if (manager === "work") {
          workRenders++;
          const res = json({
            view: {
              sections: [{
                items: [
                  { type: "text", text: `Work balance #${workRenders}` },
                  { type: "button", title: "Bump", action: { id: "bump" } },
                ],
              }],
            },
          });
          if (holdWorkDraw) {
            holdWorkDraw = false;
            return new Promise<Response>((resolve) => { releaseWorkDraw = resolve; }).then(() => res);
          }
          return res;
        }
        homeRenders++;
        return json({
          view: {
            sections: [{
              items: [
                { type: "text", text: `Home balance #${homeRenders}` },
                { type: "button", title: "Bump", action: { id: "bump" } },
              ],
            }],
          },
        });
      };

      await act(async () => {
        root.render(<OverviewBody sections={NONE} editing={false} onDone={() => {}} />);
      });
      await waitFor(() => {
        expect(host.textContent).toContain("Home balance #1");
      });

      // Switch to work while work's draw is still pending: Home's kept view must NEVER flash inside Work's card.
      await act(async () => {
        managers.chooseManager("work");
      });
      await flush();
      expect(host.textContent).not.toContain("Home balance");
      expect(host.querySelector("[data-kept-view]")).toBeNull();

      releaseWorkDraw(json({}));
      await waitFor(() => {
        expect(host.textContent).toContain("Work balance #1");
      });
      expect(host.textContent).not.toContain("Home balance");

      // Invalidation for home must NOT redraw work's card; invalidation for work DOES redraw it.
      const beforeWorkInvalidate = calls.filter((c) => c.path.endsWith("/example-quota/-/ui/left") && c.manager === "work").length;
      act(() => emit("extension_ui", { extension: "example-quota", id: "left", invalidate: true, manager: "home" }));
      await flush();
      expect(calls.filter((c) => c.path.endsWith("/example-quota/-/ui/left") && c.manager === "work").length).toBe(beforeWorkInvalidate);

      act(() => emit("extension_ui", { extension: "example-quota", id: "left", invalidate: true, manager: "work" }));
      await waitFor(() => {
        expect(host.textContent).toContain("Work balance #2");
      });

      // Clicking a card action posts with X-Persona-Manager: work.
      const bump = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Bump"))!;
      expect(bump).toBeDefined();
      await act(async () => bump.click());
      await waitFor(() => {
        expect(host.textContent).toContain("Acted on work");
      });
      expect(calls.find((c) => c.action === "bump")?.manager).toBe("work");
    },
  );

  it("remounts same-ID card cleanly after Assistant A returns 404 (gone state never leaks to Assistant B)", async () => {
    const { OverviewBody, managers } = await loadOverview();
    managers.resetManagerChoice();
    managers.setRosterDefault("home");

    slotResponses = {
      home: [cardPlace("example-quota", "left", "Quota")],
      work: [cardPlace("example-quota", "left", "Quota")],
    };
    drawHandler = (path, manager) => {
      if (!path.endsWith("/example-quota/-/ui/left")) return json({ error: "not found" }, 404);
      if (manager === "work") return json({ view: { sections: [{ items: [{ type: "text", text: "Work Quota Ready" }] }] } });
      return json({ error: "not found" }, 404);
    };

    await act(async () => {
      root.render(<OverviewBody sections={NONE} editing={false} onDone={() => {}} />);
    });
    await waitFor(() => {
      expect(calls.some((c) => c.path.endsWith("/example-quota/-/ui/left") && c.manager === "home")).toBe(true);
    });
    await flush();
    expect(host.querySelector('[data-extension-card="example-quota/left"]')).toBeNull();

    // Switching to work remounts OverviewCard with fresh gone=false and renders Work's card.
    await act(async () => {
      managers.chooseManager("work");
    });
    await waitFor(() => {
      expect(host.textContent).toContain("Work Quota Ready");
    });
    expect(host.querySelector('[data-extension-card="example-quota/left"]')).not.toBeNull();
  });

  it.each(["light", "dark"] as const)(
    "immediately hides prior assistant's cards when switching to an assistant with none (%s mode)",
    async (scheme) => {
      if (scheme === "dark") document.documentElement.classList.add("dark");
      const { OverviewBody, managers } = await loadOverview();
      managers.resetManagerChoice();
      managers.setRosterDefault("home");

      let releaseWork!: (list: UIPlace[]) => void;
      slotResponses = {
        home: [cardPlace("example-home", "today", "Home Card")],
        work: () => new Promise((resolve) => { releaseWork = resolve; }),
      };
      drawHandler = (_path, manager) => json({ view: { sections: [{ items: [{ type: "text", text: `Body for ${manager}` }] }] } });

      await act(async () => {
        root.render(<OverviewBody sections={NONE} editing={false} onDone={() => {}} />);
      });
      await waitFor(() => {
        expect(host.textContent).toContain("Body for home");
      });

      // Switch to work while work's slot request is still pending: home's card vanishes immediately.
      await act(async () => {
        managers.chooseManager("work");
      });
      expect(host.querySelector("[data-overview-cards]")).toBeNull();
      expect(host.textContent).not.toContain("Home Card");
      expect(host.textContent).not.toContain("Body for home");

      releaseWork([]);
      await flush();
      expect(host.querySelector("[data-overview-cards]")).toBeNull();
    },
  );

  it("opens the target extension page under the currently selected assistant on card click and See all click", async () => {
    const { OverviewBody, ExtensionNavPage, managers, router } = await loadOverview();
    managers.resetManagerChoice();
    managers.setRosterDefault("home");
    managers.chooseManager("work");

    // Simulate an overflowing card so "See all" renders alongside the card surface.
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) {
      return this.closest("[data-extension-card]") ? 520 : 0;
    });
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) {
      return this.className.includes("max-h-") ? 300 : 520;
    });

    slotResponses = {
      home: [cardPlace("example-quota", "left", "Home Quota", "detail")],
      work: [cardPlace("example-quota", "left", "Work Quota", "detail")],
    };
    drawHandler = (path, manager) => {
      if (path.endsWith("/example-quota/-/ui/left")) {
        return json({ view: { sections: [{ items: [{ type: "text", text: `Card for ${manager}` }] }] } });
      }
      if (path.endsWith("/example-quota/-/ui/detail")) {
        return json({ view: { sections: [{ items: [{ type: "text", text: `Full page for ${manager}` }] }] } });
      }
      return json({ error: "not found" }, 404);
    };

    await act(async () => {
      root.render(<OverviewBody sections={NONE} editing={false} onDone={() => {}} />);
    });
    await waitFor(() => {
      expect(host.textContent).toContain("Card for work");
      expect(host.querySelector("[data-card-see-all]")).not.toBeNull();
    });

    // Clicking "See all" navigates to /extension/example-quota/detail while keeping work selected.
    const seeAll = host.querySelector<HTMLAnchorElement>("[data-card-see-all]")!;
    expect(seeAll.getAttribute("href")).toBe("/extension/example-quota/detail");
    await act(async () => seeAll.click());
    expect(location.pathname).toBe("/extension/example-quota/detail");
    expect(managers.shownManager()).toBe("work");

    // Clicking the card surface also navigates cleanly to /extension/example-quota/detail.
    router.navigate({ name: "home" }, true);
    expect(location.pathname).toBe("/overview");
    await act(async () => {
      host.querySelector<HTMLElement>('[data-extension-card="example-quota/left"]')!.click();
    });
    expect(location.pathname).toBe("/extension/example-quota/detail");

    // Rendering the opened ExtensionNavPage fetches and draws under work (compatible with PR 2).
    await act(async () => {
      root.render(<ExtensionNavPage extension="example-quota" ui="detail" onToggleSidebar={() => {}} />);
    });
    await waitFor(() => {
      expect(host.textContent).toContain("Full page for work");
    });
    expect(calls.filter((c) => c.path.endsWith("/example-quota/-/ui/detail")).map((c) => c.manager)).toEqual(["work"]);
  });
});
