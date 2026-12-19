// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, getToken, setPairedToken } from "../../lib/api";
import { currentLanguage, initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { UI_VERSION, type UIView } from "../../lib/extension-ui";
import { keepState, readKeptState, readKeptView } from "../../lib/extension-view-cache";
import type { UIPlace } from "../../lib/extension-ui-slots";

type DrawReq = { extension: string; ui: string; state?: string; manager?: string; resolve: (v: UIView) => void; reject: (e: unknown) => void };
type ActReq = { extension: string; ui: string; action: string; state?: string; values?: Record<string, string>; manager?: string; resolve: (r: { view?: UIView }) => void };

const harness = vi.hoisted(() => ({
  draws: [] as DrawReq[],
  acts: [] as ActReq[],
  places: [] as UIPlace[],
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  const features = ["extension_ui_slots"];
  return {
    ...real,
    getState: () => ({ ...real.getState(), features }),
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), features } as ReturnType<typeof real.getState>),
    appSocketReady: () => true,
    onAppSocket: () => () => {},
    onHubEvent: () => () => {},
  };
});

vi.mock("../../lib/extension-slots", () => ({
  useExtensionPlaceLookup: () => (extension: string, id: string) =>
    harness.places.find((p) => p.extension === extension && p.id === id),
  useExtensionSlot: (slot: string) => harness.places.filter((p) => p.placement === slot),
}));

vi.mock("../../lib/extension-ui", async (original) => {
  const real = await original<typeof import("../../lib/extension-ui")>();
  return {
    ...real,
    renderUI: (extension: string, ui: string, _ctx: unknown, state?: string, manager?: string) =>
      new Promise<UIView>((resolve, reject) => harness.draws.push({
        extension, ui, state, manager, resolve: (v) => resolve(real.readView(v)), reject,
      })),
    actUI: (extension: string, ui: string, action: string, opts: { state?: string; values?: Record<string, string>; manager?: string } = {}) =>
      new Promise((resolve) => harness.acts.push({
        extension, ui, action, state: opts.state, values: opts.values, manager: opts.manager,
        resolve: (r) => resolve(r.view ? { view: real.readView(r.view) } : r),
      })),
  };
});

import { ExtensionNavPage } from "../extensions/ExtensionSlots";
import { ExtensionUI } from "./ExtensionView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

const steamView = (tab: "overview" | "library" | "mahjong", omitState = false): UIView => ({
  title: "Steam",
  ...(omitState ? {} : { state: `tab=${tab}` }),
  tabs: {
    name: "tab",
    value: tab,
    action: { id: "switch_tab" },
    items: [
      { value: "overview", title: "Overview" },
      { value: "library", title: "Library" },
      { value: "mahjong", title: "Mahjong" },
    ],
  },
  sections: [{ items: [{ type: "text", text: `Steam ${tab} content` }] }],
});

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  localStorage.setItem("persona.token", "synthetic-token");
  resetManagerChoice();
  setRosterDefault("m-1");
  harness.draws = [];
  harness.acts = [];
  harness.places = [{ extension: "steam", id: "steam", placement: "nav_page", title: "Steam" }];
  history.replaceState(null, "", "/extension/steam/steam");
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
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

