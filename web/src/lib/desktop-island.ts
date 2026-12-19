// The island at the MacBook notch (#7669, docs/desktop/desktop.md "Island at the MacBook notch"): what the desktop app
// draws there, worked out from the Agents list: its counts and its rows from the same list, so the pill never counts an
// agent its list cannot show. Sent to a desktop that has the island; the desktop keeps the latest and ignores it while
// the island is off.
import { createElement, useEffect, useState, type ReactElement } from "react";
import type { DesktopIslandState } from "./desktop-types";

// Whether the desktop draws the island: its answer, asked when the web starts and given again by the Settings switch,
// the one place that turns it on or off.
let islandOn = false;
const islandListeners = new Set<() => void>();
const subscribeIsland = (listener: () => void) => {
  islandListeners.add(listener);
  return () => { islandListeners.delete(listener); };
};
const getIslandOn = () => islandOn;

/** Keeps the desktop's answer (DesktopIsland.enabled) for the island's rows: Settings gives it after the switch. */
export function setIslandOn(on: boolean): void {
  if (on === islandOn) return;
  islandOn = on;
  islandListeners.forEach((listener) => listener());
}

/** What the island shows of nobody: once the shell is gone (signed out, or the credential stopped working). */
const NOTHING: DesktopIslandState = { needsYou: 0, working: 0, unread: 0, rows: [], summary: "" };

/** Sends the island nothing of this account: the credential stopped working, or the shell is gone. */
export function clearDesktopIsland(): void {
  window.personaDesktop?.setIslandState?.(NOTHING);
}

type DesktopIslandRuntimeComponent = (typeof import("./desktop-island-runtime"))["DesktopIslandRuntime"];
let cachedRuntime: DesktopIslandRuntimeComponent | null = null;
const loadRuntime = () => import("./desktop-island-runtime").then((m) => (cachedRuntime = m.DesktopIslandRuntime));

/** Sends the island's state when it changes. Loads its projection runtime lazily so browsers without the desktop bridge
 *  do not carry it on the first screen. */
export function DesktopIslandSignals(): ReactElement | null {
  const [Runtime, setRuntime] = useState<DesktopIslandRuntimeComponent | null>(() => cachedRuntime);
  useEffect(() => {
    if (Runtime) return;
    let live = true;
    void loadRuntime().then((Component) => {
      if (live) setRuntime(() => Component);
    }, () => {});
    return () => { live = false; };
  }, [Runtime]);
  useEffect(() => () => clearDesktopIsland(), []);
  return Runtime ? createElement(Runtime, { subscribeIsland, getIslandOn, setIslandOn }) : null;
}
