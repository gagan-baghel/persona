// @vitest-environment jsdom
// Object slots and extension views use the owning manager for reads, actions and pushes.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { loadPages } from "../../lib/lazy-page";

const hub = vi.hoisted(() => ({ listeners: new Map<string, ((m: Record<string, unknown>) => void)[]>() }));
const STATE = vi.hoisted(() => ({
  features: ["extension_ui_slots", "extensions"], conn: "online", version: "1", machines: [
    { id: "work-mac", name: "Work Mac", online: true, manager: "m-1" },
    { id: "other-mac", name: "Other Mac", online: true, manager: "m-1" },
  ],
}));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    getState: () => ({ ...real.getState(), ...STATE }),
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), ...STATE } as ReturnType<typeof real.getState>),
    onHubEvent: (type: string, l: (m: Record<string, unknown>) => void) => {
      hub.listeners.set(type, [...(hub.listeners.get(type) ?? []), l]);
      return () => {};
    },
  };
});

import { useExtensionSlot } from "../../lib/extension-slots";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getWorkspaceBoardSetting } from "../../lib/workspace-board-setting";
import { InboxExtensionBody } from "../inbox/InboxExtensionBody";
import { ExtensionUI } from "../settings/ExtensionView";
import { MachineExtensionSections } from "./ExtensionPlaces";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const emit = (type: string, msg: Record<string, unknown>) => hub.listeners.get(type)?.forEach((l) => l({ type, ...msg }));
const calls: { url: string; header: string | null; action?: string }[] = [];
const place = (extension: string, id: string, placement: string, badge?: string) => ({ extension, id, placement, title: `${extension} ${id}`, ...(badge ? { badge: { text: badge } } : {}) });
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  calls.length = 0;
  Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const header = new Headers(init?.headers).get("X-Persona-Manager");
    const request = init?.body ? JSON.parse(String(init.body)) : {};
    const { action } = request;
    calls.push({ url, header, action });
    if (url.includes("/work-ext/-/ui/mac") && request.context?.machine === "other-mac") {
      return { ok: false, status: 404, text: async () => JSON.stringify({ code: "unsupported", error: "No section for this machine" }), headers: new Headers() };
    }
    let body: unknown = {};
    if (url.includes("/-/ui") && !url.includes("/-/ui/")) {
      // each manager's own places
      body = { ui: header === "m-1" ? [place("work-ext", "item", "inbox_item"), place("work-ext", "mac", "machine_section")] : [place("home-ext", "nav", "nav_page", "2")] };
    } else if (action) body = { toast: "Saved" };
    else if (url.includes("/-/ui/")) body = { view: { sections: [{ items: [{ type: "button", title: "Save", action: { id: "save" } }] }] } };
    else if (url.includes("/workspace-board/settings")) body = { enabled: true, can_write: true };
    return { ok: true, status: 200, text: async () => JSON.stringify(body), headers: new Headers() };
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

function Slot({ placement, manager }: { placement: "inbox_item" | "nav_page"; manager?: string }) {
  const places = useExtensionSlot(placement, manager);
  return <p data-places>{places.map((p) => `${p.extension}/${p.id}:${p.badge?.text ?? 0}`).join(",")}</p>;
}

// the code views and the extension page are their own chunks (lib/lazy-page.ts, #1794): in before anything is drawn
beforeAll(() => loadPages(), 60_000);

