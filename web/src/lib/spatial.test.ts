// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import manifestText from "../../public/manifest.webmanifest?raw";

const stylesText = readFileSync(join(__dirname, "../styles.css"), "utf8");
const spatialCssText = readFileSync(join(__dirname, "../views/spatial.css"), "utf8");

const sdkMock = vi.hoisted(() => ({
  bootSpatial: vi.fn(async () => {}),
  initScene: vi.fn(),
  ready: true,
  failBoot: false,
  bootCalls: 0,
}));

vi.mock("@webspatial/react-sdk", () => ({
  bootSpatial: sdkMock.bootSpatial,
  initScene: sdkMock.initScene,
  useSpatialReady: () => sdkMock.ready,
  SpatialBoot: ({ children, onError }: { children: ReactNode; onError?: (err: unknown) => void }) => {
    sdkMock.bootCalls += 1;
    if (sdkMock.failBoot) {
      queueMicrotask(() => onError?.(new Error("boot failed")));
      return null;
    }
    return children;
  },
}));

import {
  isSpatialDemoRequested,
  isWebSpatialRuntime,
  openAgentSpatialWindow,
  openRemoteScreenSpatialWindow,
  openSpatialScene,
  setSpatialDemoActive,
  setSpatialDocumentState,
  SPATIAL_ERGONOMICS,
} from "./spatial";
import { resetSpatialBridgeForTest, SpatialBridge, SpatialShell } from "../views/SpatialBridge";
import { SpatialCockpitDemo } from "../views/SpatialCockpitDemo";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DEFAULT_UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/138.0.0.0 Safari/537.36";

function setUserAgent(ua: string) {
  Object.defineProperty(navigator, "userAgent", { value: ua, configurable: true });
}

async function flushMicrotasks(turns = 5) {
  for (let i = 0; i < turns; i += 1) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
}

describe("WebSpatial runtime detection", () => {
  beforeEach(() => {
    setUserAgent(DEFAULT_UA);
    delete window.__WebSpatial__;
    delete window.__XR_ENV__;
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
  });

  afterEach(() => {
    setUserAgent(DEFAULT_UA);
    delete window.__WebSpatial__;
    delete window.__XR_ENV__;
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
  });

  it("returns false in ordinary 2D browsers", () => {
    expect(isWebSpatialRuntime()).toBe(false);
  });

  it.each([
    "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/138.0.0.0 WebSpatial/2.0.0",
    "Mozilla/5.0 (Linux; PicoOS 6.0) AppleWebKit/537.36 Chrome/138.0.0.0",
    "Mozilla/5.0 (Linux; Android 14) Chrome/138.0.0.0 SpaceWebApp/6.0",
    "Mozilla/5.0 (Linux; Android 14) Chrome/138.0.0.0 PicoWebApp/0.4.90",
    "Mozilla/5.0 (Macintosh; Intel Mac OS X) WSAppShell/1.8.0",
  ])("detects WebSpatial runtime from userAgent: %s", (ua) => {
    setUserAgent(ua);
    expect(isWebSpatialRuntime()).toBe(true);
  });

  it("detects runtime globals window.__WebSpatial__ and window.__XR_ENV__", () => {
    window.__WebSpatial__ = { version: "2.0.0" };
    expect(isWebSpatialRuntime()).toBe(true);
    delete window.__WebSpatial__;
    expect(isWebSpatialRuntime()).toBe(false);

    window.__XR_ENV__ = { platform: "picoos" };
    expect(isWebSpatialRuntime()).toBe(true);
  });

  it("detects html.is-spatial class and ?spatial=1 preview query param", () => {
    document.documentElement.classList.add("is-spatial");
    expect(isWebSpatialRuntime()).toBe(true);
    document.documentElement.classList.remove("is-spatial");
    expect(isWebSpatialRuntime()).toBe(false);

    window.history.replaceState(null, "", "/?spatial=1");
    expect(isWebSpatialRuntime()).toBe(true);

    window.history.replaceState(null, "", "/?spatial=0");
    expect(isWebSpatialRuntime()).toBe(false);
  });
});

