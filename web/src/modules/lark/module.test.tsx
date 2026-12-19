// @vitest-environment jsdom
// The optional lark module and first-class Messages surface:
// - First-class Messages (`/messages` + sidebar entry right after Inbox) is controlled solely by Settings › Messages
//   (`messages.home`), completely independent of `module.lark` or any specific connector extension.
// - The optional `lark` module only owns the shortcut row in Settings › Connectors › Lark pointing to Settings › Messages,
//   and follows `module.lark` / Optional features cleanly without affecting `/messages`.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { connectModuleHub, MODULES_FEATURE, registerModule, resetModulesForTest, type ModuleDescriptor } from "../../core/module-host";
import { SettingsRows } from "../../core/SettingsRows";
import { forgetModuleSwitches, setModuleSwitchedOff } from "../../core/module-switch";
import { t } from "../../i18n";
import { setSidebarCollapsed } from "../../lib/layout";
import { setMessagesHome } from "../../lib/messages-home";
import { href, parse } from "../../lib/router";
import { getState, reset, subscribe } from "../../lib/store";
import { Sidebar } from "../../views/shell/navigation/Sidebar";
import { IntegrationDetail } from "../../test/legacy-integration-detail";
import { lark } from "./module";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const chunk = vi.fn();
const catalog = vi.fn();
function counted(over: Partial<ModuleDescriptor> = {}): ModuleDescriptor {
  const locales = Object.fromEntries(Object.entries(lark.locales!).map(([lang, load]) => [lang, () => (catalog(lang), load())]));
  return { ...lark, locales, load: () => (chunk(), lark.load()), ...over };
}
const setState = (patch: Partial<ReturnType<typeof getState>>) => Object.assign(getState(), patch);

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const links = () => [...host.querySelectorAll<HTMLAnchorElement>("a")].map((a) => a.textContent?.trim() ?? "");
// the pages under More, in their order (the sidebar's page list, SidebarPageList)
const moreLinks = () => [...host.querySelectorAll<HTMLAnchorElement>('[data-page-group="more"] a')].map((a) => a.textContent?.trim() ?? "");
const sidebar = async () => {
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};
const MESSAGES = () => t("sidebar.nav_messages");

beforeEach(() => {
  connectModuleHub(getState, subscribe);
  localStorage.clear();
  localStorage.setItem("fold:pages:more", "0"); // More open: a page that waits under it is drawn
  forgetModuleSwitches();
  resetModulesForTest();
  chunk.mockClear();
  catalog.mockClear();
  setSidebarCollapsed(false);
  vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(new Response("{}", { headers: { "Content-Type": "application/json" } }))));
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetModulesForTest();
  localStorage.clear();
  forgetModuleSwitches();
  vi.unstubAllGlobals();
});

describe("first-class Messages and the optional lark module", () => {
  it("shows Messages first under More (it follows Inbox in the pages' order) when enabled in Settings › Messages, independent of module.lark", async () => {
    registerModule(counted());
    await sidebar();
    expect(links()).not.toContain(MESSAGES());
    act(() => setMessagesHome(true));
    await flush();
    const pages = links();
    expect(pages).toContain(MESSAGES());
    expect(moreLinks()[0]).toBe(MESSAGES());
    expect(host.querySelector('a[href="/messages"]')).not.toBeNull();
    // Stays visible even when the hub publishes module flags without module.lark and without lark feature
    setState({ features: [MODULES_FEATURE, "starred_messages"], loaded: true });
    await sidebar();
    expect(links()).toContain(MESSAGES());
    expect(parse("/messages")).toEqual({ name: "messages", path: [] });
    expect(parse("/messages/source/community_dm/c1")).toEqual({ name: "messages", path: ["source", "community_dm", "c1"] });
    expect(href({ name: "messages", path: ["source", "community_dm", "c1"] })).toBe("/messages/source/community_dm/c1");
    act(() => setMessagesHome(false));
    await flush();
    expect(links()).not.toContain(MESSAGES());
    expect(chunk).not.toHaveBeenCalled();
    expect(catalog).not.toHaveBeenCalled();
  });

  it("draws one shortcut in the unified Lark gateway's display card when enabled", async () => {
    registerModule(counted());
    await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id: "lark", manager: "assistant" }} />));
    await vi.waitFor(async () => {
      await flush();
      const row = t("lark-homeswitch.moved_label");
      expect(host.querySelector('[data-settings-group="lark-display"]')?.textContent).toContain(row);
      expect(host.textContent?.split(row)).toHaveLength(2);
    }, { timeout: 10_000 });
    expect(catalog).toHaveBeenCalledTimes(1);
    expect(chunk).toHaveBeenCalledTimes(1);
  });

  it("hides only the Lark connector shortcut when switched off, while first-class Messages remains available", async () => {
    setModuleSwitchedOff("lark", true);
    setMessagesHome(true);
    registerModule(counted());
    await sidebar();
    expect(links()).toContain(MESSAGES());
    expect(parse("/messages")).toEqual({ name: "messages", path: [] });
    act(() => root.render(<SettingsRows place="connectors.lark" />));
    await flush();
    expect(host.textContent).toBe("");
    expect(chunk).not.toHaveBeenCalled();
    expect(catalog).not.toHaveBeenCalled();
  });

  it("gates the Lark connector shortcut on hub flag module.lark without gating /messages", async () => {
    setMessagesHome(true);
    registerModule(counted());
    expect(lark.feature).toBe("module.lark");
    setState({ features: [MODULES_FEATURE], loaded: true });
    await sidebar();
    expect(links()).toContain(MESSAGES());
    expect(parse("/messages")).toEqual({ name: "messages", path: [] });
    act(() => root.render(<SettingsRows place="connectors.lark" />));
    await flush();
    expect(host.textContent).toBe("");
    setState({ features: [MODULES_FEATURE, "module.lark"], loaded: true });
    act(() => root.render(<SettingsRows place="connectors.lark" />));
    await vi.waitFor(async () => {
      await flush();
      expect(host.textContent).toContain(t("lark-homeswitch.moved_label"));
    }, { timeout: 10_000 });
  });
});
