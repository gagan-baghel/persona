// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const media = vi.hoisted(() => ({ narrow: true, standalone: false }));
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("../lib/viewport", async (original) => ({
  ...(await original<typeof import("../lib/viewport")>()),
  useMedia: (query: string) => query === "(display-mode: standalone)" ? media.standalone : media.narrow,
}));
import { t } from "../i18n";
import { AssistantSwitcherMenu } from "./AssistantSwitcherMenu";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
let shown: Element | null;
let webkitShown: Element | null;
const enter = vi.fn();
const exit = vi.fn();
const webkitEnter = vi.fn();
const webkitExit = vi.fn();
const set = (object: object, key: string, value: unknown) => Object.defineProperty(object, key, { configurable: true, value, writable: true });
const render = () => act(() => root.render(<AssistantSwitcherMenu mode="sidebar" anchor={host} onClose={() => {}} hasAssistant={false} roster={null} current="" badges={{}} now={0} onSwitch={() => {}} onShowCode={() => {}} onNewAssistant={() => {}} otherHubs={[]} onDisconnect={() => {}} />));
const row = (label: string) => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((item) => item.textContent?.includes(label));

beforeEach(() => {
  media.narrow = true;
  media.standalone = false;
  shown = null;
  webkitShown = null;
  enter.mockReset().mockResolvedValue(undefined);
  exit.mockReset().mockResolvedValue(undefined);
  webkitEnter.mockReset().mockResolvedValue(undefined);
  webkitExit.mockReset().mockResolvedValue(undefined);
  set(document, "fullscreenEnabled", true);
  Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => shown });
  Object.defineProperty(document, "webkitFullscreenElement", { configurable: true, get: () => webkitShown });
  set(document, "exitFullscreen", exit);
  set(document.documentElement, "requestFullscreen", enter);
  set(navigator, "standalone", false);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  for (const key of ["fullscreenEnabled", "fullscreenElement", "webkitFullscreenElement", "exitFullscreen", "webkitExitFullscreen", "webkitFullscreenEnabled"]) Reflect.deleteProperty(document, key);
  for (const key of ["requestFullscreen", "webkitRequestFullscreen"]) Reflect.deleteProperty(document.documentElement, key);
  Reflect.deleteProperty(navigator, "standalone");
});

describe("narrow sidebar fullscreen menu", () => {
  it("enters and exits fullscreen and follows external fullscreen changes", () => {
    render();
    act(() => row(t("sidebar.enter_fullscreen"))!.click());
    expect(enter).toHaveBeenCalledOnce();
    shown = document.documentElement;
    act(() => document.dispatchEvent(new Event("fullscreenchange")));
    act(() => row(t("sidebar.exit_fullscreen"))!.click());
    expect(exit).toHaveBeenCalledOnce();
    shown = null;
    act(() => document.dispatchEvent(new Event("fullscreenchange")));
    expect(row(t("sidebar.enter_fullscreen"))).toBeDefined();
  });

  it("uses WebKit methods and follows WebKit changes", () => {
    Reflect.deleteProperty(document.documentElement, "requestFullscreen");
    set(document.documentElement, "webkitRequestFullscreen", webkitEnter);
    set(document, "webkitExitFullscreen", webkitExit);
    render();
    act(() => row(t("sidebar.enter_fullscreen"))!.click());
    expect(webkitEnter).toHaveBeenCalledOnce();
    webkitShown = document.documentElement;
    act(() => document.dispatchEvent(new Event("webkitfullscreenchange")));
    act(() => row(t("sidebar.exit_fullscreen"))!.click());
    expect(webkitExit).toHaveBeenCalledOnce();
  });

  it("hides the item on wide screens, in installed apps, or when unsupported", () => {
    media.narrow = false;
    render();
    expect(row(t("sidebar.enter_fullscreen"))).toBeUndefined();
    media.narrow = true;
    media.standalone = true;
    render();
    expect(row(t("sidebar.enter_fullscreen"))).toBeUndefined();
    media.standalone = false;
    set(navigator, "standalone", true);
    render();
    expect(row(t("sidebar.enter_fullscreen"))).toBeUndefined();
    set(navigator, "standalone", false);
    set(document, "fullscreenEnabled", false);
    render();
    expect(row(t("sidebar.enter_fullscreen"))).toBeUndefined();
    Reflect.deleteProperty(document.documentElement, "requestFullscreen");
    render();
    expect(row(t("sidebar.enter_fullscreen"))).toBeUndefined();
  });

  it("handles a denied request without claiming fullscreen", async () => {
    enter.mockRejectedValue(new Error("denied"));
    render();
    await act(async () => { row(t("sidebar.enter_fullscreen"))!.click(); await Promise.resolve(); });
    expect(row(t("sidebar.enter_fullscreen"))).toBeDefined();
  });
});
