// WebSpatial 2.0 runtime detection and multi-window scene helpers for PICO Space Pro (PICO OS 6).
// Zero static SDK imports so ordinary 2D browsers pay no WebSpatial bundle or boot cost.
import { useSyncExternalStore } from "react";

const SPATIAL_UA = /\b(?:WebSpatial|WSAppShell|PicoOS|PicoWebApp|PicoBrowser|SpaceWebApp)\b/i;

function appBasePath(): string {
  if (typeof document === "undefined") return "";
  const href = document.querySelector("base")?.getAttribute("href");
  if (!href) return "";
  try {
    return new URL(href, "http://x").pathname.replace(/\/+$/, "");
  } catch {
    return "";
  }
}

export const SPATIAL_ERGONOMICS = {
  hitMinPx: 60,
  gapMinPx: 16,
  destructiveGapPx: 24,
  bodyFontPx: 17,
  metaFontPx: 14,
  windowRadiusPx: 28,
  cardRadiusPx: 16,
  controlRadiusPx: 14,
} as const;

export interface SpatialSceneOptions {
  width?: number;
  height?: number;
  type?: "window" | "volume";
  worldScaling?: "automatic" | "dynamic";
  worldAlignment?: "automatic" | "adaptive" | "gravityAligned";
}

const listeners = new Set<() => void>();

function notifySpatialListeners(): void {
  for (const listener of listeners) listener();
}

function subscribeSpatial(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function hasSpatialQueryParam(): boolean {
  try {
    return new URLSearchParams(window.location.search).get("spatial") === "1";
  } catch {
    return false;
  }
}

let spatialDemoOverride: boolean | null = null;

/** Reports whether the zero-backend Spatial Cockpit Demo is active (`?spatial=1&demo=1` or toggled in spatial mode). */
export function isSpatialDemoRequested(): boolean {
  if (!isWebSpatialRuntime()) return false;
  if (spatialDemoOverride !== null) return spatialDemoOverride;
  try {
    return new URLSearchParams(window.location.search).get("demo") === "1";
  } catch {
    return false;
  }
}

/** Switches the interactive Spatial Cockpit Demo on or off inside an active WebSpatial session. */
export function setSpatialDemoActive(active: boolean | null): void {
  spatialDemoOverride = active;
  notifySpatialListeners();
}

/** React hook synced with `isSpatialDemoRequested()` for lazy SpatialBridge demo routing. */
export function useSpatialDemo(): boolean {
  return useSyncExternalStore(subscribeSpatial, isSpatialDemoRequested, () => false);
}

/**
 * Detects whether the app runs inside a WebSpatial runtime (PICO OS 6 / VisionOS) or explicit `?spatial=1` preview.
 * Always returns false in SSR and ordinary 2D browsers.
 */
export function isWebSpatialRuntime(): boolean {
  if (typeof window === "undefined") return false;
  if (typeof navigator !== "undefined" && SPATIAL_UA.test(navigator.userAgent ?? "")) return true;
  if (window.__WebSpatial__ || window.__XR_ENV__) return true;
  if (typeof document !== "undefined") {
    const root = document.documentElement;
    if (root.classList.contains("is-spatial") || root.dataset.spatial === "true") return true;
  }
  return hasSpatialQueryParam();
}

/** React hook that reports whether WebSpatial presentation and multi-window actions are active. */
export function useSpatialActive(): boolean {
  return useSyncExternalStore(subscribeSpatial, isWebSpatialRuntime, () => false);
}

/** Syncs the document root's spatial markers (`html.is-spatial` and `data-spatial`) for CSS rules and hooks. */
export function setSpatialDocumentState(active: boolean, ready = false): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  if (active) {
    root.dataset.spatial = "true";
    root.classList.add("is-spatial");
    if (ready) root.dataset.spatialReady = "true";
    else delete root.dataset.spatialReady;
  } else {
    delete root.dataset.spatial;
    delete root.dataset.spatialReady;
    root.classList.remove("is-spatial");
  }
  notifySpatialListeners();
}

function sceneName(kind: "agent" | "screen", ...parts: string[]): string {
  const slug = parts.map((part) => part.replace(/[^A-Za-z0-9_-]+/g, "-")).join("-");
  return `persona-${kind}-${slug}`;
}

/**
 * Opens a dedicated WebSpatial scene window when inside a spatial runtime, falling back to a standard
 * browser tab (`noopener`) in ordinary 2D browsers without loading `@webspatial/react-sdk`.
 */
export async function openSpatialScene(
  name: string,
  url: string,
  options: SpatialSceneOptions = {},
): Promise<Window | null> {
  if (typeof window === "undefined") return null;
  if (!isWebSpatialRuntime()) {
    return window.open(url, "_blank", "noopener");
  }
  const {
    width = 1280,
    height = 780,
    type = "window",
    worldScaling = "dynamic",
    worldAlignment = "gravityAligned",
  } = options;
  try {
    const sdk = await import("@webspatial/react-sdk");
    try {
      await sdk.bootSpatial?.();
    } catch {
      // Preview mode or runtime without JSB boot: still configure scene metadata and open window.
    }
    sdk.initScene(
      name,
      (cfg) => ({
        ...cfg,
        defaultSize: { width, height },
        worldScaling,
        worldAlignment,
      }),
      { type },
    );
  } catch {
    // Fall through to window.open so navigation remains usable even if scene init fails.
  }
  return window.open(url, name);
}

/** Opens an Agent session (`/s/<machine>/<session>`) in a dedicated 960×680 spatial window. */
export function openAgentSpatialWindow(machineId: string, sessionId: string): Promise<Window | null> {
  const url = `${appBasePath()}/s/${encodeURIComponent(machineId)}/${encodeURIComponent(sessionId)}`;
  return openSpatialScene(sceneName("agent", machineId, sessionId), url, {
    width: 960,
    height: 680,
    type: "window",
    worldScaling: "dynamic",
    worldAlignment: "gravityAligned",
  });
}

/** Opens a machine's live screen (`/screen/<machine>`) in a dedicated 1200×720 spatial window. */
export function openRemoteScreenSpatialWindow(machineId: string): Promise<Window | null> {
  const url = `${appBasePath()}/screen/${encodeURIComponent(machineId)}`;
  return openSpatialScene(sceneName("screen", machineId), url, {
    width: 1200,
    height: 720,
    type: "window",
    worldScaling: "dynamic",
    worldAlignment: "gravityAligned",
  });
}
