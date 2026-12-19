// Forward to kept the chats forwards went to lately in this browser and listed them first (#3899) until #28723: it lists
// the chats in the sidebar's order now, so nothing writes them any more. A page from before kept them under this key
// (ids only, per hub origin); sign-out still removes them (lib/disconnect.ts).

export const FORWARD_MEMORY_KEY = "forward.recentTargets";

function defaultStore(): Storage | null {
  try {
    return (typeof localStorage === "undefined" ? null : localStorage) ?? null;
  } catch {
    return null;
  }
}

export function forgetForwards(store?: Storage) {
  try {
    (store ?? defaultStore())?.removeItem(FORWARD_MEMORY_KEY);
  } catch {
    // blocked storage must not interrupt sign-out
  }
}
