// Existing Health data stays in the default panel when the optional Health module is absent or off (#13430).
// This file owns only that read-only routing rule; it never imports the module. The enabled module still claims
// /health and /tracks/health through the module host before this fallback is consulted.
import { moduleById, moduleOn } from "../core/module-host";
import type { Route } from "./router";

export const HEALTH_TRACK = "health";

/** Whether the built-in Health space must use its read-only default-panel view. No registered module (a core-only
 *  build) is the same as switched off: stored conversations, reports and memory still need a way to be read. */
export function healthReadOnly(slug: string): boolean {
  return slug === HEALTH_TRACK && !moduleOn(HEALTH_TRACK);
}

/** Whether the Health module is off or absent, without a session row or its space in hand. Entry points reached on a
 *  cold start (the session rows not loaded yet) use this to wait rather than mount the writer chat first. A cold gate
 *  asks for a descriptor too, so a core-only build does not hold ordinary links for a module it cannot contain. */
export function healthModuleOff(descriptorRequired = false): boolean {
  return !moduleOn(HEALTH_TRACK) && (!descriptorRequired || moduleById(HEALTH_TRACK) !== undefined);
}

function conversationRoute(path: readonly string[], at?: string): Route {
  const fresh = !path.length || (path[0] === "new" && !path[1]);
  return { name: "track", slug: HEALTH_TRACK, ...(fresh ? { fresh: true } : { sid: path[0] }), ...(at && !fresh ? { at } : {}) };
}

/** The read-only route for an old Health address, or null when the enabled module owns it (or it is not Health).
 *  Both the module's base and its /tracks/health alias are accepted so a core-only build keeps the same bookmarks.
 *  A message link's `at` survives the move, so the archive opens at that message. */
export function healthReadOnlyRoute(segments: readonly string[], at?: string): Route | null {
  if (!healthReadOnly(HEALTH_TRACK)) return null;
  if (segments[0] === HEALTH_TRACK) return conversationRoute(segments.slice(1), at);
  if (segments[0] === "tracks" && segments[1] === HEALTH_TRACK) return conversationRoute(segments.slice(2), at);
  return null;
}
