// Sign-out needs the storage key and cleanup, while target resolution lives with the lazy Inbox.
export const HANDOFF_MEMORY_KEY = "inbox.handOffBySource";

export function handOffStorage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

export function forgetHandOffs(store?: Storage) {
  try {
    (store ?? handOffStorage())?.removeItem(HANDOFF_MEMORY_KEY);
  } catch {
    // Blocked storage must not interrupt sign-out.
  }
}
