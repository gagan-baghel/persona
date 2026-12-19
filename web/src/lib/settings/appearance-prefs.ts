export const THEME_KEY = "persona.theme";
export const ACCENT_KEY = "persona.accent";
export const SURFACE_STYLE_KEY = "persona.surface-style";
export const UI_PRESET_KEY = "persona.uiPreset";
export const TEXT_SIZE_KEY = "persona.text-size";

export const DEFAULT_THEME = "system";
export const DEFAULT_ACCENT = "default";
export const DEFAULT_SURFACE_STYLE = "default";
export const DEFAULT_UI_PRESET = "default";
export const DEFAULT_TEXT_SIZE = "standard";

export function parseTheme(value: string | null) {
  return value === "light" || value === "dark" ? value : DEFAULT_THEME;
}

export const savedAppearanceChoice = (key: string) => localStorage.getItem(key);
