// @vitest-environment jsdom
// An extension's side panel page (placement side_panel): the extension's own page offers it, the panel draws it with
// the declarative View renderer like a nav_page, and its pushes stay in the panel (never the browser's history).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { closePanel, getPanel } from "../../lib/panel";
import type { UIPlace } from "../../lib/extension-ui-slots";

const state = vi.hoisted(() => ({
  places: [] as UIPlace[],
  drawn: [] as Record<string, unknown>[],
}));

vi.mock("../../lib/extension-slots", () => ({
  useExtensionPlaceLookup: () => (extension: string, id: string) =>
    state.places.find((p) => p.extension === extension && p.id === id),
  useExtensionSlot: (slot: string) => state.places.filter((p) => p.placement === slot),
}));

vi.mock("../settings/ExtensionView", () => ({
  ExtensionUI: (props: Record<string, unknown>) => {
    state.drawn.push(props);
    return <p data-drawn>{String(props.extension)}/{String(props.ui)}</p>;
  },
}));

import { ExtensionNavPage } from "./ExtensionSlots";
import { ExtensionSidePanel } from "./ExtensionSidePanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const shelf: UIPlace = { extension: "bookshelf", extension_name: "Bookshelf", id: "shelf", placement: "nav_page", title: "Books", icon: "doc" };
const reader: UIPlace = { extension: "bookshelf", extension_name: "Bookshelf", id: "reader", placement: "side_panel", title: "Reading", size: "full" };

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(async () => {
  await initI18n("en");
  state.places = [];
  state.drawn = [];
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => closePanel());
  act(() => root.unmount());
  host.remove();
});

const settle = () => act(async () => { await Promise.resolve(); });
const button = (label: string) => host.querySelector<HTMLButtonElement>(`header button[aria-label="${label}"]`);

describe("the extension's page", () => {
  it("opens its side panel page beside the page, and closes it again", async () => {
    state.places = [shelf, reader];
    await act(async () => root.render(<ExtensionNavPage extension="bookshelf" ui="shelf" onToggleSidebar={() => {}} />));
    await settle();
    const open = button(t("extensions-extensionslots.side_panel_open"));
    expect(open).not.toBeNull();
    await act(async () => open!.click());
    expect(getPanel()).toEqual({ kind: "extension", extension: "bookshelf", ui: "reader" });
    const close = button(t("extensions-extensionslots.side_panel_close"));
    expect(close?.getAttribute("aria-pressed")).toBe("true");
    await act(async () => close!.click());
    expect(getPanel()).toBeNull();
  });

  it("offers nothing when the extension has no side panel page", async () => {
    state.places = [shelf, { ...reader, extension: "other" }];
    await act(async () => root.render(<ExtensionNavPage extension="bookshelf" ui="shelf" onToggleSidebar={() => {}} />));
    await settle();
    expect(button(t("extensions-extensionslots.side_panel_open"))).toBeNull();
  });
});

describe("the side panel", () => {
  it("draws the page with the nav_page's renderer, remembered, its pushes kept off the browser's history", async () => {
    state.places = [shelf, reader];
    await act(async () => root.render(<ExtensionSidePanel panel={{ kind: "extension", extension: "bookshelf", ui: "reader" }} onClose={() => {}} />));
    await settle();
    expect(host.querySelector("[data-header-title]")?.textContent).toBe("ReadingBookshelf");
    expect(host.querySelector("[data-drawn]")?.textContent).toBe("bookshelf/reader");
    expect(state.drawn.at(-1)).toMatchObject({ extension: "bookshelf", ui: "reader", bare: true, remember: true, history: false });
  });

  it("closes with ×", async () => {
    state.places = [reader];
    const onClose = vi.fn();
    await act(async () => root.render(<ExtensionSidePanel panel={{ kind: "extension", extension: "bookshelf", ui: "reader" }} onClose={onClose} />));
    await settle();
    await act(async () => button(t("sidepanel.close"))!.click());
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
