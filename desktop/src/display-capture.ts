import type { HubAddress } from "./urls.js";

// Sharing the screen from the hub's page (#21411, docs/desktop/desktop.md "Calls and meetings"): a meeting recorded
// from the screen, and its Screenshot button. Electron grants the page's getDisplayMedia only through a handler: the
// hub's own top document asks, inside a click, and gets the primary screen; on macOS 15+ the system's own picker asks
// the person instead (Electron then never calls the handler). The system's sound comes with the screen on Windows only
// (Electron's loopback); on macOS the page gets the picture and says the microphone hears the meeting. The decisions are
// here, without Electron, so they are unit-tested.

/** What a request says of who asks. */
export interface DisplayRequest {
  readonly topFrame: boolean;
  readonly origin: string;
  readonly userGesture: boolean;
}

/** The hub's own top document asks, inside a click: the only request granted. A request names only its origin (no
 *  path), so it is the hub's origin that must match. */
export function grantDisplay(request: DisplayRequest, hub: HubAddress | undefined): boolean {
  if (!hub || !request.topFrame || !request.userGesture) return false;
  try {
    return new URL(request.origin).origin === hub.url.origin;
  } catch {
    return false;
  }
}

/** The screen a granted request gets: the primary display's, else the first. */
export function pickScreen<S extends { readonly display_id: string }>(sources: readonly S[], primaryDisplayId: string): S | undefined {
  return sources.find(s => s.display_id === primaryDisplayId) ?? sources[0];
}

/** Whether the system's sound comes with the screen here (Electron's loopback: Windows only). */
export function screenSound(platform: string): boolean {
  return platform === "win32";
}