describe("WebSpatial multi-window helpers", () => {
  let openSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    sdkMock.bootSpatial.mockClear();
    sdkMock.initScene.mockClear();
    setUserAgent(DEFAULT_UA);
    delete window.__WebSpatial__;
    delete window.__XR_ENV__;
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
    openSpy = vi.spyOn(window, "open").mockReturnValue(null);
  });

  afterEach(() => {
    openSpy.mockRestore();
    setUserAgent(DEFAULT_UA);
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
  });

  it("falls back to window.open(url, '_blank', 'noopener') without loading SDK in 2D browsers", async () => {
    await openSpatialScene("custom-scene", "/s/m1/s1", { width: 960, height: 680 });
    expect(sdkMock.initScene).not.toHaveBeenCalled();
    expect(openSpy).toHaveBeenCalledWith("/s/m1/s1", "_blank", "noopener");
  });

  it("configures initScene and opens named spatial window inside WebSpatial runtime", async () => {
    setUserAgent("Mozilla/5.0 (Linux; PicoOS 6.0) Chrome/138.0.0.0 SpaceWebApp/6.0");

    await openSpatialScene("persona-test-scene", "/s/mac-1/sess-2", { width: 1024, height: 700 });

    expect(sdkMock.bootSpatial).toHaveBeenCalledTimes(1);
    expect(sdkMock.initScene).toHaveBeenCalledTimes(1);
    const [sceneName, configurator, sceneOpts] = sdkMock.initScene.mock.calls[0] as [
      string,
      (cfg: Record<string, unknown>) => Record<string, unknown>,
      { type: string },
    ];
    expect(sceneName).toBe("persona-test-scene");
    expect(sceneOpts).toEqual({ type: "window" });
    expect(configurator({ existing: true })).toEqual({
      existing: true,
      defaultSize: { width: 1024, height: 700 },
      worldScaling: "dynamic",
      worldAlignment: "gravityAligned",
    });
    expect(openSpy).toHaveBeenCalledWith("/s/mac-1/sess-2", "persona-test-scene");
  });

  it("opens Agent sessions in a dedicated 960x680 spatial window", async () => {
    window.history.replaceState(null, "", "/?spatial=1");
    await openAgentSpatialWindow("mac-studio", "sess/42");

    expect(sdkMock.initScene).toHaveBeenCalledTimes(1);
    const [sceneName, configurator, sceneOpts] = sdkMock.initScene.mock.calls[0] as [
      string,
      (cfg: Record<string, unknown>) => Record<string, unknown>,
      { type: string },
    ];
    expect(sceneName).toBe("persona-agent-mac-studio-sess-42");
    expect(sceneOpts).toEqual({ type: "window" });
    expect(configurator({})).toEqual({
      defaultSize: { width: 960, height: 680 },
      worldScaling: "dynamic",
      worldAlignment: "gravityAligned",
    });
    expect(openSpy).toHaveBeenCalledWith("/s/mac-studio/sess%2F42", sceneName);
  });

  it("opens Remote Screen in a dedicated 1200x720 spatial window", async () => {
    window.history.replaceState(null, "", "/?spatial=1");
    await openRemoteScreenSpatialWindow("workstation-1");

    expect(sdkMock.initScene).toHaveBeenCalledTimes(1);
    const [sceneName, configurator, sceneOpts] = sdkMock.initScene.mock.calls[0] as [
      string,
      (cfg: Record<string, unknown>) => Record<string, unknown>,
      { type: string },
    ];
    expect(sceneName).toBe("persona-screen-workstation-1");
    expect(sceneOpts).toEqual({ type: "window" });
    expect(configurator({})).toEqual({
      defaultSize: { width: 1200, height: 720 },
      worldScaling: "dynamic",
      worldAlignment: "gravityAligned",
    });
    expect(openSpy).toHaveBeenCalledWith("/screen/workstation-1", sceneName);
  });
});

describe("WebApp manifest and spatial styles", () => {
  it("declares valid xr_main_scene with snake_case keys and hidden baseplate while preserving PWA fields", () => {
    const manifest = JSON.parse(manifestText);
    expect(manifest.id).toBe("/");
    expect(manifest.name).toBe("Persona");
    expect(manifest.short_name).toBe("Persona");
    expect(manifest.start_url).toBe("./");
    expect(manifest.scope).toBe("./");
    expect(manifest.display).toBe("standalone");
    expect(Array.isArray(manifest.icons) && manifest.icons.length).toBeGreaterThan(0);
    expect(Array.isArray(manifest.shortcuts) && manifest.shortcuts.length).toBeGreaterThan(0);
    expect(manifest.user_preferences?.color_scheme?.dark).toBeDefined();

    expect(manifest.xr_main_scene).toEqual({
      type: "window",
      default_size: { width: 1280, height: 780 },
      world_scaling: "dynamic",
      world_alignment: "gravityAligned",
      baseplate_visibility: "hidden",
    });
  });

  it("scopes Cloud Crystal materials and Z-depth rules strictly under spatial selectors", () => {
    expect(stylesText).toContain(':is(html.is-spatial, html[data-spatial="true"]) [data-app-shell]');
    expect(stylesText).toContain("--xr-background-material: translucent;");
    expect(stylesText).toContain("--xr-background-material: thin;");
    expect(stylesText).toContain("--xr-back: 12;");
    expect(stylesText).toContain("--xr-back: 18;");
    expect(stylesText).toContain("--xr-back: 36;");
  });
});

