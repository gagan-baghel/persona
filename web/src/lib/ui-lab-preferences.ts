import { useCallback, useSyncExternalStore } from "react";
import { channelChoice, localUILabChoice, uiLabStorageKey as key, type UILabId } from "./labs-catalog";
import { sameManager, shownManager } from "./manager-choice";
import { getState, subscribe, useStore } from "./store";

export function writeLocalUILab(id: UILabId, enabled: boolean | null) {
  // The sidebar trial stores an explicit opt-out separately from a reset.
  const value = enabled ? "1" : id === "sidebar_keep_place" && enabled === false ? "0" : null;
  try {
    if (value === null) localStorage.removeItem(key(id));
    else localStorage.setItem(key(id), value);
    if (localStorage.getItem(key(id)) !== value) return false;
  } catch {
    return false;
  }
  window.dispatchEvent(new Event(key(id)));
  return true;
}

export function subscribeLocalUILab(id: UILabId, changed: () => void) {
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === key(id)) changed();
  };
  window.addEventListener(key(id), changed);
  window.addEventListener("storage", onStorage);
  return () => {
    window.removeEventListener(key(id), changed);
    window.removeEventListener("storage", onStorage);
  };
}

// A choice saved on the manager wins, then this browser's own, then the manager's feature channel.
export function useUILab(id: UILabId, manager?: string) {
  const saved = useStore(({ assistant }) => sameManager(assistant?.manager, manager) ? assistant?.[id] : undefined);
  const channel = useStore(({ assistant }) => sameManager(assistant?.manager, manager) ? channelChoice(assistant, id) : undefined);
  const subscribe = useCallback((changed: () => void) => subscribeLocalUILab(id, changed), [id]);
  const local = useSyncExternalStore(subscribe, () => localUILabChoice(id), () => null);
  return saved ?? local ?? channel ?? false;
}

// Some features read their preference outside React, including sidebar navigation.
export function uiLabPreference(id: UILabId) {
  const read = () => {
    const { assistant } = getState();
    const shown = sameManager(assistant?.manager, shownManager());
    return (shown ? assistant?.[id] : undefined) ?? localUILabChoice(id) ?? (shown ? channelChoice(assistant, id) : undefined) ?? false;
  };
  return {
    read,
    writeLocal: (on: boolean | null) => writeLocalUILab(id, on),
    subscribe(changed: () => void) {
      let previous = read();
      const refresh = () => {
        const next = read();
        if (previous === next) return;
        previous = next;
        changed();
      };
      const stopHub = subscribe(refresh);
      const stopLocal = subscribeLocalUILab(id, refresh);
      return () => { stopHub(); stopLocal(); };
    },
  };
}
