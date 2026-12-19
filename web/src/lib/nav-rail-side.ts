// Settings › Appearance › "Message navigation bar" (#22806): which edge of a chat holds the user-input rail. Right,
// the default, sits in the right gutter beside the user's own messages (PR #21154) and stores nothing in localStorage.
// Left mirrors the rail back to the left gutter. Kept in this browser only, and other tabs follow via storage events.
import { useSyncExternalStore } from "react";

export const NAV_RAIL_SIDES = ["right", "left"] as const;
export type NavRailSide = (typeof NAV_RAIL_SIDES)[number];
export const NAV_RAIL_SIDE_KEY = "persona.nav-rail-side";

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

export function navRailSide(): NavRailSide {
  try {
    return localStorage.getItem(NAV_RAIL_SIDE_KEY) === "left" ? "left" : "right";
  } catch {
    return "right";
  }
}

export function setNavRailSide(side: NavRailSide) {
  try {
    if (side === "left") localStorage.setItem(NAV_RAIL_SIDE_KEY, side);
    else localStorage.removeItem(NAV_RAIL_SIDE_KEY);
  } catch {
    // not kept: the next page starts with the default
  }
  notify();
}

// Another tab of this browser changed it (or its storage was cleared): this one follows.
if (typeof window !== "undefined")
  addEventListener("storage", (e) => {
    if (e.key === null || e.key === NAV_RAIL_SIDE_KEY) notify();
  });

// the same on a server render: Right without a browser's storage
export const useNavRailSide = () => useSyncExternalStore(subscribe, navRailSide, navRailSide);
