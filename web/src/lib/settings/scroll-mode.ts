// Continuous Settings scroll is a browser preference, with paginated Settings as the default.
const KEY = "persona.settings.scroll-mode";
const ENABLED = "1";
export const DEFAULT_SETTINGS_SCROLL_MODE = false;
const listeners = new Set<() => void>();

export function readSettingsScrollMode(): boolean {
  try {
    const saved = localStorage.getItem(KEY);
    return saved === null ? DEFAULT_SETTINGS_SCROLL_MODE : saved === ENABLED;
  } catch {
    return DEFAULT_SETTINGS_SCROLL_MODE;
  }
}

export function isSettingsScrollModeModified(): boolean {
  return readSettingsScrollMode() !== DEFAULT_SETTINGS_SCROLL_MODE;
}

export function writeSettingsScrollMode(enabled: boolean): boolean {
  try {
    const value = enabled ? ENABLED : null;
    if (localStorage.getItem(KEY) === value) return true;
    if (value !== null) localStorage.setItem(KEY, value);
    else localStorage.removeItem(KEY);
  } catch {
    return false;
  }
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeSettingsScrollMode(listener: () => void): () => void {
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