describe("extension page last-state persistence", () => {
  it("updates conditional columns and components without an HTTP action", async () => {
    await act(async () => root.render(<ExtensionUI extension="steam" ui="steam" />));
    await flush();
    const draw = harness.draws.shift()!;
    const visible = { $expr: ["get", "show"] };
    await act(async () => draw.resolve({
      layout: "columns",
      model: { show: false },
      sections: [
        { items: [
          Object.assign({ type: "control_bar", kind: "pills" }, {
            bind: "show", options: [{ label: "Hide details", value: false }, { label: "Show details", value: true }],
          }),
          { type: "text", text: "Extra item", visible },
        ] },
        { title: "Extra section", visible, items: [{ type: "text", text: "Extra column" }] },
      ],
    }));
    await flush();
    expect(host.querySelector("[data-columns]")?.children).toHaveLength(1);
    expect(host.textContent).not.toMatch(/Extra item|Extra column|Extra section/);

    const choose = (label: string) => act(async () => [...host.querySelectorAll("button")].find((button) => button.textContent === label)!.click());
    await choose("Show details");
    expect(host.querySelector("[data-columns]")?.children).toHaveLength(2);
    expect(host.textContent).toContain("Extra item");
    expect(host.textContent).toContain("Extra column");
    await choose("Hide details");
    expect(host.querySelector("[data-columns]")?.children).toHaveLength(1);
    expect(host.textContent).not.toMatch(/Extra item|Extra column|Extra section/);
    expect(harness.draws).toEqual([]);
    expect(harness.acts).toEqual([]);
  });

  it("remembers the active tab state on leave and restores both placeholder and live render on return", async () => {
    await act(async () => root.render(<ExtensionNavPage extension="steam" ui="steam" onToggleSidebar={() => {}} />));
    await flush();

    // First visit requests empty state and renders Overview.
    const first = harness.draws.shift()!;
    expect(first.state).toBeUndefined();
    await act(async () => first.resolve(steamView("overview", true)));
    await flush();
    expect(host.textContent).toContain("Steam overview content");

    // Switch to Library tab -> returns view with state="tab=library".
    const libraryTab = [...host.querySelectorAll<HTMLButtonElement>("[role=tab]")].find((b) => b.textContent === "Library")!;
    await act(async () => libraryTab.click());
    await flush();
    const actReq = harness.acts.shift()!;
    expect(actReq.values?.tab).toBe("library");
    await act(async () => actReq.resolve({ view: steamView("library") }));
    await flush();
    expect(host.textContent).toContain("Steam library content");
    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-1" })).toBe("tab=library");
    expect(readKeptView({ extension: "steam", ui: "steam", state: "tab=library", language: currentLanguage() }, [UI_VERSION], "m-1")?.view.tabs?.value).toBe("library");

    // Navigate away (unmount ExtensionNavPage).
    await act(async () => root.render(<div data-away>Main chat</div>));
    await flush();

    // Return to /extension/steam/steam without ?state=: immediately shows Library placeholder and requests state="tab=library".
    await act(async () => root.render(<ExtensionNavPage extension="steam" ui="steam" onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector("[data-kept-view]")?.textContent).toContain("Steam library content");
    const reopen = harness.draws.shift()!;
    expect(reopen.state).toBe("tab=library");
    await act(async () => reopen.resolve(steamView("library")));
    await flush();
    expect(host.querySelector("[data-kept-view]")).toBeNull();
    expect(host.textContent).toContain("Steam library content");

    // Clicking the header Redraw button keeps the current remembered tab cleanly.
    const redrawBtn = host.querySelector<HTMLButtonElement>(`header button[aria-label="${t("extensions-extensionslots.redraw")}"]`)!;
    await act(async () => redrawBtn.click());
    await flush();
    const redrawn = harness.draws.shift()!;
    expect(redrawn.state).toBe("tab=library");
    await act(async () => redrawn.resolve(steamView("library")));
    await flush();

    // Switching back to stateless Overview tab clears the remembered state so the next open starts on Overview.
    const overviewTab = [...host.querySelectorAll<HTMLButtonElement>("[role=tab]")].find((b) => b.textContent === "Overview")!;
    await act(async () => overviewTab.click());
    await flush();
    await act(async () => harness.acts.shift()!.resolve({ view: steamView("overview", true) }));
    await flush();
    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-1" })).toBeNull();

    await act(async () => root.render(<div data-away>Main chat</div>));
    await flush();
    await act(async () => root.render(<ExtensionNavPage extension="steam" ui="steam" onToggleSidebar={() => {}} />));
    await flush();
    expect(harness.draws.shift()!.state).toBeUndefined();
  });

  it("displays a protected action result without ever writing its row or state and reopens without a placeholder", async () => {
    const owner = { extension: "steam", ui: "steam", manager: "m-1" };
    const page = <ExtensionNavPage extension="steam" ui="steam" onToggleSidebar={() => {}} />;
    await act(async () => root.render(page));
    await flush();
    await act(async () => harness.draws.shift()!.resolve({ ...steamView("overview"), no_cache: false }));
    await flush();
    expect(readKeptState(owner)).toBe("tab=overview");

    const write = vi.spyOn(Storage.prototype, "setItem");
    const tab = [...host.querySelectorAll<HTMLButtonElement>("[role=tab]")].find((button) => button.textContent === "Library")!;
    await act(async () => tab.click());
    await flush();
    await act(async () => harness.acts.shift()!.resolve({ view: {
      no_cache: true, state: "private-state",
      sections: [{ items: [{ type: "row", title: "Detail", value: "private-value" }] }],
    } }));
    await flush();
    expect(host.textContent).toContain("private-value");
    expect(JSON.stringify(write.mock.calls)).not.toMatch(/private-state|private-value/);
    expect(readKeptState(owner)).toBeNull();
    expect(readKeptView({ ...owner, state: "tab=overview", language: currentLanguage() }, [UI_VERSION], owner.manager)).toBeNull();

    await act(async () => root.render(null));
    await act(async () => root.render(page));
    await flush();
    expect(host.querySelector("[data-kept-view]")).toBeNull();
    expect(harness.draws.shift()!.state).toBeUndefined();
  });

  it("honors explicit ?state= route query without reading or overwriting remembered state", async () => {
    keepState({ extension: "steam", ui: "steam", manager: "m-1" }, "tab=library");

    history.replaceState(null, "", "/extension/steam/steam?state=tab%3Dmahjong");
    await act(async () => root.render(<ExtensionNavPage extension="steam" ui="steam" state="tab=mahjong" onToggleSidebar={() => {}} />));
    await flush();

    const draw = harness.draws.shift()!;
    expect(draw.state).toBe("tab=mahjong");
    await act(async () => draw.resolve(steamView("mahjong")));
    await flush();
    expect(host.textContent).toContain("Steam mahjong content");
    // Explicit deep-link state must not overwrite the default route's remembered state.
    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-1" })).toBe("tab=library");
  });

  it("isolates remembered state across managers and credential changes", async () => {
    keepState({ extension: "steam", ui: "steam", manager: "m-1" }, "tab=library");
    keepState({ extension: "steam", ui: "steam", manager: "m-2" }, "tab=mahjong");

    await act(async () => root.render(<ExtensionNavPage extension="steam" ui="steam" onToggleSidebar={() => {}} />));
    await flush();
    expect(harness.draws.shift()!.state).toBe("tab=library");

    // Switching assistant uses m-2's remembered state (or none if absent), never m-1's.
    await act(async () => { chooseManager("m-2"); });
    await flush();
    expect(harness.draws.shift()!.state).toBe("tab=mahjong");

    // Re-pairing clears cached state across credentials.
    await act(async () => { setPairedToken(getToken()); });
    await flush();
    expect(harness.draws.shift()!.state).toBeUndefined();
    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-2" })).toBeNull();
  });

  it("falls back gracefully to empty state when the remembered state fails to render, while keeping state on 503 offline", async () => {
    keepState({ extension: "steam", ui: "steam", manager: "m-1" }, "tab=removed");
    await act(async () => root.render(<ExtensionUI extension="steam" ui="steam" bare remember />));
    await flush();

    // First draw with remembered state fails with 400 -> clears bad state and retries once with undefined.
    const bad = harness.draws.shift()!;
    expect(bad.state).toBe("tab=removed");
    await act(async () => bad.reject(new ApiError(400, "Unknown tab", { error: "Unknown tab" })));
    await flush();

    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-1" })).toBeNull();
    const fallback = harness.draws.shift()!;
    expect(fallback.state).toBeUndefined();
    await act(async () => fallback.resolve(steamView("overview", true)));
    await flush();
    expect(host.textContent).toContain("Steam overview content");
    expect(harness.draws).toHaveLength(0);

    // Transient 503 offline must NOT discard remembered state.
    await act(async () => root.unmount());
    root = createRoot(host);
    keepState({ extension: "steam", ui: "steam", manager: "m-1" }, "tab=library");
    await act(async () => root.render(<ExtensionUI extension="steam" ui="steam" bare remember />));
    await flush();

    const offline = harness.draws.shift()!;
    expect(offline.state).toBe("tab=library");
    await act(async () => offline.reject(new ApiError(503, "Assistant offline", { error: "Assistant offline" })));
    await flush();
    expect(readKeptState({ extension: "steam", ui: "steam", manager: "m-1" })).toBe("tab=library");
    expect(harness.draws).toHaveLength(0);
    expect(host.textContent).toContain(t("settings-extensionview.draw_failed"));
  });

  it("does not read or persist page state for compact Overview cards", async () => {
    keepState({ extension: "steam", ui: "card", manager: "m-1" }, "tab=library");
    await act(async () => root.render(<ExtensionUI extension="steam" ui="card" compact remember />));
    await flush();

    const draw = harness.draws.shift()!;
    expect(draw.state).toBeUndefined();
    await act(async () => draw.resolve(steamView("mahjong")));
    await flush();
    // Compact card did not overwrite or use the remembered state.
    expect(readKeptState({ extension: "steam", ui: "card", manager: "m-1" })).toBe("tab=library");
  });
});