describe("the extensions' places of each manager", () => {
  it("waits for the default manager and takes only its badges once known", async () => {
    resetManagerChoice();
    act(() => root.render(<Slot placement="nav_page" />));
    await flush();
    expect(host.textContent).toBe("");
    expect(calls).toHaveLength(0);
    // the real default (m-2, not the hub's own) pushes a badge before the roster is read: left for the read below
    act(() => emit("extension_ui", { extension: "home-ext", id: "nav", badge: { text: "5" }, manager: "m-2" }));
    expect(host.textContent).toBe("");
    act(() => setRosterDefault("m-2"));
    await flush();
    expect(calls.filter((c) => c.url.includes("/-/ui")).map((c) => c.header)).toEqual(["m-2"]);
    expect(host.textContent).toBe("home-ext/nav:2");
    // the default's now: taken; the hub's own assistant's (no manager) is not this one's
    act(() => emit("extension_ui", { extension: "home-ext", id: "nav", badge: { text: "7" }, manager: "m-2" }));
    expect(host.textContent).toBe("home-ext/nav:7");
    act(() => emit("extension_ui", { extension: "home-ext", id: "nav", badge: { text: "9" } }));
    expect(host.textContent).toBe("home-ext/nav:7");
  });

  it("asks another manager's places with its name", async () => {
    resetManagerChoice();
    setRosterDefault("assistant");
    act(() => root.render(<Slot placement="inbox_item" manager="m-1" />));
    await flush();
    expect(host.textContent).toBe("work-ext/item:0");
    expect(calls.filter((c) => c.url.includes("/-/ui")).some((c) => c.header === "m-1")).toBe(true);
  });

  it.each(["assistant", "m-1"])("draws and acts on an owned inbox item with default manager %s", async (defaultId) => {
    resetManagerChoice();
    setRosterDefault(defaultId);
    const item = { id: "github:1", manager: "m-1", source: "github", kind: "dm", account: "", account_name: "", title: "x", preview: "", count: 1, updated_at: "2026-11-01T00:00:00Z", tier: "action" };
    act(() => root.render(<InboxExtensionBody item={item} place={place("work-ext", "item", "inbox_item")} own={() => null} />));
    await flush();
    const drawn = calls.find((c) => c.url.includes("/work-ext/-/ui/item"))!;
    expect(drawn.header).toBe("m-1");
    act(() => setRosterDefault("m-2"));
    act(() => host.querySelector("button")!.click());
    await flush();
    expect(calls.find((c) => c.url.includes("/work-ext/-/ui/item") && c.action === "save")?.header).toBe("m-1");
  });

  it.each(["assistant", "m-1"])("lists and draws owned machine sections with default manager %s", async (defaultId) => {
    resetManagerChoice();
    setRosterDefault(defaultId);
    act(() => root.render(<MachineExtensionSections mid="work-mac" heading={(title) => <h3>{title}</h3>} />));
    await flush();
    expect(host.textContent).toContain("work-ext mac");
    expect(calls.find((c) => c.url.includes("/work-ext/-/ui/mac"))?.header).toBe("m-1");
  });

  it("hides an unsupported machine section and redraws it when switching to a supported machine", async () => {
    resetManagerChoice();
    setRosterDefault("assistant");
    const renderMachine = async (mid: string) => {
      act(() => root.render(<MachineExtensionSections mid={mid} heading={(title) => <h3>{title}</h3>} />));
      await flush();
    };
    await renderMachine("other-mac");
    expect(calls.some((c) => c.url.includes("/work-ext/-/ui/mac"))).toBe(true);
    expect(host.querySelector("[data-extension-section]")).toBeNull();
    await renderMachine("work-mac");
    expect(host.querySelector("[data-extension-section]")?.textContent).toContain("work-ext mac");
    await renderMachine("other-mac");
    expect(host.querySelector("[data-extension-section]")).toBeNull();
  });

  it("invalidates only the matching manager's view when both assistants draw the same extension and UI", async () => {
    resetManagerChoice();
    setRosterDefault("m-1");
    act(() => root.render(<>
      <ExtensionUI extension="work-ext" ui="main" manager="m-1" embedded />
      <ExtensionUI extension="work-ext" ui="main" manager="m-2" embedded />
    </>));
    await flush();
    const viewManagers = () => calls.filter((c) => c.url.includes("/work-ext/-/ui/main")).map((c) => c.header);
    expect(viewManagers()).toEqual(["m-1", "m-2"]);
    const invalidation = { extension: "work-ext", id: "main", invalidate: true };
    act(() => emit("extension_ui", { ...invalidation, manager: "m-2", id: "other" }));
    act(() => emit("extension_ui", invalidation)); // the built-in manager owns neither view
    await flush();
    expect(viewManagers()).toEqual(["m-1", "m-2"]);
    act(() => emit("extension_ui", { ...invalidation, manager: "m-2" }));
    await flush();
    expect(viewManagers()).toEqual(["m-1", "m-2", "m-2"]);
    act(() => emit("extension_ui", { extension: "work-ext", invalidate: true, manager: "m-1" }));
    await flush();
    expect(viewManagers()).toEqual(["m-1", "m-2", "m-2", "m-1"]);
  });
});

describe("the workflow board's switch", () => {
  it("is read again once the roster says which manager is the default; another manager's push is not it", async () => {
    resetManagerChoice();
    act(() => emit("workspace_board_settings", { enabled: false, manager: "m-2" }));
    expect(getWorkspaceBoardSetting().enabled).not.toBe(false);
    act(() => setRosterDefault("m-2"));
    await flush();
    expect(calls.some((c) => c.url.includes("/workspace-board/settings"))).toBe(true);
    expect(getWorkspaceBoardSetting().enabled).toBe(true);
    act(() => emit("workspace_board_settings", { enabled: false }));
    expect(getWorkspaceBoardSetting().enabled).toBe(true);
    act(() => emit("workspace_board_settings", { enabled: false, manager: "m-2" }));
    expect(getWorkspaceBoardSetting().enabled).toBe(false);
  });
});