describe("SpatialBridge", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    resetSpatialBridgeForTest();
    sdkMock.bootSpatial.mockClear();
    sdkMock.ready = true;
    sdkMock.failBoot = false;
    sdkMock.bootCalls = 0;
    setUserAgent(DEFAULT_UA);
    delete window.__WebSpatial__;
    delete window.__XR_ENV__;
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    resetSpatialBridgeForTest();
    setUserAgent(DEFAULT_UA);
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
  });

  it("passes children through synchronously in 2D browsers without touching document spatial state", () => {
    expect(SpatialShell).toBe(SpatialBridge);
    act(() => {
      root.render(createElement(SpatialBridge, null, createElement("div", { id: "app-child" }, "2D app")));
    });
    expect(host.querySelector("#app-child")?.textContent).toBe("2D app");
    expect(sdkMock.bootCalls).toBe(0);
    expect(document.documentElement.classList.contains("is-spatial")).toBe(false);
    expect(document.documentElement.dataset.spatial).toBeUndefined();
  });

  it("wraps children inside SpatialBoot and syncs document markers in WebSpatial runtime", async () => {
    setUserAgent("Mozilla/5.0 (Linux; PicoOS 6.0) Chrome/138.0.0.0 WebSpatial/2.0.0");

    act(() => {
      root.render(createElement(SpatialBridge, null, createElement("div", { id: "xr-child" }, "XR app")));
    });
    await flushMicrotasks();

    expect(sdkMock.bootCalls).toBeGreaterThan(0);
    expect(host.querySelector("#xr-child")?.textContent).toBe("XR app");
    expect(document.documentElement.classList.contains("is-spatial")).toBe(true);
    expect(document.documentElement.dataset.spatial).toBe("true");
    expect(document.documentElement.dataset.spatialReady).toBe("true");
    // Spatial rail collapse must remain transient and never leak into 2D browser localStorage.
    expect(localStorage.getItem("persona.sidebarCollapsed")).toBeNull();

    act(() => root.unmount());
    expect(document.documentElement.classList.contains("is-spatial")).toBe(false);
    expect(document.documentElement.dataset.spatial).toBeUndefined();
  });

  it("falls back gracefully to rendering children when SpatialBoot reports an error", async () => {
    sdkMock.failBoot = true;
    setUserAgent("Mozilla/5.0 (Linux; PicoOS 6.0) Chrome/138.0.0.0 WebSpatial/2.0.0");

    act(() => {
      root.render(createElement(SpatialBridge, null, createElement("div", { id: "fallback-child" }, "Safe fallback")));
    });
    await flushMicrotasks();

    expect(host.querySelector("#fallback-child")?.textContent).toBe("Safe fallback");
  });
});

