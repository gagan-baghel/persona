// @vitest-environment jsdom
// Full ExtensionNavPage isolation across assistant switches (#18655):
// - Keeps /extension/<id>/<ui> URL and replaces URL dropping stale ?state= from previous installation
// - Immediately unmounts previous assistant's view, controls, and native stream
// - Re-renders on target assistant (including unpinned built-in -pages dashboard deep links)
// - Renders calm 404 empty state in en/zh-Hans/ja with Back to main chat when target returns 404
// - Preserves Retry on offline (503) and timeout (504 / network) without mistaking them for 404
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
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
});
import { initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { parse } from "../../lib/router";
import * as stream from "../../lib/extension-ui-app-stream";
import { switchAssistant } from "../AssistantSwitcher";
import { ExtensionNavPage } from "./ExtensionSlots";
import type { UIPlace } from "../../lib/extension-ui-slots";

const slotState = vi.hoisted(() => ({
  placesByManager: {} as Record<string, (Omit<UIPlace, "placement"> & { placement?: UIPlace["placement"] })[]>,
}));

vi.mock("../../lib/extension-slots", () => ({
  useExtensionPlaceLookup: (manager?: string) => (extension: string, id: string) => {
    const key = manager ?? "home";
    return (slotState.placesByManager[key] ?? []).find((p) => p.extension === extension && p.id === id);
  },
  useExtensionSlot: () => [],
  useExtensionPlacesLoaded: () => true,
  hasSlots: () => true,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type DrawCall = { path: string; manager: string | null; state?: string; method: string };
const calls: DrawCall[] = [];
let host: HTMLDivElement;
let root: Root;
let handler: (path: string, manager: string | null, body: Record<string, unknown> | null, method: string) => Response | Promise<Response>;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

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

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(async () => {
  await initI18n("en");
  resetManagerChoice();
  setRosterDefault("home");
  localStorage.clear();
  calls.length = 0;
  slotState.placesByManager = {};
  history.replaceState(null, "", "/extension/example-app/detail?state=from-home");
  handler = () => json({ error: "not found" }, 404);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(String(input), location.origin);
    const manager = new Headers(init?.headers).get("X-Persona-Manager");
    const parsed = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null;
    calls.push({ path: url.pathname, manager, state: typeof parsed?.state === "string" ? parsed.state : undefined, method: init?.method ?? "GET" });
    return handler(url.pathname, manager, parsed, init?.method ?? "GET");
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetManagerChoice();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ExtensionNavPage assistant-switch isolation", () => {
  it("opens a pushed custom subpage as a route and returns to its standard view", async () => {
    history.replaceState(null, "", "/extension/example-app/home");
    slotState.placesByManager.home = [
      { extension: "example-app", id: "home", placement: "nav_page", title: "Extension home" },
      { extension: "example-app", id: "custom", placement: "extension_page", title: "Custom subpage", web_bundle: { tier: "static", entry: "index.html" }, fallback_ui: "home" },
      { extension: "another-extension", id: "plain", placement: "extension_page", title: "Another extension's page", web_bundle: { tier: "static", entry: "index.html" } },
    ];
    handler = (path) => {
      if (path.endsWith("/-/web-bundles/custom")) {
        return json({ identity: { extension_id: "example-app", page_id: "custom" }, extension_name: "Fixture extension",
          page_title: "Custom subpage", activation_id: "current", digest: "a".repeat(64), page_revision: "first",
          entry: "index.html", tier: "static", state: "reviewed_pending_owner", provenance: "unsigned", files: [], action_contract: [] });
      }
      if (path.endsWith("/-/ui/home")) {
        return json({ view: { sections: [{ items: [
          { type: "text", text: "Extension home body" },
          { type: "button", title: "Open custom page", action: { id: "custom", push: { ui: "custom", state: "from home" } } },
          { type: "button", title: "Open declarative page", action: { id: "plain", push: { ui: "plain" } } },
        ] }] } });
      }
      if (path.endsWith("/-/ui/plain")) {
        return json({ view: { sections: [{ items: [{ type: "text", text: "Declarative subpage" }] }] } });
      }
      return json({ error: "not found" }, 404);
    };
    const render = async () => {
      const route = parse(location.pathname, location.search);
      if (route.name !== "extension") throw new Error("expected an extension route");
      await act(async () => root.render(<ExtensionNavPage key={route.ui} extension={route.extension} ui={route.ui} state={route.state} onToggleSidebar={() => {}} />));
      await flush();
    };
    const click = async (label: string) => {
      const button = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === label)!;
      expect(button).toBeDefined();
      await act(async () => button.click());
      await flush();
    };

    await render();
    await click("Open custom page");
    expect(location.pathname).toBe("/extension/example-app/custom");
    expect(new URLSearchParams(location.search).get("state")).toBe("from home");
    await render();
    expect(host.querySelector("[data-extension-web-risk-card]")).toBeTruthy();
    expect(calls.map((c) => c.path)).not.toContain("/api/v1/extensions/example-app/-/ui/custom");
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="ext-web-fallback-btn"]')!.click());
    expect(location.pathname).toBe("/extension/example-app/home");
    await render();
    expect(host.textContent).toContain("Extension home body");
    await click("Open declarative page");
    expect(location.pathname).toBe("/extension/example-app/home");
    expect(host.textContent).toContain("Declarative subpage");
    expect(history.state.extPage).toBe(2);
  });

  it("mounts the custom Web risk card from discovery and navigates to the standard page", async () => {
    slotState.placesByManager.home = [
      { extension: "example-app", id: "detail", title: "Custom page", web_bundle: { tier: "static", entry: "index.html" }, fallback_ui: "standard" },
      { extension: "example-app", id: "standard", title: "Standard page" },
    ];
    handler = (path) => path.endsWith("/-/web-bundles/detail")
      ? json({ identity: { extension_id: "example-app", page_id: "detail" }, extension_name: "Fixture extension",
        page_title: "Custom page", activation_id: "current", digest: "a".repeat(64), page_revision: "first",
        entry: "index.html", tier: "static", state: "reviewed_pending_owner", provenance: "unsigned", files: [], action_contract: [] })
      : json({ view: { sections: [{ items: [{ type: "text", text: "Standard declarative view" }] }] } });
    await act(async () => root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector("[data-extension-web-risk-card]")).toBeTruthy();
    expect(host.querySelector("[data-extension-page-container]")!.className).toContain("max-w-[880px]");
    expect(host.querySelector("[data-extension-page-container]")!.getAttribute("data-extension-page-layout")).toBe("reading");
    expect(calls.map((c) => c.path)).not.toContain("/api/v1/extensions/example-app/-/ui/detail");
    act(() => (host.querySelector('[data-testid="ext-web-fallback-btn"]') as HTMLButtonElement).click());
    expect(location.pathname).toBe("/extension/example-app/standard");
    await act(async () => root.render(<ExtensionNavPage extension="example-app" ui="standard" onToggleSidebar={() => {}} />));
    await flush();
    expect(host.textContent).toContain("Standard declarative view");
    expect(host.querySelector("[data-extension-web-risk-card]")).toBeNull();
  });

  it("unmounts prior view/controls, drops stale ?state= (replacing URL), clears stale header/wide state, and draws target assistant", async () => {
    slotState.placesByManager = {
      home: [{ extension: "example-app", id: "detail", title: "Home App", extension_name: "Home Ext" }],
      work: [{ extension: "example-app", id: "detail", title: "Work App", extension_name: "Work Ext" }],
    };
    handler = (path, manager, body) => {
      if (!path.endsWith("/example-app/-/ui/detail")) return json({ error: "not found" }, 404);
      if (manager === "work") {
        return json({ view: { sections: [{ items: [{ type: "text", text: `Work view state=${body?.state ?? "none"}` }] }] } });
      }
      return json({
        view: {
          layout: "columns",
          sections: [{ items: [
            { type: "text", text: `Home view state=${body?.state ?? "none"}` },
            { type: "field", kind: "text", name: "draft", label: "Draft", value: "" },
          ] }],
        },
      });
    };

    const replaceSpy = vi.spyOn(history, "replaceState");
    const pushSpy = vi.spyOn(history, "pushState");

    await act(async () => {
      root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />);
    });
    await flush();

    expect(host.querySelector("header h1")!.textContent).toBe("Home App");
    expect(host.textContent).toContain("Home view state=from-home");
    expect(host.querySelector("[data-extension-page-container]")!.className).toContain("max-w-[1680px]");

    // Type into Home's form field so we can verify it is immediately unmounted on switch.
    const input = host.querySelector("input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "home-only-draft");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(input.value).toBe("home-only-draft");

    replaceSpy.mockClear();
    pushSpy.mockClear();

    // Switch assistants: keeps /extension/example-app/detail, drops ?state= via replaceState, unmounts Home's controls.
    await act(async () => {
      chooseManager("work");
    });
    await flush();

    expect(location.pathname).toBe("/extension/example-app/detail");
    expect(location.search).toBe("");
    expect(replaceSpy).toHaveBeenCalled();
    expect(pushSpy).not.toHaveBeenCalled();
    expect(host.querySelector("header h1")!.textContent).toBe("Work App");
    expect(host.textContent).toContain("Work view state=none");
    expect(host.textContent).not.toContain("Home view");
    expect(host.querySelector("input")).toBeNull();
    expect(host.querySelector("[data-extension-page-container]")!.className).toContain("max-w-[880px]");

    const workDraw = calls.filter((c) => c.path.endsWith("/example-app/-/ui/detail") && c.manager === "work");
    expect(workDraw).toHaveLength(1);
    expect(workDraw[0].state).toBeUndefined();
  });

  it("switchAssistant replaces URL to strip ?state= while staying on /extension/<id>/<ui>", () => {
    history.replaceState(null, "", "/extension/example-app/detail?state=from-home");
    const replaceSpy = vi.spyOn(history, "replaceState");
    const pushSpy = vi.spyOn(history, "pushState");
    const route = parse(location.pathname, location.search);

    switchAssistant({ id: "work", name: "Work", online: true }, route);

    expect(location.pathname).toBe("/extension/example-app/detail");
    expect(location.search).toBe("");
    expect(replaceSpy).toHaveBeenCalled();
    expect(pushSpy).not.toHaveBeenCalled();
  });

  it("disposes an active native stream immediately when switching assistants", async () => {
    const disposed: string[] = [];
    vi.spyOn(stream, "appUIStreamPage").mockImplementation((options, manager, effect, failed) => {
      const page = new stream.AppUIStreamPage(options, manager, {
        connected: () => true,
        connection: () => () => {},
        frames: () => () => {},
        send: () => {},
      }, effect, failed);
      const origDispose = page.dispose.bind(page);
      page.dispose = () => {
        disposed.push(manager);
        origDispose();
      };
      return page;
    });
    handler = (path, manager) => {
      if (path.endsWith("/example-app/-/ui/detail") && manager === "work") {
        return json({ view: { sections: [{ items: [{ type: "text", text: "Work HTTP view" }] }] } });
      }
      return json({ error: "not found" }, 404);
    };

    const store = await import("../../lib/store");
    const origFeatures = store.getState().features;
    // Render NativeExtensionUI directly through ExtensionNavPage by letting HTTP path fallback/mock or checking HTTP/stream switch.
    // Force HTTP disabled for default assistant via features + socket readiness would require socket setup; verify via NativeExtensionUI disposal on key change.
    expect(origFeatures).toBeDefined();

    const { NativeExtensionUI } = await import("../settings/NativeExtensionUI");
    const { LegacyExtensionUI } = await import("../settings/ExtensionView");
    await act(async () => {
      root.render(<NativeExtensionUI key="home" extension="example-app" ui="detail" manager="home" legacy={(p) => <LegacyExtensionUI {...p} />} />);
    });
    await flush();
    expect(disposed).toEqual([]);

    await act(async () => {
      root.render(<NativeExtensionUI key="work" extension="example-app" ui="detail" manager="work" legacy={(p) => <LegacyExtensionUI {...p} />} />);
    });
    await flush();
    expect(disposed).toEqual(["home"]);
  });

  it("renders calm 404 empty state in en, zh-Hans, and ja with Back to main chat when target assistant lacks the page", async () => {
    slotState.placesByManager = {
      home: [{ extension: "example-app", id: "detail", title: "Home Secret Title", extension_name: "Home Ext" }],
      work: [],
    };
    handler = (path, manager) => {
      if (path.endsWith("/example-app/-/ui/detail") && manager !== "work") {
        return json({ view: { sections: [{ items: [{ type: "text", text: "Home content" }] }] } });
      }
      return json({ error: "not found" }, 404);
    };

    await act(async () => {
      root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />);
    });
    await flush();
    expect(host.textContent).toContain("Home content");
    expect(host.querySelector("header h1")!.textContent).toBe("Home Secret Title");

    await act(async () => {
      chooseManager("work");
    });
    await flush();

    // No stale title or content from Home.
    expect(host.querySelector("header h1")!.textContent).toBe("detail");
    expect(host.textContent).not.toContain("Home Secret Title");
    expect(host.textContent).not.toContain("Home content");
    expect(host.textContent).not.toContain(t("settings-extensionview.draw_failed"));

    for (const [lang, expectedTitle, expectedButton] of [
      ["en", "This assistant doesn't have this page", "Back to main chat"],
      ["zh-Hans", "此助手没有这个页面", "返回主对话"],
      ["ja", "このアシスタントにはこのページがありません", "メインチャットに戻る"],
    ] as const) {
      await initI18n(lang);
      await act(async () => {
        root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />);
      });
      await flush();
      expect(host.textContent).toContain(expectedTitle);
      expect(host.textContent).toContain(expectedButton);
    }

    // Clicking Back to main chat navigates to current assistant's main chat (/).
    await initI18n("en");
    await act(async () => {
      root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />);
    });
    await flush();
    const backBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Back to main chat"))!;
    expect(backBtn).toBeDefined();
    await act(async () => backBtn.click());
    expect(location.pathname).toBe("/");
  });

  it("handles unpinned built-in -pages dashboard deep links per target assistant draw response", async () => {
    const DASH_ID = "pg_unpinned1234";
    history.replaceState(null, "", `/extension/-pages/${DASH_ID}`);
    // Neither assistant pins DASH_ID in slots.
    slotState.placesByManager = { home: [], work: [] };
    handler = (path, manager) => {
      if (path.endsWith(`/-pages/-/ui/${DASH_ID}`)) {
        if (manager === "work") return json({ view: { title: "Work Metrics", sections: [{ items: [{ type: "text", text: "Work dashboard body" }] }] } });
        if (!manager || manager === "home") return json({ view: { title: "Home Metrics", sections: [{ items: [{ type: "text", text: "Home dashboard body" }] }] } });
      }
      return json({ error: "not found" }, 404);
    };

    await act(async () => {
      root.render(<ExtensionNavPage extension="-pages" ui={DASH_ID} onToggleSidebar={() => {}} />);
    });
    await flush();
    expect(host.querySelector("header h1")!.textContent).toBe("Home Metrics");
    expect(host.textContent).toContain("Home dashboard body");

    // Switch to work where DASH_ID exists unpinned: re-renders with Work's title & body.
    await act(async () => {
      chooseManager("work");
    });
    await flush();
    expect(host.querySelector("header h1")!.textContent).toBe("Work Metrics");
    expect(host.textContent).toContain("Work dashboard body");
    expect(host.textContent).not.toContain("Home dashboard body");

    // Switch to ops where DASH_ID returns 404: shows 404 empty state with zero stale title and zero extensionDetail lookup.
    await act(async () => {
      chooseManager("ops");
    });
    await flush();
    expect(host.querySelector("header h1")!.textContent).toBe("Dashboards");
    expect(host.textContent).not.toContain("Work Metrics");
    expect(host.textContent).toContain(t("extensions-extensionslots.page_unavailable"));
    expect(calls.filter((c) => c.method === "GET" && c.path.includes("/-pages/-/"))).toEqual([]);
  });

  it("keeps Retry available on offline (503) and timeout (504) responses without mistaking them for 404", async () => {
    let workStatus = 503;
    handler = (path, manager) => {
      if (!path.endsWith("/example-app/-/ui/detail")) return json({ error: "not found" }, 404);
      if (manager === "work") {
        if (workStatus === 503) return json({ code: "assistant_offline", error: "Assistant is offline" }, 503);
        if (workStatus === 504) return json({ error: "Gateway timeout" }, 504);
        return json({ view: { sections: [{ items: [{ type: "text", text: "Work recovered" }] }] } });
      }
      return json({ view: { sections: [{ items: [{ type: "text", text: "Home ok" }] }] } });
    };

    await act(async () => {
      chooseManager("work");
      root.render(<ExtensionNavPage extension="example-app" ui="detail" onToggleSidebar={() => {}} />);
    });
    await flush();

    // 503 offline -> error card with Retry, NOT the 404 empty state.
    expect(host.textContent).toContain(t("settings-extensionview.draw_failed"));
    expect(host.textContent).not.toContain(t("extensions-extensionslots.page_unavailable"));
    const retryBtn = () => [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("settings-extensionview.retry")));
    expect(retryBtn()).toBeDefined();

    // 504 timeout -> still error card with Retry.
    workStatus = 504;
    await act(async () => retryBtn()!.click());
    await flush();
    expect(host.textContent).toContain(t("settings-extensionview.draw_failed"));
    expect(host.textContent).not.toContain(t("extensions-extensionslots.page_unavailable"));

    // Target comes back online -> Retry loads the page cleanly.
    workStatus = 200;
    await act(async () => retryBtn()!.click());
    await flush();
    expect(host.textContent).toContain("Work recovered");
    expect(host.textContent).not.toContain(t("settings-extensionview.draw_failed"));
  });
});
