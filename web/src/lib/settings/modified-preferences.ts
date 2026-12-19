import { DEFAULT_LANGUAGE_PREFERENCE, savedLanguagePreference } from "../../i18n";
import { assistantTokenSpeedShown } from "../assistant-token-speed";
import { savedShortcutPrefs } from "../shortcuts";
import { savedStartPage } from "../start-page";
import {
  ACCENT_KEY, DEFAULT_ACCENT, DEFAULT_SURFACE_STYLE, DEFAULT_TEXT_SIZE, DEFAULT_THEME, DEFAULT_UI_PRESET,
  savedAppearanceChoice, SURFACE_STYLE_KEY, TEXT_SIZE_KEY, THEME_KEY, UI_PRESET_KEY,
} from "./appearance-prefs";
import { isSettingsScrollModeModified } from "./scroll-mode";

function hasOverride(saved: string | null, defaultValue: string): boolean {
  return !!saved && saved !== defaultValue;
}

export function hasModifiedAppearancePreferences(): boolean {
  return hasOverride(savedAppearanceChoice(THEME_KEY), DEFAULT_THEME)
    || hasOverride(savedAppearanceChoice(ACCENT_KEY), DEFAULT_ACCENT)
    || hasOverride(savedAppearanceChoice(SURFACE_STYLE_KEY), DEFAULT_SURFACE_STYLE)
    || hasOverride(savedAppearanceChoice(UI_PRESET_KEY), DEFAULT_UI_PRESET)
    || hasOverride(savedAppearanceChoice(TEXT_SIZE_KEY), DEFAULT_TEXT_SIZE)
    || assistantTokenSpeedShown() || isSettingsScrollModeModified();
}

export function hasModifiedGeneralPreferences(): boolean {
  return hasOverride(savedLanguagePreference(), DEFAULT_LANGUAGE_PREFERENCE) || !!savedStartPage();
}

export function hasModifiedShortcuts(): boolean {
  return !!savedShortcutPrefs();
}