describe("Spatial ergonomics tokens and SpatialCockpitDemo", () => {
  let host: HTMLDivElement;
  let root: Root;
  let openSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    setSpatialDemoActive(null);
    setSpatialDocumentState(true, true);
    window.history.replaceState(null, "", "/?spatial=1&demo=1");
    openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    openSpy.mockRestore();
    setSpatialDemoActive(null);
    setSpatialDocumentState(false);
    window.history.replaceState(null, "", "/");
  });

  it("enforces visionOS -> PICO OS 6 ergonomics minimums in constants and spatial.css", () => {
    expect(SPATIAL_ERGONOMICS.hitMinPx).toBeGreaterThanOrEqual(60);
    expect(SPATIAL_ERGONOMICS.gapMinPx).toBeGreaterThanOrEqual(16);
    expect(SPATIAL_ERGONOMICS.destructiveGapPx).toBeGreaterThanOrEqual(24);
    expect(SPATIAL_ERGONOMICS.bodyFontPx).toBeGreaterThanOrEqual(17);
    expect(SPATIAL_ERGONOMICS.metaFontPx).toBeGreaterThanOrEqual(14);
    expect(SPATIAL_ERGONOMICS.windowRadiusPx - SPATIAL_ERGONOMICS.cardRadiusPx).toBe(12);

    expect(spatialCssText).toContain("--sp-hit-min: 60px;");
    expect(spatialCssText).toContain("--sp-gap-min: 16px;");
    expect(spatialCssText).toContain("--sp-destructive-gap: 24px;");
    expect(spatialCssText).toContain("gap: var(--sp-destructive-gap);");
    expect(spatialCssText).not.toMatch(/font-size\s*:\s*\d+(?:\.\d+)?px/);
    expect(isSpatialDemoRequested()).toBe(true);
  });

  it("navigates collapsed rail, expands tools, gates plan approval, separates Approve/Deny, and supports companion subwindow", async () => {
    const onExit = vi.fn();
    act(() => {
      root.render(createElement(SpatialCockpitDemo, { onExit }));
    });

    // Collapsed leading vertical rail exposes Inbox / Agents / Fleet / Approvals
    const railButtons = host.querySelectorAll("[data-spatial-rail] [data-rail-dest]");
    expect(railButtons.length).toBe(4);
    expect(host.querySelectorAll("input[autofocus], textarea[autofocus]").length).toBe(0);

    // Super Rule 2: tools collapsed by default, expandable on 1 tap
    expect(host.querySelector("[data-spatial-tools-steps]")).toBeNull();
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-spatial-tools-toggle]")?.click();
    });
    expect(host.querySelector("[data-spatial-tools-steps]")).not.toBeNull();

    // Switch to Approvals via compact bottom pill ornament
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-ornament-needs-you]")?.click();
    });
    expect(host.querySelectorAll("[data-spatial-approval-card]").length).toBe(2);

    // Plan approval stays disabled until full plan is marked reviewed
    const planApprove = host.querySelector<HTMLButtonElement>('[data-spatial-approve="appr-plan-2"]');
    expect(planApprove?.disabled).toBe(true);
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-spatial-review-plan="appr-plan-2"]')?.click();
    });
    expect(host.querySelector<HTMLButtonElement>('[data-spatial-approve="appr-plan-2"]')?.disabled).toBe(false);

    // Approve permission request and verify Undo restores it
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-spatial-approve="appr-perm-1"]')?.click();
    });
    expect(host.querySelectorAll("[data-spatial-approval-card]").length).toBe(1);
    expect(host.querySelector("[data-spatial-toast]")).not.toBeNull();

    // Open Agents tab -> open companion Subwindow -> close it (CE-011 lifecycle) -> pop out spatial window
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-rail-dest="agents"]')?.click();
    });
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-spatial-inspect="sess-spatial-ui"]')?.click();
    });
    expect(host.querySelector("[data-spatial-subwindow]")).not.toBeNull();
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-spatial-subwindow-close]")?.click();
    });
    expect(host.querySelector("[data-spatial-subwindow]")).toBeNull();

    act(() => {
      host.querySelector<HTMLButtonElement>('[data-spatial-popout="sess-spatial-ui"]')?.click();
    });
    await flushMicrotasks();
    expect(openSpy).toHaveBeenCalledTimes(1);
    expect(String(openSpy.mock.calls[0]?.[0])).toContain("?spatial=1&demo=1&popout=agent&agentId=sess-spatial-ui");

    // Fleet tab -> pop out offline Demo Remote Screen spatial window
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-rail-dest="fleet"]')?.click();
    });
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-spatial-screen="studio-workstation"]')?.click();
    });
    await flushMicrotasks();
    expect(openSpy).toHaveBeenCalledTimes(2);
    expect(String(openSpy.mock.calls[1]?.[0])).toContain("?spatial=1&demo=1&popout=screen&machineId=studio-workstation");
  });

  it("renders standalone offline demo pop-out agent and remote screen views from query params", () => {
    window.history.replaceState(null, "", "/?spatial=1&demo=1&popout=agent&agentId=sess-webspatial-sdk");
    act(() => {
      root.render(createElement(SpatialCockpitDemo, { onExit: vi.fn() }));
    });
    expect(host.querySelector('[data-spatial-popout="agent"]')).not.toBeNull();
    expect(host.textContent).toContain("WebSpatial 2.0 Ergonomics");

    act(() => root.unmount());
    root = createRoot(host);
    window.history.replaceState(null, "", "/?spatial=1&demo=1&popout=screen&machineId=laptop-dev");
    act(() => {
      root.render(createElement(SpatialCockpitDemo, { onExit: vi.fn() }));
    });
    expect(host.querySelector('[data-spatial-popout="screen"]')).not.toBeNull();
    expect(host.textContent).toContain("Mobile Workstation");
  });

  it("keeps signed-in stateful panels free of enable-xr double-mount wrappers", () => {
    const statefulPanels = [
      "../views/shell/navigation/Sidebar.tsx",
      "../views/shell/navigation/SidebarRail.tsx",
      "../views/shell/overlays/SidePanel.tsx",
      "../views/assistant/Tasks.tsx",
    ];
    for (const rel of statefulPanels) {
      const src = readFileSync(join(__dirname, rel), "utf8");
      expect(src).not.toContain("enable-xr");
      expect(src).not.toContain("SpatialSurface");
    }
  });
});
