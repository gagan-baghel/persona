// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { navigate } from "../../lib/router";
import type { UIPlace } from "../../lib/extension-ui-slots";

const state = vi.hoisted(() => ({
  places: [] as UIPlace[],
}));

vi.mock("../../lib/extension-slots", () => ({
  useExtensionPlaceLookup: () => (extension: string, id: string) =>
    state.places.find((p) => p.extension === extension && p.id === id),
  useExtensionSlot: (slot: string) => state.places.filter((p) => p.placement === slot),
}));

vi.mock("../settings/ExtensionView", () => ({
  ExtensionUI: () => null,
}));

import { ExtensionNavPage, pageRoute } from "./ExtensionSlots";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(async () => {
  await initI18n("en");
  state.places = [];
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

async function renderPage(extension: string, ui: string) {
  await act(async () => {
    root.render(<ExtensionNavPage extension={extension} ui={ui} onToggleSidebar={() => {}} />);
  });
  await act(async () => {
    await Promise.resolve();
  });
}

const backButton = () =>
  host.querySelector<HTMLButtonElement>(`header button[aria-label="${t("extensions-extensionslots.back")}"]`);

describe("ExtensionNavPage subpage header back button", () => {
  it("does not show a back button on a top-level sidebar nav_page or Dashboards index", async () => {
    state.places = [
      { extension: "steam", id: "steam", placement: "nav_page", title: "Steam", fallback_ui: "other" },
      { extension: "steam", id: "mahjong-table", placement: "extension_page", title: "Mahjong Table", fallback_ui: "steam" },
      { extension: "-pages", id: "index", placement: "nav_page", title: "Dashboards" },
    ];

    await renderPage("steam", "steam");
    expect(backButton()).toBeNull();

    await renderPage("-pages", "index");
    expect(backButton()).toBeNull();
  });

  it("shows a localized back button on an extension_page subpage and goes back via history.back() when navigated in-app", async () => {
    state.places = [
      { extension: "steam", id: "steam", placement: "nav_page", title: "Steam" },
      { extension: "steam", id: "mahjong-table", placement: "extension_page", title: "Mahjong Table", fallback_ui: "steam" },
    ];

    // Simulate in-app navigation from the parent nav_page to the subpage.
    history.replaceState(null, "", "/extension/steam/steam");
    navigate(pageRoute("steam", "mahjong-table"));
    expect(location.pathname).toBe("/extension/steam/mahjong-table");
    expect((history.state as { extensionBack?: string } | null)?.extensionBack).toBe("/extension/steam/steam");

    for (const [lang, expectedLabel] of [["en", "Back"], ["zh-Hans", "返回"], ["ja", "戻る"]] as const) {
      await initI18n(lang);
      await renderPage("steam", "mahjong-table");
      const btn = backButton();
      expect(btn).not.toBeNull();
      expect(btn!.getAttribute("aria-label")).toBe(expectedLabel);
    }

    await initI18n("en");
    await renderPage("steam", "mahjong-table");
    const backSpy = vi.spyOn(history, "back").mockImplementation(() => {});
    await act(async () => backButton()!.click());
    expect(backSpy).toHaveBeenCalledTimes(1);
  });

  it("falls back to fallback_ui, then primary nav_page, then main chat on direct load without calling history.back()", async () => {
    const backSpy = vi.spyOn(history, "back").mockImplementation(() => {});

    // 1. Direct load on subpage with fallback_ui (even when history.length > 1 from unrelated entries)
    history.pushState(null, "", "/extension/steam/mahjong-table");
    state.places = [
      { extension: "steam", id: "steam", placement: "nav_page", title: "Steam" },
      { extension: "steam", id: "mahjong-table", placement: "extension_page", title: "Mahjong Table", fallback_ui: "steam-legacy" },
    ];
    await renderPage("steam", "mahjong-table");
    expect(backButton()).not.toBeNull();
    await act(async () => backButton()!.click());
    expect(backSpy).not.toHaveBeenCalled();
    expect(location.pathname).toBe("/extension/steam/steam-legacy");

    // 2. Direct load on subpage without fallback_ui (or fallback_ui === ui): falls back to extension's primary nav_page
    history.replaceState(null, "", "/extension/steam/mahjong-table");
    state.places = [
      { extension: "steam", id: "steam", placement: "nav_page", title: "Steam" },
      { extension: "steam", id: "mahjong-table", placement: "extension_page", title: "Mahjong Table", fallback_ui: "mahjong-table" },
    ];
    await renderPage("steam", "mahjong-table");
    expect(backButton()).not.toBeNull();
    await act(async () => backButton()!.click());
    expect(backSpy).not.toHaveBeenCalled();
    expect(location.pathname).toBe("/extension/steam/steam");

    // 3. Direct load on extension_page with no fallback_ui and no nav_page: falls back to main chat (/)
    history.replaceState(null, "", "/extension/standalone-ext/tool");
    state.places = [
      { extension: "standalone-ext", id: "tool", placement: "extension_page", title: "Standalone Tool" },
    ];
    await renderPage("standalone-ext", "tool");
    expect(backButton()).not.toBeNull();
    await act(async () => backButton()!.click());
    expect(backSpy).not.toHaveBeenCalled();
    expect(location.pathname).toBe("/");
  });

  it("shows the back button for a non-nav_page subpage that has a sibling nav_page", async () => {
    history.replaceState(null, "", "/extension/steam/unlisted-subpage");
    state.places = [
      { extension: "steam", id: "steam", placement: "nav_page", title: "Steam" },
    ];
    await renderPage("steam", "unlisted-subpage");
    expect(backButton()).not.toBeNull();
    await act(async () => backButton()!.click());
    expect(location.pathname).toBe("/extension/steam/steam");
  });
});
