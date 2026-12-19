// Settings v2 full-screen focus mode is a browser-local preference, off by default so the main app sidebar stays visible.
const KEY = "persona.settings.focus_mode";
const listeners = new Set<() => void>();

export function readSettingsFocusMode(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function writeSettingsFocusMode(enabled: boolean): boolean {
  try {
    const value = enabled ? "1" : null;
    if (localStorage.getItem(KEY) === value) return true;
    if (enabled) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {
    return false;
  }
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeSettingsFocusMode(listener: () => void): () => void {
  listeners.add(listener);
  const storageChanged = ({ key }: StorageEvent) => {
    if (key === KEY || key === null) listener();
  };
  window.addEventListener("storage", storageChanged);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", storageChanged);
  };
}
